package forwarder

import (
	"context"
	"errors"
	"strings"
	"time"
)

// 历史导入与取消的结构化诊断事件名。事件只携带枚举、计数和请求关联标识，
// 不记录附件内容、历史正文、凭据或原始错误字符串。
const (
	conversationImportStartedEvent   = "conversation_import_started"
	conversationImportCompletedEvent = "conversation_import_completed"
	conversationImportFailedEvent    = "conversation_import_failed"
	// conversationImportBlobResolvedEvent 每个导入操作、每个唯一 Blob 恰好一条（见 recordImportedAttachments），无数量上限。
	conversationImportBlobResolvedEvent = "conversation_import_blob_resolved"
	requestCancelReceivedEvent          = "request_cancel_received"
	requestCancelIgnoredEvent           = "request_cancel_ignored"
	requestTerminalCommittedEvent       = "request_terminal_committed"
)

// 取消来源枚举。无法判断时必须是 unknown_cancel，而不是默认归因给用户。
const (
	cancelSourceUser       = "user_cancel"
	cancelSourceSuperseded = "request_superseded"
	cancelSourceDisconnect = "client_disconnect"
	cancelSourceUnknown    = "unknown_cancel"
	// cancelSourceChannelSwitch：同会话新 run 取消旧流，且新模型的计划渠道与旧流本次
	// 实际解析出的渠道都能确认并且不同。旧流渠道只取已上报的实际渠道；未实测到则退回
	// request_superseded，绝不查询 resolver 把配置当旧实际，也不伪造。fallback 内部切换不是取消。
	cancelSourceChannelSwitch = "channel_switch"
	// cancelSourceProviderTimeout：网关 typed 超时（建连/首事件/整呼/流空闲）或 context.DeadlineExceeded。
	cancelSourceProviderTimeout = "provider_timeout"
	// cancelSourceContext：provider 因 context.Canceled 结束，但没有任何已提交的取消来源。
	// 它不再被当作用户取消。
	cancelSourceContext = "context_canceled"
	// cancelSourceNotApplicable 用于并非取消的终态（如 import_failed）：
	// 历史导入失败是请求失败，不是取消，不能伪造成取消来源。
	cancelSourceNotApplicable = "not_applicable"
)

// importFailureDiagnostics 把导入错误映射为安全的错误类别与诊断字段。
func importFailureDiagnostics(err error) (category string, fields map[string]any) {
	fields = map[string]any{"import_stage": "conversation_state"}
	// 取消与被换代取代不是导入失败：类别分别是 canceled / superseded，来源取自已提交的取消状态。
	if canceled, ok := importCanceledFromError(err); ok {
		fields["cancel_source"] = canceled.Source
		fields["cancel_reason_code"] = canceled.ReasonCode
		fields["import_checkpoint"] = canceled.Stage
		return "canceled", fields
	}
	if errors.Is(err, errStreamSourceSuperseded) {
		return "superseded", fields
	}
	var attachment *importedAttachmentError
	if errors.As(err, &attachment) {
		fields["import_stage"] = "attachment"
		fields["attachment_type"] = attachment.Kind
		fields["blob_field"] = attachment.Field
		if attachment.Size > 0 {
			fields["data_size"] = attachment.Size
		}
		if attachment.Source != "" {
			fields["blob_source"] = attachment.Source
		}
		if attachment.TurnIndex > 0 {
			fields["turn_index"] = attachment.TurnIndex
		}
		return "attachment_" + attachment.Category, fields
	}
	var nativePart *importedNativePartError
	if errors.As(err, &nativePart) {
		fields["import_stage"] = "native_root"
		fields["part_type"] = nativePart.PartType
		if nativePart.PartFields != "" {
			fields["part_fields"] = nativePart.PartFields
		}
		return "unsupported_native_content", fields
	}
	var blobField *importedBlobFieldError
	if errors.As(err, &blobField) {
		fields["import_stage"] = "turn_graph"
		fields["blob_field"] = blobField.Field
		if blobField.TurnIndex > 0 {
			fields["turn_index"] = blobField.TurnIndex
		}
		return "unsupported_blob_reference", fields
	}
	return "import_error", fields
}

// importDiagContext 是一次导入/终态诊断的关联上下文。
// conversation_id 与 request_id 已在事件顶层；这里补充换代序号和“计划”渠道 ID（planned_channel_id，不是实际渠道）。
type importDiagContext struct {
	StreamGeneration uint64
	GenerationBound  bool
	// PlannedChannelID 来自 resolver 对该模型当前计划选定的首选渠道（adapter ID，不含密钥/URL）；
	// 无法解析时为空。它只代表“计划”：导入发生在 provider 调用之前，fallback 可能让实际渠道不同，
	// 实际渠道以终态事件的 actual_channel_id 为准，二者不得混用。
	PlannedChannelID string
}

func (diag importDiagContext) apply(fields map[string]any) {
	if diag.GenerationBound {
		fields["stream_generation"] = diag.StreamGeneration
	}
	if diag.PlannedChannelID != "" {
		fields["planned_channel_id"] = diag.PlannedChannelID
	}
}

