package lib

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCacheSetAndGet(t *testing.T) {
	dir := t.TempDir()
	cache := NewCache(dir, 60*time.Second)

	info := &ClusterInfo{
		Environment: "testenv",
		PlanName:    "testenv",
		InstallerIP: "192.168.1.100",
		Nodes: []NodeInfo{
			{Name: "testenv-installer", Status: StatusUp, IP: "192.168.1.100"},
		},
	}

	cache.SetInfo("testenv", info)

	got, ok := cache.GetInfo("testenv")
	if !ok {
		t.Fatal("Expected cache hit, got miss")
	}

	if got.InstallerIP != "192.168.1.100" {
		t.Errorf("Expected installer IP 192.168.1.100, got %s", got.InstallerIP)
	}

	if len(got.Nodes) != 1 {
		t.Errorf("Expected 1 node, got %d", len(got.Nodes))
	}
}

func TestCacheMiss(t *testing.T) {
	dir := t.TempDir()
	cache := NewCache(dir, 60*time.Second)

	_, ok := cache.GetInfo("nonexistent")
	if ok {
		t.Fatal("Expected cache miss, got hit")
	}
}

func TestCacheExpiry(t *testing.T) {
	dir := t.TempDir()
	cache := NewCache(dir, 1*time.Millisecond)

	info := &ClusterInfo{Environment: "testenv"}
	cache.SetInfo("testenv", info)

	time.Sleep(5 * time.Millisecond)

	_, ok := cache.GetInfo("testenv")
	if ok {
		t.Fatal("Expected cache miss after TTL, got hit")
	}
}

func TestCacheTTLZeroDisablesReadsAndWrites(t *testing.T) {
	dir := t.TempDir()
	cache := NewCache(dir, 0)

	cache.SetInfo("testenv", &ClusterInfo{Environment: "testenv"})

	if _, ok := cache.GetInfo("testenv"); ok {
		t.Fatal("Expected miss with caching disabled, got hit")
	}

	cache.SetMultipleInfo(map[string]*ClusterInfo{"env1": {Environment: "env1"}})

	if _, err := os.Stat(filepath.Join(dir, "cache.json")); !os.IsNotExist(err) {
		t.Errorf("Expected no cache file with caching disabled, got err=%v", err)
	}
}

func TestCacheNegativeTTLDisablesReadsAndWrites(t *testing.T) {
	dir := t.TempDir()
	cache := NewCache(dir, -time.Second)

	cache.SetInfo("testenv", &ClusterInfo{Environment: "testenv"})

	if _, ok := cache.GetInfo("testenv"); ok {
		t.Fatal("Expected miss with a negative TTL, got hit")
	}

	if _, err := os.Stat(filepath.Join(dir, "cache.json")); !os.IsNotExist(err) {
		t.Errorf("Expected no cache file with a negative TTL, got err=%v", err)
	}
}

func TestCacheDisabledIgnoresExistingEntries(t *testing.T) {
	dir := t.TempDir()

	NewCache(dir, time.Minute).SetInfo("testenv", &ClusterInfo{Environment: "testenv"})

	cachePath := filepath.Join(dir, "cache.json")
	before, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatalf("reading seeded cache: %v", err)
	}

	disabled := NewCache(dir, 0)
	if _, ok := disabled.GetInfo("testenv"); ok {
		t.Fatal("Expected miss with caching disabled, got hit")
	}

	disabled.SetInfo("testenv", &ClusterInfo{Environment: "testenv", InstallerIP: "10.0.0.1"})

	after, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatalf("reading cache after disabled write: %v", err)
	}

	if string(before) != string(after) {
		t.Error("Expected the disabled cache to leave the existing cache file untouched")
	}
}

func TestCacheInvalidateWorksWhenDisabled(t *testing.T) {
	dir := t.TempDir()

	NewCache(dir, time.Minute).SetInfo("testenv", &ClusterInfo{Environment: "testenv"})

	disabled := NewCache(dir, 0)
	if err := disabled.InvalidateInfo("testenv"); err != nil {
		t.Fatalf("InvalidateInfo failed: %v", err)
	}

	if _, ok := NewCache(dir, time.Minute).GetInfo("testenv"); ok {
		t.Error("Expected the entry written by an enabled cache to be removed")
	}
}

