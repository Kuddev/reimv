package iosbuild

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"howett.net/plist"
)

const (
	// Pinned upstream SSHRD_Script tools archive (dropbear, bash, coreutils, sftp-server).
	SSHRamdiskTarURL    = "https://github.com/verygenericname/sshtars/raw/9f9551a14a268148d920370635e9c1bce33bf49c/ssh.tar.gz"
	SSHRamdiskTarSize   = 11689859
	SSHRamdiskTarSHA256 = "ddfa230acd2789c7e61ddb0d2ec3df9a6c741f2ddcab58fc1a826d278be1d74d"
	SSHRamdiskPassword  = "alpine"
)

// SSHRamdiskOptions configures native zero-WSL creation of an SSH recovery
// restore tree from an existing prepared restore tree.
type SSHRamdiskOptions struct {
	StockRestoreDir string
	OutputDir       string
	SSHTarGz        string
	APFSHelper      string
	FirmwareHelper  string
	HostKeyOut      string
	PasswordOut     string
}

type SSHRamdiskResult struct {
	RestoreDir        string `json:"restore_directory"`
	HostKeyFile       string `json:"host_key_file"`
	PasswordFile      string `json:"password_file"`
	HostKeySHA256     string `json:"host_key_sha256"`
	TrustCacheAdded   int    `json:"trust_cache_added"`
	TrustCacheTotal   int    `json:"trust_cache_total"`
	InjectedFiles     int    `json:"injected_files"`
	InjectedSymlinks  int    `json:"injected_symlinks"`
}

var sshRamdiskDropPaths = []string{
	"usr/bin/img4tool",
	"usr/bin/img4",
	"usr/sbin/dietappleh13camerad",
	"usr/sbin/dietappleh16camerad",
	"usr/local/bin/wget",
	"usr/local/bin/procexp",
	"usr/standalone/firmware/S6TUUP1",
}

