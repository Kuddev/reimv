package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kuddev/reimv/internal/iosbuild"
	"github.com/Kuddev/reimv/internal/nativecomponents"
	"github.com/Kuddev/reimv/internal/nativeios"
	"github.com/Kuddev/reimv/internal/provision"
	"github.com/Kuddev/reimv/internal/uiapi"
	"github.com/Kuddev/reimv/internal/vm"
)

// Seed a failed ninth step without downloading guest software.
type stoppedAtSetup struct{}

func (stoppedAtSetup) RunStep(_ context.Context, _ provision.Record, step string, _ func(uiapi.Step)) error {
	if step == "setup" {
		return errors.New("interrupted setup")
	}
	return nil
}

// Opt-in release test: packaged CLI -> private daemon -> task retry -> pinned
// installer. A deliberately invalid accelerator stops the test before spawn
// (hosts short on RAM may reject admission even earlier). No guest required.
func TestPackagedGraphicsRetry(t *testing.T) {
	cli, old, archive := os.Getenv("REIMV_TEST_CLI"), os.Getenv("REIMV_TEST_OLD_ENGINE_ZIP"), os.Getenv("REIMV_TEST_RETRY_ENGINE_ZIP")
	if cli == "" || old == "" || archive == "" {
		t.Skip("set REIMV_TEST_CLI, REIMV_TEST_OLD_ENGINE_ZIP and REIMV_TEST_RETRY_ENGINE_ZIP to verified Windows x64 artifacts")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	root := t.TempDir()
	bundle := filepath.Join(root, "test phone")
	managed := filepath.Join(root, "engines", "components", "ios-engine", strings.Repeat("a", 64))
	must(os.MkdirAll(managed, 0700))
	must(os.MkdirAll(bundle, 0700))
	write := func(path string, value any) {
		t.Helper()
		data, err := json.Marshal(value)
		must(err)
		must(os.WriteFile(path, data, 0600))
	}
	z, err := zip.OpenReader(old)
	must(err)
	manifest, err := fs.ReadFile(z, "manifest.json")
	must(err)
	must(z.Close())
	must(os.WriteFile(filepath.Join(managed, "manifest.json"), manifest, 0600))
	must(os.WriteFile(filepath.Join(managed, "fastqvm.exe"), []byte("placeholder"), 0600))
	for name, body := range map[string]string{"OpenAVB.bin": "test", "OpenSEP.bin": "test", "Disk.img": strings.Repeat("x", 4096), "nvram.bin": "test", "ecid": "0x42", "gfx-res": "393x852"} {
		must(os.WriteFile(filepath.Join(bundle, name), []byte(body), 0600))
	}
	lib := vm.Library{Root: root}
	spec, err := lib.Create(vm.Spec{Name: "Test", Engine: uiapi.NativeIOSEngine, System: "ios", Directory: bundle, Runtime: managed, CID: 3, CPUs: 2, MemoryGiB: 2, DiskGiB: 32})
	must(err)
	must(vm.MarkNativeRun(spec, false))
	log, err := lib.LogPath(spec.ID)
	must(err)
	fatal := []byte("[2026-12-28T09:19:21Z] start Test\nreims-vgpu: fatal: the Vulkan device was lost\n")
	must(os.WriteFile(log, fatal, 0600))
	store := provision.Store{Root: filepath.Join(root, "tasks")}
	r, err := store.Create(ctx, uiapi.Request{System: "ios", Name: spec.Name, Model: "iPhone17,3", Version: "26.6.2", Directory: bundle, Resources: uiapi.Resources{CPUs: 2, MemoryGiB: 2, DiskGiB: 32}})
	must(err)
	id := r.Task.ID
	if r, err = store.Run(ctx, id, stoppedAtSetup{}, nil); err == nil || r.Task.State != "failed" {
		t.Fatal("failed to create interrupted task", err)
	}
	work := filepath.Join(root, "preparation", id)
	must(os.MkdirAll(work, 0700))
	write(filepath.Join(bundle, "sinapis-bundle.json"), iosbuild.Bundle{Directory: bundle, CID: spec.CID, ECID: 66, TaskID: id})
	write(filepath.Join(work, "inputs.json"), nativeios.Inputs{Schema: 1, Scale: 1, DisplayHz: 30, Model: r.Request.Model, Version: r.Request.Version, Runtime: managed, OpenAVB: filepath.Join(bundle, "OpenAVB.bin"), OpenSEP: filepath.Join(bundle, "OpenSEP.bin"), PreparedRestore: filepath.Join(root, "restore")})
	write(filepath.Join(work, "install.json"), map[string]any{"TaskID": id, "ECID": 66, "GuestFilesVerified": true, "BootPrepared": true})
	write(filepath.Join(work, "boot.json"), map[string]any{"TaskID": id, "VMID": spec.ID, "ECID": 66, "GuestReady": true, "MigrationDone": true, "Unlocked": false})
	unchanged := map[string][]byte{}
	for _, path := range []string{filepath.Join(root, "vms", spec.ID, "vm.toml"), filepath.Join(work, "inputs.json"), filepath.Join(work, "boot.json"), filepath.Join(managed, "manifest.json")} {
		unchanged[path], err = os.ReadFile(path)
		must(err)
	}
	var requests atomic.Int32
	var available atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests.Add(1)
		if !available.Load() || req.URL.Path != "/"+filepath.Base(archive) {
			http.NotFound(w, req)
			return
		}
		http.ServeFile(w, req, archive)
	}))
	defer server.Close()
	t.Setenv("REIMV_DATA_DIR", root)
	t.Setenv("REIMV_IOS_ENGINE_DIR", "")
	t.Setenv("REIMV_RELEASE_BASE_URL", server.URL)
	t.Setenv("REIMV_ACCELERATOR", "test-no-spawn")
	for _, name := range []string{"REIMV_VULKAN_COPY_GUEST_MEMORY", "SINAPIS_VULKAN_COPY_GUEST_MEMORY"} {
		t.Setenv(name, "")
		must(os.Unsetenv(name))
	}
	serverCmd := exec.CommandContext(ctx, cli, "daemon", "--data-dir", root)
	must(serverCmd.Start())
	defer func() { cancel(); _ = serverCmd.Wait() }()
	for {
		if err := exec.CommandContext(ctx, cli, "vm", "list", "--no-start", "--data-dir", root).Run(); err == nil {
			break
		}
		must(ctx.Err())
		time.Sleep(100 * time.Millisecond)
	}
	updated := r.Task.Updated
	var lastSequence uint64
	for attempt := 0; attempt < 3; attempt++ {
		available.Store(attempt == 1)
		prior := requests.Load()
		cmd := exec.CommandContext(ctx, cli, "task", "retry", "--wait", "25s", "--no-start", "--data-dir", root, id)
		var diagnostics bytes.Buffer
		cmd.Stderr = &diagnostics
		out, err := cmd.Output()
		if err == nil || ctx.Err() != nil {
			t.Fatalf("expected launch guard: %v %s", err, out)
		}
		var response struct{ Task preparationResult }
		if err := json.Unmarshal(out, &response); err != nil || response.Task.ID != id || response.Task.State != "failed" {
			t.Fatalf("no fresh CLI result: %v %s", err, diagnostics.String())
		}
		result, err := store.Read(id)
		must(err)
		if !result.Task.Updated.After(updated) || result.Task.Error != response.Task.Error {
			t.Fatal("stale task result")
		}
		updated = result.Task.Updated
		data, err := os.ReadFile(log)
		must(err)
		t.Logf("attempt %d: requests=%d, result=%s", attempt, requests.Load()-prior, result.Task.Error)
		if result.Task.State != "failed" || result.Task.Progress >= 1 || result.Task.Steps[7].State != "completed" || result.Task.Steps[8].State != "failed" {
			t.Fatalf("wrong checkpoint: %s", out)
		}
		if !bytes.Equal(data, fatal) {
			t.Fatal("pre-spawn failure overwrote the previous engine log")
		}
		if attempt == 0 {
			if requests.Load() == 0 || !strings.Contains(result.Task.Error, "图形兼容引擎") {
				t.Fatalf("failed download lost retry: %s", out)
			}
		} else if !strings.Contains(result.Task.Error, "test-no-spawn") && !strings.Contains(result.Task.Error, "insufficient available memory") {
			t.Fatalf("did not reach the post-verification launch guard: %s", out)
		}
		verified := false
		for _, entry := range result.Task.Logs {
			if entry.Sequence > lastSequence && entry.Text == "正在核对图形兼容引擎文件和设备布局" {
				verified = true
			}
			lastSequence = max(lastSequence, entry.Sequence)
		}
		if verified != (attempt > 0) {
			t.Fatal("unexpected installation verification on this attempt")
		}
		if attempt == 2 && requests.Load() != prior {
			t.Fatal("verified retry needed network")
		}
		for path, before := range unchanged {
			after, err := os.ReadFile(path)
			must(err)
			if !bytes.Equal(before, after) {
				t.Fatalf("changed %s", filepath.Base(path))
			}
		}
	}
	pkg := nativecomponents.WindowsEnginePackage()
	matches, err := filepath.Glob(filepath.Join(root, "engines", "components", pkg.ID, "*", "fastqvm.exe"))
	must(err)
	if len(matches) != 2 {
		t.Fatal("expected the original engine and a single side-by-side installation")
	}
}
