//go:build !windows && !linux && !darwin && !freebsd

package vm

import "os"

// Read every byte on hosts without an allocation map. The destination
// still elides allocated zero pages where supported.
func nextSnapshotExtent(_ *os.File, offset, size int64) (int64, int64) {
	return offset, size
}
