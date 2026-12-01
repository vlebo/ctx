# Environment Variables

When you run `ctx use <name>`, these environment variables are set automatically based on your context configuration.

## Context Metadata

| Variable | Description |
|----------|-------------|
| `CTX_CURRENT` | Current context name |
| `CTX_ENVIRONMENT` | Environment type (development, staging, production) |
| `CTX_CONFIRM` | `true` if the context requires confirmation and shows the prompt warning, otherwise `false` (see `confirm`) |
| `CTX_ENV_COLOR` | Prompt colour: the context's `env_color`, or a default based on the environment |

## AWS

| Variable | Description |
|----------|-------------|
| `AWS_CONFIG_FILE` | Custom AWS config file path (when `aws.config` is set) |
| `AWS_PROFILE` | AWS CLI profile name (when not using aws-vault) |
| `AWS_REGION` | AWS region |
| `AWS_DEFAULT_REGION` | AWS default region |
| `AWS_ACCESS_KEY_ID` | Temporary access key (when using aws-vault) |
| `AWS_SECRET_ACCESS_KEY` | Temporary secret key (when using aws-vault) |
| `AWS_SESSION_TOKEN` | Session token (when using aws-vault) |

See [AWS Provider](cloud/aws.md) for details.

## GCP

| Variable | Description |
|----------|-------------|
| `CLOUDSDK_ACTIVE_CONFIG_NAME` | gcloud configuration name |
| `CLOUDSDK_CORE_PROJECT` | GCP project ID |
| `GOOGLE_CLOUD_PROJECT` | GCP project ID |
| `CLOUDSDK_CONFIG` | Per-context gcloud config directory |

See [GCP Provider](cloud/gcp.md) for details.

## Azure

| Variable | Description |
|----------|-------------|
| `AZURE_CONFIG_DIR` | Per-context Azure CLI config directory |
| `AZURE_SUBSCRIPTION_ID` | Azure subscription ID |

See [Azure Provider](cloud/azure.md) for details.

## Kubernetes

| Variable | Description |
|----------|-------------|
| `KUBECONFIG` | Path to kubeconfig file (when `kubernetes.kubeconfig` is set) |

When you specify a custom kubeconfig path in your context, it's automatically exported so kubectl and other tools use it.

## HashiCorp Tools

| Variable | Description |
|----------|-------------|
| `NOMAD_ADDR` | Nomad server address |
| `NOMAD_NAMESPACE` | Nomad namespace |
| `CONSUL_HTTP_ADDR` | Consul server address |
| `VAULT_ADDR` | Vault server address |
| `VAULT_NAMESPACE` | Vault namespace |

See [HashiCorp Vault](secrets/vault.md) for details.

## Git

| Variable | Description |
|----------|-------------|
| `GIT_AUTHOR_NAME` | Git commit author name |
| `GIT_AUTHOR_EMAIL` | Git commit author email |
| `GIT_COMMITTER_NAME` | Git committer name |
| `GIT_COMMITTER_EMAIL` | Git committer email |
| `GIT_SSH_COMMAND` | SSH command with identity key for Git operations |

## Databases

### PostgreSQL

| Variable | Description |
|----------|-------------|
| `PGHOST` | PostgreSQL host |
| `PGPORT` | PostgreSQL port |
| `PGDATABASE` | PostgreSQL database name |
| `PGUSER` | PostgreSQL username |

### MySQL

| Variable | Description |
|----------|-------------|
| `MYSQL_HOST` | MySQL host |
| `MYSQL_TCP_PORT` | MySQL port |
| `MYSQL_DATABASE` | MySQL database name |

### Redis

| Variable | Description |
|----------|-------------|
| `REDIS_HOST` | Redis host |
| `REDIS_PORT` | Redis port |

### MongoDB

| Variable | Description |
|----------|-------------|
| `MONGODB_HOST` | MongoDB host |
| `MONGODB_PORT` | MongoDB port |

## Proxy

| Variable | Description |
|----------|-------------|
| `HTTP_PROXY` | HTTP proxy URL |
| `http_proxy` | HTTP proxy URL (lowercase) |
| `HTTPS_PROXY` | HTTPS proxy URL |
| `https_proxy` | HTTPS proxy URL (lowercase) |
| `NO_PROXY` | Proxy bypass list |
| `no_proxy` | Proxy bypass list (lowercase) |

Both uppercase and lowercase variants are set for maximum compatibility.

See [Proxy Configuration](features/proxy.md) for details.

## Custom Environment Variables

Any variables defined in the `env:` section are set directly:

```yaml
env:
  ENVIRONMENT: production
  PROJECT: myproject
  LOG_LEVEL: info
  MY_CUSTOM_VAR: custom_value
```

## Secrets

Secrets fetched from providers are injected as environment variables:

```yaml
secrets:
  bitwarden:
    DB_PASSWORD: "prod-database"      # Sets DB_PASSWORD
  aws_secrets_manager:
    API_KEY: "prod/api-keys#stripe"   # Sets API_KEY
```

See [Secrets Management](secrets/index.md) for details.

## AI Assistants

Set per shell by the shell hook when a context (or `ctx ai use`) selects an
AI profile, and restored on deactivation. They are not written to the shared
env file. See [AI Assistant Profiles](features/ai.md).

| Variable | Description |
|----------|-------------|
| `CLAUDE_CONFIG_DIR` | The Claude Code profile's configuration directory (unset for a profile that uses the default `~/.claude`) |
| `CTX_AI_CLAUDE` | Active Claude Code profile name |
| `CTX_AI_CLAUDE_SOURCE` | Why it is active: `shell` (`ctx ai use`), `context` or `default` |

While a Claude Code profile is active, the variables that would override its
subscription login (`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`,
`ANTHROPIC_BASE_URL`, `CLAUDE_CODE_OAUTH_TOKEN`, `CLAUDE_CODE_USE_*`, ...) are
unset in the shell, and restored afterwards. The saved original values live in
the unexported shell variable `__ctx_ai_state`, which child processes never see.

## Variable Precedence

When the same variable is set by multiple sources, the order of precedence (highest to lowest):

1. Secrets (from password managers / cloud secret services)
2. Custom `env:` section
3. Provider-specific variables (AWS, GCP, etc.)
4. Context metadata (CTX_CURRENT, CTX_ENVIRONMENT, CTX_CONFIRM, CTX_ENV_COLOR)

## Checking Variables

After switching context, check what's set:

```bash
# Check specific variable
echo $AWS_PROFILE

# Check all ctx-related variables
env | grep -E '^(CTX_|AWS_|GOOGLE_|AZURE_|VAULT_|NOMAD_|CONSUL_|CLAUDE_CONFIG_DIR)'

# Check proxy variables
env | grep -i proxy
```
