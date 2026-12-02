package webhook

import (
	"cmp"
	"context"

	"github.com/brennoo/mariner/internal/git"
	"github.com/google/go-github/v59/github"
)

type PullRequestProcessor struct {
	actions       *Actions
	getPermission func(ctx context.Context, repo, user string) (string, error)
}

func NewPullRequestProcessor(actions *Actions, getPermission func(ctx context.Context, repo, user string) (string, error)) *PullRequestProcessor {
	return &PullRequestProcessor{actions: actions, getPermission: getPermission}
}

func (p *PullRequestProcessor) Process(event *github.PullRequestEvent) {
	switch event.GetAction() {
	case "opened", "reopened", "synchronize":
		p.handleOpenedOrUpdated(event)
	case "closed", "merged":
		p.handleClosed(event)
	}
}

// hasSufficientPermission reports whether user has enough repo access to allow Mariner
// to run autodiff against the PR's own config. This guards against untrusted forks using
// autodiff to run arbitrary helm/helmfile invocations (and claim project locks) with no
// reviewer action required.
func (p *PullRequestProcessor) hasSufficientPermission(ctx context.Context, repo git.Repo, prNumber int, user string) bool {
	repoFullName := repo.Owner + "/" + repo.Name
	allowed, perm, err := checkWritePermission(ctx, p.getPermission, repoFullName, user)
	if err != nil {
		p.actions.logger.ErrorfWithFields("Skipping autodiff: failed to check permissions", err, map[string]any{
			"user": user,
			"repo": repoFullName,
			"pr":   prNumber,
			"perm": perm,
		})
		return false
	}
	if !allowed {
		p.actions.logger.Infof("Skipping autodiff: insufficient permissions", map[string]any{
			"user": user,
			"repo": repoFullName,
			"pr":   prNumber,
			"perm": perm,
		})
		return false
	}
	return true
}

func (p *PullRequestProcessor) handleOpenedOrUpdated(event *github.PullRequestEvent) {
	ctx, repo, pr := extractPREventContext(event)

	actor := cmp.Or(event.GetSender().GetLogin(), pr.Author)
	if !p.hasSufficientPermission(ctx, repo, pr.Number, actor) {
		return
	}
	if pr.Author != "" && pr.Author != actor && !p.hasSufficientPermission(ctx, repo, pr.Number, pr.Author) {
		return
	}

	clonePath, err := p.actions.ClonePR(ctx, repo, pr)
	if err != nil {
		p.actions.logger.Errorf("Failed to clone PR", err)
		return
	}
	defer p.actions.CleanupClonePath(clonePath, p.actions.logger)

	cfg, err := p.actions.LoadRepoConfig(clonePath)
	if err != nil {
		p.actions.logger.Errorf("Failed to load repo config", err)
		return
	}

	modifiedFiles, err := p.actions.gitClient.GetModifiedFiles(ctx, repo, pr)
	if err != nil {
		p.actions.logger.Errorf("Failed to get modified files", err)
		return
	}

	ctxWithClone := WithClonePath(ctx, clonePath)

	for _, project := range cfg.Projects {
		autodiff := project.Autodiff
		if autodiff == nil || (!autodiff.Enabled && len(autodiff.WhenModified) == 0) {
			continue
		}
		if !isProjectAffected(project, modifiedFiles) {
			continue
		}

		p.actions.logger.Infof("Triggering autodiff for project", map[string]any{"project": project.Name})
		cmd := &Command{
			Name:    "diff",
			Project: project.Name,
		}
		_ = p.actions.ExecuteMarinerCommand(ctxWithClone, cmd, project, repo, pr, p.actions.logger)
	}
}

func (p *PullRequestProcessor) handleClosed(event *github.PullRequestEvent) {
	ctx, repo, pr := extractPREventContext(event)
	_ = p.actions.gitClient.HidePrevCommandComments(ctx, repo, pr, "diff", "")
	results := p.actions.CleanupProjectLocks(repo, nil, pr.Number, p.actions.logger)
	p.actions.PostCleanupSummary(ctx, repo, pr, results, p.actions.logger)
}

func extractPREventContext(event *github.PullRequestEvent) (context.Context, git.Repo, git.PullRequest) {
	ctx := context.Background()
	if event.GetInstallation() != nil {
		ctx = git.WithInstallationID(ctx, event.GetInstallation().GetID())
	}
	repo := git.Repo{
		Owner: event.GetRepo().GetOwner().GetLogin(),
		Name:  event.GetRepo().GetName(),
		URL:   event.GetRepo().GetHTMLURL(),
	}
	pr := git.PullRequest{
		Number:   event.GetNumber(),
		Branch:   event.GetPullRequest().GetHead().GetRef(),
		SHA:      event.GetPullRequest().GetHead().GetSHA(),
		Author:   event.GetPullRequest().GetUser().GetLogin(),
		CloneURL: event.GetPullRequest().GetHead().GetRepo().GetCloneURL(),
	}
	return ctx, repo, pr
}
