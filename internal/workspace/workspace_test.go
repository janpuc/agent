package workspace

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/janpuc/agent/internal/safefs"
)

func TestQueueDurableSyncsEveryFolderAndNeverFollowsASymlink(t *testing.T) {
	top := t.TempDir()
	os.MkdirAll(filepath.Join(top, "a"), 0o755)
	var synced []string
	safefs.Sync = func(f *os.File) error { synced = append(synced, f.Name()); return nil }
	defer func() { safefs.Sync = func(f *os.File) error { return f.Sync() } }()
	// a already exists, made by someone else, and is synced all the same.
	if err := QueueDurable(top, "a", "b/c", "m.md", []byte("x\n")); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{top, filepath.Join(top, "a"), filepath.Join(top, "a", "b"), filepath.Join(top, "a", "b", "c")} {
		if !slices.Contains(synced, want) {
			t.Fatalf("%s was not synced, synced %v", want, synced)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(top, "a", "b", "c")); len(entries) != 1 {
		t.Fatalf("left a temporary file: %v", entries)
	}

	elsewhere := t.TempDir()
	os.Symlink(elsewhere, filepath.Join(top, "link"))
	if err := QueueDurable(top, "link", "c", "m.md", []byte("x\n")); err == nil {
		t.Fatal("a symlinked existing folder was followed")
	}
	if err := QueueDurable(top, "a", "../../link/c", "m.md", []byte("x\n")); err == nil {
		t.Fatal("a folder outside was accepted")
	}
	if err := QueueDurable(top, "missing", "c", "m.md", []byte("x\n")); err == nil {
		t.Fatal("a missing existing folder was created")
	}
	if err := QueueDurable(top, "a", "link/c", "m.md", []byte("x\n")); err != nil {
		t.Fatal(err)
	}
	os.Symlink(elsewhere, filepath.Join(top, "a", "inner"))
	if err := QueueDurable(top, "a", "inner/c", "m.md", []byte("x\n")); err == nil {
		t.Fatal("a symlinked mailbox ancestor was followed")
	}
	if err := QueueDurable(top, "..", "escape", "m.md", []byte("x\n")); err == nil {
		t.Fatal("a folder outside the top was accepted")
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Fatalf("wrote through a symlink: %v", entries)
	}
}
