package nativeios

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Kuddev/reimv/internal/catalog"
	"github.com/Kuddev/reimv/internal/iosbuild"
	"github.com/Kuddev/reimv/internal/provision"
	"github.com/Kuddev/reimv/internal/uiapi"
)

// PreparationCleanup lists task-relative names, never guest paths. Bytes counts
// distinct files, not a promise of free space (other hard links may exist).
type PreparationCleanup struct {
	Applied bool     `json:"applied"`
	Files   []string `json:"files"`
	Bytes   int64    `json:"unique_file_bytes"`
	Kept    []string `json:"kept,omitempty"`
}

// PrunePreparation handles both freshly finished and older installations.
// Re-read the durable task under its execution lock. The daemon can already
// have published completion, so a cleanup failure must never change its state.
func PrunePreparation(ctx context.Context, dataDir, id string, apply bool) (PreparationCleanup, error) {
	report := PreparationCleanup{Applied: apply, Files: []string{}}
	if !filepath.IsAbs(dataDir) {
		return report, errors.New("必须明确指定数据目录的绝对路径")
	}
	tasks := provision.Store{Root: filepath.Join(dataDir, "tasks")}
	err := tasks.WithCompleted(id, func(r provision.Record) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		base, err := os.OpenRoot(dataDir)
		if err != nil {
			return err
		}
		defer base.Close()
		rel := filepath.Join("preparation", id)
		if err := plainDirs(base, rel); err != nil {
			return err
		}
		root, err := base.OpenRoot(rel)
		if err != nil {
			return err
		}
		defer root.Close()
		if err := checkCleanupReceipts(ctx, r, filepath.Join(dataDir, rel)); err != nil {
			return err
		}
		files, err := preparationImages(root)
		if err != nil {
			return err
		}
		return report.prune(ctx, root, files)
	})
	return report, err
}

// os.Root confines access to the root, but a link to a sibling task or an
// unrelated folder *inside* it is not a task-owned staging directory either.
func plainDirs(root *os.Root, dir string) error {
	if dir == "." {
		return nil
	}
	if err := plainDirs(root, filepath.Dir(dir)); err != nil {
		return err
	}
	info, err := root.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("不支持重定向的暂存目录：%s", dir)
	}
	return nil
}

func checkCleanupReceipts(ctx context.Context, r provision.Record, work string) error {
	if r.Request.System != "ios" || (r.Request.Engine != "" && r.Request.Engine != uiapi.NativeIOSEngine) || r.Recipe.ID != "builtin-ios" {
		return errors.New("仅能回收已完成的原生 iOS 完整恢复任务")
	}
	for _, step := range r.Task.Steps {
		if step.State != "completed" {
			return errors.New("准备步骤未全部完成，保留安装文件")
		}
	}
	var inputs Inputs
	var boot bootReceipt
	var install installReceipt
	var restore restoreReceipt
	var sources struct {
		TaskID string `json:"task_id"`
	}
	for name, dst := range map[string]any{"inputs.json": &inputs, "boot.json": &boot, "install.json": &install, "restore.json": &restore, "firmware/sources.json": &sources} {
		if err := readJSON(filepath.Join(work, name), dst); err != nil {
			return err
		}
	}
	// Only the bundled URL pair owns both staging trees. Never follow an
	// input path or retire adopted trees, a prebuilt restore, or store objects.
	v, err := catalog.Resolve("ios", runtime.GOOS, runtime.GOARCH, inputs.Model, inputs.CatalogID)
	if err != nil || v.Build != "23G90" || v.PCCBuild != "23E5207q" || inputs.Model != "iPhone17,3" ||
		inputs.CatalogID != v.ID || inputs.Version != v.Version || inputs.PreparedRestore != "" ||
		inputs.IPhone != (Image{URL: v.URL}) || inputs.CloudOS != (Image{URL: v.PCC.URL}) {
		return errors.New("非内置固件下载任务，保留自定义输入")
	}
	if sources.TaskID != r.Task.ID || boot.TaskID != r.Task.ID || boot.VMID == "" || boot.ECID == 0 ||
		!boot.GuestReady || !boot.MigrationDone || !boot.Unlocked || install.TaskID != r.Task.ID ||
		install.ECID != boot.ECID || !install.GuestFilesVerified || !install.RamdiskStopped || !install.BootPrepared {
		return errors.New("任务、安装或首次启动凭据不完整，保留恢复文件")
	}
	var bundle iosbuild.Bundle
	if err := readJSON(filepath.Join(r.Request.Directory, "sinapis-bundle.json"), &bundle); err != nil {
		return err
	}
	if bundle.TaskID != r.Task.ID || bundle.ECID != boot.ECID || bundle.Directory != r.Request.Directory {
		return errors.New("虚拟机与准备任务不匹配")
	}
	if err := verifyBuild(ctx, work); err != nil {
		return err
	}
	hash, legacy, err := firmwareReceiptDigests(ctx, work)
	if err != nil {
		return err
	}
	return matchRestoreReceipt(restore, restoreReceipt{TaskID: r.Task.ID, Directory: bundle.Directory, ECID: boot.ECID, FirmwareSHA256: hash}, legacy)
}

type stagedImage struct {
	name  string
	bytes int64
	sum   string
}