// newImportDiagContext 只记录来源代次，不做任何配置查询（每个 run 都会调用）。
func (service *Service) newImportDiagContext(intent InboundIntent, source streamSource) importDiagContext {
	return importDiagContext{StreamGeneration: source.generation, GenerationBound: source.bound}
}

// withChannel 仅在诊断捕获开启且确实需要发事件时解析渠道 ID。
// 绝不用模型 ID、Base URL 或密钥冒充渠道 ID；解析失败就省略 planned_channel_id。
func (service *Service) withImportChannel(diag importDiagContext, intent InboundIntent) importDiagContext {
	if service == nil || service.stageCapture() == nil || service.resolver == nil || diag.PlannedChannelID != "" {
		return diag
	}
	channel, err := service.resolver.SelectChannelForModel(context.Background(), strings.TrimSpace(intent.ModelID))
	if err == nil && channel != nil {
		diag.PlannedChannelID = strings.TrimSpace(channel.ID)
	}
	return diag
}

func (service *Service) recordConversationImport(intent InboundIntent, diag importDiagContext, event string, status string, category string, elapsed time.Duration, fields map[string]any) {
	if service == nil || service.stageCapture() == nil {
		return
	}
	safe := make(map[string]any, len(fields)+3)
	for key, value := range fields {
		if normalized, ok := stageDiagnosticFieldValue(key, value); ok {
			safe[key] = normalized
		}
	}
	diag.apply(safe)
	service.recordStageCapture(context.Background(), stageCaptureEvent{
		Name:           event,
		Operation:      "agent.conversation_import",
		Protocol:       "connect_unary",
		RequestID:      strings.TrimSpace(intent.RequestID),
		ConversationID: strings.TrimSpace(intent.ConversationID),
		Status:         status,
		ErrorCategory:  category,
		Duration:       elapsed,
		Fields:         safe,
	})
}

// recordImportedAttachments 发出去重后的 conversation_import_blob_resolved 事件，并返回
// 要合并进 conversation_import_completed 的汇总计数。
//   - 每个唯一 Blob 一条（键为 blob id，同一附件被多个轮次引用只记一次并累计 reference_count），
//     覆盖 prefetched / local / inline 三种来源，不设静默上限：任何附件数量下“每个附件都有诊断”。
//   - 事件只含类型/字段/来源/大小/轮次，不含 Blob 内容、完整摘要或错误串，单条体量固定。
//   - 汇总里 emitted_attachment_event_count 与 resolved_attachment_count 恒等，便于核对没有遗漏。
func (service *Service) recordImportedAttachments(intent InboundIntent, diag importDiagContext, report *importedAttachmentReport) map[string]any {
	summary := map[string]any{}
	if report == nil {
		return summary
	}
	unique := report.unique()
	references := report.referenceCount()
	if references == 0 {
		return summary
	}
	summary["attachment_count"] = references
	summary["resolved_attachment_count"] = len(unique)
	summary["deduplicated_attachment_count"] = references - len(unique)
	summary["emitted_attachment_event_count"] = len(unique)
	for _, record := range unique {
		fields := map[string]any{
			"import_stage":    "attachment",
			"attachment_type": record.Kind,
			"blob_field":      record.Field,
			"blob_source":     record.Source,
			"data_size":       record.Size,
			"reference_count": record.References,
		}
		if record.TurnIndex > 0 {
			fields["turn_index"] = record.TurnIndex
		}
		service.recordConversationImport(intent, diag, conversationImportBlobResolvedEvent, "ok", "", 0, fields)
	}
	return summary
}

// classifyClientCancelOrigin 归类客户端显式 CancelAction 的来源。
//
// proto/agent_v1.proto 的 CancelAction 只有自由文本 reason（以及待处理工具调用解决方式），
// 没有任何可验证的“用户主动停止”类型信号。空 reason、常见文案或猜测的枚举值都不构成证据，
// 也无法在不核对已安装客户端的情况下区分用户停止与其他取消来源；因此客户端 CancelAction
// 一律归为 unknown_cancel，诊断保持保守。显式内部 typed CancelOrigin（例如 user_cancel）仍由
// 可信内部调用方直接携带，不经过这里。
func classifyClientCancelOrigin(_ string) string {
	return cancelSourceUnknown
}

// normalizeCancelSource 只接受正式取消来源枚举；无法识别或为空时统一落到 unknown_cancel，
// 不把任意字符串透传到诊断字段。
func normalizeCancelSource(source string) string {
	switch strings.TrimSpace(source) {
	case cancelSourceUser,
		cancelSourceSuperseded,
		cancelSourceDisconnect,
		cancelSourceChannelSwitch,
		cancelSourceProviderTimeout,
		cancelSourceContext,
		cancelSourceUnknown:
		return strings.TrimSpace(source)
	default:
		return cancelSourceUnknown
	}
}

