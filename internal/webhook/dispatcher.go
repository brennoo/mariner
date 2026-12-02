package webhook

import (
	"encoding/json"
	"strings"

	"github.com/google/go-github/v59/github"
)

type EventDispatcher struct {
	prProcessor      *PullRequestProcessor
	commentProcessor *CommentProcessor
}

func NewEventDispatcher(pr *PullRequestProcessor, comment *CommentProcessor) *EventDispatcher {
	return &EventDispatcher{
		prProcessor:      pr,
		commentProcessor: comment,
	}
}

func (d *EventDispatcher) Dispatch(eventType string, body []byte) {
	switch eventType {
	case "pull_request":
		if d.prProcessor == nil {
			return
		}
		var event github.PullRequestEvent
		if err := json.Unmarshal(body, &event); err != nil {
			return
		}
		if event.GetInstallation().GetID() == 0 {
			return
		}
		d.prProcessor.Process(&event)
	case "issue_comment":
		if d.commentProcessor == nil {
			return
		}
		var event github.IssueCommentEvent
		if err := json.Unmarshal(body, &event); err != nil {
			return
		}
		// Ignore comments on standard GitHub issues (non-PRs) when HTMLURL indicates /issues/
		if issue := event.GetIssue(); issue != nil && !issue.IsPullRequest() {
			if url := issue.GetHTMLURL(); url != "" && !strings.Contains(url, "/pull/") {
				return
			}
		}
		if user := event.GetComment().GetUser(); user != nil {
			if strings.EqualFold(user.GetType(), "Bot") || strings.HasSuffix(user.GetLogin(), "[bot]") {
				return
			}
		}
		installationID := event.GetInstallation().GetID()
		if installationID == 0 {
			return
		}
		commentEvent := &CommentEvent{
			Action:         event.GetAction(),
			User:           event.GetComment().GetUser().GetLogin(),
			Repo:           event.GetRepo().GetFullName(),
			PR:             event.GetIssue().GetNumber(),
			Body:           event.GetComment().GetBody(),
			InstallationID: installationID,
		}
		d.commentProcessor.Process(commentEvent)
	}
}
