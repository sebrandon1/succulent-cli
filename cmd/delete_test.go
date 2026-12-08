package cmd

import (
	"strings"
	"testing"
)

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

	if err := rootCmd.Execute(); err == nil {
		t.Fatal("Expected error without --confirm, got nil")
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

func TestDeleteCommandJSON(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	rootCmd.SetArgs([]string{"delete", "--env", "testenv", "--confirm", "--output", "json"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Expected no error with --output json, got %v", err)
	}
}

func TestDeleteDryRunWithoutConfirm(t *testing.T) {
	requests, cleanup := provisionDryRunServer(t)
	defer cleanup()

	t.Cleanup(func() {
		dryRunDelete = false
		_ = deleteCmd.Flags().Set("dry-run", "false")
	})

	stdout := captureCommandStdout(t)
	rootCmd.SetArgs([]string{"delete", "--env", "testenv", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("dry run should not require --confirm, got %v", err)
	}

	if out := stdout(); !strings.Contains(out, "[dry-run] Would delete") {
		t.Fatalf("unexpected dry-run output: %q", out)
	}

	if *requests != 0 {
		t.Fatalf("dry run submitted %d request(s), want 0", *requests)
	}
}