// BuildSSHRamdisk creates an independent SSH recovery restore tree and writes
// the pinned Dropbear host public key and password without WSL or host mounts.
func BuildSSHRamdisk(ctx context.Context, o SSHRamdiskOptions, progress func(string)) (SSHRamdiskResult, error) {
	var result SSHRamdiskResult
	if err := ctx.Err(); err != nil {
		return result, err
	}
	for _, p := range []string{o.StockRestoreDir, o.OutputDir, o.SSHTarGz, o.APFSHelper, o.FirmwareHelper, o.HostKeyOut, o.PasswordOut} {
		if !filepath.IsAbs(p) || strings.ContainsAny(p, "\x00\r\n") {
			return result, errors.New("SSH ramdisk builder requires absolute paths")
		}
	}
	if _, err := os.Lstat(o.OutputDir); !errors.Is(err, os.ErrNotExist) {
		return result, errors.New("SSH ramdisk output directory must not already exist")
	}
	report := func(msg string) {
		if progress != nil {
			progress(msg)
		}
	}

	if err := verifyFileSHA256(ctx, o.SSHTarGz, SSHRamdiskTarSHA256); err != nil {
		return result, fmt.Errorf("verify ssh.tar.gz: %w", err)
	}

	manifestPath := filepath.Join(o.StockRestoreDir, "BuildManifest.plist")
	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		return result, fmt.Errorf("read stock BuildManifest.plist: %w", err)
	}
	var manifest map[string]any
	if _, err := plist.Unmarshal(manifestBytes, &manifest); err != nil {
		return result, fmt.Errorf("parse stock BuildManifest.plist: %w", err)
	}
	rdPath, err := manifestComponentPath(manifest, "RestoreRamDisk")
	if err != nil {
		return result, err
	}
	tcPath, err := manifestComponentPath(manifest, "RestoreTrustCache")
	if err != nil {
		return result, err
	}
	txmPath, err := manifestComponentPath(manifest, "Ap,RestoreTrustedExecutionMonitor")
	if err != nil {
		return result, err
	}
	kernelPath, err := manifestComponentPath(manifest, "KernelCache")
	if err != nil {
		return result, err
	}

	parent := filepath.Dir(o.OutputDir)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return result, err
	}
	stage, err := os.MkdirTemp(parent, ".ssh-restore-")
	if err != nil {
		return result, err
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(stage)
		}
	}()
	scratch, err := os.MkdirTemp(parent, ".ssh-ramdisk-work-")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(scratch)

	// Step 1: Clone stock restore tree, excluding files we replace so hard links
	// never mutate the original restore directory.
	report("正在克隆基础恢复树以生成独立 SSH 恢复环境")
	skipClone := map[string]bool{
		"BuildManifest.plist": true,
		rdPath:                true,
		tcPath:                true,
		txmPath:               true,
	}
	if err := cloneRestoreTree(ctx, o.StockRestoreDir, stage, skipClone); err != nil {
		return result, fmt.Errorf("clone stock restore tree: %w", err)
	}

	// Step 2: Unpack stock RestoreRamDisk IM4P -> raw APFS image, inject ssh.tar.gz
	// via userspace LKL APFS helper, collect Mach-O cdhashes & Dropbear host key.
	report("正在通过原生 APFS 工具注入 SSH 恢复工具")
	stockRDBytes, err := os.ReadFile(filepath.Join(o.StockRestoreDir, filepath.FromSlash(rdPath)))
	if err != nil {
		return result, fmt.Errorf("read stock RestoreRamDisk: %w", err)
	}
	payloadStart, payloadLen, err := locateIM4PPayload(stockRDBytes, "rdsk")
	if err != nil {
		return result, fmt.Errorf("parse stock RestoreRamDisk IM4P: %w", err)
	}
	apfsPayload := stockRDBytes[payloadStart : payloadStart+payloadLen]
	if len(apfsPayload) < 36 || string(apfsPayload[32:36]) != "NXSB" {
		return result, errors.New("stock RestoreRamDisk payload is not an APFS container")
	}
	apfsFile := filepath.Join(scratch, "ramdisk.apfs")
	if err := os.WriteFile(apfsFile, apfsPayload, 0600); err != nil {
		return result, err
	}

	injectStats, err := injectSSHTarIntoAPFS(ctx, o.APFSHelper, apfsFile, o.SSHTarGz)
	if err != nil {
		return result, fmt.Errorf("inject SSH tools into ramdisk APFS: %w", err)
	}
	if injectStats.hostKey == nil {
		return result, errors.New("ssh.tar.gz did not contain a valid Dropbear ECDSA host key")
	}
	if !injectStats.hasDropbear || !injectStats.hasBootstrap {
		return result, errors.New("ssh.tar.gz is missing dropbear or restored_external")
	}

	// Repack modified APFS payload back into the stock rdsk IM4P wrapper.
	modifiedAPFS, err := os.ReadFile(apfsFile)
	if err != nil {
		return result, err
	}
	if len(modifiedAPFS) != payloadLen || string(modifiedAPFS[32:36]) != "NXSB" {
		return result, errors.New("modified ramdisk APFS payload changed size or lost NXSB header")
	}
	outRD := make([]byte, len(stockRDBytes))
	copy(outRD, stockRDBytes)
	copy(outRD[payloadStart:payloadStart+payloadLen], modifiedAPFS)
	if err := writeNewFile(filepath.Join(stage, filepath.FromSlash(rdPath)), outRD, 0644); err != nil {
		return result, fmt.Errorf("write SSH RestoreRamDisk: %w", err)
	}

	// Step 3: Rebuild RestoreTrustCache with cdhashes of all injected Mach-O binaries.
	report("正在重建 SSH 恢复盘 TrustCache")
	stockTCBytes, err := os.ReadFile(filepath.Join(o.StockRestoreDir, filepath.FromSlash(tcPath)))
	if err != nil {
		return result, fmt.Errorf("read stock RestoreTrustCache: %w", err)
	}
	newTCBytes, addedTC, totalTC, err := rebuildTrustCache(stockTCBytes, injectStats.cdhashes)
	if err != nil {
		return result, fmt.Errorf("rebuild RestoreTrustCache: %w", err)
	}
	if err := writeNewFile(filepath.Join(stage, filepath.FromSlash(tcPath)), newTCBytes, 0644); err != nil {
		return result, fmt.Errorf("write SSH RestoreTrustCache: %w", err)
	}

	// Step 4: Patch RestoreTrustedExecutionMonitor (selector-24 precheck PASS).
	report("正在修补恢复模式 TXM 信任预检")
	stockTXMPath := filepath.Join(o.StockRestoreDir, filepath.FromSlash(txmPath))
	newTXMPath := filepath.Join(stage, filepath.FromSlash(txmPath))
	if err := os.MkdirAll(filepath.Dir(newTXMPath), 0755); err != nil {
		return result, err
	}
	if err := patchRestoreTXM(ctx, o.FirmwareHelper, stockTXMPath, newTXMPath, scratch); err != nil {
		return result, fmt.Errorf("patch RestoreTrustedExecutionMonitor: %w", err)
	}

	// Step 5: Switch RestoreKernelCache to research kernel and refresh SHA-384 digests.
	report("正在更新 SSH 恢复树 BuildManifest.plist 摘要")
	if err := updateSSHManifest(manifest, stage, kernelPath); err != nil {
		return result, fmt.Errorf("update BuildManifest.plist: %w", err)
	}
	updatedManifest, err := plist.MarshalIndent(manifest, plist.XMLFormat, "\t")
	if err != nil {
		return result, fmt.Errorf("marshal BuildManifest.plist: %w", err)
	}
	if err := writeNewFile(filepath.Join(stage, "BuildManifest.plist"), updatedManifest, 0644); err != nil {
		return result, err
	}

	// Step 6: Write pinned host public key and password files, then publish directory.
	hostKeyLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(injectStats.hostKey))) + "\n"
	if err := writeAtomicFile(o.HostKeyOut, []byte(hostKeyLine), 0600); err != nil {
		return result, fmt.Errorf("write ramdisk host key: %w", err)
	}
	if err := writeAtomicFile(o.PasswordOut, []byte(SSHRamdiskPassword+"\n"), 0600); err != nil {
		return result, fmt.Errorf("write ramdisk password: %w", err)
	}
	if err := os.Rename(stage, o.OutputDir); err != nil {
		return result, fmt.Errorf("publish SSH restore tree: %w", err)
	}
	published = true

	return SSHRamdiskResult{
		RestoreDir:       o.OutputDir,
		HostKeyFile:      o.HostKeyOut,
		PasswordFile:     o.PasswordOut,
		HostKeySHA256:    ssh.FingerprintSHA256(injectStats.hostKey),
		TrustCacheAdded:  addedTC,
		TrustCacheTotal:  totalTC,
		InjectedFiles:    injectStats.files,
		InjectedSymlinks: injectStats.symlinks,
	}, nil
}

