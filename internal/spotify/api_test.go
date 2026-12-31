package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/azvyae/flow/internal/core"
)

// fakeClock is the time the client sees. Sleeping only moves it forward.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	c.mu.Unlock()
	return nil
}

func (c *fakeClock) Slept() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.sleeps...)
}

// recorded is one request the fake Web API received.
type recorded struct {
	Method string
	Path   string
	Query  url.Values
	Auth   string
	ETag   string
	Body   string
}

// fakeWeb is a local stand-in for api.spotify.com and accounts.spotify.com.
type fakeWeb struct {
	t      *testing.T
	srv    *httptest.Server
	mux    *http.ServeMux
	clock  *fakeClock
	store  *MemoryStore
	auth   *authenticator
	client *Client

	mu       sync.Mutex
	requests []recorded
	tokens   []url.Values // forms posted to the token endpoint
}

const testClientID = "0123456789abcdef0123456789abcdef"

// newFakeWeb starts the fake and a client that is signed in with the given
// access token ("" = not signed in).
func newFakeWeb(t *testing.T, accessToken string) *fakeWeb {
	t.Helper()
	f := &fakeWeb{t: t, mux: http.NewServeMux(), clock: newFakeClock(), store: &MemoryStore{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			f.mu.Lock()
			f.requests = append(f.requests, recorded{
				Method: r.Method, Path: strings.TrimPrefix(r.URL.Path, "/v1"), Query: r.URL.Query(),
				Auth: r.Header.Get("Authorization"), ETag: r.Header.Get("If-None-Match"), Body: string(body),
			})
			f.mu.Unlock()
		}
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		f.mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)

	if accessToken != "" {
		_ = f.store.Save(context.Background(), &Token{
			ClientID: testClientID, AccessToken: accessToken, RefreshToken: "refresh-1",
			Scope:  strings.Join(Scopes, " "),
			Expiry: f.clock.Now().Add(time.Hour), AuthorizedAt: f.clock.Now(),
		})
	}
	endpoints := Endpoints{
		AuthorizeURL: f.srv.URL + "/authorize",
		TokenURL:     f.srv.URL + "/api/token",
		APIBaseURL:   f.srv.URL + "/v1",
	}
	f.auth = &authenticator{
		endpoints: endpoints, http: f.srv.Client(), store: f.store, now: f.clock.Now,
		log: quietLogger(), loginTimeout: waitTimeout, redirectPort: RedirectPort, clientID: testClientID,
	}
	f.client = &Client{
		auth: f.auth, http: f.srv.Client(), base: endpoints.APIBaseURL, cache: newMemCache(64),
		now: f.clock.Now, sleep: f.clock.Sleep, log: quietLogger(), userAgent: "Flow-test",
		sem: make(chan struct{}, 2), inflight: make(map[string]*inflightCall),
	}
	return f
}

func (f *fakeWeb) seen() []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recorded(nil), f.requests...)
}

func (f *fakeWeb) count(path string) int {
	n := 0
	for _, r := range f.seen() {
		if r.Path == path {
			n++
		}
	}
	return n
}

// tokenEndpoint installs a token endpoint that hands out the given answers
// in order (the last one repeats).
func (f *fakeWeb) tokenEndpoint(answers ...func(w http.ResponseWriter)) {
	var n atomic.Int32
	f.mux.HandleFunc("/api/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		f.tokens = append(f.tokens, r.PostForm)
		f.mu.Unlock()
		if r.Header.Get("Authorization") != "" || r.PostForm.Get("client_secret") != "" {
			f.t.Errorf("a client secret or Authorization header reached the token endpoint")
		}
		i := int(n.Add(1)) - 1
		if i >= len(answers) {
			i = len(answers) - 1
		}
		answers[i](w)
	})
}

func (f *fakeWeb) tokenForms() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]url.Values(nil), f.tokens...)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func tokenAnswer(access, refresh string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		// No scope: OAuth leaves it out when everything asked for was granted.
		body := map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": 3600}
		if refresh != "" {
			body["refresh_token"] = refresh
		}
		writeJSON(w, http.StatusOK, body)
	}
}

func apiError(w http.ResponseWriter, status int, message, reason string) {
	e := map[string]any{"status": status, "message": message}
	if reason != "" {
		e["reason"] = reason
	}
	writeJSON(w, status, map[string]any{"error": e})
}

// Made-up catalogue objects in the Web API's shape.

func images(id string) []map[string]any {
	return []map[string]any{
		{"url": "https://images.invalid/" + id + "/1000", "width": 1000, "height": 1000},
		{"url": "https://images.invalid/" + id + "/640", "width": 640, "height": 640},
		{"url": "https://images.invalid/" + id + "/300", "width": 300, "height": 300},
		{"url": "https://images.invalid/" + id + "/64", "width": 64, "height": 64},
	}
}

func artistJSON(id string) map[string]any {
	return map[string]any{
		"id": id, "name": "Artist " + id, "type": "artist", "uri": "spotify:artist:" + id,
		"external_urls": map[string]any{"spotify": "https://open.spotify.com/artist/" + id},
	}
}

func albumJSON(id string, tracks int) map[string]any {
	return map[string]any{
		"id": id, "name": "Album " + id, "type": "album", "uri": "spotify:album:" + id,
		"album_type": "album", "total_tracks": tracks, "release_date": "2021-03-05", "release_date_precision": "day",
		"external_urls": map[string]any{"spotify": "https://open.spotify.com/album/" + id},
		"images":        images(id), "artists": []any{artistJSON("ar" + id)},
	}
}

