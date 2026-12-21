package backend

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"

	"cursor/internal/ads"
	"cursor/internal/appdata"
	"cursor/internal/backend/forwarder"
	"cursor/internal/backend/server"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/backend/server/upstream"
	"cursor/internal/buildinfo"
	"cursor/internal/logger"
	"cursor/internal/netproxy"
	"cursor/internal/observability"
	legacyruntime "cursor/internal/runtime"
	"cursor/internal/subscriptionauth"
)

const healthPath = "/healthz"

const tabServerBaseURL = "https://tab.leokun.cn"

const (
	shutdownDrainTimeout           = 5 * time.Second
	shutdownBackgroundCloseTimeout = 2 * time.Second
)

const (
	ShutdownReasonAppQuit     = "app_quit"
	ShutdownReasonServiceStop = "service_stop"

	ShutdownInitiatorTray        = "tray"
	ShutdownInitiatorOnShutdown  = "on_shutdown"
	ShutdownInitiatorStopProxy   = "stop_proxy"
	ShutdownInitiatorStartFail   = "start_fail"
	ShutdownInitiatorWindowClose = "window_close"

	ShutdownOutcomeDrained        = "drained"
	ShutdownOutcomeCanceled       = "canceled"
	ShutdownOutcomeAlreadyStopped = "already_stopped"
	ShutdownOutcomeTimedOut       = "timed_out"
	ShutdownOutcomeError          = "error"
)

type ShutdownCause struct {
	Reason    string
	Initiator string
}

type ShutdownReport struct {
	Reason                  string
	Initiator               string
	ActiveProviderCount     int
	DrainDuration           time.Duration
	CancelCount             int
	Outcome                 string
	BackgroundWorkersExited bool
}

type Host struct {
	store              *serverconfig.Store
	listenAddr         string
	configs            *serverconfig.Manager
	observability      *observability.Controller
	stopConfigObserver func()
	healthHTTP         *http.Client
	controlPlaneAuth   upstream.AuthorizationProvider
	credentials        subscriptionauth.CredentialResolver

	runMu                 sync.RWMutex
	stopInProgress        chan struct{}
	drainTimeout          time.Duration
	backgroundCloseBudget time.Duration
	httpServer            *http.Server
	agentModule           *forwarder.Module
	// pendingCloseModules 保留已开始停止但后台任务尚未确认退出的模块，
	// 使重复 Stop / 后续 wait 能继续等待同一批后台任务。
	pendingCloseModules []*forwarder.Module
	agentSessions       *upstream.AgentSessionStore // Shared by handlers across configuration rebuilds.

	lastRunErr error

	mux http.Handler

	lastShutdown ShutdownReport
}

func NewHost(store *serverconfig.Store, controlPlaneAuth upstream.AuthorizationProvider, credentials ...subscriptionauth.CredentialResolver) (*Host, error) {
	if store == nil {
		return nil, fmt.Errorf("backend config store is required")
	}
	configs, err := serverconfig.NewManager(context.Background(), store)
	if err != nil {
		return nil, err
	}
	cfg := configs.Current()
	var creds subscriptionauth.CredentialResolver
	if len(credentials) > 0 {
		creds = credentials[0]
	}
	host := &Host{
		store:            store,
		listenAddr:       cfg.BackendListenAddr,
		configs:          configs,
		healthHTTP:       newLoopbackHTTPClient(),
		controlPlaneAuth: controlPlaneAuth,
		credentials:      creds,
	}
	controller, observabilityErr := observability.NewControllerWithHumanSink(
		store.LogsRoot(),
		observabilitySettings(cfg),
		logObservabilityEvent,
	)
	if observabilityErr != nil {
		logger.Errorf("初始化链路日志采集失败 error_category=recorder_init_failed")
	} else {
		host.observability = controller
		// logger.Init runs before the config is known; now that the controller
		// holds the real observability budget, enable application file output so
		// every app log byte shares the same normal partition as traces.
		logger.ConfigureAppLogWriter(controller)
	}
	netproxy.SetGlobal(cfg.OutboundProxy)
	unsubProxy := configs.Subscribe(func(next serverconfig.Config) {
		netproxy.SetGlobal(next.OutboundProxy)
		if host.observability != nil {
			if err := host.observability.Reconfigure(observabilitySettings(next)); err != nil {
				logger.Errorf("更新链路日志采集配置失败 error_category=recorder_reconfigure_failed")
			}
		}
	})
	host.stopConfigObserver = unsubProxy
	if err := host.rebuild(cfg); err != nil {
		if host.stopConfigObserver != nil {
			host.stopConfigObserver()
		}
		_ = controller.Close()
		return nil, err
	}
	return host, nil
}

func (host *Host) ConfigManager() *serverconfig.Manager {
	if host == nil {
		return nil
	}
	return host.configs
}

func (host *Host) CredentialResolver() subscriptionauth.CredentialResolver {
	if host == nil {
		return nil
	}
	return host.credentials
}

func (host *Host) Observability() *observability.Controller {
	if host == nil {
		return nil
	}
	return host.observability
}

func (host *Host) CloseObservability() error {
	if host == nil {
		return nil
	}
	if host.stopConfigObserver != nil {
		host.stopConfigObserver()
		host.stopConfigObserver = nil
	}
	return host.observability.Close()
}

func (host *Host) LoadConfig(ctx context.Context) (serverconfig.Config, error) {
	if host == nil || host.configs == nil {
		return serverconfig.DefaultConfig(), nil
	}
	return host.configs.Load(ctx)
}

func (host *Host) SaveConfig(ctx context.Context, cfg serverconfig.Config) (serverconfig.Config, error) {
	if host == nil || host.configs == nil {
		return serverconfig.Config{}, fmt.Errorf("backend config manager is not initialized")
	}
	normalized, err := host.configs.SaveUserConfig(ctx, cfg)
	if err != nil {
		return serverconfig.Config{}, err
	}
	if host.httpServer == nil {
		if rebuildErr := host.rebuild(normalized); rebuildErr != nil {
			return serverconfig.Config{}, rebuildErr
		}
	}
	return normalized, nil
}

func (host *Host) ReplaceConfig(ctx context.Context, cfg serverconfig.Config) (serverconfig.Config, error) {
	if host == nil || host.configs == nil {
		return serverconfig.Config{}, fmt.Errorf("backend config manager is not initialized")
	}
	normalized, err := host.configs.Save(ctx, cfg)
	if err != nil {
		return serverconfig.Config{}, err
	}
	if host.httpServer == nil {
		if rebuildErr := host.rebuild(normalized); rebuildErr != nil {
			return serverconfig.Config{}, rebuildErr
		}
	}
	return normalized, nil
}

func (host *Host) ListenAddr() string {
	if host == nil {
		return ""
	}
	host.runMu.RLock()
	defer host.runMu.RUnlock()
	return host.listenAddr
}

func (host *Host) BaseURL() string {
	listenAddr := strings.TrimSpace(host.ListenAddr())
	if listenAddr == "" {
		return ""
	}
	return "http://" + listenAddr
}

func (host *Host) IsRunning() bool {
	if host == nil {
		return false
	}
	host.runMu.RLock()
	defer host.runMu.RUnlock()
	return host.httpServer != nil
}

func (host *Host) LastRunError() error {
	if host == nil {
		return nil
	}
	host.runMu.RLock()
	defer host.runMu.RUnlock()
	return host.lastRunErr
}

