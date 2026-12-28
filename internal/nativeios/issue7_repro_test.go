package nativeios

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kuddev/reimv/internal/iosbuild"
	"golang.org/x/crypto/ssh"
	"howett.net/plist"
)

// Reproduces Issue #7 Stage B side effect: relocating the data directory (e.g.
// via NTFS junction) must not invalidate firmware/completion.json or restore.json.
func TestRestoreCheckpointSurvivesDataDirectoryMigration(t *testing.T) {
	d, _, r, _ := bindInstallFixture(t)
	oldRoot := d.Root
	oldWork := filepath.Join(oldRoot, "preparation", r.Task.ID)
	inputs, err := d.inputs(r, oldWork)
	if err != nil {
		t.Fatal(err)
	}
	var bundle iosbuild.Bundle
	if err := readJSON(filepath.Join(r.Request.Directory, "sinapis-bundle.json"), &bundle); err != nil {
		t.Fatal(err)
	}
	var receipt restoreReceipt
	if err := readJSON(filepath.Join(oldWork, "restore.json"), &receipt); err != nil {
		t.Fatal(err)
	}

	// Migrate the entire data root to a new directory (simulating move / NTFS junction).
	newRoot := filepath.Join(t.TempDir(), "ReimVData")
	if err := os.Rename(oldRoot, newRoot); err != nil {
		t.Fatal(err)
	}
	newWork := filepath.Join(newRoot, "preparation", r.Task.ID)
	relVM, err := filepath.Rel(oldRoot, r.Request.Directory)
	if err != nil {
		t.Fatal(err)
	}
	newVMDir := filepath.Join(newRoot, relVM)
	rewrite := func(p string) string {
		if p == "" {
			return p
		}
		if rel, err := filepath.Rel(oldRoot, p); err == nil && rel != ".." && rel != "" {
			return filepath.Join(newRoot, rel)
		}
		return p
	}
	inputs.Runtime = rewrite(inputs.Runtime)
	inputs.OpenAVB = rewrite(inputs.OpenAVB)
	inputs.OpenSEP = rewrite(inputs.OpenSEP)
	inputs.FirmwareHelper = rewrite(inputs.FirmwareHelper)
	inputs.RestoreHelper = rewrite(inputs.RestoreHelper)
	inputs.APFSHelper = rewrite(inputs.APFSHelper)
	inputs.PreparedRestore = rewrite(inputs.PreparedRestore)
	rMigrated := r
	rMigrated.Request.Directory = newVMDir
	dMigrated := d
	dMigrated.Root = newRoot
	dMigrated.CacheDir = filepath.Join(newRoot, "cache")

	// Update bundle directory & restore.json directory as path rewrite / junction does.
	bundle.Directory = newVMDir
	if err := writeJSON(filepath.Join(newVMDir, "sinapis-bundle.json"), bundle); err != nil {
		t.Fatal(err)
	}
	receipt.Directory = newVMDir
	if err := writeJSON(filepath.Join(newWork, "restore.json"), receipt); err != nil {
		t.Fatal(err)
	}

	// Case 1: completion.json untouched after root relocation (legacy or new receipt).
	if _, _, err := dMigrated.completedRestore(context.Background(), rMigrated, newWork, inputs); err != nil {
		t.Fatalf("untouched completion.json failed after data-dir migration: %v", err)
	}

	// Case 2: user or migration script rewrote restore_directory inside completion.json.
	var comp buildReceipt
	if err := readJSON(filepath.Join(newWork, "firmware", "completion.json"), &comp); err != nil {
		t.Fatal(err)
	}
	comp.RestoreDirectory = filepath.Join(newWork, "firmware", "iPhone_Restore")
	if err := writeJSON(filepath.Join(newWork, "firmware", "completion.json"), comp); err != nil {
		t.Fatal(err)
	}
	if _, _, err := dMigrated.completedRestore(context.Background(), rMigrated, newWork, inputs); err != nil {
		t.Fatalf("rewriting restore_directory inside completion.json invalidated restore checkpoint: %v", err)
	}

	// Case 3: legacy v0.1.5 receipt with old absolute restore_directory and raw
	// file digest in restore.json still validates after root relocation without editing completion.json.
	comp.RestoreDirectory = filepath.Join(oldWork, "firmware", "iPhone_Restore")
	if err := writeJSON(filepath.Join(newWork, "firmware", "completion.json"), comp); err != nil {
		t.Fatal(err)
	}
	_, legacyHash, err := digestFile(context.Background(), filepath.Join(newWork, "firmware", "completion.json"))
	if err != nil {
		t.Fatal(err)
	}
	receipt.FirmwareSHA256 = legacyHash
	if err := writeJSON(filepath.Join(newWork, "restore.json"), receipt); err != nil {
		t.Fatal(err)
	}
	if _, _, err := dMigrated.completedRestore(context.Background(), rMigrated, newWork, inputs); err != nil {
		t.Fatalf("legacy v0.1.5 absolute-path receipt failed after data-dir migration: %v", err)
	}

	// Case 4: self-consistent firmware replacement (passes verifyBuild, differs
	// from restore.json) must be rejected specifically by matchRestoreReceipt.
	restoreDir := filepath.Join(newWork, "firmware", "iPhone_Restore")
	restorePlist := filepath.Join(restoreDir, "Restore.plist")
	write(t, restorePlist, append(readBindingFile(t, restorePlist), '\n'))
	_, newPlistHash, err := digestFile(context.Background(), restorePlist)
	if err != nil {
		t.Fatal(err)
	}
	comp.RestoreDirectory = "iPhone_Restore"
	comp.Files["iPhone_Restore/Restore.plist"] = newPlistHash
	if comp.ImportedSHA256 != "" {
		_, treeHash, err := treeDigest(context.Background(), restoreDir)
		if err != nil {
			t.Fatal(err)
		}
		comp.ImportedSHA256 = treeHash
	}
	if err := writeJSON(filepath.Join(newWork, "firmware", "completion.json"), comp); err != nil {
		t.Fatal(err)
	}
	if err := verifyBuild(context.Background(), newWork); err != nil {
		t.Fatalf("replaced firmware failed verifyBuild before reaching matchRestoreReceipt: %v", err)
	}
	if _, _, err := dMigrated.completedRestore(context.Background(), rMigrated, newWork, inputs); err == nil || !strings.Contains(err.Error(), "restore checkpoint does not match") {
		t.Fatalf("expected matchRestoreReceipt rejection for replaced firmware, got: %v", err)
	}
}

