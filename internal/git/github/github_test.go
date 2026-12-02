package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/brennoo/mariner/internal/git"
	gh "github.com/google/go-github/v59/github"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newMockGitHubClient(mux *http.ServeMux) *GitHubClient {
	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			return rec.Result(), nil
		}),
	}
	return &GitHubClient{
		client:         gh.NewClient(httpClient),
		InstallationID: 1,
	}
}

func TestIsPullRequestApproved_ReviewStates(t *testing.T) {
	tests := []struct {
		name     string
		reviews  []*gh.PullRequestReview
		expected bool
	}{
		{
			name: "approved then changes requested by same user",
			reviews: []*gh.PullRequestReview{
				{User: &gh.User{Login: gh.String("alice")}, State: gh.String("APPROVED")},
				{User: &gh.User{Login: gh.String("alice")}, State: gh.String("CHANGES_REQUESTED")},
			},
			expected: false,
		},
		{
			name: "one approved and another changes requested",
			reviews: []*gh.PullRequestReview{
				{User: &gh.User{Login: gh.String("alice")}, State: gh.String("APPROVED")},
				{User: &gh.User{Login: gh.String("bob")}, State: gh.String("CHANGES_REQUESTED")},
			},
			expected: false,
		},
		{
			name: "changes requested then approved by same user",
			reviews: []*gh.PullRequestReview{
				{User: &gh.User{Login: gh.String("alice")}, State: gh.String("CHANGES_REQUESTED")},
				{User: &gh.User{Login: gh.String("alice")}, State: gh.String("APPROVED")},
				{User: &gh.User{Login: gh.String("alice")}, State: gh.String("COMMENTED")},
			},
			expected: true,
		},
		{
			name: "approved then dismissed",
			reviews: []*gh.PullRequestReview{
				{User: &gh.User{Login: gh.String("alice")}, State: gh.String("APPROVED")},
				{User: &gh.User{Login: gh.String("alice")}, State: gh.String("DISMISSED")},
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/repos/o/r/pulls/1/reviews", func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(tt.reviews)
			})
			client := newMockGitHubClient(mux)

			approved, err := client.IsPullRequestApproved(context.Background(), git.Repo{Owner: "o", Name: "r"}, git.PullRequest{Number: 1})
			require.NoError(t, err)
			assert.Equal(t, tt.expected, approved)
		})
	}
}

func TestIsPullRequestMergeable_States(t *testing.T) {
	mux := http.NewServeMux()
	var mergeableResp *bool
	mux.HandleFunc("/repos/o/r/pulls/1", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(&gh.PullRequest{
			Number:    gh.Int(1),
			Mergeable: mergeableResp,
		})
	})
	client := newMockGitHubClient(mux)
	repo := git.Repo{Owner: "o", Name: "r"}
	pr := git.PullRequest{Number: 1}

	// nil mergeable (GitHub still computing) does not panic
	res, err := client.IsPullRequestMergeable(context.Background(), repo, pr)
	require.NoError(t, err)
	assert.Nil(t, res)

	// true mergeable
	tVal := true
	mergeableResp = &tVal
	res, err = client.IsPullRequestMergeable(context.Background(), repo, pr)
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.True(t, *res)
}

func TestResolveInstallationID(t *testing.T) {
	c := &GitHubClient{InstallationID: 100}
	id, err := c.resolveInstallationID(context.Background())
	require.NoError(t, err)
	assert.Equal(t, int64(100), id)

	ctx := git.WithInstallationID(context.Background(), 200)
	id, err = c.resolveInstallationID(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(200), id)

	emptyClient := &GitHubClient{}
	_, err = emptyClient.resolveInstallationID(context.Background())
	require.Error(t, err)
}

func TestHidePrevCommandComments(t *testing.T) {
	var minimizedNodes []string
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/o/r/issues/1/comments", func(w http.ResponseWriter, r *http.Request) {
		comments := []*gh.IssueComment{
			{
				NodeID: gh.String("IC_match"),
				Body:   gh.String("<!-- mariner:command=diff project=app1 -->\n<details>...</details>"),
			},
			{
				NodeID: gh.String("IC_other_proj"),
				Body:   gh.String("<!-- mariner:command=diff project=app2 -->\n<details>...</details>"),
			},
			{
				NodeID: gh.String("IC_human"),
				Body:   gh.String("mariner diff"),
			},
		}
		_ = json.NewEncoder(w).Encode(comments)
	})
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Variables struct {
				Input struct {
					SubjectID string `json:"subjectId"`
				} `json:"input"`
			} `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		minimizedNodes = append(minimizedNodes, payload.Variables.Input.SubjectID)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":{"minimizeComment":{"minimizedComment":{"isMinimized":true}}}}`))
	})

	client := newMockGitHubClient(mux)
	client.graphqlURL = "http://example.com/graphql"

	err := client.HidePrevCommandComments(context.Background(), git.Repo{Owner: "o", Name: "r"}, git.PullRequest{Number: 1}, "diff", "app1")
	require.NoError(t, err)
	assert.Equal(t, []string{"IC_match"}, minimizedNodes)
}
