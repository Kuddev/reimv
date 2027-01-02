package nativeios

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Kuddev/reimv/internal/catalog"
	"github.com/Kuddev/reimv/internal/filelock"
	"github.com/Kuddev/reimv/internal/host"
	"github.com/Kuddev/reimv/internal/iosbuild"
	"github.com/Kuddev/reimv/internal/nativecomponents"
	"github.com/Kuddev/reimv/internal/provision"
	"github.com/Kuddev/reimv/internal/store"
)

const (
	vphoneReleaseURL = "https://github.com/Lakr233/vphone-cli/releases/download/2.17.1/VPhone-2.17.1.zip"

	cloudOS23E5207qAEAName   = "094-39278-029.dmg.aea"
	cloudOS23E5207qAEASize   = 754974720
	cloudOS23E5207qAEASHA256 = "963083e36f1064fa5a9fc132d7c57d7306a2f912d3b9d25621c60c78e246af69"
)

type autoInstallState struct {
	OriginalsDir     string `json:"originals_dir,omitempty"`
	SSHRestoreDir    string `json:"ssh_restore_dir,omitempty"`
	HostKeyFile      string `json:"host_key_file,omitempty"`
	PasswordFile     string `json:"password_file,omitempty"`
	AppOSImage       string `json:"app_os_image,omitempty"`
	SystemOSImage    string `json:"system_os_image,omitempty"`
	CloudOSImage     string `json:"cloud_os_image,omitempty"`
	AppManifest      string `json:"app_manifest,omitempty"`
	SystemManifest   string `json:"system_manifest,omitempty"`
	SignedGraphics   string `json:"signed_graphics,omitempty"`
	GraphicsManifest string `json:"graphics_manifest,omitempty"`
	AgentManifest    string `json:"agent_manifest,omitempty"`
	FinalManifest    string `json:"final_manifest,omitempty"`
}

