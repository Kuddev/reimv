package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/Kuddev/sinapis/internal/ipa"
)

func runIPAPrepare(ctx context.Context, args []string, out, errOut io.Writer) error {
	f := flag.NewFlagSet("ipa prepare", flag.ContinueOnError)
	f.SetOutput(errOut)
	var opts ipa.Options
	output := f.String("output", "", "新的 IPA 路径")
	f.StringVar(&opts.Signer, "signer", "", "本地 rcodesign 0.29.0 绝对路径，按组件依赖顺序进行 ad-hoc 签名")
	f.BoolVar(&opts.StripIncompatible, "strip-incompatible", false, "移除与目标设备不兼容的应用扩展")
	f.Func("require-bundle", "必须保留的嵌套组件标识，可重复指定", func(id string) error {
		if !ipa.ValidBundleID(id) {
			return errors.New("必需组件标识无效")
		}
		opts.RequiredBundles = append(opts.RequiredBundles, id)
		return nil
	})
	f.BoolVar(&opts.StripWatch, "strip-watch", false, "移除配套的 Watch 应用")
	f.StringVar(&opts.Device.Version, "ios-version", "", "目标 iOS 版本")
	opts.Device.Capabilities = make(map[string]bool)
	f.Func("capability", "设备能力 NAME=true 或 NAME=false，可重复指定", func(pair string) error {
		key, value, _ := strings.Cut(pair, "=")
		if key == "" || strings.ContainsAny(key, " \t\r\n") || (value != "true" && value != "false") {
			return errors.New("需要 NAME=true 或 NAME=false")
		}
		if _, exists := opts.Device.Capabilities[key]; exists {
			return fmt.Errorf("设备能力 %q 重复", key)
		}
		opts.Device.Capabilities[key] = value == "true"
		return nil
	})
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 1 {
		return errors.New("ipa prepare 需要一个源 IPA 文件")
	}
	result, err := ipa.Prepare(ctx, f.Arg(0), *output, opts)
	if err != nil {
		return err
	}
	if result.RequiresResigning {
		fmt.Fprintln(errOut, "新归档需要重新签名后安装，源文件已保留。")
	}
	return encode(out, result)
}
