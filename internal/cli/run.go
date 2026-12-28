package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/Kuddev/reimv/internal/catalog"
	"github.com/Kuddev/reimv/internal/guest"
	"github.com/Kuddev/reimv/internal/ipa"
	"github.com/Kuddev/reimv/internal/uiapi"
)

const Help = `ReimV v0.1 开发预览

用法：
  reimv doctor
  reimv daemon [--data-dir DIR]
  reimv mcp [--data-dir DIR] [--no-start]
  reimv vm create --directory BUNDLE --runtime RUNTIME --name NAME [--cid 3]
  reimv vm provision [--inputs INPUTS.json] [--wait 4h] --directory NEW_BUNDLE --version VERSION
  reimv vm provision --template TEMPLATE --runtime ENGINE --directory NEW_BUNDLE --version VERSION --cid CID
  reimv vm provision --system macos-arm64 [--dry-run] (--ipsw FILE | --inputs BUNDLE.json) --runtime DIR --directory BUNDLE --version VERSION [--model VirtualMac2,1] [--wait 1m]
  reimv vm list [--data-dir DIR]
  reimv vm status|start|stop|pause|log [--data-dir DIR] VM_ID
  reimv vm resume [--unlock] [--data-dir DIR] [--no-start] VM_ID
  reimv vm guest health|version|resolution|shutdown [--data-dir DIR] [--timeout 2m] VM_ID
  reimv vm guest launch VM_ID APP_ID
  reimv vm guest screenshot [--max-dimension 4096] VM_ID NEW_FILE
  reimv vm guest upload VM_ID FILE EXCHANGE_PATH
  reimv vm guest download VM_ID EXCHANGE_PATH NEW_FILE
  reimv vm display-scale --scale 1|2|3 [--stop] [--directory BUNDLE | VM_ID]
  reimv vm display-stats [--data-dir DIR] [--seconds 30] VM_ID
  reimv vm snapshot create|list|restore|delete [--name NAME] [--directory BUNDLE | [--live] VM_ID]
  reimv vm snapshot pack|clone --directory BUNDLE --name NAME --target NEW_BUNDLE [--cid CID] [--compression zstd|zlib]
  reimv vm compact [--estimate] [--min-savings-bytes N] [--compression zstd|zlib|sparse] [--runtime DIR] (--directory BUNDLE | [--data-dir DIR] VM_ID)
  reimv task resume|retry [--wait 4h] [--data-dir DIR] TASK_ID
  reimv task pause|cancel [--data-dir DIR] TASK_ID
  reimv task attach-install [--data-dir DIR] --inputs INSTALL.json TASK_ID
  reimv recipe list
  reimv runtime fetch [--cache DIR] [--proxy URL] RECIPE
  reimv cache list|remove [--cache DIR] [SHA256]
  reimv cache prune-ios --data-dir DIR [--apply] TASK_ID
  reimv ipa inspect [--plan] [--ios-version VERSION] [--device-family 1|2] [--capability NAME=true|false] FILE.ipa
  reimv ipa prepare --output NEW.ipa [--signer RCODESIGN] [--strip-incompatible] [--strip-watch] [--require-bundle ID] [--ios-version V] [--capability NAME=true|false] FILE.ipa
  reimv ios fetch-cryptex --version 26.6.2 --directory DIR
  reimv ios images
  reimv ios download --version 27.2 [--directory DIR] [--data-dir DIR]
  reimv ios capture-originals --vm DIR --apfs-helper EXE --directory DIR
  reimv ios stage-graphics --image APFS --resources ZIP --apfs-helper EXE --directory DIR [--signer EXE] [--payload BASE.json]
  reimv ios stage-agent --resources ZIP --originals DIR --output NEW.json [--payload BASE.json] [--apfs-helper EXE]
  reimv ios extract-cryptex --kind app|system --image APFS --apfs-helper EXE --output BULK.json [--stream|--zstd] [--sha256 HEX] [--payload BASE.json] [--replace-link TARGET]
  reimv ios export-delta --base BASE.json --payload BULK.json --directory PARENT
  reimv ios apply-delta --base BASE.json --directory DELTA_DIR --sha256 HEX --output NEW.json
  reimv ios verify-artifacts --task-dir DIR --payload FILE --restore-directory DIR [--apfs-helper EXE]
  reimv ios prepare-guest --payload BULK.json --originals DIR --firmware-helper EXE --donor IM4P --output PAYLOAD.json [--apfs-helper EXE]
  reimv ios health [--endpoint vsock://3:1339] [--timeout 15s]
  reimv ios install [--endpoint ...] [--launch] [--timings] [--timeout 10m] FILE.ipa
  reimv ios launch [--endpoint ...] [--timings] [--timeout 5m] BUNDLE_ID
  reimv ios apps [--endpoint ...] [--filter running] [--limit 100] [--cursor ...]
  reimv ios foreground [--endpoint ...]
  reimv ios unlock [--endpoint ...] [--timeout 5m]
  reimv ios terminate [--endpoint ...] BUNDLE_ID
  reimv ios logs [--endpoint ...] [--process NAME] [--contains TEXT] [--seconds 10] [--max-lines 500]
  reimv ios crashes [--endpoint ...] [--bundle-id ID] [--limit 100] [--cursor ...]
  reimv ios crash [--endpoint ...] [--summary] GUEST_REPORT_PATH
  reimv ios crash --vm ID [--data-dir DIR] GUEST_REPORT_PATH
  reimv ios crash --file LOCAL_REPORT.ips
  reimv ios screenshot [--endpoint ...] --output FILE.jpg [--max-dimension 1920]
  reimv ios ui snapshot|query|click|fill|wait|assert [--endpoint ...] [--selector SEL]
  reimv ios bridge [--endpoint vsock://3:1339] [--listen 127.0.0.1:1339]

先启动已有的完整 iOS VM。标志放在 FILE / BUNDLE_ID 之前。
Linux 默认使用 vsock；其他平台需要显式配置本地代理转发。
`

