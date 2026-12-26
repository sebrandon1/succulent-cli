package cmd

import (
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/sebrandon1/go-toolbox/cliout"
	"github.com/sebrandon1/succulent-cli/lib"
	"github.com/spf13/viper"
)

func invalidateCachedInfo(env string) {
	if sharedCache == nil {
		return
	}
	if err := sharedCache.InvalidateInfo(env); err != nil {
		slog.Default().Warn("cache invalidation failed", "environment", env, "err", err)
	}
}

func runAndInvalidateInfoCache(env string, mutation func() error) error {
	if err := mutation(); err != nil {
		return err
	}
	invalidateCachedInfo(env)
	return nil
}

var validOCPTag = regexp.MustCompile(`^\d+\.\d+(\.\d+(-[\w.-]+)?)?$`)

type CommandResult struct {
	Status      string `json:"status"`
	Environment string `json:"environment"`
	Message     string `json:"message"`
}

// commandOutput overrides where command results are written. Nil means
// os.Stdout; the up command swaps in a buffer while composing output.
var commandOutput io.Writer

func outputWriter() io.Writer {
	if commandOutput != nil {
		return commandOutput
	}

	return os.Stdout
}

func printJSON(data interface{}) error {
	return cliout.PrintJSON(outputWriter(), data)
}

func printResult(result CommandResult, format string) error {
	if format == outputJSON {
		return printJSON(result)
	}

	fmt.Fprintln(outputWriter(), result.Message)

	return nil
}

// printKubeconfigResult is the single-environment result callback shared by
// the kubeconfig commands.
func printKubeconfigResult(environment, message string) error {
	return printResult(CommandResult{Status: "success", Environment: environment, Message: message}, outputFormat)
}

const (
	errOwnerRequired  = "--owner is required (or set default_owner in config); try: succulent-cli config init"
	errEmailRequired  = "--email is required (or set default_email in config); try: succulent-cli config init"
	errOCPTagRequired = "%s is required (e.g., 4.17)"
	promptOwner       = "Owner: "
	promptEmail       = "Email: "
	promptOCPTag      = "OCP tag (e.g. 4.17): "
)

func resolveOwnerEmail(owner, email string) (string, string, error) {
	if owner == "" {
		owner = viper.GetString("default_owner")
	}

	if email == "" {
		email = viper.GetString("default_email")
	}

	var err error

	owner, err = promptIfEmpty(owner, errOwnerRequired, promptOwner)
	if err != nil {
		return "", "", usageError(err)
	}

	email, err = promptIfEmpty(email, errEmailRequired, promptEmail)
	if err != nil {
		return "", "", usageError(err)
	}

	if !strings.Contains(email, "@") {
		return "", "", usageErrorf("invalid email %q: must contain @ (e.g., user@example.com)", email)
	}

	return owner, email, nil
}

func resolveOCPTag(tag string) (string, error) {
	var err error

	tag, err = promptIfEmpty(tag, fmt.Sprintf(errOCPTagRequired, "--ocp-tag"), promptOCPTag)
	if err != nil {
		return "", usageError(err)
	}

	if err := validateOCPTag(tag, "--ocp-tag"); err != nil {
		return "", err
	}

	return tag, nil
}

func validateNumericFlag(value, flagName string) error {
	if _, err := strconv.Atoi(value); err != nil {
		return usageErrorf("--%s must be a number, got %q", flagName, value)
	}

	return nil
}

func saveKubeconfig(data []byte, dest, env, suffix string) (string, error) {
	if dest == "" {
		d, err := defaultDestPath(env, suffix)
		if err != nil {
			return "", err
		}

		dest = d
	}

	if err := lib.ValidateKubeconfig(data); err != nil {
		return "", fmt.Errorf("invalid kubeconfig data: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return "", fmt.Errorf("creating destination directory: %w", err)
	}

	if err := lib.WriteFileAtomic(dest, data, 0o600); err != nil {
		return "", fmt.Errorf("writing kubeconfig: %w", err)
	}

	return dest, nil
}

func defaultDestPath(env, suffix string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("failed to determine home directory: %w", err)
	}

	return filepath.Join(home, defaultDestDir, "succulent", env, suffix), nil
}

func printDryRun(action, env string, data url.Values) {
	fmt.Fprintf(outputWriter(), "[dry-run] Would %s environment: %s\n", action, env)

	if len(data) == 0 {
		return
	}

	fmt.Fprintln(outputWriter(), "[dry-run] Form data:")

	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	for _, k := range keys {
		fmt.Fprintf(outputWriter(), "  %s = %s\n", k, data.Get(k))
	}
}

func validateOCPTag(tag, flagName string) error {
	if tag == "" {
		return nil
	}

	if !validOCPTag.MatchString(tag) {
		return usageErrorf("invalid %s %q: expected format like 4.17, 5.0, or 4.17.0-0.nightly-2026-05-20-123456", flagName, tag)
	}

	return nil
}
