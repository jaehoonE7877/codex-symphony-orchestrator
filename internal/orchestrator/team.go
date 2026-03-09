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

func RunTeam(ctx context.Context, workflowPath, issueFile string, logger *observability.Logger) (TeamRunOutput, error) {
	cfg, err := config.Load(workflowPath)
	if err != nil {
		return TeamRunOutput{}, err
	}

	issue, err := loadSingleIssue(issueFile)
	if err != nil {
		return TeamRunOutput{}, err
	}

	manager := workspace.NewManager(cfg, logger)
	prepared, afterCreate, err := manager.Prepare(ctx, issue)
	if err != nil {
		return TeamRunOutput{Issue: issue, Error: err.Error()}, err
	}

	attempt := 1
	beforeRun, err := manager.BeforeRun(ctx, issue, prepared.Path, attempt)
	if err != nil {
		return TeamRunOutput{Issue: issue, Workspace: prepared.Path, Error: err.Error()}, err
	}

	prompt, err := cfg.RenderPrompt(issue, nil)
	if err != nil {
		return TeamRunOutput{Issue: issue, Workspace: prepared.Path, Error: err.Error()}, err
	}

	startedAt := time.Now().UTC()
	appRunner := runner.New(logger)
	runResult, runErr := appRunner.Run(ctx, runnerConfigFrom(cfg, prepared.Path), prompt)
	completedAt := time.Now().UTC()
	afterRun := manager.AfterRun(issue, prepared.Path, attempt)

	manifest := RunManifest{
		WorkflowPath: cfg.Document.Path,
		WorkflowHash: cfg.Document.Hash,
		Issue:        issue,
		Attempt:      attempt,
		Workspace:    prepared.Path,
		Prompt:       prompt,
		Hooks: map[string]*workspace.HookResult{
			"after_create": afterCreate,
			"before_run":   beforeRun,
			"after_run":    afterRun,
		},
		StartedAt:   startedAt,
		CompletedAt: completedAt,
	}
	if runResult.Status != "" {
		manifest.Result = &runResult
	}
	if runErr != nil {
		manifest.Error = runErr.Error()
	}

	artifacts, artifactsErr := writeRunArtifacts(cfg.RuntimeRoot(), manifest, logger)
	if artifactsErr != nil {
		return TeamRunOutput{Issue: issue, Workspace: prepared.Path, Result: &runResult, Error: artifactsErr.Error()}, artifactsErr
	}

	output := TeamRunOutput{
		Issue:     issue,
		Workspace: prepared.Path,
		Artifacts: artifacts,
		Result:    &runResult,
	}
	if runErr != nil {
		output.Error = runErr.Error()
		return output, runErr
	}
	return output, nil
}

func loadSingleIssue(issueFile string) (tracker.Issue, error) {
	switch strings.ToLower(filepath.Ext(issueFile)) {
	case ".json":
		issues, err := localjson.LoadFromFile(issueFile)
		if err != nil {
			return tracker.Issue{}, err
		}
		if len(issues) != 1 {
			return tracker.Issue{}, fmt.Errorf("team run expects exactly one issue in %s, found %d", issueFile, len(issues))
		}
		return issues[0], nil
	case ".md", ".txt":
		return localfiles.LoadFromFile(issueFile)
	default:
		return tracker.Issue{}, fmt.Errorf("unsupported issue file format: %s", issueFile)
	}
}
