# CLI Reference

Complete reference for all ctx commands.

## Context Management

### `ctx`

Show current context status.

```bash
ctx
```

Displays:

- Current context name
- Environment (development, staging, production)
- Active cloud providers
- Active orchestration (Kubernetes, Nomad)
- VPN status
- Running tunnels

### `ctx list`

List available contexts.

```bash
ctx list                         # List usable contexts (hides abstract)
ctx list --all                   # List all contexts including abstract/base
```

Output columns:

- `NAME` - Context name (abstract contexts prefixed with `~`)
- `ENVIRONMENT` - Environment type
- `CLOUD` - Cloud providers (auto-detected from `aws`, `gcp`, `azure` configs + custom `cloud` label)
- `ORCHESTRATION` - Configured orchestrators

### `ctx use <name>`

Switch to a context.

```bash
ctx use myproject-dev            # Switch to context
ctx use myproject-prod --confirm # Switch without the confirmation prompt
ctx use myproject-prod --replace # Switch and deactivate previous context
```

**Flags:**

| Flag | Description |
|------|-------------|
| `--confirm` | Skip the confirmation prompt (production contexts, or any context with `confirm: true`) |
| `--replace` | Deactivate previous context before switching |

**What happens:**

1. Validates context exists and is not abstract
2. If the context requires confirmation (production by default, or set with `confirm`), prompts for it unless `--confirm` is given
3. Sets environment variables
4. Connects VPN (if `auto_connect: true`)
5. Starts tunnels (if `auto_connect: true`)
6. Runs auto-login for cloud providers (if configured)
7. Fetches secrets and injects as environment variables

### `ctx show <name>`

Show detailed context configuration.

```bash
ctx show myproject-prod
```

For inherited contexts, shows the merged configuration.

### `ctx deactivate`

Deactivate current context.

```bash
ctx deactivate
```

**What happens:**

1. Clears context environment variables
2. Disconnects VPN (unless `deactivate.disconnect_vpn: false`)
3. Stops tunnels (unless `deactivate.stop_tunnels: false`)
4. Keeps credentials for next activation

### `ctx logout [context]`

Fully disconnect and clear all credentials.

```bash
ctx logout                       # Logout current context
ctx logout myproject-prod        # Logout specific context
```

**What happens:**

1. Everything `ctx deactivate` does
2. Removes stored tokens (Vault, etc.) from keychain
3. Clears cached credentials

### `ctx init`

Initialize ctx configuration.

```bash
ctx init
```

Creates `~/.config/ctx/` directory structure.

## SSH Tunnels

### `ctx tunnel list`

List defined tunnels for current context.

```bash
ctx tunnel list
```

### `ctx tunnel up [name]`

Start tunnels.

```bash
ctx tunnel up                    # Start all tunnels
ctx tunnel up postgres           # Start specific tunnel
```

### `ctx tunnel down [name]`

Stop tunnels.

```bash
ctx tunnel down                  # Stop all tunnels
ctx tunnel down postgres         # Stop specific tunnel
```

### `ctx tunnel status`

Show running tunnel status.

```bash
ctx tunnel status
```

## VPN

### `ctx vpn connect`

Connect VPN for current context.

```bash
ctx vpn connect
```

### `ctx vpn disconnect`

Disconnect VPN.

```bash
ctx vpn disconnect
```

### `ctx vpn status`

Show VPN connection status.

```bash
ctx vpn status
```

## Browser

### `ctx browser list`

List detected browser profiles.

```bash
ctx browser list
```

### `ctx browser open [url]`

Open browser with context profile.

```bash
ctx browser open                 # Open browser
ctx browser open https://example.com  # Open URL
```

## Editor

### `ctx edit`

Open workspace in the configured editor.

```bash
ctx edit                         # Open workspace
ctx edit main.go                 # Open specific file
```

Requires an active context with `editor` configured. VS Code and Sublime run detached; Vim runs in the foreground.

## Quick URLs

### `ctx open [name]`

Open URLs defined in context.

```bash
ctx open                         # List available URLs
ctx open grafana                 # Open grafana URL in browser
```

Uses the configured browser profile if set.

## AI Assistants

Manage several accounts of an AI coding assistant (Claude Code). See
[AI Assistant Profiles](features/ai.md) for the full guide.

### `ctx ai add [provider] [name]`

Register a profile with its own configuration directory, and optionally log in.

```bash
ctx ai add claude                                  # interactive
ctx ai add claude company --alias claude-company --no-login
```

### `ctx ai import <provider> <name> --config-dir DIR --reference`

Register an existing configuration directory (for example `~/.claude`) in place. Nothing is copied; `--purge` is refused for it.

### `ctx ai list [provider] [--json]` / `ctx ai show [provider [name]] [--json]`

List profiles with their last known login status (no provider is contacted), or show one profile.

### `ctx ai login|logout [provider [name]]`

Run the provider's own browser login or logout for that profile only. Without a name, choose the profile from a list. Login success is reported only after the provider confirms it.

### `ctx ai status [provider [name]] [--json]`

Check login status now. For one profile, exits `0` if authenticated and `1` otherwise.

### `ctx ai run <provider> [name] [--] [args...]`

Run the assistant with a profile without changing the shell. Arguments are passed through; stdin/stdout/stderr, signals and the exit code are the assistant's own.

```bash
ctx ai run claude company -- -p "Review this repository" --output-format stream-json
```

### `ctx ai use <provider> [name]` / `ctx ai deactivate <provider>`

Activate a profile in the current shell only, and restore the previous environment. Requires the shell hook.

### `ctx ai select [provider]`

Choose a profile interactively and run it.

### `ctx ai default <provider> [name]`

Show or set the default profile (`--clear`, `--activate-in-shell`, `--no-activate-in-shell`).

### `ctx ai remove [provider [name]] [--yes] [--purge]`

Remove the registration. `--purge` also logs out and deletes the directory of a profile ctx created.

### `ctx ai providers [--json]` / `ctx ai doctor [provider]`

List providers and their support status; diagnose installation, isolation, profiles and shortcuts.

## Shell Integration

### `ctx shell-hook <shell>`

Output shell integration script.

```bash
ctx shell-hook zsh               # Output Zsh integration
ctx shell-hook bash              # Output Bash integration
ctx shell-hook fish              # Output Fish integration
```

Add to your shell config:

=== "Zsh"

    ```bash
    eval "$(ctx shell-hook zsh)"
    ```

=== "Bash"

    ```bash
    eval "$(ctx shell-hook bash)"
    ```

=== "Fish"

    ```fish
    ctx shell-hook fish | source
    ```

## Deactivate vs Logout

| Command | VPN | Tunnels | Env Vars | Credentials |
|---------|-----|---------|----------|-------------|
| `ctx deactivate` | Disconnect* | Stop* | Clear | **Keep** |
| `ctx logout` | Disconnect | Stop | Clear | **Remove** |

*Configurable per-context via `deactivate.disconnect_vpn` and `deactivate.stop_tunnels`

## Exit Codes

| Code | Meaning |
|------|---------|
| `0` | Success |
| `1` | General error |
| `2` | Context not found (including a missing parent in `extends`) |
| `3` | Abstract context (cannot use) |
| `4` | Confirmation declined |
