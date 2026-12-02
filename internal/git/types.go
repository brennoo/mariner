package git

import "context"

type contextKey string

const (
	InstallationIDKey contextKey = "installationID"
)

// Repo represents a VCS repository.
type Repo struct {
	Owner string
	Name  string
	URL   string
}

// PullRequest represents a VCS pull/merge request.
type PullRequest struct {
	Number    int
	Branch    string
	SHA       string
	Author    string
	CloneURL  string
	Mergeable *bool
	Approved  bool
}

// User represents a VCS user.
type User struct {
	Login string
}

// PermissionLevel describes the level of access a user has on a repository.
type PermissionLevel string

const (
	PermissionNone     PermissionLevel = "none"
	PermissionRead     PermissionLevel = "read"
	PermissionWrite    PermissionLevel = "write"
	PermissionAdmin    PermissionLevel = "admin"
	PermissionMaintain PermissionLevel = "maintain"
)

func WithInstallationID(ctx context.Context, installationID int64) context.Context {
	return context.WithValue(ctx, InstallationIDKey, installationID)
}

func GetInstallationID(ctx context.Context) (int64, bool) {
	id, ok := ctx.Value(InstallationIDKey).(int64)
	return id, ok
}

func NewRepo(owner, name, url string) Repo {
	return Repo{
		Owner: owner,
		Name:  name,
		URL:   url,
	}
}

func NewPullRequest(number int, branch, sha, author, cloneURL string) PullRequest {
	return PullRequest{
		Number:   number,
		Branch:   branch,
		SHA:      sha,
		Author:   author,
		CloneURL: cloneURL,
	}
}
