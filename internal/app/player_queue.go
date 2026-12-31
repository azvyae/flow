package app

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"time"

	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/spotify"
)

type localPlayQueue struct {
	items    []core.QueueItem
	baseline []string
	cursor   int
	uid      uint64

	path     string
	loadedAt time.Time
	finished bool
	staged   []localStage

	opened openedFiles
}

type localStage struct {
	item  core.QueueItem
	path  string
	since time.Time
}

func (q *localPlayQueue) current() *core.QueueItem {
	if q.cursor < 0 {
		return nil
	}
	return &q.items[q.cursor]
}

func (q *localPlayQueue) next(repeat core.RepeatMode, automatic bool) int {
	switch {
	case q.cursor < 0:
		return -1
	case automatic && repeat == core.RepeatOne:
		return q.cursor
	case q.cursor+1 < len(q.items):
		return q.cursor + 1
	case repeat == core.RepeatAll:
		return 0
	default:
		return -1
	}
}

func (q *localPlayQueue) entries(tracks []core.Track) []core.QueueItem {
	items := make([]core.QueueItem, len(tracks))
	for i, track := range tracks {
		q.uid++
		items[i] = core.QueueItem{UID: strconv.FormatUint(q.uid, 10), Track: track}
	}
	return items
}

func cloneQueueItem(item core.QueueItem) core.QueueItem {
	item.Track = clonePlayerTrack(item.Track)
	return item
}

func (q *localPlayQueue) snapshot(source core.Source) core.Queue {
	out := core.Queue{Source: source, Editable: true, Previous: []core.QueueItem{}, Upcoming: []core.QueueItem{}}
	if current := q.current(); current != nil {
		item := cloneQueueItem(*current)
		out.Current = &item
		out.Previous = make([]core.QueueItem, q.cursor)
		for i, item := range q.items[:q.cursor] {
			out.Previous[i] = cloneQueueItem(item)
		}
		out.Upcoming = make([]core.QueueItem, len(q.items)-q.cursor-1)
		for i, item := range q.items[q.cursor+1:] {
			out.Upcoming[i] = cloneQueueItem(item)
		}
	}
	return out
}

func queueUIDs(items []core.QueueItem) []string {
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.UID
	}
	return ids
}

func (q *localPlayQueue) shuffleUpcoming(on bool) {
	rest := q.items[q.cursor+1:]
	if on {
		rand.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
		return
	}
	rank := make(map[string]int, len(q.baseline))
	for i, uid := range q.baseline {
		rank[uid] = i
	}
	slices.SortStableFunc(rest, func(a, b core.QueueItem) int { return rank[a.UID] - rank[b.UID] })
}

func (q *localPlayQueue) upcomingIndex(uid string) int {
	for i := q.cursor + 1; i < len(q.items); i++ {
		if q.items[i].UID == uid {
			return i
		}
	}
	return -1
}

func (q *localPlayQueue) insertBaseline(ids []string, before int) {
	i := len(q.baseline)
	if before < len(q.items) {
		if at := slices.Index(q.baseline, q.items[before].UID); at >= 0 {
			i = at
		}
	}
	q.baseline = slices.Insert(q.baseline, i, ids...)
}

// EnqueueNext inserts local tracks immediately after the current track.
func (p *PlayerService) EnqueueNext(ids []string) error {
	return p.command("enqueue next", func() error { return p.enqueue(ids, true) })
}

// EnqueueLast appends tracks to the queue of their source.
func (p *PlayerService) EnqueueLast(ids []string) error {
	return p.command("enqueue last", func() error { return p.enqueue(ids, false) })
}

func (p *PlayerService) enqueue(ids []string, next bool) error {
	source, err := playerSource(ids)
	if err != nil || source == core.SourceNone {
		return err
	}
	if p.source != core.SourceNone && p.source != source {
		return errors.New("local and Spotify tracks cannot share a queue")
	}
	if source == core.SourceSpotify {
		if next {
			return fmt.Errorf("%w: Spotify only supports appending to its queue", spotify.ErrUnsupported)
		}
		return p.enqueueSpotify(ids)
	}
	if p.lib == nil || p.local == nil {
		return errors.New("local playback is unavailable")
	}
	tracks, err := p.localTracks(ids)
	if err != nil || len(tracks) == 0 {
		return err
	}
	q := &p.localQueue
	if q.current() == nil {
		return p.startLocalQueue(tracks, core.PlayRequest{}, false, 0)
	}
	at := len(q.items)
	if next {
		at = q.cursor + 1
	}
	items := q.entries(tracks)
	q.insertBaseline(queueUIDs(items), at)
	q.items = slices.Insert(q.items, at, items...)
	p.localQueueChanged()
	return nil
}

// RemoveFromQueue removes an upcoming entry by its queue UID.
func (p *PlayerService) RemoveFromQueue(uid string) error {
	return p.command("remove from queue", func() error {
		if p.source == core.SourceSpotify {
			return fmt.Errorf("%w: Spotify does not allow removing queue entries", spotify.ErrUnsupported)
		}
		q := &p.localQueue
		if i := q.upcomingIndex(uid); i >= 0 {
			q.items = slices.Delete(q.items, i, i+1)
			q.baseline = slices.DeleteFunc(q.baseline, func(id string) bool { return id == uid })
			p.localQueueChanged()
		}
		return nil
	})
}

// MoveInQueue moves an upcoming entry to a position within the upcoming list.
func (p *PlayerService) MoveInQueue(uid string, toIndex int) error {
	return p.command("move in queue", func() error {
		if p.source == core.SourceSpotify {
			return fmt.Errorf("%w: Spotify does not allow moving queue entries", spotify.ErrUnsupported)
		}
		q := &p.localQueue
		i := q.upcomingIndex(uid)
		if i < 0 {
			return nil
		}
		to := q.cursor + 1 + max(0, min(len(q.items)-q.cursor-2, toIndex))
		if i != to {
			item := q.items[i]
			q.items = slices.Delete(q.items, i, i+1)
			q.baseline = slices.DeleteFunc(q.baseline, func(id string) bool { return id == uid })
			q.insertBaseline([]string{uid}, to)
			q.items = slices.Insert(q.items, to, item)
			p.localQueueChanged()
		}
		return nil
	})
}

// ClearQueue removes all upcoming tracks from the local queue.
func (p *PlayerService) ClearQueue() error {
	return p.command("clear queue", func() error {
		if p.source == core.SourceSpotify {
			return fmt.Errorf("%w: Spotify does not allow clearing its queue", spotify.ErrUnsupported)
		}
		q := &p.localQueue
		if q.cursor+1 < len(q.items) {
			q.items = slices.Delete(q.items, q.cursor+1, len(q.items))
			q.baseline = queueUIDs(q.items)
			p.localQueueChanged()
		}
		return nil
	})
}

func (p *PlayerService) localQueueChanged() {
	p.primeLocal()
	p.changed(true, true)
}
