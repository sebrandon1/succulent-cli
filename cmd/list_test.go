package cmd

import (
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestListProgressWriter(t *testing.T) {
	origTTY := stderrIsTTY
	t.Cleanup(func() {
		stderrIsTTY = origTTY
		_ = rootCmd.PersistentFlags().Set("quiet", "false")
	})

	tests := []struct {
		name  string
		tty   bool
		quiet bool
		want  io.Writer
	}{
		{name: "terminal shows progress", tty: true, want: os.Stderr},
		{name: "piped output hides progress", tty: false, want: io.Discard},
		{name: "quiet hides progress on a terminal", tty: true, quiet: true, want: io.Discard},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stderrIsTTY = func() bool { return tt.tty }
			// Set the bound flag, not viper directly: viper.Set would override
			// the flag binding for every later test.
			if err := rootCmd.PersistentFlags().Set("quiet", strconv.FormatBool(tt.quiet)); err != nil {
				t.Fatal(err)
			}

			if got := listProgressWriter(); got != tt.want {
				t.Errorf("listProgressWriter() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestListCommandRejectsNonPositiveConcurrency(t *testing.T) {
	cleanup := setupTestServer(okHandler)
	defer cleanup()

	listNoDetail = false
	_ = listCmd.Flags().Set("no-detail", "false")

	t.Cleanup(func() {
		listConcurrency = defaultListConcurrency
		listNoDetail = false
		_ = listCmd.Flags().Set("concurrency", strconv.Itoa(defaultListConcurrency))
		_ = listCmd.Flags().Set("no-detail", "false")
	})

	for _, value := range []string{"0", "-1", "11"} {
		t.Run(value, func(t *testing.T) {
			rootCmd.SetArgs([]string{"list", "--concurrency", value})

			done := make(chan error, 1)
			go func() { done <- rootCmd.Execute() }()

			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), "--concurrency must be between 1 and 10") {
					t.Fatalf("Execute() error = %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("list hung instead of rejecting the concurrency value")
			}
		})
	}
}

const listFlagTestMainPage = `<html><body><table>
<tr><th colspan="3">Hosts Lab1</th></tr>
<tr><th>env2</th><th><button onclick="location.href='/infoplan/env2'">Info</button></th></tr>
<tr><th>env1</th><th><button onclick="location.href='/infoplan/env1'">Info</button></th></tr>
<tr><th colspan="3">Hosts Lab2</th></tr>
<tr><th>env3</th><th><button onclick="location.href='/infoplan/env3'">Info</button></th></tr>
</table></body></html>`

func resetListFlags(t *testing.T) {
	t.Helper()

	listNoDetail = false
	listFilter = ""
	listSortBy = "name"
	listConcurrency = defaultListConcurrency
	_ = listCmd.Flags().Set("no-detail", "false")
	_ = listCmd.Flags().Set("filter", "")
	_ = listCmd.Flags().Set("sort", "name")
	_ = listCmd.Flags().Set("concurrency", strconv.Itoa(defaultListConcurrency))

	t.Cleanup(func() {
		listNoDetail = false
		listFilter = ""
		listSortBy = "name"
		listConcurrency = defaultListConcurrency
		_ = listCmd.Flags().Set("no-detail", "false")
		_ = listCmd.Flags().Set("filter", "")
		_ = listCmd.Flags().Set("sort", "name")
		_ = listCmd.Flags().Set("concurrency", strconv.Itoa(defaultListConcurrency))
	})
}

func runListForTest(t *testing.T, args ...string) (string, error) {
	t.Helper()

	stdout := captureCommandStdout(t)
	rootCmd.SetArgs(append([]string{"list"}, args...))
	err := rootCmd.Execute()

	return stdout(), err
}

func TestListRejectsInvalidFilterBeforeRequest(t *testing.T) {
	resetListFlags(t)
	requests := 0
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_, _ = w.Write([]byte(listFlagTestMainPage))
	})
	defer cleanup()

	_, err := runListForTest(t, "--filter", "bogus=x")
	if err == nil || !strings.Contains(err.Error(), `unknown filter key "bogus"`) {
		t.Fatalf("Execute() error = %v, want unknown filter key", err)
	}
	if requests != 0 {
		t.Fatalf("server requests = %d, want 0", requests)
	}
}

func TestListRejectsInvalidSortBeforeRequest(t *testing.T) {
	resetListFlags(t)
	requests := 0
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_, _ = w.Write([]byte(listFlagTestMainPage))
	})
	defer cleanup()

	_, err := runListForTest(t, "--sort", "bogus")
	if err == nil || !strings.Contains(err.Error(), "invalid --sort") {
		t.Fatalf("Execute() error = %v, want invalid --sort", err)
	}
	if requests != 0 {
		t.Fatalf("server requests = %d, want 0", requests)
	}
}

