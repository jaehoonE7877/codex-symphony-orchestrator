package orchestrator

import (
	"testing"
	"time"

	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/config"
	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/tracker"
)

func TestSelectCandidatesFiltersAndSortsIssues(t *testing.T) {
	t.Parallel()

	cfg := &config.RuntimeConfig{
		Tracker: config.TrackerConfig{
			ActiveStates:   []string{"Todo", "In Progress"},
			TerminalStates: []string{"Done", "Closed"},
		},
	}
	now := time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC)

	completed := tracker.Issue{Identifier: "DONE-1", Title: "Done", State: "Todo"}
	future := now.Add(2 * time.Hour)
	state := &PersistedState{
		Issues: map[string]*PersistedIssue{
			"DONE-1": {
				LastSuccessFingerprint: completed.Fingerprint(),
			},
			"BACKOFF-1": {
				NextEligibleAt: &future,
			},
		},
	}

	autoFalse := false
	issues := []tracker.Issue{
		{Identifier: "BLOCKER-1", Title: "Blocker", State: "Backlog"},
		{Identifier: "DEPENDENT-1", Title: "Dependent", State: "Todo", BlockedBy: []tracker.Blocker{{Identifier: "BLOCKER-1"}}},
		completed,
		{Identifier: "RUNNING-1", Title: "Running", State: "Todo"},
		{Identifier: "INACTIVE-1", Title: "Inactive", State: "Backlog"},
		{Identifier: "TERMINAL-1", Title: "Terminal", State: "Done"},
		{Identifier: "BACKOFF-1", Title: "Backoff", State: "Todo"},
		{Identifier: "AUTO-OFF-1", Title: "Manual", State: "Todo", AutoRun: &autoFalse},
		{Identifier: "LATE-P1", Title: "Late", State: "Todo", Priority: 1, CreatedAt: "2026-03-01T12:00:00Z"},
		{Identifier: "EARLY-P1", Title: "Early", State: "Todo", Priority: 1, CreatedAt: "2026-02-01T12:00:00Z"},
		{Identifier: "ZERO-P", Title: "Zero", State: "Todo", Priority: 0, CreatedAt: "2026-01-01T12:00:00Z"},
	}
	running := map[string]struct{}{
		"RUNNING-1": {},
	}

	candidates := selectCandidates(cfg, issues, state, running, now)
	if len(candidates) != 3 {
		t.Fatalf("len(candidates) = %d, want 3; got %#v", len(candidates), candidates)
	}

	got := []string{candidates[0].Identifier, candidates[1].Identifier, candidates[2].Identifier}
	want := []string{"EARLY-P1", "LATE-P1", "ZERO-P"}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("candidates[%d] = %q, want %q (full=%v)", index, got[index], want[index], got)
		}
	}
}

func TestNextBackoffCapsAtConfiguredMaximum(t *testing.T) {
	t.Parallel()

	if got := nextBackoff(2*time.Minute, 0); got != 0 {
		t.Fatalf("nextBackoff(0 failures) = %s, want 0", got)
	}
	if got := nextBackoff(2*time.Minute, 1); got != 10*time.Second {
		t.Fatalf("nextBackoff(1 failure) = %s", got)
	}
	if got := nextBackoff(45*time.Second, 4); got != 45*time.Second {
		t.Fatalf("nextBackoff(cap) = %s, want 45s", got)
	}
}