func verifyFileSHA256(ctx context.Context, filename, want string) error {
	f, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := f.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, want) {
		return fmt.Errorf("SHA-256 mismatch for %s: got %s, want %s", filepath.Base(filename), got, want)
	}
	return nil
}

func manifestComponentPath(manifest map[string]any, component string) (string, error) {
	identities, _ := manifest["BuildIdentities"].([]any)
	pick := func(requireBoard, requireResearch bool) (string, error) {
		for _, item := range identities {
			bi, _ := item.(map[string]any)
			if requireBoard {
				biInfo, _ := bi["Info"].(map[string]any)
				if dc, _ := biInfo["DeviceClass"].(string); dc != "vresearch101ap" {
					continue
				}
			}
			man, _ := bi["Manifest"].(map[string]any)
			comp, _ := man[component].(map[string]any)
			info, _ := comp["Info"].(map[string]any)
			if p, ok := info["Path"].(string); ok && p != "" {
				if requireResearch && !strings.Contains(strings.ToLower(p), ".research.") {
					continue
				}
				if !fs.ValidPath(p) || strings.ContainsAny(p, "\\:\x00\r\n") {
					return "", fmt.Errorf("invalid manifest path for %s: %q", component, p)
				}
				return p, nil
			}
		}
		return "", nil
	}
	if component == "KernelCache" {
		for _, pass := range [][2]bool{{true, true}, {false, true}, {true, false}, {false, false}} {
			if p, err := pick(pass[0], pass[1]); err != nil || p != "" {
				return p, err
			}
		}
	} else {
		for _, requireBoard := range []bool{true, false} {
			if p, err := pick(requireBoard, false); err != nil || p != "" {
				return p, err
			}
		}
	}
	return "", fmt.Errorf("BuildManifest.plist is missing %s", component)
}

