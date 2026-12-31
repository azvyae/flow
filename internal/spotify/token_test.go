package spotify

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// fakeKeyring is an in-memory keychain, so tests never touch the real one.
type fakeKeyring struct {
	mu     sync.Mutex
	broken error
	data   map[string]string
}

func (k *fakeKeyring) Get(service, user string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.broken != nil {
		return "", k.broken
	}
	v, ok := k.data[service+"/"+user]
	if !ok {
		return "", errKeyringNotFound
	}
	return v, nil
}

func (k *fakeKeyring) Set(service, user, secret string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.broken != nil {
		return k.broken
	}
	if k.data == nil {
		k.data = map[string]string{}
	}
	k.data[service+"/"+user] = secret
	return nil
}

func (k *fakeKeyring) Delete(service, user string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.broken != nil {
		return k.broken
	}
	if _, ok := k.data[service+"/"+user]; !ok {
		return errKeyringNotFound
	}
	delete(k.data, service+"/"+user)
	return nil
}

func sampleToken() *Token {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	return &Token{ClientID: "client", AccessToken: "access", RefreshToken: "refresh", Scope: "a b", Expiry: at.Add(time.Hour), AuthorizedAt: at}
}

func sameToken(a, b *Token) bool {
	return a != nil && b != nil && a.ClientID == b.ClientID && a.AccessToken == b.AccessToken && a.RefreshToken == b.RefreshToken &&
		a.Scope == b.Scope && a.Expiry.Equal(b.Expiry) && a.AuthorizedAt.Equal(b.AuthorizedAt)
}

func TestTokenStores(t *testing.T) {
	stores := map[string]func(t *testing.T) TokenStore{
		"memory": func(*testing.T) TokenStore { return &MemoryStore{} },
		"file": func(t *testing.T) TokenStore {
			return &FileStore{Path: filepath.Join(t.TempDir(), "sub", "token.json")}
		},
		"keychain": func(*testing.T) TokenStore { return &KeychainStore{backend: &fakeKeyring{}} },
		"fallback": func(t *testing.T) TokenStore {
			return newFallbackStore(&KeychainStore{backend: &fakeKeyring{}}, &FileStore{Path: filepath.Join(t.TempDir(), "token.json")})
		},
	}
	for name, make := range stores {
		t.Run(name, func(t *testing.T) {
			s := make(t)
			ctx := context.Background()
			if got, err := s.Load(ctx); got != nil || err != nil {
				t.Fatalf("empty store: %+v, %v", got, err)
			}
			if err := s.Delete(ctx); err != nil {
				t.Fatalf("deleting nothing: %v", err)
			}
			want := sampleToken()
			if err := s.Save(ctx, want); err != nil {
				t.Fatal(err)
			}
			got, err := s.Load(ctx)
			if err != nil || !sameToken(got, want) {
				t.Fatalf("loaded %+v, %v", got, err)
			}
			if err := s.Delete(ctx); err != nil {
				t.Fatal(err)
			}
			if got, err := s.Load(ctx); got != nil || err != nil {
				t.Fatalf("after delete: %+v, %v", got, err)
			}
		})
	}
}

func TestFileStoreIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "swara", "spotify-token.json")
	s := &FileStore{Path: path}
	if err := s.Save(context.Background(), sampleToken()); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" { // Windows has no permission bits; the folder is the user's own
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Errorf("token file mode = %o, want 600", perm)
		}
		di, _ := os.Stat(filepath.Dir(path))
		if perm := di.Mode().Perm(); perm != 0o700 {
			t.Errorf("token folder mode = %o, want 700", perm)
		}
	}
	// Saving again replaces the file without leaving temporary ones behind.
	if err := s.Save(context.Background(), sampleToken()); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("files in the token folder: %v", entries)
	}
}

func TestFallbackStoreUsesTheFileOnlyWithoutAKeychain(t *testing.T) {
	ctx := context.Background()
	ring := &fakeKeyring{}
	file := &FileStore{Path: filepath.Join(t.TempDir(), "token.json")}
	s := newFallbackStore(&KeychainStore{backend: ring}, file)

	if err := s.Save(ctx, sampleToken()); err != nil {
		t.Fatal(err)
	}
	if s.Kind() != StoreKeychain {
		t.Fatalf("kind = %q, want keychain", s.Kind())
	}
	if _, err := os.Stat(file.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the token was also written to a file although the keychain works")
	}

	// The keychain stops answering (no Secret Service on this session).
	ring.broken = errors.New("no keychain here")
	if err := s.Save(ctx, sampleToken()); err != nil {
		t.Fatalf("save without a keychain: %v", err)
	}
	if s.Kind() != StoreFile {
		t.Fatalf("kind = %q, want file", s.Kind())
	}
	if got, err := s.Load(ctx); err != nil || !sameToken(got, sampleToken()) {
		t.Fatalf("load from the file: %+v, %v", got, err)
	}

	// It comes back: the next save moves the token and removes the file.
	ring.broken = nil
	if err := s.Save(ctx, sampleToken()); err != nil {
		t.Fatal(err)
	}
	if s.Kind() != StoreKeychain {
		t.Fatalf("kind = %q, want keychain", s.Kind())
	}
	if _, err := os.Stat(file.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the file copy outlived the move to the keychain")
	}

	// A fresh session without any keychain reports the file before saving.
	fresh := newFallbackStore(&KeychainStore{backend: &fakeKeyring{broken: errors.New("none")}}, &FileStore{Path: filepath.Join(t.TempDir(), "t.json")})
	if got, err := fresh.Load(ctx); got != nil || err != nil || fresh.Kind() != StoreFile {
		t.Fatalf("fresh: %+v, %v, kind %q", got, err, fresh.Kind())
	}
	// Delete clears both places.
	_ = s.Save(ctx, sampleToken())
	_ = file.Save(ctx, sampleToken())
	if err := s.Delete(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := file.Load(ctx); got != nil {
		t.Error("delete left the file")
	}
	if _, err := ring.Get(keyringService, keyringUser); !errors.Is(err, errKeyringNotFound) {
		t.Error("delete left the keychain entry")
	}
}

func TestKeychainCallRespectsTheContext(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := keyringCall(ctx, func() (string, error) {
		<-block // a keychain waiting for the user to unlock it
		return "", nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestRefreshExpiry(t *testing.T) {
	tok := sampleToken()
	if want := tok.AuthorizedAt.Add(180 * 24 * time.Hour); !tok.RefreshExpiry().Equal(want) {
		t.Errorf("refresh expiry = %v, want %v", tok.RefreshExpiry(), want)
	}
	if !(&Token{}).RefreshExpiry().IsZero() {
		t.Error("an unknown approval time must give no expiry")
	}
}
