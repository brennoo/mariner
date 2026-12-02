package webhook

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/brennoo/mariner/internal/config"
	"github.com/brennoo/mariner/internal/git"
	"github.com/brennoo/mariner/internal/helm"
	"github.com/brennoo/mariner/internal/locking"
	"github.com/brennoo/mariner/internal/logging"
)

// UnlockResult represents the result of unlocking a single project.
type UnlockResult struct {
	Project string
	Status  UnlockStatus
	Owner   string
	Error   string
}

// UnlockStatus represents the outcome of an unlock attempt.
type UnlockStatus int

const (
	UnlockSuccess UnlockStatus = iota
	UnlockFailed
	UnlockNotOwned
	UnlockAlreadyUnlocked
)

// UnlockResults aggregates unlock outcomes across multiple projects.
type UnlockResults struct {
	unlocked []string
	failed   []string
	notOwned []string
}

func (ur *UnlockResults) Add(result UnlockResult) {
	switch result.Status {
	case UnlockSuccess:
		ur.unlocked = append(ur.unlocked, fmt.Sprintf("`%s`", result.Project))
	case UnlockFailed:
		ur.failed = append(ur.failed, fmt.Sprintf("`%s`", result.Project))
	case UnlockNotOwned:
		ur.notOwned = append(ur.notOwned, fmt.Sprintf("`%s` (locked by PR #%s)", result.Project, result.Owner))
	}
}

func (ur *UnlockResults) FormatSummary() string {
	var lines []string

	if len(ur.unlocked) > 0 {
		lines = append(lines, fmt.Sprintf("- ✅ **Unlocked**: %s", strings.Join(ur.unlocked, ", ")))
	}
	if len(ur.notOwned) > 0 {
		lines = append(lines, fmt.Sprintf("- 🔒 **Skipped (locked by another PR)**: %s", strings.Join(ur.notOwned, ", ")))
	}
	if len(ur.failed) > 0 {
		lines = append(lines, fmt.Sprintf("- ❌ **Failed to unlock**: %s", strings.Join(ur.failed, ", ")))
	}
	if len(lines) == 0 {
		lines = append(lines, "No projects were locked by this PR.")
	}

	return fmt.Sprintf("### 🔓 Mariner `unlock`\n\n%s", strings.Join(lines, "\n"))
}

// Actions encapsulates shared operations for webhook processors and executors.
type Actions struct {
	config     *config.Config
	gitClient  git.Client
	locker     locking.LockManager
	helmClient helm.Client
	logger     *logging.Logger
}

func NewActions(cfg *config.Config, gitClient git.Client, locker locking.LockManager, logger *logging.Logger) *Actions {
	return &Actions{
		config:     cfg,
		gitClient:  gitClient,
		locker:     locker,
		helmClient: helm.NewHelm(logger),
		logger:     logger,
	}
}

// ClonePR clones a pull request to an isolated temporary directory.
func (a *Actions) ClonePR(ctx context.Context, repo git.Repo, pr git.PullRequest) (string, error) {
	clonePath := a.buildClonePath(repo, pr)
	a.logger.Infof("Cloning PR", map[string]any{
		"clone_path": clonePath,
	})

	if err := a.gitClient.ClonePullRequest(ctx, repo, pr, clonePath); err != nil {
		a.CleanupClonePath(clonePath, a.logger)
		a.logger.Errorf("Failed to clone PR", err)
		return "", err
	}

	return clonePath, nil
}

// CleanupClonePath removes the temporary cloned repository directory.
func (a *Actions) CleanupClonePath(clonePath string, logger *logging.Logger) {
	if clonePath == "" {
		return
	}
	if err := os.RemoveAll(clonePath); err != nil {
		logger.Errorf("Failed to remove clone path", err)
	}
}

