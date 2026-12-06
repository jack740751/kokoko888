// Package traffic computes per-user traffic deltas from absolute counters
// and persists un-pushed deltas so restarts never lose or double-count bytes.
//
// Model:
//   - accum[user]  : total bytes ever observed for the user (monotonic).
//   - pushed[user] : total bytes confirmed accepted by the panel.
//   - boxBase[user]: accum value when the current sing-box instance started;
//     live counters restart at 0 on every box restart, so
//     accum = boxBase + liveCounter.
//
// Pending deltas = accum - pushed. Both maps are persisted to pending.json
// after every change.
package traffic

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// Pair is an [upload, download] byte counter pair.
type Pair [2]int64

// Tracker tracks traffic accounting state. Safe for concurrent use.
type Tracker struct {
	mu      sync.Mutex
	path    string
	accum   map[string]Pair
	pushed  map[string]Pair
	boxBase map[string]Pair
	lastRaw map[string]Pair
}

type diskState struct {
	Accum  map[string]Pair `json:"accum"`
	Pushed map[string]Pair `json:"pushed"`
}

// NewTracker creates a tracker persisting state to dataDir/pending.json.
func NewTracker(dataDir string) *Tracker {
	return &Tracker{
		path:    filepath.Join(dataDir, "pending.json"),
		accum:   map[string]Pair{},
		pushed:  map[string]Pair{},
		boxBase: map[string]Pair{},
		lastRaw: map[string]Pair{},
	}
}

// Load restores persisted state (if any). After Load, boxBase = accum so a
// fresh box instance (counters at 0) continues from the right totals.
func (t *Tracker) Load() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	data, err := os.ReadFile(t.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var st diskState
	if err := json.Unmarshal(data, &st); err != nil {
		return err
	}
	if st.Accum != nil {
		t.accum = st.Accum
	}
	if st.Pushed != nil {
		t.pushed = st.Pushed
	}
	for k, v := range t.accum {
		t.boxBase[k] = v
	}
	return nil
}

// Observe folds live absolute counters (since current box start) into accum.
// counters maps userKey -> [upload, download].
func (t *Tracker) Observe(counters map[string]Pair) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for user, raw := range counters {
		base := t.boxBase[user]
		next := Pair{base[0] + raw[0], base[1] + raw[1]}
		// Defensive: never let accum go backwards.
		if cur, ok := t.accum[user]; ok {
			if next[0] < cur[0] {
				next[0] = cur[0]
			}
			if next[1] < cur[1] {
				next[1] = cur[1]
			}
		}
		t.accum[user] = next
		t.lastRaw[user] = raw
	}
	// Prune fully-pushed users no longer present in counters.
	for user := range t.accum {
		if _, seen := counters[user]; seen {
			continue
		}
		if t.accum[user] == t.pushed[user] {
			delete(t.accum, user)
			delete(t.pushed, user)
			delete(t.boxBase, user)
			delete(t.lastRaw, user)
		}
	}
}

// OnBoxRestart must be called right before the old box is closed (after a
// final Observe) so the next box instance's zeroed counters continue from
// the accumulated totals.
func (t *Tracker) OnBoxRestart() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, v := range t.accum {
		t.boxBase[k] = v
	}
	t.lastRaw = map[string]Pair{}
}

// Pending returns the deltas not yet confirmed by the panel (non-zero only),
// plus a snapshot of accum to pass to MarkPushed on success.
func (t *Tracker) Pending() (deltas map[string]Pair, snapshot map[string]Pair) {
	t.mu.Lock()
	defer t.mu.Unlock()
	deltas = map[string]Pair{}
	snapshot = map[string]Pair{}
	for user, acc := range t.accum {
		p := t.pushed[user]
		d := Pair{acc[0] - p[0], acc[1] - p[1]}
		if d[0] < 0 {
			d[0] = 0
		}
		if d[1] < 0 {
			d[1] = 0
		}
		if d != (Pair{}) {
			deltas[user] = d
			snapshot[user] = acc
		}
	}
	return deltas, snapshot
}

// MarkPushed records that the panel accepted the given accum snapshot.
func (t *Tracker) MarkPushed(snapshot map[string]Pair) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for user, acc := range snapshot {
		t.pushed[user] = acc
	}
}

// Save persists accum/pushed to disk atomically.
func (t *Tracker) Save() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	st := diskState{Accum: t.accum, Pushed: t.pushed}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(t.path), 0o700); err != nil {
		return err
	}
	tmp := t.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, t.path)
}
