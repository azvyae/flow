package app

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/azvyae/flow/internal/audio"
	"github.com/azvyae/flow/internal/audio/output"
	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/library"
	"github.com/azvyae/flow/internal/spotify"
)

const (
	playerA = "local:track:1"
	playerB = "local:track:2"
	playerC = "local:track:3"
)

type playerTestLibrary struct {
	paths map[string]string
}

func (l playerTestLibrary) track(_ context.Context, id string) (core.Track, error) {
	if l.paths[id] == "" {
		return core.Track{}, library.ErrNotFound
	}
	return core.Track{
		ID: id, Source: core.SourceLocal, Title: id, Playable: true,
		Artists: []core.ArtistRef{{Name: "Artist"}}, Format: &core.AudioFormat{Lossless: true},
	}, nil
}

func (l playerTestLibrary) TracksByID(ctx context.Context, ids []string) ([]core.Track, error) {
	var tracks []core.Track
	for _, id := range ids {
		track, err := l.track(ctx, id)
		if errors.Is(err, library.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		tracks = append(tracks, track)
	}
	return tracks, nil
}

func (l playerTestLibrary) ContextTracks(ctx context.Context, _ string) ([]core.Track, error) {
	var tracks []core.Track
	for _, id := range []string{playerA, playerB, playerC} {
		track, err := l.track(ctx, id)
		if err != nil {
			return nil, err
		}
		tracks = append(tracks, track)
	}
	return tracks, nil
}

func (l playerTestLibrary) Tracks(ctx context.Context, q core.ListQuery) (core.TrackPage, error) {
	tracks, err := l.ContextTracks(ctx, "")
	if q.Desc {
		slices.Reverse(tracks)
	}
	return core.TrackPage{Items: tracks[min(q.Offset, len(tracks)):], Total: len(tracks), Offset: q.Offset}, err
}

func (l playerTestLibrary) TrackPath(_ context.Context, id string) (string, error) {
	if path := l.paths[id]; path != "" {
		return path, nil
	}
	return "", library.ErrNotFound
}

func playerFixture(name string) string {
	return filepath.Join("..", "audio", "testdata", name)
}

func newPlayerTest(t *testing.T, remote spotifyPlayback, emit func(string, any)) (*PlayerService, *audio.Player, *output.Capture) {
	t.Helper()
	capture := &output.Capture{}
	capture.SetBudget(0)
	local, err := audio.NewPlayer(audio.Options{Backend: capture})
	if err != nil {
		t.Fatal(err)
	}
	lib := playerTestLibrary{paths: map[string]string{
		playerA: playerFixture("a_96_24_2.flac"),
		playerB: playerFixture("b_96_24_2.flac"),
		playerC: playerFixture("a_44_16_2.flac"),
	}}
	p := newPlayerService(t.Context(), lib, local, remote, emit)
	t.Cleanup(func() {
		if err := p.Stop(); err != nil {
			t.Error(err)
		}
		if err := local.Close(); err != nil {
			t.Error(err)
		}
	})
	return p, local, capture
}

func requirePlayerOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func queueTrackIDs(items []core.QueueItem) []string {
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.Track.ID
	}
	return ids
}

