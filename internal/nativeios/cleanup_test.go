package nativeios

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Kuddev/reimv/internal/filelock"
	"github.com/Kuddev/reimv/internal/iosbuild"
	"github.com/Kuddev/reimv/internal/provision"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func TestPreparationCleanupPreviewHardLinksAndRetry(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	first := "auto-install/system-os/094-95368-092.dmg"
	second := "auto-install/payload/cryptex-system-123/volume.apfs"
	other := "downloads/iphone.ipsw"
	data := []byte("verified disposable data")
	pin := func(name string) stagedImage {
		return stagedImage{name, int64(len(data)), fmt.Sprintf("%x", sha256.Sum256(data))}
	}
	write(t, filepath.Join(dir, first), data)
	write(t, filepath.Join(dir, other), make([]byte, len(data)))
	write(t, filepath.Join(dir, "downloads/keep.txt"), data)
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, second)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(dir, first), filepath.Join(dir, second)); err != nil {
		t.Fatal(err)
	}
	independent := "auto-install/payload/cryptex-system-456/volume.apfs"
	backup := "auto-install/payload/cryptex-system-backup/volume.apfs"
	write(t, filepath.Join(dir, independent), data)
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, backup)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(dir, first), filepath.Join(dir, backup)); err != nil {
		t.Fatal(err)
	}
	list, err := preparationImages(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) == 0 || list[0].name != second {
		t.Fatal("retire the streamed link before its source")
	}
	for _, name := range []string{independent, backup, "auto-install/cryptex-src/094-96441-094.dmg", "auto-install/cryptex-fetch/094-95368-092.dmg.aea"} {
		want := name != independent && name != backup
		if slices.ContainsFunc(list, func(i stagedImage) bool { return i.name == name }) != want {
			t.Fatalf("%s: expected candidate=%v", name, want)
		}
	}
	images := []stagedImage{pin(first), pin(second), pin(other)}
	for _, apply := range []bool{false, true, true} {
		report := PreparationCleanup{Applied: apply}
		_, before := os.Stat(filepath.Join(dir, first))
		if err := report.prune(t.Context(), root, images); err != nil {
			t.Fatal(err)
		}
		if before == nil && (!slices.Equal(report.Files, []string{first, second}) || report.Bytes != int64(len(data))) {
			t.Fatal(report)
		}
		if before != nil && (report.Bytes != 0 || len(report.Files) != 0) {
			t.Fatal(report)
		}
		if !slices.Equal(report.Kept, []string{other}) {
			t.Fatal(report)
		}
		for _, name := range []string{first, second, other, independent, backup, "downloads/keep.txt"} {
			_, err := os.Stat(filepath.Join(dir, name))
			removed := apply && (name == first || name == second)
			if (removed && !os.IsNotExist(err)) || (!removed && err != nil) {
				t.Fatalf("%s removed=%v: %v", name, removed, err)
			}
		}
	}
}

