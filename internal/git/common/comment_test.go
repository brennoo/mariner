package common

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCommentMarker(t *testing.T) {
	body := CommentMarker("diff", "my-app") + "\n<details><summary><strong>my-app</strong></summary>\n</details>"

	assert.True(t, MatchesCommentMarker(body, "diff", "my-app"))
	assert.True(t, MatchesCommentMarker(body, "diff", ""))
	assert.True(t, MatchesCommentMarker(body, "", "my-app"))
	assert.False(t, MatchesCommentMarker(body, "apply", "my-app"))
	assert.False(t, MatchesCommentMarker(body, "diff", "other-app"))
	assert.False(t, MatchesCommentMarker("regular user comment", "diff", "my-app"))
}

func TestSplitComment_WithinLimit(t *testing.T) {
	msg := CommentMarker("diff", "app") + "\n<details><summary><strong>app</strong></summary>\n\n```diff\n+foo\n```\n</details>"
	chunks := SplitComment(msg, 1000, 0, "diff")
	require.Len(t, chunks, 1)
	assert.Equal(t, msg, chunks[0])
	assert.True(t, MatchesCommentMarker(chunks[0], "diff", "app"))
}

func TestSplitComment_PreservesMarkerAndCodeInDetailsAcrossChunks(t *testing.T) {
	var b strings.Builder
	b.WriteString(CommentMarker("diff", "app") + "\n")
	b.WriteString("<details><summary><strong>app</strong></summary>\n\n```diff\n")
	for range 100 {
		b.WriteString("+ line of diff output that takes up space in the comment body\n")
	}
	b.WriteString("FINAL_SUMMARY_LINE\n```\n</details>")

	full := b.String()
	maxSize := 650

	// Unlimited comments splits into multiple valid chunks under maxSize, each preserving the marker
	chunks := SplitComment(full, maxSize, 0, "")
	require.Greater(t, len(chunks), 2)
	for i, c := range chunks {
		assert.LessOrEqual(t, len(c), maxSize, "chunk %d exceeded maxSize", i)
		assert.True(t, MatchesCommentMarker(c, "diff", "app"), "chunk %d missing comment marker", i)
	}
	assert.Contains(t, chunks[0], "Continued in next comment.")
	assert.Contains(t, chunks[1], "Continued `diff` output from previous comment.")
	assert.Contains(t, chunks[len(chunks)-1], "FINAL_SUMMARY_LINE")

	// Capping maxCommentsPerCommand truncates the beginning, keeps the end summary, and preserves the marker on all chunks
	capped := SplitComment(full, maxSize, 2, "")
	require.Len(t, capped, 2)
	for i, c := range capped {
		assert.LessOrEqual(t, len(c), maxSize, "capped chunk %d exceeded maxSize", i)
		assert.True(t, MatchesCommentMarker(c, "diff", "app"), "capped chunk %d missing comment marker", i)
	}
	assert.Contains(t, capped[0], "Output truncated.")
	assert.Contains(t, capped[1], "FINAL_SUMMARY_LINE")
}
