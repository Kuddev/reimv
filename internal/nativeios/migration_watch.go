package nativeios

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"time"

	"github.com/Kuddev/reimv/internal/daemon"
	"github.com/Kuddev/reimv/internal/vm"
)

const migrationRetryLimit = 2
const panicContext = 128 << 10

var migrationHang = regexp.MustCompile(`\buserspace panic: datamigrator plugin (SpringBoard\.migrator|MobileMailMigrator\.migrator) hang\b`)

type firstBootManager interface {
	FirstBoot(context.Context, string, bool, daemon.GraphicsInstaller) (daemon.BootWatch, error)
}

func (d Driver) bootWatch(ctx context.Context, selected vm.Record, progress func(string, int64, int64)) (daemon.BootWatch, error) {
	start := selected.State == "stopped" || selected.State == "failed"
	if c, ok := d.Controller.(firstBootManager); ok {
		return c.FirstBoot(ctx, selected.ID, start, func(ctx context.Context) (string, error) {
			return d.installGraphicsRetry(ctx, progress)
		})
	}
	if start {
		r, err := d.Controller.Action(ctx, "start", selected.ID)
		if err != nil {
			return daemon.BootWatch{}, err
		}
		selected = r
	}
	if selected.State != "starting" && selected.State != "running" {
		return daemon.BootWatch{}, fmt.Errorf("VM cannot complete first boot in state %s", selected.State)
	}
	return daemon.BootWatch{Record: selected, Ready: func(ctx context.Context) (vm.Record, error) { return d.Controller.WaitReady(ctx, selected.ID) }}, nil
}