func cloneRestoreTree(ctx context.Context, src, dst string, skip map[string]bool) error {
	return filepath.WalkDir(src, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(src, full)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		slash := filepath.ToSlash(rel)
		if skip[slash] {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("restore tree contains non-regular file: %s", slash)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		if err := os.Link(full, target); err == nil {
			return nil
		}
		in, err := os.Open(full)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, in)
		return errors.Join(copyErr, out.Close())
	})
}

type sshInjectStats struct {
	cdhashes     [][20]byte
	hostKey      ssh.PublicKey
	hasDropbear  bool
	hasBootstrap bool
	files        int
	symlinks     int
}

func isDroppedRamdiskPath(rel string) bool {
	if rel == "usr/share/misc/magic.mgc" || rel == "usr/trollstore" || strings.HasPrefix(rel, "usr/trollstore/") {
		return true
	}
	for _, drop := range sshRamdiskDropPaths {
		if rel == drop || strings.HasPrefix(rel, drop+"/") {
			return true
		}
	}
	return false
}

func injectSSHTarIntoAPFS(ctx context.Context, apfsHelper, apfsFile, sshTarGz string) (sshInjectStats, error) {
	var stats sshInjectStats
	img, err := OpenAPFSImage(ctx, apfsHelper, apfsFile, true)
	if err != nil {
		return stats, err
	}
	closed := false
	defer func() {
		if !closed {
			img.Abort()
		}
	}()

	// Free space before injection by removing unused stock binaries/firmware.
	for _, rel := range sshRamdiskDropPaths {
		if err := removeAPFSPathRecursive(ctx, img, "/"+rel); err != nil {
			return stats, fmt.Errorf("remove stock %s: %w", rel, err)
		}
	}

	f, err := os.Open(sshTarGz)
	if err != nil {
		return stats, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return stats, err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	createdDirs := map[string]bool{"/": true}
	regularContent := map[string][]byte{}
	var hardlinks []struct{ path, linkname string }

	for {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return stats, err
		}
		cleaned := path.Clean("/" + strings.TrimPrefix(hdr.Name, "./"))
		if cleaned == "/" {
			continue
		}
		rel := strings.TrimPrefix(cleaned, "/")
		if isDroppedRamdiskPath(rel) {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := ensureAPFSDir(ctx, img, cleaned, uint32(hdr.Mode)&07777, createdDirs); err != nil {
				return stats, err
			}
		case tar.TypeReg, tar.TypeRegA:
			if hdr.Size < 0 || hdr.Size > 128<<20 {
				return stats, fmt.Errorf("unexpected tar entry size for %s: %d", rel, hdr.Size)
			}
			data, err := io.ReadAll(io.LimitReader(tr, hdr.Size+1))
			if err != nil {
				return stats, err
			}
			if int64(len(data)) != hdr.Size {
				return stats, fmt.Errorf("truncated tar entry %s", rel)
			}
			if rel == "private/etc/dropbear/dropbear_ecdsa_host_key" {
				pub, err := parseDropbearECDSAPublicKey(data)
				if err != nil {
					return stats, fmt.Errorf("parse Dropbear ECDSA host key: %w", err)
				}
				stats.hostKey = pub
			}
			hashes := extractMachOCDHashes(data)
			stats.cdhashes = append(stats.cdhashes, hashes...)
			if rel == "usr/local/bin/dropbear" && len(hashes) > 0 {
				stats.hasDropbear = true
			}
			if rel == "usr/local/bin/restored_external" && len(hashes) > 0 {
				stats.hasBootstrap = true
			}
			if err := ensureAPFSDir(ctx, img, path.Dir(cleaned), 0755, createdDirs); err != nil {
				return stats, err
			}
			if err := unlinkAPFSNonDir(ctx, img, cleaned); err != nil {
				return stats, err
			}
			mode := uint32(hdr.Mode) & 07777
			if mode == 0 {
				mode = 0644
			}
			if err := img.WriteFile(ctx, cleaned, bytes.NewReader(data), int64(len(data)), mode); err != nil {
				return stats, fmt.Errorf("write %s: %w", cleaned, err)
			}
			regularContent[cleaned] = data
			stats.files++
		case tar.TypeSymlink:
			if err := ensureAPFSDir(ctx, img, path.Dir(cleaned), 0755, createdDirs); err != nil {
				return stats, err
			}
			if err := unlinkAPFSNonDir(ctx, img, cleaned); err != nil {
				return stats, err
			}
			if err := img.Symlink(ctx, cleaned, hdr.Linkname); err != nil {
				return stats, fmt.Errorf("symlink %s -> %s: %w", cleaned, hdr.Linkname, err)
			}
			stats.symlinks++
		case tar.TypeLink:
			target := path.Clean("/" + strings.TrimPrefix(hdr.Linkname, "./"))
			hardlinks = append(hardlinks, struct{ path, linkname string }{cleaned, target})
		case tar.TypeXHeader, tar.TypeXGlobalHeader:
			continue
		}
	}

	for _, hl := range hardlinks {
		data, ok := regularContent[hl.linkname]
		if !ok {
			continue
		}
		if err := ensureAPFSDir(ctx, img, path.Dir(hl.path), 0755, createdDirs); err != nil {
			return stats, err
		}
		if err := unlinkAPFSNonDir(ctx, img, hl.path); err != nil {
			return stats, err
		}
		if err := img.WriteFile(ctx, hl.path, bytes.NewReader(data), int64(len(data)), 0755); err != nil {
			return stats, fmt.Errorf("materialize hardlink %s: %w", hl.path, err)
		}
		stats.files++
	}

	if err := img.Sync(ctx); err != nil {
		return stats, err
	}
	closed = true
	if err := img.Close(); err != nil {
		return stats, err
	}
	return stats, nil
}