// autoPrepareInstall runs the complete native zero-WSL guest preparation
// pipeline (SSH ramdisk, Cryptex extraction, graphics signing, agent staging,
// guest binary patching) and binds the resulting verified InstallInputs into
// the task workspace so Step 07 proceeds automatically without manual steps.
func (d Driver) autoPrepareInstall(ctx context.Context, r provision.Record, work string, bundle iosbuild.Bundle, inputs Inputs, progress func(string, int64, int64)) (Inputs, error) {
	targetBuild, ok := buildForNativeVersion(inputs.Model, inputs.Version)
	if !ok || !isSupportedAutoInstall(inputs.Model, inputs.Version) {
		return inputs, waiting("当前版本（%s / %s）尚未接入自动客体组件准备，请手动绑定 SSH 恢复树与 CFW 清单", inputs.Model, inputs.Version)
	}
	if inputs.RestoreHelper == "" {
		return inputs, waiting("缺少原生恢复工具（restore_helper），无法启动 SSH 恢复环境")
	}

	autoDir := filepath.Join(work, "auto-install")
	if err := os.MkdirAll(autoDir, 0700); err != nil {
		return inputs, err
	}
	statePath := filepath.Join(autoDir, "state.json")
	var state autoInstallState
	if err := readJSON(statePath, &state); err != nil && !errors.Is(err, os.ErrNotExist) {
		return inputs, err
	}
	saveState := func() error { return writeJSON(statePath, state) }

	// A completed agent manifest already includes the Cryptex and graphics
	// entries. In particular, retries of v0.1.4 must not require the original
	// downloads or deleted intermediate images. Final admission rechecks all
	// referenced sources and the independent recovery tree before binding.
	needFinal := !autoFinalReady(state.FinalManifest)
	needAgent := needFinal && !autoFileValid(state.AgentManifest)
	needGraphics := needAgent && !autoFileValid(state.GraphicsManifest)
	needSystem := needGraphics && !autoFileValid(state.SystemManifest)
	needSSH := !autoSSHReady(state)
	progress("正在检查原生宿主准备工具（无需 WSL）", 0, 0)
	tools := nativecomponents.GuestTools{APFSHelper: inputs.APFSHelper, FirmwareHelper: inputs.FirmwareHelper}
	if needGraphics || !isRegularNonEmpty(tools.APFSHelper) || ((needFinal || needSSH) && !isRegularNonEmpty(tools.FirmwareHelper)) {
		var err error
		tools, err = d.ensureGuestTools(ctx, inputs, progress)
		if err != nil {
			if strings.Contains(err.Error(), "当前平台尚无内置的") {
				return inputs, waiting("%s；也可通过 task attach-install 手动绑定", err.Error())
			}
			return inputs, err
		}
	}
	inputsPath := filepath.Join(work, "inputs.json")
	backupPath := filepath.Join(work, "inputs.before-guest-install.json")
	backupOnce := func() error {
		if _, err := os.Lstat(backupPath); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		original, err := readSmall(inputsPath, 1<<20)
		if err != nil {
			return err
		}
		return backupInstallInputs(backupPath, original)
	}
	if inputs.APFSHelper != tools.APFSHelper {
		if err := backupOnce(); err != nil {
			return inputs, err
		}
		inputs.APFSHelper = tools.APFSHelper
		if err := writeJSON(inputsPath, inputs); err != nil {
			return inputs, err
		}
	}

	// Stage 1: Fetch verified open-source upstream archives (VPhone 2.17.1 + ssh.tar.gz).
	var vphoneZip string
	if needAgent {
		progress("正在检查上游开源客体资源包（VPhone 2.17.1）", 0, 0)
		var err error
		vphoneZip, err = d.ensureVPhoneArchive(ctx, progress)
		if err != nil {
			return inputs, err
		}
	}

	// Stage 2: Build independent SSH recovery restore tree natively via sinapis-apfs + sinapis-firmware.
	stockRestoreDir := filepath.Join(work, "firmware", "iPhone_Restore")
	if needSSH {
		sshTarGz, err := d.ensureSSHTarArchive(ctx, progress)
		if err != nil {
			return inputs, err
		}
		sshOutDir := filepath.Join(autoDir, "ssh-restore")
		_ = os.RemoveAll(sshOutDir)
		hostKeyOut := filepath.Join(autoDir, "ramdisk_host_key.pub")
		passwordOut := filepath.Join(autoDir, "ramdisk_password.txt")
		progress("正在原生构建 SSH 恢复盘（无需 WSL）", 0, 0)
		res, err := iosbuild.BuildSSHRamdisk(ctx, iosbuild.SSHRamdiskOptions{
			StockRestoreDir: stockRestoreDir,
			OutputDir:       sshOutDir,
			SSHTarGz:        sshTarGz,
			APFSHelper:      tools.APFSHelper,
			FirmwareHelper:  tools.FirmwareHelper,
			HostKeyOut:      hostKeyOut,
			PasswordOut:     passwordOut,
		}, func(line string) {
			progress(line, 0, 0)
		})
		if err != nil {
			return inputs, fmt.Errorf("原生构建 SSH 恢复盘失败：%w", err)
		}
		state.SSHRestoreDir = res.RestoreDir
		state.HostKeyFile = res.HostKeyFile
		state.PasswordFile = res.PasswordFile
		if err := saveState(); err != nil {
			return inputs, err
		}
		progress(fmt.Sprintf("SSH 恢复盘构建完成（TrustCache +%d，主机密钥 %s）", res.TrustCacheAdded, res.HostKeySHA256), 0, 0)
	}

	// Stage 3: Capture stock System & Preboot originals from the restored Disk.img (read-only).
	if needFinal && !autoOriginalsReady(state.OriginalsDir) {
		progress("正在从已恢复磁盘只读提取系统与 Preboot 原件", 0, 0)
		captured, err := CaptureGuestOriginalsFor(ctx, bundle.Directory, autoDir, tools.APFSHelper, inputs.Version, targetBuild)
		if err != nil {
			err = fmt.Errorf("提取客体系统原件失败：%w", err)
			if ctx.Err() == nil {
				progress(err.Error(), 0, 0)
			}
			return inputs, err
		}
		state.OriginalsDir = captured.Originals
		if err := saveState(); err != nil {
			return inputs, err
		}
		progress(fmt.Sprintf("已提取客体系统原件（%d 字节）", captured.Bytes), captured.Bytes, captured.Bytes)
	}

	// Stage 4: Finish with the temporary cloudOS volume before unpacking the
	// much larger SystemOS volume. Only the pinned signed bundle needs to
	// survive until the two manifests are composed.
	payloadDir := filepath.Join(autoDir, "payload")
	if err := os.MkdirAll(payloadDir, 0700); err != nil {
		return inputs, err
	}
	if needFinal {
		if needGraphics && !signedGraphicsReady(ctx, payloadDir, state.SignedGraphics) {
			if err := ctx.Err(); err != nil {
				return inputs, err
			}
			if err := d.ensureCloudOSImage(ctx, work, autoDir, tools.IPSW, &state, saveState, progress); err != nil {
				return inputs, err
			}
			progress("正在提取并本地签名半虚拟化图形驱动", 0, 0)
			res, err := StageGraphics(ctx, GraphicsOptions{
				Image:     state.CloudOSImage,
				Helper:    tools.APFSHelper,
				Resources: vphoneZip,
				Directory: payloadDir,
				Signer:    tools.RCodesign,
			})
			if err != nil {
				return inputs, fmt.Errorf("准备图形驱动失败：%w", err)
			}
			if res.SignedBundle == "" {
				return inputs, errors.New("图形驱动未签名")
			}
			state.SignedGraphics = res.SignedBundle
			if err := saveState(); err != nil {
				return inputs, err
			}
			if state.CloudOSImage == filepath.Join(autoDir, "cloudos-os", graphics23E5207q().image.name) {
				_ = os.Remove(state.CloudOSImage)
			}
		}
		if needSystem {
			if inputs.Version == ios27Version {
				if err := d.ensureIOS27CryptexImages(ctx, work, autoDir, tools.IPSW, &state, saveState, progress); err != nil {
					return inputs, err
				}
			} else {
				if err := d.ensureCryptexImages(ctx, work, autoDir, tools.IPSW, &state, saveState, progress); err != nil {
					return inputs, err
				}
			}
		}

		// Stage 5: Compose bulk CFW manifest (AppOS -> SystemOS -> [iOS 27 dyld patch] -> Graphics -> Agent -> Guest patches).
		if needSystem && !autoFileValid(state.AppManifest) {
			progress("正在流式索引 Cryptex AppOS", 0, 0)
			out := filepath.Join(payloadDir, "01-app.json")
			_ = os.Remove(out)
			res, err := ExtractCryptex(ctx, CryptexExtractionOptions{
				Kind:        "app",
				Image:       state.AppOSImage,
				Helper:      tools.APFSHelper,
				Output:      out,
				Version:     inputs.Version,
				Build:       targetBuild,
				Stream:      true,
				ReplaceLink: "../../private/preboot/Cryptexes/App",
			})
			if err != nil {
				return inputs, fmt.Errorf("索引 AppOS 失败：%w", err)
			}
			state.AppManifest = res.Manifest
			if err := saveState(); err != nil {
				return inputs, err
			}
		}

		if needSystem {
			progress("正在流式索引 Cryptex SystemOS", 0, 0)
			out := filepath.Join(payloadDir, "02-system.json")
			_ = os.Remove(out)
			res, err := ExtractCryptex(ctx, CryptexExtractionOptions{
				Kind:         "system",
				Image:        state.SystemOSImage,
				Helper:       tools.APFSHelper,
				Output:       out,
				BaseManifest: state.AppManifest,
				Version:      inputs.Version,
				Build:        targetBuild,
				Stream:       true,
				ReplaceLink:  "../../private/preboot/Cryptexes/OS",
			})
			if err != nil {
				return inputs, fmt.Errorf("索引 SystemOS 失败：%w", err)
			}
			sysManifest := res.Manifest
			if inputs.Version == ios27Version {
				patched, err := patchSystemOSDyldForIOS27(ctx, payloadDir, sysManifest, state.SystemOSImage, tools.APFSHelper, tools.FirmwareHelper, inputs.Version, progress)
				if err != nil {
					return inputs, err
				}
				sysManifest = patched
			}
			state.SystemManifest = sysManifest
			if err := saveState(); err != nil {
				return inputs, err
			}
		}

		if needGraphics {
			out, err := composeGraphics(ctx, payloadDir, state.SystemManifest, state.SignedGraphics, tools.APFSHelper, signedGraphicsFiles())
			if err != nil {
				return inputs, fmt.Errorf("合并图形驱动清单失败：%w", err)
			}
			state.GraphicsManifest = out
			state.SignedGraphics = ""
			if err := saveState(); err != nil {
				return inputs, err
			}
		}

		if needAgent {
			progress("正在组装客体代理（vphoned）与音频驱动", 0, 0)
			out := filepath.Join(payloadDir, "04-agent.json")
			_ = os.Remove(out)
			res, err := StageAgent(ctx, AgentStageOptions{
				Resources:    vphoneZip,
				Originals:    state.OriginalsDir,
				BaseManifest: state.GraphicsManifest,
				Output:       out,
				APFSHelper:   tools.APFSHelper,
				CacheDir:     d.CacheDir,
				Proxy:        d.Proxy,
			})
			if err != nil {
				return inputs, fmt.Errorf("准备客体代理失败：%w", err)
			}
			state.AgentManifest = res.Manifest
			if err := saveState(); err != nil {
				return inputs, err
			}
		}

		progress("正在校验安装文件并准备 Preboot、launchd 与客体启动服务", 0, 0)
		donor := filepath.Join(stockRestoreDir, "Firmware", "all_flash", "DeviceTree.d47ap.im4p")
		finalOut := filepath.Join(payloadDir, "payload.json")
		_ = os.Remove(finalOut)
		res, err := PrepareGuest(ctx, GuestPreparationOptions{
			BaseManifest: state.AgentManifest,
			Originals:    state.OriginalsDir,
			Helper:       tools.FirmwareHelper,
			Donor:        donor,
			Output:       finalOut,
			APFSHelper:   tools.APFSHelper,
		}, func(p iosbuild.FirmwareProgress) {
			if p.Log != "" {
				progress(p.Log, 0, 0)
			}
		})
		if err != nil {
			return inputs, fmt.Errorf("修补客体启动文件失败：%w", err)
		}
		state.FinalManifest = res.Manifest
		if err := saveState(); err != nil {
			return inputs, err
		}
	}

	// Stage 6: Verify and pin the automatically prepared GuestInstall into work/inputs.json.
	progress("正在校验并固定自动生成的 SSH 恢复树与 CFW 清单", 0, 0)
	candidate := InstallInputs{
		RestoreDirectory: state.SSHRestoreDir,
		HostKeyFile:      state.HostKeyFile,
		PasswordFile:     state.PasswordFile,
		PayloadManifest:  state.FinalManifest,
	}
	inputs.GuestInstall = &candidate
	_, pin, _, _, err := inspectInstall(ctx, work, inputs)
	if err != nil {
		return inputs, fmt.Errorf("校验自动生成的安装清单失败：%w", err)
	}
	inputs.GuestInstallPin = &pin

	if err := backupOnce(); err != nil {
		return inputs, err
	}
	if err := writeJSON(inputsPath, inputs); err != nil {
		return inputs, err
	}
	progress("原生客体安装输入已自动就绪，进入组件安装", 0, 0)
	return inputs, nil
}

