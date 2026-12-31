//go:build windows

package mediakeys

import (
	"errors"
	"fmt"
	"log/slog"
	"time"
	"unsafe"

	"github.com/azvyae/swara/internal/core"
)

// System Media Transport Controls: the media keys, the volume flyout and the
// quick settings media card of Windows 10 and 11.
// https://learn.microsoft.com/uwp/api/windows.media.systemmediatransportcontrols

var errNoWindow = errors.New("mediakeys: a window handle is required on Windows")

// Method numbers (see winrt_windows.go for how they are counted).
const (
	// ISystemMediaTransportControlsInterop
	interopGetForWindow = 6
	// ISystemMediaTransportControls
	smtcPutPlaybackStatus    = 7
	smtcGetDisplayUpdater    = 8
	smtcPutIsEnabled         = 11
	smtcPutIsPlayEnabled     = 13
	smtcPutIsStopEnabled     = 15
	smtcPutIsPauseEnabled    = 17
	smtcPutIsPreviousEnabled = 25
	smtcPutIsNextEnabled     = 27
	smtcAddButtonPressed     = 32
	smtcRemoveButtonPressed  = 33
	// ISystemMediaTransportControls2
	smtc2UpdateTimelineProperties              = 12
	smtc2AddPlaybackPositionChangeRequested    = 13
	smtc2RemovePlaybackPositionChangeRequested = 14
	// ISystemMediaTransportControlsDisplayUpdater
	updaterPutType            = 7
	updaterPutThumbnail       = 11
	updaterGetMusicProperties = 12
	updaterClearAll           = 16
	updaterUpdate             = 17
	// IMusicDisplayProperties
	musicPutTitle       = 7
	musicPutAlbumArtist = 9
	musicPutArtist      = 11
	// IMusicDisplayProperties2
	music2PutAlbumTitle  = 7
	music2PutTrackNumber = 9
	// ISystemMediaTransportControlsTimelineProperties
	timelinePutStartTime   = 7
	timelinePutEndTime     = 9
	timelinePutMinSeekTime = 11
	timelinePutMaxSeekTime = 13
	timelinePutPosition    = 15
	// Event arguments: one property each
	argsGet = 6
	// IRandomAccessStreamReferenceStatics
	streamRefCreateFromFile = 6
	streamRefCreateFromUri  = 7
	// IStorageFileStatics, IUriRuntimeClassFactory
	storageGetFileFromPathAsync = 6
	uriCreateUri                = 6
	// IAsyncInfo, IAsyncOperation<T>
	asyncGetStatus  = 7
	asyncCancel     = 9
	asyncClose      = 10
	asyncGetResults = 8
)

// Enumeration values from windows.media.idl.
const (
	playbackClosed   = 0
	playbackChanging = 1
	playbackStopped  = 2
	playbackPlaying  = 3
	playbackPaused   = 4

	mediaTypeMusic = 1

	buttonPlay     = 0
	buttonPause    = 1
	buttonStop     = 2
	buttonNext     = 6
	buttonPrevious = 7

	asyncStarted   = 0
	asyncCompleted = 1
)

// ticksPerMs converts milliseconds to TimeSpan units of 100 ns.
const ticksPerMs = 10_000

// New ties the player to Windows' media controls through the window in
// Options.WindowHandle.
func New(opts Options) (Session, error) {
	// WinRT is initialised per thread, so the session keeps its own.
	return newSession(opts, true, func(emit func(Command)) (backend, error) {
		return openSMTC(opts, emit)
	})
}

type smtc struct {
	opts Options
	log  *slog.Logger

	initialized bool       // RoInitialize succeeded on this thread and must be undone
	controls    *comObject // ISystemMediaTransportControls
	controls2   *comObject // ISystemMediaTransportControls2, nil before Windows 10
	updater     *comObject // ISystemMediaTransportControlsDisplayUpdater
	music       *comObject // IMusicDisplayProperties
	music2      *comObject // IMusicDisplayProperties2, nil before Windows 10

	buttons, seeks         *delegate
	buttonToken, seekToken int64

	shown *view
}