func (host *Host) Start() error {
	if host == nil {
		return fmt.Errorf("backend host is nil")
	}
	cfg := host.configs.Current()

	host.runMu.Lock()
	defer host.runMu.Unlock()
	if host.httpServer != nil {
		return fmt.Errorf("backend is already running")
	}
	if err := host.rebuildLocked(cfg); err != nil {
		return err
	}

	httpServer := &http.Server{
		Addr:              host.listenAddr,
		Handler:           host.mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	listener, err := net.Listen("tcp", host.listenAddr)
	if err != nil {
		host.lastRunErr = fmt.Errorf("监听内置后端 %s 失败: %w", host.listenAddr, err)
		return host.lastRunErr
	}
	host.listenAddr = listener.Addr().String()
	host.httpServer = httpServer
	host.lastRunErr = nil
	logger.Infof("内置后端监听成功 listen_addr=%s", host.listenAddr)

	go func(serverInstance *http.Server, serverListener net.Listener) {
		logger.Infof("内置后端开始提供服务 listen_addr=%s", serverListener.Addr().String())
		if err := serverInstance.Serve(serverListener); err != nil && err != http.ErrServerClosed {
			runErr := fmt.Errorf("内置后端在 %s 上异常退出: %w", serverListener.Addr().String(), err)
			host.runMu.Lock()
			if host.httpServer == serverInstance {
				host.httpServer = nil
			}
			host.lastRunErr = runErr
			host.runMu.Unlock()
			logger.Errorf("%v", runErr)
		}
	}(httpServer, listener)
	return nil
}

func (host *Host) Stop(ctx context.Context) error {
	return host.StopWithCause(ctx, ShutdownCause{
		Reason:    ShutdownReasonServiceStop,
		Initiator: ShutdownInitiatorStopProxy,
	})
}

func (host *Host) StopWithCause(ctx context.Context, cause ShutdownCause) error {
	if host == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(cause.Reason) == "" {
		cause.Reason = ShutdownReasonServiceStop
	}
	if strings.TrimSpace(cause.Initiator) == "" {
		cause.Initiator = ShutdownInitiatorStopProxy
	}

	startedAt := time.Now()
	var (
		serverInstance        *http.Server
		module                *forwarder.Module
		pendingModules        []*forwarder.Module
		drainTimeout          time.Duration
		backgroundCloseBudget time.Duration
		stopDone              chan struct{}
	)
	for {
		host.runMu.Lock()
		if inProgress := host.stopInProgress; inProgress != nil {
			host.runMu.Unlock()
			select {
			case <-inProgress:
				continue
			case <-ctx.Done():
				err := ctx.Err()
				host.recordShutdown(cause, 0, time.Since(startedAt), 0, ShutdownOutcomeTimedOut, false)
				return err
			}
		}
		stopDone = make(chan struct{})
		host.stopInProgress = stopDone
		serverInstance = host.httpServer
		module = host.agentModule
		host.httpServer = nil
		host.agentModule = nil
		pendingModules = append([]*forwarder.Module(nil), host.pendingCloseModules...)
		if module != nil {
			pendingModules = appendPendingCloseModule(pendingModules, module)
			host.pendingCloseModules = append([]*forwarder.Module(nil), pendingModules...)
		}
		drainTimeout = host.drainTimeout
		backgroundCloseBudget = host.backgroundCloseBudget
		host.runMu.Unlock()
		break
	}
	defer func() {
		host.runMu.Lock()
		if host.stopInProgress == stopDone {
			host.stopInProgress = nil
		}
		close(stopDone)
		host.runMu.Unlock()
	}()

	if drainTimeout <= 0 {
		drainTimeout = shutdownDrainTimeout
	}
	drainCtx, cancelDrain := context.WithTimeout(ctx, drainTimeout)
	defer cancelDrain()

	if serverInstance == nil && module == nil && len(pendingModules) == 0 {
		host.recordShutdown(cause, 0, time.Since(startedAt), 0, ShutdownOutcomeAlreadyStopped, true)
		return nil
	}

	activeCount := 0
	if module != nil {
		activeCount = module.ActiveProviderCount()
	}
	// 后台维护/恢复任务与活跃 provider drain 相互独立：先启动后台停止，
	// 让其在 drain 期间退出，随后再在同一 context/deadline 内等待并如实报告结果。
	for _, pendingModule := range pendingModules {
		if pendingModule != nil {
			pendingModule.BeginClose()
		}
	}

	var shutdownErr error
	if serverInstance != nil {
		shutdownErr = serverInstance.Shutdown(drainCtx)
	}
	if module != nil {
		module.WaitForProvidersIdle(drainCtx)
	}

	cancelCount := 0
	if module != nil && module.ActiveProviderCount() > 0 {
		cancelCount = module.CancelActiveProviders(shutdownCancelMessage(cause))
	}

	backgroundBudget := backgroundCloseBudget
	if backgroundBudget <= 0 {
		backgroundBudget = shutdownBackgroundCloseTimeout
	}
	planCtx, cancelBackground := context.WithTimeout(ctx, backgroundBudget)
	defer cancelBackground()

	var backgroundErr error
	stillPending := make([]*forwarder.Module, 0, len(pendingModules))
	for _, pendingModule := range pendingModules {
		if pendingModule == nil {
			continue
		}
		if err := pendingModule.CloseContext(planCtx); err != nil {
			stillPending = append(stillPending, pendingModule)
			backgroundErr = errors.Join(backgroundErr, err)
		}
	}
	host.runMu.Lock()
	finalPending := mergePendingCloseModules(host.pendingCloseModules, pendingModules, stillPending)
	if len(finalPending) == 0 {
		host.pendingCloseModules = nil
	} else {
		host.pendingCloseModules = finalPending
	}
	host.runMu.Unlock()
	if serverInstance != nil {
		_ = serverInstance.Close()
	}

	backgroundExited := len(finalPending) == 0
	drainDuration := time.Since(startedAt)
	outcome := ShutdownOutcomeDrained
	if serverInstance == nil && module == nil && backgroundExited {
		outcome = ShutdownOutcomeAlreadyStopped
	}
	if cancelCount > 0 {
		outcome = ShutdownOutcomeCanceled
	}
	if shutdownErr != nil && !isIgnorableShutdownError(shutdownErr) {
		outcome = ShutdownOutcomeError
	}
	if backgroundErr != nil && outcome != ShutdownOutcomeError {
		if errors.Is(backgroundErr, context.DeadlineExceeded) || errors.Is(backgroundErr, context.Canceled) {
			outcome = ShutdownOutcomeTimedOut
		} else {
			outcome = ShutdownOutcomeError
		}
	}
	host.recordShutdown(cause, activeCount, drainDuration, cancelCount, outcome, backgroundExited)
	resultErr := shutdownErr
	if resultErr != nil && isIgnorableShutdownError(resultErr) {
		resultErr = nil
	}
	if backgroundErr != nil {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, backgroundErr)
		} else {
			resultErr = backgroundErr
		}
	}
	return resultErr
}

func appendPendingCloseModule(modules []*forwarder.Module, module *forwarder.Module) []*forwarder.Module {
	if module == nil {
		return modules
	}
	for _, existing := range modules {
		if existing == module {
			return modules
		}
	}
	return append(modules, module)
}

func mergePendingCloseModules(current, snapshot, stillPending []*forwarder.Module) []*forwarder.Module {
	result := make([]*forwarder.Module, 0, len(stillPending)+len(current))
	seen := make(map[*forwarder.Module]struct{}, len(stillPending)+len(current))
	for _, module := range stillPending {
		if module == nil {
			continue
		}
		if _, ok := seen[module]; ok {
			continue
		}
		result = append(result, module)
		seen[module] = struct{}{}
	}
	inSnapshot := make(map[*forwarder.Module]struct{}, len(snapshot))
	for _, module := range snapshot {
		if module != nil {
			inSnapshot[module] = struct{}{}
		}
	}
	for _, module := range current {
		if module == nil {
			continue
		}
		if _, ok := seen[module]; ok {
			continue
		}
		// 本次 Stop 快照里的模块已经由上面的等待结果决定去留。
		if _, ok := inSnapshot[module]; ok {
			continue
		}
		// 保留并行 rebuild 新登记且尚未退出的模块。
		if module.BackgroundWorkersExited() {
			continue
		}
		result = append(result, module)
		seen[module] = struct{}{}
	}
	return result
}

