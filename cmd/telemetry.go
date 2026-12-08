package cmd

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sebrandon1/succulent-cli/lib"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// telemetryCommand is the command that ran, recorded by PersistentPreRunE so
// Execute can log an entry even when the command fails.
var telemetryCommand string

// runWithTelemetry times a command execution and records one telemetry entry
// when telemetry is enabled. It never changes the command's own result.
func runWithTelemetry(run func() error) error {
	start := time.Now()
	runErr := run()

	recordTelemetry(telemetryCommand, time.Since(start), runErr)

	return runErr
}

func recordTelemetry(command string, duration time.Duration, runErr error) {
	if !viper.GetBool("telemetry") {
		return
	}

	if command == "" {
		command = rootCmd.Name()
	}

	out, cleanup := telemetryOutput()
	defer cleanup()

	entry := lib.TelemetryEntry{
		Command:    command,
		DurationMS: duration.Milliseconds(),
		Result:     lib.TelemetryResultSuccess,
	}
	if runErr != nil {
		entry.Result = lib.TelemetryResultError
		entry.ErrorClass = lib.ClassifyError(runErr)
	}

	if err := lib.WriteTelemetryEntry(out, entry); err != nil {
		slog.Default().Debug("telemetry write failed", "err", err)
	}
}

// telemetryOutput returns where entries are written: the configured file when
// set, otherwise stderr. A file that cannot be opened falls back to stderr so
// enabling telemetry never breaks a command.
func telemetryOutput() (io.Writer, func()) {
	path := strings.TrimSpace(viper.GetString("telemetry_file"))
	if path == "" {
		return os.Stderr, func() {}
	}

	file, err := openTelemetryFile(path)
	if err != nil {
		slog.Default().Warn("cannot open telemetry file; writing telemetry to stderr", "err", err)

		return os.Stderr, func() {}
	}

	return file, func() { _ = file.Close() }
}

func openTelemetryFile(path string) (*os.File, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("creating telemetry directory: %w", err)
		}
	}

	// #nosec G304 -- the telemetry path is an explicit user-supplied setting
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening telemetry file: %w", err)
	}

	return file, nil
}

func telemetryCommandPath(cmd *cobra.Command) string {
	path := cmd.CommandPath()
	name := cmd.Root().Name()
	if path == name {
		return name
	}

	return strings.TrimPrefix(path, name+" ")
}
