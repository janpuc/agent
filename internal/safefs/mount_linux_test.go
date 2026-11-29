package safefs

import (
	"errors"
	"testing"

	"golang.org/x/sys/unix"
)

// A kernel that returns no mount id fails closed instead of comparing devices.
func TestMountWithoutAMountIDFailsClosed(t *testing.T) {
	if _, err := mountID(unix.STATX_BASIC_STATS, 7); !errors.Is(err, ErrNoMountID) {
		t.Fatalf("no mount id read as a mount: %v", err)
	}
	if id, err := mountID(unix.STATX_BASIC_STATS|unix.STATX_MNT_ID, 7); err != nil || id != 7 {
		t.Fatalf("a mount id: %d %v", id, err)
	}
}
