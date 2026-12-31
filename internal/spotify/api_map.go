package spotify

import (
	"fmt"
	"strings"
	"time"

	"github.com/azvyae/swara/internal/core"
)

// artworkTarget is the width Swara prefers for Spotify images: wide enough
// for the largest place artwork is shown, without asking for more.
const artworkTarget = 640

// LikedSongsURI is the context Swara uses for the user's Liked Songs. It is
// Swara's own name for that list (core.PlayRequest), not a URI that
// Spotify's public interfaces accept as a context.
const LikedSongsURI = "spotify:collection"

// URIKind is the type part of a Spotify URI.
type URIKind string

// The kinds of Spotify URI Swara handles.
const (
	KindTrack    URIKind = "track"
	KindAlbum    URIKind = "album"
	KindArtist   URIKind = "artist"
	KindPlaylist URIKind = "playlist"
	KindEpisode  URIKind = "episode"
	KindShow     URIKind = "show"
)

// ParseURI splits "spotify:<kind>:<id>". It accepts only the plain form with
// a base-62 ID, so a value from the interface can go into a request path.
func ParseURI(uri string) (kind URIKind, id string, err error) {
	parts := strings.Split(uri, ":")
	if len(parts) != 3 || parts[0] != "spotify" || !isBase62(parts[2]) {
		return "", "", fmt.Errorf("%w: %q", ErrInvalidURI, uri)
	}
	switch k := URIKind(parts[1]); k {
	case KindTrack, KindAlbum, KindArtist, KindPlaylist, KindEpisode, KindShow:
		return k, parts[2], nil
	}
	return "", "", fmt.Errorf("%w: %q", ErrInvalidURI, uri)
}

