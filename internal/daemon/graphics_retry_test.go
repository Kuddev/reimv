package daemon

import (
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
			if got := requestGraphicsRetry(cmd, tc.spec, root, root); got != tc.want {
				t.Fatalf("auto copy = %v, want %v", got, tc.want)
			}
			if tc.want {
				before = append(before, vulkanCopyEnv+"=1")
			}
			if !slices.Equal(before, cmd.Env) || requestGraphicsRetry(cmd, tc.spec, root, root) {
				t.Fatal("environment overwritten or applied twice")
			}
		})
	}
}

func TestGraphicsRetryPreparedStart(t *testing.T) {
	t.Setenv(vulkanCopyEnv, "")
	if err := os.Unsetenv(vulkanCopyEnv); err != nil {
		t.Fatal(err)
	}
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
	check := func(first, interrupted bool) {
		t.Helper()
		var start preparedStart
		copy, err := m.library.Read(spec.ID)
		if err != nil {
			t.Fatal(err)
		}
		err = start.prepare(t.Context(), m.library, &copy, dir, "", first, false, true)
		defer start.packageLock.Close()
		defer start.owner.Close()
		defer start.channels.Close()
		if err != nil {
			t.Fatal(err)
		}
		want := first && interrupted && runtime.GOOS == "windows" && runtime.GOARCH == "amd64"
		managed := managedPhoneRuntime(root, copy.Runtime)
		failure := lastRunGraphicsFailure(filepath.Join(dir, "logs", "engine.log"))
		envForced := slices.Contains(start.command.Env, vulkanCopyEnv+"=1")
		if start.interrupted != interrupted || start.graphicsRetry != want || envForced != want {
			t.Fatalf("first=%v interrupted=%v got interrupted=%v retry=%v want=%v managed=%v failure=%v runtime=%s/%s root=%q runtimePath=%q registered=%q env=%v", first, interrupted, start.interrupted, start.graphicsRetry, want, managed, failure, runtime.GOOS, runtime.GOARCH, root, copy.Runtime, copy.RegisteredRuntime, start.command.Env)
		}
		if _, ok := os.LookupEnv(vulkanCopyEnv); ok {
			t.Fatal("changed daemon environment")
		}
	}
	check(true, false)
	if err := vm.MarkNativeRun(spec, false); err != nil {
		t.Fatal(err)
	}
	check(false, true)
	check(true, true)
	if err := vm.FinishNativeRun(bundle); err != nil {
		t.Fatal(err)
	}
	check(true, false)
}
