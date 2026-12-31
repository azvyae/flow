package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/azvyae/flow/internal/app"
	"github.com/azvyae/flow/internal/audio"
	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/desktop"
	"github.com/azvyae/flow/internal/library"
	"github.com/azvyae/flow/internal/mediakeys"
	"github.com/azvyae/flow/internal/spotify"
	"github.com/azvyae/flow/internal/ui"
)

type fileProber struct{}

func (fileProber) Probe(path string) (core.AudioFormat, time.Duration, error) {
	return audio.Probe(path)
}

func wire(lifetime context.Context, sh *shell) error {
	config, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	dir, err := migrateConfig(config)
	if err != nil {
		return fmt.Errorf("migrate Swara configuration: %w", err)
	}
	path := filepath.Join(dir, "settings.json")
	initial, err := app.LoadSettings(path)
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}
	account, err := app.LoadSpotifyConfig(path)
	if err != nil {
		return fmt.Errorf("load Spotify configuration: %w", err)
	}

	ctx, cancel := context.WithCancel(lifetime)
	lib, err := library.Open(ctx, library.Options{DataDir: dir, CacheDir: filepath.Join(cache, "flow"), Prober: fileProber{}, Watch: true, Logger: sh.logger})
	if err != nil {
		cancel()
		return fmt.Errorf("open library: %w", err)
	}
	local, err := audio.NewPlayer(audio.Options{Device: initial.OutputDeviceID, Exclusive: initial.Exclusive, Equalizer: initial.Equalizer, Crossfade: app.Crossfade(initial), Logger: sh.logger})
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
	type update struct {
		name  string
		value any
	}
	var pending []update
	var wired bool
	var emitMu sync.Mutex
	emit := func(name string, value any) {
		emitMu.Lock()
		defer emitMu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if !wired {
			pending = append(pending, update{name, value})
			return
		}
		sh.emit(name, value)
	}
	pick := func(folder bool) func() (string, error) {
		return func() (string, error) {
			sh.mu.Lock()
			parent := sh.parent
			sh.mu.Unlock()
			return desktop.PickPath(ctx, parent, folder)
		}
	}
	openURL := func(address string) error { return sh.openURL(ctx, address) }
	settings := app.NewSettingsService(path, initial, local, remote, emit)
	if account.ClientID != "" || account.SoloistPath != "" {
		// A locked keychain or slow Soloist must not hold up the window.
		go remote.Configure(ctx, account)
	}
	player := app.NewPlayerService(ctx, lib, local, remote.Player(), emit)
	sound := app.NewSpotifySound(ctx, remote, settings.Get, player.SetSpotifyShaped)
	settings.OnChange(sound.Refresh)
	sh.settings, sh.player = settings, player
	sh.ui = ui.New(ui.Backend{
		Player: player, Library: app.NewLibraryService(ctx, lib, pick(true), emit),
		Spotify:  app.NewSpotifyService(ctx, remote, pick(false), openURL, settings.SaveSpotify, emit),
		Settings: settings, Output: app.NewOutputService(ctx, settings, local, emit),
		Info:    core.AppInfo{Name: appName, Version: version, Commit: commit, OS: runtime.GOOS, Arch: runtime.GOARCH},
		OpenURL: openURL, Artwork: lib.ArtworkFile,
		IsDefault: desktop.IsDefaultPlayer, MakeDefault: desktop.MakeDefaultPlayer,
	}, sh)
	emitMu.Lock()
	for _, event := range pending {
		sh.emit(event.name, event.value)
	}
	pending = nil
	wired = true
	emitMu.Unlock()

	sh.keys = func(hwnd uintptr) (mediakeys.Session, error) {
		return mediakeys.New(mediakeys.Options{AppName: appName, DesktopEntry: appID, WindowHandle: hwnd, Logger: sh.logger, ArtworkPath: func(url string) string {
			key, ok := strings.CutPrefix(url, "/artwork/")
			if !ok {
				return ""
			}
			file, _ := lib.ArtworkFile(ctx, key, 512)
			return file
		}})
	}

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
	sh.shutdown = sync.OnceFunc(func() {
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
		sh.stopMediaKeys()
		for _, closeService := range []func() error{player.Stop, sound.Wait, remote.Close, local.Close, lib.Close} {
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
		sh.show()
	case mediakeys.CmdQuit:
		sh.Quit()
	}
	return nil
}