func (host *Host) trackPendingCloseModuleLocked(module *forwarder.Module) {
	if host == nil || module == nil {
		return
	}
	host.pendingCloseModules = appendPendingCloseModule(host.pendingCloseModules, module)
}

func (host *Host) removePendingCloseModuleLocked(module *forwarder.Module) {
	if host == nil || module == nil {
		return
	}
	filtered := host.pendingCloseModules[:0]
	for _, pending := range host.pendingCloseModules {
		if pending != nil && pending != module {
			filtered = append(filtered, pending)
		}
	}
	if len(filtered) == 0 {
		host.pendingCloseModules = nil
		return
	}
	host.pendingCloseModules = append([]*forwarder.Module(nil), filtered...)
}

func (host *Host) finishPendingModuleClose(module *forwarder.Module) {
	if host == nil || module == nil {
		return
	}
	if err := module.CloseContext(context.Background()); err != nil {
		return
	}
	host.runMu.Lock()
	host.removePendingCloseModuleLocked(module)
	host.runMu.Unlock()
}

func isIgnorableShutdownError(err error) bool {
	return err == nil ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, http.ErrServerClosed)
}

func (host *Host) LastShutdown() ShutdownReport {
	if host == nil {
		return ShutdownReport{}
	}
	host.runMu.RLock()
	defer host.runMu.RUnlock()
	return host.lastShutdown
}

func (host *Host) ActiveProviderCount() int {
	if host == nil {
		return 0
	}
	host.runMu.RLock()
	module := host.agentModule
	host.runMu.RUnlock()
	if module == nil {
		return 0
	}
	return module.ActiveProviderCount()
}

func (host *Host) BeginActiveProvider(requestID string, onCancel func()) (finish func()) {
	finish = func() {}
	if host == nil {
		return finish
	}
	host.runMu.RLock()
	module := host.agentModule
	host.runMu.RUnlock()
	if module == nil || module.Service == nil {
		return finish
	}
	return module.Service.BeginActiveProvider(requestID, onCancel)
}

func shutdownCancelMessage(cause ShutdownCause) string {
	return fmt.Sprintf("shutdown reason=%s initiator=%s", strings.TrimSpace(cause.Reason), strings.TrimSpace(cause.Initiator))
}

func (host *Host) recordShutdown(cause ShutdownCause, activeCount int, drainDuration time.Duration, cancelCount int, outcome string, backgroundWorkersExited bool) {
	report := ShutdownReport{
		Reason:                  cause.Reason,
		Initiator:               cause.Initiator,
		ActiveProviderCount:     activeCount,
		DrainDuration:           drainDuration,
		CancelCount:             cancelCount,
		Outcome:                 outcome,
		BackgroundWorkersExited: backgroundWorkersExited,
	}
	host.runMu.Lock()
	host.lastShutdown = report
	host.runMu.Unlock()

	drainMS := drainDuration.Milliseconds()
	logger.Infof(
		"backend shutdown reason=%s initiator=%s active_providers=%d drain_ms=%d cancel_count=%d outcome=%s background_workers_exited=%t",
		cause.Reason,
		cause.Initiator,
		activeCount,
		drainMS,
		cancelCount,
		outcome,
		backgroundWorkersExited,
	)
	if host.observability == nil {
		return
	}
	semantic := observability.OutcomeSucceeded
	switch outcome {
	case ShutdownOutcomeCanceled:
		semantic = observability.OutcomeCanceled
	case ShutdownOutcomeError, ShutdownOutcomeTimedOut:
		semantic = observability.OutcomeFailed
	case ShutdownOutcomeAlreadyStopped:
		semantic = observability.OutcomeSucceeded
	}
	_ = host.observability.RecordEvent(context.Background(), observability.Event{
		Layer:               "runtime",
		Event:               "shutdown",
		Capability:          "config",
		Operation:           "lifecycle.shutdown",
		Direction:           observability.DirectionProxyInternal,
		Status:              outcome,
		SemanticOutcome:     semantic,
		ImplementationState: observability.ImplementationImplemented,
		Severity:            observability.SeverityInfo,
		DurationMS:          drainMS,
		Fields: map[string]any{
			"reason":                    cause.Reason,
			"initiator":                 cause.Initiator,
			"active_provider_count":     activeCount,
			"drain_duration_ms":         drainMS,
			"cancel_count":              cancelCount,
			"outcome":                   outcome,
			"background_workers_exited": backgroundWorkersExited,
		},
	})
}

func (host *Host) HealthCheck(ctx context.Context) error {
	if host == nil {
		return fmt.Errorf("backend host is nil")
	}
	if runErr := host.LastRunError(); runErr != nil {
		return runErr
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, host.BaseURL()+healthPath, nil)
	if err != nil {
		return err
	}
	client := host.healthHTTP
	if client == nil {
		client = newLoopbackHTTPClient()
	}
	response, err := client.Do(request)
	if err != nil {
		inProcessErr := host.InProcessHealthCheck()
		if inProcessErr == nil {
			logger.Errorf("内置后端进程内健康检查成功，但 loopback 访问失败 base_url=%s err=%v", host.BaseURL(), err)
			return fmt.Errorf("内置后端进程内健康检查成功，但本机 loopback 访问失败: %w", err)
		}
		logger.Errorf("内置后端 loopback 与进程内健康检查均失败 loopback_err=%v in_process_err=%v", err, inProcessErr)
		if runErr := host.LastRunError(); runErr != nil {
			return runErr
		}
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("内置后端健康检查返回状态码 %d", response.StatusCode)
	}
	return nil
}

func (host *Host) InProcessHealthCheck() error {
	if host == nil {
		return fmt.Errorf("backend host is nil")
	}
	if host.mux == nil {
		return fmt.Errorf("backend handler is nil")
	}
	request := httptest.NewRequest(http.MethodGet, "http://inprocess"+healthPath, nil)
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		return fmt.Errorf("in-process health status %d", recorder.Code)
	}
	body := strings.TrimSpace(recorder.Body.String())
	if body != "ok" {
		return fmt.Errorf("in-process health body %q", body)
	}
	logger.Infof("内置后端进程内健康检查成功")
	return nil
}

func observabilitySettings(cfg serverconfig.Config) observability.Settings {
	storageFingerprint := observability.ConfigFingerprint(
		cfg.Observability.Mode,
		fmt.Sprint(cfg.Observability.RetentionDays),
		fmt.Sprint(cfg.Observability.MaxDiskMB),
	)
	return observability.Settings{
		Mode:               cfg.Observability.Mode,
		RetentionDays:      cfg.Observability.RetentionDays,
		MaxDiskMB:          cfg.Observability.MaxDiskMB,
		Metadata:           observability.RuntimeMetadata(buildinfo.CurrentVersion(), storageFingerprint),
		RuntimeFingerprint: observabilityRuntimeFingerprint(cfg),
	}
}

