package runtimeui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Kuddev/reimv/internal/engine"
	"github.com/Kuddev/reimv/internal/store"
	"github.com/Kuddev/reimv/internal/uiapi"
	"github.com/Kuddev/reimv/internal/vm"
	"github.com/Kuddev/reimv/recipes"
)

const testIOSManifest = `{"schema":1,"platform":"` + runtime.GOOS + `-` + runtime.GOARCH + `"}`

func writeInventoryFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestNativeIOSInventoryAppendsAfterCache(t *testing.T) {
	b := testBackend(t)
	recipe := fixtureRecipe([]byte("archive"), "")
	b.Catalog = func() ([]recipes.Recipe, error) { return []recipes.Recipe{recipe}, nil }
	cache, err := store.New(b.CacheDir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	path, err := cache.Path(recipe.Artifacts[0].SHA256)
	if err != nil {
		t.Fatal(err)
	}
	writeInventoryFile(t, path, "archive")
	before, err := b.Load(t.Context())
	if err != nil || len(before.Runtimes) != 1 || before.Runtimes[0].State != "downloaded" {
		t.Fatalf("cache alone: %+v, %v", before.Runtimes, err)
	}
	dir := t.TempDir()
	writeInventoryFile(t, filepath.Join(dir, "manifest.json"), testIOSManifest)
	writeInventoryFile(t, engine.NativeExecutable(dir), "fastqvm")
	record := vm.Record{Spec: vm.Spec{Engine: uiapi.NativeIOSEngine, Runtime: dir}}
	b.setRecords([]vm.Record{record, record}) // Legacy iOS records omit System.
	after, err := b.Load(t.Context())
	if err != nil || len(after.Runtimes) != 2 || after.Runtimes[0] != before.Runtimes[0] {
		t.Fatalf("recipe changed or duplicated engine: %+v, %v", after.Runtimes, err)
	}
	got := after.Runtimes[1]
	if got.ID != uiapi.NativeIOSEngine || got.Platform != runtime.GOOS+" / "+runtime.GOARCH || got.State != "installed" || got.Path != dir || got.CanDownload {
		t.Fatalf("installed engine: %+v", got)
	}
}

func TestNativeIOSInventoryRejectsInvalidEvidence(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	record := vm.Record{Spec: vm.Spec{Engine: uiapi.NativeIOSEngine, System: "ios", Runtime: dir}}
	reject := func(reason string) {
		t.Helper()
		if got, ok := installedNativeIOS(root, []vm.Record{record}); ok {
			t.Fatalf("accepted %s: %+v", reason, got)
		}
	}
	manifest := filepath.Join(dir, "manifest.json")
	writeInventoryFile(t, manifest, testIOSManifest)
	reject("missing executable")
	writeInventoryFile(t, engine.NativeExecutable(dir), "")
	reject("empty executable")
	writeInventoryFile(t, engine.NativeExecutable(dir), "fastqvm")
	writeInventoryFile(t, manifest, `{"schema":1,"platform":"other-os"}`)
	reject("foreign platform")
	writeInventoryFile(t, manifest, `{"schema":1}`)
	reject("unknown platform")
	writeInventoryFile(t, manifest, testIOSManifest+" trailing")
	reject("malformed manifest")
	writeInventoryFile(t, manifest, strings.TrimSuffix(testIOSManifest, "}")+`,"capabilities":{"board":"virt"}}`)
	reject("desktop board")
	writeInventoryFile(t, manifest, testIOSManifest)
	record.System = "macos"
	reject("macOS record with shared engine ID")
}

func TestNativeIOSInventoryWithoutDevices(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{
		filepath.Join(root, "engines", "components", "ios-engine", strings.Repeat("a", 64)),
		filepath.Join(root, "engines", uiapi.NativeIOSEngine),
	} {
		writeInventoryFile(t, filepath.Join(dir, "manifest.json"), testIOSManifest)
		writeInventoryFile(t, engine.NativeExecutable(dir), "fastqvm")
		if got, ok := installedNativeIOS(root, nil); !ok || got.Path != dir {
			t.Fatalf("missing local installation %s: %+v", dir, got)
		}
	}
}
