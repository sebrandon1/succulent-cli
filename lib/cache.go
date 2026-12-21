package lib

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/sebrandon1/go-toolbox/jsonstore"
)

var cachedEnvNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

type cachedInfoEntry struct {
	Info      *ClusterInfo `json:"info"`
	FetchedAt time.Time    `json:"fetched_at"`
}

type cacheFile struct {
	Environments map[string]cachedInfoEntry `json:"environments"`
}

type Cache struct {
	dir   string
	ttl   time.Duration
	store *jsonstore.Store[cacheFile]
}

// NewCache returns a cache rooted at dir. A ttl of zero or less disables the
// cache: GetInfo always misses and SetInfo/SetMultipleInfo never write, so a
// run can avoid touching the cache file at all.
func NewCache(dir string, ttl time.Duration) *Cache {
	return &Cache{
		dir: dir,
		ttl: ttl,
		// Compact JSON and the cache.json name keep the on-disk format
		// compatible with earlier releases.
		store: jsonstore.New[cacheFile](filepath.Join(dir, "cache.json"), jsonstore.WithIndent(false)),
	}
}

// cachingEnabled reports whether the cache may read or write entries.
func (c *Cache) cachingEnabled() bool {
	return c.ttl > 0
}

func (c *Cache) load() *cacheFile {
	cf, _ := c.store.LoadOr(cacheFile{Environments: make(map[string]cachedInfoEntry)})

	if cf.Environments == nil {
		cf.Environments = make(map[string]cachedInfoEntry)
	}

	return &cf
}

func (c *Cache) save(cf *cacheFile) error {
	if err := c.store.Save(*cf); err != nil {
		return fmt.Errorf("saving cache: %w", err)
	}

	return nil
}

func (c *Cache) GetInfo(env string) (*ClusterInfo, bool) {
	if !c.cachingEnabled() {
		return nil, false
	}

	cf := c.load()

	entry, ok := cf.Environments[env]
	if !ok {
		return nil, false
	}

	if time.Since(entry.FetchedAt) > c.ttl {
		return nil, false
	}

	return entry.Info, true
}

func (c *Cache) SetInfo(env string, info *ClusterInfo) {
	if !c.cachingEnabled() {
		return
	}

	cf := c.load()

	cf.Environments[env] = cachedInfoEntry{
		Info:      info,
		FetchedAt: time.Now(),
	}

	if err := c.save(cf); err != nil {
		slog.Default().Warn("cache save failed", "err", err)
	}
}

func (c *Cache) SetMultipleInfo(entries map[string]*ClusterInfo) {
	if !c.cachingEnabled() {
		return
	}

	cf := c.load()

	now := time.Now()

	for env, info := range entries {
		cf.Environments[env] = cachedInfoEntry{
			Info:      info,
			FetchedAt: now,
		}
	}

	if err := c.save(cf); err != nil {
		slog.Default().Warn("cache save failed", "err", err)
	}
}

// InvalidateInfo removes the cached info for one environment and persists the
// remaining entries.
func (c *Cache) InvalidateInfo(env string) error {
	cf := c.load()
	delete(cf.Environments, env)
	if err := c.save(cf); err != nil {
		return fmt.Errorf("saving cache after invalidating %s: %w", env, err)
	}
	return nil
}

// CachedEnvironments returns the environment names with fresh entries in
// this cache, sorted. Keys that include a server scope are reduced to their
// environment name; keys that are not valid environment names are skipped.
func (c *Cache) CachedEnvironments() []string {
	if !c.cachingEnabled() {
		return nil
	}

	cf := c.load()
	seen := make(map[string]bool)
	envs := make([]string, 0, len(cf.Environments))

	for key, entry := range cf.Environments {
		if time.Since(entry.FetchedAt) > c.ttl {
			continue
		}

		name := key
		if idx := strings.LastIndexFunc(key, unicode.IsControl); idx >= 0 {
			name = key[idx+1:]
		}

		if !cachedEnvNamePattern.MatchString(name) || seen[name] {
			continue
		}

		seen[name] = true
		envs = append(envs, name)
	}

	sort.Strings(envs)

	return envs
}

func (c *Cache) Clear() error {
	return c.store.Delete()
}
