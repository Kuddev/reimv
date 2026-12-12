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

type CompactResult struct {
	BeforeBytes int64 `json:"before_bytes"`
	AfterBytes  int64 `json:"after_bytes"`
	Replaced    bool  `json:"replaced"`
}

type compactImage struct {
	Format     string            `json:"format"`
	Backing    string            `json:"backing-filename"`
	ParentType string            `json:"backing-filename-format"`
	Virtual    int64             `json:"virtual-size"`
	Allocated  int64             `json:"actual-size"`
	Encrypted  bool              `json:"encrypted"`
	Dirty      bool              `json:"dirty-flag"`
	Snapshots  []json.RawMessage `json:"snapshots"`
	Specific   struct {
		Data struct {
			External string            `json:"data-file"`
			Corrupt  bool              `json:"corrupt"`
			Bitmaps  []json.RawMessage `json:"bitmaps"`
		} `json:"data"`
	} `json:"format-specific"`
}

func compactCommand(ctx context.Context, dir, tool string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, fmt.Errorf("qemu-img %s: %w: %s", args[0], err, strings.TrimSpace(string(exit.Stderr)))
		}
		return nil, err
	}
	return out, nil
}

func inspectCompactLayer(ctx context.Context, dir, tool, name string, parent DiskBase) (int64, error) {
	path := filepath.Join(dir, name)
	if err := regularCloneFile(path); err != nil {
		return 0, err
	}
	if err := CheckPrivateDisk(path); err != nil {
		return 0, err
	}
	out, err := compactCommand(ctx, dir, tool, "info", "--output=json", "-f", "qcow2", name)
	if err != nil {
		return 0, err
	}
	var info compactImage
	if err := json.Unmarshal(out, &info); err != nil {
		return 0, err
	}
	if info.Format != "qcow2" || info.Virtual <= 0 || info.Virtual != parent.VirtualBytes ||
		info.Backing != parent.Name || info.ParentType != parent.Format || info.Allocated <= 0 ||
		info.Encrypted || info.Dirty || info.Specific.Data.Corrupt || info.Specific.Data.External != "" {
		return 0, errors.New("写层格式、容量或基盘引用异常，拒绝瘦身")
	}
	// convert copies the visible disk, not internal VM snapshots or bitmaps.
	if len(info.Snapshots) != 0 || len(info.Specific.Data.Bitmaps) != 0 {
		return 0, errors.New("写层含内部快照或持久位图，不能无损瘦身")
	}
	_, err = compactCommand(ctx, dir, tool, "check", "-q", "-f", "qcow2", name)
	return info.Allocated, err
}

// CompactDisk holds the same exclusive device lock as Start and cold snapshot
// operations. Keep both images beside their backing file until atomic commit.
func CompactDisk(ctx context.Context, dir, codec string, opts SnapshotOptions) (CompactResult, error) {
	var result CompactResult
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if codec == "" {
		codec = "zstd"
	}
	if codec != "zstd" && codec != "zlib" && codec != "sparse" {
		return result, errors.New("压缩方式仅支持 zstd、zlib 或 sparse")
	}
	if !filepath.IsAbs(dir) {
		return result, errors.New("需要设备目录的绝对路径")
	}
	unlock, err := acquireSnapshotLock(dir)
	if err != nil {
		return result, fmt.Errorf("请先停止设备并释放磁盘锁：%w", err)
	}
	defer unlock()
	parent, err := FindDiskBase(dir)
	if err != nil {
		return result, err
	}
	const leaf = "Disk.qcow2"
	path := filepath.Join(dir, leaf)
	original, err := os.Lstat(path)
	if err != nil || !original.Mode().IsRegular() {
		return result, errors.New("设备缺少独立的 Disk.qcow2 写层")
	}
	tool, err := FindQEMUImg(opts.RuntimeDir, opts.QEMUImg, runtime.GOOS)
	if err != nil {
		return result, err
	}
	tool, err = filepath.Abs(tool)
	if err != nil {
		return result, err
	}
	if err := regularCloneFile(filepath.Join(dir, CloneBase)); err == nil {
		if err := validateCloneParent(ctx, tool, dir, parent); err != nil {
			return result, err
		}
		parent = DiskBase{CloneBase, "qcow2", parent.VirtualBytes}
	} else if !errors.Is(err, os.ErrNotExist) {
		return result, err
	}
	before, err := inspectCompactLayer(ctx, dir, tool, leaf, parent)
	if err != nil {
		return result, err
	}
	tmp, err := os.CreateTemp(dir, ".compact-*.qcow2")
	if err != nil {
		return result, err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Close(); err != nil {
		return result, err
	}
	name := filepath.Base(tmp.Name())
	args := []string{"convert", "-m", "2", "-f", "qcow2", "-O", "qcow2", "-B", parent.Name, "-F", parent.Format}
	if codec != "sparse" {
		args = append(args, "-c", "-o", "compression_type="+codec)
	}
	if _, err := compactCommand(ctx, dir, tool, append(args, leaf, name)...); err != nil {
		return result, err
	}
	after, err := inspectCompactLayer(ctx, dir, tool, name, parent)
	if err != nil {
		return result, err
	}
	if _, err := compactCommand(ctx, dir, tool, "compare", "-q", "-f", "qcow2", "-F", "qcow2", leaf, name); err != nil {
		return result, err
	}
	if after >= before {
		return CompactResult{BeforeBytes: before, AfterBytes: before}, nil
	}
	f, err := os.OpenFile(tmp.Name(), os.O_RDWR, 0)
	if err != nil {
		return result, err
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return result, err
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(original, current) || current.Size() != original.Size() || !current.ModTime().Equal(original.ModTime()) {
		return result, errors.New("瘦身期间源写层发生变化")
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := replaceFile(tmp.Name(), path); err != nil {
		return result, err
	}
	return CompactResult{BeforeBytes: before, AfterBytes: after, Replaced: true}, syncDirectory(dir)
}
