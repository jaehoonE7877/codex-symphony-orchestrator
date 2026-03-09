package workspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/config"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/tracker"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/workflow"
)

func TestPrepareRunsAfterCreateHookOnce(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	workflowPath := filepath.Join(root, "WORKFLOW.md")
	if err := os.WriteFile(workflowPath, []byte("test"), 0o644); err != nil {
		t.Fatalf("write workflow: %v", err)
	}

	cfg := &config.RuntimeConfig{
		Document: workflow.Document{Path: workflowPath},
		Workspace: config.WorkspaceConfig{
			Root: filepath.Join(root, "workspaces"),
		},
		Hooks: config.HooksConfig{
			AfterCreate: `printf '%s|%s|%s' "$ISSUE_IDENTIFIER" "$WORKFLOW_PATH" "$WORKSPACE_PATH" > after_create.txt`,
			Timeout:     time.Second,
		},
	}
	manager := NewManager(cfg, nil)
	issue := tracker.Issue{Identifier: "TASK-1 / fix", Title: "Fix", State: "Todo"}

	prepared, hook, err := manager.Prepare(context.Background(), issue)
	if err != nil {
		t.Fatalf("Prepare() error = %v", err)
	}
	if !prepared.CreatedNow {
		t.Fatal("Prepare() CreatedNow = false, want true on first create")
	}
	if hook == nil || !hook.Executed || hook.ExitCode != 0 {
		t.Fatalf("Prepare() hook = %#v", hook)
	}

	payload, err := os.ReadFile(filepath.Join(prepared.Path, "after_create.txt"))
	if err != nil {
		t.Fatalf("read hook output: %v", err)
	}
	want := issue.Identifier + "|" + workflowPath + "|" + prepared.Path
	if string(payload) != want {
		t.Fatalf("hook output = %q, want %q", string(payload), want)
	}

	secondPrepared, secondHook, err := manager.Prepare(context.Background(), issue)
	if err != nil {
		t.Fatalf("second Prepare() error = %v", err)
	}
	if secondPrepared.CreatedNow {
		t.Fatal("second Prepare() CreatedNow = true, want false")
	}
	if secondHook != nil {
		t.Fatalf("second Prepare() hook = %#v, want nil", secondHook)
	}
}

func TestSanitizeIssueIdentifierAndEnsureUnderRoot(t *testing.T) {
	t.Parallel()

	if got := SanitizeIssueIdentifier("alpha/beta gamma"); got != "alpha_beta_gamma" {
		t.Fatalf("SanitizeIssueIdentifier() = %q", got)
	}

	root := t.TempDir()
	if err := EnsureUnderRoot(root, filepath.Join(root, "child")); err != nil {
		t.Fatalf("EnsureUnderRoot() unexpected error = %v", err)
	}
	if err := EnsureUnderRoot(root, filepath.Join(root, "..", "escape")); err == nil {
		t.Fatal("EnsureUnderRoot() error = nil, want escape rejection")
	}
}
