package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var (
	upDest             string
	upNoWait           bool
	upPrintExport      bool
	upKubeconfigChoice string
	upSubmitTimeout    time.Duration
)

type upJSONOutput struct {
	Status       string          `json:"status"`
	Environments []string        `json:"environments"`
	Provision    json.RawMessage `json:"provision,omitempty"`
	Kubeconfig   json.RawMessage `json:"kubeconfig,omitempty"`
	Exports      []string        `json:"exports,omitempty"`
}

var upCmd = &cobra.Command{
	Use:   "up",
	Short: "Provision an environment, wait for it, and fetch its kubeconfig",
	Long: `Provision an environment, wait for it to become ready, and download its
kubeconfig in one command. Choose the provisioning type with a subcommand:

  succulent-cli up sno ...
  succulent-cli up ztp ...
  succulent-cli up hypershift ...
  succulent-cli up mno ...

The command reuses the same flags, validation, audit log, and cache handling
as the individual provision and kubeconfig commands.`,
}

func addUpCommonFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&upDest, "dest", "", "Local kubeconfig destination (use {env} for multiple environments)")
	cmd.Flags().BoolVar(&upNoWait, "no-wait", false, "Submit the request without waiting or fetching a kubeconfig")
	cmd.Flags().BoolVar(&upPrintExport, "print-export", false, "Print export KUBECONFIG=... after fetching")
	cmd.Flags().IntVar(&provisionWaitMinutes, "max-wait", defaultMaxWaitMinutes, "Maximum minutes to wait for readiness")
	cmd.Flags().IntVar(&provisionPollIntervalSecs, "poll-interval", defaultPollIntervalSecs, "Seconds between checks (0 uses adaptive polling; minimum override is 5)")
	cmd.Flags().BoolVar(&provisionControlPlaneOnly, "control-plane-only", false, "Consider ready when installer and masters are up")
}

func upKubeconfigChoiceFlag(cmd *cobra.Command, defaultValue string) {
	cmd.Flags().StringVar(&upKubeconfigChoice, "kubeconfig-choice", defaultValue, "Which kubeconfig to download")
}

var upSnoCmd = &cobra.Command{
	Use:   "sno",
	Short: "Provision an SNO cluster and fetch its kubeconfig",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		return runUp(cmd, "sno")
	},
}

var upZtpCmd = &cobra.Command{
	Use:   "ztp",
	Short: "Provision a ZTP hub and spoke and fetch a kubeconfig",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		return runUp(cmd, "ztp")
	},
}

var upHypershiftCmd = &cobra.Command{
	Use:   "hypershift",
	Short: "Provision a Hypershift hosted cluster and fetch a kubeconfig",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		return runUp(cmd, "hypershift")
	},
}

var upMnoCmd = &cobra.Command{
	Use:   "mno",
	Short: "Reprovision an MNO cluster and fetch its kubeconfig",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		return runUp(cmd, "mno")
	},
}

func runUp(cmd *cobra.Command, kind string) error {
	targets := currentEnvironmentTargets()
	if len(targets) == 0 {
		return fmt.Errorf("no environments selected")
	}

	if err := validateUpKind(kind); err != nil {
		return err
	}

	dryRun := upDryRun(kind)
	watchAfterProvision = !upNoWait && !dryRun

	if dryRun {
		// The existing provision commands print the request they would send.
		return callUpProvision(cmd, kind)
	}

	if outputFormat == outputJSON {
		return runUpJSON(cmd, kind, targets)
	}

	return runUpText(cmd, kind, targets)
}

func validateUpKind(kind string) error {
	if kind == "ztp" && upKubeconfigChoice != "management" && upKubeconfigChoice != "spoke" {
		return fmt.Errorf("--kubeconfig-choice must be management or spoke, got %q", upKubeconfigChoice)
	}
	if kind == "hypershift" && upKubeconfigChoice != "management" && upKubeconfigChoice != "hosted" {
		return fmt.Errorf("--kubeconfig-choice must be management or hosted, got %q", upKubeconfigChoice)
	}

	return nil
}

func runUpText(cmd *cobra.Command, kind string, targets []string) error {
	if err := callUpProvision(cmd, kind); err != nil {
		return err
	}
	if upNoWait {
		return nil
	}
	if err := callUpKubeconfig(cmd, kind); err != nil {
		return err
	}
	if upPrintExport {
		for _, path := range upExportPaths(kind, targets) {
			fmt.Fprintf(outputWriter(), "export KUBECONFIG=%s\n", path)
		}
	}

	return nil
}

func runUpJSON(cmd *cobra.Command, kind string, targets []string) error {
	provision, err := captureUpOutput(func() error { return callUpProvision(cmd, kind) })
	if err != nil {
		return err
	}

	var kubeconfig []byte
	if !upNoWait {
		kubeconfig, err = captureUpOutput(func() error { return callUpKubeconfig(cmd, kind) })
		if err != nil {
			return err
		}
	}

	status := "ready"
	if upNoWait {
		status = "submitted"
	}

	return printUpJSON(status, targets, provision, kubeconfig, upExportPaths(kind, targets))
}

