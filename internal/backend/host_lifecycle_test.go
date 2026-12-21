package backend

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/backend/forwarder"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/observability"
)

func TestObservabilitySettingsFingerprintIgnoresRoutingAndModels(t *testing.T) {
	base := serverconfig.DefaultConfig()
	base.Observability.Mode = serverconfig.ObservabilityModeBasic
	base.Observability.RetentionDays = 7
	base.Observability.MaxDiskMB = 1024
	changed := base
	changed.Routing.Mode = "upstream"
	changed.HomeMetrics.IncludeCacheWriteInHitRate = true
	changed.ModelAdapters = []serverconfig.ModelAdapterConfig{{
		Type:    "openai",
		ModelID: "model-b",
	}}
	left := observabilitySettings(base)
	right := observabilitySettings(changed)
	if left.Metadata.ConfigFingerprint != right.Metadata.ConfigFingerprint {
		t.Fatalf("storage fingerprint changed with routing/model metadata: %q vs %q", left.Metadata.ConfigFingerprint, right.Metadata.ConfigFingerprint)
	}
	if left.RuntimeFingerprint == right.RuntimeFingerprint {
		t.Fatal("runtime fingerprint did not change with routing/model metadata")
	}
	storageChanged := base
	storageChanged.Observability.Mode = serverconfig.ObservabilityModeFull
	if observabilitySettings(base).Metadata.ConfigFingerprint == observabilitySettings(storageChanged).Metadata.ConfigFingerprint {
		t.Fatal("storage fingerprint ignored observability mode change")
	}
}

func TestHostSaveConfigDoesNotCancelActiveProviders(t *testing.T) {
	host := newLifecycleTestHost(t)
	var canceled atomic.Bool
	finish := host.BeginActiveProvider("save-config", func() { canceled.Store(true) })
	defer finish()
	if host.ActiveProviderCount() != 1 {
		t.Fatalf("active providers = %d, want 1", host.ActiveProviderCount())
	}
	first := host.Observability().Status()
	cfg := host.configs.Current()
	cfg.Routing.Mode = "upstream"
	if _, err := host.SaveConfig(context.Background(), cfg); err != nil {
		t.Fatalf("SaveConfig() error = %v", err)
	}
	if canceled.Load() {
		t.Fatal("SaveConfig canceled an in-flight provider")
	}
	if host.ActiveProviderCount() != 1 {
		t.Fatalf("active providers after SaveConfig = %d, want 1", host.ActiveProviderCount())
	}
	second := host.Observability().Status()
	if second.SessionID != first.SessionID {
		t.Fatalf("routing/model save rotated observability session: first=%+v second=%+v", first, second)
	}
	if host.LastShutdown().Reason != "" {
		t.Fatalf("SaveConfig entered shutdown path: %+v", host.LastShutdown())
	}
}