// Recheck the signed outputs on retry, not a potentially changed manifest.
func signedGraphicsReady(ctx context.Context, dir, bundle string) bool {
	if bundle == "" {
		return false
	}
	var payload InstallPayload
	return addGraphics(ctx, &payload, dir, bundle, "", signedGraphicsFiles()) == nil
}

// Rebuild the graphics entries from the pins, preserving AppOS -> SystemOS ->
// graphics order and checking all combined sources before publication.
func composeGraphics(ctx context.Context, dir, base, bundle, helper string, files []guestMember) (string, error) {
	payload, err := readBulkManifest(dir, base)
	if err != nil {
		return "", err
	}
	if err := addGraphics(ctx, &payload, dir, bundle, helper, files); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(dir, ".graphics-manifest-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	out := stage + ".json"
	if err := publishBulkManifest(ctx, stage, out, payload); err != nil {
		return "", err
	}
	return out, nil
}

func (d Driver) ensureGuestTools(ctx context.Context, inputs Inputs, progress func(string, int64, int64)) (nativecomponents.GuestTools, error) {
	var local nativecomponents.GuestTools
	if isRegularNonEmpty(inputs.FirmwareHelper) {
		local.FirmwareHelper = inputs.FirmwareHelper
	} else if env := strings.TrimSpace(os.Getenv("SINAPIS_FIRMWARE_HELPER")); isRegularNonEmpty(env) {
		local.FirmwareHelper = env
	}
	if isRegularNonEmpty(inputs.APFSHelper) {
		local.APFSHelper = inputs.APFSHelper
	} else if env := strings.TrimSpace(os.Getenv("SINAPIS_APFS_HELPER")); isRegularNonEmpty(env) {
		local.APFSHelper = env
	}
	if env := strings.TrimSpace(os.Getenv("SINAPIS_IPSW")); isRegularNonEmpty(env) {
		local.IPSW = env
	}
	if env := strings.TrimSpace(os.Getenv("SINAPIS_RCODESIGN")); isRegularNonEmpty(env) {
		local.RCodesign = env
	}
	if local.FirmwareHelper != "" && local.APFSHelper != "" && local.IPSW != "" && local.RCodesign != "" {
		return local, nil
	}
	cache, err := d.downloadCache()
	if err != nil {
		return nativecomponents.GuestTools{}, err
	}
	defer cache.Close()
	installer := nativecomponents.Installer{Root: filepath.Join(d.Root, "engines", "components"), Cache: cache}
	return installer.EnsureGuestTools(ctx, runtime.GOOS, runtime.GOARCH, local, func(update store.Progress) {
		label := "下载宿主工具"
		switch update.Stage {
		case "verify":
			label = "校验宿主工具"
		case "install":
			label = "安装宿主工具"
		case "installed":
			label = "宿主工具已就绪"
		}
		progress(label+" · "+update.ID, update.Bytes, update.Total)
	})
}

func (d Driver) ensureVPhoneArchive(ctx context.Context, progress func(string, int64, int64)) (string, error) {
	want := vphoneArchive()
	if env := strings.TrimSpace(os.Getenv("SINAPIS_IOS_VPHONE_ZIP")); env != "" {
		if err := want.verify(ctx, env); err != nil {
			return "", fmt.Errorf("REIMV_IOS_VPHONE_ZIP 校验失败：%w", err)
		}
		return env, nil
	}
	cache, err := d.downloadCache()
	if err != nil {
		return "", err
	}
	defer cache.Close()
	res, err := cache.Fetch(ctx, store.Artifact{
		ID:      "vphone-2.17.1-resources",
		Name:    want.name,
		Version: "2.17.1",
		URLs:    []string{vphoneReleaseURL},
		Size:    want.size,
		SHA256:  want.sum,
	}, func(p store.Progress) {
		progress("下载客体资源包 · "+want.name, p.Bytes, p.Total)
	})
	if err != nil {
		return "", fmt.Errorf("下载 %s 失败（可通过 REIMV_IOS_VPHONE_ZIP 指定离线文件）：%w", want.name, err)
	}
	return res.Path, nil
}

func (d Driver) ensureSSHTarArchive(ctx context.Context, progress func(string, int64, int64)) (string, error) {
	if env := strings.TrimSpace(os.Getenv("SINAPIS_IOS_SSH_TAR")); env != "" {
		n, sum, err := digestFile(ctx, env)
		if err != nil || n != iosbuild.SSHRamdiskTarSize || sum != iosbuild.SSHRamdiskTarSHA256 {
			return "", fmt.Errorf("REIMV_IOS_SSH_TAR 校验失败：%s", env)
		}
		return env, nil
	}
	cache, err := d.downloadCache()
	if err != nil {
		return "", err
	}
	defer cache.Close()
	res, err := cache.Fetch(ctx, store.Artifact{
		ID:      "sshrd-ssh-tar-9f9551a",
		Name:    "ssh.tar.gz",
		Version: "9f9551a",
		URLs:    []string{iosbuild.SSHRamdiskTarURL},
		Size:    iosbuild.SSHRamdiskTarSize,
		SHA256:  iosbuild.SSHRamdiskTarSHA256,
	}, func(p store.Progress) {
		progress("下载 SSH 恢复工具 · ssh.tar.gz", p.Bytes, p.Total)
	})
	if err != nil {
		return "", fmt.Errorf("下载 ssh.tar.gz 失败（可通过 REIMV_IOS_SSH_TAR 指定离线文件）：%w", err)
	}
	return res.Path, nil
}

func (d Driver) ensureIOS27CryptexImages(ctx context.Context, work, autoDir, ipswPath string, state *autoInstallState, save func() error, progress func(string, int64, int64)) error {
	restore := filepath.Join(work, "firmware", "iPhone_Restore")
	manifestPath := filepath.Join(restore, "iPhone-BuildManifest.plist")
	appName, sysAEAName, err := discoverCryptexMembersFromManifest(manifestPath)
	if err != nil {
		return fmt.Errorf("解析 iOS 27 Cryptex 清单失败：%w", err)
	}
	extractDir := filepath.Join(autoDir, "cryptex-src")
	sysOutDir := filepath.Join(autoDir, "system-os")
	expectedSysDMG := filepath.Join(sysOutDir, strings.TrimSuffix(filepath.Base(sysAEAName), ".aea"))

	if !isRegularNonEmpty(state.AppOSImage) {
		for _, candidate := range []string{filepath.Join(restore, filepath.FromSlash(appName)), filepath.Join(extractDir, filepath.FromSlash(appName))} {
			if isRegularNonEmpty(candidate) {
				state.AppOSImage = candidate
				break
			}
		}
	}
	if !isRegularNonEmpty(state.SystemOSImage) {
		for _, candidate := range []string{expectedSysDMG, strings.TrimSpace(os.Getenv("SINAPIS_IOS_SYSTEMOS_DMG"))} {
			if isRegularNonEmpty(candidate) {
				state.SystemOSImage = candidate
				break
			}
		}
	}
	needApp := !isRegularNonEmpty(state.AppOSImage)
	needSystem := !isRegularNonEmpty(state.SystemOSImage)
	if !needApp && !needSystem {
		return save()
	}

	var systemAEA string
	if needSystem {
		for _, candidate := range []string{filepath.Join(restore, filepath.FromSlash(sysAEAName)), filepath.Join(extractDir, filepath.FromSlash(sysAEAName))} {
			if isRegularNonEmpty(candidate) {
				systemAEA = candidate
				break
			}
		}
	}
	ipswArchive := filepath.Join(work, "downloads", "iphone.ipsw")
	if (needApp || (needSystem && systemAEA == "")) && isRegularNonEmpty(ipswArchive) {
		progress("正在从已下载的 iOS 27 IPSW 提取 Cryptex 组件", 0, 0)
		if needApp {
			dst := filepath.Join(extractDir, filepath.FromSlash(appName))
			if err := extractZIPMemberUnpinned(ctx, ipswArchive, appName, dst); err == nil {
				state.AppOSImage = dst
				needApp = false
			}
		}
		if needSystem && systemAEA == "" {
			dst := filepath.Join(extractDir, filepath.FromSlash(sysAEAName))
			if err := extractZIPMemberUnpinned(ctx, ipswArchive, sysAEAName, dst); err == nil {
				systemAEA = dst
			}
		}
	}
	if needApp || (needSystem && systemAEA == "") {
		progress("正在从 Apple 官方 iOS 27 固件按需拉取 Cryptex 组件", 0, 0)
		v, err := catalog.Resolve("ios", "linux", "amd64", "iPhone17,3", ios27Version)
		if err != nil || v.URL == "" {
			return errors.New("内置固件目录缺少 iOS 27.0.1 下载地址")
		}
		cache, err := d.downloadCache()
		if err != nil {
			return err
		}
		defer cache.Close()
		if d.HTTPClient != nil {
			client := *d.HTTPClient
			cache.Client = &client
		}
		cache.Client.CheckRedirect = appleRedirect
		z, err := iosbuild.OpenRemoteZIP(ctx, cache.Client, v.URL)
		if err != nil {
			return fmt.Errorf("打开远端 iOS 27 固件失败：%w", err)
		}
		if err := os.MkdirAll(extractDir, 0700); err != nil {
			return err
		}
		want := map[string]bool{}
		if needApp {
			want[appName] = true
		}
		if needSystem && systemAEA == "" {
			want[sysAEAName] = true
		}
		files, err := z.ExtractSelected(ctx, extractDir, func(name string) bool { return want[name] }, iosbuild.RemoteExtractOptions{
			ResumeDir:   filepath.Join(autoDir, "cryptex27.ranges"),
			Concurrency: 2,
			Progress:    progress,
			CheckSpace:  func(n uint64) error { return host.RequireDiskBytes(extractDir, n+(16<<20)) },
		})
		if err != nil {
			return fmt.Errorf("拉取 iOS 27 Cryptex 组件失败：%w", err)
		}
		for _, f := range files {
			if f.Name == appName {
				state.AppOSImage = f.Path
			}
			if f.Name == sysAEAName {
				systemAEA = f.Path
			}
		}
	}
	if !isRegularNonEmpty(state.AppOSImage) {
		return errors.New("未能获取 iOS 27 AppOS Cryptex 镜像")
	}
	if needSystem {
		if !isRegularNonEmpty(systemAEA) {
			return errors.New("未能获取 iOS 27 SystemOS AEA 镜像")
		}
		progress("正在使用原生 ipsw 解密并解包 iOS 27 SystemOS（.dmg.aea）", 0, 0)
		unpacked, err := unpackAEAImageUnpinned(ctx, ipswPath, systemAEA, sysOutDir, d.Proxy)
		if err != nil {
			return fmt.Errorf("解包 iOS 27 SystemOS AEA 失败：%w", err)
		}
		state.SystemOSImage = unpacked
		if systemAEA == filepath.Join(extractDir, filepath.FromSlash(sysAEAName)) {
			_ = os.Remove(systemAEA)
		}
	}
	return save()
}

func extractZIPMemberUnpinned(ctx context.Context, archive, member, dst string) error {
	if isRegularNonEmpty(dst) {
		return nil
	}
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name != member {
			continue
		}
		if !f.Mode().IsRegular() || f.UncompressedSize64 == 0 {
			return fmt.Errorf("归档成员 %s 无效", member)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		tmp, err := os.CreateTemp(filepath.Dir(dst), ".zip-extract-")
		if err != nil {
			rc.Close()
			return err
		}
		tmpName := tmp.Name()
		defer os.Remove(tmpName)
		_, copyErr := io.Copy(tmp, rc)
		closeErr := errors.Join(copyErr, tmp.Sync(), tmp.Close(), rc.Close())
		if closeErr != nil {
			return closeErr
		}
		return replace(tmpName, dst)
	}
	return os.ErrNotExist
}

func (d Driver) ensureCryptexImages(ctx context.Context, work, autoDir, ipswPath string, state *autoInstallState, save func() error, progress func(string, int64, int64)) error {
	pins := cryptex23G90()
	restore := filepath.Join(work, "firmware", "iPhone_Restore")
	extractDir := filepath.Join(autoDir, "cryptex-src")
	cryptexDir := filepath.Join(autoDir, "cryptex-fetch")
	app := firstPinnedFile(ctx, pins.AppOS.Bytes, pins.AppOS.SHA256, state.AppOSImage,
		filepath.Join(restore, pins.AppOS.Name), filepath.Join(extractDir, pins.AppOS.Name))
	system := firstPinnedFile(ctx, 5253365760, systemOS23G90SHA256, state.SystemOSImage,
		filepath.Join(autoDir, "system-os", "094-95368-092.dmg"), strings.TrimSpace(os.Getenv("SINAPIS_IOS_SYSTEMOS_DMG")))
	if err := ctx.Err(); err != nil {
		return err
	}
	if app != "" && app != state.AppOSImage || system != "" && system != state.SystemOSImage {
		if app != "" {
			state.AppOSImage = app
		}
		if system != "" {
			state.SystemOSImage = system
		}
		if err := save(); err != nil {
			return err
		}
	}
	needApp, needSystem := app == "", system == ""
	if !needApp && !needSystem {
		return nil
	}

	// A prior unpack may have failed after extracting the pinned member.
	// Reuse it even when the original IPSW is no longer available.
	var systemAEA string
	if needSystem {
		systemAEA = firstPinnedFile(ctx, pins.SystemOS.Bytes, pins.SystemOS.SHA256,
			filepath.Join(restore, pins.SystemOS.Name), filepath.Join(extractDir, pins.SystemOS.Name))
	}
	if needApp || (needSystem && systemAEA == "") {
		ipswArchive := filepath.Join(work, "downloads", "iphone.ipsw")
		if isRegularNonEmpty(ipswArchive) {
			progress("正在从已下载的 iOS IPSW 提取 Cryptex 组件", 0, 0)
			if needApp {
				dst := filepath.Join(extractDir, pins.AppOS.Name)
				if err := extractZIPMemberVerified(ctx, ipswArchive, pins.AppOS.Name, dst, pins.AppOS.Bytes, pins.AppOS.SHA256); err == nil {
					state.AppOSImage = dst
					needApp = false
				}
			}
			if needSystem && systemAEA == "" {
				dst := filepath.Join(extractDir, pins.SystemOS.Name)
				if err := extractZIPMemberVerified(ctx, ipswArchive, pins.SystemOS.Name, dst, pins.SystemOS.Bytes, pins.SystemOS.SHA256); err == nil {
					systemAEA = dst
				}
			}
		}
	}
	if needApp || (needSystem && systemAEA == "") {
		progress("正在从 Apple 官方固件按需拉取 Cryptex 组件", 0, 0)
		fetched, err := d.fetchCryptexWithClient(ctx, cryptexDir, progress)
		if err != nil {
			return fmt.Errorf("拉取 Apple Cryptex 组件失败：%w", err)
		}
		if needApp {
			state.AppOSImage = fetched.AppOS.Path
		}
		if needSystem && systemAEA == "" {
			systemAEA = fetched.SystemOS.Path
		}
		if err := save(); err != nil {
			return err
		}
	}

	if needSystem {
		outDir := filepath.Join(autoDir, "system-os")
		progress("正在使用原生 ipsw 解密并解包 SystemOS（.dmg.aea）", 0, 0)
		unpacked, err := unpackAEAImage(ctx, ipswPath, systemAEA, outDir, "094-95368-092.dmg", 5253365760, systemOS23G90SHA256, d.Proxy)
		if err != nil {
			return fmt.Errorf("解包 SystemOS AEA 失败：%w", err)
		}
		state.SystemOSImage = unpacked
		if err := save(); err != nil {
			return err
		}
		// Reclaim 2 GiB temporary AEA if it was staged inside autoDir.
		if systemAEA == filepath.Join(extractDir, pins.SystemOS.Name) || systemAEA == filepath.Join(cryptexDir, pins.SystemOS.Name) {
			_ = os.Remove(systemAEA)
		}
	}
	return nil
}

func (d Driver) ensureCloudOSImage(ctx context.Context, work, autoDir, ipswPath string, state *autoInstallState, save func() error, progress func(string, int64, int64)) error {
	want := graphics23E5207q().image
	raw := firstPinnedFile(ctx, want.size, want.sum, state.CloudOSImage,
		filepath.Join(autoDir, "cloudos-os", want.name), strings.TrimSpace(os.Getenv("SINAPIS_IOS_CLOUDOS_DMG")))
	if raw != "" {
		if raw == state.CloudOSImage {
			return nil
		}
		state.CloudOSImage = raw
		return save()
	}

	aeaDir := filepath.Join(autoDir, "cloudos-aea")
	staged := filepath.Join(aeaDir, cloudOS23E5207qAEAName)
	// Full or adopted CloudOS trees may already contain this volume. The
	// normal selective extraction omits it; never retire a donor-tree file.
	aeaPath := firstPinnedFile(ctx, cloudOS23E5207qAEASize, cloudOS23E5207qAEASHA256,
		staged, filepath.Join(work, "firmware", "CloudOS", cloudOS23E5207qAEAName))
	if aeaPath == "" {
		aeaPath = staged
		cloudArchive := filepath.Join(work, "downloads", "cloudos.ipsw")
		extracted := false
		if isRegularNonEmpty(cloudArchive) {
			progress("正在从已下载的 cloudOS 固件提取图形卷（.dmg.aea）", 0, 0)
			if err := extractZIPMemberVerified(ctx, cloudArchive, cloudOS23E5207qAEAName, aeaPath, cloudOS23E5207qAEASize, cloudOS23E5207qAEASHA256); err == nil {
				extracted = true
			}
		}
		if !extracted {
			progress("正在从 Apple 官方 cloudOS 固件按需拉取图形卷（.dmg.aea）", 0, 0)
			if err := d.fetchCloudOSAEA(ctx, aeaDir, aeaPath, progress); err != nil {
				return fmt.Errorf("拉取 cloudOS 图形卷失败：%w", err)
			}
		}
	}

	outDir := filepath.Join(autoDir, "cloudos-os")
	progress("正在使用原生 ipsw 解密并解包 cloudOS 图形卷（.dmg.aea）", 0, 0)
	unpacked, err := unpackAEAImage(ctx, ipswPath, aeaPath, outDir, want.name, want.size, want.sum, d.Proxy)
	if err != nil {
		return fmt.Errorf("解包 cloudOS AEA 失败：%w", err)
	}
	state.CloudOSImage = unpacked
	if err := save(); err != nil {
		return err
	}
	if aeaPath == staged {
		_ = os.Remove(staged)
	}
	return nil
}

func (d Driver) fetchCryptexWithClient(ctx context.Context, directory string, progress func(string, int64, int64)) (CryptexInputs, error) {
	want := cryptex23G90()
	v, err := catalog.Resolve("ios", "linux", "amd64", want.Model, want.Version)
	if err != nil || v.Build != want.Build {
		return CryptexInputs{}, errors.New("内置固件与 Cryptex 版本不一致")
	}
	cache, err := d.downloadCache()
	if err != nil {
		return CryptexInputs{}, err
	}
	defer cache.Close()
	if d.HTTPClient != nil {
		client := *d.HTTPClient
		cache.Client = &client
	}
	cache.Client.CheckRedirect = appleRedirect
	return want.fetch(ctx, cache.Client, v.URL, filepath.Clean(directory), progress)
}

func (d Driver) fetchCloudOSAEA(ctx context.Context, dir, aeaPath string, progress func(string, int64, int64)) error {
	v, err := catalog.Resolve("ios", "linux", "amd64", "iPhone17,3", "26.6.2")
	if err != nil || v.PCC.URL == "" {
		return errors.New("内置固件缺少 cloudOS 26.4 下载地址")
	}
	cache, err := d.downloadCache()
	if err != nil {
		return err
	}
	defer cache.Close()
	if d.HTTPClient != nil {
		client := *d.HTTPClient
		cache.Client = &client
	}
	cache.Client.CheckRedirect = appleRedirect
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock, err := filelock.Acquire(aeaPath + ".lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	if verifyPinnedFile(ctx, aeaPath, cloudOS23E5207qAEASize, cloudOS23E5207qAEASHA256) {
		return nil
	}
	z, err := iosbuild.OpenRemoteZIP(ctx, cache.Client, v.PCC.URL)
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(dir, ".cloudos-aea-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	files, err := z.ExtractSelected(ctx, stage, func(name string) bool { return name == cloudOS23E5207qAEAName }, iosbuild.RemoteExtractOptions{
		ResumeDir:   aeaPath + ".ranges",
		Concurrency: 2,
		Progress:    progress,
		CheckSpace:  func(n uint64) error { return host.RequireDiskBytes(stage, n+(16<<20)) },
	})
	if err != nil {
		return err
	}
	if len(files) != 1 || files[0].Bytes != cloudOS23E5207qAEASize || files[0].SHA256 != cloudOS23E5207qAEASHA256 {
		return errors.New("下载的 cloudOS AEA 大小或摘要不符")
	}
	if err := replace(files[0].Path, aeaPath); err != nil {
		return err
	}
	_ = os.Remove(aeaPath + ".ranges")
	return nil
}