func TestCacheSetMultiple(t *testing.T) {
	dir := t.TempDir()
	cache := NewCache(dir, 60*time.Second)

	entries := map[string]*ClusterInfo{
		"env1": {Environment: "env1", InstallerIP: "192.168.1.1"},
		"env2": {Environment: "env2", InstallerIP: "192.168.1.2"},
	}

	cache.SetMultipleInfo(entries)

	got1, ok1 := cache.GetInfo("env1")
	if !ok1 {
		t.Fatal("Expected cache hit for env1")
	}

	if got1.InstallerIP != "192.168.1.1" {
		t.Errorf("Expected env1 IP 192.168.1.1, got %s", got1.InstallerIP)
	}

	got2, ok2 := cache.GetInfo("env2")
	if !ok2 {
		t.Fatal("Expected cache hit for env2")
	}

	if got2.InstallerIP != "192.168.1.2" {
		t.Errorf("Expected env2 IP 192.168.1.2, got %s", got2.InstallerIP)
	}
}

func TestCacheInvalidateInfoPreservesOtherEntries(t *testing.T) {
	dir := t.TempDir()
	cache := NewCache(dir, 60*time.Second)
	cache.SetMultipleInfo(map[string]*ClusterInfo{
		"env1": {Environment: "env1", InstallerIP: "192.168.1.1"},
		"env2": {Environment: "env2", InstallerIP: "192.168.1.2"},
	})

	if err := cache.InvalidateInfo("env1"); err != nil {
		t.Fatalf("InvalidateInfo() error = %v", err)
	}

	reloaded := NewCache(dir, 60*time.Second)
	if _, ok := reloaded.GetInfo("env1"); ok {
		t.Fatal("invalidated environment still has a cache hit")
	}
	if got, ok := reloaded.GetInfo("env2"); !ok || got.InstallerIP != "192.168.1.2" {
		t.Fatalf("remaining environment cache entry = %+v, hit = %t; want env2 preserved", got, ok)
	}
}

func TestCacheInvalidateInfoReportsPersistenceFailure(t *testing.T) {
	cacheDir := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(cacheDir, []byte("file blocks cache directory"), 0o600); err != nil {
		t.Fatal(err)
	}

	cache := NewCache(cacheDir, 60*time.Second)
	if err := cache.InvalidateInfo("testenv"); err == nil {
		t.Fatal("InvalidateInfo() error = nil, want persistence error")
	}
}

func TestCacheClear(t *testing.T) {
	dir := t.TempDir()
	cache := NewCache(dir, 60*time.Second)

	cache.SetInfo("testenv", &ClusterInfo{Environment: "testenv"})

	if err := cache.Clear(); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}

	_, ok := cache.GetInfo("testenv")
	if ok {
		t.Fatal("Expected cache miss after clear, got hit")
	}
}

func TestCacheEmptyDir(t *testing.T) {
	dir := t.TempDir()
	cache := NewCache(dir, 60*time.Second)

	_, ok := cache.GetInfo("anything")
	if ok {
		t.Fatal("Expected cache miss on empty cache dir")
	}
}

func TestCacheCorruptJSON(t *testing.T) {
	dir := t.TempDir()
	cache := NewCache(dir, 60*time.Second)

	if err := os.WriteFile(filepath.Join(dir, "cache.json"), []byte("{not valid json}"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, ok := cache.GetInfo("anything")
	if ok {
		t.Fatal("Expected cache miss for corrupt JSON, got hit")
	}

	cache.SetInfo("testenv", &ClusterInfo{Environment: "testenv"})

	got, ok := cache.GetInfo("testenv")
	if !ok {
		t.Fatal("Expected cache hit after set, got miss")
	}

	if got.Environment != "testenv" {
		t.Errorf("Expected environment 'testenv', got %s", got.Environment)
	}
}

func TestCacheSaveFailureLogsWarning(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "readonly")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	cache := NewCache(dir, 60*time.Second)
	cache.SetInfo("testenv", &ClusterInfo{Environment: "testenv"})

	if err := os.Chmod(dir, 0o444); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { os.Chmod(dir, 0o750) })

	cache.SetInfo("testenv2", &ClusterInfo{Environment: "testenv2"})
	cache.SetMultipleInfo(map[string]*ClusterInfo{
		"testenv3": {Environment: "testenv3"},
	})
}

