# Configuration

```bash
succulent-cli config init     # Create ~/.config/succulent-cli/config.yaml
succulent-cli config show     # Show resolved configuration
succulent-cli config path     # Print config file path
succulent-cli config history  # Show recent audited operations
succulent-cli config set url https://succulent.example.com
succulent-cli config edit     # Open the file in $EDITOR
succulent-cli config cache status
succulent-cli config cache show
succulent-cli config cache clear
```

`config edit` interprets `$EDITOR` with the shell, so editors that need flags work, for example `EDITOR="code -w"` or `EDITOR="subl -w"`. The config path is passed as a single argument, so paths with spaces are safe.

## Precedence

CLI flags > environment variables > config file > defaults.

Flag names use hyphens; config keys and env vars use underscores: `--verify-ssl` → `verify_ssl` → `SUCCULENT_VERIFY_SSL`.

## Environment Variables

Viper reads `SUCCULENT_` plus the uppercase config key. These are the variables the CLI actually uses:

| Variable | Config key | Flag | Default | Description |
|----------|------------|------|---------|-------------|
| `SUCCULENT_URL` | `url` | `--url` | `https://succulent.eng.redhat.com` | Succulent base URL |
| `SUCCULENT_ENV` | `env` | `--env` | — | Environment name |
| `SUCCULENT_VERIFY_SSL` | `verify_ssl` | `--verify-ssl` | `false` | Enable TLS certificate verification |
| `SUCCULENT_CA_CERT` | `ca_cert` | `--ca-cert` | — | Path to a CA certificate bundle (PEM) |
| `SUCCULENT_STRICT_SSH` | `strict_ssh` | `--strict-ssh` | `false` | Enable SSH host key checking on `kubeconfig fetch` |
| `SUCCULENT_REMOTE_USER` | `remote_user` | `--user` | `root` | SSH user for `kubeconfig fetch` |
| `SUCCULENT_REMOTE_PATH` | `remote_path` | `--path` | `/root/ocp/auth/kubeconfig` | Remote kubeconfig path |
| `SUCCULENT_REMOTE_PASSWORD` | `remote_password` | `--password` | — | SSH password for `kubeconfig fetch` (requires `sshpass`) |
| `SUCCULENT_DEFAULT_EMAIL` | `default_email` | — | — | Fallback for `--email` |
| `SUCCULENT_DEFAULT_OWNER` | `default_owner` | — | — | Fallback for `--owner` |
| `SUCCULENT_VERBOSE` | `verbose` | `--verbose`, `-v` | `false` | Debug logging to stderr |
| `SUCCULENT_QUIET` | `quiet` | `--quiet` | `false` | Log errors only |
| `SUCCULENT_SKIP_VERSION_CHECK` | `skip_version_check` | `--no-version-check` | `false` | Skip the best-effort server API version check |
| `SUCCULENT_TIMEOUT` | `timeout` | `--timeout` | `60` | Whole HTTP request timeout, in seconds |
| `SUCCULENT_DIAL_TIMEOUT` | `dial_timeout` | `--dial-timeout` | `10s` | TCP connection-establishment timeout |
| `SUCCULENT_TLS_HANDSHAKE_TIMEOUT` | `tls_handshake_timeout` | `--tls-handshake-timeout` | `10s` | TLS handshake timeout |
| `SUCCULENT_CACHE_TTL` | `cache_ttl` | `--cache-ttl` | `60s` | Environment info cache TTL; `0` disables caching |
| `SUCCULENT_SUBMIT_TIMEOUT` | `submit_timeout` | `--submit-timeout` | `10m` | How long `reprovision` waits for the server to accept the request |
| `SUCCULENT_RATE_LIMIT` | `rate_limit` | `--rate-limit` | `2` | Sustained outbound request rate in requests/second; `0` disables pacing |
| `SUCCULENT_TELEMETRY` | `telemetry` | `--telemetry` | `false` | Append one telemetry entry per command (stderr by default) |
| `SUCCULENT_TELEMETRY_FILE` | `telemetry_file` | `--telemetry-file` | — | Write telemetry entries to this file instead of stderr |
| `SUCCULENT_AUDIT_LOG` | — | — | `~/.config/succulent-cli/audit.log` | Path to the operation audit log |

`--output` is a flag only; it has no environment variable. `--verbose` and `--quiet` are flags/env only; they are not stored by `config set`. They cannot be set together.

`--timeout` is a whole number of seconds, matching its historical form. `--dial-timeout` and `--tls-handshake-timeout` take Go durations with units (`5s`, `1m`); bare numbers such as `10` are rejected. All three must be greater than zero: the transport replaces a zero value with its own default rather than disabling the limit. `get log --follow` ignores the overall timeout.

