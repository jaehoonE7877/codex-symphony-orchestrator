package tracker

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Blocker describes a dependency on another issue.
type Blocker struct {
	ID         string `json:"id,omitempty"`
	Identifier string `json:"identifier,omitempty"`
	State      string `json:"state,omitempty"`
}

// Issue is the normalized issue contract used by the orchestrator.
type Issue struct {
	ID                    string    `json:"id"`
	Identifier            string    `json:"identifier"`
	Title                 string    `json:"title"`
	Description           string    `json:"description,omitempty"`
	Priority              int       `json:"priority,omitempty"`
	State                 string    `json:"state"`
	Labels                []string  `json:"labels,omitempty"`
	BlockedBy             []Blocker `json:"blocked_by,omitempty"`
	RequestedDeliverables []string  `json:"requested_deliverables,omitempty"`
	AutoRun               *bool     `json:"auto_run,omitempty"`
	SourcePath            string    `json:"source_path,omitempty"`
	SourceKind            string    `json:"source_kind,omitempty"`
	CreatedAt             string    `json:"created_at,omitempty"`
	UpdatedAt             string    `json:"updated_at,omitempty"`
}

func (i Issue) Fingerprint() string {
	payload, _ := json.Marshal(i)
	return string(payload)
}

func (i Issue) IsAutoRunnable() bool {
	if i.AutoRun == nil {
		return true
	}
	return *i.AutoRun
}

func (i Issue) CreatedAtTime() time.Time {
	return parseTimeOrZero(i.CreatedAt)
}

func (i Issue) UpdatedAtTime() time.Time {
	return parseTimeOrZero(i.UpdatedAt)
}

func (i Issue) TemplateContext() map[string]any {
	return map[string]any{
		"id":                     i.ID,
		"identifier":             i.Identifier,
		"title":                  i.Title,
		"description":            i.Description,
		"priority":               i.Priority,
		"state":                  i.State,
		"labels":                 i.Labels,
		"blocked_by":             i.BlockedBy,
		"requested_deliverables": i.RequestedDeliverables,
		"auto_run":               i.AutoRun,
		"source_path":            i.SourcePath,
		"source_kind":            i.SourceKind,
		"created_at":             i.CreatedAt,
		"updated_at":             i.UpdatedAt,
	}
}

func NormalizeIssue(raw map[string]any) Issue {
	identifier := firstString(raw, "identifier", "id", "key")
	title := firstNonEmpty(str(raw["title"]), str(raw["name"]), identifier)
	state := firstNonEmpty(str(raw["state"]), "Todo")

	issue := Issue{
		ID:                    firstNonEmpty(str(raw["id"]), identifier),
		Identifier:            identifier,
		Title:                 title,
		Description:           firstNonEmpty(str(raw["description"]), str(raw["body"])),
		Priority:              intValue(raw["priority"]),
		State:                 state,
		Labels:                uniqueStrings(sliceValue(raw["labels"])),
		BlockedBy:             normalizeBlockers(raw["blocked_by"]),
		RequestedDeliverables: uniqueStrings(sliceValue(firstNonNil(raw["requested_deliverables"], raw["deliverables"]))),
		AutoRun:               boolPtr(raw["auto_run"]),
		SourcePath:            str(raw["source_path"]),
		SourceKind:            str(raw["source_kind"]),
		CreatedAt:             firstNonEmpty(str(raw["created_at"])),
		UpdatedAt:             firstNonEmpty(str(raw["updated_at"]), str(raw["created_at"])),
	}

	if issue.SourcePath != "" {
		issue.SourcePath = filepath.Clean(issue.SourcePath)
	}
	return issue
}

func NormalizeIssueWithDefaults(raw map[string]any, sourcePath, sourceKind string, modTime time.Time) Issue {
	if _, ok := raw["source_path"]; !ok && sourcePath != "" {
		raw["source_path"] = sourcePath
	}
	if _, ok := raw["source_kind"]; !ok && sourceKind != "" {
		raw["source_kind"] = sourceKind
	}
	if _, ok := raw["updated_at"]; !ok && !modTime.IsZero() {
		raw["updated_at"] = modTime.UTC().Format(time.RFC3339)
	}
	if _, ok := raw["created_at"]; !ok && !modTime.IsZero() {
		raw["created_at"] = modTime.UTC().Format(time.RFC3339)
	}
	return NormalizeIssue(raw)
}

func normalizeBlockers(value any) []Blocker {
	var blockers []Blocker
	for _, item := range sliceValue(value) {
		switch typed := item.(type) {
		case string:
			blockers = append(blockers, Blocker{Identifier: strings.TrimSpace(typed)})
		case map[string]any:
			blockers = append(blockers, Blocker{
				ID:         firstString(typed, "id"),
				Identifier: firstString(typed, "identifier", "key", "id"),
				State:      str(typed["state"]),
			})
		}
	}
	return blockers
}

func TerminalState(state string, terminal []string) bool {
	state = normalizeState(state)
	for _, candidate := range terminal {
		if normalizeState(candidate) == state {
			return true
		}
	}
	return false
}

func ActiveState(state string, active []string) bool {
	state = normalizeState(state)
	for _, candidate := range active {
		if normalizeState(candidate) == state {
			return true
		}
	}
	return false
}

func normalizeState(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func parseTimeOrZero(value string) time.Time {
	if strings.TrimSpace(value) == "" {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}
	}
	return parsed.UTC()
}

func firstString(raw map[string]any, keys ...string) string {
	for _, key := range keys {
		if text := str(raw[key]); strings.TrimSpace(text) != "" {
			return text
		}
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

func firstNonNil(values ...any) any {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func str(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(typed)
	case fmt.Stringer:
		return strings.TrimSpace(typed.String())
	case json.Number:
		return typed.String()
	default:
		return strings.TrimSpace(fmt.Sprint(value))
	}
}

func intValue(value any) int {
	switch typed := value.(type) {
	case nil:
		return 0
	case int:
		return typed
	case int32:
		return int(typed)
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	case json.Number:
		v, err := typed.Int64()
		if err == nil {
			return int(v)
		}
	case string:
		v, err := strconv.Atoi(strings.TrimSpace(typed))
		if err == nil {
			return v
		}
	}
	return 0
}

func boolPtr(value any) *bool {
	switch typed := value.(type) {
	case nil:
		return nil
	case bool:
		return &typed
	case string:
		parsed, err := strconv.ParseBool(strings.TrimSpace(typed))
		if err == nil {
			return &parsed
		}
	}
	return nil
}

func sliceValue(value any) []any {
	switch typed := value.(type) {
	case nil:
		return nil
	case []any:
		return typed
	case []string:
		result := make([]any, 0, len(typed))
		for _, item := range typed {
			result = append(result, item)
		}
		return result
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil
		}
		parts := strings.Split(typed, ",")
		result := make([]any, 0, len(parts))
		for _, item := range parts {
			result = append(result, strings.TrimSpace(item))
		}
		return result
	default:
		return []any{typed}
	}
}

func uniqueStrings(values []any) []string {
	if len(values) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	result := make([]string, 0, len(values))
	for _, item := range values {
		text := str(item)
		if text == "" {
			continue
		}
		if _, ok := seen[text]; ok {
			continue
		}
		seen[text] = struct{}{}
		result = append(result, text)
	}
	return result
}
