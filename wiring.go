package main

import (
	"context"
	"fmt"
	"github.com/azvyae/swara/internal/app"
	"github.com/azvyae/swara/internal/audio"
	"github.com/azvyae/swara/internal/core"
	"github.com/azvyae/swara/internal/library"
	"github.com/azvyae/swara/internal/mediakeys"
	"github.com/azvyae/swara/internal/spotify"
	"github.com/wailsapp/wails/v3/pkg/events"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// shell is what the application shell hands to the rest of Swara.
type shell struct {
	app    *application.App
	window *application.WebviewWindow
	// routes answers before the embedded interface. Register path prefixes
	// here, for example routes.Handle("/artwork/", handler).
	routes *http.ServeMux
	logger *slog.Logger
}

type fileProber struct{}

func (fileProber) Probe(path string) (core.AudioFormat, time.Duration, error) {
	return audio.Probe(path)
}

func wire(sh *shell) error {
	config, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(config, "swara")
	path := filepath.Join(dir, "settings.json")
	initial, err := app.LoadSettings(path)
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}
	account, err := app.LoadSpotifyConfig(path)
	if err != nil {
		return fmt.Errorf("load Spotify configuration: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	lib, err := library.Open(ctx, library.Options{DataDir: dir, CacheDir: filepath.Join(cache, "swara"), Prober: fileProber{}, Watch: true, Logger: sh.logger})
	if err != nil {
		cancel()
		return fmt.Errorf("open library: %w", err)
	}
	local, err := audio.NewPlayer(audio.Options{Device: initial.OutputDeviceID, Exclusive: initial.Exclusive, Logger: sh.logger})
	if err != nil {
		cancel()
		lib.Close()
		return fmt.Errorf("create player: %w", err)
	}
	remote, err := spotify.New(spotify.Config{Store: spotify.NewKeychainStore(), Logger: sh.logger})
	if err != nil {
		cancel()
		local.Close()
		lib.Close()
		return fmt.Errorf("create Spotify service: %w", err)
	}
	sh.routes.Handle("/artwork/", lib.ArtworkHandler())
	var mu sync.Mutex
	var session mediakeys.Session
	emit := func(name string, value any) {
		if ctx.Err() != nil {
			return
		}
		if state, ok := value.(core.PlaybackState); ok {
			mu.Lock()
			if session != nil {
				session.Update(state)
			}
			mu.Unlock()
		}
		sh.app.Event.Emit(name, value)
	}
	pick := func(folder bool) func() (string, error) {
		return func() (string, error) {
			return sh.app.Dialog.OpenFile().AttachToWindow(sh.window).CanChooseFiles(!folder).CanChooseDirectories(folder).PromptForSingleSelection()
		}
	}
	settings := app.NewSettingsService(path, initial, local, remote, emit)
	if account.ClientID != "" || account.SoloistPath != "" {
		// The keychain may be locked and Soloist slow to answer: neither may
		// hold the window back. The status reaches the interface as an event.
		go remote.Configure(ctx, account)
	}
	player := app.NewPlayerService(ctx, lib, local, remote.Player(), emit)
	sh.app.RegisterService(application.NewService(player))
	sh.app.RegisterService(application.NewService(app.NewLibraryService(ctx, lib, pick(true), emit)))
	sh.app.RegisterService(application.NewService(app.NewSpotifyService(ctx, remote, pick(false), sh.app.Browser.OpenURL, settings.SaveSpotify, emit)))
	sh.app.RegisterService(application.NewService(app.NewSettingsBindings(settings)))
	sh.app.RegisterService(application.NewService(app.NewOutputService(ctx, settings, local, emit)))
	// Windows supplies a usable HWND only after the native window exists.
	var once sync.Once
	sh.window.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		once.Do(func() {
			keys, err := mediakeys.New(mediakeys.Options{AppName: appName, DesktopEntry: appID, WindowHandle: uintptr(sh.window.NativeWindow()), Logger: sh.logger, ArtworkPath: func(url string) string {
				key, ok := strings.CutPrefix(url, "/artwork/")
				if !ok {
					return ""
				}
				file, _ := lib.ArtworkFile(ctx, key, 512)
				return file
			}})
			if err != nil {
				sh.logger.Warn("media controls unavailable", "error", err)
				return
			}
			mu.Lock()
			if ctx.Err() != nil {
				mu.Unlock()
				keys.Close()
				return
			}
			session = keys
			mu.Unlock()
			keys.Update(player.State())
			go func() {
				for cmd := range keys.Commands() {
					if ctx.Err() != nil {
						return
					}
					if err := sh.dispatch(player, cmd); err != nil {
						sh.logger.Warn("media command failed", "command", cmd.Kind, "error", err)
					}
				}
			}()
		})
	})
	resumePath := filepath.Join(dir, "resume.json")
	if initial.ResumeOnStart {
		if r, err := readResume(resumePath); err != nil {
			sh.logger.Warn("read local session", "error", err)
		} else if r.valid() {
			if err := app.RestoreLocal(player, core.PlayRequest{TrackIDs: r.IDs, StartIndex: r.Index}, r.Position); err != nil {
				sh.logger.Warn("restore local session", "error", err)
			}
		}
	}
	sh.app.OnShutdown(func() {
		var q core.Queue
		var pos int64
		if settings.Get().ResumeOnStart && player.State().Source == core.SourceLocal {
			q = player.Queue()
			pos = local.Position().Position.Milliseconds()
		}
		if err := saveResume(resumePath, q, pos); err != nil {
			sh.logger.Warn("save local session", "error", err)
		}

		cancel()
		mu.Lock()
		keys := session
		session = nil
		mu.Unlock()
		if keys != nil {
			keys.Close()
		}
		for _, closeService := range []func() error{player.Stop, remote.Close, local.Close, lib.Close} {
			if err := closeService(); err != nil {
				sh.logger.Warn("shutdown", "error", err)
			}
		}
	})
	return nil
}

func (sh *shell) dispatch(p *app.PlayerService, c mediakeys.Command) error {
	switch c.Kind {
	case mediakeys.CmdPlay:
		return p.Resume()
	case mediakeys.CmdPause:
		return p.Pause()
	case mediakeys.CmdToggle:
		return p.TogglePlay()
	case mediakeys.CmdStop:
		return p.StopPlayback()
	case mediakeys.CmdNext:
		return p.Next()
	case mediakeys.CmdPrevious:
		return p.Previous()
	case mediakeys.CmdSeekTo:
		return p.SeekTo(c.PositionMs)
	case mediakeys.CmdSeekBy:
		s := p.State()
		pos := s.PositionMs
		if s.Status == core.StatusPlaying && s.PositionAt > 0 {
			pos += max(0, time.Now().UnixMilli()-s.PositionAt)
		}
		return p.SeekTo(max(0, min(s.DurationMs, pos+c.OffsetMs)))
	case mediakeys.CmdSetVolume:
		return p.SetVolume(c.Volume)
	case mediakeys.CmdSetShuffle:
		return p.SetShuffle(c.Shuffle)
	case mediakeys.CmdSetRepeat:
		return p.SetRepeat(c.Repeat)
	case mediakeys.CmdRaise:
		raise(sh.window)
	case mediakeys.CmdQuit:
		sh.app.Quit()
	}
	return nil
}