func trackJSON(id string, withAlbum bool) map[string]any {
	t := map[string]any{
		"id": id, "name": "Song " + id, "type": "track", "uri": "spotify:track:" + id,
		"duration_ms": 180000, "track_number": 3, "disc_number": 1, "explicit": id == "explicit",
		"external_urls": map[string]any{"spotify": "https://open.spotify.com/track/" + id},
		"artists":       []any{artistJSON("ar" + id)},
	}
	if withAlbum {
		t["album"] = albumJSON("al"+id, 10)
	}
	return t
}

// page serves items [offset, offset+limit) of total through make.
func page(r *http.Request, base string, total int, item func(i int) any) map[string]any {
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil {
		limit = 20
	}
	items := []any{}
	for i := offset; i < offset+limit && i < total; i++ {
		items = append(items, item(i))
	}
	var next any
	if offset+limit < total {
		next = fmt.Sprintf("%s?offset=%d&limit=%d", base, offset+limit, limit)
	}
	return map[string]any{"href": base, "items": items, "limit": limit, "offset": offset, "total": total, "next": next, "previous": nil}
}

// limited rejects a limit above what the Personal tier allows, the way the
// real API does.
func limited(w http.ResponseWriter, r *http.Request, maxLimit int) bool {
	if l, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && (l < 1 || l > maxLimit) {
		apiError(w, http.StatusBadRequest, "Invalid limit", "")
		return true
	}
	return false
}

func TestSavedTracksPaging(t *testing.T) {
	f := newFakeWeb(t, "access-1")
	const total = 130
	f.mux.HandleFunc("/v1/me/tracks", func(w http.ResponseWriter, r *http.Request) {
		if limited(w, r, 50) {
			return
		}
		writeJSON(w, http.StatusOK, page(r, f.srv.URL+"/v1/me/tracks", total, func(i int) any {
			return map[string]any{"added_at": "2026-11-30T14:05:00Z", "track": trackJSON(fmt.Sprintf("t%03d", i), true)}
		}))
	})
	ctx := testContext(t)

	got, err := f.client.SavedTracks(ctx, 10, 120)
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != total || got.Offset != 10 || len(got.Items) != 120 {
		t.Fatalf("page: total %d offset %d items %d", got.Total, got.Offset, len(got.Items))
	}
	// 120 items at 50 per request: three requests, each continuing the last.
	var asked []string
	for _, r := range f.seen() {
		asked = append(asked, r.Query.Get("offset")+"+"+r.Query.Get("limit"))
		if r.Auth != "Bearer access-1" {
			t.Errorf("Authorization = %q", r.Auth)
		}
	}
	if want := []string{"10+50", "60+50", "110+20"}; fmt.Sprint(asked) != fmt.Sprint(want) {
		t.Errorf("requests = %v, want %v", asked, want)
	}

	first := got.Items[0]
	want := core.Track{
		ID: "spotify:track:t010", Source: core.SourceSpotify, Title: "Song t010",
		Artists:     []core.ArtistRef{{ID: "spotify:artist:art010", Name: "Artist art010"}},
		Album:       core.AlbumRef{ID: "spotify:album:alt010", Title: "Album alt010"},
		AlbumArtist: "Artist aralt010", DurationMs: 180000, TrackNumber: 3, DiscNumber: 1, Year: 2021,
		ArtworkURL:  "https://images.invalid/alt010/640",
		ExternalURL: "https://open.spotify.com/track/t010",
		Playable:    true, AddedAt: time.Date(2026, 11, 30, 14, 5, 0, 0, time.UTC).UnixMilli(),
	}
	if fmt.Sprintf("%+v", first) != fmt.Sprintf("%+v", want) {
		t.Errorf("first track\n got %+v\nwant %+v", first, want)
	}
	if first.Format != nil {
		t.Error("a Spotify track from the Web API must have no format")
	}
	if last := got.Items[119]; last.ID != "spotify:track:t129" {
		t.Errorf("last track = %s", last.ID)
	}

	// The end of the list: fewer items than asked for, no error.
	tail, err := f.client.SavedTracks(ctx, 125, 50)
	if err != nil || len(tail.Items) != 5 || tail.Total != total || tail.Offset != 125 {
		t.Fatalf("tail: %d items, total %d, offset %d, err %v", len(tail.Items), tail.Total, tail.Offset, err)
	}
	// The same page again within a minute comes from memory.
	before := len(f.seen())
	if _, err := f.client.SavedTracks(ctx, 10, 120); err != nil {
		t.Fatal(err)
	}
	if after := len(f.seen()); after != before {
		t.Errorf("a cached page cost %d more requests", after-before)
	}
}

