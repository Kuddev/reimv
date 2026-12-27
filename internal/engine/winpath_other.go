//go:build !windows

package engine

import "path/filepath"

func containsNonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

func bundleFileArg(dir, name string) string {
	return filepath.Join(dir, name)
}

func windowsSafeEnvDir(dir, _ string) string {
	return dir
}
