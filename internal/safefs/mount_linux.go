package safefs

import "golang.org/x/sys/unix"

// Mount identifies the mount the folder is on. Two folders on the same mount have the same value,
// and a bind mount of the same filesystem has another, so a mount anywhere between them shows.
func (d *Dir) Mount() (uint64, error) {
	var stx unix.Statx_t
	if err := unix.Statx(d.fd(), "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID, &stx); err != nil {
		return 0, d.fail("statx", "", err)
	}
	return mountID(stx.Mask, stx.Mnt_id)
}

// mountID is the mount id statx returned. A kernel before Linux 5.8 has none, and the device it
// would fall back to does not tell a bind mount apart, so that fails closed.
func mountID(mask uint32, id uint64) (uint64, error) {
	if mask&unix.STATX_MNT_ID == 0 {
		return 0, ErrNoMountID
	}
	return id, nil
}
