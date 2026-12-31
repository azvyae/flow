package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/spotify"
)

func spotifyTrackURI(uri string) error {
	kind, _, err := spotify.ParseURI(uri)
	if err != nil {
		return err
	}
	if kind != spotify.KindTrack {
		return fmt.Errorf("%w: expected a track URI, got %q", spotify.ErrInvalidURI, uri)
	}
	return nil
}

// checkSpotify refuses what Spotify's interfaces cannot play.
func checkSpotify(req core.PlayRequest) error {
	start := req.TrackID
	if req.ContextID == "" {
		for _, id := range req.TrackIDs {
			if err := spotifyTrackURI(id); err != nil {
				return err
			}
		}
	} else {
		if start != "" {
			if err := spotifyTrackURI(start); err != nil {
				return err
			}
		}
		if req.ContextID != spotify.LikedSongsURI {
			kind, _, err := spotify.ParseURI(req.ContextID)
			if err != nil {
				return err
			}
			switch kind {
			case spotify.KindTrack, spotify.KindAlbum, spotify.KindPlaylist, spotify.KindArtist:
			default:
				return fmt.Errorf("%w: cannot play %q", spotify.ErrUnsupported, req.ContextID)
			}
			if start != "" && kind != spotify.KindAlbum && kind != spotify.KindPlaylist {
				return fmt.Errorf("%w: this Spotify context does not support a starting track", spotify.ErrUnsupported)
			}
		}
		if req.StartIndex > 0 && start == "" {
			return fmt.Errorf("%w: use a starting track URI for a Spotify context", spotify.ErrUnsupported)
		}
	}
	return nil
}

// prepareSpotify brings up the Spotify app when it has to play. That can take
// many seconds, so it happens before Play takes the lock: local music goes on
// and every other command works meanwhile. It reports whether this Play is
// still the latest wish of the user.
func (p *PlayerService) prepareSpotify(req core.PlayRequest) (bool, error) {
	ids := req.TrackIDs
	if req.ContextID != "" {
		ids = []string{req.ContextID}
	}
	source, _ := playerSource(ids)
	p.mu.Lock()
	p.plays++
	turn := p.plays
	p.starting = false
	app, ok := p.remote.(spotifyApp)
	if !ok || p.ctx.Err() != nil || source != core.SourceSpotify || !p.remote.Detail().StartsItself || checkSpotify(req) != nil {
		p.mu.Unlock()
		return true, nil
	}
	if !p.remote.Detail().Connected {
		p.starting = true
		p.changed(true, false)
	}
	p.mu.Unlock()

	ctx, cancel := context.WithTimeout(p.ctx, 45*time.Second)
	defer cancel()
	err := app.Prepare(ctx)

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.plays != turn {
		return false, nil
	}
	if p.starting {
		p.starting = false
		p.changed(true, false)
	}
	return true, err
}

// cancelStart makes a Play that waits for the Spotify app give way to a newer
// wish of the user.
func (p *PlayerService) cancelStart() {
	if p.starting {
		p.plays++
		p.starting = false
		p.changed(true, false)
	}
}

func (p *PlayerService) playSpotify(req core.PlayRequest) error {
	if p.remote == nil {
		return errors.New("Spotify playback is unavailable")
	}
	if err := checkSpotify(req); err != nil {
		return err
	}
	p.checkSwitch()
	// Known obstacles are reported before local playback is given up.
	switch d := p.remote.Detail(); {
	case d.Premium == spotify.PremiumMissing:
		return spotify.ErrPremiumRequired
	case !d.Connected && d.StartsItself:
		return spotify.ErrAppNotRunning
	case !d.Connected:
		return errors.Join(spotify.ErrSoloistNotRunning, d.Err)
	case !d.DeviceLoggedIn:
		return spotify.ErrDeviceNotLoggedIn
	}
	if p.source == core.SourceLocal {
		if err := p.local.Stop(); err != nil {
			return fmt.Errorf("stop local playback: %w", err)
		}
		p.resetLocal()
	}
	p.forgetSpotify()
	p.useSpotify()
	return p.spotifyCommand(func(ctx context.Context) error {
		err := p.startSpotify(ctx, req, req.TrackID)
		if err != nil {
			return err
		}
		if req.Shuffle != nil {
			return p.remote.SetShuffle(ctx, *req.Shuffle)
		}
		return nil
	})
}

// useSpotify makes Spotify the source that Flow shows and controls.
func (p *PlayerService) useSpotify() {
	p.source = core.SourceSpotify
	p.localState.Error, p.soloistNotice = "", false
	if app, ok := p.remote.(spotifyApp); ok {
		app.SetInUse(true)
	}
	p.changed(true, true)
}

