package webhook

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/brennoo/mariner/internal/config"
	marinererrors "github.com/brennoo/mariner/internal/errors"
	"github.com/brennoo/mariner/internal/git"
	"github.com/brennoo/mariner/internal/git/common"
	"github.com/brennoo/mariner/internal/helm"
	"github.com/brennoo/mariner/internal/locking"
	"github.com/brennoo/mariner/internal/logging"
)

// MarinerCommandExecutor executes Mariner commands against repository projects.
type MarinerCommandExecutor struct {
	config    *config.Config
	gitClient git.Client
	logger    *logging.Logger
	actions   *Actions
}

func NewMarinerCommandExecutor(cfg *config.Config, gitClient git.Client, locker locking.LockManager, logger *logging.Logger) *MarinerCommandExecutor {
	return &MarinerCommandExecutor{
		config:    cfg,
		gitClient: gitClient,
		logger:    logger,
		actions:   NewActions(cfg, gitClient, locker, logger),
	}
}

// Execute runs the requested Mariner command and returns any execution error.
func (e *MarinerCommandExecutor) Execute(ctx context.Context, eventData *EventData, cmdDetails *CommandDetails) error {
	logger := e.logger.WithFields(map[string]any{
		"repo_owner": eventData.Repo.Owner,
		"repo_name":  eventData.Repo.Name,
		"pr_number":  eventData.PR.Number,
		"command":    cmdDetails.Command,
	})

	if cmdDetails.Command == "unlock" {
		e.handleUnlockCommand(ctx, eventData, cmdDetails)
		return nil
	}

	prData := eventData.PR
	if prData.SHA == "" || prData.Branch == "" {
		fetchedPR, err := e.gitClient.GetPullRequest(ctx, eventData.Repo, eventData.PR.Number)
		if err != nil {
			logger.Errorf("Failed to fetch PR data", err)
			return err
		}
		prData = fetchedPR
	}

	var clonePath string
	if path, ok := GetClonePath(ctx); ok {
		if fi, err := os.Stat(path); err == nil && fi.IsDir() {
			clonePath = path
			logger.Infof("Reusing existing clone path", map[string]any{"clone_path": clonePath})
		}
	}
	if clonePath == "" {
		var err error
		clonePath, err = e.actions.ClonePR(ctx, eventData.Repo, prData)
		if err != nil {
			return err
		}
		defer e.actions.CleanupClonePath(clonePath, logger)
		ctx = WithClonePath(ctx, clonePath)
	}

	cfg, err := e.actions.LoadRepoConfig(clonePath)
	if err != nil {
		return err
	}

	var modifiedFiles []string
	if cmdDetails.Project == "" {
		modifiedFiles, err = e.gitClient.GetModifiedFiles(ctx, eventData.Repo, prData)
		if err != nil {
			logger.Errorf("Failed to get modified files", err)
			return err
		}
	}

	allowedProjects := e.filterProjectsForCommand(ctx, cfg, cmdDetails, modifiedFiles, eventData.Repo, prData, logger)
	if len(allowedProjects) == 0 {
		return nil
	}

	var selectors []string
	if cmdDetails.Selector != "" {
		selectors = []string{cmdDetails.Selector}
	}

	var executionErrors []error
	for _, project := range allowedProjects {
		cmd := &Command{
			Name:      cmdDetails.Command,
			Project:   project.Name,
			Namespace: cmdDetails.Namespace,
			Selectors: selectors,
		}
		if err := e.executeCommandForProject(ctx, cmd, project, eventData.Repo, prData, logger); err != nil {
			executionErrors = append(executionErrors, fmt.Errorf("project '%s': %w", project.Name, err))
		}
	}

	if len(executionErrors) > 0 {
		aggErr := marinererrors.NewAggregateError("command execution failed", executionErrors)
		logger.Errorf("Command(s) failed", aggErr)
		return aggErr
	}

	if (cmdDetails.Command == "apply" || cmdDetails.Command == "sync") && e.config != nil && e.config.AutoMerge {
		mergeMethod := cmp.Or(e.config.MergeMethod, "merge")
		logger.Infof("Automerge enabled and all commands succeeded, attempting to merge PR", map[string]any{
			"pr":           prData.Number,
			"merge_method": mergeMethod,
		})
		if err := e.gitClient.MergePullRequest(ctx, eventData.Repo, prData, "Mariner automerge: all constraints met and apply/sync succeeded.", mergeMethod); err != nil {
			logger.Errorf("Automerge failed", err)
			return err
		}
		logger.Infof("Automerge succeeded", map[string]any{"pr": prData.Number, "merge_method": mergeMethod})
	}

	return nil
}

