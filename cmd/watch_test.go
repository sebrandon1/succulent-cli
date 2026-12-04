package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func resetWatchFlags(t *testing.T) {
	t.Helper()

	// --wait flags are shared with kubeconfig fetch, so a leaked value from an
	// earlier test would corrupt this one.
	maxWaitMinutes = defaultMaxWaitMinutes
	pollIntervalSecs = defaultPollIntervalSecs

	t.Cleanup(func() {
		pollIntervalSecs = defaultPollIntervalSecs
		maxWaitMinutes = defaultMaxWaitMinutes
		watchEnvType = watchTypeAuto
		controlPlaneOnly = false
		_ = watchCmd.Flags().Set("poll-interval", "0")
		_ = watchCmd.Flags().Set("max-wait", fmt.Sprint(defaultMaxWaitMinutes))
		_ = watchCmd.Flags().Set("type", watchTypeAuto)
	})
}

// resetFetchFlags resets the --wait flags shared with kubeconfig fetch, which
// leak across tests when a command parses them.
func resetFetchFlags(t *testing.T) {
	t.Helper()

	maxWaitMinutes = defaultMaxWaitMinutes
	pollIntervalSecs = defaultPollIntervalSecs

	t.Cleanup(func() {
		pollIntervalSecs = defaultPollIntervalSecs
		maxWaitMinutes = defaultMaxWaitMinutes
		_ = fetchKubeconfigCmd.Flags().Set("max-wait", fmt.Sprint(defaultMaxWaitMinutes))
		_ = fetchKubeconfigCmd.Flags().Set("poll-interval", "0")
	})
}

func TestValidateWatchEnvType(t *testing.T) {
	for _, valid := range watchEnvTypes {
		if err := validateWatchEnvType(valid); err != nil {
			t.Errorf("validateWatchEnvType(%q) = %v, want nil", valid, err)
		}
	}

	err := validateWatchEnvType("hypershift")
	if err == nil || !strings.Contains(err.Error(), "--type must be one of auto, mno, ztp") {
		t.Fatalf("validateWatchEnvType() error = %v, want the accepted values", err)
	}
}

// runWatch executes the root command with args already set and returns its
// parsed CommandResult.
func runWatch(t *testing.T) (CommandResult, error) {
	t.Helper()

	stdout := captureCommandStdout(t)
	err := rootCmd.Execute()
	if err != nil {
		return CommandResult{}, err
	}

	var result CommandResult
	if unmarshalErr := json.Unmarshal([]byte(stdout()), &result); unmarshalErr != nil {
		t.Fatalf("output %q is not valid result JSON: %v", stdout(), unmarshalErr)
	}
	return result, nil
}

func TestWatchCommandStreamsZTPEnvironment(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ztp_log/testenv":
			_, _ = io.WriteString(w, ztpNewHeader+"TASK [deploy] ***\nok: [hub]\n\nPLAY RECAP ***\nhub : ok=5 unreachable=0 failed=0\n")
		case "/infoplan/testenv":
			_, _ = fmt.Fprint(w, testInfoHTML)
		default:
			http.NotFound(w, r)
		}
	})
	defer cleanup()

	resetWatchFlags(t)
	resetOutputFormat(t)

	rootCmd.SetArgs([]string{"watch", "--env", "testenv", "--type", "ztp", "--max-wait", "1", "--output", "json", "--poll-interval", "5"})
	result, err := runWatch(t)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if result.Status != "ready" || !strings.Contains(result.Message, "playbook finished; cluster ready") {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestWatchCommandAutoDetectsZTPEnvironment(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ztp_log/testenv":
			_, _ = io.WriteString(w, ztpNewHeader+"TASK [deploy] ***\nok: [hub]\n\nPLAY RECAP ***\nhub : ok=5 unreachable=0 failed=0\n")
		case "/infoplan/testenv":
			_, _ = fmt.Fprint(w, testInfoHTML)
		default:
			http.NotFound(w, r)
		}
	})
	defer cleanup()

	resetWatchFlags(t)
	resetOutputFormat(t)

	rootCmd.SetArgs([]string{"watch", "--env", "testenv", "--max-wait", "1", "--output", "json", "--poll-interval", "5"})
	result, err := runWatch(t)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if result.Status != "ready" || !strings.Contains(result.Message, "playbook finished; cluster ready") {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestWatchCommandRejectsUnknownType(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	resetWatchFlags(t)

	rootCmd.SetArgs([]string{"watch", "--env", "testenv", "--type", "hypershift"})
	err := rootCmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "--type must be one of auto, mno, ztp") {
		t.Fatalf("Execute() error = %v, want the --type validation error", err)
	}
}

func TestWatchCommandTypeMNONeverStreams(t *testing.T) {
	logRequests := 0
	cleanup := setupTestServer(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ztp_log/testenv":
			logRequests++
			http.NotFound(w, r)
		default:
			_, _ = fmt.Fprint(w, testInfoHTML)
		}
	})
	defer cleanup()

	resetWatchFlags(t)
	resetOutputFormat(t)

	rootCmd.SetArgs([]string{"watch", "--env", "testenv", "--type", "mno", "--max-wait", "1", "--output", "json", "--poll-interval", "5"})
	result, err := runWatch(t)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if logRequests != 0 || result.Status != "ready" || !strings.Contains(result.Message, "192.168.1.100") {
		t.Fatalf("--type mno should only poll node status: requests = %d, result = %+v", logRequests, result)
	}
}

func TestWatchCommandAutoFallsBackToPollingWhenNoZTPLog(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ztp_log/testenv":
			http.NotFound(w, r)
		default:
			_, _ = fmt.Fprint(w, testInfoHTML)
		}
	})
	defer cleanup()

	resetWatchFlags(t)
	resetOutputFormat(t)

	rootCmd.SetArgs([]string{"watch", "--env", "testenv", "--max-wait", "1", "--output", "json", "--poll-interval", "5"})
	result, err := runWatch(t)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if result.Status != "ready" || !strings.Contains(result.Message, "192.168.1.100") {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestWatchCommandRejectsPollIntervalBelowMinimum(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	resetWatchFlags(t)

	rootCmd.SetArgs([]string{"watch", "--env", "testenv", "--poll-interval", "1"})

	err := rootCmd.Execute()
	if err == nil {
		t.Fatal("expected an error for a poll interval below the minimum")
	}
	if !strings.Contains(err.Error(), "--poll-interval must be 0 (adaptive) or at least 5 seconds") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWatchCommandJSON(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/infoplan/testenv" {
			http.NotFound(w, r)
			return
		}

		_, _ = fmt.Fprint(w, testInfoHTML)
	})
	defer cleanup()

	resetWatchFlags(t)
	resetOutputFormat(t)

	stdout := captureCommandStdout(t)
	stderr := captureCommandStderr(t)

	rootCmd.SetArgs([]string{"watch", "--env", "testenv", "--max-wait", "1", "--output", "json", "--poll-interval", "5"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	_ = stderr()

	var result CommandResult
	if err := json.Unmarshal([]byte(stdout()), &result); err != nil {
		t.Fatalf("output is not valid CommandResult JSON: %v", err)
	}

	if result.Status != "ready" || result.Environment != "testenv" || !strings.Contains(result.Message, "192.168.1.100") {
		t.Fatalf("unexpected result: %+v", result)
	}
}
