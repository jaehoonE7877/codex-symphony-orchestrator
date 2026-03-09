package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/config"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/observability"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/runner"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/tracker"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/workspace"
)

type QueueService struct {
	loader *config.Loader
	logger *observability.Logger

	state   PersistedState
	running map[string]*runningAttempt
	results chan attemptOutcome
}

type runningAttempt struct {
	issue      tracker.Issue
	attempt    int
	cancel     context.CancelFunc
	stateKey   string
	stopReason string
}

type attemptOutcome struct {
	issue         tracker.Issue
	attempt       int
	workspacePath string
	artifacts     RunArtifacts
	result        *runner.Result
	err           error
	stopReason    string
}

type runtimeSnapshot struct {
	GeneratedAt time.Time                  `json:"generated_at"`
	Counts      map[string]int             `json:"counts"`
	Running     map[string]*PersistedIssue `json:"running"`
	Retrying    map[string]*PersistedIssue `json:"retrying"`
	Issues      map[string]*PersistedIssue `json:"issues"`
}

func NewQueueService(workflowPath string, logger *observability.Logger) *QueueService {
	return &QueueService{
		loader: config.NewLoader(workflowPath),
		logger: logger,
		state: PersistedState{
			Issues: map[string]*PersistedIssue{},
		},
		running: map[string]*runningAttempt{},
		results: make(chan attemptOutcome, 256),
	}
}

func (s *QueueService) Run(ctx context.Context, maxPolls int) (QueueRunOutput, error) {
	cfg, err := s.loader.Load()
	if err != nil {
		return QueueRunOutput{}, err
	}

	if err := s.loadState(cfg); err != nil {
		return QueueRunOutput{}, err
	}

	pollCount := 0
	dispatchCount := 0
loop:
	for {
		pollCount++
		reloadedCfg, _, reloadErr := s.loader.Reload()
		if reloadErr != nil && s.logger != nil {
			s.logger.Warn("workflow reload failed; keeping last good config", "error", reloadErr)
		}
		if reloadedCfg != nil {
			cfg = reloadedCfg
		}

		issues, loadErr := loadIssues(ctx, cfg)
		s.collectCompleted(cfg)
		s.updateObservedIssues(issues)
		s.cleanupTerminalWorkspaces(ctx, cfg, issues)
		s.reconcileRunning(ctx, cfg, issues)

		if loadErr != nil {
			if s.logger != nil {
				s.logger.Warn("tracker load failed", "error", loadErr)
			}
		} else {
			runningIDs := map[string]struct{}{}
			runningByState := map[string]int{}
			for identifier, attempt := range s.running {
				runningIDs[identifier] = struct{}{}
				runningByState[attempt.stateKey]++
			}

			candidates := selectCandidates(cfg, issues, &s.state, runningIDs, time.Now().UTC())
			availableSlots := cfg.Agent.MaxConcurrentAgents - len(s.running)
			for _, issue := range candidates {
				if availableSlots <= 0 {
					break
				}
				stateKey := strings.ToLower(strings.TrimSpace(issue.State))
				if limit, ok := cfg.Agent.MaxConcurrentAgentsByState[stateKey]; ok && limit > 0 && runningByState[stateKey] >= limit {
					continue
				}
				if err := s.dispatch(ctx, cfg, issue); err != nil {
					record := ensureIssueState(&s.state, issue.Identifier)
					record.LastError = err.Error()
					record.ConsecutiveFailures++
					delay := nextBackoff(cfg.Agent.MaxRetryBackoff, record.ConsecutiveFailures)
					if delay > 0 {
						next := time.Now().UTC().Add(delay)
						record.NextEligibleAt = &next
						record.Status = RetryQueued
					}
					continue
				}
				dispatchCount++
				availableSlots--
				runningByState[stateKey]++
			}
		}

		if err := s.saveStateAndSnapshot(cfg); err != nil {
			return QueueRunOutput{}, err
		}

		if maxPolls > 0 && pollCount >= maxPolls {
			break
		}
		select {
		case <-ctx.Done():
			break loop
		case <-time.After(cfg.Polling.Interval):
		}
	}

	for _, run := range s.running {
		run.cancel()
	}
	for len(s.running) > 0 {
		outcome := <-s.results
		s.recordOutcome(cfg, outcome)
	}
	if err := s.saveStateAndSnapshot(cfg); err != nil {
		return QueueRunOutput{}, err
	}

	return QueueRunOutput{
		WorkflowPath:  cfg.Document.Path,
		StatePath:     statePath(cfg),
		SnapshotPath:  snapshotPath(cfg),
		PollCount:     pollCount,
		DispatchCount: dispatchCount,
		RunningCount:  len(s.running),
		Issues:        s.state.Issues,
	}, ctx.Err()
}

