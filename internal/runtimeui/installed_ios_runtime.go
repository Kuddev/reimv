package runtimeui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Kuddev/reimv/internal/engine"
	"github.com/Kuddev/reimv/internal/uiapi"
	"github.com/Kuddev/reimv/internal/vm"
)

// Report one installation per host, not one per device. This is a presence
// check only; it neither verifies the whole package nor establishes bootability.
func installedNativeIOS(root string, records []vm.Record) (uiapi.Runtime, bool) {
	profile, err := engine.NativeGuestProfile(vm.Spec{Engine: uiapi.NativeIOSEngine, System: "ios"})
	if err != nil {
		return uiapi.Runtime{}, false
	}
	item := uiapi.Runtime{ID: uiapi.NativeIOSEngine, Name: "原生 iOS 引擎", Platform: runtime.GOOS + " / " + runtime.GOARCH, State: "installed"}
	check := func(dir string) bool {
		if dir == "" {
			return false
		}
		manifest, err := engine.ReadManifest(dir)
		if err != nil || manifest.Schema != 1 || manifest.Platform != runtime.GOOS+"-"+runtime.GOARCH {
			return false
		}
		if board := manifest.Capabilities.Board; board != "" && board != profile.Board {
			return false
		}
		info, err := os.Stat(engine.NativeExecutable(dir))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return false
		}
		item.Path = dir
		return true
	}
	for _, record := range records {
		if record.NativeGuestID() == vm.IOSARM64 && check(record.Runtime) {
			return item, true
		}
	}

	// Native provisioning also supports a local or portable engine before
	// registration, and publishes managed components under their package key.
	if root == "" {
		root, _ = vm.DefaultRoot()
	}
	if root != "" && check(filepath.Join(root, "engines", uiapi.NativeIOSEngine)) {
		return item, true
	}
	if exe, err := os.Executable(); err == nil && check(filepath.Join(filepath.Dir(exe), "engine")) {
		return item, true
	}
	if root != "" {
		parent := filepath.Join(root, "engines", "components", "ios-engine")
		entries, _ := os.ReadDir(parent)
		for _, entry := range entries {
			key := entry.Name()
			if entry.IsDir() && len(key) == 64 && strings.Trim(key, "0123456789abcdef") == "" && check(filepath.Join(parent, key)) {
				return item, true
			}
		}
	}
	return uiapi.Runtime{}, false
}