// LoadRepoConfig loads mariner.yaml from the cloned repository path.
func (a *Actions) LoadRepoConfig(clonePath string) (*config.RepoConfig, error) {
	cfg, err := config.LoadRepoConfig(clonePath)
	if err != nil {
		a.logger.Errorf("Failed to load mariner.yaml", err)
		return nil, err
	}
	return cfg, nil
}

// AcquireLock attempts to acquire a lock for a project.
func (a *Actions) AcquireLock(lockKey, owner string, logger *logging.Logger) error {
	if err := a.locker.Lock(lockKey, owner); err != nil {
		logger.Errorf("Failed to acquire lock for project", err)
		return err
	}
	logger.Infof("Successfully acquired lock for project", map[string]any{"lock_key": lockKey})
	return nil
}

// ReleaseLock releases a lock for a project.
func (a *Actions) ReleaseLock(lockKey string, logger *logging.Logger) error {
	if err := a.locker.Unlock(lockKey); err != nil {
		logger.Errorf("Failed to release lock for project", err)
		return err
	}
	logger.Infof("Successfully released lock for project", map[string]any{"lock_key": lockKey})
	return nil
}

// CheckLockOwnership checks if a lock is owned by the given owner.
func (a *Actions) CheckLockOwnership(lockKey, owner string, logger *logging.Logger) (bool, error) {
	currentOwner, err := a.locker.GetLockOwner(lockKey)
	if err != nil {
		logger.Errorf("Failed to check lock ownership", err)
		return false, err
	}
	return currentOwner == owner, nil
}

// CleanupProjectLocks releases all locks held by prNumber in repo.
// When cfg is nil, it queries the lock manager by repo prefix without needing a repo clone.
func (a *Actions) CleanupProjectLocks(repo git.Repo, cfg *config.RepoConfig, prNumber int, logger *logging.Logger) *UnlockResults {
	if a.locker == nil {
		return &UnlockResults{}
	}
	prOwner := strconv.Itoa(prNumber)

	if cfg != nil && len(cfg.Projects) > 0 {
		lockKeys := make([]string, 0, len(cfg.Projects))
		for _, project := range cfg.Projects {
			lockKeys = append(lockKeys, fmt.Sprintf("%s/%s/%s", repo.Owner, repo.Name, project.Name))
		}
		return a.unlockProjects(lockKeys, prOwner, logger)
	}

	prefix := fmt.Sprintf("%s/%s/", repo.Owner, repo.Name)
	unlocked, err := a.locker.UnlockByOwner(prefix, prOwner)
	results := &UnlockResults{}
	if err != nil {
		logger.Errorf("Failed to unlock projects by owner", err)
		return results
	}
	for _, projectName := range unlocked {
		results.Add(UnlockResult{Project: projectName, Status: UnlockSuccess})
	}
	return results
}

// PostCleanupSummary posts a summary comment about lock cleanup results.
func (a *Actions) PostCleanupSummary(ctx context.Context, repo git.Repo, pr git.PullRequest, results *UnlockResults, logger *logging.Logger) {
	comment := results.FormatSummary()
	if err := a.gitClient.CreateComment(ctx, repo, pr, comment); err != nil {
		logger.Errorf("Failed to post unlock result comment during cleanup", err)
	}
}

// ExecuteMarinerCommand delegates command execution to MarinerCommandExecutor.
func (a *Actions) ExecuteMarinerCommand(ctx context.Context, cmd *Command, _ config.Project, repo git.Repo, pr git.PullRequest, _ *logging.Logger) error {
	executor := NewMarinerCommandExecutor(a.config, a.gitClient, a.locker, a.logger)
	executor.actions = a
	eventData := &EventData{
		Repo: repo,
		PR:   pr,
	}
	cmdDetails := &CommandDetails{
		Command:   cmd.Name,
		Project:   cmd.Project,
		Namespace: cmd.Namespace,
	}
	if len(cmd.Selectors) > 0 {
		cmdDetails.Selector = strings.Join(cmd.Selectors, ",")
	}
	return executor.Execute(ctx, eventData, cmdDetails)
}

