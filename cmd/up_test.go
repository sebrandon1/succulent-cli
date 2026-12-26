package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func resetUpTestState(t *testing.T) {
	t.Helper()

	upDest = ""
	upNoWait = false
	upPrintExport = false
	upKubeconfigChoice = "management"
	watchAfterProvision = false
	provisionWaitMinutes = defaultMaxWaitMinutes
	provisionPollIntervalSecs = defaultPollIntervalSecs
	provisionControlPlaneOnly = false
	confirmSNO = false
	dryRunSNO = false
	snoOwner = ""
	snoEmail = ""
	snoOCPTag = ""
	snoRelease = "nightly"
	snoFullTag = ""
	snoFullImage = ""
	confirmZTP = false
	dryRunZTP = false
	ztpType = "sno"
	confirmHS = false
	dryRunHS = false
	confirmReprovision = false
	dryRunReprovision = false
	reprovVersion = "nightly"
	selectedEnvironments = nil
	commandOutput = nil

	t.Cleanup(func() {
		upDest = ""
		upNoWait = false
		upPrintExport = false
		upKubeconfigChoice = "management"
		watchAfterProvision = false
		provisionWaitMinutes = defaultMaxWaitMinutes
		provisionPollIntervalSecs = defaultPollIntervalSecs
		provisionControlPlaneOnly = false
		confirmSNO = false
		dryRunSNO = false
		snoOwner = ""
		snoEmail = ""
		snoOCPTag = ""
		snoRelease = "nightly"
		snoFullTag = ""
		snoFullImage = ""
		confirmZTP = false
		dryRunZTP = false
		ztpType = "sno"
		confirmHS = false
		confirmReprovision = false
		dryRunReprovision = false
		reprovVersion = "nightly"
		selectedEnvironments = nil
		commandOutput = nil
	})
}

func upTestServer(t *testing.T, requests *atomic.Int32) func() {
	t.Helper()

	return setupTestServer(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sno/testenv":
			if requests != nil {
				requests.Add(1)
			}
			w.WriteHeader(http.StatusOK)
		case "/infoplan/testenv":
			if requests != nil {
				requests.Add(1)
			}
			_, _ = w.Write([]byte(testInfoHTML))
		case "/sno_kubeconfig/testenv":
			if requests != nil {
				requests.Add(1)
			}
			_, _ = w.Write([]byte(testKubeconfigYAML))
		default:
			http.NotFound(w, r)
		}
	})
}

func TestUpSNOProvisionsWaitsAndFetchesKubeconfig(t *testing.T) {
	resetUpTestState(t)
	cleanup := upTestServer(t, nil)
	defer cleanup()

	dest := filepath.Join(t.TempDir(), "kubeconfig")
	stdout := captureCommandStdout(t)
	rootCmd.SetArgs([]string{
		"up", "sno", "--env", "testenv",
		"--owner", "testuser", "--email", "test@example.com", "--ocp-tag", "4.17",
		"--confirm", "--max-wait", "1", "--poll-interval", "5",
		"--dest", dest, "--print-export", "--output", "table",
	})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	output := stdout()

	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("kubeconfig was not written: %v", err)
	}
	if !strings.Contains(output, "export KUBECONFIG="+dest) {
		t.Fatalf("output missing export line:\n%s", output)
	}
}

func TestUpSNOJSONOutput(t *testing.T) {
	resetUpTestState(t)
	cleanup := upTestServer(t, nil)
	defer cleanup()

	dest := filepath.Join(t.TempDir(), "kubeconfig")
	stdout := captureCommandStdout(t)
	rootCmd.SetArgs([]string{
		"up", "sno", "--env", "testenv",
		"--owner", "testuser", "--email", "test@example.com", "--ocp-tag", "4.17",
		"--confirm", "--max-wait", "1", "--poll-interval", "5",
		"--dest", dest, "--print-export", "--output", "json",
	})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	var result upJSONOutput
	if err := json.Unmarshal([]byte(stdout()), &result); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	if result.Status != "ready" || len(result.Environments) != 1 || result.Environments[0] != "testenv" {
		t.Fatalf("result = %+v, want ready/testenv", result)
	}
	if len(result.Provision) == 0 || len(result.Kubeconfig) == 0 {
		t.Fatalf("result missing provision or kubeconfig payloads: %+v", result)
	}
	if len(result.Exports) != 1 || result.Exports[0] != "export KUBECONFIG="+dest {
		t.Fatalf("exports = %v, want the destination", result.Exports)
	}
}

