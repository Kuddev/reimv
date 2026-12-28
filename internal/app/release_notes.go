package app

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/design"
)

// Packaged launchers use the same version as BUILD.json (scripts/build.py).
var ReleaseVersion = "0.1.8-preview.3"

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
			{"画面与滑动", "滑动时优先显示最新画面。隐藏设备窗口后暂停画面传输，减少内存占用。"},
			{"iOS 27 镜像", "在新建向导中直接下载 27.0、27.0.1 和 27.2，支持暂停和续传。自动安装仍限 iOS 26.6.2。"},
			{"安装与恢复", "固件分片中断后自动重试，重复点击不会启动多个任务。修复了读取密封系统卷时的安装错误。"},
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
