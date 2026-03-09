package localjson

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadFromFileSupportsNestedIssuePayloads(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "issues.json")
	payload := `{
  "issues": [
    {"issue": {"id": "1", "title": "First", "state": "Todo"}},
    {"task": {"identifier": "TASK-2", "name": "Second", "state": "In Progress", "auto_run": "false"}}
  ]
}`
	if err := os.WriteFile(path, []byte(payload), 0o644); err != nil {
		t.Fatalf("write issues: %v", err)
	}

	issues, err := LoadFromFile(path)
	if err != nil {
		t.Fatalf("LoadFromFile() error = %v", err)
	}
	if len(issues) != 2 {
		t.Fatalf("len(issues) = %d, want 2", len(issues))
	}

	if issues[0].Identifier != "1" || issues[0].SourceKind != "local-json" || issues[0].SourcePath != path {
		t.Fatalf("issues[0] = %#v", issues[0])
	}
	if issues[1].Identifier != "TASK-2" || issues[1].AutoRun == nil || *issues[1].AutoRun {
		t.Fatalf("issues[1] = %#v", issues[1])
	}
	if issues[1].CreatedAt == "" || issues[1].UpdatedAt == "" {
		t.Fatalf("issues[1] timestamps = %#v", issues[1])
	}
}
