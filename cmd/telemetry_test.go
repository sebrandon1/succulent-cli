package cmd

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sebrandon1/succulent-cli/lib"
	"github.com/spf13/viper"
)

func setTelemetryConfig(t *testing.T, enabled bool, path string) {
	t.Helper()

	previousEnabled := viper.GetBool("telemetry")
	previousPath := viper.GetString("telemetry_file")

	viper.Set("telemetry", enabled)
	viper.Set("telemetry_file", path)

	t.Cleanup(func() {
		viper.Set("telemetry", previousEnabled)
		viper.Set("telemetry_file", previousPath)
	})
}

func setTelemetryCommand(t *testing.T, command string) {
	t.Helper()

	previous := telemetryCommand
	t.Cleanup(func() { telemetryCommand = previous })

	telemetryCommand = command
}

func readTelemetryEntries(t *testing.T, path string) []lib.TelemetryEntry {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading telemetry file: %v", err)
	}

	var entries []lib.TelemetryEntry

	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}

		var entry lib.TelemetryEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("telemetry line %q is not valid JSON: %v", line, err)
		}

		entries = append(entries, entry)
	}

	return entries
}

func TestRecordTelemetryDisabledWritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "telemetry.jsonl")
	setTelemetryConfig(t, false, path)

	recordTelemetry("list", time.Millisecond, nil)

	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("telemetry file exists with telemetry disabled (stat err = %v)", err)
	}
}

func TestRecordTelemetryToFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "telemetry.jsonl")
	setTelemetryConfig(t, true, path)

	recordTelemetry("get info", 1500*time.Millisecond, nil)

	entries := readTelemetryEntries(t, path)
	if len(entries) != 1 {
		t.Fatalf("recorded %d entries, want 1", len(entries))
	}

	entry := entries[0]
	if entry.Command != "get info" {
		t.Errorf("command = %q, want %q", entry.Command, "get info")
	}

	if entry.DurationMS != 1500 {
		t.Errorf("duration_ms = %d, want 1500", entry.DurationMS)
	}

	if entry.Result != lib.TelemetryResultSuccess || entry.ErrorClass != "" {
		t.Errorf("result = %q/%q, want %q with no error class", entry.Result, entry.ErrorClass, lib.TelemetryResultSuccess)
	}
}

func TestRecordTelemetryError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "telemetry.jsonl")
	setTelemetryConfig(t, true, path)

	recordTelemetry("delete", time.Millisecond, errors.New("server said no"))

	entry := readTelemetryEntries(t, path)[0]
	if entry.Result != lib.TelemetryResultError {
		t.Errorf("result = %q, want %q", entry.Result, lib.TelemetryResultError)
	}

	if entry.ErrorClass != lib.TelemetryErrorApplication {
		t.Errorf("error_class = %q, want %q", entry.ErrorClass, lib.TelemetryErrorApplication)
	}
}

func TestRecordTelemetryToStderr(t *testing.T) {
	setTelemetryConfig(t, true, "")

	stderr := captureCommandStderr(t)

	recordTelemetry("watch", 2*time.Millisecond, nil)

	var entry lib.TelemetryEntry
	if err := json.Unmarshal([]byte(strings.TrimSpace(stderr())), &entry); err != nil {
		t.Fatalf("stderr telemetry is not valid JSON: %v", err)
	}

	if entry.Command != "watch" {
		t.Errorf("command = %q, want %q", entry.Command, "watch")
	}
}

func TestRecordTelemetryUnwritableFileFallsBackToStderr(t *testing.T) {
	// A directory cannot be opened as a file, so the writer falls back.
	dir := t.TempDir()
	setTelemetryConfig(t, true, dir)

	stderr := captureCommandStderr(t)

	recordTelemetry("list", time.Millisecond, nil)

	var entry lib.TelemetryEntry
	if err := json.Unmarshal([]byte(strings.TrimSpace(stderr())), &entry); err != nil {
		t.Fatalf("stderr fallback telemetry is not valid JSON: %v", err)
	}

	if entry.Command != "list" {
		t.Errorf("command = %q, want %q", entry.Command, "list")
	}
}

func TestRunWithTelemetryRecordsAndPropagatesError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "telemetry.jsonl")
	setTelemetryConfig(t, true, path)
	setTelemetryCommand(t, "sno provision")

	wantErr := errors.New("provision failed")
	gotErr := runWithTelemetry(func() error { return wantErr })

	if !errors.Is(gotErr, wantErr) {
		t.Fatalf("runWithTelemetry() error = %v, want %v", gotErr, wantErr)
	}

	entry := readTelemetryEntries(t, path)[0]
	if entry.Command != "sno provision" || entry.Result != lib.TelemetryResultError {
		t.Errorf("entry = %+v, want a failed sno provision", entry)
	}
}

func TestRunWithTelemetryRecordsSuccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "telemetry.jsonl")
	setTelemetryConfig(t, true, path)
	setTelemetryCommand(t, "list")

	if err := runWithTelemetry(func() error { return nil }); err != nil {
		t.Fatalf("runWithTelemetry() error = %v", err)
	}

	entry := readTelemetryEntries(t, path)[0]
	if entry.Command != "list" || entry.Result != lib.TelemetryResultSuccess {
		t.Errorf("entry = %+v, want a successful list", entry)
	}
}

func TestRunWithTelemetryDisabledIsTransparent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "telemetry.jsonl")
	setTelemetryConfig(t, false, path)
	setTelemetryCommand(t, "list")

	if err := runWithTelemetry(func() error { return nil }); err != nil {
		t.Fatalf("runWithTelemetry() error = %v", err)
	}

	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("telemetry file exists with telemetry disabled (stat err = %v)", err)
	}
}

func TestRecordTelemetryEmptyCommandUsesRootName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "telemetry.jsonl")
	setTelemetryConfig(t, true, path)

	recordTelemetry("", time.Millisecond, nil)

	entry := readTelemetryEntries(t, path)[0]
	if entry.Command != rootCmd.Name() {
		t.Errorf("command = %q, want the root command name %q", entry.Command, rootCmd.Name())
	}
}

func TestTelemetryCommandPath(t *testing.T) {
	if got := telemetryCommandPath(rootCmd); got != rootCmd.Name() {
		t.Errorf("root command path = %q, want %q", got, rootCmd.Name())
	}

	if got := telemetryCommandPath(infoCmd); got != "get info" {
		t.Errorf("info command path = %q, want %q", got, "get info")
	}
}