func TestSavedAlbumsAndPlaylists(t *testing.T) {
	f := newFakeWeb(t, "access-1")
	f.mux.HandleFunc("/v1/me/albums", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, page(r, f.srv.URL+"/v1/me/albums", 3, func(i int) any {
			a := albumJSON(fmt.Sprintf("a%d", i), 12)
			a["tracks"] = map[string]any{"items": []any{trackJSON("x", false)}, "total": 12}
			return map[string]any{"added_at": "2026-01-02T03:04:05Z", "album": a}
		}))
	})
	f.mux.HandleFunc("/v1/me/playlists", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, page(r, f.srv.URL+"/v1/me/playlists", 2, func(i int) any {
			id := fmt.Sprintf("p%d", i)
			return map[string]any{
				"id": id, "name": "Playlist " + id, "uri": "spotify:playlist:" + id, "description": "made up",
				"collaborative": false, "images": images(id),
				"external_urls": map[string]any{"spotify": "https://open.spotify.com/playlist/" + id},
				"owner":         map[string]any{"id": "user1", "display_name": "User One"},
				"items":         map[string]any{"href": "x", "total": 42},
			}
		}))
	})
	ctx := testContext(t)

	albums, err := f.client.SavedAlbums(ctx, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if albums.Total != 3 || len(albums.Items) != 3 {
		t.Fatalf("albums = %+v", albums)
	}
	a := albums.Items[1]
	if a.ID != "spotify:album:a1" || a.Source != core.SourceSpotify || a.Title != "Album a1" || a.Year != 2021 ||
		a.TrackCount != 12 || a.ArtworkURL != "https://images.invalid/a1/640" ||
		a.ExternalURL != "https://open.spotify.com/album/a1" || a.Format != nil || a.AddedAt == 0 ||
		len(a.Artists) != 1 || a.Artists[0].ID != "spotify:artist:ara1" {
		t.Errorf("album = %+v", a)
	}
	if a.Tracks == nil || len(a.Tracks) != 0 {
		t.Errorf("a list entry carries no tracks, and never a nil slice: %#v", a.Tracks)
	}

	lists, err := f.client.Playlists(ctx, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	p := lists.Items[0]
	if lists.Total != 2 || p.ID != "spotify:playlist:p0" || p.Name != "Playlist p0" || p.Owner != "User One" ||
		p.Description != "made up" || p.TrackCount != 42 || p.Editable || p.Source != core.SourceSpotify ||
		p.ExternalURL != "https://open.spotify.com/playlist/p0" || p.ArtworkURL != "https://images.invalid/p0/640" {
		t.Errorf("playlist = %+v", p)
	}
}

func TestPlaylistItems(t *testing.T) {
	f := newFakeWeb(t, "access-1")
	const total = 230
	row := func(i int) any {
		switch i {
		case 3: // content that is gone
			return map[string]any{"added_at": "2026-01-01T00:00:00Z", "is_local": false, "item": nil}
		case 4: // one of the user's own files inside the playlist
			return map[string]any{"added_at": nil, "is_local": true, "item": map[string]any{
				"id": nil, "name": "Home recording", "type": "track", "uri": "spotify:local:::Home+recording:120",
				"duration_ms": 120000, "is_local": true, "artists": []any{map[string]any{"name": "Me"}},
				"album": map[string]any{"name": "", "images": []any{}},
			}}
		case 5: // the deprecated field name still decodes
			return map[string]any{"added_at": "2026-01-01T00:00:00Z", "track": trackJSON("old5", true)}
		}
		return map[string]any{"added_at": "2026-01-01T00:00:00Z", "is_local": false, "item": trackJSON(fmt.Sprintf("r%03d", i), true)}
	}
	head := func(id string, withItems bool) map[string]any {
		p := map[string]any{
			"id": id, "name": "List " + id, "uri": "spotify:playlist:" + id, "description": nil,
			"images":        nil,
			"external_urls": map[string]any{"spotify": "https://open.spotify.com/playlist/" + id},
			"owner":         map[string]any{"id": "user1", "display_name": nil},
		}
		if withItems {
			first := []any{}
			for i := 0; i < 100; i++ {
				first = append(first, row(i))
			}
			p["items"] = map[string]any{"items": first, "total": total, "offset": 0, "limit": 100,
				"next": f.srv.URL + "/v1/playlists/" + id + "/items?offset=100&limit=100"}
		}
		return p
	}
	f.mux.HandleFunc("/v1/playlists/mine", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, head("mine", true))
	})
	f.mux.HandleFunc("/v1/playlists/mine/items", func(w http.ResponseWriter, r *http.Request) {
		if limited(w, r, 100) {
			return
		}
		writeJSON(w, http.StatusOK, page(r, f.srv.URL+"/v1/playlists/mine/items", total, row))
	})
	f.mux.HandleFunc("/v1/playlists/editorial", func(w http.ResponseWriter, r *http.Request) {
		p := head("editorial", false)
		p["items"] = map[string]any{"href": "x", "total": 50}
		writeJSON(w, http.StatusOK, p)
	})
	f.mux.HandleFunc("/v1/playlists/editorial/items", func(w http.ResponseWriter, r *http.Request) {
		apiError(w, http.StatusNotFound, "Resource not found", "")
	})
	ctx := testContext(t)

	t.Run("first rows come with the playlist itself", func(t *testing.T) {
		p, err := f.client.Playlist(ctx, "spotify:playlist:mine", 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		if p.TrackCount != total || len(p.Tracks) != 50 || p.Owner != "user1" || p.ArtworkURL != "" {
			t.Fatalf("playlist: count %d, tracks %d, owner %q", p.TrackCount, len(p.Tracks), p.Owner)
		}
		if n := f.count("/playlists/mine/items"); n != 0 {
			t.Errorf("%d item requests for rows that were already there", n)
		}
		gone, local, old := p.Tracks[3], p.Tracks[4], p.Tracks[5]
		if gone.Playable || gone.Title != "" || gone.ID != "spotify:unavailable:mine:3" {
			t.Errorf("row of removed content = %+v", gone)
		}
		if local.Playable || local.ExternalURL != "" || local.Title != "Home recording" || local.ID != "spotify:local:::Home+recording:120" {
			t.Errorf("local file row = %+v", local)
		}
		if old.ID != "spotify:track:old5" {
			t.Errorf("row with the deprecated field = %+v", old)
		}
		ids := map[string]bool{}
		for _, tr := range p.Tracks {
			if ids[tr.ID] {
				t.Errorf("duplicate id %s", tr.ID)
			}
			ids[tr.ID] = true
		}
	})
	t.Run("rows keep their positions across requests", func(t *testing.T) {
		p, err := f.client.Playlist(ctx, "mine", 90, 120)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Tracks) != 120 {
			t.Fatalf("tracks = %d", len(p.Tracks))
		}
		for i, tr := range p.Tracks {
			if want := fmt.Sprintf("spotify:track:r%03d", 90+i); tr.ID != want {
				t.Fatalf("row %d = %s, want %s", i, tr.ID, want)
			}
		}
	})
	t.Run("a playlist owned by Spotify has details but no rows", func(t *testing.T) {
		p, err := f.client.Playlist(ctx, "spotify:playlist:editorial", 0, 50)
		if err != nil {
			t.Fatalf("an editorial playlist must not be an error: %v", err)
		}
		if p.TrackCount != 50 || len(p.Tracks) != 0 || p.Tracks == nil || p.Name != "List editorial" {
			t.Errorf("playlist = %+v", p)
		}
	})
	t.Run("only a playlist URI or ID is accepted", func(t *testing.T) {
		for _, bad := range []string{"spotify:album:mine", "../me", "mine/items?x=1", ""} {
			if _, err := f.client.Playlist(ctx, bad, 0, 10); !errors.Is(err, ErrInvalidURI) {
				t.Errorf("Playlist(%q) = %v, want ErrInvalidURI", bad, err)
			}
		}
	})
}

