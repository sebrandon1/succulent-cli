package cmd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func setupTestServer(handler http.HandlerFunc) func() {
	return setupTestServerWithVersion(nil, handler)
}

// setupTestServerWithVersion is setupTestServer with a handler for /version.
// A nil versionHandler keeps the default 404, which suppresses version checks.
func setupTestServerWithVersion(versionHandler, handler http.HandlerFunc) func() {
	auditDir, err := os.MkdirTemp("", "succulent-cli-audit-test-")
	if err != nil {
		panic(err)
	}
	oldAuditPath, hadAuditPath := os.LookupEnv("SUCCULENT_AUDIT_LOG")
	if err := os.Setenv("SUCCULENT_AUDIT_LOG", filepath.Join(auditDir, "audit.log")); err != nil {
		panic(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			if versionHandler == nil {
				http.NotFound(w, r)
				return
			}

			versionHandler(w, r)

			return
		}
		handler(w, r)
	}))
	viper.Set("url", server.URL)
	viper.Set("env", "testenv")
	viper.Set("verify_ssl", false)

	return func() {
		server.Close()
		_ = os.RemoveAll(auditDir)
		if hadAuditPath {
			_ = os.Setenv("SUCCULENT_AUDIT_LOG", oldAuditPath)
		} else {
			_ = os.Unsetenv("SUCCULENT_AUDIT_LOG")
		}
		sharedClient = nil
		viper.Set("url", "")
		viper.Set("env", "")
	}
}

func okHandler(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
}

const testInfoHTML = `<html><body><table>
<tr><th>Plan name</th><th>Client</th><th>Creation Date</th></tr>
<tr><td>testenv</td><td>client1</td><td>2026-05-27</td></tr>
<tr><th>Vm name</th><th>Status</th><th>Ip</th></tr>
<tr><td>testenv-installer</td><td>up</td><td>192.168.1.100</td></tr>
<tr><td>testenv-master-0</td><td>up</td><td>192.168.1.101</td></tr>
</table></body></html>`

const testMainPageHTML = `<html><body><table>
<tr style="background-color: #e0f7fa;"><th colspan="3">Hosts TEST</th></tr>
<tr><th>testenv</th><th>
  <button onclick="location.href='/infoplan/testenv'">Info</button>
</th></tr>
</table></body></html>`

