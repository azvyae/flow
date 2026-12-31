package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/azvyae/flow/internal/core"
)

// How long an answer is served from memory before Flow asks Spotify again.
// Lists the user edits in the Spotify app are short; catalogue pages, which
// change rarely, are longer. All of it is gone when Flow exits.
const (
	ttlLibrary = time.Minute
	ttlCatalog = 30 * time.Minute
	ttlSearch  = 5 * time.Minute
	ttlProfile = 10 * time.Minute
)

// Bounds on what one call from the interface may cost in requests.
const (
	defaultPageSize  = 50
	maxSpan          = 200 // most items one paged call returns (4 requests)
	maxAlbumTracks   = 500 // most tracks loaded for one album page
	maxArtistAlbums  = 50  // most albums loaded for one artist page (5 requests of 10)
	maxLikedPlayback = 100 // most Liked Songs handed to Spotify for one playback
)

// Me returns the signed-in user. On the Personal tier Spotify does not say
// whether the account is Premium, so Product is "" there.
func (c *Client) Me(ctx context.Context) (core.SpotifyUser, error) {
	u, err := getJSON[apiUser](ctx, c, "/me", nil, ttlProfile)
	if err != nil {
		return core.SpotifyUser{}, err
	}
	return mapUser(u), nil
}

// Search looks for tracks, albums, artists and playlists. limit is per
// type and is capped at 10, the most the Personal tier returns.
func (c *Client) Search(ctx context.Context, text string, limit int) (core.SearchResults, error) {
	out := core.SearchResults{Tracks: []core.Track{}, Albums: []core.Album{}, Artists: []core.Artist{}, Playlists: []core.Playlist{}}
	text = strings.TrimSpace(text)
	if text == "" {
		return out, nil
	}
	if r := []rune(text); len(r) > maxSearchQuery {
		text = string(r[:maxSearchQuery])
	}
	if limit <= 0 || limit > maxSearchLimit {
		limit = maxSearchLimit
	}
	q := url.Values{
		"q":     {text},
		"type":  {"track,album,artist,playlist"},
		"limit": {strconv.Itoa(limit)},
	}
	res, err := getJSON[apiSearch](ctx, c, "/search", q, ttlSearch)
	if err != nil {
		return out, err
	}
	// Search results can contain null entries; they carry nothing to show.
	if res.Tracks != nil {
		for _, t := range res.Tracks.Items {
			if t != nil && t.URI != "" {
				out.Tracks = append(out.Tracks, mapTrack(t, nil, ""))
			}
		}
	}
	if res.Albums != nil {
		for _, a := range res.Albums.Items {
			if a != nil && a.URI != "" {
				out.Albums = append(out.Albums, mapAlbum(a, ""))
			}
		}
	}
	if res.Artists != nil {
		for _, a := range res.Artists.Items {
			if a != nil && a.URI != "" {
				out.Artists = append(out.Artists, mapArtist(a))
			}
		}
	}
	if res.Playlists != nil {
		for _, p := range res.Playlists.Items {
			if p != nil && p.URI != "" {
				out.Playlists = append(out.Playlists, mapPlaylist(p))
			}
		}
	}
	return out, nil
}

// span normalises what the interface asked for.
func span(offset, limit int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = defaultPageSize
	}
	if limit > maxSpan {
		limit = maxSpan
	}
	return offset, limit
}

// collect reads items [offset, offset+limit) of a paged list, in as many
// requests of at most pageMax as that takes, one after the other. It
// returns the rows in order and the total Spotify reports.
func collect[T any](ctx context.Context, c *Client, path string, q url.Values, offset, limit, pageMax int, ttl time.Duration) ([]T, int, error) {
	items := make([]T, 0, limit)
	total := 0
	for len(items) < limit {
		n := min(pageMax, limit-len(items))
		pq := url.Values{}
		for k, v := range q {
			pq[k] = v
		}
		pq.Set("limit", strconv.Itoa(n))
		pq.Set("offset", strconv.Itoa(offset+len(items)))
		page, err := getJSON[apiPage[T]](ctx, c, path, pq, ttl)
		if err != nil {
			return nil, 0, err
		}
		total = page.Total
		items = append(items, page.Items...)
		if len(page.Items) < n || page.Next == nil || len(page.Items) == 0 {
			break
		}
	}
	if len(items) > limit {
		items = items[:limit]
	}
	return items, total, nil
}

