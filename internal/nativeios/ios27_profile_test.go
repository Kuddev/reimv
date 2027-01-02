package nativeios

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Kuddev/reimv/internal/iosbuild"
	"github.com/Kuddev/reimv/internal/provision"
	"github.com/Kuddev/reimv/internal/uiapi"
)

func TestIOS27CatalogInputsAndMinScale(t *testing.T) {
	root := t.TempDir()
	d := Driver{Root: root}
	rec := provision.Record{
		Request: uiapi.Request{
			System:    "ios",
			Model:     "iPhone17,3",
			Version:   "ios-iphone17-3-24a446-cloud-23e5207q",
			Resources: uiapi.Resources{DisplayScale: 1},
		},
	}
	inputs, err := d.catalogInputs(rec)
	if err != nil {
		t.Fatalf("catalogInputs(27.0.1) failed: %v", err)
	}
	if inputs.Version != ios27Version || inputs.Model != "iPhone17,3" {
		t.Fatalf("unexpected inputs: %+v", inputs)
	}
	if inputs.Scale != 2 {
		t.Fatalf("expected iOS 27 minimum scale 2, got %d", inputs.Scale)
	}
	dataGiB, vmGiB, measured, err := restoreSpace(inputs)
	if err != nil || !measured || dataGiB != 31 || vmGiB != 22 {
		t.Fatalf("unexpected iOS 27 restoreSpace: data=%d vm=%d measured=%v err=%v", dataGiB, vmGiB, measured, err)
	}
}

func TestDiscoverCryptexMembersFromManifest(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "iPhone-BuildManifest.plist")
	xml := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>BuildIdentities</key>
  <array>
    <dict>
      <key>Manifest</key>
      <dict>
        <key>Cryptex1,AppOS</key>
        <dict><key>Info</key><dict><key>Path</key><string>099-11111-001.dmg</string></dict></dict>
        <key>Cryptex1,SystemOS</key>
        <dict><key>Info</key><dict><key>Path</key><string>099-22222-002.dmg.aea</string></dict></dict>
      </dict>
    </dict>
  </array>
</dict>
</plist>`
	if err := os.WriteFile(manifest, []byte(xml), 0600); err != nil {
		t.Fatal(err)
	}
	appOS, sysOS, err := discoverCryptexMembersFromManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if appOS != "099-11111-001.dmg" || sysOS != "099-22222-002.dmg.aea" {
		t.Fatalf("unexpected members: app=%q sys=%q", appOS, sysOS)
	}
}

func TestIOS27GuestAndDyldPatchCommands(t *testing.T) {
	dir := t.TempDir()
	helper := filepath.Join(dir, "sinapis-firmware")
	input := filepath.Join(dir, "in.bin")
	donor := filepath.Join(dir, "donor.im4p")
	dyldDir := filepath.Join(dir, "dyld")
	for _, f := range []string{helper, input, donor} {
		if err := os.WriteFile(f, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(dyldDir, 0700); err != nil {
		t.Fatal(err)
	}
	cmd, err := iosbuild.GuestPatchCommand(t.Context(), iosbuild.GuestPatchOptions{
		Helper: helper, Component: "preboot", Version: ios27Version,
		Input: input, Output: filepath.Join(dir, "out.img4"), Donor: donor,
	})
	if err != nil {
		t.Fatalf("GuestPatchCommand(27.0.1) failed: %v", err)
	}
	if cmd.Path != helper {
		t.Fatalf("unexpected helper path: %s", cmd.Path)
	}
	dyldCmd, err := iosbuild.DyldPatchCommand(t.Context(), iosbuild.DyldPatchOptions{
		Helper: helper, Directory: dyldDir, Version: ios27Version,
	})
	if err != nil {
		t.Fatalf("DyldPatchCommand(27.0.1) failed: %v", err)
	}
	if dyldCmd.Path != helper {
		t.Fatalf("unexpected dyld helper path: %s", dyldCmd.Path)
	}
}

func TestLinuxFindFirmwareHelperPrefersComponentsBinary(t *testing.T) {
	root := t.TempDir()
	engineDir := filepath.Join(root, "engine")
	toolsDir := filepath.Join(engineDir, "firmware-tools")
	if err := os.MkdirAll(toolsDir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sinapis-firmware", "sinapis-firmware-components"} {
		if err := os.WriteFile(filepath.Join(toolsDir, name), []byte("elf"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	got := findFirmwareHelper(root, engineDir, "")
	want := filepath.Join(toolsDir, "sinapis-firmware-components")
	if got != want {
		t.Fatalf("findFirmwareHelper(linux) = %q, want %q", got, want)
	}
}
