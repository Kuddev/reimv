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
	if runtime.GOOS == "windows" && runtime.GOARCH == "amd64" {
		// brand.InitEnvironment normalizes the public REIMV_ alias before
		// starting the daemon, just as it does for native engine options.
		if dir := os.Getenv("SINAPIS_IOS_ENGINE_DIR"); dir != "" && spec.NativeGuestID() == vm.IOSARM64 && managedPhoneRuntime(root, spec.Runtime) {
			if err := usePhoneEngine(ctx, spec, dir); err != nil {
				return fmt.Errorf("REIMV_IOS_ENGINE_DIR 引擎校验失败，未切换或启动：%w", err)
			}
			return nil
		}
	}
	resolvePortablePhone(root, spec)
	return nil
}

// The user supplies a trusted, separately extracted full release. Check its
// manifest for completeness and integrity, not as proof of provenance.
func usePhoneEngine(ctx context.Context, spec *vm.Spec, dir string) error {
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
	if old.Schema != 1 || old.Platform != "windows-amd64" || old.Capabilities.Board != "vresearch101" {
		return errors.New("原引擎并非受支持的 Windows iOS 引擎")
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
	if err := verifyPhoneFiles(ctx, dir); err != nil {
		return err
	}
	spec.LegacyPhoneLayout = !old.Capabilities.VirtIOSound
	spec.RegisteredRuntime, spec.Runtime = spec.Runtime, dir
	return nil
}

func verifyPhoneFiles(ctx context.Context, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.Open("manifest.json")
	if err != nil {
		return err
	}
	defer f.Close()
	var manifest struct {
		Files map[string]string `json:"files"`
	}
	if err := json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&manifest); err != nil {
		return err
	}
	for _, name := range []string{"fastqvm.exe", "qemu-img.exe", "reims_vgpu_c.dll", "renderer-manifest.json", "vulkan-1.dll"} {
		if manifest.Files[name] == "" {
			return fmt.Errorf("完整引擎清单缺少 %s", name)
		}
	}
	for name, want := range manifest.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !filepath.IsLocal(name) || strings.ContainsAny(name, `\/:`) || len(want) != sha256.Size*2 {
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
