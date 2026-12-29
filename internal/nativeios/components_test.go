package nativeios

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Kuddev/reimv/internal/engine"
	"github.com/Kuddev/reimv/internal/nativecomponents"
	"github.com/Kuddev/reimv/internal/provision"
	"github.com/Kuddev/reimv/internal/store"
)

func TestComponentInstallationPinsPathsAndPreservesPlanOnRetry(t *testing.T) {
	d, _, r, inputs := fixture(t)
	work := filepath.Join(d.Root, "preparation", r.Task.ID)
	if err := os.MkdirAll(work, 0700); err != nil {
		t.Fatal(err)
	}
	failed := true
	d.InstallComponents = func(context.Context, func(store.Progress)) (nativecomponents.Base, error) {
		if failed {
			return nativecomponents.Base{}, errors.New("connection interrupted")
		}
		return nativecomponents.Base{Runtime: inputs.Runtime, RestoreHelper: filepath.Join(inputs.Runtime, "restore.exe"), OpenAVB: inputs.OpenAVB, OpenSEP: inputs.OpenSEP}, nil
	}
	if _, err := d.installForPlatform(context.Background(), work, inputs, "windows", "amd64", func(string, int64, int64) {}); err == nil {
		t.Fatal("failed install accepted")
	}
	plan, err := os.ReadFile(filepath.Join(work, "host-components.json"))
	if err != nil {
		t.Fatal(err)
	}
	failed = false
	installed, err := d.installForPlatform(context.Background(), work, inputs, "windows", "amd64", func(string, int64, int64) {})
	if err != nil {
		t.Fatal(err)
	}
	var saved Inputs
	if err = readJSON(filepath.Join(work, "inputs.json"), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Runtime != installed.Runtime || saved.RestoreHelper != installed.RestoreHelper || saved.OpenAVB != inputs.OpenAVB || saved.OpenSEP != inputs.OpenSEP {
		t.Fatal("installed component paths were not retained")
	}
	again, err := os.ReadFile(filepath.Join(work, "host-components.json"))
	if err != nil || string(plan) != string(again) {
		t.Fatal("retry changed the pinned component plan", err)
	}
}

func TestLinuxComponentSelectionRetainsPortableAndExplicitRuntimes(t *testing.T) {
	d, _, _, p := fixture(t)
	work := t.TempDir()
	p.Runtime = filepath.Join(d.Root, "engines", "sinapis-ios")
	write(t, filepath.Join(p.Runtime, "manifest.json"), []byte(`{"schema":1}`))
	write(t, engine.NativeExecutable(p.Runtime), []byte("portable"))
	plan := filepath.Join(work, "host-components.json")
	for _, dir := range []string{p.Runtime, filepath.Join(d.Root, "explicit")} {
		p.Runtime = dir
		got, err := d.installForPlatform(context.Background(), work, p, "linux", "amd64", func(string, int64, int64) {})
		if err != nil || got != p {
			t.Fatalf("replaced runtime: %+v %v", got, err)
		}
		if _, err := os.Stat(plan); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected component plan: %v", err)
		}
	}
}

