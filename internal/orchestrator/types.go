package orchestrator

import (
	"time"

	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/runner"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/tracker"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/workspace"
)

type ClaimState string

const (
	Unclaimed   ClaimState = "Unclaimed"
	Claimed     ClaimState = "Claimed"
	Running     ClaimState = "Running"
	RetryQueued ClaimState = "RetryQueued"
	Released    ClaimState = "Released"
)

type PersistedState struct {
	UpdatedAt time.Time                  `json:"updated_at"`
	Issues    map[string]*PersistedIssue `json:"issues"`
}

type PersistedIssue struct {
	IssueIdentifier        string     `json:"issue_identifier"`
	Status                 ClaimState `json:"status"`
	DispatchCount          int        `json:"dispatch_count"`
	ConsecutiveFailures    int        `json:"consecutive_failures"`
	NextEligibleAt         *time.Time `json:"next_eligible_at,omitempty"`
	LastState              string     `json:"last_state,omitempty"`
	LastIssueFingerprint   string     `json:"last_issue_fingerprint,omitempty"`
	LastSuccessFingerprint string     `json:"last_success_fingerprint,omitempty"`
	WorkspacePath          string     `json:"workspace_path,omitempty"`
	LastRunDir             string     `json:"last_run_dir,omitempty"`
	LastManifestPath       string     `json:"last_manifest_path,omitempty"`
	LastSummaryPath        string     `json:"last_summary_path,omitempty"`
	LastError              string     `json:"last_error,omitempty"`
	LastStartedAt          *time.Time `json:"last_started_at,omitempty"`
	LastFinishedAt         *time.Time `json:"last_finished_at,omitempty"`
	StopReason             string     `json:"stop_reason,omitempty"`
}

type RunArtifacts struct {
	RunDir       string `json:"run_dir"`
	ManifestPath string `json:"manifest_path"`
	SummaryPath  string `json:"summary_path"`
	PromptPath   string `json:"prompt_path"`
	FinalPath    string `json:"final_path"`
}

type RunManifest struct {
	WorkflowPath string                           `json:"workflow_path"`
	WorkflowHash string                           `json:"workflow_hash"`
	Issue        tracker.Issue                    `json:"issue"`
	Attempt      int                              `json:"attempt"`
	Workspace    string                           `json:"workspace"`
	Prompt       string                           `json:"prompt"`
	Hooks        map[string]*workspace.HookResult `json:"hooks,omitempty"`
	Result       *runner.Result                   `json:"result,omitempty"`
	Error        string                           `json:"error,omitempty"`
	StopReason   string                           `json:"stop_reason,omitempty"`
	StartedAt    time.Time                        `json:"started_at"`
	CompletedAt  time.Time                        `json:"completed_at"`
}

type TeamRunOutput struct {
	Issue     tracker.Issue  `json:"issue"`
	Workspace string         `json:"workspace"`
	Artifacts RunArtifacts   `json:"artifacts"`
	Result    *runner.Result `json:"result,omitempty"`
	Error     string         `json:"error,omitempty"`
}

type QueueRunOutput struct {
	WorkflowPath  string                     `json:"workflow_path"`
	StatePath     string                     `json:"state_path"`
	SnapshotPath  string                     `json:"snapshot_path"`
	PollCount     int                        `json:"poll_count"`
	DispatchCount int                        `json:"dispatch_count"`
	RunningCount  int                        `json:"running_count"`
	Issues        map[string]*PersistedIssue `json:"issues"`
}
