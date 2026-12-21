package cmd

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sebrandon1/succulent-cli/lib"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

const completionTestMainPage = `<html><body><table>
<tr><th colspan="3">Hosts Lab1</th></tr>
<tr><th>env1</th><th><button onclick="location.href='/infoplan/env1'">Info</button></th></tr>
<tr><th>env2</th><th><button onclick="location.href='/infoplan/env2'">Info</button></th></tr>
<tr><th colspan="3">Hosts Lab2</th></tr>
<tr><th>env3</th><th><button onclick="location.href='/infoplan/env3'">Info</button></th></tr>
</table></body></html>`

func TestCompleteEnvironmentFlag(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(completionTestMainPage))
	})
	defer cleanup()

	completions, directive := completeEnvironmentFlag(nil, nil, "")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("directive = %v, want NoFileComp", directive)
	}

	want := []string{"env1", "env2", "env3"}
	if len(completions) != len(want) {
		t.Fatalf("completions = %v, want %v", completions, want)
	}
	for i := range want {
		if completions[i] != want[i] {
			t.Fatalf("completions = %v, want %v", completions, want)
		}
	}
}

func TestCompleteEnvironmentFlagCommaSeparated(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(completionTestMainPage))
	})
	defer cleanup()

	completions, _ := completeEnvironmentFlag(nil, nil, "env1,en")
	want := []string{"env1,env2", "env1,env3"}

	if len(completions) != len(want) {
		t.Fatalf("completions = %v, want %v", completions, want)
	}
	for i := range want {
		if completions[i] != want[i] {
			t.Fatalf("completions = %v, want %v", completions, want)
		}
	}
}

func TestCompleteEnvironmentOrGroupArg(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeGroupsFile(t, "groups:\n  staging:\n    - env1\n")

	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(completionTestMainPage))
	})
	defer cleanup()

	completions, _ := completeEnvironmentOrGroupArg(nil, nil, "sta")
	if len(completions) != 1 || completions[0] != "staging" {
		t.Fatalf("completions = %v, want [staging]", completions)
	}
}

func TestCompleteEnvironmentFallsBackToCache(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	previousTTL := viper.Get("cache_ttl")
	viper.Set("cache_ttl", "60s")
	t.Cleanup(func() { viper.Set("cache_ttl", previousTTL) })

	cache := lib.NewCache(configDir(), time.Minute)
	cache.SetInfo("cached-env", &lib.ClusterInfo{Environment: "cached-env"})

	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	})
	defer cleanup()

	completions, _ := completeEnvironmentFlag(nil, nil, "cached")
	if len(completions) != 1 || completions[0] != "cached-env" {
		t.Fatalf("completions = %v, want [cached-env]", completions)
	}
}

func TestEnvFlagCompletionRegistered(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cleanup := setupTestServer(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(completionTestMainPage))
	})
	defer cleanup()

	stdout := captureCommandStdout(t)
	rootCmd.SetArgs([]string{"__complete", "--env", "env"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	output := stdout()
	for _, want := range []string{"env1", "env2", "env3", ":4"} {
		if !strings.Contains(output, want) {
			t.Fatalf("completion output missing %q:\n%s", want, output)
		}
	}
}

func TestCachedEnvironmentNamesDisabled(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	previousTTL := viper.Get("cache_ttl")
	viper.Set("cache_ttl", "0s")
	t.Cleanup(func() { viper.Set("cache_ttl", previousTTL) })

	cache := lib.NewCache(configDir(), time.Minute)
	cache.SetInfo("cached-env", &lib.ClusterInfo{Environment: "cached-env"})

	if got := cachedEnvironmentNames(); got != nil {
		t.Fatalf("cachedEnvironmentNames() = %v, want nil when caching is disabled", got)
	}
}

func TestDynamicCompletionRegistered(t *testing.T) {
	if _, ok := rootCmd.GetFlagCompletionFunc("env"); !ok {
		t.Fatal("--env has no registered completion function")
	}

	for _, cmd := range []*cobra.Command{deleteCmd, reprovisionCmd, watchCmd, statusCmd, infoCmd} {
		if cmd.ValidArgsFunction == nil {
			t.Fatalf("%s has no positional completion function", cmd.Name())
		}
	}
}
