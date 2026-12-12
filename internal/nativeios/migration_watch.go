package nativeios

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/Kuddev/sinapis/internal/daemon"
	"github.com/Kuddev/sinapis/internal/vm"
)

const migrationRetryLimit = 2
const panicContext = 128 << 10

var migrationHang = regexp.MustCompile(`\buserspace panic: datamigrator plugin SpringBoard\.migrator hang\b`)

type firstBootManager interface {
	FirstBoot(context.Context, string, bool) (daemon.BootWatch, error)
}

func (d Driver) bootWatch(ctx context.Context, selected vm.Record) (daemon.BootWatch, error) {
	start := selected.State == "stopped" || selected.State == "failed"
	if c, ok := d.Controller.(firstBootManager); ok {
		return c.FirstBoot(ctx, selected.ID, start)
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
func (d Driver) watchFirstBoot(ctx context.Context, selected vm.Record, work string, progress func(string, int64, int64), afterReady func(context.Context, vm.Record) error) error {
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
		w, err := d.bootWatch(ctx, selected)
		if err != nil {
			return err
		}
		progress("正常启动已开始，等待 vphoned 明确确认就绪；VM "+selected.ID, 0, 0)
		excerpt, err := monitorMigration(ctx, w, func(ctx context.Context) error {
			ready, err := w.Ready(ctx)
			if err != nil {
				return err
			}
			if ready.ID != selected.ID || !ready.GuestReady || ready.State != "running" {
				return errors.New("daemon did not confirm guest readiness")
			}
			return afterReady(ctx, ready)
		})
		if err != nil || excerpt == nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		archiveErr := archivePanic(path, excerpt)
		shutdown, cancel := context.WithTimeout(ctx, 30*time.Second)
		stopErr := w.Stop(shutdown)
		cancel()
		if err := errors.Join(archiveErr, stopErr); err != nil {
			return fmt.Errorf("SpringBoard.migrator 挂起，日志归档或停机失败，已中止重启: %w", err)
		}
		if attempt <= migrationRetryLimit {
			progress(fmt.Sprintf("SpringBoard.migrator 挂起，已归档 %s，重试 %d/%d", path, attempt, migrationRetryLimit), 0, 0)
			selected.State = "stopped"
		}
	}
	return fmt.Errorf("首次数据迁移 SpringBoard.migrator 挂起，已用完 %d 次自动重试，请检查宿主 CPU 负载与 %s", migrationRetryLimit, filepath.Join(work, "migration-panic-3.log"))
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
func monitorMigration(ctx context.Context, w daemon.BootWatch, run func(context.Context) error) ([]byte, error) {
	if w.LogStart == nil || w.Stop == nil {
		return nil, run(ctx)
	}
	log, err := os.Lstat(w.Record.Log)
	if err != nil || !log.Mode().IsRegular() || !os.SameFile(log, w.LogStart) {
		return nil, errors.New("首次启动日志已替换")
	}
	f, err := os.Open(w.Record.Log)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	scan := migrationScan{offset: w.LogStart.Size()}
	check := func() ([]byte, error) {
		st, err := f.Stat()
		if err != nil || !os.SameFile(st, w.LogStart) || st.Size() < scan.offset {
			return nil, errors.New("首次启动日志已变化或截断")
		}
		return scan.read(ctx, f, st.Size())
	}
	if data, err := check(); data != nil || err != nil {
		return data, err
	}
	child, cancel := context.WithCancel(ctx)
	var runErr error
	finished := make(chan struct{})
	go func() { defer close(finished); runErr = run(child) }()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	defer func() { cancel(); <-finished }()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-w.Done:
			if data, err := check(); data != nil || err != nil {
				return data, err
			}
			return nil, errors.New("数据迁移完成前引擎已退出，请检查 engine.log")
		case <-finished:
			if data, e := check(); data != nil || e != nil {
				return data, e
			}
			return nil, runErr
		case <-ticker.C:
			if data, err := check(); data != nil || err != nil {
				return data, err
			}
		}
	}
}

type migrationScan struct {
	offset int64
	tail   []byte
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
		window := s.tail[max(0, prev-128):]
		if hit := migrationHang.FindIndex(window); hit != nil && (hit[1] < len(window) || s.offset == end) {
			return s.tail, nil
		}
	}
	return nil, nil
}
