package cmd

import (
	"fmt"
	"time"

	"github.com/sebrandon1/succulent-cli/lib"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var (
	confirmReprovision   bool
	reprovEmail          string
	reprovOwner          string
	reprovTag            string
	reprovVersion        string
	reprovOpenshiftImage string
	reprovDiskSize       string
	reprovVirtualWorkers string
	reprovAddlWorkers    string
	reprovEndDate        string
	reprovKcliParams     string

	dryRunReprovision bool

	// Deprecated flag variables
	reprovTagDeprecated     string
	reprovVersionDeprecated string
)

// defaultSubmitTimeout is how long the CLI waits for /exposecreate to answer.
// The server blocks until it has started the reprovision, which takes minutes.
const defaultSubmitTimeout = 10 * time.Minute

var reprovisionCmd = &cobra.Command{
	Use:   "reprovision",
	Short: "Reprovision an MNO cluster",
	Long: `Submit a reprovisioning request to the succulent service for the specified environment.

Use --ocp-tag with --release-type (default: nightly) to specify the OCP version.

When stdin is a TTY, missing --owner, --email, and --ocp-tag are prompted instead of failing immediately.`,
	Example: `  succulent-cli reprovision --env myenv --email user@example.com --owner myuser --ocp-tag 4.17 --confirm
  succulent-cli reprovision --env myenv --email user@example.com --owner myuser --ocp-tag 4.18 --release-type ci --confirm`,
	RunE: func(cmd *cobra.Command, _ []string) error {
		if !dryRunReprovision && !confirmReprovision {
			return usageErrorf("--confirm is required to reprovision an environment (use --dry-run to preview)")
		}
		if err := validateProvisionWatchFlags(dryRunReprovision); err != nil {
			return err
		}

		// Prefer new flags, fall back to deprecated if new flags not set
		tag := reprovTag
		if tag == "" && reprovTagDeprecated != "" {
			tag = reprovTagDeprecated
		}
		if reprovVersion == "nightly" && reprovVersionDeprecated != "nightly" {
			reprovVersion = reprovVersionDeprecated
		}

		tag, err := resolveOCPTag(tag)
		if err != nil {
			return err
		}

		if err := validateNumericFlag(reprovDiskSize, "disk-size"); err != nil {
			return err
		}

		owner, email, err := resolveOwnerEmail(reprovOwner, reprovEmail)
		if err != nil {
			return err
		}

		submitTimeout, err := durationSetting("submit_timeout", defaultSubmitTimeout)
		if err != nil {
			return err
		}

		if submitTimeout <= 0 {
			return usageErrorf("submit_timeout must be greater than 0 (got %s)", submitTimeout)
		}

		req := lib.ReprovisionRequest{
			Email:             email,
			Owner:             owner,
			Tag:               tag,
			Version:           reprovVersion,
			OpenshiftImage:    reprovOpenshiftImage,
			DiskSize:          reprovDiskSize,
			VirtualWorkers:    reprovVirtualWorkers,
			AdditionalWorkers: reprovAddlWorkers,
			EndDate:           reprovEndDate,
			KcliParams:        reprovKcliParams,
		}

		return runForEnvironmentTargets(func(target string) (string, error) {
			if dryRunReprovision {
				printDryRun("reprovision", target, req.FormValues())
				return fmt.Sprintf("[dry-run] Would reprovision %s", target), nil
			}

			// The server blocks until it has started the reprovision. A client
			// timeout does not mean the request was rejected: the server may
			// still be working on it.
			client := sharedClient.WithTimeout(submitTimeout)
			if err := runAuditedOperationForEnvironment(target, "reprovision", auditParameters(
				"owner", owner, "ocp_tag", tag, "release_type", reprovVersion,
			), func() error {
				return runAndInvalidateInfoCache(target, func() error {
					return client.Reprovision(cmd.Context(), target, &req)
				})
			}); err != nil {
				if lib.IsTimeoutError(err) {
					return "", fmt.Errorf("no response from the reprovision request for %s within %s: the server may still be working on it; check with: succulent-cli watch --env %s (or raise --submit-timeout)", target, submitTimeout, target)
				}

				return "", fmt.Errorf("submitting reprovision request: %w; verify env exists with: succulent-cli list", err)
			}
			message := fmt.Sprintf("Reprovision request submitted for %s (OCP %s %s)", target, tag, reprovVersion)
			return waitForProvisioning(cmd, target, "reprovision", message)
		}, func(target, message string) error {
			return printResult(CommandResult{Status: provisionResultStatus(), Environment: target, Message: message}, outputFormat)
		}, dryRunReprovision)
	},
}

func init() {
	reprovisionCmd.Flags().StringVar(&reprovEmail, "email", "", "Email address for notifications")
	reprovisionCmd.Flags().StringVar(&reprovOwner, "owner", "", "Username (owner)")
	reprovisionCmd.Flags().StringVar(&reprovTag, "ocp-tag", "", "OCP version tag (e.g., 4.17, 5.0); required unless prompted")
	reprovisionCmd.Flags().StringVar(&reprovTagDeprecated, "tag", "", "OCP version tag (deprecated: use --ocp-tag)")
	reprovisionCmd.Flags().StringVar(&reprovVersion, "release-type", "nightly", "Release type: nightly (default) or ci; used with --ocp-tag")
	reprovisionCmd.Flags().StringVar(&reprovVersionDeprecated, "version", "nightly", "Release type (deprecated: use --release-type)")

	_ = reprovisionCmd.Flags().MarkDeprecated("tag", "use --ocp-tag instead")
	_ = reprovisionCmd.Flags().MarkDeprecated("version", "use --release-type instead")
	reprovisionCmd.Flags().StringVar(&reprovOpenshiftImage, "openshift-image", "", "Full OpenShift image URL")
	reprovisionCmd.Flags().StringVar(&reprovDiskSize, "disk-size", "50", "Disk size in GB")
	reprovisionCmd.Flags().StringVar(&reprovVirtualWorkers, "virtual-workers", "true", "Enable virtual workers")
	reprovisionCmd.Flags().StringVar(&reprovAddlWorkers, "additional-workers", "false", "Additional baremetal workers (false to disable, or comma-separated hostnames)")
	reprovisionCmd.Flags().StringVar(&reprovEndDate, "end-date", "", "End date for the environment")
	reprovisionCmd.Flags().StringVar(&reprovKcliParams, "kcli-params", "", "Additional kcli parameters (key:value format)")

	reprovisionCmd.Flags().BoolVar(&confirmReprovision, "confirm", false, "Confirm reprovisioning (required)")
	reprovisionCmd.Flags().BoolVar(&dryRunReprovision, "dry-run", false, "Show what would be sent without executing")
	reprovisionCmd.Flags().Duration("submit-timeout", defaultSubmitTimeout,
		"How long to wait for the server to accept the request (env: SUCCULENT_SUBMIT_TIMEOUT)")
	_ = viper.BindPFlag("submit_timeout", reprovisionCmd.Flags().Lookup("submit-timeout"))
	addProvisionWatchFlags(reprovisionCmd)

	rootCmd.AddCommand(reprovisionCmd)
}
