package github

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/brennoo/mariner/internal/git"
	"github.com/brennoo/mariner/internal/git/common"
	"github.com/google/go-github/v59/github"
)

// MaxCommentLength is the maximum number of characters allowed in a single GitHub comment.
const MaxCommentLength = 65536

// GitHubClient implements git.Client for GitHub.
type GitHubClient struct {
	client                *github.Client
	graphqlURL            string
	appID                 int64
	InstallationID        int64
	MaxCommentsPerCommand int
	privateKeyPath        string
	privateKey            []byte
}

// NewClient creates a new GitHub App client and validates its private key file.
func NewClient(appID int64, privateKeyPath string) (*GitHubClient, error) {
	if privateKeyPath == "" {
		return nil, errors.New("private key path is required")
	}

	key, err := os.ReadFile(filepath.Clean(privateKeyPath)) // #nosec G304 -- configured private key path
	if err != nil {
		return nil, fmt.Errorf("failed to read private key file: %w", err)
	}

	return &GitHubClient{
		graphqlURL:     "https://api.github.com/graphql",
		appID:          appID,
		privateKeyPath: privateKeyPath,
		privateKey:     key,
	}, nil
}

// ClonePullRequest clones a pull request branch to path using an installation token.
func (g *GitHubClient) ClonePullRequest(ctx context.Context, repo git.Repo, pr git.PullRequest, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("failed to create parent directory for clone: %w", err)
	}

	installationID, err := g.resolveInstallationID(ctx)
	if err != nil {
		return err
	}

	instTr, err := ghinstallation.New(http.DefaultTransport, g.appID, installationID, g.privateKey)
	if err != nil {
		return fmt.Errorf("failed to create installation transport: %w", err)
	}
	token, err := instTr.Token(ctx)
	if err != nil {
		return fmt.Errorf("failed to get installation token: %w", err)
	}

	cloneURL := cmp.Or(pr.CloneURL, fmt.Sprintf("https://github.com/%s/%s.git", repo.Owner, repo.Name))
	authURL := strings.Replace(cloneURL, "https://", fmt.Sprintf("https://x-access-token:%s@", token), 1)

	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	redact := func(s string) string {
		if token == "" {
			return s
		}
		return strings.ReplaceAll(s, token, "***")
	}

	var outBuf, errBuf strings.Builder
	cloneArgs := []string{"clone", "--depth", "1"}
	if pr.Branch != "" {
		cloneArgs = append(cloneArgs, "--branch", pr.Branch, "--single-branch")
	}
	cloneArgs = append(cloneArgs, authURL, path)
	cmd := exec.CommandContext(ctx, "git", cloneArgs...) // #nosec G204 -- controlled git clone args
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	cmd.Dir = os.TempDir()
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to clone repository: %w\nstdout: %s\nstderr: %s",
			err, redact(outBuf.String()), redact(errBuf.String()))
	}

	return nil
}

// GetPullRequest fetches pull request metadata from GitHub.
func (g *GitHubClient) GetPullRequest(ctx context.Context, repo git.Repo, number int) (git.PullRequest, error) {
	client, err := g.getAuthenticatedClient(ctx)
	if err != nil {
		return git.PullRequest{}, err
	}
	pr, _, err := client.PullRequests.Get(ctx, repo.Owner, repo.Name, number)
	if err != nil {
		return git.PullRequest{}, fmt.Errorf("failed to get pull request %d: %w", number, err)
	}

	return git.PullRequest{
		Number:    pr.GetNumber(),
		Branch:    pr.GetHead().GetRef(),
		SHA:       pr.GetHead().GetSHA(),
		Author:    pr.GetUser().GetLogin(),
		CloneURL:  pr.GetHead().GetRepo().GetCloneURL(),
		Mergeable: pr.Mergeable,
	}, nil
}

// GetModifiedFiles returns all file paths modified in the pull request across all pages.
func (g *GitHubClient) GetModifiedFiles(ctx context.Context, repo git.Repo, pr git.PullRequest) ([]string, error) {
	client, err := g.getAuthenticatedClient(ctx)
	if err != nil {
		return nil, err
	}

	opts := &github.ListOptions{PerPage: 100}
	var modifiedFiles []string
	for {
		files, resp, err := client.PullRequests.ListFiles(ctx, repo.Owner, repo.Name, pr.Number, opts)
		if err != nil {
			return nil, fmt.Errorf("failed to list files for pull request %d: %w", pr.Number, err)
		}
		for _, file := range files {
			if name := file.GetFilename(); name != "" {
				modifiedFiles = append(modifiedFiles, name)
			}
			if file.GetStatus() == "renamed" && file.GetPreviousFilename() != "" {
				modifiedFiles = append(modifiedFiles, file.GetPreviousFilename())
			}
		}
		if resp == nil || resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}
	return modifiedFiles, nil
}

