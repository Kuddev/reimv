//go:build !windows

package engine

import (
	"errors"
	"os"
	"syscall"
)

// A linked clone and its source both need their own writable layer, even
// when somebody removed the source overlay outside Sinapis.
func checkWritableDisk(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Nlink != 1 {
		return errors.New("拒绝将共享基线用作可写磁盘")
	}
	return nil
}
