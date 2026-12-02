package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadConfig(t *testing.T) {
	tmpDir := t.TempDir()
	keyPath := filepath.Join(tmpDir, "private-key.pem")
	require.NoError(t, os.WriteFile(keyPath, []byte("dummy-key"), 0o600))

	cfgFile := filepath.Join(tmpDir, "server.yaml")
	content := `
server:
  address: ":8080"
github:
  webhook_secret: "secret"
  app_id: 42
  private_key_path: "` + keyPath + `"
locking:
  db_path: "` + filepath.Join(tmpDir, "locks", "mariner.db") + `"
default_require:
  - mergeable
  - approved
auto_merge: true
merge_method: squash
`
	require.NoError(t, os.WriteFile(cfgFile, []byte(content), 0o600))

	cfg, err := LoadConfig(cfgFile)
	require.NoError(t, err)
	assert.Equal(t, ":8080", cfg.Server.Address)
	assert.Equal(t, "info", cfg.Logging.Level)
	assert.Equal(t, "json", cfg.Logging.Format)
	assert.True(t, cfg.AutoMerge)
	assert.Equal(t, "squash", cfg.MergeMethod)
	assert.Equal(t, []string{"mergeable", "approved"}, cfg.DefaultRequire)

	t.Setenv("MARINER_SERVER_ADDRESS", ":9090")
	t.Setenv("MARINER_GITHUB_APP_ID", "999")
	t.Setenv("MARINER_AUTO_MERGE", "false")
	t.Setenv("MARINER_MERGE_METHOD", "rebase")
	cfgOverride, err := LoadConfig(cfgFile)
	require.NoError(t, err)
	assert.Equal(t, ":9090", cfgOverride.Server.Address)
	assert.Equal(t, int64(999), cfgOverride.GitHub.AppID)
	assert.False(t, cfgOverride.AutoMerge)
	assert.Equal(t, "rebase", cfgOverride.MergeMethod)
}

func TestConfigValidate_Invalid(t *testing.T) {
	cfg := &Config{
		DefaultRequire: []string{"invalid-constraint"},
		MergeMethod:    "fast-forward",
	}
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "server address is required")
	assert.Contains(t, err.Error(), "GitHub webhook secret is required")
	assert.Contains(t, err.Error(), "default_require constraint must be 'mergeable' or 'approved'")
	assert.Contains(t, err.Error(), "merge_method must be 'merge', 'squash', or 'rebase'")
}

func TestLoadRepoConfig(t *testing.T) {
	tmpDir := t.TempDir()
	repoYAML := `
projects:
  - name: app-chart
    chart: stable/nginx
    values:
      - values.yaml
    require:
      - approved
  - name: app-helmfile
    helmfile: helmfile.yaml
    selector: app=my-app
`
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "mariner.yml"), []byte(repoYAML), 0o600))

	cfg, err := LoadRepoConfig(tmpDir)
	require.NoError(t, err)
	require.Len(t, cfg.Projects, 2)
	assert.Equal(t, "app-chart", cfg.Projects[0].Name)
	assert.Equal(t, "app-helmfile", cfg.Projects[1].Name)
	assert.Equal(t, "app=my-app", cfg.Projects[1].Selector)
}

func TestRepoConfigValidate_Errors(t *testing.T) {
	rc := &RepoConfig{
		Projects: []Project{
			{Name: "dup", Chart: "c", Helmfile: "h", Values: []string{"v.yaml"}},
			{Name: "dup", Chart: "c", Selector: "app=x"},
			{Name: "bad-req", Helmfile: "h.yaml", Require: []string{"unknown"}},
		},
	}
	err := rc.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot specify both chart and helmfile")
	assert.Contains(t, err.Error(), "duplicate project name 'dup'")
	assert.Contains(t, err.Error(), "values files are required when using chart")
	assert.Contains(t, err.Error(), "selector cannot be specified when using chart")
	assert.Contains(t, err.Error(), "constraint must be 'mergeable' or 'approved'")
}

func TestLoadRepoConfig_ExampleRepoConfig(t *testing.T) {
	cfg, err := LoadRepoConfig("../../configs/repo.yaml")
	require.NoError(t, err)
	assert.NotEmpty(t, cfg.Projects)
}
