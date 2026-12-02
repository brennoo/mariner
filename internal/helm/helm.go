package helm

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/brennoo/mariner/internal/logging"
)

// Client defines the interface for Helm and Helmfile operations.
type Client interface {
	Diff(cwd, release, chart string, values []string, selector, namespace string) (string, error)
	Upgrade(cwd, release, chart string, values []string, selector, namespace string) (string, error)
	HelmfileDiff(cwd, path, selector, namespace string) (string, error)
	HelmfileSync(cwd, path, selector, namespace string) (string, error)
	HelmfileApply(cwd, path, selector, namespace string) (string, error)
}

// Helm executes helm and helmfile CLI commands.
type Helm struct {
	logger *logging.Logger
}

func NewHelm(loggers ...*logging.Logger) *Helm {
	var logger *logging.Logger
	if len(loggers) > 0 && loggers[0] != nil {
		logger = loggers[0]
	} else {
		logger = logging.NewLogger("info", logging.LogFormatJSON)
	}
	return &Helm{logger: logger}
}

func (h *Helm) Diff(cwd, release, chart string, values []string, _, namespace string) (string, error) {
	args := []string{"diff", "upgrade", "--allow-unreleased", release, chart}
	args = append(args, formatValuesArgs(values)...)
	if namespace != "" {
		args = append(args, "-n", namespace)
	}
	return h.execAndLog(cwd, "helm", args...)
}

func (h *Helm) Upgrade(cwd, release, chart string, values []string, _, namespace string) (string, error) {
	args := []string{"upgrade", "--install", release, chart}
	args = append(args, formatValuesArgs(values)...)
	if namespace != "" {
		args = append(args, "-n", namespace)
	}
	return h.execAndLog(cwd, "helm", args...)
}

func (h *Helm) HelmfileDiff(cwd, path, selector, namespace string) (string, error) {
	h.ensureHelmfileRepos(cwd, path)
	args := buildHelmfileArgs(path, "diff", selector, namespace)
	return h.execAndLog(cwd, "helmfile", args...)
}

func (h *Helm) HelmfileSync(cwd, path, selector, namespace string) (string, error) {
	h.ensureHelmfileRepos(cwd, path)
	args := buildHelmfileArgs(path, "sync", selector, namespace)
	return h.execAndLog(cwd, "helmfile", args...)
}

func (h *Helm) HelmfileApply(cwd, path, selector, namespace string) (string, error) {
	h.ensureHelmfileRepos(cwd, path)
	args := buildHelmfileArgs(path, "apply", selector, namespace)
	return h.execAndLog(cwd, "helmfile", args...)
}

func (h *Helm) ensureHelmfileRepos(cwd, helmfilePath string) {
	reposPath := filepath.Join(filepath.Dir(helmfilePath), "repositories.yaml")
	if _, err := os.Stat(reposPath); err == nil {
		_, _ = h.execAndLog(cwd, "helmfile", "-f", reposPath, "repos")
	}
}

func (h *Helm) execAndLog(cwd, binary string, args ...string) (string, error) {
	start := time.Now()
	output, err := runCommand(cwd, binary, args...)
	duration := time.Since(start)

	fields := map[string]any{
		"cwd":      cwd,
		"command":  binary,
		"args":     args,
		"duration": duration.String(),
	}
	if err != nil {
		fields["status"] = "failed"
		h.logger.ErrorfWithFields(binary+" command failed", err, fields)
		return output, err
	}

	fields["status"] = "success"
	h.logger.Infof(binary+" command executed", fields)
	return output, nil
}

func buildHelmfileArgs(path, subcommand, selector, namespace string) []string {
	args := []string{"-f", path, subcommand}
	if selector != "" {
		args = append(args, "-l", selector)
	}
	if namespace != "" {
		args = append(args, "-n", namespace)
	}
	return args
}

func formatValuesArgs(values []string) []string {
	args := make([]string, 0, len(values)*2)
	for _, val := range values {
		args = append(args, "-f", val)
	}
	return args
}

func runCommand(cwd, command string, args ...string) (string, error) {
	cmd := exec.CommandContext(context.Background(), command, args...) // #nosec G204 -- command is helm or helmfile
	cmd.Dir = cwd

	output, err := cmd.CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("command %s %s failed in %s: %w\n%s", command, strings.Join(args, " "), cwd, err, output)
	}
	return string(output), nil
}
