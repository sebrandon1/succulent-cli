package cmd

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

const testServerVersionJSON = `{"apiVersion":"1.2.3","version":"1.2.3","gitCommit":"abc1234"}`

func serverVersionHandler(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
}

func resetVersionTestState(t *testing.T) {
	t.Helper()

	previous := rootCmd.Version
	t.Cleanup(func() {
		SetVersion(previous)
		_ = rootCmd.PersistentFlags().Set("output", "table")
		// A stderr capture swaps os.Stderr while the command runs, so the slog
		// handler installed during it points at a pipe that is closed by then.
		_ = setupLogger()
	})

	SetVersion("v9.9.9")
}

func TestVersionCommandPrintsCLIAndServer(t *testing.T) {
	cleanup := setupTestServerWithVersion(serverVersionHandler(testServerVersionJSON), okHandler)
	defer cleanup()

	resetVersionTestState(t)

	stdout := captureCommandStdout(t)

	rootCmd.SetArgs([]string{"version", "--output", "table"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	out := stdout()
	for _, want := range []string{"cli: v9.9.9", "server: 1.2.3"} {
		if !strings.Contains(out, want) {
			t.Fatalf("version output = %q, want it to contain %q", out, want)
		}
	}
}

func TestVersionCommandFallsBackToVersionField(t *testing.T) {
	cleanup := setupTestServerWithVersion(serverVersionHandler(`{"version":"2.0.0"}`), okHandler)
	defer cleanup()

	resetVersionTestState(t)

	stdout := captureCommandStdout(t)

	rootCmd.SetArgs([]string{"version", "--output", "table"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if out := stdout(); !strings.Contains(out, "server: 2.0.0") {
		t.Fatalf("version output = %q, want it to contain %q", out, "server: 2.0.0")
	}
}

func TestVersionCommandJSON(t *testing.T) {
	cleanup := setupTestServerWithVersion(serverVersionHandler(testServerVersionJSON), okHandler)
	defer cleanup()

	resetVersionTestState(t)

	stdout := captureCommandStdout(t)

	rootCmd.SetArgs([]string{"version", "--output", "json"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	var got versionInfo
	if err := json.Unmarshal([]byte(stdout()), &got); err != nil {
		t.Fatalf("version --output json did not emit valid JSON: %v", err)
	}

	if got.CLI != "v9.9.9" {
		t.Errorf("cli = %q, want %q", got.CLI, "v9.9.9")
	}

	if got.Server == nil || *got.Server != "1.2.3" {
		t.Errorf("server = %v, want %q", got.Server, "1.2.3")
	}
}

func TestVersionCommandServerUnavailable(t *testing.T) {
	cleanup := setupTestServerWithVersion(serverErrorHandler, okHandler)
	defer cleanup()

	resetVersionTestState(t)

	stdout := captureCommandStdout(t)
	stderr := captureCommandStderr(t)

	rootCmd.SetArgs([]string{"version", "--output", "table"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("an unavailable server should not fail version, got %v", err)
	}

	out := stdout()
	if !strings.Contains(out, "cli: v9.9.9") {
		t.Fatalf("version output = %q, want the CLI version", out)
	}

	if strings.Contains(out, "server:") {
		t.Fatalf("version stdout = %q, want the server warning on stderr", out)
	}

	if got := stderr(); !strings.Contains(got, "server: (unavailable)") {
		t.Fatalf("version stderr = %q, want it to contain %q", got, "server: (unavailable)")
	}
}

func TestVersionCommandInvalidCACert(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	viper.Set("ca_cert", filepath.Join(t.TempDir(), "missing.pem"))
	t.Cleanup(func() { viper.Set("ca_cert", "") })

	resetVersionTestState(t)

	stdout := captureCommandStdout(t)
	stderr := captureCommandStderr(t)

	rootCmd.SetArgs([]string{"version", "--output", "table"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("an unreadable CA certificate should not fail version, got %v", err)
	}

	if out := stdout(); !strings.Contains(out, "cli: v9.9.9") {
		t.Fatalf("version output = %q, want the CLI version", out)
	}

	if got := stderr(); !strings.Contains(got, "server: (unavailable)") {
		t.Fatalf("version stderr = %q, want it to contain %q", got, "server: (unavailable)")
	}
}

func TestVersionCommandJSONServerUnavailable(t *testing.T) {
	cleanup := setupTestServerWithVersion(serverErrorHandler, okHandler)
	defer cleanup()

	resetVersionTestState(t)

	stdout := captureCommandStdout(t)

	rootCmd.SetArgs([]string{"version", "--output", "json"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("an unavailable server should not fail version, got %v", err)
	}

	var got versionInfo
	if err := json.Unmarshal([]byte(stdout()), &got); err != nil {
		t.Fatalf("version --output json did not emit valid JSON: %v", err)
	}

	if got.CLI != "v9.9.9" {
		t.Errorf("cli = %q, want %q", got.CLI, "v9.9.9")
	}

	if got.Server != nil {
		t.Errorf("server = %q, want null when unavailable", *got.Server)
	}
}
