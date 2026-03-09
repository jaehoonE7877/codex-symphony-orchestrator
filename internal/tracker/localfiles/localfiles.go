package localfiles

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/tracker"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/tracker/localjson"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/workflow"
	"gopkg.in/yaml.v3"
)

// LoadFromDir loads issues from a directory of JSON or Markdown task files.
func LoadFromDir(root string, includeGlobs []string, recurse bool) ([]tracker.Issue, error) {
	patterns := includeGlobs
	if len(patterns) == 0 {
		patterns = []string{"*.json", "*.md", "*.txt"}
	}

	var issues []tracker.Issue
	walkFn := func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != root && !recurse {
				return filepath.SkipDir
			}
			return nil
		}
		if !matches(path, root, patterns) {
			return nil
		}
		if strings.EqualFold(filepath.Ext(path), ".json") {
			jsonIssues, err := localjson.LoadFromFile(path)
			if err != nil {
				return err
			}
			issues = append(issues, jsonIssues...)
			return nil
		}
		issue, err := LoadFromFile(path)
		if err != nil {
			return err
		}
		issues = append(issues, issue)
		return nil
	}

	if err := filepath.WalkDir(root, walkFn); err != nil {
		return nil, fmt.Errorf("walk issue directory: %w", err)
	}
	return issues, nil
}

// LoadFromFile parses a single issue file.
func LoadFromFile(path string) (tracker.Issue, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".txt":
		return loadMarkdownTask(path)
	default:
		return tracker.Issue{}, fmt.Errorf("unsupported local-files issue format: %s", path)
	}
}

func loadMarkdownTask(path string) (tracker.Issue, error) {
	info, err := os.Stat(path)
	if err != nil {
		return tracker.Issue{}, fmt.Errorf("stat task file: %w", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return tracker.Issue{}, fmt.Errorf("read task file: %w", err)
	}

	frontMatterText, body, hasFrontMatter, err := workflow.SplitFrontMatter(string(raw))
	if err != nil {
		return tracker.Issue{}, err
	}

	frontMatter := map[string]any{}
	if hasFrontMatter && strings.TrimSpace(frontMatterText) != "" {
		if err := yaml.Unmarshal([]byte(frontMatterText), &frontMatter); err != nil {
			return tracker.Issue{}, fmt.Errorf("parse task front matter: %w", err)
		}
	}

	title, description := extractHeading(body)
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}

	issueMap := frontMatter
	if issueMap == nil {
		issueMap = map[string]any{}
	}
	if issueMap["identifier"] == nil && issueMap["id"] == nil {
		issueMap["identifier"] = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	if issueMap["title"] == nil {
		issueMap["title"] = title
	}
	if issueMap["description"] == nil {
		issueMap["description"] = description
	}
	if issueMap["state"] == nil {
		issueMap["state"] = "Todo"
	}

	return tracker.NormalizeIssueWithDefaults(issueMap, path, "local-file-markdown", info.ModTime()), nil
}

func extractHeading(body string) (title string, description string) {
	lines := strings.Split(body, "\n")
	descriptionLines := make([]string, 0, len(lines))
	headingFound := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# ") && !headingFound {
			title = strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
			headingFound = true
			continue
		}
		descriptionLines = append(descriptionLines, line)
	}
	if !headingFound {
		descriptionLines = lines
	}
	description = strings.TrimSpace(strings.Join(descriptionLines, "\n"))
	return title, description
}

func matches(path, root string, patterns []string) bool {
	relPath, err := filepath.Rel(root, path)
	if err != nil {
		relPath = filepath.Base(path)
	}
	base := filepath.Base(path)
	for _, pattern := range patterns {
		if ok, _ := filepath.Match(pattern, base); ok {
			return true
		}
		if ok, _ := filepath.Match(pattern, relPath); ok {
			return true
		}
	}
	return false
}