func ensureAPFSDir(ctx context.Context, img *APFSImage, dir string, mode uint32, seen map[string]bool) error {
	dir = path.Clean(dir)
	if dir == "/" || seen[dir] {
		return nil
	}
	if err := ensureAPFSDir(ctx, img, path.Dir(dir), 0755, seen); err != nil {
		return err
	}
	if info, err := img.Stat(ctx, dir); err == nil {
		if info.Mode&0170000 == 0040000 {
			seen[dir] = true
			return nil
		}
		if err := img.Remove(ctx, dir); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if mode == 0 {
		mode = 0755
	}
	if err := img.Mkdir(ctx, dir, mode); err != nil {
		if info, statErr := img.Stat(ctx, dir); statErr == nil && info.Mode&0170000 == 0040000 {
			seen[dir] = true
			return nil
		}
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}
	seen[dir] = true
	return nil
}

func unlinkAPFSNonDir(ctx context.Context, img *APFSImage, p string) error {
	info, err := img.Stat(ctx, p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode&0170000 == 0040000 {
		return fmt.Errorf("cannot overwrite APFS directory %s with non-directory", p)
	}
	return img.Remove(ctx, p)
}

func removeAPFSPathRecursive(ctx context.Context, img *APFSImage, p string) error {
	info, err := img.Stat(ctx, p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode&0170000 == 0040000 {
		entries, err := img.ReadDir(ctx, p)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := removeAPFSPathRecursive(ctx, img, path.Join(p, entry.Name)); err != nil {
				return err
			}
		}
	}
	return img.Remove(ctx, p)
}

// parseDropbearECDSAPublicKey extracts the OpenSSH public key prefix from a
// Dropbear binary ECDSA host key (3 SSH wire strings: algo, curve, Q; followed by private scalar d).
func parseDropbearECDSAPublicKey(data []byte) (ssh.PublicKey, error) {
	off := 0
	for range 3 {
		if off+4 > len(data) {
			return nil, errors.New("truncated Dropbear ECDSA host key")
		}
		n := int(binary.BigEndian.Uint32(data[off : off+4]))
		off += 4
		if n < 0 || off+n > len(data) {
			return nil, errors.New("invalid Dropbear ECDSA host key field length")
		}
		off += n
	}
	return ssh.ParsePublicKey(data[:off])
}

// extractMachOCDHashes parses thin or 32-bit fat Mach-O files and returns the
// 20-byte trust-cache cdhash for every signed slice.
func extractMachOCDHashes(data []byte) [][20]byte {
	if len(data) < 8 {
		return nil
	}
	type sliceRange struct{ off, size uint32 }
	var slices []sliceRange
	magicBE := binary.BigEndian.Uint32(data[:4])
	if magicBE == 0xCAFEBABE || magicBE == 0xBEBAFECA {
		n := binary.BigEndian.Uint32(data[4:8])
		if n == 0 || n > 64 {
			return nil
		}
		for i := range n {
			base := 8 + int(i)*20
			if base+20 > len(data) {
				return nil
			}
			off := binary.BigEndian.Uint32(data[base+8 : base+12])
			size := binary.BigEndian.Uint32(data[base+12 : base+16])
			if uint64(off)+uint64(size) <= uint64(len(data)) {
				slices = append(slices, sliceRange{off, size})
			}
		}
	} else {
		slices = []sliceRange{{0, uint32(len(data))}}
	}

	const (
		lcCodeSignature     = 0x1D
		csMagicSuperBlob    = 0xFADE0CC0
		csMagicCodeDir      = 0xFADE0C02
	)
	var out [][20]byte
	for _, s := range slices {
		chunk := data[s.off : s.off+s.size]
		if len(chunk) < 32 {
			continue
		}
		magicLE := binary.LittleEndian.Uint32(chunk[:4])
		var cmdOff int
		switch magicLE {
		case 0xFEEDFACF:
			cmdOff = 32
		case 0xFEEDFACE:
			cmdOff = 28
		default:
			continue
		}
		ncmds := binary.LittleEndian.Uint32(chunk[16:20])
		p := cmdOff
		var sigOff, sigSize uint32
		hasSig := false
		for range ncmds {
			if p+8 > len(chunk) {
				break
			}
			cmd := binary.LittleEndian.Uint32(chunk[p : p+4])
			cmdSize := binary.LittleEndian.Uint32(chunk[p+4 : p+8])
			if cmdSize < 8 || uint64(p)+uint64(cmdSize) > uint64(len(chunk)) {
				break
			}
			if cmd == lcCodeSignature && cmdSize >= 16 {
				sigOff = binary.LittleEndian.Uint32(chunk[p+8 : p+12])
				sigSize = binary.LittleEndian.Uint32(chunk[p+12 : p+16])
				hasSig = true
			}
			p += int(cmdSize)
		}
		if !hasSig || uint64(sigOff)+uint64(sigSize) > uint64(len(chunk)) || sigSize < 12 {
			continue
		}
		sb := chunk[sigOff : sigOff+sigSize]
		if binary.BigEndian.Uint32(sb[:4]) != csMagicSuperBlob {
			continue
		}
		count := binary.BigEndian.Uint32(sb[8:12])
		q := 12
		var primary []byte
		for range count {
			if q+8 > len(sb) {
				break
			}
			blobType := binary.BigEndian.Uint32(sb[q : q+4])
			blobOff := binary.BigEndian.Uint32(sb[q+4 : q+8])
			q += 8
			if blobType != 0 || uint64(blobOff)+8 > uint64(len(sb)) {
				continue
			}
			if binary.BigEndian.Uint32(sb[blobOff:blobOff+4]) != csMagicCodeDir {
				continue
			}
			length := binary.BigEndian.Uint32(sb[blobOff+4 : blobOff+8])
			if uint64(blobOff)+uint64(length) > uint64(len(sb)) || length <= 37 {
				continue
			}
			primary = sb[blobOff : blobOff+length]
		}
		if primary == nil {
			continue
		}
		var hash [20]byte
		switch primary[37] {
		case 1:
			hash = sha1.Sum(primary)
		case 2:
			sum := sha256.Sum256(primary)
			copy(hash[:], sum[:20])
		default:
			continue
		}
		out = append(out, hash)
	}
	return out
}

func readDERTLV(data []byte, off int) (tag byte, valStart, valLen, next int, err error) {
	if off+2 > len(data) {
		return 0, 0, 0, 0, errors.New("truncated DER TLV")
	}
	tag = data[off]
	off++
	b := data[off]
	off++
	var length int
	if b&0x80 == 0 {
		length = int(b)
	} else {
		count := int(b & 0x7F)
		if count == 0 || count > 4 || off+count > len(data) {
			return 0, 0, 0, 0, errors.New("invalid DER length")
		}
		for range count {
			length = (length << 8) | int(data[off])
			off++
		}
	}
	if length < 0 || off+length > len(data) {
		return 0, 0, 0, 0, errors.New("DER value out of bounds")
	}
	return tag, off, length, off + length, nil
}

func encodeDER(tag byte, value []byte) []byte {
	n := len(value)
	var hdr []byte
	switch {
	case n < 0x80:
		hdr = []byte{tag, byte(n)}
	case n < 0x100:
		hdr = []byte{tag, 0x81, byte(n)}
	case n < 0x10000:
		hdr = []byte{tag, 0x82, byte(n >> 8), byte(n)}
	case n < 0x1000000:
		hdr = []byte{tag, 0x83, byte(n >> 16), byte(n >> 8), byte(n)}
	default:
		hdr = []byte{tag, 0x84, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}
	}
	out := make([]byte, 0, len(hdr)+n)
	out = append(out, hdr...)
	out = append(out, value...)
	return out
}

func locateIM4PPayload(data []byte, wantType string) (start, length int, err error) {
	tag, seqStart, seqLen, _, err := readDERTLV(data, 0)
	if err != nil || tag != 0x30 {
		return 0, 0, errors.New("not a DER SEQUENCE IM4P")
	}
	off, end := seqStart, seqStart+seqLen
	var stringsSeen []string
	for off < end {
		t, vs, vl, next, err := readDERTLV(data, off)
		if err != nil {
			return 0, 0, err
		}
		if t == 0x16 {
			stringsSeen = append(stringsSeen, string(data[vs:vs+vl]))
		} else if t == 0x04 {
			if len(stringsSeen) < 2 || stringsSeen[0] != "IM4P" || stringsSeen[1] != wantType {
				return 0, 0, fmt.Errorf("unexpected IM4P header: %v", stringsSeen)
			}
			return vs, vl, nil
		}
		off = next
	}
	return 0, 0, errors.New("IM4P payload OCTET STRING not found")
}

func rebuildTrustCache(stock []byte, extra [][20]byte) ([]byte, int, int, error) {
	tag, seqStart, seqLen, _, err := readDERTLV(stock, 0)
	if err != nil || tag != 0x30 {
		return nil, 0, 0, errors.New("stock rtsc is not a DER SEQUENCE")
	}
	off, end := seqStart, seqStart+seqLen
	var ia5 [][]byte
	var payload []byte
	for off < end {
		t, vs, vl, next, err := readDERTLV(stock, off)
		if err != nil {
			return nil, 0, 0, err
		}
		if t == 0x16 {
			ia5 = append(ia5, stock[vs:vs+vl])
		} else if t == 0x04 && payload == nil {
			payload = stock[vs : vs+vl]
		}
		off = next
	}
	if len(ia5) < 3 || string(ia5[0]) != "IM4P" || string(ia5[1]) != "rtsc" || len(payload) < 24 {
		return nil, 0, 0, errors.New("unexpected stock rtsc IM4P structure")
	}
	version := binary.LittleEndian.Uint32(payload[:4])
	uuid := payload[4:20]
	count := binary.LittleEndian.Uint32(payload[20:24])
	if version != 1 || 24+int(count)*22 != len(payload) {
		return nil, 0, 0, errors.New("unsupported stock rtsc payload version or length")
	}
	entries := make(map[[20]byte][2]byte, int(count)+len(extra))
	for i := range count {
		base := 24 + int(i)*22
		var key [20]byte
		copy(key[:], payload[base:base+20])
		entries[key] = [2]byte{payload[base+20], payload[base+21]}
	}
	added := 0
	for _, hash := range extra {
		if _, exists := entries[hash]; !exists {
			entries[hash] = [2]byte{0x02, 0x00}
			added++
		}
	}
	keys := make([][20]byte, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })

	newPayload := make([]byte, 24+len(keys)*22)
	binary.LittleEndian.PutUint32(newPayload[0:4], 1)
	copy(newPayload[4:20], uuid)
	binary.LittleEndian.PutUint32(newPayload[20:24], uint32(len(keys)))
	for i, k := range keys {
		base := 24 + i*22
		copy(newPayload[base:base+20], k[:])
		tail := entries[k]
		newPayload[base+20], newPayload[base+21] = tail[0], tail[1]
	}

	var inner bytes.Buffer
	inner.Write(encodeDER(0x16, []byte("IM4P")))
	inner.Write(encodeDER(0x16, []byte("rtsc")))
	inner.Write(encodeDER(0x16, ia5[2]))
	inner.Write(encodeDER(0x04, newPayload))
	return encodeDER(0x30, inner.Bytes()), added, len(keys), nil
}

func patchRestoreTXM(ctx context.Context, helper, stockTXM, outTXM, scratch string) error {
	patchedRaw := filepath.Join(scratch, "restore-txm.patched.raw")
	run := func(args ...string) error {
		cmd := exec.CommandContext(ctx, helper, args...)
		hideProcessWindow(cmd)
		cmd.Dir = scratch
		cmd.WaitDelay = 2 * time.Second
		out, err := cmd.CombinedOutput()
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if msg != "" {
				return fmt.Errorf("%w: %s", err, msg)
			}
			return err
		}
		return nil
	}
	if err := run("patch-component", "--component", "restore-txm", "--format", "im4p", "--input", stockTXM, "--output", patchedRaw, "--quiet"); err != nil {
		return fmt.Errorf("patch-component restore-txm: %w", err)
	}
	if err := run("im4p-repack", "--input", stockTXM, "--payload", patchedRaw, "--output", outTXM); err != nil {
		return fmt.Errorf("im4p-repack restore-txm: %w", err)
	}
	stockBytes, err := os.ReadFile(stockTXM)
	if err != nil {
		return err
	}
	patchedBytes, err := os.ReadFile(outTXM)
	if err != nil {
		return err
	}
	if len(patchedBytes) == 0 || bytes.Equal(stockBytes, patchedBytes) {
		return errors.New("restore-txm patch did not modify the TXM image")
	}
	return nil
}

