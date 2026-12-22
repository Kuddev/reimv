package vm

import (
	"os"

	"golang.org/x/sys/unix"
)

// APFS can allocate a gap when a write advances EOF. Punch only whole
// pages inside the skipped run; direct bufio writes need not be aligned.
func reclaimBaseGap(f *os.File, start, end int64) error {
	start = (start + basePageSize - 1) &^ (basePageSize - 1)
	end &^= basePageSize - 1
	if start >= end {
		return nil
	}
	// Darwin's fpunchhole_t matches the prefix of Fstore_t: two zero
	// 32-bit fields (flags, reserved), then 64-bit offset and length.
	rangeArg := unix.Fstore_t{Offset: start, Length: end - start}
	err := unix.FcntlFstore(f.Fd(), unix.F_PUNCHHOLE, &rangeArg)
	if err == unix.ENOTSUP || err == unix.EOPNOTSUPP {
		return nil // Other filesystems may only support implicit holes.
	}
	return err
}
