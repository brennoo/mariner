package common

import (
	"cmp"
	"fmt"
	"regexp"
	"strings"
)

const estimateBuffer = 50

// ClosureType represents the active markdown block state at a split boundary.
type ClosureType int

const (
	NoClosure ClosureType = iota
	CodeBlock
	DetailsBlock
	CodeInDetails
	InlineCode
)

var closureRegex = regexp.MustCompile("(`{3,})|(`)|(<details(?:\\s[^>]*)?>)|(</details>)")

// SeparatorSet defines the continuation and truncation strings for a ClosureType.
type SeparatorSet struct {
	SepEnd           string
	SepStart         string
	TruncationHeader string
}

// CommentMarker returns an HTML comment marker used to identify Mariner comments by command and project.
func CommentMarker(command, project string) string {
	return fmt.Sprintf("<!-- mariner:command=%s project=%s -->", command, project)
}

// ParseCommentMarker extracts the command and project from a leading Mariner HTML comment marker,
// returning the remaining body after the marker line.
func ParseCommentMarker(body string) (command, project, rest string, ok bool) {
	firstLine, remainder, hasNewline := strings.Cut(body, "\n")
	trimmed := strings.TrimSpace(firstLine)
	inner, hasPrefix := strings.CutPrefix(trimmed, "<!-- mariner:")
	if !hasPrefix {
		return "", "", body, false
	}
	inner, hasSuffix := strings.CutSuffix(inner, "-->")
	if !hasSuffix {
		return "", "", body, false
	}

	for _, field := range strings.Fields(inner) {
		if k, v, hasEq := strings.Cut(field, "="); hasEq {
			switch k {
			case "command":
				command = v
			case "project":
				project = v
			}
		}
	}
	if command == "" {
		return "", "", body, false
	}
	if !hasNewline {
		remainder = ""
	}
	return command, project, remainder, true
}

// MatchesCommentMarker checks whether body contains a Mariner comment marker matching command and project.
// Empty command or project acts as a wildcard.
func MatchesCommentMarker(body, command, project string) bool {
	foundCmd, foundProj, _, ok := ParseCommentMarker(body)
	if !ok {
		return false
	}
	if command != "" && !strings.EqualFold(foundCmd, command) {
		return false
	}
	if project != "" && !strings.EqualFold(foundProj, project) {
		return false
	}
	return true
}

// GenerateSeparators creates separator sets for each markdown closure type.
func GenerateSeparators(command string) map[ClosureType]SeparatorSet {
	separators := make(map[ClosureType]SeparatorSet, 5)

	baseEnd := "\n<br>\n\n⚠️ **Warning**: Output length greater than max comment size. Continued in next comment."
	baseStart := "Continued from previous comment.\n"
	if command != "" {
		baseStart = fmt.Sprintf("Continued `%s` output from previous comment.\n", command)
	}
	baseTruncation := "> [!WARNING]\n> ⚠️ **Warning**: Command output is larger than the maximum number of comments per command. Output truncated.\n"

	separators[NoClosure] = SeparatorSet{
		SepEnd:           baseEnd,
		SepStart:         baseStart,
		TruncationHeader: baseTruncation,
	}
	separators[CodeBlock] = SeparatorSet{
		SepEnd:           fmt.Sprintf("\n```\n%s", baseEnd),
		SepStart:         fmt.Sprintf("%s```diff\n", baseStart),
		TruncationHeader: fmt.Sprintf("%s```diff\n", baseTruncation),
	}
	separators[DetailsBlock] = SeparatorSet{
		SepEnd:           fmt.Sprintf("\n</details>\n%s", baseEnd),
		SepStart:         fmt.Sprintf("%s<details><summary><strong>Show Output (continued)</strong></summary>\n\n```diff\n", baseStart),
		TruncationHeader: fmt.Sprintf("%s<details><summary><strong>Show Output (continued)</strong></summary>\n\n```diff\n", baseTruncation),
	}
	separators[CodeInDetails] = SeparatorSet{
		SepEnd:           fmt.Sprintf("\n```\n</details>\n%s", baseEnd),
		SepStart:         fmt.Sprintf("%s<details><summary><strong>Show Output (continued)</strong></summary>\n\n```diff\n", baseStart),
		TruncationHeader: fmt.Sprintf("%s<details><summary><strong>Show Output (continued)</strong></summary>\n\n```diff\n", baseTruncation),
	}
	separators[InlineCode] = SeparatorSet{
		SepEnd:           fmt.Sprintf("`\n%s", baseEnd),
		SepStart:         fmt.Sprintf("%s`", baseStart),
		TruncationHeader: fmt.Sprintf("%s`", baseTruncation),
	}

	return separators
}

