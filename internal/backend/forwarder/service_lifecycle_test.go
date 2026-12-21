package forwarder

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestModuleCloseClosesService(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	module := NewModule(filepath.Join(home, "history"), nil)
	if module == nil || module.Service == nil {
		t.Fatal("NewModule() returned no service")
	}
	if module.Service.IsClosed() {
		t.Fatal("service closed before Module.Close()")
	}
	module.Close()
	if !module.Service.IsClosed() {
		t.Fatal("Module.Close() did not close service")
	}
	module.Close()
}

func TestServiceCloseCancelsAndWaitsForBackgroundWorker(t *testing.T) {
	service := &Service{}
	ctx, cancel := context.WithCancel(context.Background())
	service.backgroundCtx = ctx
	service.backgroundCancel = cancel
	started := make(chan struct{})
	finished := make(chan struct{})
	service.startBackgroundWorker(func(workerCtx context.Context) {
		close(started)
		<-workerCtx.Done()
		close(finished)
	})
	<-started

	service.Close()
	select {
	case <-finished:
	default:
		t.Fatal("Service.Close() returned before background worker finished")
	}
	if !service.IsClosed() {
		t.Fatal("Service.Close() did not mark service closed")
	}
	service.Close()
}

func TestServiceClosePreventsLateWorkerStart(t *testing.T) {
	service := &Service{}
	ctx, cancel := context.WithCancel(context.Background())
	service.backgroundCtx = ctx
	service.backgroundCancel = cancel
	service.Close()
	started := make(chan struct{}, 1)
	service.startBackgroundWorker(func(context.Context) {
		started <- struct{}{}
	})
	select {
	case <-started:
		t.Fatal("background worker started after Service.Close()")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestServiceCloseWaitIsBounded(t *testing.T) {
	service := &Service{backgroundCloseTimeout: 50 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	service.backgroundCtx = ctx
	service.backgroundCancel = cancel
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	service.startBackgroundWorker(func(context.Context) {
		close(started)
		<-release
		close(finished)
	})
	<-started

	startedAt := time.Now()
	service.Close()
	if elapsed := time.Since(startedAt); elapsed > time.Second {
		t.Fatalf("Service.Close() waited %s, want bounded wait", elapsed)
	}
	select {
	case <-finished:
		t.Fatal("blocked worker finished unexpectedly")
	default:
	}
	close(release)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("released worker did not finish")
	}
}

func TestServiceCloseContextReportsTimeoutAndAllowsRepeatedWait(t *testing.T) {
	service := &Service{backgroundCloseTimeout: 40 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	service.backgroundCtx = ctx
	service.backgroundCancel = cancel
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	service.startBackgroundWorker(func(context.Context) {
		close(started)
		<-release
		close(finished)
	})
	<-started

	deadlineCtx, cancelDeadline := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancelDeadline()
	startedAt := time.Now()
	err := service.CloseContext(deadlineCtx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("CloseContext() error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(startedAt); elapsed > 500*time.Millisecond {
		t.Fatalf("CloseContext() waited %s, want bounded deadline", elapsed)
	}
	if !service.IsClosed() {
		t.Fatal("CloseContext() did not start stop")
	}
	if service.BackgroundWorkersExited() {
		t.Fatal("CloseContext() marked background workers exited before they finished")
	}

	// 第一次超时后再次等待仍受新 context 限制，且不能把超时当作已退出。
	retryCtx, cancelRetry := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelRetry()
	if err := service.CloseContext(retryCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second CloseContext() error = %v, want context.DeadlineExceeded", err)
	}
	if service.BackgroundWorkersExited() {
		t.Fatal("repeated CloseContext() marked stalled worker exited")
	}

	close(release)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("released worker did not finish")
	}
	waitCtx, cancelWait := context.WithTimeout(context.Background(), time.Second)
	defer cancelWait()
	if err := service.CloseContext(waitCtx); err != nil {
		t.Fatalf("final CloseContext() error = %v", err)
	}
	if !service.BackgroundWorkersExited() {
		t.Fatal("final CloseContext() did not observe worker exit")
	}
	// 已退出后重复等待即使 context 已取消也应立即成功。
	canceledCtx, cancelCanceled := context.WithCancel(context.Background())
	cancelCanceled()
	if err := service.CloseContext(canceledCtx); err != nil {
		t.Fatalf("CloseContext() after exit error = %v", err)
	}
}

func TestServiceCloseContextBoundsDebugFlush(t *testing.T) {
	// 用挂起的 done 模拟诊断写入器正在等磁盘，而不是依赖真实磁盘时序。
	sink := &debugSink{stop: make(chan struct{}), done: make(chan struct{})}
	service := &Service{debug: &debugRecorder{sink: sink}}
	released := false
	defer func() {
		if !released {
			close(sink.done)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- service.CloseContext(ctx) }()
	select {
	case <-sink.stop:
	case <-time.After(time.Second):
		t.Fatal("diagnostic writer was not asked to close")
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("CloseContext() error = %v, want context.DeadlineExceeded", err)
		}
	case <-time.After(time.Second):
		t.Fatal("CloseContext() blocked on the diagnostic writer after its deadline")
	}
	if service.BackgroundWorkersExited() {
		t.Fatal("diagnostic writer was still running when close reported completion")
	}

	close(sink.done)
	released = true
	retryCtx, cancelRetry := context.WithTimeout(context.Background(), time.Second)
	defer cancelRetry()
	if err := service.CloseContext(retryCtx); err != nil {
		t.Fatalf("CloseContext() after diagnostic writer exited: %v", err)
	}
	if !service.BackgroundWorkersExited() {
		t.Fatal("close did not observe diagnostic writer exit")
	}
}

func TestServiceBackgroundWaitIsBoundedWithoutCallerDeadline(t *testing.T) {
	service := &Service{backgroundCloseTimeout: 30 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	service.backgroundCtx = ctx
	service.backgroundCancel = cancel
	started := make(chan struct{})
	release := make(chan struct{})
	service.startBackgroundWorker(func(context.Context) {
		close(started)
		<-release
	})
	<-started
	defer close(release)

	startedAt := time.Now()
	err := service.CloseContext(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("CloseContext() error = %v, want bounded DeadlineExceeded", err)
	}
	if elapsed := time.Since(startedAt); elapsed > 500*time.Millisecond {
		t.Fatalf("CloseContext() waited %s, want bounded wait", elapsed)
	}
	if service.BackgroundWorkersExited() {
		t.Fatal("bounded timeout reported workers exited")
	}
}

func TestHistoryMaintenanceRetriesAfterHeldLockReleased(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	releaseLock, ok, err := acquireHistoryMaintenanceLock(root)
	if err != nil || !ok {
		t.Fatalf("acquireHistoryMaintenanceLock() ok=%v err=%v", ok, err)
	}
	legacyPath := filepath.Join(root, "legacy.json")
	if err := os.WriteFile(legacyPath, []byte("{}"), 0o644); err != nil {
		t.Fatalf("write legacy artifact: %v", err)
	}
	service := &Service{store: NewConversationFileStore(root)}
	ctx, cancel := context.WithCancel(context.Background())
	service.backgroundCtx = ctx
	service.backgroundCancel = cancel
	service.startHistoryMaintenance()
	t.Cleanup(service.Close)

	// 持锁期间新 worker 只能等待重试，不应退出。
	time.Sleep(60 * time.Millisecond)
	if _, err := os.Stat(legacyPath); err != nil {
		t.Fatalf("legacy artifact changed while lock held: %v", err)
	}
	releaseLock()

	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(legacyPath); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("history maintenance did not retry after lock release")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHistoryMaintenanceContextCanceledSkipsFilesystemWork(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	service := &Service{store: NewConversationFileStore(root)}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := service.runHistoryMaintenanceContext(ctx); err != nil {
		t.Fatalf("runHistoryMaintenanceContext() error = %v", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("canceled maintenance touched history root, stat err=%v", err)
	}
}

func TestScanRecoveryContextCanceled(t *testing.T) {
	store := NewSubagentRunStore(t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.ScanRecoveryContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("ScanRecoveryContext() error = %v, want context.Canceled", err)
	}
}
