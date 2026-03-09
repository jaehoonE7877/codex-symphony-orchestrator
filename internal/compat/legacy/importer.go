package legacy

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/observability"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/workspace"
	"gopkg.in/yaml.v3"
)

type ImportResult struct {
	WorkflowPath  string   `json:"workflow_path"`
	IssuePath     string   `json:"issue_path,omitempty"`
	MigrationPath string   `json:"migration_path"`
	Warnings      []string `json:"warnings,omitempty"`
}

func ImportSpec(specPath, outDir string) (ImportResult, error) {
	raw, err := os.ReadFile(specPath)
	if err != nil {
		return ImportResult{}, fmt.Errorf("read legacy team spec: %w", err)
	}

	var spec map[string]any
	if err := json.Unmarshal(raw, &spec); err != nil {
		return ImportResult{}, fmt.Errorf("parse legacy team spec: %w", err)
	}

	if err := observability.EnsureDir(filepath.Join(outDir, "issues")); err != nil {
		return ImportResult{}, err
	}

	agents := toMapSlice(spec["agents"])
	warnings := []string{}
	if len(agents) == 0 {
		warnings = append(warnings, "legacy spec did not contain agents; generated a minimal placeholder workflow")
	}
	if len(agents) > 1 {
		warnings = append(warnings, "multi-agent legacy team collapsed into a single-workflow prompt; manual refinement recommended")
	}

	for _, agent := range agents {
		if getString(agent, "mode") == "resume" {
			warnings = append(warnings, "resume-mode agents are not preserved by the importer")
		}
		if getString(agent, "stage") != "" {
			warnings = append(warnings, "stage ordering is not preserved by the importer")
		}
		if len(toStringSlice(agent["required_paths"])) > 0 || len(toStringSlice(agent["required_non_empty_paths"])) > 0 {
			warnings = append(warnings, "required_paths validation must be re-modeled manually in WORKFLOW.md or downstream checks")
		}
	}

	issueIdentifier := strings.ToUpper(workspace.SanitizeIssueIdentifier(strings.TrimSuffix(filepath.Base(specPath), filepath.Ext(specPath))))
	if issueIdentifier == "" {
		issueIdentifier = "LEGACY_SPEC"
	}

	deliverables := uniqueStrings(toStringSlice(spec["requested_deliverables"]))
	issue := map[string]any{
		"identifier":             issueIdentifier,
		"title":                  "Imported legacy team spec",
		"description":            strings.Join(agentDescriptions(agents), "\n\n"),
		"state":                  "Todo",
		"requested_deliverables": deliverables,
	}

	issuePath := filepath.Join(outDir, "issues", "imported-issue.json")
	if err := observability.WriteJSON(issuePath, issue); err != nil {
		return ImportResult{}, err
	}

	trackerKind := "local-files"
	workflowConfig := map[string]any{
		"tracker": map[string]any{
			"kind":            trackerKind,
			"source_dir":      "./issues",
			"active_states":   []string{"Todo", "In Progress"},
			"terminal_states": []string{"Done", "Closed", "Cancelled"},
		},
		"workspace": map[string]any{
			"root": "./workspaces",
		},
		"agent": map[string]any{
			"max_concurrent_agents": 1,
			"max_turns":             20,
		},
		"codex": map[string]any{
			"command":          "codex app-server",
			"approval_policy":  "never",
			"thread_sandbox":   firstNonEmpty(getString(getMap(spec, "defaults"), "sandbox"), "workspace-write"),
			"model":            getString(getMap(spec, "defaults"), "model"),
			"reasoning_effort": getString(getMap(spec, "defaults"), "reasoning_effort"),
		},
	}

	if hook := getString(getMap(spec, "hooks"), "after_create"); hook != "" {
		workflowConfig["hooks"] = map[string]any{
			"after_create": hook,
		}
	}

	promptBody := buildImportedPrompt(specPath, deliverables, agents)
	workflowPath := filepath.Join(outDir, "WORKFLOW.md")
	if err := writeWorkflow(workflowPath, workflowConfig, promptBody); err != nil {
		return ImportResult{}, err
	}

	migrationPath := filepath.Join(outDir, "MIGRATION.md")
	if err := observability.WriteText(migrationPath, buildMigrationNote("legacy team spec", specPath, warnings)); err != nil {
		return ImportResult{}, err
	}

	return ImportResult{
		WorkflowPath:  workflowPath,
		IssuePath:     issuePath,
		MigrationPath: migrationPath,
		Warnings:      warnings,
	}, nil
}

