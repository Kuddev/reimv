package app

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/design"
)

// Packaged launchers use the same version as BUILD.json (scripts/build.py).
var ReleaseVersion = "0.1.9-rc.4"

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
			{"Windows 图形兼容性复测", "如果驱动拒绝共享显示纹理，渲染器会尝试将画面复制到独立纹理。正常显示时仍优先共享。"},
			{"重试原任务", "请直接重试「完成设置」。启动器会按需下载新版引擎。迁移超时触发自动重启时，兼容模式也会保留。"},
			{"解锁确认", "请检查解锁后画面能否持续响应滑动。Intel Iris Xe 仍需实机复测。"},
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
