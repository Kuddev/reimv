package vm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const CloneBase = "CloneBase.qcow2"

// CloneSnapshot builds an offline native bundle on the same filesystem.
// Only the sealed base and the saved overlay may be hard-linked. The
// writable leaf, firmware state and reset snapshot belong to the clone.
func CloneSnapshot(ctx context.Context, source, name, target string, opts SnapshotOptions) (SnapshotRecord, error) {
	return cloneSnapshot(ctx, source, name, target, "", opts)
}

// PackSnapshot exports a standalone compressed template with a private
// writable leaf. Subsequent CloneSnapshot calls share the compressed file.
func PackSnapshot(ctx context.Context, source, name, target, codec string, opts SnapshotOptions) (SnapshotRecord, error) {
	if codec == "" {
		codec = "zstd"
	}
	if codec != "zstd" && codec != "zlib" {
		return SnapshotRecord{}, errors.New("基盘压缩方式仅支持 zstd 或 zlib")
	}
	return cloneSnapshot(ctx, source, name, target, codec, opts)
}

func cloneSnapshot(ctx context.Context, source, name, target, codec string, opts SnapshotOptions) (SnapshotRecord, error) {
	var empty SnapshotRecord
	if err := ValidateSnapshotName(name); err != nil {
		return empty, err
	}
	if source == "" || target == "" || strings.ContainsAny(target, ",\x00\r\n") {
		return empty, errors.New("克隆需要源设备目录和独立的新目录")
	}
	src, err := filepath.Abs(source)
	if err != nil {
		return empty, err
	}
	src, err = filepath.EvalSymlinks(src)
	if err != nil {
		return empty, err
	}
	dest, err := filepath.Abs(target)
	if err != nil {
		return empty, err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dest))
	if err != nil {
		return empty, err
	}
	dest = filepath.Join(parent, filepath.Base(dest))
	if rel, err := filepath.Rel(src, dest); err != nil || filepath.IsLocal(rel) {
		return empty, errors.New("克隆目录必须与源设备同卷且位于源目录之外")
	}
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		return empty, errors.New("克隆目标已存在或不可访问")
	}
	unlock, err := acquireSnapshotLock(src)
	if err != nil {
		return empty, err
	}
	defer unlock()
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	root := filepath.Join(src, snapshotsDirName)
	snap := filepath.Join(root, name)
	for _, path := range []string{root, snap} {
		if info, err := os.Lstat(path); err != nil || !info.IsDir() {
			return empty, fmt.Errorf("快照目录不可用：%s", path)
		}
	}
	meta := filepath.Join(snap, snapshotMetaFile)
	base, err := FindDiskBase(src)
	if err != nil {
		return empty, err
	}
	overlay := filepath.Join(snap, "Disk.qcow2")
	for _, path := range []string{filepath.Join(src, "Disk.qcow2"), overlay, meta} {
		if err := regularCloneFile(path); err != nil {
			return empty, err
		}
	}
	data, err := os.ReadFile(meta)
	if err != nil {
		return empty, err
	}
	var rec SnapshotRecord
	if err := json.Unmarshal(data, &rec); err != nil || rec.Name != name || rec.Live || !rec.HasNVRAM || !rec.HasGfxRes {
		return empty, errors.New("需要包含 NVRAM 和显示配置的完整冷快照")
	}
	if base.VirtualBytes != rec.BaseDiskBytes || base.VirtualBytes == 0 {
		return empty, errors.New("快照原始基线磁盘大小不符")
	}
	n, hash, err := hashFile(ctx, overlay)
	if err != nil {
		return empty, err
	}
	if n != rec.OverlayBytes || hash != rec.OverlaySHA256 {
		return empty, errors.New("克隆前快照 SHA-256 校验失败")
	}
	img, err := FindQEMUImg(opts.RuntimeDir, opts.QEMUImg, runtime.GOOS)
	if err != nil {
		return empty, err
	}
	img, err = filepath.Abs(img)
	if err != nil {
		return empty, err
	}
	stage, err := os.MkdirTemp(parent, ".sinapis-clone-")
	if err != nil {
		return empty, err
	}
	defer os.RemoveAll(stage)
	for from, to := range map[string]string{filepath.Join(src, base.Name): base.Name, overlay: CloneBase} {
		if err := os.Link(from, filepath.Join(stage, to)); err != nil {
			return empty, fmt.Errorf("克隆需要同一文件系统上的硬链接：%w", err)
		}
	}
	// The saved layer was copied from the bundle root. Re-establish its
	// relative backing in staging before asking QEMU to open it.
	if err := validateCloneParent(ctx, img, stage, base); err != nil {
		return empty, err
	}
	parentImage := CloneBase
	if codec != "" {
		if err := packBase(ctx, img, stage, base, codec); err != nil {
			return empty, err
		}
		parentImage = PackedBase
	}
	if err := createCloneLeaf(ctx, img, stage, parentImage); err != nil {
		return empty, err
	}
	files := map[string]string{"OpenAVB.bin": src, "OpenSEP.bin": src, "ecid": src, "nvram.bin": snap, "gfx-res": snap}
	if rec.HasSEPStorage {
		files["SEPStorage"] = snap
	}
	for file, dir := range files {
		from := filepath.Join(dir, file)
		if err := regularCloneFile(from); err != nil {
			return empty, err
		}
		if _, _, err := copyFileHashed(ctx, from, filepath.Join(stage, file)); err != nil {
			return empty, err
		}
	}
	reset, err := CreateSnapshot(ctx, stage, "clean", opts)
	if err != nil {
		return empty, err
	}
	reset.Directory = filepath.Join(dest, snapshotsDirName, reset.Name)
	encoded, err := json.MarshalIndent(reset, "", "  ")
	if err != nil {
		return empty, err
	}
	if err := os.WriteFile(filepath.Join(stage, snapshotsDirName, reset.Name, snapshotMetaFile), encoded, 0600); err != nil {
		return empty, err
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if err := os.Rename(stage, dest); err != nil {
		return empty, err
	}
	return reset, syncDirectory(parent)
}

func regularCloneFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("克隆源不是普通文件：%s", path)
	}
	return nil
}

func validateCloneParent(ctx context.Context, img, stage string, base DiskBase) error {
	cmd := exec.CommandContext(ctx, img, "info", "-f", "qcow2", "--output=json", CloneBase)
	cmd.Dir = stage
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("读取克隆基线失败：%w", err)
	}
	var info struct {
		Backing     string `json:"backing-filename"`
		Format      string `json:"backing-filename-format"`
		VirtualSize int64  `json:"virtual-size"`
		Specific    struct {
			Data struct {
				External string `json:"data-file"`
				Corrupt  bool   `json:"corrupt"`
			} `json:"data"`
		} `json:"format-specific"`
	}
	if err := json.Unmarshal(out, &info); err != nil || info.Backing != base.Name || info.Format != base.Format ||
		info.VirtualSize != base.VirtualBytes || info.Specific.Data.External != "" || info.Specific.Data.Corrupt {
		return errors.New("只支持直接引用同目录 Disk.img 或 Base.qcow2 的完整 qcow2 快照")
	}
	return nil
}

func createCloneLeaf(ctx context.Context, img, stage, parentImage string) error {
	cmd := exec.CommandContext(ctx, img, "create", "-f", "qcow2", "-F", "qcow2", "-b", parentImage, "Disk.qcow2")
	cmd.Dir = stage
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("创建克隆独立写层失败：%w (%s)", err, strings.TrimSpace(string(out)))
	}
	return regularCloneFile(filepath.Join(stage, "Disk.qcow2"))
}
