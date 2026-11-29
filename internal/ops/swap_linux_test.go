package ops

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"golang.org/x/sys/unix"
)

// A folder on the way swapped for a symlink while the store opens is never followed.
func TestStoreNeverFollowsASwappedSymlink(t *testing.T) {
	h := testHost(t)
	s, err := openStore(h.Home)
	if err != nil {
		t.Fatal(err)
	}
	s.close()
	agents := filepath.Dir(actionDir(h.Home))
	link := agents + ".link"
	elsewhere := t.TempDir()
	os.MkdirAll(filepath.Join(elsewhere, "ops", "retired"), 0o700)
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var swapping sync.WaitGroup
	swapping.Add(1)
	go func() {
		defer swapping.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			// The folder and the symlink trade places atomically, so agents always exists, as a
			// folder or as a symlink to a tree that passes every check.
			if err := unix.Renameat2(unix.AT_FDCWD, link, unix.AT_FDCWD, agents, unix.RENAME_EXCHANGE); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	opened := 0
	for range 3000 {
		if s, err := openStore(h.Home); err == nil {
			if unlock, err := s.lockNamespace(); err == nil {
				unlock()
			}
			s.close()
			opened++
		}
	}
	close(stop)
	swapping.Wait()
	if entries, _ := os.ReadDir(filepath.Join(elsewhere, "ops")); len(entries) != 1 {
		t.Fatalf("the store wrote through a swapped symlink: %v", entries)
	}
	t.Logf("%d of 3000 opens succeeded during the swaps", opened)
}