func TestPlayerLocalCommandsAndRestore(t *testing.T) {
	p, local, _ := newPlayerTest(t, nil, nil)
	requirePlayerOK(t, RestoreLocal(p, core.PlayRequest{
		TrackIDs: []string{playerA, "local:track:99", playerB, playerA}, StartIndex: 2,
	}, 10))
	s := p.State()
	if s.Track.ID != playerB || s.Status != core.StatusPaused || s.PositionMs != 10 {
		t.Fatalf("restored state = %+v", s)
	}
	q := p.Queue()
	if q.Previous[0].UID == q.Upcoming[0].UID {
		t.Fatal("duplicate occurrences share a queue UID")
	}
	q.Current.Track.Artists[0].Name = "changed"
	q.Current.Track.Format.Lossless = false
	if current := p.Queue().Current; current.Track.Artists[0].Name == "changed" || !current.Track.Format.Lossless {
		t.Fatalf("queue returned mutable data: %+v", current)
	}

	requirePlayerOK(t, p.EnqueueNext([]string{playerC}))
	requirePlayerOK(t, p.EnqueueLast([]string{playerB}))
	q = p.Queue()
	if got := queueTrackIDs(q.Upcoming); !slices.Equal(got, []string{playerC, playerA, playerB}) {
		t.Fatalf("upcoming before edits = %v", got)
	}
	requirePlayerOK(t, p.MoveInQueue(q.Upcoming[2].UID, 0))
	requirePlayerOK(t, p.RemoveFromQueue(q.Upcoming[1].UID))
	requirePlayerOK(t, p.SetShuffle(true))
	requirePlayerOK(t, p.SetShuffle(false))
	if got := queueTrackIDs(p.Queue().Upcoming); !slices.Equal(got, []string{playerB, playerC}) {
		t.Fatalf("upcoming after edits = %v", got)
	}
	requirePlayerOK(t, p.Next())
	if s := p.State(); s.Track.ID != playerB || s.Status != core.StatusPaused || s.PositionMs != 0 {
		t.Fatalf("skip while paused = %+v", s)
	}
	requirePlayerOK(t, p.SeekTo(5))
	if s := p.State(); s.PositionMs != 5 {
		t.Fatalf("seek position = %d", s.PositionMs)
	}
	requirePlayerOK(t, p.Previous())
	requirePlayerOK(t, p.SetMuted(true))
	requirePlayerOK(t, p.SetVolume(0.5))
	if s := p.State(); s.Muted || s.Volume != 0.5 {
		t.Fatalf("volume and mute = %v, %v", s.Volume, s.Muted)
	}
	requirePlayerOK(t, p.TogglePlay())
	requirePlayerOK(t, p.Pause())
	requirePlayerOK(t, p.Resume())
	requirePlayerOK(t, p.StopPlayback())
	if got := local.State(); got != core.StatusStopped {
		t.Fatalf("engine after stop = %s", got)
	}
	if p.Queue().Current == nil {
		t.Fatal("media stop lost the queue")
	}
	requirePlayerOK(t, p.Resume())
	requirePlayerOK(t, p.ClearQueue())
	if q := p.Queue(); len(q.Upcoming) != 0 || q.Current == nil {
		t.Fatalf("clear queue = %+v", q)
	}
	requirePlayerOK(t, p.SetRepeat(core.RepeatAll))
	if !p.State().CanNext {
		t.Fatal("repeat all should enable next")
	}
	requirePlayerOK(t, p.Next())
	if got := p.Queue().Current.Track.ID; got != playerA {
		t.Fatalf("wrapped to %q", got)
	}
}

type playerTestEvent struct {
	name string
	data any
}

func awaitPlayerState(t *testing.T, events <-chan playerTestEvent, match func(core.PlaybackState) bool) core.PlaybackState {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		select {
		case e := <-events:
			if s, ok := e.data.(core.PlaybackState); ok && e.name == core.EventPlayerState && match(s) {
				return s
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for playback state")
			return core.PlaybackState{}
		}
	}
}

func awaitPlayerQueue(t *testing.T, events <-chan playerTestEvent, uid string) core.Queue {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		select {
		case e := <-events:
			if q, ok := e.data.(core.Queue); ok && e.name == core.EventPlayerQueue && q.Current != nil && q.Current.UID == uid {
				return q
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for queue entry %q", uid)
			return core.Queue{}
		}
	}
}

func TestPlayerLocalGaplessDuplicateAndRepeat(t *testing.T) {
	events := make(chan playerTestEvent, 128)
	p, _, capture := newPlayerTest(t, nil, func(name string, data any) {
		events <- playerTestEvent{name, data}
	})
	requirePlayerOK(t, p.Play(core.PlayRequest{TrackIDs: []string{playerA, playerA, playerB}}))
	q := p.Queue()
	frames := p.State().DurationMs * 96
	if frames <= 0 {
		t.Fatalf("invalid frame budget: %d", frames)
	}
	// Let each boundary reach the coordinator before advancing the capture
	// backend again. The identical paths still have distinct queue UIDs.
	capture.SetBudget(frames + 1)
	awaitPlayerQueue(t, events, q.Upcoming[0].UID)
	capture.SetBudget(frames)
	got := awaitPlayerQueue(t, events, q.Upcoming[1].UID)
	if len(got.Previous) != 2 || got.Previous[0].UID != q.Current.UID || got.Previous[1].UID != q.Upcoming[0].UID {
		t.Fatalf("gapless history = %+v", got.Previous)
	}
	requirePlayerOK(t, p.SetRepeat(core.RepeatOne))
	capture.SetBudget(p.State().DurationMs * 96)
	replayed := awaitPlayerQueue(t, events, got.Current.UID)
	if len(replayed.Previous) != 2 {
		t.Fatalf("repeat one changed the queue history: %+v", replayed.Previous)
	}
	if sessions := capture.Sessions(); len(sessions) != 1 {
		t.Fatalf("same-format tracks opened %d streams", len(sessions))
	}
}