func TestListNoDetailFiltersByNameAndGroup(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		filter  string
		want    string
		notWant string
	}{
		{name: "group", filter: "group=Lab2", want: "env3", notWant: "env1"},
		{name: "name", filter: "name=env2", want: "env2", notWant: "env3"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			resetListFlags(t)
			cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(listFlagTestMainPage))
			})
			defer cleanup()

			stdout, err := runListForTest(t, "--no-detail", "--filter", testCase.filter, "--output", "table")
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if !strings.Contains(stdout, testCase.want) || strings.Contains(stdout, testCase.notWant) {
				t.Fatalf("output = %q, want %q and not %q", stdout, testCase.want, testCase.notWant)
			}
		})
	}
}

func TestListNoDetailSortsByGroup(t *testing.T) {
	resetListFlags(t)
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(listFlagTestMainPage))
	})
	defer cleanup()

	stdout, err := runListForTest(t, "--no-detail", "--sort", "group", "--output", "table")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	env1 := strings.Index(stdout, "env1")
	env2 := strings.Index(stdout, "env2")
	env3 := strings.Index(stdout, "env3")
	if env1 < 0 || env2 < 0 || env3 < 0 || env1 >= env2 || env2 >= env3 {
		t.Fatalf("output order = %q, want env1, env2, env3", stdout)
	}
}

func TestListNoDetailRejectsDetailOnlyFilterAndSort(t *testing.T) {
	for _, args := range [][]string{
		{"--no-detail", "--filter", "status=active"},
		{"--no-detail", "--filter", "owner=alice"},
		{"--no-detail", "--sort", "status"},
		{"--no-detail", "--sort", "nodes-up"},
	} {
		resetListFlags(t)
		requests := 0
		cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
			requests++
			_, _ = w.Write([]byte(listFlagTestMainPage))
		})

		_, err := runListForTest(t, args...)
		cleanup()
		if err == nil || !strings.Contains(err.Error(), "requires environment details") {
			t.Fatalf("Execute(%v) error = %v, want detail requirement", args, err)
		}
		if requests != 0 {
			t.Fatalf("Execute(%v) made %d requests, want 0", args, requests)
		}
	}
}

func TestParseListFilter(t *testing.T) {
	tests := []struct {
		filter  string
		wantKey string
		wantVal string
		wantErr bool
	}{
		{filter: "", wantKey: "", wantVal: ""},
		{filter: "status=active", wantKey: "status", wantVal: "active"},
		{filter: "NAME=Env1", wantKey: "name", wantVal: "env1"},
		{filter: "status", wantErr: true},
		{filter: "bogus=x", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.filter, func(t *testing.T) {
			key, value, err := parseListFilter(tt.filter)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseListFilter(%q) error = nil, want error", tt.filter)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseListFilter(%q) error = %v", tt.filter, err)
			}
			if key != tt.wantKey || value != tt.wantVal {
				t.Fatalf("parseListFilter(%q) = %q, %q; want %q, %q", tt.filter, key, value, tt.wantKey, tt.wantVal)
			}
		})
	}
}

func TestValidateListSort(t *testing.T) {
	for _, sortBy := range []string{"name", "status", "group", "nodes-up"} {
		if err := validateListSort(sortBy); err != nil {
			t.Errorf("validateListSort(%q) error = %v", sortBy, err)
		}
	}

	if err := validateListSort("bogus"); err == nil {
		t.Fatal("validateListSort(bogus) error = nil, want error")
	}
}

func TestListNameAndGroupFiltersSkipInfoplanFetches(t *testing.T) {
	for _, filter := range []string{"group=Lab2", "name=env3"} {
		t.Run(filter, func(t *testing.T) {
			resetListFlags(t)
			t.Setenv("HOME", t.TempDir())
			var infoplanRequests atomic.Int32
			cleanup := setupTestServer(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/" {
					_, _ = w.Write([]byte(listFlagTestMainPage))
					return
				}
				if strings.HasPrefix(r.URL.Path, "/infoplan/") {
					infoplanRequests.Add(1)
					_, _ = w.Write([]byte("<html><body><table></table></body></html>"))
					return
				}
				http.NotFound(w, r)
			})
			defer cleanup()

			stdout, err := runListForTest(t, "--filter", filter, "--output", "json")
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if infoplanRequests.Load() != 1 {
				t.Fatalf("infoplan requests = %d, want 1", infoplanRequests.Load())
			}
			if !strings.Contains(stdout, "env3") || strings.Contains(stdout, "env1") {
				t.Fatalf("output = %q, want only env3", stdout)
			}
		})
	}
}

func TestListStatusFilterStillFetchesAllInfoplans(t *testing.T) {
	resetListFlags(t)
	t.Setenv("HOME", t.TempDir())
	var infoplanRequests atomic.Int32
	cleanup := setupTestServer(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			_, _ = w.Write([]byte(listFlagTestMainPage))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/infoplan/") {
			infoplanRequests.Add(1)
			_, _ = w.Write([]byte("<html><body><table></table></body></html>"))
			return
		}
		http.NotFound(w, r)
	})
	defer cleanup()

	if _, err := runListForTest(t, "--filter", "status=empty", "--output", "json"); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if infoplanRequests.Load() != 3 {
		t.Fatalf("infoplan requests = %d, want 3", infoplanRequests.Load())
	}
}