// cancelSourceForIntent 只信任产生取消的位置显式设置的 typed CancelOrigin。
// 未设置或未识别的枚举一律归为 unknown_cancel，绝不从 CancelReason 自由文本或空值推断来源；
// CancelReason 仍原样用于 replay/wire 行为，但不参与归因。
func cancelSourceForIntent(intent InboundIntent) string {
	if origin := strings.TrimSpace(intent.CancelOrigin); origin != "" {
		return normalizeCancelSource(origin)
	}
	return cancelSourceUnknown
}

func (service *Service) recordCancelDiagnostic(intent InboundIntent, event string, result string) {
	service.recordCancelDiagnosticWithSource(intent, event, result, cancelSourceForIntent(intent))
}

// recordCancelDiagnosticWithSource 记录取消诊断事件；cancelSource 是已提交的有效来源。
func (service *Service) recordCancelDiagnosticWithSource(intent InboundIntent, event string, result string, cancelSource string) {
	if service == nil || service.stageCapture() == nil {
		return
	}
	status := "started"
	if event == requestCancelIgnoredEvent {
		status = "degraded"
	}
	service.recordStageCapture(context.Background(), stageCaptureEvent{
		Name:           event,
		Operation:      "agent.cancel",
		Protocol:       "connect_unary",
		RequestID:      strings.TrimSpace(intent.RequestID),
		ConversationID: strings.TrimSpace(intent.ConversationID),
		Status:         status,
		Fields: map[string]any{
			"result":        result,
			"cancel_source": cancelSource,
		},
	})
}

// commitCancelTerminalDiagnostic 在取消被提交为请求终态后记录唯一一条 request_terminal_committed。
// 只有该代次的 Terminalized 标记首次由本调用置位且流确实处于 canceled 时才发事件，
// 与 provider 完成/失败竞争时由 actor 串行化保证只有一个终态。
func (service *Service) commitCancelTerminalDiagnostic(stream *ActiveStream, intent InboundIntent, generation uint64, extra map[string]any) {
	if service == nil || stream == nil {
		return
	}
	stream.mu.Lock()
	state := currentCancellationLocked(stream)
	if state == nil || state.Generation != generation || state.Terminalized || stream.Status != StreamStatusCanceled {
		stream.mu.Unlock()
		return
	}
	state.Terminalized = true
	source, reasonCode := state.Source, state.ReasonCode
	requestID := firstNonEmpty(intent.RequestID, stream.RequestID)
	conversationID := firstNonEmpty(intent.ConversationID, stream.ConversationID)
	// 与终态提交在同一临界区取得本次 request/generation 真实已解析的渠道事实
	// （provider 通过 OnChannelResolved 上报，含 fallback 后最后一次实际尝试）。
	// 从未解析则保留空字符串；recordResolvedChannel 已拒绝终态后的迟到回调。
	actualChannelID := strings.TrimSpace(stream.ProviderStreamStats.ResolvedChannelID)
	actualChannelName := strings.TrimSpace(stream.ProviderStreamStats.ResolvedChannelName)
	stream.mu.Unlock()
	if service.stageCapture() == nil {
		return
	}
	fields := map[string]any{
		"result":              "canceled",
		"terminal_reason":     "canceled",
		"cancel_source":       source,
		"cancel_reason_code":  reasonCode,
		"stream_generation":   generation,
		"actual_channel_id":   actualChannelID,
		"actual_channel_name": actualChannelName,
	}
	for key, value := range extra {
		fields[key] = value
	}
	service.recordStageCapture(context.Background(), stageCaptureEvent{
		Name:           requestTerminalCommittedEvent,
		Operation:      "agent.cancel",
		Protocol:       "connect_unary",
		RequestID:      requestID,
		ConversationID: conversationID,
		Status:         "canceled",
		Fields:         safeStageFields(fields),
	})
}

func safeStageFields(fields map[string]any) map[string]any {
	safe := make(map[string]any, len(fields))
	for key, value := range fields {
		if normalized, ok := stageDiagnosticFieldValue(key, value); ok {
			safe[key] = normalized
		}
	}
	return safe
}

// commitImportFailureTerminal 把历史导入失败提交为请求终态。只改流状态并发布失败 end，
// 不写会话历史；换代后的旧来源由 failAtSource 的来源校验拒绝，不会终止新一轮。
func (service *Service) commitImportFailureTerminal(intent InboundIntent, expected *ActiveStream, source streamSource, cause error) {
	if service == nil || service.broker == nil || expected == nil || !source.bound {
		return
	}
	category, _ := importFailureDiagnostics(cause)
	message := "conversation history import failed"
	if category != "import_error" {
		message += " (" + category + ")"
	}
	if err := service.broker.failAtSource(expected, source, StreamEvent{
		End:                   true,
		TerminalErrorCode:     "import_failed",
		TerminalErrorMessage:  message,
		TerminalErrorCategory: category,
	}); err != nil {
		// 已被换代取代：旧来源不得终止新一轮，也不记录终态。
		return
	}
	service.recordConversationImport(intent, service.withImportChannel(service.newImportDiagContext(intent, source), intent), requestTerminalCommittedEvent, "failed", category, 0, map[string]any{
		"result":          "import_failed",
		"terminal_reason": "import_failed",
		"cancel_source":   cancelSourceNotApplicable,
		"import_stage":    "terminal",
	})
}
