package runner

import (
	"errors"
	"time"
)

var (
	ErrTurnFailed = errors.New("turn failed")
	ErrStalled    = errors.New("turn stalled")
)

type Config struct {
	Command               string
	WorkingDir            string
	ApprovalPolicy        any
	ThreadSandbox         string
	TurnSandboxPolicy     map[string]any
	Model                 string
	ServiceTier           string
	ReasoningEffort       string
	BaseInstructions      string
	DeveloperInstructions string
	ReadTimeout           time.Duration
	TurnTimeout           time.Duration
	StallTimeout          time.Duration
	Ephemeral             bool
}

type TokenUsage struct {
	InputTokens           int64 `json:"input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
}

type Event struct {
	At      time.Time `json:"at"`
	Method  string    `json:"method"`
	Summary string    `json:"summary,omitempty"`
}

type Result struct {
	ThreadID     string     `json:"thread_id,omitempty"`
	TurnID       string     `json:"turn_id,omitempty"`
	Status       string     `json:"status,omitempty"`
	FinalMessage string     `json:"final_message,omitempty"`
	TokenUsage   TokenUsage `json:"token_usage"`
	Events       []Event    `json:"events,omitempty"`
	StartedAt    time.Time  `json:"started_at"`
	CompletedAt  time.Time  `json:"completed_at"`
	Stderr       string     `json:"stderr,omitempty"`
}
