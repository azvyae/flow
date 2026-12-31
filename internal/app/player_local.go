package app

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/azvyae/flow/internal/audio"
	"github.com/azvyae/flow/internal/core"
)

// RestoreLocal restores a local play order and loads its selected track paused.
func RestoreLocal(p *PlayerService, req core.PlayRequest, positionMs int64) error {
	return p.command("restore local playback", func() error {
		if req.ContextID != "" || len(req.TrackIDs) == 0 {
			return errors.New("restoring playback requires a local track list")
		}
		source, err := playerSource(req.TrackIDs)
		if err != nil {
			return err
		}
		if source != core.SourceLocal || p.lib == nil || p.local == nil {
			return errors.New("restoring playback requires local tracks and a local player")
		}
		tracks, err := p.localTracks(req.TrackIDs)
		if err != nil {
			return err
		}
		req.StartIndex = localStartIndex(req.TrackIDs, tracks, req.StartIndex)
		if req.StartIndex < 0 {
			req.StartIndex, positionMs = 0, 0
		}
		return p.startLocalQueue(tracks, req, false, positionMs)
	})
}

func (p *PlayerService) localTracks(ids []string) ([]core.Track, error) {
	known := ids
	if slices.ContainsFunc(ids, isFileID) {
		known = slices.DeleteFunc(slices.Clone(ids), isFileID)
	}
	tracks, err := p.lib.TracksByID(p.ctx, known)
	if err != nil {
		return nil, fmt.Errorf("read local tracks: %w", err)
	}
	if len(known) != len(ids) {
		tracks = p.localQueue.opened.merge(ids, tracks)
	}
	return tracks, nil
}

// The library preserves occurrences and order while skipping deleted IDs.
func localStartIndex(ids []string, tracks []core.Track, start int) int {
	if start < 0 || start >= len(ids) {
		return -1
	}
	if len(ids) == len(tracks) {
		return start
	}
	at := 0
	for i, id := range ids[:start+1] {
		if at < len(tracks) && tracks[at].ID == id {
			if i == start {
				return at
			}
			at++
		}
	}
	return -1
}

func (p *PlayerService) playLocal(req core.PlayRequest) error {
	if p.lib == nil || p.local == nil {
		return errors.New("local playback is unavailable")
	}
	var tracks []core.Track
	var err error
	switch {
	case req.ContextID == "":
		tracks, err = p.localTracks(req.TrackIDs)
		req.StartIndex = localStartIndex(req.TrackIDs, tracks, min(max(0, req.StartIndex), len(req.TrackIDs)-1))
	case strings.HasPrefix(req.ContextID, "local:track:"), isFileID(req.ContextID):
		tracks, err = p.localTracks([]string{req.ContextID})
	case strings.HasPrefix(req.ContextID, sortedSongs):
		tracks, err = p.sortedSongs(req.ContextID)
	default:
		tracks, err = p.lib.ContextTracks(p.ctx, req.ContextID)
	}
	if err != nil {
		return fmt.Errorf("resolve local playback: %w", err)
	}
	if req.TrackID != "" {
		req.StartIndex = slices.IndexFunc(tracks, func(track core.Track) bool { return track.ID == req.TrackID })
		if req.StartIndex < 0 {
			return fmt.Errorf("track %q is outside the selected context", req.TrackID)
		}
	}
	return p.startLocalQueue(tracks, req, true, 0)
}

// sortedSongs is the "local:songs" context in the order the Songs view shows:
// "local:songs:<sort>:asc" or "local:songs:<sort>:desc".
const sortedSongs = "local:songs:"

func (p *PlayerService) sortedSongs(contextID string) ([]core.Track, error) {
	sort, direction, _ := strings.Cut(strings.TrimPrefix(contextID, sortedSongs), ":")
	var tracks []core.Track
	for {
		page, err := p.lib.Tracks(p.ctx, core.ListQuery{Offset: len(tracks), Limit: 1000, Sort: sort, Desc: direction == "desc"})
		if err != nil {
			return nil, err
		}
		tracks = append(tracks, page.Items...)
		if len(page.Items) == 0 || len(tracks) >= page.Total {
			return tracks, nil
		}
	}
}

