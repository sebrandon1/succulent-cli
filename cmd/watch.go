package cmd

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

var controlPlaneOnly bool

const (
	watchTypeAuto = "auto"
	watchTypeMNO  = "mno"
	watchTypeZTP  = "ztp"
)

// watchEnvTypes lists the accepted --type values for watch.
var watchEnvTypes = []string{watchTypeAuto, watchTypeMNO, watchTypeZTP}

var (
	watchAfterProvision       bool
	provisionWaitMinutes      int
	provisionPollIntervalSecs int
	provisionControlPlaneOnly bool
	watchEnvType              string
)

func addProvisionWatchFlags(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&watchAfterProvision, "watch", false, "Wait for the cluster to become ready after submission")
	cmd.Flags().IntVar(&provisionWaitMinutes, "max-wait", defaultMaxWaitMinutes, "Maximum minutes to wait with --watch")
	cmd.Flags().IntVar(&provisionPollIntervalSecs, "poll-interval", defaultPollIntervalSecs, "Seconds between checks with --watch (0 uses adaptive polling; minimum override is 5)")
	cmd.Flags().BoolVar(&provisionControlPlaneOnly, "control-plane-only", false, "With --watch, consider ready when installer and masters are up")
}

func validatePollInterval(pollIntervalSecs int) error {
	if pollIntervalSecs < 0 || (pollIntervalSecs > 0 && pollIntervalSecs < minPollIntervalSecs) {
		return usageErrorf("--poll-interval must be 0 (adaptive) or at least %d seconds", minPollIntervalSecs)
	}
	return nil
}

func validateWatchEnvType(watchType string) error {
	for _, candidate := range watchEnvTypes {
		if watchType == candidate {
			return nil
		}
	}
	return usageErrorf("--type must be one of %s", strings.Join(watchEnvTypes, ", "))
}

func validateProvisionWatchFlags(dryRun bool) error {
	if !watchAfterProvision {
		return nil
	}
	if dryRun {
		return usageErrorf("--watch cannot be used with --dry-run")
	}
	if provisionWaitMinutes <= 0 {
		return usageErrorf("--max-wait must be greater than zero")
	}
	if err := validatePollInterval(provisionPollIntervalSecs); err != nil {
		return err
	}
	return nil
}

func waitForProvisioning(cmd *cobra.Command, environment, operation, message string) (string, error) {
	if !watchAfterProvision {
		return message, nil
	}
	fmt.Fprintf(os.Stderr, "%s; waiting for cluster readiness\n", message)
	return waitForClusterReadiness(cmd, environment, operation, message, provisionWaitMinutes, provisionPollIntervalSecs, provisionControlPlaneOnly)
}

// waitForClusterReadiness waits for the nodes to come up. controlPlaneOnly
// makes it stop once installer and masters are up, without waiting for workers.
func waitForClusterReadiness(cmd *cobra.Command, environment, operation, message string, maxWait int, pollIntervalSecs int, controlPlaneOnly bool) (string, error) {
	installerIP, err := sharedClient.WaitForClusterReady(cmd.Context(), environment, maxWait, pollIntervalSecs, os.Stderr, controlPlaneOnly)
	if err != nil {
		return "", fmt.Errorf("%s request submitted, but waiting for the cluster failed: %w", operation, err)
	}
	return fmt.Sprintf("%s; cluster ready (installer IP: %s)", message, installerIP), nil
}

// waitForZTPProvisioning watches a ZTP run through its Ansible log. Node
// status alone can't show ZTP progress: reprovisioning reuses nodes that are
// already up, and a failed playbook leaves them up. It waits for a run newer
// than baseline (see lib.Client.LogPrefix), follows it to the play recap,
// fails if any host failed, then confirms the nodes are ready. A nil or empty
// baseline skips the new-run check: watch uses that to re-attach to the
// currently running playbook instead of waiting for a fresh one.
func waitForZTPProvisioning(cmd *cobra.Command, environment, message string, baseline []byte) (string, error) {
	if !watchAfterProvision {
		return message, nil
	}

	const operation = "ztp provision"
	pollIntervalSecs := provisionPollIntervalSecs
	controlPlaneOnly := provisionControlPlaneOnly
	maxWait := provisionWaitMinutes
	return streamZTPPlaybook(cmd, environment, message, baseline, operation, maxWait, pollIntervalSecs, controlPlaneOnly)
}

// streamZTPPlaybook streams the Ansible log for environment until its play
// recap reports success (or a host fails), then waits for cluster readiness.
func streamZTPPlaybook(cmd *cobra.Command, environment, message string, baseline []byte, operation string, maxWait int, pollIntervalSecs int, controlPlaneOnly bool) (string, error) {
	fmt.Fprintf(os.Stderr, "%s; waiting for the ZTP playbook to finish\n", message)

	deadline := time.Now().Add(time.Duration(maxWait) * time.Minute)
	ctx, cancel := context.WithDeadline(cmd.Context(), deadline)
	defer cancel()

	progress := &taskProgressWriter{w: os.Stderr}
	if err := sharedClient.WaitForPlaybook(ctx, environment, baseline, playbookPollInterval(pollIntervalSecs), progress); err != nil {
		return "", fmt.Errorf("%s request submitted, but the playbook did not succeed: %w", operation, err)
	}

	remaining := int(math.Ceil(time.Until(deadline).Minutes()))
	return waitForClusterReadiness(cmd, environment, operation, message+"; playbook finished", max(remaining, 1), pollIntervalSecs, controlPlaneOnly)
}

