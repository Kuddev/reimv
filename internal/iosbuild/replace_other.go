//go:build !windows

package iosbuild

import "os"

func replaceFile(source, destination string) error {
	return os.Rename(source, destination)
}
