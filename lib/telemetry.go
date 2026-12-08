package lib

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"time"
)

// Telemetry results.
const (
	TelemetryResultSuccess = "success"
	TelemetryResultError   = "error"
)

// Telemetry error classes.
const (
	TelemetryErrorTimeout     = "timeout"
	TelemetryErrorNetwork     = "network"
	TelemetryErrorApplication = "application"
)

// TelemetryEntry describes one CLI command invocation. It carries no argument
// values or request bodies, so nothing sensitive reaches the telemetry sink.
type TelemetryEntry struct {
	Timestamp  time.Time `json:"timestamp"`
	Command    string    `json:"command"`
	DurationMS int64     `json:"duration_ms"`
	Result     string    `json:"result"`
	ErrorClass string    `json:"error_class,omitempty"`
}

// WriteTelemetryEntry appends one telemetry entry, as a JSON line, to out.
func WriteTelemetryEntry(out io.Writer, entry TelemetryEntry) error {
	if out == nil {
		return errors.New("telemetry stream is nil")
	}

	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now().UTC()
	} else {
		entry.Timestamp = entry.Timestamp.UTC()
	}

	data, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("encoding telemetry entry: %w", err)
	}
	data = append(data, '\n')

	if _, err := out.Write(data); err != nil {
		return fmt.Errorf("writing telemetry entry: %w", err)
	}

	return nil
}

// ClassifyError names the failure class recorded in a telemetry entry.
func ClassifyError(err error) string {
	if err == nil {
		return ""
	}

	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return TelemetryErrorTimeout
	}

	// *url.Error, which wraps HTTP client failures, also satisfies net.Error.
	var netErr net.Error
	if errors.As(err, &netErr) {
		return TelemetryErrorNetwork
	}

	return TelemetryErrorApplication
}