func TestLinuxComponentsPinBeforeDownloadAndReuseVerifiedCache(t *testing.T) {
	d, _, _, p := fixture(t)
	work := t.TempDir()
	p.Runtime = filepath.Join(d.Root, "engines", "sinapis-ios")
	p.RestoreHelper = filepath.Join(d.Root, "restore")
	plan := filepath.Join(work, "host-components.json")
	emit := func(string, int64, int64) {}
	// No published binary pin in source builds. Do not save a dead plan
	// that blocks a subsequent release build from fetching its engine.
	if _, err := d.installForPlatform(context.Background(), work, p, "linux", "amd64", emit); !errors.Is(err, provision.ErrWaiting) {
		t.Fatalf("missing engine: %v", err)
	}
	if _, err := os.Stat(plan); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pinned a dead plan: %v", err)
	}
	packages := []nativecomponents.Package{{ID: "ios-engine", Platform: "linux-amd64"}, {ID: "ios-boot-roms", Platform: "linux-amd64"}}
	cache, err := d.downloadCache()
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	// Use local CAS fixtures and a closed endpoint so any fetch fails.
	source := func(name, content string) nativecomponents.Source {
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
		path, err := cache.Path(digest)
		if err != nil {
			t.Fatal(err)
		}
		write(t, path, []byte(content))
		return nativecomponents.Source{File: name, Artifact: store.Artifact{
			ID: filepath.Base(name), Size: int64(len(content)), SHA256: digest, URLs: []string{"http://127.0.0.1:1/closed"},
		}}
	}
	exe := filepath.Base(engine.NativeExecutable(p.Runtime))
	manifest := fmt.Sprintf(`{"schema":1,"platform":"linux-amd64","files":{"%s":"%x"}}`, exe, sha256.Sum256([]byte("engine")))
	packages[0].Required = []string{"manifest.json", exe}
	packages[0].Sources = []nativecomponents.Source{source("manifest.json", manifest), source(exe, "engine")}
	packages[1].Required = []string{"OpenAVB/OpenAVB.bin", "OpenSEP/OpenSEP.bin"}
	packages[1].Sources = []nativecomponents.Source{source(packages[1].Required[0], "avb"), source(packages[1].Required[1], "sep")}
	if err := writeJSON(plan, packages); err != nil {
		t.Fatal(err)
	}
	installed, err := d.installForPlatform(context.Background(), work, p, "linux", "amd64", emit)
	if err != nil || installed.Runtime == p.Runtime || installed.RestoreHelper != p.RestoreHelper || installed.FirmwareHelper != p.FirmwareHelper {
		t.Fatalf("installed=%+v err=%v", installed, err)
	}
	write(t, filepath.Join(installed.Runtime, exe), []byte("damaged"))
	write(t, installed.OpenAVB, []byte("changed"))
	again, err := d.installForPlatform(context.Background(), work, installed, "linux", "amd64", emit)
	if err != nil || again != installed {
		t.Fatalf("did not reuse pinned components: %+v %v", again, err)
	}
	if data, err := os.ReadFile(filepath.Join(again.Runtime, exe)); err != nil || string(data) != "engine" {
		t.Fatalf("managed engine was not repaired: %q %v", data, err)
	}
	if data, err := os.ReadFile(again.OpenAVB); err != nil || string(data) != "avb" {
		t.Fatalf("failed to repair from cache: %q %v", data, err)
	}
	if _, err := d.installForPlatform(context.Background(), work, p, "windows", "amd64", emit); err == nil {
		t.Fatal("accepted a Linux plan as Windows components")
	}
	// 旧计划仍可复用引导 ROM，但不能再取回旧引擎覆盖本机的 FastQVM。
	packages[0].Required = []string{"manifest.json", "qemu-system-aarch64"}
	if err := writeJSON(plan, packages); err != nil {
		t.Fatal(err)
	}
	if _, err := d.installForPlatform(context.Background(), work, p, "linux", "amd64", emit); err == nil {
		t.Fatal("accepted legacy engine without a local FastQVM")
	}
	write(t, filepath.Join(p.Runtime, "manifest.json"), []byte(`{"schema":1}`))
	write(t, engine.NativeExecutable(p.Runtime), []byte("portable"))
	got, err := d.installForPlatform(context.Background(), work, p, "linux", "amd64", emit)
	if err != nil || got.Runtime != p.Runtime || got.OpenAVB != installed.OpenAVB || got.OpenSEP != installed.OpenSEP {
		t.Fatalf("lost portable FastQVM or verified ROMs: %+v %v", got, err)
	}
	// A manually extracted release still uses the independently verified
	// ROMs, and discovers the Linux helper without looking on PATH.
	p.CatalogID, p.RestoreHelper = "ios-iphone17-3-23g90-cloud-23e5207q", ""
	if err := writeJSON(plan, packages[1:]); err != nil {
		t.Fatal(err)
	}
	if _, err = d.installForPlatform(context.Background(), work, p, "linux", "amd64", emit); !errors.Is(err, provision.ErrWaiting) {
		t.Fatalf("missing restore helper: %v", err)
	}
	helper := filepath.Join(p.Runtime, "restore-tools", "sinapis-restore-core")
	write(t, helper, []byte("restore"))
	write(t, filepath.Join(filepath.Dir(helper), "manifest.json"), []byte(`{"schema":1}`))
	got, err = d.installForPlatform(context.Background(), work, p, "linux", "amd64", emit)
	if err != nil || got.Runtime != p.Runtime || got.RestoreHelper != helper || got.OpenSEP != installed.OpenSEP {
		t.Fatalf("portable catalog: %+v %v", got, err)
	}
}

func TestFindFirmwareHelperPrefersIsolatedDirectories(t *testing.T) {
	root := t.TempDir()
	engineDir := filepath.Join(root, "engines", "sinapis-ios")
	if got := findFirmwareHelper(root, engineDir, ".exe"); got != filepath.Join(engineDir, "firmware-tools", "sinapis-firmware.exe") {
		t.Fatalf("default path = %q", got)
	}
	legacy := filepath.Join(engineDir, "sinapis-firmware.exe")
	write(t, legacy, []byte("legacy"))
	if got := findFirmwareHelper(root, engineDir, ".exe"); got != legacy {
		t.Fatalf("legacy fallback = %q, want %q", got, legacy)
	}
	isolated := filepath.Join(root, "engines", "sinapis-firmware", "sinapis-firmware.exe")
	write(t, isolated, []byte("isolated"))
	if got := findFirmwareHelper(root, engineDir, ".exe"); got != isolated {
		t.Fatalf("isolated dir = %q, want %q", got, isolated)
	}
	nested := filepath.Join(engineDir, "firmware-tools", "sinapis-firmware.exe")
	write(t, nested, []byte("nested"))
	if got := findFirmwareHelper(root, engineDir, ".exe"); got != nested {
		t.Fatalf("firmware-tools = %q, want %q", got, nested)
	}
}

func TestFindLocalRestoreHelperRecognizesManualDirectory(t *testing.T) {
	root := t.TempDir()
	engineDir := filepath.Join(root, "engines", "sinapis-ios")
	if got := findLocalRestoreHelper(root, engineDir, ".exe"); got != "" {
		t.Fatalf("unexpected helper: %q", got)
	}
	helper := filepath.Join(root, "engines", "ios-restore", "sinapis-restore-core.exe")
	write(t, helper, []byte("restore"))
	if got := findLocalRestoreHelper(root, engineDir, ".exe"); got != "" {
		t.Fatalf("accepted restore helper without manifest: %q", got)
	}
	write(t, filepath.Join(root, "engines", "ios-restore", "manifest.json"), []byte(`{"schema":1}`))
	if got := findLocalRestoreHelper(root, engineDir, ".exe"); got != helper {
		t.Fatalf("manual restore helper = %q, want %q", got, helper)
	}
}