func ImportQueue(configPath, outDir string) (ImportResult, error) {
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return ImportResult{}, fmt.Errorf("read legacy queue config: %w", err)
	}

	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return ImportResult{}, fmt.Errorf("parse legacy queue config: %w", err)
	}

	if err := observability.EnsureDir(outDir); err != nil {
		return ImportResult{}, err
	}

	trackerCfg := getMap(cfg, "tracker")
	launcherCfg := getMap(cfg, "launcher")
	defaultsCfg := getMap(launcherCfg, "defaults")
	workspaceCfg := getMap(cfg, "workspace")
	hooksCfg := getMap(cfg, "hooks")

	warnings := []string{}
	trackerKind := strings.ToLower(getString(trackerCfg, "kind"))
	switch trackerKind {
	case "mock-json":
		trackerKind = "local-json"
		warnings = append(warnings, "mock-json was converted to local-json")
	case "linear":
		warnings = append(warnings, "linear tracker was preserved in the workflow file but is not supported by this v1 implementation")
	case "local-json", "local-files":
	default:
		warnings = append(warnings, fmt.Sprintf("unsupported tracker kind %q was preserved for manual migration", trackerKind))
	}

	workflowConfig := map[string]any{
		"tracker": map[string]any{
			"kind":            trackerKind,
			"source_file":     getString(trackerCfg, "source_file"),
			"source_dir":      getString(trackerCfg, "source_dir"),
			"include_globs":   toStringSlice(trackerCfg["include_globs"]),
			"recurse":         boolOrDefault(trackerCfg["recurse"], true),
			"active_states":   toStringSlice(trackerCfg["active_states"]),
			"terminal_states": toStringSlice(trackerCfg["terminal_states"]),
			"project_slug":    getString(trackerCfg, "project_slug"),
			"endpoint":        getString(trackerCfg, "endpoint"),
			"api_key":         getString(trackerCfg, "api_key"),
		},
		"workspace": map[string]any{
			"root": firstNonEmpty(getString(workspaceCfg, "root"), "./workspaces"),
		},
		"hooks": map[string]any{
			"after_create": getString(hooksCfg, "after_create"),
		},
		"agent": map[string]any{
			"max_concurrent_agents": intOrDefault(launcherCfg["max_concurrent_issues"], 1),
			"max_turns":             20,
		},
		"codex": map[string]any{
			"command":          "codex app-server",
			"approval_policy":  "never",
			"thread_sandbox":   firstNonEmpty(getString(defaultsCfg, "sandbox"), "workspace-write"),
			"model":            getString(defaultsCfg, "model"),
			"reasoning_effort": getString(defaultsCfg, "reasoning_effort"),
		},
	}

	workflowPath := filepath.Join(outDir, "WORKFLOW.md")
	promptBody := "You are working on issue {{ issue.identifier }}.\n\nTitle: {{ issue.title }}\n\nDescription:\n{{ issue.description }}\n"
	if err := writeWorkflow(workflowPath, workflowConfig, promptBody); err != nil {
		return ImportResult{}, err
	}

	migrationPath := filepath.Join(outDir, "MIGRATION.md")
	if err := observability.WriteText(migrationPath, buildMigrationNote("legacy queue config", configPath, warnings)); err != nil {
		return ImportResult{}, err
	}

	return ImportResult{
		WorkflowPath:  workflowPath,
		MigrationPath: migrationPath,
		Warnings:      warnings,
	}, nil
}