func (s *QueueService) dispatch(ctx context.Context, cfg *config.RuntimeConfig, issue tracker.Issue) error {
	record := ensureIssueState(&s.state, issue.Identifier)
	record.Status = Running
	record.DispatchCount++
	record.LastState = issue.State
	record.LastIssueFingerprint = issue.Fingerprint()
	now := time.Now().UTC()
	record.LastStartedAt = &now
	record.StopReason = ""

	attempt := record.DispatchCount
	runCtx, cancel := context.WithCancel(ctx)
	s.running[issue.Identifier] = &runningAttempt{
		issue:    issue,
		attempt:  attempt,
		cancel:   cancel,
		stateKey: strings.ToLower(strings.TrimSpace(issue.State)),
	}

	go s.executeAttempt(runCtx, cfg, issue, attempt)
	return nil
}

func (s *QueueService) executeAttempt(ctx context.Context, cfg *config.RuntimeConfig, issue tracker.Issue, attempt int) {
	manager := workspace.NewManager(cfg, s.logger)
	prepared, afterCreate, err := manager.Prepare(ctx, issue)
	hooks := map[string]*workspace.HookResult{
		"after_create": afterCreate,
	}
	if err != nil {
		s.results <- attemptOutcome{issue: issue, attempt: attempt, err: err}
		return
	}

	beforeRun, err := manager.BeforeRun(ctx, issue, prepared.Path, attempt)
	hooks["before_run"] = beforeRun
	if err != nil {
		s.results <- attemptOutcome{issue: issue, attempt: attempt, workspacePath: prepared.Path, err: err}
		return
	}

	var attemptPointer *int
	if attempt > 1 {
		attemptPointer = &attempt
	}
	prompt, err := cfg.RenderPrompt(issue, attemptPointer)
	if err != nil {
		s.results <- attemptOutcome{issue: issue, attempt: attempt, workspacePath: prepared.Path, err: err}
		return
	}

	startedAt := time.Now().UTC()
	appRunner := runner.New(s.logger)
	runResult, runErr := appRunner.Run(ctx, runnerConfigFrom(cfg, prepared.Path), prompt)
	completedAt := time.Now().UTC()
	afterRun := manager.AfterRun(issue, prepared.Path, attempt)
	hooks["after_run"] = afterRun

	manifest := RunManifest{
		WorkflowPath: cfg.Document.Path,
		WorkflowHash: cfg.Document.Hash,
		Issue:        issue,
		Attempt:      attempt,
		Workspace:    prepared.Path,
		Prompt:       prompt,
		Hooks:        hooks,
		StartedAt:    startedAt,
		CompletedAt:  completedAt,
	}
	if runResult.Status != "" {
		manifest.Result = &runResult
	}
	if runErr != nil {
		manifest.Error = runErr.Error()
	}

	artifacts, artifactsErr := writeRunArtifacts(cfg.RuntimeRoot(), manifest, s.logger)
	if artifactsErr != nil && s.logger != nil {
		s.logger.Warn("failed to write run artifacts", "issue_identifier", issue.Identifier, "error", artifactsErr)
	}

	s.results <- attemptOutcome{
		issue:         issue,
		attempt:       attempt,
		workspacePath: prepared.Path,
		artifacts:     artifacts,
		result:        &runResult,
		err:           runErr,
	}
}

func (s *QueueService) reconcileRunning(ctx context.Context, cfg *config.RuntimeConfig, issues []tracker.Issue) {
	issueMap := map[string]tracker.Issue{}
	for _, issue := range issues {
		issueMap[issue.Identifier] = issue
	}

	for identifier, attempt := range s.running {
		record := ensureIssueState(&s.state, identifier)
		currentIssue, ok := issueMap[identifier]
		if !ok {
			attempt.stopReason = "missing_from_tracker"
			record.StopReason = attempt.stopReason
			attempt.cancel()
			continue
		}
		if tracker.TerminalState(currentIssue.State, cfg.Tracker.TerminalStates) {
			attempt.stopReason = "terminal:" + currentIssue.State
			record.StopReason = attempt.stopReason
			attempt.cancel()
			continue
		}
		if !tracker.ActiveState(currentIssue.State, cfg.Tracker.ActiveStates) {
			attempt.stopReason = "inactive:" + currentIssue.State
			record.StopReason = attempt.stopReason
			attempt.cancel()
			continue
		}
	}
}