func (p *PlayerService) startLocalQueue(tracks []core.Track, req core.PlayRequest, play bool, positionMs int64) error {
	if len(tracks) == 0 {
		return errors.New("there are no local tracks to play")
	}
	q := &p.localQueue
	items := q.entries(tracks)
	baseline := queueUIDs(items)
	start := min(max(0, req.StartIndex), len(items)-1)
	shuffle := p.localState.Shuffle
	if req.Shuffle != nil {
		shuffle = *req.Shuffle
	}
	if play && shuffle {
		from := 0
		if req.TrackID != "" || len(req.TrackIDs) > 0 || start > 0 || len(items) == 1 {
			item := items[start]
			copy(items[1:start+1], items[:start])
			items[0] = item
			from = 1
		}
		rest := items[from:]
		rand.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
		start = 0
	}
	positionMs = min(max(0, positionMs), math.MaxInt64/int64(time.Millisecond))
	if duration := items[start].Track.DurationMs; duration > 0 {
		positionMs = min(positionMs, duration)
	}
	// "Play" on an album or playlist starts at the first track that works; a
	// track the user picked is never swapped for another.
	picked := req.ContextID == "" || req.TrackID != "" || req.StartIndex > 0
	err := p.loadLocal(items[start], play, time.Duration(positionMs)*time.Millisecond)
	for i := start + 1; !picked && errors.Is(err, errUnplayable) && i < len(items); i++ {
		if next := p.loadLocal(items[i], play, 0); next == nil || !errors.Is(next, errUnplayable) {
			start, err = i, next
		}
	}
	if err != nil {
		return err
	}
	q.items, q.baseline, q.cursor = items, baseline, start
	p.source = core.SourceLocal
	p.localState.Shuffle = shuffle
	p.refreshLocal()
	p.localQueueChanged()
	return nil
}

func (p *PlayerService) selectLocal(index int, play bool) error {
	if index < 0 {
		return nil
	}
	q := &p.localQueue
	if err := p.loadLocal(q.items[index], play, 0); err != nil {
		return err
	}
	q.cursor = index
	p.refreshLocal()
	p.localQueueChanged()
	return nil
}

// selectPlayable selects the entry at index, or the nearest one in the given
// direction whose file can be played. Without it one missing file would stop
// Next and Previous from getting past it.
func (p *PlayerService) selectPlayable(index, step int, play bool) error {
	q := &p.localQueue
	var first error
	for range q.items {
		err := p.selectLocal(index, play)
		if err == nil || !errors.Is(err, errUnplayable) {
			return err
		}
		if first == nil {
			first = err
		}
		index += step
		if index == len(q.items) && p.localState.Repeat == core.RepeatAll {
			index = 0
		}
		if index < 0 || index == len(q.items) {
			break
		}
	}
	return first
}

func (p *PlayerService) loadLocal(item core.QueueItem, play bool, at time.Duration) error {
	path, err := p.trackPath(item.Track.ID)
	if err != nil {
		return p.loadFailed(item, "", err)
	}
	if err := p.quietSpotify(p.ctx); err != nil {
		return err
	}
	started := time.Now()
	if play {
		err = p.local.Play(path)
	} else {
		err = p.local.Load(path, at)
	}
	if err != nil {
		return p.loadFailed(item, path, err)
	}
	q := &p.localQueue
	q.path, q.loadedAt, q.finished, q.staged = path, started, false, nil
	p.localState.Error = ""
	p.localState.PositionMs = at.Milliseconds()
	return nil
}

func (p *PlayerService) loadFailed(item core.QueueItem, path string, err error) error {
	worded := unplayable(item.Track, path, err)
	if worded == nil {
		worded = plain(err)
	}
	if p.source == core.SourceLocal {
		p.localState.Error = worded.Error()
		p.refreshLocal()
	}
	return worded
}

func (p *PlayerService) refreshLocal() {
	if p.local == nil {
		return
	}
	s := &p.localState
	pos := p.local.Position()
	s.Status = p.local.State()
	if s.Status == core.StatusStopped || pos.Path == p.localQueue.path {
		p.setLocalPosition(pos.Position, pos.At, pos.Duration)
		s.SignalPath = p.local.SignalPath()
	}
	p.changed(true, false)
}

func (p *PlayerService) setLocalPosition(pos time.Duration, at time.Time, duration time.Duration) {
	s := &p.localState
	s.PositionMs = pos.Milliseconds()
	if !at.IsZero() {
		s.PositionAt = at.UnixMilli()
	}
	s.DurationMs = duration.Milliseconds()
	if s.DurationMs == 0 {
		if current := p.localQueue.current(); current != nil {
			s.DurationMs = current.Track.DurationMs
		}
	}
}

func (p *PlayerService) primeLocal() {
	q := &p.localQueue
	if p.source != core.SourceLocal || p.localState.Status == core.StatusStopped {
		return
	}
	var next localStage
	if i := q.next(p.localState.Repeat, true); i >= 0 {
		next.item = q.items[i]
	}
	if last := len(q.staged) - 1; last >= 0 && q.staged[last].item.UID == next.item.UID {
		return
	}
	if next.item.UID != "" {
		path, err := p.trackPath(next.item.Track.ID)
		if err != nil {
			p.clearFailedPreload(unplayable(next.item.Track, "", err), err)
			return
		}
		next.path = path
	}
	next.since = time.Now()
	set := p.local.SetNext
	if now := q.current(); now != nil && !p.localState.Shuffle && now.Track.Album.ID != "" && now.Track.Album.ID == next.item.Track.Album.ID {
		// An album is mixed the way it is meant to be heard.
		set = p.local.SetNextSeamless
	}
	if err := set(next.path); err != nil {
		p.clearFailedPreload(unplayable(next.item.Track, next.path, err), err)
		return
	}
	q.staged = append(q.staged, next)
}