func openSMTC(opts Options, emit func(Command)) (b backend, err error) {
	if opts.WindowHandle == 0 {
		return nil, errNoWindow
	}
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	if err := combase.Load(); err != nil {
		return nil, fmt.Errorf("mediakeys: %w", err)
	}
	for _, p := range []interface{ Find() error }{procRoInitialize, procRoUninitialize, procRoGetActivationFactory, procRoActivateInstance, procWindowsCreateString, procWindowsDeleteString} {
		if err := p.Find(); err != nil {
			return nil, fmt.Errorf("mediakeys: this Windows has no media controls: %w", err)
		}
	}

	s := &smtc{opts: opts, log: log}
	defer func() {
		if err != nil {
			s.close()
		}
	}()

	hr, _, _ := procRoInitialize.Call(roInitMultiThreaded)
	switch uint32(hr) {
	case sOK, sFalse:
		s.initialized = true
	case rpcEChangedMode:
		// The thread already runs COM in another mode; that works too.
	default:
		return nil, fmt.Errorf("mediakeys: RoInitialize: %w", check(hr))
	}

	interop, err := activationFactory("Windows.Media.SystemMediaTransportControls", iidSMTCInterop)
	if err != nil {
		return nil, fmt.Errorf("mediakeys: %w", err)
	}
	defer interop.release()
	id := guid(iidSMTC)
	if err := check(interop.call(interopGetForWindow, opts.WindowHandle, uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&s.controls)))); err != nil {
		return nil, fmt.Errorf("mediakeys: GetForWindow: %w", err)
	}
	if err := check(s.controls.call(smtcGetDisplayUpdater, uintptr(unsafe.Pointer(&s.updater)))); err != nil {
		return nil, fmt.Errorf("mediakeys: DisplayUpdater: %w", err)
	}
	if err := check(s.updater.call(updaterPutType, mediaTypeMusic)); err != nil {
		return nil, fmt.Errorf("mediakeys: set media type: %w", err)
	}
	if err := check(s.updater.call(updaterGetMusicProperties, uintptr(unsafe.Pointer(&s.music)))); err != nil {
		return nil, fmt.Errorf("mediakeys: MusicProperties: %w", err)
	}
	// Album title, timeline and seeking arrived with Windows 10; do without on 8.1.
	s.music2, _ = s.music.query(iidMusicProperties2)
	s.controls2, _ = s.controls.query(iidSMTC2)

	s.buttons = newDelegate(buttonHandlerIID(), func(args *comObject) {
		var button int32
		if check(args.call(argsGet, uintptr(unsafe.Pointer(&button)))) != nil {
			return
		}
		switch button {
		case buttonPlay:
			emit(Command{Kind: CmdPlay})
		case buttonPause:
			emit(Command{Kind: CmdPause})
		case buttonStop:
			emit(Command{Kind: CmdStop})
		case buttonNext:
			emit(Command{Kind: CmdNext})
		case buttonPrevious:
			emit(Command{Kind: CmdPrevious})
		}
	})
	if err := check(s.controls.call(smtcAddButtonPressed, uintptr(unsafe.Pointer(s.buttons)), uintptr(unsafe.Pointer(&s.buttonToken)))); err != nil {
		return nil, fmt.Errorf("mediakeys: ButtonPressed: %w", err)
	}
	if s.controls2 != nil {
		s.seeks = newDelegate(positionHandlerIID(), func(args *comObject) {
			var ticks int64
			if check(args.call(argsGet, uintptr(unsafe.Pointer(&ticks)))) != nil || ticks < 0 {
				return
			}
			emit(Command{Kind: CmdSeekTo, PositionMs: ticks / ticksPerMs})
		})
		if err := check(s.controls2.call(smtc2AddPlaybackPositionChangeRequested, uintptr(unsafe.Pointer(s.seeks)), uintptr(unsafe.Pointer(&s.seekToken)))); err != nil {
			log.Debug("mediakeys: seeking from the media controls is not available", "error", err)
			s.seeks.release()
			s.seeks = nil
		}
	}

	for _, method := range []int{smtcPutIsPlayEnabled, smtcPutIsPauseEnabled, smtcPutIsStopEnabled, smtcPutIsEnabled} {
		if err := check(s.controls.call(method, 1)); err != nil {
			return nil, fmt.Errorf("mediakeys: enable controls: %w", err)
		}
	}
	return s, nil
}

