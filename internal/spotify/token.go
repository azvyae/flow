package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/zalando/go-keyring"
)

// RefreshTokenLifetime is how long Spotify keeps a refresh token valid,
// counted from the moment the user approved the app. Refreshing does not
// extend it ("Refresh Tokens" in the Web API documentation).
const RefreshTokenLifetime = 180 * 24 * time.Hour

// Token is what Swara keeps of a Web API sign-in. It is the only Spotify
// data that is ever written outside memory.
type Token struct {
	ClientID     string    `json:"client_id"` // the client ID it was issued to
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	Scope        string    `json:"scope"`         // space-separated scopes Spotify granted
	Expiry       time.Time `json:"expiry"`        // when the access token stops working
	AuthorizedAt time.Time `json:"authorized_at"` // when the user approved: the refresh token dies 180 days later
}

// RefreshExpiry is when the refresh token stops working and the user has to
// sign in again. Zero when the approval time is unknown.
func (t *Token) RefreshExpiry() time.Time {
	if t == nil || t.AuthorizedAt.IsZero() {
		return time.Time{}
	}
	return t.AuthorizedAt.Add(RefreshTokenLifetime)
}

// Token storage kinds reported by TokenStore.Kind.
const (
	StoreKeychain = "keychain" // the OS keychain: Secret Service, macOS Keychain, Windows Credential Manager
	StoreFile     = "file"     // a file only the user can read, used when no keychain answers
	StoreMemory   = "memory"   // nothing is kept after exit
)

// TokenStore keeps the user's token between runs.
type TokenStore interface {
	// Load returns the stored token, or nil and no error when there is none.
	Load(ctx context.Context) (*Token, error)
	Save(ctx context.Context, t *Token) error
	Delete(ctx context.Context) error
	// Kind says where the token currently lives: StoreKeychain, StoreFile or
	// StoreMemory. The interface shows it so that a file fallback is never
	// silent.
	Kind() string
}

// MemoryStore keeps the token for the session only.
type MemoryStore struct {
	mu sync.Mutex
	t  *Token
}

// Load implements TokenStore.
func (m *MemoryStore) Load(context.Context) (*Token, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.t == nil {
		return nil, nil
	}
	c := *m.t
	return &c, nil
}

// Save implements TokenStore.
func (m *MemoryStore) Save(_ context.Context, t *Token) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := *t
	m.t = &c
	return nil
}

// Delete implements TokenStore.
func (m *MemoryStore) Delete(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.t = nil
	return nil
}

// Kind implements TokenStore.
func (m *MemoryStore) Kind() string { return StoreMemory }

// FileStore keeps the token in one file with mode 0600. It exists for
// systems without a keychain (for example a Linux session with no Secret
// Service) and is never the first choice.
type FileStore struct {
	Path string
}

// Load implements TokenStore.
func (f *FileStore) Load(context.Context) (*Token, error) {
	b, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("spotify: read token file: %w", err)
	}
	var t Token
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, fmt.Errorf("spotify: token file is damaged: %w", err)
	}
	return &t, nil
}

