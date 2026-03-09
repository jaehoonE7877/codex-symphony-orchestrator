package orchestrator

import (
	"sort"
	"strings"
	"time"

	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/config"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/tracker"
)

func selectCandidates(cfg *config.RuntimeConfig, issues []tracker.Issue, state *PersistedState, running map[string]struct{}, now time.Time) []tracker.Issue {
	issueMap := make(map[string]tracker.Issue, len(issues))
	for _, issue := range issues {
		issueMap[issue.Identifier] = issue
	}

	filtered := make([]tracker.Issue, 0, len(issues))
	for _, issue := range issues {
		if issue.Identifier == "" || issue.Title == "" || issue.State == "" {
			continue
		}
		if !issue.IsAutoRunnable() {
			continue
		}
		if tracker.TerminalState(issue.State, cfg.Tracker.TerminalStates) {
			continue
		}
		if !tracker.ActiveState(issue.State, cfg.Tracker.ActiveStates) {
			continue
		}
		if _, ok := running[issue.Identifier]; ok {
			continue
		}

		record := ensureIssueState(state, issue.Identifier)
		record.LastState = issue.State
		record.LastIssueFingerprint = issue.Fingerprint()
		if record.NextEligibleAt != nil && now.Before(record.NextEligibleAt.UTC()) {
			continue
		}
		if shouldSkipCompleted(issue, record) {
			continue
		}
		if blockedByDependencies(issue, issueMap, state, cfg) {
			continue
		}
		filtered = append(filtered, issue)
	}

	sort.SliceStable(filtered, func(i, j int) bool {
		leftPriority := filtered[i].Priority
		rightPriority := filtered[j].Priority
		if leftPriority <= 0 {
			leftPriority = 999
		}
		if rightPriority <= 0 {
			rightPriority = 999
		}
		if leftPriority != rightPriority {
			return leftPriority < rightPriority
		}

		leftCreated := filtered[i].CreatedAtTime()
		if leftCreated.IsZero() {
			leftCreated = filtered[i].UpdatedAtTime()
		}
		rightCreated := filtered[j].CreatedAtTime()
		if rightCreated.IsZero() {
			rightCreated = filtered[j].UpdatedAtTime()
		}
		switch {
		case leftCreated.IsZero() && rightCreated.IsZero():
		case leftCreated.IsZero():
			return false
		case rightCreated.IsZero():
			return true
		case !leftCreated.Equal(rightCreated):
			return leftCreated.Before(rightCreated)
		}

		return strings.Compare(filtered[i].Identifier, filtered[j].Identifier) < 0
	})

	return filtered
}