const defaultPlaybookPollInterval = 15 * time.Second

func playbookPollInterval(pollIntervalSecs int) time.Duration {
	if pollIntervalSecs > 0 {
		return time.Duration(pollIntervalSecs) * time.Second
	}
	return defaultPlaybookPollInterval
}

// isZTPEnvironment reports whether the environment has an Ansible log: ZTP
// runs are logged to /ztp_log/<env>, other types have no such endpoint. A
// non-empty prefix means a run exists, so watch follows it instead of only
// polling node status.
func isZTPEnvironment(ctx context.Context, env string) bool {
	prefix, err := sharedClient.LogPrefix(ctx, env)
	return err == nil && len(prefix) > 0
}

// resolveWatchEnvType picks the ZTP stream path for --type ztp and for auto
// when the environment has an Ansible log; anything else stays on node-status
// polling. A failed detection probe falls back to polling, so a wrong guess
// degrades to the old behavior instead of erroring.
func resolveWatchEnvType(ctx context.Context) (string, error) {
	if err := validateWatchEnvType(watchEnvType); err != nil {
		return "", err
	}

	switch watchEnvType {
	case watchTypeZTP:
		return watchTypeZTP, nil
	case watchTypeMNO:
		return watchTypeMNO, nil
	default:
		if isZTPEnvironment(ctx, envName) {
			return watchTypeZTP, nil
		}
		return watchTypeMNO, nil
	}
}

// taskProgressWriter turns a streamed Ansible log into short progress output:
// only the PLAY, TASK and PLAY RECAP headers.
type taskProgressWriter struct {
	w       io.Writer
	partial []byte
}

func (t *taskProgressWriter) Write(p []byte) (int, error) {
	t.partial = append(t.partial, p...)
	for {
		end := bytes.IndexByte(t.partial, '\n')
		if end < 0 {
			break
		}
		line := strings.TrimRight(string(t.partial[:end]), "\r")
		t.partial = t.partial[end+1:]

		if strings.HasPrefix(line, "PLAY ") || strings.HasPrefix(line, "TASK [") {
			fmt.Fprintf(t.w, "  %s\n", strings.TrimRight(line, " *"))
		}
	}
	return len(p), nil
}

func provisionResultStatus() string {
	if watchAfterProvision {
		return "ready"
	}
	return "submitted"
}

var watchCmd = &cobra.Command{
	Use:   "watch",
	Short: "Watch cluster provisioning until nodes are up",
	Long: `Monitor provisioning progress until nodes are up with assigned IPs, then print the installer IP.

ZTP environments stream the Ansible playbook log (PLAY/TASK headers) until the play recap, then confirm readiness — re-attachable after a lost terminal. By default --type auto probes /ztp_log/<env> to pick this path; pass --type mno or --type ztp to skip detection.

Use --control-plane-only to report ready once the installer and masters are up, without waiting for workers.`,
	Example: `  succulent-cli watch --env myenv
  succulent-cli watch --env myenv --type ztp
  succulent-cli watch --env myenv --control-plane-only
  succulent-cli watch --env myenv --max-wait 90 --poll-interval 15`,
	RunE: func(cmd *cobra.Command, _ []string) error {
		if err := validatePollInterval(pollIntervalSecs); err != nil {
			return err
		}

		watchType, err := resolveWatchEnvType(cmd.Context())
		if err != nil {
			return err
		}
		if watchType == watchTypeZTP {
			message, err := streamZTPPlaybook(cmd, envName, "watching ZTP environment", nil, "ztp provision", maxWaitMinutes, pollIntervalSecs, controlPlaneOnly)
			if err != nil {
				return fmt.Errorf("watching cluster: %w", err)
			}

			return printResult(CommandResult{
				Status:      "ready",
				Environment: envName,
				Message:     message,
			}, outputFormat)
		}

		ip, err := sharedClient.WaitForClusterReady(cmd.Context(), envName, maxWaitMinutes, pollIntervalSecs, os.Stderr, controlPlaneOnly)
		if err != nil {
			return fmt.Errorf("watching cluster: %w", err)
		}

		return printResult(CommandResult{
			Status:      "ready",
			Environment: envName,
			Message:     fmt.Sprintf("\nInstaller IP: %s", ip),
		}, outputFormat)
	},
}

func init() {
	watchCmd.Flags().IntVar(&maxWaitMinutes, "max-wait", defaultMaxWaitMinutes, "Maximum minutes to wait")
	watchCmd.Flags().IntVar(&pollIntervalSecs, "poll-interval", defaultPollIntervalSecs, "Seconds between status checks (0 uses adaptive polling; minimum override is 5)")
	watchCmd.Flags().BoolVar(&controlPlaneOnly, "control-plane-only", false, "Report ready when installer and masters are up (don't wait for workers)")
	watchCmd.Flags().StringVar(&watchEnvType, "type", watchTypeAuto, fmt.Sprintf("Environment type: %s. auto probes /ztp_log/<env> to pick the ZTP log-stream path; ztp always streams the Ansible log; mno only polls node status", strings.Join(watchEnvTypes, ", ")))

	rootCmd.AddCommand(watchCmd)
}
