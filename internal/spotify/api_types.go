package spotify

// Wire types of the Web API, limited to the fields Swara shows. Field names
// follow the Personal tier's OpenAPI description of December 2026.

type apiImage struct {
	URL    string `json:"url"`
	Width  *int   `json:"width"`
	Height *int   `json:"height"`
}

type apiExternalURLs struct {
	Spotify string `json:"spotify"`
}

type apiArtist struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	URI          string          `json:"uri"`
	ExternalURLs apiExternalURLs `json:"external_urls"`
	Images       []apiImage      `json:"images"`
}

type apiRestriction struct {
	Reason string `json:"reason"`
}

type apiAlbum struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	URI          string              `json:"uri"`
	TotalTracks  int                 `json:"total_tracks"`
	ReleaseDate  string              `json:"release_date"` // YYYY, YYYY-MM or YYYY-MM-DD
	ExternalURLs apiExternalURLs     `json:"external_urls"`
	Images       []apiImage          `json:"images"`
	Artists      []apiArtist         `json:"artists"`
	Tracks       *apiPage[*apiTrack] `json:"tracks"` // full album objects only
	Restrictions *apiRestriction     `json:"restrictions"`
}

type apiShow struct {
	Name   string     `json:"name"`
	URI    string     `json:"uri"`
	Images []apiImage `json:"images"`
}

// apiTrack is a track, or an episode where a playlist holds one: the two
// share the fields Swara needs, and Type tells them apart.
type apiTrack struct {
	Type         string          `json:"type"`
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	URI          string          `json:"uri"`
	DurationMs   int64           `json:"duration_ms"`
	TrackNumber  int             `json:"track_number"`
	DiscNumber   int             `json:"disc_number"`
	Explicit     bool            `json:"explicit"`
	IsLocal      bool            `json:"is_local"`
	IsPlayable   *bool           `json:"is_playable"`
	Restrictions *apiRestriction `json:"restrictions"`
	ExternalURLs apiExternalURLs `json:"external_urls"`
	Artists      []apiArtist     `json:"artists"`
	Album        *apiAlbum       `json:"album"`
	Show         *apiShow        `json:"show"`   // episodes
	Images       []apiImage      `json:"images"` // episodes
}

// apiPage is Spotify's paging object.
type apiPage[T any] struct {
	Items  []T     `json:"items"`
	Total  int     `json:"total"`
	Offset int     `json:"offset"`
	Limit  int     `json:"limit"`
	Next   *string `json:"next"`
}

type apiSavedTrack struct {
	AddedAt string    `json:"added_at"`
	Track   *apiTrack `json:"track"`
}

type apiSavedAlbum struct {
	AddedAt string    `json:"added_at"`
	Album   *apiAlbum `json:"album"`
}

// apiPlaylistItem is one row of a playlist. Since February 2026 the track is
// in "item"; "track" is the deprecated name and is read as a fallback.
type apiPlaylistItem struct {
	AddedAt *string   `json:"added_at"`
	IsLocal bool      `json:"is_local"`
	Item    *apiTrack `json:"item"`
	Track   *apiTrack `json:"track"`
}

func (i *apiPlaylistItem) track() *apiTrack {
	if i == nil {
		return nil
	}
	if i.Item != nil {
		return i.Item
	}
	return i.Track
}

type apiOwner struct {
	ID          string  `json:"id"`
	DisplayName *string `json:"display_name"`
}

// apiPlaylist covers both shapes: in lists "items" is only {href,total}; in
// Get Playlist it is the first page of rows. Both decode into the same page.
type apiPlaylist struct {
	ID            string                     `json:"id"`
	Name          string                     `json:"name"`
	URI           string                     `json:"uri"`
	Description   *string                    `json:"description"`
	Collaborative bool                       `json:"collaborative"`
	ExternalURLs  apiExternalURLs            `json:"external_urls"`
	Images        []apiImage                 `json:"images"`
	Owner         apiOwner                   `json:"owner"`
	Items         *apiPage[*apiPlaylistItem] `json:"items"`
	Tracks        *apiPage[*apiPlaylistItem] `json:"tracks"` // deprecated name
}

func (p *apiPlaylist) rows() *apiPage[*apiPlaylistItem] {
	if p.Items != nil {
		return p.Items
	}
	return p.Tracks
}

type apiSearch struct {
	Tracks    *apiPage[*apiTrack]    `json:"tracks"`
	Albums    *apiPage[*apiAlbum]    `json:"albums"`
	Artists   *apiPage[*apiArtist]   `json:"artists"`
	Playlists *apiPage[*apiPlaylist] `json:"playlists"`
}

// apiUser is the current user's profile. On the Personal tier it has no
// email, country or product: Spotify removed them in February 2026. Product
// is still read in case the client ID is on a tier that returns it.
type apiUser struct {
	ID          string     `json:"id"`
	DisplayName *string    `json:"display_name"`
	Images      []apiImage `json:"images"`
	Product     string     `json:"product"`
}

type apiPlayOffset struct {
	URI string `json:"uri,omitempty"`
}

// apiPlayBody is the body of Start/Resume Playback.
type apiPlayBody struct {
	ContextURI string         `json:"context_uri,omitempty"`
	URIs       []string       `json:"uris,omitempty"`
	Offset     *apiPlayOffset `json:"offset,omitempty"`
	PositionMs *int64         `json:"position_ms,omitempty"`
}
