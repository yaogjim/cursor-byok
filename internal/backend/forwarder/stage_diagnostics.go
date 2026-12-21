package forwarder

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cursor/gen/agentv1"
	"cursor/internal/observability"
)

// 这些阈值只决定“何时生成诊断事件”，不参与任何业务判断。
// 测试可临时下调以验证接线。
var (
	bidiStageSlowThreshold    = 5 * time.Second
	actorCommandSlowThreshold = 5 * time.Second
	sessionStoreSlowThreshold = 2 * time.Second
)

const (
	bidiStageEventName    = "bidi_stage_timing"
	actorCommandEventName = "actor_command_timing"
	sessionStoreEventName = "session_store_io"
	pendingExecEventName  = "pending_exec_observation"
)

// stageDiagnosticFieldKeys 是本模块阶段诊断的安全字段白名单；
// 事件直接进入 observability Capture，只允许固定枚举、计数与耗时。
func stageDiagnosticFieldKeys() []string {
	return []string{
		"stage",
		"result",
		"command_kind",
		"store_category",
		"written_bytes",
		"message_class",
		"disposition",
		"import_stage",
		"attachment_type",
		"blob_field",
		"blob_source",
		"data_size",
		"imported_turns",
		"cancel_source",
		"cancel_reason_code",
		"import_checkpoint",
		"terminal_reason",
		"part_type",
		"part_fields",
		"turn_index",
		"stream_generation",
		"planned_channel_id",
		"actual_channel_id",
		"actual_channel_name",
		"attachment_count",
		"resolved_attachment_count",
		"emitted_attachment_event_count",
		"deduplicated_attachment_count",
		"reference_count",
	}
}

// bidiRequestTrace 关联一次 BidiAppend 的等待阶段。watcher 只观察 ctx 取消，
// 不改变等待行为；所有事件只写阶段、枚举结果、耗时与请求关联标识。
type bidiRequestTrace struct {
	service        *Service
	ctx            context.Context
	requestID      string
	appendSeqno    int64
	startedAt      time.Time
	conversationID atomic.Value // string
	activeStage    atomic.Value // string
	finished       atomic.Bool
	cancelSeen     atomic.Bool
	done           chan struct{}
	closeOnce      sync.Once
}

func (service *Service) beginBidiRequestTrace(ctx context.Context, requestID string, appendSeqno int64) *bidiRequestTrace {
	if service == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	trace := &bidiRequestTrace{
		service:     service,
		ctx:         ctx,
		requestID:   strings.TrimSpace(requestID),
		appendSeqno: appendSeqno,
		startedAt:   time.Now(),
		done:        make(chan struct{}),
	}
	trace.conversationID.Store("")
	trace.activeStage.Store("handler")
	if service.stageCapture() == nil {
		// 无诊断捕获时仍保留请求 ctx，供 BidiAppend 的 actor 等待监听取消。
		return trace
	}
	// 取消观察：只读阶段与耗时，不介入等待。ctx 无取消信号时仅等待 done。
	go func() {
		select {
		case <-ctx.Done():
			elapsed := time.Since(trace.startedAt)
			if trace.finished.Load() || elapsed < bidiStageSlowThreshold {
				return
			}
			trace.cancelSeen.Store(true)
			trace.emit(bidiStageEventName, trace.stage(), "canceled", "canceled", "request_canceled", elapsed, nil)
		case <-trace.done:
		}
	}()
	return trace
}

func (trace *bidiRequestTrace) setStage(stage string) {
	if trace == nil {
		return
	}
	trace.activeStage.Store(stage)
}

func (trace *bidiRequestTrace) stage() string {
	if trace == nil {
		return ""
	}
	if value, ok := trace.activeStage.Load().(string); ok {
		return value
	}
	return ""
}

func (trace *bidiRequestTrace) requestContext() context.Context {
	if trace == nil || trace.ctx == nil {
		return context.Background()
	}
	return trace.ctx
}

func (trace *bidiRequestTrace) setConversation(conversationID string) {
	if trace == nil {
		return
	}
	trace.conversationID.Store(strings.TrimSpace(conversationID))
}

func (trace *bidiRequestTrace) conversation() string {
	if trace == nil {
		return ""
	}
	if value, ok := trace.conversationID.Load().(string); ok {
		return value
	}
	return ""
}

// observe 记录单个可能阻塞的阶段。只有超过阈值或出错时才产生事件。
func (trace *bidiRequestTrace) observe(stage string, started time.Time, err error, extra map[string]any) {
	if trace == nil {
		return
	}
	elapsed := time.Since(started)
	if err == nil && elapsed < bidiStageSlowThreshold {
		return
	}
	status, result, category := "degraded", "slow", ""
	if err != nil {
		status, result = "failed", "failed"
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || trace.ctx.Err() != nil {
			status, result, category = "canceled", "canceled", "request_canceled"
		} else {
			category = "stage_error"
		}
	}
	trace.emit(bidiStageEventName, stage, status, result, category, elapsed, extra)
}

