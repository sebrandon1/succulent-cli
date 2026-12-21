package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"text/tabwriter"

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

		if listNoDetail {
			return listBasic(ctx)
		}

		return listDetailed(ctx)
	},
}

func listBasic(ctx context.Context) error {
	envs, err := sharedClient.ListEnvironments(ctx)
	if err != nil {
		return fmt.Errorf("listing environments: %w", err)
	}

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

func listDetailed(ctx context.Context) error {
	if listConcurrency < 1 || listConcurrency > lib.MaxListConcurrency {
		return usageErrorf("--concurrency must be between 1 and %d, got %d", lib.MaxListConcurrency, listConcurrency)
	}

	var cache *lib.Cache
	if !listNoCache && sharedCache != nil {
		cache = sharedCache
	}

	details, err := sharedClient.ListEnvironmentsWithInfo(ctx, listConcurrency, cache, listProgressWriter())
	if err != nil {
		return fmt.Errorf("listing environments: %w", err)
	}

	if listFilter != "" {
		details, err = filterDetails(details, listFilter)
		if err != nil {
			return err
		}
	}

	sortDetails(details, listSortBy)

	if outputFormat == outputJSON {
		return printJSON(details)
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tGROUP\tSTATUS\tNODES\tOWNER\tINSTALLER IP")

	for _, d := range details {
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

		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", d.Name, group, colorStatus(d.Status), nodes, owner, ip)
	}

	return w.Flush()
}

func filterDetails(details []lib.EnvironmentDetail, filter string) ([]lib.EnvironmentDetail, error) {
	parts := strings.SplitN(filter, "=", 2)
	if len(parts) != 2 {
		return nil, usageErrorf("invalid filter format %q; expected key=value (e.g., status=active)", filter)
	}

	key := strings.ToLower(parts[0])
	val := strings.ToLower(parts[1])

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
		default:
			return nil, usageErrorf("unknown filter key %q; valid keys: name, status, group, owner", key)
		}

		if strings.EqualFold(fieldVal, val) {
			filtered = append(filtered, d)
		}
	}

	return filtered, nil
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
