package host

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxICDOverrides(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "driver.json")
	for _, name := range []string{file, filepath.Join(dir, "other.json"), filepath.Join(dir, "README")} {
		if err := os.WriteFile(name, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("VK_ADD_DRIVER_FILES", dir)
	t.Setenv("VK_ICD_FILENAMES", file)
	t.Setenv("VK_DRIVER_FILES", filepath.Join(dir, "missing.json"))
	if n := linuxICDCount(); n != 0 {
		t.Fatalf("explicit driver list must override defaults: %d", n)
	}
	t.Setenv("VK_DRIVER_FILES", "")
	if n := linuxICDCount(); n != 1 {
		t.Fatalf("legacy driver path: %d", n)
	}
	t.Setenv("VK_DRIVER_FILES", dir+":"+file)
	if n := linuxICDCount(); n != 2 {
		t.Fatalf("expected unique JSON files: %d", n)
	}
}
