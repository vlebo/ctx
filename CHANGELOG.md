# Changelog

## [Unreleased]

### Features

- **AI Assistant Profiles (`ctx ai`)**: Register several Claude Code accounts, each with its own isolated configuration directory (`CLAUDE_CONFIG_DIR`): login, settings, history, plugins and MCP configuration. Log in with Claude Code's own browser login (`ctx ai login`), check status (`ctx ai status`, `--json`), and run a profile without touching the shell (`ctx ai run claude company -- -p "..."`) or through a generated shortcut (`claude-company`). Profiles run side by side. `ctx ai use` activates a profile in the current shell only and `ctx ai deactivate` restores the previous environment, including unset vs empty variables. API-key and provider-routing variables that would override a subscription login are kept away from profiles. Existing `~/.claude` setups are never modified and can be registered in place (`ctx ai import --reference`). Only Claude Code is supported. See `docs/features/ai.md`.
- **AI Account Identity**: `ctx ai status` shows the email, organization and plan each profile is signed in to (when Claude Code reports them), `ctx ai show` repeats it, and `ctx ai login` names the signed-in account and warns when it differs from the profile's expected `--email`.
- **Profile Picker**: `ctx ai show|login|logout|remove` without a profile let you choose it from a list in a terminal (a single match is used directly); in scripts they fail with the exact command to run and the registered profiles. `ctx ai add` without a provider uses `claude`.
- **AI Profiles in Contexts**: A context can select a profile with `ai: { claude: { profile: company } }`. It is inherited, can be overridden or disabled (`disabled: true`) by child contexts, and is applied by `ctx use` in the current shell and removed by `ctx deactivate`/`ctx logout`.

### Changes

- **Shell Hook**: The `ctx` wrapper now applies AI profiles after `ctx use`/`ctx deactivate`/`ctx logout` and on shell start, and defines profile shortcuts. Shells without AI profiles see no change. The wrapper's `--help`/`-h` check now matches whole arguments only (before `--`), so names containing `-h` (for example `ctx use my-hub`) are no longer passed through unprocessed.

## [0.1.20] - 2026-11-23

### Features

- **Configurable Switch Confirmation**: New `confirm` option on a context. `confirm: false` skips the "are you sure?" prompt and the prompt ⚠️ on a production context; `confirm: true` adds both to any context. When unset, production contexts still require confirmation as before. The shell now exports `CTX_CONFIRM`.

### Bug Fixes

- **Prompt Warning Never Shown**: The `{{if .IsProd}}` part of `prompt_format` (the ⚠️ in the default prompt) never appeared in bash, zsh or fish, because the generated shell test always compared an empty string. It now shows for contexts that require confirmation.
- **Prompt Colour Ignored `env_color`**: The shell prompt tag now uses the context's `env_color`, matching `ctx list` and `ctx show`, instead of always picking red/yellow/green from the environment name. The shell now exports `CTX_ENV_COLOR`.
- **Exit Codes**: `ctx use` now exits `2` for a missing context, `3` for an abstract context and `4` when confirmation is declined, as documented. Previously every error exited `1`.

## [0.1.19] - 2026-11-11

### Features

- **Homebrew**: Releases are now published as a Homebrew cask to `vlebo/homebrew-tap`.

## [0.1.18] - 2026-10-27

### Bug Fixes

- **Per-Shell Current Context**: `ctx`, `ctx list` and the `vpn` commands now read the current context from the shell's `CTX_CURRENT` before the shared state file, so they no longer report a context another terminal switched to.
- **Kubernetes Switch Failures**: A failed AKS/EKS/GKE credential fetch, or a kubectl context that does not exist, now counts as a failed switch (prompting to continue) instead of printing `✓ Kubernetes context` in the summary.

## [0.1.17] - 2026-10-22

### Features

- **Context Aliases**: New `aliases` list on a context so it can be referenced by shorter or alternative names (e.g. `ctx use platform`). Aliases work with `use`, `show`, `logout` and `extends`, are shown in `ctx list` and `ctx show`, and are not inherited. A real context name always wins over an alias, and an alias claimed by more than one context is rejected as ambiguous.

## [0.1.14] - 2026-04-19

### Features

- **AWS SSM Tunnels**: Port-forward to VPC resources via AWS Session Manager — no SSH port, no bastion key, just IAM credentials. Tunnels are configured under `aws.tunnels`, run as subprocesses (`aws ssm start-session`), and support `auto_connect`. ctx verifies that both `aws` CLI v2 and `session-manager-plugin` are installed before attempting any connection, and validates the target instance is registered in SSM before opening the tunnel interactively.

