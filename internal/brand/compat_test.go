package brand

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewAndLegacyRoots(t *testing.T) {
	base := t.TempDir()
	current, old := filepath.Join(base, "reimv"), filepath.Join(base, "sinapis")
	for _, tc := range []struct{ create, want string }{{"", current}, {old, old}, {current, current}} {
		if tc.create != "" {
			if err := os.Mkdir(tc.create, 0700); err != nil {
				t.Fatal(err)
			}
		}
		if got := Root(base); got != tc.want {
			t.Fatalf("Root=%s, want %s", got, tc.want)
		}
	}
	t.Setenv("REIMV_DATA_DIR", current)
	t.Setenv("SINAPIS_DATA_DIR", old)
	if DataDir() != current {
		t.Fatal("legacy option overrode the explicit current data path")
	}
}
