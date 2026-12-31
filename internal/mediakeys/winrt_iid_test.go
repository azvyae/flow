package mediakeys

import "testing"

func TestParameterizedIID(t *testing.T) {
	// The method, checked against IDs Microsoft publishes in the Windows SDK
	// headers (windows.foundation.h, windows.foundation.collections.h).
	for signature, want := range map[string]string{
		"pinterface({9fc2b0bb-e446-44e2-aa61-9cab8f636af2};b1)":     "cdb5efb3-5788-509d-9be1-71ccb8a3362a", // IAsyncOperation<boolean>
		"pinterface({913337e9-11a1-4345-a3a2-4e7f956e222d};string)": "98b9acc1-4b56-532e-ac73-03d5291cca90", // IVector<HSTRING>
	} {
		if got := parameterizedIID(signature).String(); got != want {
			t.Errorf("%s = %s, want %s", signature, got, want)
		}
	}
	// The two delegates Swara implements, as listed in Windows.Media.h of
	// the Windows SDK (10.0.26100.0).
	if got, want := buttonHandlerIID().String(), "0557e996-7b23-5bae-aa81-ea0d671143a4"; got != want {
		t.Errorf("button handler = %s, want %s", got, want)
	}
	if got, want := positionHandlerIID().String(), "44e34f15-bdc0-50a7-ace4-39e91fb753f1"; got != want {
		t.Errorf("position handler = %s, want %s", got, want)
	}
}

func TestInterfaceIDsAreWellFormed(t *testing.T) {
	for _, s := range []string{
		iidUnknown, iidAgileObject, iidAsyncInfo, iidSMTCInterop, iidSMTC, iidSMTC2, iidMusicProperties2,
		iidTimelineProperties, iidButtonPressedArgs, iidPositionChangeArgs, iidStreamReferenceStatics,
		iidStorageFileStatics, iidUriFactory,
	} {
		if got := parseIID(s).String(); got != s {
			t.Errorf("%s reads back as %s", s, got)
		}
	}
}
