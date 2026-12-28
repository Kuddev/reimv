package runtimeui

import (
	"context"
	"errors"
	"path/filepath"
	"sync"

	"github.com/Kuddev/reimv/internal/filelock"
	"github.com/Kuddev/reimv/internal/nativeios"
	"github.com/Kuddev/reimv/internal/provision"
	"github.com/Kuddev/reimv/internal/uiapi"
)

type preparationRun struct {
	driver              provision.Driver
	mu                  sync.Mutex
	cancel              context.CancelFunc
	ready               chan struct{}
	startErr            error
	done                chan struct{}
	requested, finished bool
	request             string
	record              provision.Record
	latest              uiapi.Task
	cancelErr           error
}

func (b *Backend) runPreparation(ctx context.Context, store provision.Store, id string, run *preparationRun, emit func(uiapi.Task)) (provision.Record, error) {
	key := filepath.Join(store.Root, id)
	var publishFinal bool
	defer func() {
		b.mu.Lock()
		delete(b.preparations, key)
		b.mu.Unlock()
		if publishFinal && emit != nil {
			emit(run.record.Task.Clone())
		}
		// A waiting cancel/pause caller may immediately submit the next run.
		close(run.done)
	}()

	progress := func(task uiapi.Task) {
		// Store.Run still holds the task lock here. A CLI waiting for the
		// final event must be able to retry immediately, after both the lock
		// and the in-process reservation have been released.
		if task.State != "running" {
			publishFinal = true
			return
		}
		// 刷新资料库读取同一份实时进度，避免窗口激活时回到磁盘上的阶段起点。
		run.mu.Lock()
		if run.latest.ID == "" {
			// Store.Run owns the execution lock and saved the first running
			// checkpoint. Acknowledge every caller before the driver runs.
			close(run.ready)
		}
		run.latest = task.Clone()
		run.mu.Unlock()
		if emit != nil {
			emit(task)
		}
	}
	record, err := store.Run(ctx, id, run.driver, progress)
	run.mu.Lock()
	// The worker has released its task and VM locks. Persist cancellation here
	// even if the requesting client disconnected while engine cleanup ran.
	if run.requested && run.request == "cancel" {
		var cancelled provision.Record
		cancelled, run.cancelErr = store.Cancel(context.WithoutCancel(ctx), id)
		if run.cancelErr == nil {
			record = cancelled
			publishFinal = true
		} else {
			err = errors.Join(err, run.cancelErr)
		}
	}
	run.record, run.finished = record, true
	if run.latest.ID == "" {
		// No running checkpoint: completed no-op or startup failure (including
		// a real inter-process lock conflict). Never acknowledge the latter.
		run.startErr = err
		close(run.ready)
	}
	run.mu.Unlock()
	return record, err
}

func (b *Backend) cancelPreparation(ctx context.Context, store provision.Store, id string) (provision.Record, error) {
	b.mu.Lock()
	run := b.preparations[filepath.Join(store.Root, id)]
	b.mu.Unlock()
	if run == nil {
		return store.Cancel(ctx, id)
	}
	run.mu.Lock()
	if run.finished && !run.requested {
		run.mu.Unlock()
		return store.Cancel(ctx, id)
	}
	run.requested = true
	run.request = "cancel"
	run.cancel()
	run.mu.Unlock()
	select {
	case <-ctx.Done():
		return provision.Record{}, ctx.Err()
	case <-run.done:
		return run.record, run.cancelErr
	}
}

func (b *Backend) pausePreparation(ctx context.Context, store provision.Store, id string) (provision.Record, error) {
	b.mu.Lock()
	run := b.preparations[filepath.Join(store.Root, id)]
	b.mu.Unlock()
	if run == nil {
		return store.Pause(ctx, id)
	}
	run.mu.Lock()
	if run.finished {
		record := run.record
		run.mu.Unlock()
		return record, nil
	}
	run.requested = true
	run.request = "pause"
	run.cancel()
	run.mu.Unlock()
	select {
	case <-ctx.Done():
		return provision.Record{}, ctx.Err()
	case <-run.done:
		return run.record, run.cancelErr
	}
}

