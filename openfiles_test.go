package main

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestFileOpenerGathersOneSelection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		o := newFileOpener()
		var played [][]string
		go o.run(ctx, 400*time.Millisecond, func(files []string) { played = append(played, files) })
		o.add([]string{"/m/10.mp3"})
		time.Sleep(300 * time.Millisecond)
		o.add([]string{"/m/2.mp3"})
		o.add(nil)
		time.Sleep(time.Second)
		o.add([]string{"/m/b.mp3", "/m/a.mp3"})
		time.Sleep(time.Second)
		synctest.Wait()
		want := [][]string{{"/m/2.mp3", "/m/10.mp3"}, {"/m/b.mp3", "/m/a.mp3"}}
		if !slices.EqualFunc(played, want, slices.Equal) {
			t.Errorf("played %q, want %q", played, want)
		}
	})
}

func TestFileOpenerPlaysAtOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	o := newFileOpener()
	o.add([]string{"/m/early.mp3"}) // before the player exists
	played := make(chan []string)
	go o.run(ctx, 0, func(files []string) { played <- files })
	if got := <-played; !slices.Equal(got, []string{"/m/early.mp3"}) {
		t.Errorf("played %q", got)
	}
}