func observabilityRuntimeFingerprint(cfg serverconfig.Config) string {
	fingerprintValues := []string{
		cfg.Routing.Mode,
		fmt.Sprint(cfg.HomeMetrics.IncludeCacheWriteInHitRate),
	}
	for _, adapter := range cfg.ModelAdapters {
		fingerprintValues = append(fingerprintValues,
			adapter.Type,
			adapter.ModelID,
			adapter.ReasoningEffort,
			adapter.AnthropicThinkingEffort,
			fmt.Sprint(adapter.ContextWindowTokens),
			fmt.Sprint(adapter.MaxCompletionTokens),
			fmt.Sprint(adapter.AnthropicMaxTokens),
			fmt.Sprint(adapter.ThinkingBudgetTokens),
			fmt.Sprint(adapter.ProviderFallback.MaxHttpAttempts),
			fmt.Sprint(adapter.ProviderFallback.MaxWaitSeconds),
			fmt.Sprint(adapter.ProviderFallback.MaxAttemptsPerChannel),
			fmt.Sprint(adapter.ProviderFallback.ConnectTimeoutSeconds),
			fmt.Sprint(adapter.ProviderFallback.FirstEventTimeoutSeconds),
			fmt.Sprint(adapter.ProviderFallback.StreamIdleTimeoutSeconds),
			fmt.Sprint(adapter.ProviderFallback.CallTimeoutSeconds),
		)
	}
	return observability.ConfigFingerprint(fingerprintValues...)
}

// observabilitySummaryFieldKeys is the closed whitelist of provider/retry
// diagnostic fields that may reach the human-readable app log. It deliberately
// excludes raw blobs, request bodies, full URLs and credential-bearing keys.
var observabilitySummaryFieldKeys = []string{
	"status_code", "http_status",
	"attempt", "max_attempts", "retry_decision", "retryable",
	"failure_category", "failure_cause", "failure_phase", "failure_stage",
	"recovery_action", "business_outcome", "protocol_final_status",
	"model_call_final_status", "retry_suppression_reason", "skip_reason",
	"missing_blob_key_count", "missing_blob_count", "checkpoint_request_id",
	"phase", "checkpoint_result", "blob_count", "pending_blob_count",
	"error_summary", "provider_error_summary", "provider_error_summary_type",
	"request_composition", "image_retention",
}

const observabilitySummaryMaxRunes = 512

// observabilitySummaryValue re-sanitizes a scalar field and caps it so a
// credential or oversized body cannot leak into the summary line.
func observabilitySummaryValue(value any) (string, bool) {
	if value == nil {
		return "", false
	}
	text := strings.TrimSpace(fmt.Sprint(value))
	if text == "" || text == "<nil>" {
		return "", false
	}
	text = observability.SanitizeText(text)
	runes := []rune(text)
	if len(runes) > observabilitySummaryMaxRunes {
		text = string(runes[:observabilitySummaryMaxRunes])
	}
	return text, true
}

func logObservabilityEvent(event observability.Event) {
	// 普通链路事件只保留结构化记录，避免与 app 日志重复消耗同一配额。
	// 应用启动等独立 Info 日志不经过此入口，告警和错误仍输出可读摘要。
	severity := strings.ToLower(strings.TrimSpace(event.Severity))
	if severity != observability.SeverityWarning && severity != observability.SeverityError {
		return
	}
	args := []any{
		"layer", event.Layer,
		"event", event.Event,
		"app_session_id", strings.TrimSpace(event.AppSessionID),
		"sequence", event.Sequence,
		"severity", strings.TrimSpace(event.Severity),
		"semantic_outcome", strings.TrimSpace(event.SemanticOutcome),
		"direction", strings.TrimSpace(event.Direction),
		"trace_id", event.TraceID,
		"route", event.Route,
		"execution_target", event.ExecutionTarget,
		"status", event.Status,
		"duration_ms", event.DurationMS,
	}
	if requestID := strings.TrimSpace(event.CursorRequestID); requestID != "" {
		args = append(args, "request_id", requestID)
	} else if requestID := strings.TrimSpace(event.HTTPRequestID); requestID != "" {
		args = append(args, "request_id", requestID)
	}
	if modelCallID := strings.TrimSpace(event.ModelCallID); modelCallID != "" {
		args = append(args, "model_call_id", modelCallID)
	}
	if category := strings.TrimSpace(event.ErrorCategory); category != "" {
		args = append(args, "error_category", category)
	}
	for _, key := range observabilitySummaryFieldKeys {
		value, ok := event.Fields[key]
		if !ok {
			continue
		}
		text, ok := observabilitySummaryValue(value)
		if !ok {
			continue
		}
		args = append(args, key, text)
	}
	switch strings.ToLower(strings.TrimSpace(event.Severity)) {
	case observability.SeverityError:
		logger.Error("链路事件", args...)
	case observability.SeverityWarning:
		logger.Warn("链路事件", args...)
	default:
		logger.Info("链路事件", args...)
	}
}

func newLoopbackHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy: nil,
			DialContext: (&net.Dialer{
				Timeout:   1 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ForceAttemptHTTP2:   false,
			MaxIdleConns:        1,
			MaxIdleConnsPerHost: 1,
			IdleConnTimeout:     30 * time.Second,
		},
	}
}

func (host *Host) rebuild(cfg serverconfig.Config) error {
	host.runMu.Lock()
	defer host.runMu.Unlock()
	return host.rebuildLocked(cfg)
}

