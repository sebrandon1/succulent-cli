package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/sebrandon1/succulent-cli/lib"
	"github.com/spf13/cobra"
)

// Exit codes returned by the CLI. They are part of the scripting contract.
const (
	ExitSuccess        = 0
	ExitFailure        = 1
	ExitUsage          = 2
	ExitNotFound       = 3
	ExitTimeout        = 4
	ExitRateLimited    = 5
	ExitPartialFailure = 6
)

// CLIError carries a stable error code and process exit code. It wraps the
// underlying error so errors.Is/errors.As keep working.
type CLIError struct {
	Code     string
	ExitCode int
	Err      error
}

func (e *CLIError) Error() string { return e.Err.Error() }
func (e *CLIError) Unwrap() error { return e.Err }

func usageErrorf(format string, args ...any) error {
	return &CLIError{Code: "usage_error", ExitCode: ExitUsage, Err: fmt.Errorf(format, args...)}
}

func usageError(err error) error {
	if err == nil {
		return nil
	}

	return &CLIError{Code: "usage_error", ExitCode: ExitUsage, Err: err}
}

// jsonErrorMode is set while a command runs with --output json so Execute can
// emit a machine-readable error after Cobra returns.
var jsonErrorMode bool

func applyJSONErrorMode(cmd *cobra.Command) {
	// Reset both flags on every run so a previous JSON invocation in the same
	// process (tests, embedded use) does not silence text errors.
	cmd.SilenceErrors = jsonErrorMode
	cmd.SilenceUsage = jsonErrorMode

	if jsonErrorMode {
		// Keep stderr parseable: request warnings would otherwise precede the
		// JSON error object.
		logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
		slog.SetDefault(logger)
		if sharedClient != nil {
			sharedClient.Logger = logger
		}
	}
}

type jsonErrorPayload struct {
	Error       string `json:"error"`
	Code        string `json:"code"`
	ExitCode    int    `json:"exit_code"`
	Environment string `json:"environment,omitempty"`
}

func printJSONError(err error) {
	payload := jsonErrorPayload{
		Error:    err.Error(),
		Code:     errorCode(err),
		ExitCode: ExitCode(err),
	}
	if envName != "" {
		payload.Environment = envName
	}

	data, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}

	fmt.Fprintln(os.Stderr, string(data))
}

// errorCode returns the stable string identifier for an error.
func errorCode(err error) string {
	var cliErr *CLIError
	if errors.As(err, &cliErr) {
		if cliErr.Code != "" {
			return cliErr.Code
		}

		return "error"
	}

	var rateErr *lib.RateLimitError
	if errors.As(err, &rateErr) {
		return "rate_limited"
	}

	if lib.IsTimeoutError(err) {
		return "timeout"
	}

	var statusErr *lib.HTTPStatusError
	if errors.As(err, &statusErr) && statusErr.StatusCode == 404 {
		return "not_found"
	}

	return "error"
}

// ExitCode maps an error to the documented process exit code.
func ExitCode(err error) int {
	if err == nil {
		return ExitSuccess
	}

	var cliErr *CLIError
	if errors.As(err, &cliErr) {
		return cliErr.ExitCode
	}

	var rateErr *lib.RateLimitError
	if errors.As(err, &rateErr) {
		return ExitRateLimited
	}

	if lib.IsTimeoutError(err) {
		return ExitTimeout
	}

	var statusErr *lib.HTTPStatusError
	if errors.As(err, &statusErr) && statusErr.StatusCode == 404 {
		return ExitNotFound
	}

	if isUsageMessage(err) {
		return ExitUsage
	}

	return ExitFailure
}

// isUsageMessage catches Cobra's own usage errors, which do not pass through
// our flag error hook (required flags, unknown commands).
func isUsageMessage(err error) bool {
	message := err.Error()
	for _, prefix := range []string{
		"required flag(s)",
		"unknown command",
		"unknown flag",
		"flag needs an argument",
		"invalid argument",
	} {
		if strings.HasPrefix(message, prefix) {
			return true
		}
	}

	return false
}
