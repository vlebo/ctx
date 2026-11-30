# Configuration Reference

Complete reference for all context configuration options.

## Root Fields

| Field | Type | Description |
|-------|------|-------------|
| `name` | string | **Required.** Unique context identifier |
| `description` | string | Human-readable description |
| `environment` | string | Environment type: `development`, `staging`, `production` |
| `extends` | string | Parent context name to inherit from |
| `aliases` | list | Alternative names for this context, e.g. `ctx use platform`. Not inherited. A real context name always wins over an alias. |
| `abstract` | bool | If true, context cannot be used directly |
| `confirm` | bool | Ask "are you sure?" when switching to this context, and show the `{{if .IsProd}}` prompt warning (⚠️). Defaults to `true` for `production`/`prod` environments and `false` otherwise. Set `false` to skip it on a production context, or `true` to add it to any context. Inherited via `extends`. |
| `env_color` | string | Colour for the context in the shell prompt, `ctx list` and `ctx show`: `red`, `yellow`, `green`, `blue`, `cyan`, `magenta`, `white`. Defaults by environment: `production` red, `staging` yellow, `development` green, `beta` cyan, anything else white. |
| `cloud` | string | Cloud provider label for platforms without native integration (e.g., `digitalocean`, `openstack`, `otc`). Shows in CLOUD column alongside auto-detected providers. Useful for identifying where your Kubernetes cluster is hosted when using non-major cloud providers. |
| `tags` | []string | Tags for filtering and organization |

## AWS

```yaml
aws:
  config: string            # Path to custom AWS config file (sets AWS_CONFIG_FILE)
  profile: string           # AWS CLI profile name
  region: string            # AWS region (us-east-1, eu-west-1, etc.)
  sso_login: bool           # Auto-run 'aws sso login' on context switch
  use_vault: bool           # Use aws-vault for temporary credentials
```

See [AWS Provider](../cloud/aws.md) for details.

## GCP

```yaml
gcp:
  project: string           # GCP project ID
  region: string            # GCP region
  config_name: string       # gcloud configuration name
  auto_login: bool          # Auto-run 'gcloud auth login'
```

See [GCP Provider](../cloud/gcp.md) for details.

## Azure

```yaml
azure:
  subscription_id: string   # Azure subscription ID
  tenant_id: string         # Azure tenant ID
  auto_login: bool          # Auto-run 'az login'
```

See [Azure Provider](../cloud/azure.md) for details.

## Kubernetes

```yaml
kubernetes:
  context: string           # kubectl context name (optional if using cloud auto-fetch)
  namespace: string         # Default namespace
  kubeconfig: string        # Path to kubeconfig file (sets KUBECONFIG env var)

  # Auto-fetch credentials from cloud providers (mutually exclusive)
  aks:                      # Azure Kubernetes Service
    cluster: string         # AKS cluster name (required)
    resource_group: string  # Azure resource group (required)

  eks:                      # AWS Elastic Kubernetes Service
    cluster: string         # EKS cluster name (required)
    region: string          # AWS region (optional, falls back to aws.region)

  gke:                      # Google Kubernetes Engine
    cluster: string         # GKE cluster name (required)
    zone: string            # Cluster zone (for zonal clusters)
    region: string          # Cluster region (for regional clusters)
    project: string         # GCP project (optional, falls back to gcp.project)
```

When `kubeconfig` is specified, the `KUBECONFIG` environment variable is automatically set so kubectl and other Kubernetes tools use the correct config file. This is useful when you have separate kubeconfig files per cloud provider to avoid context name conflicts.

When `aks`, `eks`, or `gke` is configured, ctx will automatically fetch credentials using the respective cloud CLI before switching kubectl context.

## Nomad

```yaml
nomad:
  address: string           # Nomad server address (https://nomad:4646)
  namespace: string         # Nomad namespace
  skip_verify: bool         # Skip TLS verification
```

## Consul

```yaml
consul:
  address: string           # Consul server address (https://consul:8500)
```

## SSH

