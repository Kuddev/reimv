package vm

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompactRequiresStoppedVM(t *testing.T) {
	dir := cloneSource(t)
	release, err := acquireSnapshotLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := CompactDisk(t.Context(), dir, "", SnapshotOptions{}); err == nil || !strings.Contains(err.Error(), "磁盘锁") {
		t.Fatalf("expected ownership error, got %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := CompactDisk(ctx, dir, "", SnapshotOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestQEMUCompactPreservesBackingAndRefusesSnapshots(t *testing.T) {
	img, qio := os.Getenv("SINAPIS_TEST_QEMU_IMG"), os.Getenv("SINAPIS_TEST_QEMU_IO")
	if img == "" || qio == "" {
		t.Skip("requires qemu-img and qemu-io")
	}
	dir := cloneSource(t)
	run := func(tool string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), tool, args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(args, err, string(out))
		}
	}
	const leaf = "Disk.qcow2"
	run(qio, "-f", "raw", "-c", "write -P 0x31 0 2M", "Disk.img")
	run(img, "create", "-f", "qcow2", "-F", "raw", "-b", "Disk.img", leaf)
	run(qio, "-f", "qcow2", "-c", "write -z 0 1M", "-c", "write -P 0x55 2M 8M", leaf)
	opts := SnapshotOptions{QEMUImg: img}
	result, err := CompactDisk(t.Context(), dir, "zstd", opts)
	if err != nil || !result.Replaced || result.AfterBytes >= result.BeforeBytes {
		t.Fatal(result, err)
	}
	t.Logf("allocated bytes: %d -> %d", result.BeforeBytes, result.AfterBytes)
	run(qio, "-r", "-f", "qcow2", "-c", "read -P 0 0 1M", "-c", "read -P 0x31 1M 1M", "-c", "read -P 0x55 2M 8M", leaf)
	run(qio, "-r", "-f", "raw", "-c", "read -P 0x31 0 2M", "Disk.img")
	p := filepath.Join(dir, leaf)
	if err := os.Link(p, filepath.Join(dir, "shared")); err != nil {
		t.Fatal(err)
	}
	if _, err := CompactDisk(t.Context(), dir, "", opts); err == nil {
		t.Fatal("shared leaf accepted")
	}
	if err := os.Remove(filepath.Join(dir, "shared")); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := CompactDisk(t.Context(), dir, "sparse", opts); err != nil || r.Replaced {
		t.Fatal("larger result must be discarded", r, err)
	}
	run(img, "snapshot", "-c", "keep", leaf)
	if _, err := CompactDisk(t.Context(), dir, "", opts); err == nil {
		t.Fatal("internal snapshot would be lost")
	}
	run(img, "snapshot", "-a", "keep", leaf)
	run(img, "snapshot", "-d", "keep", leaf)
	run(img, "bitmap", "--add", leaf, "dirty")
	if _, err := CompactDisk(t.Context(), dir, "", opts); err == nil {
		t.Fatal("persistent bitmap would be lost")
	}
	if after, err := os.Stat(p); err != nil || !os.SameFile(before, after) {
		t.Fatal("original replaced", err)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, ".compact-*")); len(files) != 0 {
		t.Fatal(files)
	}
}
