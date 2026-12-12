package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Kuddev/sinapis/internal/apiv1"
	"github.com/Kuddev/sinapis/internal/hostapp"
	"github.com/Kuddev/sinapis/internal/uiapi"
	"github.com/Kuddev/sinapis/internal/vm"
)

func startDiskDaemon(t *testing.T, dir, runtimeDir string) (string, string) {
	t.Helper()
	root, err := os.MkdirTemp("", "sp-disk-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	spec, err := (vm.Library{Root: root}).Create(vm.Spec{
		Name: "disk", Engine: uiapi.NativeIOSEngine, Directory: dir, Runtime: runtimeDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- hostapp.Serve(ctx, root) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	client := apiv1.NewClient(root)
	client.NoStart = true
	defer client.Close()
	ready, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	for {
		if _, err := client.Load(ready); err == nil {
			break
		} else if ready.Err() != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return root, spec.ID
}

func TestQEMUCompactByIDAndDirectory(t *testing.T) {
	img, qio := os.Getenv("SINAPIS_TEST_QEMU_IMG"), os.Getenv("SINAPIS_TEST_QEMU_IO")
	if img == "" || qio == "" {
		t.Skip("requires qemu-img and qemu-io")
	}
	dir := t.TempDir()
	run := func(tool string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), tool, args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(args, err, string(out))
		}
	}
	run(img, "create", "-f", "raw", "Disk.img", "64M")
	run(img, "create", "-f", "qcow2", "-F", "raw", "-b", "Disk.img", "Disk.qcow2")
	run(qio, "-f", "qcow2", "-c", "write -P 0x42 4M 8M", "Disk.qcow2")
	root, id := startDiskDaemon(t, dir, filepath.Dir(img))
	compact := func(args ...string) vm.CompactResult {
		t.Helper()
		var out bytes.Buffer
		if err := Run(t.Context(), append([]string{"vm", "compact"}, args...), &out, new(bytes.Buffer)); err != nil {
			t.Fatal(err)
		}
		var result vm.CompactResult
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := compact("--data-dir", root, "--no-start", "--compression", "zstd", id)
	if !first.Replaced || first.AfterBytes >= first.BeforeBytes {
		t.Fatal(first)
	}
	t.Logf("daemon allocation: %d -> %d", first.BeforeBytes, first.AfterBytes)
	second := compact("--directory", dir, "--runtime", filepath.Dir(img), "--compression", "sparse")
	if second.Replaced || second.BeforeBytes != first.AfterBytes || second.AfterBytes != first.AfterBytes {
		t.Fatal(first, second)
	}
	run(qio, "-r", "-f", "qcow2", "-c", "read -P 0x42 4M 8M", "Disk.qcow2")
	run(qio, "-r", "-f", "raw", "-c", "read -P 0 4M 8M", "Disk.img")
}
