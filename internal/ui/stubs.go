package ui

import (
	"image"

	"github.com/azvyae/flow/internal/core"
)

func (u *UI) openSettings(tab string)                                     {}
func (u *UI) newPlaylist(ids []string)                                    {}
func (u *UI) playlistMenu(p core.Playlist)                                {}
func (u *UI) openOutput(r image.Rectangle)                                {}
func (u *UI) openSignal(r image.Rectangle)                                {}
func (u *UI) spotifyMark(gtx C, id string, r image.Rectangle, url string) {}
func (u *UI) trackMenu(tracks []core.Track, from string)                  {}
func (u *UI) albumMenu(a core.Album)                                      {}