func (e *MarinerCommandExecutor) handleUnlockCommand(ctx context.Context, eventData *EventData, cmdDetails *CommandDetails) {
	logger := e.logger.WithFields(map[string]any{
		"repo_owner": eventData.Repo.Owner,
		"repo_name":  eventData.Repo.Name,
		"pr_number":  eventData.PR.Number,
	})

	logger.Infof("Handling unlock command", map[string]any{
		"project": cmdDetails.Project,
	})

	var results *UnlockResults
	if cmdDetails.Project == "" {
		results = e.actions.CleanupProjectLocks(eventData.Repo, nil, eventData.PR.Number, logger)
	} else {
		resourceName := fmt.Sprintf("%s/%s/%s", eventData.Repo.Owner, eventData.Repo.Name, cmdDetails.Project)
		prNumberStr := strconv.Itoa(eventData.PR.Number)
		results = e.actions.unlockProjects([]string{resourceName}, prNumberStr, logger)
	}

	commentBody := results.FormatSummary()
	if err := e.gitClient.CreateComment(ctx, eventData.Repo, eventData.PR, commentBody); err != nil {
		logger.Errorf("Failed to post unlock results comment", err)
	}
}

func (e *MarinerCommandExecutor) executeCommandForProject(ctx context.Context, cmd *Command, project config.Project, repo git.Repo, pr git.PullRequest, logger *logging.Logger) error {
	logger.Infof("Executing command for project", map[string]any{
		"command": cmd.Name,
		"project": project.Name,
		"repo":    fmt.Sprintf("%s/%s", repo.Owner, repo.Name),
	})

	lockKey := fmt.Sprintf("%s/%s/%s", repo.Owner, repo.Name, project.Name)
	prOwner := strconv.Itoa(pr.Number)

	if err := e.requireProjectLock(lockKey, prOwner, project.Name, logger); err != nil {
		lockComment := fmt.Sprintf(
			"%s\n### 🔒 Mariner `%s` — `%s`\n\nCannot run `%s`: %v.\n\n---\n*Wait for the holding pull request to complete or be unlocked before re-running `mariner %s -p %s`.*",
			common.CommentMarker(cmd.Name, project.Name), cmd.Name, project.Name, cmd.Name, err, cmd.Name, project.Name,
		)
		_ = e.gitClient.CreateComment(ctx, repo, pr, lockComment)
		_ = e.gitClient.SetCommitStatus(ctx, repo, pr.SHA, fmt.Sprintf("mariner/%s/%s", cmd.Name, project.Name), "failure", err.Error(), "")
		return err
	}

	if err := e.gitClient.HidePrevCommandComments(ctx, repo, pr, cmd.Name, project.Name); err != nil {
		logger.Warnf("Failed to hide previous command comments", map[string]any{"err": err, "project": project.Name})
	}

	switch cmd.Name {
	case "diff":
		return e.runWithCommitStatus(ctx, repo, pr, "diff", project.Name, logger, func() error {
			return e.executeDiffCommand(ctx, cmd, project, repo, pr, logger)
		})
	case "sync":
		if err := e.actions.checkConstraints(ctx, project, repo, pr); err != nil {
			logger.Errorf("Constraints not met for sync", err)
			comment := formatConstraintComment("sync", project.Name, err)
			_ = e.gitClient.CreateComment(ctx, repo, pr, comment)
			_ = e.gitClient.SetCommitStatus(ctx, repo, pr.SHA, "mariner/sync/"+project.Name, "failure", "PR constraints not met", "")
			return err
		}
		return e.runWithCommitStatus(ctx, repo, pr, "sync", project.Name, logger, func() error {
			return e.executeSyncCommand(ctx, cmd, project, repo, pr, lockKey, logger)
		})
	case "apply":
		if err := e.actions.checkConstraints(ctx, project, repo, pr); err != nil {
			logger.Errorf("Constraints not met for apply", err)
			comment := formatConstraintComment("apply", project.Name, err)
			_ = e.gitClient.CreateComment(ctx, repo, pr, comment)
			_ = e.gitClient.SetCommitStatus(ctx, repo, pr.SHA, "mariner/apply/"+project.Name, "failure", "PR constraints not met", "")
			return err
		}
		return e.runWithCommitStatus(ctx, repo, pr, "apply", project.Name, logger, func() error {
			return e.executeApplyCommand(ctx, cmd, project, repo, pr, lockKey, logger)
		})
	default:
		err := fmt.Errorf("unknown command: %s", cmd.Name)
		logger.Errorf("Unknown command", err)
		return err
	}
}

