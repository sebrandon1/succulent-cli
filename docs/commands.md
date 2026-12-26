# Command Reference

`--env` is required except on `list`, `health`, `version`, `config`, and `completion`. `--owner` and `--email` fall back to `default_owner` / `default_email` in config. On an interactive TTY, missing `--owner`, `--email`, and `--ocp-tag` (where that flag applies) are prompted instead of a hard error. All `SUCCULENT_*` environment variables are listed in [Configuration](configuration.md).

## Exit Codes and JSON Errors

The CLI uses a small set of documented exit codes so scripts can branch on the
failure type:

| Code | Meaning |
|------|---------|
| 0 | Success |
| 1 | Generic/runtime failure |
| 2 | Usage or validation error |
| 3 | Environment or group not found |
| 4 | Timeout / deadline exceeded |
| 5 | Server rate limited |
| 6 | Partial batch failure (some environments succeeded) |

With `--output json`, an error is written to stderr as one JSON object and
stdout stays clean:

```json
{"error":"not found: verify --env name exists (try: succulent-cli list)","code":"not_found","exit_code":3,"environment":"myenv"}
```

`code` is one of `usage_error`, `not_found`, `timeout`, `rate_limited`,
`partial_failure`, or `error`. Batch commands still print their per-environment
JSON array to stdout and exit 6 when only some targets fail.

## Environment Groups

Define groups in `~/.config/succulent-cli/groups.yaml`, then inspect them with
`succulent-cli config groups list` or `succulent-cli config groups show <name>`.
Supported commands accept group names as positional arguments or a comma-separated
list in `--env`:

```bash
succulent-cli delete staging production --confirm
succulent-cli reprovision staging --owner user --email user@example.com --ocp-tag 4.17 --confirm
succulent-cli ztp provision staging --owner user --email user@example.com --sno-tag 4.17 --spoke-tag 4.17 --confirm
succulent-cli sno kubeconfig --env staging --dest './kubeconfigs/{env}.yaml'
```

Batch commands show the expanded targets, continue after individual failures,
and print one result per environment. For a custom kubeconfig destination in a
batch, include `{env}` in `--dest` so each environment writes to a separate file.

## Global Flags

| Flag | Env Var | Default | Description |
|------|---------|---------|-------------|
| `--url` | `SUCCULENT_URL` | `https://succulent.eng.redhat.com` | Succulent base URL |
| `--env` | `SUCCULENT_ENV` | — | Environment name |
| `--verify-ssl` | `SUCCULENT_VERIFY_SSL` | `false` | Enable TLS certificate verification |
| `--ca-cert` | `SUCCULENT_CA_CERT` | — | Path to a CA certificate bundle (PEM) |
| `--output`, `-o` | — | `table` | `json` or `table`; any other value is rejected |
| `--timeout` | `SUCCULENT_TIMEOUT` | `60` | Whole HTTP request timeout in seconds |
| `--dial-timeout` | `SUCCULENT_DIAL_TIMEOUT` | `10s` | TCP connection-establishment timeout |
| `--tls-handshake-timeout` | `SUCCULENT_TLS_HANDSHAKE_TIMEOUT` | `10s` | TLS handshake timeout |
| `--cache-ttl` | `SUCCULENT_CACHE_TTL` | `60s` | Environment info cache TTL (duration, e.g. `90s`); `0` disables caching |
| `--rate-limit` | `SUCCULENT_RATE_LIMIT` | `2` | Sustained outbound request rate in requests/second; `0` disables pacing |
| `--telemetry` | `SUCCULENT_TELEMETRY` | `false` | Append one telemetry entry per command (stderr by default) |
| `--telemetry-file` | `SUCCULENT_TELEMETRY_FILE` | — | Write telemetry entries to this file instead of stderr |
| `--verbose`, `-v` | `SUCCULENT_VERBOSE` | `false` | Debug logging to stderr (method, URL, status, duration) |
| `--quiet` | `SUCCULENT_QUIET` | `false` | Log errors only. Cannot be combined with `--verbose` |
| `--no-version-check` | `SUCCULENT_SKIP_VERSION_CHECK` | `false` | Skip the best-effort server API version check |
| `--no-color` | `NO_COLOR` | `false` | Disable ANSI color in table output. Color is also off when stdout is not a TTY. |