func TestUpSNONoWaitSkipsKubeconfig(t *testing.T) {
	resetUpTestState(t)
	var requests atomic.Int32
	cleanup := upTestServer(t, &requests)
	defer cleanup()

	stdout := captureCommandStdout(t)
	rootCmd.SetArgs([]string{
		"up", "sno", "--env", "testenv",
		"--owner", "testuser", "--email", "test@example.com", "--ocp-tag", "4.17",
		"--confirm", "--no-wait", "--output", "json",
	})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	var result upJSONOutput
	if err := json.Unmarshal([]byte(stdout()), &result); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	if result.Status != "submitted" || len(result.Kubeconfig) != 0 {
		t.Fatalf("result = %+v, want submitted without kubeconfig", result)
	}
	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want only the provision request", requests.Load())
	}
}

func TestUpDryRunTypes(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "sno", args: []string{"up", "sno", "--env", "testenv", "--owner", "u", "--email", "u@example.com", "--ocp-tag", "4.17", "--dry-run"}},
		{name: "ztp", args: []string{"up", "ztp", "--env", "testenv", "--owner", "u", "--email", "u@example.com", "--sno-tag", "4.17", "--spoke-tag", "4.17", "--dry-run"}},
		{name: "hypershift", args: []string{"up", "hypershift", "--env", "testenv", "--owner", "u", "--email", "u@example.com", "--sno-tag", "4.17", "--hcp-tag", "4.17", "--dry-run"}},
		{name: "mno", args: []string{"up", "mno", "--env", "testenv", "--owner", "u", "--email", "u@example.com", "--ocp-tag", "4.17", "--dry-run"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetUpTestState(t)
			var requests atomic.Int32
			cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.WriteHeader(http.StatusOK)
			})
			defer cleanup()

			stdout := captureCommandStdout(t)
			rootCmd.SetArgs(tt.args)
			if err := rootCmd.Execute(); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			_ = stdout()

			if requests.Load() != 0 {
				t.Fatalf("requests = %d, want 0 for dry-run", requests.Load())
			}
		})
	}
}

func TestUpNoWaitTypes(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		endpoint string
	}{
		{name: "ztp", args: []string{"up", "ztp", "--env", "testenv", "--owner", "u", "--email", "u@example.com", "--sno-tag", "4.17", "--spoke-tag", "4.17", "--confirm", "--no-wait"}, endpoint: "/create_ztp"},
		{name: "hypershift", args: []string{"up", "hypershift", "--env", "testenv", "--owner", "u", "--email", "u@example.com", "--sno-tag", "4.17", "--hcp-tag", "4.17", "--confirm", "--no-wait"}, endpoint: "/create_hypershift"},
		{name: "mno", args: []string{"up", "mno", "--env", "testenv", "--owner", "u", "--email", "u@example.com", "--ocp-tag", "4.17", "--confirm", "--no-wait"}, endpoint: "/exposecreate"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetUpTestState(t)
			var requests atomic.Int32
			cleanup := setupTestServer(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tt.endpoint {
					requests.Add(1)
				}
				w.WriteHeader(http.StatusOK)
			})
			defer cleanup()

			stdout := captureCommandStdout(t)
			rootCmd.SetArgs(tt.args)
			if err := rootCmd.Execute(); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			_ = stdout()

			if requests.Load() != 1 {
				t.Fatalf("requests to %s = %d, want 1", tt.endpoint, requests.Load())
			}
		})
	}
}

func TestValidateUpKind(t *testing.T) {
	previous := upKubeconfigChoice
	t.Cleanup(func() { upKubeconfigChoice = previous })

	upKubeconfigChoice = "bogus"
	if err := validateUpKind("ztp"); err == nil {
		t.Fatal("validateUpKind(ztp) error = nil, want an invalid choice error")
	}
	if err := validateUpKind("hypershift"); err == nil {
		t.Fatal("validateUpKind(hypershift) error = nil, want an invalid choice error")
	}

	upKubeconfigChoice = "management"
	if err := validateUpKind("ztp"); err != nil {
		t.Fatalf("validateUpKind(ztp) error = %v", err)
	}
	if err := validateUpKind("hypershift"); err != nil {
		t.Fatalf("validateUpKind(hypershift) error = %v", err)
	}
	if err := validateUpKind("sno"); err != nil {
		t.Fatalf("validateUpKind(sno) error = %v", err)
	}
}

