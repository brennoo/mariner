package webhook

import (
	"context"

	"github.com/brennoo/mariner/internal/git"
	"github.com/google/go-github/v59/github"
)

type PullRequestProcessor struct {
	actions *Actions
}

func NewPullRequestProcessor(actions *Actions) *PullRequestProcessor {
	return &PullRequestProcessor{actions: actions}
}

func (p *PullRequestProcessor) Process(event *github.PullRequestEvent) {
	switch event.GetAction() {
	case "opened", "reopened", "synchronize":
		p.handleOpenedOrUpdated(event)
	case "closed", "merged":
		p.handleClosed(event)
	}
}

func (p *PullRequestProcessor) handleOpenedOrUpdated(event *github.PullRequestEvent) {
	ctx, repo, pr := extractPREventContext(event)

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