// SavedAlbums returns a page of the user's saved albums, newest first.
func (c *Client) SavedAlbums(ctx context.Context, offset, limit int) (core.AlbumPage, error) {
	offset, limit = span(offset, limit)
	out := core.AlbumPage{Items: []core.Album{}, Offset: offset}
	rows, total, err := collect[*apiSavedAlbum](ctx, c, "/me/albums", nil, offset, limit, maxPageLimit, ttlLibrary)
	if err != nil {
		return out, err
	}
	out.Total = total
	for _, r := range rows {
		if r == nil || r.Album == nil {
			continue
		}
		out.Items = append(out.Items, mapAlbum(r.Album, r.AddedAt))
	}
	return out, nil
}

// SavedTracks returns a page of the user's Liked Songs, newest first.
func (c *Client) SavedTracks(ctx context.Context, offset, limit int) (core.TrackPage, error) {
	offset, limit = span(offset, limit)
	out := core.TrackPage{Items: []core.Track{}, Offset: offset}
	rows, total, err := collect[*apiSavedTrack](ctx, c, "/me/tracks", nil, offset, limit, maxPageLimit, ttlLibrary)
	if err != nil {
		return out, err
	}
	out.Total = total
	for i, r := range rows {
		if r == nil || r.Track == nil || r.Track.URI == "" {
			out.Items = append(out.Items, unavailableTrack("collection", offset+i))
			continue
		}
		out.Items = append(out.Items, mapTrack(r.Track, nil, r.AddedAt))
	}
	return out, nil
}

// Playlists returns a page of the playlists the user owns or follows.
func (c *Client) Playlists(ctx context.Context, offset, limit int) (core.PlaylistPage, error) {
	offset, limit = span(offset, limit)
	out := core.PlaylistPage{Items: []core.Playlist{}, Offset: offset}
	rows, total, err := collect[*apiPlaylist](ctx, c, "/me/playlists", nil, offset, limit, maxPageLimit, ttlLibrary)
	if err != nil {
		return out, err
	}
	out.Total = total
	for _, p := range rows {
		if p == nil || p.URI == "" {
			continue
		}
		out.Items = append(out.Items, mapPlaylist(p))
	}
	return out, nil
}

// Playlist returns a playlist with rows [offset, offset+limit) of its
// tracks. Row i of Tracks is position offset+i of the playlist; a row whose
// content is gone is kept as an unplayable track with an empty title.
//
// Playlists owned by Spotify (editorial ones) return their details only:
// the Web API answers 404 for their items, so Tracks is empty while
// TrackCount is what Spotify reports. They can still be played as a context.
func (c *Client) Playlist(ctx context.Context, id string, offset, limit int) (core.Playlist, error) {
	pid, err := idOf(id, KindPlaylist)
	if err != nil {
		return core.Playlist{}, err
	}
	offset, limit = span(offset, limit)
	head, err := getJSON[apiPlaylist](ctx, c, "/playlists/"+pid, nil, ttlLibrary)
	if err != nil {
		return core.Playlist{}, err
	}
	out := mapPlaylist(head)

	// Get Playlist already carries the first rows; use them before asking
	// for more.
	var rows []*apiPlaylistItem
	more := true
	if first := head.rows(); first != nil && len(first.Items) > 0 && first.Offset == 0 {
		if offset < len(first.Items) {
			rows = first.Items[offset:]
			if len(rows) > limit {
				rows = rows[:limit]
			}
		}
		more = first.Next != nil
	}
	if len(rows) < limit && more {
		rest, total, err := collect[*apiPlaylistItem](ctx, c, "/playlists/"+pid+"/items", nil,
			offset+len(rows), limit-len(rows), maxPlaylistItemLimit, ttlLibrary)
		switch {
		case err == nil:
			if len(rows) > 0 {
				// The slice above aliases a cached answer: never append to it.
				rows = append(append(make([]*apiPlaylistItem, 0, len(rows)+len(rest)), rows...), rest...)
			} else {
				rows = rest
			}
			if total > out.TrackCount {
				out.TrackCount = total
			}
		case isStatus(err, http.StatusNotFound) && len(rows) == 0:
			// Owned by Spotify: details only.
		default:
			return out, err
		}
	}
	out.Tracks = mapPlaylistRows(pid, rows, offset)
	return out, nil
}