func TestInfoCommand(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(testInfoHTML))
	})
	defer cleanup()

	rootCmd.SetArgs([]string{"get", "info", "--env", "testenv"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestInfoCommandTable(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(testInfoHTML))
	})
	defer cleanup()

	rootCmd.SetArgs([]string{"get", "info", "--env", "testenv", "--output", "table"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestLogCommand(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("PLAY [all] ***\nTASK [setup] ***\n"))
	})
	defer cleanup()

	rootCmd.SetArgs([]string{"get", "log", "--env", "testenv"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestClientRequestsIncludeCLIVersionInUserAgent(t *testing.T) {
	oldVersion := rootCmd.Version
	SetVersion("1.2.3")
	defer SetVersion(oldVersion)

	cleanup := setupTestServer(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); got != "succulent-cli/1.2.3" {
			t.Errorf("Expected User-Agent succulent-cli/1.2.3, got %q", got)
		}
		w.WriteHeader(http.StatusOK)
	})
	defer cleanup()

	rootCmd.SetArgs([]string{"get", "log", "--env", "testenv"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestLogCommandFollow(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("PLAY RECAP ***\n"))
	})
	defer cleanup()

	rootCmd.SetArgs([]string{"get", "log", "--env", "testenv", "--follow"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestLogCommandStillStreamingIsNotAnError(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("PLAY [all] ***\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done() // a running playbook keeps the log response open
	})
	defer cleanup()
	t.Cleanup(func() {
		followLog = false
		_ = rootCmd.PersistentFlags().Set("timeout", "60")
	})

	rootCmd.SetArgs([]string{"get", "log", "--env", "testenv", "--follow=false", "--timeout", "1"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("a log that is still streaming should not be an error, got %v", err)
	}
}

func TestDeleteCommand(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"delete", "--env", "testenv", "--confirm"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
	entries, err := sharedAuditLog.ReadLast(1)
	if err != nil {
		t.Fatalf("Reading delete audit entry failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Operation != "delete" || entries[0].Environment != "testenv" || entries[0].Result != "success" {
		t.Errorf("Expected successful delete audit entry, got %+v", entries)
	}
}

func TestDeleteCommandNoConfirm(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	confirmDelete = false
	rootCmd.SetArgs([]string{"delete", "--env", "testenv"})

	err := rootCmd.Execute()
	if err == nil {
		t.Fatal("Expected error without --confirm, got nil")
	}
}

func listHandler(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/":
		w.Write([]byte(testMainPageHTML))
	case "/infoplan/testenv":
		w.Write([]byte(testInfoHTML))
	default:
		w.Write([]byte("<html><body><table></table></body></html>"))
	}
}

func TestListCommand(t *testing.T) {
	cleanup := setupTestServer(listHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"list", "--env", "testenv"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestListCommandNoDetail(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(testMainPageHTML))
	})
	defer cleanup()

	rootCmd.SetArgs([]string{"list", "--env", "testenv", "--no-detail"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestListCommandJSON(t *testing.T) {
	cleanup := setupTestServer(listHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"list", "--env", "testenv", "--output", "json"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestWatchCommand(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(testInfoHTML))
	})
	defer cleanup()

	resetWatchFlags(t)
	rootCmd.SetArgs([]string{"watch", "--env", "testenv", "--type", "mno", "--max-wait", "1", "--poll-interval", "5"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestReprovisionCommand(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"reprovision", "--env", "testenv", "--email", "test@example.com", "--owner", "testuser", "--ocp-tag", "4.17", "--confirm"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestReprovisionCommandNoConfirm(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	confirmReprovision = false
	rootCmd.SetArgs([]string{"reprovision", "--env", "testenv", "--email", "test@example.com", "--owner", "testuser", "--ocp-tag", "4.17"})

	if err := rootCmd.Execute(); err == nil {
		t.Fatal("Expected error without --confirm, got nil")
	}
}

func TestReprovisionCommandMissingOCPTag(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	reprovTag = ""
	reprovTagDeprecated = ""
	rootCmd.SetArgs([]string{"reprovision", "--env", "testenv", "--email", "test@example.com", "--owner", "testuser", "--confirm"})

	err := rootCmd.Execute()
	if err == nil {
		t.Fatal("Expected error without --ocp-tag, got nil")
	}

	if !strings.Contains(err.Error(), "--ocp-tag is required") {
		t.Errorf("Expected ocp-tag required error, got %v", err)
	}
}

func TestSNOProvisionCommand(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"sno", "provision", "--env", "testenv", "--owner", "testuser", "--email", "test@example.com", "--ocp-tag", "4.17", "--confirm"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestSNOProvisionCommandNoConfirm(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	confirmSNO = false
	rootCmd.SetArgs([]string{"sno", "provision", "--env", "testenv", "--owner", "testuser", "--email", "test@example.com", "--ocp-tag", "4.17"})

	if err := rootCmd.Execute(); err == nil {
		t.Fatal("Expected error without --confirm, got nil")
	}
}

func TestSNOKubeconfigCommand(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("apiVersion: v1\nkind: Config\nclusters: []\ncontexts: []\nusers: []\n"))
	})
	defer cleanup()

	dest := filepath.Join(t.TempDir(), "kubeconfig")
	rootCmd.SetArgs([]string{"sno", "kubeconfig", "--env", "testenv", "--dest", dest})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}

	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("Expected kubeconfig file at %s, got error: %v", dest, err)
	}
}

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
}

func TestZTPProvisionCommand(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"ztp", "provision", "--env", "testenv", "--owner", "testuser", "--email", "test@example.com", "--sno-tag", "4.17", "--spoke-tag", "4.17", "--confirm"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestZTPProvisionCommandNoConfirm(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	confirmZTP = false
	rootCmd.SetArgs([]string{"ztp", "provision", "--env", "testenv", "--owner", "testuser", "--email", "test@example.com", "--sno-tag", "4.17", "--spoke-tag", "4.17"})

	if err := rootCmd.Execute(); err == nil {
		t.Fatal("Expected error without --confirm, got nil")
	}
}

func TestZTPKubeconfigCommand(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("apiVersion: v1\nkind: Config\nclusters: []\ncontexts: []\nusers: []\n"))
	})
	defer cleanup()

	dest := filepath.Join(t.TempDir(), "kubeconfig")
	rootCmd.SetArgs([]string{"ztp", "kubeconfig", "--env", "testenv", "--choice", "spoke", "--dest", dest})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestVersionCommand(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	SetVersion("v0.0.1-test")
	rootCmd.SetArgs([]string{"version"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestConfigShowCommand(t *testing.T) {
	rootCmd.SetArgs([]string{"config", "show"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestConfigPathCommand(t *testing.T) {
	rootCmd.SetArgs([]string{"config", "path"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

func TestConfigInitCommand(t *testing.T) {
	origHome := os.Getenv("HOME")
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)

	defer func() { t.Setenv("HOME", origHome) }()

	rootCmd.SetArgs([]string{"config", "init"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}

	configPath := filepath.Join(tmpDir, ".config", "succulent-cli", "config.yaml")
	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("Expected config file at %s, got error: %v", configPath, err)
	}
}

func serverErrorHandler(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusInternalServerError)
	w.Write([]byte("internal server error"))
}

func TestInfoCommandServerError(t *testing.T) {
	cleanup := setupTestServer(serverErrorHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"get", "info", "--env", "testenv", "--no-cache"})

	if err := rootCmd.Execute(); err == nil {
		t.Fatal("Expected error for server 500, got nil")
	}
}

func TestLogCommandServerError(t *testing.T) {
	cleanup := setupTestServer(serverErrorHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"get", "log", "--env", "testenv"})

	if err := rootCmd.Execute(); err == nil {
		t.Fatal("Expected error for server 500, got nil")
	}
}

func TestDeleteCommandServerError(t *testing.T) {
	cleanup := setupTestServer(serverErrorHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"delete", "--env", "testenv", "--confirm"})

	if err := rootCmd.Execute(); err == nil {
		t.Fatal("Expected error for server 500, got nil")
	}
}

func TestReprovisionCommandServerError(t *testing.T) {
	cleanup := setupTestServer(serverErrorHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"reprovision", "--env", "testenv", "--email", "test@example.com", "--owner", "testuser", "--ocp-tag", "4.17", "--confirm"})

	if err := rootCmd.Execute(); err == nil {
		t.Fatal("Expected error for server 500, got nil")
	}
}

func TestSNOProvisionCommandServerError(t *testing.T) {
	cleanup := setupTestServer(serverErrorHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"sno", "provision", "--env", "testenv", "--owner", "testuser", "--email", "test@example.com", "--ocp-tag", "4.17", "--confirm"})

	if err := rootCmd.Execute(); err == nil {
		t.Fatal("Expected error for server 500, got nil")
	}
}

func TestInfoCommandEmptyHTML(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("<html><body><p>no table here</p></body></html>"))
	})
	defer cleanup()

	rootCmd.SetArgs([]string{"get", "info", "--env", "testenv"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected graceful handling of empty HTML, got error: %v", err)
	}
}

func TestListCommandServerError(t *testing.T) {
	cleanup := setupTestServer(serverErrorHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"list", "--env", "testenv", "--no-detail"})

	if err := rootCmd.Execute(); err == nil {
		t.Fatal("Expected error for server 500, got nil")
	}
}

func TestWatchCommandTimeout(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`<html><body><table>
<tr><th>Plan name</th><th>Client</th><th>Creation Date</th></tr>
<tr><td>testenv</td><td>client1</td><td>2026-05-27</td></tr>
<tr><th>Vm name</th><th>Status</th><th>Ip</th></tr>
<tr><td>testenv-installer</td><td>down</td><td></td></tr>
</table></body></html>`))
	})
	defer cleanup()

	resetWatchFlags(t)
	rootCmd.SetArgs([]string{"watch", "--env", "testenv", "--max-wait", "0", "--poll-interval", "5"})

	if err := rootCmd.Execute(); err == nil {
		t.Fatal("Expected timeout error, got nil")
	}
}