func TestAlbumAndArtist(t *testing.T) {
	f := newFakeWeb(t, "access-1")
	const tracks = 120
	f.mux.HandleFunc("/v1/albums/big", func(w http.ResponseWriter, r *http.Request) {
		a := albumJSON("big", tracks)
		first := []any{}
		for i := 0; i < 50; i++ {
			first = append(first, trackJSON(fmt.Sprintf("b%03d", i), false))
		}
		a["tracks"] = map[string]any{"items": first, "total": tracks, "offset": 0, "limit": 50, "next": "more"}
		writeJSON(w, http.StatusOK, a)
	})
	f.mux.HandleFunc("/v1/albums/big/tracks", func(w http.ResponseWriter, r *http.Request) {
		if limited(w, r, 50) {
			return
		}
		writeJSON(w, http.StatusOK, page(r, "x", tracks, func(i int) any { return trackJSON(fmt.Sprintf("b%03d", i), false) }))
	})
	f.mux.HandleFunc("/v1/artists/who", func(w http.ResponseWriter, r *http.Request) {
		a := artistJSON("who")
		a["images"] = images("who")
		writeJSON(w, http.StatusOK, a)
	})
	f.mux.HandleFunc("/v1/artists/who/albums", func(w http.ResponseWriter, r *http.Request) {
		// The Personal tier serves at most ten per request.
		if limited(w, r, 10) {
			return
		}
		writeJSON(w, http.StatusOK, page(r, "x", 73, func(i int) any { return albumJSON(fmt.Sprintf("w%02d", i), 9) }))
	})
	ctx := testContext(t)

	album, err := f.client.Album(ctx, "spotify:album:big")
	if err != nil {
		t.Fatal(err)
	}
	if len(album.Tracks) != tracks || album.TrackCount != tracks || album.DurationMs != tracks*180000 {
		t.Fatalf("album: %d tracks, count %d, duration %d", len(album.Tracks), album.TrackCount, album.DurationMs)
	}
	if n := f.count("/albums/big/tracks"); n != 2 {
		t.Errorf("%d track requests, want 2 (50 came with the album)", n)
	}
	// Tracks of an album carry no album of their own: they get this one's.
	tr := album.Tracks[70]
	if tr.ID != "spotify:track:b070" || tr.Album.ID != "spotify:album:big" || tr.ArtworkURL != "https://images.invalid/big/640" || tr.Year != 2021 {
		t.Errorf("album track = %+v", tr)
	}

	artist, err := f.client.Artist(ctx, "spotify:artist:who")
	if err != nil {
		t.Fatal(err)
	}
	if artist.ID != "spotify:artist:who" || artist.Name != "Artist who" || artist.ArtworkURL != "https://images.invalid/who/640" ||
		artist.ExternalURL != "https://open.spotify.com/artist/who" || artist.AlbumCount != 73 || len(artist.Albums) != 50 {
		t.Errorf("artist: %+v (albums %d)", artist, len(artist.Albums))
	}
	if n := f.count("/artists/who/albums"); n != 5 {
		t.Errorf("%d album requests, want 5 of ten", n)
	}
	for _, r := range f.seen() {
		if r.Path == "/artists/who/albums" && r.Query.Get("include_groups") != "album,single" {
			t.Errorf("include_groups = %q", r.Query.Get("include_groups"))
		}
	}
}

