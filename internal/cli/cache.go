package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"

	"github.com/Kuddev/reimv/internal/nativeios"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func runCache(ctx context.Context, args []string, out, errOut io.Writer) error {
	if len(args) > 0 && args[0] == "prune-ios" {
		flags := flag.NewFlagSet("cache prune-ios", flag.ContinueOnError)
		flags.SetOutput(errOut)
		data := flags.String("data-dir", "", "已有 ReimV 数据目录的绝对路径")
		apply := flags.Bool("apply", false, "实际删除已完成任务中校验一致的安装缓存；默认只预览")
		if err := flags.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if flags.NArg() != 1 || *data == "" {
			return errors.New("用法：reimv cache prune-ios --data-dir DIR [--apply] TASK_ID")
		}
		report, err := nativeios.PrunePreparation(ctx, *data, flags.Arg(0), *apply)
		if err != nil && len(report.Files) == 0 {
			return err
		}
		return errors.Join(err, json.NewEncoder(out).Encode(report))
	}
	if len(args) == 0 || (args[0] != "list" && args[0] != "remove") {
		return errors.New("用法：reimv cache list|remove [--cache DIR] [SHA256]")
	}
	flags := flag.NewFlagSet("cache "+args[0], flag.ContinueOnError)
	flags.SetOutput(errOut)
	root := flags.String("cache", "", "下载缓存目录")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if args[0] == "list" && flags.NArg() != 0 || args[0] == "remove" && flags.NArg() != 1 {
		return errors.New("cache list 不接受位置参数；cache remove 需要一个 SHA256")
	}
	return apiRun(ctx, "", uiapi.Request{Action: "cache." + args[0], ID: flags.Arg(0), CacheDir: *root}, out, errOut)
}
