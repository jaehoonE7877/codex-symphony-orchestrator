package legacy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/config"
)

func TestImportSpecCreatesWorkflowIssueAndMigrationNote(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	specPath := filepath.Join(root, "legacy-spec.json")
	payload := map[string]any{
		"requested_deliverables": []string{"report.md", "summary.txt"},
		"defaults": map[string]any{
			"model":            "gpt-5",
			"sandbox":          "workspace-write",
			"reasoning_effort": "medium",
		},
		"hooks": map[string]any{
			"after_create": "echo bootstrapped",
		},
		"agents": []map[string]any{
			{"name": "planner", "task": "draft plan", "stage": "1"},
			{"name": "reviewer", "task": "review output", "mode": "resume"},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if err := os.WriteFile(specPath, raw, 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	result, err := ImportSpec(specPath, filepath.Join(root, "out"))
	if err != nil {
		t.Fatalf("ImportSpec() error = %v", err)
	}
	if result.WorkflowPath == "" || result.IssuePath == "" || result.MigrationPath == "" {
		t.Fatalf("ImportSpec() result = %#v", result)
	}
	if len(result.Warnings) == 0 {
		t.Fatal("ImportSpec() warnings = 0, want migration warnings")
	}

	cfg, err := config.Load(result.WorkflowPath)
	if err != nil {
		t.Fatalf("config.Load(imported workflow) error = %v", err)
	}
	if cfg.Tracker.Kind != "local-files" {
		t.Fatalf("cfg.Tracker.Kind = %q, want local-files", cfg.Tracker.Kind)
	}

	issuePayload, err := os.ReadFile(result.IssuePath)
	if err != nil {
		t.Fatalf("read imported issue: %v", err)
	}
	if !strings.Contains(string(issuePayload), "report.md") {
		t.Fatalf("issue payload missing deliverables: %s", string(issuePayload))
	}

	migrationPayload, err := os.ReadFile(result.MigrationPath)
	if err != nil {
		t.Fatalf("read migration note: %v", err)
	}
	if !strings.Contains(string(migrationPayload), "stage ordering is not preserved") {
		t.Fatalf("migration note = %s", string(migrationPayload))
	}
}

func TestImportQueueConvertsMockJSONToLocalJSONWorkflow(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	configPath := filepath.Join(root, "queue.json")
	payload := map[string]any{
		"tracker": map[string]any{
			"kind":            "mock-json",
			"source_file":     "./issues.json",
			"active_states":   []string{"Todo"},
			"terminal_states": []string{"Done"},
		},
		"workspace": map[string]any{
			"root": "./team-workspaces",
		},
		"hooks": map[string]any{
			"after_create": "echo queue",
		},
		"launcher": map[string]any{
			"max_concurrent_issues": 2,
			"defaults": map[string]any{
				"model":            "gpt-5",
				"sandbox":          "workspace-write",
				"reasoning_effort": "high",
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if err := os.WriteFile(configPath, raw, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	result, err := ImportQueue(configPath, filepath.Join(root, "out"))
	if err != nil {
		t.Fatalf("ImportQueue() error = %v", err)
	}
	if len(result.Warnings) == 0 || !strings.Contains(strings.Join(result.Warnings, "\n"), "mock-json") {
		t.Fatalf("ImportQueue() warnings = %#v", result.Warnings)
	}

	cfg, err := config.Load(result.WorkflowPath)
	if err != nil {
		t.Fatalf("config.Load(imported queue workflow) error = %v", err)
	}
	if cfg.Tracker.Kind != "local-json" {
		t.Fatalf("cfg.Tracker.Kind = %q, want local-json", cfg.Tracker.Kind)
	}
	if cfg.Agent.MaxConcurrentAgents != 2 {
		t.Fatalf("cfg.Agent.MaxConcurrentAgents = %d", cfg.Agent.MaxConcurrentAgents)
	}
}
