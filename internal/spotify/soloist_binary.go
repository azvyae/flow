package spotify

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// SoloistLifetime is how long a Soloist build works after its build date.
// After that it exits with code 10 and a newer build has to be installed.
const SoloistLifetime = 90 * 24 * time.Hour

// SoloistDownloadPage is the only place Swara sends users for Soloist.
// Spotify forbids redistributing the archives or binaries, so Swara links
// to this page and never downloads anything itself.
const SoloistDownloadPage = "https://developer.spotify.com/documentation/soloist/reference/downloads-and-updates"

// BinaryInfo describes a Soloist executable.
type BinaryInfo struct {
	Path string
	// Version is the version number found in the output of --version, or
	// that output's first line when no number is recognised.
	Version string
	// BuiltAt is the build time found in the output of --version; zero when
	// none is recognised.
	BuiltAt time.Time
	// ExpiresAt is BuiltAt plus 90 days; zero when BuiltAt is unknown.
	ExpiresAt time.Time
	// Raw is what --version printed, trimmed.
	Raw string
}

// Expired reports whether the build is past its 90 days at the given time.
// It is false when the build date is unknown.
func (b BinaryInfo) Expired(now time.Time) bool {
	return !b.ExpiresAt.IsZero() && !now.Before(b.ExpiresAt)
}

func soloistFileName() string {
	if runtime.GOOS == "windows" {
		return "soloist.exe"
	}
	return "soloist"
}

// FindSoloist locates the Soloist executable: the configured path first (a
// folder is accepted and searched for the executable), then $PATH. It never
// downloads anything.
func FindSoloist(configured string) (string, error) {
	configured = strings.TrimSpace(configured)
	if configured != "" {
		p, err := filepath.Abs(configured)
		if err != nil {
			return "", fmt.Errorf("%w: %s: %w", ErrSoloistNotFound, configured, err)
		}
		fi, err := os.Stat(p)
		if err == nil && fi.IsDir() {
			p = filepath.Join(p, soloistFileName())
			fi, err = os.Stat(p)
		}
		switch {
		case err == nil && isExecutableFile(fi, p):
			return p, nil
		case err == nil:
			return "", fmt.Errorf("%w: %s cannot be run", ErrSoloistInvalid, p)
		case !errors.Is(err, os.ErrNotExist):
			return "", fmt.Errorf("%w: %s: %w", ErrSoloistNotFound, p, err)
		}
		// The configured file is gone; a copy on $PATH still counts.
	}
	p, err := exec.LookPath("soloist")
	if err != nil {
		if configured != "" {
			return "", fmt.Errorf("%w: %s does not exist", ErrSoloistNotFound, configured)
		}
		return "", ErrSoloistNotFound
	}
	if abs, aerr := filepath.Abs(p); aerr == nil {
		p = abs
	}
	return p, nil
}

// InspectSoloist runs "soloist --version" and reads the version and the
// build date from it. Exit code 10 means the build has expired.
func InspectSoloist(ctx context.Context, path string) (BinaryInfo, error) {
	info := BinaryInfo{Path: path}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	hideWindow(cmd)
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	info.Raw = strings.TrimSpace(string(out[:min(len(out), 4096)]))
	info.Version, info.BuiltAt = parseSoloistVersion(info.Raw, time.Now())
	if !info.BuiltAt.IsZero() {
		info.ExpiresAt = info.BuiltAt.Add(SoloistLifetime)
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == ExitCodeExpired {
			return info, ErrSoloistExpired
		}
		if ctx.Err() != nil {
			return info, fmt.Errorf("%w: %s did not answer --version", ErrSoloistInvalid, path)
		}
		return info, fmt.Errorf("%w: %s --version: %w", ErrSoloistInvalid, path, err)
	}
	if info.Raw == "" {
		return info, fmt.Errorf("%w: %s --version printed nothing", ErrSoloistInvalid, path)
	}
	return info, nil
}

var (
	reVersion   = regexp.MustCompile(`(?:^|[^0-9.])(\d+(?:\.\d+){2,3})(?:[^0-9.]|$)`)
	reTimestamp = regexp.MustCompile(`\b(\d{4}-\d{2}-\d{2})[T ](\d{2}:\d{2}:\d{2})(Z|[+-]\d{2}:?\d{2})?`)
	reEpoch     = regexp.MustCompile(`\b(1[6-9]\d{8}|[2-3]\d{9})\b`)
	reDateDash  = regexp.MustCompile(`\b(20\d{2})-(\d{2})-(\d{2})\b`)
	reDatePlain = regexp.MustCompile(`\b(20\d{2})(\d{2})(\d{2})\b`)
)

// soloistEpoch is before the first Soloist release (August 2026); a date
// earlier than this in --version is not a build date.
var soloistEpoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// parseSoloistVersion reads a version number and a build time out of the
// text "soloist --version" prints. Spotify documents what that text
// contains ("the Spotify Soloist version, build timestamp, build
// identifiers, platform, and architecture") but not its layout, so the
// build time is looked for in the forms a timestamp is commonly written:
// ISO 8601, Unix seconds, and a plain date. Anything not recognised stays
// unknown rather than guessed.
func parseSoloistVersion(out string, now time.Time) (version string, built time.Time) {
	if m := reVersion.FindStringSubmatch(out); m != nil {
		version = m[1]
	}
	if version == "" {
		if line, _, _ := strings.Cut(out, "\n"); line != "" {
			version = strings.TrimSpace(line)
			if len(version) > 80 {
				version = version[:80]
			}
		}
	}
	plausible := func(t time.Time) bool {
		return !t.Before(soloistEpoch) && t.Before(now.Add(48*time.Hour))
	}
	if m := reTimestamp.FindStringSubmatch(out); m != nil {
		zone := m[3]
		if zone == "" {
			zone = "Z"
		}
		if len(zone) == 5 { // +0100 -> +01:00
			zone = zone[:3] + ":" + zone[3:]
		}
		if t, err := time.Parse(time.RFC3339, m[1]+"T"+m[2]+zone); err == nil && plausible(t) {
			return version, t.UTC()
		}
	}
	for _, m := range reEpoch.FindAllString(out, -1) {
		if n, err := strconv.ParseInt(m, 10, 64); err == nil {
			if t := time.Unix(n, 0).UTC(); plausible(t) {
				return version, t
			}
		}
	}
	for _, re := range []*regexp.Regexp{reDateDash, reDatePlain} {
		for _, m := range re.FindAllStringSubmatch(out, -1) {
			if t, err := time.Parse("2006-01-02", m[1]+"-"+m[2]+"-"+m[3]); err == nil && plausible(t) {
				return version, t.UTC()
			}
		}
	}
	return version, time.Time{}
}
