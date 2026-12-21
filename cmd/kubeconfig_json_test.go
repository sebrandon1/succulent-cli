package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testKubeconfigYAML = "apiVersion: v1\nkind: Config\nclusters: []\ncontexts: []\nusers: []\n"

func TestKubeconfigCommandsEmitJSON(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "sno", args: []string{"sno", "kubeconfig", "--env", "testenv"}},
		{name: "ztp", args: []string{"ztp", "kubeconfig", "--env", "testenv", "--choice", "management"}},
		{name: "hypershift", args: []string{"hypershift", "kubeconfig", "--env", "testenv", "--choice", "hosted"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(testKubeconfigYAML))
			})
			defer cleanup()

			dest := filepath.Join(t.TempDir(), "kubeconfig")
			t.Cleanup(func() {
				snoKCDest, ztpKCDest, hsKCDest = "", "", ""
				_ = snoKubeconfigCmd.Flags().Set("dest", "")
				_ = ztpKubeconfigCmd.Flags().Set("dest", "")
				_ = hsKubeconfigCmd.Flags().Set("dest", "")
			})
			args := append(append([]string{}, tt.args...), "--dest", dest, "--output", "json")

			stdout := captureCommandStdout(t)
			rootCmd.SetArgs(args)
			err := rootCmd.Execute()
			output := stdout()

			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}

			var result CommandResult
			if unmarshalErr := json.Unmarshal([]byte(output), &result); unmarshalErr != nil {
				t.Fatalf("output is not JSON: %v\n%s", unmarshalErr, output)
			}
			if result.Status != "success" || result.Environment != "testenv" {
				t.Fatalf("result = %+v, want success/testenv", result)
			}
			if !strings.Contains(result.Message, dest) {
				t.Fatalf("message = %q, want destination %q", result.Message, dest)
			}
		})
	}
}

func installFakeSSHBinaries(t *testing.T) {
	t.Helper()

	dir := t.TempDir()
	sshKeygen := "#!/bin/sh\necho '# Host 192.168.1.100 found: line 1'\n"
	scp := "#!/bin/sh\nfor last; do :; done\ncat > $last <<'KC'\n" + testKubeconfigYAML + "KC\n"

	if err := os.WriteFile(filepath.Join(dir, "ssh-keygen"), []byte(sshKeygen), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scp"), []byte(scp), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestKubeconfigFetchJSONKeepsSubprocessOutputOffStdout(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/infoplan/testenv" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, testInfoHTML)
	})
	defer cleanup()

	resetFetchFlags(t)
	installFakeSSHBinaries(t)

	dest := filepath.Join(t.TempDir(), "kubeconfig")
	t.Cleanup(func() {
		destPath = ""
		_ = fetchKubeconfigCmd.Flags().Set("dest", "")
	})

	stdout := captureCommandStdout(t)
	rootCmd.SetArgs([]string{"kubeconfig", "fetch", "--env", "testenv", "--dest", dest, "--output", "json"})
	err := rootCmd.Execute()
	output := stdout()

	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if strings.Contains(output, "# Host") {
		t.Fatalf("stdout contains ssh-keygen output:\n%s", output)
	}

	var result CommandResult
	if unmarshalErr := json.Unmarshal([]byte(output), &result); unmarshalErr != nil {
		t.Fatalf("output is not JSON: %v\n%s", unmarshalErr, output)
	}
	if result.Status != "success" || result.Environment != "testenv" {
		t.Fatalf("result = %+v, want success/testenv", result)
	}
	if _, statErr := os.Stat(dest); statErr != nil {
		t.Fatalf("kubeconfig was not written: %v", statErr)
	}
}
