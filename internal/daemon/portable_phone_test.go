package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Kuddev/reimv/internal/engine"
)

func TestManagedPhoneRootAliasDoesNotAdoptCustomEngine(t *testing.T) {
	root, custom := t.TempDir(), t.TempDir()
	key := strings.Repeat("a", 64)
	alias := filepath.Join(t.TempDir(), "library")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	registered := filepath.Join(canonical, "engines", "components", "ios-engine", key)
	if !managedPhoneRuntime(alias, registered) {
		t.Fatal("canonical registration lost through data-root alias")
	}
	outside := filepath.Join(custom, key)
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(registered), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, registered); err != nil {
		t.Fatal(err)
	}
	if managedPhoneRuntime(alias, outside) {
		t.Fatal("adopted an unrelated runtime via a linked component")
	}
}

func TestPortableForLegacyManagedPhoneOnly(t *testing.T) {
	root, app := t.TempDir(), t.TempDir()
	old := filepath.Join(root, "engines", "components", "ios-engine", strings.Repeat("a", 64))
	bundle := filepath.Join(app, "engine")
	put := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	legacyBin := "qemu-system-aarch64.exe"
	if runtime.GOOS == "linux" {
		legacyBin = "qemu-system-aarch64"
	}
	put(filepath.Join(old, legacyBin), "old")
	put(engine.NativeExecutable(bundle), "new")
	if portableForLegacy(root, old, app) != "" {
		t.Fatal("accepted missing manifest")
	}
	put(filepath.Join(bundle, "manifest.json"), fmt.Sprintf(`{"schema":1,"platform":"%s-%s","capabilities":{"board":"vresearch101","graphics":true,"frames_shm":true}}`, runtime.GOOS, runtime.GOARCH))
	if portableForLegacy(root, old, app) != bundle {
		t.Fatal("missed native portable engine")
	}
	if portableForLegacy(t.TempDir(), old, app) != "" {
		t.Fatal("changed unrelated registration")
	}
	put(filepath.Join(bundle, "manifest.json"), `{"schema":1,"platform":"wrong"}`)
	if portableForLegacy(root, old, app) != "" {
		t.Fatal("accepted wrong platform")
	}
}
