package app

import (
	"strings"
	"testing"

	"github.com/Kuddev/reimv/internal/design"
	"github.com/Kuddev/reimv/internal/uiapi"
)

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
		const good = "ios-iphone17-3-23g90-cloud-23e5207q"
		call.events <- uiapi.Event{Versions: []uiapi.Version{
			{ID: "ios-iphone17-3-24a446-cloud-23e5207q", Name: "iOS 27.0.1", URL: "https://example.invalid", Model: "iPhone17,3"},
			{ID: good, Name: "iOS 26.6.2", Model: "iPhone17,3"},
		}}
		creationWait(t, d, func() bool { return !m.busy })
		if m.form.Version != good || len(m.form.Versions) != 1 || len(m.form.images) != 17 {
			t.Fatal(m.form.Version, len(m.form.Versions), len(m.form.images))
		}
		click(t, d, "系统版本")
		creationSettle(t, d)
		click(t, d, "iOS 27.0.1 · 仅下载镜像")
		creationSettle(t, d)
		if m.form.Version != "ipsw:24A446" || m.canAdvance() || m.form.Step != 1 {
			t.Fatal("download-only selection can start preparation")
		}
		creationRequireText(t, d, "iPhone 16 · iOS 27.0.1 (24A446)")
		if _, ok := a11yHighestHit(d.Snapshot(), "从 Apple 下载 IPSW"); !ok {
			t.Fatal("missing download action")
		}
		click(t, d, "复制下载链接")
		creationSettle(t, d)
		if url := d.Clipboard(); !strings.HasPrefix(url, "https://updates.cdn-apple.com/") || !strings.HasSuffix(url, "/iPhone17,3_27.0.1_24A446_Restore.ipsw") {
			t.Fatal(url)
		}
		click(t, d, "返回自动安装")
		creationSettle(t, d)
		if !m.canAdvance() || m.form.Version != good || len(backend) != 0 {
			t.Fatal("failed to return to setup without starting a request")
		}
	}
}