func TestSearch(t *testing.T) {
	f := newFakeWeb(t, "access-1")
	f.mux.HandleFunc("/v1/search", func(w http.ResponseWriter, r *http.Request) {
		if limited(w, r, 10) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"tracks":    map[string]any{"items": []any{trackJSON("s1", true), trackJSON("explicit", true)}, "total": 2},
			"albums":    map[string]any{"items": []any{albumJSON("s2", 8)}, "total": 1},
			"artists":   map[string]any{"items": []any{artistJSON("s3")}, "total": 1},
			"playlists": map[string]any{"items": []any{nil, map[string]any{"id": "s4", "name": "Found", "uri": "spotify:playlist:s4", "owner": map[string]any{"id": "u"}}}, "total": 2},
		})
	})
	ctx := testContext(t)

	res, err := f.client.Search(ctx, "  made up words  ", 50)
	if err != nil {
		t.Fatal(err)
	}
	req := f.seen()[0]
	if req.Query.Get("limit") != "10" || req.Query.Get("q") != "made up words" || req.Query.Get("type") != "track,album,artist,playlist" {
		t.Errorf("search request = %v", req.Query)
	}
	if len(res.Tracks) != 2 || len(res.Albums) != 1 || len(res.Artists) != 1 || len(res.Playlists) != 1 {
		t.Fatalf("results = %d tracks, %d albums, %d artists, %d playlists", len(res.Tracks), len(res.Albums), len(res.Artists), len(res.Playlists))
	}
	if !res.Tracks[1].Explicit || res.Tracks[0].Explicit {
		t.Error("explicit flag was not passed through")
	}
	// No link in the answer: it is derived from the URI.
	if got := res.Playlists[0].ExternalURL; got != "https://open.spotify.com/playlist/s4" {
		t.Errorf("derived link = %q", got)
	}
	if res.Artists[0].ArtworkURL != "" || res.Artists[0].Albums == nil {
		t.Errorf("artist = %+v", res.Artists[0])
	}

	empty, err := f.client.Search(ctx, "   ", 10)
	if err != nil || empty.Tracks == nil || len(f.seen()) != 1 {
		t.Errorf("an empty query must not reach Spotify: %+v, %v, %d requests", empty, err, len(f.seen()))
	}
}

func TestMeHasNoProductOnThePersonalTier(t *testing.T) {
	f := newFakeWeb(t, "access-1")
	f.mux.HandleFunc("/v1/me", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"id": "user1", "account_id": "aB3dE5fG7h", "display_name": "User One", "type": "user", "uri": "spotify:user:user1",
			"images": []any{map[string]any{"url": "https://images.invalid/u/300", "width": 300, "height": 300}},
		})
	})
	u, err := f.client.Me(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	if u.ID != "user1" || u.DisplayName != "User One" || u.Product != "" || u.ImageURL != "https://images.invalid/u/300" {
		t.Errorf("user = %+v", u)
	}
}

func TestExpiredTokenIsRefreshedOnceAndTheRequestRetried(t *testing.T) {
	f := newFakeWeb(t, "access-old")
	f.tokenEndpoint(tokenAnswer("access-new", "refresh-2"))
	f.mux.HandleFunc("/v1/me/albums", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer access-new" {
			apiError(w, http.StatusUnauthorized, "The access token expired", "")
			return
		}
		writeJSON(w, http.StatusOK, page(r, "x", 1, func(i int) any {
			return map[string]any{"added_at": "2026-01-02T03:04:05Z", "album": albumJSON("a", 1)}
		}))
	})
	ctx := testContext(t)

	// Several parts of the interface hit the dead token at the same moment.
	const callers = 8
	var wg sync.WaitGroup
	errs := make([]error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = f.client.SavedAlbums(ctx, i, 1) // different pages: no shared request
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("caller %d: %v", i, err)
		}
	}

	forms := f.tokenForms()
	if len(forms) != 1 {
		t.Fatalf("%d refresh requests, want exactly 1", len(forms))
	}
	form := forms[0]
	if form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != "refresh-1" || form.Get("client_id") != testClientID {
		t.Errorf("refresh form = %v", form)
	}
	stored, _ := f.store.Load(ctx)
	if stored == nil || stored.AccessToken != "access-new" || stored.RefreshToken != "refresh-2" {
		t.Errorf("stored token = %+v", stored)
	}
	if !stored.AuthorizedAt.Equal(f.clock.Now()) {
		t.Error("a refresh must not move the time the user approved: the 180 days count from there")
	}
	var old, renewed int
	for _, r := range f.seen() {
		switch r.Auth {
		case "Bearer access-old":
			old++
		case "Bearer access-new":
			renewed++
		}
	}
	if renewed != callers || old == 0 || old > callers {
		t.Errorf("%d requests with the old token, %d with the new", old, renewed)
	}
}

func TestTokenIsRefreshedBeforeItExpires(t *testing.T) {
	f := newFakeWeb(t, "access-old")
	f.tokenEndpoint(tokenAnswer("access-new", "")) // no new refresh token: the old one stays
	f.mux.HandleFunc("/v1/me", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"id": "u"})
	})
	ctx := testContext(t)
	f.clock.Advance(time.Hour - 30*time.Second) // inside the last minute

	if _, err := f.client.Me(ctx); err != nil {
		t.Fatal(err)
	}
	reqs := f.seen()
	if len(reqs) != 1 || reqs[0].Auth != "Bearer access-new" {
		t.Fatalf("requests = %+v, want one, already with the new token", reqs)
	}
	stored, _ := f.store.Load(ctx)
	if stored.RefreshToken != "refresh-1" {
		t.Errorf("refresh token = %q, want the old one kept", stored.RefreshToken)
	}
}

