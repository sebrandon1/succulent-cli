package cmd

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sebrandon1/succulent-cli/lib"
)

func TestRunAuditedOperationRecordsSuccessAndFailure(t *testing.T) {
	log, err := lib.NewAuditLog(filepath.Join(t.TempDir(), "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	previousLog := sharedAuditLog
	sharedAuditLog = log
	defer func() { sharedAuditLog = previousLog }()

	previousEnv := envName
	envName = "lab1"
	defer func() { envName = previousEnv }()
	t.Setenv("USER", "audit-user")

	if err := runAuditedOperation("delete", auditParameters("reason", "test"), func() error { return nil }); err != nil {
		t.Fatalf("Successful operation returned an error: %v", err)
	}
	wantErr := errors.New("server rejected request")
	err = runAuditedOperation("reprovision", nil, func() error { return wantErr })
	if !errors.Is(err, wantErr) {
		t.Fatalf("Expected operation error %v, got %v", wantErr, err)
	}

	entries, err := log.ReadLast(10)
	if err != nil {
		t.Fatalf("ReadLast failed: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("Expected two audit entries, got %d", len(entries))
	}
	if entries[0].UserID != "audit-user" || entries[0].Operation != "delete" || entries[0].Environment != "lab1" || entries[0].Result != "success" {
		t.Errorf("Unexpected success entry: %+v", entries[0])
	}
	if entries[1].Operation != "reprovision" || entries[1].Result != "failure" || entries[1].Error != wantErr.Error() {
		t.Errorf("Unexpected failure entry: %+v", entries[1])
	}
}

func TestRunAuditedOperationForEnvironmentRecordsTarget(t *testing.T) {
	log, err := lib.NewAuditLog(filepath.Join(t.TempDir(), "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	previousLog, previousEnv := sharedAuditLog, envName
	sharedAuditLog = log
	envName = "default-env"
	t.Cleanup(func() {
		sharedAuditLog, envName = previousLog, previousEnv
	})

	if err := runAuditedOperationForEnvironment("group-env", "delete", nil, func() error { return nil }); err != nil {
		t.Fatalf("runAuditedOperationForEnvironment() error = %v", err)
	}
	entries, err := log.ReadLast(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Environment != "group-env" {
		t.Fatalf("audit entries = %+v, want the selected environment", entries)
	}
}

func TestAuditLogPathEnvironmentOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom-audit.jsonl")
	t.Setenv("SUCCULENT_AUDIT_LOG", path)
	if got := auditLogPath(); got != path {
		t.Errorf("Expected audit path %q, got %q", path, got)
	}
}

func TestConfigHistoryCommandRejectsInvalidLimit(t *testing.T) {
	previousLimit := historyLimit
	historyLimit = 0
	defer func() { historyLimit = previousLimit }()

	if err := configHistoryCmd.RunE(nil, nil); err == nil {
		t.Fatal("Expected an error for a non-positive history limit")
	}
}

func TestConfigHistoryRegistered(t *testing.T) {
	for _, command := range configCmd.Commands() {
		if command.Name() == "history" {
			return
		}
	}
	t.Fatal("Expected config history subcommand to be registered")
}

func TestConfigHistoryCommandReadsAuditLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	log, err := lib.NewAuditLog(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := log.Record(lib.AuditEntry{UserID: "alice", Operation: "delete", Environment: "lab1", Result: "success"}); err != nil {
		t.Fatal(err)
	}

	previousLog := sharedAuditLog
	sharedAuditLog = nil
	defer func() { sharedAuditLog = previousLog }()
	t.Setenv("SUCCULENT_AUDIT_LOG", path)
	rootCmd.SetArgs([]string{"config", "history", "--limit", "1"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("config history failed: %v", err)
	}
}

func TestFormatAuditDetails(t *testing.T) {
	entry := lib.AuditEntry{
		Parameters: map[string]string{"ocp_tag": "4.17", "owner": "alice"},
		Error:      "request failed\ncheck server",
	}
	if got, want := formatAuditDetails(entry), "ocp_tag=4.17; owner=alice; error=request failed check server"; got != want {
		t.Errorf("formatAuditDetails() = %q, want %q", got, want)
	}
}

func TestConfigHistoryCommandJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	log, err := lib.NewAuditLog(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := log.Record(lib.AuditEntry{UserID: "alice", Operation: "delete", Environment: "lab1", Result: "success"}); err != nil {
		t.Fatal(err)
	}

	previousLog := sharedAuditLog
	sharedAuditLog = nil
	defer func() { sharedAuditLog = previousLog }()
	t.Setenv("SUCCULENT_AUDIT_LOG", path)

	previousFormat := outputFormat
	outputFormat = "json"
	t.Cleanup(func() { outputFormat = previousFormat })

	stdout := captureCommandStdout(t)

	rootCmd.SetArgs([]string{"config", "history", "--limit", "1", "--output", "json"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("config history --output json failed: %v", err)
	}

	var entries []lib.AuditEntry
	if err := json.Unmarshal([]byte(stdout()), &entries); err != nil {
		t.Fatalf("history output is not valid JSON: %v", err)
	}
	if len(entries) != 1 || entries[0].Operation != "delete" || entries[0].Environment != "lab1" {
		t.Fatalf("unexpected entries: %+v", entries)
	}
}

// seedHistoryLog writes an audit log with the given entries and points the
// CLI at it for the duration of the test.
func seedHistoryLog(t *testing.T, entries []lib.AuditEntry) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "audit.log")
	log, err := lib.NewAuditLog(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if err := log.Record(entry); err != nil {
			t.Fatal(err)
		}
	}

	previousLog := sharedAuditLog
	sharedAuditLog = nil
	t.Cleanup(func() { sharedAuditLog = previousLog })
	t.Setenv("SUCCULENT_AUDIT_LOG", path)
}

// runHistoryJSON executes `config history` with the given flags and returns
// the decoded entries from its JSON output. The history flag variables are
// reset afterwards so later tests in this package see their own values.
func runHistoryJSON(t *testing.T, args ...string) []lib.AuditEntry {
	t.Helper()

	historyLimit = defaultHistoryLimit
	historyOperation = ""
	historyEnv = ""
	historyResult = ""
	historySince = ""
	t.Cleanup(func() {
		historyLimit = 0
		historyOperation = ""
		historyEnv = ""
		historyResult = ""
		historySince = ""
	})

	stdout := captureCommandStdout(t)
	rootCmd.SetArgs(append([]string{"config", "history", "--output", "json"}, args...))
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("config history failed: %v", err)
	}

	var got []lib.AuditEntry
	if err := json.Unmarshal([]byte(stdout()), &got); err != nil {
		t.Fatal(err)
	}

	return got
}

func TestHistory(t *testing.T) {
	now := time.Now().UTC()
	entries := []lib.AuditEntry{
		{Timestamp: now.Add(-3 * time.Hour), UserID: "alice", Operation: "delete", Environment: "lab1", Result: "failure"},
		{Timestamp: now.Add(-2 * time.Hour), UserID: "bob", Operation: "ztp provision", Environment: "hub", Result: "success"},
		{Timestamp: now.Add(-45 * time.Minute), UserID: "alice", Operation: "delete", Environment: "lab1", Result: "success"},
	}

	tests := []struct {
		name string
		args []string
		want func(entry lib.AuditEntry) bool
	}{
		{"filters by operation substring", []string{"--operation", "delete"}, func(e lib.AuditEntry) bool { return e.Operation == "delete" }},
		{"filters by result", []string{"--result", "failure"}, func(e lib.AuditEntry) bool { return e.Result == "failure" }},
		{"filters by environment and operation together", []string{"--env", "lab1", "--operation", "delete"}, func(e lib.AuditEntry) bool { return e.Operation == "delete" && e.Environment == "lab1" }},
		{"filters by since duration", []string{"--since", "1h"}, func(e lib.AuditEntry) bool { return !e.Timestamp.Before(now.Add(-time.Hour)) }},
		{"filters combine with AND logic", []string{"--operation", "delete", "--result", "success"}, func(e lib.AuditEntry) bool { return e.Operation == "delete" && e.Result == "success" }},
		{"filter values are case-insensitive", []string{"--operation", "DELETE", "--result", "FAILURE"}, func(e lib.AuditEntry) bool { return e.Operation == "delete" && e.Result == "failure" }},
		{"no filters show all entries", nil, func(lib.AuditEntry) bool { return true }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seedHistoryLog(t, entries)

			got := runHistoryJSON(t, tt.args...)

			wantCount := 0
			for _, entry := range entries {
				if tt.want(entry) {
					wantCount++
				}
			}
			if len(got) != wantCount {
				t.Fatalf("expected %d matching entries (%+v), got %+v", wantCount, entries, got)
			}
			for i := range got {
				if !tt.want(got[i]) {
					t.Errorf("entry that should not match the filter: %+v", got[i])
				}
			}
		})
	}

	t.Cleanup(func() {
		historyLimit = defaultHistoryLimit
		historyOperation = ""
		historyEnv = ""
		historyResult = ""
		historySince = ""
	})

	t.Run("invalid since duration is rejected", func(t *testing.T) {
		seedHistoryLog(t, entries)
		historyLimit = defaultHistoryLimit

		rootCmd.SetArgs([]string{"config", "history", "--since", "yesterday"})
		err := rootCmd.Execute()
		if err == nil {
			t.Fatal("expected an error for an invalid --since duration")
		}
		if !strings.Contains(err.Error(), "invalid --since duration") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("non-positive since duration is rejected", func(t *testing.T) {
		seedHistoryLog(t, entries)
		historyLimit = defaultHistoryLimit

		rootCmd.SetArgs([]string{"config", "history", "--since", "0s"})
		err := rootCmd.Execute()
		if err == nil {
			t.Fatal("expected an error for a zero --since duration")
		}
	})
}

func TestConfigHistoryCommandJSONEmpty(t *testing.T) {
	previousLog := sharedAuditLog
	sharedAuditLog = nil
	defer func() { sharedAuditLog = previousLog }()
	t.Setenv("SUCCULENT_AUDIT_LOG", filepath.Join(t.TempDir(), "audit.log"))

	previousFormat := outputFormat
	outputFormat = "json"
	t.Cleanup(func() { outputFormat = previousFormat })

	stdout := captureCommandStdout(t)

	rootCmd.SetArgs([]string{"config", "history", "--output", "json"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("config history --output json failed: %v", err)
	}

	if got := strings.TrimSpace(stdout()); got != "[]" {
		t.Fatalf("empty history output = %q, want %q", got, "[]")
	}
}