// finish 补记整体耗时；客户端在等待中取消时标记 canceled。重复调用安全。
func (trace *bidiRequestTrace) finish() {
	if trace == nil {
		return
	}
	if trace.finished.Swap(true) {
		return
	}
	trace.closeOnce.Do(func() { close(trace.done) })
	elapsed := time.Since(trace.startedAt)
	canceled := trace.ctx.Err() != nil || trace.cancelSeen.Load()
	if !canceled && elapsed < bidiStageSlowThreshold {
		return
	}
	status, result, category := "degraded", "slow", ""
	if canceled {
		status, result, category = "canceled", "canceled", "request_canceled"
	}
	trace.emit(bidiStageEventName, "handler_total", status, result, category, elapsed, nil)
}

func (trace *bidiRequestTrace) emit(eventName string, stage string, status string, result string, errorCategory string, elapsed time.Duration, extra map[string]any) {
	if trace == nil || trace.service == nil {
		return
	}
	fields := map[string]any{
		"stage":  stage,
		"result": result,
	}
	if trace.requestID != "" {
		fields["append_seqno"] = trace.appendSeqno
	}
	for key, value := range extra {
		normalized, allowed := stageDiagnosticFieldValue(key, value)
		if !allowed {
			continue
		}
		fields[key] = normalized
	}
	trace.service.recordStageCapture(trace.ctx, stageCaptureEvent{
		Name:           eventName,
		Operation:      "agent.bidi_append",
		Protocol:       "connect_unary",
		RequestID:      trace.requestID,
		ConversationID: trace.conversation(),
		Status:         status,
		ErrorCategory:  errorCategory,
		Duration:       elapsed,
		Fields:         fields,
	})
}

// stageCaptureEvent 是阶段诊断写入 observability Capture 的最小事件描述。
// 所有字段都必须来自固定枚举或计数，不携带业务文本。
type stageCaptureEvent struct {
	Name           string
	Operation      string
	Protocol       string
	RequestID      string
	ConversationID string
	Status         string
	ErrorCategory  string
	Duration       time.Duration
	Fields         map[string]any
}

// stageCapture 返回结构化 Capture 入口；未配置 observability 时为空。
// 阶段诊断直接进入 Capture，不生成会话调试 payload，也不依赖调试日志模式。
func (service *Service) stageCapture() captureRecorder {
	if service == nil || service.debug == nil {
		return nil
	}
	return service.debug.capture
}

func (service *Service) recordStageCapture(ctx context.Context, event stageCaptureEvent) {
	capture := service.stageCapture()
	if capture == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if event.Fields == nil {
		event.Fields = map[string]any{}
	}
	severity, outcome := stageSeverityAndOutcome(event.Status)
	capture.Record(ctx, observability.Capture{Event: observability.Event{
		Timestamp:           time.Now().UTC(),
		Layer:               "forwarder",
		Event:               event.Name,
		Capability:          "agent",
		Operation:           event.Operation,
		Direction:           observability.DirectionProxyInternal,
		ExecutionTarget:     "local_runtime",
		Protocol:            event.Protocol,
		Status:              event.Status,
		SemanticOutcome:     outcome,
		ImplementationState: observability.ImplementationImplemented,
		Severity:            severity,
		ErrorCategory:       event.ErrorCategory,
		DurationMS:          event.Duration.Milliseconds(),
		CursorRequestID:     event.RequestID,
		ConversationID:      event.ConversationID,
		Fields:              event.Fields,
	}})
}

func stageSeverityAndOutcome(status string) (string, string) {
	switch status {
	case "started":
		return observability.SeverityInfo, observability.OutcomeStarted
	case "ok":
		return observability.SeverityInfo, observability.OutcomeSucceeded
	case "failed":
		return observability.SeverityError, observability.OutcomeFailed
	case "canceled", "timeout":
		return observability.SeverityWarning, observability.OutcomeCanceled
	default:
		return observability.SeverityWarning, observability.OutcomeDegraded
	}
}

// stageDiagnosticFieldValue 只允许白名单键上的枚举/数字值，
// 防止调用方误把业务文本或任意错误串塞进诊断。
func stageDiagnosticFieldValue(key string, value any) (any, bool) {
	allowed := false
	for _, candidate := range stageDiagnosticFieldKeys() {
		if key == candidate {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, false
	}
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed), true
	case int:
		return typed, true
	case int64:
		return typed, true
	case uint64:
		return typed, true
	case bool:
		return typed, true
	default:
		return nil, false
	}
}

