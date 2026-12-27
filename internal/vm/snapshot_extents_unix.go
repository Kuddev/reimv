//go:build linux || darwin || freebsd

package vm

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func nextSnapshotExtent(f *os.File, offset, size int64) (int64, int64) {
	start, err := f.Seek(offset, unix.SEEK_DATA)
	if errors.Is(err, unix.ENXIO) {
		return size, size // No data before EOF.
	}
	if err != nil || start < offset || start >= size {
		return offset, size
	}
	end, err := f.Seek(start, unix.SEEK_HOLE)
	if err != nil || end <= start || end > size {
		return offset, size
	}
	return start, end
}