func isBase62(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

// idOf returns the Spotify ID for a request path from a URI of the wanted
// kind, or from a bare ID.
func idOf(s string, want URIKind) (string, error) {
	if !strings.HasPrefix(s, "spotify:") {
		if isBase62(s) {
			return s, nil
		}
		return "", fmt.Errorf("%w: %q", ErrInvalidURI, s)
	}
	kind, id, err := ParseURI(s)
	if err != nil {
		return "", err
	}
	if kind != want {
		return "", fmt.Errorf("%w: %q is not a %s", ErrInvalidURI, s, want)
	}
	return id, nil
}

// OpenURL returns the open.spotify.com link for a Spotify URI, the link
// back to Spotify that every shown item must carry. It is "" for URIs that
// have no page, such as local files inside a Spotify playlist.
func OpenURL(uri string) string {
	kind, id, err := ParseURI(uri)
	if err != nil {
		return ""
	}
	return "https://open.spotify.com/" + string(kind) + "/" + id
}

// externalURL prefers the link Spotify sent and derives it otherwise.
func externalURL(urls apiExternalURLs, uri string) string {
	if strings.HasPrefix(urls.Spotify, "https://") {
		return urls.Spotify
	}
	return OpenURL(uri)
}

// pickImage returns the image whose width is closest to target; when two
// are equally close, the larger. Spotify lists images widest first, so an
// entry without a size is ranked by its position.
func pickImage(imgs []apiImage, target int) string {
	best, bestDist, bestWidth := "", -1, 0
	for _, im := range imgs {
		if im.URL == "" {
			continue
		}
		if im.Width == nil || *im.Width <= 0 {
			if best == "" {
				best = im.URL
			}
			continue
		}
		d := *im.Width - target
		if d < 0 {
			d = -d
		}
		if bestDist < 0 || d < bestDist || (d == bestDist && *im.Width > bestWidth) {
			best, bestDist, bestWidth = im.URL, d, *im.Width
		}
	}
	return best
}

// parseAdded converts Spotify's ISO 8601 UTC timestamp to Unix ms, 0 when
// absent or unreadable.
func parseAdded(s string) int64 {
	if s == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// yearOf reads the year from a release date of any precision.
func yearOf(releaseDate string) int {
	if len(releaseDate) < 4 {
		return 0
	}
	y := 0
	for i := 0; i < 4; i++ {
		c := releaseDate[i]
		if c < '0' || c > '9' {
			return 0
		}
		y = y*10 + int(c-'0')
	}
	return y
}

func mapArtistRefs(as []apiArtist) []core.ArtistRef {
	out := make([]core.ArtistRef, 0, len(as))
	for _, a := range as {
		out = append(out, core.ArtistRef{ID: a.URI, Name: a.Name})
	}
	return out
}

func joinArtistNames(as []apiArtist) string {
	names := make([]string, 0, len(as))
	for _, a := range as {
		names = append(names, a.Name)
	}
	return strings.Join(names, ", ")
}

// mapTrack turns a Web API track (or episode) into a core.Track. album is
// used when the track itself carries none, as in an album's own track list.
// Metadata is passed through exactly as Spotify sent it.
func mapTrack(t *apiTrack, album *apiAlbum, addedAt string) core.Track {
	out := core.Track{
		ID:          t.URI,
		Source:      core.SourceSpotify,
		Title:       t.Name,
		Artists:     mapArtistRefs(t.Artists),
		DurationMs:  t.DurationMs,
		TrackNumber: t.TrackNumber,
		DiscNumber:  t.DiscNumber,
		Explicit:    t.Explicit,
		ExternalURL: externalURL(t.ExternalURLs, t.URI),
		Playable:    true,
		AddedAt:     parseAdded(addedAt),
	}
	if t.Album != nil {
		album = t.Album
	}
	switch {
	case album != nil:
		out.Album = core.AlbumRef{ID: album.URI, Title: album.Name}
		out.AlbumArtist = joinArtistNames(album.Artists)
		out.Year = yearOf(album.ReleaseDate)
		out.ArtworkURL = pickImage(album.Images, artworkTarget)
	case t.Show != nil:
		// An episode: its show stands where the album would.
		out.Album = core.AlbumRef{ID: t.Show.URI, Title: t.Show.Name}
		out.ArtworkURL = pickImage(t.Show.Images, artworkTarget)
	}
	if out.ArtworkURL == "" {
		out.ArtworkURL = pickImage(t.Images, artworkTarget)
	}
	// A track is unplayable when Spotify says so, when a restriction applies
	// (market, subscription, explicit filter), or when it is one of the
	// user's own files that only the Spotify app on their computer can play.
	if t.IsPlayable != nil && !*t.IsPlayable {
		out.Playable = false
	}
	if t.Restrictions != nil && t.Restrictions.Reason != "" {
		out.Playable = false
	}
	if t.IsLocal || strings.HasPrefix(t.URI, "spotify:local:") {
		out.Playable = false
		out.ExternalURL = ""
	}
	return out
}

// unavailableTrack stands in for a playlist row Spotify returned as null
// (content that is gone). The row is kept so positions and offsets stay
// those of the playlist; it has a unique ID and cannot be played.
func unavailableTrack(listID string, position int) core.Track {
	return core.Track{
		ID:       fmt.Sprintf("spotify:unavailable:%s:%d", listID, position),
		Source:   core.SourceSpotify,
		Artists:  []core.ArtistRef{},
		Playable: false,
	}
}

func mapAlbum(a *apiAlbum, addedAt string) core.Album {
	return core.Album{
		ID:          a.URI,
		Source:      core.SourceSpotify,
		Title:       a.Name,
		Artists:     mapArtistRefs(a.Artists),
		Year:        yearOf(a.ReleaseDate),
		TrackCount:  a.TotalTracks,
		ArtworkURL:  pickImage(a.Images, artworkTarget),
		ExternalURL: externalURL(a.ExternalURLs, a.URI),
		AddedAt:     parseAdded(addedAt),
		Tracks:      []core.Track{},
	}
}

func mapArtist(a *apiArtist) core.Artist {
	return core.Artist{
		ID:          a.URI,
		Source:      core.SourceSpotify,
		Name:        a.Name,
		ArtworkURL:  pickImage(a.Images, artworkTarget),
		ExternalURL: externalURL(a.ExternalURLs, a.URI),
		Albums:      []core.Album{},
	}
}

func mapPlaylist(p *apiPlaylist) core.Playlist {
	out := core.Playlist{
		ID:          p.URI,
		Source:      core.SourceSpotify,
		Name:        p.Name,
		Owner:       p.Owner.ID,
		ArtworkURL:  pickImage(p.Images, artworkTarget),
		ExternalURL: externalURL(p.ExternalURLs, p.URI),
		// Swara asks for no playlist-modify scope, so no Spotify playlist
		// can be edited from it.
		Editable: false,
		Tracks:   []core.Track{},
	}
	if p.Description != nil {
		out.Description = *p.Description
	}
	if p.Owner.DisplayName != nil && *p.Owner.DisplayName != "" {
		out.Owner = *p.Owner.DisplayName
	}
	if rows := p.rows(); rows != nil {
		out.TrackCount = rows.Total
	}
	return out
}

// mapPlaylistRows maps playlist rows one to one, so that row i of the
// answer is position firstPosition+i of the playlist.
func mapPlaylistRows(listID string, rows []*apiPlaylistItem, firstPosition int) []core.Track {
	out := make([]core.Track, 0, len(rows))
	for i, row := range rows {
		t := row.track()
		if t == nil || t.URI == "" {
			out = append(out, unavailableTrack(listID, firstPosition+i))
			continue
		}
		added := ""
		if row.AddedAt != nil {
			added = *row.AddedAt
		}
		if row.IsLocal && !t.IsLocal {
			// Decoded answers are shared through the cache: copy, never edit.
			c := *t
			c.IsLocal = true
			t = &c
		}
		out = append(out, mapTrack(t, nil, added))
	}
	return out
}

func mapUser(u *apiUser) core.SpotifyUser {
	out := core.SpotifyUser{
		ID:       u.ID,
		Product:  u.Product,
		ImageURL: pickImage(u.Images, 160),
	}
	if u.DisplayName != nil {
		out.DisplayName = *u.DisplayName
	}
	return out
}
