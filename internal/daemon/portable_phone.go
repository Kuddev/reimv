package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Kuddev/reimv/internal/engine"
	"github.com/Kuddev/reimv/internal/vm"
)

// Old managed iOS packages contain only qemu-system-aarch64. The portable
// launcher ships FastQVM beside itself. Use it for this run only: never
// overwrite the managed receipt, change a custom runtime, or rename binaries.
func resolvePortablePhone(root string, spec *vm.Spec) {
	if runtime.GOOS != "windows" || spec.NativeGuestID() != vm.IOSARM64 || !filepath.IsAbs(root) {
		return
	}
	if _, err := os.Lstat(engine.NativeExecutable(spec.Runtime)); !errors.Is(err, os.ErrNotExist) {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if dir := portableForLegacy(root, spec.Runtime, filepath.Dir(exe)); dir != "" {
		// The older board was installed without a PCI audio device. An
		// engine upgrade must not silently insert one before the boot disk.
		old, err := engine.ReadManifest(spec.Runtime)
		spec.LegacyPhoneLayout = err == nil && !old.Capabilities.VirtIOSound
		spec.RegisteredRuntime = spec.Runtime
		spec.Runtime = dir
	}
}

func managedPhoneRuntime(root, registered string) bool {
	key := filepath.Base(registered)
	if !filepath.IsAbs(root) || len(key) != 64 || strings.Trim(key, "0123456789abcdef") != "" {
		return false
	}
	expected := filepath.Join(root, "engines", "components", "ios-engine", key)
	// Windows may hand the test process an 8.3 alias (for example
	// C:\\Users\\RUNNER~1) while the package metadata contains the long form.
	// Resolve both existing paths before comparing; the textual fallback keeps
	// this predicate useful for callers validating an as-yet unmaterialized
	// layout.
	if canonical, err := filepath.EvalSymlinks(expected); err == nil {
		expected = canonical
	}
	if canonical, err := filepath.EvalSymlinks(registered); err == nil {
		registered = canonical
	}
	return strings.EqualFold(filepath.Clean(registered), filepath.Clean(expected))
}

func portableForLegacy(root, registered, launcher string) string {
	if !managedPhoneRuntime(root, registered) {
		return ""
	}
	legacy, err := os.Lstat(filepath.Join(registered, "qemu-system-aarch64.exe"))
	if err != nil || !legacy.Mode().IsRegular() {
		return ""
	}
	dir := filepath.Join(launcher, "engine")
	manifest, err := engine.ReadManifest(dir)
	if err != nil || manifest.Schema != 1 || manifest.Platform != runtime.GOOS+"-"+runtime.GOARCH || manifest.Capabilities.Board != "vresearch101" || !manifest.Capabilities.Graphics || !manifest.Capabilities.FrameBus {
		return ""
	}
	info, err := os.Lstat(engine.NativeExecutable(dir))
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return ""
	}
	return dir
}