func (e *MarinerCommandExecutor) runWithCommitStatus(ctx context.Context, repo git.Repo, pr git.PullRequest, cmdName, projectName string, logger *logging.Logger, fn func() error) error {
	statusContext := fmt.Sprintf("mariner/%s/%s", cmdName, projectName)
	pendingDesc := fmt.Sprintf("Mariner is running %s for project '%s'", cmdName, projectName)
	if err := e.gitClient.SetCommitStatus(ctx, repo, pr.SHA, statusContext, "pending", pendingDesc, ""); err != nil {
		logger.Errorf("Failed to set commit status (pending)", err)
	}

	runErr := fn()

	finalState := "success"
	finalDesc := fmt.Sprintf("%s completed successfully for project '%s'", cmdName, projectName)
	if runErr != nil {
		finalState = "failure"
		finalDesc = fmt.Sprintf("%s failed for project '%s'", cmdName, projectName)
	}
	if err := e.gitClient.SetCommitStatus(ctx, repo, pr.SHA, statusContext, finalState, finalDesc, ""); err != nil {
		logger.Errorf("Failed to set commit status (final)", err)
	}
	return runErr
}

func (e *MarinerCommandExecutor) executeDiffCommand(ctx context.Context, cmd *Command, project config.Project, repo git.Repo, pr git.PullRequest, logger *logging.Logger) error {
	if project.Helmfile != "" {
		return e.executeHelmfileDiff(ctx, cmd, project, repo, pr, logger)
	}
	return e.executeHelmDiff(ctx, cmd, project, repo, pr, logger)
}

func (e *MarinerCommandExecutor) executeSyncCommand(ctx context.Context, cmd *Command, project config.Project, repo git.Repo, pr git.PullRequest, lockKey string, logger *logging.Logger) error {
	if project.Helmfile != "" {
		return e.executeHelmfileSync(ctx, cmd, project, repo, pr, lockKey, logger)
	}
	return e.executeHelmSync(ctx, cmd, project, repo, pr, lockKey, logger)
}

func (e *MarinerCommandExecutor) executeApplyCommand(ctx context.Context, cmd *Command, project config.Project, repo git.Repo, pr git.PullRequest, lockKey string, logger *logging.Logger) error {
	if project.Helmfile != "" {
		return e.executeHelmfileApply(ctx, cmd, project, repo, pr, lockKey, logger)
	}
	return e.executeHelmApply(ctx, cmd, project, repo, pr, lockKey, logger)
}