func TestHostStopDrainsThenCancelsProviders(t *testing.T) {
	t.Run("drain success", func(t *testing.T) {
		host := newLifecycleTestHost(t)
		var canceled atomic.Bool
		finish := host.BeginActiveProvider("drain-ok", func() { canceled.Store(true) })
		done := make(chan struct{})
		go func() {
			time.Sleep(20 * time.Millisecond)
			finish()
			close(done)
		}()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := host.StopWithCause(ctx, ShutdownCause{Reason: ShutdownReasonAppQuit, Initiator: ShutdownInitiatorTray}); err != nil {
			t.Fatalf("StopWithCause() error = %v", err)
		}
		<-done
		if canceled.Load() {
			t.Fatal("provider was canceled after draining")
		}
		report := host.LastShutdown()
		if report.Reason != ShutdownReasonAppQuit || report.Initiator != ShutdownInitiatorTray {
			t.Fatalf("shutdown report identity = %+v", report)
		}
		if report.ActiveProviderCount != 1 {
			t.Fatalf("active_provider_count = %d, want 1", report.ActiveProviderCount)
		}
		if report.CancelCount != 0 || report.Outcome != ShutdownOutcomeDrained {
			t.Fatalf("shutdown report = %+v", report)
		}
	})

	t.Run("drain timeout cancels", func(t *testing.T) {
		host := newLifecycleTestHost(t)
		host.runMu.Lock()
		host.drainTimeout = 40 * time.Millisecond
		host.runMu.Unlock()
		canceled := make(chan struct{})
		host.BeginActiveProvider("drain-timeout", func() { close(canceled) })
		// 调用方 deadline 覆盖整个 Stop；用 Host 级 drainTimeout 单独触发 drain 超时，
		// 保证背景关闭阶段仍有独立预算，与生产默认 5s drain + 2s background 契约一致。
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		started := time.Now()
		if err := host.StopWithCause(ctx, ShutdownCause{Reason: ShutdownReasonAppQuit, Initiator: ShutdownInitiatorOnShutdown}); err != nil {
			t.Fatalf("StopWithCause() error = %v", err)
		}
		select {
		case <-canceled:
		case <-time.After(time.Second):
			t.Fatal("provider was not canceled after drain timeout")
		}
		if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
			t.Fatalf("stop took %s, want bounded drain", elapsed)
		}
		report := host.LastShutdown()
		if report.CancelCount != 1 || report.Outcome != ShutdownOutcomeCanceled {
			t.Fatalf("shutdown report = %+v", report)
		}
		if report.ActiveProviderCount != 1 {
			t.Fatalf("active_provider_count = %d, want 1", report.ActiveProviderCount)
		}
		if !report.BackgroundWorkersExited {
			t.Fatalf("shutdown report = %+v, want background workers exited", report)
		}
	})

	t.Run("idempotent already stopped", func(t *testing.T) {
		host := newLifecycleTestHost(t)
		if err := host.Stop(context.Background()); err != nil {
			t.Fatalf("first Stop() error = %v", err)
		}
		if err := host.StopWithCause(context.Background(), ShutdownCause{Reason: ShutdownReasonAppQuit, Initiator: ShutdownInitiatorTray}); err != nil {
			t.Fatalf("second Stop() error = %v", err)
		}
		report := host.LastShutdown()
		if report.Outcome != ShutdownOutcomeAlreadyStopped {
			t.Fatalf("second stop outcome = %q, want %s", report.Outcome, ShutdownOutcomeAlreadyStopped)
		}
		if report.CancelCount != 0 {
			t.Fatalf("second stop cancel_count = %d", report.CancelCount)
		}
	})
}

func TestHostObservabilityRotationDoesNotCancelProviders(t *testing.T) {
	host := newLifecycleTestHost(t)
	var canceled atomic.Bool
	finish := host.BeginActiveProvider("rotate", func() { canceled.Store(true) })
	defer finish()
	first := host.Observability().Status()
	if err := host.Observability().Reconfigure(observability.Settings{
		Mode:               observability.ModeFull,
		RetentionDays:      7,
		MaxDiskMB:          1024,
		RuntimeFingerprint: "ignored",
	}); err != nil {
		t.Fatalf("Reconfigure() error = %v", err)
	}
	if canceled.Load() {
		t.Fatal("observability rotation canceled an in-flight provider")
	}
	second := host.Observability().Status()
	if second.SessionID == first.SessionID {
		t.Fatal("storage settings change did not rotate recorder")
	}
}

func stopHostOnCleanup(t *testing.T, host *Host) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := host.Stop(ctx); err != nil {
			t.Errorf("host.Stop() cleanup error = %v", err)
		}
	})
}

func TestHostStopClosesForwarderService(t *testing.T) {
	host := newLifecycleTestHost(t)
	module := host.agentModule
	if module == nil || module.Service == nil {
		t.Fatal("started host has no forwarder service")
	}
	if module.Service.IsClosed() {
		t.Fatal("forwarder service closed before host stop")
	}
	if err := host.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if !module.Service.IsClosed() {
		t.Fatal("host.Stop() did not close forwarder service through module.Close()")
	}
}

