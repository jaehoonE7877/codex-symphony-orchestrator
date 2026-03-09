package orchestrator

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/config"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/observability"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/runner"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/tracker"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/tracker/localfiles"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/tracker/localjson"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/workspace"
)

func loadIssues(ctx context.Context, cfg *config.RuntimeConfig) ([]tracker.Issue, error) {
	switch cfg.Tracker.Kind {
	case "local-json":
		return localjson.LoadFromFile(cfg.Tracker.SourceFile)
	case "local-files":
		return localfiles.LoadFromDir(cfg.Tracker.SourceDir, cfg.Tracker.IncludeGlobs, cfg.Tracker.Recurse)
	default:
		return nil, fmt.Errorf("unsupported tracker.kind %q", cfg.Tracker.Kind)
	}
}

func runnerConfigFrom(cfg *config.RuntimeConfig, workspacePath string) runner.Config {
	return runner.Config{
		Command:               cfg.Codex.Command,
		WorkingDir:            workspacePath,
		ApprovalPolicy:        cfg.Codex.ApprovalPolicy,
		ThreadSandbox:         cfg.Codex.ThreadSandbox,
		TurnSandboxPolicy:     cfg.Codex.TurnSandboxPolicy,
		Model:                 cfg.Codex.Model,
		ServiceTier:           cfg.Codex.ServiceTier,
		ReasoningEffort:       cfg.Codex.ReasoningEffort,
		BaseInstructions:      cfg.Codex.BaseInstructions,
		DeveloperInstructions: cfg.Codex.DeveloperInstructions,
		ReadTimeout:           cfg.Codex.ReadTimeout,
		TurnTimeout:           cfg.Codex.TurnTimeout,
		StallTimeout:          cfg.Codex.StallTimeout,
		Ephemeral:             cfg.Codex.Ephemeral,
	}
}

func ensureIssueState(state *PersistedState, identifier string) *PersistedIssue {
	if state.Issues == nil {
		state.Issues = map[string]*PersistedIssue{}
	}
	record, ok := state.Issues[identifier]
	if ok {
		return record
	}
	record = &PersistedIssue{
		IssueIdentifier: identifier,
		Status:          Unclaimed,
	}
	state.Issues[identifier] = record
	return record
}

func statePath(cfg *config.RuntimeConfig) string {
	return filepath.Join(cfg.RuntimeRoot(), "queue-state.json")
}

func snapshotPath(cfg *config.RuntimeConfig) string {
	return filepath.Join(cfg.RuntimeRoot(), "runtime-snapshot.json")
}

func nextBackoff(maxBackoff time.Duration, failures int) time.Duration {
	if failures <= 0 {
		return 0
	}
	delay := 10 * time.Second
	for i := 1; i < failures; i++ {
		delay *= 2
		if delay >= maxBackoff {
			return maxBackoff
		}
	}
	if delay > maxBackoff {
		return maxBackoff
	}
	return delay
}

func shouldSkipCompleted(issue tracker.Issue, record *PersistedIssue) bool {
	if record == nil {
		return false
	}
	return record.LastSuccessFingerprint != "" && record.LastSuccessFingerprint == issue.Fingerprint()
}

func blockedByDependencies(issue tracker.Issue, issues map[string]tracker.Issue, state *PersistedState, cfg *config.RuntimeConfig) bool {
	for _, blocker := range issue.BlockedBy {
		key := strings.TrimSpace(blocker.Identifier)
		if key == "" {
			key = strings.TrimSpace(blocker.ID)
		}
		if key == "" {
			continue
		}

		if blockerIssue, ok := issues[key]; ok {
			if tracker.TerminalState(blockerIssue.State, cfg.Tracker.TerminalStates) {
				continue
			}
			if record, ok := state.Issues[key]; ok && record.LastSuccessFingerprint != "" && record.LastSuccessFingerprint == record.LastIssueFingerprint {
				continue
			}
			return true
		}

		if record, ok := state.Issues[key]; ok && record.LastSuccessFingerprint != "" && record.LastSuccessFingerprint == record.LastIssueFingerprint {
			continue
		}

		if blocker.State != "" && tracker.TerminalState(blocker.State, cfg.Tracker.TerminalStates) {
			continue
		}

		return true
	}
	return false
}

func writeRunArtifacts(runtimeRoot string, manifest RunManifest, logger *observability.Logger) (RunArtifacts, error) {
	runDir := filepath.Join(runtimeRoot, "runs", workspace.SanitizeIssueIdentifier(manifest.Issue.Identifier), manifest.StartedAt.UTC().Format("20060102-150405"))
	artifacts := RunArtifacts{
		RunDir:       runDir,
		ManifestPath: filepath.Join(runDir, "manifest.json"),
		SummaryPath:  filepath.Join(runDir, "summary.md"),
		PromptPath:   filepath.Join(runDir, "prompt.txt"),
		FinalPath:    filepath.Join(runDir, "final.txt"),
	}

	if err := observability.EnsureDir(runDir); err != nil {
		return RunArtifacts{}, err
	}
	if err := observability.WriteJSON(artifacts.ManifestPath, manifest); err != nil {
		return RunArtifacts{}, err
	}
	if err := observability.WriteText(artifacts.PromptPath, manifest.Prompt); err != nil {
		return RunArtifacts{}, err
	}
	if manifest.Result != nil {
		if err := observability.WriteText(artifacts.FinalPath, manifest.Result.FinalMessage); err != nil {
			return RunArtifacts{}, err
		}
	}
	if err := observability.WriteText(artifacts.SummaryPath, renderSummary(manifest)); err != nil {
		return RunArtifacts{}, err
	}
	if logger != nil {
		logger.Info("wrote run artifacts", "issue_identifier", manifest.Issue.Identifier, "run_dir", runDir)
	}
	return artifacts, nil
}

func renderSummary(manifest RunManifest) string {
	status := "failed"
	finalMessage := ""
	if manifest.Result != nil {
		status = manifest.Result.Status
		finalMessage = manifest.Result.FinalMessage
	}
	if manifest.Error == "" && manifest.Result != nil && manifest.Result.Status == "completed" {
		status = "completed"
	}
	lines := []string{
		"# Run Summary",
		"",
		"- issue: `" + manifest.Issue.Identifier + "`",
		"- title: " + manifest.Issue.Title,
		"- workspace: `" + manifest.Workspace + "`",
		"- status: " + status,
		"- started_at: " + manifest.StartedAt.UTC().Format(time.RFC3339),
		"- completed_at: " + manifest.CompletedAt.UTC().Format(time.RFC3339),
	}
	if manifest.Error != "" {
		lines = append(lines, "- error: "+manifest.Error)
	}
	if manifest.StopReason != "" {
		lines = append(lines, "- stop_reason: "+manifest.StopReason)
	}
	if finalMessage != "" {
		lines = append(lines, "", "## Final Message", "", finalMessage)
	}
	return strings.Join(lines, "\n")
}