func TestSecond401MeansSignInAgain(t *testing.T) {
	f := newFakeWeb(t, "access-old")
	f.tokenEndpoint(tokenAnswer("access-new", ""))
	f.mux.HandleFunc("/v1/me", func(w http.ResponseWriter, r *http.Request) {
		apiError(w, http.StatusUnauthorized, "Missing/invalid/expired access token", "")
	})
	ctx := testContext(t)

	_, err := f.client.Me(ctx)
	if !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("err = %v, want ErrReauthRequired", err)
	}
	if n := len(f.seen()); n != 2 {
		t.Errorf("%d requests, want the first and one retry", n)
	}
	if st := f.auth.state(); !st.needReauth || !st.hasToken {
		t.Errorf("auth state = %+v", st)
	}
	// Nothing more is sent until the user signs in again.
	if _, err := f.client.Me(ctx); !errors.Is(err, ErrReauthRequired) || len(f.seen()) != 2 {
		t.Errorf("after the rejection: %v, %d requests", err, len(f.seen()))
	}
}

func TestRefreshFailures(t *testing.T) {
	oauthError := func(status int, code string) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) {
			writeJSON(w, status, map[string]any{"error": code, "error_description": "made up"})
		}
	}
	tests := []struct {
		name      string
		answer    func(http.ResponseWriter)
		want      error
		tokenKept bool
	}{
		{"invalid_grant removes the token", oauthError(400, "invalid_grant"), ErrReauthRequired, false},
		{"invalid_client keeps the token", oauthError(400, "invalid_client"), ErrInvalidClient, true},
		{"a server error keeps the token", oauthError(503, "server_error"), nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeWeb(t, "access-old")
			f.tokenEndpoint(tt.answer)
			f.mux.HandleFunc("/v1/me", func(w http.ResponseWriter, r *http.Request) {
				apiError(w, http.StatusUnauthorized, "expired", "")
			})
			ctx := testContext(t)
			_, err := f.client.Me(ctx)
			if err == nil || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			stored, _ := f.store.Load(ctx)
			if (stored != nil) != tt.tokenKept {
				t.Errorf("token kept = %v, want %v", stored != nil, tt.tokenKept)
			}
			if !tt.tokenKept {
				if _, err := f.client.Me(ctx); !errors.Is(err, ErrNotLoggedIn) {
					t.Errorf("after the token was removed: %v, want ErrNotLoggedIn", err)
				}
			}
		})
	}
}

func TestRateLimitHonoursRetryAfter(t *testing.T) {
	f := newFakeWeb(t, "access-1")
	var calls atomic.Int32
	f.mux.HandleFunc("/v1/me", func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 2 {
			w.Header().Set("Retry-After", "3")
			apiError(w, http.StatusTooManyRequests, "Too many requests", "")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": "u"})
	})
	if _, err := f.client.Me(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if got := f.clock.Slept(); len(got) != 2 || got[0] != 3*time.Second || got[1] != 3*time.Second {
		t.Errorf("waits = %v, want two of 3s", got)
	}
	if calls.Load() != 3 {
		t.Errorf("%d requests, want 3", calls.Load())
	}
}

func TestRateLimitGivesUpAfterAFewTries(t *testing.T) {
	f := newFakeWeb(t, "access-1")
	f.mux.HandleFunc("/v1/me", func(w http.ResponseWriter, r *http.Request) {
		// No Retry-After: the client waits one second, as documented.
		apiError(w, http.StatusTooManyRequests, "Too many requests", "")
	})
	ctx := testContext(t)
	_, err := f.client.Me(ctx)
	var rl *RateLimitError
	if !errors.As(err, &rl) || rl.Quota {
		t.Fatalf("err = %v, want a rate limit error", err)
	}
	if n := len(f.seen()); n != 1+maxRateRetries {
		t.Errorf("%d requests, want %d", n, 1+maxRateRetries)
	}
	for _, d := range f.clock.Slept() {
		if d != time.Second {
			t.Errorf("wait = %v, want 1s", d)
		}
	}
}

func TestLongRateLimitIsReportedNotSleptThrough(t *testing.T) {
	f := newFakeWeb(t, "access-1")
	f.mux.HandleFunc("/v1/me", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		apiError(w, http.StatusTooManyRequests, "Too many requests", "")
	})
	_, err := f.client.Me(testContext(t))
	var rl *RateLimitError
	if !errors.As(err, &rl) || rl.RetryAfter != 2*time.Minute || len(f.clock.Slept()) != 0 || len(f.seen()) != 1 {
		t.Fatalf("err = %v, slept %v, %d requests", err, f.clock.Slept(), len(f.seen()))
	}
}

