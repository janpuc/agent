package safefs

// Mount fails closed on macOS for now. Its device id does not tell mounts apart, and the
// descriptor based mount information is not tested here yet.
func (d *Dir) Mount() (uint64, error) { return 0, ErrNoMountID }