func TestCacheServerIsolation(t *testing.T) {
	dir := t.TempDir()

	serverA := NewCacheForServer(dir, "https://succulent-a.example.com", time.Minute)
	serverB := NewCacheForServer(dir, "https://succulent-b.example.com", time.Minute)

	serverA.SetInfo("env1", &ClusterInfo{Environment: "env1", InstallerIP: "10.0.0.1"})
	serverB.SetInfo("env1", &ClusterInfo{Environment: "env1", InstallerIP: "10.0.0.2"})
	serverA.SetMultipleInfo(map[string]*ClusterInfo{
		"env2": {Environment: "env2", InstallerIP: "10.0.0.3"},
	})

	if _, ok := serverB.GetInfo("env2"); ok {
		t.Fatal("server B read an entry written only for server A")
	}

	gotA, ok := serverA.GetInfo("env1")
	if !ok || gotA.InstallerIP != "10.0.0.1" {
		t.Fatalf("server A cache = %+v, %v; want 10.0.0.1", gotA, ok)
	}

	gotB, ok := serverB.GetInfo("env1")
	if !ok || gotB.InstallerIP != "10.0.0.2" {
		t.Fatalf("server B cache = %+v, %v; want 10.0.0.2", gotB, ok)
	}

	// A legacy, unscoped cache must not see server-scoped entries, and a
	// server-scoped cache must not see legacy entries.
	legacy := NewCache(dir, time.Minute)
	if _, ok := legacy.GetInfo("env1"); ok {
		t.Fatal("legacy cache unexpectedly read a server-scoped entry")
	}

	legacy.SetInfo("legacy-env", &ClusterInfo{Environment: "legacy-env"})
	if _, ok := serverA.GetInfo("legacy-env"); ok {
		t.Fatal("server-scoped cache unexpectedly read a legacy entry")
	}

	// Invalidation is scoped to one server.
	if err := serverA.InvalidateInfo("env1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := serverA.GetInfo("env1"); ok {
		t.Fatal("server A entry still present after invalidation")
	}
	if _, ok := serverB.GetInfo("env1"); !ok {
		t.Fatal("server B entry was invalidated by server A")
	}
}

func TestNormalizeServerKey(t *testing.T) {
	cases := map[string]string{
		"https://Succulent.Example.com/":      "https://succulent.example.com",
		"https://succulent.example.com":       "https://succulent.example.com",
		"HTTPS://SUCCULENT.EXAMPLE.COM/path/": "https://succulent.example.com/path",
		"succulent.example.com":               "succulent.example.com",
		"://bad":                              "://bad",
		"":                                    "",
	}

	for input, want := range cases {
		if got := normalizeServerKey(input); got != want {
			t.Errorf("normalizeServerKey(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSplitCacheKey(t *testing.T) {
	server, env := SplitCacheKey("https://succulent.example.com" + cacheKeySeparator + "env1")
	if server != "https://succulent.example.com" || env != "env1" {
		t.Fatalf("SplitCacheKey() = %q, %q", server, env)
	}

	server, env = SplitCacheKey("legacy-env")
	if server != "" || env != "legacy-env" {
		t.Fatalf("SplitCacheKey(legacy) = %q, %q", server, env)
	}
}

func TestCachedEnvironments(t *testing.T) {
	cache := NewCache(t.TempDir(), time.Minute)
	cache.SetInfo("env2", &ClusterInfo{Environment: "env2"})
	cache.SetInfo("env1", &ClusterInfo{Environment: "env1"})
	cache.SetInfo("not a valid env", &ClusterInfo{Environment: "not a valid env"})

	got := cache.CachedEnvironments()
	want := []string{"env1", "env2"}

	if len(got) != len(want) {
		t.Fatalf("CachedEnvironments() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("CachedEnvironments() = %v, want %v", got, want)
		}
	}
}

func TestCachedEnvironmentsExpire(t *testing.T) {
	cache := NewCache(t.TempDir(), time.Millisecond)
	cache.SetInfo("env1", &ClusterInfo{Environment: "env1"})

	time.Sleep(5 * time.Millisecond)

	if got := cache.CachedEnvironments(); len(got) != 0 {
		t.Fatalf("CachedEnvironments() = %v, want expired entries omitted", got)
	}
}

func TestCachedEnvironmentsDisabled(t *testing.T) {
	cache := NewCache(t.TempDir(), 0)
	cache.SetInfo("env1", &ClusterInfo{Environment: "env1"})

	if got := cache.CachedEnvironments(); got != nil {
		t.Fatalf("CachedEnvironments() = %v, want nil when caching is disabled", got)
	}
}

func TestCachedEnvironmentsStripsServerScope(t *testing.T) {
	cache := NewCache(t.TempDir(), time.Minute)
	cf := cache.load()
	cf.Environments["https://succulent.example.com\x1fenv9"] = cachedInfoEntry{
		Info:      &ClusterInfo{Environment: "env9"},
		FetchedAt: time.Now(),
	}
	if err := cache.save(cf); err != nil {
		t.Fatal(err)
	}

	got := cache.CachedEnvironments()
	if len(got) != 1 || got[0] != "env9" {
		t.Fatalf("CachedEnvironments() = %v, want [env9]", got)
	}
}
