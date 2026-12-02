package webhook

import (
	"context"
	"strings"

	"github.com/brennoo/mariner/internal/config"
	"github.com/brennoo/mariner/internal/git"
)

// CommentEvent is an SCM-agnostic pull request comment event.
type CommentEvent struct {
	Action         string
	User           string
	Repo           string
	PR             int
	Body           string
	InstallationID int64
}

type CommentProcessor struct {
	actions       *Actions
	getPermission func(ctx context.Context, repo, user string) (string, error)
}

func NewCommentProcessor(actions *Actions, getPermission func(ctx context.Context, repo, user string) (string, error)) *CommentProcessor {
	return &CommentProcessor{actions: actions, getPermission: getPermission}
}

func (c *CommentProcessor) Process(event *CommentEvent) {
	ctx := context.Background()
	if event.InstallationID != 0 {
		ctx = git.WithInstallationID(ctx, event.InstallationID)
	}

	if event.Action != "created" {
		c.actions.logger.Infof("Ignoring comment: action is not 'created'", map[string]any{"action": event.Action})
		return
	}
	if event.PR == 0 {
		c.actions.logger.Infof("Ignoring comment: not a PR comment", map[string]any{"pr": event.PR})
		return
	}

	cmdDetails, found := ParseMarinerCommand(event.Body)
	if !found {
		c.actions.logger.Infof("Ignoring comment: no valid mariner command found", map[string]any{"body": event.Body})
		return
	}

	allowed, perm, err := checkWritePermission(ctx, c.getPermission, event.Repo, event.User)
	if err != nil {
		c.actions.logger.ErrorfWithFields("Ignoring comment: failed to check permissions", err, map[string]any{
			"user": event.User,
			"repo": event.Repo,
			"pr":   event.PR,
			"perm": perm,
		})
		return
	}
	if !allowed {
		c.actions.logger.Infof("Ignoring comment: insufficient permissions", map[string]any{
			"user": event.User,
			"repo": event.Repo,
			"pr":   event.PR,
			"perm": perm,
		})
		return
	}

	owner, name, ok := strings.Cut(event.Repo, "/")
	if !ok || owner == "" || name == "" {
		c.actions.logger.Infof("Ignoring comment: invalid repo format", map[string]any{"repo": event.Repo})
		return
	}

	repo := git.Repo{Owner: owner, Name: name}
	var selectors []string
	if cmdDetails.Selector != "" {
		selectors = []string{cmdDetails.Selector}
	}

	cmd := &Command{
		Name:      cmdDetails.Command,
		Project:   cmdDetails.Project,
		Namespace: cmdDetails.Namespace,
		Selectors: selectors,
	}

	c.actions.logger.Infof("Processing mariner command from comment", map[string]any{
		"command": cmd.Name,
		"project": cmd.Project,
		"user":    event.User,
	})
	_ = c.actions.ExecuteMarinerCommand(ctx, cmd, config.Project{Name: cmd.Project}, repo, git.PullRequest{Number: event.PR}, c.actions.logger)
}
