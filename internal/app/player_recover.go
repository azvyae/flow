package app

import (
	"context"
	"time"

	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/spotify"
)

// Soloist can stop by itself and is started again a moment later. What it was
// playing is remembered for that moment only, so the music goes on where it
// was. Nothing of it is kept once playback works again or is given up.

const (
	// soloistGrace is how long a stopped Soloist may take to come back.
	soloistGrace = 12 * time.Second
	// soloistRest is how long playback must have held before it is taken up
	// again: a track that makes Soloist stop must not do so for ever.
	soloistRest = 30 * time.Second
	// seekGrace is how long the resumed track may take to start.
	seekGrace = 15 * time.Second
)

const soloistEnded = "Soloist stopped, so Spotify playback ended."

// remoteMoment is what Soloist played last.
type remoteMoment struct {
	state   core.PlaybackState
	queue   core.Queue
	context string
}

// remoteSeek is the position to go to once the resumed track plays.
type remoteSeek struct {
	track string
	ms    int64
	until time.Time
}

// remember keeps the current picture while Soloist plays.
func (p *PlayerService) remember(d spotify.PlayerDetail, queueChanged bool) {
	if p.source != core.SourceSpotify || d.StartsItself || !d.Connected || !d.DeviceLoggedIn || p.lost {
		return
	}
	s := p.remote.State()
	if s.Track == nil || !d.DeviceActive || !playingStatus(s.Status) {
		p.last = nil
		return
	}
	if p.last == nil || queueChanged || p.last.state.Track.ID != s.Track.ID {
		p.last = &remoteMoment{queue: p.remote.Queue()}
	}
	p.last.state, p.last.context = s, d.Context.URI
}

// awaitSoloist freezes the picture until Soloist is back. It reports whether
// there is something to wait for.
func (p *PlayerService) awaitSoloist(d spotify.PlayerDetail) bool {
	if p.last == nil || !d.ComingBack || d.Err != nil && time.Since(p.recoveredAt) < soloistRest {
		return false
	}
	s := &p.last.state
	now := time.Now().UnixMilli()
	if s.Status == core.StatusPlaying && s.PositionAt > 0 {
		s.PositionMs += max(0, now-s.PositionAt)
	}
	if s.DurationMs > 0 {
		s.PositionMs = min(s.PositionMs, s.DurationMs)
	}
	s.PositionAt, s.Status, s.Error = now, core.StatusBuffering, ""
	s.CanNext, s.CanPrevious, s.CanSeek = false, false, false
	p.lost = true
	p.lostRun++
	run := p.lostRun
	p.lostTimer = time.AfterFunc(p.grace, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.lost && p.lostRun == run && p.ctx.Err() == nil {
			p.endSpotify(p.remote.Detail().Err != nil)
		}
	})
	p.changed(true, true)
	return true
}

// forgetSpotify drops what was remembered to be taken up again.
func (p *PlayerService) forgetSpotify() {
	if p.lostTimer != nil {
		p.lostTimer.Stop()
	}
	p.lost, p.last, p.lostTimer, p.seekTo = false, nil, nil, nil
}

// endSpotify gives up the Spotify source.
func (p *PlayerService) endSpotify(failed bool) {
	p.forgetSpotify()
	p.source = core.SourceNone
	p.remoteMayPlay, p.remoteQuieted, p.remoteError = false, false, ""
	p.remoteMuted, p.remoteVolume = false, 0
	if failed {
		p.localState.Error, p.soloistNotice = soloistEnded, true
	}
	p.changed(true, true)
}

// recoverSpotify continues what Soloist played before it stopped.
func (p *PlayerService) recoverSpotify(d spotify.PlayerDetail) {
	last := p.last
	p.forgetSpotify()
	p.recoveredAt = time.Now()
	p.changed(true, true)
	if d.DeviceActive && playingStatus(p.remote.State().Status) {
		p.expectSpotify()
		return
	}
	track := last.state.Track.ID
	err := p.spotifyCommand(func(ctx context.Context) error {
		p.expectSpotify()
		if err := p.playAgain(ctx, last, track); err != nil {
			return err
		}
		if last.state.Shuffle {
			if err := p.remote.SetShuffle(ctx, true); err != nil {
				return err
			}
		}
		if last.state.Repeat != core.RepeatOff && last.state.Repeat != "" {
			return p.remote.SetRepeat(ctx, last.state.Repeat)
		}
		return nil
	})
	if err != nil {
		reportPlaybackError(err)
		return
	}
	p.seekTo = &remoteSeek{track: track, ms: last.state.PositionMs, until: time.Now().Add(seekGrace)}
}

func (p *PlayerService) playAgain(ctx context.Context, last *remoteMoment, track string) error {
	switch kind, _, _ := spotify.ParseURI(last.context); kind {
	case spotify.KindAlbum, spotify.KindPlaylist:
		return p.remote.Play(ctx, last.context, track)
	}
	// An artist or a list of tracks cannot be started in the middle, so what
	// was still to come is played as a list.
	ids := []string{track}
	for _, item := range last.queue.Upcoming {
		ids = append(ids, item.Track.ID)
	}
	return p.remote.PlayTracks(ctx, ids, 0)
}

// seekAgain moves to the old position as soon as the track plays again.
func (p *PlayerService) seekAgain() {
	if p.seekTo == nil {
		return
	}
	s := p.remote.State()
	if time.Now().After(p.seekTo.until) {
		p.seekTo = nil
		return
	}
	if s.Track == nil || s.Track.ID != p.seekTo.track || s.Status != core.StatusPlaying {
		return
	}
	to := p.seekTo.ms
	p.seekTo = nil
	if err := p.spotifyCommand(func(ctx context.Context) error { return p.remote.Seek(ctx, to) }); err != nil {
		reportPlaybackError(err)
	}
}