func detectClosureType(comment string, position int) ClosureType {
	text := comment[:position]
	matches := closureRegex.FindAllStringIndex(text, -1)

	inCodeBlock := false
	inInlineCode := false
	detailsBlockCount := 0

	for _, loc := range matches {
		token := text[loc[0]:loc[1]]
		switch {
		case strings.HasPrefix(token, "```"):
			if !inInlineCode {
				inCodeBlock = !inCodeBlock
			}
		case token == "`":
			if !inCodeBlock {
				inInlineCode = !inInlineCode
			}
		case strings.HasPrefix(token, "<details"):
			if !inCodeBlock && !inInlineCode {
				detailsBlockCount++
			}
		case token == "</details>":
			if !inCodeBlock && !inInlineCode && detailsBlockCount > 0 {
				detailsBlockCount--
			}
		}
	}

	switch {
	case detailsBlockCount > 0 && inCodeBlock:
		return CodeInDetails
	case inCodeBlock:
		return CodeBlock
	case detailsBlockCount > 0:
		return DetailsBlock
	case inInlineCode:
		return InlineCode
	default:
		return NoClosure
	}
}

// SplitComment splits a comment into chunks of at most maxSize bytes while preserving valid markdown closures
// and propagating any leading Mariner comment marker onto every resulting chunk.
func SplitComment(comment string, maxSize, maxCommentsPerCommand int, command string) []string {
	if maxSize <= 0 || len(comment) <= maxSize {
		return []string{comment}
	}

	var markerPrefix string
	if markerCmd, markerProj, rest, hasMarker := ParseCommentMarker(comment); hasMarker {
		markerPrefix = CommentMarker(markerCmd, markerProj) + "\n"
		command = cmp.Or(command, markerCmd)
		comment = rest
		maxSize -= len(markerPrefix)
		if maxSize <= 0 {
			return []string{markerPrefix + comment}
		}
	}

	separators := GenerateSeparators(command)
	var comments []string
	upTo := len(comment)

	for upTo > 0 {
		isLastAllowed := maxCommentsPerCommand > 0 && len(comments) == maxCommentsPerCommand-1

		closureAtEnd := detectClosureType(comment, upTo)
		endSepSet := separators[closureAtEnd]
		endSepLength := 0
		if len(comments) > 0 {
			endSepLength = len(endSepSet.SepEnd)
		}

		estimatedDownFrom := min(upTo, max(0, upTo-(maxSize-endSepLength-estimateBuffer)))
		closureAtStart := detectClosureType(comment, estimatedDownFrom)
		startSepSet := separators[closureAtStart]

		startSepLength := len(startSepSet.SepStart)
		if isLastAllowed {
			startSepLength = len(startSepSet.TruncationHeader)
		}

		maxContentSize := maxSize - endSepLength - startSepLength
		if maxContentSize <= 0 {
			return []string{markerPrefix + comment}
		}

		downFrom := max(0, upTo-maxContentSize)
		if !isLastAllowed && downFrom > 0 && upTo <= (maxSize-endSepLength) {
			downFrom = 0
		}

		downFrom = alignSplitToBoundary(comment, downFrom, upTo)
		downFrom, startSepSet = stabilizeSplitStart(comment, downFrom, upTo, maxSize, endSepLength, isLastAllowed, separators)

		portion := markerPrefix + formatCommentPortion(comment[downFrom:upTo], downFrom > 0, isLastAllowed, len(comments) > 0, startSepSet, endSepSet)
		comments = append([]string{portion}, comments...)
		upTo = downFrom

		if isLastAllowed && downFrom > 0 {
			break
		}
	}

	return comments
}

func alignSplitToBoundary(comment string, downFrom, upTo int) int {
	if downFrom <= 0 || downFrom >= len(comment) {
		return downFrom
	}
	const whitespaceForwardSearchWindow = 500
	searchLimit := min(upTo-1, downFrom+whitespaceForwardSearchWindow)
	foundSpace := -1

	for p := downFrom; p < searchLimit; p++ {
		if comment[p] == '\n' {
			return p + 1
		}
		if comment[p] == ' ' && foundSpace == -1 {
			foundSpace = p
		}
	}
	if foundSpace != -1 {
		return foundSpace + 1
	}
	return downFrom
}

func stabilizeSplitStart(
	comment string,
	downFrom, upTo, maxSize, endSepLength int,
	isLastAllowed bool,
	separators map[ClosureType]SeparatorSet,
) (int, SeparatorSet) {
	for {
		closureAtStart := detectClosureType(comment, downFrom)
		startSepSet := separators[closureAtStart]

		actualStartSepLength := 0
		if downFrom > 0 {
			if isLastAllowed {
				actualStartSepLength = len(startSepSet.TruncationHeader)
			} else {
				actualStartSepLength = len(startSepSet.SepStart)
			}
		}

		currentTotalSize := (upTo - downFrom) + actualStartSepLength + endSepLength
		if currentTotalSize <= maxSize {
			return downFrom, startSepSet
		}
		downFrom = min(upTo, downFrom+(currentTotalSize-maxSize))
	}
}

func formatCommentPortion(
	portion string,
	hasPreceding, isLastAllowed, hasFollowing bool,
	startSepSet, endSepSet SeparatorSet,
) string {
	if hasPreceding {
		if isLastAllowed {
			portion = startSepSet.TruncationHeader + portion
		} else {
			portion = startSepSet.SepStart + portion
		}
	}
	if hasFollowing {
		portion += endSepSet.SepEnd
	}
	return portion
}
