package helm

import (
	"fmt"
	"log"
	"path/filepath"
	"strings"

	"github.com/brennoo/mariner/internal/config"
)

func GenerateDiffOutput(repoPath string, cfg *config.RepoConfig, namespace string, selectors []string) string {
	helmClient := NewHelm()
	var fullDiff strings.Builder

	for _, project := range cfg.Projects {
		var diff string
		var err error

		switch {
		case project.Chart != "":
			diff, err = helmClient.Diff(repoPath, project.Name, project.Chart, project.Values, "", namespace)
		case project.Helmfile != "":
			helmfilePath := filepath.Join(repoPath, project.Helmfile)
			selector := project.Selector
			if len(selectors) > 0 {
				if selector != "" {
					selector = selector + "," + strings.Join(selectors, ",")
				} else {
					selector = strings.Join(selectors, ",")
				}
			}
			diff, err = helmClient.HelmfileDiff(repoPath, helmfilePath, selector, namespace)
		default:
			continue
		}

		if err != nil {
			log.Printf("Error in project %s: %v", project.Name, err)
			diff = fmt.Sprintf("Error: %v", err)
		}

		fmt.Fprintf(&fullDiff, "<details><summary><strong>%s</strong></summary>\n\n```diff\n%s\n```\n</details>\n\n", project.Name, diff)
	}

	if fullDiff.Len() == 0 {
		return "No differences detected."
	}

	return fullDiff.String()
}