func (host *Host) rebuildLocked(cfg serverconfig.Config) error {
	host.listenAddr = cfg.BackendListenAddr
	agentModule := forwarder.NewModuleWithCredentials(appdata.HistoryRootPath(), host.configs, host.credentials, host.observability)
	legacyBidiAppendProcedure := "/aiserver.v1.BidiService/BidiAppend"
	legacyRunSSEProcedure := "/agent.v1.AgentService/RunSSE"
	routeDeps := upstream.Dependencies{
		SystemSettingService: &serverSystemSettings{configs: host.configs},
		HTTPClient:           netproxy.NewHTTPClient(30000 * time.Second),
		Capture:              host.observability,
	}
	availableModels := upstream.MergedCatalogAction(routeDeps, upstream.CompatRouteConfig{
		Name: "available_models", StatusCode: http.StatusOK,
		MockProtoType: "aiserver.v1.AvailableModelsResponse", MockBuilder: upstream.AvailableModelsMockBuilder,
	})
	usableModels := upstream.MergedCatalogAction(routeDeps, upstream.CompatRouteConfig{
		Name: "usable_models", StatusCode: http.StatusOK,
		MockProtoType: "aiserver.v1.GetUsableModelsResponse", MockBuilder: upstream.UsableModelsMockBuilder,
	})
	defaultModelForCli := upstream.OfficialDefaultModelAction(routeDeps, upstream.CompatRouteConfig{
		Name: "default_model_for_cli", StatusCode: http.StatusOK,
		MockProtoType: "aiserver.v1.GetDefaultModelForCliResponse", MockBuilder: upstream.DefaultModelForCliMockBuilder,
	})
	defaultModel := upstream.OfficialDefaultModelAction(routeDeps, upstream.CompatRouteConfig{
		Name: "default_model", StatusCode: http.StatusOK,
		MockProtoType: "aiserver.v1.GetDefaultModelResponse", MockBuilder: upstream.DefaultModelMockBuilder,
	})
	defaultModelNudge := upstream.OfficialDefaultModelAction(routeDeps, upstream.CompatRouteConfig{
		Name: "default_model_nudge", StatusCode: http.StatusOK,
		MockProtoType: "aiserver.v1.GetDefaultModelNudgeDataResponse", MockBuilder: upstream.DefaultModelNudgeMockBuilder,
	})
	if host.agentSessions == nil {
		host.agentSessions = upstream.NewAgentSessionStore()
	}
	bidiRoute := upstream.AgentRouteAction(routeDeps, host.agentSessions, agentModule.LocalBidiHandler)
	runSSERoute := upstream.AgentRouteAction(routeDeps, host.agentSessions, agentModule.LocalRunSSE)
	agentServicePassthrough := upstream.AgentRouteAction(routeDeps, host.agentSessions, http.NotFoundHandler())
	// §19.7：本地中继身份下的元数据更新返回空确认；官方身份仍走 routeOfficialAgentControl 转发官方。
	agentServiceMetadataPassthrough := upstream.AgentRouteAction(routeDeps, host.agentSessions,
		upstream.EmptyProtoHTTPHandler(routeDeps, upstream.CompatRouteConfig{Name: "agent_conversation_metadata"}))

	host.mux = server.New(
		server.Use(
			server.Recover(),
			server.Observe(host.observability),
			server.ServerContext(),
			server.PolicyMiddleware(host.configs),
			server.ErrorEncoder(),
		),
		server.FallbackUpstream(func(ctx *server.Context) error {
			if ctx == nil {
				return fmt.Errorf("server context is nil")
			}
			return upstream.DirectAction(routeDeps, upstream.CompatRouteConfig{Name: ctx.RouteName})(ctx)
		}),
		server.Mount(ads.RoutePrefix, ads.NewHTTPHandler(appdata.AdsRootPath())),
		server.GET(healthPath,
			server.Name("healthz"),
			server.HTTP(),
			server.Local(server.Health()),
		),
		server.POST(legacyBidiAppendProcedure,
			server.Name("bidi_append"),
			server.ConnectUnary(),
			server.Local(bidiRoute),
			server.Upstream(bidiRoute),
		),
		server.POST(legacyRunSSEProcedure,
			server.Name("run_sse"),
			server.ConnectStream(),
			server.Local(runSSERoute),
			server.Upstream(runSSERoute),
		),
		server.POST("/aiserver.v1.AiService/ServerTime",
			server.Name("server_time"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "server_time",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.ServerTimeResponse",
				MockBuilder:   upstream.ServerTimeMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.AiService/GetServerConfig",
			server.Name("server_config"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "server_config",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.GetServerConfigResponse",
				MockBuilder:   upstream.ServerConfigMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.ServerConfigService/GetServerConfig",
			server.Name("server_config_service_get_server_config"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "server_config_service_get_server_config",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.GetServerConfigResponse",
				MockBuilder:   upstream.ServerConfigMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.AiService/AvailableModels",
			server.Name("available_models"),
			server.ConnectUnary(),
			server.Local(availableModels),
			server.Upstream(availableModels),
		),
		server.POST("/aiserver.v1.AiService/GetUsableModels",
			server.Name("usable_models"),
			server.ConnectUnary(),
			server.Local(usableModels),
			server.Upstream(usableModels),
		),
		server.POST("/agent.v1.AgentService/GetUsableModels",
			server.Name("usable_models"),
			server.ConnectUnary(),
			server.Local(usableModels),
			server.Upstream(usableModels),
		),
		server.POST("/aiserver.v1.AiService/GetDefaultModelForCli",
			server.Name("default_model_for_cli"),
			server.ConnectUnary(),
			server.Local(defaultModelForCli),
			server.Upstream(defaultModelForCli),
		),
		server.POST("/agent.v1.AgentService/GetDefaultModelForCli",
			server.Name("default_model_for_cli"),
			server.ConnectUnary(),
			server.Local(defaultModelForCli),
			server.Upstream(defaultModelForCli),
		),
		server.POST("/agent.v1.AgentService/GetNewChatNudgeParameterizedModelPicker",
			server.Name("agent_model_picker_nudge"),
			server.HTTP(),
			server.Local(agentServicePassthrough),
			server.Upstream(agentServicePassthrough),
		),
		server.POST("/agent.v1.AgentService/UpdateConversationMetadata",
			server.Name("agent_conversation_metadata"),
			server.HTTP(),
			server.Local(agentServiceMetadataPassthrough),
			server.Upstream(agentServiceMetadataPassthrough),
		),
		server.POST("/aiserver.v1.AiService/GetDefaultModel",
			server.Name("default_model"),
			server.ConnectUnary(),
			server.Local(defaultModel),
			server.Upstream(defaultModel),
		),
		server.POST("/aiserver.v1.AiService/GetDefaultModelNudgeData",
			server.Name("default_model_nudge"),
			server.ConnectUnary(),
			server.Local(defaultModelNudge),
			server.Upstream(defaultModelNudge),
		),
		server.POST("/aiserver.v1.AnalyticsService/Batch",
			server.Name("analytics_batch"),
			server.ConnectUnary(),
			server.Local(upstream.EmptyProtoAction(routeDeps, upstream.CompatRouteConfig{Name: "analytics_batch"})),
			server.Upstream(upstream.EmptyProtoAction(routeDeps, upstream.CompatRouteConfig{Name: "analytics_batch"})),
		),
		server.POST("/aiserver.v1.AnalyticsService/BootstrapStatsig",
			server.Name("bootstrap_statsig"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "bootstrap_statsig",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.BootstrapStatsigResponse",
				MockBuilder:   upstream.BootstrapStatsigMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.AnalyticsService/GetFirstWindowStatsigDecision",
			server.Name("first_window_statsig_decision"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "first_window_statsig_decision",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.GetFirstWindowStatsigDecisionResponse",
				MockBuilder:   upstream.FirstWindowStatsigDecisionMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.AnalyticsService/SubmitLogs",
			server.Name("analytics_submit_logs"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "analytics_submit_logs",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.SubmitLogsResponse",
				MockBuilder:   upstream.SubmitLogsMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.AnalyticsService/TrackEvents",
			server.Name("analytics_track_events"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "analytics_track_events",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.TrackEventsResponse",
				MockBuilder:   upstream.EmptyMockBuilder,
			})),
		),
		server.POST("/v1/traces",
			server.Name("otlp_traces"),
			server.HTTP(),
			server.Local(upstream.FixedStatusAction(routeDeps, upstream.CompatRouteConfig{
				Name:       "otlp_traces",
				StatusCode: http.StatusOK,
			})),
		),
		server.POST("/oauth/token",
			server.Name("oauth_token"),
			server.HTTP(),
			server.Local(upstream.MockOAuthAction(routeDeps, upstream.CompatRouteConfig{
				Name:       "oauth_token",
				StatusCode: http.StatusOK,
			})),
			server.Upstream(upstream.MockOAuthAction(routeDeps, upstream.CompatRouteConfig{
				Name:       "oauth_token",
				StatusCode: http.StatusOK,
			})),
		),
		server.POST("/aiserver.v1.AuthService/GetEmail",
			server.Name("auth_service_get_email"),
			server.ConnectUnary(),
			server.Local(upstream.MockAuthEmailAction(routeDeps, upstream.CompatRouteConfig{
				Name:       "auth_service_get_email",
				StatusCode: http.StatusOK,
			})),
		),
		tabServerProcedure("/aiserver.v1.AiService/StreamCpp", "ai_stream_cpp", server.ConnectStream(), routeDeps),
		tabServerProcedure("/aiserver.v1.AiService/StreamNextCursorPrediction", "ai_stream_next_cursor_prediction", server.ConnectStream(), routeDeps),
		tabServerProcedure("/aiserver.v1.AiService/GetCppEditClassification", "ai_get_cpp_edit_classification", server.ConnectUnary(), routeDeps),
		tabServerProcedure("/aiserver.v1.AiService/RefreshTabContext", "ai_refresh_tab_context", server.ConnectUnary(), routeDeps),
		tabServerProcedure("/aiserver.v1.AiService/CppConfig", "ai_cpp_config", server.ConnectUnary(), routeDeps),
		tabServerProcedure("/aiserver.v1.AiService/CppEditHistoryStatus", "ai_cpp_edit_history_status", server.ConnectUnary(), routeDeps),
		tabServerProcedure("/aiserver.v1.AiService/CppAppend", "ai_cpp_append", server.ConnectUnary(), routeDeps),
		tabServerProcedure("/aiserver.v1.AiService/CppEditHistoryAppend", "ai_cpp_edit_history_append", server.ConnectUnary(), routeDeps),
		tabServerProcedure("/aiserver.v1.AiService/ReportAiCodeChangeMetrics", "ai_report_ai_code_change_metrics", server.ConnectUnary(), routeDeps),
		tabServerProcedure("/aiserver.v1.AiService/WriteGitCommitMessage", "ai_write_git_commit_message", server.ConnectUnary(), routeDeps),
		tabServerProcedure("/aiserver.v1.AiService/WriteGitBranchName", "ai_write_git_branch_name", server.ConnectUnary(), routeDeps),
		repositoryServiceProcedure(forwarder.RepositoryServiceFastRepoInitHandshakeV2Procedure, "repository_fast_repo_init_handshake_v2", server.ConnectUnary(), agentModule),
		repositoryServiceProcedure(forwarder.RepositoryServiceFastRepoInitHandshakeProcedure, "repository_fast_repo_init_handshake", server.ConnectUnary(), agentModule),
		repositoryServiceProcedure(forwarder.RepositoryServiceFastRepoSyncCompleteProcedure, "repository_fast_repo_sync_complete", server.ConnectUnary(), agentModule),
		repositoryServiceProcedure(forwarder.RepositoryServiceSyncMerkleSubtreeV2Procedure, "repository_sync_merkle_subtree_v2", server.ConnectUnary(), agentModule),
		repositoryServiceProcedure(forwarder.RepositoryServiceSyncMerkleSubtreeProcedure, "repository_sync_merkle_subtree", server.ConnectUnary(), agentModule),
		repositoryServiceProcedure(forwarder.RepositoryServiceFastUpdateFileV2Procedure, "repository_fast_update_file_v2", server.ConnectUnary(), agentModule),
		repositoryServiceProcedure(forwarder.RepositoryServiceFastUpdateFileProcedure, "repository_fast_update_file", server.ConnectUnary(), agentModule),
		repositoryServiceProcedure(forwarder.RepositoryServiceEnsureIndexCreatedProcedure, "repository_ensure_index_created", server.ConnectUnary(), agentModule),
		repositoryServiceProcedure(forwarder.RepositoryServiceGetCopyStatusProcedure, "repository_get_copy_status", server.ConnectUnary(), agentModule),
		repositoryServiceProcedure(forwarder.RepositoryServiceGetUploadLimitsProcedure, "repository_get_upload_limits", server.ConnectUnary(), agentModule),
		repositoryServiceProcedure(forwarder.RepositoryServiceGetNumFilesToSendProcedure, "repository_get_num_files_to_send", server.ConnectUnary(), agentModule),
		repositoryServiceProcedure(forwarder.RepositoryServiceGetAvailableChunkingStrategiesProcedure, "repository_get_available_chunking_strategies", server.ConnectUnary(), agentModule),
		repositoryServiceProcedure(forwarder.RepositoryServiceGetHighLevelFolderDescriptionProcedure, "repository_get_high_level_folder_description", server.ConnectUnary(), agentModule),
		repositoryServiceProcedure(forwarder.RepositoryServiceRepositoryStatusProcedure, "repository_status", server.ConnectUnary(), agentModule),
		repositoryServiceProcedure(forwarder.RepositoryServiceBatchRepositoryStatusProcedure, "repository_batch_status", server.ConnectUnary(), agentModule),
		uploadServiceProcedure(forwarder.UploadServiceUploadDocumentationProcedure, "upload_documentation", server.ConnectUnary(), agentModule),
		uploadServiceProcedure(forwarder.UploadServiceGetDocProcedure, "upload_get_doc", server.ConnectUnary(), agentModule),
		uploadServiceProcedure(forwarder.UploadServiceGetPagesProcedure, "upload_get_pages", server.ConnectUnary(), agentModule),
		uploadServiceProcedure(forwarder.UploadServiceUploadedStatusProcedure, "upload_uploaded_status", server.ConnectUnary(), agentModule),
		// §19.7：提交分析遥测本地接收后丢弃，不持久化、不转发。
		server.POST("/aiserver.v1.AiService/ReportCommitAiAnalytics",
			server.Name("ai_report_commit_ai_analytics"),
			server.ConnectUnary(),
			server.Local(upstream.EmptyProtoAction(routeDeps, upstream.CompatRouteConfig{Name: "ai_report_commit_ai_analytics"})),
		),
		server.Any("/aiserver.v1.AiService/*",
			server.Name("ai_service"),
			server.HTTP(),
			server.Local(server.HTTPHandlerAction(agentModule.AiHandler)),
		),
		tabServerProcedure("/aiserver.v1.CppService/AvailableModels", "cpp_available_models", server.ConnectUnary(), routeDeps),
		tabServerProcedure("/aiserver.v1.CppService/RecordCppFate", "cpp_record_cpp_fate", server.ConnectUnary(), routeDeps),
		server.Any("/aiserver.v1.CppService/*",
			server.Name("cpp_service"),
			server.HTTP(),
			server.Local(func(ctx *server.Context) error {
				http.NotFound(ctx.Writer, ctx.Request)
				return nil
			}),
		),
		tabServerProcedure("/aiserver.v1.FileSyncService/FSSyncFile", "file_sync_sync_file", server.ConnectUnary(), routeDeps),
		tabServerProcedure("/aiserver.v1.FileSyncService/FSIsEnabledForUser", "file_sync_is_enabled_for_user", server.ConnectUnary(), routeDeps),
		tabServerProcedure("/aiserver.v1.FileSyncService/FSConfig", "file_sync_config", server.ConnectUnary(), routeDeps),
		tabServerProcedure("/aiserver.v1.FileSyncService/FSUploadFile", "file_sync_upload_file", server.ConnectUnary(), routeDeps),
		server.Any("/aiserver.v1.FileSyncService/*",
			server.Name("file_sync"),
			server.HTTP(),
			server.Local(func(ctx *server.Context) error {
				http.NotFound(ctx.Writer, ctx.Request)
				return nil
			}),
		),
		server.POST("/aiserver.v1.DashboardService/GetTokenUsage",
			server.Name("dashboard_token_usage"),
			server.HTTP(),
			server.Local(server.HTTPHandlerAction(agentModule.AiHandler)),
		),
		server.POST("/aiserver.v1.DashboardService/GetGlassEarlyPreviewEnrollment",
			server.Name("dashboard_glass_early_preview_enrollment"),
			server.ConnectUnary(),
			server.Local(server.HTTPHandlerAction(agentModule.AiHandler)),
		),
		server.POST("/aiserver.v1.DashboardService/GetCurrentPeriodUsage",
			server.Name("dashboard_current_period_usage"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "dashboard_current_period_usage",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.GetCurrentPeriodUsageResponse",
				MockBuilder:   upstream.DashboardCurrentPeriodUsageMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.DashboardService/GetTeams",
			server.Name("dashboard_get_teams"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "dashboard_get_teams",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.GetTeamsResponse",
				MockBuilder:   upstream.DashboardTeamsMockBuilder,
			})),
		),
		cursorControlPlaneProcedureWithFallback(
			"/aiserver.v1.DashboardService/GetManagedSkills",
			"dashboard_get_managed_skills",
			server.ConnectUnary(),
			host.controlPlaneAuth,
			routeDeps,
			upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "dashboard_get_managed_skills",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.GetManagedSkillsResponse",
				MockBuilder:   upstream.DashboardManagedSkillsMockBuilder,
			}),
		),
		server.POST("/aiserver.v1.DashboardService/GetTeamAdminSettingsOrEmptyIfNotInTeam",
			server.Name("dashboard_get_team_admin_settings_or_empty"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "dashboard_get_team_admin_settings_or_empty",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.GetTeamAdminSettingsResponse",
				MockBuilder:   upstream.EmptyMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.DashboardService/GetTeamReposOrEmptyIfNotInTeam",
			server.Name("dashboard_get_team_repos_or_empty"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "dashboard_get_team_repos_or_empty",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.GetTeamReposResponse",
				MockBuilder:   upstream.EmptyMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.DashboardService/ListMarketplaces",
			server.Name("dashboard_list_marketplaces"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "dashboard_list_marketplaces",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.ListMarketplacesResponse",
				MockBuilder:   upstream.EmptyMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.DashboardService/GetGlobalCommands",
			server.Name("dashboard_get_global_commands"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "dashboard_get_global_commands",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.GetGlobalCommandsResponse",
				MockBuilder:   upstream.EmptyMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.DashboardService/RegisterMarketplaceAndPlugins",
			server.Name("dashboard_register_marketplace_and_plugins"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "dashboard_register_marketplace_and_plugins",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.RegisterMarketplaceAndPluginsResponse",
				MockBuilder:   upstream.EmptyMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.DashboardService/GetCliDownloadUrl",
			server.Name("dashboard_get_cli_download_url"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "dashboard_get_cli_download_url",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.GetCliDownloadUrlResponse",
				MockBuilder:   upstream.EmptyMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.DashboardService/GetMe",
			server.Name("dashboard_get_me"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "dashboard_get_me",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.GetMeResponse",
				MockBuilder:   upstream.DashboardGetMeMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.DashboardService/GetUserPrivacyMode",
			server.Name("dashboard_user_privacy_mode"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "dashboard_user_privacy_mode",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.GetUserPrivacyModeResponse",
				MockBuilder:   upstream.DashboardUserPrivacyModeMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.DashboardService/GetPlanInfo",
			server.Name("dashboard_plan_info"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "dashboard_plan_info",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.GetPlanInfoResponse",
				MockBuilder:   upstream.DashboardPlanInfoMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.DashboardService/GetUsageLimitStatusAndActiveGrants",
			server.Name("dashboard_usage_limit_status"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "dashboard_usage_limit_status",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.GetUsageLimitStatusAndActiveGrantsResponse",
				MockBuilder:   upstream.DashboardUsageLimitStatusAndActiveGrantsMockBuilder,
			})),
		),
		server.POST("/aiserver.v1.DashboardService/IsOnNewPricing",
			server.Name("dashboard_is_on_new_pricing"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "dashboard_is_on_new_pricing",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.IsOnNewPricingResponse",
				MockBuilder:   upstream.DashboardIsOnNewPricingMockBuilder,
			})),
		),
		cursorControlPlaneProcedure("/aiserver.v1.DashboardService/AddMarketplace", "dashboard_add_marketplace", server.ConnectUnary(), host.controlPlaneAuth, routeDeps),
		cursorControlPlaneProcedure("/aiserver.v1.DashboardService/AddMcpServersFromPlugin", "dashboard_add_mcp_servers_from_plugin", server.ConnectUnary(), host.controlPlaneAuth, routeDeps),
		cursorControlPlaneProcedure("/aiserver.v1.DashboardService/BatchGetPluginMcpConfig", "dashboard_batch_get_plugin_mcp_config", server.ConnectUnary(), host.controlPlaneAuth, routeDeps),
		cursorControlPlaneProcedure("/aiserver.v1.DashboardService/GetAvailableMcpServers", "dashboard_get_available_mcp_servers", server.ConnectUnary(), host.controlPlaneAuth, routeDeps),
		cursorControlPlaneProcedureWithFallback("/aiserver.v1.DashboardService/GetEffectiveUserPlugins", "dashboard_get_effective_user_plugins", server.ConnectUnary(), host.controlPlaneAuth, routeDeps,
			upstream.EmptyProtoAction(routeDeps, upstream.CompatRouteConfig{Name: "dashboard_get_effective_user_plugins"})),
		cursorControlPlaneProcedure("/aiserver.v1.DashboardService/GetPlugin", "dashboard_get_plugin", server.ConnectUnary(), host.controlPlaneAuth, routeDeps),
		cursorControlPlaneProcedure("/aiserver.v1.DashboardService/GetPluginMcpConfig", "dashboard_get_plugin_mcp_config", server.ConnectUnary(), host.controlPlaneAuth, routeDeps),
		cursorControlPlaneProcedure("/aiserver.v1.DashboardService/InstallUserPlugin", "dashboard_install_user_plugin", server.ConnectUnary(), host.controlPlaneAuth, routeDeps),
		cursorControlPlaneProcedure("/aiserver.v1.DashboardService/ListMarketplacePlugins", "dashboard_list_marketplace_plugins", server.ConnectUnary(), host.controlPlaneAuth, routeDeps),
		cursorControlPlaneProcedure("/aiserver.v1.DashboardService/ListMarketplaces", "dashboard_list_marketplaces", server.ConnectUnary(), host.controlPlaneAuth, routeDeps),
		cursorControlPlaneProcedure("/aiserver.v1.DashboardService/ListUserPluginInstalls", "dashboard_list_user_plugin_installs", server.ConnectUnary(), host.controlPlaneAuth, routeDeps),
		cursorControlPlaneProcedure("/aiserver.v1.DashboardService/RefreshMarketplace", "dashboard_refresh_marketplace", server.ConnectUnary(), host.controlPlaneAuth, routeDeps),
		cursorControlPlaneProcedure("/aiserver.v1.DashboardService/RegisterMarketplaceAndPlugins", "dashboard_register_marketplace_and_plugins", server.ConnectUnary(), host.controlPlaneAuth, routeDeps),
		cursorControlPlaneProcedure("/aiserver.v1.DashboardService/RemoveMarketplace", "dashboard_remove_marketplace", server.ConnectUnary(), host.controlPlaneAuth, routeDeps),
		cursorControlPlaneProcedure("/aiserver.v1.DashboardService/ResolvePluginsByRef", "dashboard_resolve_plugins_by_ref", server.ConnectUnary(), host.controlPlaneAuth, routeDeps),
		cursorControlPlaneProcedure("/aiserver.v1.DashboardService/UninstallUserPlugin", "dashboard_uninstall_user_plugin", server.ConnectUnary(), host.controlPlaneAuth, routeDeps),
		cursorControlPlaneProcedure("/aiserver.v1.DashboardService/UpdateUserPluginInstall", "dashboard_update_user_plugin_install", server.ConnectUnary(), host.controlPlaneAuth, routeDeps),
		cursorControlPlaneProcedureWithFallback("/aiserver.v1.MCPRegistryService/GetKnownServers", "mcp_registry_get_known_servers", server.ConnectUnary(), host.controlPlaneAuth, routeDeps,
			upstream.EmptyProtoAction(routeDeps, upstream.CompatRouteConfig{Name: "mcp_registry_get_known_servers"})),
		// §19.7：本地模式未接入官方 SCM，任意身份返回未连接；不区分身份、不外发。
		server.POST("/aiserver.v1.DashboardService/GetScmConnectionStatus",
			server.Name("dashboard_scm_connection_status"),
			server.ConnectUnary(),
			server.Local(upstream.EmptyProtoAction(routeDeps, upstream.CompatRouteConfig{Name: "dashboard_scm_connection_status"})),
		),
		server.Any("/aiserver.v1.DashboardService/*",
			server.Name("dashboard"),
			server.HTTP(),
			server.Local(func(ctx *server.Context) error {
				http.NotFound(ctx.Writer, ctx.Request)
				return nil
			}),
		),
		// The always-local extension probes NetworkService/IsConnected roughly 10s
		// after any slow request starts. A 404 here is treated as "network
		// disconnected" and aborts in-flight work (e.g. commit message
		// generation) even while the model is still streaming. Always answer OK.
		server.POST("/aiserver.v1.NetworkService/IsConnected",
			server.Name("network_is_connected"),
			server.ConnectUnary(),
			server.Local(upstream.MockProtoAction(routeDeps, upstream.CompatRouteConfig{
				Name:          "network_is_connected",
				StatusCode:    http.StatusOK,
				MockProtoType: "aiserver.v1.IsConnectedResponse",
				MockBuilder:   upstream.EmptyMockBuilder,
			})),
		),
		server.Any("/aiserver.v1.NetworkService/*",
			server.Name("network_service"),
			server.HTTP(),
			server.Local(func(ctx *server.Context) error {
				http.NotFound(ctx.Writer, ctx.Request)
				return nil
			}),
		),
		server.Any("/aiserver.v1.InAppAdService/*",
			server.Name("in_app_ad"),
			server.HTTP(),
			server.Local(func(ctx *server.Context) error {
				http.NotFound(ctx.Writer, ctx.Request)
				return nil
			}),
		),
		server.GET("/auth/full_stripe_profile",
			server.Name("auth_full_stripe_profile"),
			server.HTTP(),
			server.Local(upstream.MockAuthFullStripeProfileAction(routeDeps, upstream.CompatRouteConfig{
				Name:       "auth_full_stripe_profile",
				StatusCode: http.StatusOK,
			})),
		),
		server.GET("/auth/stripe_profile",
			server.Name("auth_stripe_profile"),
			server.HTTP(),
			server.Local(upstream.MockAuthStripeProfileAction(routeDeps, upstream.CompatRouteConfig{
				Name:       "auth_stripe_profile",
				StatusCode: http.StatusOK,
			})),
		),
		server.GET("/auth/has_valid_payment_method",
			server.Name("auth_has_valid_payment_method"),
			server.HTTP(),
			server.Local(upstream.MockJSONAction(routeDeps, upstream.CompatRouteConfig{
				Name:       "auth_has_valid_payment_method",
				StatusCode: http.StatusOK,
				JSONBody: map[string]any{
					"hasValidPaymentMethod": true,
				},
			})),
		),
		server.Any("/auth/poll",
			server.Name("auth_poll"),
			server.HTTP(),
			server.Local(upstream.MockAuthPollAction(routeDeps, upstream.CompatRouteConfig{
				Name:       "auth_poll",
				StatusCode: http.StatusOK,
			})),
		),
		server.POST("/auth/logout",
			server.Name("auth_logout"),
			server.HTTP(),
			server.Local(upstream.FixedStatusAction(routeDeps, upstream.CompatRouteConfig{
				Name:       "auth_logout",
				StatusCode: http.StatusNoContent,
			})),
		),
		server.Any("/auth/*",
			server.Name("auth_proxy"),
			server.HTTP(),
			server.Local(func(ctx *server.Context) error {
				http.NotFound(ctx.Writer, ctx.Request)
				return nil
			}),
		),
	)

	previousModule := host.agentModule
	host.agentModule = agentModule
	if previousModule != nil {
		// 先同步发起停止，保持 rebuild 返回时旧 Service 已关闭的承诺；
		// 后台等待与清理异步进行，超时未退出的模块登记到 pending，供后续 Stop 继续等待和如实报告。
		previousModule.BeginClose()
		host.trackPendingCloseModuleLocked(previousModule)
		go host.finishPendingModuleClose(previousModule)
	}
	return nil
}

func repositoryServiceProcedure(pattern string, name string, protocol server.RouteOption, module *forwarder.Module) server.Option {
	localAction := server.HTTPHandlerAction(module.RepositoryServiceHandler)
	return server.POST(pattern,
		server.Name(name),
		protocol,
		server.Local(localAction),
	)
}

func uploadServiceProcedure(pattern string, name string, protocol server.RouteOption, module *forwarder.Module) server.Option {
	localAction := server.HTTPHandlerAction(module.UploadServiceHandler)
	return server.POST(pattern,
		server.Name(name),
		protocol,
		server.Local(localAction),
	)
}

func tabServerProcedure(pattern string, name string, protocol server.RouteOption, deps upstream.Dependencies) server.Option {
	forward := upstream.ForwardAction(deps, upstream.CompatRouteConfig{Name: name, Audit: true})
	action := func(ctx *server.Context) error {
		if ctx != nil && ctx.Request != nil && ctx.Request.URL != nil {
			baseURL, err := url.Parse(tabServerBaseURL)
			if err != nil {
				return fmt.Errorf("解析 tab server 地址失败: %w", err)
			}
			targetURL := *ctx.Request.URL
			targetURL.Scheme = baseURL.Scheme
			targetURL.Host = baseURL.Host
			ctx.UpstreamURL = &targetURL
			ctx.ExecutionTarget = "external_relay"
		}
		return forward(ctx)
	}
	return server.POST(pattern,
		server.Name(name),
		protocol,
		server.Local(action),
		server.Upstream(action),
	)
}

func cursorControlPlaneProcedure(
	pattern string,
	name string,
	protocol server.RouteOption,
	authorizationProvider upstream.AuthorizationProvider,
	deps upstream.Dependencies,
) server.Option {
	notFound := func(ctx *server.Context) error {
		http.NotFound(ctx.Writer, ctx.Request)
		return nil
	}
	return cursorControlPlaneProcedureWithFallback(pattern, name, protocol, authorizationProvider, deps, notFound)
}

func cursorControlPlaneProcedureWithFallback(
	pattern string,
	name string,
	protocol server.RouteOption,
	authorizationProvider upstream.AuthorizationProvider,
	deps upstream.Dependencies,
	fallback server.HandlerFunc,
) server.Option {
	action := cursorControlPlaneAction(authorizationProvider, deps, name, fallback)
	return server.POST(pattern,
		server.Name(name),
		protocol,
		server.Local(action),
		server.Upstream(action),
	)
}

func cursorControlPlaneAction(
	authorizationProvider upstream.AuthorizationProvider,
	deps upstream.Dependencies,
	name string,
	fallback server.HandlerFunc,
) server.HandlerFunc {
	forward := upstream.AuthenticatedForwardAction(deps, upstream.CompatRouteConfig{Name: name}, authorizationProvider)
	return func(ctx *server.Context) error {
		if authorizationProvider == nil || !authorizationProvider.SignedIn() {
			return fallback(ctx)
		}
		if ctx == nil || ctx.Request == nil || ctx.Request.URL == nil {
			return fmt.Errorf("Cursor 控制面请求上下文无效")
		}
		targetURL := *ctx.Request.URL
		targetURL.Scheme = "https"
		targetURL.Host = "api2.cursor.sh:443"
		ctx.UpstreamURL = &targetURL
		ctx.ExecutionTarget = "official_upstream"
		return forward(ctx)
	}
}

type serverSystemSettings struct {
	configs *serverconfig.Manager
}

func (settings *serverSystemSettings) ResolveModelAdapters(ctx context.Context) ([]legacyruntime.ModelAdapterConfig, error) {
	snapshot, err := settings.configs.LegacyRuntimeSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	return snapshot.ModelAdapters, nil
}