func updateSSHManifest(manifest map[string]any, treeDir, researchKernelPath string) error {
	retypeTags := map[string]string{
		"RestoreKernelCache":                "rkrn",
		"RestoreRamDisk":                    "rdsk",
		"RestoreTrustCache":                 "rtsc",
		"Ap,RestoreTrustedExecutionMonitor": "rtrx",
	}
	retypedDigest := func(relPath, tag string) ([]byte, error) {
		data, err := os.ReadFile(filepath.Join(treeDir, filepath.FromSlash(relPath)))
		if err != nil {
			return nil, err
		}
		header := data
		if len(header) > 32 {
			header = header[:32]
		}
		idx := bytes.Index(header, []byte("\x16\x04IM4P"))
		if idx < 0 || idx+12 > len(data) || data[idx+6] != 0x16 || data[idx+7] != 0x04 {
			return nil, fmt.Errorf("%s is not an IM4P file", relPath)
		}
		h := sha512.New384()
		h.Write(data[:idx+8])
		h.Write([]byte(tag))
		h.Write(data[idx+12:])
		return h.Sum(nil), nil
	}
	identities, _ := manifest["BuildIdentities"].([]any)
	if len(identities) == 0 {
		return errors.New("BuildManifest.plist contains no BuildIdentities")
	}
	for _, item := range identities {
		bi, _ := item.(map[string]any)
		man, _ := bi["Manifest"].(map[string]any)
		if man == nil {
			continue
		}
		if rk, ok := man["RestoreKernelCache"].(map[string]any); ok {
			if info, ok := rk["Info"].(map[string]any); ok {
				info["Path"] = researchKernelPath
			}
		}
		for _, key := range []string{"RestoreKernelCache", "RestoreRamDisk", "RestoreTrustCache", "Ap,RestoreTrustedExecutionMonitor"} {
			comp, ok := man[key].(map[string]any)
			if !ok {
				continue
			}
			info, _ := comp["Info"].(map[string]any)
			relPath, _ := info["Path"].(string)
			if relPath == "" {
				continue
			}
			if _, hasDigest := comp["Digest"]; !hasDigest {
				continue
			}
			digest, err := retypedDigest(relPath, retypeTags[key])
			if err != nil {
				return err
			}
			comp["Digest"] = digest
		}
	}
	return nil
}

func writeNewFile(dst string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	return errors.Join(writeErr, f.Sync(), f.Close())
}

func writeAtomicFile(dst string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(dst), ".ssh-ramdisk-file-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return err
	}
	return replaceFile(tmp, dst)
}
