package lib

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWriteTelemetryEntry(t *testing.T) {
	var buf bytes.Buffer

	entry := TelemetryEntry{
		Command:    "get info",
		DurationMS: 42,
		Result:     TelemetryResultError,
		ErrorClass: TelemetryErrorApplication,
	}
	if err := WriteTelemetryEntry(&buf, entry); err != nil {
		t.Fatalf("WriteTelemetryEntry() error = %v", err)
	}

	if !strings.HasSuffix(buf.String(), "\n") {
		t.Fatalf("WriteTelemetryEntry() output = %q, want a trailing newline", buf.String())
	}

	var got TelemetryEntry
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("WriteTelemetryEntry() output is not valid JSON: %v", err)
	}

	if got.Command != entry.Command || got.DurationMS != entry.DurationMS {
		t.Errorf("WriteTelemetryEntry() entry = %+v, want command %q and duration %d", got, entry.Command, entry.DurationMS)
	}

	if got.Result != TelemetryResultError || got.ErrorClass != TelemetryErrorApplication {
		t.Errorf("WriteTelemetryEntry() result = %q/%q, want %q/%q", got.Result, got.ErrorClass, TelemetryResultError, TelemetryErrorApplication)
	}

	if got.Timestamp.IsZero() {
		t.Error("WriteTelemetryEntry() left the timestamp zero")
	}

	if got.Timestamp.Location() != time.UTC {
		t.Errorf("WriteTelemetryEntry() timestamp location = %v, want UTC", got.Timestamp.Location())
	}
}

func TestWriteTelemetryEntryAppendsLines(t *testing.T) {
	var buf bytes.Buffer

	for i := 0; i < 2; i++ {
		if err := WriteTelemetryEntry(&buf, TelemetryEntry{Command: "list", Result: TelemetryResultSuccess}); err != nil {
			t.Fatalf("WriteTelemetryEntry() error = %v", err)
		}
	}

	if lines := strings.Split(strings.TrimSpace(buf.String()), "\n"); len(lines) != 2 {
		t.Fatalf("WriteTelemetryEntry() wrote %d lines, want 2: %q", len(lines), buf.String())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestWriteTelemetryEntryWriteError(t *testing.T) {
	if err := WriteTelemetryEntry(failingWriter{}, TelemetryEntry{Command: "list"}); err == nil {
		t.Fatal("WriteTelemetryEntry() with a failing stream should return an error")
	}
}

func TestWriteTelemetryEntryNilStream(t *testing.T) {
	if err := WriteTelemetryEntry(nil, TelemetryEntry{}); err == nil {
		t.Fatal("WriteTelemetryEntry() with a nil stream should fail")
	}
}

func TestClassifyError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "nil", err: nil, want: ""},
		{name: "deadline", err: context.DeadlineExceeded, want: TelemetryErrorTimeout},
		{name: "wrapped deadline", err: fmt.Errorf("request: %w", context.DeadlineExceeded), want: TelemetryErrorTimeout},
		{name: "os deadline", err: os.ErrDeadlineExceeded, want: TelemetryErrorTimeout},
		{name: "network", err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}, want: TelemetryErrorNetwork},
		{name: "application", err: errors.New("invalid --env"), want: TelemetryErrorApplication},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClassifyError(tt.err); got != tt.want {
				t.Fatalf("ClassifyError(%v) = %q, want %q", tt.err, got, tt.want)
			}
		})
	}
}