```yaml
ssh:
  bastion:
    host: string            # Bastion hostname
    port: int               # SSH port (default: 22)
    user: string            # SSH username (default: current OS user)
    identity_file: string   # Path to SSH private key
  tunnel_timeout: int       # Seconds to wait for tunnel connection (default: 5)
```

## Tunnels

```yaml
tunnels:
  - name: string            # Tunnel identifier
    description: string     # Human-readable description
    local_port: int         # Local port to bind
    remote_host: string     # Remote host to tunnel to
    remote_port: int        # Remote port
    auto_connect: bool      # Start automatically on context switch
```

See [SSH Tunnels](../features/tunnels.md) for details.

## VPN

```yaml
vpn:
  type: string              # openvpn, wireguard, tailscale, netbird, custom
  config_file: string       # Path to VPN config file
  interface: string         # WireGuard interface name
  exit_node: string         # Tailscale exit node
  management_url: string    # NetBird management URL (optional, for self-hosted)
  setup_key: string         # NetBird setup key (optional)
  profile: string           # NetBird client profile name (optional)
  connect_cmd: string       # Custom connect command
  disconnect_cmd: string    # Custom disconnect command
  status_cmd: string        # Custom status command
  auth_user_pass: string    # OpenVPN credentials file
  auto_connect: bool        # Connect on context switch
  auto_disconnect: bool     # Disconnect when switching away
```

See [VPN](../features/vpn.md) for details.

## Vault

```yaml
vault:
  address: string           # Vault server address
  namespace: string         # Vault namespace
  auth_method: string       # token, oidc, aws, kubernetes, approle
  auto_login: bool          # Auto-run 'vault login'
  skip_verify: bool         # Skip TLS verification
```

See [HashiCorp Vault](../secrets/vault.md) for details.

## Bitwarden

```yaml
bitwarden:
  auto_login: bool          # Auto-run 'bw login' if not authenticated
  sso: bool                 # Use SSO login
  org_identifier: string    # Organization identifier for SSO login
  server: string            # Self-hosted Bitwarden server URL
  email: string             # Email for login (pre-fills prompt)
```

## 1Password

```yaml
onepassword:
  auto_login: bool          # Auto-run 'op signin' if not authenticated
  account: string           # 1Password account URL
```

## Secrets

```yaml
secrets:
  bitwarden:
    ENV_VAR_NAME: "item-name"     # Bitwarden item name
  onepassword:
    ENV_VAR_NAME: "item-name"     # 1Password item name
  vault:
    ENV_VAR_NAME: "path#field"    # Vault path and field

  # Secret files: fetch secret content, write to a secure temp file,
  # export the file path as an env var. Cleaned up on deactivate.
  files:
    KUBECONFIG:                   # Env var that will hold the temp file path
      onepassword: "My K8s Cluster/kubeconfig"
    SSH_KEY:
      bitwarden: "Deploy SSH Key#notes"
```

### Secret Files

The `secrets.files` section fetches secret content from any supported provider and writes it to a secure temporary file (`/dev/shm` on Linux, system temp directory on macOS). The env var is set to the file path, not the content itself.

This is useful for kubeconfig files, SSH keys, TLS certificates, or anything that tools expect as a file path rather than an inline value. Files are created with `0600` permissions and securely deleted (zero-filled) on `ctx deactivate`.

Each entry must specify exactly one provider: `bitwarden`, `onepassword`, `vault`, `aws_secrets_manager`, `aws_ssm`, or `gcp_secret_manager`.

Secret file paths are added to `env:` after resolution, so they participate in variable interpolation. For example, `${KUBECONFIG}` in `kubernetes.kubeconfig` will resolve to the temp file path.

See [Secrets Management](../secrets/index.md) for details.

## Git

```yaml
git:
  user_name: string         # Git author/committer name
  user_email: string        # Git author/committer email
  signing_key: string       # GPG key ID for signing
  gpg_sign: bool            # Enable commit signing
  ssh_key: string           # Path to SSH private key for Git operations (sets GIT_SSH_COMMAND)
```

## Docker

