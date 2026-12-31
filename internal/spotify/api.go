package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Limits of the Web API's Personal tier, from its OpenAPI description
// (December 2026). Asking for more than these returns an error from Spotify.
const (
	maxSearchLimit       = 10  // per item type
	maxSearchQuery       = 250 // characters
	maxPageLimit         = 50  // saved albums, saved tracks, playlists, album tracks
	maxPlaylistItemLimit = 100
	maxArtistAlbumLimit  = 10
)

// How hard Swara tries before it gives a 429 or a failure back to the caller.
const (
	requestTimeout  = 15 * time.Second
	maxRateRetries  = 3                // the documentation suggests three to five
	maxRateWait     = 10 * time.Second // longer waits are reported, not slept through
	maxServerRetry  = 2                // for reads only
	quotaDefaultOff = time.Minute      // when a quota answer names no Retry-After
	maxBodyBytes    = 32 << 20
)

// Client is the Web API client. It is safe for concurrent use.
type Client struct {
	auth      *authenticator
	http      *http.Client
	base      string
	cache     *memCache
	now       func() time.Time
	sleep     func(ctx context.Context, d time.Duration) error
	log       *slog.Logger
	userAgent string
	// sem keeps requests from going out in bursts, which is what Spotify's
	// rate limit punishes.
	sem chan struct{}

	mu           sync.Mutex
	blockedUntil time.Time
	blockedQuota bool
	inflight     map[string]*inflightCall
	epoch        int // bumped by reset: older answers belong to another account
}

type inflightCall struct {
	done  chan struct{}
	value any
	err   error
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// reset drops everything remembered from Spotify. Called on sign-out and
// when the client ID changes.
func (c *Client) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	c.inflight = make(map[string]*inflightCall)
	c.cache.clear()
	c.blockedUntil = time.Time{}
	c.blockedQuota = false
}

// remember caches an answer unless the account changed while it was on its way.
func (c *Client) remember(epoch int, key string, value any, etag string, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.epoch == epoch {
		c.cache.put(key, value, etag, ttl, c.now())
	}
}

// blocked reports a 429 window that is still open.
func (c *Client) blocked() *RateLimitError {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.blockedUntil.IsZero() {
		return nil
	}
	left := c.blockedUntil.Sub(c.now())
	if left <= 0 {
		c.blockedUntil = time.Time{}
		c.blockedQuota = false
		return nil
	}
	return &RateLimitError{RetryAfter: left, Quota: c.blockedQuota}
}

func (c *Client) block(d time.Duration, quota bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	until := c.now().Add(d)
	if until.After(c.blockedUntil) {
		c.blockedUntil = until
		c.blockedQuota = quota
	}
}

type apiErrorBody struct {
	Error struct {
		Status  int    `json:"status"`
		Message string `json:"message"`
		Reason  string `json:"reason"`
	} `json:"error"`
}

// allowlistHint is part of the plain-text 403 body the User Management page
// documents for an account that is not on the app's user list.
const allowlistHint = "may not be registered"

func decodeAPIError(status int, path string, body []byte) error {
	e := &APIError{Status: status, Path: path}
	var b apiErrorBody
	if json.Unmarshal(body, &b) == nil && (b.Error.Message != "" || b.Error.Reason != "") {
		e.Message, e.Reason = b.Error.Message, b.Error.Reason
	} else {
		e.Message = strings.TrimSpace(string(bytes.ToValidUTF8(body[:min(len(body), 200)], nil)))
	}
	if status == http.StatusForbidden && strings.Contains(string(body), allowlistHint) {
		return fmt.Errorf("%w: %w", ErrNotAllowlisted, e)
	}
	return e
}

// response is what one finished exchange with the Web API yields.
type response struct {
	status int
	header http.Header
	body   []byte
}

