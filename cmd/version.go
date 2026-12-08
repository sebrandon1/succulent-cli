package cmd

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/sebrandon1/succulent-cli/lib"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// serverVersionCommandTimeout bounds the informational server lookup so
// `version` still returns promptly when the server is unreachable.
const serverVersionCommandTimeout = 5 * time.Second

type versionInfo struct {
	CLI    string  `json:"cli"`
	Server *string `json:"server"`
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print the CLI and server versions",
	Long: `Print the version of succulent-cli and, when reachable, the version
reported by the succulent server. The server lookup is informational: an
unreachable server prints a warning but does not fail the command.`,
	RunE: func(cmd *cobra.Command, _ []string) error {
		serverVersion, err := fetchServerVersion(cmd.Context())
		if err != nil {
			slog.Default().Debug("server version unavailable", "err", err)
		}

		if outputFormat == outputJSON {
			info := versionInfo{CLI: rootCmd.Version}
			if err == nil {
				info.Server = &serverVersion
			}

			return printJSON(info)
		}

		fmt.Printf("cli: %s\n", rootCmd.Version)

		if err != nil {
			fmt.Fprintln(os.Stderr, "server: (unavailable)")

			return nil
		}

		fmt.Printf("server: %s\n", serverVersion)

		return nil
	},
}

// fetchServerVersion asks the configured server for its version. The client is
// built here rather than reusing sharedClient because `version` skips the
// environment validation that initializes it.
func fetchServerVersion(ctx context.Context) (string, error) {
	opts, err := resolveClientOptions()
	if err != nil {
		return "", err
	}

	opts.Timeout = serverVersionCommandTimeout

	client, err := lib.NewClientWithOptions(
		viper.GetString("url"),
		!viper.GetBool("verify_ssl"),
		viper.GetString("ca_cert"),
		opts,
	)
	if err != nil {
		return "", fmt.Errorf("creating client: %w", err)
	}

	// The client timeout set above already bounds the request.
	client.SetUserAgentVersion(cliVersion)

	server, err := client.GetServerVersion(ctx)
	if err != nil {
		return "", err
	}

	return serverVersionString(server), nil
}

func serverVersionString(server *lib.ServerVersion) string {
	if server.APIVersion != "" {
		return server.APIVersion
	}

	return server.Version
}

func init() {
	rootCmd.AddCommand(versionCmd)
}