func TestHostRebuildClosesPreviousForwarderService(t *testing.T) {
	host := newLifecycleTestHost(t)
	previous := host.agentModule
	if previous == nil || previous.Service == nil {
		t.Fatal("started host has no forwarder service")
	}
	if err := host.rebuild(host.configs.Current()); err != nil {
		t.Fatalf("rebuild() error = %v", err)
	}
	if !previous.Service.IsClosed() {
		t.Fatal("host.rebuild() did not close previous forwarder service")
	}
	if host.agentModule == nil || host.agentModule.Service == nil || host.agentModule == previous {
		t.Fatal("host.rebuild() did not install a new forwarder module")
	}
	if host.agentModule.Service.IsClosed() {
		t.Fatal("new forwarder service is closed after rebuild")
	}
}

func TestHostRebuildMaintenanceRetriesHeldLock(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	historyRoot := appdata.HistoryRootPath()
	if err := os.MkdirAll(historyRoot, 0o755); err != nil {
		t.Fatalf("create history root: %v", err)
	}
	lockPath := filepath.Join(historyRoot, ".history-maintenance.lock")
	if err := os.WriteFile(lockPath, []byte(time.Now().UTC().Format(time.RFC3339Nano)), 0o600); err != nil {
		t.Fatalf("write held lock: %v", err)
	}
	legacyPath := filepath.Join(historyRoot, "legacy.json")
	if err := os.WriteFile(legacyPath, []byte("{}"), 0o644); err != nil {
		t.Fatalf("write legacy artifact: %v", err)
	}

	store := serverconfig.NewStore(filepath.Join(root, "config.yaml"), filepath.Join(root, "logs"))
	cfg := serverconfig.DefaultConfig()
	cfg.BackendListenAddr = mustFreeListenAddr(t)
	cfg.ProxyListenAddr = mustFreeListenAddr(t)
	if _, err := store.Save(context.Background(), cfg); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	host, err := NewHost(store, nil)
	if err != nil {
		t.Fatalf("NewHost() error = %v", err)
	}
	if err := host.Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() {
		_ = host.Stop(context.Background())
		_ = host.CloseObservability()
	})
	// 显式经过一次 Host rebuild：旧 Service 持锁/被 Close 取消，新 Service 必须接力重试。
	if err := host.rebuild(host.configs.Current()); err != nil {
		t.Fatalf("rebuild() error = %v", err)
	}
	time.Sleep(60 * time.Millisecond)
	if _, err := os.Stat(legacyPath); err != nil {
		t.Fatalf("legacy artifact changed while lock held: %v", err)
	}
	if err := os.Remove(lockPath); err != nil {
		t.Fatalf("release lock: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(legacyPath); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("rebuilt service history maintenance did not hand off after lock release")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHostStopReportsBackgroundWorkerDeadlineAndAllowsRepeatWait(t *testing.T) {
	host := newLifecycleTestHost(t)
	module := host.agentModule
	if module == nil || module.Service == nil {
		t.Fatal("started host has no forwarder service")
	}
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	module.Service.StartBackgroundWorkerForTest(func(context.Context) {
		close(started)
		<-release
		close(finished)
	})
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	startedAt := time.Now()
	err := host.Stop(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stop() error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(startedAt); elapsed > 500*time.Millisecond {
		t.Fatalf("Stop() waited %s, want bounded deadline", elapsed)
	}
	if !module.Service.IsClosed() {
		t.Fatal("Host.Stop() did not start forwarder stop")
	}
	if module.Service.BackgroundWorkersExited() {
		t.Fatal("Host.Stop() treated deadline expiry as background exit")
	}
	report := host.LastShutdown()
	if report.Outcome != ShutdownOutcomeTimedOut || report.BackgroundWorkersExited {
		t.Fatalf("shutdown report after timeout = %+v", report)
	}

	retryCtx, cancelRetry := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancelRetry()
	if err := host.Stop(retryCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("repeated Stop() error = %v, want context.DeadlineExceeded", err)
	}
	if module.Service.BackgroundWorkersExited() {
		t.Fatal("repeated Stop() marked stalled worker exited")
	}

	close(release)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("released background worker did not finish")
	}
	waitCtx, cancelWait := context.WithTimeout(context.Background(), time.Second)
	defer cancelWait()
	if err := host.Stop(waitCtx); err != nil {
		t.Fatalf("final Stop() error = %v", err)
	}
	if !module.Service.BackgroundWorkersExited() {
		t.Fatal("final Stop() did not observe background worker exit")
	}
	finalReport := host.LastShutdown()
	if finalReport.Outcome != ShutdownOutcomeAlreadyStopped || !finalReport.BackgroundWorkersExited {
		t.Fatalf("final shutdown report = %+v", finalReport)
	}
}

func TestHostConcurrentStopRespectsSecondDeadline(t *testing.T) {
	host := newLifecycleTestHost(t)
	module := host.agentModule
	if module == nil || module.Service == nil {
		t.Fatal("started host has no forwarder service")
	}
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	var releaseOnce sync.Once
	releaseWorker := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseWorker)
	module.Service.StartBackgroundWorkerForTest(func(context.Context) {
		close(started)
		<-release
		close(finished)
	})
	<-started

	firstDone := make(chan error, 1)
	go func() {
		firstDone <- host.Stop(context.Background())
	}()
	waitForHostStopInProgress(t, host, module)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	startedAt := time.Now()
	err := host.Stop(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second Stop() error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(startedAt); elapsed > 500*time.Millisecond {
		t.Fatalf("second Stop() waited %s, want its own short deadline", elapsed)
	}
	report := host.LastShutdown()
	if report.Outcome != ShutdownOutcomeTimedOut || report.BackgroundWorkersExited {
		t.Fatalf("second Stop() report = %+v, want timed_out with workers not exited", report)
	}

	releaseWorker()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("released background worker did not finish")
	}
	select {
	case err := <-firstDone:
		if err != nil {
			t.Fatalf("first Stop() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first Stop() did not finish after worker release")
	}
	finalCtx, cancelFinal := context.WithTimeout(context.Background(), time.Second)
	defer cancelFinal()
	if err := host.Stop(finalCtx); err != nil {
		t.Fatalf("final Stop() error = %v", err)
	}
	finalReport := host.LastShutdown()
	if finalReport.Outcome != ShutdownOutcomeAlreadyStopped || !finalReport.BackgroundWorkersExited {
		t.Fatalf("final shutdown report = %+v", finalReport)
	}
}

func TestHostRebuildTracksBlockedPreviousModule(t *testing.T) {
	host := newLifecycleTestHost(t)
	previous := host.agentModule
	if previous == nil || previous.Service == nil {
		t.Fatal("started host has no forwarder service")
	}
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	var releaseOnce sync.Once
	releaseWorker := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseWorker)
	previous.Service.StartBackgroundWorkerForTest(func(context.Context) {
		close(started)
		<-release
		close(finished)
	})
	<-started

	rebuildStarted := time.Now()
	if err := host.rebuild(host.configs.Current()); err != nil {
		t.Fatalf("rebuild() error = %v", err)
	}
	if elapsed := time.Since(rebuildStarted); elapsed > 500*time.Millisecond {
		t.Fatalf("rebuild() waited %s for a blocked previous worker", elapsed)
	}
	if !previous.Service.IsClosed() {
		t.Fatal("rebuild() did not start closing previous forwarder service")
	}
	if !hostHasPendingCloseModule(host, previous) {
		t.Fatal("rebuild() did not track blocked previous module as pending close")
	}

	stopCtx, cancelStop := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelStop()
	if err := host.Stop(stopCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stop() error = %v, want context.DeadlineExceeded", err)
	}
	if previous.Service.BackgroundWorkersExited() {
		t.Fatal("previous service marked exited while its worker is still blocked")
	}
	report := host.LastShutdown()
	if report.Outcome != ShutdownOutcomeTimedOut || report.BackgroundWorkersExited {
		t.Fatalf("shutdown report = %+v, want timed_out and background workers not exited", report)
	}

	releaseWorker()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("released previous worker did not finish")
	}
	finalCtx, cancelFinal := context.WithTimeout(context.Background(), time.Second)
	defer cancelFinal()
	if err := host.Stop(finalCtx); err != nil {
		t.Fatalf("final Stop() error = %v", err)
	}
	if !previous.Service.BackgroundWorkersExited() {
		t.Fatal("final Stop() did not observe previous worker exit")
	}
	finalReport := host.LastShutdown()
	if finalReport.Outcome != ShutdownOutcomeAlreadyStopped || !finalReport.BackgroundWorkersExited {
		t.Fatalf("final shutdown report = %+v", finalReport)
	}
	if hostHasPendingCloseModule(host, previous) {
		t.Fatal("final Stop() left exited previous module in pending list")
	}
}

