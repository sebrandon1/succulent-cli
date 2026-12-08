//go:build integration

package integration_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeSucculent serves the two endpoints the CLI uses: a root page listing
// environments and one /infoplan/<env> page per environment.
type fakeSucculent struct {
	server *httptest.Server
	rec    *record

	delay  time.Duration
	refuse atomic.Bool // answer the next /infoplan request with a 429
}

func newFakeSucculent(t *testing.T, envs int, delay time.Duration) *fakeSucculent {
	t.Helper()

	f := &fakeSucculent{delay: delay, rec: &record{}}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		f.rec.enter()
		defer f.rec.leave()
		f.rec.arrive()

		time.Sleep(f.delay)
		_, _ = w.Write([]byte(mainPage(envs)))
	})
	mux.HandleFunc("/infoplan/", func(w http.ResponseWriter, r *http.Request) {
		f.rec.enter()
		defer f.rec.leave()

		// Count every request, including one refused with 429: the point of
		// the retry test is how many requests the server actually saw.
		f.rec.arrive()

		if f.refuse.Swap(false) {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)

			return
		}

		time.Sleep(f.delay)

		name := strings.TrimPrefix(r.URL.Path, "/infoplan/")
		_, _ = fmt.Fprintf(w, infoPageTemplate, name)
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)

	return f
}

// enable429 makes the next /infoplan request be refused with a 429 that asks
// for a one-second wait. It must be called before the CLI runs.
func (f *fakeSucculent) enable429() {
	f.refuse.Store(true)
}

// listArgs are the arguments every test shares; per-test flags are appended.
func (f *fakeSucculent) listArgs(extra ...string) []string {
	return append([]string{
		"list",
		"--url", f.server.URL,
		"--no-cache",
		"--no-version-check",
	}, extra...)
}

// TestListDefaultsArePaced proves the shipped defaults pace a fan-out. Six
// environments mean seven requests: the three-request burst goes out at once
// and the remaining four are spaced at the default two per second, so the run
// cannot finish in much under two seconds.
func TestListDefaultsArePaced(t *testing.T) {
	const envs = 6

	server := newFakeSucculent(t, envs, 0)

	elapsed := runCLI(t, server.listArgs()...)

	if elapsed < 1500*time.Millisecond {
		t.Errorf("list of %d environments took %v; default pacing should take about 2s", envs, elapsed)
	}

	maxInFlight, hits, _ := server.rec.stats()
	if hits != envs+1 {
		t.Errorf("served %d requests, want %d", hits, envs+1)
	}

	if maxInFlight > 3 {
		t.Errorf("%d requests were in flight at once; the default --concurrency is 3", maxInFlight)
	}
}

// TestListCapsConcurrency holds each response open long enough for requests to
// overlap, then checks the fan-out never exceeds --concurrency.
func TestListCapsConcurrency(t *testing.T) {
	const (
		envs          = 12
		concurrency   = 3
		serverLatency = 200 * time.Millisecond
	)

	server := newFakeSucculent(t, envs, serverLatency)

	elapsed := runCLI(t, server.listArgs("--rate-limit", "1000", "--concurrency", strconv.Itoa(concurrency))...)

	// Batches of three against a 200ms server take four rounds, about 800ms;
	// finishing much faster would mean the cap was not in effect.
	if elapsed < 500*time.Millisecond {
		t.Errorf("list took %v; %d requests at %d parallel should take longer", elapsed, envs+1, concurrency)
	}

	maxInFlight, hits, _ := server.rec.stats()
	if hits != envs+1 {
		t.Errorf("served %d requests, want %d", hits, envs+1)
	}

	// A lower bound proves the measurement saw real parallelism, the upper
	// bound is the guarantee under test.
	if maxInFlight < 2 {
		t.Errorf("max in flight was %d; expected the fetches to overlap", maxInFlight)
	}

	if maxInFlight > concurrency {
		t.Errorf("max in flight was %d, want at most %d", maxInFlight, concurrency)
	}
}

// TestListPacesAtConfiguredRate checks that --rate-limit, not just the default,
// governs the request rate.
func TestListPacesAtConfiguredRate(t *testing.T) {
	const (
		envs      = 15
		perSecond = 20
	)

	server := newFakeSucculent(t, envs, 0)

	elapsed := runCLI(t, server.listArgs("--rate-limit", strconv.Itoa(perSecond), "--concurrency", "3")...)

	// One burst of three, then twelve requests at 20/s: at least 600ms.
	if elapsed < 500*time.Millisecond {
		t.Errorf("list at %d req/s took %v, want at least 500ms", perSecond, elapsed)
	}

	_, hits, span := server.rec.stats()
	if span <= 0 {
		t.Fatalf("server saw %d requests with no measurable span", hits)
	}

	if rate := float64(hits-1) / span.Seconds(); rate > perSecond*1.5 {
		t.Errorf("observed %.1f req/s, want no more than %d req/s", rate, perSecond*3/2)
	}
}

// TestListZeroRateDisablesPacing guards the documented escape hatch.
func TestListZeroRateDisablesPacing(t *testing.T) {
	const envs = 6

	server := newFakeSucculent(t, envs, 0)

	elapsed := runCLI(t, server.listArgs("--rate-limit", "0", "--concurrency", "3")...)

	// Unpaced, this is a local round trip per request; paced at the default it
	// would take about two seconds.
	if elapsed > time.Second {
		t.Errorf("--rate-limit 0 took %v; pacing should be disabled", elapsed)
	}
}

// TestListHonorsRetryAfter checks that a 429 is retried after the delay the
// server asked for, instead of immediately retrying or giving up.
func TestListHonorsRetryAfter(t *testing.T) {
	const envs = 3

	server := newFakeSucculent(t, envs, 0)
	server.enable429()

	elapsed := runCLI(t, server.listArgs("--rate-limit", "1000", "--concurrency", "3")...)

	if elapsed < time.Second {
		t.Errorf("list took %v; Retry-After: 1 should hold the retry for a second", elapsed)
	}

	// The root page, one request per environment, and one retried fetch.
	maxInFlight, hits, _ := server.rec.stats()
	if hits != envs+2 {
		t.Errorf("served %d requests, want %d (one retry)", hits, envs+2)
	}

	if maxInFlight > 3 {
		t.Errorf("max in flight was %d, want at most 3", maxInFlight)
	}
}