// These are byte-for-byte stock members of the 23G90 / 23E5207q archives,
// not the patched boot components. Keep manifests, restore ramdisks, receipts,
// logs and all unrecognized files. A different release needs its own pins.
func preparationImages(root *os.Root) ([]stagedImage, error) {
	pins := cryptex23G90()
	const system = "auto-install/system-os/094-95368-092.dmg"
	files := []stagedImage{
		{"downloads/iphone.ipsw", 11254382122, "8c730c684c00c0f149d6654cdbbdab29be2ace8dc3a79dac8582f098245aaae1"},
		{"downloads/cloudos.ipsw", 1199454323, "c0ecdb4b310cf5239ab2b248dd3098eec297dc5aa3bbe6ada27273262b0b8b64"},
		{"firmware/iPhone_Restore/094-97246-090.dmg.aea", 8187281408, "099f58ebf4b4c55699cc367185347ae46db8a05ddda93e98eecd34cd840c90a1"},
		{"firmware/iPhone_Restore/094-95683-093.dmg.aea", 230686720, "9f07072bb1f0b1f2304c99a37f155ee81bccb4236f694456b226aeedd6cdd098"},
		{"firmware/iPhone_Restore/094-95930-093.dmg.aea", 155189248, "4e16325435c85253cf5cf65108df2016c00acd2a541a003c4cde783182f241f2"},
		{"firmware/iPhone_Restore/" + pins.SystemOS.Name, pins.SystemOS.Bytes, pins.SystemOS.SHA256},
		{"firmware/iPhone_Restore/" + pins.AppOS.Name, pins.AppOS.Bytes, pins.AppOS.SHA256},
		{"firmware/CloudOS/094-39073-028.dmg.aea", 125829120, "d220036eaaa3192fc0952aeb638448aab2ea53b09eda98c42b9788e602fe7a8c"},
		{"firmware/CloudOS/" + cloudOS23E5207qAEAName, cloudOS23E5207qAEASize, cloudOS23E5207qAEASHA256},
		{"auto-install/cloudos-aea/" + cloudOS23E5207qAEAName, cloudOS23E5207qAEASize, cloudOS23E5207qAEASHA256},
		{system, 5253365760, systemOS23G90SHA256},
	}
	for _, prefix := range []string{"auto-install/cryptex-src/", "auto-install/cryptex-fetch/"} {
		files = append(files, stagedImage{prefix + pins.AppOS.Name, pins.AppOS.Bytes, pins.AppOS.SHA256},
			stagedImage{prefix + pins.SystemOS.Name, pins.SystemOS.Bytes, pins.SystemOS.SHA256})
	}
	// Streamed payloads hard-link their volumes. Only retire a generated
	// alias of a known local source. Process aliases first so an interruption
	// never strands one without a source to match on the next pass.
	const payload = "auto-install/payload"
	if err := plainDirs(root, filepath.FromSlash(payload)); errors.Is(err, os.ErrNotExist) {
		return files, nil
	} else if err != nil {
		return nil, err
	}
	dirs, err := fs.ReadDir(root.FS(), payload)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var aliases []stagedImage
	for _, d := range dirs {
		group, ok := strings.CutPrefix(d.Name(), "cryptex-")
		kind, suffix, _ := strings.Cut(group, "-")
		if !ok || !d.IsDir() || suffix == "" || strings.Trim(suffix, "0123456789") != "" {
			continue
		}
		volume, err := (CryptexExtractionOptions{Kind: kind}).volume()
		if err != nil {
			continue
		}
		name := payload + "/" + d.Name() + "/volume.apfs"
		alias, err := root.Lstat(filepath.FromSlash(name))
		if err != nil || !alias.Mode().IsRegular() {
			continue
		}
		for _, source := range files {
			if source.sum != volume.digest {
				continue
			}
			info, err := root.Lstat(filepath.FromSlash(source.name))
			if err == nil && info.Mode().IsRegular() && os.SameFile(info, alias) {
				aliases = append(aliases, stagedImage{name, volume.rawBytes, volume.digest})
				break
			}
		}
	}
	return append(aliases, files...), nil
}

func (r *PreparationCleanup) prune(ctx context.Context, root *os.Root, images []stagedImage) error {
	seen := make(map[string][]os.FileInfo)
	for _, image := range images {
		if err := ctx.Err(); err != nil {
			return err
		}
		name, err := filepath.Localize(image.name)
		if err != nil {
			return err
		}
		if err := plainDirs(root, filepath.Dir(name)); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		info, err := root.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() != image.bytes || info.Mode().Perm()&0200 == 0 {
			r.Kept = append(r.Kept, image.name)
			continue
		}
		duplicate := false
		for _, prev := range seen[image.sum] {
			if os.SameFile(prev, info) && prev.ModTime().Equal(info.ModTime()) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			f, err := root.Open(name)
			if err != nil {
				return err
			}
			actual, statErr := f.Stat()
			if statErr != nil || !os.SameFile(info, actual) {
				f.Close()
				return fmt.Errorf("打开暂存文件时发生变化：%s", image.name)
			}
			_, sum, err := digestOpenFile(ctx, f)
			f.Close()
			if err != nil {
				return err
			}
			if sum != image.sum {
				r.Kept = append(r.Kept, image.name)
				continue
			}
		}
		if r.Applied {
			if err := ctx.Err(); err != nil {
				return err
			}
			current, err := root.Lstat(name)
			if err != nil || !os.SameFile(info, current) || info.Size() != current.Size() || !current.ModTime().Equal(info.ModTime()) {
				return fmt.Errorf("暂存文件在核验期间发生变化：%s", image.name)
			}
			if err := root.Remove(name); err != nil {
				return err
			}
		}
		if !duplicate {
			r.Bytes += info.Size()
			seen[image.sum] = append(seen[image.sum], info)
		}
		r.Files = append(r.Files, image.name)
	}
	return nil
}
