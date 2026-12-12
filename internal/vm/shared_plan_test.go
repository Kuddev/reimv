package vm

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Kuddev/sinapis/internal/sparse"
)

func TestThinAllocation(t *testing.T) {
	for _, tc := range []struct {
		writes   int64
		clusters uint64
	}{{0, 4}, {1, 6}, {65536, 6}, {65537, 7}, {512 << 20, 8197}, {(512 << 20) + 1, 8199}} {
		if got := thinBytes(64<<30, uint64(tc.writes)); got != tc.clusters<<16 {
			t.Fatal(tc, got)
		}
	}
}

func TestSharedDiskRejectsUnsafeInput(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Disk.img")
	if err := sparse.Create(path, 64<<30); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ virtual, writes int64 }{{64 << 30, 0}, {32 << 30, 0}, {64 << 30, -1}, {64 << 30, 65 << 30}} {
		if _, err := PlanSharedDisk(t.Context(), dir, t.TempDir(), "", tc.virtual, tc.writes); err == nil {
			t.Fatal(tc)
		}
	}
}

func TestQEMUSharedDisk(t *testing.T) {
	img := os.Getenv("SINAPIS_TEST_QEMU_IMG")
	if img == "" {
		t.Skip("requires qemu-img")
	}
	for _, format := range []string{"raw", "qcow2"} {
		t.Run(format, func(t *testing.T) {
			src, parent := t.TempDir(), t.TempDir()
			name := "Disk.img"
			if format == "qcow2" {
				name = PackedBase
			}
			path := filepath.Join(src, name)
			if out, err := exec.CommandContext(t.Context(), img, "create", "-f", format, path, "64G").CombinedOutput(); err != nil {
				t.Fatal(err, string(out))
			}
			if err := os.Chmod(path, 0400); err != nil {
				t.Fatal(err)
			}
			plan, err := PlanSharedDisk(t.Context(), src, parent, filepath.Dir(img), 64<<30, 2<<20)
			if err != nil {
				t.Fatal(err)
			}
			stage, cleanup, err := plan.NewStage(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			orig, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			linked, err := os.Stat(filepath.Join(stage, name))
			if err != nil || !os.SameFile(orig, linked) {
				t.Fatal("template not shared", err)
			}
			usage := MeasureDiskUsage(stage)
			if usage.PrivateLayerBytes == nil || *usage.PrivateLayerBytes <= 0 || uint64(*usage.PrivateLayerBytes) > plan.RequiredBytes() {
				t.Fatal(usage)
			}
			t.Logf("%s virtual=64GiB private=%d budget=%d", format, *usage.PrivateLayerBytes, plan.RequiredBytes())
			if err := os.Remove(filepath.Join(stage, overlayName)); err != nil {
				t.Fatal(err)
			}
			if CheckRawLayout(stage) == nil {
				t.Fatal("raw fallback after losing leaf")
			}
			if err := cleanup(); err != nil {
				t.Fatal(err)
			}
			if st, err := os.Stat(path); err != nil || st.Mode().Perm()&0222 != 0 {
				t.Fatal("template changed", err)
			}
			if err := os.Chmod(path, 0600); err != nil {
				t.Fatal(err)
			}
			if _, _, err := plan.NewStage(t.Context()); err == nil {
				t.Fatal("accepted writable template")
			}
		})
	}
}
