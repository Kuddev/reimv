package app

import (
	"errors"
	"fmt"
	"path/filepath"

	native "github.com/Kuddev/mujica-ui/app"
	"github.com/Kuddev/mujica-ui/icons/lucide"
	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

type imageTransfer struct {
	op                        uint64
	dir, stage, path, failure string
	bytes, total              int64
	pausing                   bool
}

func (m *Model) startImageDownload(img uiapi.RestoreImage) {
	x := &m.form.image
	if x.op != 0 || !m.form.Open || m.backend == nil || m.form.Version != "ipsw:"+img.Build {
		return
	}
	m.runBackground(uiapi.Request{Action: "ios.download", System: "ios", ID: img.Build, Version: img.Version, Directory: x.dir})
	*x = imageTransfer{op: m.backgroundID, dir: x.dir, stage: "正在获取下载大小…"}
}

func (m *Model) pauseImageDownload() {
	x := &m.form.image
	if op := m.bgOps[x.op]; op != nil && op.action == "ios.download" {
		x.pausing = true
		op.cancel()
	}
}

func (m *Model) imageProgress(id uint64, e uiapi.Event) {
	x := &m.form.image
	if id != x.op || id == 0 {
		return
	}
	if e.Total > 0 {
		x.bytes, x.total = e.Bytes, e.Total
	}
	if !e.Finished {
		x.stage = e.Stage
		return
	}
	x.op = 0
	switch {
	case e.Err == nil && e.Detail != "":
		x.stage, x.path = "镜像已保存", e.Detail
	case x.pausing:
		x.stage = "下载已暂停"
	case e.Err != nil:
		x.failure = e.Err.Error()
	default:
		x.failure = m.tr("操作未完成")
	}
	x.pausing = false
}

func (m *Model) imageAction(c ui.C, img uiapi.RestoreImage) {
	x := &m.form.image
	if x.op != 0 {
		if ui.Button(c, m.tr("暂停下载")).Outline().Disabled(x.pausing).Clicked() {
			c.After(m.pauseImageDownload)
		}
		return
	}
	label := "从 Apple 下载 IPSW"
	switch {
	case x.path != "":
		if ui.Button(c, m.tr("关闭")).Solid().Clicked() {
			c.After(m.closeWizard)
		}
		return
	case x.failure != "":
		label = "重试"
	case x.stage == "下载已暂停":
		label = "继续下载"
	}
	if ui.Button(c, m.tr(label)).Icon(lucide.Download).Solid().Clicked() {
		c.After(func() { m.startImageDownload(img) })
	}
}

func (m *Model) imageDestination(c ui.C, img uiapi.RestoreImage) {
	x := &m.form.image
	dir := x.dir
	if dir == "" {
		dir = filepath.Join(m.settings.DataDir, "IPSW")
	}
	path := filepath.Join(dir, filepath.Base(img.URL))
	if x.path != "" {
		path = x.path
	}
	ui.Row(c).FillWidth().Gap(design.S8).Items(ui.Center).Children(func() {
		ui.Wrap(c, path).Grow(1).FontSize(design.FontCaption).Color(m.palette.Secondary)
		if ui.Button(c, m.tr("浏览…")).Outline().Small().Disabled(x.op != 0).Clicked() {
			c.After(func() {
				value, err := native.OpenDirectory(native.OpenDirectoryOptions{Title: m.tr("选择存储位置")})
				if err != nil && !errors.Is(err, native.ErrCanceled) {
					m.toasts.Show(m.tr("无法选择目录"), err.Error(), ui.ToastError)
				}
				if err == nil && value != "" && value != dir {
					*x = imageTransfer{dir: value}
				}
			})
		}
	})
	if x.failure != "" {
		ui.Wrap(c, x.failure).FillWidth().FontSize(design.FontCaption).Color(m.palette.ErrorText)
		return
	}
	if x.stage == "" {
		return
	}
	label := m.tr(x.stage)
	if x.total > 0 {
		fraction := float32(x.bytes) / float32(x.total)
		label += fmt.Sprintf("  %.1f%% · %s / %s", 100*fraction, sizeLabel(x.bytes), sizeLabel(x.total))
		ui.Progress(c, fraction).FillWidth()
	} else if x.op != 0 {
		ui.Progress(c, 0).FillWidth().Indeterminate()
	}
	ui.Text(c, label).FontSize(design.FontSmall).Color(m.palette.Secondary)
}
