package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/brennoo/mariner/internal/config"
	"github.com/brennoo/mariner/internal/git"
	"github.com/google/go-github/v59/github"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type MockGitClient struct {
	mock.Mock
}

func (m *MockGitClient) ClonePullRequest(ctx context.Context, repo git.Repo, pr git.PullRequest, path string) error {
	args := m.Called(ctx, repo, pr, path)
	return args.Error(0)
}

func (m *MockGitClient) GetModifiedFiles(ctx context.Context, repo git.Repo, pr git.PullRequest) ([]string, error) {
	args := m.Called(ctx, repo, pr)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]string), args.Error(1)
}

func (m *MockGitClient) CreateComment(ctx context.Context, repo git.Repo, pr git.PullRequest, body string) error {
	args := m.Called(ctx, repo, pr, body)
	return args.Error(0)
}

func (m *MockGitClient) HidePrevCommandComments(ctx context.Context, repo git.Repo, pr git.PullRequest, command, project string) error {
	for _, call := range m.ExpectedCalls {
		if call.Method == "HidePrevCommandComments" {
			args := m.Called(ctx, repo, pr, command, project)
			return args.Error(0)
		}
	}
	return nil
}

func (m *MockGitClient) MergePullRequest(ctx context.Context, repo git.Repo, pr git.PullRequest, msg, method string) error {
	args := m.Called(ctx, repo, pr, msg, method)
	return args.Error(0)
}

func (m *MockGitClient) GetPullRequest(ctx context.Context, repo git.Repo, number int) (git.PullRequest, error) {
	args := m.Called(ctx, repo, number)
	return args.Get(0).(git.PullRequest), args.Error(1)
}

func (m *MockGitClient) IsPullRequestMergeable(ctx context.Context, repo git.Repo, pr git.PullRequest) (*bool, error) {
	args := m.Called(ctx, repo, pr)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*bool), args.Error(1)
}

func (m *MockGitClient) IsPullRequestApproved(ctx context.Context, repo git.Repo, pr git.PullRequest) (bool, error) {
	args := m.Called(ctx, repo, pr)
	return args.Bool(0), args.Error(1)
}

func (m *MockGitClient) GetPermissionLevel(ctx context.Context, repo git.Repo, user git.User) (git.PermissionLevel, error) {
	args := m.Called(ctx, repo, user)
	return args.Get(0).(git.PermissionLevel), args.Error(1)
}

func (m *MockGitClient) SetCommitStatus(ctx context.Context, repo git.Repo, sha, contextStr, state, description, targetURL string) error {
	args := m.Called(ctx, repo, sha, contextStr, state, description, targetURL)
	return args.Error(0)
}

type MockLockManager struct {
	mock.Mock
}

func (m *MockLockManager) Lock(resource, owner string) error {
	args := m.Called(resource, owner)
	return args.Error(0)
}

func (m *MockLockManager) Unlock(resource string) error {
	args := m.Called(resource)
	return args.Error(0)
}

func (m *MockLockManager) UnlockByOwner(prefix, owner string) ([]string, error) {
	args := m.Called(prefix, owner)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]string), args.Error(1)
}

func (m *MockLockManager) GetLockOwner(resource string) (string, error) {
	args := m.Called(resource)
	return args.String(0), args.Error(1)
}

func (m *MockLockManager) Close() error {
	args := m.Called()
	return args.Error(0)
}

type MockHelmClient struct {
	mock.Mock
}

func (m *MockHelmClient) Diff(cwd, release, chart string, values []string, selector, namespace string) (string, error) {
	args := m.Called(cwd, release, chart, values, selector, namespace)
	return args.String(0), args.Error(1)
}

func (m *MockHelmClient) Upgrade(cwd, release, chart string, values []string, selector, namespace string) (string, error) {
	args := m.Called(cwd, release, chart, values, selector, namespace)
	return args.String(0), args.Error(1)
}

func (m *MockHelmClient) HelmfileDiff(cwd, path, selector, namespace string) (string, error) {
	args := m.Called(cwd, path, selector, namespace)
	return args.String(0), args.Error(1)
}

func (m *MockHelmClient) HelmfileSync(cwd, path, selector, namespace string) (string, error) {
	args := m.Called(cwd, path, selector, namespace)
	return args.String(0), args.Error(1)
}

func (m *MockHelmClient) HelmfileApply(cwd, path, selector, namespace string) (string, error) {
	args := m.Called(cwd, path, selector, namespace)
	return args.String(0), args.Error(1)
}