func TestIsRetryableSFTPInstallError(t *testing.T) {
	permanent := []error{
		nil,
		context.Canceled,
		os.ErrNotExist,
		os.ErrPermission,
		&iosbuild.SFTPError{Code: 3, Message: "permission denied"},
		&ssh.ExitError{},
		errors.New("写入内容与声明大小不符: unexpected EOF"),
		errors.New("CFW source missing or changed: a"),
		errors.New("guest CFW readback mismatch: /mnt1/x"),
		errors.New("APFS file size differs from manifest"),
	}
	for _, err := range permanent {
		if isRetryableSFTPInstallError(err) {
			t.Fatalf("permanent error %v must not be retried", err)
		}
	}
	retryable := []error{
		os.ErrDeadlineExceeded,
		context.DeadlineExceeded,
		iosbuild.ErrSFTPSourceTimeout,
		io.EOF,
		io.ErrUnexpectedEOF,
		io.ErrClosedPipe,
		net.ErrClosed,
		iosbuild.ErrUSBReset,
		errors.New("APFS helper stopped: EOF"),
	}
	for _, err := range retryable {
		if !isRetryableSFTPInstallError(err) {
			t.Fatalf("transient error %v should be retried", err)
		}
	}
}

func writeSealedSystemDisk(t *testing.T, dir string) string {
	t.Helper()
	diskPath := writeMinimalAPFSGPTDisk(t, dir)

	// Write a minimal valid APFS container with APFS_INCOMPAT_SEALED_VOLUME (0x20)
	// into the GPT APFS partition slice starting at LBA 10 (4096-byte sectors).
	raw, err := os.ReadFile(diskPath)
	if err != nil {
		t.Fatal(err)
	}
	const bs = 4096
	partBase := 10 * bs
	fletcher64 := func(blk []byte) uint64 {
		const mod uint64 = 0xffffffff
		var a, b uint64
		for off := 8; off+4 <= len(blk); off += 4 {
			a = (a + uint64(binary.LittleEndian.Uint32(blk[off:]))) % mod
			b = (b + a) % mod
		}
		c := mod - (a+b)%mod
		d := mod - (a+c)%mod
		return c | d<<32
	}
	putObj := func(paddr, oid, xid uint64, typ, subtype uint32, fill func([]byte)) {
		blk := raw[partBase+int(paddr)*bs : partBase+int(paddr+1)*bs]
		binary.LittleEndian.PutUint64(blk[8:16], oid)
		binary.LittleEndian.PutUint64(blk[16:24], xid)
		binary.LittleEndian.PutUint32(blk[24:28], typ)
		binary.LittleEndian.PutUint32(blk[28:32], subtype)
		fill(blk)
		binary.LittleEndian.PutUint64(blk[0:8], fletcher64(blk))
	}
	putObj(0, 1, 7, 0x80000001, 0, func(blk []byte) {
		binary.LittleEndian.PutUint32(blk[32:36], 0x4253584E) // NXSB
		binary.LittleEndian.PutUint32(blk[36:40], bs)
		binary.LittleEndian.PutUint64(blk[40:48], 41)
		binary.LittleEndian.PutUint32(blk[0x68:0x6C], 1)
		binary.LittleEndian.PutUint64(blk[0x70:0x78], 0)
		binary.LittleEndian.PutUint64(blk[0xA0:0xA8], 2)
		binary.LittleEndian.PutUint32(blk[0xB4:0xB8], 100)
		binary.LittleEndian.PutUint64(blk[0xB8:0xC0], 1026)
	})
	putObj(2, 2, 7, 0x4000000B, 0, func(blk []byte) {
		binary.LittleEndian.PutUint64(blk[0x30:0x38], 3)
	})
	putObj(3, 3, 7, 0x40000002, 0x000B, func(blk []byte) {
		binary.LittleEndian.PutUint16(blk[0x20:0x22], 0x0007) // root|leaf|fixed
		binary.LittleEndian.PutUint32(blk[0x24:0x28], 1)
		binary.LittleEndian.PutUint16(blk[0x2A:0x2C], 4)
		binary.LittleEndian.PutUint16(blk[56:58], 0)
		binary.LittleEndian.PutUint16(blk[58:60], 16)
		binary.LittleEndian.PutUint64(blk[60:68], 1026)
		binary.LittleEndian.PutUint64(blk[68:76], 7)
		vPos := bs - 40 - 16
		binary.LittleEndian.PutUint32(blk[vPos+4:vPos+8], bs)
		binary.LittleEndian.PutUint64(blk[vPos+8:vPos+16], 4)
	})
	putObj(4, 1026, 7, 0x0000000D, 0, func(blk []byte) {
		binary.LittleEndian.PutUint32(blk[32:36], 0x42535041) // APSB
		binary.LittleEndian.PutUint64(blk[0x38:0x40], 0x21)   // case-insensitive | SEALED
	})
	if err := os.WriteFile(diskPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	return diskPath
}

func TestDiscoverOfflineVolumesSkipsSealedAPFSVolume(t *testing.T) {
	diskPath := writeSealedSystemDisk(t, t.TempDir())
	sysVer, err := plist.Marshal(map[string]string{
		"ProductVersion":      "26.6.2",
		"ProductBuildVersion": "23G90",
	}, plist.XMLFormat)
	if err != nil {
		t.Fatal(err)
	}
	sysVol := newMemAPFSVolume()
	sysVol.files["/System/Library/CoreServices/SystemVersion.plist"] = sysVer
	opener := func(_ context.Context, _ string, writable bool, _ iosbuild.GPTPartition, vol uint32) (OfflineAPFSVolume, error) {
		if writable {
			t.Fatal("DiscoverOfflineVolumes must not open a sealed volume writable")
		}
		if vol == 0 {
			return sysVol, nil
		}
		return nil, os.ErrNotExist
	}
	payload := InstallPayload{
		Schema:  1,
		Model:   "iPhone17,3",
		Version: "26.6.2",
		Build:   "23G90",
		Files: []iosbuild.GuestFile{
			{Target: "/mnt1/sbin/launchd"},
		},
	}
	_, err = DiscoverOfflineVolumes(context.Background(), diskPath, payload, opener, 4)
	if !errors.Is(err, errOfflineAPFSReadOnly) {
		t.Fatalf("expected errOfflineAPFSReadOnly for sealed System volume, got: %v", err)
	}
}
