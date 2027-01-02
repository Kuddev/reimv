package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/Kuddev/reimv/internal/brand"
	"github.com/Kuddev/reimv/internal/vm"
)

func TestManagedPhoneOverride(t *testing.T) {
	root := t.TempDir()
	old := filepath.Join(root, "engines", "components", "ios-engine", strings.Repeat("a", 64))
	dir := filepath.Join(root, "完整引擎 018")
	put := func(dir, name string, data []byte) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	platform := "windows-amd64"
	oldBin := "fastqvm.exe"
	reqFiles := []string{"fastqvm.exe", "qemu-img.exe", "reims_vgpu_c.dll", "vulkan-1.dll", "renderer-manifest.json", "support.dll"}
	supportFile := "support.dll"
	rendererFile := "reims_vgpu_c.dll"
	unlistedFile := "unlisted.dll"
	if runtime.GOOS == "linux" {
		platform = "linux-amd64"
		oldBin = "fastqvm"
		reqFiles = []string{"fastqvm", "qemu-img", "lib/libreims_vgpu_c.so", "support.so"}
		supportFile = "support.so"
		rendererFile = "lib/libreims_vgpu_c.so"
		unlistedFile = "unlisted.so"
	}
	put(old, "manifest.json", []byte(`{"schema":1,"platform":"`+platform+`","capabilities":{"board":"vresearch101"}}`))
	put(old, oldBin, []byte("old"))
	files := map[string]string{}
	for _, n := range reqFiles {
		put(dir, n, []byte(n))
		files[n] = fmt.Sprintf("%x", sha256.Sum256([]byte(n)))
	}
	save := func() {
		data, err := json.Marshal(files)
		if err != nil {
			t.Fatal(err)
		}
		put(dir, "manifest.json", []byte(`{"schema":1,"platform":"`+platform+`","capabilities":{"board":"vresearch101","accelerator":"tcg","cpu":"apple-gxf","graphics":true,"frames_shm":true,"input_touch":true,"virtio_sound":true},"files":`+string(data)+`}`))
	}
	save()
	original := vm.Spec{Name: "phone", Engine: "sinapis-ios", Directory: t.TempDir(), Runtime: old, CID: 3}
	spec := original
	if err := usePhoneEngine(t.Context(), &spec, dir, ""); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Runtime != canonical || spec.RegisteredRuntime != old || !spec.LegacyPhoneLayout {
		t.Fatalf("unexpected override: %+v", spec)
	}
	// Automatic use pins the bytes actually decoded, not a self-reported
	// version or the file list in the local component receipt.
	pin, err := phoneManifestHash(dir)
	if err != nil {
		t.Fatal(err)
	}
	auto := original
	if err := usePhoneEngine(t.Context(), &auto, dir, pin); err != nil || !reflect.DeepEqual(auto, spec) {
		t.Fatalf("pinned engine: %v", err)
	}
	for _, extra := range []bool{false, true} {
		attempt := original
		want := retryGraphicsManifest
		if extra {
			put(dir, unlistedFile, []byte("unlisted"))
			want = pin
		}
		if err := usePhoneEngine(t.Context(), &attempt, dir, want); err == nil || !reflect.DeepEqual(attempt, original) {
			t.Fatal("automatic selection accepted wrong release or unlisted DLL")
		}
	}
	if err := os.Remove(filepath.Join(dir, unlistedFile)); err != nil {
		t.Fatal(err)
	}
	// Exercise the public alias through both entry points without normalizing
	// unrelated environment variables in the parent test process.
	supportedHost := (runtime.GOOS == "windows" || runtime.GOOS == "linux") && runtime.GOARCH == "amd64"
	if supportedHost {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestPhoneOverrideStartup$")
		cmd.Env = append(os.Environ(), "REIMV_TEST_OVERRIDE_ROOT="+root, "REIMV_IOS_ENGINE_DIR="+dir, "SINAPIS_IOS_ENGINE_DIR=stale")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("startup override: %v\n%s", err, output)
		}
	}
	t.Setenv("SINAPIS_IOS_ENGINE_DIR", dir)
	fromEnv := original
	if err := resolvePhoneForStart(t.Context(), root, &fromEnv); err != nil {
		t.Fatal(err)
	}
	if supportedHost {
		if !reflect.DeepEqual(fromEnv, spec) {
			t.Fatalf("override not resolved: %+v", fromEnv)
		}
	} else if !reflect.DeepEqual(fromEnv, original) {
		t.Fatal("unsupported host runtime changed")
	}
	for _, other := range []vm.Spec{{Engine: "sinapis-ios", Runtime: t.TempDir()}, {Engine: "sinapis-ios", Runtime: old, System: "macos"}, {Engine: "vphone-cli", Runtime: old}} {
		got := other
		if err := resolvePhoneForStart(t.Context(), root, &got); err != nil || !reflect.DeepEqual(got, other) {
			t.Fatalf("unrelated runtime affected: %+v %v", got, err)
		}
	}
	t.Setenv("SINAPIS_IOS_ENGINE_DIR", "")
	restored := original
	if err := resolvePhoneForStart(t.Context(), root, &restored); err != nil || !reflect.DeepEqual(restored, original) {
		t.Fatalf("restore: %+v %v", restored, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := usePhoneEngine(ctx, &restored, dir, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	reject := func(dir string) {
		t.Helper()
		attempt := original
		if err := usePhoneEngine(t.Context(), &attempt, dir, ""); err == nil || !reflect.DeepEqual(attempt, original) {
			t.Fatalf("accepted or partially applied %q: %+v %v", dir, attempt, err)
		}
	}
	reject("relative")
	put(dir, supportFile, []byte("corrupt"))
	reject(dir)
	put(dir, supportFile, []byte(supportFile))
	files["../escape.dll"] = files[supportFile]
	save()
	reject(dir)
	delete(files, "../escape.dll")
	delete(files, rendererFile)
	save()
	reject(dir)
}

func TestPhoneOverrideStartup(t *testing.T) {
	root := os.Getenv("REIMV_TEST_OVERRIDE_ROOT")
	if root == "" {
		t.Skip("run by TestManagedPhoneOverride")
	}
	want, err := filepath.EvalSymlinks(os.Getenv("REIMV_IOS_ENGINE_DIR"))
	if err != nil {
		t.Fatal(err)
	}
	// Both the launcher and the daemon call InitEnvironment on startup.
	for range 2 {
		if err := brand.InitEnvironment(); err != nil {
			t.Fatal(err)
		}
	}
	old := filepath.Join(root, "engines", "components", "ios-engine", strings.Repeat("a", 64))
	spec := vm.Spec{Engine: "sinapis-ios", Runtime: old}
	if err := resolvePhoneForStart(t.Context(), root, &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Runtime != want || spec.RegisteredRuntime != old {
		t.Fatalf("override lost during startup: %+v", spec)
	}
}

func TestFullWindowsReleaseOverride(t *testing.T) {
	dir := os.Getenv("REIMV_TEST_ENGINE_DIR")
	if dir == "" {
		t.Skip("set REIMV_TEST_ENGINE_DIR to the separately verified extracted Windows release")
	}
	if err := verifyPhoneFiles(t.Context(), dir, ""); err != nil {
		t.Fatal(err)
	}
	spec := vm.Spec{Runtime: dir}
	if err := usePhoneEngine(t.Context(), &spec, dir, ""); err != nil {
		t.Fatal(err)
	}
}
