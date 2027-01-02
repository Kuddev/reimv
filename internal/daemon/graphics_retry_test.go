package daemon

import (
	"archive/zip"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Kuddev/reimv/internal/engine"
	"github.com/Kuddev/reimv/internal/vm"
)

const (
	graphicsStart = "\n[2026-12-28T09:19:21Z] start 测试手机\n"
	graphicsLost  = "reims-vgpu: fatal: platform call commandBuffer: the Vulkan runtime refused it: the Vulkan device was lost\r\n"
)

func TestGraphicsRetryLogScope(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine.log")
	if lastRunGraphicsFailure(path) {
		t.Fatal("missing log triggered fallback")
	}
	for _, tc := range []struct {
		name, log string
		want      bool
	}{
		{"device", graphicsStart + graphicsLost, true},
		{"texture", graphicsStart + "reims-vgpu: fatal: guest_display.present.texture_refused", true},
		{"long current boot", graphicsStart + strings.Repeat("x", 256<<10) + "\n" + graphicsLost, true},
		{"old failure", graphicsStart + graphicsLost + graphicsStart + "guest output", false},
		{"aborted RC3 retry", graphicsStart + graphicsLost + graphicsStart + legacyRetrySelected + "\n" + retryRequested + "\n" + spawnAborted, true},
		{"cancel before launch", graphicsStart + graphicsLost + graphicsStart + spawnAborted, true},
		{"repeat spawn failure", graphicsStart + graphicsLost + strings.Repeat(graphicsStart+retrySelected+"\n"+retryRequested+"\n"+spawnAborted+"\n", 2), true},
		{"real child output", graphicsStart + graphicsLost + graphicsStart + "guest output\n" + spawnAborted, false},
		{"warning", graphicsStart + "reims-vgpu: warning: the Vulkan device was lost", false},
		{"guest quote", graphicsStart + "guest: " + graphicsLost, false},
		{"ambiguous", graphicsLost, false},
		{"access violation alone", graphicsStart + "exit status 0xc0000005", false},
		{"unrelated fatal", graphicsStart + "reims-vgpu: fatal: allocation failed", false},
		{"outside tail", graphicsStart + graphicsLost + strings.Repeat("x", 128<<10), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.log), 0600); err != nil {
				t.Fatal(err)
			}
			if got := lastRunGraphicsFailure(path); got != tc.want {
				t.Fatalf("graphics fallback = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestGraphicsRetryChildEnvironment(t *testing.T) {
	unsetGraphicsMode(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "logs"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "logs", "engine.log"), []byte(graphicsStart+graphicsLost), 0600); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(root, "engines", "components", "ios-engine", strings.Repeat("a", 64))
	phone := vm.Spec{Engine: "sinapis-ios", Runtime: old}
	override := vm.Spec{Engine: "sinapis-ios", System: "ios", Runtime: t.TempDir(), RegisteredRuntime: old}
	for _, tc := range []struct {
		name    string
		spec    vm.Spec
		setting string
		want    bool
	}{
		{"legacy phone", phone, "", true},
		{"overridden engine", override, "", true},
		{"custom", vm.Spec{Engine: phone.Engine, Runtime: override.Runtime}, "", false},
		{"other guest", vm.Spec{Engine: phone.Engine, System: "macos", Runtime: old}, "", false},
		{"explicit off", phone, strings.ToLower(vulkanCopyEnv) + "=0", false},
		{"already forced", phone, vulkanCopyEnv + "=1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := &exec.Cmd{Env: []string{"KEEP=1"}}
			if tc.setting != "" {
				cmd.Env = append(cmd.Env, tc.setting)
			}
			before := slices.Clone(cmd.Env)
			var start preparedStart
			if err := start.prepareGraphicsRetry(t.Context(), &tc.spec, root, root); err != nil {
				t.Fatal(err)
			}
			if got := start.graphicsRetry && requestGraphicsRetry(cmd); got != tc.want {
				t.Fatalf("auto copy = %v, want %v", got, tc.want)
			}
			if tc.want {
				before = append(before, vulkanCopyEnv+"=1")
			}
			if !slices.Equal(before, cmd.Env) || (start.graphicsRetry && requestGraphicsRetry(cmd)) {
				t.Fatal("environment overwritten or applied twice")
			}
		})
	}
}