func upDryRun(kind string) bool {
	switch kind {
	case "sno":
		return dryRunSNO
	case "ztp":
		return dryRunZTP
	case "hypershift":
		return dryRunHS
	default:
		return dryRunReprovision
	}
}

func captureUpOutput(action func() error) ([]byte, error) {
	var buf bytes.Buffer
	commandOutput = &buf
	defer func() { commandOutput = nil }()

	err := action()

	return buf.Bytes(), err
}

func callUpProvision(cmd *cobra.Command, kind string) error {
	switch kind {
	case "sno":
		return snoProvisionCmd.RunE(cmd, nil)
	case "ztp":
		return ztpProvisionCmd.RunE(cmd, nil)
	case "hypershift":
		return hsProvisionCmd.RunE(cmd, nil)
	default:
		if cmd.Flags().Changed("submit-timeout") {
			viper.Set("submit_timeout", upSubmitTimeout.String())
		}

		return reprovisionCmd.RunE(cmd, nil)
	}
}

func callUpKubeconfig(cmd *cobra.Command, kind string) error {
	switch kind {
	case "sno":
		snoKCDest = upDest
		return snoKubeconfigCmd.RunE(cmd, nil)
	case "ztp":
		ztpKCDest = upDest
		ztpKCChoice = upKubeconfigChoice
		return ztpKubeconfigCmd.RunE(cmd, nil)
	case "hypershift":
		hsKCDest = upDest
		hsKCChoice = upKubeconfigChoice
		return hsKubeconfigCmd.RunE(cmd, nil)
	default:
		destPath = upDest
		waitForReady = false

		return fetchKubeconfigCmd.RunE(cmd, nil)
	}
}

func upExportPaths(kind string, targets []string) []string {
	paths := make([]string, 0, len(targets))
	for _, target := range targets {
		if upDest != "" {
			paths = append(paths, strings.ReplaceAll(upDest, "{env}", target))
			continue
		}

		var suffix string
		switch kind {
		case "sno":
			suffix = "sno-kubeconfig"
		case "ztp":
			suffix = "ztp-" + upKubeconfigChoice + "-kubeconfig"
		case "hypershift":
			suffix = "hypershift-" + upKubeconfigChoice + "-kubeconfig"
		default:
			path, err := defaultDestPath(target, cmdNameKubeconfig)
			if err == nil {
				paths = append(paths, path)
			}
			continue
		}

		path, err := defaultDestPath(target, suffix)
		if err == nil {
			paths = append(paths, path)
		}
	}

	return paths
}

func printUpJSON(status string, targets []string, provision, kubeconfig []byte, exports []string) error {
	result := upJSONOutput{
		Status:       status,
		Environments: targets,
	}
	if len(bytes.TrimSpace(provision)) > 0 {
		result.Provision = json.RawMessage(provision)
	}
	if len(bytes.TrimSpace(kubeconfig)) > 0 {
		result.Kubeconfig = json.RawMessage(kubeconfig)
	}
	if upPrintExport {
		result.Exports = make([]string, 0, len(exports))
		for _, path := range exports {
			result.Exports = append(result.Exports, "export KUBECONFIG="+path)
		}
	}

	return printJSON(result)
}

