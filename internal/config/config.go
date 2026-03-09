package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/tracker"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/workflow"
)

type RuntimeConfig struct {
	Document       workflow.Document
	WorkflowDir    string
	PromptTemplate string
	Tracker        TrackerConfig
	Polling        PollingConfig
	Workspace      WorkspaceConfig
	Hooks          HooksConfig
	Agent          AgentConfig
	Codex          CodexConfig
}

type TrackerConfig struct {
	Kind           string
	SourceFile     string
	SourceDir      string
	IncludeGlobs   []string
	Recurse        bool
	ActiveStates   []string
	TerminalStates []string
	ProjectSlug    string
	Endpoint       string
	APIKey         string
}

type PollingConfig struct {
	Interval time.Duration
}

type WorkspaceConfig struct {
	Root string
}

type HooksConfig struct {
	AfterCreate  string
	BeforeRun    string
	AfterRun     string
	BeforeRemove string
	Timeout      time.Duration
}

type AgentConfig struct {
	MaxConcurrentAgents        int
	MaxRetryBackoff            time.Duration
	MaxTurns                   int
	MaxConcurrentAgentsByState map[string]int
}

type CodexConfig struct {
	Command               string
	ApprovalPolicy        any
	ThreadSandbox         string
	TurnSandboxPolicy     map[string]any
	TurnTimeout           time.Duration
	ReadTimeout           time.Duration
	StallTimeout          time.Duration
	Model                 string
	ServiceTier           string
	ReasoningEffort       string
	BaseInstructions      string
	DeveloperInstructions string
	Ephemeral             bool
}

type Loader struct {
	path    string
	mu      sync.Mutex
	current *RuntimeConfig
}

func NewLoader(path string) *Loader {
	return &Loader{path: path}
}

func (l *Loader) Load() (*RuntimeConfig, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	cfg, err := Load(l.path)
	if err != nil {
		return nil, err
	}
	l.current = cfg
	return cfg, nil
}

func (l *Loader) Reload() (*RuntimeConfig, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	cfg, err := Load(l.path)
	if err != nil {
		if l.current != nil {
			return l.current, false, err
		}
		return nil, false, err
	}

	changed := l.current == nil || l.current.Document.Hash != cfg.Document.Hash
	l.current = cfg
	return cfg, changed, nil
}

func (l *Loader) Current() *RuntimeConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.current
}