func unsetGraphicsMode(t *testing.T) {
	t.Helper()
	t.Setenv(vulkanCopyEnv, "")
	if err := os.Unsetenv(vulkanCopyEnv); err != nil {
		t.Fatal(err)
	}
}

func TestGraphicsRetrySelection(t *testing.T) {
	for _, tc := range []struct {
		hash string
		want bool
	}{
		{legacyGraphicsManifest, true}, {v018GraphicsManifest, true}, {rc1GraphicsManifest, true},
		{retryGraphicsManifest, false}, {strings.Repeat("0", 64), false},
	} {
		called := false
		start := preparedStart{installGraphics: func(context.Context) (string, error) {
			called = true
			return "", context.Canceled
		}}
		spec := vm.Spec{Runtime: "registered"}
		err := start.selectGraphicsEngine(t.Context(), &spec, tc.hash)
		if called != tc.want || errors.Is(err, context.Canceled) != tc.want || start.compatEngine || spec.Runtime != "registered" {
			t.Fatal("unexpected runtime change or ignored cancellation", tc, err)
		}
	}
}

func TestGraphicsRetryWatchdogScope(t *testing.T) {
	spec := vm.Spec{ID: "phone", Directory: "bundle", Runtime: "registered", Engine: "sinapis-ios"}
	previous := &process{record: vm.Record{Spec: spec, State: "failed"}, setupGraphics: true}
	previous.record.RegisteredRuntime, previous.record.Runtime = spec.Runtime, "compat"
	if previous.continueSetupGraphics(spec) {
		t.Fatal("unexpected carry-over after unrelated exit")
	}
	previous.migrationPlugin = "SpringBoard.migrator"
	if !previous.continueSetupGraphics(spec) {
		t.Fatal("lost compatibility on watchdog restart")
	}
	other := spec
	other.Runtime = "other"
	if previous.continueSetupGraphics(other) {
		t.Fatal("applied to another runtime")
	}
	other = spec
	other.Directory = "another bundle"
	if previous.continueSetupGraphics(other) {
		t.Fatal("applied to another bundle")
	}
	previous.setupGraphics = false
	if previous.continueSetupGraphics(spec) {
		t.Fatal("ordinary watchdog restart triggered graphics fallback")
	}
}

func TestGraphicsRetryPreparedStart(t *testing.T) {
	testGraphicsRetryPreparedStart(t, "", "")
}

// Exercise actual release manifests and command construction without starting
// the engine, requiring guest software, or reserving RAM on the host.
func TestGraphicsRetryReleaseCommand(t *testing.T) {
	old, replacement := os.Getenv("REIMV_TEST_OLD_ENGINE_ZIP"), os.Getenv("REIMV_TEST_RETRY_ENGINE_DIR")
	if old == "" || replacement == "" || runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		t.Skip("requires old Windows release ZIP and extracted retry engine")
	}
	testGraphicsRetryPreparedStart(t, old, replacement)
}

