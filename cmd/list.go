package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/sebrandon1/succulent-cli/lib"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var (
	listNoDetail    bool
	listNoCache     bool
	listConcurrency int
	listSortBy      string
	listFilter      string
	listWatch       bool
	listInterval    time.Duration
)

var listCmd = &cobra.Command{
	Use:   "list",
	Short: "List available environments",
	Long: `Fetch the main page and list all available environments with status details.

The --filter flag supports a single key=value match (case-insensitive).
Valid keys: name, status, group, owner.
For complex filtering, use --output json and pipe to jq:

  succulent-cli list --output json | jq '.[] | select(.status == "active" and .group == "Lab1")'`,
	Example: `  succulent-cli list
  succulent-cli list --no-detail
  succulent-cli list --no-cache
  succulent-cli list --filter status=active
  succulent-cli list --output json | jq '.[] | select(.owner == "jdoe")'`,
	RunE: func(cmd *cobra.Command, _ []string) error {
		ctx := cmd.Context()

		filterKey, filterValue, err := parseListFilter(listFilter)
		if err != nil {
			return err
		}

		if err := validateListSort(listSortBy); err != nil {
			return err
		}

		if listNoDetail {
			if filterKey == "status" || filterKey == "owner" {
				return usageErrorf("--filter %s requires environment details; remove --no-detail", filterKey)
			}
			if listSortBy == "status" || listSortBy == "nodes-up" {
				return usageErrorf("--sort %s requires environment details; remove --no-detail", listSortBy)
			}
			if listWatch {
				return fmt.Errorf("--watch requires environment details; remove --no-detail")
			}

			return listBasic(ctx, filterKey, filterValue)
		}

		if listWatch {
			if listInterval <= 0 {
				return fmt.Errorf("--interval must be greater than zero")
			}

			return watchEnvironments(ctx, filterKey, filterValue)
		}

		return listDetailed(ctx, filterKey, filterValue)
	},
}

// parseListFilter validates a --filter value before any request is made.
// An empty filter is valid and returns empty key and value.
func parseListFilter(filter string) (string, string, error) {
	if filter == "" {
		return "", "", nil
	}

	parts := strings.SplitN(filter, "=", 2)
	if len(parts) != 2 {
		return "", "", usageErrorf("invalid filter format %q; expected key=value (e.g., status=active)", filter)
	}

	key := strings.ToLower(parts[0])
	value := strings.ToLower(parts[1])

	switch key {
	case "name", "status", "group", "owner":
		return key, value, nil
	default:
		return "", "", usageErrorf("unknown filter key %q; valid keys: name, status, group, owner", key)
	}
}

func validateListSort(sortBy string) error {
	switch sortBy {
	case "name", "status", "group", "nodes-up":
		return nil
	default:
		return usageErrorf("invalid --sort %q: must be name, status, group, or nodes-up", sortBy)
	}
}