// checkSwitch notices that another player has taken over from the one the
// remembered facts are about. The old one was paused by the service.
func (p *PlayerService) checkSwitch() {
	kind := p.remote.Detail().Player
	if kind == p.remoteKind {
		return
	}
	p.remoteKind = kind
	if p.source == core.SourceSpotify {
		p.endSpotify(false)
	}
	p.forgetSpotify()
	p.remoteMayPlay, p.remoteOurs, p.remoteQuieted, p.remoteError, p.remoteTrack = false, false, false, "", ""
	p.remoteMuted, p.remoteVolume = false, 0
	if p.soloistNotice {
		p.localState.Error, p.soloistNotice = "", false
	}
	p.changed(true, true)
}

func (p *PlayerService) startSpotify(ctx context.Context, req core.PlayRequest, start string) error {
	// A command can reach Soloist even when its reply is lost. Treat it as
	// potentially playing until we receive a successful pause.
	wasPlaying := p.remoteMayPlay
	p.expectSpotify()
	p.remoteOurs = true
	var err error
	if len(req.TrackIDs) > 0 {
		index := min(max(req.StartIndex, 0), len(req.TrackIDs)-1)
		err = p.remote.PlayTracks(ctx, req.TrackIDs, index)
	} else {
		err = p.remote.Play(ctx, req.ContextID, start)
	}
	if err != nil && (errors.Is(err, spotify.ErrPremiumRequired) ||
		errors.Is(err, spotify.ErrSoloistNotRunning) || errors.Is(err, spotify.ErrDeviceNotLoggedIn) ||
		errors.Is(err, spotify.ErrAppNotRunning) || errors.Is(err, spotify.ErrAppDevice) || errors.Is(err, spotify.ErrConsentRequired) ||
		errors.Is(err, spotify.ErrNotLoggedIn) || errors.Is(err, spotify.ErrReauthRequired)) {
		p.remoteMayPlay = wasPlaying
	}
	return err
}

func (p *PlayerService) spotifyCommand(fn func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(p.ctx, 15*time.Second)
	defer cancel()
	err := fn(ctx)
	p.remoteError = ""
	if err != nil {
		p.remoteError = plain(err).Error()
	}
	p.changed(true, false)
	return err
}

// expectSpotify notes that the current player process may start to play.
func (p *PlayerService) expectSpotify() {
	p.remoteMayPlay, p.remoteQuieted = true, false
	p.remoteRun = p.remote.Detail().Run
}

func (p *PlayerService) pauseSpotify(ctx context.Context) error {
	if err := p.remote.Pause(ctx); err != nil {
		return err
	}
	p.remoteMayPlay, p.remoteQuieted = false, playingStatus(p.remote.State().Status)
	return nil
}

func (p *PlayerService) quietSpotify(ctx context.Context) error {
	if p.remote == nil {
		return nil
	}
	p.checkSwitch()
	if p.lost {
		p.endSpotify(false)
	}
	if err := p.pauseForLocal(ctx); err != nil {
		return err
	}
	if app, ok := p.remote.(spotifyApp); ok {
		app.SetInUse(false)
	}
	return nil
}

