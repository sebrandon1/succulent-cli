package cmd

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sebrandon1/succulent-cli/lib"
)

func TestPrintJSON(t *testing.T) {
	data := struct {
		Name string `json:"name"`
	}{Name: "test"}

	if err := printJSON(data); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestDefaultDestPath(t *testing.T) {
	path, err := defaultDestPath("myenv", "kubeconfig")
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}

	if !strings.HasSuffix(path, filepath.Join("Downloads", "succulent", "myenv", "kubeconfig")) {
		t.Errorf("Expected path ending with Downloads/succulent/myenv/kubeconfig, got %s", path)
	}
}

func TestResolveOwnerEmail(t *testing.T) {
	tests := []struct {
		name      string
		owner     string
		email     string
		wantOwner string
		wantEmail string
		wantErr   string
	}{
		{
			name:      "both provided",
			owner:     "myuser",
			email:     "user@example.com",
			wantOwner: "myuser",
			wantEmail: "user@example.com",
		},
		{
			name:    "owner missing",
			owner:   "",
			email:   "user@example.com",
			wantErr: "--owner is required",
		},
		{
			name:    "email missing",
			owner:   "myuser",
			email:   "",
			wantErr: "--email is required",
		},
		{
			name:    "both missing",
			owner:   "",
			email:   "",
			wantErr: "--owner is required",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			owner, email, err := resolveOwnerEmail(tc.owner, tc.email)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("Expected error containing %q, got nil", tc.wantErr)
				}

				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("Expected error containing %q, got %q", tc.wantErr, err.Error())
				}

				return
			}

			if err != nil {
				t.Fatalf("Expected no error, got %v", err)
			}

			if owner != tc.wantOwner {
				t.Errorf("Expected owner %q, got %q", tc.wantOwner, owner)
			}

			if email != tc.wantEmail {
				t.Errorf("Expected email %q, got %q", tc.wantEmail, email)
			}
		})
	}
}

func TestSaveKubeconfig(t *testing.T) {
	validKubeconfig := []byte("apiVersion: v1\nkind: Config\nclusters: []\ncontexts: []\nusers: []\n")

	t.Run("with explicit dest", func(t *testing.T) {
		dir := t.TempDir()
		dest := filepath.Join(dir, "subdir", "kubeconfig")

		got, err := saveKubeconfig(validKubeconfig, dest, "myenv", "suffix")
		if err != nil {
			t.Fatalf("Expected no error, got %v", err)
		}

		if got != dest {
			t.Errorf("Expected dest %q, got %q", dest, got)
		}

		data, err := os.ReadFile(dest)
		if err != nil {
			t.Fatalf("Expected file to exist: %v", err)
		}

		if string(data) != string(validKubeconfig) {
			t.Errorf("Expected content %q, got %q", validKubeconfig, data)
		}
	})

	t.Run("with default dest", func(t *testing.T) {
		got, err := saveKubeconfig(validKubeconfig, "", "myenv", "test-kubeconfig")
		if err != nil {
			t.Fatalf("Expected no error, got %v", err)
		}

		if !strings.HasSuffix(got, filepath.Join("Downloads", "succulent", "myenv", "test-kubeconfig")) {
			t.Errorf("Expected path ending with Downloads/succulent/myenv/test-kubeconfig, got %s", got)
		}

		_ = os.Remove(got)
	})

	t.Run("replaces an existing file and enforces 0600", func(t *testing.T) {
		dir := t.TempDir()
		dest := filepath.Join(dir, "kubeconfig")
		if err := os.WriteFile(dest, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}

		if _, err := saveKubeconfig(validKubeconfig, dest, "myenv", "suffix"); err != nil {
			t.Fatalf("saveKubeconfig() error = %v", err)
		}

		info, err := os.Stat(dest)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %o, want 600", info.Mode().Perm())
		}

		data, err := os.ReadFile(dest)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != string(validKubeconfig) {
			t.Fatalf("content = %q, want new kubeconfig", data)
		}
	})

	t.Run("invalid kubeconfig rejected", func(t *testing.T) {
		dir := t.TempDir()
		dest := filepath.Join(dir, "bad-kubeconfig")

		_, err := saveKubeconfig([]byte("<html>error</html>"), dest, "myenv", "suffix")
		if err == nil {
			t.Fatal("Expected error for invalid kubeconfig, got nil")
		}

		if _, statErr := os.Stat(dest); !os.IsNotExist(statErr) {
			t.Error("Invalid kubeconfig should not have been written to disk")
		}
	})
}

func TestConfigDir(t *testing.T) {
	dir := configDir()
	if dir == "" {
		t.Fatal("Expected non-empty config dir")
	}

	if !strings.HasSuffix(dir, ".config/succulent-cli") {
		t.Errorf("Expected path ending with .config/succulent-cli, got %s", dir)
	}
}