func TestParseMarinerCommand(t *testing.T) {
	tests := []struct {
		name        string
		commentBody string
		expected    *CommandDetails
		found       bool
	}{
		{
			name:        "valid diff command",
			commentBody: "mariner diff",
			expected: &CommandDetails{
				Command: "diff",
			},
			found: true,
		},
		{
			name:        "valid sync command with project",
			commentBody: "mariner sync -p myproject",
			expected: &CommandDetails{
				Command: "sync",
				Project: "myproject",
			},
			found: true,
		},
		{
			name:        "valid apply command with all flags",
			commentBody: "mariner apply -p myproject -n mynamespace -l app=test",
			expected: &CommandDetails{
				Command:   "apply",
				Project:   "myproject",
				Namespace: "mynamespace",
				Selector:  "app=test",
			},
			found: true,
		},
		{
			name:        "multiple selector flags are joined",
			commentBody: "mariner diff -l app=payments -l cluster=prod-eu",
			expected: &CommandDetails{
				Command:  "diff",
				Selector: "app=payments,cluster=prod-eu",
			},
			found: true,
		},
		{
			name:        "invalid command",
			commentBody: "mariner invalid",
			expected:    nil,
			found:       false,
		},
		{
			name:        "no mariner command",
			commentBody: "just a regular comment",
			expected:    nil,
			found:       false,
		},
		{
			name:        "empty comment",
			commentBody: "",
			expected:    nil,
			found:       false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, found := ParseMarinerCommand(tt.commentBody)
			assert.Equal(t, tt.found, found)
			if tt.expected != nil {
				assert.Equal(t, tt.expected, result)
			} else {
				assert.Nil(t, result)
			}
		})
	}
}

func TestParseCommandArgs(t *testing.T) {
	tests := []struct {
		name              string
		args              []string
		expectedProject   string
		expectedNamespace string
		expectedSelector  string
		expectError       bool
	}{
		{
			name:              "all flags",
			args:              []string{"-p", "project", "-n", "namespace", "-l", "selector"},
			expectedProject:   "project",
			expectedNamespace: "namespace",
			expectedSelector:  "selector",
			expectError:       false,
		},
		{
			name:              "only project",
			args:              []string{"-p", "project"},
			expectedProject:   "project",
			expectedNamespace: "",
			expectedSelector:  "",
			expectError:       false,
		},
		{
			name:              "only namespace",
			args:              []string{"-n", "namespace"},
			expectedProject:   "",
			expectedNamespace: "namespace",
			expectedSelector:  "",
			expectError:       false,
		},
		{
			name:              "only selector",
			args:              []string{"-l", "selector"},
			expectedProject:   "",
			expectedNamespace: "",
			expectedSelector:  "selector",
			expectError:       false,
		},
		{
			name:        "no flags",
			args:        []string{},
			expectError: false,
		},
		{
			name:        "incomplete project flag",
			args:        []string{"-p"},
			expectError: true,
		},
		{
			name:        "flag followed by another flag",
			args:        []string{"-p", "-n", "ns"},
			expectError: true,
		},
		{
			name:        "incomplete namespace flag",
			args:        []string{"-n"},
			expectError: true,
		},
		{
			name:        "incomplete selector flag",
			args:        []string{"-l"},
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parser := &CommandParser{}
			project, namespace, selectors, _, err := parser.ParseFlags(tt.args)

			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				selector := ""
				if len(selectors) > 0 {
					selector = selectors[0]
				}
				assert.Equal(t, tt.expectedProject, project)
				assert.Equal(t, tt.expectedNamespace, namespace)
				assert.Equal(t, tt.expectedSelector, selector)
			}
		})
	}
}

