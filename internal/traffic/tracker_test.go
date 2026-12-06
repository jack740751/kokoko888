package traffic

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeltaComputation(t *testing.T) {
	tr := NewTracker(t.TempDir())

	tr.Observe(map[string]Pair{"1": {100, 200}, "2": {50, 60}})
	deltas, snap := tr.Pending()
	if deltas["1"] != (Pair{100, 200}) || deltas["2"] != (Pair{50, 60}) {
		t.Fatalf("deltas = %v", deltas)
	}

	// Successful push: pending cleared.
	tr.MarkPushed(snap)
	deltas, _ = tr.Pending()
	if len(deltas) != 0 {
		t.Fatalf("expected no deltas after push, got %v", deltas)
	}

	// More traffic on same box instance.
	tr.Observe(map[string]Pair{"1": {150, 260}, "2": {50, 60}})
	deltas, snap = tr.Pending()
	if deltas["1"] != (Pair{50, 60}) {
		t.Fatalf("delta for user 1 = %v, want [50 60]", deltas["1"])
	}
	if _, ok := deltas["2"]; ok {
		t.Fatalf("user 2 should have no delta, got %v", deltas["2"])
	}
	tr.MarkPushed(snap)
}

func TestBoxRestartPreservesTotals(t *testing.T) {
	tr := NewTracker(t.TempDir())

	tr.Observe(map[string]Pair{"1": {1000, 2000}})
	_, snap := tr.Pending()
	tr.MarkPushed(snap)

	// Box restarts: counters reset to 0, then grow again.
	tr.OnBoxRestart()
	tr.Observe(map[string]Pair{"1": {10, 20}})
	deltas, _ := tr.Pending()
	if deltas["1"] != (Pair{10, 20}) {
		t.Fatalf("after restart delta = %v, want [10 20]", deltas["1"])
	}
}

func TestPersistenceRoundTrip(t *testing.T) {
	dir := t.TempDir()
	tr := NewTracker(dir)
	tr.Observe(map[string]Pair{"7": {300, 400}})
	// Push only partially: mark nothing pushed, then save (simulating crash
	// after observing but before a successful push).
	if err := tr.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pending.json")); err != nil {
		t.Fatalf("pending.json missing: %v", err)
	}

	tr2 := NewTracker(dir)
	if err := tr2.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	deltas, snap := tr2.Pending()
	if deltas["7"] != (Pair{300, 400}) {
		t.Fatalf("restored delta = %v, want [300 400]", deltas["7"])
	}
	tr2.MarkPushed(snap)
	if err := tr2.Save(); err != nil {
		t.Fatalf("Save2: %v", err)
	}

	// After restart + push, fresh counters continue from accum.
	tr2.Observe(map[string]Pair{"7": {5, 5}})
	deltas, _ = tr2.Pending()
	if deltas["7"] != (Pair{5, 5}) {
		t.Fatalf("post-restore delta = %v, want [5 5]", deltas["7"])
	}
}

func TestNoDoubleCountAfterFailedPush(t *testing.T) {
	tr := NewTracker(t.TempDir())
	tr.Observe(map[string]Pair{"1": {100, 100}})
	deltas, _ := tr.Pending()
	if deltas["1"] != (Pair{100, 100}) {
		t.Fatalf("delta = %v", deltas["1"])
	}
	// Push fails: MarkPushed NOT called. Next cycle observes more traffic.
	tr.Observe(map[string]Pair{"1": {130, 140}})
	deltas, snap := tr.Pending()
	if deltas["1"] != (Pair{130, 140}) {
		t.Fatalf("retry delta = %v, want full [130 140]", deltas["1"])
	}
	tr.MarkPushed(snap)
	deltas, _ = tr.Pending()
	if len(deltas) != 0 {
		t.Fatalf("expected empty after success, got %v", deltas)
	}
}

func TestCounterNeverGoesBackwards(t *testing.T) {
	tr := NewTracker(t.TempDir())
	tr.Observe(map[string]Pair{"1": {100, 100}})
	// Anomalous smaller reading must not reduce accum.
	tr.Observe(map[string]Pair{"1": {50, 50}})
	deltas, _ := tr.Pending()
	if deltas["1"] != (Pair{100, 100}) {
		t.Fatalf("delta = %v, want [100 100]", deltas["1"])
	}
}