func TestQuotaExceededStopsAllRequestsUntilRetryAfter(t *testing.T) {
	f := newFakeWeb(t, "access-1")
	f.tokenEndpoint(tokenAnswer("access-2", "")) // the hour of waiting outlives the access token
	var limited atomic.Bool
	limited.Store(true)
	f.mux.HandleFunc("/v1/me", func(w http.ResponseWriter, r *http.Request) {
		if limited.Load() {
			w.Header().Set("Retry-After", "3600")
			apiError(w, http.StatusTooManyRequests, "Too many requests", "QUOTA_EXCEEDED")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": "u"})
	})
	f.mux.HandleFunc("/v1/search", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{})
	})
	ctx := testContext(t)

	_, err := f.client.Me(ctx)
	var rl *RateLimitError
	if !errors.As(err, &rl) || !rl.Quota || rl.RetryAfter != time.Hour {
		t.Fatalf("err = %v, want a quota error for one hour", err)
	}
	if len(f.clock.Slept()) != 0 || len(f.seen()) != 1 {
		t.Fatalf("a quota error must not be retried: slept %v, %d requests", f.clock.Slept(), len(f.seen()))
	}
	// Other calls are refused locally for as long as Spotify asked.
	if _, err := f.client.Search(ctx, "anything", 5); !errors.As(err, &rl) || !rl.Quota {
		t.Fatalf("search during the quota window: %v", err)
	}
	if len(f.seen()) != 1 {
		t.Fatalf("%d requests reached Spotify during the quota window", len(f.seen()))
	}
	limited.Store(false)
	f.clock.Advance(time.Hour + time.Second)
	if _, err := f.client.Me(ctx); err != nil {
		t.Fatalf("after the window: %v", err)
	}
}

func TestServerErrorsAreRetriedForReadsOnly(t *testing.T) {
	f := newFakeWeb(t, "access-1")
	var reads, plays atomic.Int32
	f.mux.HandleFunc("/v1/me", func(w http.ResponseWriter, r *http.Request) {
		if reads.Add(1) == 1 {
			apiError(w, http.StatusBadGateway, "bad gateway", "")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": "u"})
	})
	f.mux.HandleFunc("/v1/me/player/play", func(w http.ResponseWriter, r *http.Request) {
		plays.Add(1)
		apiError(w, http.StatusBadGateway, "bad gateway", "")
	})
	ctx := testContext(t)
	if _, err := f.client.Me(ctx); err != nil || reads.Load() != 2 {
		t.Fatalf("read: %v after %d requests", err, reads.Load())
	}
	err := f.client.StartPlayback(ctx, PlaybackRequest{ContextURI: "spotify:album:x"})
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusBadGateway || plays.Load() != 1 {
		t.Fatalf("a playback command must not be repeated: %v after %d requests", err, plays.Load())
	}
}

func TestStartPlaybackErrors(t *testing.T) {
	tests := []struct {
		name   string
		answer func(w http.ResponseWriter)
		want   error
	}{
		{"premium required", func(w http.ResponseWriter) {
			apiError(w, 403, "Player command failed: Premium required", "PREMIUM_REQUIRED")
		}, ErrPremiumRequired},
		{"forbidden without a reason", func(w http.ResponseWriter) { apiError(w, 403, "Forbidden", "") }, ErrPlaybackRefused},
		{"no active device", func(w http.ResponseWriter) {
			apiError(w, 404, "Player command failed: No active device found", "NO_ACTIVE_DEVICE")
		}, ErrNoActiveDevice},
		{"not on the user list", func(w http.ResponseWriter) {
			w.WriteHeader(403)
			_, _ = io.WriteString(w, "Check settings on https://developer.spotify.com/dashboard, the user may not be registered.")
		}, ErrNotAllowlisted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeWeb(t, "access-1")
			f.mux.HandleFunc("/v1/me/player/play", func(w http.ResponseWriter, r *http.Request) { tt.answer(w) })
			err := f.client.StartPlayback(testContext(t), PlaybackRequest{ContextURI: "spotify:album:x", OffsetURI: "spotify:track:y"})
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			var ae *APIError
			if !errors.As(err, &ae) {
				t.Errorf("the API answer is not attached: %v", err)
			}
			req := f.seen()[0]
			if req.Method != http.MethodPut || req.Body != `{"context_uri":"spotify:album:x","offset":{"uri":"spotify:track:y"}}` {
				t.Errorf("request = %s %s", req.Method, req.Body)
			}
		})
	}
}

func TestConditionalRequestAfterTheCacheTime(t *testing.T) {
	f := newFakeWeb(t, "access-1")
	f.mux.HandleFunc("/v1/albums/e", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		writeJSON(w, http.StatusOK, albumJSON("e", 0))
	})
	ctx := testContext(t)
	first, err := f.client.Album(ctx, "e")
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(ttlCatalog + time.Minute)
	again, err := f.client.Album(ctx, "e")
	if err != nil {
		t.Fatal(err)
	}
	reqs := f.seen()
	if len(reqs) != 2 || reqs[0].ETag != "" || reqs[1].ETag != `"v1"` {
		t.Fatalf("requests = %+v", reqs)
	}
	if again.Title != first.Title || again.Title != "Album e" {
		t.Errorf("album after 304 = %+v", again)
	}
	// The 304 renewed the entry: the next read is from memory again.
	if _, err := f.client.Album(ctx, "e"); err != nil || len(f.seen()) != 2 {
		t.Errorf("after the 304: %v, %d requests", err, len(f.seen()))
	}
}

func TestRequestStopsWhenTheContextEnds(t *testing.T) {
	f := newFakeWeb(t, "access-1")
	release := make(chan struct{})
	arrived := make(chan struct{})
	f.mux.HandleFunc("/v1/me", func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := f.client.Me(ctx)
		done <- err
	}()
	<-arrived
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(waitTimeout):
		t.Fatal("the request did not stop when its context ended")
	}
}

