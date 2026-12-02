package webhook

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/brennoo/mariner/internal/git"
)

type contextKey string

const clonePathKey contextKey = "clonePath"

// WithClonePath stores a pre-cloned repository path in ctx.
func WithClonePath(ctx context.Context, path string) context.Context {
	return context.WithValue(ctx, clonePathKey, path)
}

// GetClonePath retrieves a pre-cloned repository path from ctx.
func GetClonePath(ctx context.Context) (string, bool) {
	path, ok := ctx.Value(clonePathKey).(string)
	return path, ok && path != ""
}

var validCommands = []string{"diff", "sync", "apply", "unlock"}

// hasWriteAccess reports whether perm grants enough repo access to trigger Mariner commands.
func hasWriteAccess(perm string) bool {
	switch git.PermissionLevel(perm) {
	case git.PermissionWrite, git.PermissionAdmin, git.PermissionMaintain:
		return true
	default:
		return false
	}
}

// checkWritePermission queries getPermission for user on repo and reports whether
// the user holds write access, returning the resolved permission string and any lookup error.
// It fails closed when getPermission is nil or user is empty.
func checkWritePermission(
	ctx context.Context,
	getPermission func(ctx context.Context, repo, user string) (string, error),
	repo, user string,
) (bool, string, error) {
	if getPermission == nil || user == "" {
		return false, "", nil
	}
	perm, err := getPermission(ctx, repo, user)
	if err != nil {
		return false, perm, err
	}
	return hasWriteAccess(perm), perm, nil
}

// Command represents a Mariner command to be executed.
type Command struct {
	Name      string
	Args      []string
	Project   string
	Namespace string
	Selectors []string
}

// CommandDetails contains parsed command parameters from a PR comment.
type CommandDetails struct {
	Command   string
	Project   string
	Selector  string
	Namespace string
}

// EventData contains extracted metadata from an SCM webhook event.
type EventData struct {
	Action         string
	InstallationID int64
	User           git.User
	Repo           git.Repo
	PR             git.PullRequest
}

// CommandParser parses flags from Mariner comment commands.
type CommandParser struct{}

// ParseFlags parses -p, -n, and -l flags from args.
func (cp *CommandParser) ParseFlags(args []string) (project, namespace string, selectors, remainingArgs []string, err error) {
	remainingArgs = make([]string, 0, len(args))

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-p":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return "", "", nil, nil, errors.New("project flag requires a value")
			}
			project = args[i+1]
			i++
		case "-n":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return "", "", nil, nil, errors.New("namespace flag requires a value")
			}
			namespace = args[i+1]
			i++
		case "-l":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return "", "", nil, nil, errors.New("selector flag requires a value")
			}
			selectors = append(selectors, args[i+1])
			i++
		default:
			remainingArgs = append(remainingArgs, arg)
		}
	}

	return project, namespace, selectors, remainingArgs, nil
}

// ParseCommand parses a command string (without the leading "mariner " prefix).
func ParseCommand(cmdStr string) (*Command, error) {
	parts := strings.Fields(cmdStr)
	if len(parts) == 0 {
		return nil, errors.New("empty command")
	}

	parser := &CommandParser{}
	project, namespace, selectors, remainingArgs, err := parser.ParseFlags(parts[1:])
	if err != nil {
		return nil, err
	}

	return &Command{
		Name:      parts[0],
		Args:      remainingArgs,
		Project:   project,
		Namespace: namespace,
		Selectors: selectors,
	}, nil
}

// ParseMarinerCommand extracts the first valid mariner command from a comment body.
func ParseMarinerCommand(commentBody string) (*CommandDetails, bool) {
	for line := range strings.SplitSeq(commentBody, "\n") {
		line = strings.TrimSpace(line)
		cmdStr, ok := strings.CutPrefix(line, "mariner ")
		if !ok {
			continue
		}
		cmd, err := ParseCommand(cmdStr)
		if err != nil || !slices.Contains(validCommands, cmd.Name) {
			continue
		}

		selector := strings.Join(cmd.Selectors, ",")

		return &CommandDetails{
			Command:   cmd.Name,
			Project:   cmd.Project,
			Selector:  selector,
			Namespace: cmd.Namespace,
		}, true
	}
	return nil, false
}
