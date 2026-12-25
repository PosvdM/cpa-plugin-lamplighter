package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func savedState(t *testing.T) (*StateFile, []byte) {
	t.Helper()
	f := &StateFile{Path: filepath.Join(t.TempDir(), "state.json")}
	st := NewState()
	st.Credential("codex/1").Reason = "auth"
	st.Target("t").ConsecutiveFailures = 3
	if err := f.Save(st); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(f.Path)
	if err != nil {
		t.Fatal(err)
	}
	return f, raw
}

func TestStateFileLoadReadErrorGivesNoState(t *testing.T) {
	f := &StateFile{Path: filepath.Join(t.TempDir(), "state.json")}
	// A directory in place of the file makes reading fail with an error other
	// than "not exist" on every platform.
	if err := os.Mkdir(f.Path, 0o700); err != nil {
		t.Fatal(err)
	}
	state, fresh, err := f.Load()
	if !errors.Is(err, ErrStateUnreadable) {
		t.Fatalf("err = %v, want ErrStateUnreadable", err)
	}
	if state != nil || fresh {
		t.Fatalf("state = %v, fresh = %v; want nil, false", state, fresh)
	}
}

func TestStateFileLoadCorruptMovesFileAside(t *testing.T) {
	f, raw := savedState(t)
	broken := raw[:len(raw)/2]
	if err := os.WriteFile(f.Path, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	state, fresh, err := f.Load()
	if !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("err = %v, want ErrStateCorrupt", err)
	}
	if state == nil || !fresh || len(state.Credentials) != 0 {
		t.Fatalf("state = %+v, fresh = %v; want an empty fresh state", state, fresh)
	}
	if _, err := os.Stat(f.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state.json still exists: %v", err)
	}
	backups, _ := filepath.Glob(f.Path + ".corrupt-*")
	if len(backups) != 1 {
		t.Fatalf("backups = %v", backups)
	}
	name := filepath.Base(backups[0])
	stamp := strings.TrimPrefix(name, "state.json.corrupt-")
	if len(stamp) != len("20060102-150405") || stamp[8] != '-' {
		t.Fatalf("backup name = %q", name)
	}
	if !strings.Contains(err.Error(), backups[0]) {
		t.Fatalf("error %q does not name the backup %q", err, backups[0])
	}
	kept, _ := os.ReadFile(backups[0])
	if string(kept) != string(broken) {
		t.Fatal("backup content differs from the broken file")
	}
	// Saving the fresh state no longer touches the broken original.
	if err := f.Save(state); err != nil {
		t.Fatal(err)
	}
	kept, _ = os.ReadFile(backups[0])
	if string(kept) != string(broken) {
		t.Fatal("backup changed after save")
	}
}

func TestStateFileLoadCorruptRenameFailureKeepsFile(t *testing.T) {
	f, _ := savedState(t)
	if err := os.WriteFile(f.Path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := renameFile
	renameFile = func(string, string) error { return errors.New("denied") }
	defer func() { renameFile = old }()
	state, fresh, err := f.Load()
	if !errors.Is(err, ErrStateUnreadable) || errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("err = %v, want only ErrStateUnreadable", err)
	}
	if state != nil || fresh {
		t.Fatalf("state = %v, fresh = %v; want nil, false", state, fresh)
	}
	raw, _ := os.ReadFile(f.Path)
	if string(raw) != "{" {
		t.Fatalf("state.json = %q", raw)
	}
}

func TestStateFileSaveLeavesNoTemporaryFile(t *testing.T) {
	f, _ := savedState(t)
	if err := f.Save(NewState()); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Dir(f.Path))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "state.json" {
			t.Fatalf("unexpected file %q", e.Name())
		}
	}
	state, fresh, err := f.Load()
	if err != nil || fresh || state == nil {
		t.Fatalf("Load = %v, %v, %v", state, fresh, err)
	}
}