// request sends one Web API call and deals with everything that is not the
// caller's business: the token, one retry after a 401, waiting out a rate
// limit, and retrying a read that failed on Spotify's side.
func (c *Client) request(ctx context.Context, method, rawURL string, body []byte, etag string) (*response, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("spotify: bad request url: %w", err)
	}
	path := u.Path

	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	var refreshed bool
	var rateRetries, serverRetries int
	for {
		if rl := c.blocked(); rl != nil {
			return nil, rl
		}
		token, err := c.auth.accessToken(ctx)
		if err != nil {
			return nil, err
		}
		resp, err := c.send(ctx, method, rawURL, body, etag, token)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if method == http.MethodGet && serverRetries < maxServerRetry {
				serverRetries++
				if serr := c.sleep(ctx, time.Duration(serverRetries)*500*time.Millisecond); serr != nil {
					return nil, serr
				}
				continue
			}
			return nil, fmt.Errorf("spotify: web api %s: %w", path, err)
		}
		c.log.Debug("spotify: web api", "method", method, "path", path, "status", resp.status)

		switch {
		case resp.status == http.StatusUnauthorized:
			// Missing, invalid and expired tokens all look the same: renew
			// once, retry once, then stop.
			if refreshed {
				c.auth.markRejected()
				return nil, fmt.Errorf("%w: %w", ErrReauthRequired, decodeAPIError(resp.status, path, resp.body))
			}
			refreshed = true
			if _, err := c.auth.refresh(ctx, token); err != nil {
				return nil, err
			}
			continue

		case resp.status == http.StatusTooManyRequests:
			wait := parseRetryAfter(resp.header.Get("Retry-After"))
			var b apiErrorBody
			_ = json.Unmarshal(resp.body, &b)
			if b.Error.Reason == "QUOTA_EXCEEDED" {
				// The account's quota is used up: retrying cannot help, so
				// every call is refused locally until the window has passed.
				if wait <= 0 {
					wait = quotaDefaultOff
				}
				c.block(wait, true)
				return nil, &RateLimitError{RetryAfter: wait, Quota: true}
			}
			if wait <= 0 {
				wait = time.Second
			}
			if rateRetries >= maxRateRetries || wait > maxRateWait {
				c.block(wait, false)
				return nil, &RateLimitError{RetryAfter: wait}
			}
			rateRetries++
			if err := c.sleep(ctx, wait); err != nil {
				return nil, err
			}
			continue

		case resp.status >= 500 && method == http.MethodGet && serverRetries < maxServerRetry:
			// Reads are safe to repeat; commands such as "skip" are not.
			serverRetries++
			if err := c.sleep(ctx, time.Duration(serverRetries)*500*time.Millisecond); err != nil {
				return nil, err
			}
			continue
		}
		return resp, nil
	}
}

func (c *Client) send(ctx context.Context, method, rawURL string, body []byte, etag, token string) (*response, error) {
	rctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(rctx, method, rawURL, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, err
	}
	return &response{status: resp.StatusCode, header: resp.Header, body: b}, nil
}

// getJSON reads one resource, through the session cache. ttl says how long
// an answer is served without asking again; after that Swara asks with the
// ETag, so an unchanged resource costs no download.
func getJSON[T any](ctx context.Context, c *Client, path string, q url.Values, ttl time.Duration) (*T, error) {
	rawURL := c.base + path
	if len(q) > 0 {
		rawURL += "?" + q.Encode()
	}
	key := http.MethodGet + " " + rawURL

	entry, fresh := c.cache.get(key, c.now())
	if fresh {
		if v, ok := entry.value.(*T); ok {
			return v, nil
		}
	}

	// Two parts of the interface asking for the same thing share one request.
	c.mu.Lock()
	if call := c.inflight[key]; call != nil {
		c.mu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return nil, call.err
			}
			if v, ok := call.value.(*T); ok {
				return v, nil
			}
			return nil, fmt.Errorf("spotify: web api %s: unexpected answer type", path)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &inflightCall{done: make(chan struct{})}
	c.inflight[key] = call
	epoch := c.epoch
	c.mu.Unlock()

	v, err := fetchJSON[T](ctx, c, epoch, key, rawURL, path, entry, ttl)
	call.value, call.err = v, err
	c.mu.Lock()
	if c.inflight[key] == call {
		delete(c.inflight, key)
	}
	c.mu.Unlock()
	close(call.done)
	return v, err
}

func fetchJSON[T any](ctx context.Context, c *Client, epoch int, key, rawURL, path string, stale *cacheEntry, ttl time.Duration) (*T, error) {
	var etag string
	var cached *T
	if stale != nil && stale.etag != "" {
		if v, ok := stale.value.(*T); ok {
			etag, cached = stale.etag, v
		}
	}
	resp, err := c.request(ctx, http.MethodGet, rawURL, nil, etag)
	if err != nil {
		return nil, err
	}
	switch {
	case resp.status == http.StatusNotModified && cached != nil:
		c.cache.touch(key, ttl, c.now())
		return cached, nil
	case resp.status == http.StatusOK:
		v := new(T)
		if err := json.Unmarshal(resp.body, v); err != nil {
			return nil, fmt.Errorf("spotify: web api %s: cannot read the answer: %w", path, err)
		}
		if ttl > 0 {
			c.remember(epoch, key, v, resp.header.Get("ETag"), ttl)
		}
		return v, nil
	}
	return nil, decodeAPIError(resp.status, path, resp.body)
}

// isStatus reports whether err is a Web API answer with this HTTP status.
func isStatus(err error, status int) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == status
}
