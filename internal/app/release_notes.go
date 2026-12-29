package app

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/design"
)

// Packaged launchers use the same version as BUILD.json (scripts/build.py).
var ReleaseVersion = "0.1.9-rc.5"

type releaseNotesState struct {
	marker        string
	pending, open bool
}

// EnableReleaseNotes is called only by the desktop entry point. Each version
// gets its own marker so switching between a preview and stable won't re-arm it.
func (m *Model) EnableReleaseNotes(root string) {
	if root == "" || !filepath.IsLocal(ReleaseVersion) || filepath.Base(ReleaseVersion) != ReleaseVersion {
		return
	}
	marker := filepath.Join(root, "release-notes", "v"+ReleaseVersion+".seen")
	_, err := os.Lstat(marker)
	m.releaseNotes = releaseNotesState{marker: marker, pending: errors.Is(err, os.ErrNotExist)}
}

func (m *Model) dismissReleaseNotes() {
	n := &m.releaseNotes
	n.pending, n.open = false, false
	if n.marker == "" {
		return
	}
	err := os.MkdirAll(filepath.Dir(n.marker), 0700)
	if err == nil {
		var f *os.File
		f, err = os.OpenFile(n.marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err == nil {
			err = f.Close()
		}
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		m.toasts.Show(m.tr("保存失败"), err.Error(), ui.ToastError)
	}
}

func (m *Model) releaseNotesDialog(c ui.C) {
	n := &m.releaseNotes
	if m.loading || !m.settings.Onboarded || m.exit.open || m.forceStopOpen || m.form.Open || m.licenseOpen || m.commandOpen {
		return
	}
	if n.pending && !m.failed {
		n.pending, n.open = false, true
	}
	if !n.open {
		return
	}
	dismissed := ui.ModalWith(c, &n.open, m.tr("更新日志")+" · ReimV v"+ReleaseVersion, ui.ModalSpec{Width: design.CommandWidth}, func() {
		for _, item := range []struct{ title, detail string }{
			{"Linux x64 预览版", "解压后运行 ./reimv 打开窗口，或运行 ./reimv doctor 检查环境。图形界面需要 X11 或 XWayland 和 Vulkan。"},
			{"原生引擎", "Linux 启动器与引擎分开提供。新建设备请使用配套发布包；已有设备继续使用原先登记的引擎。"},
			{"独立窗口", "滑动时复用未变化的工具栏，减少每帧的内存分配。"},
		} {
			ui.Column(c).FillWidth().Gap(design.S4).Children(func() {
				ui.Text(c, m.tr(item.title)).FontSize(design.FontBody).Bold()
				ui.Wrap(c, m.tr(item.detail)).FillWidth().FontSize(design.FontSmall).Color(m.palette.Secondary)
			})
		}
	}, func() {
		if ui.Button(c, m.tr("知道了")).Solid().Clicked() {
			c.After(m.dismissReleaseNotes)
		}
	})
	if dismissed {
		c.After(m.dismissReleaseNotes)
	}
}