func TestHostStopSharesBackgroundBudgetAcrossPendingModules(t *testing.T) {
	host := newLifecycleTestHost(t)
	host.runMu.Lock()
	host.backgroundCloseBudget = 120 * time.Millisecond
	host.runMu.Unlock()
	releaseWorkers := make([]func(), 0, 2)
	finishedWorkers := make([]chan struct{}, 0, 2)
	startSlowWorker := func(module *forwarder.Module) {
		started := make(chan struct{})
		release := make(chan struct{})
		finished := make(chan struct{})
		var releaseOnce sync.Once
		releaseWorker := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(releaseWorker)
		module.Service.StartBackgroundWorkerForTest(func(context.Context) {
			close(started)
			<-release
			close(finished)
		})
		<-started
		releaseWorkers = append(releaseWorkers, releaseWorker)
		finishedWorkers = append(finishedWorkers, finished)
	}
	moduleA := host.agentModule
	startSlowWorker(moduleA)
	if err := host.rebuild(host.configs.Current()); err != nil {
		t.Fatalf("first rebuild() error = %v", err)
	}
	moduleB := host.agentModule
	startSlowWorker(moduleB)
	if err := host.rebuild(host.configs.Current()); err != nil {
		t.Fatalf("second rebuild() error = %v", err)
	}

	startedAt := time.Now()
	err := host.Stop(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stop() error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(startedAt); elapsed > 700*time.Millisecond {
		t.Fatalf("Stop() waited %s for two pending modules, want shared bounded budget", elapsed)
	}
	if moduleA.Service.BackgroundWorkersExited() || moduleB.Service.BackgroundWorkersExited() {
		t.Fatal("Stop() reported blocked pending module exited")
	}
	report := host.LastShutdown()
	if report.Outcome != ShutdownOutcomeTimedOut || report.BackgroundWorkersExited {
		t.Fatalf("shutdown report = %+v, want timed_out and background workers not exited", report)
	}

	for _, release := range releaseWorkers {
		release()
	}
	for _, finished := range finishedWorkers {
		select {
		case <-finished:
		case <-time.After(time.Second):
			t.Fatal("released pending worker did not finish")
		}
	}
	finalCtx, cancelFinal := context.WithTimeout(context.Background(), time.Second)
	defer cancelFinal()
	if err := host.Stop(finalCtx); err != nil {
		t.Fatalf("final Stop() error = %v", err)
	}
	if !moduleA.Service.BackgroundWorkersExited() || !moduleB.Service.BackgroundWorkersExited() {
		t.Fatal("final Stop() did not observe both pending modules exit")
	}
}

func TestHostStopMergePreservesParallelRebuildPending(t *testing.T) {
	host := newLifecycleTestHost(t)
	moduleA := host.agentModule
	startedA := make(chan struct{})
	releaseA := make(chan struct{})
	finishedA := make(chan struct{})
	var releaseAOnce sync.Once
	releaseWorkerA := func() { releaseAOnce.Do(func() { close(releaseA) }) }
	t.Cleanup(releaseWorkerA)
	moduleA.Service.StartBackgroundWorkerForTest(func(context.Context) {
		close(startedA)
		<-releaseA
		close(finishedA)
	})
	<-startedA

	firstDone := make(chan error, 1)
	go func() {
		firstDone <- host.Stop(context.Background())
	}()
	waitForHostStopInProgress(t, host, moduleA)

	// Stop 已释放 runMu 等待 moduleA；并行 rebuild 创建并替换模块，第二次 rebuild 把阻塞的 moduleB 登记为 pending。
	if err := host.rebuild(host.configs.Current()); err != nil {
		t.Fatalf("parallel rebuild() error = %v", err)
	}
	moduleB := host.agentModule
	startedB := make(chan struct{})
	releaseB := make(chan struct{})
	finishedB := make(chan struct{})
	var releaseBOnce sync.Once
	releaseWorkerB := func() { releaseBOnce.Do(func() { close(releaseB) }) }
	t.Cleanup(releaseWorkerB)
	moduleB.Service.StartBackgroundWorkerForTest(func(context.Context) {
		close(startedB)
		<-releaseB
		close(finishedB)
	})
	<-startedB
	if err := host.rebuild(host.configs.Current()); err != nil {
		t.Fatalf("second parallel rebuild() error = %v", err)
	}
	if !hostHasPendingCloseModule(host, moduleB) {
		t.Fatal("parallel rebuild did not register blocked module as pending")
	}

	releaseWorkerA()
	select {
	case <-finishedA:
	case <-time.After(time.Second):
		t.Fatal("moduleA worker did not finish")
	}
	select {
	case err := <-firstDone:
		if err != nil {
			t.Fatalf("first Stop() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first Stop() did not finish after moduleA release")
	}
	if !hostHasPendingCloseModule(host, moduleB) {
		t.Fatal("first Stop() overwrote pending module registered by parallel rebuild")
	}
	if report := host.LastShutdown(); report.BackgroundWorkersExited {
		t.Fatalf("first Stop() misreported background workers exited with pending moduleB: %+v", report)
	}

	retryCtx, cancelRetry := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelRetry()
	if err := host.Stop(retryCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("retry Stop() error = %v, want context.DeadlineExceeded for pending moduleB", err)
	}
	if moduleB.Service.BackgroundWorkersExited() {
		t.Fatal("retry Stop() marked blocked moduleB exited")
	}

	releaseWorkerB()
	select {
	case <-finishedB:
	case <-time.After(time.Second):
		t.Fatal("moduleB worker did not finish")
	}
	finalCtx, cancelFinal := context.WithTimeout(context.Background(), time.Second)
	defer cancelFinal()
	if err := host.Stop(finalCtx); err != nil {
		t.Fatalf("final Stop() error = %v", err)
	}
	if !moduleB.Service.BackgroundWorkersExited() {
		t.Fatal("final Stop() did not observe moduleB worker exit")
	}
	if hostHasPendingCloseModule(host, moduleB) {
		t.Fatal("final Stop() left moduleB in pending list")
	}
	finalReport := host.LastShutdown()
	if finalReport.Outcome != ShutdownOutcomeAlreadyStopped || !finalReport.BackgroundWorkersExited {
		t.Fatalf("final shutdown report = %+v", finalReport)
	}
}

func waitForHostStopInProgress(t *testing.T, host *Host, module *forwarder.Module) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		host.runMu.RLock()
		inProgress := host.stopInProgress != nil
		host.runMu.RUnlock()
		if inProgress && module != nil && module.Service != nil && module.Service.IsClosed() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("host Stop() did not enter in-progress waiting state")
		}
		time.Sleep(time.Millisecond)
	}
}

func hostHasPendingCloseModule(host *Host, target *forwarder.Module) bool {
	host.runMu.RLock()
	defer host.runMu.RUnlock()
	for _, pending := range host.pendingCloseModules {
		if pending == target {
			return true
		}
	}
	return false
}

func newLifecycleTestHost(t *testing.T) *Host {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	store := serverconfig.NewStore(filepath.Join(root, "config.yaml"), filepath.Join(root, "logs"))
	cfg := serverconfig.DefaultConfig()
	cfg.BackendListenAddr = mustFreeListenAddr(t)
	cfg.ProxyListenAddr = mustFreeListenAddr(t)
	if _, err := store.Save(context.Background(), cfg); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	host, err := NewHost(store, nil)
	if err != nil {
		t.Fatalf("NewHost() error = %v", err)
	}
	if err := host.Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() {
		_ = host.Stop(context.Background())
		_ = host.CloseObservability()
	})
	return host
}

func mustFreeListenAddr(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	return addr
}