// CreateComment posts a comment on the pull request, splitting it into multiple comments if it exceeds GitHub's 65,536-char limit.
func (g *GitHubClient) CreateComment(ctx context.Context, repo git.Repo, pr git.PullRequest, body string) error {
	client, err := g.getAuthenticatedClient(ctx)
	if err != nil {
		return err
	}

	comments := common.SplitComment(body, MaxCommentLength, g.MaxCommentsPerCommand, "")
	for _, chunk := range comments {
		chunkCopy := chunk
		_, _, err = client.Issues.CreateComment(ctx, repo.Owner, repo.Name, pr.Number, &github.IssueComment{
			Body: &chunkCopy,
		})
		if err != nil {
			return fmt.Errorf("failed to create comment on pull request %d: %w", pr.Number, err)
		}
	}
	return nil
}

// HidePrevCommandComments minimizes previous Mariner comments on the PR matching command and project as OUTDATED.
func (g *GitHubClient) HidePrevCommandComments(ctx context.Context, repo git.Repo, pr git.PullRequest, command, project string) error {
	client, err := g.getAuthenticatedClient(ctx)
	if err != nil {
		return err
	}

	opts := &github.IssueListCommentsOptions{
		Sort:        github.String("created"),
		Direction:   github.String("asc"),
		ListOptions: github.ListOptions{PerPage: 100},
	}

	var allComments []*github.IssueComment
	for {
		comments, resp, err := client.Issues.ListComments(ctx, repo.Owner, repo.Name, pr.Number, opts)
		if err != nil {
			return fmt.Errorf("failed to list comments on pull request %d: %w", pr.Number, err)
		}
		allComments = append(allComments, comments...)
		if resp == nil || resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}

	for _, comment := range allComments {
		if !common.MatchesCommentMarker(comment.GetBody(), command, project) {
			continue
		}
		nodeID := comment.GetNodeID()
		if nodeID == "" {
			continue
		}
		if err := g.minimizeComment(ctx, client.Client(), nodeID); err != nil {
			return fmt.Errorf("failed to minimize comment %s: %w", nodeID, err)
		}
	}
	return nil
}