## [0.1.8] - 2026-02-17

### Bug Fixes

- **Secret Files Quote Stripping**: Strip surrounding double quotes from secret file content. The 1Password CLI wraps multiline field values in quotes, causing generated temp files (e.g. kubeconfig) to be invalid.

## [0.1.7] - 2026-02-17

### Features

- **Secret Files**: New `secrets.files` config to fetch secrets from any provider and write them as secure temp files. Ideal for kubeconfigs, SSH keys, TLS certs, or anything that needs to be a file rather than an env var.
  - Files are written to `/dev/shm` (Linux) or `$TMPDIR` (macOS) with `0600` permissions
  - File paths are exported as environment variables (e.g. `KUBECONFIG`)
  - Files are zero-filled and deleted on `ctx deactivate` or `ctx logout`
  - Works with all secret providers: Vault, 1Password, Bitwarden, AWS Secrets Manager, AWS SSM, GCP Secret Manager
  - Supports variable interpolation: use `${KUBECONFIG}` in other config fields to reference the temp file path

## [0.1.6] - 2026-02-06

### Features

- **Variable Interpolation**: Use `${VAR}` syntax in config values with variables from the `env:` map. Enables template-based context configs with inheritance, reducing duplication for similar clusters.
- **Configurable Tunnel Timeout**: New `ssh.tunnel_timeout` option (default: 5s) to control how long to wait for tunnel connections.

### Improvements

- **SSH User Fallback**: SSH user now defaults to current OS user when not specified in config (matching ssh behavior).
- **Tunnel Failure Detection**: Tunnels now properly detect and report connection failures instead of showing false success.
- **Parallel Tunnel Startup**: All tunnels start in parallel, reducing total wait time from N*timeout to just timeout seconds.
- **Nomad/Consul Status**: Show warning instead of success when Nomad/Consul localhost addresses depend on failed tunnels.

## [0.1.5] - 2026-02-01

### Features

- **Custom Cloud Label**: New `cloud` field to label contexts with non-native cloud providers (e.g., DigitalOcean, OpenStack) shown in `ctx list` CLOUD column.

## [0.1.4] - 2026-01-28

### Bug Fixes

- Export `KUBECONFIG` environment variable when `kubeconfig` is set in context config.

## [0.1.3] - 2026-01-25

### Features

- **Cloud Sync**: Sync context usage and audit events to a central server for team visibility.

### Internal

- Refactored types package into internal/config for better encapsulation.

## [0.1.2] - 2026-01-20

### Features

- **Auto-fetch Kubernetes Credentials**: Automatically fetch credentials from cloud providers before switching kubectl context:
  - AWS EKS: `aws eks update-kubeconfig`
  - Google GKE: `gcloud container clusters get-credentials`
  - Azure AKS: `az aks get-credentials`

### Improvements

- Minor performance optimisations (thanks @dkorunic)

## [0.1.1] - 2026-01-18

Patch release with minor fixes.

## [0.1.0] - 2026-01-17

Initial release of ctx - a multi-environment context manager.

### Features

**Cloud Providers**
- AWS profile switching with SSO auto-login and aws-vault support
- GCP project/configuration switching with auto-login
- Azure subscription switching with auto-login

**Orchestration**
- Kubernetes context and namespace management
- Nomad address and namespace configuration

**Networking**
- SSH tunnels with bastion support and auto-reconnect
- VPN support: OpenVPN, WireGuard, Tailscale, and custom commands
- Proxy configuration (HTTP/HTTPS)

**Secrets Management**
- Bitwarden integration
- 1Password integration
- HashiCorp Vault (token, OIDC, AWS, Kubernetes, AppRole auth)
- AWS Secrets Manager
- AWS SSM Parameter Store
- GCP Secret Manager

**Developer Tools**
- Per-context Git user configuration
- Docker registry and context configuration
- NPM registry and scope configuration
- Browser profile support (Chrome/Firefox) for SSO workflows

**Shell Integration**
- Per-shell context isolation
- Colored prompts with environment indicators
- Support for Zsh, Bash, and Fish

**Configuration**
- YAML-based context definitions
- Context inheritance with abstract base contexts
- Environment tagging (development, staging, production)
- Production confirmation prompts

### Installation

```bash
curl -fsSL https://github.com/vlebo/ctx/releases/latest/download/install.sh | sh
```

### Documentation

Full documentation available at [vlebo.github.io/ctx](https://vlebo.github.io/ctx)
