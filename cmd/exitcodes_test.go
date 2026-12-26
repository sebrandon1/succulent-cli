package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/sebrandon1/succulent-cli/lib"
	"github.com/spf13/viper"
)

func TestExitCode(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "nil", err: nil, want: ExitSuccess},
		{name: "generic", err: errors.New("boom"), want: ExitFailure},
		{name: "usage", err: &CLIError{Code: "usage_error", ExitCode: ExitUsage, Err: errors.New("bad flag")}, want: ExitUsage},
		{name: "partial", err: &CLIError{Code: "partial_failure", ExitCode: ExitPartialFailure, Err: errors.New("1 of 2 failed")}, want: ExitPartialFailure},
		{name: "http 404", err: &lib.HTTPStatusError{StatusCode: http.StatusNotFound}, want: ExitNotFound},
		{name: "http 500", err: &lib.HTTPStatusError{StatusCode: http.StatusInternalServerError}, want: ExitFailure},
		{name: "rate limited", err: &lib.RateLimitError{}, want: ExitRateLimited},
		{name: "timeout", err: context.DeadlineExceeded, want: ExitTimeout},
		{name: "required flag", err: errors.New(`required flag(s) "choice" not set`), want: ExitUsage},
		{name: "unknown command", err: errors.New(`unknown command "nope" for "succulent-cli"`), want: ExitUsage},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ExitCode(tt.err); got != tt.want {
				t.Fatalf("ExitCode(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}

func TestPrintJSONError(t *testing.T) {
	previousEnv := envName
	envName = "testenv"
	t.Cleanup(func() { envName = previousEnv })

	stderr := captureFile(t, &os.Stderr)
	printJSONError(&CLIError{Code: "not_found", ExitCode: ExitNotFound, Err: errors.New("environment not found")})
	output := stderr()

	var payload map[string]any
	if err := json.Unmarshal([]byte(output), &payload); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, output)
	}
	if payload["code"] != "not_found" || payload["exit_code"] != float64(ExitNotFound) || payload["environment"] != "testenv" {
		t.Fatalf("payload = %v", payload)
	}
	if payload["error"] != "environment not found" {
		t.Fatalf("error = %v", payload["error"])
	}
}

func TestExecuteJSONErrorForNotFound(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	})
	defer cleanup()

	stderr := captureFile(t, &os.Stderr)
	rootCmd.SetContext(context.Background())
	rootCmd.SetArgs([]string{"get", "info", "--env", "testenv", "--output", "json"})
	err := Execute()
	output := stderr()

	if ExitCode(err) != ExitNotFound {
		t.Fatalf("ExitCode(err) = %d, want %d (err: %v)", ExitCode(err), ExitNotFound, err)
	}

	var payload map[string]any
	if unmarshalErr := json.Unmarshal([]byte(output), &payload); unmarshalErr != nil {
		t.Fatalf("stderr is not JSON: %v\n%s", unmarshalErr, output)
	}
	if payload["code"] != "not_found" || payload["exit_code"] != float64(ExitNotFound) {
		t.Fatalf("payload = %v", payload)
	}
}

func TestExecuteJSONErrorForUsage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	previousEnv := viper.Get("env")
	viper.Set("env", "")
	t.Cleanup(func() { viper.Set("env", previousEnv) })

	stderr := captureFile(t, &os.Stderr)
	rootCmd.SetContext(context.Background())
	rootCmd.SetArgs([]string{"get", "info", "--output", "json"})
	err := Execute()
	output := stderr()

	if ExitCode(err) != ExitUsage {
		t.Fatalf("ExitCode(err) = %d, want %d (err: %v)", ExitCode(err), ExitUsage, err)
	}

	var payload map[string]any
	if unmarshalErr := json.Unmarshal([]byte(output), &payload); unmarshalErr != nil {
		t.Fatalf("stderr is not JSON: %v\n%s", unmarshalErr, output)
	}
	if payload["code"] != "usage_error" || payload["exit_code"] != float64(ExitUsage) {
		t.Fatalf("payload = %v", payload)
	}
	if !strings.Contains(payload["error"].(string), "--env is required") {
		t.Fatalf("error = %v", payload["error"])
	}
}

func TestErrorCode(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "custom CLI code", err: &CLIError{Code: "custom", ExitCode: 1, Err: errors.New("x")}, want: "custom"},
		{name: "empty CLI code", err: &CLIError{ExitCode: 1, Err: errors.New("x")}, want: "error"},
		{name: "rate limited", err: &lib.RateLimitError{}, want: "rate_limited"},
		{name: "timeout", err: context.DeadlineExceeded, want: "timeout"},
		{name: "not found", err: &lib.HTTPStatusError{StatusCode: http.StatusNotFound}, want: "not_found"},
		{name: "server error", err: &lib.HTTPStatusError{StatusCode: http.StatusInternalServerError}, want: "error"},
		{name: "generic", err: errors.New("boom"), want: "error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := errorCode(tt.err); got != tt.want {
				t.Fatalf("errorCode(%v) = %q, want %q", tt.err, got, tt.want)
			}
		})
	}
}

func TestIsUsageMessage(t *testing.T) {
	for _, message := range []string{
		`required flag(s) "choice" not set`,
		`unknown command "nope" for "succulent-cli"`,
		"unknown flag: --nope",
		"flag needs an argument: --env",
		"invalid argument: bad",
	} {
		if !isUsageMessage(errors.New(message)) {
			t.Errorf("isUsageMessage(%q) = false, want true", message)
		}
	}

	if isUsageMessage(errors.New("server exploded")) {
		t.Fatal("isUsageMessage(server exploded) = true, want false")
	}
}

func TestUsageErrorNil(t *testing.T) {
	if err := usageError(nil); err != nil {
		t.Fatalf("usageError(nil) = %v, want nil", err)
	}
}

func TestBatchFailureExitCodes(t *testing.T) {
	previousTargets := selectedEnvironments
	previousOutput := outputFormat
	t.Cleanup(func() {
		selectedEnvironments = previousTargets
		outputFormat = previousOutput
	})
	selectedEnvironments = []string{"env1", "env2"}
	outputFormat = outputTable

	stdout := captureCommandStdout(t)
	partialErr := runForEnvironmentTargets(func(env string) (string, error) {
		if env == "env2" {
			return "", errors.New("failed")
		}
		return "ok", nil
	}, nil, false)
	_ = stdout()

	if ExitCode(partialErr) != ExitPartialFailure {
		t.Fatalf("partial ExitCode = %d, want %d", ExitCode(partialErr), ExitPartialFailure)
	}
	if errorCode(partialErr) != "partial_failure" {
		t.Fatalf("partial errorCode = %q, want partial_failure", errorCode(partialErr))
	}

	stdout = captureCommandStdout(t)
	allErr := runForEnvironmentTargets(func(string) (string, error) {
		return "", errors.New("failed")
	}, nil, false)
	_ = stdout()

	if ExitCode(allErr) != ExitFailure {
		t.Fatalf("all-failed ExitCode = %d, want %d", ExitCode(allErr), ExitFailure)
	}
}
