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

	"github.com/Kuddev/sinapis/internal/host"
)

const CloneBase = "CloneBase.qcow2"

// CloneSnapshot builds an offline native bundle on the same filesystem.
// Only the sealed base and the saved overlay may be hard-linked. The
// writable leaf, firmware state and reset snapshot belong to the clone.
func CloneSnapshot(ctx context.Context, source, name, target string, opts SnapshotOptions) (SnapshotRecord, error) {
	return cloneSnapshot(ctx, source, name, target, cloneOptions{SnapshotOptions: opts})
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
	return cloneSnapshot(ctx, source, name, target, cloneOptions{SnapshotOptions: opts, codec: codec})
}

// CloneTemplate binds a verified packed template's clean state to a new
// preparation task. The task tag is published atomically with the bundle.
func CloneTemplate(ctx context.Context, source, target, taskID string, virtualBytes int64, opts SnapshotOptions) (SnapshotRecord, error) {
	if taskID == "" || virtualBytes <= 0 {
		return SnapshotRecord{}, errors.New("模板需要任务标识和虚拟容量")
	}
	return cloneSnapshot(ctx, source, "clean", target, cloneOptions{SnapshotOptions: opts, taskID: taskID, virtualBytes: virtualBytes})
}

// CheckTemplateClone accepts only a published clone belonging to this task.
// It does not reopen the template: both of its backing files are linked locally.
func CheckTemplateClone(dir, taskID string, virtualBytes int64) error {
	data, err := regularRead(filepath.Join(dir, snapshotsDirName, "clean", snapshotMetaFile), 1<<20)
	if err != nil {
		return err
	}
	var reset SnapshotRecord
	if json.Unmarshal(data, &reset) != nil || taskID == "" || reset.CloneTaskID != taskID ||
		reset.Name != "clean" || reset.Live || reset.BaseDiskBytes != virtualBytes {
		return errors.New("已有 VM 不是此任务的模板克隆")
	}
	base, err := FindDiskBase(dir)
	if err != nil {
		return err
	}
	if base.Name != PackedBase || base.VirtualBytes != virtualBytes {
		return errors.New("模板克隆的共享基盘与重置点不符")
	}
	for _, name := range []string{CloneBase, "Disk.qcow2"} {
		if err := regularCloneFile(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

type cloneOptions struct {
	SnapshotOptions
	codec, taskID string
	virtualBytes  int64
}

func cloneSnapshot(ctx context.Context, source, name, target string, opts cloneOptions) (SnapshotRecord, error) {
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
	data, err := regularRead(meta, 1<<20)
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
	files := map[string]string{"nvram.bin": snap, "gfx-res": snap}
	for _, name := range IOSARM64.StaticBootFiles() {
		files[name] = src
	}
	if rec.HasSEPStorage {
		files["SEPStorage"] = snap
	}
	if opts.taskID != "" {
		if base.Name != PackedBase || base.VirtualBytes != opts.virtualBytes {
			return empty, errors.New("压缩模板与任务容量不符")
		}
		private, err := privateCloneBytes(files, snap)
		if err != nil {
			return empty, err
		}
		if err := host.RequireDiskBytes(dest, private); err != nil {
			return empty, err
		}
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
	if opts.codec != "" {
		if err := packBase(ctx, img, stage, base, opts.codec); err != nil {
			return empty, err
		}
		parentImage = PackedBase
	}
	if err := createCloneLeaf(ctx, img, stage, parentImage); err != nil {
		return empty, err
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
	reset, err := CreateSnapshot(ctx, stage, "clean", opts.SnapshotOptions)
	if err != nil {
		return empty, err
	}
	reset.Directory = filepath.Join(dest, snapshotsDirName, reset.Name)
	reset.CloneTaskID = opts.taskID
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

// The two parents are hard links. Reserve space for the new leaf and reset
// metadata (16 MiB), initial writes (512 MiB), and private files at full
// logical size in case the target filesystem cannot preserve sparse ranges.
func privateCloneBytes(files map[string]string, snap string) (uint64, error) {
	total := uint64((16 + 512) << 20)
	for name, dir := range files {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			return 0, err
		}
		if !info.Mode().IsRegular() || info.Size() > 1<<40 {
			return 0, fmt.Errorf("模板附件无效：%s", name)
		}
		total += uint64(info.Size())
		if dir == snap {
			total += uint64(info.Size())
		}
	}
	return total, nil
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
