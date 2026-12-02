package webhook

import (
	"context"
	"testing"

	"github.com/brennoo/mariner/internal/config"
	"github.com/brennoo/mariner/internal/git"
	"github.com/brennoo/mariner/internal/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func newSilentLogger() *logging.Logger {
	return logging.NewLogger("disabled", logging.LogFormatJSON)
}

func TestConstraintChecker_Mergeable(t *testing.T) {
	gitClient := new(MockGitClient)
	cfg := &config.Config{DefaultRequire: []string{"mergeable"}}
	a := NewActions(cfg, gitClient, nil, newSilentLogger())
	pr := git.PullRequest{Number: 1}
	repo := git.Repo{Owner: "o", Name: "r"}
	mergeable := true
	gitClient.On("IsPullRequestMergeable", mock.Anything, repo, pr).Return(&mergeable, nil)

	err := a.checkConstraints(context.Background(), config.Project{}, repo, pr)
	assert.NoError(t, err)
}

func TestConstraintChecker_NotMergeable(t *testing.T) {
	gitClient := new(MockGitClient)
	cfg := &config.Config{DefaultRequire: []string{"mergeable"}}
	a := NewActions(cfg, gitClient, nil, newSilentLogger())
	pr := git.PullRequest{Number: 1}
	repo := git.Repo{Owner: "o", Name: "r"}
	mergeable := false
	gitClient.On("IsPullRequestMergeable", mock.Anything, repo, pr).Return(&mergeable, nil)

	err := a.checkConstraints(context.Background(), config.Project{}, repo, pr)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "not mergeable")
}

func TestConstraintChecker_NilMergeable(t *testing.T) {
	gitClient := new(MockGitClient)
	cfg := &config.Config{DefaultRequire: []string{"mergeable"}}
	a := NewActions(cfg, gitClient, nil, newSilentLogger())
	pr := git.PullRequest{Number: 1}
	repo := git.Repo{Owner: "o", Name: "r"}
	var mergeable *bool
	gitClient.On("IsPullRequestMergeable", mock.Anything, repo, pr).Return(mergeable, nil)

	err := a.checkConstraints(context.Background(), config.Project{}, repo, pr)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "not mergeable")
}

func TestConstraintChecker_Approved(t *testing.T) {
	gitClient := new(MockGitClient)
	cfg := &config.Config{DefaultRequire: []string{"approved"}}
	a := NewActions(cfg, gitClient, nil, newSilentLogger())
	pr := git.PullRequest{Number: 1}
	repo := git.Repo{Owner: "o", Name: "r"}
	gitClient.On("IsPullRequestApproved", mock.Anything, repo, pr).Return(true, nil)

	err := a.checkConstraints(context.Background(), config.Project{}, repo, pr)
	assert.NoError(t, err)
}

func TestConstraintChecker_NotApproved(t *testing.T) {
	gitClient := new(MockGitClient)
	cfg := &config.Config{DefaultRequire: []string{"approved"}}
	a := NewActions(cfg, gitClient, nil, newSilentLogger())
	pr := git.PullRequest{Number: 1}
	repo := git.Repo{Owner: "o", Name: "r"}
	gitClient.On("IsPullRequestApproved", mock.Anything, repo, pr).Return(false, nil)

	err := a.checkConstraints(context.Background(), config.Project{}, repo, pr)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "PR Constraints Not Met")
	assert.Contains(t, err.Error(), "- ❌ **Approved**: PR does not have required approvals")
}

func TestConstraintChecker_UnknownConstraint(t *testing.T) {
	gitClient := new(MockGitClient)
	cfg := &config.Config{DefaultRequire: []string{"unknown"}}
	a := NewActions(cfg, gitClient, nil, newSilentLogger())
	pr := git.PullRequest{Number: 1}
	repo := git.Repo{Owner: "o", Name: "r"}

	err := a.checkConstraints(context.Background(), config.Project{}, repo, pr)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "Unknown constraint")
}

func TestCleanupProjectLocks_WithoutConfigUsesUnlockByOwner(t *testing.T) {
	gitClient := new(MockGitClient)
	locker := new(MockLockManager)
	a := NewActions(&config.Config{}, gitClient, locker, newSilentLogger())
	repo := git.Repo{Owner: "owner", Name: "repo"}

	locker.On("UnlockByOwner", "owner/repo/", "42").Return([]string{"app1", "app2"}, nil)

	results := a.CleanupProjectLocks(repo, nil, 42, newSilentLogger())
	assert.Equal(t, "### 🔓 Mariner `unlock`\n\n- ✅ **Unlocked**: `app1`, `app2`", results.FormatSummary())
	locker.AssertExpectations(t)
}

func TestIsProjectAffected_RecursiveGlobsAndSelector(t *testing.T) {
	project := config.Project{
		Name:     "payments",
		Helmfile: "helmfiles/main.yaml.gotmpl",
		Selector: "app=payments",
		Autodiff: &config.Autodiff{
			Enabled: true,
			WhenModified: []string{
				"helmfiles/apps/payments.yaml.gotmpl",
				"chart-values/payments/**",
			},
		},
	}

	assert.True(t, isProjectAffected(project, []string{"chart-values/payments/common.yaml"}))
	assert.True(t, isProjectAffected(project, []string{"chart-values/payments/prod-eu/values.yaml"}))
	assert.True(t, isProjectAffected(project, []string{"chart-values/payments/prod/eu/cluster-1/values.yaml"}))
	assert.True(t, isProjectAffected(project, []string{"helmfiles/apps/payments.yaml.gotmpl"}))
	assert.False(t, isProjectAffected(project, []string{"chart-values/billing/prod-eu/values.yaml"}))
	assert.False(t, isProjectAffected(project, []string{"helmfiles/main.yaml.gotmpl"}))
}
