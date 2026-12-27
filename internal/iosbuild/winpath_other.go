//go:build !windows

package iosbuild

func containsNonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

func prepareANSIHelperAbsolutePaths(paths ...string) ([]string, error) {
	return append([]string(nil), paths...), nil
}

func prepareANSIHelperPaths(paths ...string) (string, []string, error) {
	return "", append([]string(nil), paths...), nil
}
