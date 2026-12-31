package desktop

import (
	"slices"
	"testing"
)

func TestOpenMethodChecksItsArguments(t *testing.T) {
	var got []Launch
	a := activation{func(l Launch) { got = append(got, l) }}
	odd := "/music/\xff.flac"
	if err := a.Open([][]byte{[]byte(odd)}, "token"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !slices.Equal(got[0].Files, []string{odd}) || got[0].Token != "token" {
		t.Fatalf("opened %+v", got)
	}
	if a.Open([][]byte{[]byte("relative.flac")}, "") == nil || a.Open(nil, "a b") == nil {
		t.Error("invalid arguments were accepted")
	}
	if len(got) != 1 {
		t.Errorf("invalid arguments were passed on: %+v", got[1:])
	}
}
