package cli

import (
	"context"
	"errors"
	"flag"
	"io"
	"path/filepath"

	"github.com/Kuddev/sinapis/internal/apiv1"
	"github.com/Kuddev/sinapis/internal/uiapi"
	"github.com/Kuddev/sinapis/internal/vm"
)

func runProvision(ctx context.Context, args []string, out, errOut io.Writer) error {
	f := flag.NewFlagSet("vm provision", flag.ContinueOnError)
	f.SetOutput(errOut)
	root := f.String("data-dir", "", "daemon 数据目录")
	inputs := f.String("inputs", "", "原生引擎与固件输入 JSON")
	template := f.String("template", "", "已停机的压缩模板目录，使用 clean 冷快照")
	runtimeDir := f.String("runtime", "", "模板使用的原生引擎目录")
	directory := f.String("directory", "", "新 VM bundle 的绝对路径")
	name := f.String("name", "iPhone 16", "设备名称")
	version := f.String("version", "", "与输入清单一致的 iOS 版本")
	model := f.String("model", "iPhone17,3", "iPhone ProductType")
	cpu := f.Int("cpus", 4, "客体 CPU 数")
	memory := f.Int("memory-gib", 4, "客体内存 GiB")
	disk := f.Int("disk-gib", 64, "稀疏客体磁盘容量 GiB")
	cid := f.Uint("cid", 3, "唯一的客体 vsock CID")
	noStart := f.Bool("no-start", false, "只连接已有 daemon")
	wait := f.Duration("wait", 0, "等待准备任务结束并输出分步计时，例如 4h")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 || *directory == "" || *version == "" || uint64(*cid) >= 1<<32 {
		return errors.New("vm provision 需要 --directory、--version 和有效 CID")
	}
	path, err := filepath.Abs(*directory)
	if err != nil {
		return err
	}
	inputPath := ""
	if *inputs != "" {
		inputPath, err = filepath.Abs(*inputs)
		if err != nil {
			return err
		}
	}
	request := uiapi.Request{Action: "provision", Engine: uiapi.NativeIOSEngine, System: "ios", Name: *name, Model: *model, Version: *version, Directory: path, Path: inputPath, GuestCID: uint32(*cid), Resources: uiapi.Resources{CPUs: *cpu, MemoryGiB: *memory, DiskGiB: *disk}}
	if *template != "" || *runtimeDir != "" {
		if *template == "" || *runtimeDir == "" || *inputs != "" {
			return errors.New("模板置备须同时指定 --template 和 --runtime，不可与 --inputs 并用")
		}
		request.Action = "provision.template"
		if request.Path, err = filepath.Abs(*template); err != nil {
			return err
		}
		if request.Runtime, err = filepath.Abs(*runtimeDir); err != nil {
			return err
		}
		base, err := vm.FindDiskBase(request.Path)
		if err != nil {
			return err
		}
		if base.Name != vm.PackedBase || base.VirtualBytes%(1<<30) != 0 {
			return errors.New("需要由 vm snapshot pack 生成、容量为整 GiB 的模板")
		}
		request.Resources.DiskGiB = int(base.VirtualBytes >> 30)
		f.Visit(func(option *flag.Flag) {
			if option.Name == "disk-gib" && *disk != request.Resources.DiskGiB {
				err = errors.New("不能通过 --disk-gib 改变模板容量")
			}
		})
		if err != nil {
			return err
		}
	}
	client := apiv1.NewClient(*root)
	client.NoStart = *noStart
	defer client.Close()
	if *wait != 0 {
		return waitPreparation(ctx, client, request, *wait, out, errOut)
	}
	return apiClientRun(ctx, client, request, out, errOut)
}