func (e *MarinerCommandExecutor) filterProjectsForCommand(
	ctx context.Context,
	cfg *config.RepoConfig,
	cmdDetails *CommandDetails,
	modifiedFiles []string,
	repo git.Repo,
	pr git.PullRequest,
	logger *logging.Logger,
) []config.Project {
	var candidates []config.Project

	if cmdDetails.Project != "" {
		for _, project := range cfg.Projects {
			if project.Name == cmdDetails.Project {
				candidates = append(candidates, project)
				break
			}
		}
		if len(candidates) == 0 {
			err := fmt.Errorf("project '%s' not found in configuration", cmdDetails.Project)
			logger.Errorf("Project not found", err)
			available := make([]string, 0, len(cfg.Projects))
			for _, p := range cfg.Projects {
				available = append(available, fmt.Sprintf("`%s`", p.Name))
			}
			notFoundComment := fmt.Sprintf(
				"%s\n### ⚠️ Mariner `%s` — `%s`\n\nProject `%s` was not found in `mariner.yaml`.\n\n---\n*Configured projects: %s.*",
				common.CommentMarker(cmdDetails.Command, cmdDetails.Project), cmdDetails.Command, cmdDetails.Project, cmdDetails.Project, strings.Join(available, ", "),
			)
			_ = e.gitClient.CreateComment(ctx, repo, pr, notFoundComment)
			return nil
		}
	} else if len(modifiedFiles) > 0 {
		for _, project := range cfg.Projects {
			if isProjectAffected(project, modifiedFiles) {
				candidates = append(candidates, project)
			}
		}
	} else {
		candidates = cfg.Projects
	}

	if cmdDetails.Selector != "" {
		if cmdDetails.Project != "" {
			return filterHelmfileProjects(candidates)
		}
		return filterHelmfileProjectsBySelector(candidates, cmdDetails.Selector)
	}

	return candidates
}

func filterHelmfileProjects(candidates []config.Project) []config.Project {
	var helmfileProjects []config.Project
	for _, project := range candidates {
		if project.Helmfile != "" {
			helmfileProjects = append(helmfileProjects, project)
		}
	}
	return helmfileProjects
}

func filterHelmfileProjectsBySelector(candidates []config.Project, selector string) []config.Project {
	var matchedBySelector []config.Project
	var unscopedHelmfile []config.Project

	for _, project := range candidates {
		if project.Helmfile == "" {
			continue
		}
		if project.Selector == "" {
			unscopedHelmfile = append(unscopedHelmfile, project)
		} else if selectorMatchesProject(project.Selector, selector) {
			matchedBySelector = append(matchedBySelector, project)
		}
	}

	if len(matchedBySelector) > 0 {
		return matchedBySelector
	}
	return unscopedHelmfile
}

func (e *MarinerCommandExecutor) requireProjectLock(lockKey, prOwner, projectName string, logger *logging.Logger) error {
	if e.actions == nil || e.actions.locker == nil {
		return nil
	}
	currentOwner, err := e.actions.locker.GetLockOwner(lockKey)
	if err != nil {
		logger.Errorf("Failed to get lock owner for project", err)
		return err
	}

	if currentOwner == "" {
		if err := e.actions.locker.Lock(lockKey, prOwner); err != nil {
			logger.Errorf("Failed to acquire lock for project", err)
			return err
		}
		logger.Infof("Successfully acquired lock for project", map[string]any{"project": projectName})
		return nil
	}

	if currentOwner == prOwner {
		logger.Infof("Project already locked by this PR", map[string]any{"project": projectName})
		return nil
	}

	logger.Infof("Project is locked by another PR", map[string]any{
		"project": projectName,
		"owner":   currentOwner,
	})
	return fmt.Errorf("project '%s' is locked by PR #%s", projectName, currentOwner)
}

func (e *MarinerCommandExecutor) helm() helm.Client {
	if e.actions != nil && e.actions.helmClient != nil {
		return e.actions.helmClient
	}
	return helm.NewHelm(e.logger)
}

func (e *MarinerCommandExecutor) executeHelmfileDiff(ctx context.Context, cmd *Command, project config.Project, repo git.Repo, pr git.PullRequest, logger *logging.Logger) error {
	clonePath := e.getClonePathFromContextOrPR(ctx, repo, pr)
	helmfilePath := filepath.Join(clonePath, project.Helmfile)
	selector := effectiveSelector(project.Selector, cmd.Selectors)
	output, err := e.helm().HelmfileDiff(clonePath, helmfilePath, selector, cmd.Namespace)
	e.postCommandComment(ctx, repo, pr, "diff", project.Name, "diff", output, err, false, logger)
	return err
}