```yaml
docker:
  url: string               # Docker registry URL
  context: string           # Docker context name
```

## NPM

```yaml
npm:
  registry: string          # NPM registry URL
  scope: string             # NPM scope (@mycompany)
```

## Databases

```yaml
databases:
  - name: string            # Database identifier
    type: string            # postgres, mysql, mongodb, redis
    host: string            # Database host
    port: int               # Database port
    database: string        # Database name
    username: string        # Database username
    ssl_mode: string        # SSL mode (postgres)
```

## Proxy

```yaml
proxy:
  http: string              # HTTP proxy URL
  https: string             # HTTPS proxy URL
  no_proxy: string          # Comma-separated bypass list
```

See [Proxy Configuration](../features/proxy.md) for details.

## Browser

```yaml
browser:
  type: string              # chrome or firefox
  profile: string           # Browser profile name
```

See [Browser Profiles](../features/browser.md) for details.

## Editor

```yaml
editor:
  type: string              # vscode, sublime, or vim
  workspace: string         # Path to workspace file or directory (optional)
```

The `editor` section configures a per-context editor/IDE so `ctx edit` opens your project in the right editor with the right workspace.

**Supported editors:**

| Type | Binary lookup | Workspace |
|------|--------------|-----------|
| `vscode` | `code` → `code-insiders` → macOS app path | `.code-workspace` file |
| `sublime` | `subl` → macOS app path | `.sublime-project` file |
| `vim` | `nvim` → `vim` | `.vim` session file or directory |

**Commands:**

- `ctx edit` — open the workspace in the configured editor
- `ctx edit <file>` — open a specific file

Vim runs in the foreground (terminal); VSCode and Sublime run detached.

This does NOT set `EDITOR` or `VISUAL` environment variables to avoid clobbering global preferences.

## AI

```yaml
ai:
  claude:
    profile: string         # AI profile name (see 'ctx ai list')
    disabled: bool          # Opt out of a provider inherited from a parent
```

Selects an AI assistant profile per provider. Profiles are registered with
`ctx ai add` and can be shared by any number of contexts. Only implemented
providers (`claude`) can be activated. See [AI Assistant Profiles](../features/ai.md).

## URLs

```yaml
urls:
  name: string              # URL for 'ctx open name'
```

## Environment Variables

```yaml
env:
  VAR_NAME: value           # Custom environment variable
```

Variables defined in `env:` can be referenced as `${VAR_NAME}` in other config fields. See [Variable Expansion](#variable-expansion) below.

## Deactivate Behavior

```yaml
deactivate:
  disconnect_vpn: bool      # Disconnect VPN on deactivate (default: true)
  stop_tunnels: bool        # Stop tunnels on deactivate (default: true)
```

## Variable Expansion

Config values can reference variables from the `env:` map using `${VAR}` syntax. This is especially powerful when combined with [inheritance](inheritance.md) to create reusable templates.

**Syntax:** `${VAR_NAME}`

**Rules:**

- Variables are expanded from the `env:` map only (not OS environment)
- Expansion happens after inheritance merging
- Undefined variables are left as-is
- `name`, `extends`, and `env` values are not expanded

**Example:**

```yaml
# acme-cloud.yaml (base template)
name: acme-cloud
abstract: true
cloud: acme-cloud
environment: production
kubernetes:
  context: "acme-cloud-${CLUSTER_NAME}-cluster"
  kubeconfig: "~/clusters/acme-cloud/${CLUSTER_NAME}/config"
tunnels:
  - name: bastion
    remote_host: "bastion.${CLUSTER_NAME}.example.com"
    remote_port: 8080
    local_port: 8080
urls:
  dashboard: "https://${CLUSTER_NAME}.example.com"

# alpha.yaml (just 4 lines!)
name: alpha
extends: acme-cloud
env:
  CLUSTER_NAME: alpha

# beta.yaml
name: beta
extends: acme-cloud
env:
  CLUSTER_NAME: beta
```

After loading `alpha.yaml`, all `${CLUSTER_NAME}` references resolve to `alpha`.