func unpackAEAImage(ctx context.Context, ipswPath, aeaPath, outDir, wantName string, wantSize int64, wantSHA256, proxy string) (string, error) {
	finalPath := filepath.Join(outDir, wantName)
	if verifyPinnedFile(ctx, finalPath, wantSize, wantSHA256) {
		return finalPath, nil
	}
	if err := os.MkdirAll(outDir, 0700); err != nil {
		return "", err
	}
	if err := host.RequireDiskBytes(outDir, uint64(wantSize)+(32<<20)); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(outDir, ".aea-unpack-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)

	args := []string{"fw", "aea", "--output", stage}
	if proxy != "" {
		args = append(args, "--proxy", proxy)
	}
	args = append(args, aeaPath)
	cmd := exec.CommandContext(ctx, ipswPath, args...)
	hideProcessWindow(cmd)
	cmd.Dir = stage
	ipswHome := filepath.Join(stage, "home")
	_ = os.MkdirAll(ipswHome, 0700)
	env := append([]string{}, os.Environ()...)
	env = append(env,
		"HOME="+ipswHome,
		"USERPROFILE="+ipswHome,
		"XDG_CONFIG_HOME="+ipswHome,
		"APPDATA="+ipswHome,
		"TEMP="+stage,
		"TMP="+stage,
		"TMPDIR="+stage,
	)
	cmd.Env = env
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return "", fmt.Errorf("ipsw fw aea: %w: %s", err, msg)
		}
		return "", fmt.Errorf("ipsw fw aea: %w", err)
	}
	candidate := filepath.Join(stage, wantName)
	if !verifyPinnedFile(ctx, candidate, wantSize, wantSHA256) {
		return "", fmt.Errorf("解包产物 %s 校验失败（期望 %d 字节 / %s）", wantName, wantSize, wantSHA256)
	}
	if err := replace(candidate, finalPath); err != nil {
		return "", err
	}
	return finalPath, nil
}