func buildImportedPrompt(specPath string, deliverables []string, agents []map[string]any) string {
	lines := []string{
		"You are working on issue {{ issue.identifier }}.",
		"",
		"Title: {{ issue.title }}",
		"",
		"Description:",
		"{{ issue.description }}",
		"",
		"Imported from legacy team spec: " + filepath.Base(specPath),
	}
	if len(deliverables) > 0 {
		lines = append(lines, "", "Requested deliverables:", "- "+strings.Join(deliverables, "\n- "))
	}
	if len(agents) > 0 {
		lines = append(lines, "", "Collapsed legacy agent tasks:")
		for _, line := range agentDescriptions(agents) {
			lines = append(lines, "- "+line)
		}
	}
	lines = append(lines, "", "Use the issue description and migration note to preserve intent while simplifying the original multi-worker design into one app-server workflow.")
	return strings.Join(lines, "\n")
}

func buildMigrationNote(kind, sourcePath string, warnings []string) string {
	lines := []string{
		"# Migration Note",
		"",
		"- source_type: " + kind,
		"- source_path: `" + sourcePath + "`",
		"",
		"## What Was Preserved",
		"",
		"- basic workspace root and after-create bootstrap intent",
		"- tracker source settings when they map cleanly to the new workflow contract",
		"- baseline Codex model, sandbox, and reasoning preferences",
		"",
		"## Manual Follow-up",
		"",
		"- re-check prompt intent and acceptance criteria",
		"- re-model reviewer/fixer loops explicitly if the old flow depended on multiple workers",
		"- review unsupported or warning-marked fields before production use",
	}
	if len(warnings) > 0 {
		lines = append(lines, "", "## Warnings", "")
		for _, warning := range warnings {
			lines = append(lines, "- "+warning)
		}
	}
	return strings.Join(lines, "\n")
}

func writeWorkflow(path string, frontMatter map[string]any, promptBody string) error {
	encoded, err := yaml.Marshal(frontMatter)
	if err != nil {
		return fmt.Errorf("marshal workflow front matter: %w", err)
	}
	content := strings.TrimSpace(strings.Join([]string{
		"---",
		strings.TrimSpace(string(encoded)),
		"---",
		"",
		strings.TrimSpace(promptBody),
		"",
	}, "\n"))
	return observability.WriteText(path, content+"\n")
}

func agentDescriptions(agents []map[string]any) []string {
	result := make([]string, 0, len(agents))
	for _, agent := range agents {
		name := firstNonEmpty(getString(agent, "name"), "worker")
		task := firstNonEmpty(getString(agent, "task"), getString(agent, "prompt"), "manual review required")
		result = append(result, fmt.Sprintf("%s: %s", name, task))
	}
	return result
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

func getString(raw map[string]any, key string) string {
	if raw == nil {
		return ""
	}
	if value, ok := raw[key]; ok && value != nil {
		return strings.TrimSpace(fmt.Sprint(value))
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func toStringSlice(value any) []string {
	switch typed := value.(type) {
	case nil:
		return nil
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

func toMapSlice(value any) []map[string]any {
	switch typed := value.(type) {
	case []any:
		result := make([]map[string]any, 0, len(typed))
		for _, item := range typed {
			if entry, ok := item.(map[string]any); ok {
				result = append(result, entry)
			}
		}
		return result
	default:
		return nil
	}
}

func boolOrDefault(value any, fallback bool) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return typed == "true"
	default:
		return fallback
	}
}

func intOrDefault(value any, fallback int) int {
	switch typed := value.(type) {
	case int:
		return typed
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

func uniqueStrings(values []string) []string {
	seen := map[string]struct{}{}
	result := make([]string, 0, len(values))
	for _, item := range values {
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		result = append(result, item)
	}
	return result
}