func Load(path string) (*RuntimeConfig, error) {
	document, err := workflow.Load(path)
	if err != nil {
		return nil, err
	}

	workflowDir := filepath.Dir(document.Path)
	raw := document.RawConfig

	cfg := &RuntimeConfig{
		Document:       document,
		WorkflowDir:    workflowDir,
		PromptTemplate: document.PromptTemplate,
		Tracker: TrackerConfig{
			Kind:           strings.ToLower(strings.TrimSpace(getString(getMap(raw, "tracker"), "kind"))),
			SourceFile:     resolvePath(workflowDir, getString(getMap(raw, "tracker"), "source_file"), true),
			SourceDir:      resolvePath(workflowDir, getString(getMap(raw, "tracker"), "source_dir"), true),
			IncludeGlobs:   getStringList(getMap(raw, "tracker"), "include_globs"),
			Recurse:        getBool(getMap(raw, "tracker"), "recurse", true),
			ActiveStates:   defaultStringList(getStringList(getMap(raw, "tracker"), "active_states"), []string{"Todo", "In Progress"}),
			TerminalStates: defaultStringList(getStringList(getMap(raw, "tracker"), "terminal_states"), []string{"Closed", "Cancelled", "Canceled", "Duplicate", "Done"}),
			ProjectSlug:    getString(getMap(raw, "tracker"), "project_slug"),
			Endpoint:       firstNonEmpty(getString(getMap(raw, "tracker"), "endpoint"), "https://api.linear.app/graphql"),
			APIKey:         resolveEnvString(getString(getMap(raw, "tracker"), "api_key"), "LINEAR_API_KEY"),
		},
		Polling: PollingConfig{
			Interval: durationMillis(getMap(raw, "polling"), "interval_ms", 30*time.Second),
		},
		Workspace: WorkspaceConfig{
			Root: defaultWorkspaceRoot(workflowDir, getString(getMap(raw, "workspace"), "root")),
		},
		Hooks: HooksConfig{
			AfterCreate:  getString(getMap(raw, "hooks"), "after_create"),
			BeforeRun:    getString(getMap(raw, "hooks"), "before_run"),
			AfterRun:     getString(getMap(raw, "hooks"), "after_run"),
			BeforeRemove: getString(getMap(raw, "hooks"), "before_remove"),
			Timeout:      durationMillis(getMap(raw, "hooks"), "timeout_ms", 60*time.Second),
		},
		Agent: AgentConfig{
			MaxConcurrentAgents:        intOrDefault(getMap(raw, "agent"), "max_concurrent_agents", 10),
			MaxRetryBackoff:            durationMillis(getMap(raw, "agent"), "max_retry_backoff_ms", 5*time.Minute),
			MaxTurns:                   intOrDefault(getMap(raw, "agent"), "max_turns", 20),
			MaxConcurrentAgentsByState: getStateLimits(getMap(raw, "agent"), "max_concurrent_agents_by_state"),
		},
		Codex: CodexConfig{
			Command:               firstNonEmpty(getString(getMap(raw, "codex"), "command"), "codex app-server"),
			ApprovalPolicy:        getAny(getMap(raw, "codex"), "approval_policy", "never"),
			ThreadSandbox:         firstNonEmpty(getString(getMap(raw, "codex"), "thread_sandbox"), "workspace-write"),
			TurnSandboxPolicy:     getMap(getMap(raw, "codex"), "turn_sandbox_policy"),
			TurnTimeout:           durationMillis(getMap(raw, "codex"), "turn_timeout_ms", time.Hour),
			ReadTimeout:           durationMillis(getMap(raw, "codex"), "read_timeout_ms", 5*time.Second),
			StallTimeout:          durationMillis(getMap(raw, "codex"), "stall_timeout_ms", 5*time.Minute),
			Model:                 getString(getMap(raw, "codex"), "model"),
			ServiceTier:           getString(getMap(raw, "codex"), "service_tier"),
			ReasoningEffort:       getString(getMap(raw, "codex"), "reasoning_effort"),
			BaseInstructions:      getString(getMap(raw, "codex"), "base_instructions"),
			DeveloperInstructions: getString(getMap(raw, "codex"), "developer_instructions"),
			Ephemeral:             getBool(getMap(raw, "codex"), "ephemeral", false),
		},
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *RuntimeConfig) Validate() error {
	if c.Document.Path == "" {
		return fmt.Errorf("missing workflow file")
	}
	if strings.TrimSpace(c.Tracker.Kind) == "" {
		return fmt.Errorf("workflow validation failed: tracker.kind is required")
	}
	switch c.Tracker.Kind {
	case "local-json":
		if strings.TrimSpace(c.Tracker.SourceFile) == "" {
			return fmt.Errorf("workflow validation failed: tracker.source_file is required for local-json")
		}
	case "local-files":
		if strings.TrimSpace(c.Tracker.SourceDir) == "" {
			return fmt.Errorf("workflow validation failed: tracker.source_dir is required for local-files")
		}
	default:
		return fmt.Errorf("workflow validation failed: unsupported tracker.kind %q", c.Tracker.Kind)
	}
	if strings.TrimSpace(c.Workspace.Root) == "" {
		return fmt.Errorf("workflow validation failed: workspace.root is required")
	}
	if strings.TrimSpace(c.Codex.Command) == "" {
		return fmt.Errorf("workflow validation failed: codex.command is required")
	}
	return nil
}

func (c *RuntimeConfig) RuntimeRoot() string {
	return filepath.Join(c.Workspace.Root, "_orchestrator")
}

func (c *RuntimeConfig) RenderPrompt(issue tracker.Issue, attempt *int) (string, error) {
	templateText := strings.TrimSpace(c.PromptTemplate)
	if templateText == "" {
		templateText = "You are working on issue {{ issue.identifier }}.\n\nTitle: {{ issue.title }}\n\nDescription:\n{{ issue.description }}"
	}
	context := map[string]any{
		"issue": issue.TemplateContext(),
	}
	if attempt != nil {
		context["attempt"] = *attempt
	} else {
		context["attempt"] = nil
	}
	return workflow.RenderStrict(templateText, context)
}

func (c *RuntimeConfig) MarshalJSON() ([]byte, error) {
	type alias RuntimeConfig
	return json.Marshal((*alias)(c))
}

func getMap(raw map[string]any, key string) map[string]any {
	if raw == nil {
		return map[string]any{}
	}
	value, ok := raw[key]
	if !ok || value == nil {
		return map[string]any{}
	}
	typed, ok := value.(map[string]any)
	if !ok {
		return map[string]any{}
	}
	return typed
}

func getAny(raw map[string]any, key string, fallback any) any {
	if raw == nil {
		return fallback
	}
	if value, ok := raw[key]; ok && value != nil {
		return value
	}
	return fallback
}

func getString(raw map[string]any, key string) string {
	if raw == nil {
		return ""
	}
	value, ok := raw[key]
	if !ok || value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}

func getStringList(raw map[string]any, key string) []string {
	if raw == nil {
		return nil
	}
	value, ok := raw[key]
	if !ok || value == nil {
		return nil
	}
	switch typed := value.(type) {
	case []any:
		result := make([]string, 0, len(typed))
		for _, item := range typed {
			text := strings.TrimSpace(fmt.Sprint(item))
			if text != "" {
				result = append(result, text)
			}
		}
		return result
	case []string:
		return typed
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil
		}
		parts := strings.Split(typed, ",")
		result := make([]string, 0, len(parts))
		for _, item := range parts {
			text := strings.TrimSpace(item)
			if text != "" {
				result = append(result, text)
			}
		}
		return result
	default:
		return nil
	}
}