func TestWebhookServer_SignatureValidationAndMethods(t *testing.T) {
	ctx := context.Background()
	dispatcher := NewEventDispatcher(nil, nil)
	signingKey := "test-key-value"
	srv := NewWebhookServer(dispatcher, signingKey)

	// GET /webhook is rejected, but GET /healthz and /readyz return 200 OK
	getReq := httptest.NewRequestWithContext(ctx, http.MethodGet, "/webhook", nil)
	getRec := httptest.NewRecorder()
	srv.ServeHTTP(getRec, getReq)
	assert.Equal(t, http.StatusMethodNotAllowed, getRec.Code)

	healthReq := httptest.NewRequestWithContext(ctx, http.MethodGet, "/healthz", nil)
	healthRec := httptest.NewRecorder()
	srv.ServeHTTP(healthRec, healthReq)
	assert.Equal(t, http.StatusOK, healthRec.Code)

	// Invalid signature is rejected
	payload := []byte(`{"action":"closed"}`)
	badReq := httptest.NewRequestWithContext(ctx, http.MethodPost, "/webhook", bytes.NewReader(payload))
	badReq.Header.Set("Content-Type", "application/json")
	badReq.Header.Set("X-GitHub-Event", "pull_request")
	badReq.Header.Set("X-Hub-Signature-256", "sha256=deadbeef")
	badRec := httptest.NewRecorder()
	srv.ServeHTTP(badRec, badReq)
	assert.Equal(t, http.StatusUnauthorized, badRec.Code)

	// Valid HMAC-SHA256 signature is accepted
	mac := hmac.New(sha256.New, []byte(signingKey))
	mac.Write(payload)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	goodReq := httptest.NewRequestWithContext(ctx, http.MethodPost, "/webhook", bytes.NewReader(payload))
	goodReq.Header.Set("Content-Type", "application/json")
	goodReq.Header.Set("X-GitHub-Event", "pull_request")
	goodReq.Header.Set("X-Hub-Signature-256", sig)
	goodRec := httptest.NewRecorder()
	srv.ServeHTTP(goodRec, goodReq)
	assert.Equal(t, http.StatusAccepted, goodRec.Code)
	srv.Wait()

	// Empty secret fails closed
	emptySecretSrv := NewWebhookServer(dispatcher, "")
	unauthReq := httptest.NewRequestWithContext(ctx, http.MethodPost, "/webhook", bytes.NewReader(payload))
	unauthReq.Header.Set("X-GitHub-Event", "pull_request")
	unauthRec := httptest.NewRecorder()
	emptySecretSrv.ServeHTTP(unauthRec, unauthReq)
	assert.Equal(t, http.StatusUnauthorized, unauthRec.Code)
}