`--dial-timeout`, `--tls-handshake-timeout`, and `--cache-ttl` take Go durations with units (`5s`, `2m`); bare numbers such as `10` are rejected. The three timeouts must be greater than zero; `--cache-ttl 0` disables caching.

With `--output json`, the kubeconfig commands (`sno kubeconfig`, `ztp kubeconfig`,
`hypershift kubeconfig`, and `kubeconfig fetch`) print a `CommandResult` object
for a single environment and an array of per-environment results for batch
targets. Output from `ssh-keygen` and `scp` goes to stderr so stdout stays
parseable.

`--rate-limit` applies to every request the CLI makes, including retries and parallel `list` fetches. It is a token bucket that allows a burst of 3 requests and then paces at the configured rate, so a `list` over many environments no longer floods the service. Values above zero may be fractional (`0.5`); `0` turns pacing off.

## list

```bash
succulent-cli list
succulent-cli list --filter status=active
succulent-cli list --no-detail
```

| Flag | Default | Description |
|------|---------|-------------|
| `--no-detail` | `false` | Skip per-environment info fetches |
| `--no-cache` | `false` | Bypass the info cache (TTL: `--cache-ttl`, default `60s`) |
| `--concurrency` | `3` | Parallel info fetches; must be between 1 and 10 |
| `--sort` | `name` | `name`, `status`, `group`, or `nodes-up` |
| `--filter` | — | `key=value` (`name`, `status`, `group`, `owner`). Status is `active`, `partial`, or `empty`. |

`--filter` and `--sort` are validated before any request. `--no-detail` supports
`name` and `group` filters and `name`/`group` sorts; `status`, `owner`, and
`nodes-up` require the per-environment info fetch, so combining them with
`--no-detail` is an error.

`name` and `group` filters are applied to the main-page environment list before
any `/infoplan` requests, so they only fetch matching environments. `status`
and `owner` filters need infoplan data and therefore fetch every environment.

On a TTY, `list` colors status `active` (green), `partial` (yellow), and `empty` (gray). JSON output is never colored.

### Live dashboard

```bash
succulent-cli list --watch
succulent-cli list --watch --interval 5s --filter group=Lab1
succulent-cli list --watch --output json
```

`--watch` refreshes the table until Ctrl-C. On a terminal it redraws in place
and marks environments that changed since the previous refresh with `*`. When
stdout is not a terminal, it prints the initial table and then only changed
rows. `--output json` emits JSON Lines: one `snapshot` event per environment
first, then `updated` events for changes. `--interval` sets the refresh period
(default `10s`) and must be greater than zero. `--watch` requires the
per-environment info fetch, so it cannot be combined with `--no-detail`.

## status

```bash
succulent-cli status --env myenv
```

No command-specific flags. Uses `--output json` for JSON.

On a TTY, overall status and node status values are colored (Ready/up green, Partial yellow, Down/down red).

## get info

```bash
succulent-cli get info --env myenv
succulent-cli get info --env myenv --no-cache
```

| Flag | Default | Description |
|------|---------|-------------|
| `--no-cache` | `false` | Bypass the info cache |

## get log

```bash
succulent-cli get log --env myenv
succulent-cli get log --env myenv --follow
succulent-cli get log --env myenv | tail -50
```

| Flag | Default | Description |
|------|---------|-------------|
| `--follow` | `false` | Stream new output until the playbook prints `PLAY RECAP`, or until you cancel |
| `--tail` | all | Show only the last N lines; `0` shows no existing output. With `--follow`, prints the tail and then streams new output |

Prints the environment's Ansible playbook log to stdout. Logs larger than 10MB
stream normally; there is no response-size cap on log output.

While a playbook is running, the service keeps the log open and streams output
as Ansible writes it:

- `--follow` stays connected for the whole run; `--timeout` doesn't apply. If
  the connection drops, it reconnects without repeating output, and gives up
  after 5 consecutive failures with no new output. If the first request fails,
  for example because of a wrong `--env`, it exits right away.
- Without `--follow`, the command prints what has arrived when `--timeout` runs
  out, then a note that the playbook is still running, and exits 0.

## watch

```bash
succulent-cli watch --env myenv
succulent-cli watch --env myenv --control-plane-only
```

| Flag | Default | Description |
|------|---------|-------------|
| `--max-wait` | `60` | Maximum minutes to wait |
| `--poll-interval` | adaptive | Seconds between status checks; `0` uses 60s for the first 30 minutes, 30s from 30–60 minutes, then 15s after 60 minutes or in the final 10 minutes. Set at least `5` to use a fixed interval. |
| `--control-plane-only` | `false` | Ready when installer and masters are up |

## Provisioning Watch

Add `--watch` to `reprovision`, `sno provision`, `ztp provision`, or
`hypershift provision` to monitor cluster readiness after the service accepts
the request:

```bash
succulent-cli sno provision --env myenv --owner user --email user@example.com --ocp-tag 4.17 --confirm --watch
succulent-cli reprovision --env myenv --owner user --email user@example.com --ocp-tag 4.17 --confirm --watch --max-wait 90 --poll-interval 15
```

The command reports the installer IP when the cluster is ready. `--max-wait`
defaults to 60 minutes. Polling adapts to elapsed time: 60 seconds for the first
30 minutes, 30 seconds from 30–60 minutes, then 15 seconds after 60 minutes or
during the final 10 minutes. Set `--poll-interval` to at least 5 for a fixed
interval. `--control-plane-only` considers the cluster ready when the installer
and masters are up. `--watch` cannot be combined with `--dry-run`.

For `ztp provision`, node status alone can't show progress: reprovisioning
reuses nodes that are already up, and a failed playbook leaves them up. With
`--watch`, ZTP provisioning instead:

1. Records the start of the environment's current Ansible log before
   submitting.
2. Waits for a new run to start, then follows its log to `PLAY RECAP`,
   printing each `PLAY` and `TASK` header to stderr.
3. Fails if any host reports `failed` or `unreachable` tasks, and shows the last
   failing task and its message.
4. Confirms the nodes are ready and reports the installer IP.

`--max-wait` covers the whole sequence, so allow for a full ZTP run (often
2–3 hours), for example `--max-wait 240`. `--poll-interval` sets how often to
check for the new run (default 15 seconds). The other provision commands keep
the node-status check.

## up

```bash
succulent-cli up sno --env myenv --owner user --email user@example.com --ocp-tag 4.17 --confirm
succulent-cli up ztp --env myenv --owner user --email user@example.com --sno-tag 4.17 --spoke-tag 4.17 --confirm
succulent-cli up hypershift --env myenv --owner user --email user@example.com --sno-tag 4.17 --hcp-tag 4.17 --confirm
succulent-cli up mno --env myenv --owner user --email user@example.com --ocp-tag 4.17 --confirm
```

`up` runs the same provisioning request as `sno provision`, `ztp provision`,
`hypershift provision`, or `reprovision`, waits for readiness, downloads the
kubeconfig, and optionally prints the export line:

```bash
succulent-cli up sno --env myenv --owner user --email user@example.com --ocp-tag 4.17 --confirm --print-export
# ...
# export KUBECONFIG=/home/user/Downloads/succulent/myenv/sno-kubeconfig
```

Common flags: `--dest` (use `{env}` for batch targets), `--no-wait` (submit
only), `--print-export`, `--max-wait`, `--poll-interval`, and
`--control-plane-only`. ZTP and Hypershift accept `--kubeconfig-choice`
(`management`/`spoke` or `management`/`hosted`). All provision flags for the
chosen type are available, plus `--confirm` and `--dry-run`. With
`--output json`, the result contains the provision and kubeconfig payloads and
the export lines.

## health

```bash
succulent-cli health
succulent-cli health --verify-ssl
```

No command-specific flags. Checks TLS and HTTP reachability of `--url`.

