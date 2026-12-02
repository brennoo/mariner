package config

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	marinererrors "github.com/brennoo/mariner/internal/errors"
	"gopkg.in/yaml.v3"
)

var (
	validConstraints  = []string{"mergeable", "approved"}
	validMergeMethods = []string{"merge", "squash", "rebase"}
)

// Config represents the main application configuration.
type Config struct {
	Server struct {
		Address string `yaml:"address"`
	} `yaml:"server"`

	GitHub struct {
		WebhookSecret         string `yaml:"webhook_secret"`
		AppID                 int64  `yaml:"app_id"`
		PrivateKeyPath        string `yaml:"private_key_path"`
		InstallationID        int64  `yaml:"installation_id"`
		MaxCommentsPerCommand int    `yaml:"max_comments_per_command"`
	} `yaml:"github"`

	Locking struct {
		DBPath string `yaml:"db_path"`
	} `yaml:"locking"`

	Logging struct {
		Level  string `yaml:"level"`
		Format string `yaml:"format"`
	} `yaml:"logging"`

	DefaultRequire []string `yaml:"default_require"`
	AutoMerge      bool     `yaml:"auto_merge"`
	MergeMethod    string   `yaml:"merge_method"`
}

// ApplyEnvOverrides applies MARINER_* environment variables over file configuration values.
func (c *Config) ApplyEnvOverrides() error {
	if v := os.Getenv("MARINER_SERVER_ADDRESS"); v != "" {
		c.Server.Address = v
	}
	if v := os.Getenv("MARINER_GITHUB_WEBHOOK_SECRET"); v != "" {
		c.GitHub.WebhookSecret = v
	}
	if v := os.Getenv("MARINER_GITHUB_PRIVATE_KEY_PATH"); v != "" {
		c.GitHub.PrivateKeyPath = v
	}
	if v := os.Getenv("MARINER_GITHUB_APP_ID"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid MARINER_GITHUB_APP_ID: %w", err)
		}
		c.GitHub.AppID = id
	}
	if v := os.Getenv("MARINER_GITHUB_INSTALLATION_ID"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid MARINER_GITHUB_INSTALLATION_ID: %w", err)
		}
		c.GitHub.InstallationID = id
	}
	if v := os.Getenv("MARINER_LOCKING_DB_PATH"); v != "" {
		c.Locking.DBPath = v
	}
	if v := os.Getenv("MARINER_LOGGING_LEVEL"); v != "" {
		c.Logging.Level = v
	}
	if v := os.Getenv("MARINER_LOGGING_FORMAT"); v != "" {
		c.Logging.Format = v
	}
	if v := os.Getenv("MARINER_AUTO_MERGE"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid MARINER_AUTO_MERGE: %w", err)
		}
		c.AutoMerge = b
	}
	if v := os.Getenv("MARINER_MERGE_METHOD"); v != "" {
		c.MergeMethod = v
	}
	return nil
}

// Validate checks if the configuration is valid.
func (c *Config) Validate() error {
	var validationErrors []error

	if c.Server.Address == "" {
		validationErrors = append(validationErrors, errors.New("server address is required"))
	}
	if c.GitHub.WebhookSecret == "" {
		validationErrors = append(validationErrors, errors.New("GitHub webhook secret is required"))
	}
	if c.GitHub.AppID == 0 {
		validationErrors = append(validationErrors, errors.New("GitHub app ID is required"))
	}
	if c.GitHub.PrivateKeyPath == "" {
		validationErrors = append(validationErrors, errors.New("GitHub private key path is required"))
	} else if _, err := os.Stat(c.GitHub.PrivateKeyPath); errors.Is(err, os.ErrNotExist) {
		validationErrors = append(validationErrors, fmt.Errorf("private key file does not exist: %w", err))
	}

	if c.Locking.DBPath == "" {
		validationErrors = append(validationErrors, errors.New("lock database path is required"))
	} else {
		lockDir := filepath.Dir(c.Locking.DBPath)
		if _, err := os.Stat(lockDir); errors.Is(err, os.ErrNotExist) {
			if err := os.MkdirAll(lockDir, 0o750); err != nil {
				validationErrors = append(validationErrors, fmt.Errorf("lock database directory cannot be created: %w", err))
			}
		}
	}

	c.Logging.Level = cmp.Or(c.Logging.Level, "info")
	c.Logging.Format = cmp.Or(c.Logging.Format, "json")
	c.MergeMethod = cmp.Or(c.MergeMethod, "merge")

	if !slices.Contains(validMergeMethods, c.MergeMethod) {
		validationErrors = append(validationErrors, fmt.Errorf("merge_method must be 'merge', 'squash', or 'rebase', got: %s", c.MergeMethod))
	}

	for _, constraint := range c.DefaultRequire {
		if !slices.Contains(validConstraints, constraint) {
			validationErrors = append(validationErrors, fmt.Errorf("default_require constraint must be 'mergeable' or 'approved', got: %s", constraint))
		}
	}

	if len(validationErrors) > 0 {
		return marinererrors.NewAggregateError("configuration validation failed", validationErrors)
	}
	return nil
}