func (e *MarinerCommandExecutor) executeHelmDiff(ctx context.Context, cmd *Command, project config.Project, repo git.Repo, pr git.PullRequest, logger *logging.Logger) error {
	clonePath := e.getClonePathFromContextOrPR(ctx, repo, pr)
	output, err := e.helm().Diff(clonePath, project.Name, project.Chart, project.Values, "", cmd.Namespace)
	e.postCommandComment(ctx, repo, pr, "diff", project.Name, "diff", output, err, false, logger)
	return err
}

func (e *MarinerCommandExecutor) executeHelmfileSync(ctx context.Context, cmd *Command, project config.Project, repo git.Repo, pr git.PullRequest, lockKey string, logger *logging.Logger) error {
	clonePath := e.getClonePathFromContextOrPR(ctx, repo, pr)
	helmfilePath := filepath.Join(clonePath, project.Helmfile)
	selector := effectiveSelector(project.Selector, cmd.Selectors)
	output, err := e.helm().HelmfileSync(clonePath, helmfilePath, selector, cmd.Namespace)
	lockReleased := err == nil && e.actions.ReleaseLock(lockKey, logger) == nil
	e.postCommandComment(ctx, repo, pr, "sync", project.Name, "text", output, err, lockReleased, logger)
	return err
}

func (e *MarinerCommandExecutor) executeHelmSync(ctx context.Context, cmd *Command, project config.Project, repo git.Repo, pr git.PullRequest, lockKey string, logger *logging.Logger) error {
	clonePath := e.getClonePathFromContextOrPR(ctx, repo, pr)
	output, err := e.helm().Upgrade(clonePath, project.Name, project.Chart, project.Values, "", cmd.Namespace)
	lockReleased := err == nil && e.actions.ReleaseLock(lockKey, logger) == nil
	e.postCommandComment(ctx, repo, pr, "sync", project.Name, "text", output, err, lockReleased, logger)
	return err
}

func (e *MarinerCommandExecutor) executeHelmfileApply(ctx context.Context, cmd *Command, project config.Project, repo git.Repo, pr git.PullRequest, lockKey string, logger *logging.Logger) error {
	clonePath := e.getClonePathFromContextOrPR(ctx, repo, pr)
	helmfilePath := filepath.Join(clonePath, project.Helmfile)
	selector := effectiveSelector(project.Selector, cmd.Selectors)
	output, err := e.helm().HelmfileApply(clonePath, helmfilePath, selector, cmd.Namespace)
	lockReleased := err == nil && e.actions.ReleaseLock(lockKey, logger) == nil
	e.postCommandComment(ctx, repo, pr, "apply", project.Name, "text", output, err, lockReleased, logger)
	return err
}

func (e *MarinerCommandExecutor) executeHelmApply(ctx context.Context, cmd *Command, project config.Project, repo git.Repo, pr git.PullRequest, lockKey string, logger *logging.Logger) error {
	clonePath := e.getClonePathFromContextOrPR(ctx, repo, pr)
	output, err := e.helm().Upgrade(clonePath, project.Name, project.Chart, project.Values, "", cmd.Namespace)
	lockReleased := err == nil && e.actions.ReleaseLock(lockKey, logger) == nil
	e.postCommandComment(ctx, repo, pr, "apply", project.Name, "text", output, err, lockReleased, logger)
	return err
}