## reprovision

```bash
succulent-cli reprovision --env myenv --email user@example.com --owner myuser --ocp-tag 4.17 --confirm
```

| Flag | Default | Description |
|------|---------|-------------|
| `--email` | — | Notification email |
| `--owner` | — | Username |
| `--ocp-tag` | — | OCP version tag, e.g. `4.17` (required; prompted on a TTY if omitted) |
| `--release-type` | `nightly` | `nightly` or `ci` |
| `--openshift-image` | — | Full OpenShift image URL |
| `--disk-size` | `50` | Disk size in GB |
| `--virtual-workers` | `true` | Enable virtual workers |
| `--additional-workers` | `false` | `false` to disable, or comma-separated hostnames |
| `--end-date` | — | End date for the environment |
| `--kcli-params` | — | Extra kcli parameters (`key:value`) |
| `--confirm` | `false` | Confirm reprovisioning (required unless `--dry-run`) |
| `--dry-run` | `false` | Print the request without submitting |
| `--submit-timeout` | `10m` | How long to wait for the server to accept the request |

The server blocks on `/exposecreate` until it has started the reprovision, which can take several minutes. If `--submit-timeout` elapses the command reports that the request may still be running instead of claiming a failure; raise the timeout or check with `succulent-cli watch --env <name>`.

## sno provision

```bash
succulent-cli sno provision --env myenv --owner myuser --email user@example.com --ocp-tag 4.17 --confirm
```

| Flag | Default | Description |
|------|---------|-------------|
| `--owner` | — | Username |
| `--email` | — | Notification email |
| `--ocp-tag` | — | OCP tag (e.g. `4.17`); prompted on a TTY if no version flag is set |
| `--release-type` | `nightly` | `nightly` or `ci` |
| `--full-ocp-tag` | — | Full OCP tag; overrides `--ocp-tag` and `--release-type` |
| `--full-image` | — | Full image reference; overrides tag flags |
| `--confirm` | `false` | Confirm provisioning (required unless `--dry-run`) |
| `--dry-run` | `false` | Print the request without submitting |

## sno kubeconfig

```bash
succulent-cli sno kubeconfig --env myenv
```

| Flag | Default | Description |
|------|---------|-------------|
| `--dest` | `~/Downloads/succulent/{env}/sno-kubeconfig` | Local destination path |

## ztp provision

```bash
succulent-cli ztp provision --env myenv --owner myuser --email user@example.com --sno-tag 4.17 --spoke-tag 4.17 --confirm
```

| Flag | Default | Description |
|------|---------|-------------|
| `--owner` | — | Username |
| `--email` | — | Notification email |
| `--sno-tag` | — | Hub (SNO) OCP tag |
| `--sno-release` | `nightly` | Hub release type |
| `--sno-full-tag` | — | Hub full OCP tag |
| `--spoke-tag` | — | Spoke OCP tag |
| `--spoke-release` | `nightly` | Spoke release type |
| `--spoke-full-tag` | — | Spoke full OCP tag |
| `--type` | `sno` | `sno` or `mno` |
| `--stop-before-deployment` | `false` | Stop before spoke deployment |
| `--vm-masters` | `3` | VM masters (MNO only) |
| `--bm-masters` | — | Comma-separated baremetal masters (MNO only) |
| `--bm-workers` | — | Comma-separated baremetal workers |
| `--vm-workers` | `1` | Number of VM workers |
| `--ipv6` | `false` | Enable IPv6 networking |
| `--hub-ipv` | `dual` | Hub IP version with `--ipv6`: `dual` or `ipv6` |
| `--spoke-ipv` | `ipv6` | Spoke IP version with `--ipv6`: `ipv6` or `dual` |
| `--confirm` | `false` | Confirm provisioning (required unless `--dry-run`) |
| `--dry-run` | `false` | Print the request without submitting |

## ztp kubeconfig

```bash
succulent-cli ztp kubeconfig --env myenv --choice management
succulent-cli ztp kubeconfig --env myenv --choice spoke
```

