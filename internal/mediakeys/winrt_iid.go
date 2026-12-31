package mediakeys

import (
	"crypto/sha1"
	"encoding/hex"
	"strings"
)

// The interface IDs the Windows backend depends on live here, in a file that
// is built everywhere, so that the test run on any system checks them.

// iid is an interface ID in the byte order it is written in
// ("99fa3ff4-1742-…" starts with 0x99, 0xfa, 0x3f, 0xf4).
type iid [16]byte

func (i iid) String() string {
	h := hex.EncodeToString(i[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// parseIID reads "xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx". It panics on a
// malformed constant, which a test catches before any release does.
func parseIID(s string) iid {
	var out iid
	b, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	if err != nil || len(b) != len(out) {
		panic("mediakeys: bad interface ID " + s)
	}
	copy(out[:], b)
	return out
}

// Interface IDs from the Windows SDK (windows.media.idl, windows.storage.idl,
// windows.storage.streams.idl, windows.foundation.idl, asyncinfo.idl and
// systemmediatransportcontrolsinterop.idl).
const (
	iidUnknown                = "00000000-0000-0000-c000-000000000046"
	iidAgileObject            = "94ea2b94-e9cc-49e0-c0ff-ee64ca8f5b90"
	iidAsyncInfo              = "00000036-0000-0000-c000-000000000046"
	iidSMTCInterop            = "ddb0472d-c911-4a1f-86d9-dc3d71a95f5a" // ISystemMediaTransportControlsInterop
	iidSMTC                   = "99fa3ff4-1742-42a6-902e-087d41f965ec" // ISystemMediaTransportControls
	iidSMTC2                  = "ea98d2f6-7f3c-4af2-a586-72889808efb1" // ISystemMediaTransportControls2
	iidMusicProperties2       = "00368462-97d3-44b9-b00f-008afcefaf18" // IMusicDisplayProperties2
	iidTimelineProperties     = "5125316a-c3a2-475b-8507-93534dc88f15" // ISystemMediaTransportControlsTimelineProperties
	iidButtonPressedArgs      = "b7f47116-a56f-4dc8-9e11-92031f4a87c2" // ISystemMediaTransportControlsButtonPressedEventArgs
	iidPositionChangeArgs     = "b4493f88-eb28-4961-9c14-335e44f3e125" // IPlaybackPositionChangeRequestedEventArgs
	iidStreamReferenceStatics = "857309dc-3fbf-4e7d-986f-ef3b1a07a964" // IRandomAccessStreamReferenceStatics
	iidStorageFileStatics     = "5984c710-daf2-43c8-8bb4-a4d3eacfd03f" // IStorageFileStatics
	iidUriFactory             = "44a9796f-723e-4fdf-a218-033e75b0c084" // IUriRuntimeClassFactory
)

// winrtNamespace is the namespace WinRT derives the IDs of generic
// interfaces from: 11f47ad5-7b73-42c0-abae-878b1e16adee.
var winrtNamespace = parseIID("11f47ad5-7b73-42c0-abae-878b1e16adee")

// parameterizedIID computes the ID of one instance of a generic WinRT
// interface, such as TypedEventHandler<Sender, Args>. WinRT defines it as a
// version 5 UUID (SHA-1) of the type's signature in that namespace. The SDK
// headers carry the same values precomputed; computing them here means the
// test can prove the method against IDs published by Microsoft.
func parameterizedIID(signature string) iid {
	h := sha1.New()
	h.Write(winrtNamespace[:])
	h.Write([]byte(signature))
	var out iid
	copy(out[:], h.Sum(nil))
	out[6] = out[6]&0x0f | 0x50 // version 5
	out[8] = out[8]&0x3f | 0x80 // RFC 4122 variant
	return out
}

// smtcHandlerIID is the ID of
// TypedEventHandler<SystemMediaTransportControls, args>, the delegate type of
// the media controls' events. argsClass is the runtime class of the event's
// arguments and argsIID the ID of its default interface.
func smtcHandlerIID(argsClass, argsIID string) iid {
	const (
		typedEventHandler = "{9de1c534-6ae1-11e0-84e1-18a905bcc53f}"
		sender            = "rc(Windows.Media.SystemMediaTransportControls;{" + iidSMTC + "})"
	)
	return parameterizedIID("pinterface(" + typedEventHandler + ";" + sender + ";rc(" + argsClass + ";{" + argsIID + "}))")
}

func buttonHandlerIID() iid {
	return smtcHandlerIID("Windows.Media.SystemMediaTransportControlsButtonPressedEventArgs", iidButtonPressedArgs)
}

func positionHandlerIID() iid {
	return smtcHandlerIID("Windows.Media.PlaybackPositionChangeRequestedEventArgs", iidPositionChangeArgs)
}