func TestExecutor_ApplyDoesNotAutoMergeOnFailure(t *testing.T) {
	gitClient := new(MockGitClient)
	locker := new(MockLockManager)
	helmClient := new(MockHelmClient)

	cfg := &config.Config{
		DefaultRequire: []string{"approved"},
		AutoMerge:      true,
		MergeMethod:    "squash",
	}
	actions := NewActions(cfg, gitClient, locker, newSilentLogger())
	actions.helmClient = helmClient
	executor := NewMarinerCommandExecutor(cfg, gitClient, locker, newSilentLogger())
	executor.actions = actions

	cloneDir := t.TempDir()
	repoYAML := `
projects:
  - name: my-app
    chart: stable/nginx
    values:
      - values.yaml
`
	require.NoError(t, os.WriteFile(filepath.Join(cloneDir, "mariner.yaml"), []byte(repoYAML), 0o600))

	repo := git.Repo{Owner: "org", Name: "repo"}
	pr := git.PullRequest{Number: 7, SHA: "abcdef1234567", Branch: "feat"}

	locker.On("GetLockOwner", "org/repo/my-app").Return("7", nil)
	gitClient.On("IsPullRequestApproved", mock.Anything, repo, pr).Return(false, nil)
	gitClient.On("CreateComment", mock.Anything, repo, pr, mock.MatchedBy(func(body string) bool {
		return bytes.Contains([]byte(body), []byte("PR Constraints Not Met"))
	})).Return(nil)
	gitClient.On("SetCommitStatus", mock.Anything, repo, pr.SHA, "mariner/apply/my-app", "failure", "PR constraints not met", "").Return(nil)

	ctx := WithClonePath(context.Background(), cloneDir)
	err := executor.Execute(ctx, &EventData{Repo: repo, PR: pr}, &CommandDetails{
		Command: "apply",
		Project: "my-app",
	})
	require.Error(t, err)
	locker.AssertNotCalled(t, "Unlock", mock.Anything)
	gitClient.AssertNotCalled(t, "MergePullRequest", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	gitClient.AssertExpectations(t)
	locker.AssertExpectations(t)
}

func TestExecutor_ApplySuccessReleasesLockAndAutoMerges(t *testing.T) {
	gitClient := new(MockGitClient)
	locker := new(MockLockManager)
	helmClient := new(MockHelmClient)

	cfg := &config.Config{
		DefaultRequire: []string{"approved"},
		AutoMerge:      true,
		MergeMethod:    "squash",
	}
	actions := NewActions(cfg, gitClient, locker, newSilentLogger())
	actions.helmClient = helmClient
	executor := NewMarinerCommandExecutor(cfg, gitClient, locker, newSilentLogger())
	executor.actions = actions

	cloneDir := t.TempDir()
	repoYAML := `
projects:
  - name: my-app
    chart: stable/nginx
    values:
      - values.yaml
`
	require.NoError(t, os.WriteFile(filepath.Join(cloneDir, "mariner.yaml"), []byte(repoYAML), 0o600))

	repo := git.Repo{Owner: "org", Name: "repo"}
	pr := git.PullRequest{Number: 7, SHA: "abcdef1234567", Branch: "feat"}

	locker.On("GetLockOwner", "org/repo/my-app").Return("7", nil)
	gitClient.On("IsPullRequestApproved", mock.Anything, repo, pr).Return(true, nil)
	gitClient.On("SetCommitStatus", mock.Anything, repo, pr.SHA, "mariner/apply/my-app", "pending", mock.Anything, "").Return(nil)
	helmClient.On("Upgrade", cloneDir, "my-app", "stable/nginx", []string{"values.yaml"}, "", "prod").Return("Release upgraded", nil)
	gitClient.On("CreateComment", mock.Anything, repo, pr, mock.MatchedBy(func(body string) bool {
		return bytes.Contains([]byte(body), []byte("Release upgraded"))
	})).Return(nil)
	gitClient.On("SetCommitStatus", mock.Anything, repo, pr.SHA, "mariner/apply/my-app", "success", mock.Anything, "").Return(nil)
	locker.On("Unlock", "org/repo/my-app").Return(nil)
	gitClient.On("MergePullRequest", mock.Anything, repo, pr, mock.Anything, "squash").Return(nil)

	ctx := WithClonePath(context.Background(), cloneDir)
	err := executor.Execute(ctx, &EventData{Repo: repo, PR: pr}, &CommandDetails{
		Command:   "apply",
		Project:   "my-app",
		Namespace: "prod",
	})
	require.NoError(t, err)
	gitClient.AssertExpectations(t)
	locker.AssertExpectations(t)
	helmClient.AssertExpectations(t)
}

func TestPullRequestProcessor_SynchronizeAndClosed(t *testing.T) {
	gitClient := new(MockGitClient)
	locker := new(MockLockManager)
	helmClient := new(MockHelmClient)

	cfg := &config.Config{}
	actions := NewActions(cfg, gitClient, locker, newSilentLogger())
	actions.helmClient = helmClient
	processor := NewPullRequestProcessor(actions)

	repo := git.Repo{Owner: "org", Name: "repo", URL: "https://github.com/org/repo"}
	pr := git.PullRequest{Number: 12, Branch: "main", SHA: "1234567890", Author: "dev", CloneURL: "https://github.com/org/repo.git"}

	gitClient.On("ClonePullRequest", mock.Anything, repo, pr, mock.AnythingOfType("string")).
		Run(func(args mock.Arguments) {
			clonePath := args.String(3)
			repoYAML := `
projects:
  - name: app1
    chart: stable/nginx
    values:
      - values/app1.yaml
    autodiff:
      enabled: true
`
			_ = os.WriteFile(filepath.Join(clonePath, "mariner.yaml"), []byte(repoYAML), 0o600)
		}).Return(nil)
	gitClient.On("GetModifiedFiles", mock.Anything, repo, pr).Return([]string{"values/app1.yaml"}, nil)
	locker.On("GetLockOwner", "org/repo/app1").Return("", nil)
	locker.On("Lock", "org/repo/app1", "12").Return(nil)
	gitClient.On("SetCommitStatus", mock.Anything, repo, pr.SHA, "mariner/diff/app1", "pending", mock.Anything, "").Return(nil)
	helmClient.On("Diff", mock.AnythingOfType("string"), "app1", "stable/nginx", []string{"values/app1.yaml"}, "", "").Return("+change", nil)
	gitClient.On("CreateComment", mock.Anything, repo, pr, mock.MatchedBy(func(body string) bool {
		return bytes.Contains([]byte(body), []byte("+change"))
	})).Return(nil)
	gitClient.On("SetCommitStatus", mock.Anything, repo, pr.SHA, "mariner/diff/app1", "success", mock.Anything, "").Return(nil)

	syncEvent := &github.PullRequestEvent{
		Action:       github.String("synchronize"),
		Number:       github.Int(12),
		Installation: &github.Installation{ID: github.Int64(99)},
		Repo: &github.Repository{
			Name:    github.String("repo"),
			HTMLURL: github.String("https://github.com/org/repo"),
			Owner:   &github.User{Login: github.String("org")},
		},
		PullRequest: &github.PullRequest{
			User: &github.User{Login: github.String("dev")},
			Head: &github.PullRequestBranch{
				Ref:  github.String("main"),
				SHA:  github.String("1234567890"),
				Repo: &github.Repository{CloneURL: github.String("https://github.com/org/repo.git")},
			},
		},
	}
	processor.Process(syncEvent)
	locker.AssertNotCalled(t, "Unlock", "org/repo/app1")

	// Closed event cleans up locks without cloning
	locker.On("UnlockByOwner", "org/repo/", "12").Return([]string{"app1"}, nil)
	gitClient.On("CreateComment", mock.Anything, repo, pr, "### 🔓 Mariner `unlock`\n\n- ✅ **Unlocked**: `app1`").Return(nil)

	closedEvent := *syncEvent
	closedEvent.Action = github.String("closed")
	processor.Process(&closedEvent)

	gitClient.AssertExpectations(t)
	locker.AssertExpectations(t)
	helmClient.AssertExpectations(t)
}

func TestDispatcher_IgnoresNonPRIssueComment(t *testing.T) {
	gitClient := new(MockGitClient)
	actions := NewActions(&config.Config{}, gitClient, nil, newSilentLogger())
	calledPerm := false
	commentProc := NewCommentProcessor(actions, func(ctx context.Context, repo, user string) (string, error) {
		calledPerm = true
		return "write", errors.New("should not be called")
	})
	dispatcher := NewEventDispatcher(nil, commentProc)

	issueEvent := github.IssueCommentEvent{
		Action:       github.String("created"),
		Installation: &github.Installation{ID: github.Int64(1)},
		Issue: &github.Issue{
			Number:  github.Int(5),
			HTMLURL: github.String("https://github.com/org/repo/issues/5"),
		},
		Comment: &github.IssueComment{
			Body: github.String("mariner diff"),
			User: &github.User{Login: github.String("alice")},
		},
		Repo: &github.Repository{FullName: github.String("org/repo")},
	}
	body, err := json.Marshal(issueEvent)
	require.NoError(t, err)

	dispatcher.Dispatch("issue_comment", body)
	assert.False(t, calledPerm, "regular issue comment should be ignored")

	// pull_request event without installation ID is ignored
	prProc := NewPullRequestProcessor(actions)
	dispatcherWithPR := NewEventDispatcher(prProc, commentProc)
	prEventNoInstall := github.PullRequestEvent{
		Action: github.String("opened"),
		Number: github.Int(1),
	}
	prBody, err := json.Marshal(prEventNoInstall)
	require.NoError(t, err)
	dispatcherWithPR.Dispatch("pull_request", prBody)
	gitClient.AssertNotCalled(t, "ClonePullRequest", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestExecutor_CommandFailureIncludesOutputAndError(t *testing.T) {
	gitClient := new(MockGitClient)
	locker := new(MockLockManager)
	helmClient := new(MockHelmClient)

	cfg := &config.Config{}
	actions := NewActions(cfg, gitClient, locker, newSilentLogger())
	actions.helmClient = helmClient
	executor := NewMarinerCommandExecutor(cfg, gitClient, locker, newSilentLogger())
	executor.actions = actions

	cloneDir := t.TempDir()
	repoYAML := `
projects:
  - name: my-app
    chart: stable/nginx
    values:
      - values.yaml
`
	require.NoError(t, os.WriteFile(filepath.Join(cloneDir, "mariner.yaml"), []byte(repoYAML), 0o600))

	repo := git.Repo{Owner: "org", Name: "repo"}
	pr := git.PullRequest{Number: 9, SHA: "abcdef1234567", Branch: "feat"}

	locker.On("GetLockOwner", "org/repo/my-app").Return("9", nil)
	gitClient.On("SetCommitStatus", mock.Anything, repo, pr.SHA, "mariner/diff/my-app", "pending", mock.Anything, "").Return(nil)
	helmClient.On("Diff", cloneDir, "my-app", "stable/nginx", []string{"values.yaml"}, "", "").
		Return("comparing release=my-app", errors.New("helm diff exited with status 2"))
	gitClient.On("CreateComment", mock.Anything, repo, pr, mock.MatchedBy(func(body string) bool {
		return bytes.Contains([]byte(body), []byte("comparing release=my-app")) &&
			bytes.Contains([]byte(body), []byte("helm diff exited with status 2"))
	})).Return(nil)
	gitClient.On("SetCommitStatus", mock.Anything, repo, pr.SHA, "mariner/diff/my-app", "failure", mock.Anything, "").Return(nil)

	ctx := WithClonePath(context.Background(), cloneDir)
	err := executor.Execute(ctx, &EventData{Repo: repo, PR: pr}, &CommandDetails{
		Command: "diff",
		Project: "my-app",
	})
	require.Error(t, err)
	gitClient.AssertExpectations(t)
	locker.AssertExpectations(t)
	helmClient.AssertExpectations(t)
}

func TestExecutor_HelmfileProjectSelectorAndCommentSelector(t *testing.T) {
	gitClient := new(MockGitClient)
	locker := new(MockLockManager)
	helmClient := new(MockHelmClient)

	cfg := &config.Config{}
	actions := NewActions(cfg, gitClient, locker, newSilentLogger())
	actions.helmClient = helmClient
	executor := NewMarinerCommandExecutor(cfg, gitClient, locker, newSilentLogger())
	executor.actions = actions

	cloneDir := t.TempDir()
	repoYAML := `
projects:
  - name: payments
    helmfile: helmfiles/main.yaml.gotmpl
    selector: app=payments
  - name: billing
    helmfile: helmfiles/main.yaml.gotmpl
    selector: app=billing
`
	require.NoError(t, os.WriteFile(filepath.Join(cloneDir, "mariner.yaml"), []byte(repoYAML), 0o600))

	repo := git.Repo{Owner: "acme", Name: "k8s-deployments"}
	pr := git.PullRequest{Number: 15, SHA: "abcdef1234567", Branch: "feat/mariner"}

	gitClient.On("GetModifiedFiles", mock.Anything, repo, pr).Return([]string(nil), nil)
	locker.On("GetLockOwner", "acme/k8s-deployments/payments").Return("", nil)
	locker.On("Lock", "acme/k8s-deployments/payments", "15").Return(nil)
	gitClient.On("SetCommitStatus", mock.Anything, repo, pr.SHA, "mariner/diff/payments", "pending", mock.Anything, "").Return(nil)
	helmClient.On(
		"HelmfileDiff",
		cloneDir,
		filepath.Join(cloneDir, "helmfiles/main.yaml.gotmpl"),
		"app=payments,cluster=prod-eu",
		"",
	).Return("+payments diff", nil)
	gitClient.On("CreateComment", mock.Anything, repo, pr, mock.MatchedBy(func(body string) bool {
		return bytes.Contains([]byte(body), []byte("+payments diff"))
	})).Return(nil)
	gitClient.On("SetCommitStatus", mock.Anything, repo, pr.SHA, "mariner/diff/payments", "success", mock.Anything, "").Return(nil)

	ctx := WithClonePath(t.Context(), cloneDir)
	err := executor.Execute(ctx, &EventData{Repo: repo, PR: pr}, &CommandDetails{
		Command:  "diff",
		Selector: "app=payments,cluster=prod-eu",
	})
	require.NoError(t, err)

	// Explicit -p project with additional -l selector combines both selectors
	locker.On("GetLockOwner", "acme/k8s-deployments/payments").Return("15", nil)
	err = executor.Execute(ctx, &EventData{Repo: repo, PR: pr}, &CommandDetails{
		Command:  "diff",
		Project:  "payments",
		Selector: "cluster=prod-eu",
	})
	require.NoError(t, err)

	// Unmatched -l selector without -p does not fall back to running all scoped helmfile projects
	err = executor.Execute(ctx, &EventData{Repo: repo, PR: pr}, &CommandDetails{
		Command:  "diff",
		Selector: "app=nonexistent",
	})
	require.NoError(t, err)
	locker.AssertNotCalled(t, "GetLockOwner", "acme/k8s-deployments/billing")

	gitClient.AssertExpectations(t)
	locker.AssertExpectations(t)
	helmClient.AssertExpectations(t)
}
