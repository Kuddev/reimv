package engine

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Kuddev/reimv/internal/sparse"
	"github.com/Kuddev/reimv/internal/vm"
)

// Exercise the actual file driver, not just the zero map of a qcow2 overlay.
func TestWindowsSparseRootReclaim(t *testing.T) {
	img, qio := os.Getenv("SINAPIS_TEST_QEMU_IMG"), os.Getenv("SINAPIS_TEST_QEMU_IO")
	if img == "" || qio == "" {
		t.Skip("requires FastQVM qemu-img and qemu-io")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	disk := filepath.Join(dir, "Disk.img")
	const capacity = 32 << 20
	if err := sparse.Create(disk, capacity); err != nil {
		t.Skipf("requires a sparse-capable volume: %v", err)
	}
	run := func(tool string, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(ctx, tool, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
		return out
	}
	allocated := func() int64 {
		t.Helper()
		n := vm.MeasureDiskUsage(dir).PrivateLayerBytes
		if n == nil {
			t.Fatal("cannot query physical allocation")
		}
		return *n
	}
	run(qio, "-f", "raw", "-c", "write -P 0x63 0 32M", "Disk.img")
	before := allocated()
	options := "driver=raw,file.driver=file,file.filename=Disk.img" + rootImageOptions("raw", "windows", 4)
	run(qio, "--image-opts", "-c", "write -P 0 4M 12M", "-c", "discard 16M 12M", options)
	after := allocated()
	t.Logf("raw disk: virtual=%d physical=%d -> %d", capacity, before, after)
	if before-after < 20<<20 {
		t.Fatal("the Windows backend did not release the interior sparse extents")
	}
	run(qio, "-f", "raw", "-c", "read -P 0x63 0 4M", "-c", "read -P 0 4M 24M", "-c", "read -P 0x63 28M 4M", "Disk.img")
	var regions []struct {
		Start, Length int64
		Zero, Data    bool
	}
	out := run(img, "map", "--output=json", "-f", "raw", "Disk.img")
	if err := json.Unmarshal(out, &regions); err != nil {
		t.Fatal(err)
	}
	var zeros, end int64
	for _, r := range regions {
		if r.Start != end || r.Length <= 0 || r.Length > capacity-end {
			t.Fatalf("bad extent: %s", out)
		}
		end += r.Length
		if r.Zero && !r.Data {
			if r.Start < 4<<20 || end > 28<<20 {
				t.Fatalf("data reported as a hole: %s", out)
			}
			zeros += r.Length
		}
	}
	if end != capacity || zeros < 20<<20 {
		t.Fatalf("sparse map lost the hole: %s", out)
	}
	run(img, "convert", "-f", "raw", "-O", "qcow2", "Disk.img", "copy.qcow2")
	run(img, "compare", "-f", "raw", "-F", "qcow2", "Disk.img", "copy.qcow2")
}
