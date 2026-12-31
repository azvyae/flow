package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/azvyae/swara/internal/core"
	"github.com/azvyae/swara/internal/spotify"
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

func (p *PlayerService) playSpotify(req core.PlayRequest) error {
	if p.remote == nil {
		return errors.New("Spotify playback is unavailable")
	}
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
	// Known obstacles are reported before local playback is given up.
	switch d := p.remote.Detail(); {
	case d.Premium == spotify.PremiumMissing:
		return spotify.ErrPremiumRequired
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
	p.source = core.SourceSpotify
	p.changed(true, true)
	return p.spotifyCommand(func(ctx context.Context) error {
		err := p.startSpotify(ctx, req, start)
		if err != nil {
			return err
		}
		if req.Shuffle != nil {
			return p.remote.SetShuffle(ctx, *req.Shuffle)
		}
		return nil
	})
}

func (p *PlayerService) startSpotify(ctx context.Context, req core.PlayRequest, start string) error {
	// A command can reach Soloist even when its reply is lost. Treat it as
	// potentially playing until we receive a successful pause.
	wasPlaying := p.remoteMayPlay
	p.expectSpotify()
	var err error
	if len(req.TrackIDs) > 0 {
		index := min(max(req.StartIndex, 0), len(req.TrackIDs)-1)
		err = p.remote.PlayTracks(ctx, req.TrackIDs, index)
	} else {
		err = p.remote.Play(ctx, req.ContextID, start)
	}
	if err != nil && (errors.Is(err, spotify.ErrPremiumRequired) ||
		errors.Is(err, spotify.ErrSoloistNotRunning) || errors.Is(err, spotify.ErrDeviceNotLoggedIn) ||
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

// expectSpotify notes that the current Soloist process may start to play.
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

// followSpotify handles the two changes of source that do not start in Swara:
// Soloist ended, or the user chose Swara's player in another Spotify app. It
// reports whether the source changed.
func (p *PlayerService) followSpotify() bool {
	d := p.remote.Detail()
	if !d.Connected && d.Run == 0 {
		if p.source != core.SourceSpotify {
			return false
		}
		if p.remoteMayPlay && d.Err != nil {
			p.localState.Error = "Soloist stopped, so Spotify playback ended."
		}
		p.source = core.SourceNone
		p.remoteMayPlay, p.remoteQuieted, p.remoteError = false, false, ""
		p.remoteMuted, p.remoteVolume = false, 0
		p.changed(true, true)
		return true
	}
	if !playingStatus(p.remote.State().Status) {
		p.remoteQuieted = false
		return false
	}
	if p.source == core.SourceSpotify || p.remoteQuieted || !d.DeviceActive || playingStatus(p.localState.Status) {
		return false
	}
	// Nothing plays here, so the bar shows, and controls, what is heard.
	if p.source == core.SourceLocal {
		if err := p.local.Stop(); err != nil {
			reportPlaybackError(err)
			return false
		}
		p.resetLocal()
	}
	p.source = core.SourceSpotify
	p.expectSpotify()
	p.changed(true, true)
	return true
}

func (p *PlayerService) remoteEvent(e spotify.PlayerEvent) {
	if e.State && p.followSpotify() {
		return
	}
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
		// A Connect client can start Soloist independently of Swara. If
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
				p.source = core.SourceSpotify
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
