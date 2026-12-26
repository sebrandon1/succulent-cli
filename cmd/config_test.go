package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

func setupTestConfigDir(t *testing.T) func() {
	t.Helper()

	dir := t.TempDir()
	configFile := filepath.Join(dir, ".config", "succulent-cli")

	if err := os.MkdirAll(configFile, 0o750); err != nil {
		t.Fatal(err)
	}

	origHome := os.Getenv("HOME")

	if err := os.Setenv("HOME", dir); err != nil {
		t.Fatal(err)
	}

	return func() {
		os.Setenv("HOME", origHome)
	}
}

func TestConfigSet(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
		env   map[string]string
		want  any
	}{
		{
			name:  "string value preserves unrelated keys",
			key:   "default_email",
			value: "a@b",
			want:  "a@b",
		},
		{
			name:  "boolean value is coerced",
			key:   "verify_ssl",
			value: "true",
			want:  true,
		},
		{
			name:  "environment password is not persisted",
			key:   "default_email",
			value: "a@b",
			env:   map[string]string{"SUCCULENT_REMOTE_PASSWORD": "hunter2"},
			want:  "a@b",
		},
		{
			name:  "rate limit accepts a decimal",
			key:   "rate_limit",
			value: "0.5",
			want:  "0.5",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cleanup := setupTestConfigDir(t)
			defer cleanup()

			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			configPath := filepath.Join(configDir(), "config.yaml")

			// A pre-existing file with an unrelated key and looser permissions.
			if err := os.WriteFile(configPath, []byte("unrelated_key: keep-me\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			if err := configSetCmd.RunE(nil, []string{tt.key, tt.value}); err != nil {
				t.Fatalf("configSetCmd failed: %v", err)
			}

			data, err := os.ReadFile(configPath)
			if err != nil {
				t.Fatal(err)
			}

			var got map[string]any
			if err := yaml.Unmarshal(data, &got); err != nil {
				t.Fatalf("config file is not valid YAML: %v", err)
			}

			if got[tt.key] != tt.want {
				t.Errorf("%s = %v, want %v", tt.key, got[tt.key], tt.want)
			}

			if got["unrelated_key"] != "keep-me" {
				t.Errorf("unrelated_key = %v, want keep-me (existing keys must be preserved)", got["unrelated_key"])
			}

			for _, key := range []string{"remote_password", "quiet", "verbose", "env", "ca_cert", "remote_user", "remote_path"} {
				if _, ok := got[key]; ok {
					t.Errorf("config file must not contain unrelated key %q", key)
				}
			}

			info, err := os.Stat(configPath)
			if err != nil {
				t.Fatal(err)
			}

			if perm := info.Mode().Perm(); perm != 0o600 {
				t.Errorf("config file mode = %o, want 0600", perm)
			}
		})
	}
}

func TestConfigSetCreatesFile(t *testing.T) {
	cleanup := setupTestConfigDir(t)
	defer cleanup()

	if err := configSetCmd.RunE(nil, []string{"url", "https://succulent.example.com"}); err != nil {
		t.Fatalf("configSetCmd failed on missing file: %v", err)
	}

	configPath := filepath.Join(configDir(), "config.yaml")

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}

	var got map[string]any
	if err := yaml.Unmarshal(data, &got); err != nil {
		t.Fatalf("config file is not valid YAML: %v", err)
	}

	if got["url"] != "https://succulent.example.com" {
		t.Errorf("url = %v, want https://succulent.example.com", got["url"])
	}

	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}

	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("config file mode = %o, want 0600", perm)
	}
}

func TestConfigSetRejectsInvalidValue(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
	}{
		{"unknown key", "nope", "x"},
		{"bad boolean", "verify_ssl", "maybe"},
		{"bad integer", "timeout", "soon"},
		{"bad duration", "dial_timeout", "10"},
		{"negative duration", "dial_timeout", "-1s"},
		{"bad rate limit", "rate_limit", "fast"},
		{"negative rate limit", "rate_limit", "-1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cleanup := setupTestConfigDir(t)
			defer cleanup()

			if err := configSetCmd.RunE(nil, []string{tt.key, tt.value}); err == nil {
				t.Fatalf("configSetCmd(%q, %q) = nil, want error", tt.key, tt.value)
			}

			if _, err := os.Stat(filepath.Join(configDir(), "config.yaml")); !os.IsNotExist(err) {
				t.Errorf("config file must not be written when a value is rejected")
			}
		})
	}
}

func TestConfigSetHandlesNullConfig(t *testing.T) {
	for _, content := range []string{"null\n", "~\n", ""} {
		cleanup := setupTestConfigDir(t)

		configPath := filepath.Join(configDir(), "config.yaml")
		if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}

		if err := configSetCmd.RunE(nil, []string{"url", "https://succulent.example.com"}); err != nil {
			t.Fatalf("configSetCmd failed for config %q: %v", content, err)
		}

		data, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatal(err)
		}

		var got map[string]any
		if err := yaml.Unmarshal(data, &got); err != nil {
			t.Fatalf("config file is not valid YAML: %v", err)
		}

		if got["url"] != "https://succulent.example.com" {
			t.Errorf("url = %v for config %q, want https://succulent.example.com", got["url"], content)
		}

		cleanup()
	}
}

