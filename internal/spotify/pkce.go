package spotify

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
)

// randomURLSafe returns n random bytes as unpadded base64url text.
func randomURLSafe(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("spotify: random bytes: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// newVerifier returns a PKCE code verifier: 64 random bytes give 86
// characters from the allowed set, inside the 43 to 128 the flow requires.
func newVerifier() (string, error) { return randomURLSafe(64) }

// challengeS256 derives the code challenge: base64url(SHA-256(verifier)),
// without padding.
func challengeS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// newState returns the random value that ties a callback to its request.
func newState() (string, error) { return randomURLSafe(24) }