`cache_ttl` accepts a Go duration (`30s`, `2m`, `1h`); bare numbers such as `60` are rejected. A TTL of `0` disables cache reads and writes entirely, which is useful for CI; negative TTLs are rejected. `list --no-cache` and `get info --no-cache` bypass the cache for a single run regardless of the TTL. Cache entries are keyed by server URL and environment name, so switching `--url` never reuses another instance's data; `config cache show` displays the server for each entry.

`rate_limit` is a decimal number of requests per second (`2`, `0.5`). Every request the CLI makes draws from one token bucket with a burst of 3, including retries and the parallel info fetches behind `list`, which keeps the service's web worker pool from being exhausted. A value of `0` disables pacing; negative values are rejected.

`telemetry` is off by default. When `--telemetry` is set, each command appends one JSON line to stderr (or to the file named by `--telemetry-file`, opened in append mode with mode `0600` and its parent directory created) recording `timestamp`, `command`, `duration_ms`, `result`, and, on failure, `error_class` (`timeout`, `network`, or `application`). An entry never contains argument values, request bodies, or secrets. Telemetry is best effort: a file that cannot be opened falls back to stderr, and a failed write is logged at debug level, so telemetry never changes a command's result.

The version check uses the server's `/version` JSON endpoint when available. Endpoint failures are ignored so they do not prevent commands from running.

`--no-color` disables ANSI color in `list` and `status` table output. The `NO_COLOR` environment variable (any non-empty value) does the same; it is not a `SUCCULENT_*` variable.

Mutating operations and kubeconfig downloads are appended to `~/.config/succulent-cli/audit.log` as JSON Lines. The file is created with mode `0600`. Set `SUCCULENT_AUDIT_LOG` to use a different path. `succulent-cli config history --limit 25` displays the most recent entries; email addresses and SSH passwords are not recorded. If the file ends in a partially written line, `config history` skips it with a warning instead of failing.

`config set` / `config show` / `config init` cover `url`, `env`, `verify_ssl`, `strict_ssh`, `remote_user`, `remote_path`, `default_email`, `default_owner`, `timeout`, `dial_timeout`, `tls_handshake_timeout`, `cache_ttl`, `submit_timeout`, `rate_limit`, `telemetry`, and `telemetry_file`. Prefer `SUCCULENT_REMOTE_PASSWORD` or `--password` over storing a password in the config file.

## Example Config

`~/.config/succulent-cli/config.yaml`:

```yaml
url: "https://succulent.example.com"
env: "myenv"
verify_ssl: false
strict_ssh: false
remote_user: "root"
remote_path: "/root/ocp/auth/kubeconfig"
default_email: "user@example.com"
default_owner: "myuser"
timeout: 60
dial_timeout: "10s"
tls_handshake_timeout: "10s"
cache_ttl: "60s"
rate_limit: 2
```

## Environment Groups

Create `~/.config/succulent-cli/groups.yaml` to define named sets of environments:

```yaml
groups:
  staging:
    - staging-hub
    - staging-spoke-1
  production:
    - prod-east
    - prod-west
```

View groups with `succulent-cli config groups list` and
`succulent-cli config groups show staging`. Delete, reprovision, provision, or
download kubeconfigs for a group by passing group names positionally, or pass a
comma-separated environment list with `--env`:

```bash
succulent-cli delete staging --confirm
succulent-cli reprovision staging --owner user --email user@example.com --ocp-tag 4.17 --confirm
succulent-cli sno provision staging --owner user --email user@example.com --ocp-tag 4.17 --confirm
succulent-cli delete --env staging-hub,staging-spoke-1 --confirm
```

Batch commands print the expanded environment list, continue after individual
failures, and report a result for each environment. For kubeconfig downloads,
the default destination includes the environment name. A custom `--dest` used
for a batch must include `{env}`, such as `--dest ./kubeconfigs/{env}.yaml`.

## Shell Completion

```bash
succulent-cli completion install          # Auto-detect bash, zsh, or fish
succulent-cli completion install bash
succulent-cli completion install --dry-run
```

This writes a script under `~/.config/succulent-cli/completions/` and adds a source line to `~/.bashrc`, `~/.zshrc`, or `~/.config/fish/config.fish`.

`--env` and environment/group positional arguments complete dynamically: the CLI
asks the configured server for environment names with a short timeout, falls
back to cached names when the server is unreachable, and reads group names from
`groups.yaml`. Comma-separated `--env` values complete one segment at a time.