func init() {
	addUpCommonFlags(upSnoCmd)
	upSnoCmd.Flags().StringVar(&snoOwner, "owner", "", "Username (owner)")
	upSnoCmd.Flags().StringVar(&snoEmail, "email", "", "Email address for notifications")
	upSnoCmd.Flags().StringVar(&snoOCPTag, "ocp-tag", "", "OCP version tag (e.g., 4.17); used with --release-type")
	upSnoCmd.Flags().StringVar(&snoRelease, "release-type", "nightly", "Release type: nightly (default) or ci")
	upSnoCmd.Flags().StringVar(&snoFullTag, "full-ocp-tag", "", "Full OCP tag; overrides --ocp-tag and --release-type")
	upSnoCmd.Flags().StringVar(&snoFullImage, "full-image", "", "Full container image reference; overrides all other tag flags")
	upSnoCmd.Flags().BoolVar(&confirmSNO, "confirm", false, "Confirm provisioning (required)")
	upSnoCmd.Flags().BoolVar(&dryRunSNO, "dry-run", false, "Show what would be sent without executing")

	addUpCommonFlags(upZtpCmd)
	upKubeconfigChoiceFlag(upZtpCmd, "management")
	upZtpCmd.Flags().StringVar(&ztpOwner, "owner", "", "Username (owner)")
	upZtpCmd.Flags().StringVar(&ztpEmail, "email", "", "Email address for notifications")
	upZtpCmd.Flags().StringVar(&ztpSNOTag, "sno-tag", "", "Hub cluster OCP tag")
	upZtpCmd.Flags().StringVar(&ztpSNORelease, "sno-release", "nightly", "Hub release type")
	upZtpCmd.Flags().StringVar(&ztpSNOFullTag, "sno-full-tag", "", "Hub full OCP tag")
	upZtpCmd.Flags().StringVar(&ztpSpokeTag, "spoke-tag", "", "Spoke OCP tag")
	upZtpCmd.Flags().StringVar(&ztpSpokeRelease, "spoke-release", "nightly", "Spoke release type")
	upZtpCmd.Flags().StringVar(&ztpSpokeFullTag, "spoke-full-tag", "", "Spoke full OCP tag")
	upZtpCmd.Flags().StringVar(&ztpType, "type", "sno", "ZTP type: sno or mno")
	upZtpCmd.Flags().BoolVar(&ztpStopBefore, "stop-before-deployment", false, "Stop before spoke deployment")
	upZtpCmd.Flags().StringVar(&ztpVMMasters, "vm-masters", "3", "Number of VM masters (MNO only)")
	upZtpCmd.Flags().StringVar(&ztpBMMasters, "bm-masters", "", "Comma-separated baremetal masters")
	upZtpCmd.Flags().StringVar(&ztpBMWorkers, "bm-workers", "", "Comma-separated baremetal workers")
	upZtpCmd.Flags().StringVar(&ztpVMWorkers, "vm-workers", "1", "Number of VM workers")
	upZtpCmd.Flags().BoolVar(&ztpIPv6, "ipv6", false, "Enable IPv6 networking")
	upZtpCmd.Flags().StringVar(&ztpHubIPv, "hub-ipv", ipVersionDual, "Hub IP version with --ipv6")
	upZtpCmd.Flags().StringVar(&ztpSpokeIPv, "spoke-ipv", ipVersionIPv6, "Spoke IP version with --ipv6")
	upZtpCmd.Flags().BoolVar(&confirmZTP, "confirm", false, "Confirm provisioning (required)")
	upZtpCmd.Flags().BoolVar(&dryRunZTP, "dry-run", false, "Show what would be sent without executing")

	addUpCommonFlags(upHypershiftCmd)
	upKubeconfigChoiceFlag(upHypershiftCmd, "management")
	upHypershiftCmd.Flags().StringVar(&hsOwner, "owner", "", "Username (owner)")
	upHypershiftCmd.Flags().StringVar(&hsEmail, "email", "", "Email address for notifications")
	upHypershiftCmd.Flags().StringVar(&hsSNOTag, "sno-tag", "", "Management cluster OCP tag")
	upHypershiftCmd.Flags().StringVar(&hsSNORelease, "sno-release", "nightly", "Management release type")
	upHypershiftCmd.Flags().StringVar(&hsSNOFullTag, "sno-full-tag", "", "Management full OCP tag")
	upHypershiftCmd.Flags().StringVar(&hsHCPTag, "hcp-tag", "", "Hosted cluster OCP tag")
	upHypershiftCmd.Flags().StringVar(&hsHCPRelease, "hcp-release", "nightly", "Hosted release type")
	upHypershiftCmd.Flags().StringVar(&hsHCPFullTag, "hcp-full-tag", "", "Hosted full OCP tag")
	upHypershiftCmd.Flags().StringVar(&hsVMWorkers, "vm-workers", "0", "VM workers for the hosted cluster")
	upHypershiftCmd.Flags().StringVar(&hsImageOverride, "image-override", "", "Hypershift operator image override")
	upHypershiftCmd.Flags().BoolVar(&confirmHS, "confirm", false, "Confirm provisioning (required)")
	upHypershiftCmd.Flags().BoolVar(&dryRunHS, "dry-run", false, "Show what would be sent without executing")

	addUpCommonFlags(upMnoCmd)
	upMnoCmd.Flags().StringVar(&reprovOwner, "owner", "", "Username (owner)")
	upMnoCmd.Flags().StringVar(&reprovEmail, "email", "", "Email address for notifications")
	upMnoCmd.Flags().StringVar(&reprovTag, "ocp-tag", "", "OCP version tag (e.g., 4.17)")
	upMnoCmd.Flags().StringVar(&reprovVersion, "release-type", "nightly", "Release type: nightly (default) or ci")
	upMnoCmd.Flags().StringVar(&reprovOpenshiftImage, "openshift-image", "", "Full OpenShift image URL")
	upMnoCmd.Flags().StringVar(&reprovDiskSize, "disk-size", "50", "Disk size in GB")
	upMnoCmd.Flags().StringVar(&reprovVirtualWorkers, "virtual-workers", "true", "Enable virtual workers")
	upMnoCmd.Flags().StringVar(&reprovAddlWorkers, "additional-workers", "false", "Additional baremetal workers")
	upMnoCmd.Flags().StringVar(&reprovEndDate, "end-date", "", "End date for the environment")
	upMnoCmd.Flags().StringVar(&reprovKcliParams, "kcli-params", "", "Additional kcli parameters")
	upMnoCmd.Flags().DurationVar(&upSubmitTimeout, "submit-timeout", defaultSubmitTimeout, "How long to wait for the server to accept the request")
	upMnoCmd.Flags().BoolVar(&confirmReprovision, "confirm", false, "Confirm reprovisioning (required)")
	upMnoCmd.Flags().BoolVar(&dryRunReprovision, "dry-run", false, "Show what would be sent without executing")

	upCmd.AddCommand(upSnoCmd, upZtpCmd, upHypershiftCmd, upMnoCmd)
	rootCmd.AddCommand(upCmd)
}
