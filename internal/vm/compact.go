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
	"strconv"
	"strings"
)

type CompactPolicy struct {
	Codec           string
	EstimateOnly    bool
	MinSavingsBytes int64
}

func (p CompactPolicy) Validate() error {
	if p.Codec != "" && p.Codec != "zstd" && p.Codec != "zlib" && p.Codec != "sparse" {
		return errors.New("压缩方式仅支持 zstd、zlib 或 sparse")
	}
	if p.MinSavingsBytes < 0 {
		return errors.New("最小节省字节数不能为负数")
	}
	return nil
}

// OperationName extends the codec in vm.compact's existing name field.
// Older daemons reject the extended codec before touching the disk, so
// an estimate cannot accidentally trigger conversion.
func (p CompactPolicy) OperationName() string {
	mode := "compact"
	if p.EstimateOnly {
		mode = "estimate"
	} else if p.MinSavingsBytes == 0 {
		return p.Codec
	}
	if p.Codec == "" {
		p.Codec = "zstd"
	}
	return p.Codec + "/" + mode + "/" + strconv.FormatInt(p.MinSavingsBytes, 10)
}

func ParseCompactPolicy(name string) (CompactPolicy, error) {
	codec, opts, extended := strings.Cut(name, "/")
	p := CompactPolicy{Codec: codec}
	if extended {
		mode, raw, ok := strings.Cut(opts, "/")
		if !ok || len(raw) > 19 || (mode != "estimate" && mode != "compact") {
			return CompactPolicy{}, errors.New("无效的磁盘瘦身参数")
		}
		n, err := strconv.ParseUint(raw, 10, 63)
		if err != nil {
			return CompactPolicy{}, errors.New("无效的磁盘瘦身门槛")
		}
		p.EstimateOnly, p.MinSavingsBytes = mode == "estimate", int64(n)
		if p.OperationName() != name {
			return CompactPolicy{}, errors.New("无效的磁盘瘦身参数")
		}
	}
	return p, p.Validate()
}

type CompactResult struct {
	EstimatedSavingsBytes *int64 `json:"estimated_savings_bytes,omitempty"`
	SkipReason            string `json:"skip_reason,omitempty"`
	BeforeBytes           int64  `json:"before_bytes"`
	AfterBytes            int64  `json:"after_bytes"`
	Replaced              bool   `json:"replaced"`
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

func imageCommand(ctx context.Context, dir, tool string, args ...string) ([]byte, error) {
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

func inspectPrivateLayer(ctx context.Context, dir, tool, name string, parent DiskBase) (int64, error) {
	path := filepath.Join(dir, name)
	if err := regularCloneFile(path); err != nil {
		return 0, err
	}
	if err := CheckPrivateDisk(path); err != nil {
		return 0, err
	}
	return inspectLayer(ctx, dir, tool, name, parent)
}

func inspectLayer(ctx context.Context, dir, tool, name string, parent DiskBase) (int64, error) {
	out, err := imageCommand(ctx, dir, tool, "info", "--output=json", "-f", "qcow2", name)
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
		return 0, errors.New("写层格式、容量或基盘引用异常")
	}
	// convert copies the visible disk, not internal VM snapshots or bitmaps.
	if len(info.Snapshots) != 0 || len(info.Specific.Data.Bitmaps) != 0 {
		return 0, errors.New("写层含内部快照或持久位图，拒绝离线修改")
	}
	_, err = imageCommand(ctx, dir, tool, "check", "-q", "-f", "qcow2", name)
	return info.Allocated, err
}

func CompactDisk(ctx context.Context, dir, codec string, opts SnapshotOptions) (CompactResult, error) {
	return CompactDiskWithPolicy(ctx, dir, CompactPolicy{Codec: codec}, opts)
}

// CompactDiskWithPolicy holds the same exclusive device lock as Start and cold
// snapshots, including during estimation. Keep both images beside their backing
// file until atomic commit.
func CompactDiskWithPolicy(ctx context.Context, dir string, policy CompactPolicy, opts SnapshotOptions) (CompactResult, error) {
	var result CompactResult
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := policy.Validate(); err != nil {
		return result, err
	}
	codec := policy.Codec
	if codec == "" {
		codec = "zstd"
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
	if err := CheckDiskOverlay(dir, parent); err != nil {
		return result, err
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
	before, err := inspectPrivateLayer(ctx, dir, tool, leaf, parent)
	if err != nil {
		return result, err
	}
	result.BeforeBytes, result.AfterBytes = before, before
	// The default operation always attempts conversion. Only an explicit
	// threshold can discard a candidate based on a sample.
	if policy.EstimateOnly || policy.MinSavingsBytes > 0 {
		savings, err := estimateCompact(ctx, dir, tool, codec, parent, original, before)
		if err != nil {
			return result, err
		}
		result.EstimatedSavingsBytes = &savings
		if policy.EstimateOnly {
			result.SkipReason = "estimate_only"
			return result, ctx.Err()
		}
		if savings < policy.MinSavingsBytes {
			result.SkipReason = "estimated_below_minimum"
			return result, ctx.Err()
		}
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
	if _, err := imageCommand(ctx, dir, tool, append(args, leaf, name)...); err != nil {
		return result, err
	}
	after, err := inspectPrivateLayer(ctx, dir, tool, name, parent)
	if err != nil {
		return result, err
	}
	if _, err := imageCommand(ctx, dir, tool, "compare", "-q", "-f", "qcow2", "-F", "qcow2", leaf, name); err != nil {
		return result, err
	}
	if after >= before || before-after < policy.MinSavingsBytes {
		result.SkipReason = "actual_below_minimum"
		if after >= before {
			result.SkipReason = "no_savings"
		}
		return result, nil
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
	if err := CheckPrivateDisk(path); err != nil {
		return result, err
	}
	if err := CheckPrivateDisk(tmp.Name()); err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := replaceFile(tmp.Name(), path); err != nil {
		return result, err
	}
	result.AfterBytes, result.Replaced = after, true
	return result, syncDirectory(dir)
}
