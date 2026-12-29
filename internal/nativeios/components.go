package nativeios

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/Kuddev/reimv/internal/nativecomponents"
	"github.com/Kuddev/reimv/internal/store"
)

// Use the task's network settings and content cache, but never change the
// runtime stored in its inputs, component plan, or VM registration.
func (d Driver) installGraphicsRetry(ctx context.Context, progress func(string, int64, int64)) (string, error) {
	cache, err := d.downloadCache()
	if err != nil {
		return "", err
	}
	defer cache.Close()
	installer := nativecomponents.Installer{Root: filepath.Join(d.Root, "engines", "components"), Cache: cache}
	pkg := nativecomponents.WindowsEnginePackage()
	progress("正在检查图形兼容引擎", 0, 0)
	installed, err := installer.Ensure(ctx, pkg, func(p store.Progress) {
		label := "下载图形兼容引擎"
		switch p.Stage {
		case "verify":
			label = "校验图形兼容引擎"
		case "install", "installed":
			label = "安装图形兼容引擎"
		}
		// This download is not the whole setup step: an installed engine
		// must not advance the task to 100% before a live unlock response.
		if p.Stage == "download" && p.Total > 0 {
			label += fmt.Sprintf(" · %d%%", p.Bytes*100/p.Total)
		}
		progress(label, 0, 0)
	})
	if err != nil {
		return "", fmt.Errorf("未能准备图形兼容引擎，请检查网络和下载缓存后重试，或通过 REIMV_IOS_ENGINE_DIR 指定完整引擎：%w", err)
	}
	progress("正在核对图形兼容引擎文件和设备布局", 0, 0)
	return installed.Directory, nil
}

func (d Driver) installHostComponents(ctx context.Context, work string, p Inputs, progress func(string, int64, int64)) (Inputs, error) {
	return d.installForPlatform(ctx, work, p, runtime.GOOS, runtime.GOARCH, progress)
}

