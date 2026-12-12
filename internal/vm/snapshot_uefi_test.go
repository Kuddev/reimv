package vm

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestColdSnapshotUEFIVariableBank(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	syntheticFlash(t, filepath.Join(dir, "Disk.img"), 64<<20)
	overlay := filepath.Join(dir, "Disk.qcow2")
	writeDisk := func(value string) {
		t.Helper()
		if err := os.WriteFile(overlay, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeDisk("base")
	if _, err := CreateSnapshot(ctx, dir, "legacy", SnapshotOptions{}); err != nil {
		t.Fatal(err)
	}
	code := filepath.Join(dir, ARM64EFIFirmware)
	syntheticFlash(t, code, ARM64EFIFlashBytes)
	if _, err := CreateSnapshot(ctx, dir, "missing", SnapshotOptions{}); err == nil {
		t.Fatal("created a UEFI snapshot without VARS")
	}
	if err := PrepareARM64UEFI(dir); err != nil {
		t.Fatal(err)
	}
	writeByte := func(root string, value byte) {
		t.Helper()
		f, err := os.OpenFile(filepath.Join(root, ARM64EFIVars), os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.WriteAt([]byte{value}, ARM64EFIFlashBytes-1)
		if err := errors.Join(err, f.Close()); err != nil {
			t.Fatal(err)
		}
	}
	writeByte(dir, 1)
	rec, err := CreateSnapshot(ctx, dir, "efi", SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(rec.Directory, ARM64EFIFirmware)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("copied static firmware", err)
	}
	writeDisk("changed")
	writeByte(dir, 2)
	_, live, err := hashFile(ctx, filepath.Join(dir, ARM64EFIVars))
	if err != nil || live == rec.EFIVarsSHA256 {
		t.Fatal("private VARS not captured", err)
	}
	assertState := func(disk, digest string) {
		t.Helper()
		if b, err := os.ReadFile(overlay); err != nil || string(b) != disk {
			t.Fatal("disk mismatch", err)
		}
		if _, got, err := hashFile(ctx, filepath.Join(dir, ARM64EFIVars)); err != nil || got != digest {
			t.Fatal("VARS mismatch", err)
		}
	}
	writeByte(rec.Directory, 3)
	for _, name := range []string{"legacy", "efi"} {
		if _, err := RestoreSnapshot(ctx, dir, name); err == nil {
			t.Fatal("accepted missing or corrupt VARS", name)
		}
		assertState("changed", live)
	}
	writeByte(rec.Directory, 1)
	if _, err := RestoreSnapshot(ctx, dir, rec.Name); err != nil {
		t.Fatal(err)
	}
	assertState("base", rec.EFIVarsSHA256)

	// Simulate a process exit between publishing VARS and publishing the disk.
	meta, err := os.ReadFile(filepath.Join(rec.Directory, snapshotMetaFile))
	if err != nil {
		t.Fatal(err)
	}
	writeDisk("changed")
	identity := fmt.Appendf(nil, "%s\n%x", rec.Name, sha256.Sum256(meta))
	if err := stageColdFiles(ctx, dir, rec, []string{ARM64EFIVars, "Disk.qcow2"}, identity); err != nil {
		t.Fatal(err)
	}
	if err := replaceFile(filepath.Join(dir, pendingRestore, ARM64EFIVars), filepath.Join(dir, ARM64EFIVars)); err != nil {
		t.Fatal(err)
	}
	writeByte(dir, 2)
	if _, err := RestoreSnapshot(ctx, dir, rec.Name); err == nil {
		t.Fatal("ignored altered VARS during interrupted restore")
	}
	assertState("changed", live)
	writeByte(dir, 1)
	if _, err := RestoreSnapshot(ctx, dir, rec.Name); err != nil {
		t.Fatal(err)
	}
	assertState("base", rec.EFIVarsSHA256)
}
