package cmd

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHypershiftProvisionCommand(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"hypershift", "provision", "--env", "testenv", "--owner", "testuser", "--email", "test@example.com", "--sno-tag", "4.17", "--hcp-tag", "4.17", "--confirm"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestHypershiftProvisionCommandNoConfirm(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	confirmHS = false
	rootCmd.SetArgs([]string{"hypershift", "provision", "--env", "testenv", "--owner", "testuser", "--email", "test@example.com", "--sno-tag", "4.17", "--hcp-tag", "4.17"})

	if err := rootCmd.Execute(); err == nil {
		t.Fatal("Expected error without --confirm, got nil")
	}
}

func TestHypershiftProvisionCommandServerError(t *testing.T) {
	cleanup := setupTestServer(serverErrorHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"hypershift", "provision", "--env", "testenv", "--owner", "testuser", "--email", "test@example.com", "--sno-tag", "4.17", "--hcp-tag", "4.17", "--confirm"})

	if err := rootCmd.Execute(); err == nil {
		t.Fatal("Expected error for server 500, got nil")
	}
}

func TestHypershiftProvisionCommandInvalidTag(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"hypershift", "provision", "--env", "testenv", "--owner", "testuser", "--email", "test@example.com", "--sno-tag", "4.17", "--hcp-tag", "4.x", "--confirm"})

	err := rootCmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "invalid --hcp-tag") {
		t.Fatalf("Expected an invalid --hcp-tag error, got %v", err)
	}
}

func TestHypershiftKubeconfigCommand(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("apiVersion: v1\nkind: Config\nclusters: []\ncontexts: []\nusers: []\n"))
	})
	defer cleanup()

	dest := filepath.Join(t.TempDir(), "kubeconfig")
	rootCmd.SetArgs([]string{"hypershift", "kubeconfig", "--env", "testenv", "--choice", "management", "--dest", dest})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}

	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("Expected kubeconfig file at %s, got error: %v", dest, err)
	}
}

func TestHypershiftProvisionDryRunWithoutConfirm(t *testing.T) {
	requests, cleanup := provisionDryRunServer(t)
	defer cleanup()

	t.Cleanup(func() {
		dryRunHS = false
		_ = hsProvisionCmd.Flags().Set("dry-run", "false")
	})

	stdout := captureCommandStdout(t)
	rootCmd.SetArgs([]string{"hypershift", "provision", "--env", "testenv", "--owner", "testuser", "--email", "test@example.com", "--sno-tag", "4.17", "--hcp-tag", "4.17", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("dry run should not require --confirm, got %v", err)
	}

	if out := stdout(); !strings.Contains(out, "[dry-run] Would provision Hypershift") {
		t.Fatalf("unexpected dry-run output: %q", out)
	}

	if *requests != 0 {
		t.Fatalf("dry run submitted %d request(s), want 0", *requests)
	}
}