// LoadConfig reads and validates the server configuration from the specified YAML file.
func LoadConfig(filename string) (*Config, error) {
	absPath, err := filepath.Abs(filename)
	if err != nil {
		return nil, fmt.Errorf("failed to get absolute path: %w", err)
	}
	cleanedPath := filepath.Clean(absPath)

	data, err := os.ReadFile(cleanedPath) // #nosec G304 -- config file path from startup flag/env
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config file: %w", err)
	}

	if err := cfg.ApplyEnvOverrides(); err != nil {
		return nil, fmt.Errorf("environment variable override failed: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("configuration validation failed: %w", err)
	}

	return &cfg, nil
}

// LoadRepoConfig reads and validates mariner.yaml (or mariner.yml) from the given path.
func LoadRepoConfig(path string) (*RepoConfig, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("failed to get absolute path for mariner config: %w", err)
	}
	cleanedPath := filepath.Clean(absPath)

	info, err := os.Stat(cleanedPath)
	if err != nil {
		return nil, fmt.Errorf("failed to stat mariner config path: %w", err)
	}
	if info.IsDir() {
		yamlPath := filepath.Join(cleanedPath, "mariner.yaml")
		if _, err := os.Stat(yamlPath); errors.Is(err, os.ErrNotExist) {
			ymlPath := filepath.Join(cleanedPath, "mariner.yml")
			if _, ymlErr := os.Stat(ymlPath); ymlErr == nil {
				yamlPath = ymlPath
			}
		}
		cleanedPath = yamlPath
	}

	data, err := os.ReadFile(cleanedPath) // #nosec G304 -- repo config path in cloned workspace
	if err != nil {
		return nil, fmt.Errorf("failed to read mariner config file: %w", err)
	}

	var cfg RepoConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal mariner.yaml: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("repository configuration validation failed: %w", err)
	}

	return &cfg, nil
}

type RepoConfig struct {
	Projects []Project `yaml:"projects"`
}

func (rc *RepoConfig) Validate() error {
	var validationErrors []error

	if len(rc.Projects) == 0 {
		validationErrors = append(validationErrors, errors.New("at least one project must be defined"))
	}

	seenNames := make(map[string]bool, len(rc.Projects))
	for i, project := range rc.Projects {
		if project.Name != "" {
			if seenNames[project.Name] {
				validationErrors = append(validationErrors, fmt.Errorf("project[%d] duplicate project name '%s'", i, project.Name))
			}
			seenNames[project.Name] = true
		}
		if err := project.Validate(); err != nil {
			validationErrors = append(validationErrors, fmt.Errorf("project[%d] '%s': %w", i, project.Name, err))
		}
	}

	if len(validationErrors) > 0 {
		return marinererrors.NewAggregateError("repository configuration validation failed", validationErrors)
	}
	return nil
}

type Project struct {
	Name     string    `yaml:"name"`
	Chart    string    `yaml:"chart,omitempty"`
	Values   []string  `yaml:"values,omitempty"`
	Helmfile string    `yaml:"helmfile,omitempty"`
	Selector string    `yaml:"selector,omitempty"`
	Autodiff *Autodiff `yaml:"autodiff,omitempty"`
	Require  []string  `yaml:"require,omitempty"`
}

func (p *Project) Validate() error {
	var validationErrors []error

	if p.Name == "" {
		validationErrors = append(validationErrors, errors.New("project name is required"))
	}

	switch {
	case p.Chart == "" && p.Helmfile == "":
		validationErrors = append(validationErrors, errors.New("either chart or helmfile must be specified"))
	case p.Chart != "" && p.Helmfile != "":
		validationErrors = append(validationErrors, errors.New("cannot specify both chart and helmfile"))
	case p.Chart != "" && len(p.Values) == 0:
		validationErrors = append(validationErrors, errors.New("values files are required when using chart"))
	}

	if p.Chart != "" && p.Selector != "" {
		validationErrors = append(validationErrors, errors.New("selector cannot be specified when using chart"))
	}

	for _, constraint := range p.Require {
		if !slices.Contains(validConstraints, constraint) {
			validationErrors = append(validationErrors, fmt.Errorf("constraint must be 'mergeable' or 'approved', got: %s", constraint))
		}
	}

	if len(validationErrors) > 0 {
		return marinererrors.NewAggregateError("project validation failed", validationErrors)
	}
	return nil
}

type Autodiff struct {
	Enabled      bool     `yaml:"enabled,omitempty"`
	WhenModified []string `yaml:"when_modified,omitempty"`
}
