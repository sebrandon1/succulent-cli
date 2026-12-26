package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sebrandon1/succulent-cli/lib"
	"github.com/spf13/viper"
)

func TestChangedEnvironments(t *testing.T) {
	base := lib.EnvironmentDetail{Name: "env1", Status: "active", NodesUp: 2, NodeCount: 2, Owner: "alice", InstallerIP: "192.168.1.100", Group: "Lab1"}

	if changed := changedEnvironments(nil, []lib.EnvironmentDetail{base}); len(changed) != 0 {
		t.Fatalf("first snapshot changes = %v, want none", changed)
	}

	previous := map[string]lib.EnvironmentDetail{"env1": base}
	if changed := changedEnvironments(previous, []lib.EnvironmentDetail{base}); len(changed) != 0 {
		t.Fatalf("unchanged environment reported as changed: %v", changed)
	}

	updated := base
	updated.Status = "partial"
	updated.NodesUp = 1
	if changed := changedEnvironments(previous, []lib.EnvironmentDetail{updated}); !changed["env1"] {
		t.Fatalf("status change not reported: %v", changed)
	}

	if changed := changedEnvironments(previous, []lib.EnvironmentDetail{base, {Name: "env2", Status: "empty"}}); !changed["env2"] {
		t.Fatalf("new environment not reported: %v", changed)
	}
}

func TestWatchEnvironmentsJSON(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var requests atomic.Int32

	cleanup := setupTestServer(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`<html><body><table>
<tr><th colspan="3">Hosts Lab1</th></tr>
<tr><th>env1</th><th><button onclick="location.href='/infoplan/env1'">Info</button></th></tr>
</table></body></html>`))
		case "/infoplan/env1":
			if requests.Add(1) == 1 {
				_, _ = w.Write([]byte(`<html><body><table>
<tr><th>Plan name</th><th>Client</th><th>Creation Date</th></tr>
<tr><td>plan</td><td>client</td><td>2026-05-27 12:00 alice</td></tr>
<tr><th>Vm name</th><th>Status</th><th>Ip</th></tr>
<tr><td>env1-installer</td><td>up</td><td>192.168.1.100</td></tr>
</table></body></html>`))
				return
			}
			_, _ = w.Write([]byte(`<html><body><table>
<tr><th>Plan name</th><th>Client</th><th>Creation Date</th></tr>
<tr><td>plan</td><td>client</td><td>2026-05-27 12:00 alice</td></tr>
<tr><th>Vm name</th><th>Status</th><th>Ip</th></tr>
<tr><td>env1-installer</td><td>down</td><td>192.168.1.100</td></tr>
</table></body></html>`))
		default:
			http.NotFound(w, r)
		}
	})
	defer cleanup()

	previousRate := viper.Get("rate_limit")
	viper.Set("rate_limit", 0)
	t.Cleanup(func() { viper.Set("rate_limit", previousRate) })

	if err := initSharedClient(context.Background()); err != nil {
		t.Fatalf("initSharedClient() error = %v", err)
	}

	previousOutput := outputFormat
	previousInterval := listInterval
	previousSort := listSortBy
	previousNoCache := listNoCache
	outputFormat = outputJSON
	listInterval = 20 * time.Millisecond
	listSortBy = "name"
	listNoCache = true
	t.Cleanup(func() {
		outputFormat = previousOutput
		listInterval = previousInterval
		listSortBy = previousSort
		listNoCache = previousNoCache
	})

	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()

	stdout := captureCommandStdout(t)
	if err := watchEnvironments(ctx, "", ""); err != nil {
		t.Fatalf("watchEnvironments() error = %v", err)
	}
	output := stdout()

	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) < 2 {
		t.Fatalf("output has %d lines, want a snapshot and an update:\n%s", len(lines), output)
	}

	var first map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("first line is not JSON: %v\n%s", err, lines[0])
	}
	if first["change"] != "snapshot" || first["environment"] != "env1" {
		t.Fatalf("first event = %v, want env1 snapshot", first)
	}

	foundUpdate := false
	for _, line := range lines[1:] {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("line is not JSON: %v\n%s", err, line)
		}
		if event["change"] == "updated" {
			foundUpdate = true
			if event["status"] != "partial" {
				t.Fatalf("updated event status = %v, want partial", event["status"])
			}
		}
	}
	if !foundUpdate {
		t.Fatalf("no updated event found:\n%s", output)
	}
}

func TestListWatchRejectsNoDetail(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	previousWatch, previousNoDetail := listWatch, listNoDetail
	t.Cleanup(func() {
		listWatch, listNoDetail = previousWatch, previousNoDetail
		_ = listCmd.Flags().Set("watch", "false")
		_ = listCmd.Flags().Set("no-detail", "false")
	})

	rootCmd.SetArgs([]string{"list", "--watch", "--no-detail"})
	if err := rootCmd.Execute(); err == nil || !strings.Contains(err.Error(), "--watch requires environment details") {
		t.Fatalf("Execute() error = %v, want the --no-detail rejection", err)
	}
}

func TestRenderEnvironmentTableMarksChanges(t *testing.T) {
	var buf strings.Builder
	details := []lib.EnvironmentDetail{{Name: "env1", Status: "active", NodesUp: 2, NodeCount: 2}}

	if err := renderEnvironmentTable(&buf, details, map[string]bool{"env1": true}); err != nil {
		t.Fatalf("renderEnvironmentTable() error = %v", err)
	}
	if !strings.Contains(buf.String(), "*env1") {
		t.Fatalf("output missing change marker:\n%s", buf.String())
	}
}

func TestRenderChangedRows(t *testing.T) {
	var buf strings.Builder
	details := []lib.EnvironmentDetail{
		{Name: "env1", Status: "active", NodesUp: 2, NodeCount: 2},
		{Name: "env2", Status: "partial", NodesUp: 1, NodeCount: 2, Owner: "alice", InstallerIP: "192.168.1.100"},
	}

	if err := renderChangedRows(&buf, details, map[string]bool{"env2": true}); err != nil {
		t.Fatalf("renderChangedRows() error = %v", err)
	}

	output := buf.String()
	if strings.Contains(output, "env1") {
		t.Fatalf("unchanged environment was printed:\n%s", output)
	}
	for _, want := range []string{"env2", "partial", "1/2", "alice", "192.168.1.100"} {
		if !strings.Contains(output, want) {
			t.Fatalf("output missing %q:\n%s", want, output)
		}
	}
}

func TestWatchEnvironmentsCanceledContext(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	if err := initSharedClient(context.Background()); err != nil {
		t.Fatalf("initSharedClient() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := watchEnvironments(ctx, "", ""); err != nil {
		t.Fatalf("watchEnvironments() error = %v, want a clean exit on cancellation", err)
	}
}
