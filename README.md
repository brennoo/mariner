<p align="center">
  <img src="assets/logo.svg" alt="Mariner logo" width="160" />
</p>

<h1 align="center">Mariner</h1>

Mariner is a GitHub App that provides automated Helm chart management and deployment through pull request comments, similar to Atlantis but focused on Helm operations.

## Features

- **Helm Commands**: Execute `mariner diff`, `mariner sync`, `mariner apply`, and `mariner unlock` via PR comments
- **Automatic Diff**: Automatically run diffs when PRs are opened/updated for affected projects
- **Project Locking**: Prevent concurrent deployments with project-level locking
- **PR Constraints**: Ensure PRs meet requirements before allowing deployments
- **Status Checks**: Real-time status updates for each project operation

## PR Constraints

Mariner supports constraints to ensure safe deployments. You can specify them as a list:

### Supported Constraints
- `mergeable`: Ensures the pull request is mergeable (no conflicts, all checks passing)
- `approved`: Ensures the pull request has at least one approved review

## Global Constraints (Server-Side)

You can set default constraints for all projects in your server config (e.g. `server.yaml`):

```yaml
default_require:
  - mergeable
  - approved
```

All projects will inherit these constraints unless they specify their own `require:` field in `mariner.yaml`.

- If a project sets `require:`, it overrides the global default.
- If a project omits `require:`, the global default applies.

## Auto-Merge

Enable automatic PR merging after successful `mariner apply` or `mariner sync` commands by setting `auto_merge: true` in your server config (and optionally `merge_method: merge | squash | rebase`, defaulting to `merge`):

```yaml
auto_merge: true
merge_method: squash  # merge (default), squash, or rebase
```

You can also override it via the `MARINER_MERGE_METHOD` environment variable. When enabled, Mariner will automatically merge the PR after all apply operations complete successfully.

## Configuration

Create a `mariner.yaml` file in your repository root:

```yaml
projects:
  - name: "my-app"
    chart: "stable/nginx"
    values:
      - "values/nginx.yaml"
    # Inherits global constraints unless overridden

  - name: "my-database"
    helmfile: "helmfiles/main.yaml.gotmpl"
    selector: "app=my-database"
    autodiff:
      enabled: true
      when_modified:
        - "helmfiles/apps/my-database.yaml.gotmpl"
        - "chart-values/my-database/**"
    require:
      - approved  # Only requires approval, not mergeable

  - name: "auto-diff-project"
    chart: "stable/redis"
    values:
      - "values/redis.yaml"
    autodiff:
      enabled: true
      when_modified:
        - "values/redis.yaml"
    require:
      - mergeable
      - approved
```

## Usage

### Commands

- `mariner diff` - Show differences between current and proposed state
- `mariner sync` - Apply changes (requires constraints to be met)
- `mariner apply` - Apply changes (requires constraints to be met)
- `mariner unlock` - Release locks held by this PR

### Flags

- `-p <project>` - Select specific project by name (e.g., `mariner diff -p my-app`)
- `-l <selector>` - Pass selector to helmfile (e.g., `mariner diff -l app=app1,env=stg`)
- `-n <namespace>` - Specify namespace for helm/helmfile commands (e.g., `mariner diff -n my-namespace`)

**Note**: The `-l` flag only works with helmfile projects. When using `-l`, only helmfile projects will be processed.

### Examples

```bash
# Diff all affected projects
mariner diff

# Diff specific project
mariner diff -p my-app

# Apply with namespace
mariner apply -n my-namespace

# Apply with selector and namespace (only helmfile projects)
mariner apply -l app=app1,env=stg -n my-namespace

# Sync specific project with namespace
mariner sync -p my-app -n my-namespace
```

### Example Workflow

1. Create a PR with changes to Helm values
2. Comment `mariner diff` to see what will change
3. Get PR approved and ensure it's mergeable
4. Comment `mariner apply` to deploy the changes
5. Mariner will check constraints and apply if all requirements are met
6. If auto-merge is enabled, the PR will be automatically merged

## Installation

### Helm Chart (OCI via GHCR or GitHub Pages)

```bash
# Option 1: Install directly from GHCR OCI registry
helm upgrade --install mariner oci://ghcr.io/brennoo/helm-charts/mariner \
  --version 0.1.2 \
  --namespace mariner \
  --create-namespace \
  --set github.appId=123456 \
  --set github.installationId=12345678 \
  --set github.existingSecret=mariner-github-secret

# Option 2: Install via GitHub Pages Helm repository
helm repo add mariner https://brennoo.github.io/mariner
helm repo update

helm upgrade --install mariner mariner/mariner \
  --namespace mariner \
  --create-namespace \
  --set github.appId=123456 \
  --set github.installationId=12345678 \
  --set github.existingSecret=mariner-github-secret
```

### Repository Setup

1. Install the Mariner GitHub App
2. Configure the app with your repository
3. Add a `mariner.yaml` configuration file
4. Start using mariner commands in your PRs

## Development

```bash
# Build the application
make build

# Run tests
make test

# Run the server
make run
```