// Save implements TokenStore. The file is written next to its final place
// and renamed, so a crash never leaves half a token.
func (f *FileStore) Save(_ context.Context, t *Token) error {
	b, err := json.Marshal(t)
	if err != nil {
		return fmt.Errorf("spotify: encode token: %w", err)
	}
	dir := filepath.Dir(f.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("spotify: token folder: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".token-*")
	if err != nil {
		return fmt.Errorf("spotify: token file: %w", err)
	}
	name := tmp.Name()
	// CreateTemp already uses 0600; Chmod makes that independent of umask.
	werr := tmp.Chmod(0o600)
	if werr == nil {
		_, werr = tmp.Write(b)
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(name, f.Path)
	}
	if werr != nil {
		_ = os.Remove(name)
		return fmt.Errorf("spotify: write token file: %w", werr)
	}
	return nil
}

// Delete implements TokenStore.
func (f *FileStore) Delete(context.Context) error {
	if err := os.Remove(f.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("spotify: remove token file: %w", err)
	}
	return nil
}

// Kind implements TokenStore.
func (f *FileStore) Kind() string { return StoreFile }

// keyringBackend is the part of an OS keychain Swara needs. It is an
// interface so tests never touch the real keychain.
type keyringBackend interface {
	Get(service, user string) (string, error)
	Set(service, user, secret string) error
	Delete(service, user string) error
}

// errKeyringNotFound is what a backend returns for a missing entry.
var errKeyringNotFound = keyring.ErrNotFound

// osKeyring is the real keychain: Secret Service over D-Bus on Linux and the
// BSDs, the Keychain on macOS, the Credential Manager on Windows.
type osKeyring struct{}

func (osKeyring) Get(service, user string) (string, error) { return keyring.Get(service, user) }
func (osKeyring) Set(service, user, secret string) error   { return keyring.Set(service, user, secret) }
func (osKeyring) Delete(service, user string) error        { return keyring.Delete(service, user) }

const (
	keyringService = "Swara"
	keyringUser    = "spotify-token"
)

// KeychainStore keeps the token in the OS keychain.
type KeychainStore struct {
	backend keyringBackend
}

// NewKeychainStore returns a store on the OS keychain.
func NewKeychainStore() *KeychainStore { return &KeychainStore{backend: osKeyring{}} }

// keyringCall runs fn off the caller's goroutine, because a keychain may
// wait for the user to unlock it and has no way to be cancelled.
func keyringCall[T any](ctx context.Context, fn func() (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	ch := make(chan result, 1)
	go func() {
		v, err := fn()
		ch <- result{v, err}
	}()
	select {
	case r := <-ch:
		return r.v, r.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

// Load implements TokenStore.
func (k *KeychainStore) Load(ctx context.Context) (*Token, error) {
	s, err := keyringCall(ctx, func() (string, error) { return k.backend.Get(keyringService, keyringUser) })
	if errors.Is(err, errKeyringNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("spotify: keychain: %w", err)
	}
	var t Token
	if err := json.Unmarshal([]byte(s), &t); err != nil {
		return nil, fmt.Errorf("spotify: keychain entry is damaged: %w", err)
	}
	return &t, nil
}

// Save implements TokenStore.
func (k *KeychainStore) Save(ctx context.Context, t *Token) error {
	b, err := json.Marshal(t)
	if err != nil {
		return fmt.Errorf("spotify: encode token: %w", err)
	}
	_, err = keyringCall(ctx, func() (struct{}, error) {
		return struct{}{}, k.backend.Set(keyringService, keyringUser, string(b))
	})
	if err != nil {
		return fmt.Errorf("spotify: keychain: %w", err)
	}
	return nil
}

// Delete implements TokenStore.
func (k *KeychainStore) Delete(ctx context.Context) error {
	_, err := keyringCall(ctx, func() (struct{}, error) {
		return struct{}{}, k.backend.Delete(keyringService, keyringUser)
	})
	if err != nil && !errors.Is(err, errKeyringNotFound) {
		return fmt.Errorf("spotify: keychain: %w", err)
	}
	return nil
}

// Kind implements TokenStore.
func (k *KeychainStore) Kind() string { return StoreKeychain }

// fallbackStore prefers the keychain and uses a 0600 file only when the
// keychain does not answer. Kind reports which one holds the token now.
type fallbackStore struct {
	keychain TokenStore
	file     TokenStore

	mu   sync.Mutex
	kind string
}

// NewDefaultTokenStore returns the store Swara uses: the OS keychain, with a
// file named spotify-token.json (mode 0600) in dir as the fallback when no
// keychain exists.
func NewDefaultTokenStore(dir string) TokenStore {
	return newFallbackStore(NewKeychainStore(), &FileStore{Path: filepath.Join(dir, "spotify-token.json")})
}

func newFallbackStore(keychain, file TokenStore) *fallbackStore {
	return &fallbackStore{keychain: keychain, file: file, kind: StoreKeychain}
}

func (s *fallbackStore) setKind(kind string) {
	s.mu.Lock()
	s.kind = kind
	s.mu.Unlock()
}

// Kind implements TokenStore.
func (s *fallbackStore) Kind() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.kind
}

// Load implements TokenStore.
func (s *fallbackStore) Load(ctx context.Context) (*Token, error) {
	t, kerr := s.keychain.Load(ctx)
	if kerr == nil && t != nil {
		s.setKind(StoreKeychain)
		return t, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	ft, ferr := s.file.Load(ctx)
	if ferr != nil {
		return nil, ferr
	}
	switch {
	case ft != nil:
		s.setKind(StoreFile)
	case kerr != nil:
		// No token anywhere and the keychain does not work: the next Save
		// will land in the file, so say so already.
		s.setKind(StoreFile)
	default:
		s.setKind(StoreKeychain)
	}
	return ft, nil
}

// Save implements TokenStore.
func (s *fallbackStore) Save(ctx context.Context, t *Token) error {
	if err := s.keychain.Save(ctx, t); err == nil {
		s.setKind(StoreKeychain)
		// A copy left from an earlier fallback must not outlive the move.
		_ = s.file.Delete(ctx)
		return nil
	} else if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := s.file.Save(ctx, t); err != nil {
		return err
	}
	s.setKind(StoreFile)
	return nil
}

// Delete implements TokenStore. Both places are cleared: a sign-out must
// leave nothing behind.
func (s *fallbackStore) Delete(ctx context.Context) error {
	kerr := s.keychain.Delete(ctx)
	ferr := s.file.Delete(ctx)
	if ferr != nil {
		return ferr
	}
	if kerr != nil && s.Kind() == StoreKeychain {
		return kerr
	}
	return nil
}
