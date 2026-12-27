package vm

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// FILE_ALLOCATED_RANGE_BUFFER is two LARGE_INTEGERs. A one-entry buffer
// bounds memory independent of fragmentation. ERROR_MORE_DATA still returns
// the first extent; resume at its end, never at the end of the query.
func nextSnapshotExtent(f *os.File, offset, size int64) (int64, int64) {
	query := [2]int64{offset, size - offset}
	var result [2]int64
	var returned uint32
	const entryBytes = uint32(unsafe.Sizeof(result))
	err := windows.DeviceIoControl(windows.Handle(f.Fd()), windows.FSCTL_QUERY_ALLOCATED_RANGES,
		(*byte)(unsafe.Pointer(&query)), entryBytes, (*byte)(unsafe.Pointer(&result)), entryBytes, &returned, nil)
	if err == nil && returned == 0 {
		return size, size
	}
	if (err != nil && err != windows.ERROR_MORE_DATA) || returned != entryBytes {
		return offset, size // Unsupported or inconclusive: read the remainder.
	}
	// NTFS may round the query outwards to allocation boundaries.
	start, length := result[0], result[1]
	if start < 0 || start >= size || length <= 0 {
		return offset, size
	}
	end := start + min(length, size-start)
	if end <= offset {
		return offset, size
	}
	return max(offset, start), end
}
