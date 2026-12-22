package lib

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ForecastCache remembers expected output per (provider, site, date) on disk so
// reruns do not call the provider again. Only completed past days are cached:
// today and later can still change.
type ForecastCache struct {
	path string
	mu   sync.Mutex
	data map[string]float64
}

// OpenForecastCache loads the cache at path. A missing or corrupt file gives
// an empty cache (it is only an optimization).
func OpenForecastCache(path string) *ForecastCache {
	c := &ForecastCache{path: path, data: map[string]float64{}}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &c.data)
		if c.data == nil {
			c.data = map[string]float64{}
		}
	}
	return c
}

func cacheKey(provider, siteKey, date string) string { return provider + "|" + siteKey + "|" + date }

// Save writes the cache atomically with owner-only permissions.
func (c *ForecastCache) Save() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, err := json.Marshal(c.data)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(c.path), ".forecast-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), c.path)
}

// CachedProvider wraps a Provider with a ForecastCache.
type CachedProvider struct {
	Inner Provider
	Cache *ForecastCache
	Now   func() time.Time
}

// Name implements Provider.
func (p CachedProvider) Name() string { return p.Inner.Name() }

// DailyExpectedWh serves from the cache when every past day in the range is
// cached and the range has no open days; otherwise it asks the inner provider
// once and caches the completed past days it returns.
func (p CachedProvider) DailyExpectedWh(ctx context.Context, site Site, from, to time.Time) (map[string]float64, error) {
	now := time.Now()
	if p.Now != nil {
		now = p.Now()
	}
	today := now.Format("2006-01-02")
	siteKey := site.CacheKey()

	out := map[string]float64{}
	complete := true
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		day := d.Format("2006-01-02")
		p.Cache.mu.Lock()
		v, ok := p.Cache.data[cacheKey(p.Name(), siteKey, day)]
		p.Cache.mu.Unlock()
		if day >= today || !ok {
			complete = false
			continue
		}
		out[day] = v
	}
	if complete {
		return out, nil
	}

	fresh, err := p.Inner.DailyExpectedWh(ctx, site, from, to)
	if err != nil {
		return nil, err
	}
	p.Cache.mu.Lock()
	for day, v := range fresh {
		if day < today {
			p.Cache.data[cacheKey(p.Name(), siteKey, day)] = v
		}
	}
	p.Cache.mu.Unlock()
	_ = p.Cache.Save() // best effort
	return fresh, nil
}
