package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/tracker"
)

func TestLoadResolvesWorkflowConfigAndRendersPrompt(t *testing.T) {
	root := t.TempDir()
	issueFile := filepath.Join(root, "backlog.json")
	workflowPath := filepath.Join(root, "WORKFLOW.md")

	t.Setenv("TEST_ISSUE_FILE", issueFile)
	t.Setenv("TEST_LINEAR_KEY", "secret-linear-key")

	content := strings.Join([]string{
		"---",
		"tracker:",
		"  kind: local-json",
		"  source_file: $TEST_ISSUE_FILE",
		"  api_key: $TEST_LINEAR_KEY",
		"agent:",
		"  max_concurrent_agents: 2",
		"  max_retry_backoff_ms: 60000",
		"  max_concurrent_agents_by_state:",
		"    todo: 1",
		"codex:",
		"  command: codex app-server",
		"  approval_policy: never",
		"  thread_sandbox: workspace-write",
		"  read_timeout_ms: 1500",
		"  stall_timeout_ms: 2500",
		"workspace:",
		"  root: ./workspaces",
		"hooks:",
		"  timeout_ms: 900",
		"---",
		"",
		"Issue {{ issue.identifier }}",
		"{% if attempt %} attempt {{ attempt }}{% endif %}",
		"",
	}, "\n")
	if err := os.WriteFile(workflowPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write workflow: %v", err)
	}

	cfg, err := Load(workflowPath)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.Tracker.SourceFile != issueFile {
		t.Fatalf("cfg.Tracker.SourceFile = %q, want %q", cfg.Tracker.SourceFile, issueFile)
	}
	if cfg.Workspace.Root != filepath.Join(root, "workspaces") {
		t.Fatalf("cfg.Workspace.Root = %q", cfg.Workspace.Root)
	}
	if cfg.Hooks.Timeout != 900*time.Millisecond {
		t.Fatalf("cfg.Hooks.Timeout = %s", cfg.Hooks.Timeout)
	}
	if cfg.Codex.ReadTimeout != 1500*time.Millisecond {
		t.Fatalf("cfg.Codex.ReadTimeout = %s", cfg.Codex.ReadTimeout)
	}
	if cfg.Codex.StallTimeout != 2500*time.Millisecond {
		t.Fatalf("cfg.Codex.StallTimeout = %s", cfg.Codex.StallTimeout)
	}
	if cfg.Agent.MaxConcurrentAgentsByState["todo"] != 1 {
		t.Fatalf("cfg.Agent.MaxConcurrentAgentsByState = %#v", cfg.Agent.MaxConcurrentAgentsByState)
	}
	if cfg.Tracker.APIKey != "secret-linear-key" {
		t.Fatalf("cfg.Tracker.APIKey = %q", cfg.Tracker.APIKey)
	}

	attempt := 2
	prompt, err := cfg.RenderPrompt(tracker.Issue{
		Identifier: "TASK-9",
		Title:      "Task",
		State:      "Todo",
	}, &attempt)
	if err != nil {
		t.Fatalf("RenderPrompt() error = %v", err)
	}
	if !strings.Contains(prompt, "Issue TASK-9") || !strings.Contains(prompt, "attempt 2") {
		t.Fatalf("RenderPrompt() = %q", prompt)
	}
}

func TestLoaderReloadKeepsLastGoodConfigOnInvalidWorkflow(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	workflowPath := filepath.Join(root, "WORKFLOW.md")
	valid := strings.Join([]string{
		"---",
		"tracker:",
		"  kind: local-json",
		"  source_file: ./issues.json",
		"workspace:",
		"  root: ./workspaces",
		"codex:",
		"  command: codex app-server",
		"---",
		"",
		"Hello {{ issue.identifier }}",
	}, "\n")
	if err := os.WriteFile(workflowPath, []byte(valid), 0o644); err != nil {
		t.Fatalf("write workflow: %v", err)
	}

	loader := NewLoader(workflowPath)
	first, err := loader.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	invalid := strings.Join([]string{
		"---",
		"tracker:",
		"  kind: local-json",
		"workspace:",
		"  root: ./workspaces",
		"codex:",
		"  command: codex app-server",
		"---",
	}, "\n")
	if err := os.WriteFile(workflowPath, []byte(invalid), 0o644); err != nil {
		t.Fatalf("overwrite workflow: %v", err)
	}

	current, changed, err := loader.Reload()
	if err == nil {
		t.Fatal("Reload() error = nil, want validation error")
	}
	if changed {
		t.Fatal("Reload() changed = true, want false when reload fails")
	}
	if current == nil {
		t.Fatal("Reload() current = nil, want last good config")
	}
	if current.Document.Hash != first.Document.Hash {
		t.Fatalf("Reload() hash = %q, want %q", current.Document.Hash, first.Document.Hash)
	}
}