func TestPlayerLocalChangesFormatAndStopsAtQueueEnd(t *testing.T) {
	events := make(chan playerTestEvent, 128)
	p, _, capture := newPlayerTest(t, nil, func(name string, data any) {
		events <- playerTestEvent{name, data}
	})
	requirePlayerOK(t, p.Play(core.PlayRequest{TrackIDs: []string{playerA, playerC}}))
	capture.SetBudget(-1)
	s := awaitPlayerState(t, events, func(s core.PlaybackState) bool {
		return s.Track != nil && s.Track.ID == playerC && s.Status == core.StatusStopped
	})
	if q := p.Queue(); q.Current.Track.ID != playerC || len(q.Upcoming) != 0 || s.CanNext {
		t.Fatalf("queue after end = %+v, state = %+v", q, s)
	}
	if sessions := capture.Sessions(); len(sessions) != 2 {
		t.Fatalf("different formats opened %d streams", len(sessions))
	}
}

type playerTestSpotify struct {
	spotifyPlayback
	local     *audio.Player
	state     core.PlaybackState
	playing   bool
	loggedOut bool
	pauseErr  error
	gone      bool // the Soloist process has ended
	calls     []string
	queue     []string
	volume    float64
}

func (r *playerTestSpotify) Events() <-chan spotify.PlayerEvent { return nil }
func (r *playerTestSpotify) State() core.PlaybackState          { return r.state }
func (r *playerTestSpotify) Queue() core.Queue {
	return core.Queue{Source: core.SourceSpotify, Previous: []core.QueueItem{}, Upcoming: []core.QueueItem{}}
}
func (r *playerTestSpotify) Detail() spotify.PlayerDetail {
	if r.gone {
		return spotify.PlayerDetail{Err: errors.New("exit code 1")}
	}
	return spotify.PlayerDetail{Connected: true, Run: 1, DeviceActive: r.playing, DeviceLoggedIn: !r.loggedOut}
}
func (r *playerTestSpotify) Play(_ context.Context, uri, start string) error {
	if r.local.State() != core.StatusStopped {
		return errors.New("local engine was active when starting Spotify")
	}
	r.calls = append(r.calls, "play "+uri+" "+start)
	r.playing = true
	r.state.Status = core.StatusPlaying
	return nil
}
func (r *playerTestSpotify) Pause(context.Context) error {
	r.calls = append(r.calls, "pause")
	if r.pauseErr != nil {
		return r.pauseErr
	}
	r.playing = false
	r.state.Status = core.StatusPaused
	return nil
}
func (r *playerTestSpotify) Resume(context.Context) error {
	r.calls = append(r.calls, "resume")
	r.playing = true
	r.state.Status = core.StatusPlaying
	return nil
}
func (r *playerTestSpotify) Release(ctx context.Context) error {
	r.calls = append(r.calls, "release")
	r.playing = false
	r.state.Status = core.StatusPaused
	return ctx.Err()
}
func (r *playerTestSpotify) SetVolume(_ context.Context, volume float64) error {
	r.volume, r.state.Volume = volume, volume
	return nil
}
func (r *playerTestSpotify) AddToQueue(_ context.Context, id string) error {
	r.queue = append(r.queue, id)
	return nil
}