func (p *PlayerService) clearFailedPreload(worded, err error) {
	reportPlaybackError(err)
	if worded == nil {
		worded = plain(err)
	}
	p.localState.Error = worded.Error()
	// SetNext leaves its previous preload in place if opening a new file fails.
	since := time.Now()
	if err := p.local.SetNext(""); err != nil {
		reportPlaybackError(err)
		return
	}
	p.localQueue.staged = append(p.localQueue.staged, localStage{since: since})
}

func (p *PlayerService) localEvent(e audio.Event) {
	q := &p.localQueue
	if e.At.Before(q.loadedAt) {
		return
	}
	switch e.Kind {
	case audio.EventTrackStarted:
		var changed bool
		if q.finished {
			changed = p.acceptLocalBoundary(e)
		}
		if e.Path == q.path && (changed || e.At.UnixMilli() >= p.localState.PositionAt) {
			p.setLocalPosition(e.Position, e.At, e.Duration)
			p.localState.SignalPath = p.local.SignalPath()
			p.changed(true, changed)
		}
	case audio.EventTrackFinished:
		if e.Path == q.path {
			q.finished = true
		}
	case audio.EventState:
		if e.State == core.StatusStopped {
			// A newer command may already have loaded another stream.
			if p.local.State() != core.StatusStopped {
				return
			}
			p.localState.Status = core.StatusStopped
			if q.finished {
				p.continueLocal()
			}
			if p.localState.Status == core.StatusStopped {
				p.refreshLocal()
			}
			return
		}
		if e.Path == q.path && p.local.State() == e.State {
			p.localState.Status = e.State
			p.changed(true, false)
		}
	case audio.EventPosition:
		if e.Path == q.path && e.At.UnixMilli() >= p.localState.PositionAt {
			p.localState.PositionMs = e.Position.Milliseconds()
			p.localState.PositionAt = e.At.UnixMilli()
			p.changed(true, false)
		}
	case audio.EventDeviceChanged:
		p.refreshLocal()
	case audio.EventDeviceLost, audio.EventError:
		if e.Err != nil {
			p.localState.Error = p.localEventError(e).Error()
			reportPlaybackError(e.Err)
		}
		p.refreshLocal()
	}
}

func (p *PlayerService) acceptLocalBoundary(e audio.Event) bool {
	q := &p.localQueue
	// An edit can race the device crossing a boundary. Keep the previous
	// preloads until TrackStarted identifies which one reached the device.
	at := slices.IndexFunc(q.staged, func(s localStage) bool { return s.since.After(e.At) })
	if at < 0 {
		at = len(q.staged)
	}
	for i := at - 1; i >= 0; i-- {
		staged := q.staged[i]
		if staged.path != e.Path {
			continue
		}
		index := slices.IndexFunc(q.items, func(item core.QueueItem) bool { return item.UID == staged.item.UID })
		if index < 0 {
			index = q.cursor + 1
			q.items = slices.Insert(q.items, index, staged.item)
			q.insertBaseline([]string{staged.item.UID}, index+1)
		}
		q.cursor, q.path, q.finished, q.staged = index, e.Path, false, nil
		p.localState.Error = ""
		p.primeLocal()
		return true
	}
	return false
}

func (p *PlayerService) continueLocal() {
	q := &p.localQueue
	q.finished, q.staged = false, nil
	index := q.next(p.localState.Repeat, true)
	if index < 0 {
		return
	}
	var err error
	if p.localState.Repeat == core.RepeatOne {
		err = p.selectLocal(index, true)
	} else {
		err = p.selectPlayable(index, 1, true)
	}
	if err != nil {
		p.localState.Error = err.Error()
		reportPlaybackError(err)
	}
}

// localEventError words an error the engine reported while playing.
func (p *PlayerService) localEventError(e audio.Event) error {
	if e.Kind == audio.EventDeviceLost {
		return &userError{"The output device stopped working, so playback is paused.", e.Err}
	}
	// The engine only ever holds the current track and the one after it.
	from := max(0, p.localQueue.cursor)
	for _, item := range p.localQueue.items[from:min(from+2, len(p.localQueue.items))] {
		if path, err := p.trackPath(item.Track.ID); err == nil && path == e.Path {
			if worded := unplayable(item.Track, e.Path, e.Err); worded != nil {
				return worded
			}
			break
		}
	}
	return plain(e.Err)
}

func (p *PlayerService) resetLocal() {
	p.localQueue = localPlayQueue{cursor: -1, uid: p.localQueue.uid, opened: p.localQueue.opened}
	s := &p.localState
	s.Status, s.Error, s.PositionMs, s.PositionAt, s.DurationMs = core.StatusStopped, "", 0, 0, 0
	s.SignalPath = core.SignalPath{Reasons: []string{}}
}
