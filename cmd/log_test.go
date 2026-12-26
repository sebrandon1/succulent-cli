package cmd

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestLogCommandFollowFailsOnInitialFetchError(t *testing.T) {
	cleanup := setupTestServer(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	defer cleanup()

	t.Cleanup(func() {
		followLog = false
		_ = logCmd.Flags().Set("follow", "false")
	})

	rootCmd.SetArgs([]string{"get", "log", "--env", "testenv", "--follow"})

	err := rootCmd.Execute()
	if err == nil {
		t.Fatal("expected an error when the first follow fetch fails")
	}
	if !strings.Contains(err.Error(), "fetching log") || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLogCommandTail(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    string
		wantErr string
	}{
		{name: "last two lines", args: []string{"--tail", "2"}, want: "two\nthree\n"},
		{name: "zero lines", args: []string{"--tail", "0"}, want: ""},
		{name: "follow with tail on a complete log", args: []string{"--follow", "--tail", "2"}, want: "two\nthree\n"},
		{name: "negative", args: []string{"--tail", "-1"}, wantErr: "--tail must be 0 or greater"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cleanup := setupTestServer(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/ztp_log/testenv" {
					http.NotFound(w, r)
					return
				}
				_, _ = io.WriteString(w, "one\ntwo\nthree\n")
			})
			defer cleanup()

			t.Cleanup(func() {
				followLog = false
				logTailLines = -1
				_ = logCmd.Flags().Set("follow", "false")
				_ = logCmd.Flags().Set("tail", "-1")
			})

			stdout := captureCommandStdout(t)
			rootCmd.SetArgs(append([]string{"get", "log", "--env", "testenv"}, tt.args...))
			err := rootCmd.Execute()
			output := stdout()

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Execute() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if output != tt.want {
				t.Fatalf("output = %q, want %q", output, tt.want)
			}
		})
	}
}
