package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Kuddev/reimv/internal/engine"
	"github.com/Kuddev/reimv/internal/vm"
)

// Only the daemon's own environment can opt in. Never take a host executable
// path from a start RPC, rewrite the registration, or change a custom runtime.
func resolvePhoneForStart(ctx context.Context, root string, spec *vm.Spec) error {
	if (runtime.GOOS == "windows" || runtime.GOOS == "linux") && runtime.GOARCH == "amd64" {
		// brand.InitEnvironment normalizes the public REIMV_ alias before
		// starting the daemon, just as it does for native engine options.
		if dir := os.Getenv("SINAPIS_IOS_ENGINE_DIR"); dir != "" && spec.NativeGuestID() == vm.IOSARM64 && managedPhoneRuntime(root, spec.Runtime) {
			if err := usePhoneEngine(ctx, spec, dir, ""); err != nil {
				return fmt.Errorf("REIMV_IOS_ENGINE_DIR 引擎校验失败，未切换或启动：%w", err)
			}
			return nil
		}
	}
	resolvePortablePhone(root, spec)
	return nil
}

// Manual overrides are user-trusted. Automatic selection additionally pins
// the exact manifest, independent of mutable installation receipts.
func usePhoneEngine(ctx context.Context, spec *vm.Spec, dir, pin string) error {
	if !filepath.IsAbs(dir) || strings.ContainsAny(dir, ",\r\n\x00") {
		return errors.New("请指定完整引擎目录的绝对路径")
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	old, err := engine.ReadManifest(spec.Runtime)
	if err != nil {
		return fmt.Errorf("原引擎清单：%w", err)
	}
	if old.Schema != 1 || (old.Platform != "windows-amd64" && old.Platform != "linux-amd64") || old.Capabilities.Board != "vresearch101" {
		return errors.New("原引擎并非受支持的原生 iOS 引擎")
	}
	manifest, err := engine.ReadManifest(dir)
	if err != nil {
		return err
	}
	c := manifest.Capabilities
	if manifest.Schema != 1 || manifest.Platform != old.Platform || c.Board != old.Capabilities.Board ||
		c.Accelerator != "tcg" || c.CPU != string(engine.ARM64AppleGXF) || !c.Graphics || !c.FrameBus || !c.InputTouch ||
		(old.Capabilities.VirtIOSound && !c.VirtIOSound) {
		return errors.New("新引擎平台、设备布局或显示能力不兼容")
	}
	if err := verifyPhoneFiles(ctx, dir, pin); err != nil {
		return err
	}
	spec.LegacyPhoneLayout = !old.Capabilities.VirtIOSound
	spec.RegisteredRuntime, spec.Runtime = spec.Runtime, dir
	return nil
}

func phoneManifestBytes(root *os.Root) ([]byte, string, error) {
	info, err := root.Lstat("manifest.json")
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, "", errors.New("无效的图形引擎清单")
	}
	f, err := root.Open("manifest.json")
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
	if err != nil || int64(len(data)) != info.Size() {
		return nil, "", errors.New("图形引擎清单读取失败")
	}
	return data, fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func verifyPhoneFiles(ctx context.Context, dir, pin string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	data, digest, err := phoneManifestBytes(root)
	if err != nil {
		return err
	}
	if pin != "" && digest != pin {
		return errors.New("图形兼容引擎清单与发布版本不符")
	}
	var manifest struct {
		Files map[string]string `json:"files"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return err
	}
	if pin != "" {
		// The pinned release lists every file next to fastqvm. A local
		// receipt must not be able to authorize extra shared libraries.
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := entry.Name()
			if name == "licenses" && entry.IsDir() {
				continue
			}
			if runtime.GOOS == "linux" && (name == "lib" || name == "restore-tools") && entry.IsDir() {
				continue
			}
			if !entry.Type().IsRegular() || (name != "manifest.json" && name != ".sinapis-component.json" && manifest.Files[name] == "") {
				return errors.New("图形兼容引擎目录包含未验证的文件")
			}
		}
	}
	required := []string{"fastqvm.exe", "qemu-img.exe", "reims_vgpu_c.dll", "renderer-manifest.json", "vulkan-1.dll"}
	if runtime.GOOS == "linux" {
		required = []string{"fastqvm", "qemu-img", "lib/libreims_vgpu_c.so"}
	}
	for _, name := range required {
		if manifest.Files[name] == "" {
			return fmt.Errorf("完整引擎清单缺少 %s", name)
		}
	}
	for name, want := range manifest.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !filepath.IsLocal(name) || strings.ContainsAny(name, `\:` ) || (runtime.GOOS == "windows" && strings.Contains(name, "/")) || len(want) != sha256.Size*2 {
			return errors.New("引擎清单中的文件名或校验值无效")
		}
		info, err := root.Lstat(name)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("引擎文件缺失或无效：%s", name)
		}
		file, err := root.Open(name)
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(h, file)
		file.Close()
		if err != nil || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), want) {
			return fmt.Errorf("引擎文件校验失败：%s", name)
		}
	}
	return ctx.Err()
}