func encode(out io.Writer, value any) error {
	e := json.NewEncoder(out)
	e.SetIndent("", "  ")
	return e.Encode(value)
}

func Run(ctx context.Context, args []string, out, errOut io.Writer) error {
	filtered := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == "--json" {
			ctx = context.WithValue(ctx, jsonKey{}, true)
		} else {
			filtered = append(filtered, arg)
		}
	}
	args = filtered
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		_, err := io.WriteString(out, Help)
		return err
	}
	if args[0] == "runtime" || args[0] == "recipe" {
		return runRuntime(ctx, args, out, errOut)
	}
	if args[0] == "daemon" {
		return runDaemon(ctx, args[1:], errOut)
	}
	if args[0] == "mcp" {
		return runMCP(ctx, args[1:], out, errOut)
	}
	if args[0] == "vm" {
		return runVM(ctx, args[1:], out, errOut)
	}
	if args[0] == "task" {
		return runTask(ctx, args[1:], out, errOut)
	}
	if args[0] == "cache" {
		return runCache(ctx, args[1:], out, errOut)
	}
	if len(args) == 1 && args[0] == "doctor" {
		return apiRun(ctx, "", uiapi.Request{Action: "doctor"}, out, errOut)
	}
	if len(args) >= 2 && args[0] == "ipa" && args[1] == "inspect" {
		if len(args) != 3 || len(args[2]) > 0 && args[2][0] == '-' {
			return runIPAPlan(ctx, args[2:], out, errOut)
		}
		path, err := filepath.Abs(args[2])
		if err != nil {
			return fmt.Errorf("解析 IPA 路径: %w", err)
		}
		return apiRun(ctx, "", uiapi.Request{Action: "ipa.inspect", Path: path}, out, errOut)
	}
	if len(args) >= 2 && args[0] == "ipa" && args[1] == "prepare" {
		return runIPAPrepare(ctx, args[2:], out, errOut)
	}
	if len(args) < 2 || args[0] != "ios" {
		return errors.New("未知命令；运行 reimv help 查看用法")
	}
	command := args[1]
	if command == "download" {
		flags := flag.NewFlagSet("ios download", flag.ContinueOnError)
		flags.SetOutput(errOut)
		version := flags.String("version", "", "iOS 正式版，例如 27.2")
		dir := flags.String("directory", "", "IPSW 保存目录，默认为数据目录下的 IPSW")
		root := flags.String("data-dir", "", "资料库与 daemon 数据目录")
		if err := flags.Parse(args[2:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if *version == "" || flags.NArg() != 0 {
			return errors.New("用法：reimv ios download --version 27.2 [--directory DIR]")
		}
		if *dir != "" {
			abs, err := filepath.Abs(*dir)
			if err != nil {
				return err
			}
			*dir = abs
		}
		images, err := catalog.RestoreImages()
		if err != nil {
			return err
		}
		for _, img := range images {
			if img.Version == *version {
				return apiRun(ctx, *root, uiapi.Request{Action: "ios.download", System: "ios", ID: img.Build, Version: img.Version, Directory: *dir}, out, errOut)
			}
		}
		return errors.New("未知的 iOS 版本，请用 reimv ios images 查看目录")
	}
	if command == "images" {
		if len(args) != 2 {
			return errors.New("用法：reimv ios images")
		}
		images, err := catalog.RestoreImages()
		if err != nil {
			return err
		}
		return encode(out, images)
	}
	if command == "verify-artifacts" {
		return runVerifyArtifacts(ctx, args[2:], out, errOut)
	}
	if command == "export-delta" || command == "apply-delta" {
		return runPayloadDelta(ctx, command, args[2:], out, errOut)
	}
	if command == "bridge" {
		return runBridge(ctx, args[2:], out, errOut)
	}
	if command == "ui" {
		return runIOSUI(ctx, args[2:], out, errOut)
	}
	if command == "prepare-guest" {
		return runPrepareGuest(ctx, args[2:], out, errOut)
	}
	if command == "capture-originals" {
		return runCaptureOriginals(ctx, args[2:], out, errOut)
	}
	if command == "stage-graphics" {
		return runStageGraphics(ctx, args[2:], out, errOut)
	}
	if command == "stage-agent" {
		return runStageAgent(ctx, args[2:], out, errOut)
	}
	if command == "fetch-cryptex" {
		return runFetchCryptex(ctx, args[2:], out, errOut)
	}
	if command == "extract-cryptex" {
		return runExtractCryptex(ctx, args[2:], out, errOut)
	}
	switch command {
	case "apps", "foreground", "terminate", "logs", "crashes", "crash", "screenshot", "unlock":
		return runDebug(ctx, command, args[2:], out, errOut)
	}
	if command != "health" && command != "install" && command != "launch" {
		return fmt.Errorf("未知 iOS 命令 %q", command)
	}
	flags := flag.NewFlagSet("ios "+command, flag.ContinueOnError)
	flags.SetOutput(errOut)
	endpoint := flags.String("endpoint", guest.DefaultEndpoint(), "vphoned vsock 或回环 HTTP 地址")
	defaultTimeout := 15 * time.Second
	if command == "install" {
		defaultTimeout = 10 * time.Minute
	}
	if command == "launch" {
		defaultTimeout = 5 * time.Minute
	}
	timeout := flags.Duration("timeout", defaultTimeout, "操作总超时")
	var launch, timings bool
	if command == "install" {
		flags.BoolVar(&launch, "launch", false, "安装成功后启动应用")
	}
	if command == "install" || command == "launch" {
		flags.BoolVar(&timings, "timings", false, "以 JSON Lines 向标准错误输出客户端观测的各阶段耗时和总耗时")
	}
	if err := flags.Parse(args[2:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *timeout <= 0 {
		return errors.New("timeout 必须大于 0")
	}
	if command == "health" && flags.NArg() != 0 {
		return errors.New("health 不接受位置参数")
	}
	if command != "health" && flags.NArg() != 1 {
		return fmt.Errorf("%s 需要一个 FILE.ipa 或 BUNDLE_ID 参数", command)
	}
	if command == "launch" && !ipa.ValidBundleID(flags.Arg(0)) {
		return errors.New("无效的 bundle ID")
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	action := map[string]string{"health": "guest.health", "install": "ipa.install", "launch": "app.launch"}[command]
	request := uiapi.Request{Action: action, Endpoint: *endpoint, ID: flags.Arg(0), Launch: launch}
	if command == "install" {
		path, err := filepath.Abs(flags.Arg(0))
		if err != nil {
			return fmt.Errorf("解析 IPA 路径: %w", err)
		}
		request.Path = path
	}
	if timings {
		return timedDeployment(ctx, request, out, errOut)
	}
	return apiRun(ctx, "", request, out, errOut)
}