func TestConfigSetRejectsCorruptConfig(t *testing.T) {
	cleanup := setupTestConfigDir(t)
	defer cleanup()

	configPath := filepath.Join(configDir(), "config.yaml")

	const corrupt = "not: [valid: yaml"
	if err := os.WriteFile(configPath, []byte(corrupt), 0o600); err != nil {
		t.Fatal(err)
	}

	err := configSetCmd.RunE(nil, []string{"url", "https://succulent.example.com"})
	if err == nil {
		t.Fatal("Expected error for corrupt config file, got nil")
	}

	if !strings.Contains(err.Error(), "parsing config file") {
		t.Errorf("Expected 'parsing config file' error, got: %v", err)
	}

	// The corrupt file must be left untouched rather than clobbered.
	data, readErr := os.ReadFile(configPath)
	if readErr != nil {
		t.Fatal(readErr)
	}

	if string(data) != corrupt {
		t.Errorf("config file was overwritten: %q", data)
	}
}

func TestConfigSetRejectsUnreadableConfig(t *testing.T) {
	cleanup := setupTestConfigDir(t)
	defer cleanup()

	// A directory where the config file should be makes the read fail with
	// something other than ErrNotExist.
	if err := os.MkdirAll(filepath.Join(configDir(), "config.yaml"), 0o750); err != nil {
		t.Fatal(err)
	}

	err := configSetCmd.RunE(nil, []string{"url", "https://succulent.example.com"})
	if err == nil {
		t.Fatal("Expected error for unreadable config file, got nil")
	}

	if !strings.Contains(err.Error(), "reading config file") {
		t.Errorf("Expected 'reading config file' error, got: %v", err)
	}
}

