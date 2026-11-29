package safefs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestNoSymlinkIsFollowed(t *testing.T) {
	top, elsewhere := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(elsewhere, "f"), []byte("x"), 0o600)
	os.Symlink(elsewhere, filepath.Join(top, "dir"))
	os.Symlink(filepath.Join(elsewhere, "f"), filepath.Join(top, "file"))
	anchor, err := OpenAnchor(top)
	if err != nil {
		t.Fatal(err)
	}
	defer anchor.Close()
	if _, _, err := anchor.Sub("dir", true, 0o700); err == nil {
		t.Fatal("followed a symlinked folder")
	}
	if _, err := anchor.Walk("dir/sub", true, false, 0o700); err == nil {
		t.Fatal("walked through a symlinked folder")
	}
	if _, err := anchor.Open("file", os.O_RDWR, 0); err == nil {
		t.Fatal("followed a symlinked file")
	}
	for _, name := range []string{"..", ".", "a/b", ""} {
		if _, _, err := anchor.Sub(name, true, 0o700); err == nil {
			t.Fatalf("took %q as one folder", name)
		}
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 1 {
		t.Fatalf("wrote through a symlink: %v", entries)
	}
	// Same compares the entry with an open file's own Stat.
	file, err := anchor.Open("real", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, _ := file.Stat()
	entry, err := anchor.Lstat("real")
	if err != nil || !Same(entry, info) {
		t.Fatalf("the entry is not the file: %v", err)
	}
	if other, _ := anchor.Lstat("file"); Same(other, info) {
		t.Fatal("a different entry is the same file")
	}
}

// Folders on one mount share their mount, and a folder on another mount does not.
func TestMountTellsMountsApart(t *testing.T) {
	top := t.TempDir()
	os.Mkdir(filepath.Join(top, "sub"), 0o700)
	anchor, err := OpenAnchor(top)
	if err != nil {
		t.Fatal(err)
	}
	defer anchor.Close()
	sub, _, err := anchor.Sub("sub", false, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if _, err := anchor.Mount(); errors.Is(err, ErrNoMountID) {
		t.Skip(err)
	}
	a, errA := anchor.Mount()
	b, errB := sub.Mount()
	if errA != nil || errB != nil || a != b {
		t.Fatalf("one mount reads as two: %d %d %v %v", a, b, errA, errB)
	}
	other, err := OpenAnchor("/dev")
	if err != nil {
		t.Skip("no /dev")
	}
	defer other.Close()
	if c, err := other.Mount(); err != nil || c == a {
		t.Fatalf("/dev reads as the mount of %s: %v", top, err)
	}
}
