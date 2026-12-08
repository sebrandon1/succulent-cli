//go:build integration

// Package integration_test drives the built succulent-cli binary against a
// local fake server. The tests check client behavior that only shows up end to
// end — request pacing, fan-out concurrency, and retry timing — and would
// otherwise rely on measuring a real service.
//
// They are behind the "integration" build tag so `go test ./...` stays fast:
//
//	go test -tags=integration ./integration/...
//	make test-integration
package integration_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// cliCommandTimeout bounds building the binary and running it.
const cliCommandTimeout = 2 * time.Minute

// cliBinary is built once by TestMain and shared by every test.
var cliBinary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "succulent-integration-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "creating temp dir: %v\n", err)
		os.Exit(1)
	}

	code := runTests(m, dir)

	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func runTests(m *testing.M, dir string) int {
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "getwd: %v\n", err)
		return 1
	}

	cliBinary = filepath.Join(dir, "succulent-cli")

	ctx, cancel := context.WithTimeout(context.Background(), cliCommandTimeout)
	defer cancel()

	// #nosec G204 -- the arguments are fixed and the output path is our own
	// temp directory; this is the test harness building the binary under test.
	build := exec.CommandContext(ctx, "go", "build", "-o", cliBinary, ".")
	build.Dir = filepath.Dir(wd)
	build.Stdout = os.Stderr
	build.Stderr = os.Stderr

	if err := build.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "building succulent-cli: %v\n", err)
		return 1
	}

	return m.Run()
}

// record tracks server-side load: how many requests were in flight at once and
// when each one arrived.
type record struct {
	mu          sync.Mutex
	inFlight    int
	maxInFlight int
	arrivals    []time.Time
}

func (r *record) enter() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.inFlight++
	if r.inFlight > r.maxInFlight {
		r.maxInFlight = r.inFlight
	}
}

func (r *record) leave() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.inFlight--
}

func (r *record) arrive() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.arrivals = append(r.arrivals, time.Now())
}

func (r *record) stats() (maxInFlight, hits int, span time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.arrivals) > 1 {
		span = r.arrivals[len(r.arrivals)-1].Sub(r.arrivals[0])
	}

	return r.maxInFlight, len(r.arrivals), span
}

func mainPage(count int) string {
	var b strings.Builder

	b.WriteString("<html><body><table>\n")
	b.WriteString("<tr><th colspan=\"3\">Hosts IT</th></tr>\n")

	for i := 1; i <= count; i++ {
		fmt.Fprintf(&b, "<tr><th>env%d</th><th><button onclick=\"location.href='/infoplan/env%d'\">Info</button></th></tr>\n", i, i)
	}

	b.WriteString("</table></body></html>")

	return b.String()
}

const infoPageTemplate = `<html><body><table>
<tr><th>Plan name</th><th>Client</th><th>Creation Date</th></tr>
<tr><td>%[1]s</td><td>client</td><td>2026-05-27 12:00 testowner</td></tr>
<tr><th>Vm name</th><th>Status</th><th>Ip</th></tr>
<tr><td>%[1]s-installer</td><td>up</td><td>192.168.1.100</td></tr>
<tr><td>%[1]s-master-0</td><td>up</td><td>192.168.1.101</td></tr>
</table></body></html>`

// runCLI executes the binary with a clean environment so a developer's config
// file or SUCCULENT_* variables cannot change the measured behavior.
func runCLI(t *testing.T, args ...string) time.Duration {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// #nosec G204 -- cliBinary is the binary this test just built.
	cmd := exec.CommandContext(ctx, cliBinary, args...)
	cmd.Env = cleanEnv(t)

	start := time.Now()

	out, err := cmd.CombinedOutput()
	elapsed := time.Since(start)

	if ctx.Err() != nil {
		t.Fatalf("CLI timed out after %v: %s", elapsed, out)
	}

	if err != nil {
		t.Fatalf("CLI failed: %v\n%s", err, out)
	}

	return elapsed
}

// cleanEnv drops SUCCULENT_* variables and points HOME at a temp dir so the
// audit log and config file do not leak in from the machine running the tests.
func cleanEnv(t *testing.T) []string {
	t.Helper()

	home := t.TempDir()
	env := make([]string, 0, len(os.Environ()))

	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "SUCCULENT_") {
			continue
		}

		if strings.HasPrefix(entry, "HOME=") || strings.HasPrefix(entry, "XDG_CONFIG_HOME=") {
			continue
		}

		env = append(env, entry)
	}

	return append(env, "HOME="+home, "XDG_CONFIG_HOME="+home)
}