func extractZIPMemberVerified(ctx context.Context, archive, member, dst string, wantSize int64, wantSHA256 string) error {
	if verifyPinnedFile(ctx, dst, wantSize, wantSHA256) {
		return nil
	}
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name != member {
			continue
		}
		if !f.Mode().IsRegular() || f.UncompressedSize64 != uint64(wantSize) {
			return fmt.Errorf("归档成员 %s 长度不符", member)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		tmp, err := os.CreateTemp(filepath.Dir(dst), ".zip-extract-")
		if err != nil {
			rc.Close()
			return err
		}
		tmpName := tmp.Name()
		defer os.Remove(tmpName)
		_, copyErr := io.Copy(tmp, io.LimitReader(rc, wantSize+1))
		closeErr := errors.Join(copyErr, tmp.Sync(), tmp.Close(), rc.Close())
		if closeErr != nil {
			return closeErr
		}
		if !verifyPinnedFile(ctx, tmpName, wantSize, wantSHA256) {
			return fmt.Errorf("提取成员 %s 摘要不符", member)
		}
		return replace(tmpName, dst)
	}
	return os.ErrNotExist
}

// A saved checkpoint often names the default output. Hash each candidate at
// most once per lookup; consumers still verify independently at admission.
func firstPinnedFile(ctx context.Context, size int64, sum string, paths ...string) string {
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		if verifyPinnedFile(ctx, path, size, sum) {
			return path
		}
	}
	return ""
}