func TestNotSignedIn(t *testing.T) {
	f := newFakeWeb(t, "")
	if _, err := f.client.Me(testContext(t)); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("err = %v, want ErrNotLoggedIn", err)
	}
	f.auth.clientID = ""
	if _, err := f.client.Me(testContext(t)); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v, want ErrNotConfigured", err)
	}
	if len(f.seen()) != 0 {
		t.Error("a request left without a token")
	}
}

func TestAccountNotOnTheUserList(t *testing.T) {
	f := newFakeWeb(t, "access-1")
	f.mux.HandleFunc("/v1/me", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, "Check settings on https://developer.spotify.com/dashboard, the user may not be registered.")
	})
	if _, err := f.client.Me(testContext(t)); !errors.Is(err, ErrNotAllowlisted) {
		t.Fatalf("err = %v, want ErrNotAllowlisted", err)
	}
}

func TestCacheIsBoundedAndClearedOnReset(t *testing.T) {
	c := newMemCache(3)
	now := time.Unix(1000, 0)
	for i := 0; i < 5; i++ {
		c.put(fmt.Sprint("k", i), i, "", time.Minute, now.Add(time.Duration(i)*time.Second))
	}
	if c.len() != 3 {
		t.Fatalf("cache holds %d entries, want 3", c.len())
	}
	if e, _ := c.get("k0", now); e != nil {
		t.Error("the oldest entry was not dropped")
	}
	if e, fresh := c.get("k4", now.Add(30*time.Second)); e == nil || !fresh {
		t.Error("the newest entry is missing")
	}
	if _, fresh := c.get("k4", now.Add(2*time.Minute)); fresh {
		t.Error("an entry past its time is still fresh")
	}
	c.clear()
	if c.len() != 0 {
		t.Error("clear left entries behind")
	}
}

func TestPickImage(t *testing.T) {
	w := func(n int) *int { return &n }
	tests := []struct {
		name string
		imgs []apiImage
		want string
	}{
		{"exact", []apiImage{{URL: "a", Width: w(1000)}, {URL: "b", Width: w(640)}, {URL: "c", Width: w(64)}}, "b"},
		{"closest above", []apiImage{{URL: "a", Width: w(700)}, {URL: "b", Width: w(300)}}, "a"},
		{"closest below", []apiImage{{URL: "a", Width: w(2000)}, {URL: "b", Width: w(600)}}, "b"},
		{"tie goes to the larger", []apiImage{{URL: "a", Width: w(540)}, {URL: "b", Width: w(740)}}, "b"},
		{"no sizes: the first, which Spotify lists widest first", []apiImage{{URL: "a"}, {URL: "b"}}, "a"},
		{"none", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pickImage(tt.imgs, 640); got != tt.want {
				t.Errorf("pickImage = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseURI(t *testing.T) {
	good := map[string]URIKind{
		"spotify:track:6rqhFgbbKwnb9MLmUQDhG6":    KindTrack,
		"spotify:album:4aawyAB9vmqN3uQ7FjRGTy":    KindAlbum,
		"spotify:playlist:37i9dQZF1DXcBWIGoYBM5M": KindPlaylist,
		"spotify:artist:abc":                      KindArtist,
	}
	for uri, kind := range good {
		if k, id, err := ParseURI(uri); err != nil || k != kind || id == "" {
			t.Errorf("ParseURI(%q) = %v, %q, %v", uri, k, id, err)
		}
	}
	for _, bad := range []string{"", "spotify:track:", "spotify:track:a/b", "spotify:track:a?b", "spotify:user:x:collection",
		"spotify:local:::x:1", "https://open.spotify.com/track/x", "spotify:genre:x", LikedSongsURI} {
		if _, _, err := ParseURI(bad); !errors.Is(err, ErrInvalidURI) {
			t.Errorf("ParseURI(%q) = %v, want ErrInvalidURI", bad, err)
		}
	}
	if got := OpenURL("spotify:album:4aawyAB9vmqN3uQ7FjRGTy"); got != "https://open.spotify.com/album/4aawyAB9vmqN3uQ7FjRGTy" {
		t.Errorf("OpenURL = %q", got)
	}
}

// Nothing from Spotify may reach the disk. The only thing the package ever
// writes is the token, through the TokenStore; with a store in memory a
// whole session must leave the configuration folder empty.
func TestNothingFromSpotifyIsWrittenToDisk(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("AppData", dir)
	f := newFakeWeb(t, "access-1")
	f.mux.HandleFunc("/v1/me/tracks", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, page(r, "x", 5, func(i int) any {
			return map[string]any{"added_at": "2026-01-01T00:00:00Z", "track": trackJSON(fmt.Sprint("d", i), true)}
		}))
	})
	if _, err := f.client.SavedTracks(testContext(t), 0, 50); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("files appeared in the configuration folder: %v", entries)
	}
}

func TestAnswersOfAnOldAccountAreNotKept(t *testing.T) {
	f := newFakeWeb(t, "access-1")
	f.mux.HandleFunc("/v1/me", func(w http.ResponseWriter, _ *http.Request) {
		f.client.reset() // the user signs out while the request is on its way
		writeJSON(w, http.StatusOK, map[string]any{"id": "user1"})
	})
	if _, err := f.client.Me(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if n := f.client.cache.len(); n != 0 {
		t.Fatalf("%d answers of the old account were kept", n)
	}
}