func (s *smtc) apply(v *view) {
	prev := s.shown
	if prev == nil {
		prev = &view{}
	}
	first := s.shown == nil

	if first || prev.status != v.status || prev.hasTrack != v.hasTrack {
		status := uintptr(playbackStopped)
		switch {
		case !v.hasTrack:
			status = playbackClosed
		case v.status == core.StatusPlaying:
			status = playbackPlaying
		case v.status == core.StatusPaused:
			status = playbackPaused
		case v.status == core.StatusBuffering:
			status = playbackChanging
		}
		s.warn("PlaybackStatus", s.controls.call(smtcPutPlaybackStatus, status))
	}
	if first || prev.canNext != v.canNext {
		s.warn("IsNextEnabled", s.controls.call(smtcPutIsNextEnabled, boolArg(v.canNext)))
	}
	if first || prev.canPrevious != v.canPrevious {
		s.warn("IsPreviousEnabled", s.controls.call(smtcPutIsPreviousEnabled, boolArg(v.canPrevious)))
	}
	if first || !prev.sameTrack(v) {
		s.showTrack(v)
	}
	if s.controls2 != nil && (first || !prev.sameTrack(v) || prev.status != v.status || prev.canSeek != v.canSeek ||
		prev.positionMs != v.positionMs || prev.positionAt != v.positionAt) {
		s.showTimeline(v)
	}
	shown := *v
	s.shown = &shown
}

func (s *smtc) warn(what string, hr uintptr) {
	if err := check(hr); err != nil {
		s.log.Debug("mediakeys: media controls refused an update", "what", what, "error", err)
	}
}

func (s *smtc) putString(obj *comObject, method int, what, value string) {
	if obj == nil {
		return
	}
	h, err := newHString(value)
	if err != nil {
		s.log.Debug("mediakeys: string", "what", what, "error", err)
		return
	}
	defer h.free()
	s.warn(what, obj.call(method, uintptr(h)))
}

func (s *smtc) showTrack(v *view) {
	if !v.hasTrack {
		s.warn("ClearAll", s.updater.call(updaterClearAll))
		// ClearAll also forgets the media type, and Update needs one.
		s.warn("Type", s.updater.call(updaterPutType, mediaTypeMusic))
		s.warn("Update", s.updater.call(updaterUpdate))
		return
	}
	artist := ""
	for i, a := range v.artists {
		if i > 0 {
			artist += ", "
		}
		artist += a
	}
	s.putString(s.music, musicPutTitle, "Title", v.title)
	s.putString(s.music, musicPutArtist, "Artist", artist)
	s.putString(s.music, musicPutAlbumArtist, "AlbumArtist", v.albumArtist)
	s.putString(s.music2, music2PutAlbumTitle, "AlbumTitle", v.album)
	if s.music2 != nil {
		s.warn("TrackNumber", s.music2.call(music2PutTrackNumber, uintptr(uint32(max(v.trackNumber, 0)))))
	}
	thumbnail := s.thumbnail(v.artworkURL)
	s.warn("Thumbnail", s.updater.call(updaterPutThumbnail, uintptr(unsafe.Pointer(thumbnail))))
	thumbnail.release()
	s.warn("Update", s.updater.call(updaterUpdate))
}

// showTimeline publishes length and position. Windows moves the position
// forward by itself while the status is "playing", so this is only needed
// when something changes.
func (s *smtc) showTimeline(v *view) {
	timeline, err := activate("Windows.Media.SystemMediaTransportControlsTimelineProperties", iidTimelineProperties)
	if err != nil {
		s.log.Debug("mediakeys: timeline", "error", err)
		return
	}
	defer timeline.release()
	end := v.durationMs * ticksPerMs
	seekEnd := end
	if !v.canSeek {
		seekEnd = 0
	}
	position := v.position(time.Now()) * ticksPerMs
	for _, put := range []struct {
		method int
		value  int64
	}{
		{timelinePutStartTime, 0},
		{timelinePutEndTime, end},
		{timelinePutMinSeekTime, 0},
		{timelinePutMaxSeekTime, seekEnd},
		{timelinePutPosition, position},
	} {
		s.warn("timeline", timeline.call(put.method, wide64(put.value)...))
	}
	s.warn("UpdateTimelineProperties", s.controls2.call(smtc2UpdateTimelineProperties, uintptr(unsafe.Pointer(timeline))))
}

