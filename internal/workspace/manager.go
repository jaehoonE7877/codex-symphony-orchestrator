package workspace

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/config"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/observability"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/tracker"
)

type HookResult struct {
	Name       string        `json:"name"`
	Executed   bool          `json:"executed"`
	ExitCode   int           `json:"exit_code"`
	Duration   time.Duration `json:"duration"`
	Stdout     string        `json:"stdout,omitempty"`
	Stderr     string        `json:"stderr,omitempty"`
	ErrMessage string        `json:"error,omitempty"`
}

type PreparedWorkspace struct {
	Path       string `json:"path"`
	Key        string `json:"key"`
	CreatedNow bool   `json:"created_now"`
}

type Manager struct {
	root         string
	hooks        config.HooksConfig
	workflowPath string
	logger       *observability.Logger
}

func NewManager(cfg *config.RuntimeConfig, logger *observability.Logger) *Manager {
	return &Manager{
		root:         cfg.Workspace.Root,
		hooks:        cfg.Hooks,
		workflowPath: cfg.Document.Path,
		logger:       logger,
	}
}

func (m *Manager) Prepare(ctx context.Context, issue tracker.Issue) (PreparedWorkspace, *HookResult, error) {
	if err := os.MkdirAll(m.root, 0o755); err != nil {
		return PreparedWorkspace{}, nil, fmt.Errorf("create workspace root: %w", err)
	}

	key := SanitizeIssueIdentifier(issue.Identifier)
	workspacePath := filepath.Join(m.root, key)
	if err := EnsureUnderRoot(m.root, workspacePath); err != nil {
		return PreparedWorkspace{}, nil, err
	}

	info, err := os.Stat(workspacePath)
	createdNow := false
	switch {
	case err == nil && !info.IsDir():
		return PreparedWorkspace{}, nil, fmt.Errorf("workspace path exists but is not a directory: %s", workspacePath)
	case os.IsNotExist(err):
		if err := os.MkdirAll(workspacePath, 0o755); err != nil {
			return PreparedWorkspace{}, nil, fmt.Errorf("create workspace: %w", err)
		}
		createdNow = true
	case err != nil:
		return PreparedWorkspace{}, nil, fmt.Errorf("stat workspace: %w", err)
	}

	prepared := PreparedWorkspace{
		Path:       workspacePath,
		Key:        key,
		CreatedNow: createdNow,
	}

	if !createdNow || strings.TrimSpace(m.hooks.AfterCreate) == "" {
		return prepared, nil, nil
	}

	result, hookErr := m.runHook(ctx, "after_create", m.hooks.AfterCreate, issue, workspacePath, nil)
	if hookErr != nil {
		_ = os.RemoveAll(workspacePath)
		return PreparedWorkspace{}, result, fmt.Errorf("after_create hook failed: %w", hookErr)
	}
	return prepared, result, nil
}

func (m *Manager) BeforeRun(ctx context.Context, issue tracker.Issue, workspacePath string, attempt int) (*HookResult, error) {
	if strings.TrimSpace(m.hooks.BeforeRun) == "" {
		return nil, nil
	}
	return m.runHook(ctx, "before_run", m.hooks.BeforeRun, issue, workspacePath, &attempt)
}

func (m *Manager) AfterRun(issue tracker.Issue, workspacePath string, attempt int) *HookResult {
	if strings.TrimSpace(m.hooks.AfterRun) == "" {
		return nil
	}
	result, err := m.runHook(context.Background(), "after_run", m.hooks.AfterRun, issue, workspacePath, &attempt)
	if err != nil && m.logger != nil {
		m.logger.Warn("after_run hook failed", "issue_identifier", issue.Identifier, "error", err)
	}
	return result
}

func (m *Manager) Remove(ctx context.Context, issue tracker.Issue) (*HookResult, error) {
	path := filepath.Join(m.root, SanitizeIssueIdentifier(issue.Identifier))
	if err := EnsureUnderRoot(m.root, path); err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil, nil
	}
	var result *HookResult
	if strings.TrimSpace(m.hooks.BeforeRemove) != "" {
		var hookErr error
		result, hookErr = m.runHook(ctx, "before_remove", m.hooks.BeforeRemove, issue, path, nil)
		if hookErr != nil && m.logger != nil {
			m.logger.Warn("before_remove hook failed", "issue_identifier", issue.Identifier, "error", hookErr)
		}
	}
	if err := os.RemoveAll(path); err != nil {
		return result, fmt.Errorf("remove workspace: %w", err)
	}
	return result, nil
}

func SanitizeIssueIdentifier(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "issue"
	}
	var out strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z':
			out.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			out.WriteRune(r)
		case r >= '0' && r <= '9':
			out.WriteRune(r)
		case r == '.' || r == '_' || r == '-':
			out.WriteRune(r)
		default:
			out.WriteRune('_')
		}
	}
	result := strings.Trim(out.String(), "._-")
	if result == "" {
		return "issue"
	}
	return result
}

func EnsureUnderRoot(root, path string) error {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("resolve workspace root: %w", err)
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve workspace path: %w", err)
	}
	rel, err := filepath.Rel(absRoot, absPath)
	if err != nil {
		return fmt.Errorf("compare workspace path: %w", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("workspace path escapes workspace root: root=%s path=%s", absRoot, absPath)
	}
	return nil
}

func (m *Manager) runHook(ctx context.Context, name, script string, issue tracker.Issue, workspacePath string, attempt *int) (*HookResult, error) {
	timeout := m.hooks.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	hookCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	command := exec.CommandContext(hookCtx, "sh", "-lc", script)
	command.Dir = workspacePath
	command.Env = append(os.Environ(), m.hookEnv(issue, workspacePath, attempt)...)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr

	startedAt := time.Now()
	err := command.Run()
	duration := time.Since(startedAt)
	result := &HookResult{
		Name:     name,
		Executed: true,
		ExitCode: 0,
		Duration: duration,
		Stdout:   strings.TrimSpace(stdout.String()),
		Stderr:   strings.TrimSpace(stderr.String()),
	}

	if err != nil {
		result.ExitCode = -1
		if exitErr, ok := err.(*exec.ExitError); ok {
			result.ExitCode = exitErr.ExitCode()
		}
		result.ErrMessage = err.Error()
		return result, err
	}
	return result, nil
}

func (m *Manager) hookEnv(issue tracker.Issue, workspacePath string, attempt *int) []string {
	env := []string{
		"WORKSPACE_PATH=" + workspacePath,
		"WORKFLOW_PATH=" + m.workflowPath,
		"ISSUE_ID=" + issue.ID,
		"ISSUE_IDENTIFIER=" + issue.Identifier,
		"ISSUE_TITLE=" + issue.Title,
		"ISSUE_STATE=" + issue.State,
		"ISSUE_SOURCE_PATH=" + issue.SourcePath,
	}
	if attempt != nil {
		env = append(env, fmt.Sprintf("ISSUE_ATTEMPT=%d", *attempt))
	}
	return env
}