func (e *MarinerCommandExecutor) postCommandComment(
	ctx context.Context,
	repo git.Repo,
	pr git.PullRequest,
	cmdName, projectName, fenceLang, output string,
	cmdErr error,
	lockReleased bool,
	logger *logging.Logger,
) {
	marker := common.CommentMarker(cmdName, projectName)
	trimmedOutput := strings.TrimSpace(output)

	var comment string
	if cmdErr != nil {
		logger.Errorf("Helm operation failed", cmdErr)
		errText := strings.TrimSpace(cmdErr.Error())
		var errorBlock string
		switch {
		case trimmedOutput == "" || strings.Contains(errText, trimmedOutput):
			errorBlock = errText
		default:
			errorBlock = fmt.Sprintf("%s\n\nError: %s", trimmedOutput, errText)
		}
		comment = fmt.Sprintf(
			"%s\n### ❌ Mariner `%s` — `%s`\n\n<details open><summary><strong>Error Output</strong></summary>\n\n```text\n%s\n```\n</details>\n\n---\n*Fix the error above and re-run `mariner %s -p %s`, or comment `mariner unlock -p %s` to release the lock.*\n",
			marker, cmdName, projectName, errorBlock, cmdName, projectName, projectName,
		)
	} else {
		if trimmedOutput == "" {
			if cmdName == "diff" {
				trimmedOutput = "No changes detected."
			} else {
				trimmedOutput = "Completed successfully with no output."
			}
		}
		var footer string
		switch {
		case cmdName == "diff":
			footer = fmt.Sprintf(
				"*To apply this project, comment `mariner apply -p %s` or `mariner sync -p %s`. To release the lock, comment `mariner unlock -p %s`.*",
				projectName, projectName, projectName,
			)
		case lockReleased:
			footer = fmt.Sprintf("*🔓 Project lock for `%s` has been released.*", projectName)
		default:
			footer = fmt.Sprintf("*⚠️ Project lock for `%s` could not be released automatically. Comment `mariner unlock -p %s` to release it.*", projectName, projectName)
		}
		comment = fmt.Sprintf(
			"%s\n### ✅ Mariner `%s` — `%s`\n\n<details><summary><strong>Show Output</strong></summary>\n\n```%s\n%s\n```\n</details>\n\n---\n%s\n",
			marker, cmdName, projectName, fenceLang, trimmedOutput, footer,
		)
	}

	if err := e.gitClient.CreateComment(ctx, repo, pr, comment); err != nil {
		logger.Errorf("Failed to post command comment", err)
	}
}

func formatConstraintComment(cmdName, projectName string, constraintErr error) string {
	marker := common.CommentMarker(cmdName, projectName)
	return fmt.Sprintf(
		"%s\n### ❌ Mariner `%s` — `%s`\n\n%s\n\n---\n*Resolve the constraints above and re-run `mariner %s -p %s`, or comment `mariner unlock -p %s` to release the lock.*\n",
		marker, cmdName, projectName, constraintErr.Error(), cmdName, projectName, projectName,
	)
}

func effectiveSelector(projectSelector string, cmdSelectors []string) string {
	var parts []string
	seen := make(map[string]bool)
	addTerms := func(raw string) {
		for term := range strings.SplitSeq(raw, ",") {
			term = strings.TrimSpace(term)
			if term != "" && !seen[term] {
				seen[term] = true
				parts = append(parts, term)
			}
		}
	}
	addTerms(projectSelector)
	for _, s := range cmdSelectors {
		addTerms(s)
	}
	return strings.Join(parts, ",")
}

func selectorMatchesProject(projectSelector, cmdSelector string) bool {
	if projectSelector == "" || cmdSelector == "" {
		return false
	}
	cmdTerms := make(map[string]bool)
	for term := range strings.SplitSeq(cmdSelector, ",") {
		term = strings.TrimSpace(term)
		if term != "" {
			cmdTerms[term] = true
		}
	}
	for reqTerm := range strings.SplitSeq(projectSelector, ",") {
		reqTerm = strings.TrimSpace(reqTerm)
		if reqTerm != "" && !cmdTerms[reqTerm] {
			return false
		}
	}
	return true
}

func (e *MarinerCommandExecutor) getClonePathFromContextOrPR(ctx context.Context, repo git.Repo, pr git.PullRequest) string {
	if path, ok := GetClonePath(ctx); ok {
		return path
	}
	return e.actions.buildClonePath(repo, pr)
}