func TestPrintDryRun(t *testing.T) {
	t.Run("with form data", func(t *testing.T) {
		data := url.Values{
			"email": {"user@example.com"},
			"tag":   {"4.17"},
		}
		printDryRun("reprovision", "myenv", data)
	})

	t.Run("without form data", func(t *testing.T) {
		printDryRun("delete", "myenv", nil)
	})
}

func TestValidateOCPTag(t *testing.T) {
	tests := []struct {
		tag     string
		wantErr bool
	}{
		{"", false},
		{"4.17", false},
		{"5.0", false},
		{"4.17.0", false},
		{"4.17.0-0.nightly-2026-05-20-123456", false},
		{"4.15.0-rc.1", false},
		{"latest", true},
		{"nightly", true},
		{"4.17.0.0", true},
		{"abc", true},
		{"4", true},
	}

	for _, tt := range tests {
		t.Run(tt.tag, func(t *testing.T) {
			err := validateOCPTag(tt.tag, "--ocp-tag")
			if (err != nil) != tt.wantErr {
				t.Errorf("validateOCPTag(%q) error = %v, wantErr %v", tt.tag, err, tt.wantErr)
			}
		})
	}
}

func TestResolveOwnerEmailValidation(t *testing.T) {
	_, _, err := resolveOwnerEmail("user", "not-an-email")
	if err == nil {
		t.Fatal("Expected error for email without @")
	}

	if !strings.Contains(err.Error(), "must contain @") {
		t.Errorf("Expected 'must contain @' in error, got: %v", err)
	}
}

func TestFilterDetails(t *testing.T) {
	details := []lib.EnvironmentDetail{
		{Name: "env1", Status: "active", Group: "Lab-A", Owner: "alice"},
		{Name: "env2", Status: "partial", Group: "Lab-B", Owner: "bob"},
		{Name: "env3", Status: "active", Group: "Lab-A", Owner: "carol"},
	}

	tests := []struct {
		name      string
		filter    string
		wantCount int
		wantErr   string
	}{
		{"filter by status", "status=active", 2, ""},
		{"filter by name", "name=env2", 1, ""},
		{"filter by group", "group=Lab-A", 2, ""},
		{"filter by owner", "owner=bob", 1, ""},
		{"case insensitive match", "STATUS=Active", 2, ""},
		{"no match", "name=nonexistent", 0, ""},
		{"invalid format no equals", "noequalssign", 0, "invalid filter format"},
		{"unknown key", "foo=bar", 0, "unknown filter key"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := filterDetails(details, tt.filter)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("Expected error containing %q, got nil", tt.wantErr)
				}

				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("Expected error containing %q, got: %v", tt.wantErr, err)
				}

				return
			}

			if err != nil {
				t.Fatalf("Expected no error, got %v", err)
			}

			if len(result) != tt.wantCount {
				t.Errorf("Expected %d results, got %d", tt.wantCount, len(result))
			}
		})
	}
}

func TestSortDetails(t *testing.T) {
	makeDetails := func() []lib.EnvironmentDetail {
		return []lib.EnvironmentDetail{
			{Name: "charlie", Status: "partial", Group: "Lab-B", NodesUp: 1},
			{Name: "alpha", Status: "active", Group: "Lab-A", NodesUp: 5},
			{Name: "bravo", Status: "empty", Group: "Lab-C", NodesUp: 3},
		}
	}

	tests := []struct {
		sortBy    string
		wantFirst string
	}{
		{"name", "alpha"},
		{"status", "active"},
		{"group", "Lab-A"},
		{"nodes-up", "alpha"},
		{"unknown", "alpha"},
	}

	for _, tt := range tests {
		t.Run(tt.sortBy, func(t *testing.T) {
			d := makeDetails()
			sortDetails(d, tt.sortBy)

			var got string

			switch tt.sortBy {
			case "group":
				got = d[0].Group
			case "status":
				got = d[0].Status
			default:
				got = d[0].Name
			}

			if got != tt.wantFirst {
				t.Errorf("sortDetails(%q): first element = %q, want %q", tt.sortBy, got, tt.wantFirst)
			}
		})
	}
}

func TestValidateNumericFlag(t *testing.T) {
	tests := []struct {
		value   string
		wantErr bool
	}{
		{"50", false},
		{"0", false},
		{"abc", true},
		{"3.5", true},
		{"", true},
	}

	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			err := validateNumericFlag(tt.value, "test-flag")
			if (err != nil) != tt.wantErr {
				t.Errorf("validateNumericFlag(%q) error = %v, wantErr %v", tt.value, err, tt.wantErr)
			}
		})
	}
}