func TestUpExportPaths(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	previousDest, previousChoice := upDest, upKubeconfigChoice
	t.Cleanup(func() {
		upDest, upKubeconfigChoice = previousDest, previousChoice
	})

	upDest = ""
	upKubeconfigChoice = "spoke"
	if got := upExportPaths("ztp", []string{"env1"}); len(got) != 1 || !strings.HasSuffix(got[0], "ztp-spoke-kubeconfig") {
		t.Fatalf("ztp export paths = %v", got)
	}

	upKubeconfigChoice = "hosted"
	if got := upExportPaths("hypershift", []string{"env1"}); len(got) != 1 || !strings.HasSuffix(got[0], "hypershift-hosted-kubeconfig") {
		t.Fatalf("hypershift export paths = %v", got)
	}

	if got := upExportPaths("sno", []string{"env1"}); len(got) != 1 || !strings.HasSuffix(got[0], "sno-kubeconfig") {
		t.Fatalf("sno export paths = %v", got)
	}
	if got := upExportPaths("mno", []string{"env1"}); len(got) != 1 || !strings.HasSuffix(got[0], "kubeconfig") {
		t.Fatalf("mno export paths = %v", got)
	}

	upDest = "./configs/{env}.yaml"
	if got := upExportPaths("sno", []string{"env1", "env2"}); len(got) != 2 || got[0] != "./configs/env1.yaml" || got[1] != "./configs/env2.yaml" {
		t.Fatalf("custom export paths = %v", got)
	}
}

func TestCaptureUpOutputError(t *testing.T) {
	buf, err := captureUpOutput(func() error {
		_, _ = fmt.Fprint(outputWriter(), "partial")
		return errors.New("boom")
	})
	if err == nil || err.Error() != "boom" {
		t.Fatalf("error = %v, want boom", err)
	}
	if string(buf) != "partial" {
		t.Fatalf("buffer = %q, want partial", buf)
	}
	if commandOutput != nil {
		t.Fatal("commandOutput was not restored")
	}
}

func TestUpZTPFetchesChosenKubeconfig(t *testing.T) {
	resetUpTestState(t)
	var submitted atomic.Bool
	const oldLog = "OLD RUN\n"
	const newLog = "PLAY [all] ***\nTASK [deploy] ***\nok: [hub]\n\nPLAY RECAP ***\nhub : ok=5 changed=0 unreachable=0 failed=0 skipped=0\n"

	cleanup := setupTestServer(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/create_ztp":
			submitted.Store(true)
			w.WriteHeader(http.StatusOK)
		case "/ztp_log/testenv":
			if submitted.Load() {
				_, _ = w.Write([]byte(newLog))
				return
			}
			_, _ = w.Write([]byte(oldLog))
		case "/infoplan/testenv":
			_, _ = w.Write([]byte(testInfoHTML))
		case "/ztp_kubeconfig":
			_, _ = w.Write([]byte(testKubeconfigYAML))
		default:
			http.NotFound(w, r)
		}
	})
	defer cleanup()

	dest := filepath.Join(t.TempDir(), "ztp-spoke-kubeconfig")
	stdout := captureCommandStdout(t)
	rootCmd.SetArgs([]string{
		"up", "ztp", "--env", "testenv",
		"--owner", "u", "--email", "u@example.com", "--sno-tag", "4.17", "--spoke-tag", "4.17",
		"--confirm", "--max-wait", "1", "--poll-interval", "5",
		"--kubeconfig-choice", "spoke", "--dest", dest, "--print-export",
	})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("kubeconfig was not written: %v", err)
	}
	if !strings.Contains(stdout(), "export KUBECONFIG="+dest) {
		t.Fatalf("output missing export line:\n%s", stdout())
	}
}

func TestUpHypershiftFetchesChosenKubeconfig(t *testing.T) {
	resetUpTestState(t)
	cleanup := setupTestServer(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/create_hypershift":
			w.WriteHeader(http.StatusOK)
		case "/infoplan/testenv":
			_, _ = w.Write([]byte(testInfoHTML))
		case "/hypershift_kubeconfig":
			_, _ = w.Write([]byte(testKubeconfigYAML))
		default:
			http.NotFound(w, r)
		}
	})
	defer cleanup()

	dest := filepath.Join(t.TempDir(), "hypershift-hosted-kubeconfig")
	stdout := captureCommandStdout(t)
	rootCmd.SetArgs([]string{
		"up", "hypershift", "--env", "testenv",
		"--owner", "u", "--email", "u@example.com", "--sno-tag", "4.17", "--hcp-tag", "4.17",
		"--confirm", "--max-wait", "1", "--poll-interval", "5",
		"--kubeconfig-choice", "hosted", "--dest", dest, "--print-export",
	})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("kubeconfig was not written: %v", err)
	}
	if !strings.Contains(stdout(), "export KUBECONFIG="+dest) {
		t.Fatalf("output missing export line:\n%s", stdout())
	}
}
