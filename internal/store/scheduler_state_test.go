package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A state.json with known_reset_epoch, which 0.1.17 before its release
// wrote, loads with the rest of the target; the field is ignored and not
// written again.
func TestKnownResetEpochIsIgnored(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	raw := `{"groups":{},"scheduler":{"codex:1:codex:main":{"last_success_epoch":100,"known_reset_epoch":200,"plan_slot_epoch":300,"closed_slot_epoch":400}}}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	file := &StateFile{Path: path}
	state, fresh, err := file.Load()
	if err != nil || fresh {
		t.Fatalf("fresh %v, err %v", fresh, err)
	}
	ts := state.Scheduler["codex:1:codex:main"]
	if ts == nil || ts.LastSuccessEpoch != 100 || ts.PlanSlotEpoch != 300 || ts.ClosedSlotEpoch != 400 {
		t.Fatalf("target %+v", ts)
	}
	if err := file.Save(state); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "known_reset_epoch") || !strings.Contains(string(saved), `"closed_slot_epoch": 400`) {
		t.Fatalf("saved %s", saved)
	}
}