func TestPreparationCleanupCannotFollowRedirect(t *testing.T) {
	base := t.TempDir()
	write(t, filepath.Join(base, "private", "iphone.ipsw"), []byte("private"))
	if err := os.Symlink("private", filepath.Join(base, "downloads")); err != nil {
		t.Skip(err)
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	r := PreparationCleanup{Applied: true}
	if err := r.prune(t.Context(), root, []stagedImage{{"downloads/iphone.ipsw", 7, fmt.Sprintf("%x", sha256.Sum256([]byte("private")))}}); err == nil {
		t.Fatal("followed a redirected directory")
	}
	if _, err := os.Stat(filepath.Join(base, "private", "iphone.ipsw")); err != nil {
		t.Fatal(err)
	}
}

func TestPreparationCleanupGuards(t *testing.T) {
	d, tasks, r, _ := fixture(t)
	id := r.Task.ID
	work := filepath.Join(d.Root, "preparation", id)
	p, err := d.catalogInputs(r)
	if err != nil {
		t.Fatal(err)
	}
	bundle := iosbuild.Bundle{TaskID: id, ECID: 7, Directory: r.Request.Directory}
	boot := bootReceipt{TaskID: id, VMID: "registered-vm", ECID: 7, GuestReady: true, MigrationDone: true, Unlocked: true}
	install := installReceipt{TaskID: id, ECID: 7, GuestFilesVerified: true, RamdiskStopped: true, BootPrepared: true}
	write(t, filepath.Join(work, "downloads/iphone.ipsw"), []byte("user data"))
	write(t, filepath.Join(bundle.Directory, "Disk.img"), []byte("guest"))
	put := func(path string, v any) {
		t.Helper()
		if err := writeJSON(path, v); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(bundle.Directory, "sinapis-bundle.json"), bundle)
	put(filepath.Join(work, "inputs.json"), p)
	put(filepath.Join(work, "boot.json"), boot)
	put(filepath.Join(work, "install.json"), install)
	firmware := filepath.Join(work, "firmware")
	build := buildReceipt{RestoreDirectory: filepath.Join(firmware, "iPhone_Restore"), Files: map[string]string{}}
	for _, name := range []string{"iPhone_Restore/BuildManifest.plist", "iPhone_Restore/Restore.plist", "patch-records.json"} {
		write(t, filepath.Join(firmware, name), []byte(name))
		build.Files[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(name)))
	}
	put(filepath.Join(firmware, "sources.json"), map[string]string{"task_id": id})
	put(filepath.Join(firmware, "completion.json"), build)
	_, legacy, err := firmwareReceiptDigests(t.Context(), work)
	if err != nil {
		t.Fatal(err)
	}
	put(filepath.Join(work, "restore.json"), restoreReceipt{TaskID: id, ECID: 7, Directory: bundle.Directory, FirmwareSHA256: legacy, Completed: time.Now()})
	prune := func() error { _, err := PrunePreparation(t.Context(), d.Root, id, true); return err }
	// A #7-style resumable installation must keep every source even when a
	// stale boot receipt from an earlier run is present.
	_, err = tasks.Run(t.Context(), id, installStepProbe(func(_ context.Context, _ provision.Record, step string, _ func(uiapi.Step)) error {
		if step == "install" {
			return provision.ErrWaiting
		}
		return nil
	}), nil)
	if !errors.Is(err, provision.ErrWaiting) || prune() == nil {
		t.Fatalf("waiting task accepted: %v", err)
	}
	if _, err := tasks.Run(t.Context(), id, installStepProbe(func(context.Context, provision.Record, string, func(uiapi.Step)) error { return nil }), nil); err != nil {
		t.Fatal(err)
	}
	if err := tasks.WithCompleted(id, func(provision.Record) error { return prune() }); !errors.Is(err, filelock.ErrBusy) {
		t.Fatalf("concurrent cleanup: %v", err)
	}
	got, err := PrunePreparation(t.Context(), d.Root, id, true)
	if err != nil || len(got.Files) != 0 || !slices.Equal(got.Kept, []string{"downloads/iphone.ipsw"}) {
		t.Fatalf("legacy task: %+v %v", got, err)
	}
	boot.Unlocked = false
	put(filepath.Join(work, "boot.json"), boot)
	if prune() == nil {
		t.Fatal("unverified boot accepted")
	}
	boot.Unlocked = true
	put(filepath.Join(work, "boot.json"), boot)
	p.IPhone = Image{Path: filepath.Join(work, "downloads/iphone.ipsw")}
	put(filepath.Join(work, "inputs.json"), p)
	if prune() == nil {
		t.Fatal("local image accepted")
	}
	if _, err := PrunePreparation(t.Context(), d.Root, "../"+id, true); err == nil {
		t.Fatal("invalid task ID accepted")
	}
	for _, f := range []string{filepath.Join(work, "downloads/iphone.ipsw"), filepath.Join(bundle.Directory, "Disk.img")} {
		if _, err := os.Stat(f); err != nil {
			t.Fatal(err)
		}
	}
}