func (d Driver) installForPlatform(ctx context.Context, work string, p Inputs, goos, arch string, progress func(string, int64, int64)) (Inputs, error) {
	var packages []nativecomponents.Package
	plan := filepath.Join(work, "host-components.json")
	linux := goos == "linux" && arch == "amd64" && d.InstallComponents == nil
	defaultRuntime := filepath.Join(d.Root, "engines", "sinapis-ios")
	if linux && p.Runtime == defaultRuntime && p.CatalogID != "" {
		// A waiting task may now have a portable engine beside the launcher.
		p.Runtime = d.catalogRuntime()
	}
	if err := readJSON(plan, &packages); errors.Is(err, os.ErrNotExist) {
		// Leave explicitly supplied provisioning inputs alone. A catalog
		// install still needs boot ROMs and firmware tools with a local engine.
		if linux && p.CatalogID == "" && (p.Runtime != defaultRuntime || checkEngine(p.Runtime) == nil) {
			return p, nil
		}
		packages = nativecomponents.PackagesFor(goos, arch)
		if len(packages) == 0 {
			return p, nil
		}
		if linux && len(packages) == 1 && checkEngine(p.Runtime) != nil {
			return p, waiting("此启动器未绑定 Linux 引擎，请将 Linux x64 完整引擎解压到启动器旁的 engine/ 目录后重试，或改用配套发布版启动器。")
		}
		if err = writeJSON(plan, packages); err != nil {
			return p, err
		}
	} else if err != nil {
		return p, err
	}
	install := d.InstallComponents
	if install == nil {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		// 已固定的旧组件只包含 QEMU。不能下载后覆盖现有 FastQVM，或把旧程序改名使用。
		// 新版组件包已直接提供 FastQVM；如果用户本地已放置完整引擎或恢复工具，也优先复用。
		var local nativecomponents.Base
		managed := filepath.Join(d.Root, "engines", "components", "ios-engine")
		if linux && len(packages) == 1 {
			if err := checkEngine(p.Runtime); err != nil {
				return p, err
			}
			local.Runtime = p.Runtime
		}
		for _, pkg := range packages {
			if pkg.ID != "ios-engine" {
				continue
			}
			if slices.Contains(pkg.Required, "qemu-system-aarch64.exe") ||
				slices.Contains(pkg.Required, "qemu-system-aarch64") {
				if err := checkEngine(p.Runtime); err != nil {
					return p, waiting("当前下载包不包含 FastQVM，请将完整引擎放入 %s 后重试（%v）", p.Runtime, err)
				}
				local.Runtime = p.Runtime
			} else if (!linux || !containsPath(managed, p.Runtime)) && checkEngine(p.Runtime) == nil {
				// Re-verify managed Linux libraries and restore tools on retry.
				local.Runtime = p.Runtime
			}
		}
		if goos == "windows" {
			if p.RestoreHelper != "" {
				if info, err := os.Lstat(p.RestoreHelper); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
					local.RestoreHelper = p.RestoreHelper
				}
			}
			if local.RestoreHelper == "" {
				local.RestoreHelper = findLocalRestoreHelper(d.Root, p.Runtime, ".exe")
			}
		}
		cache, err := d.downloadCache()
		if err != nil {
			return p, err
		}
		defer cache.Close()
		installer := nativecomponents.Installer{Root: filepath.Join(d.Root, "engines", "components"), Cache: cache}
		install = func(ctx context.Context, emit func(store.Progress)) (nativecomponents.Base, error) {
			return installer.EnsureBaseWithLocal(ctx, goos+"-"+arch, local, packages, emit)
		}
	}
	paths, err := install(ctx, func(update store.Progress) {
		label := "下载运行组件"
		switch update.Stage {
		case "verify":
			label = "校验运行组件"
		case "install":
			label = "安装运行组件"
		case "installed":
			label = "运行组件已安装"
		}
		progress(label+" · "+update.ID, update.Bytes, update.Total)
	})
	if err != nil {
		return p, err
	}
	p.Runtime, p.OpenAVB, p.OpenSEP = paths.Runtime, paths.OpenAVB, paths.OpenSEP
	if paths.RestoreHelper != "" {
		p.RestoreHelper = paths.RestoreHelper
	}
	if linux && p.CatalogID != "" {
		if p.RestoreHelper == "" || containsPath(filepath.Join(d.Root, "engines", "components", "ios-engine"), p.RestoreHelper) {
			p.RestoreHelper = findLocalRestoreHelper(d.Root, p.Runtime, "")
		}
		if !isRegularNonEmpty(p.RestoreHelper) {
			return p, waiting("Linux 恢复工具缺失，请将 sinapis-restore-core 和配套 manifest.json 放入 %s 后重试。", filepath.Join(p.Runtime, "restore-tools"))
		}
	}
	// A managed executable may still exist after a DLL was removed or
	// damaged. Recheck the whole package on retry; leave manual tools alone.
	managedFirmware := filepath.Join(d.Root, "engines", "components", "ios-firmware")
	if d.InstallComponents == nil && p.PreparedRestore == "" && (!isRegularNonEmpty(p.FirmwareHelper) || containsPath(managedFirmware, p.FirmwareHelper)) {
		if pkg, rel, ok := nativecomponents.FirmwarePackageFor(goos, arch); ok {
			cache, cacheErr := d.downloadCache()
			if cacheErr != nil {
				return p, cacheErr
			}
			defer cache.Close()
			installer := nativecomponents.Installer{Root: filepath.Join(d.Root, "engines", "components"), Cache: cache}
			if installed, fwErr := installer.Ensure(ctx, pkg, func(update store.Progress) {
				label := "下载固件补丁工具"
				switch update.Stage {
				case "verify":
					label = "校验固件补丁工具"
				case "install":
					label = "安装固件补丁工具"
				case "installed":
					label = "固件补丁工具已安装"
				}
				progress(label+" · "+update.ID, update.Bytes, update.Total)
			}); fwErr == nil {
				p.FirmwareHelper = filepath.Join(installed.Directory, filepath.FromSlash(rel))
			} else {
				return p, fwErr
			}
		}
	}
	if err = p.validate(); err != nil {
		return p, err
	}
	if err = writeJSON(filepath.Join(work, "inputs.json"), p); err != nil {
		return p, err
	}
	return p, nil
}
