package git

import (
	"context"
)

// Client defines the VCS-agnostic interface for repository and pull request operations.
type Client interface {
	ClonePullRequest(ctx context.Context, repo Repo, pr PullRequest, path string) error
	GetPullRequest(ctx context.Context, repo Repo, number int) (PullRequest, error)
	GetModifiedFiles(ctx context.Context, repo Repo, pr PullRequest) ([]string, error)
	CreateComment(ctx context.Context, repo Repo, pr PullRequest, body string) error
	HidePrevCommandComments(ctx context.Context, repo Repo, pr PullRequest, command, project string) error
	IsPullRequestMergeable(ctx context.Context, repo Repo, pr PullRequest) (*bool, error)
	IsPullRequestApproved(ctx context.Context, repo Repo, pr PullRequest) (bool, error)
	GetPermissionLevel(ctx context.Context, repo Repo, user User) (PermissionLevel, error)
	SetCommitStatus(ctx context.Context, repo Repo, sha, contextStr, state, description, targetURL string) error
	MergePullRequest(ctx context.Context, repo Repo, pr PullRequest, message, method string) error
}
