//go:build linux && cgo

package output

/*
#cgo LDFLAGS: -lm
#include "eqsink.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/azvyae/flow/internal/audio/eq"
	"github.com/azvyae/flow/internal/core"
)

// EqualizerSink is an equalizer for the sound of another program: a PipeWire
// filter that lives in this process. The streams of the program are led into
// it, and it plays to the chosen device.
//
// When this process ends, whatever the reason, the filter disappears and the
// session manager links the streams to their device again.
//
// When Done is closed, PipeWire is gone and every method fails with
// ErrNoAudioSystem: Close the sink and make a new one.
type EqualizerSink struct {
	c        *C.struct_eq_sink
	notify   *os.File
	name     string // node.name of the filter
	playback C.uint32_t
	quit     chan struct{}
	done     chan struct{}
	freed    chan struct{}

	mu     sync.Mutex
	closed bool
	pid    int
	device string
	moved  map[C.uint32_t]target // the streams led here, and where they went before
	epoch  C.uint32_t            // which run of the session manager knows about them
}

// target is an entry in the session manager's list of stream targets.
type target struct{ kind, value string }

const eqSinkPrefix = "flow.equalizer."

// NewEqualizerSink creates the filter, flat and with nothing attached. It is
// not shown among the devices, by Flow or by the desktop.
func NewEqualizerSink() (*EqualizerSink, error) {
	var fds [2]int
	if err := syscall.Pipe2(fds[:], syscall.O_NONBLOCK|syscall.O_CLOEXEC); err != nil {
		return nil, fmt.Errorf("equalizer: %w", err)
	}
	s := &EqualizerSink{
		name:  fmt.Sprintf("%s%d", eqSinkPrefix, os.Getpid()),
		quit:  make(chan struct{}),
		done:  make(chan struct{}),
		freed: make(chan struct{}),
		moved: map[C.uint32_t]target{},
	}
	playback := s.name + ".output"
	filter, output := C.CString(s.name), C.CString(playback)
	defer C.free(unsafe.Pointer(filter))
	defer C.free(unsafe.Pointer(output))
	var shape C.struct_eq_dsp
	for i, b := range eq.Bands([6]float64{}, 48000) {
		shape.kind[i] = [...]C.int{eq.LowShelf: C.EQD_LOW_SHELF, eq.Peak: C.EQD_PEAK, eq.HighShelf: C.EQD_HIGH_SHELF}[b.Kind]
		shape.freq[i], shape.q[i] = C.double(b.Freq), C.double(b.Q)
	}
	errbuf := (*C.char)(C.calloc(1, 256))
	defer C.free(unsafe.Pointer(errbuf))
	s.c = C.eq_open(C.int(fds[1]), &shape, filter, output, errbuf, 256)
	if s.c == nil {
		syscall.Close(fds[0])
		syscall.Close(fds[1])
		return nil, fmt.Errorf("%w: %s", ErrNoAudioSystem, C.GoString(errbuf))
	}
	s.playback = C.eq_playback_id(s.c)
	s.notify = os.NewFile(uintptr(fds[0]), "equalizer-notes")
	s.epoch = C.eq_metadata_count(s.c)
	go s.listen(fds[1])
	return s, nil
}

func (s *EqualizerSink) usable() error {
	if s.closed {
		return errors.New("equalizer: closed")
	}
	if C.eq_is_gone(s.c) != 0 {
		return fmt.Errorf("equalizer: %w", ErrNoAudioSystem)
	}
	return nil
}

// Done is closed when the connection to PipeWire is lost or Close was
// called.
func (s *EqualizerSink) Done() <-chan struct{} { return s.done }

// Set changes the gains. They glide to their new values.
func (s *EqualizerSink) Set(e core.Equalizer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return err
	}
	var gains [7]C.double
	if e.On {
		for i, b := range eq.Bands(e.Gains, 48000) {
			gains[i] = C.double(b.Gain)
		}
		gains[6] = C.double(eq.Preamp(e.Gains))
	}
	C.eq_set_gains(s.c, &gains[0])
	return nil
}

// Target chooses the device to play to by its node.name, "" to follow the
// system default. While the device is not there the sound goes to the
// default one, and back to it when it returns.
func (s *EqualizerSink) Target(deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return err
	}
	s.device = deviceID
	return s.lead(s.playback, target{"Spa:String", deviceID})
}

// lead tells the session manager where a stream belongs.
func (s *EqualizerSink) lead(id C.uint32_t, to target) error {
	kind, value := C.CString(to.kind), C.CString(to.value)
	defer C.free(unsafe.Pointer(kind))
	defer C.free(unsafe.Pointer(value))
	if res := C.eq_set_target(s.c, id, kind, value); res < 0 {
		return fmt.Errorf("equalizer: cannot move the stream: %w", syscall.Errno(-res))
	}
	return nil
}

// Attach leads all playback streams of a process through the equalizer,
// those it has and those it opens later. They play on while they are moved.
// Only one process is attached at a time.
func (s *EqualizerSink) Attach(pid int) error {
	if pid <= 0 {
		return fmt.Errorf("equalizer: %d is not a process", pid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return err
	}
	if s.pid != 0 && s.pid != pid {
		if err := s.detach(); err != nil {
			return err
		}
	}
	s.pid = pid
	return s.collect()
}

// collect leads the streams of the attached process here that are not yet.
func (s *EqualizerSink) collect() error {
	if s.pid == 0 {
		return nil
	}
	var first error
	streams := s.streams()
	for id := range s.moved {
		if _, ok := streams[id]; !ok {
			delete(s.moved, id) // it ended
		}
	}
	for id, st := range streams {
		if _, ok := s.moved[id]; ok || (int(st.sec_pid) != s.pid && int(st.app_pid) != s.pid) {
			continue
		}
		if C.GoString(&st.target[0]) == s.name {
			s.moved[id] = target{}
			continue
		}
		before := target{C.GoString(&st._type[0]), C.GoString(&st.target[0])}
		if strings.HasPrefix(before.value, eqSinkPrefix) {
			before = target{} // left behind by a Flow that crashed
		}
		if err := s.lead(id, target{"Spa:String", s.name}); err != nil {
			first = errors.Join(first, err)
			continue
		}
		s.moved[id] = before
	}
	return first
}

func (s *EqualizerSink) streams() map[C.uint32_t]*C.struct_eq_stream_info {
	list := make([]C.struct_eq_stream_info, C.EQ_MAX_STREAMS)
	n := int(C.eq_streams(s.c, &list[0]))
	out := make(map[C.uint32_t]*C.struct_eq_stream_info, n)
	for i := range list[:n] {
		out[list[i].id] = &list[i]
	}
	return out
}

// Detach sends the streams back to where they played before.
func (s *EqualizerSink) Detach() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return err
	}
	return s.detach()
}

func (s *EqualizerSink) detach() error {
	s.pid = 0
	var first error
	streams := s.streams()
	for id, before := range s.moved {
		// Somebody else may have moved the stream meanwhile: leave it there.
		if st, ok := streams[id]; ok && C.GoString(&st.target[0]) == s.name {
			if err := s.lead(id, before); err != nil {
				first = errors.Join(first, err)
			}
		}
	}
	clear(s.moved)
	return first
}

// Close detaches and removes the filter.
func (s *EqualizerSink) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	var err error
	if C.eq_is_gone(s.c) == 0 {
		err = s.detach()
	}
	s.closed = true
	s.mu.Unlock()
	close(s.quit)
	s.notify.Close() // ends listen
	<-s.freed
	return err
}

// listen waits for the notes the PipeWire thread writes when streams come
// and go.
func (s *EqualizerSink) listen(writeFD int) {
	buf := make([]byte, 256)
	defer close(s.freed)
	lost := false
	defer func() {
		if !lost {
			close(s.done)
		}
		<-s.quit
		// Methods hold the lock while they use the connection, and closed is
		// set by now.
		s.mu.Lock()
		defer s.mu.Unlock()
		C.eq_close(s.c)
		syscall.Close(writeFD)
	}()
	for {
		if _, err := s.notify.Read(buf); err != nil {
			return
		}
		s.mu.Lock()
		switch {
		case s.closed || lost:
		case C.eq_is_gone(s.c) != 0:
			lost = true
			close(s.done)
		default:
			if n := C.eq_metadata_count(s.c); n != s.epoch {
				// The session manager was restarted and has forgotten
				// where everything belongs.
				s.epoch = n
				clear(s.moved)
				if s.device != "" {
					s.lead(s.playback, target{"Spa:String", s.device})
				}
			}
			s.collect()
		}
		s.mu.Unlock()
	}
}
