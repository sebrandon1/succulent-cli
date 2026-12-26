package cmd

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/sebrandon1/succulent-cli/lib"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

const completionLookupTimeout = 2 * time.Second

func completeEnvironmentFlag(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	return completeEnvironmentNames(toComplete, false), cobra.ShellCompDirectiveNoFileComp
}

func completeEnvironmentOrGroupArg(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	return completeEnvironmentNames(toComplete, true), cobra.ShellCompDirectiveNoFileComp
}

// completeEnvironmentNames completes the current comma-separated --env
// segment, or a positional environment/group argument. includeGroups adds
// group names from groups.yaml.
func completeEnvironmentNames(toComplete string, includeGroups bool) []string {
	prefix, current := splitCompletionWord(toComplete)

	selected := make(map[string]bool)
	if prefix != "" {
		for _, name := range strings.Split(strings.TrimSuffix(prefix, ","), ",") {
			selected[name] = true
		}
	}

	var completions []string
	for _, candidate := range environmentNameCandidates(includeGroups) {
		if selected[candidate] {
			continue
		}
		if current != "" && !strings.HasPrefix(strings.ToLower(candidate), strings.ToLower(current)) {
			continue
		}

		completions = append(completions, prefix+candidate)
	}

	return completions
}

func splitCompletionWord(word string) (prefix, current string) {
	if idx := strings.LastIndex(word, ","); idx >= 0 {
		return word[:idx+1], word[idx+1:]
	}

	return "", word
}

func environmentNameCandidates(includeGroups bool) []string {
	seen := make(map[string]bool)
	var candidates []string

	if includeGroups {
		if groups, err := loadEnvironmentGroups(); err == nil {
			for name := range groups {
				if !seen[name] {
					seen[name] = true
					candidates = append(candidates, name)
				}
			}
		}
	}

	for _, name := range fetchEnvironmentNames() {
		if !seen[name] {
			seen[name] = true
			candidates = append(candidates, name)
		}
	}

	sort.Strings(candidates)

	return candidates
}

// fetchEnvironmentNames asks the configured server for environment names,
// falling back to the local cache when the server is unreachable. Completion
// must stay fast and silent, so the lookup has a short timeout and no logger.
func fetchEnvironmentNames() []string {
	opts, err := resolveClientOptions()
	if err == nil {
		opts.Timeout = completionLookupTimeout

		client, clientErr := lib.NewClientWithOptions(
			viper.GetString("url"),
			!viper.GetBool("verify_ssl"),
			viper.GetString("ca_cert"),
			opts,
		)
		if clientErr == nil {
			ctx, cancel := context.WithTimeout(context.Background(), completionLookupTimeout)
			defer cancel()

			if envs, listErr := client.ListEnvironments(ctx); listErr == nil {
				names := make([]string, 0, len(envs))
				for _, env := range envs {
					names = append(names, env.Name)
				}

				return names
			}
		}
	}

	return cachedEnvironmentNames()
}

func cachedEnvironmentNames() []string {
	ttl, err := resolveCacheTTL()
	if err != nil || ttl <= 0 {
		return nil
	}

	return lib.NewCache(configDir(), ttl).CachedEnvironments()
}

// registerDynamicCompletion wires value completion for --env and for
// positional environment/group arguments. It must run after root.go defines
// the persistent flags, so root.go calls it from its init().
func registerDynamicCompletion() {
	_ = rootCmd.RegisterFlagCompletionFunc("env", completeEnvironmentFlag)

	// These commands accept environment groups as positional arguments.
	for _, cmd := range []*cobra.Command{
		deleteCmd,
		reprovisionCmd,
		snoProvisionCmd,
		snoKubeconfigCmd,
		ztpProvisionCmd,
		ztpKubeconfigCmd,
		hsProvisionCmd,
		hsKubeconfigCmd,
		fetchKubeconfigCmd,
	} {
		cmd.ValidArgsFunction = completeEnvironmentOrGroupArg
	}

	// These commands take a single environment.
	for _, cmd := range []*cobra.Command{watchCmd, statusCmd, infoCmd} {
		cmd.ValidArgsFunction = completeEnvironmentFlag
	}
}
