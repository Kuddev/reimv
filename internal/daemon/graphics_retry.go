package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Kuddev/reimv/internal/engine"
	"github.com/Kuddev/reimv/internal/vm"
)

const (
	vulkanCopyEnv       = "SINAPIS_VULKAN_COPY_GUEST_MEMORY"
	retrySelected       = "ReimV: selected verified Windows graphics retry engine fb2001c with mapped display upload for this setup only"
	legacyRetrySelected = "ReimV: selected verified Windows graphics retry engine fb2001c for this setup only"
	retryRequested      = "ReimV: requested Windows Vulkan guest memory copy mode for this setup retry"
	intelCopySelected   = "ReimV: enabled Vulkan guest memory copy mode by default for Intel GPU (vendor 0x8086)"
	spawnAborted        = "ReimV: launch cancelled before engine start"
)

// FirstBootGraphicsError classifies only known renderer fatals. Never expose
// paths, guest output or other raw log text in a setup error.
func FirstBootGraphicsError(tail []byte) error {
	for line := range bytes.Lines(tail) {
		detail, fatal := bytes.CutPrefix(line, []byte("reims-vgpu: fatal:"))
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

// Hash the actual release manifests, not just the version strings. Unknown
// or newer runtimes must never be silently downgraded on a graphics error.
const (
	legacyGraphicsManifest = "efd1919dce8565431f01857d07ecec6171e1c9ec22a00df1b0cbdceac413a4a5" // native-components
	v018GraphicsManifest   = "0723f83600b1b678d465fe9a752d5d8e94612fc0d2475f569062134d5b1f8d40"
	rc1GraphicsManifest    = "f3d91dd024901fac86b1b34e836256b2d167161aa09b5299efe75f15cf238939" // RC1–3, before mapped uploads
	retryGraphicsManifest  = "17b936507964851d86e8da5e63752e53f7705d8dc6e77f78d0ba77fb56813588"
)

func phoneManifestHash(dir string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	_, digest, err := phoneManifestBytes(root)
	return digest, err
}

// A watchdog restart belongs to the same setup attempt. A clean QMP quit
// clears the disk marker and the watchdog boot replaces the previous log
// header. Carry only the decision, never the executable path: the next start
// revalidates the registration, installation and environment under its locks.
func (p *process) continueSetupGraphics(next vm.Spec) bool {
	if p == nil || !p.setupGraphics || p.migrationPlugin == "" || p.record.State != "failed" {
		return false
	}
	registered := p.record.RegisteredRuntime
	if registered == "" {
		registered = p.record.Runtime
	}
	return p.record.ID == next.ID && p.record.Directory == next.Directory && registered == next.Runtime
}

// Called only on a Windows x64 setup restart, after acquiring both locks and
// checking the interrupted disk layout, before allocating VM memory. The
// manager mutex is released, so Stop can still cancel a slow download.
func (s *preparedStart) prepareGraphicsRetry(ctx context.Context, spec *vm.Spec, root, dir string) error {
	setting, explicit := os.LookupEnv(vulkanCopyEnv)
	if explicit && setting != "1" {
		return nil
	}
	registered := spec.RegisteredRuntime
	if registered == "" {
		registered = spec.Runtime
	}
	if spec.NativeGuestID() != vm.IOSARM64 || !managedPhoneRuntime(root, registered) {
		return nil
	}
	// Explicit opt-in is also the escape hatch after e.g. a driver access
	// violation without a fatal line. Never infer a GPU fault from an exit code.
	if setting != "1" && !s.watchdogGraphics && !lastRunGraphicsFailure(filepath.Join(dir, "logs", "engine.log")) {
		return nil
	}
	s.graphicsRetry = !explicit // An explicit 1 is already inherited.
	// An explicit or portable runtime already won selection for this launch.
	// Only Windows ships the pinned legacy-to-compat graphics retry archive.
	if runtime.GOOS != "windows" || spec.RegisteredRuntime != "" || s.installGraphics == nil {
		return nil
	}
	current, err := phoneManifestHash(registered)
	if err != nil {
		return err
	}
	return s.selectGraphicsEngine(ctx, spec, current)
}

// Enable copy mode proactively on Intel-only GPU hosts (vendor 0x8086) unless
// the user explicitly configured SINAPIS_VULKAN_COPY_GUEST_MEMORY (including 0).
func (s *preparedStart) prepareIntelCopyMode(spec vm.Spec) {
	if (runtime.GOOS != "windows" && runtime.GOOS != "linux") || runtime.GOARCH != "amd64" {
		return
	}
	if spec.Engine != "sinapis-ios" || spec.NativeGuestID() != vm.IOSARM64 {
		return
	}
	if _, explicit := os.LookupEnv(vulkanCopyEnv); explicit {
		return
	}
	if defaultIntelCopyGPU() {
		s.intelCopyMode = true
	}
}

func (s *preparedStart) selectGraphicsEngine(ctx context.Context, spec *vm.Spec, current string) error {
	if current != legacyGraphicsManifest && current != v018GraphicsManifest && current != rc1GraphicsManifest {
		return nil
	}
	replacement, err := s.installGraphics(ctx)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Cached receipts are not a trust anchor. Require the exact release
	// manifest, then verify all runtime files and the old board layout.
	candidate := *spec
	if err := usePhoneEngine(ctx, &candidate, replacement, retryGraphicsManifest); err != nil {
		return fmt.Errorf("图形兼容引擎校验失败，未启动：%w", err)
	}
	if err := engine.Validate(candidate); err != nil {
		return err
	}
	*spec = candidate
	s.compatEngine = true
	return nil
}

func requestGraphicsRetry(cmd *exec.Cmd) bool {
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
	// A start header must precede child output. Ignore aborted attempts only
	// when the complete preamble contains no child output at all.
	var preamble, previousFailed bool
	for line := range bytes.Lines(tail) {
		line = bytes.TrimRight(line, "\r\n")
		switch {
		case bytes.HasPrefix(line, []byte("[")) && bytes.Contains(line, []byte("] start ")):
			previousFailed, preamble = failed, true
			inRun, failed = true, false
		case preamble && (string(line) == retrySelected || string(line) == legacyRetrySelected || string(line) == retryRequested || string(line) == intelCopySelected):
			continue
		case preamble && string(line) == spawnAborted:
			failed, preamble = previousFailed, false
		default:
			preamble = false
			if inRun && bytes.HasPrefix(line, []byte("reims-vgpu: fatal:")) && FirstBootGraphicsError(line) != nil {
				failed = true
			}
		}
	}
	return failed
}