func (g *GitHubClient) minimizeComment(ctx context.Context, httpClient *http.Client, nodeID string) error {
	const query = `mutation($input: MinimizeCommentInput!) {
		minimizeComment(input: $input) {
			minimizedComment { isMinimized }
		}
	}`
	payload := map[string]any{
		"query": query,
		"variables": map[string]any{
			"input": map[string]any{
				"subjectId":  nodeID,
				"classifier": "OUTDATED",
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal graphql request: %w", err)
	}

	endpoint := cmp.Or(g.graphqlURL, "https://api.github.com/graphql")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("failed to create graphql request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("graphql request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("graphql minimizeComment returned status %d", resp.StatusCode)
	}
	return nil
}

// IsPullRequestMergeable checks whether the pull request is mergeable.
// Returns nil if GitHub is still calculating mergeability.
func (g *GitHubClient) IsPullRequestMergeable(ctx context.Context, repo git.Repo, pr git.PullRequest) (*bool, error) {
	client, err := g.getAuthenticatedClient(ctx)
	if err != nil {
		return nil, err
	}
	ghPR, _, err := client.PullRequests.Get(ctx, repo.Owner, repo.Name, pr.Number)
	if err != nil {
		return nil, fmt.Errorf("failed to get pull request %d: %w", pr.Number, err)
	}
	if ghPR.Mergeable == nil {
		return nil, nil
	}
	mergeable := ghPR.GetMergeable()
	return &mergeable, nil
}

// IsPullRequestApproved checks if the pull request has at least one active approval
// and no active changes-requested reviews.
func (g *GitHubClient) IsPullRequestApproved(ctx context.Context, repo git.Repo, pr git.PullRequest) (bool, error) {
	client, err := g.getAuthenticatedClient(ctx)
	if err != nil {
		return false, err
	}

	opts := &github.ListOptions{PerPage: 100}
	latestReviewByUser := make(map[string]*github.PullRequestReview)

	for {
		reviews, resp, err := client.PullRequests.ListReviews(ctx, repo.Owner, repo.Name, pr.Number, opts)
		if err != nil {
			return false, fmt.Errorf("failed to list reviews for pull request %d: %w", pr.Number, err)
		}
		for _, review := range reviews {
			recordEffectiveReview(latestReviewByUser, review)
		}
		if resp == nil || resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}

	approvedCount := 0
	for _, review := range latestReviewByUser {
		switch review.GetState() {
		case "CHANGES_REQUESTED":
			return false, nil
		case "APPROVED":
			approvedCount++
		}
	}
	return approvedCount > 0, nil
}

func recordEffectiveReview(latest map[string]*github.PullRequestReview, review *github.PullRequestReview) {
	user := review.GetUser().GetLogin()
	if user == "" {
		return
	}
	switch review.GetState() {
	case "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
		if existing, seen := latest[user]; seen {
			if !review.GetSubmittedAt().Time.IsZero() && !existing.GetSubmittedAt().Time.IsZero() &&
				review.GetSubmittedAt().Before(existing.GetSubmittedAt().Time) {
				return
			}
		}
		latest[user] = review
	}
}

// GetPermissionLevel retrieves a user's repository permission level.
func (g *GitHubClient) GetPermissionLevel(ctx context.Context, repo git.Repo, user git.User) (git.PermissionLevel, error) {
	client, err := g.getAuthenticatedClient(ctx)
	if err != nil {
		return git.PermissionNone, err
	}
	perms, resp, err := client.Repositories.GetPermissionLevel(ctx, repo.Owner, repo.Name, user.Login)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			return git.PermissionNone, nil
		}
		return git.PermissionNone, fmt.Errorf("failed to get permission level for user %s: %w", user.Login, err)
	}
	switch perms.GetPermission() {
	case "admin":
		return git.PermissionAdmin, nil
	case "write":
		return git.PermissionWrite, nil
	case "maintain":
		return git.PermissionMaintain, nil
	case "read":
		return git.PermissionRead, nil
	default:
		return git.PermissionNone, nil
	}
}

// SetCommitStatus creates a commit status on the specified SHA.
func (g *GitHubClient) SetCommitStatus(ctx context.Context, repo git.Repo, sha, contextStr, state, description, targetURL string) error {
	client, err := g.getAuthenticatedClient(ctx)
	if err != nil {
		return err
	}
	status := &github.RepoStatus{
		State:       &state,
		Context:     &contextStr,
		Description: &description,
	}
	if targetURL != "" {
		status.TargetURL = &targetURL
	}
	_, _, err = client.Repositories.CreateStatus(ctx, repo.Owner, repo.Name, sha, status)
	if err != nil {
		return fmt.Errorf("failed to set commit status for %s: %w", sha, err)
	}
	return nil
}

// MergePullRequest merges the pull request using the given commit message and merge method (merge, squash, or rebase).
func (g *GitHubClient) MergePullRequest(ctx context.Context, repo git.Repo, pr git.PullRequest, message, method string) error {
	client, err := g.getAuthenticatedClient(ctx)
	if err != nil {
		return err
	}
	opts := &github.PullRequestOptions{
		MergeMethod: cmp.Or(method, "merge"),
	}
	_, _, err = client.PullRequests.Merge(ctx, repo.Owner, repo.Name, pr.Number, message, opts)
	if err != nil {
		return fmt.Errorf("failed to merge pull request %d: %w", pr.Number, err)
	}
	return nil
}

func (g *GitHubClient) resolveInstallationID(ctx context.Context) (int64, error) {
	installationID := g.InstallationID
	if ctxID, ok := git.GetInstallationID(ctx); ok && ctxID != 0 {
		installationID = ctxID
	}
	if installationID == 0 {
		return 0, errors.New("installation ID is required")
	}
	return installationID, nil
}

func (g *GitHubClient) getAuthenticatedClient(ctx context.Context) (*github.Client, error) {
	if g.client != nil {
		return g.client, nil
	}
	installationID, err := g.resolveInstallationID(ctx)
	if err != nil {
		return nil, err
	}
	instTr, err := ghinstallation.New(http.DefaultTransport, g.appID, installationID, g.privateKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create installation transport: %w", err)
	}
	return github.NewClient(&http.Client{Transport: instTr}), nil
}