func (p *PlayerService) pauseForLocal(ctx context.Context) error {
	detail := p.remote.Detail()
	if detail.Connected && !detail.DeviceLoggedIn {
		p.remoteMayPlay = false
		return nil
	}
	if detail.Run != p.remoteRun {
		// The process that may have been playing is gone, and the sound with it.
		p.remoteMayPlay = false
	}
	if !p.remoteMayPlay && (!detail.DeviceActive || !playingStatus(p.remote.State().Status)) {
		if app, ok := p.remote.(spotifyApp); ok && p.ctx.Err() == nil {
			app.Silence()
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := p.pauseSpotify(ctx); err != nil {
		var refused *spotify.CommandError
		if errors.As(err, &refused) && !playingStatus(p.remote.State().Status) {
			// Soloist answered, and there was nothing to pause.
			p.remoteMayPlay = false
			return nil
		}
		return fmt.Errorf("pause Spotify before changing playback: %w", err)
	}
	return nil
}

// followSpotify handles the changes of source that do not start in Flow:
// Soloist ended or the Spotify app was closed, or the user pressed play in a
// Spotify app. It reports whether the source changed.
func (p *PlayerService) followSpotify() bool {
	d := p.remote.Detail()
	if d.Run != 0 && d.Run != p.remoteRun && p.source == core.SourceSpotify && !p.lost {
		// Soloist was replaced before Flow saw it go, as after a change of the
		// output device.
		p.awaitSoloist(d)
	}
	if !d.Connected && d.Run == 0 {
		if p.source != core.SourceSpotify {
			return false
		}
		if p.lost && d.ComingBack || !p.lost && p.awaitSoloist(d) {
			return true
		}
		p.endSpotify((p.remoteMayPlay || p.lost) && d.Err != nil)
		return true
	}
	if d.Connected && d.DeviceLoggedIn {
		if p.soloistNotice {
			p.localState.Error, p.soloistNotice = "", false
			p.changed(true, false)
		}
		if p.lost {
			p.recoverSpotify(d)
			return true
		}
	}
	if !playingStatus(p.remote.State().Status) {
		p.remoteQuieted = false
		return false
	}
	if p.source == core.SourceSpotify || p.remoteQuieted || !d.DeviceActive {
		return false
	}
	// Music on Soloist gives way to local music that plays, because it was
	// sent there from elsewhere. In the Spotify app the user has just pressed
	// play on this computer, and the latest wish counts.
	if playingStatus(p.localState.Status) && !d.StartsItself {
		return false
	}
	// The bar shows, and controls, what is heard.
	if p.source == core.SourceLocal {
		if err := p.local.Stop(); err != nil {
			reportPlaybackError(err)
			return false
		}
		p.resetLocal()
	}
	p.useSpotify()
	p.expectSpotify()
	p.remoteOurs = false
	return true
}

func (p *PlayerService) remoteEvent(e spotify.PlayerEvent) {
	p.checkSwitch()
	if e.State && p.followSpotify() {
		return
	}
	if p.lost {
		return // still the picture from before Soloist stopped
	}
	if e.State {
		playing := ""
		if s := p.remote.State(); s.Track != nil && playingStatus(s.Status) {
			playing = s.Track.ID
		}
		if playing != "" && playing != p.remoteTrack {
			p.remoteError = "" // it works again
		}
		p.remoteTrack = playing
	}
	p.remember(p.remote.Detail(), e.Queue)
	p.seekAgain()
	switch p.source {
	case core.SourceSpotify:
		if e.State {
			detail := p.remote.Detail()
			if !detail.DeviceLoggedIn {
				p.remoteMuted, p.remoteVolume = false, 0
				if detail.Connected {
					p.remoteMayPlay = false
				}
			}
		}
		p.changed(e.State, e.Queue)
	case core.SourceLocal:
		if !e.State || !playingStatus(p.localState.Status) {
			return
		}
		// A Connect client can start Soloist independently of Flow. If
		// Soloist cannot be silenced, release the local stream.
		if err := p.quietSpotify(p.ctx); err != nil {
			if stopErr := p.local.Stop(); stopErr != nil {
				err = errors.Join(err, fmt.Errorf("stop local playback: %w", stopErr))
			}
			p.localQueue.loadedAt = time.Now()
			p.localQueue.finished, p.localQueue.staged = false, nil
			p.localState.Error = plain(err).Error()
			reportPlaybackError(err)
			p.refreshLocal()
		}
	}
}

func (p *PlayerService) enqueueSpotify(ids []string) error {
	if p.remote == nil {
		return errors.New("Spotify playback is unavailable")
	}
	for _, id := range ids {
		if err := spotifyTrackURI(id); err != nil {
			return err
		}
	}
	return p.spotifyCommand(func(ctx context.Context) error {
		for _, id := range ids {
			if err := p.remote.AddToQueue(ctx, id); err != nil {
				return fmt.Errorf("append %q: %w", id, err)
			}
			if p.source == core.SourceNone {
				p.useSpotify()
			}
			p.changed(true, true)
		}
		return nil
	})
}

func (p *PlayerService) setSpotifyVolume(volume float64) error {
	if p.remoteMuted && volume == 0 {
		p.remoteVolume = 0
		p.changed(true, false)
		return nil
	}
	return p.spotifyCommand(func(ctx context.Context) error {
		if err := p.remote.SetVolume(ctx, volume); err != nil {
			return err
		}
		p.remoteMuted = false
		return nil
	})
}

func (p *PlayerService) setSpotifyMuted(muted bool) error {
	if muted == p.remoteMuted {
		return nil
	}
	return p.spotifyCommand(func(ctx context.Context) error {
		if muted {
			volume := p.remote.State().Volume
			if err := p.remote.SetVolume(ctx, 0); err != nil {
				return err
			}
			p.remoteVolume = volume
		} else if err := p.remote.SetVolume(ctx, p.remoteVolume); err != nil {
			return err
		}
		p.remoteMuted = muted
		return nil
	})
}
