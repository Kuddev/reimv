package vm

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Kuddev/sinapis/internal/filelock"
)

func TestPackedBaseRejectsAmbiguityAndDamagedMetadata(t *testing.T) {
	dir := cloneSource(t)
	base := filepath.Join(dir, PackedBase)
	header := make([]byte, 104)
	copy(header, "QFI\xfb")
	binary.BigEndian.PutUint32(header[4:], 3)
	binary.BigEndian.PutUint32(header[20:], 16)
	binary.BigEndian.PutUint64(header[24:], 64<<20)
	reject := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(base, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := FindDiskBase(dir); err == nil {
			t.Fatal("accepted ambiguous or invalid packed disk")
		}
	}
	reject(header)
	if err := os.Remove(filepath.Join(dir, "Disk.img")); err != nil {
		t.Fatal(err)
	}
	reject(header[:80])
	for _, off := range []int{0, 7, 15, 19, 23, 31, 35, 79} {
		header[off] ^= 1
		reject(header)
		header[off] ^= 1
	}
}

func cloneSource(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"OpenAVB.bin", "OpenSEP.bin", "ecid", "nvram.bin", "SEPStorage", "gfx-res"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	disk := filepath.Join(dir, "Disk.img")
	if err := os.WriteFile(disk, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(disk, 64<<20); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPrivateCloneBytesExcludesSharedImages(t *testing.T) {
	dir := t.TempDir()
	snap := t.TempDir()
	files := map[string]string{"rom": dir, "state": snap}
	for name, root := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := privateCloneBytes(files, snap)
	if err != nil || got != (528<<20)+3+2*5 {
		t.Fatal(got, err)
	}
	files["missing"] = snap
	if _, err := privateCloneBytes(files, snap); err == nil {
		t.Fatal("accepted an incomplete source")
	}
}

func TestCloneRefusesBusyExistingAndDamagedSource(t *testing.T) {
	dir := cloneSource(t)
	ctx := t.Context()
	dst := filepath.Join(t.TempDir(), "clone")
	try := func(dest string) error {
		_, err := CloneSnapshot(ctx, dir, "base", dest, SnapshotOptions{})
		return err
	}
	active := filepath.Join(dir, "Disk.qcow2")
	if err := os.WriteFile(active, []byte("base"), 0600); err != nil {
		t.Fatal(err)
	}
	rec, err := CreateSnapshot(ctx, dir, "base", SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := filelock.Acquire(filepath.Join(dir, ".sinapis-owner.lock"))
	if err != nil {
		t.Fatal(err)
	}
	err = try(dst)
	owner.Close()
	if !errors.Is(err, filelock.ErrBusy) {
		t.Fatal("cloned a running VM", err)
	}
	for _, dest := range []string{dir, filepath.Join(dir, "child"), t.TempDir()} {
		if err := try(dest); err == nil {
			t.Fatal("accepted unsafe clone destination", dest)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := CloneSnapshot(cancelled, dir, "base", dst, SnapshotOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rec.Directory, "Disk.qcow2"), []byte("fake"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := try(dst); err == nil {
		t.Fatal("accepted corrupted snapshot")
	}
	if _, err := os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("published incomplete clone", err)
	}
}

func TestQEMUCloneIsolationAndReset(t *testing.T) {
	img, qio := os.Getenv("SINAPIS_TEST_QEMU_IMG"), os.Getenv("SINAPIS_TEST_QEMU_IO")
	if img == "" || qio == "" {
		t.Skip("requires qemu-img and qemu-io")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir := cloneSource(t)
	target := filepath.Join(t.TempDir(), "clone")
	run := func(root, exe string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Dir = root
		if data, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(args, string(data), err)
		}
	}
	check := func(root, operation string) {
		t.Helper()
		run(root, qio, "-f", "qcow2", "-c", operation, "Disk.qcow2")
	}
	run(dir, img, "create", "-f", "qcow2", "-F", "raw", "-b", "Disk.img", "Disk.qcow2")
	check(dir, "write -P 0x31 0 16M")
	options := SnapshotOptions{QEMUImg: img}
	base, err := CreateSnapshot(ctx, dir, "base", options)
	if err != nil {
		t.Fatal(err)
	}
	check(dir, "write -P 0x32 0 4096")
	started := time.Now()
	clean, err := CloneSnapshot(ctx, dir, "base", target, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("verified clone %.3f ms; parent=%d B, leaf=%d B", float64(time.Since(started))/1e6, base.OverlayBytes, clean.OverlayBytes)
	if clean.OverlayBytes >= base.OverlayBytes || clean.Name != "clean" {
		t.Fatal(clean)
	}
	for _, tc := range []struct {
		source, clone string
		shared        bool
	}{
		{filepath.Join(dir, "Disk.img"), "Disk.img", true},
		{filepath.Join(base.Directory, "Disk.qcow2"), CloneBase, true},
		{filepath.Join(dir, "Disk.qcow2"), "Disk.qcow2", false},
		{filepath.Join(base.Directory, "nvram.bin"), "nvram.bin", false},
		{filepath.Join(base.Directory, "SEPStorage"), "SEPStorage", false},
	} {
		a, err := os.Stat(tc.source)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.Stat(filepath.Join(target, tc.clone))
		if err != nil || os.SameFile(a, b) != tc.shared {
			t.Fatal(tc.clone, err)
		}
	}
	check(target, "read -P 0x31 0 4096")
	check(target, "write -P 0x33 0 4096")
	check(target, "read -P 0x33 0 4096")
	check(dir, "read -P 0x32 0 4096")
	started = time.Now()
	if _, err := RestoreSnapshot(ctx, dir, "base"); err != nil {
		t.Fatal(err)
	}
	t.Logf("ordinary reset %.3f ms", float64(time.Since(started))/1e6)
	check(dir, "read -P 0x31 0 16M")
	check(target, "read -P 0x33 0 4096")
	if err := DeleteSnapshot(dir, "base"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "nvram.bin"), []byte("dirty"), 0600); err != nil {
		t.Fatal(err)
	}
	started = time.Now()
	if _, err := RestoreSnapshot(ctx, target, "clean"); err != nil {
		t.Fatal(err)
	}
	t.Logf("thin reset %.3f ms", float64(time.Since(started))/1e6)
	if nvram, err := os.ReadFile(filepath.Join(target, "nvram.bin")); err != nil || string(nvram) != "nvram.bin" {
		t.Fatal(err, string(nvram))
	}
	check(target, "read -P 0x31 0 16M")
	run(target, img, "check", "-f", "qcow2", "Disk.qcow2")
}

func TestQEMUPackedTemplateAndIndependentClones(t *testing.T) {
	img, qio := os.Getenv("SINAPIS_TEST_QEMU_IMG"), os.Getenv("SINAPIS_TEST_QEMU_IO")
	if img == "" || qio == "" {
		t.Skip("requires qemu-img and qemu-io")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	run := func(dir, exe string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
	}
	check := func(dir, operation string) {
		t.Helper()
		run(dir, qio, "-f", "qcow2", "-c", operation, "Disk.qcow2")
	}
	opts := SnapshotOptions{QEMUImg: img}
	src := cloneSource(t)
	run(src, qio, "-f", "raw", "-c", "write -P 0x11 0 16M", "Disk.img")
	if _, err := CreateSnapshot(ctx, src, "initial", opts); err != nil {
		t.Fatal(err)
	}
	check(src, "write -P 0x22 0 4M")
	check(src, "write -z 4M 4M")
	if _, err := CreateSnapshot(ctx, src, "export", opts); err != nil {
		t.Fatal(err)
	}
	check(src, "write -P 0x33 0 4M")
	for _, codec := range []string{"", "zlib"} {
		root := t.TempDir()
		template := filepath.Join(root, "template")
		start := time.Now()
		rec, err := PackSnapshot(ctx, src, "export", template, codec, opts)
		if err != nil {
			t.Fatal(err)
		}
		base, err := os.Stat(filepath.Join(template, PackedBase))
		if err != nil || base.Size() > 2<<20 || rec.BaseDiskBytes != 64<<20 {
			t.Fatal("expected compressed standalone disk", rec, base, err)
		}
		t.Logf("codec=%q pack %.3f ms, base=%d leaf=%d", codec, float64(time.Since(start))/1e6, base.Size(), rec.OverlayBytes)
		f, err := os.Open(filepath.Join(template, PackedBase))
		if err != nil {
			t.Fatal(err)
		}
		var compression [1]byte
		_, err = f.ReadAt(compression[:], 104)
		f.Close()
		if err != nil || (compression[0] == 1) != (codec == "") {
			t.Fatal("unexpected compression type", compression, err)
		}
		for _, name := range []string{"Disk.img", CloneBase} {
			if _, err := os.Lstat(filepath.Join(template, name)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected %s in template", name)
			}
		}
		a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
		for _, dir := range []string{a, b} {
			start = time.Now()
			if _, err := CloneSnapshot(ctx, template, "clean", dir, opts); err != nil {
				t.Fatal(err)
			}
			t.Logf("thin clone %.3f ms", float64(time.Since(start))/1e6)
			if linked, err := os.Stat(filepath.Join(dir, PackedBase)); err != nil || !os.SameFile(base, linked) {
				t.Fatal("compressed base not shared", err)
			}
		}
		if err := os.RemoveAll(template); err != nil {
			t.Fatal(err)
		}
		check(a, "write -P 0x44 0 4M")
		check(b, "read -P 0x22 0 4M")
		check(b, "read -P 0 4M 4M")
		check(b, "read -P 0x11 8M 8M")
		check(a, "read -P 0x44 0 4M")
		check(src, "read -P 0x33 0 4M")
		if err := os.Remove(filepath.Join(a, "Disk.qcow2")); err != nil {
			t.Fatal(err)
		}
		if _, err := CreateSnapshot(ctx, a, "oops", opts); err == nil {
			t.Fatal("recreated missing clone leaf against the wrong parent")
		}
		if _, err := RestoreSnapshot(ctx, a, "clean"); err != nil {
			t.Fatal(err)
		}
		check(a, "read -P 0x22 0 4M")
		run(a, img, "check", "-f", "qcow2", "Disk.qcow2")
	}
}