// observeActorCommandTiming 在 actor 单线程循环内同步执行命令后记录慢命令。
// 只记录命令类型、阶段和耗时，不记录命令内容或业务数据。
func (service *Service) observeActorCommandTiming(stream *ActiveStream, command streamCommand, elapsed time.Duration, commandErr error) {
	if service == nil || service.stageCapture() == nil || stream == nil {
		return
	}
	// 按工单要求只记录超过阈值的命令；普通失败仍走既有错误路径。
	if elapsed < actorCommandSlowThreshold {
		return
	}
	stream.mu.Lock()
	requestID := stream.RequestID
	conversationID := stream.ConversationID
	stream.mu.Unlock()
	status, result, category := "degraded", "slow", ""
	if commandErr != nil {
		status, result, category = "failed", "failed", "actor_command_error"
	}
	service.recordStageCapture(context.Background(), stageCaptureEvent{
		Name:           actorCommandEventName,
		Operation:      "agent.stream_actor",
		Protocol:       "connect_unary",
		RequestID:      requestID,
		ConversationID: conversationID,
		Status:         status,
		ErrorCategory:  category,
		Duration:       elapsed,
		Fields: map[string]any{
			"stage":        "command_execute",
			"result":       result,
			"command_kind": string(command.Kind),
		},
	})
}

// sessionStoreIOEvent 是存储层暴露给诊断的最小观察结果。
type sessionStoreIOEvent struct {
	ConversationID string
	Category       string
	Stage          string
	Duration       time.Duration
	WrittenBytes   int64
	Err            error
}

// observeSessionStoreIO 只记录慢操作或失败：类别、阶段、耗时、真实写入字节数。
// 请求关联标识为空，避免在持有 stream 锁时回查 broker。
func (service *Service) observeSessionStoreIO(event sessionStoreIOEvent) {
	if service == nil || service.stageCapture() == nil {
		return
	}
	if event.Err == nil && event.Duration < sessionStoreSlowThreshold {
		return
	}
	status := "degraded"
	category := ""
	if event.Err != nil {
		status = "failed"
		category = "store_error"
	}
	service.recordStageCapture(context.Background(), stageCaptureEvent{
		Name:           sessionStoreEventName,
		Operation:      "agent.session_store",
		Protocol:       "local_io",
		ConversationID: event.ConversationID,
		Status:         status,
		ErrorCategory:  category,
		Duration:       event.Duration,
		Fields: map[string]any{
			"stage":          event.Stage,
			"result":         status,
			"store_category": event.Category,
			"written_bytes":  event.WrittenBytes,
		},
	})
}

// observePendingExecObservation 记录 pending exec 缺失/恢复的分类结果，
// 用于区分普通结果、控制消息、迟到恢复与真正未知状态。
func (service *Service) observePendingExecObservation(stream *ActiveStream, messageClass string, kind string, disposition string) {
	if service == nil || service.stageCapture() == nil {
		return
	}
	phase := ""
	requestID := ""
	conversationID := ""
	if stream != nil {
		stream.mu.Lock()
		phase = string(stream.Phase)
		requestID = stream.RequestID
		conversationID = stream.ConversationID
		stream.mu.Unlock()
	}
	status := "degraded"
	category := ""
	if disposition == "missing" || disposition == "missing_control" {
		status = "failed"
		category = "pending_exec_not_found"
	}
	service.recordStageCapture(context.Background(), stageCaptureEvent{
		Name:           pendingExecEventName,
		Operation:      "agent.pending_exec",
		Protocol:       "connect_unary",
		RequestID:      requestID,
		ConversationID: conversationID,
		Status:         status,
		ErrorCategory:  category,
		Fields: map[string]any{
			"stage":         "pending_exec",
			"result":        disposition,
			"message_class": messageClass,
			"kind":          kind,
			"phase":         phase,
			"disposition":   disposition,
		},
	})
}

// execClientMessageKind 返回结果消息的固定类别，仅用于诊断分类。
func execClientMessageKind(message *agentv1.ExecClientMessage) string {
	if message == nil {
		return "none"
	}
	switch message.GetMessage().(type) {
	case *agentv1.ExecClientMessage_ShellResult:
		return "shell_result"
	case *agentv1.ExecClientMessage_ShellStream:
		return "shell_stream"
	case *agentv1.ExecClientMessage_SubagentResult:
		return "subagent_result"
	case *agentv1.ExecClientMessage_ForceBackgroundShellResult:
		return "force_background_shell_result"
	case *agentv1.ExecClientMessage_ForceBackgroundSubagentResult:
		return "force_background_subagent_result"
	case *agentv1.ExecClientMessage_SubagentAwaitResult:
		return "subagent_await_result"
	case *agentv1.ExecClientMessage_ShellAllowlistPrecheckResult:
		return "shell_allowlist_precheck_result"
	default:
		return "other"
	}
}

// execClientControlKind 返回控制消息的固定类别，仅用于诊断分类。
func execClientControlKind(message *agentv1.ExecClientControlMessage) string {
	if message == nil {
		return "none"
	}
	switch message.GetMessage().(type) {
	case *agentv1.ExecClientControlMessage_StreamClose:
		return "stream_close"
	case *agentv1.ExecClientControlMessage_Throw:
		return "throw"
	case *agentv1.ExecClientControlMessage_Heartbeat:
		return "heartbeat"
	default:
		return "other"
	}
}

func pendingExecDisposition(recovered bool) string {
	if recovered {
		return "late_recovered"
	}
	return "recovery_error"
}