func TestCacheClearCommand(t *testing.T) {
	cleanup := setupTestConfigDir(t)
	defer cleanup()

	cachePath := filepath.Join(configDir(), "cache.json")

	cacheData := map[string]interface{}{
		"environments": map[string]interface{}{
			"env1": map[string]interface{}{
				"info":       map[string]interface{}{"environment": "env1"},
				"fetched_at": time.Now().Format(time.RFC3339),
			},
		},
	}

	data, err := json.Marshal(cacheData)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(cachePath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := cacheClearCmd.RunE(nil, nil); err != nil {
		t.Fatalf("cacheClearCmd failed: %v", err)
	}

	if _, err := os.Stat(cachePath); !os.IsNotExist(err) {
		t.Error("Expected cache file to be deleted")
	}
}

func TestCacheClearCommandEmpty(t *testing.T) {
	cleanup := setupTestConfigDir(t)
	defer cleanup()

	if err := cacheClearCmd.RunE(nil, nil); err != nil {
		t.Fatalf("cacheClearCmd failed on empty cache: %v", err)
	}
}

func TestCacheShowCommand(t *testing.T) {
	cleanup := setupTestConfigDir(t)
	defer cleanup()

	cachePath := filepath.Join(configDir(), "cache.json")

	cacheData := map[string]interface{}{
		"environments": map[string]interface{}{
			"env1": map[string]interface{}{
				"info": map[string]interface{}{
					"environment":   "env1",
					"installer_ip":  "192.168.1.100",
					"creation_date": "2026-08-12",
					"node_count":    3,
				},
				"fetched_at": "2026-08-12T10:00:00Z",
			},
		},
	}

	data, err := json.Marshal(cacheData)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(cachePath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := cacheShowCmd.RunE(nil, nil); err != nil {
		t.Fatalf("cacheShowCmd failed: %v", err)
	}
}

func TestCacheShowCommandShowsServer(t *testing.T) {
	cleanup := setupTestConfigDir(t)
	defer cleanup()

	previousOutput := outputFormat
	outputFormat = outputTable
	t.Cleanup(func() { outputFormat = previousOutput })

	cachePath := filepath.Join(configDir(), "cache.json")
	cacheData := map[string]interface{}{
		"environments": map[string]interface{}{
			"https://succulent.example.com\x1fenv1": map[string]interface{}{
				"info": map[string]interface{}{
					"environment":  "env1",
					"installer_ip": "192.168.1.100",
					"node_count":   3,
				},
				"fetched_at": "2026-08-12T10:00:00Z",
			},
			"legacy-env": map[string]interface{}{
				"info": map[string]interface{}{
					"environment": "legacy-env",
				},
				"fetched_at": "2026-08-12T10:00:00Z",
			},
		},
	}

	data, err := json.Marshal(cacheData)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachePath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	stdout := captureCommandStdout(t)
	if err := cacheShowCmd.RunE(nil, nil); err != nil {
		t.Fatalf("cacheShowCmd failed: %v", err)
	}

	output := stdout()
	for _, want := range []string{"env1", "https://succulent.example.com", "legacy-env", "(legacy)"} {
		if !strings.Contains(output, want) {
			t.Fatalf("cache show output missing %q:\n%s", want, output)
		}
	}
}

func TestCacheShowCommandEmpty(t *testing.T) {
	cleanup := setupTestConfigDir(t)
	defer cleanup()

	if err := cacheShowCmd.RunE(nil, nil); err != nil {
		t.Fatalf("cacheShowCmd failed on empty cache: %v", err)
	}
}

func TestCacheStatusCommand(t *testing.T) {
	cleanup := setupTestConfigDir(t)
	defer cleanup()

	cachePath := filepath.Join(configDir(), "cache.json")

	cacheData := map[string]interface{}{
		"environments": map[string]interface{}{
			"env1": map[string]interface{}{
				"info":       map[string]interface{}{"environment": "env1"},
				"fetched_at": "2026-08-12T10:00:00Z",
			},
			"env2": map[string]interface{}{
				"info":       map[string]interface{}{"environment": "env2"},
				"fetched_at": "2026-08-12T11:00:00Z",
			},
		},
	}

	data, err := json.Marshal(cacheData)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(cachePath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := cacheStatusCmd.RunE(nil, nil); err != nil {
		t.Fatalf("cacheStatusCmd failed: %v", err)
	}
}

func TestCacheStatusCommandNoFile(t *testing.T) {
	cleanup := setupTestConfigDir(t)
	defer cleanup()

	if err := cacheStatusCmd.RunE(nil, nil); err != nil {
		t.Fatalf("cacheStatusCmd failed on missing file: %v", err)
	}
}

func TestCacheShowCorruptJSON(t *testing.T) {
	cleanup := setupTestConfigDir(t)
	defer cleanup()

	cachePath := filepath.Join(configDir(), "cache.json")

	if err := os.WriteFile(cachePath, []byte("{not valid json}"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := cacheShowCmd.RunE(nil, nil)
	if err == nil {
		t.Fatal("Expected error for corrupt JSON, got nil")
	}

	if !strings.Contains(err.Error(), "parsing cache file") {
		t.Errorf("Expected 'parsing cache file' error, got: %v", err)
	}
}

func TestCacheStatusCorruptJSON(t *testing.T) {
	cleanup := setupTestConfigDir(t)
	defer cleanup()

	cachePath := filepath.Join(configDir(), "cache.json")

	if err := os.WriteFile(cachePath, []byte("{not valid json}"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := cacheStatusCmd.RunE(nil, nil)
	if err == nil {
		t.Fatal("Expected error for corrupt JSON, got nil")
	}

	if !strings.Contains(err.Error(), "parsing cache file") {
		t.Errorf("Expected 'parsing cache file' error, got: %v", err)
	}
}

func TestCacheShowCommandJSON(t *testing.T) {
	cleanup := setupTestConfigDir(t)
	defer cleanup()

	cachePath := filepath.Join(configDir(), "cache.json")

	cacheData := map[string]interface{}{
		"environments": map[string]interface{}{
			"env1": map[string]interface{}{
				"info": map[string]interface{}{
					"environment":  "env1",
					"installer_ip": "192.168.1.100",
				},
				"fetched_at": "2026-08-12T10:00:00Z",
			},
		},
	}

	data, err := json.Marshal(cacheData)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(cachePath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	origOutput := outputFormat
	outputFormat = "json"
	t.Cleanup(func() { outputFormat = origOutput })

	if err := cacheShowCmd.RunE(nil, nil); err != nil {
		t.Fatalf("cacheShowCmd with JSON output failed: %v", err)
	}
}

func TestCacheShowCommandEmptyEnvironments(t *testing.T) {
	cleanup := setupTestConfigDir(t)
	defer cleanup()

	cachePath := filepath.Join(configDir(), "cache.json")

	cacheData := map[string]interface{}{
		"environments": map[string]interface{}{},
	}

	data, err := json.Marshal(cacheData)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(cachePath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := cacheShowCmd.RunE(nil, nil); err != nil {
		t.Fatalf("cacheShowCmd failed on empty environments: %v", err)
	}
}

func TestConfigInitTemplateIncludesNewSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	if err := configInitCmd.RunE(configInitCmd, nil); err != nil {
		t.Fatalf("configInitCmd failed: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(configDir(), "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{"submit_timeout", "telemetry", "telemetry_file"} {
		if !strings.Contains(string(data), key) {
			t.Errorf("Expected the config template to mention %s", key)
		}
	}
}

func TestEditorCommandWithArguments(t *testing.T) {
	cmd := editorCommand(context.Background(), "echo --wait", "/tmp/a b/config.yaml")

	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("editor command failed: %v", err)
	}

	if got, want := strings.TrimSpace(string(output)), "--wait /tmp/a b/config.yaml"; got != want {
		t.Fatalf("editor command output = %q, want %q", got, want)
	}
}

func TestEditorCommandDefaultsToVi(t *testing.T) {
	cmd := editorCommand(context.Background(), "", "/tmp/config.yaml")

	if len(cmd.Args) < 3 || !strings.Contains(cmd.Args[2], "vi") {
		t.Fatalf("editor command args = %v, want vi invocation", cmd.Args)
	}
}