// Keep the retry counter across both provision steps and daemon restarts.
// Each private archive is also the durable record of a failed attempt.
func (d Driver) watchFirstBoot(ctx context.Context, selected vm.Record, work string, progress func(string, int64, int64), afterReady readyAction) error {
	lastPlugin := ""
	for attempt := 1; attempt <= migrationRetryLimit+1; attempt++ {
		path := filepath.Join(work, fmt.Sprintf("migration-panic-%d.log", attempt))
		if info, err := os.Lstat(path); err == nil {
			if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > panicContext {
				return fmt.Errorf("迁移归档无效: %s", path)
			}
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		w, err := d.bootWatch(ctx, selected, progress)
		if err != nil {
			return err
		}
		progress("正常启动已开始，等待 vphoned 明确确认就绪；VM "+selected.ID, 0, 0)
		trace := traceMigration(work, attempt, w, progress)
		trace.checkpoint(time.Now(), "")
		excerpt, err := monitorMigration(ctx, w, trace, func(ctx context.Context) error {
			ready, err := w.Ready(ctx)
			if err != nil {
				return err
			}
			if ready.ID != selected.ID || !ready.GuestReady || ready.State != "running" {
				return errors.New("daemon did not confirm guest readiness")
			}
			trace.ready()
			return afterReady(ctx, ready, trace)
		})
		if excerpt != nil {
			match := migrationHang.FindSubmatch(excerpt)
			if len(match) != 2 {
				return errors.New("迁移异常缺少已知插件名称")
			}
			lastPlugin = string(match[1])
			trace.report.WatchdogPlugin = lastPlugin
		}
		trace.finish(excerpt != nil, err)
		if err != nil || excerpt == nil {
			return trace.afterFailure(ctx, err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		archiveErr := archivePanic(path, excerpt)
		shutdown, cancel := context.WithTimeout(ctx, 30*time.Second)
		stopErr := w.Stop(shutdown, lastPlugin)
		cancel()
		if err := errors.Join(archiveErr, stopErr); err != nil {
			return fmt.Errorf("%s 触发客体看门狗，日志归档或停机失败，已中止重启: %w", lastPlugin, err)
		}
		if attempt <= migrationRetryLimit {
			progress(fmt.Sprintf("%s 触发客体看门狗，已归档 %s，重试 %d/%d", lastPlugin, path, attempt, migrationRetryLimit), 0, 0)
			selected.State = "stopped"
		}
	}
	if lastPlugin != "" {
		lastPlugin += " "
	}
	return fmt.Errorf("首次数据迁移 %s触发客体看门狗，已用完 %d 次自动重试，请检查宿主 CPU 负载与 %s", lastPlugin, migrationRetryLimit, filepath.Join(work, fmt.Sprintf("migration-panic-%d.log", migrationRetryLimit+1)))
}

func archivePanic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".migration-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}

// Observe only bytes appended by this engine. Join the readiness/migration
// worker before requesting shutdown so a stale probe cannot mutate the receipt.
func monitorMigration(ctx context.Context, w daemon.BootWatch, trace *migrationTrace, run func(context.Context) error) ([]byte, error) {
	var scan migrationScan
	check := func() ([]byte, error) { return nil, nil }
	if w.LogStart != nil && w.Stop != nil {
		log, err := os.Lstat(w.Record.Log)
		if err != nil || !log.Mode().IsRegular() || !os.SameFile(log, w.LogStart) {
			return nil, errors.New("首次启动日志已替换")
		}
		f, err := os.Open(w.Record.Log)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		scan = migrationScan{offset: w.LogStart.Size(), mentions: trace.report.LogMentions}
		check = func() ([]byte, error) {
			st, err := f.Stat()
			if err != nil || !os.SameFile(st, w.LogStart) || st.Size() < scan.offset {
				return nil, errors.New("首次启动日志已变化或截断")
			}
			return scan.read(ctx, f, st.Size())
		}
	}
	if data, err := check(); data != nil || err != nil {
		return data, err
	}
	child, cancel := context.WithCancel(ctx)
	var runErr error
	finished := make(chan struct{})
	go func() { defer close(finished); runErr = run(child) }()
	last := time.Now()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	defer func() { cancel(); <-finished }()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-childExit(w):
			if data, err := check(); data != nil || err != nil {
				return data, err
			}
			return nil, scan.exitError(w)
		case <-finished:
			if data, e := check(); data != nil || e != nil {
				return data, e
			}
			// A child exit can wake both the RPC and the process waiter.
			// Do not randomly report a transport error instead of the cause.
			select {
			case <-childExit(w):
				if ctx.Err() == nil {
					return nil, scan.exitError(w)
				}
			default:
			}
			return nil, runErr
		case <-trace.waiting:
			last = time.Now()
			trace.checkpoint(last, "")
		case now := <-ticker.C:
			if data, err := check(); data != nil || err != nil {
				return data, err
			}
			if now.Sub(last) >= 30*time.Second {
				last = time.Now()
				trace.checkpoint(last, "")
			}
		}
	}
}

// Observe Wait before transport teardown. Older controllers may expose
// only the daemon's final cleanup signal.
func childExit(w daemon.BootWatch) <-chan struct{} {
	if w.Exited != nil {
		return w.Exited
	}
	return w.Done
}

// Detect exit immediately to cancel in-flight RPCs. Before making the task
// retryable, let the same daemon child release both locks and publish its
// final state. Never wait on a live child or hide the original diagnosis.
func (t *migrationTrace) afterFailure(ctx context.Context, err error) error {
	w := t.watch
	if err == nil || w.Done == nil || ctx.Err() != nil {
		return err
	}
	select {
	case <-w.Exited:
	default:
		return err
	}
	select {
	case <-w.Done:
		return err
	default:
	}
	t.progress("引擎已退出，正在等待释放设备锁", 0, 0)
	select {
	case <-w.Done:
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
		return fmt.Errorf("%w；引擎仍在清理，请在设备停止后重试", err)
	}
	return err
}

// The migration worker has joined. Only the original child's exit can
// interrupt setup; a late watchdog line must never replay setup.skip.
func (t *migrationTrace) watchSetup(ctx context.Context, run func(context.Context) error) error {
	w := t.watch
	if err := ctx.Err(); err != nil {
		return err
	}
	exited := childExit(w)
	if exited == nil {
		return run(ctx)
	}
	select {
	case <-exited:
		return setupExitError(w)
	default:
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- run(child) }()
	var err error
	select {
	case <-exited:
		cancel()
		<-finished
	case err = <-finished:
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Both channels can be ready when the final RPC replies. Only commit
	// the unlock receipt if the child has not already exited.
	select {
	case <-exited:
		return setupExitError(w)
	default:
		return err
	}
}

// On exit only, inspect a bounded tail of the same log. Never read history
// before this child's start or allow diagnostics to block normal setup.
func setupExitError(w daemon.BootWatch) error {
	scan := migrationScan{tail: setupLogTail(w)}
	return scan.exitError(w)
}

func setupLogTail(w daemon.BootWatch) []byte {
	if w.LogStart == nil {
		return nil
	}
	info, err := os.Lstat(w.Record.Log)
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(info, w.LogStart) {
		return nil
	}
	f, err := os.Open(w.Record.Log)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !os.SameFile(st, w.LogStart) || st.Size() <= w.LogStart.Size() {
		return nil
	}
	start := max(w.LogStart.Size(), st.Size()-panicContext)
	buf := make([]byte, st.Size()-start)
	if _, err := f.ReadAt(buf, start); err != nil {
		return nil
	}
	return buf
}

type migrationScan struct {
	offset   int64
	tail     []byte
	mentions map[string]int
}

func (s *migrationScan) read(ctx context.Context, f *os.File, end int64) ([]byte, error) {
	if s.offset >= end {
		return nil, nil
	}
	var buf [32 << 10]byte
	for s.offset < end {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := f.ReadAt(buf[:min(int64(len(buf)), end-s.offset)], s.offset)
		if err != nil {
			return nil, err
		}
		s.offset += int64(n)
		prev := len(s.tail)
		s.tail = append(s.tail, buf[:n]...)
		if len(s.tail) > panicContext {
			drop := len(s.tail) - panicContext
			s.tail = s.tail[drop:]
			prev -= drop
		}
		// Count each match when its last byte arrives, including split tokens.
		for _, name := range [...]string{"backboardd", "MTLCompilerService", "iconservicesagent", "datamigrator", "SpringBoard.migrator", "MobileMailMigrator.migrator",
			"reims-vgpu: Windows Vulkan guest memory copy mode enabled", "[metal2vulkan-degrade-copied-host-pages]",
			"reims-vgpu: mapped display using a private upload"} {
			if n := bytes.Count(s.tail[max(0, prev-len(name)+1):], []byte(name)); n > 0 {
				if s.mentions == nil {
					s.mentions = make(map[string]int)
				}
				s.mentions[name] += n
			}
		}
		window := s.tail[max(0, prev-128):]
		if hit := migrationHang.FindIndex(window); hit != nil && (hit[1] < len(window) || s.offset == end) {
			return s.tail, nil
		}
	}
	return nil, nil
}

// Only classify known fatal lines from the current child. Never copy raw log
// text (which may include private paths) or infer a GPU fault from a warning.
func (s *migrationScan) exitError(w daemon.BootWatch) error {
	cause := s.exitCause()
	if w.ExitCode != nil {
		if code, ok := w.ExitCode(); ok && code != 0 && code != -1 {
			if runtime.GOOS == "windows" {
				if uint32(code) == 0xc0000005 {
					return fmt.Errorf("%w（Windows 访问冲突 0xC0000005）", cause)
				}
				return fmt.Errorf("%w（退出码 0x%08X）", cause, uint32(code))
			}
			return fmt.Errorf("%w（退出码 %d）", cause, code)
		}
	}
	return cause
}

func (s *migrationScan) exitCause() error {
	if err := daemon.FirstBootGraphicsError(s.tail); err != nil {
		return err
	}
	return errors.New("首次启动期间引擎已退出，请检查 engine.log")
}
