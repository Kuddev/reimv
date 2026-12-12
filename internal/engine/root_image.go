package engine

// rootImageOptions applies to the active disk only. Firmware and raw recovery
// media must retain their own cache and discard policies.
func rootImageOptions(format, goos string) string {
	if format != "qcow2" || (goos != "linux" && goos != "windows") {
		return ""
	}
	// A 64 KiB cluster needs 8 bytes of L2 metadata. Cover up to 512 GiB
	// without forcing smaller disks to allocate more than their L2 tables.
	options := ",discard=unmap,detect-zeroes=unmap,l2-cache-size=64M"
	// QEMU rejects nonzero cleanup intervals without Linux madvise support.
	if goos == "linux" {
		return options + ",cache-clean-interval=300"
	}
	return options + ",cache-clean-interval=0"
}