func TestReprovisionCommandJSON(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"reprovision", "--env", "testenv", "--email", "test@example.com", "--owner", "testuser", "--ocp-tag", "4.17", "--confirm", "--output", "json"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error with --output json, got %v", err)
	}
}

func TestDeleteCommandJSON(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"delete", "--env", "testenv", "--confirm", "--output", "json"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error with --output json, got %v", err)
	}
}

// provisionDryRunServer counts non-/version requests, so a dry-run test can
// prove that no provisioning request was submitted.
func provisionDryRunServer(t *testing.T) (*int, func()) {
	t.Helper()

	requests := 0
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.WriteHeader(http.StatusOK)
	})

	return &requests, cleanup
}

func TestReprovisionDryRunWithoutConfirm(t *testing.T) {
	requests, cleanup := provisionDryRunServer(t)
	defer cleanup()

	t.Cleanup(func() {
		dryRunReprovision = false
		_ = reprovisionCmd.Flags().Set("dry-run", "false")
	})

	stdout := captureCommandStdout(t)
	rootCmd.SetArgs([]string{"reprovision", "--env", "testenv", "--email", "test@example.com", "--owner", "testuser", "--ocp-tag", "4.17", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("dry run should not require --confirm, got %v", err)
	}

	if out := stdout(); !strings.Contains(out, "[dry-run] Would reprovision") {
		t.Fatalf("unexpected dry-run output: %q", out)
	}
	if *requests != 0 {
		t.Fatalf("dry run submitted %d request(s), want 0", *requests)
	}
}

func TestSNOProvisionDryRunWithoutConfirm(t *testing.T) {
	requests, cleanup := provisionDryRunServer(t)
	defer cleanup()

	t.Cleanup(func() {
		dryRunSNO = false
		_ = snoProvisionCmd.Flags().Set("dry-run", "false")
	})

	stdout := captureCommandStdout(t)
	rootCmd.SetArgs([]string{"sno", "provision", "--env", "testenv", "--owner", "testuser", "--email", "test@example.com", "--ocp-tag", "4.17", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("dry run should not require --confirm, got %v", err)
	}

	if out := stdout(); !strings.Contains(out, "[dry-run] Would provision SNO") {
		t.Fatalf("unexpected dry-run output: %q", out)
	}
	if *requests != 0 {
		t.Fatalf("dry run submitted %d request(s), want 0", *requests)
	}
}

func TestZTPProvisionDryRunWithoutConfirm(t *testing.T) {
	requests, cleanup := provisionDryRunServer(t)
	defer cleanup()

	t.Cleanup(func() {
		dryRunZTP = false
		_ = ztpProvisionCmd.Flags().Set("dry-run", "false")
	})

	stdout := captureCommandStdout(t)
	rootCmd.SetArgs([]string{"ztp", "provision", "--env", "testenv", "--owner", "testuser", "--email", "test@example.com", "--sno-tag", "4.17", "--spoke-tag", "4.17", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("dry run should not require --confirm, got %v", err)
	}

	if out := stdout(); !strings.Contains(out, "[dry-run] Would provision ZTP") {
		t.Fatalf("unexpected dry-run output: %q", out)
	}
	if *requests != 0 {
		t.Fatalf("dry run submitted %d request(s), want 0", *requests)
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