func TestPlayerSwitchesSourcesAndKeepsSpotifyQueueSeparate(t *testing.T) {
	remote := &playerTestSpotify{state: core.PlaybackState{
		Source: core.SourceSpotify, Status: core.StatusStopped, Repeat: core.RepeatOff, Volume: 0.7,
	}}
	p, local, _ := newPlayerTest(t, remote, nil)
	remote.local = local
	localRequest := core.PlayRequest{TrackIDs: []string{playerA, playerB}}
	requirePlayerOK(t, p.Play(localRequest))
	if err := p.EnqueueLast([]string{"spotify:track:abc"}); err == nil {
		t.Fatal("accepted a Spotify track in the local queue")
	}
	if err := p.Play(core.PlayRequest{TrackIDs: []string{playerA, "spotify:track:abc"}}); err == nil {
		t.Fatal("accepted a mixed play request")
	}
	requirePlayerOK(t, p.Play(core.PlayRequest{ContextID: "spotify:playlist:abc", TrackID: "spotify:track:xyz"}))
	if !reflect.DeepEqual(remote.calls, []string{"play spotify:playlist:abc spotify:track:xyz"}) {
		t.Fatalf("Spotify calls = %v", remote.calls)
	}
	if queue := p.Queue(); queue.Source != core.SourceSpotify || queue.Editable || queue.Current != nil {
		t.Fatalf("Spotify queue = %+v", queue)
	}
	requirePlayerOK(t, p.SetMuted(true))
	if s := p.State(); !s.Muted || s.Volume != 0.7 || remote.volume != 0 {
		t.Fatalf("Spotify mute state = %+v, actual volume %v", s, remote.volume)
	}
	requirePlayerOK(t, p.SetMuted(false))
	if remote.volume != 0.7 {
		t.Fatalf("restored Spotify volume = %v", remote.volume)
	}
	requirePlayerOK(t, p.EnqueueLast([]string{"spotify:track:abc"}))
	if !slices.Equal(remote.queue, []string{"spotify:track:abc"}) {
		t.Fatalf("Spotify enqueue = %v", remote.queue)
	}
	for _, err := range []error{p.EnqueueNext([]string{"spotify:track:abc"}), p.ClearQueue(), p.RemoveFromQueue("abc"), p.MoveInQueue("abc", 0)} {
		if !errors.Is(err, spotify.ErrUnsupported) {
			t.Fatalf("unsupported Spotify queue edit = %v", err)
		}
	}
	remote.pauseErr = errors.New("Soloist did not acknowledge pause")
	if err := p.Play(localRequest); !errors.Is(err, remote.pauseErr) {
		t.Fatalf("switch to local with Spotify playing = %v", err)
	}
	if local.State() != core.StatusStopped || p.Queue().Source != core.SourceSpotify {
		t.Fatal("failed Spotify pause allowed a source switch")
	}
	remote.pauseErr = nil
	requirePlayerOK(t, p.Play(localRequest))
	if remote.playing || local.State() != core.StatusPlaying || p.Queue().Source != core.SourceLocal {
		t.Fatal("local did not take over after Spotify paused")
	}
	requirePlayerOK(t, p.Play(core.PlayRequest{ContextID: "spotify:track:xyz"}))
	remote.loggedOut, remote.playing, remote.pauseErr = true, false, spotify.ErrDeviceNotLoggedIn
	requirePlayerOK(t, p.Play(localRequest))
	if local.State() != core.StatusPlaying {
		t.Fatal("Spotify logout stranded local playback")
	}

}

func TestPlayerEventsAndShutdown(t *testing.T) {
	events := make(chan playerTestEvent, 32)
	p, local, _ := newPlayerTest(t, nil, func(name string, data any) {
		events <- playerTestEvent{name, data}
	})
	requirePlayerOK(t, p.EnqueueLast([]string{playerA, playerB}))
	awaitPlayerState(t, events, func(s core.PlaybackState) bool { return s.Status == core.StatusPaused })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		select {
		case e := <-events:
			if q, ok := e.data.(core.Queue); ok && e.name == core.EventPlayerQueue && q.Current.Track.ID == playerA {
				goto published
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for queue event")
		}
	}

published:
	p.cancel()
	select {
	case <-p.done:
	case <-ctx.Done():
		t.Fatal("the listener survived cancellation")
	}
	requirePlayerOK(t, p.Stop())
	if local.State() != core.StatusStopped {
		t.Fatal("shutdown did not stop the local engine")
	}
	if err := p.Resume(); !errors.Is(err, context.Canceled) {
		t.Fatalf("resume after shutdown = %v", err)
	}
}

func TestSleepReleasesSpotifyAndKeepsTheTrack(t *testing.T) {
	remote := &playerTestSpotify{state: core.PlaybackState{
		Source: core.SourceSpotify, Status: core.StatusStopped, Repeat: core.RepeatOff, Volume: 0.7,
	}}
	p, local, _ := newPlayerTest(t, remote, nil)
	remote.local = local
	requirePlayerOK(t, p.Play(core.PlayRequest{ContextID: "spotify:album:abc"}))
	requirePlayerOK(t, p.Sleep())
	if s := p.State(); s.Source != core.SourceSpotify || s.Status != core.StatusPaused {
		t.Fatalf("after sleep: %+v", s)
	}
	requirePlayerOK(t, p.Resume())
	if got := strings.Join(remote.calls, ", "); got != "play spotify:album:abc , release, resume" {
		t.Errorf("Soloist was asked to: %s", got)
	}
}
