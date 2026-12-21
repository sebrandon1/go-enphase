package lib

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultTelemetryCacheTTL is the cache lifetime for latest_telemetry, which
// only changes about once a minute server-side.
const DefaultTelemetryCacheTTL = 60 * time.Second

// responseCache stores raw cloud response bodies on disk, keyed by URL and
// query parameters. Only paths that contain one of its markers are cached.
type responseCache struct {
	dir     string
	ttl     time.Duration
	markers []string
	now     func() time.Time
}

func (rc *responseCache) applies(url string) bool {
	for _, m := range rc.markers {
		if strings.Contains(url, m) {
			return true
		}
	}
	return false
}

func (rc *responseCache) file(key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(rc.dir, hex.EncodeToString(sum[:])+".json")
}

// get returns a cached body younger than the TTL.
func (rc *responseCache) get(key string) ([]byte, bool) {
	p := rc.file(key)
	info, err := os.Stat(p)
	if err != nil || rc.now().Sub(info.ModTime()) > rc.ttl {
		return nil, false
	}
	b, err := os.ReadFile(p)
	return b, err == nil
}

// put stores a body; failures are ignored because caching is best-effort.
func (rc *responseCache) put(key string, body []byte) {
	if err := os.MkdirAll(rc.dir, 0o700); err != nil {
		return
	}
	_ = os.WriteFile(rc.file(key), body, 0o600)
}