func testGraphicsRetryPreparedStart(t *testing.T, old, replacement string) {
	t.Helper()
	prevIntel := defaultIntelCopyGPU
	defaultIntelCopyGPU = func() bool { return false }
	t.Cleanup(func() { defaultIntelCopyGPU = prevIntel })
	unsetGraphicsMode(t)
	t.Setenv("SINAPIS_IOS_ENGINE_DIR", "")
	t.Setenv("SINAPIS_ACCELERATOR", "tcg")
	root, bundle := t.TempDir(), t.TempDir()
	managed := filepath.Join(root, "engines", "components", "ios-engine", strings.Repeat("a", 64))
	if err := os.MkdirAll(managed, 0700); err != nil {
		t.Fatal(err)
	}
	for path, value := range map[string]string{
		engine.NativeExecutable(managed):        "placeholder",
		filepath.Join(managed, "manifest.json"): `{"schema":1,"platform":"windows-amd64","capabilities":{"board":"vresearch101","cpu":"apple-gxf","accelerator":"tcg","graphics":true}}`,
		filepath.Join(bundle, "OpenAVB.bin"):    "test", filepath.Join(bundle, "OpenSEP.bin"): "test",
		filepath.Join(bundle, "Disk.img"): strings.Repeat("x", 4096), filepath.Join(bundle, "nvram.bin"): "test",
		filepath.Join(bundle, "ecid"): "0x42", filepath.Join(bundle, "gfx-res"): "390x844",
	} {
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if old != "" {
		z, err := zip.OpenReader(old)
		if err != nil {
			t.Fatal(err)
		}
		defer z.Close()
		data, err := fs.ReadFile(z, "manifest.json")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(managed, "manifest.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
		replacement, err = filepath.EvalSymlinks(replacement)
		if err != nil {
			t.Fatal(err)
		}
	}
	oldManifest, err := engine.ReadManifest(managed)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(root)
	spec, err := m.Create(vm.Spec{Name: "test phone", CID: 3, Engine: "sinapis-ios", Directory: bundle, Runtime: managed, MemoryGiB: 2, CPUs: 2, DiskGiB: 32})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := m.library.Directory(spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "logs", "engine.log"), []byte(graphicsStart+graphicsLost), 0600); err != nil {
		t.Fatal(err)
	}
	watchdog := false
	check := func(first, interrupted bool) {
		t.Helper()
		calls := 0
		start := preparedStart{watchdogGraphics: watchdog, installGraphics: func(context.Context) (string, error) {
			calls++
			return replacement, nil
		}}
		copy, err := m.library.Read(spec.ID)
		if err != nil {
			t.Fatal(err)
		}
		setting, explicit := os.LookupEnv(vulkanCopyEnv)
		err = start.prepare(t.Context(), m.library, &copy, dir, "", first, false, true)
		defer start.packageLock.Close()
		defer start.owner.Close()
		defer start.channels.Close()
		if err != nil {
			t.Fatal(err)
		}
		eligible := first && (interrupted || watchdog || setting == "1") && (runtime.GOOS == "windows" || runtime.GOOS == "linux") && runtime.GOARCH == "amd64"
		want := eligible && !explicit
		if eligible && (want || setting == "1") && old != "" {
			if calls != 1 || !start.compatEngine || copy.RegisteredRuntime != spec.Runtime || copy.LegacyPhoneLayout != !oldManifest.Capabilities.VirtIOSound || start.command.Path != engine.NativeExecutable(replacement) {
				t.Fatalf("wrong retry command: %s, installed=%d", start.command.Path, calls)
			}
		} else if calls != 0 || start.compatEngine || copy.Runtime != spec.Runtime {
			t.Fatal("unexpected engine substitution")
		}
		envForced := slices.Contains(start.command.Env, vulkanCopyEnv+"=1")
		if start.interrupted != interrupted || start.graphicsRetry != want || envForced != (want || setting == "1") {
			t.Fatalf("first=%v interrupted=%v: unexpected retry=%v", first, interrupted, start.graphicsRetry)
		}
		if value, ok := os.LookupEnv(vulkanCopyEnv); ok != explicit || value != setting {
			t.Fatal("changed daemon environment")
		}
	}
	check(true, false)
	if err := vm.MarkNativeRun(spec, false); err != nil {
		t.Fatal(err)
	}
	check(false, true)
	t.Setenv(vulkanCopyEnv, "0")
	check(true, true)
	t.Setenv(vulkanCopyEnv, "1")
	check(true, true)
	unsetGraphicsMode(t)
	check(true, true)
	if old == "" && runtime.GOOS == "windows" && runtime.GOARCH == "amd64" {
		// The placeholder executable cannot spawn. A failed CreateProcess must
		// release ownership without hiding the last real child's fatal.
		if _, err := m.FirstBoot(t.Context(), spec.ID, true, nil); err == nil {
			t.Fatal("started placeholder engine")
		}
		log, err := os.ReadFile(filepath.Join(dir, "logs", "engine.log"))
		if err != nil || !strings.Contains(string(log), spawnAborted) {
			t.Fatal("no pre-spawn failure recorded", err)
		}
		check(true, true)
	}
	if err := vm.FinishNativeRun(bundle); err != nil {
		t.Fatal(err)
	}
	check(true, false)
	// QMP quit on a migration watchdog removed the interrupted marker. The
	// newest engine wrote no graphics fatal. Only setup may carry the policy.
	if err := os.WriteFile(filepath.Join(dir, "logs", "engine.log"), []byte(graphicsStart+"userspace panic: datamigrator plugin SpringBoard.migrator hang\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// No log evidence and a clean marker must not select an engine on their
	// own. An explicit opt-in applies to setup even without the fatal line.
	check(true, false)
	t.Setenv(vulkanCopyEnv, "1")
	check(true, false)
	check(false, false)
	unsetGraphicsMode(t)
	watchdog = true
	check(true, false)
	check(false, false)
	t.Setenv(vulkanCopyEnv, "0")
	check(true, false)
}

func TestShouldDefaultCopyModeForVendors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		vendors []uint32
		want    bool
	}{
		{"empty", nil, false},
		{"intel only", []uint32{IntelVendorID}, true},
		{"intel duplicate", []uint32{IntelVendorID, IntelVendorID}, true},
		{"hybrid nvidia", []uint32{IntelVendorID, NVIDIAVendorID}, false},
		{"hybrid amd", []uint32{IntelVendorID, AMDVendorID}, false},
		{"nvidia only", []uint32{NVIDIAVendorID}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldDefaultCopyModeForVendors(tc.vendors); got != tc.want {
				t.Fatalf("vendors=%x got=%v want=%v", tc.vendors, got, tc.want)
			}
		})
	}
}