// isProjectAffected reports whether any modified file in the PR matches the project's watched files.
func isProjectAffected(project config.Project, modifiedFiles []string) bool {
	var watchFiles []string
	hasExplicitWatch := project.Autodiff != nil && len(project.Autodiff.WhenModified) > 0
	if project.Helmfile != "" && (project.Selector == "" || !hasExplicitWatch) {
		watchFiles = append(watchFiles, project.Helmfile)
	}
	watchFiles = append(watchFiles, project.Values...)
	if hasExplicitWatch {
		watchFiles = append(watchFiles, project.Autodiff.WhenModified...)
	}

	for _, mod := range modifiedFiles {
		for _, watch := range watchFiles {
			if matchGlob(watch, mod) {
				return true
			}
		}
	}
	return false
}

// matchGlob matches path against pattern, supporting both standard filepath.Match globs and "**" recursive globs.
func matchGlob(pattern, name string) bool {
	pattern = filepath.ToSlash(filepath.Clean(pattern))
	name = filepath.ToSlash(filepath.Clean(name))
	if pattern == name {
		return true
	}
	if !strings.Contains(pattern, "**") {
		matched, err := filepath.Match(pattern, name)
		return err == nil && matched
	}
	return matchSegments(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

func matchSegments(patSegs, nameSegs []string) bool {
	if len(patSegs) == 0 {
		return len(nameSegs) == 0
	}
	if patSegs[0] == "**" {
		if matchSegments(patSegs[1:], nameSegs) {
			return true
		}
		return len(nameSegs) > 0 && matchSegments(patSegs, nameSegs[1:])
	}
	if len(nameSegs) == 0 {
		return false
	}
	matched, err := filepath.Match(patSegs[0], nameSegs[0])
	if err != nil || !matched {
		return false
	}
	return matchSegments(patSegs[1:], nameSegs[1:])
}

func (a *Actions) buildClonePath(repo git.Repo, pr git.PullRequest) string {
	shortSHA := pr.SHA[:min(len(pr.SHA), 7)]
	safeOwner := strings.ReplaceAll(repo.Owner, "/", "-")
	pattern := fmt.Sprintf("mariner-pr-%d-%s-%s-%s-*", pr.Number, safeOwner, repo.Name, shortSHA)
	if dir, err := os.MkdirTemp("", pattern); err == nil {
		return dir
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("mariner-pr-%d-%s-%s-%s", pr.Number, safeOwner, repo.Name, shortSHA))
}

func (a *Actions) unlockProject(lockKey, prOwner, projectName string, logger *logging.Logger) UnlockResult {
	currentOwner, err := a.locker.GetLockOwner(lockKey)
	if err != nil {
		logger.Errorf("Failed to check lock for project", err)
		return UnlockResult{Project: projectName, Status: UnlockFailed, Error: err.Error()}
	}

	if currentOwner == "" {
		logger.Infof("Project already unlocked", map[string]any{"project": projectName})
		return UnlockResult{Project: projectName, Status: UnlockAlreadyUnlocked}
	}

	if currentOwner != prOwner {
		logger.Infof("Project locked by different PR", map[string]any{"project": projectName, "owner": currentOwner})
		return UnlockResult{Project: projectName, Status: UnlockNotOwned, Owner: currentOwner}
	}

	if err := a.locker.Unlock(lockKey); err != nil {
		logger.Errorf("Failed to unlock project", err)
		return UnlockResult{Project: projectName, Status: UnlockFailed, Error: err.Error()}
	}

	logger.Infof("Successfully unlocked project for PR", map[string]any{"project": projectName, "pr": prOwner})
	return UnlockResult{Project: projectName, Status: UnlockSuccess}
}

func (a *Actions) unlockProjects(lockKeys []string, prOwner string, logger *logging.Logger) *UnlockResults {
	results := &UnlockResults{}
	for _, lockKey := range lockKeys {
		projectName := lockKey
		if idx := strings.LastIndex(lockKey, "/"); idx != -1 {
			projectName = lockKey[idx+1:]
		}
		results.Add(a.unlockProject(lockKey, prOwner, projectName, logger))
	}
	return results
}

func (a *Actions) checkConstraints(ctx context.Context, project config.Project, repo git.Repo, pr git.PullRequest) error {
	logger := a.logger.WithFields(map[string]any{
		"project": project.Name,
		"repo":    fmt.Sprintf("%s/%s", repo.Owner, repo.Name),
		"pr":      pr.Number,
	})

	constraintsToCheck := a.determineConstraintsToCheck(project)
	if len(constraintsToCheck) == 0 {
		logger.Debug("No constraints to check")
		return nil
	}

	logger.Infof("Checking constraints", map[string]any{
		"constraints": constraintsToCheck,
	})

	var failedConstraints []string
	var constraintDetails []string

	for _, constraint := range constraintsToCheck {
		passed, details, err := a.checkConstraint(ctx, constraint, repo, pr)
		if err != nil {
			logger.Errorf("Failed to check constraint", err)
			return fmt.Errorf("failed to check constraint '%s': %w", constraint, err)
		}

		logger.Infof("Constraint check completed", map[string]any{
			"constraint": constraint,
			"passed":     passed,
			"details":    details,
		})

		if !passed {
			failedConstraints = append(failedConstraints, constraint)
			constraintDetails = append(constraintDetails, details)
		}
	}

	if len(failedConstraints) > 0 {
		message := a.formatConstraintFailureMessage(failedConstraints, constraintDetails)
		return fmt.Errorf("%s", message)
	}

	logger.Info("All constraints passed")
	return nil
}

func (a *Actions) determineConstraintsToCheck(project config.Project) []string {
	if len(project.Require) > 0 {
		return project.Require
	}
	if a.config != nil {
		return a.config.DefaultRequire
	}
	return nil
}

func (a *Actions) checkConstraint(ctx context.Context, constraint string, repo git.Repo, pr git.PullRequest) (bool, string, error) {
	switch constraint {
	case "mergeable":
		return a.checkMergeableConstraint(ctx, repo, pr)
	case "approved":
		return a.checkApprovedConstraint(ctx, repo, pr)
	default:
		return false, fmt.Sprintf("Unknown constraint: %s", constraint), nil
	}
}

func (a *Actions) checkMergeableConstraint(ctx context.Context, repo git.Repo, pr git.PullRequest) (bool, string, error) {
	mergeable, err := a.gitClient.IsPullRequestMergeable(ctx, repo, pr)
	if err != nil {
		return false, "", fmt.Errorf("failed to check mergeable status: %w", err)
	}
	if mergeable != nil && *mergeable {
		return true, "PR is mergeable", nil
	}
	return false, "PR is not mergeable (has conflicts or is not up to date)", nil
}

func (a *Actions) checkApprovedConstraint(ctx context.Context, repo git.Repo, pr git.PullRequest) (bool, string, error) {
	approved, err := a.gitClient.IsPullRequestApproved(ctx, repo, pr)
	if err != nil {
		return false, "", fmt.Errorf("failed to check approval status: %w", err)
	}
	if approved {
		return true, "PR has required approvals", nil
	}
	return false, "PR does not have required approvals", nil
}

func (a *Actions) formatConstraintFailureMessage(failedConstraints, details []string) string {
	var parts []string
	parts = append(parts, "**PR Constraints Not Met**", "")
	for i, constraint := range failedConstraints {
		title := constraint
		switch constraint {
		case "mergeable":
			title = "Mergeable"
		case "approved":
			title = "Approved"
		default:
			if len(constraint) > 0 {
				title = strings.ToUpper(constraint[:1]) + constraint[1:]
			}
		}
		parts = append(parts, fmt.Sprintf("- ❌ **%s**: %s", title, details[i]))
	}
	return strings.Join(parts, "\n")
}
