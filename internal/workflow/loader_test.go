package workflow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadParsesFrontMatterAndBody(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "WORKFLOW.md")
	content := strings.Join([]string{
		"---",
		"tracker:",
		"  kind: local-json",
		"  source_file: ./issues.json",
		"codex:",
		"  command: codex app-server",
		"---",
		"",
		"Work on {{ issue.identifier }}.",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write workflow: %v", err)
	}

	document, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if document.Path != path {
		t.Fatalf("document.Path = %q, want %q", document.Path, path)
	}
	if strings.TrimSpace(document.PromptTemplate) != "Work on {{ issue.identifier }}." {
		t.Fatalf("document.PromptTemplate = %q", document.PromptTemplate)
	}
	if document.Hash == "" {
		t.Fatal("document.Hash is empty")
	}

	trackerConfig, ok := document.RawConfig["tracker"].(map[string]any)
	if !ok {
		t.Fatalf("document.RawConfig[tracker] type = %T", document.RawConfig["tracker"])
	}
	if trackerConfig["kind"] != "local-json" {
		t.Fatalf("tracker.kind = %#v", trackerConfig["kind"])
	}
}

func TestSplitFrontMatterRejectsUnterminatedBlock(t *testing.T) {
	t.Parallel()

	_, _, _, err := SplitFrontMatter("---\ntracker:\n  kind: local-json\n")
	if err == nil {
		t.Fatal("SplitFrontMatter() error = nil, want unterminated front matter error")
	}
}

func TestRenderStrictSupportsConditionalsAndMissingVariableErrors(t *testing.T) {
	t.Parallel()

	rendered, err := RenderStrict(strings.Join([]string{
		"Issue: {{ issue.identifier }}",
		"{% if issue.description %}Description: {{ issue.description }}{% else %}Description: missing{% endif %}",
		"{% if attempt %}Attempt: {{ attempt }}{% endif %}",
	}, "\n"), map[string]any{
		"issue": map[string]any{
			"identifier":  "TASK-42",
			"description": "",
		},
		"attempt": 2,
	})
	if err != nil {
		t.Fatalf("RenderStrict() error = %v", err)
	}

	want := strings.Join([]string{
		"Issue: TASK-42",
		"Description: missing",
		"Attempt: 2",
	}, "\n")
	if rendered != want {
		t.Fatalf("RenderStrict() = %q, want %q", rendered, want)
	}

	_, err = RenderStrict("{{ issue.title }} {{ issue.missing }}", map[string]any{
		"issue": map[string]any{"title": "Hello"},
	})
	if err == nil || !strings.Contains(err.Error(), "missing variable") {
		t.Fatalf("RenderStrict() missing variable error = %v", err)
	}
}
