package spotify

import "sync"

// feed hands "something changed" to one reader. Changes that pile up while
// the reader is busy are merged, so the reader always gets the latest
// picture and whoever reports a change is never held up.
type feed struct {
	mu      sync.Mutex
	pending PlayerEvent
	notify  chan struct{}
	events  chan PlayerEvent
	stop    chan struct{}
	once    sync.Once
}

func newFeed() *feed {
	f := &feed{notify: make(chan struct{}, 1), events: make(chan PlayerEvent), stop: make(chan struct{})}
	go f.pump()
	return f
}

func (f *feed) close() { f.once.Do(func() { close(f.stop) }) }

func (f *feed) changed(state, queue bool) {
	f.mu.Lock()
	f.pending.State = f.pending.State || state
	f.pending.Queue = f.pending.Queue || queue
	f.mu.Unlock()
	select {
	case f.notify <- struct{}{}:
	default:
	}
}

func (f *feed) pump() {
	defer close(f.events)
	for {
		select {
		case <-f.notify:
		case <-f.stop:
			return
		}
		f.mu.Lock()
		ev := f.pending
		f.pending = PlayerEvent{}
		f.mu.Unlock()
		if !ev.State && !ev.Queue {
			continue
		}
		select {
		case f.events <- ev:
		case <-f.stop:
			return
		}
	}
}