func (b *Backend) startPreparation(store provision.Store, record provision.Record, driver provision.Driver, emit func(uiapi.Event)) (provision.Record, error) {
	if driver == nil {
		return record, nil
	}
	id := record.Task.ID
	key := filepath.Join(store.Root, id)
	b.mu.Lock()
	if b.preparations == nil {
		b.preparations = make(map[string]*preparationRun)
	}
	if run := b.preparations[key]; run != nil {
		b.mu.Unlock()
		return run.accept(record, emit)
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := &preparationRun{driver: driver, cancel: cancel, ready: make(chan struct{}), done: make(chan struct{})}
	b.preparations[key] = run
	b.mu.Unlock()
	go func() {
		defer cancel()
		// A retry of an already completed task emits no transition. Do not
		// treat that no-op as permission to clean up a historical install.
		completedNow := false
		record, err := b.runPreparation(ctx, store, id, run, func(task uiapi.Task) {
			completedNow = task.State == "completed"
			b.mu.Lock()
			publish := b.OnTask
			b.mu.Unlock()
			if publish != nil {
				publish(task.Clone())
			}
		})
		// Completion is already durable and published. Reclaim only verified
		// staging images, never make setup or a waiting CLI depend on cleanup.
		if _, native := driver.(nativeProvisioner); native && err == nil && completedNow &&
			record.Request.System == "ios" && record.Recipe.ID != provision.TemplateRecipe {
			_, _ = nativeios.PrunePreparation(ctx, filepath.Dir(store.Root), id, true)
		}
	}()
	return run.accept(record, emit)
}

func (run *preparationRun) accept(record provision.Record, emit func(uiapi.Event)) (provision.Record, error) {
	<-run.ready
	run.mu.Lock()
	if run.requested {
		// A pause/cancel must finish cleanup before another run can start.
		run.mu.Unlock()
		return provision.Record{}, filelock.ErrBusy
	}
	started := run.latest.ID != ""
	if run.finished {
		record = run.record
		if !started {
			err := run.startErr
			run.mu.Unlock()
			return record, err
		}
	} else {
		record.Task = run.latest.Clone()
	}
	run.mu.Unlock()
	if emit != nil {
		// A fast failure can finish before this goroutine wakes. Send the
		// current checkpoint once, not a stale running event after failure.
		task := record.Task.Clone()
		emit(uiapi.Event{Task: &task, Stage: "设备准备已接受"})
	}
	return record, nil
}

func (b *Backend) taskStore() provision.Store {
	_, cache, _, _ := b.config()
	return provision.Store{Root: filepath.Join(filepath.Dir(cache), "tasks")}
}

func (b *Backend) prepare(ctx context.Context, request uiapi.Request, emit func(uiapi.Event)) (uiapi.Event, error) {
	store := b.taskStore()
	var record provision.Record
	var driver provision.Driver
	var err error
	create := request.Action == "provision" || request.Action == "provision.template"
	start := create || request.Action == "task.resume" || request.Action == "task.retry"
	if create {
		driver, err = b.taskDriver(store, request.System)
		if err != nil {
			return uiapi.Event{}, err
		}
		record, err = store.Create(ctx, request)
	} else if request.Action == "task.attach-install" {
		binder, ok := b.Provisioner.(provision.InputBinder)
		if !ok {
			return uiapi.Event{}, errors.New("当前准备驱动不支持绑定安装输入")
		}
		record, err = store.BindInputs(ctx, request.ID, request.Path, binder)
	} else if request.Action == "task.pause" {
		record, err = b.pausePreparation(ctx, store, request.ID)
	} else if request.Action == "task.cancel" {
		record, err = b.cancelPreparation(ctx, store, request.ID)
	} else {
		record, err = store.Read(request.ID)
	}
	if err != nil {
		return uiapi.Event{}, err
	}
	if start {
		if !create {
			driver, err = b.taskDriver(store, record.Request.System)
			if err != nil {
				return uiapi.Event{}, err
			}
		}
		record, err = b.startPreparation(store, record, driver, emit)
		if err != nil && !errors.Is(err, provision.ErrWaiting) {
			return uiapi.Event{}, err
		}
	}
	stage := "设备准备进度已保存"
	if request.Action == "task.attach-install" {
		stage = "安装输入已绑定，可恢复任务"
	} else if request.Action == "task.pause" {
		stage = "设备准备已暂停"
	} else if start {
		stage = "设备准备已接受，后台继续执行"
	}
	// Waiting is a persisted, actionable task state, not a completed recipe.
	if errors.Is(err, provision.ErrWaiting) {
		err = nil
		stage = "设备准备暂停，需要补齐组件"
	}
	task := record.Task.Clone()
	event := uiapi.Event{Task: &task}
	if ctx.Err() == nil {
		snapshot, loadErr := b.Load(ctx)
		if loadErr == nil {
			event.Snapshot = &snapshot
			// A short step may already have finished since acceptance. Don't
			// overwrite the newer snapshot with a stale running event in the UI.
			if start && task.State == "running" {
				for _, current := range snapshot.Tasks {
					if current.ID == task.ID {
						task = current.Clone()
						break
					}
				}
			}
		} else {
			err = errors.Join(err, loadErr)
		}
	}
	if task.State == "completed" {
		stage = "设备已准备完成"
		if provision.MacBundle(record.Request) {
			stage = "macOS 引导载荷、UEFI 和私有写层已登记，待启动"
		} else if task.System == provision.MacOSARM64 {
			stage = "空白设备已登记，待安装 macOS"
		}
	}
	event.Stage, event.Detail = stage, task.Error
	return event, err
}
