package localjson

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/tracker"
)

// LoadFromFile loads one or more normalized issues from a JSON backlog file.
func LoadFromFile(path string) ([]tracker.Issue, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat issue file: %w", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read issue file: %w", err)
	}

	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("parse issue file: %w", err)
	}

	var items []any
	switch typed := decoded.(type) {
	case []any:
		items = typed
	case map[string]any:
		switch {
		case typed["issues"] != nil:
			items = trackerSlice(typed["issues"])
		case typed["tasks"] != nil:
			items = trackerSlice(typed["tasks"])
		default:
			items = []any{typed}
		}
	default:
		return nil, fmt.Errorf("unsupported JSON issue payload in %s", path)
	}

	issues := make([]tracker.Issue, 0, len(items))
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if nested, ok := entry["issue"].(map[string]any); ok {
			entry = nested
		}
		if nested, ok := entry["task"].(map[string]any); ok {
			entry = nested
		}
		issues = append(issues, tracker.NormalizeIssueWithDefaults(entry, path, "local-json", info.ModTime()))
	}

	return issues, nil
}

func trackerSlice(value any) []any {
	switch typed := value.(type) {
	case []any:
		return typed
	default:
		return []any{typed}
	}
}