// thumbnail makes a stream reference for the artwork: from a file on disk,
// or from a web address Windows loads itself. Nil means "no picture".
func (s *smtc) thumbnail(artworkURL string) *comObject {
	file, remote := artwork(s.opts, artworkURL)
	if file == "" && remote == "" {
		return nil
	}
	statics, err := activationFactory("Windows.Storage.Streams.RandomAccessStreamReference", iidStreamReferenceStatics)
	if err != nil {
		s.log.Debug("mediakeys: thumbnail", "error", err)
		return nil
	}
	defer statics.release()

	var source *comObject
	method := streamRefCreateFromFile
	if file != "" {
		source, err = storageFile(file)
	} else {
		method = streamRefCreateFromUri
		source, err = newURI(remote)
	}
	if err != nil {
		s.log.Debug("mediakeys: thumbnail", "error", err)
		return nil
	}
	defer source.release()
	var ref *comObject
	if err := check(statics.call(method, uintptr(unsafe.Pointer(source)), uintptr(unsafe.Pointer(&ref)))); err != nil {
		s.log.Debug("mediakeys: thumbnail", "error", err)
		return nil
	}
	return ref
}

func newURI(address string) (*comObject, error) {
	factory, err := activationFactory("Windows.Foundation.Uri", iidUriFactory)
	if err != nil {
		return nil, err
	}
	defer factory.release()
	h, err := newHString(address)
	if err != nil {
		return nil, err
	}
	defer h.free()
	var uri *comObject
	if err := check(factory.call(uriCreateUri, uintptr(h), uintptr(unsafe.Pointer(&uri)))); err != nil {
		return nil, err
	}
	return uri, nil
}

// storageFile opens a file the WinRT way (StorageFile.GetFileFromPathAsync)
// and waits for the result. Opening a local file takes a few milliseconds;
// the wait gives up after two seconds so a dead network drive cannot stall
// the session.
func storageFile(path string) (*comObject, error) {
	statics, err := activationFactory("Windows.Storage.StorageFile", iidStorageFileStatics)
	if err != nil {
		return nil, err
	}
	defer statics.release()
	h, err := newHString(path)
	if err != nil {
		return nil, err
	}
	defer h.free()
	var operation *comObject // IAsyncOperation<StorageFile>
	if err := check(statics.call(storageGetFileFromPathAsync, uintptr(h), uintptr(unsafe.Pointer(&operation)))); err != nil {
		return nil, err
	}
	defer operation.release()
	info, err := operation.query(iidAsyncInfo)
	if err != nil {
		return nil, err
	}
	defer info.release()
	defer info.call(asyncClose)

	deadline := time.Now().Add(2 * time.Second)
	status := int32(asyncStarted)
	for {
		if err := check(info.call(asyncGetStatus, uintptr(unsafe.Pointer(&status)))); err != nil {
			return nil, err
		}
		if status != asyncStarted {
			break
		}
		if time.Now().After(deadline) {
			info.call(asyncCancel)
			return nil, fmt.Errorf("opening %s took too long", path)
		}
		time.Sleep(2 * time.Millisecond)
	}
	if status != asyncCompleted {
		return nil, fmt.Errorf("cannot open %s (status %d)", path, status)
	}
	var file *comObject
	if err := check(operation.call(asyncGetResults, uintptr(unsafe.Pointer(&file)))); err != nil {
		return nil, err
	}
	return file, nil
}

func (s *smtc) close() error {
	if s.controls != nil {
		if s.buttons != nil && s.buttonToken != 0 {
			s.controls.call(smtcRemoveButtonPressed, wide64(s.buttonToken)...)
		}
		if s.controls2 != nil && s.seeks != nil && s.seekToken != 0 {
			s.controls2.call(smtc2RemovePlaybackPositionChangeRequested, wide64(s.seekToken)...)
		}
		s.controls.call(smtcPutPlaybackStatus, playbackClosed)
		if s.updater != nil {
			s.updater.call(updaterClearAll)
		}
		s.controls.call(smtcPutIsEnabled, 0)
	}
	if s.buttons != nil {
		s.buttons.release()
	}
	if s.seeks != nil {
		s.seeks.release()
	}
	for _, obj := range []*comObject{s.music2, s.music, s.updater, s.controls2, s.controls} {
		obj.release()
	}
	s.music2, s.music, s.updater, s.controls2, s.controls = nil, nil, nil, nil, nil
	if s.initialized {
		procRoUninitialize.Call()
		s.initialized = false
	}
	return nil
}
