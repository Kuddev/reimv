package nativeios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"github.com/Kuddev/reimv/internal/iosbuild"
	"howett.net/plist"
)

const (
	ios27Version = "27.0.1"
	ios27Build   = "24A446"

	ios27DyldDirInVolume = "/System/Library/Caches/com.apple.dyld"
	ios27MaxAppFiles     = 8192
	ios27MaxAppBytes     = 2 << 30
	ios27MaxSystemFiles  = 16384
	ios27MaxSystemBytes  = 16 << 30
)

func isSupportedAutoInstall(model, version string) bool {
	if model != "iPhone17,3" {
		return false
	}
	return version == "26.6.2" || version == ios27Version
}

func buildForNativeVersion(model, version string) (string, bool) {
	if model != "iPhone17,3" {
		return "", false
	}
	switch version {
	case "26.6.2":
		return "23G90", true
	case ios27Version:
		return ios27Build, true
	default:
		return "", false
	}
}

func isSupportedNativePayload(model, version, build string) bool {
	wantBuild, ok := buildForNativeVersion(model, version)
	return ok && build == wantBuild
}

// discoverCryptexMembersFromManifest extracts the Cryptex1,AppOS and
// Cryptex1,SystemOS archive paths from an iPhone BuildManifest.plist.
func discoverCryptexMembersFromManifest(manifestPath string) (appOSName, systemOSName string, err error) {
	data, err := readSmall(manifestPath, 16<<20)
	if err != nil {
		return "", "", err
	}
	var doc struct {
		BuildIdentities []struct {
			Manifest map[string]struct {
				Info struct {
					Path string `plist:"Path"`
				} `plist:"Info"`
			} `plist:"Manifest"`
		} `plist:"BuildIdentities"`
	}
	if _, err := plist.Unmarshal(data, &doc); err != nil {
		return "", "", fmt.Errorf("解析 iPhone BuildManifest.plist 失败：%w", err)
	}
	for _, identity := range doc.BuildIdentities {
		if appOSName == "" {
			if p := strings.TrimSpace(identity.Manifest["Cryptex1,AppOS"].Info.Path); p != "" {
				appOSName = p
			}
		}
		if systemOSName == "" {
			if p := strings.TrimSpace(identity.Manifest["Cryptex1,SystemOS"].Info.Path); p != "" {
				systemOSName = p
			}
		}
		if appOSName != "" && systemOSName != "" {
			break
		}
	}
	if appOSName == "" || systemOSName == "" {
		return "", "", errors.New("BuildManifest.plist 缺少 Cryptex1,AppOS 或 Cryptex1,SystemOS 条目")
	}
	for _, member := range []string{appOSName, systemOSName} {
		if strings.HasPrefix(member, "/") || strings.ContainsAny(member, "\\:\x00\r\n") || strings.Contains(member, "..") {
			return "", "", fmt.Errorf("BuildManifest.plist 中的 Cryptex 路径无效：%s", member)
		}
	}
	return appOSName, systemOSName, nil
}

// unpackAEAImageUnpinned decrypts an Apple AEA disk image with ipsw without a
// hard-coded output digest (used for dynamically verified iOS 27 builds).
func unpackAEAImageUnpinned(ctx context.Context, ipswPath, aeaPath, outDir, proxy string) (string, error) {
	if err := os.MkdirAll(outDir, 0700); err != nil {
		return "", err
	}
	expectedName := strings.TrimSuffix(filepath.Base(aeaPath), ".aea")
	if expectedName == filepath.Base(aeaPath) || expectedName == "" {
		return "", fmt.Errorf("无效的 AEA 文件名：%s", aeaPath)
	}
	expectedPath := filepath.Join(outDir, expectedName)
	if isRegularNonEmpty(expectedPath) {
		return expectedPath, nil
	}
	args := []string{"fw", "aea", "--output", outDir, aeaPath}
	cmd := exec.CommandContext(ctx, ipswPath, args...)
	hideProcessWindow(cmd)
	if proxy != "" {
		cmd.Env = append(os.Environ(), "HTTPS_PROXY="+proxy, "HTTP_PROXY="+proxy, "ALL_PROXY="+proxy)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("ipsw fw aea 失败：%w: %s", err, strings.TrimSpace(string(out)))
	}
	if !isRegularNonEmpty(expectedPath) {
		return "", fmt.Errorf("ipsw fw aea 未生成预期镜像：%s", expectedPath)
	}
	return expectedPath, nil
}

