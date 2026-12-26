package lib

import (
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/sebrandon1/go-toolbox/jsonstore"
)

var cachedEnvNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

// cacheKeySeparator joins the server identity and environment name in a cache
// key. It is an ASCII control character, so it cannot appear in a URL or in a
// validated environment name.
const cacheKeySeparator = "\x1f"

type cachedInfoEntry struct {
	Info      *ClusterInfo `json:"info"`
	FetchedAt time.Time    `json:"fetched_at"`
}

type cacheFile struct {
	Environments map[string]cachedInfoEntry `json:"environments"`
}

type Cache struct {
	serverKey string
	ttl       time.Duration
	store     *jsonstore.Store[cacheFile]
}

// NewCache returns a cache rooted at dir with no server scope. Entries are
// keyed by environment name alone, matching earlier releases. The CLI uses
// NewCacheForServer so two succulent instances cannot share entries.
//
// A ttl of zero or less disables the cache: GetInfo always misses and
// SetInfo/SetMultipleInfo never write, so a run can avoid touching the cache
// file at all.
func NewCache(dir string, ttl time.Duration) *Cache {
	return newCache(dir, "", ttl)
}

// NewCacheForServer returns a cache whose entries are scoped to serverURL.
// Two servers with an environment of the same name get independent entries.
func NewCacheForServer(dir, serverURL string, ttl time.Duration) *Cache {
	return newCache(dir, normalizeServerKey(serverURL), ttl)
}

func newCache(dir, serverKey string, ttl time.Duration) *Cache {
	return &Cache{
		serverKey: serverKey,
		ttl:       ttl,
		// Compact JSON and the cache.json name keep the on-disk format
		// compatible with earlier releases.
		store: jsonstore.New[cacheFile](filepath.Join(dir, "cache.json"), jsonstore.WithIndent(false)),
	}
}

// normalizeServerKey reduces cosmetic URL differences (case in scheme/host,
// trailing slashes) so the same server does not get duplicate cache entries.
func normalizeServerKey(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return strings.TrimRight(raw, "/")
	}

	path := strings.TrimRight(parsed.Path, "/")
	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host) + path
}

// entryKey scopes an environment name to this cache's server. An empty server
// key keeps the legacy environment-only key.
func (c *Cache) entryKey(env string) string {
	if c.serverKey == "" {
		return env
	}

	return c.serverKey + cacheKeySeparator + env
}

// SplitCacheKey separates a stored cache key into server and environment.
// Legacy keys have no server and return an empty server string.
func SplitCacheKey(key string) (server, env string) {
	if idx := strings.LastIndex(key, cacheKeySeparator); idx >= 0 {
		return key[:idx], key[idx+len(cacheKeySeparator):]
	}

	return "", key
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

	entry, ok := cf.Environments[c.entryKey(env)]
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

	cf.Environments[c.entryKey(env)] = cachedInfoEntry{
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
		cf.Environments[c.entryKey(env)] = cachedInfoEntry{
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
	delete(cf.Environments, c.entryKey(env))
	if err := c.save(cf); err != nil {
		return fmt.Errorf("saving cache after invalidating %s: %w", env, err)
	}
	return nil
}

// CachedEnvironments returns the environment names with fresh entries in
// this cache, sorted. Server-scoped keys are reduced to their environment
// name; keys that are not valid environment names are skipped.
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

		_, name := SplitCacheKey(key)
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
