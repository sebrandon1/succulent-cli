# CLAUDE.md

Guidance for working in this repository.

## Requirements

- Go 1.27+

## Build

```bash
make build            # Binary with version from git tags
make test             # All tests, verbose
make test-integration # End-to-end tests (build tag `integration`), verbose
make lint             # golangci-lint
make vet
make fmt              # gofmt + goimports
make install          # Build and copy to $GOPATH/bin
make coverage
make coverage-html
make clean

go test ./lib -run TestGetInfoPlan -v
go test ./cmd -v
go test ./lib -v
```

## Architecture

Cobra CLI with a two-layer split like [go-quay](https://github.com/sebrandon1/go-quay).

**`lib/`** — HTTP client. `Client` in `client.go` exposes `NewClient`, `NewClientWithTimeout`, `NewClientWithOptions` (with `ClientOptions` for the overall, dial, and TLS-handshake timeouts), `getRaw`, `postForm`, and `postFormRaw`. Optional `Logger *slog.Logger` (nil = no logs) records method, URL, status, and duration; form bodies and secrets are never logged. Response bodies are capped at `MaxResponseSize` (10MB) via `readLimited`, `copyLimited`, and `limitedBody`. Types live in `structs.go`.

| File | Role |
|------|------|
| `client.go` | `Client`, `ClientOptions`, `NewClient`, `NewClientWithTimeout`, `NewClientWithOptions`; `getRaw`/`postForm` request helpers |
| `structs.go` | Request/response types and shared constants such as `StatusUp` |
| `info.go` | `GetInfoPlan` — HTML table parse (`golang.org/x/net/html`) |
| `log.go` | `StreamLog`, `FollowLog` (resuming follow for `get log --follow`), `ErrLogStillStreaming` |
| `reprovision.go` | `Reprovision` |
| `sno.go` | `ProvisionSNO`, `GetSNOKubeconfig` |
| `delete.go` | `DeleteEnvironment` |
| `list.go` | `ListEnvironments`, `ListEnvironmentsWithInfo` |
| `hypershift.go` | `ProvisionHypershift`, `GetHypershiftKubeconfig` |
| `ztp.go` | `ProvisionZTP`, `GetZTPKubeconfig` |
| `playbook.go` | `LogPrefix`, `WaitForPlaybook`, `ParsePlayRecap` — follows a ZTP run's Ansible log for `--watch` |
| `audit.go` | `AuditLog`, `ReadLast` — JSON Lines operation history (`config history`) |
| `version.go` | `GetServerVersion`, `CheckVersionCompatibility` — best-effort server API version check |
| `cache.go` | TTL JSON file cache |
| `kubeconfig.go` | `RemoveSSHHostKey`, `FetchKubeconfig`, `ValidateKubeconfig` (`os/exec`); `WaitForClusterReady` polls `GetInfoPlan` |

**`cmd/`** — Cobra. Most commands register themselves in their own `init()` with `rootCmd.AddCommand`. `root.go` defines persistent flags (`--url`, `--env`, `--verify-ssl`, `--ca-cert`, `--output`, `--timeout`, `--dial-timeout`, `--tls-handshake-timeout`, `--cache-ttl`, `--verbose`/`-v`, `--quiet`, `--no-version-check`, `--no-color`) and creates the shared `lib.Client` in `PersistentPreRunE`. `helpers.go` has `printJSON`, `printResult`, `resolveOwnerEmail`, and `saveKubeconfig`. `constants.go` holds command names and defaults. `prompt.go` prompts on an interactive TTY when required flags are missing; `groups.go` resolves environment groups and batch targets; `audit.go` records operations to the JSON Lines audit log; `color.go` gates ANSI color on `--no-color`/`NO_COLOR` and a TTY.

```text
succulent-cli
├── list [--watch] | watch | status | health
├── get info | get log
├── reprovision | delete
├── sno provision | sno kubeconfig
├── ztp provision | ztp kubeconfig
├── hypershift provision | hypershift kubeconfig
├── up sno | up ztp | up hypershift | up mno
├── kubeconfig fetch
├── config show | path | init | set | edit | groups | history | cache
├── completion install
└── version
```

**Patterns:**

- No auth token. TLS verification is off by default for lab self-signed certs; `--verify-ssl` and `--ca-cert` enable it.
- `/infoplan/{env}` returns HTML, not JSON.
- `FetchKubeconfig` is not a `Client` method; it shells out to `scp`.
- Config: flag > `SUCCULENT_*` env > `~/.config/succulent-cli/config.yaml` > defaults.
- `list` caches `ClusterInfo` as JSON (TTL from `--cache-ttl`/`cache_ttl`, default 60s; `0` disables caching). `--output json` switches table commands to JSON; `--filter` / `--sort` apply to `list`.
- Unit tests use `httptest.NewServer`.
- `integration/` (build tag `integration`) builds the CLI and drives it against a fake server to check behavior that only shows end to end: request pacing, `list` fan-out concurrency, and `Retry-After` handling. CI runs it in the `integration` job.
- Version: `-ldflags "-X main.version=$(VERSION)"`.
- Construct API URLs with `c.endpointURL(...)`, not string concat or `fmt.Sprintf` on `BaseURL`.
- `--verbose`/`-v` and `--quiet` configure slog on stderr (debug / warn / error). `sharedClient.Logger` is `slog.Default()`. Do not log secrets (CA path, email, form bodies).

## Adding a command

1. Request/response structs in `lib/structs.go`
2. `Client` method in `lib/<domain>.go`
3. Tests in `lib/<domain>_test.go` with `httptest.NewServer`
4. Cobra command in `cmd/<domain>.go`; register it in that file's `init()` via `rootCmd.AddCommand`
