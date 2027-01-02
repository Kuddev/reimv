package app

import (
	"github.com/Kuddev/mujica-ui/gfx"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func TestReleaseNotesOncePerVersionAndLanguage(t *testing.T) {
	for _, lang := range []string{"zh-CN", "en"} {
		t.Run(lang, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "release-notes"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "release-notes", "v0.1.8.seen"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			m := configured(0)
			m.settings.Language = lang
			m.EnableReleaseNotes(root)
			d := driver(t, m, design.MinWidth, design.MinHeight)
			creationSettle(t, d)
			if !m.releaseNotes.open {
				t.Fatal("new release not shown")
			}
			if lang == "en" {
				creationRequireText(t, d, "Linux x64 preview")
				creationRequireText(t, d, "Popout window")
				if err := d.Key(gfx.KeyEscape, 0); err != nil {
					t.Fatal(err)
				}
			} else {
				creationRequireText(t, d, "Linux x64 预览版")
				creationRequireText(t, d, "独立窗口")
				click(t, d, "知道了")
			}
			creationSettle(t, d)
			if m.releaseNotes.open {
				t.Fatal("dismiss failed")
			}
			if _, err := os.Stat(m.releaseNotes.marker); err != nil {
				t.Fatal(err)
			}
			m.EnableReleaseNotes(root)
			if m.releaseNotes.pending || m.releaseNotes.open {
				t.Fatal("same release rearmed")
			}
			m = configured(0)
			m.settings.Language = lang
			m.EnableReleaseNotes(root)
			m.page = "settings"
			m.settingsSection = "关于"
			d = driver(t, m, design.MinWidth, design.MinHeight)
			creationSettle(t, d)
			click(t, d, m.tr("更新日志"))
			creationSettle(t, d)
			if !m.releaseNotes.open {
				t.Fatal("manual reopen failed")
			}
		})
	}
}

func TestWizardUsesProvisioningHostCatalog(t *testing.T) {
	const (
		ios27 = "ios-iphone17-3-24a446-cloud-23e5207q"
		ios26 = "ios-iphone17-3-23g90-cloud-23e5207q"
	)
	for _, tc := range []struct {
		os, arch, first string
		count           int
	}{
		{"windows", "amd64", ios27, 2},
		{"linux", "amd64", ios27, 2},
		{"darwin", "arm64", ios27, 2},
	} {
		t.Run(tc.os, func(t *testing.T) {
			m := configured(0)
			m.state.Environment.OS, m.state.Environment.Arch = tc.os, tc.arch
			m.form = wizard{Open: true, System: "ios", Step: 1}
			m.lastRequest = uiapi.Request{Action: "catalog", System: "ios"}
			m.accept(message{event: uiapi.Event{Versions: []uiapi.Version{
				{ID: "ios-iphone17-3-24b119-cloud-23e5207q", Model: "iPhone17,3"},
				{ID: ios27, Model: "iPhone17,3"},
				{ID: ios26, Model: "iPhone17,3"},
			}}})
			if m.form.Version != tc.first || len(m.form.Versions) != tc.count {
				t.Fatalf("selected %q, recipes: %+v", m.form.Version, m.form.Versions)
			}
			if m.form.restoreImage("ipsw:24B119") == nil {
				t.Fatal("missing pinned download-only image")
			}
		})
	}
}

func TestWizardStockImageSelection(t *testing.T) {
	for _, width := range []int{design.MinWidth, 1280} {
		m := configured(1)
		backend := make(creationBackend)
		m.backend = backend
		d := driver(t, m, width, 820)
		creationSettle(t, d)
		call := creationStart(t, d, backend)
		// Simulate an older daemon offering an unsupported recipe first. Its
		// download link must never be substituted for the pinned Apple URL.
		const (
			good  = "ios-iphone17-3-23g90-cloud-23e5207q"
			ios27 = "ios-iphone17-3-24a446-cloud-23e5207q"
		)
		call.events <- uiapi.Event{Versions: []uiapi.Version{
			{ID: "ios-iphone17-3-24b119-cloud-23e5207q", Name: "iOS 27.2", URL: "https://example.invalid", Model: "iPhone17,3"},
			{ID: good, Name: "iOS 26.6.2", Model: "iPhone17,3"},
			{ID: ios27, Name: "iOS 27.0.1", Model: "iPhone17,3"},
		}}
		creationWait(t, d, func() bool { return !m.busy })
		if m.form.Version != good || len(m.form.Versions) != 2 || len(m.form.images) != 16 {
			t.Fatal(m.form.Version, len(m.form.Versions), len(m.form.images))
		}
		// Selecting iOS 27.0.1 must enforce at least 2x display scale.
		click(t, d, "系统版本")
		creationSettle(t, d)
		click(t, d, "iOS 27.0.1")
		creationSettle(t, d)
		if m.form.Version != ios27 || m.form.DisplayScale < 2 || !m.canAdvance() {
			t.Fatalf("iOS 27 selection did not enforce >=2x scale: version=%s scale=%d", m.form.Version, m.form.DisplayScale)
		}
		click(t, d, "系统版本")
		creationSettle(t, d)
		click(t, d, "iOS 27.2 · 仅下载镜像")
		creationSettle(t, d)
		if m.form.Version != "ipsw:24B119" || m.canAdvance() || m.form.Step != 1 {
			t.Fatal("download-only selection can start preparation")
		}
		creationRequireText(t, d, "iPhone 16 · iOS 27.2 (24B119)")
		if _, ok := a11yHighestHit(d.Snapshot(), "从 Apple 下载 IPSW"); !ok {
			t.Fatal("missing download action")
		}
		click(t, d, "复制下载链接")
		creationSettle(t, d)
		if url := d.Clipboard(); !strings.HasPrefix(url, "https://updates.cdn-apple.com/") || !strings.HasSuffix(url, "/iPhone17,3_27.2_24B119_Restore.ipsw") {
			t.Fatal(url)
		}
		click(t, d, "从 Apple 下载 IPSW")
		first := backend.expect(t, "ios.download")
		if first.ID != "24B119" || first.Version != "27.2" || first.Path != "" || first.Directory != "" {
			t.Fatal(first.ID, first.Version)
		}
		creationSettle(t, d)
		m.imageProgress(m.form.image.op, uiapi.Event{Stage: "下载中", Bytes: 500, Total: 1000})
		creationSettle(t, d)
		click(t, d, "暂停下载")
		creationWait(t, d, func() bool { return m.form.image.op == 0 })
		if first.ctx.Err() == nil || m.form.image.stage != "下载已暂停" {
			t.Fatal("pause failed")
		}
		creationSettle(t, d)
		click(t, d, "继续下载")
		second := backend.expect(t, "ios.download")
		if first.ID != second.ID || first.Directory != second.Directory {
			t.Fatal("resume did not reuse the same image")
		}
		second.events <- uiapi.Event{Stage: "镜像已保存", Detail: "test.ipsw", Bytes: 1000, Total: 1000}
		creationWait(t, d, func() bool { return m.form.image.op == 0 })
		if m.form.image.path != "test.ipsw" || m.canAdvance() {
			t.Fatal(m.form.image)
		}
		creationSettle(t, d)
		click(t, d, "返回自动安装")
		creationSettle(t, d)
		if !m.canAdvance() || m.form.Version != good || len(backend) != 0 {
			t.Fatal("failed to return to setup without starting a request")
		}
	}
}
