package nativeios

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kuddev/reimv/internal/iosbuild"
	"github.com/Kuddev/reimv/internal/provision"
)

// Reproduce the last checkpoint written by v0.1.4: the agent stage supplied
// launchd.plist but no /sbin/launchd. Earlier downloads need not still exist.
func TestAutoInstallResumesAgentManifestAndPinsLaunchd(t *testing.T) {
	o, work, inputs := guestPreparationFixture(t)
	autoDir := filepath.Join(work, "auto-install")
	payloadDir := filepath.Join(autoDir, "payload")
	if err := os.MkdirAll(autoDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Dir(o.BaseManifest), payloadDir); err != nil {
		t.Fatal(err)
	}
	var agent InstallPayload
	if err := readJSON(filepath.Join(payloadDir, "payload.json"), &agent); err != nil {
		t.Fatal(err)
	}
	agent.Files = agent.Files[1:]
	state := autoInstallState{
		AgentManifest: filepath.Join(payloadDir, "04-agent.json"), OriginalsDir: o.Originals,
		SSHRestoreDir: inputs.GuestInstall.RestoreDirectory, HostKeyFile: inputs.GuestInstall.HostKeyFile,
		PasswordFile: inputs.GuestInstall.PasswordFile,
	}
	original := []byte("stock launchd")
	write(t, filepath.Join(o.Originals, "mnt1/sbin/launchd"), original)
	write(t, filepath.Join(o.Originals, "capture.json"), []byte(`{}`))
	write(t, filepath.Join(work, "firmware/iPhone_Restore/Firmware/all_flash/DeviceTree.d47ap.im4p"), []byte("synthetic donor"))
	inputs.GuestInstall, inputs.PreparedRestore = nil, ""
	inputs.FirmwareHelper, inputs.APFSHelper = o.Helper, o.Helper
	inputs.IPhone.Path, inputs.CloudOS.Path = filepath.Join(work, "iphone.ipsw"), filepath.Join(work, "cloudos.ipsw")
	inputPath := filepath.Join(work, "inputs.json")
	for name, data := range map[string]any{inputPath: inputs, state.AgentManifest: agent, filepath.Join(autoDir, "state.json"): state} {
		if err := writeJSON(name, data); err != nil {
			t.Fatal(err)
		}
	}
	before := readBindingFile(t, inputPath)
	t.Setenv("SINAPIS_IOS_VPHONE_ZIP", "must-not-reopen.zip")
	t.Setenv("SINAPIS_IOS_SSH_TAR", "must-not-reopen.tar.gz")
	run := func() error {
		_, err := (Driver{}).autoPrepareInstall(t.Context(), provision.Record{}, work, iosbuild.Bundle{}, inputs, func(string, int64, int64) {})
		return err
	}
	t.Setenv("SINAPIS_GUEST_PREPARATION_FIXTURE", "fail-launchd")
	if err := run(); err == nil || !strings.Contains(err.Error(), "prepare launchd") {
		t.Fatalf("did not reach launchd: %v", err)
	}
	if string(readBindingFile(t, inputPath)) != string(before) {
		t.Fatal("failed preparation changed the task binding")
	}
	t.Setenv("SINAPIS_GUEST_PREPARATION_FIXTURE", "success")
	if err := run(); err != nil {
		t.Fatal(err)
	}
	var bound Inputs
	if err := readJSON(inputPath, &bound); err != nil || bound.GuestInstallPin == nil {
		t.Fatal("no pinned installation", err)
	}
	payload, _, _, _, err := loadInstall(t.Context(), work, bound)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range payload.Files {
		if file.Target == "/mnt1/sbin/launchd" {
			h := sha256.Sum256(original)
			if file.Mode != 0755 || file.PreviousSHA256 != hex.EncodeToString(h[:]) || file.SHA256 == file.PreviousSHA256 {
				t.Fatal("launchd is not bound to the captured original", file)
			}
			return
		}
	}
	t.Fatal("missing launchd")
}