| Flag | Default | Description |
|------|---------|-------------|
| `--choice` | — | Required: `management` or `spoke` |
| `--dest` | `~/Downloads/succulent/{env}/ztp-{choice}-kubeconfig` | Local destination path |

## hypershift provision

```bash
succulent-cli hypershift provision --env myenv --owner myuser --email user@example.com --sno-tag 4.17 --hcp-tag 4.17 --confirm
```

| Flag | Default | Description |
|------|---------|-------------|
| `--owner` | — | Username |
| `--email` | — | Notification email |
| `--sno-tag` | — | Management cluster OCP tag |
| `--sno-release` | `nightly` | Management release type |
| `--sno-full-tag` | — | Management full OCP tag |
| `--hcp-tag` | — | Hosted cluster OCP tag |
| `--hcp-release` | `nightly` | Hosted release type |
| `--hcp-full-tag` | — | Hosted full OCP tag |
| `--vm-workers` | `0` | VM workers for the hosted cluster |
| `--image-override` | — | Hypershift operator image override |
| `--confirm` | `false` | Confirm provisioning (required unless `--dry-run`) |
| `--dry-run` | `false` | Print the request without submitting |

## hypershift kubeconfig

```bash
succulent-cli hypershift kubeconfig --env myenv --choice management
succulent-cli hypershift kubeconfig --env myenv --choice hosted
```

| Flag | Default | Description |
|------|---------|-------------|
| `--choice` | — | Required: `management` or `hosted` |
| `--dest` | `~/Downloads/succulent/{env}/hypershift-{choice}-kubeconfig` | Local destination path |

## kubeconfig fetch

```bash
succulent-cli kubeconfig fetch --env myenv
succulent-cli kubeconfig fetch --env myenv --wait --strict-ssh
```

SSH host key checking is off by default (`StrictHostKeyChecking=no`). `--strict-ssh` uses `~/.ssh/known_hosts`.

| Flag | Env Var | Default | Description |
|------|---------|---------|-------------|
| `--user` | `SUCCULENT_REMOTE_USER` | `root` | Remote SSH user |
| `--password` | `SUCCULENT_REMOTE_PASSWORD` | — | SSH password (requires `sshpass`) |
| `--path` | `SUCCULENT_REMOTE_PATH` | `/root/ocp/auth/kubeconfig` | Remote kubeconfig path |
| `--dest` | — | `~/Downloads/succulent/{env}/kubeconfig` | Local destination path |
| `--wait` | — | `false` | Wait for nodes to be up first |
| `--control-plane-only` | — | `false` | With `--wait`, ready when installer and masters are up |
| `--max-wait` | — | `60` | Maximum wait in minutes |
| `--poll-interval` | — | adaptive | Seconds between status checks; use at least `5` to set a fixed interval |
| `--strict-ssh` | `SUCCULENT_STRICT_SSH` | `false` | Enable SSH host key checking |

## delete

```bash
succulent-cli delete --env myenv --confirm
```

| Flag | Default | Description |
|------|---------|-------------|
| `--confirm` | `false` | Confirm deletion (required unless `--dry-run`) |
| `--dry-run` | `false` | Print the action without deleting |

## config

```bash
succulent-cli config init
succulent-cli config show
succulent-cli config groups list
succulent-cli config groups show staging
succulent-cli config history --limit 25
succulent-cli config history --output json
succulent-cli config path
succulent-cli config set url https://succulent.example.com
succulent-cli config edit
succulent-cli config cache status
succulent-cli config cache show
succulent-cli config cache show --output json
succulent-cli config cache clear
```

`config history` and `config cache show` honor the global `--output` flag. JSON
history is an array; an empty history prints `[]`. `config history --limit`
defaults to 10 entries.

See [Configuration](configuration.md).

## completion install

```bash
succulent-cli completion install
succulent-cli completion install bash
succulent-cli completion install --dry-run
```

| Flag | Default | Description |
|------|---------|-------------|
| `--dry-run` | `false` | Print the planned changes |
| `--shell` | auto | `bash`, `zsh`, or `fish` |

## version

```bash
succulent-cli version
```

No command-specific flags.
