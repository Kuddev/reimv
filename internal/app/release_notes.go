package app

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/Kuddev/mujica-ui/ui"
	"github.com/Kuddev/reimv/internal/design"
)

// Packaged launchers use the same version as BUILD.json (scripts/build.py).
var ReleaseVersion = "0.1.9-rc.3"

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
			{"Windows 图形兼容性复测", "若 iOS 设置因 Vulkan 设备丢失或纹理提交失败而中断，请重试原任务。识别到受影响的旧引擎时，启动器会下载约 31 MiB 的兼容引擎。"},
			{"保留原设备", "兼容引擎仅用于本次重试。无需重建虚拟机或替换原引擎。"},
			{"解锁确认", "引擎退出后，迟到的解锁回复不再被记为成功。重试时会保留已确认的迁移进度。"},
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
