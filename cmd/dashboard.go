package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"time"

	"github.com/sebrandon1/succulent-cli/lib"
)

type environmentEvent struct {
	Environment string `json:"environment"`
	Status      string `json:"status"`
	NodesUp     int    `json:"nodes_up"`
	NodeCount   int    `json:"node_count"`
	Owner       string `json:"owner,omitempty"`
	InstallerIP string `json:"installer_ip,omitempty"`
	Change      string `json:"change"`
}

// watchEnvironments refreshes the environment list until the context is
// canceled. On a terminal it redraws a table; otherwise it prints an initial
// table followed by changed rows, or JSON Lines with --output json.
func watchEnvironments(ctx context.Context, filterKey, filterValue string) error {
	ticker := time.NewTicker(listInterval)
	defer ticker.Stop()

	var previous map[string]lib.EnvironmentDetail
	first := true

	for {
		details, err := fetchListDetails(ctx, filterKey, filterValue)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}

			return err
		}

		sortDetails(details, listSortBy)
		changed := changedEnvironments(previous, details)

		switch {
		case outputFormat == outputJSON:
			err = emitEnvironmentEvents(os.Stdout, details, changed, first)
		case stdoutIsTTY():
			_, _ = fmt.Fprint(os.Stdout, "\033[H\033[2J")
			if renderErr := renderEnvironmentTable(os.Stdout, details, changed); renderErr != nil {
				return renderErr
			}
			fmt.Fprintln(os.Stdout, "\n* changed since last refresh; Ctrl-C to exit")
		case first:
			err = renderEnvironmentTable(os.Stdout, details, nil)
		case len(changed) > 0:
			err = renderChangedRows(os.Stdout, details, changed)
		}
		if err != nil {
			return err
		}

		previous = indexDetails(details)
		first = false

		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func indexDetails(details []lib.EnvironmentDetail) map[string]lib.EnvironmentDetail {
	indexed := make(map[string]lib.EnvironmentDetail, len(details))
	for _, detail := range details {
		indexed[detail.Name] = detail
	}

	return indexed
}

// changedEnvironments returns the names whose visible fields differ from the
// previous snapshot. New environments count as changed; the first snapshot
// (previous == nil) is not a change.
func changedEnvironments(previous map[string]lib.EnvironmentDetail, current []lib.EnvironmentDetail) map[string]bool {
	changed := make(map[string]bool)
	if previous == nil {
		return changed
	}

	for _, detail := range current {
		old, ok := previous[detail.Name]
		if !ok || old.Status != detail.Status || old.NodesUp != detail.NodesUp ||
			old.NodeCount != detail.NodeCount || old.Owner != detail.Owner ||
			old.InstallerIP != detail.InstallerIP || old.Group != detail.Group {
			changed[detail.Name] = true
		}
	}

	return changed
}

func emitEnvironmentEvents(w io.Writer, details []lib.EnvironmentDetail, changed map[string]bool, first bool) error {
	encoder := json.NewEncoder(w)
	for _, detail := range details {
		change := ""
		switch {
		case first:
			change = "snapshot"
		case changed[detail.Name]:
			change = "updated"
		default:
			continue
		}

		event := environmentEvent{
			Environment: detail.Name,
			Status:      detail.Status,
			NodesUp:     detail.NodesUp,
			NodeCount:   detail.NodeCount,
			Owner:       detail.Owner,
			InstallerIP: detail.InstallerIP,
			Change:      change,
		}
		if err := encoder.Encode(event); err != nil {
			return err
		}
	}

	return nil
}

func renderChangedRows(w io.Writer, details []lib.EnvironmentDetail, changed map[string]bool) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, d := range details {
		if !changed[d.Name] {
			continue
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

		fmt.Fprintf(tw, "%s\t%s\t%s\t%d/%d\t%s\t%s\n", d.Name, group, d.Status, d.NodesUp, d.NodeCount, owner, ip)
	}

	return tw.Flush()
}
