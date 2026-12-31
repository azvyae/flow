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
	p.remoteMayPlay = true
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
		p.remoteError = err.Error()
	}
	p.changed(true, false)
	return err
}

func (p *PlayerService) pauseSpotify(ctx context.Context) error {
	if err := p.remote.Pause(ctx); err != nil {
		return err
	}
	p.remoteMayPlay = false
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
	if !p.remoteMayPlay && (!detail.DeviceActive || !playingStatus(p.remote.State().Status)) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := p.pauseSpotify(ctx); err != nil {
		return fmt.Errorf("pause Spotify before changing playback: %w", err)
	}
	return nil
}

func (p *PlayerService) remoteEvent(e spotify.PlayerEvent) {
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
			p.localState.Error = err.Error()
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
