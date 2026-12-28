package daemon

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Kuddev/reimv/internal/vm"
)

const vulkanCopyEnv = "SINAPIS_VULKAN_COPY_GUEST_MEMORY"

// FirstBootGraphicsError classifies only known renderer fatals. Never expose
// paths, guest output or other raw log text in a setup error.
func FirstBootGraphicsError(tail []byte) error {
	for line := range bytes.Lines(tail) {
		_, detail, fatal := bytes.Cut(line, []byte("reims-vgpu: fatal:"))
		if !fatal {
			continue
		}
		switch {
		case bytes.Contains(detail, []byte("Vulkan device was lost")):
			return errors.New("图形引擎已退出：Vulkan 设备丢失。请核对显卡驱动和配套引擎，保留原任务和磁盘后重试。")
		case bytes.Contains(detail, []byte("guest_display.present.texture_refused")):
			return errors.New("图形引擎已退出：画面纹理提交失败（texture_refused）。请检查 engine.log 和配套渲染器，保留原任务和磁盘。")
		}
	}
	return nil
}

// Called only for a Windows x64 setup start, with both locks held and the
// interrupted disk layout already checked. Never restart a child here or
// change daemon-wide defaults. Older renderers may ignore the request.
func requestGraphicsRetry(cmd *exec.Cmd, spec vm.Spec, root, dir string) bool {
	registered := spec.RegisteredRuntime
	if registered == "" {
		registered = spec.Runtime
	}
	if spec.NativeGuestID() != vm.IOSARM64 || !managedPhoneRuntime(root, registered) {
		return false
	}
	// Keep the prepared engine environment intact. Cmd.Environ also adds
	// Windows defaults and folds duplicate keys, which is not our job here.
	env := cmd.Env
	if env == nil {
		env = cmd.Environ()
	}
	for _, pair := range env {
		key, _, _ := strings.Cut(pair, "=")
		if strings.EqualFold(key, vulkanCopyEnv) {
			return false // Includes an explicit opt-out (0).
		}
	}
	if !lastRunGraphicsFailure(filepath.Join(dir, "logs", "engine.log")) {
		return false
	}
	cmd.Env = append(env, vulkanCopyEnv+"=1")
	return true
}

// The daemon appends a start header before each child. Look only after the
// last header, including when a previous launcher wrote it. For long runs
// the header can predate the bounded tail; discard its first partial line.
func lastRunGraphicsFailure(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !os.SameFile(info, st) || st.Size() != info.Size() {
		return false
	}
	start := max(int64(0), st.Size()-(128<<10))
	tail := make([]byte, st.Size()-start)
	if _, err := f.ReadAt(tail, start); err != nil {
		return false
	}
	if start != 0 {
		_, tail, _ = bytes.Cut(tail, []byte("\n"))
	}
	// An entire short log must include the daemon's start header. On a long
	// boot the header may be outside the window, but any newer one resets it.
	inRun, failed := start != 0, false
	for line := range bytes.Lines(tail) {
		if bytes.HasPrefix(line, []byte("[")) && bytes.Contains(line, []byte("] start ")) {
			inRun, failed = true, false
		} else if inRun && bytes.HasPrefix(line, []byte("reims-vgpu: fatal:")) && FirstBootGraphicsError(line) != nil {
			failed = true
		}
	}
	return failed
}