// Album returns an album with its tracks (up to 500).
func (c *Client) Album(ctx context.Context, id string) (core.Album, error) {
	aid, err := idOf(id, KindAlbum)
	if err != nil {
		return core.Album{}, err
	}
	a, err := getJSON[apiAlbum](ctx, c, "/albums/"+aid, nil, ttlCatalog)
	if err != nil {
		return core.Album{}, err
	}
	out := mapAlbum(a, "")
	var tracks []*apiTrack
	complete := true
	if a.Tracks != nil {
		tracks = a.Tracks.Items
		if a.Tracks.Next != nil && len(tracks) < a.Tracks.Total {
			want := min(a.Tracks.Total, maxAlbumTracks) - len(tracks)
			if want > 0 {
				rest, _, err := collect[*apiTrack](ctx, c, "/albums/"+aid+"/tracks", nil, len(tracks), want, maxPageLimit, ttlCatalog)
				if err != nil {
					return out, err
				}
				tracks = append(append(make([]*apiTrack, 0, len(tracks)+len(rest)), tracks...), rest...)
			}
			complete = len(tracks) >= a.Tracks.Total
		}
	}
	for _, t := range tracks {
		if t == nil || t.URI == "" {
			continue
		}
		ct := mapTrack(t, a, "")
		out.DurationMs += ct.DurationMs
		out.Tracks = append(out.Tracks, ct)
	}
	if !complete {
		out.DurationMs = 0 // a partial sum would be a wrong album length
	}
	return out, nil
}

// Artist returns an artist with their albums and singles (up to 50; the
// Personal tier serves ten per request). AlbumCount is the full number
// Spotify reports. The Personal tier has no "top tracks", so TrackCount is 0.
func (c *Client) Artist(ctx context.Context, id string) (core.Artist, error) {
	aid, err := idOf(id, KindArtist)
	if err != nil {
		return core.Artist{}, err
	}
	a, err := getJSON[apiArtist](ctx, c, "/artists/"+aid, nil, ttlCatalog)
	if err != nil {
		return core.Artist{}, err
	}
	out := mapArtist(a)
	q := url.Values{"include_groups": {"album,single"}}
	albums, total, err := collect[*apiAlbum](ctx, c, "/artists/"+aid+"/albums", q, 0, maxArtistAlbums, maxArtistAlbumLimit, ttlCatalog)
	if err != nil {
		return out, err
	}
	out.AlbumCount = total
	for _, al := range albums {
		if al == nil || al.URI == "" {
			continue
		}
		out.Albums = append(out.Albums, mapAlbum(al, ""))
	}
	return out, nil
}

// likedURIs returns up to max playable Liked Songs as track URIs, starting
// at the track start (or at the top when start is "" or is not among the
// first 200).
func (c *Client) likedURIs(ctx context.Context, start string, max int) ([]string, error) {
	var uris []string
	found := start == ""
	for offset := 0; ; offset += maxPageLimit {
		page, err := c.SavedTracks(ctx, offset, maxPageLimit)
		if err != nil {
			return nil, err
		}
		for _, t := range page.Items {
			if !found {
				if t.ID != start {
					continue
				}
				found = true
			}
			if t.Playable {
				uris = append(uris, t.ID)
			}
			if len(uris) == max {
				return uris, nil
			}
		}
		next := offset + maxPageLimit
		if len(page.Items) == 0 || next >= page.Total {
			break
		}
		if !found && next >= maxSpan {
			break // looked far enough for the start track
		}
	}
	if len(uris) > 0 {
		return uris, nil
	}
	if start != "" {
		return []string{start}, nil
	}
	return nil, fmt.Errorf("%w: there are no Liked Songs to play", ErrUnsupported)
}