func TestIntelGPUDefaultCopyMode(t *testing.T) {
	if (runtime.GOOS != "windows" && runtime.GOOS != "linux") || runtime.GOARCH != "amd64" {
		t.Skip("Intel default copy mode applies to Windows/Linux amd64")
	}
	prevIntel := defaultIntelCopyGPU
	defaultIntelCopyGPU = func() bool { return true }
	t.Cleanup(func() { defaultIntelCopyGPU = prevIntel })
	unsetGraphicsMode(t)

	spec := vm.Spec{Engine: "sinapis-ios", System: "ios", Runtime: t.TempDir()}
	var start preparedStart
	start.prepareIntelCopyMode(spec)
	if !start.intelCopyMode {
		t.Fatal("expected Intel default copy mode to activate when env is unset")
	}
	cmd := &exec.Cmd{Env: []string{"KEEP=1"}}
	if !requestGraphicsRetry(cmd) || !slices.Contains(cmd.Env, vulkanCopyEnv+"=1") {
		t.Fatal("expected SINAPIS_VULKAN_COPY_GUEST_MEMORY=1 in child env")
	}

	// Explicit opt-out must disable Intel default copy mode.
	t.Setenv(vulkanCopyEnv, "0")
	var optOut preparedStart
	optOut.prepareIntelCopyMode(spec)
	if optOut.intelCopyMode {
		t.Fatal("explicit SINAPIS_VULKAN_COPY_GUEST_MEMORY=0 must override Intel default")
	}

	// Non-iOS guest must stay unaffected.
	unsetGraphicsMode(t)
	var macStart preparedStart
	macStart.prepareIntelCopyMode(vm.Spec{Engine: "sinapis-ios", System: "macos", Runtime: spec.Runtime})
	if macStart.intelCopyMode {
		t.Fatal("non-iOS guest must not inherit Intel iOS copy mode")
	}
}

func TestDetectHardwareGPUVendorsSmoke(t *testing.T) {
	vendors := detectHardwareGPUVendors()
	t.Logf("detected hardware GPU vendors: %#x", vendors)
}
