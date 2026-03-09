package localfiles

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadFromDirLoadsMarkdownAndJSONIssueFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "nested"), 0o755); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}

	markdownPath := filepath.Join(root, "task.md")
	markdown := `---
identifier: TASK-MD
state: Todo
priority: 2
labels:
  - docs
---
# Draft docs

Write the first draft.
`
	if err := os.WriteFile(markdownPath, []byte(markdown), 0o644); err != nil {
		t.Fatalf("write markdown: %v", err)
	}

	jsonPath := filepath.Join(root, "nested", "task.json")
	jsonPayload := `{"identifier":"TASK-JSON","title":"JSON task","state":"In Progress"}`
	if err := os.WriteFile(jsonPath, []byte(jsonPayload), 0o644); err != nil {
		t.Fatalf("write json: %v", err)
	}

	issues, err := LoadFromDir(root, nil, true)
	if err != nil {
		t.Fatalf("LoadFromDir() error = %v", err)
	}
	if len(issues) != 2 {
		t.Fatalf("len(issues) = %d, want 2", len(issues))
	}

	byID := map[string]struct {
		Title       string
		Description string
		SourceKind  string
	}{}
	for _, issue := range issues {
		byID[issue.Identifier] = struct {
			Title       string
			Description string
			SourceKind  string
		}{
			Title:       issue.Title,
			Description: issue.Description,
			SourceKind:  issue.SourceKind,
		}
	}

	if got := byID["TASK-MD"]; got.Title != "Draft docs" || got.Description != "Write the first draft." || got.SourceKind != "local-file-markdown" {
		t.Fatalf("markdown issue = %#v", got)
	}
	if got := byID["TASK-JSON"]; got.Title != "JSON task" || got.SourceKind != "local-json" {
		t.Fatalf("json issue = %#v", got)
	}
}