// PlaybackRequest starts playback through the Web API ("Start/Resume
// Playback"). Exactly one of ContextURI and URIs is set.
type PlaybackRequest struct {
	// DeviceID targets one device; "" means the account's active device.
	DeviceID string
	// ContextURI is an album, artist or playlist URI.
	ContextURI string
	// OffsetURI starts the context at this track. Spotify documents it for
	// albums and playlists only.
	OffsetURI string
	// URIs is an explicit list of track URIs to play instead of a context.
	URIs []string
}

// StartPlayback asks Spotify to start playback on a device of the signed-in
// account. Spotify documents this endpoint as Premium only, which makes its
// answer the one documented way to learn that an account is not Premium:
//
//   - ErrPremiumRequired: Spotify said so in a machine-readable reason.
//   - ErrPlaybackRefused: 403 without a reason (not Premium, or the device
//     does not accept commands).
//   - ErrNotAllowlisted: the account is not on the client ID's user list.
//   - ErrNoActiveDevice: 404, the target is not the active device.
//
// The request is never repeated automatically.
func (c *Client) StartPlayback(ctx context.Context, req PlaybackRequest) error {
	body := apiPlayBody{ContextURI: req.ContextURI, URIs: req.URIs}
	if (req.ContextURI == "") == (len(req.URIs) == 0) {
		return fmt.Errorf("%w: give a context or a list of tracks", ErrInvalidURI)
	}
	if req.OffsetURI != "" {
		body.Offset = &apiPlayOffset{URI: req.OffsetURI}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("spotify: encode playback request: %w", err)
	}
	var q url.Values
	if req.DeviceID != "" {
		q = url.Values{"device_id": {req.DeviceID}}
	}
	return c.playerCommand(ctx, http.MethodPut, "/play", q, b)
}

// playerCommand sends one command to a /me/player endpoint and names the
// answers Spotify documents for them. It is never repeated automatically.
func (c *Client) playerCommand(ctx context.Context, method, action string, q url.Values, body []byte) error {
	path := "/me/player" + action
	rawURL := c.base + path
	if len(q) > 0 {
		rawURL += "?" + q.Encode()
	}
	resp, err := c.request(ctx, method, rawURL, body, "")
	if err != nil {
		return err
	}
	if resp.status >= 200 && resp.status < 300 {
		return nil
	}
	aerr := decodeAPIError(resp.status, path, resp.body)
	var ae *APIError
	if !errors.As(aerr, &ae) || errors.Is(aerr, ErrNotAllowlisted) {
		return aerr
	}
	switch {
	case ae.Status == http.StatusForbidden && ae.Reason == "PREMIUM_REQUIRED":
		return fmt.Errorf("%w: %w", ErrPremiumRequired, ae)
	case ae.Status == http.StatusForbidden:
		return fmt.Errorf("%w: %w", ErrPlaybackRefused, ae)
	case ae.Status == http.StatusNotFound:
		return fmt.Errorf("%w: %w", ErrNoActiveDevice, ae)
	}
	return ae
}

// playback reads what is playing on the account. It returns nil when nothing
// is ("204 Playback not available or active").
func (c *Client) playback(ctx context.Context) (*apiPlayback, error) {
	resp, err := c.request(ctx, http.MethodGet, c.base+"/me/player?additional_types=track%2Cepisode", nil, "")
	if err != nil {
		return nil, err
	}
	switch resp.status {
	case http.StatusNoContent:
		return nil, nil
	case http.StatusOK:
		out := new(apiPlayback)
		if err := json.Unmarshal(resp.body, out); err != nil {
			return nil, fmt.Errorf("spotify: web api /me/player: cannot read the answer: %w", err)
		}
		return out, nil
	}
	return nil, decodeAPIError(resp.status, "/me/player", resp.body)
}

// devices lists the account's Spotify Connect devices.
func (c *Client) devices(ctx context.Context) ([]apiDevice, error) {
	v, err := getJSON[apiDevices](ctx, c, "/me/player/devices", nil, 0)
	if err != nil {
		return nil, err
	}
	return v.Devices, nil
}

// playQueue reads the account's current queue.
func (c *Client) playQueue(ctx context.Context) (*apiQueue, error) {
	return getJSON[apiQueue](ctx, c, "/me/player/queue", nil, 0)
}
