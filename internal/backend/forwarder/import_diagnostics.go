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
	// conversationImportBlobResolvedEvent 每个导入操作、每个唯一 Blob 至多一条（见 emitImportedBlobResolved）。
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
	// cancelSourceChannelSwitch 为预留值：后端目前没有明确的“换通道”信号，
	// 换通道只表现为同会话新 run 的 request_superseded，因此不会主动产生该值。
	cancelSourceChannelSwitch = "channel_switch"
	// cancelSourceContext 为预留值：context.Canceled 目前不经取消 intent 传播。
	cancelSourceContext = "context_canceled"
	// cancelSourceNotApplicable 用于并非取消的终态（如 import_failed）：
	// 历史导入失败是请求失败，不是取消，不能伪造成取消来源。
	cancelSourceNotApplicable = "not_applicable"
)

// importFailureDiagnostics 把导入错误映射为安全的错误类别与诊断字段。
func importFailureDiagnostics(err error) (category string, fields map[string]any) {
	fields = map[string]any{"import_stage": "conversation_state"}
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

// maxImportedBlobResolvedEvents 限制单次导入逐条 blob 事件数量，防止带大量图片的长历史刷屏；
// 超出部分仍计入完成事件的汇总计数。
const maxImportedBlobResolvedEvents = 32

// recordImportedAttachments 发出去重后的 conversation_import_blob_resolved 事件，并返回
// 要合并进 conversation_import_completed 的汇总计数。
//   - 每个唯一 Blob 一条（键为 blob id，同一附件被多个轮次引用只记一次并累计 reference_count）。
//   - 只逐条记录 prefetched/local：跨通道失败最需要定位的来源；inline 仅计入汇总。
//   - 事件不含 Blob 内容、完整摘要或错误串。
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
	emitted := 0
	for _, record := range unique {
		if record.Source != importedBlobSourcePrefetched && record.Source != importedBlobSourceLocal {
			continue
		}
		if emitted >= maxImportedBlobResolvedEvents {
			break
		}
		emitted++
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

// classifyCancelSource 只依据既有取消原因枚举/文案归类。空原因来自客户端显式 CancelAction。
func classifyCancelSource(reason string) string {
	normalized := strings.ToLower(strings.TrimSpace(reason))
	switch {
	case normalized == "":
		return cancelSourceUser
	case strings.Contains(normalized, "superseded by newer request"), strings.Contains(normalized, "new_message_submitted"):
		return cancelSourceSuperseded
	case strings.Contains(normalized, "client disconnected"):
		return cancelSourceDisconnect
	case strings.Contains(normalized, "user aborted"), strings.Contains(normalized, "user stopped"):
		return cancelSourceUser
	default:
		return cancelSourceUnknown
	}
}

// classifyClientCancelOrigin 归类客户端显式 CancelAction 的原因：空原因是用户停止；
// 客户端自带的已知原因按含义归类；无法识别时为 unknown_cancel，而不是默认归因给用户。
func classifyClientCancelOrigin(reason string) string {
	return classifyCancelSource(reason)
}

// cancelSourceForIntent 优先使用产生取消的位置显式设置的 CancelOrigin，
// 仅在未设置时回退到按 CancelReason 文案归类（兼容未迁移的调用方）。
func cancelSourceForIntent(intent InboundIntent) string {
	if origin := strings.TrimSpace(intent.CancelOrigin); origin != "" {
		return origin
	}
	return classifyCancelSource(intent.CancelReason)
}

func (service *Service) recordCancelDiagnostic(intent InboundIntent, event string, result string) {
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
			"cancel_source": cancelSourceForIntent(intent),
		},
	})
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
