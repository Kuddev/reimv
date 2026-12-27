//go:build windows

package engine

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

func containsNonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

// bundleFileArg returns a filename relative to spec.Directory when the Windows
// VM directory contains non-ASCII characters. The engine child is launched with
// cmd.Dir = spec.Directory via UTF-16 CreateProcessW, so relative ASCII file
// names bypass ANSI main()/CreateFileA code-page corruption (e.g. '?' mangling).
func bundleFileArg(dir, name string) string {
	if containsNonASCII(dir) && !containsNonASCII(name) {
		return name
	}
	return filepath.Join(dir, name)
}

func windowsShortPath(path string) (string, bool) {
	u16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", false
	}
	n, err := windows.GetShortPathName(u16, nil, 0)
	if err != nil || n == 0 {
		return "", false
	}
	buf := make([]uint16, n)
	n2, err := windows.GetShortPathName(u16, &buf[0], n)
	if err != nil || n2 == 0 || n2 >= n {
		return "", false
	}
	short := windows.UTF16ToString(buf[:n2])
	if short == "" || containsNonASCII(short) {
		return "", false
	}
	return short, true
}

// windowsSafeEnvDir returns a directory path safe for ANSI-based graphics or
// shader-cache libraries on Windows. When dir contains non-ASCII characters it
// prefers an ASCII 8.3 short path, falling back to relFallback when provided.
func windowsSafeEnvDir(dir, relFallback string) string {
	if !containsNonASCII(dir) {
		return dir
	}
	if short, ok := windowsShortPath(dir); ok {
		return short
	}
	return relFallback
}