func verifyPinnedFile(ctx context.Context, filename string, wantSize int64, wantSHA256 string) bool {
	if filename == "" {
		return false
	}
	info, err := os.Lstat(filename)
	if err != nil || !info.Mode().IsRegular() || info.Size() != wantSize {
		return false
	}
	n, sum, err := digestFile(ctx, filename)
	return err == nil && n == wantSize && strings.EqualFold(sum, wantSHA256)
}

func isRegularNonEmpty(filename string) bool {
	if filename == "" {
		return false
	}
	info, err := os.Stat(filename)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func autoSSHReady(s autoInstallState) bool {
	return s.SSHRestoreDir != "" && isRegularNonEmpty(filepath.Join(s.SSHRestoreDir, "BuildManifest.plist")) &&
		isRegularNonEmpty(s.HostKeyFile) && isRegularNonEmpty(s.PasswordFile)
}

func autoOriginalsReady(dir string) bool {
	return dir != "" && isRegularNonEmpty(filepath.Join(dir, "capture.json")) &&
		isRegularNonEmpty(filepath.Join(dir, "mnt1", "sbin", "launchd"))
}

func autoFileValid(filename string) bool {
	return isRegularNonEmpty(filename)
}

func autoFinalReady(manifest string) bool {
	return isRegularNonEmpty(manifest)
}