func (s *QueueService) collectCompleted(cfg *config.RuntimeConfig) {
	for {
		select {
		case outcome := <-s.results:
			s.recordOutcome(cfg, outcome)
		default:
			return
		}
	}
}

func (s *QueueService) recordOutcome(cfg *config.RuntimeConfig, outcome attemptOutcome) {
	delete(s.running, outcome.issue.Identifier)

	record := ensureIssueState(&s.state, outcome.issue.Identifier)
	record.WorkspacePath = outcome.workspacePath
	record.LastRunDir = outcome.artifacts.RunDir
	record.LastManifestPath = outcome.artifacts.ManifestPath
	record.LastSummaryPath = outcome.artifacts.SummaryPath
	now := time.Now().UTC()
	record.LastFinishedAt = &now

	if outcome.err == nil {
		record.Status = Released
		record.ConsecutiveFailures = 0
		record.NextEligibleAt = nil
		record.LastError = ""
		record.LastSuccessFingerprint = outcome.issue.Fingerprint()
		record.StopReason = ""
		return
	}

	if outcome.stopReason != "" {
		record.StopReason = outcome.stopReason
	}

	record.LastError = outcome.err.Error()
	if strings.HasPrefix(record.StopReason, "terminal:") {
		record.Status = Released
		record.NextEligibleAt = nil
		manager := workspace.NewManager(cfg, s.logger)
		_, _ = manager.Remove(context.Background(), outcome.issue)
		return
	}
	if strings.HasPrefix(record.StopReason, "inactive:") || strings.HasPrefix(record.StopReason, "missing_from_tracker") || strings.Contains(outcome.err.Error(), context.Canceled.Error()) {
		record.Status = Released
		record.NextEligibleAt = nil
		return
	}

	record.ConsecutiveFailures++
	record.Status = RetryQueued
	delay := nextBackoff(cfg.Agent.MaxRetryBackoff, record.ConsecutiveFailures)
	next := time.Now().UTC().Add(delay)
	record.NextEligibleAt = &next
}

func (s *QueueService) updateObservedIssues(issues []tracker.Issue) {
	for _, issue := range issues {
		record := ensureIssueState(&s.state, issue.Identifier)
		record.LastState = issue.State
		record.LastIssueFingerprint = issue.Fingerprint()
	}
}

func (s *QueueService) cleanupTerminalWorkspaces(ctx context.Context, cfg *config.RuntimeConfig, issues []tracker.Issue) {
	manager := workspace.NewManager(cfg, s.logger)
	for _, issue := range issues {
		if !tracker.TerminalState(issue.State, cfg.Tracker.TerminalStates) {
			continue
		}
		if _, running := s.running[issue.Identifier]; running {
			continue
		}
		_, _ = manager.Remove(ctx, issue)
	}
}

func (s *QueueService) loadState(cfg *config.RuntimeConfig) error {
	path := statePath(cfg)
	if err := observability.EnsureDir(filepath.Dir(path)); err != nil {
		return err
	}

	payload, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		s.state = PersistedState{
			UpdatedAt: time.Now().UTC(),
			Issues:    map[string]*PersistedIssue{},
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("read queue state: %w", err)
	}
	if err := json.Unmarshal(payload, &s.state); err != nil {
		return fmt.Errorf("parse queue state: %w", err)
	}
	if s.state.Issues == nil {
		s.state.Issues = map[string]*PersistedIssue{}
	}
	return nil
}

func (s *QueueService) saveStateAndSnapshot(cfg *config.RuntimeConfig) error {
	s.state.UpdatedAt = time.Now().UTC()
	if err := observability.WriteJSON(statePath(cfg), s.state); err != nil {
		return err
	}

	snapshot := runtimeSnapshot{
		GeneratedAt: time.Now().UTC(),
		Counts: map[string]int{
			"running":  len(s.running),
			"retrying": s.countIssuesByStatus(RetryQueued),
		},
		Running:  map[string]*PersistedIssue{},
		Retrying: map[string]*PersistedIssue{},
		Issues:   s.state.Issues,
	}
	for identifier, attempt := range s.running {
		record := ensureIssueState(&s.state, identifier)
		copyRecord := *record
		copyRecord.Status = Running
		copyRecord.LastState = attempt.issue.State
		snapshot.Running[identifier] = &copyRecord
	}
	for identifier, record := range s.state.Issues {
		if record.Status == RetryQueued {
			snapshot.Retrying[identifier] = record
		}
	}
	return observability.WriteJSON(snapshotPath(cfg), snapshot)
}

func (s *QueueService) countIssuesByStatus(status ClaimState) int {
	count := 0
	for _, issue := range s.state.Issues {
		if issue.Status == status {
			count++
		}
	}
	return count
}