func defaultStringList(value []string, fallback []string) []string {
	if len(value) == 0 {
		return append([]string(nil), fallback...)
	}
	return value
}

func getBool(raw map[string]any, key string, fallback bool) bool {
	if raw == nil {
		return fallback
	}
	value, ok := raw[key]
	if !ok || value == nil {
		return fallback
	}
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		parsed, err := strconv.ParseBool(strings.TrimSpace(typed))
		if err == nil {
			return parsed
		}
	}
	return fallback
}

func intOrDefault(raw map[string]any, key string, fallback int) int {
	if raw == nil {
		return fallback
	}
	value, ok := raw[key]
	if !ok || value == nil {
		return fallback
	}
	switch typed := value.(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(typed))
		if err == nil {
			return parsed
		}
	}
	return fallback
}

func durationMillis(raw map[string]any, key string, fallback time.Duration) time.Duration {
	value := intOrDefault(raw, key, int(fallback/time.Millisecond))
	if value <= 0 {
		return fallback
	}
	return time.Duration(value) * time.Millisecond
}

func getStateLimits(raw map[string]any, key string) map[string]int {
	result := map[string]int{}
	if raw == nil {
		return result
	}
	value, ok := raw[key]
	if !ok || value == nil {
		return result
	}
	typed, ok := value.(map[string]any)
	if !ok {
		return result
	}
	for state, rawLimit := range typed {
		limit := intOrDefault(map[string]any{"value": rawLimit}, "value", 0)
		if limit > 0 {
			result[strings.ToLower(strings.TrimSpace(state))] = limit
		}
	}
	return result
}

func defaultWorkspaceRoot(baseDir, configured string) string {
	if strings.TrimSpace(configured) == "" {
		return filepath.Join(os.TempDir(), "symphony_workspaces")
	}
	return resolvePath(baseDir, configured, false)
}

func resolvePath(baseDir, value string, allowEmpty bool) string {
	value = strings.TrimSpace(value)
	if value == "" {
		if allowEmpty {
			return ""
		}
		return ""
	}
	if strings.HasPrefix(value, "$") && !strings.Contains(value, string(os.PathSeparator)) {
		value = os.Getenv(strings.TrimPrefix(value, "$"))
	}
	if strings.HasPrefix(value, "~") {
		home, err := os.UserHomeDir()
		if err == nil {
			switch value {
			case "~":
				value = home
			default:
				value = filepath.Join(home, strings.TrimPrefix(value, "~/"))
			}
		}
	}
	if filepath.IsAbs(value) {
		return filepath.Clean(value)
	}
	return filepath.Clean(filepath.Join(baseDir, value))
}

func resolveEnvString(value, fallbackEnv string) string {
	value = strings.TrimSpace(value)
	switch {
	case value == "":
		return strings.TrimSpace(os.Getenv(fallbackEnv))
	case strings.HasPrefix(value, "$"):
		return strings.TrimSpace(os.Getenv(strings.TrimPrefix(value, "$")))
	default:
		return value
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
