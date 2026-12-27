// Package brand keeps new paths and options separate from the stable wire ABI.
package brand

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Root never migrates a library implicitly. Prefer an existing ReimV directory,
// then the original one. A permissions error is not an empty installation.
func Root(parent string) string {
	current := filepath.Join(parent, "reimv")
	if _, err := os.Lstat(current); errors.Is(err, os.ErrNotExist) {
		legacy := filepath.Join(parent, "sinapis")
		if _, err := os.Lstat(legacy); !errors.Is(err, os.ErrNotExist) {
			return legacy
		}
	}
	return current
}

// InitEnvironment runs before the launcher or daemon starts. Existing native
// components consume the old ABI names. Normalize once, not on each hot-path
// lookup, and remove the alias so child process filters remain authoritative.
func InitEnvironment() error {
	for _, pair := range os.Environ() {
		key, value, ok := strings.Cut(pair, "=")
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(key)
		}
		suffix, current := strings.CutPrefix(key, "REIMV_")
		if !ok || !current || suffix == "" || suffix == "AGENT_TOKEN" || suffix == "DATA_DIR" || strings.HasPrefix(suffix, "TEST_") {
			continue
		}
		if err := os.Setenv("SINAPIS_"+suffix, value); err != nil {
			return err
		}
		if err := os.Unsetenv(key); err != nil {
			return err
		}
	}
	return nil
}

func DataDir() string {
	if dir, ok := os.LookupEnv("REIMV_DATA_DIR"); ok {
		return dir
	}
	return os.Getenv("SINAPIS_DATA_DIR")
}