// patchSystemOSDyldForIOS27 extracts dyld_shared_cache chunks from the unpacked
// iOS 27 SystemOS APFS image, applies the 5 iOS 27 shared-cache boot/framebuffer
// patches via `sinapis-firmware patch-dyld --target-os 27.0.1`, and rewrites the
// corresponding manifest entries to point to the locally patched chunks.
func patchSystemOSDyldForIOS27(
	ctx context.Context,
	payloadDir, manifestPath, systemOSImage, apfsHelper, firmwareHelper, version string,
	progress func(string, int64, int64),
) (string, error) {
	var payload InstallPayload
	if err := readJSONLimit(manifestPath, &payload, 32<<20); err != nil {
		return "", err
	}
	dyldTargetPrefix := systemOSRoot + ios27DyldDirInVolume + "/"
	var indices []int
	for i, f := range payload.Files {
		if strings.HasPrefix(f.Target, dyldTargetPrefix) {
			indices = append(indices, i)
		}
	}
	if len(indices) == 0 {
		return "", errors.New("iOS 27 SystemOS 清单中未找到 dyld_shared_cache 条目")
	}
	stage, err := os.MkdirTemp(payloadDir, "dyld-patched-")
	if err != nil {
		return "", err
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(stage)
		}
	}()

	img, err := iosbuild.OpenAPFSImage(ctx, apfsHelper, systemOSImage, false)
	if err != nil {
		return "", fmt.Errorf("打开 SystemOS APFS 镜像失败：%w", err)
	}
	defer img.Close()

	progress("正在提取 iOS 27 dyld 共享缓存分片以应用启动补丁", 0, 0)
	for _, idx := range indices {
		f := payload.Files[idx]
		rel := strings.TrimPrefix(f.Target, dyldTargetPrefix)
		if rel == "" || strings.Contains(rel, "/") || strings.Contains(rel, "\\") || strings.Contains(rel, "..") {
			return "", fmt.Errorf("无效的 dyld 共享缓存文件名：%s", f.Target)
		}
		member := strings.TrimPrefix(f.Target, systemOSRoot)
		dst := filepath.Join(stage, rel)
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "", err
		}
		n, readErr := img.ReadFile(ctx, member, out, f.Bytes)
		readErr = errors.Join(readErr, out.Sync(), out.Close())
		if readErr != nil {
			return "", fmt.Errorf("提取 %s 失败：%w", rel, readErr)
		}
		if n != f.Bytes {
			return "", fmt.Errorf("提取 %s 长度不符：%d != %d", rel, n, f.Bytes)
		}
	}
	if err := img.Close(); err != nil {
		return "", err
	}

	progress("正在应用 iOS 27 dyld 共享缓存补丁（iomfb/maxslide/lsd/xpc-lwcr/lockdown）", 0, 0)
	err = iosbuild.RunDyldPatch(ctx, iosbuild.DyldPatchOptions{
		Helper:    firmwareHelper,
		Directory: stage,
		Version:   version,
	}, func(p iosbuild.FirmwareProgress) {
		if p.Log != "" {
			progress(p.Log, 0, 0)
		}
	})
	if err != nil {
		return "", fmt.Errorf("应用 iOS 27 dyld 共享缓存补丁失败：%w", err)
	}

	stageBase := filepath.Base(stage)
	for _, idx := range indices {
		f := &payload.Files[idx]
		rel := strings.TrimPrefix(f.Target, dyldTargetPrefix)
		patchedPath := filepath.Join(stage, rel)
		n, sum, err := digestRegularFile(ctx, patchedPath)
		if err != nil {
			return "", fmt.Errorf("校验修补后的 %s 失败：%w", rel, err)
		}
		f.Source = path.Join(stageBase, rel)
		f.APFSPath = ""
		f.ZstdBytes = 0
		f.Bytes = n
		f.SHA256 = sum
	}

	outManifest := filepath.Join(payloadDir, "02b-system-dyld.json")
	_ = os.Remove(outManifest)
	if err := publishBulkManifest(ctx, stage, outManifest, payload); err != nil {
		return "", err
	}
	published = true
	return outManifest, nil
}

func digestRegularFile(ctx context.Context, path string) (int64, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 256<<10)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return 0, "", err
		}
		n, err := f.Read(buf)
		if n > 0 {
			total += int64(n)
			_, _ = h.Write(buf[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, "", err
		}
	}
	return total, hex.EncodeToString(h.Sum(nil)), nil
}
