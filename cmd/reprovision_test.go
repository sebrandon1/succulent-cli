package cmd

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func resetSubmitTimeoutFlag(t *testing.T) {
	t.Helper()

	t.Cleanup(func() {
		_ = reprovisionCmd.Flags().Set("submit-timeout", defaultSubmitTimeout.String())
		confirmReprovision = false
	})
}

func TestReprovisionSubmitTimeoutReportsUnknownOutcome(t *testing.T) {
	cleanup := setupTestServer(func(_ http.ResponseWriter, r *http.Request) {
		// Outlive the client's 20ms timeout, but stay bounded so the test
		// server can shut down.
		select {
		case <-r.Context().Done():
		case <-time.After(200 * time.Millisecond):
		}
	})
	defer cleanup()

	resetSubmitTimeoutFlag(t)

	rootCmd.SetArgs([]string{
		"reprovision", "--env", "testenv",
		"--email", "test@example.com", "--owner", "testuser", "--ocp-tag", "4.17",
		"--confirm", "--submit-timeout", "20ms",
	})

	err := rootCmd.Execute()
	if err == nil {
		t.Fatal("Expected a timeout error, got nil")
	}

	for _, want := range []string{"may still be working on it", "succulent-cli watch --env testenv"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("timeout error = %q, want it to contain %q", err.Error(), want)
		}
	}
}

func TestReprovisionRejectsNonPositiveSubmitTimeout(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	resetSubmitTimeoutFlag(t)

	rootCmd.SetArgs([]string{
		"reprovision", "--env", "testenv",
		"--email", "test@example.com", "--owner", "testuser", "--ocp-tag", "4.17",
		"--confirm", "--submit-timeout", "0s",
	})

	err := rootCmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "submit_timeout must be greater than 0") {
		t.Fatalf("Expected a submit_timeout validation error, got %v", err)
	}
}

func TestReprovisionServerErrorKeepsSubmissionHint(t *testing.T) {
	cleanup := setupTestServer(serverErrorHandler)
	defer cleanup()

	resetSubmitTimeoutFlag(t)

	rootCmd.SetArgs([]string{
		"reprovision", "--env", "testenv",
		"--email", "test@example.com", "--owner", "testuser", "--ocp-tag", "4.17",
		"--confirm",
	})

	err := rootCmd.Execute()
	if err == nil {
		t.Fatal("Expected an error for a server 500, got nil")
	}

	if !strings.Contains(err.Error(), "submitting reprovision request") {
		t.Errorf("error = %q, want it to mention submitting the request", err.Error())
	}
}