func listBasic(ctx context.Context, filterKey, filterValue string) error {
	envs, err := sharedClient.ListEnvironments(ctx)
	if err != nil {
		return fmt.Errorf("listing environments: %w", err)
	}

	if filterKey != "" {
		envs = filterEnvironments(envs, filterKey, filterValue)
	}

	sort.Slice(envs, func(i, j int) bool {
		if listSortBy == "group" {
			if envs[i].Group != envs[j].Group {
				return envs[i].Group < envs[j].Group
			}
		}

		return envs[i].Name < envs[j].Name
	})

	if outputFormat == outputJSON {
		return printJSON(envs)
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tGROUP")

	for _, env := range envs {
		group := env.Group
		if group == "" {
			group = "-"
		}

		fmt.Fprintf(w, "%s\t%s\n", env.Name, group)
	}

	return w.Flush()
}

func filterEnvironments(envs []lib.EnvironmentInfo, key, value string) []lib.EnvironmentInfo {
	filtered := make([]lib.EnvironmentInfo, 0, len(envs))
	for _, env := range envs {
		field := env.Name
		if key == "group" {
			field = env.Group
		}

		if strings.EqualFold(field, value) {
			filtered = append(filtered, env)
		}
	}

	return filtered
}

func listDetailsForFilter(ctx context.Context, envs []lib.EnvironmentInfo, filterKey, filterValue string, cache *lib.Cache) ([]lib.EnvironmentDetail, error) {
	// name and group come from the main page, so filter before the infoplan
	// fan-out. status and owner need infoplan data and are filtered below.
	if filterKey == "name" || filterKey == "group" {
		envs = filterEnvironments(envs, filterKey, filterValue)
	}

	details, err := sharedClient.ListEnvironmentsWithInfoFor(ctx, envs, listConcurrency, cache, listProgressWriter())
	if err != nil {
		return nil, err
	}

	if filterKey == "status" || filterKey == "owner" {
		details = filterDetailsBy(details, filterKey, filterValue)
	}

	return details, nil
}

func fetchListDetails(ctx context.Context, filterKey, filterValue string) ([]lib.EnvironmentDetail, error) {
	var cache *lib.Cache
	if !listNoCache && sharedCache != nil {
		cache = sharedCache
	}

	envs, err := sharedClient.ListEnvironments(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing environments: %w", err)
	}

	details, err := listDetailsForFilter(ctx, envs, filterKey, filterValue, cache)
	if err != nil {
		return nil, fmt.Errorf("listing environments: %w", err)
	}

	return details, nil
}

func listDetailed(ctx context.Context, filterKey, filterValue string) error {
	if listConcurrency < 1 || listConcurrency > lib.MaxListConcurrency {
		return usageErrorf("--concurrency must be between 1 and %d, got %d", lib.MaxListConcurrency, listConcurrency)
	}

	details, err := fetchListDetails(ctx, filterKey, filterValue)
	if err != nil {
		return err
	}

	sortDetails(details, listSortBy)

	if outputFormat == outputJSON {
		return printJSON(details)
	}

	return renderEnvironmentTable(os.Stdout, details, nil)
}

// renderEnvironmentTable writes the environment table. A non-nil changed set
// marks rows that changed since the previous dashboard refresh.
func renderEnvironmentTable(w io.Writer, details []lib.EnvironmentDetail, changed map[string]bool) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tGROUP\tSTATUS\tNODES\tOWNER\tINSTALLER IP")

	for _, d := range details {
		name := d.Name
		if changed[d.Name] {
			name = "*" + name
		}

		group := d.Group
		if group == "" {
			group = "-"
		}

		owner := d.Owner
		if owner == "" {
			owner = "-"
		}

		ip := d.InstallerIP
		if ip == "" {
			ip = "-"
		}

		nodes := fmt.Sprintf("%d/%d", d.NodesUp, d.NodeCount)

		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", name, group, colorStatus(d.Status), nodes, owner, ip)
	}

	return tw.Flush()
}

func filterDetails(details []lib.EnvironmentDetail, filter string) ([]lib.EnvironmentDetail, error) {
	key, value, err := parseListFilter(filter)
	if err != nil {
		return nil, err
	}

	return filterDetailsBy(details, key, value), nil
}

func filterDetailsBy(details []lib.EnvironmentDetail, key, value string) []lib.EnvironmentDetail {
	var filtered []lib.EnvironmentDetail

	for _, d := range details {
		var fieldVal string

		switch key {
		case "name":
			fieldVal = d.Name
		case "status":
			fieldVal = d.Status
		case "group":
			fieldVal = d.Group
		case "owner":
			fieldVal = d.Owner
		}

		if strings.EqualFold(fieldVal, value) {
			filtered = append(filtered, d)
		}
	}

	return filtered
}

func sortDetails(details []lib.EnvironmentDetail, sortBy string) {
	sort.Slice(details, func(i, j int) bool {
		switch sortBy {
		case "status":
			return details[i].Status < details[j].Status
		case "group":
			return details[i].Group < details[j].Group
		case "nodes-up":
			return details[i].NodesUp > details[j].NodesUp
		default:
			return details[i].Name < details[j].Name
		}
	})
}

func init() {
	listCmd.Flags().BoolVar(&listNoDetail, "no-detail", false, "Skip fetching per-environment info (fast mode)")
	listCmd.Flags().BoolVar(&listNoCache, "no-cache", false, "Bypass the info cache (TTL: --cache-ttl, default 60s)")
	listCmd.Flags().IntVar(&listConcurrency, "concurrency", defaultListConcurrency,
		fmt.Sprintf("Number of parallel info fetches (1-%d)", lib.MaxListConcurrency))
	listCmd.Flags().StringVar(&listSortBy, "sort", "name", "Sort by field: name, status, group, nodes-up")
	listCmd.Flags().StringVar(&listFilter, "filter", "", "Filter by single field: key=value (valid keys: name, status, group, owner; use --output json | jq for complex queries)")
	listCmd.Flags().BoolVar(&listWatch, "watch", false, "Live-updating environment dashboard")
	listCmd.Flags().DurationVar(&listInterval, "interval", 10*time.Second, "Refresh interval for --watch (e.g. 5s, 1m)")

	rootCmd.AddCommand(listCmd)
}

// listProgressWriter returns where the per-environment progress line goes.
// The line is redrawn with carriage returns, so it is only useful on an
// interactive terminal; piped or captured output gets nothing.
func listProgressWriter() io.Writer {
	if viper.GetBool("quiet") || !stderrIsTTY() {
		return io.Discard
	}

	return os.Stderr
}
