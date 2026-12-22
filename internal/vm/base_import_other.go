//go:build !darwin

package vm

import "os"

// Sparse writes already leave gaps unallocated on ext4 and sparse NTFS.
func reclaimBaseGap(*os.File, int64, int64) error { return nil }
