package cmd

import "testing"

// TestMutationCommandsRecordAuditEntries proves that the mutating commands,
// beyond delete (covered in delete_test.go), append a success entry to the
// operation audit log.
func TestMutationCommandsRecordAuditEntries(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		operation string
	}{
		{
			name:      "reprovision",
			operation: "reprovision",
			args: []string{
				"reprovision", "--env", "testenv",
				"--email", "test@example.com", "--owner", "testuser", "--ocp-tag", "4.17",
				"--confirm",
			},
		},
		{
			name:      "sno provision",
			operation: "sno provision",
			args: []string{
				"sno", "provision", "--env", "testenv",
				"--owner", "testuser", "--email", "test@example.com", "--ocp-tag", "4.17",
				"--confirm",
			},
		},
		{
			name:      "hypershift provision",
			operation: "hypershift provision",
			args: []string{
				"hypershift", "provision", "--env", "testenv",
				"--owner", "testuser", "--email", "test@example.com",
				"--sno-tag", "4.17", "--hcp-tag", "4.17", "--confirm",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cleanup := setupTestServer(okHandler)
			defer cleanup()

			rootCmd.SetArgs(tt.args)
			if err := rootCmd.Execute(); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}

			entries, err := sharedAuditLog.ReadLast(1)
			if err != nil {
				t.Fatalf("reading audit entry: %v", err)
			}

			if len(entries) != 1 {
				t.Fatalf("recorded %d audit entries, want 1", len(entries))
			}

			entry := entries[0]
			if entry.Operation != tt.operation || entry.Environment != "testenv" || entry.Result != "success" {
				t.Errorf("audit entry = %+v, want a successful %q for testenv", entry, tt.operation)
			}
		})
	}
}
