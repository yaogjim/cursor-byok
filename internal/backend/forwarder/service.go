// service.go 实现 forwarder 的主链路：Bidi 上行归一化、history 写入、provider 驱动和 RunSSE 下行。
package forwarder

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"cursor/gen/agentv1"
	"cursor/gen/aiserverv1"
	"cursor/internal/appdata"
	execbridge "cursor/internal/backend/agent/bridge/exec"
	interactionbridge "cursor/internal/backend/agent/bridge/interaction"
	runtimecore "cursor/internal/backend/agent/core"
	modeladapter "cursor/internal/backend/agent/model"
	promptengine "cursor/internal/backend/agent/prompt"
	protocol "cursor/internal/backend/agent/protocol"
	"cursor/internal/observability"
	"cursor/internal/requestlog"
	"cursor/internal/subscriptionauth"
)

const (
	providerResumeDebounce         = 200 * time.Millisecond
	completedExecRetention         = 15 * time.Second
	nonStreamingExecCloseGrace     = 1500 * time.Millisecond
	defaultSummaryCompletedThought = "Chat context summarized"
	providerDefaultMaxOutputTokens = 65536
	providerOutputSafetyTokens     = 1024

	runtimeThinkingEffortParameterID = "thinking_effort"
)

type parsedSubagentModelOverrides struct {
	Overrides map[string]runtimecore.SubagentModelOverrideSelection
	Ignored   []map[string]any
	RawCount  int
}

func parseSubagentModelOverrides(items []*agentv1.SubagentModelOverride) parsedSubagentModelOverrides {
	parsed := parsedSubagentModelOverrides{
		Overrides: make(map[string]runtimecore.SubagentModelOverrideSelection),
		RawCount:  len(items),
	}
	for index, item := range items {
		if item == nil {
			parsed.Ignored = append(parsed.Ignored, map[string]any{"index": index, "reason": "nil_override"})
			continue
		}
		subagentType := strings.TrimSpace(item.GetSubagentType())
		if subagentType == "" {
			parsed.Ignored = append(parsed.Ignored, map[string]any{"index": index, "reason": "empty_subagent_type"})
			continue
		}
		if _, exists := parsed.Overrides[subagentType]; exists {
			parsed.Ignored = append(parsed.Ignored, map[string]any{"index": index, "subagent_type": subagentType, "reason": "duplicate_overrides_previous"})
		}
		switch selection := item.GetSelection().(type) {
		case *agentv1.SubagentModelOverride_Model:
			model := selection.Model
			modelID := strings.TrimSpace(model.GetModelId())
			if modelID == "" {
				parsed.Ignored = append(parsed.Ignored, map[string]any{"index": index, "subagent_type": subagentType, "reason": "empty_model_id"})
				continue
			}
			parsed.Overrides[subagentType] = (runtimecore.SubagentModelOverrideSelection{
				SubagentType:                  subagentType,
				Selection:                     "model",
				ModelID:                       modelID,
				MaxMode:                       model.GetMaxMode(),
				ParameterCount:                len(model.GetParameters()),
				Parameters:                    model.GetParameters(),
				BuiltInModel:                  model.GetBuiltInModel(),
				IsVariantStringRepresentation: protocol.IsLegacyVariantStringRepresentation(model),
			}).Clone()
		case *agentv1.SubagentModelOverride_Inherit:
			parsed.Overrides[subagentType] = runtimecore.SubagentModelOverrideSelection{
				SubagentType: subagentType,
				Selection:    "inherit",
			}
		case *agentv1.SubagentModelOverride_Disabled:
			parsed.Overrides[subagentType] = runtimecore.SubagentModelOverrideSelection{
				SubagentType: subagentType,
				Selection:    "disabled",
			}
		default:
			parsed.Ignored = append(parsed.Ignored, map[string]any{"index": index, "subagent_type": subagentType, "reason": "unknown_selection"})
		}
	}
	return parsed
}

func taskSubagentModelResolutionPayload(invocation runtimecore.ToolInvocation, parentModelID string, overrides map[string]runtimecore.SubagentModelOverrideSelection) map[string]any {
	if strings.TrimSpace(invocation.ToolName) != "Task" {
		return nil
	}
	var args map[string]any
	if err := json.Unmarshal(invocation.ArgsJSON, &args); err != nil {
		return map[string]any{
			"tool_call_id": strings.TrimSpace(invocation.CallID),
			"parse_error":  err.Error(),
		}
	}
	subagentType := readStringMapValue(args, "subagent_type", "subagentType")
	taskRequestedModelID := readStringMapValue(args, "model", "model_id", "modelId")
	effectiveModelID := taskRequestedModelID
	selection := "none"
	disabled := false
	overrideHit := false
	matchedSubagentType := ""
	if override, matched, ok := runtimecore.LookupSubagentModelOverride(overrides, subagentType); ok {
		overrideHit = true
		matchedSubagentType = matched
		selection = strings.TrimSpace(override.Selection)
		switch selection {
		case "model":
			effectiveModelID = strings.TrimSpace(override.ModelID)
		case "inherit":
			effectiveModelID = strings.TrimSpace(parentModelID)
		case "disabled":
			disabled = true
			effectiveModelID = ""
		}
	}
	if effectiveModelID == "" && !disabled {
		effectiveModelID = strings.TrimSpace(parentModelID)
	}
	payload := map[string]any{
		"tool_call_id":            strings.TrimSpace(invocation.CallID),
		"subagent_type":           subagentType,
		"override_hit":            overrideHit,
		"selection":               selection,
		"task_requested_model_id": taskRequestedModelID,
		"parent_model_id":         strings.TrimSpace(parentModelID),
		"effective_model_id":      strings.TrimSpace(effectiveModelID),
		"disabled":                disabled,
	}
	if matchedSubagentType != "" {
		payload["matched_subagent_type"] = matchedSubagentType
	}
	return payload
}

func rewriteTaskInvocationModelForDisplay(invocation runtimecore.ToolInvocation, parentModelID string, overrides map[string]runtimecore.SubagentModelOverrideSelection) runtimecore.ToolInvocation {
	if strings.TrimSpace(invocation.ToolName) != "Task" {
		return invocation
	}
	var args map[string]any
	if err := json.Unmarshal(invocation.ArgsJSON, &args); err != nil {
		return invocation
	}
	subagentType := readStringMapValue(args, "subagent_type", "subagentType")
	override, _, ok := runtimecore.LookupSubagentModelOverride(overrides, subagentType)
	if !ok {
		return invocation
	}
	effectiveModelID := ""
	switch strings.TrimSpace(override.Selection) {
	case "model":
		effectiveModelID = strings.TrimSpace(override.ModelID)
	case "inherit":
		effectiveModelID = strings.TrimSpace(parentModelID)
	default:
		return invocation
	}
	if effectiveModelID == "" {
		return invocation
	}
	args["model"] = effectiveModelID
	rewrittenArgs, err := json.Marshal(args)
	if err != nil {
		return invocation
	}
	invocation.ArgsJSON = rewrittenArgs
	return invocation
}

func readStringMapValue(args map[string]any, keys ...string) string {
	for _, key := range keys {
		value, ok := args[key]
		if !ok {
			continue
		}
		switch typed := value.(type) {
		case string:
			return strings.TrimSpace(typed)
		case fmt.Stringer:
			return strings.TrimSpace(typed.String())
		}
	}
	return ""
}

func cloneSubagentModelOverrides(overrides map[string]runtimecore.SubagentModelOverrideSelection) map[string]runtimecore.SubagentModelOverrideSelection {
	if len(overrides) == 0 {
		return nil
	}
	cloned := make(map[string]runtimecore.SubagentModelOverrideSelection, len(overrides))
	for key, value := range overrides {
		cloned[strings.TrimSpace(key)] = value.Clone()
	}
	return cloned
}

func subagentModelOverrideSummaries(overrides map[string]runtimecore.SubagentModelOverrideSelection) []map[string]any {
	if len(overrides) == 0 {
		return nil
	}
	keys := make([]string, 0, len(overrides))
	for key := range overrides {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	summaries := make([]map[string]any, 0, len(keys))
	for _, key := range keys {
		selection := overrides[key]
		summary := map[string]any{
			"subagent_type": strings.TrimSpace(selection.SubagentType),
			"selection":     strings.TrimSpace(selection.Selection),
		}
		if strings.TrimSpace(selection.ModelID) != "" {
			summary["model_id"] = strings.TrimSpace(selection.ModelID)
		}
		if selection.MaxMode {
			summary["max_mode"] = true
		}
		if selection.ParameterCount > 0 {
			summary["parameter_count"] = selection.ParameterCount
		}
		if selection.BuiltInModel {
			summary["built_in_model"] = true
		}
		if selection.IsVariantStringRepresentation {
			summary["is_variant_string_representation"] = true
		}
		summaries = append(summaries, summary)
	}
	return summaries
}

type Service struct {
	store                    *ConversationFileStore
	contentBlobs             *ContentBlobStore
	usageStore               *UsageFileStore
	requestIndex             *requestlog.Store
	codebaseIndexStore       *CodebaseIndexStore
	docsIndexStore           *DocsIndexStore
	rules                    *UserRuleStore
	projector                *HistoryProjector
	compiler                 PromptCompiler
	provider                 ProviderGateway
	resolver                 modeladapter.ChannelResolver
	modelMemory              agentModelMemory
	broker                   *StreamBroker
	recorder                 *artifactRecorder
	debug                    *debugRecorder
	execBridge               execbridge.ExecBridge
	interactionBridge        interactionbridge.InteractionBridge
	appendSeq                *appendSequenceTracker
	subagentRuns             *SubagentRunStore
	streamContinuationSource streamContinuationSettingsSource
	testStreamContinuation   *StreamContinuationSettings
	// actorCommandTestHook 仅由测试注入，用于在 actor 命令执行前建立同步点；
	// 使用原子指针保证测试设置/清理与 actor 读取在 -race 下安全。
	actorCommandTestHook atomic.Pointer[actorCommandTestHookFunc]
	// runPersistedTestHook 仅由测试注入，用于在 run 越过落盘点之后制造确定性失败，
	// 覆盖“落盘后失败”的记账与安全恢复；生产路径恒为 nil，不影响行为。
	runPersistedTestHook atomic.Pointer[runPersistedTestHookFunc]
	// cancelAfterSnapshotTestHook 仅由测试注入，用于在取消快照采集之后注入换代，
	// 验证锁外副作用按代次保护；生产路径恒为 nil。
	cancelAfterSnapshotTestHook atomic.Pointer[cancelAfterSnapshotTestHookFunc]
}

type actorCommandTestHookFunc func(*ActiveStream, streamCommand)

// runPersistedTestHookFunc 在用户回合落盘之后、启动 run 之前被调用；返回错误即模拟落盘后失败。
type runPersistedTestHookFunc func() error

// cancelAfterSnapshotTestHookFunc 在取消 handler 采集本代快照之后、执行锁外副作用之前被调用。
type cancelAfterSnapshotTestHookFunc func(*ActiveStream)

func (service *Service) setCancelAfterSnapshotTestHook(hook cancelAfterSnapshotTestHookFunc) {
	if service == nil {
		return
	}
	if hook == nil {
		service.cancelAfterSnapshotTestHook.Store(nil)
		return
	}
	service.cancelAfterSnapshotTestHook.Store(&hook)
}

func (service *Service) setActorCommandTestHook(hook actorCommandTestHookFunc) {
	if service == nil {
		return
	}
	if hook == nil {
		service.actorCommandTestHook.Store(nil)
		return
	}
	service.actorCommandTestHook.Store(&hook)
}

func (service *Service) setRunPersistedTestHook(hook runPersistedTestHookFunc) {
	if service == nil {
		return
	}
	if hook == nil {
		service.runPersistedTestHook.Store(nil)
		return
	}
	service.runPersistedTestHook.Store(&hook)
}

// applyRunPersistedTestHook 只在测试注入时产生错误；生产路径为空操作。
func (service *Service) applyRunPersistedTestHook() error {
	if service == nil {
		return nil
	}
	hook := service.runPersistedTestHook.Load()
	if hook == nil {
		return nil
	}
	return (*hook)()
}

type agentModelMemory interface {
	LastAgentModelHash() string
	SaveLastAgentModelHash(context.Context, string) error
}

// NewService 使用默认依赖创建 forwarder 服务。
func NewService(historyRoot string, resolver modeladapter.ChannelResolver, captures ...captureRecorder) *Service {
	return NewServiceWithCredentials(historyRoot, resolver, nil, captures...)
}

func NewServiceWithCredentials(historyRoot string, resolver modeladapter.ChannelResolver, credentials subscriptionauth.CredentialResolver, captures ...captureRecorder) *Service {
	projector := NewHistoryProjector()
	store := NewConversationFileStore(historyRoot)
	contentBlobs := NewContentBlobStore(historyRoot)
	broker := NewStreamBroker()
	rules := NewUserRuleStore(appdata.RulesRootPath())
	var modelMemory agentModelMemory
	if candidate, ok := resolver.(agentModelMemory); ok {
		modelMemory = candidate
	}
	var debugConfig debugLogConfig
	if candidate, ok := resolver.(debugLogConfig); ok {
		debugConfig = candidate
	}
	debug := newDebugRecorder(historyRoot, broker, debugConfig, captures...)
	service := &Service{
		store:              store,
		contentBlobs:       contentBlobs,
		usageStore:         NewUsageFileStore(historyRoot),
		requestIndex:       requestlog.NewStore(historyRoot, requestIndexRetention),
		codebaseIndexStore: NewCodebaseIndexStore(appdata.CodebaseIndexRootPath()),
		docsIndexStore:     NewDocsIndexStore(appdata.DocsIndexRootPath()),
		rules:              rules,
		projector:          projector,
		compiler:           NewPromptCompiler(projector, NewToolCatalog(), NewReminderInjector(), rules, contentBlobs),
		provider:           NewProviderGateway(resolver, credentials),
		resolver:           resolver,
		modelMemory:        modelMemory,
		broker:             broker,
		recorder:           newArtifactRecorder(store, broker, debug),
		debug:              debug,
		execBridge:         execbridge.NewBridge(),
		interactionBridge:  interactionbridge.NewBridge(),
		appendSeq:          newAppendSequenceTracker(),
		subagentRuns:       NewSubagentRunStore(historyRoot),
	}
	if store != nil {
		store.observe = service.observeSessionStoreIO
	}
	if candidate, ok := resolver.(streamContinuationSettingsSource); ok {
		service.streamContinuationSource = candidate
	}
	service.reconcileRuleProjection("startup", "")
	service.startHistoryMaintenance()
	service.startSubagentRecovery()
	return service
}

func (service *Service) Close() {
	if service == nil || service.debug == nil {
		return
	}
	service.debug.Close()
}

func (service *Service) ActiveProviderCount() int {
	if service == nil || service.broker == nil {
		return 0
	}
	return service.broker.ActiveProviderCount()
}

func (service *Service) WaitForProvidersIdle(ctx context.Context) {
	if service == nil || service.broker == nil {
		return
	}
	service.broker.WaitForIdle(ctx)
}

func (service *Service) CancelActiveProviders(message string) int {
	if service == nil || service.broker == nil {
		return 0
	}
	return service.broker.CancelActiveProviders(message)
}

func (service *Service) BeginActiveProvider(requestID string, onCancel func()) (finish func()) {
	finish = func() {}
	if service == nil || service.broker == nil {
		return finish
	}
	stream, err := service.broker.OpenStream(strings.TrimSpace(requestID), "", 0, "", "", agentv1.AgentMode_AGENT_MODE_AGENT, "")
	if err != nil || stream == nil {
		return finish
	}
	stream.mu.Lock()
	stream.ProviderActive = true
	stream.ProviderCancel = func() {
		if onCancel != nil {
			onCancel()
		}
	}
	stream.mu.Unlock()
	return func() {
		stream.mu.Lock()
		stream.ProviderActive = false
		stream.ProviderCancel = nil
		stream.mu.Unlock()
	}
}

// newServiceWithDependencies 主要用于测试场景，允许注入替身依赖。
func newServiceWithDependencies(store *ConversationFileStore, projector *HistoryProjector, compiler PromptCompiler, provider ProviderGateway, broker *StreamBroker) *Service {
	historyRoot := ""
	if store != nil {
		historyRoot = store.HistoryDir()
	}
	debug := newDebugRecorder(historyRoot, broker, nil)
	service := &Service{
		store:              store,
		contentBlobs:       NewContentBlobStore(historyRoot),
		rules:              NewUserRuleStore(appdata.RulesRootPath()),
		projector:          projector,
		compiler:           compiler,
		provider:           provider,
		broker:             broker,
		usageStore:         NewUsageFileStore(store.HistoryDir()),
		codebaseIndexStore: NewCodebaseIndexStore(appdata.CodebaseIndexRootPath()),
		docsIndexStore:     NewDocsIndexStore(appdata.DocsIndexRootPath()),
		recorder:           newArtifactRecorder(store, broker, debug),
		debug:              debug,
		execBridge:         execbridge.NewBridge(),
		interactionBridge:  interactionbridge.NewBridge(),
		appendSeq:          newAppendSequenceTracker(),
		subagentRuns:       NewSubagentRunStore(historyRoot),
	}
	if store != nil {
		store.observe = service.observeSessionStoreIO
	}
	return service
}

// BidiAppend 处理 legacy Bidi 上行，把用户输入和外部结果归一化后写入 history。
func (service *Service) BidiAppend(ctx context.Context, req *connect.Request[aiserverv1.BidiAppendRequest]) (*connect.Response[aiserverv1.BidiAppendResponse], error) {
	if service == nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("forwarder service is nil"))
	}
	requestID := protocol.NormalizeRequestID(protocol.ReadAppendRequestID(req.Msg))
	if requestID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("request_id is required"))
	}
	appendSeqno := req.Msg.GetAppendSeqno()
	dataHex := req.Msg.GetData()
	trace := service.beginBidiRequestTrace(ctx, requestID, appendSeqno)
	defer trace.finish()

	// 先完整解码：序号幂等判定必须基于解码后的确定身份（会话、稳定 message ID、确定性摘要），
	// 且必须在 OpenStream、取消其他请求和落盘之前完成。
	trace.setStage("decode")
	payload, payloadSource, err := protocol.ReadAppendPayload(req.Msg)
	if err != nil {
		service.debug.LogBidiRaw(ctx, requestID, "", appendSeqno, dataHex, "decode_error", map[string]any{
			"error": err.Error(),
		})
		service.appendSeq.Skip(ctx, requestID, appendSeqno)
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	payloadLog := map[string]any{
		"payload_bytes":  len(payload),
		"payload_source": payloadSource,
	}
	message, clientKind, err := protocol.DecodeAgentClientMessageBytes(payload)
	if err != nil {
		service.debug.LogBidiRaw(ctx, requestID, "", appendSeqno, dataHex, "decode_error", mergeDebugFields(payloadLog, map[string]any{
			"error": err.Error(),
		}))
		service.appendSeq.Skip(ctx, requestID, appendSeqno)
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	identity := buildAppendSequenceIdentity(requestID, appendSeqno, clientKind, message)

	trace.setStage("sequence_wait")
	sequenceStarted := time.Now()
	appendTicket, disposition, err := service.appendSeq.Acquire(ctx, requestID, appendSeqno, identity)
	trace.observe("sequence_wait", sequenceStarted, err, map[string]any{"disposition": string(disposition)})
	if err != nil {
		return nil, connect.NewError(connect.CodeCanceled, err)
	}
	if disposition == appendSequenceStale {
		log.Printf("forwarder ignored stale bidi append request_id=%s append_seqno=%d", requestID, appendSeqno)
		service.debug.LogBidiRaw(ctx, requestID, "", appendSeqno, dataHex, "stale", nil)
		return connect.NewResponse(&aiserverv1.BidiAppendResponse{}), nil
	}
	if disposition == appendSequenceDuplicate {
		// 重传只需确认，不能依赖可能已经清理的活动流来解析意图。
		log.Printf("forwarder ignored duplicate bidi append request_id=%s append_seqno=%d", requestID, appendSeqno)
		service.debug.LogBidiRaw(ctx, requestID, identity.ConversationID, appendSeqno, dataHex, "duplicate", mergeDebugFields(payloadLog, map[string]any{
			"client_kind": strings.TrimSpace(clientKind),
			"message_id":  identity.MessageID,
		}))
		return connect.NewResponse(&aiserverv1.BidiAppendResponse{}), nil
	}
	intent, err := service.decodeInboundIntent(requestID, message, clientKind)
	if err != nil {
		service.debug.LogBidiRaw(ctx, requestID, "", appendSeqno, dataHex, "intent_error", mergeDebugFields(payloadLog, map[string]any{
			"client_kind": strings.TrimSpace(clientKind),
			"error":       err.Error(),
		}))
		service.debug.LogBidiDecoded(ctx, requestID, "", appendSeqno, clientKind, message, InboundIntent{RequestID: requestID}, map[string]any{
			"error": err.Error(),
		})
		// 没有入队，归还执行或恢复权。已落盘的记录仍保留，后续可再尝试恢复。
		appendTicket.Fail()
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	switch disposition {
	case appendSequenceRecoverable:
		// 同身份的用户回合已经落盘，但上一轮没有走到收口：绝不重写历史，
		// 只能在确认落盘记录属于本请求时复用已落盘数据恢复；恢复失败要如实报错而不是静默 ack，
		// 并归还恢复权，让后续重传还能再试一次恢复。
		// 恢复权同样来自序号门，并携带首轮真实落盘到的 turn：
		// 只能恢复这个确切的落盘回合，不能只凭 request_id / conversation_id 猜。
		if err := service.resumePersistedRun(intent, appendTicket.PersistedTurn()); err != nil {
			appendTicket.Fail()
			log.Printf("forwarder failed to recover persisted bidi append request_id=%s append_seqno=%d err=%v", requestID, appendSeqno, err)
			service.debug.LogBidiRaw(ctx, requestID, intent.ConversationID, appendSeqno, dataHex, "recoverable", mergeDebugFields(payloadLog, map[string]any{
				"client_kind": strings.TrimSpace(clientKind),
				"message_id":  identity.MessageID,
				"recovered":   false,
				"error":       err.Error(),
			}))
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		appendTicket.Complete()
		log.Printf("forwarder recovered persisted bidi append request_id=%s append_seqno=%d", requestID, appendSeqno)
		service.debug.LogBidiRaw(ctx, requestID, intent.ConversationID, appendSeqno, dataHex, "recoverable", mergeDebugFields(payloadLog, map[string]any{
			"client_kind": strings.TrimSpace(clientKind),
			"message_id":  identity.MessageID,
			"recovered":   true,
		}))
		return connect.NewResponse(&aiserverv1.BidiAppendResponse{}), nil
	}
	service.debug.LogBidiRaw(ctx, requestID, intent.ConversationID, appendSeqno, dataHex, "accepted", mergeDebugFields(payloadLog, map[string]any{
		"client_kind":          strings.TrimSpace(clientKind),
		"message_id":           identity.MessageID,
		"sequence_disposition": string(disposition),
	}))
	service.debug.LogBidiDecoded(ctx, requestID, intent.ConversationID, appendSeqno, clientKind, message, intent, nil)
	trace.setConversation(intent.ConversationID)
	// 落盘事实优先：run 越过持久化边界即记账，即使随后失败也不能被重传写第二遍。
	intent.onPersisted = appendTicket.Persisted
	settled := atomic.Bool{}
	settle := func(commandErr error) {
		if !settled.CompareAndSwap(false, true) {
			return
		}
		// 成功由 actor 实际执行结果决定；请求 ctx 取消不影响这里的判定。
		if commandErr == nil || shouldAcknowledgeInterruptedInboundIntent(intent, commandErr) {
			appendTicket.Commit()
			return
		}
		// 未落盘：释放序号允许同载荷重试；已落盘：Fail 是空操作，落盘事实不会被撤销。
		appendTicket.Fail()
	}
	trace.setStage("dispatch")
	if err := service.dispatchInboundIntentWithSettle(trace, intent, settle); err != nil {
		// 请求 ctx 在 actor 等待期间取消时立即返回；已入队命令仍由 actor 按 FIFO 执行，
		// 其终态通过 settle 写回序号账本，因此这里只决定 HTTP 响应。
		// 注意：handler 退出时绝不能再替已入队命令收口，否则会抢在真实落盘之前把序号记成失败。
		if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(err, ctxErr) {
			return nil, connect.NewError(connect.CodeCanceled, err)
		}
		if shouldAcknowledgeInterruptedInboundIntent(intent, err) {
			service.debug.LogRuntime(ctx, requestID, intent.ConversationID, "dispatch_interrupted_ignored", map[string]any{
				"kind":  strings.TrimSpace(intent.Kind),
				"error": err.Error(),
			})
			return connect.NewResponse(&aiserverv1.BidiAppendResponse{}), nil
		}
		service.debug.LogRuntime(ctx, requestID, intent.ConversationID, "dispatch_error", map[string]any{
			"kind":  strings.TrimSpace(intent.Kind),
			"error": err.Error(),
		})
		code := connect.CodeInvalidArgument
		if strings.TrimSpace(intent.Kind) == "run" {
			code = connect.CodeInternal
		}
		return nil, connect.NewError(code, err)
	}
	service.debug.LogRuntime(ctx, requestID, intent.ConversationID, "inbound_intent_dispatched", map[string]any{
		"kind":            strings.TrimSpace(intent.Kind),
		"thinking_effort": strings.TrimSpace(intent.ThinkingEffort),
		"prewarm":         intent.Prewarm,
		"ignored_reason":  strings.TrimSpace(intent.IgnoredReason),
	})

	return connect.NewResponse(&aiserverv1.BidiAppendResponse{}), nil
}

func mergeDebugFields(base map[string]any, extra map[string]any) map[string]any {
	merged := make(map[string]any, len(base)+len(extra))
	for key, value := range base {
		merged[key] = value
	}
	for key, value := range extra {
		merged[key] = value
	}
	return merged
}

func shouldAcknowledgeInterruptedInboundIntent(intent InboundIntent, err error) bool {
	if !errors.Is(err, errProviderLoopInterrupted) {
		return false
	}
	switch strings.TrimSpace(intent.Kind) {
	case "metadata", "kv_result", "exec_result", "exec_control", "interaction_result", "cancel":
		return true
	default:
		return false
	}
}

// RunSSE 订阅指定 request 的活动流，优先回放 backlog，在 backlog 清空期间按 5 秒周期发送心跳。
func (service *Service) RunSSE(ctx context.Context, req *connect.Request[aiserverv1.BidiRequestId], stream *connect.ServerStream[agentv1.AgentServerMessage]) error {
	if service == nil {
		return connect.NewError(connect.CodeInternal, fmt.Errorf("forwarder service is nil"))
	}
	requestID := protocol.NormalizeRequestID(protocol.ReadBidiRequestID(req.Msg))
	if requestID == "" {
		return buildRunSSECustomError(connect.CodeInvalidArgument, "请求参数无效", fmt.Errorf("request_id is required"))
	}
	subscriberID, signal, err := service.broker.Subscribe(requestID)
	if err != nil {
		return buildRunSSECustomError(connect.CodeInvalidArgument, "请求参数无效", err)
	}
	service.debug.LogRunSSE(ctx, requestID, "", "subscribe", map[string]any{
		"subscriber_id": subscriberID,
	})
	defer func() {
		remaining := service.broker.Unsubscribe(requestID, subscriberID)
		service.debug.LogRunSSE(context.Background(), requestID, "", "unsubscribe", map[string]any{
			"subscriber_id":         subscriberID,
			"remaining_subscribers": remaining,
		})
		if remaining == 0 {
			// RunSSE 连接短暂抖动时，给活跃 provider 一段重连宽限期，
			// 避免把本来还能正常收口的请求直接打成 context canceled。
			if !service.scheduleOrphanCancelActor(requestID, "[canceled] RunSSE client disconnected") {
				service.broker.RemoveIfIdle(requestID)
			}
		}
	}()

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	cursor := 0
	for {
		backlog, err := service.broker.ReadFromCursor(requestID, cursor)
		if err != nil {
			service.debug.LogRunSSE(ctx, requestID, "", "read_error", map[string]any{
				"cursor": cursor,
				"error":  err.Error(),
			})
			return nil
		}
		if len(backlog) > 0 {
			for _, event := range backlog {
				if event.Message != nil {
					if err := stream.Send(event.Message); err != nil {
						service.debug.LogRunSSE(ctx, requestID, "", "send_error", map[string]any{
							"cursor":       cursor,
							"message_case": agentServerMessageCase(event.Message),
							"message":      service.debug.ServerMessagePayload(ctx, event.Message),
							"error":        err.Error(),
						})
						return err
					}
					service.debug.LogRunSSE(ctx, requestID, "", "send_message", map[string]any{
						"cursor":       cursor,
						"message_case": agentServerMessageCase(event.Message),
						"message":      service.debug.ServerMessagePayload(ctx, event.Message),
					})
				}
				cursor++
				if event.End {
					service.debug.LogRunSSE(ctx, requestID, "", "terminal", map[string]any{
						"cursor":                 cursor,
						"terminal_error_code":    strings.TrimSpace(event.TerminalErrorCode),
						"terminal_error_message": strings.TrimSpace(event.TerminalErrorMessage),
						"http_status":            firstNonEmpty(strings.TrimSpace(event.TerminalHTTPStatus), "not_recorded"),
						"error_category":         firstNonEmpty(strings.TrimSpace(event.TerminalErrorCategory), "not_recorded"),
						"model_call_id":          strings.TrimSpace(event.TerminalModelCallID),
						"request_id":             firstNonEmpty(strings.TrimSpace(event.TerminalRequestID), strings.TrimSpace(requestID)),
						"is_retryable":           terminalEventRetryable(event),
					})
					return buildTerminalStreamError(event)
				}
			}
			continue
		}
		select {
		case <-ctx.Done():
			service.debug.LogRunSSE(ctx, requestID, "", "client_context_done", map[string]any{
				"cursor": cursor,
				"error":  ctx.Err().Error(),
			})
			if backlog, err := service.broker.ReadFromCursor(requestID, cursor); err == nil {
				for _, event := range backlog {
					cursor++
					if event.End {
						service.debug.LogRunSSE(context.Background(), requestID, "", "terminal_after_context_done", map[string]any{
							"cursor":                 cursor,
							"terminal_error_code":    strings.TrimSpace(event.TerminalErrorCode),
							"terminal_error_message": strings.TrimSpace(event.TerminalErrorMessage),
							"http_status":            firstNonEmpty(strings.TrimSpace(event.TerminalHTTPStatus), "not_recorded"),
							"error_category":         firstNonEmpty(strings.TrimSpace(event.TerminalErrorCategory), "not_recorded"),
							"model_call_id":          strings.TrimSpace(event.TerminalModelCallID),
							"request_id":             firstNonEmpty(strings.TrimSpace(event.TerminalRequestID), strings.TrimSpace(requestID)),
							"is_retryable":           terminalEventRetryable(event),
						})
						return buildTerminalStreamError(event)
					}
				}
			}
			return nil
		case <-signal:
			continue
		case <-ticker.C:
		}
		if backlog, err := service.broker.ReadFromCursor(requestID, cursor); err != nil {
			service.debug.LogRunSSE(ctx, requestID, "", "read_error", map[string]any{
				"cursor": cursor,
				"error":  err.Error(),
			})
			return nil
		} else if len(backlog) > 0 {
			continue
		}
		heartbeat := buildHeartbeatMessage()
		if err := stream.Send(heartbeat); err != nil {
			service.debug.LogRunSSE(ctx, requestID, "", "heartbeat_error", map[string]any{
				"cursor":       cursor,
				"message_case": agentServerMessageCase(heartbeat),
				"message":      service.debug.ServerMessagePayload(ctx, heartbeat),
				"error":        err.Error(),
			})
			return err
		}
		service.debug.LogRunSSE(ctx, requestID, "", "heartbeat", map[string]any{
			"cursor":       cursor,
			"message_case": agentServerMessageCase(heartbeat),
			"message":      service.debug.ServerMessagePayload(ctx, heartbeat),
		})
	}
}

// decodeInboundIntent 把 legacy AgentClientMessage 映射为 forwarder 内部 intent。
func (service *Service) decodeInboundIntent(requestID string, message *agentv1.AgentClientMessage, clientKind string) (InboundIntent, error) {
	intent := InboundIntent{
		RequestID:     strings.TrimSpace(requestID),
		ClientMessage: message,
	}
	var err error
	switch strings.TrimSpace(clientKind) {
	case "run_request":
		runRequest := message.GetRunRequest()
		if runRequest == nil {
			return InboundIntent{}, fmt.Errorf("run_request payload is required")
		}
		conversationID := strings.TrimSpace(runRequest.GetConversationId())
		if conversationID == "" {
			return InboundIntent{}, fmt.Errorf("conversation_id is required in run_request")
		}
		intent.ConversationID = conversationID
		intent.ConversationState = runRequest.GetConversationState()
		intent.PreFetchedBlobs = runRequest.GetPreFetchedBlobs()
		intent.UserMessage = extractUserMessage(message)
		intent.RequestContext = extractRequestContext(message)
		if service.shouldIgnoreEmptyResumeRunRequest(requestID, runRequest, intent.UserMessage, intent.RequestContext) {
			intent.Kind = "metadata"
			intent.StartsRun = false
			intent.HasExplicitMode = false
			intent.ModeSource = ModeSourceUnknown
			intent.IgnoredReason = "empty_resume_without_pending_continuation"
			return intent, nil
		}
		intent.Kind = "run"
		intent.StartsRun = true
		intent.Mode, intent.ModeSource, intent.HasExplicitMode, err = extractRunMode(message)
		if err != nil {
			return InboundIntent{}, err
		}
		intent.ModelID = extractRequestedModelID(message)
		intent.ThinkingEffort = extractRuntimeThinkingEffort(message)
		intent.SubagentTypeName = strings.TrimSpace(runRequest.GetSubagentTypeName())
		parsedOverrides := parseSubagentModelOverrides(runRequest.GetSubagentModelOverrides())
		intent.SubagentModelOverrides = parsedOverrides.Overrides
		service.debug.LogRuntime(context.Background(), intent.RequestID, intent.ConversationID, "subagent_model_overrides_parsed", map[string]any{
			"override_count": parsedOverrides.RawCount,
			"valid_count":    len(parsedOverrides.Overrides),
			"ignored_count":  len(parsedOverrides.Ignored),
			"overrides":      subagentModelOverrideSummaries(parsedOverrides.Overrides),
			"ignored":        parsedOverrides.Ignored,
		})
		if intent.ModelID == "" {
			intent.ModelID = "default"
		}
		intent.ModelName = service.resolveRequestedModelName(message, intent.ModelID)
	case "prewarm_request":
		prewarmRequest := message.GetPrewarmRequest()
		if prewarmRequest == nil {
			return InboundIntent{}, fmt.Errorf("prewarm_request payload is required")
		}
		conversationID := strings.TrimSpace(prewarmRequest.GetConversationId())
		if conversationID == "" {
			return InboundIntent{}, fmt.Errorf("conversation_id is required in prewarm_request")
		}
		intent.Kind = "run"
		intent.Prewarm = true
		intent.StartsRun = true
		intent.ConversationID = conversationID
		intent.SubagentTypeName = strings.TrimSpace(prewarmRequest.GetSubagentTypeName())
		intent.ConversationState = prewarmRequest.GetConversationState()
		intent.PreFetchedBlobs = prewarmRequest.GetPreFetchedBlobs()
		intent.Mode, intent.ModeSource, intent.HasExplicitMode, err = extractPrewarmMode(prewarmRequest)
		if err != nil {
			return InboundIntent{}, err
		}
		intent.ModelID = firstNonEmpty(extractRequestedModelID(message), "default")
		intent.ThinkingEffort = extractRuntimeThinkingEffort(message)
		intent.ModelName = service.resolveRequestedModelName(message, intent.ModelID)
	case "conversation_action":
		action := message.GetConversationAction()
		if action == nil {
			return InboundIntent{}, fmt.Errorf("conversation_action payload is required")
		}
		intent.UserMessage = extractConversationActionUserMessage(action)
		intent.RequestContext = extractConversationActionRequestContext(action)
		intent.StartsRun = conversationActionStartsRun(action)
		intent.Mode, intent.ModeSource, intent.HasExplicitMode, err = extractConversationActionMode(action)
		if err != nil {
			return InboundIntent{}, err
		}
		switch item := action.GetAction().(type) {
		case *agentv1.ConversationAction_CancelAction:
			intent.Kind = "cancel"
			intent.CancelReason = strings.TrimSpace(item.CancelAction.GetReason())
		default:
			if intent.StartsRun || intent.HasExplicitMode {
				if stream, ok := service.broker.Get(intent.RequestID); ok && stream != nil {
					stream.mu.Lock()
					intent.ConversationID = strings.TrimSpace(stream.ConversationID)
					intent.ModelID = strings.TrimSpace(stream.ModelID)
					intent.ModelName = strings.TrimSpace(stream.ModelName)
					intent.ThinkingEffort = strings.TrimSpace(stream.ThinkingEffort)
					if !intent.HasExplicitMode && stream.Mode != agentv1.AgentMode_AGENT_MODE_UNSPECIFIED {
						intent.Mode = stream.Mode
					}
					if stream.CheckpointConversation != nil {
						intent.SubagentTypeName = strings.TrimSpace(stream.CheckpointConversation.SubagentTypeName)
					}
					stream.mu.Unlock()
				}
				if strings.TrimSpace(intent.ConversationID) == "" {
					return InboundIntent{}, fmt.Errorf("conversation_action requires active request context")
				}
			}
			if intent.StartsRun {
				intent.Kind = "run"
				intent.StartsRun = true
				if intent.ModelID == "" {
					intent.ModelID = "default"
				}
			} else {
				intent.Kind = "metadata"
			}
		}
	case "exec_client_message":
		intent.Kind = "exec_result"
		intent.ExecClientMessage = message.GetExecClientMessage()
	case "exec_client_control_message":
		intent.Kind = "exec_control"
		intent.ExecClientControlMessage = message.GetExecClientControlMessage()
	case "interaction_response":
		intent.Kind = "interaction_result"
		intent.InteractionResponse = message.GetInteractionResponse()
	case "kv_client_message":
		intent.Kind = "kv_result"
		intent.KVClientMessage = message.GetKvClientMessage()
	case "client_heartbeat":
		intent.Kind = "metadata"
	default:
		return InboundIntent{}, fmt.Errorf("unsupported client message kind: %s", clientKind)
	}
	intent.ManualCompaction = resolveInboundManualCompaction(message, intent.UserMessage)
	return intent, nil
}

// handleRunIntent 处理 run/prewarm 类 intent，负责建会话、写 turn 和拉起 provider。
func (service *Service) handleRunIntent(intent InboundIntent) error {
	if stream, ok := service.broker.Get(intent.RequestID); ok && stream != nil && !streamIntentGenerationMatches(stream, intent) {
		return errStreamCommandSuperseded
	}
	intent.UserMessage = normalizeUserMessageForStorage(intent.UserMessage)
	conversation, effectiveMode, turnSeq, initialEntries, err := service.bootstrapRuntimeConversation(intent)
	if err != nil {
		return err
	}
	if intent.RequestContext != nil {
		if folder := normalizeAgentTranscriptsFolder(intent.RequestContext.GetEnv().GetAgentTranscriptsFolder()); folder != "" {
			conversation.AgentTranscriptsFolder = folder
		}
	}
	rewindDecision := service.decideRunRewind(intent, conversation)
	if rewindDecision.Evaluated && !rewindDecision.Apply {
		service.logRunRewindDecision(intent.RequestID, intent.ConversationID, "rewind_skipped", rewindDecision)
	}
	if rewindDecision.Apply {
		service.logRunRewindDecision(intent.RequestID, intent.ConversationID, "rewind_detected", rewindDecision)
		turnSeq = rewindDecision.TargetTurnSeq
		initialEntries, err = buildRunEntries(intent, effectiveMode, turnSeq)
		if err != nil {
			return err
		}
	}
	if service.store != nil {
		if rewindDecision.Apply {
			persisted, err := service.store.ReplaceEntries(
				intent.ConversationID,
				appendReplacementRunEntries(rewindDecision.PrefixEntries, initialEntries),
				func(item *ConversationFile) error {
					applyRunRewindMetadata(item, conversation, intent, turnSeq)
					return nil
				},
			)
			if err != nil {
				return err
			}
			if persisted != nil {
				conversation = persisted
			}
			service.logRunRewindDecision(intent.RequestID, intent.ConversationID, "rewind_applied", rewindDecision)
		} else {
			persisted, err := service.store.SaveConversationWithEntries(intent.ConversationID, conversation, initialEntries)
			if err != nil {
				return err
			}
			if persisted != nil {
				conversation = persisted
			}
		}
	} else if rewindDecision.Apply {
		service.applyRunRewindToConversation(conversation, rewindDecision, initialEntries, intent, turnSeq)
		service.logRunRewindDecision(intent.RequestID, intent.ConversationID, "rewind_applied", rewindDecision)
	} else if len(initialEntries) > 0 {
		appendEntriesInPlace(conversation, initialEntries)
		deriveConversationLoopState(conversation)
	}
	// 用户回合已经越过持久化边界：把“已落盘”事实交给 Bidi 序号账本。
	// 后续步骤（OpenStream / checkpoint 发布 / 启动 provider）失败时，重传只能复用已落盘数据，
	// 不会把同一个用户回合写第二遍。
	intent.markPersisted(turnSeq)
	startErr := service.applyRunPersistedTestHook()
	if startErr == nil {
		startErr = service.startPersistedRun(intent, conversation, effectiveMode, turnSeq)
	}
	if startErr != nil {
		// 落盘已经发生：必须记录真实错误并向上返回，既不静默成功，也不回滚或重写历史。
		// 客户端重传同一载荷时会被识别为 recoverable，由 resumePersistedRun 复用已落盘数据恢复。
		log.Printf("forwarder run persisted but failed to start request_id=%s conversation_id=%s turn_seq=%d err=%v", intent.RequestID, intent.ConversationID, turnSeq, startErr)
		service.debug.LogRuntime(context.Background(), intent.RequestID, intent.ConversationID, "run_persisted_start_failed", map[string]any{
			"turn_seq": turnSeq,
			"error":    startErr.Error(),
		})
		return fmt.Errorf("run persisted but failed to start: %w", startErr)
	}
	return nil
}

// startPersistedRun 在用户回合已经落盘后建立 stream 状态、发布 checkpoint 并拉起 provider。
// handleRunIntent 与“已落盘但未收口”的安全恢复共用这一段，确保恢复路径不会再写任何历史。
func (service *Service) startPersistedRun(intent InboundIntent, conversation *ConversationFile, effectiveMode agentv1.AgentMode, turnSeq int64) error {
	stream, err := service.broker.OpenStream(intent.RequestID, intent.ConversationID, turnSeq, intent.ModelID, intent.ModelName, effectiveMode, userMessageText(intent.UserMessage))
	if err != nil {
		return err
	}
	if stream == nil {
		return fmt.Errorf("open stream failed")
	}
	if err := service.replaceCheckpointConversation(stream, conversation); err != nil {
		return err
	}
	updateStreamRequestContextData(stream, intent.RequestContext)
	service.updateStreamMCPToolServers(stream, intent.RequestContext)
	clearPendingProviderCompletion(stream)
	stream.mu.Lock()
	stream.ThinkingEffort = strings.TrimSpace(intent.ThinkingEffort)
	stream.SubagentModelOverrides = cloneSubagentModelOverrides(intent.SubagentModelOverrides)
	stream.ManualCompaction = intent.ManualCompaction
	stream.PendingProviderAction = providerActionNone
	stream.PendingCompaction = nil
	// PendingExecs / PendingInteractions 按 generation 保留并隔离：
	// 新一代不会清空旧工具记录，也不会把旧代工具回执匹配进新轮。
	stream.RecentCompletedExecs = make(map[uint32]time.Time)
	stream.BackgroundShells = make(map[string]*BackgroundShellState)
	stream.BackgroundShellsByMessageID = make(map[uint32]string)
	stream.BackgroundShellsByExecID = make(map[string]string)
	stream.TimerTokens = make(map[string]uint64)
	// CurrentProviderToken / CurrentCompactionToken 在同一流内保持单调递增，
	// 新代次不得归零，否则上一代迟到事件可能与新一代 token 重合。
	stream.OverflowRecoveryAttempted = false
	stream.ProviderAccumulatedText = ""
	stream.ProviderAccumulatedReasoning = ""
	stream.ProviderAccumulatedReasoningSignature = ""
	stream.ProviderAccumulatedReasoningSignatureSource = ""
	stream.ProviderAccumulatedReasoningItemID = ""
	stream.ProviderAccumulatedReasoningStatus = ""
	stream.ProviderAccumulatedReasoningSummary = nil
	stream.ProviderAccumulatedReasoningOrigin = modeladapter.ReasoningOrigin{}
	stream.ProviderSyntheticThinkingStartedAt = time.Time{}
	stream.ProviderSyntheticThinkingPublished = false
	stream.ProviderPublishedToolArgs = false
	stream.ProviderFinishReason = ""
	stream.ProviderUsage = turnUsageSnapshot{}
	stream.ToolInvocationCount = 0
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	service.setTurnPhase(stream, TurnPhaseIdle)
	service.debug.LogRuntime(context.Background(), intent.RequestID, intent.ConversationID, "stream_state_updated", map[string]any{
		"turn_seq":                      turnSeq,
		"model_id":                      strings.TrimSpace(intent.ModelID),
		"model_name":                    strings.TrimSpace(intent.ModelName),
		"thinking_effort":               strings.TrimSpace(intent.ThinkingEffort),
		"mode":                          effectiveMode.String(),
		"prewarm":                       intent.Prewarm,
		"subagent_type":                 strings.TrimSpace(intent.SubagentTypeName),
		"subagent_model_override_count": len(intent.SubagentModelOverrides),
		"subagent_model_overrides":      subagentModelOverrideSummaries(intent.SubagentModelOverrides),
		"latest_user_text":              userMessageText(intent.UserMessage),
		"manual_compaction_requested":   intent.ManualCompaction.Requested,
	})
	if err := service.publishCheckpoint(intent.RequestID, intent.ConversationID); err != nil {
		return err
	}
	if intent.Prewarm {
		return nil
	}
	return service.requestProviderAction(stream, providerActionStart)
}

// resumePersistedRun 处理“用户回合已落盘、但上一轮 run 没有走到收口”的重传：
// 复用已落盘的历史与回合号，只重建 stream 状态并重新拉起 provider，
// 不追加、不替换、不重写任何 history entry。
// 只有落盘记录明确指向同一个 request_id、且磁盘上的当前 turn 正是首轮真实落盘的那个 turn
// （由序号账本在落盘时记录）时才认为是安全的恢复；其余情况一律返回错误，绝不静默 ack 假装成功。
func (service *Service) resumePersistedRun(intent InboundIntent, persistedTurn int64) error {
	if strings.TrimSpace(intent.Kind) != "run" || intent.Prewarm {
		return fmt.Errorf("recover persisted append requires a non-prewarm run intent, got kind=%q prewarm=%v", intent.Kind, intent.Prewarm)
	}
	if service == nil || service.store == nil {
		return fmt.Errorf("recover persisted append requires history store")
	}
	conversation, err := service.store.LoadConversation(intent.ConversationID)
	if err != nil {
		return err
	}
	if conversation == nil {
		return fmt.Errorf("recover persisted append: conversation %s not found", intent.ConversationID)
	}
	if recorded := strings.TrimSpace(conversation.CurrentRequestID); recorded != strings.TrimSpace(intent.RequestID) {
		return fmt.Errorf("recover persisted append: conversation %s recorded request %q, want %q", intent.ConversationID, recorded, intent.RequestID)
	}
	if persistedTurn <= 0 {
		return fmt.Errorf("recover persisted append: request %s has no recorded persisted turn", intent.RequestID)
	}
	if conversation.CurrentTurnSeq != persistedTurn {
		return fmt.Errorf("recover persisted append: conversation %s current turn %d, want persisted turn %d", intent.ConversationID, conversation.CurrentTurnSeq, persistedTurn)
	}
	if !conversationHasRequestEntry(conversation.Entries, intent.RequestID, persistedTurn) {
		return fmt.Errorf("recover persisted append: conversation %s has no entry for turn %d of request %q", intent.ConversationID, persistedTurn, intent.RequestID)
	}
	turnSeq := persistedTurn
	effectiveMode, err := parseModeAlias(conversation.Mode)
	if err != nil {
		return err
	}
	return service.startPersistedRun(intent, conversation, effectiveMode, turnSeq)
}

func (service *Service) loadPreviousSummaryReplay(conversationID string) ([][]byte, bool, error) {
	if service == nil || strings.TrimSpace(conversationID) == "" {
		return nil, false, nil
	}
	return service.loadLatestCarryForwardReplay(conversationID)
}

func (service *Service) snapshotVisibleTurns(conversation *ConversationFile) ([][]byte, error) {
	if service == nil || service.projector == nil || conversation == nil {
		return nil, nil
	}
	state, err := service.projector.ProjectLegacyCheckpoint(conversation)
	if err != nil {
		return nil, err
	}
	return cloneByteSlices(state.GetTurns()), nil
}

type cancelIntentSnapshot struct {
	turnSeq        int64
	requestID      string
	conversationID string
	hasCheckpoint  bool
	replayActivity bool

	modelCallID                    string
	providerPass                   int
	text                           string
	rawReasoning                   string
	reasoningSignature             string
	reasoningSignatureSource       string
	reasoningItemID                string
	reasoningStatus                string
	reasoningSummary               []byte
	reasoningOrigin                modeladapter.ReasoningOrigin
	continuationIndex              int
	continuationMismatch           bool
	continuationRemainderText      string
	continuationRemainderReasoning string
	pendingExecs                   []runtimecore.PendingExec
}

func snapshotCancelIntentLocked(stream *ActiveStream, fallbackRequestID string, fallbackConversationID string) cancelIntentSnapshot {
	snap := cancelIntentSnapshot{
		turnSeq:                        stream.TurnSeq,
		requestID:                      firstNonEmpty(strings.TrimSpace(stream.RequestID), strings.TrimSpace(fallbackRequestID)),
		conversationID:                 firstNonEmpty(strings.TrimSpace(stream.ConversationID), strings.TrimSpace(fallbackConversationID)),
		hasCheckpoint:                  stream.CheckpointConversation != nil,
		replayActivity:                 checkpointTurnHasReplayActivityLocked(stream),
		modelCallID:                    strings.TrimSpace(stream.CurrentModelCallID),
		providerPass:                   stream.ProviderPassCount,
		text:                           stream.ProviderAccumulatedText,
		rawReasoning:                   stream.ProviderAccumulatedReasoning,
		reasoningSignature:             stream.ProviderAccumulatedReasoningSignature,
		reasoningSignatureSource:       stream.ProviderAccumulatedReasoningSignatureSource,
		reasoningItemID:                stream.ProviderAccumulatedReasoningItemID,
		reasoningStatus:                stream.ProviderAccumulatedReasoningStatus,
		reasoningSummary:               append([]byte(nil), stream.ProviderAccumulatedReasoningSummary...),
		reasoningOrigin:                stream.ProviderAccumulatedReasoningOrigin,
		continuationIndex:              stream.ContinuationIndex,
		continuationMismatch:           stream.ContinuationOverlapMismatch,
		continuationRemainderText:      stream.ContinuationRemainderText,
		continuationRemainderReasoning: stream.ContinuationRemainderReasoning,
	}
	for key, pending := range stream.PendingExecs {
		if pendingExecIsCurrentLocked(stream, key) {
			snap.pendingExecs = append(snap.pendingExecs, pending)
		}
	}
	return snap
}

func checkpointTurnHasReplayActivityLocked(stream *ActiveStream) bool {
	if stream == nil || stream.CheckpointConversation == nil {
		return false
	}
	for _, entry := range stream.CheckpointConversation.Entries {
		if entry.TurnSeq == stream.TurnSeq && isCanceledTurnActivityEntry(entry) {
			return true
		}
	}
	return false
}

func buildInterruptedProviderOutputEntry(snap cancelIntentSnapshot) (HistoryEntry, bool) {
	reasoning := snap.rawReasoning
	reasoningSignature := snap.reasoningSignature
	reasoningSignatureSource := snap.reasoningSignatureSource
	reasoningItemID := snap.reasoningItemID
	reasoningStatus := snap.reasoningStatus
	reasoningSummary := snap.reasoningSummary
	// 取消落盘必须与正常收尾共用同一份续写去重规则：只保留子输出与父前缀去重后的剩余内容，
	// 尚未匹配或失配时抑制子输出，避免把父文重复写入历史。
	text := continuationFlushText(snap.continuationIndex, snap.continuationMismatch, snap.text, snap.continuationRemainderText)
	reasoning = continuationFlushText(snap.continuationIndex, snap.continuationMismatch, reasoning, snap.continuationRemainderReasoning)
	if strings.TrimSpace(reasoning) == "" && strings.TrimSpace(snap.rawReasoning) != "" {
		// 明文推理被续写规则抑制时，对应签名/条目元数据一并抑制，避免留下孤立签名条目。
		reasoningSignature = ""
		reasoningSignatureSource = ""
		reasoningItemID = ""
		reasoningStatus = ""
		reasoningSummary = nil
	}
	if strings.TrimSpace(text) == "" && !hasReplayableReasoningPayload(reasoning, reasoningSignature, reasoningSignatureSource) {
		return HistoryEntry{}, false
	}
	key := interruptedProviderOutputIdempotencyKey(snap.turnSeq, snap.requestID, snap.modelCallID, snap.providerPass)
	return overlayHistoryReasoningOrigin(HistoryEntry{
		TurnSeq:        snap.turnSeq,
		RequestID:      snap.requestID,
		ModelCallID:    snap.modelCallID,
		IdempotencyKey: key,
		Role:           "assistant",
		Kind:           "assistant_text",
		Payload: newAssistantTextPayload(
			text,
			reasoning,
			reasoningSignature,
			reasoningSignatureSource,
			reasoningItemID,
			reasoningStatus,
			reasoningSummary,
		),
	}, snap.reasoningOrigin), true
}

// handleCancelIntent 处理取消请求，并向客户端发送执行桥 abort。
func (service *Service) handleCancelIntent(intent InboundIntent) error {
	stream, ok := service.broker.Get(intent.RequestID)
	if !ok || stream == nil {
		return fmt.Errorf("request is not active: %s", intent.RequestID)
	}
	stream.mu.Lock()
	if !streamGenerationMatchesIntentLocked(stream, intent) {
		stream.mu.Unlock()
		return nil
	}
	if isTerminalStreamStatus(stream.Status) {
		stream.mu.Unlock()
		return nil
	}
	snap := snapshotCancelIntentLocked(stream, intent.RequestID, intent.ConversationID)
	stream.mu.Unlock()
	if hook := service.cancelAfterSnapshotTestHook.Load(); hook != nil {
		(*hook)(stream)
	}
	if snap.hasCheckpoint {
		interruptedEntry, hasInterruptedOutput := buildInterruptedProviderOutputEntry(snap)
		if hasInterruptedOutput {
			_, applied, err := service.appendConversationEntriesAtGeneration(stream, snap.conversationID, []HistoryEntry{interruptedEntry}, intent.streamGeneration, intent.streamGenerationBound)
			if err != nil {
				return err
			}
			if !applied {
				return nil
			}
		}
		cancelReason := firstNonEmpty(intent.CancelReason, "user aborted")
		replayPolicy := cancelReplayPolicyForReason(cancelReason)
		if hasInterruptedOutput || snap.replayActivity {
			replayPolicy = cancelReplayPolicyKeepInterrupted
		}
		cancelEntry := newMetadataEntry(snap.turnSeq, snap.requestID, "control", map[string]any{
			"status":        "canceled",
			"reason":        cancelReason,
			"replay_policy": replayPolicy,
		})
		cancelEntry.IdempotencyKey = cancelMetadataIdempotencyKey(snap.turnSeq, snap.requestID)
		_, applied, err := service.appendConversationEntriesAtGeneration(stream, snap.conversationID, []HistoryEntry{cancelEntry}, intent.streamGeneration, intent.streamGenerationBound)
		if err != nil {
			return err
		}
		if !applied {
			return nil
		}
	}
	for _, pending := range snap.pendingExecs {
		_ = service.broker.publishForGeneration(intent.RequestID, intent.streamGeneration, intent.streamGenerationBound, StreamEvent{
			Message: buildExecAbortMessage(pending),
		})
	}
	if snap.hasCheckpoint {
		if !service.discardPendingCheckpointAtGeneration(stream, "checkpoint superseded by cancellation", intent.streamGeneration, intent.streamGenerationBound) {
			return nil
		}
	}
	if !clearPendingProviderCompletionAtGeneration(stream, intent.streamGeneration, intent.streamGenerationBound) {
		return nil
	}
	stream.mu.Lock()
	if !streamGenerationMatchesIntentLocked(stream, intent) {
		stream.mu.Unlock()
		return nil
	}
	stream.PendingProviderAction = providerActionNone
	stream.ProviderStreamStats.FinishedAt = time.Now().UTC()
	if !stream.ProviderStreamStats.StartedAt.IsZero() {
		stream.ProviderStreamStats.StreamDuration = stream.ProviderStreamStats.FinishedAt.Sub(stream.ProviderStreamStats.StartedAt)
	}
	stream.ProviderStreamStats.ProtocolFinalStatus = "canceled"
	stream.ProviderStreamStats.ModelCallFinalStatus = "not_finalized"
	stream.ProviderStreamStats.Attribution = "client"
	applyProviderStreamDiagnostics(&stream.ProviderStreamStats, stream.ProviderStreamDiagnostics, context.Canceled, len(stream.ConfirmedCheckpointBlobs) > 0)
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	if !service.recordProviderTerminalAtGeneration(stream, intent.streamGeneration, intent.streamGenerationBound) {
		return nil
	}
	if !service.setTurnPhaseAtGeneration(stream, TurnPhaseCanceled, intent.streamGeneration, intent.streamGenerationBound) {
		return nil
	}
	cancelErr := service.broker.cancelForGeneration(intent.RequestID, intent.streamGeneration, intent.streamGenerationBound, firstNonEmpty(intent.CancelReason, "[canceled] User aborted request"))
	if !service.recordModelCallFinalAtGeneration(stream, "canceled", intent.streamGeneration, intent.streamGenerationBound) {
		return cancelErr
	}
	return cancelErr
}

func checkpointTurnHasReplayActivity(stream *ActiveStream) bool {
	if stream == nil {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return checkpointTurnHasReplayActivityLocked(stream)
}

// persistInterruptedProviderOutput commits the current provider pass before cancellation.
// The entry key is stable for this provider pass, so repeated cancellation handling is a no-op.
func (service *Service) persistInterruptedProviderOutput(stream *ActiveStream) (bool, error) {
	if stream == nil {
		return false, nil
	}
	stream.mu.Lock()
	snap := snapshotCancelIntentLocked(stream, stream.RequestID, stream.ConversationID)
	stream.mu.Unlock()
	entry, ok := buildInterruptedProviderOutputEntry(snap)
	if !ok {
		return false, nil
	}
	_, err := service.appendConversationEntries(stream, snap.conversationID, []HistoryEntry{entry})
	return true, err
}

func interruptedProviderOutputIdempotencyKey(turnSeq int64, requestID string, modelCallID string, providerPass int) string {
	payload := strings.Join([]string{
		"provider_interrupted_output",
		fmt.Sprintf("%d", turnSeq),
		strings.TrimSpace(requestID),
		strings.TrimSpace(modelCallID),
		fmt.Sprintf("%d", providerPass),
	}, "\x00")
	digest := sha256.Sum256([]byte(payload))
	return "provider-interrupted-output:" + hex.EncodeToString(digest[:])
}

func cancelMetadataIdempotencyKey(turnSeq int64, requestID string) string {
	payload := strings.Join([]string{
		"cancel",
		fmt.Sprintf("%d", turnSeq),
		strings.TrimSpace(requestID),
	}, "\x00")
	digest := sha256.Sum256([]byte(payload))
	return "cancel:" + hex.EncodeToString(digest[:])
}

// handleExecResult 处理客户端返回的执行桥结果，并在终态时把 tool_result 写回 history。
func (service *Service) handleExecResult(intent InboundIntent) error {
	stream, ok := service.broker.Get(intent.RequestID)
	if !ok || stream == nil {
		if handled, err := service.recoverLateSubagentResult(intent); handled || err != nil {
			return err
		}
		return fmt.Errorf("request is not active: %s", intent.RequestID)
	}
	if !streamIntentGenerationMatches(stream, intent) {
		return nil
	}
	if isSubagentExecClientMessage(intent.ExecClientMessage) && isTerminalIntentStream(stream) {
		if handled, err := service.recoverLateSubagentResult(intent); handled || err != nil {
			service.observePendingExecObservation(stream, "result", execClientMessageKind(intent.ExecClientMessage), pendingExecDisposition(handled))
			return err
		}
		return nil
	}
	if intent.ExecClientMessage == nil {
		return fmt.Errorf("exec client message is required")
	}
	pending, found := selectPendingExec(intent.ExecClientMessage.GetExecId(), intent.ExecClientMessage.GetId(), stream)
	if found && isSubagentExecClientMessage(intent.ExecClientMessage) {
		// 消息编号跨请求可能复用；有 exec ID 的子任务结果不得退化为按编号匹配。
		if execID := strings.TrimSpace(intent.ExecClientMessage.GetExecId()); execID != "" && pending.ExecID != execID {
			found = false
		} else if pending.ExecKind != "subagent" || (intent.ExecClientMessage.GetId() != 0 && pending.MessageID != intent.ExecClientMessage.GetId()) {
			return fmt.Errorf("subagent result exec identity mismatch")
		}
	}
	if !found {
		if stalePendingExecExists(intent.ExecClientMessage, stream) {
			service.observePendingExecObservation(stream, "result", execClientMessageKind(intent.ExecClientMessage), "ignored_stale_generation")
			return nil
		}
		if handled, err := service.recoverLateSubagentResult(intent); handled || err != nil {
			service.observePendingExecObservation(stream, "result", execClientMessageKind(intent.ExecClientMessage), pendingExecDisposition(handled))
			return err
		}
		if service.observeMissingBackgroundShellExecClientMessage(stream, intent.ExecClientMessage) {
			service.observePendingExecObservation(stream, "result", execClientMessageKind(intent.ExecClientMessage), "ignored_background_shell")
			return nil
		}
		if service.observeMissingShellExecClientMessage(stream, intent.ExecClientMessage) {
			service.observePendingExecObservation(stream, "result", execClientMessageKind(intent.ExecClientMessage), "ignored_shell")
			return nil
		}
		if shouldIgnoreMissingExecResult(intent.ExecClientMessage, stream) {
			service.observePendingExecObservation(stream, "result", execClientMessageKind(intent.ExecClientMessage), "ignored_recently_completed")
			return nil
		}
		service.observePendingExecObservation(stream, "result", execClientMessageKind(intent.ExecClientMessage), "missing")
		return fmt.Errorf("pending exec not found")
	}
	service.observeBackgroundShellExecClientMessage(stream, pending, intent.ExecClientMessage)
	service.observeShellExecClientMessage(stream, pending, intent.ExecClientMessage)
	pending = service.applyExecProgress(stream, pending, intent.ExecClientMessage)
	if isHiddenPatchEditExecKind(pending.ExecKind) {
		return service.handleHiddenPatchEditExecResult(stream, pending, intent.ExecClientMessage)
	}
	if isHiddenWriteExecKind(pending.ExecKind) {
		return service.handleHiddenWriteExecResult(stream, pending, intent.ExecClientMessage)
	}
	result, err := service.execBridge.ApplyExecClientMessage(intent.ExecClientMessage, pending)
	if err != nil {
		return err
	}
	if result.ShellOutputDelta != nil {
		if err := service.broker.Publish(intent.RequestID, StreamEvent{
			Message: buildShellOutputDeltaMessage(result.ShellOutputDelta),
		}); err != nil {
			return err
		}
		if message := buildShellToolCallDeltaMessage(pending.ToolCallID, pending.ModelCallID, result.ShellOutputDelta); message != nil {
			if err := service.broker.Publish(intent.RequestID, StreamEvent{Message: message}); err != nil {
				return err
			}
		}
	}
	if !result.IsTerminal {
		return nil
	}
	if err := service.persistExecContentBlobs(result.ContentBlobs); err != nil {
		return err
	}
	// subagent exec：先 durable handoff 再 markExecCompleted（crash-safe 顺序）；普通 exec 保持原有顺序。
	if strings.TrimSpace(pending.SubagentRunID) != "" && service.subagentRuns != nil {
		toolCallID := firstNonEmpty(strings.TrimSpace(result.ToolCallID), strings.TrimSpace(pending.ToolCallID))
		if _, bindErr := service.subagentRuns.BindChildIdentity(pending.SubagentRunID, "", extractSubagentAgentID(intent.ExecClientMessage)); bindErr != nil {
			return fmt.Errorf("subagent bind child identity: %w", bindErr)
		}
		var toolCallEncoded []byte
		if result.ToolCall != nil {
			toolCallEncoded, _ = protojson.Marshal(result.ToolCall)
		}
		category := categorizeSubagentResultMsg(intent.ExecClientMessage)
		summary := extractSubagentErrorSummary(intent.ExecClientMessage)
		if err := service.appendSubagentToolResultIdempotent(stream, pending, toolCallID, result.ToolResultPayload, toolCallEncoded, category, summary); err != nil {
			return err
		}
		markExecCompleted(stream, pending)
	} else {
		markExecCompleted(stream, pending)
		backgroundShellToolCallID := ""
		if strings.TrimSpace(pending.ExecKind) == "shell" && shellToolCallIsBackgrounded(result.ToolCall) {
			backgroundShellToolCallID = firstNonEmpty(strings.TrimSpace(result.ToolCallID), strings.TrimSpace(pending.ToolCallID))
		}
		if strings.TrimSpace(pending.ExecKind) == "execute_hook_pre_compact" {
			return service.handlePreCompactTerminal(stream, pending.ProviderPass, strings.TrimSpace(result.ToolResultPayload))
		}
		if result.ToolCall != nil {
			if err := service.appendToolResult(stream, result.ToolCallID, deriveToolNameFromPendingExec(pending), pending.ArgsJSON, result.ToolResultPayload, pending.ReasoningContent, result.ToolCall, pending.ModelCallID); err != nil {
				return err
			}
		} else if strings.TrimSpace(result.ToolResultPayload) != "" {
			if err := service.appendToolResult(stream, pending.ToolCallID, deriveToolNameFromPendingExec(pending), pending.ArgsJSON, result.ToolResultPayload, pending.ReasoningContent, nil, pending.ModelCallID); err != nil {
				return err
			}
		}
		if backgroundShellToolCallID != "" {
			if recordedToolCallID, recorded := recordBackgroundShellActionMemory(stream, backgroundShellToolCallID, time.Now().UTC()); recorded {
				if _, err := service.appendConversationEntries(stream, stream.ConversationID, []HistoryEntry{
					newBackgroundShellActionMetadataEntry(stream.TurnSeq, stream.RequestID, recordedToolCallID, backgroundShellActionSourceLocalBackgrounded),
				}); err != nil {
					return err
				}
			}
		}
	}
	if err := service.publishToolCallCompleted(intent.RequestID, result.ToolCallID, pending.ModelCallID, result.ToolCall); err != nil {
		return err
	}
	if err := service.syncSummaryCarryForward(stream.ConversationID, intent.RequestID, pending.ModelCallID); err != nil {
		return err
	}
	checkpointAction := checkpointTerminalAction{}
	if strings.TrimSpace(pending.SubagentRunID) != "" && service.subagentRuns != nil {
		checkpointAction = checkpointActionWithSubagentAcknowledgement(pending.SubagentRunID)
	}
	if err := service.publishCheckpointWithTerminalAction(intent.RequestID, checkpointAction); err != nil {
		return err
	}
	return service.reconcileStream(stream)
}

func (service *Service) persistExecContentBlobs(blobs []execbridge.ContentBlob) error {
	if len(blobs) == 0 {
		return nil
	}
	if service == nil || service.contentBlobs == nil {
		return fmt.Errorf("content blob store is not initialized")
	}
	for _, blob := range blobs {
		if err := service.contentBlobs.Put(blob.ID, blob.Data); err != nil {
			return fmt.Errorf("persist exec content blob: %w", err)
		}
	}
	return nil
}

// handleExecControl 处理执行桥控制面结果，例如 stream_close 或 throw。
func (service *Service) handleExecControl(intent InboundIntent) error {
	stream, ok := service.broker.Get(intent.RequestID)
	if !ok || stream == nil {
		if shouldIgnoreStaleExecControl(intent.ExecClientControlMessage) {
			return nil
		}
		return fmt.Errorf("request is not active: %s", intent.RequestID)
	}
	if !streamIntentGenerationMatches(stream, intent) {
		return nil
	}
	if intent.ExecClientControlMessage == nil {
		return fmt.Errorf("exec client control message is required")
	}
	pending, found := selectPendingExecByControl(intent.ExecClientControlMessage, stream)
	if !found {
		if messageID, ok := execControlMessageID(intent.ExecClientControlMessage); ok && stalePendingExecControlExists(messageID, stream) {
			service.observePendingExecObservation(stream, "control", execClientControlKind(intent.ExecClientControlMessage), "ignored_stale_generation")
			return nil
		}
		if shouldIgnoreMissingExecControl(intent.ExecClientControlMessage, stream) {
			service.observePendingExecObservation(stream, "control", execClientControlKind(intent.ExecClientControlMessage), "ignored_stale_control")
			return nil
		}
		service.observePendingExecObservation(stream, "control", execClientControlKind(intent.ExecClientControlMessage), "missing_control")
		return fmt.Errorf("pending exec not found for control message")
	}
	pending = service.applyExecControlProgress(stream, pending, intent.ExecClientControlMessage)
	if isHiddenPatchEditExecKind(pending.ExecKind) {
		return service.handleHiddenPatchEditExecControl(stream, pending, intent.ExecClientControlMessage)
	}
	if isHiddenWriteExecKind(pending.ExecKind) {
		return service.handleHiddenWriteExecControl(stream, pending, intent.ExecClientControlMessage)
	}
	result, err := service.execBridge.ApplyExecClientControl(intent.ExecClientControlMessage, pending)
	if err != nil {
		return err
	}
	if !result.IsTerminal {
		if shouldRecoverNonStreamingExecOnStreamClose(intent.ExecClientControlMessage, pending) {
			markExecTransportClosed(stream, pending)
			service.scheduleNonStreamingExecRecovery(intent.RequestID, pending)
			return nil
		}
		if shouldObserveShellStreamClose(intent.ExecClientControlMessage, pending) {
			service.observeShellStreamClose(stream, pending)
		}
		return nil
	}
	// subagent throw 路径：durable handoff 必须在 markExecCompleted 之前完成（crash-safe 顺序）。
	// 无论 ToolResultPayload 是否为空都走此路径，确保 run 状态到达 terminal_prepared。
	if strings.TrimSpace(pending.SubagentRunID) != "" && service.subagentRuns != nil {
		if err := service.appendSubagentToolResultIdempotent(stream, pending, strings.TrimSpace(pending.ToolCallID), result.ToolResultPayload, nil, SubagentTerminalToolError); err != nil {
			return err
		}
		markExecCompleted(stream, pending)
	} else {
		// 普通 exec 路径：保持原有 markExecCompleted 优先顺序。
		markExecCompleted(stream, pending)
		if strings.TrimSpace(pending.ExecKind) == "execute_hook_pre_compact" {
			return service.handlePreCompactTerminal(stream, pending.ProviderPass, "")
		}
		if strings.TrimSpace(result.ToolResultPayload) != "" {
			if err := service.appendToolResultWithEvidence(stream, pending.ToolCallID, deriveToolNameFromPendingExec(pending), pending.ArgsJSON, result.ToolResultPayload, pending.ReasoningContent, nil, pending.ModelCallID, executionEvidenceHintFailed, ""); err != nil {
				return err
			}
			_, err := service.appendConversationEntries(stream, stream.ConversationID, []HistoryEntry{
				newMetadataEntry(stream.TurnSeq, stream.RequestID, "tool_control", map[string]any{
					"tool_call_id": result.ToolCallID,
					"payload":      result.ToolResultPayload,
				}),
			})
			if err != nil {
				return err
			}
		}
	}
	if err := service.syncSummaryCarryForward(stream.ConversationID, intent.RequestID, pending.ModelCallID); err != nil {
		return err
	}
	if err := service.publishToolCallCompleted(intent.RequestID, result.ToolCallID, pending.ModelCallID, nil); err != nil {
		return err
	}
	checkpointAction := checkpointTerminalAction{}
	if strings.TrimSpace(pending.SubagentRunID) != "" && service.subagentRuns != nil {
		checkpointAction = checkpointActionWithSubagentAcknowledgement(pending.SubagentRunID)
	}
	if err := service.publishCheckpointWithTerminalAction(intent.RequestID, checkpointAction); err != nil {
		return err
	}
	return service.reconcileStream(stream)
}

func shouldRecoverNonStreamingExecOnStreamClose(message *agentv1.ExecClientControlMessage, pending runtimecore.PendingExec) bool {
	if message == nil || isStreamingPendingExecKind(pending.ExecKind) {
		return false
	}
	switch message.GetMessage().(type) {
	case *agentv1.ExecClientControlMessage_StreamClose:
		return true
	default:
		return false
	}
}

func shouldObserveShellStreamClose(message *agentv1.ExecClientControlMessage, pending runtimecore.PendingExec) bool {
	if message == nil || strings.TrimSpace(pending.ExecKind) != "shell" {
		return false
	}
	switch message.GetMessage().(type) {
	case *agentv1.ExecClientControlMessage_StreamClose:
		return true
	default:
		return false
	}
}

func isStreamingPendingExecKind(kind string) bool {
	switch strings.TrimSpace(kind) {
	case "shell":
		return true
	default:
		return false
	}
}

func markExecTransportClosed(stream *ActiveStream, pending runtimecore.PendingExec) {
	if stream == nil {
		return
	}
	stream.mu.Lock()
	current, ok := stream.PendingExecs[pending.ExecID]
	if ok && pendingExecIsCurrentLocked(stream, pending.ExecID) {
		now := time.Now().UTC()
		current.StreamState = "transport_closed"
		current.LastShellActivityAt = now
		stream.PendingExecs[pending.ExecID] = current
		stream.UpdatedAt = now
	}
	stream.mu.Unlock()
}

func snapshotPendingExec(stream *ActiveStream, execID string) (runtimecore.PendingExec, bool) {
	if stream == nil || strings.TrimSpace(execID) == "" {
		return runtimecore.PendingExec{}, false
	}
	key := strings.TrimSpace(execID)
	stream.mu.Lock()
	defer stream.mu.Unlock()
	item, ok := stream.PendingExecs[key]
	if !ok || !pendingExecIsCurrentLocked(stream, key) {
		return runtimecore.PendingExec{}, false
	}
	return item, true
}

func (service *Service) scheduleNonStreamingExecRecovery(requestID string, pending runtimecore.PendingExec) {
	if service == nil || strings.TrimSpace(requestID) == "" || strings.TrimSpace(pending.ExecID) == "" {
		return
	}
	stream, ok := service.broker.Get(requestID)
	if !ok || stream == nil {
		return
	}
	service.scheduleStreamTimer(
		stream,
		providerTimerKey(streamTimerNonStreamingRecovery, pending.ExecID),
		nonStreamingExecCloseGrace,
		streamTimerNonStreamingRecovery,
		pending.ExecID,
		pending.MessageID,
		"",
	)
}

func (service *Service) recoverNonStreamingExecAfterStreamClose(stream *ActiveStream, pending runtimecore.PendingExec) error {
	if stream == nil {
		return nil
	}
	markExecCompleted(stream, pending)
	toolName := strings.TrimSpace(deriveToolNameFromPendingExec(pending))
	resultPayload := fmt.Sprintf("%s transport closed before terminal result arrived", firstNonEmpty(toolName, pending.ExecKind, "tool"))
	log.Printf("forwarder synthetic exec recovery request_id=%s tool_call_id=%s message_id=%d exec_id=%s exec_kind=%s", strings.TrimSpace(stream.RequestID), strings.TrimSpace(pending.ToolCallID), pending.MessageID, strings.TrimSpace(pending.ExecID), strings.TrimSpace(pending.ExecKind))
	if toolName != "" {
		if err := service.appendToolResultWithEvidence(stream, pending.ToolCallID, toolName, pending.ArgsJSON, resultPayload, pending.ReasoningContent, nil, pending.ModelCallID, executionEvidenceHintTransportClosed, ""); err != nil {
			return err
		}
	}
	if _, err := service.appendConversationEntries(stream, stream.ConversationID, []HistoryEntry{
		newMetadataEntry(stream.TurnSeq, stream.RequestID, "tool_transport_closed", map[string]any{
			"tool_call_id": pending.ToolCallID,
			"message_id":   pending.MessageID,
			"exec_id":      pending.ExecID,
			"exec_kind":    pending.ExecKind,
			"payload":      resultPayload,
		}),
	}); err != nil {
		return err
	}
	if err := service.syncSummaryCarryForward(stream.ConversationID, stream.RequestID, pending.ModelCallID); err != nil {
		return err
	}
	if err := service.publishToolCallCompleted(stream.RequestID, pending.ToolCallID, pending.ModelCallID, nil); err != nil {
		return err
	}
	if err := service.publishCheckpoint(stream.RequestID, stream.ConversationID); err != nil {
		return err
	}
	return service.reconcileStream(stream)
}

func (service *Service) observeShellStreamClose(stream *ActiveStream, pending runtimecore.PendingExec) {
	if service == nil || stream == nil {
		return
	}
	current, ok := snapshotPendingExec(stream, pending.ExecID)
	if !ok {
		return
	}
	recentState := strings.TrimSpace(current.StreamState)
	if recentState == "transport_closed" || recentState == "exited" || recentState == "backgrounded" || recentState == "rejected" || recentState == "permission_denied" {
		return
	}
	log.Printf(
		"forwarder shell stream closed without terminal event request_id=%s tool_call_id=%s message_id=%d exec_id=%s stream_state=%s chunk_count=%d",
		strings.TrimSpace(stream.RequestID),
		strings.TrimSpace(current.ToolCallID),
		current.MessageID,
		strings.TrimSpace(current.ExecID),
		recentState,
		current.ChunkCount,
	)
	markExecTransportClosed(stream, current)
	if _, err := service.appendConversationEntries(stream, stream.ConversationID, []HistoryEntry{
		newMetadataEntry(stream.TurnSeq, stream.RequestID, "shell_stream_transport_closed", map[string]any{
			"tool_call_id":        current.ToolCallID,
			"message_id":          current.MessageID,
			"exec_id":             current.ExecID,
			"exec_kind":           current.ExecKind,
			"recent_stream_state": recentState,
			"chunk_count":         current.ChunkCount,
			"first_chunk_at":      current.FirstChunkAt,
			"reasoning_present":   strings.TrimSpace(current.ReasoningContent) != "",
			"stdout_buffer_bytes": len(current.StdoutBuffer),
			"stderr_buffer_bytes": len(current.StderrBuffer),
		}),
	}); err != nil {
		log.Printf("forwarder shell stream close metadata failed request_id=%s tool_call_id=%s err=%v", strings.TrimSpace(stream.RequestID), strings.TrimSpace(current.ToolCallID), err)
	}
	service.scheduleShellTransportCloseRecovery(stream.RequestID, current)
}

// handleMetadataIntent 处理当前不驱动 provider 的轻量元数据上行。
func (service *Service) handleMetadataIntent(intent InboundIntent) error {
	stream, ok := service.broker.Get(intent.RequestID)
	if !ok || stream == nil {
		if intent.HasExplicitMode || intent.StartsRun {
			return fmt.Errorf("metadata intent requires active request context: %s", intent.RequestID)
		}
		return nil
	}
	if !streamIntentGenerationMatches(stream, intent) {
		return nil
	}
	backgroundShellToolCallID, backgroundShellActionWasNew := observeBackgroundShellAction(stream, intent.ClientMessage)
	observeBackgroundTaskCompletionAction(stream, intent.ClientMessage)
	if !checkpointConversationInitialized(stream) {
		if intent.HasExplicitMode {
			stream.mu.Lock()
			stream.Mode = intent.Mode
			stream.UpdatedAt = time.Now().UTC()
			stream.mu.Unlock()
		}
		return nil
	}
	entries := []HistoryEntry{
		newMetadataEntry(stream.TurnSeq, stream.RequestID, "metadata", map[string]any{
			"kind":       intent.Kind,
			"starts_run": intent.StartsRun,
		}),
	}
	if backgroundShellToolCallID != "" && backgroundShellActionWasNew {
		entries = append(entries, newBackgroundShellActionMetadataEntry(stream.TurnSeq, stream.RequestID, backgroundShellToolCallID, backgroundShellActionSourceClient))
	}
	entries = append(entries, backgroundTaskCompletionMetadataEntries(stream.TurnSeq, stream.RequestID, intent.ClientMessage)...)
	if intent.HasExplicitMode {
		modeEntry, err := newModeMetadataEntry(stream.TurnSeq, stream.RequestID, intent.Mode, true, intent.ModeSource)
		if err != nil {
			return err
		}
		modeAliasValue, err := modeAlias(intent.Mode)
		if err != nil {
			return err
		}
		entries = append(entries, modeEntry, newModeChangePromptContextEntry(stream.TurnSeq, stream.RequestID, intent.Mode))
		stream.mu.Lock()
		stream.Mode = intent.Mode
		stream.UpdatedAt = time.Now().UTC()
		stream.mu.Unlock()
		if _, err := service.updateConversationMetaAndCheckpoint(stream, stream.ConversationID, func(item *ConversationFile) error {
			if item == nil {
				return nil
			}
			item.Mode = modeAliasValue
			return nil
		}); err != nil {
			return err
		}
	}
	if _, err := service.appendConversationEntries(stream, stream.ConversationID, entries); err != nil {
		return err
	}
	if intent.HasExplicitMode {
		stream.mu.Lock()
		modelCallID := strings.TrimSpace(stream.CurrentModelCallID)
		stream.mu.Unlock()
		if modelCallID != "" {
			if err := service.syncSummaryCarryForward(stream.ConversationID, intent.RequestID, modelCallID); err != nil {
				return err
			}
		}
		if err := service.publishCheckpoint(intent.RequestID, stream.ConversationID); err != nil {
			return err
		}
	}
	return nil
}

func (service *Service) scheduleProviderResume(stream *ActiveStream, _ int) error {
	return service.requestProviderAction(stream, providerActionResume)
}

func shouldResumeAfterToolResults(finishReason string) bool {
	switch strings.TrimSpace(finishReason) {
	case "tool_use", "tool_calls", "function_call":
		return true
	default:
		return false
	}
}

func (service *Service) cancelScheduledProviderResume(stream *ActiveStream) {
	if stream == nil {
		return
	}
	clearStreamTimer(stream, providerTimerKey(streamTimerProviderResume, ""))
}

// driveProvider 由 actor 触发一次 provider pass，并把真实流包装成 provider_event 回投 mailbox。
func (service *Service) driveProvider(stream *ActiveStream) error {
	if stream == nil {
		return nil
	}
	stream.mu.Lock()
	if stream.ProviderActive || stream.Status == StreamStatusCanceled || stream.Status == StreamStatusCompleted || stream.Status == StreamStatusFailed {
		stream.mu.Unlock()
		return nil
	}
	stream.ProviderPassCount++
	currentPass := stream.ProviderPassCount
	stream.Status = StreamStatusStreaming
	stream.PendingProviderAction = providerActionNone
	if stream.TurnProviderStartedAt.IsZero() {
		stream.TurnProviderStartedAt = time.Now().UTC()
	}
	isContinuation := stream.ContinuationIndex > 0
	continuedFrom := strings.TrimSpace(stream.ContinuedFromModelCallID)
	continuationIndex := stream.ContinuationIndex
	continuationDeadline := stream.ContinuationDeadline
	if isContinuation {
		stream.ContinuationRemainderText = ""
		stream.ContinuationRemainderReasoning = ""
		stream.ContinuationOverlapResolved = false
		stream.ContinuationOverlapMismatch = false
		stream.ContinuationNewVisibleBytes = 0
		stream.ContinuationAbortReason = ""
	}
	stream.CurrentModelCallID = uuid.NewString()
	stream.CurrentProviderToken++
	currentToken := stream.CurrentProviderToken
	stream.ProviderAccumulatedText = ""
	stream.ProviderAccumulatedReasoning = ""
	stream.ProviderAccumulatedReasoningSignature = ""
	stream.ProviderAccumulatedReasoningSignatureSource = ""
	stream.ProviderAccumulatedReasoningItemID = ""
	stream.ProviderAccumulatedReasoningStatus = ""
	stream.ProviderAccumulatedReasoningSummary = nil
	stream.ProviderAccumulatedReasoningOrigin = modeladapter.ReasoningOrigin{}
	stream.ProviderSyntheticThinkingStartedAt = time.Now().UTC()
	stream.ProviderSyntheticThinkingPublished = false
	stream.ProviderPublishedToolArgs = false
	stream.ProviderFinishReason = ""
	stream.ProviderUsage = turnUsageSnapshot{}
	stream.CurrentProviderPurpose = purposeChat
	stream.ProviderStreamStats = ProviderStreamStats{
		Provider:                 "unknown",
		Model:                    firstNonEmpty(strings.TrimSpace(stream.ModelName), strings.TrimSpace(stream.ModelID), "unknown"),
		Attempt:                  currentPass,
		HTTPAttempt:              0,
		HTTPStatus:               "not_recorded",
		Attribution:              "unknown",
		Retryable:                "unknown",
		RetryReason:              "not_recorded",
		RetrySuppressionReason:   "not_recorded",
		ToolDispatchState:        "not_dispatched",
		PotentialSideEffect:      "none",
		ProtocolFinalStatus:      "streaming",
		ModelCallFinalStatus:     "not_finalized",
		CloseCause:               modeladapter.StreamCloseCauseNotRecorded,
		PartialBoundary:          modeladapter.PartialBoundaryNone,
		TransportOutcome:         modeladapter.TransportOutcomeStarted,
		StartedAt:                time.Now().UTC(),
		ContinuedFromModelCallID: continuedFrom,
		ContinuationIndex:        continuationIndex,
	}
	stream.ProviderStreamDiagnostics = &modeladapter.StreamDiagnostics{}
	diagnostics := stream.ProviderStreamDiagnostics
	stream.ProviderTerminalRecorded = false
	stream.ToolInvocationCount = 0
	modelCallID := stream.CurrentModelCallID
	conversationID := stream.ConversationID
	requestID := stream.RequestID
	modelID := stream.ModelID
	modelName := stream.ModelName
	thinkingEffort := stream.ThinkingEffort
	mode := stream.Mode
	latestUserText := stream.LatestUserText
	turnSeq := stream.TurnSeq
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	log.Printf("forwarder provider pass started request_id=%s model_call_id=%s provider_pass=%d", strings.TrimSpace(requestID), strings.TrimSpace(modelCallID), currentPass)

	conversation, _, _, err := service.snapshotCheckpointConversation(stream)
	if err != nil {
		service.setTurnPhase(stream, TurnPhaseFailed)
		return service.failStream(stream, "unknown", err)
	}
	conversation, err = service.syncConversationContextWindowTokens(stream, conversationID, conversation)
	if err != nil {
		service.setTurnPhase(stream, TurnPhaseFailed)
		return service.failStream(stream, "unknown", err)
	}
	conversation, err = service.persistDerivedPromptContexts(stream, conversationID, requestID, conversation, mode, latestUserText)
	if err != nil {
		service.setTurnPhase(stream, TurnPhaseFailed)
		return service.failStream(stream, "unknown", err)
	}
	compiled, err := service.compiler.Compile(conversation, mode, latestUserText, modelName)
	if err != nil {
		service.setTurnPhase(stream, TurnPhaseFailed)
		return service.failStream(stream, "unknown", err)
	}
	compiled = guardCompiledConversationForProvider(compiled)
	if isContinuation {
		// 唯一一次续写操作指令在 Compile 之后、输出预算之前注入，并禁用 tools。
		compiled = service.applyStreamContinuationInstruction(stream, compiled, turnSeq, modelCallID)
	}
	imageRetention := ""
	compiled, imageRetention = service.applyProviderImageRetention(compiled, modelID, turnSeq)
	if !isContinuation {
		if compacted, compactErr := service.maybeCompactBeforeProvider(stream, conversation, compiled); compactErr != nil {
			service.setTurnPhase(stream, TurnPhaseFailed)
			return service.failStream(stream, "unknown", compactErr)
		} else if compacted {
			stream.mu.Lock()
			stream.ProviderActive = false
			stream.ProviderCancel = nil
			stream.UpdatedAt = time.Now().UTC()
			hasPendingCompaction := stream.PendingCompaction != nil
			status := stream.Status
			stream.mu.Unlock()
			switch {
			case isTerminalStreamStatus(status):
				switch status {
				case StreamStatusCompleted:
					service.setTurnPhase(stream, TurnPhaseCompleted)
				case StreamStatusCanceled:
					service.setTurnPhase(stream, TurnPhaseCanceled)
				default:
					service.setTurnPhase(stream, TurnPhaseFailed)
				}
			case hasPendingCompaction:
				service.setTurnPhase(stream, TurnPhaseCompacting)
			default:
				service.setTurnPhase(stream, TurnPhaseIdle)
			}
			return nil
		}
	}
	if err := service.syncSummarySnapshot(stream, conversation, requestID, modelCallID); err != nil {
		service.setTurnPhase(stream, TurnPhaseFailed)
		return service.failStream(stream, "unknown", err)
	}
	maxTokens, requestKnobs := service.resolveProviderOutputBudget(modelID, conversation, compiled)
	service.maybeSaveLastAgentModelHash(conversation, modelID, mode, currentPass)
	ctx, cancel := continuationProviderContext(continuationDeadline)
	stream.mu.Lock()
	stream.ProviderActive = true
	stream.ProviderCancel = cancel
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	service.setTurnPhase(stream, TurnPhaseProviderRunning)

	providerRequest := ProviderRequest{
		RequestID:          requestID,
		ConversationID:     conversationID,
		RunID:              requestID,
		ModelCallID:        modelCallID,
		ModelID:            modelID,
		Mode:               compiled.Mode,
		ThinkingEffort:     compiled.Mode.String(),
		Messages:           compiled.Messages,
		StableMessageCount: compiled.StableMessageCount,
		Tools:              compiled.Tools,
		MaxTokens:          maxTokens,
		RequestKnobs:       requestKnobs,
		CompileSummary:     compiled.CompileSummary,
		ImageRetention:     imageRetention,
		Observer:           service.recorder,
		ArtifactPaths:      &modeladapter.LLMArtifactPaths{},
		StreamDiagnostics:  diagnostics,
	}
	providerRequest.ThinkingEffort = thinkingEffort
	if service.debug != nil {
		prepared := map[string]any{
			"model_call_id":          strings.TrimSpace(modelCallID),
			"provider_pass":          currentPass,
			"model_id":               strings.TrimSpace(modelID),
			"model_name":             strings.TrimSpace(modelName),
			"mode":                   compiled.Mode.String(),
			"thinking_effort":        strings.TrimSpace(thinkingEffort),
			"max_tokens":             maxTokens,
			"request_knobs":          requestKnobs,
			"message_count":          len(compiled.Messages),
			"tool_count":             len(compiled.Tools),
			"compile_summary_length": len(compiled.CompileSummary),
			"turn_seq":               turnSeq,
		}
		if continuedFrom != "" {
			prepared["continued_from_model_call_id"] = continuedFrom
			prepared["continuation_index"] = continuationIndex
		}
		service.debug.LogProvider(context.Background(), requestID, conversationID, "provider_request_prepared", prepared)
		ctx = service.debug.contextWithRequestCorrelation(ctx, requestID, conversationID, modelCallID)
	}
	providerCorrelation := observability.Correlation{
		ConversationID:    conversationID,
		ModelCallID:       modelCallID,
		ParentModelCallID: continuedFrom,
		TurnSequence:      uint64(turnSeq),
		ProviderPass:      currentPass,
	}
	if conversation != nil {
		providerCorrelation.RootConversationID = strings.TrimSpace(conversation.RootConversationID)
		if strings.TrimSpace(conversation.ParentConversationID) != "" {
			providerCorrelation.ParentConversationID = strings.TrimSpace(conversation.ParentConversationID)
			providerCorrelation.ParentToolCallID = strings.TrimSpace(conversation.ParentToolCallID)
			providerCorrelation.ChildConversationID = conversationID
		}
	}
	ctx = observability.WithCorrelation(ctx, providerCorrelation)
	go service.runProviderStream(stream, currentToken, ctx, providerRequest)
	return nil
}

func (service *Service) resolveProviderOutputBudget(modelID string, conversation *ConversationFile, compiled CompiledConversation) (int, map[string]any) {
	configuredMaxTokens := service.resolveConfiguredProviderMaxOutputTokens(modelID)
	contextWindowTokens := compactionContextWindowSize(conversation)
	estimatedPromptTokens := estimateCompiledPromptTokens(compiled)
	if conversation != nil && int64(conversation.TokenDetailsUsedTokens) > estimatedPromptTokens {
		estimatedPromptTokens = int64(conversation.TokenDetailsUsedTokens)
	}
	remainingTokens := int64(0)
	requestMaxTokens := int64(configuredMaxTokens)
	if requestMaxTokens <= 0 {
		requestMaxTokens = providerDefaultMaxOutputTokens
	}
	if contextWindowTokens > 0 && estimatedPromptTokens > 0 {
		remainingTokens = contextWindowTokens - estimatedPromptTokens
		allowedTokens := remainingTokens - providerOutputSafetyTokens
		if allowedTokens < 1 {
			allowedTokens = 1
		}
		if allowedTokens < requestMaxTokens {
			requestMaxTokens = allowedTokens
		}
	}
	maxTokens := int(requestMaxTokens)
	if maxTokens <= 0 {
		maxTokens = 1
	}
	requestKnobs := map[string]any{
		"configured_max_tokens":             configuredMaxTokens,
		"dynamic_max_tokens":                maxTokens,
		"compiled_prompt_tokens_estimate":   estimatedPromptTokens,
		"context_window_tokens":             contextWindowTokens,
		"remaining_context_tokens_estimate": remainingTokens,
		"provider_output_safety_tokens":     providerOutputSafetyTokens,
	}
	return maxTokens, withPreviousCacheFrontierHint(requestKnobs, conversation)
}

func withPreviousCacheFrontierHint(requestKnobs map[string]any, conversation *ConversationFile) map[string]any {
	if len(requestKnobs) == 0 {
		requestKnobs = map[string]any{}
	}
	if conversation == nil || conversation.LatestRequestPrefix == nil {
		return requestKnobs
	}
	prefix := conversation.LatestRequestPrefix
	frontierHash := strings.TrimSpace(prefix.FrontierHash)
	if frontierHash == "" {
		return requestKnobs
	}
	requestKnobs["previous_cache_frontier_hash"] = frontierHash
	requestKnobs["previous_cache_frontier"] = map[string]any{
		"canonical_body_hash": prefix.CanonicalBodyHash,
		"frontier_hash":       frontierHash,
		"frontier_path":       prefix.FrontierPath,
		"breakpoint_count":    prefix.BreakpointCount,
		"request_id":          strings.TrimSpace(prefix.RequestID),
		"model_call_id":       strings.TrimSpace(prefix.ModelCallID),
	}
	return requestKnobs
}

func (service *Service) resolveConfiguredProviderMaxOutputTokens(modelID string) int {
	if service == nil || service.resolver == nil {
		return providerDefaultMaxOutputTokens
	}
	channel, err := service.resolver.SelectChannelForModel(context.Background(), strings.TrimSpace(modelID))
	if err != nil || channel == nil {
		return providerDefaultMaxOutputTokens
	}
	maxTokens := configuredProviderMaxOutputTokens(channel.Provider, channel.MaxTokens, channel.AnthropicMaxTokens)
	if maxTokens <= 0 {
		return providerDefaultMaxOutputTokens
	}
	return maxTokens
}

func configuredProviderMaxOutputTokens(provider string, maxTokens int, anthropicMaxTokens int) int {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "anthropic":
		if anthropicMaxTokens > 0 {
			return anthropicMaxTokens
		}
		if maxTokens > 0 {
			return maxTokens
		}
	case "openai":
		if maxTokens > 0 {
			return maxTokens
		}
		if anthropicMaxTokens > 0 {
			return anthropicMaxTokens
		}
	default:
		if maxTokens > 0 && anthropicMaxTokens > 0 {
			if anthropicMaxTokens > maxTokens {
				return anthropicMaxTokens
			}
			return maxTokens
		}
		if maxTokens > 0 {
			return maxTokens
		}
		if anthropicMaxTokens > 0 {
			return anthropicMaxTokens
		}
	}
	return providerDefaultMaxOutputTokens
}

func (service *Service) maybeSaveLastAgentModelHash(conversation *ConversationFile, modelID string, mode agentv1.AgentMode, providerPass int) {
	if service == nil || service.modelMemory == nil || service.resolver == nil {
		return
	}
	if providerPass != 1 || !isSupportedActiveMode(mode) {
		return
	}
	if conversation != nil && strings.TrimSpace(conversation.SubagentTypeName) != "" {
		return
	}
	channel, err := service.resolver.SelectChannelForModel(context.Background(), strings.TrimSpace(modelID))
	if err != nil || channel == nil || strings.TrimSpace(channel.ID) == "" {
		if err != nil {
			log.Printf("forwarder skipped last agent model hash update model_id=%s error=%v", strings.TrimSpace(modelID), err)
		}
		return
	}
	if err := service.modelMemory.SaveLastAgentModelHash(context.Background(), strings.TrimSpace(channel.ID)); err != nil {
		log.Printf("forwarder failed to save last agent model hash channel_id=%s error=%v", strings.TrimSpace(channel.ID), err)
	}
}

func (service *Service) persistDerivedPromptContexts(stream *ActiveStream, conversationID string, requestID string, conversation *ConversationFile, mode agentv1.AgentMode, latestUserText string) (*ConversationFile, error) {
	if stream == nil {
		return nil, fmt.Errorf("active stream is required")
	}
	if service == nil || service.compiler == nil {
		return conversation, nil
	}
	contexts, err := service.compiler.DerivePromptContexts(conversation, mode, latestUserText)
	if err != nil {
		return nil, err
	}
	if len(contexts) == 0 {
		return conversation, nil
	}
	stream.mu.Lock()
	turnSeq := stream.TurnSeq
	stream.mu.Unlock()
	if turnSeq <= 0 {
		return conversation, nil
	}
	entries := make([]HistoryEntry, 0, len(contexts))
	for _, context := range contexts {
		context = normalizePromptContextMessage(context)
		if !isReplayablePromptContext(context) {
			continue
		}
		entries = append(entries, newPromptContextEntry(turnSeq, requestID, context))
	}
	if len(entries) == 0 {
		return conversation, nil
	}
	if _, err := service.appendConversationEntries(stream, conversationID, entries); err != nil {
		return nil, err
	}
	conversation, _, _, err = service.snapshotCheckpointConversation(stream)
	return conversation, err
}

func (service *Service) runProviderStream(stream *ActiveStream, token uint64, ctx context.Context, request ProviderRequest) {
	err := service.provider.StartStream(ctx, request, func(event modeladapter.ModelEvent) error {
		return service.postStreamCommandWait(stream, streamCommand{
			Kind: streamCommandProviderEvent,
			Provider: &streamProviderEvent{
				Token: token,
				Event: event,
			},
		})
	})
	if postErr := service.postStreamCommandWait(stream, streamCommand{
		Kind: streamCommandProviderEvent,
		Provider: &streamProviderEvent{
			Token: token,
			Done:  true,
			Err:   err,
		},
	}); postErr != nil && !errors.Is(postErr, errProviderLoopInterrupted) {
		_ = service.failStreamIfNonTerminal(stream, "unknown", postErr)
	}
}

// handleToolInvocation 把模型产生的工具意图转成 exec/interaction 请求并下发给客户端。
func (service *Service) handleToolInvocation(stream *ActiveStream, invocation runtimecore.ToolInvocation) error {
	if err := providerLoopInterruptErr(nil, stream, invocation.ModelCallID); err != nil {
		return err
	}
	invocation.ToolName = runtimecore.CanonicalToolName(strings.TrimSpace(invocation.ToolName))
	stream.mu.Lock()
	stream.ToolInvocationCount++
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	rewritten, rewriteErr := service.rewriteDirectMCPToolInvocation(stream, invocation)
	if rewriteErr != nil {
		// direct MCP 仍需配对的调用记录，供失败结果在下一轮模型请求中回放。
		// 原始名称和非法参数保留在 invocation；这里只构建展示/历史身份，不派发执行。
		serverIdentifier := lookupMCPToolServer(stream, invocation.ToolName)
		started := &agentv1.ToolCall{Tool: &agentv1.ToolCall_McpToolCall{
			McpToolCall: &agentv1.McpToolCall{Args: &agentv1.McpArgs{
				Name:               forwarderCanonicalMCPToolLookupName(serverIdentifier, invocation.ToolName),
				ToolCallId:         invocation.CallID,
				ProviderIdentifier: serverIdentifier,
				ToolName:           invocation.ToolName,
			}},
		}}
		return service.completePreDispatchToolError(stream, invocation, started, false, false, rewriteErr)
	}
	invocation = rewritten
	invocation = service.normalizeCallMCPToolInvocation(stream, invocation)
	trimmedToolName := strings.TrimSpace(invocation.ToolName)
	stream.mu.Lock()
	mode := stream.Mode
	subagentTypeName := ""
	if stream.CheckpointConversation != nil {
		subagentTypeName = strings.TrimSpace(stream.CheckpointConversation.SubagentTypeName)
	}
	stream.mu.Unlock()
	if !isKnownToolName(trimmedToolName) {
		displayToolName := trimmedToolName
		if displayToolName == "" {
			displayToolName = "<empty>"
		}
		return service.completePreDispatchToolError(stream, invocation, nil, false, false, fmt.Errorf("Model hallucination: attempted to invoke a nonexistent tool: %s", displayToolName))
	}
	if !isToolAllowedInMode(mode, subagentTypeName, trimmedToolName) {
		return service.completePreDispatchToolError(stream, invocation, nil, false, false, fmt.Errorf("tool invocation is not enabled in mode %s: %s", mode.String(), invocation.ToolName))
	}
	var err error
	invocation, err = service.sanitizeCreatePlanInvocationForCurrentPlan(stream, invocation)
	if err != nil {
		if cause, ok := recoverableToolInvocationCause(err); ok {
			return service.completePreDispatchToolError(stream, invocation, nil, false, false, cause)
		}
		return err
	}
	if isPatchEditToolName(trimmedToolName) {
		if err := service.handlePatchEditToolInvocation(stream, invocation); err != nil {
			if cause, ok := recoverableToolInvocationCause(err); ok {
				return service.completePreDispatchToolError(stream, invocation, nil, false, false, cause)
			}
			return err
		}
		return nil
	}
	if trimmedToolName == "Write" {
		if err := service.handleWriteToolInvocation(stream, invocation); err != nil {
			if cause, ok := recoverableToolInvocationCause(err); ok {
				return service.completePreDispatchToolError(stream, invocation, nil, false, false, cause)
			}
			return err
		}
		return nil
	}
	isExecInvocation := isExecTool(trimmedToolName)
	isInteractionInvocation := isInteractionTool(trimmedToolName)
	isLocalStateInvocation := isLocalStateTool(trimmedToolName)
	isImmediateNativeInvocation := isImmediateNativeTool(trimmedToolName)
	if !isExecInvocation && !isInteractionInvocation && !isLocalStateInvocation && !isImmediateNativeInvocation {
		return service.completePreDispatchToolError(stream, invocation, nil, false, false, fmt.Errorf("unsupported tool invocation: %s", invocation.ToolName))
	}
	var subagentOverrides map[string]runtimecore.SubagentModelOverrideSelection
	if isExecInvocation {
		stream.mu.Lock()
		subagentOverrides = cloneSubagentModelOverrides(stream.SubagentModelOverrides)
		stream.mu.Unlock()
		if resolutionPayload := taskSubagentModelResolutionPayload(invocation, stream.ModelID, subagentOverrides); resolutionPayload != nil {
			service.debug.LogRuntime(context.Background(), stream.RequestID, stream.ConversationID, "subagent_model_override_resolved", resolutionPayload)
		}
		invocation = rewriteTaskInvocationModelForDisplay(invocation, stream.ModelID, subagentOverrides)
	}
	bufferExecDispatch := isExecInvocation && shouldBufferExecDispatch(invocation.ToolName)
	suppressStartedToolCall := shouldSuppressStartedToolCallAfterPartial(stream, trimmedToolName, invocation.CallID)
	startedToolCall := buildStartedToolCall(invocation)
	startedEmitted := suppressStartedToolCall
	ensureLoopActive := func() error {
		return providerLoopInterruptErr(nil, stream, invocation.ModelCallID)
	}
	if startedToolCall != nil {
		if err := ensureLoopActive(); err != nil {
			return err
		}
		toolCallPayload, err := protojson.Marshal(startedToolCall)
		if err != nil {
			return err
		}
		_, err = service.appendConversationEntries(stream, stream.ConversationID, []HistoryEntry{
			overlayHistoryReasoningOrigin(withHistoryModelCallID(newToolCallEntryWithProviderMetadata(stream.TurnSeq, stream.RequestID, invocation.CallID, invocation.ToolName, invocation.ReasoningContent, invocation.ReasoningSignature, invocation.ReasoningSignatureSource, invocation.ReasoningProviderItemID, invocation.ReasoningProviderStatus, invocation.ReasoningProviderSummary, invocation.ProviderItemID, invocation.ProviderCallID, invocation.ProviderStatus, toolCallPayload), invocation.ModelCallID), activeStreamReasoningOrigin(stream)),
		})
		if err != nil {
			return err
		}
	}
	if !bufferExecDispatch && !suppressStartedToolCall {
		if err := ensureLoopActive(); err != nil {
			return err
		}
		if err := service.broker.Publish(stream.RequestID, StreamEvent{
			Message: buildToolCallStartedMessage(invocation.CallID, invocation.ModelCallID, startedToolCall),
		}); err != nil {
			return err
		}
		startedEmitted = true
	}
	if isImmediateNativeInvocation {
		return service.handleImmediateNativeToolInvocation(stream, invocation)
	}
	if isLocalStateInvocation {
		return service.handleLocalStateToolInvocation(stream, invocation)
	}
	if isInteractionInvocation {
		if err := service.handleInteractionToolInvocation(stream, invocation); err != nil {
			if cause, ok := recoverableToolInvocationCause(err); ok {
				return service.completePreDispatchToolError(stream, invocation, startedToolCall, startedToolCall != nil, startedEmitted, cause)
			}
			return err
		}
		return nil
	}
	if isExecInvocation {
		rootConvID := stream.ConversationID
		stream.mu.Lock()
		if stream.CheckpointConversation != nil && strings.TrimSpace(stream.CheckpointConversation.RootConversationID) != "" {
			rootConvID = strings.TrimSpace(stream.CheckpointConversation.RootConversationID)
		}
		stream.mu.Unlock()
		serverMessage, pendingExec, err := service.execBridge.OpenExec(execbridge.OpenExecContext{
			ConversationID:         stream.ConversationID,
			RootConversationID:     rootConvID,
			ModelID:                stream.ModelID,
			SubagentModelOverrides: subagentOverrides,
		}, invocation)
		if err != nil {
			return service.completePreDispatchToolError(stream, invocation, startedToolCall, startedToolCall != nil, startedEmitted, err)
		}
		pendingExec.ModelCallID = invocation.ModelCallID
		pendingExec.ReasoningContent = invocation.ReasoningContent
		pendingExec.ReasoningSignature = invocation.ReasoningSignature
		pendingExec.ReasoningSignatureSource = invocation.ReasoningSignatureSource
		pendingExec = initializePendingExecForTracking(pendingExec)
		// Task dispatch 前生成稳定 SubagentRunID 并持久化；失败必须明确失败，不允许静默派发。
		if strings.TrimSpace(pendingExec.ExecKind) == "subagent" && service.subagentRuns != nil {
			runID := GenerateSubagentRunID()
			// rootConvID 已在打开 exec bridge 前从父会话 checkpoint 解析，并同时写入现有
			// SubagentArgs.root_parent_conversation_id 与本地 durable identity。
			identity := SubagentIdentity{
				SubagentRunID:        runID,
				ParentConversationID: stream.ConversationID,
				RootConversationID:   rootConvID,
				ParentToolCallID:     strings.TrimSpace(pendingExec.ToolCallID),
				ParentRequestID:      strings.TrimSpace(stream.RequestID),
				ParentModelCallID:    strings.TrimSpace(pendingExec.ModelCallID),
				ParentTurnSeq:        stream.TurnSeq,
				SubagentType:         parseArgsJSONSubagentType(pendingExec.ArgsJSON),
				ModelID:              strings.TrimSpace(stream.ModelID),
			}
			if _, createErr := service.subagentRuns.CreateRun(identity, SubagentDispatch{ExecID: pendingExec.ExecID, MessageID: pendingExec.MessageID, ArgsJSON: append(json.RawMessage(nil), pendingExec.ArgsJSON...)}); createErr != nil {
				return service.completePreDispatchToolError(stream, invocation, startedToolCall, startedToolCall != nil, startedEmitted, fmt.Errorf("subagent persist failed before dispatch: %w", createErr))
			}
			// attempts.json remains an unconnected foundation until a stable Cursor
			// fixture proves typed parent/run/attempt/exec correlation.
			pendingExec.SubagentRunID = runID
		}
		stream.mu.Lock()
		pendingExec.ProviderPass = stream.ProviderPassCount
		registerPendingExecLocked(stream, pendingExec)
		stream.mu.Unlock()
		service.scheduleShellForegroundRecovery(stream.RequestID, pendingExec)
		removePendingExec := func() {
			stream.mu.Lock()
			removePendingExecLocked(stream, pendingExec.ExecID)
			stream.mu.Unlock()
		}
		if err := ensureLoopActive(); err != nil {
			removePendingExec()
			return err
		}
		if bufferExecDispatch {
			if err := ensureLoopActive(); err != nil {
				removePendingExec()
				return err
			}
			if err := service.broker.Publish(stream.RequestID, StreamEvent{Message: serverMessage}); err != nil {
				removePendingExec()
				return err
			}
			if err := ensureLoopActive(); err != nil {
				removePendingExec()
				return err
			}
			if err := service.broker.Publish(stream.RequestID, StreamEvent{
				Message: buildToolCallStartedMessage(invocation.CallID, invocation.ModelCallID, startedToolCall),
			}); err != nil {
				removePendingExec()
				return err
			}
			startedEmitted = true
			service.recordExecDispatchMetadata(stream, pendingExec, true, startedEmitted, "exec_then_started_then_checkpoint")
			if err := ensureLoopActive(); err != nil {
				removePendingExec()
				return err
			}
			if err := service.publishCheckpoint(stream.RequestID, stream.ConversationID); err != nil {
				removePendingExec()
				return err
			}
			return nil
		}
		if err := ensureLoopActive(); err != nil {
			removePendingExec()
			return err
		}
		if err := service.publishCheckpoint(stream.RequestID, stream.ConversationID); err != nil {
			removePendingExec()
			return err
		}
		if err := ensureLoopActive(); err != nil {
			removePendingExec()
			return err
		}
		if err := service.broker.Publish(stream.RequestID, StreamEvent{Message: serverMessage}); err != nil {
			removePendingExec()
			return err
		}
		service.recordExecDispatchMetadata(stream, pendingExec, false, startedEmitted, "started_then_checkpoint_then_exec")
		return nil
	}
	return nil
}

func shouldSuppressStartedToolCallAfterPartial(stream *ActiveStream, toolName string, callID string) bool {
	if stream == nil {
		return false
	}
	switch strings.TrimSpace(toolName) {
	case "CreatePlan", "GenerateImage":
	default:
		return false
	}
	trimmedCallID := strings.TrimSpace(callID)
	if trimmedCallID == "" {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.PartialToolCallIDs == nil {
		return false
	}
	_, ok := stream.PartialToolCallIDs[trimmedCallID]
	return ok
}

func (service *Service) recordExecDispatchMetadata(stream *ActiveStream, pending runtimecore.PendingExec, buffered bool, startedEmitted bool, dispatchOrder string) {
	if service == nil || stream == nil {
		return
	}
	toolName := strings.TrimSpace(deriveToolNameFromPendingExec(pending))
	rootConversationID := ""
	stream.mu.Lock()
	if stream.CheckpointConversation != nil {
		rootConversationID = strings.TrimSpace(stream.CheckpointConversation.RootConversationID)
	}
	stream.mu.Unlock()
	metadata := map[string]any{
		"tool_call_id":    pending.ToolCallID,
		"message_id":      pending.MessageID,
		"exec_id":         pending.ExecID,
		"exec_kind":       pending.ExecKind,
		"provider_pass":   pending.ProviderPass,
		"tool_name":       toolName,
		"model_call_id":   pending.ModelCallID,
		"buffered":        buffered,
		"started_emitted": startedEmitted,
		"dispatch_order":  strings.TrimSpace(dispatchOrder),
		"opened_at":       pending.OpenedAt,
	}
	if strings.TrimSpace(pending.SubagentRunID) != "" {
		metadata["subagent_run_id"] = strings.TrimSpace(pending.SubagentRunID)
		metadata["root_conversation_id"] = rootConversationID
		metadata["parent_conversation_id"] = strings.TrimSpace(stream.ConversationID)
		metadata["parent_tool_call_id"] = strings.TrimSpace(pending.ToolCallID)
		metadata["parent_model_call_id"] = strings.TrimSpace(pending.ModelCallID)
	}
	if _, err := service.appendConversationEntries(stream, stream.ConversationID, []HistoryEntry{
		newMetadataEntry(stream.TurnSeq, stream.RequestID, "exec_dispatch", metadata),
	}); err != nil {
		log.Printf("forwarder exec dispatch metadata failed request_id=%s tool_call_id=%s message_id=%d err=%v", strings.TrimSpace(stream.RequestID), strings.TrimSpace(pending.ToolCallID), pending.MessageID, err)
	}
	if strings.TrimSpace(pending.SubagentRunID) != "" {
		correlation := observability.Correlation{
			CursorRequestID:      strings.TrimSpace(stream.RequestID),
			ConversationID:       strings.TrimSpace(stream.ConversationID),
			RootConversationID:   rootConversationID,
			ParentConversationID: strings.TrimSpace(stream.ConversationID),
			ParentModelCallID:    strings.TrimSpace(pending.ModelCallID),
			ModelCallID:          strings.TrimSpace(pending.ModelCallID),
			ParentToolCallID:     strings.TrimSpace(pending.ToolCallID),
			ToolCallID:           strings.TrimSpace(pending.ToolCallID),
			SubagentRunID:        strings.TrimSpace(pending.SubagentRunID),
			TurnSequence:         uint64(stream.TurnSeq),
			ProviderPass:         pending.ProviderPass,
		}
		ctx := observability.WithCorrelation(context.Background(), correlation)
		service.debug.LogRuntime(ctx, stream.RequestID, stream.ConversationID, "subagent_dispatched", metadata)
	}
}

// shouldBufferExecDispatch 把只需要完整参数的快工具改成“先发 exec 请求，再发 started，再发 checkpoint”，
// 避免客户端在参数仍未稳定前过早起计时，同时保留显式的工具开始信号。
func shouldBufferExecDispatch(toolName string) bool {
	switch strings.TrimSpace(toolName) {
	case "Read", "Grep", "Glob":
		return true
	default:
		return false
	}
}

// appendToolResult 把已完成的工具结果追加到 history，供后续 prompt replay 使用。
//
// reasoning 在已提交 history 中应挂在 assistant_text / tool_call 上。
// tool_result 保存一份 reasoning_content 兜底，replay 只会在缺失 tool_call entry
// 且 reasoning 可回放时用它重建 assistant tool_use，不会把 thinking 复制到工具消息上。
func (service *Service) appendToolResult(stream *ActiveStream, toolCallID string, toolName string, argsJSON []byte, resultText string, reasoningContent string, toolCall *agentv1.ToolCall, modelCallID string) error {
	return service.appendToolResultWithEvidence(stream, toolCallID, toolName, argsJSON, resultText, reasoningContent, toolCall, modelCallID, "", "")
}

func (service *Service) appendToolResultWithEvidence(stream *ActiveStream, toolCallID string, toolName string, argsJSON []byte, resultText string, reasoningContent string, toolCall *agentv1.ToolCall, modelCallID string, terminalHint string, commandOverride string) error {
	if stream == nil {
		return nil
	}
	var payload json.RawMessage
	if toolCall != nil {
		encoded, err := protojson.Marshal(toolCall)
		if err != nil {
			return err
		}
		payload = encoded
	}
	entries := []HistoryEntry{
		withHistoryModelCallID(newToolResultEntry(stream.TurnSeq, stream.RequestID, toolCallID, toolName, string(argsJSON), resultText, reasoningContent, payload), modelCallID),
	}
	if evidence, ok := maybeExecutionEvidenceEntry(executionEvidenceInput{
		TurnSeq:         stream.TurnSeq,
		RequestID:       stream.RequestID,
		ModelCallID:     modelCallID,
		ToolCallID:      toolCallID,
		ToolName:        toolName,
		ArgsJSON:        argsJSON,
		ToolCall:        toolCall,
		TerminalHint:    terminalHint,
		CommandOverride: firstNonEmpty(strings.TrimSpace(commandOverride), backgroundShellCommandForEvidence(stream, argsJSON)),
	}); ok {
		entries = append(entries, withHistoryModelCallID(evidence, modelCallID))
	}
	if _, err := service.appendConversationEntries(stream, stream.ConversationID, entries); err != nil {
		return err
	}
	rebuildStreamExecutionEvidence(stream)
	return nil
}

func (service *Service) publishToolCallCompleted(requestID string, toolCallID string, modelCallID string, toolCall *agentv1.ToolCall) error {
	if strings.TrimSpace(requestID) == "" || strings.TrimSpace(toolCallID) == "" {
		return nil
	}
	return service.broker.Publish(requestID, StreamEvent{
		Message: buildToolCallCompletedMessage(toolCallID, modelCallID, toolCall),
	})
}

func (service *Service) applyExecProgress(stream *ActiveStream, pending runtimecore.PendingExec, message *agentv1.ExecClientMessage) runtimecore.PendingExec {
	if stream == nil || message == nil || strings.TrimSpace(pending.ExecKind) != "shell" {
		return pending
	}
	shellStream := message.GetShellStream()
	if shellStream == nil {
		return pending
	}

	stream.mu.Lock()
	defer stream.mu.Unlock()
	current, ok := stream.PendingExecs[pending.ExecID]
	if !ok {
		return pending
	}
	now := time.Now().UTC()
	switch event := shellStream.GetEvent().(type) {
	case *agentv1.ShellStream_Stdout:
		if current.FirstChunkAt.IsZero() {
			current.FirstChunkAt = now
		}
		current.ChunkCount++
		current.StreamState = "streaming"
		current.LastShellActivityAt = now
		current.StdoutBuffer += execbridge.DecodeShellStdout(event.Stdout)
	case *agentv1.ShellStream_Stderr:
		if current.FirstChunkAt.IsZero() {
			current.FirstChunkAt = now
		}
		current.ChunkCount++
		current.StreamState = "streaming"
		current.LastShellActivityAt = now
		current.StderrBuffer += event.Stderr.GetData()
	case *agentv1.ShellStream_Start:
		if current.FirstChunkAt.IsZero() {
			current.FirstChunkAt = now
		}
		current.StreamState = "started"
		current.LastShellActivityAt = now
	case *agentv1.ShellStream_Backgrounded:
		current.StreamState = "backgrounded"
		current.LastShellActivityAt = now
	case *agentv1.ShellStream_Exit:
		current.StreamState = "exited"
		current.LastShellActivityAt = now
	case *agentv1.ShellStream_Rejected:
		current.StreamState = "rejected"
		current.LastShellActivityAt = now
	case *agentv1.ShellStream_PermissionDenied:
		current.StreamState = "permission_denied"
		current.LastShellActivityAt = now
	}
	stream.PendingExecs[pending.ExecID] = current
	return current
}

func (service *Service) applyExecControlProgress(stream *ActiveStream, pending runtimecore.PendingExec, message *agentv1.ExecClientControlMessage) runtimecore.PendingExec {
	if stream == nil || message == nil || strings.TrimSpace(pending.ExecKind) != "shell" {
		return pending
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	current, ok := stream.PendingExecs[pending.ExecID]
	if !ok {
		return pending
	}
	now := time.Now().UTC()
	switch message.GetMessage().(type) {
	case *agentv1.ExecClientControlMessage_Heartbeat:
		current.LastShellActivityAt = now
		current.LastShellHeartbeatAt = now
	case *agentv1.ExecClientControlMessage_StreamClose:
		current.LastShellActivityAt = now
	case *agentv1.ExecClientControlMessage_Throw:
		current.LastShellActivityAt = now
		current.StreamState = "throw"
	}
	stream.PendingExecs[pending.ExecID] = current
	return current
}

func safeProviderTerminalMessage(err error) string {
	category := modeladapter.ClassifyProviderError(err)
	if category == "" {
		category = "provider_error"
	}
	var httpErr *modeladapter.HTTPStatusError
	if errors.As(err, &httpErr) && httpErr != nil && httpErr.StatusCode > 0 {
		return fmt.Sprintf("%s status=%d", category, httpErr.StatusCode)
	}
	var timeout *modeladapter.LivenessTimeoutError
	if errors.As(err, &timeout) && timeout != nil {
		switch timeout.Phase {
		case modeladapter.LivenessPhaseConnect:
			return timeout.Error() + " (no response headers)"
		case modeladapter.LivenessPhaseFirstEvent:
			return timeout.Error() + " (no model output)"
		}
		return timeout.Error()
	}
	if category == modeladapter.ProviderErrorTransport {
		return "transport error (no HTTP response)"
	}
	return category + " (no HTTP status)"
}

// safeProviderTerminalMessageWithHTTPStatus 只在错误本身没有 HTTPStatusError、
// 但终态统计已知状态时，为 stream_decode 补充状态说明，避免与 additionalInfo 冲突。
func safeProviderTerminalMessageWithHTTPStatus(err error, httpStatus string) string {
	message := safeProviderTerminalMessage(err)
	status := strings.TrimSpace(httpStatus)
	if status == "" || status == "not_recorded" || strings.IndexFunc(status, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return message
	}
	const noStatusSuffix = " (no HTTP status)"
	if !strings.HasSuffix(message, noStatusSuffix) {
		return message
	}
	category := strings.TrimSuffix(message, noStatusSuffix)
	if category != modeladapter.ProviderErrorStreamDecode {
		return message
	}
	// HTTP 已响应但流在完成标记前结束；不能把 200 写成完整成功，也不推断远端原因。
	return fmt.Sprintf("%s (HTTP %s; response stream incomplete)", category, status)
}

// closeStreamWithProviderError 在真实 LLM/provider 出错时通过 RunSSE 传回错误，并正常结束流。
func (service *Service) closeStreamWithProviderError(
	stream *ActiveStream,
	conversationID string,
	turnSeq int64,
	requestID string,
	accumulatedText string,
	accumulatedReasoning string,
	accumulatedReasoningSignature string,
	accumulatedReasoningSignatureSource string,
	accumulatedReasoningItemID string,
	accumulatedReasoningStatus string,
	accumulatedReasoningSummary json.RawMessage,
	usage turnUsageSnapshot,
	providerErr providerTerminalError,
	allowReasoningOnly bool,
	origin modeladapter.ReasoningOrigin,
) error {
	if stream == nil {
		return nil
	}
	stream.mu.Lock()
	terminalHTTPStatus := stream.ProviderStreamStats.HTTPStatus
	stream.mu.Unlock()
	errorText := safeProviderTerminalMessageWithHTTPStatus(providerErr, terminalHTTPStatus)
	modelCallID := strings.TrimSpace(stream.CurrentModelCallID)
	if err := service.flushFailedProviderOutput(stream, conversationID, turnSeq, requestID, modelCallID, currentProviderPass(stream), accumulatedText, accumulatedReasoning, accumulatedReasoningSignature, accumulatedReasoningSignatureSource, accumulatedReasoningItemID, accumulatedReasoningStatus, accumulatedReasoningSummary, allowReasoningOnly, origin); err != nil {
		return fmt.Errorf("flush provider error assistant output: %w", err)
	}
	if err := service.recordTurnUsageSnapshot(stream, conversationID, turnSeq, requestID, modelCallID, "provider_error", usage, errorText, false); err != nil {
		return fmt.Errorf("record provider error usage: %w", err)
	}
	if _, err := service.appendConversationEntries(stream, conversationID, []HistoryEntry{
		newMetadataEntry(turnSeq, requestID, "provider_error", map[string]any{
			"model_call_id": modelCallID,
			"error":         errorText,
		}),
	}); err != nil {
		return err
	}
	if err := service.recordTurnFinalizedSnapshot(stream, conversationID, turnSeq, requestID, "provider_error", errorText); err != nil {
		return fmt.Errorf("record provider error turn finalized: %w", err)
	}
	if err := service.updateConversationTokenState(stream, conversationID, usage, modelCallID, false); err != nil {
		return err
	}
	return service.failActiveStream(stream, conversationID, requestID, modelCallID, "provider_error", errorText)
}

func takePendingProviderCompletion(stream *ActiveStream) (pendingTurnCompletion, bool) {
	if stream == nil {
		return pendingTurnCompletion{}, false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.PendingProviderCompletion == nil {
		return pendingTurnCompletion{}, false
	}
	completion := *stream.PendingProviderCompletion
	stream.PendingProviderCompletion = nil
	stream.UpdatedAt = time.Now().UTC()
	return completion, true
}

func pendingBridgeCount(stream *ActiveStream) int {
	if stream == nil {
		return 0
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return currentPendingExecCountLocked(stream) + currentPendingInteractionCountLocked(stream)
}

func pendingExecGenerationLocked(stream *ActiveStream, key string) uint64 {
	if stream == nil {
		return 0
	}
	if stream.PendingExecGenerations != nil {
		if generation, ok := stream.PendingExecGenerations[key]; ok {
			return generation
		}
	}
	return stream.Generation
}

func pendingExecIsCurrentLocked(stream *ActiveStream, key string) bool {
	return stream != nil && pendingExecGenerationLocked(stream, key) == stream.Generation
}

func pendingExecIDTombstoneKey(execID string) string {
	return "exec:" + strings.TrimSpace(execID)
}

func pendingExecMessageTombstoneKey(messageID uint32) string {
	return fmt.Sprintf("msg:%d", messageID)
}

func pendingInteractionTombstoneKey(interactionID string) string {
	return "interaction:" + strings.TrimSpace(interactionID)
}

func pendingInteractionGenerationLocked(stream *ActiveStream, key string) uint64 {
	if stream == nil {
		return 0
	}
	if stream.PendingInteractionGenerations != nil {
		if generation, ok := stream.PendingInteractionGenerations[key]; ok {
			return generation
		}
	}
	return stream.Generation
}

func pendingInteractionIsCurrentLocked(stream *ActiveStream, key string) bool {
	return stream != nil && pendingInteractionGenerationLocked(stream, key) == stream.Generation
}

func currentPendingExecCountLocked(stream *ActiveStream) int {
	if stream == nil {
		return 0
	}
	count := 0
	for key := range stream.PendingExecs {
		if pendingExecIsCurrentLocked(stream, key) {
			count++
		}
	}
	return count
}

func currentPendingInteractionCountLocked(stream *ActiveStream) int {
	if stream == nil {
		return 0
	}
	count := 0
	for key := range stream.PendingInteractions {
		if pendingInteractionIsCurrentLocked(stream, key) {
			count++
		}
	}
	return count
}

func registerPendingExecLocked(stream *ActiveStream, pending runtimecore.PendingExec) {
	if stream == nil {
		return
	}
	if stream.PendingExecs == nil {
		stream.PendingExecs = make(map[string]runtimecore.PendingExec)
	}
	if stream.PendingExecGenerations == nil {
		stream.PendingExecGenerations = make(map[string]uint64)
	}
	stream.PendingExecs[pending.ExecID] = pending
	stream.PendingExecGenerations[pending.ExecID] = stream.Generation
}

func removePendingExecLocked(stream *ActiveStream, execID string) {
	if stream == nil {
		return
	}
	delete(stream.PendingExecs, execID)
	delete(stream.PendingExecGenerations, execID)
}

func registerPendingInteractionLocked(stream *ActiveStream, pending runtimecore.PendingInteraction) {
	if stream == nil {
		return
	}
	if stream.PendingInteractions == nil {
		stream.PendingInteractions = make(map[string]runtimecore.PendingInteraction)
	}
	if stream.PendingInteractionGenerations == nil {
		stream.PendingInteractionGenerations = make(map[string]uint64)
	}
	stream.PendingInteractions[pending.InteractionID] = pending
	stream.PendingInteractionGenerations[pending.InteractionID] = stream.Generation
}

func removePendingInteractionLocked(stream *ActiveStream, interactionID string) {
	if stream == nil {
		return
	}
	delete(stream.PendingInteractions, interactionID)
	delete(stream.PendingInteractionGenerations, interactionID)
}

func stalePendingExecExists(message *agentv1.ExecClientMessage, stream *ActiveStream) bool {
	if message == nil || stream == nil {
		return false
	}
	execID := strings.TrimSpace(message.GetExecId())
	messageID := message.GetId()
	stream.mu.Lock()
	defer stream.mu.Unlock()
	for key, pending := range stream.PendingExecs {
		if pendingExecIsCurrentLocked(stream, key) {
			continue
		}
		if execID != "" && (strings.TrimSpace(key) == execID || strings.TrimSpace(pending.ExecID) == execID) {
			return true
		}
		if messageID != 0 && pending.MessageID == messageID {
			return true
		}
	}
	if execID != "" && stream.RetiredPendingExecTombstones.contains(pendingExecIDTombstoneKey(execID)) {
		return true
	}
	if messageID != 0 && stream.RetiredPendingExecTombstones.contains(pendingExecMessageTombstoneKey(messageID)) {
		return true
	}
	return false
}

func stalePendingExecControlExists(messageID uint32, stream *ActiveStream) bool {
	if messageID == 0 || stream == nil {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	for key, pending := range stream.PendingExecs {
		if pendingExecIsCurrentLocked(stream, key) {
			continue
		}
		if pending.MessageID == messageID {
			return true
		}
	}
	return stream.RetiredPendingExecTombstones.contains(pendingExecMessageTombstoneKey(messageID))
}

func stalePendingInteractionExists(message *agentv1.InteractionResponse, stream *ActiveStream) bool {
	if message == nil || stream == nil {
		return false
	}
	interactionID := fmt.Sprintf("%d", message.GetId())
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if _, ok := stream.PendingInteractions[interactionID]; ok && !pendingInteractionIsCurrentLocked(stream, interactionID) {
		return true
	}
	return stream.RetiredPendingInteractionTombstones.contains(pendingInteractionTombstoneKey(interactionID))
}

func (service *Service) finishDeferredTurnAfterInteraction(stream *ActiveStream, pending runtimecore.PendingInteraction) error {
	completion, ok := takePendingProviderCompletion(stream)
	if !ok {
		stream.mu.Lock()
		completion = pendingTurnCompletion{
			ConversationID: stream.ConversationID,
			RequestID:      stream.RequestID,
			TurnSeq:        stream.TurnSeq,
			ModelCallID:    firstNonEmpty(strings.TrimSpace(pending.ModelCallID), strings.TrimSpace(stream.CurrentModelCallID)),
			ProviderPass:   pending.ProviderPass,
		}
		stream.mu.Unlock()
		log.Printf(
			"forwarder missing deferred turn completion snapshot request_id=%s tool_call_id=%s interaction_kind=%s provider_pass=%d",
			strings.TrimSpace(completion.RequestID),
			strings.TrimSpace(pending.ToolCallID),
			strings.TrimSpace(pending.InteractionKind),
			pending.ProviderPass,
		)
	}
	if strings.TrimSpace(completion.ModelCallID) == "" {
		completion.ModelCallID = strings.TrimSpace(pending.ModelCallID)
	}
	if completion.ProviderPass == 0 {
		completion.ProviderPass = pending.ProviderPass
	}
	return service.completeSuccessfulTurn(stream, completion)
}

func (service *Service) completeSuccessfulTurn(stream *ActiveStream, completion pendingTurnCompletion) error {
	if stream == nil {
		return nil
	}
	handled, err := service.applyCompletionEvidenceGate(stream, completion)
	if err != nil {
		return err
	}
	if handled {
		return nil
	}
	requestID := firstNonEmpty(strings.TrimSpace(completion.RequestID), strings.TrimSpace(stream.RequestID))
	conversationID := firstNonEmpty(strings.TrimSpace(completion.ConversationID), strings.TrimSpace(stream.ConversationID))
	modelCallID := firstNonEmpty(strings.TrimSpace(completion.ModelCallID), strings.TrimSpace(stream.CurrentModelCallID))
	turnSeq := completion.TurnSeq
	if turnSeq <= 0 {
		turnSeq = stream.TurnSeq
	}
	usage := completion.Usage
	if err := service.recordTurnUsageSnapshot(stream, conversationID, turnSeq, requestID, modelCallID, "completed", usage, "", false); err != nil {
		return fmt.Errorf("record completed turn usage: %w", err)
	}
	diag, err := service.buildTurnDiagnosticsForCompletion(stream, pendingTurnCompletion{
		ConversationID: conversationID,
		RequestID:      requestID,
		TurnSeq:        turnSeq,
		ModelCallID:    modelCallID,
		Usage:          usage,
	})
	if err != nil {
		return err
	}
	completed := newMetadataEntry(turnSeq, requestID, "turn_completed", turnCompletedValueMap(modelCallID, diag))
	completed.IdempotencyKey = turnCompletedIdempotencyKey(turnSeq, requestID)
	if _, err := service.appendConversationEntries(stream, conversationID, []HistoryEntry{completed}); err != nil {
		return err
	}
	if service.debug != nil {
		service.debug.LogTurnDiagnostics(context.Background(), requestID, conversationID, diag)
	}
	if err := service.recordTurnFinalizedSnapshot(stream, conversationID, turnSeq, requestID, "completed", ""); err != nil {
		return fmt.Errorf("record completed turn finalized: %w", err)
	}
	if err := service.syncSummaryCarryForward(conversationID, requestID, modelCallID); err != nil {
		log.Printf(
			"forwarder summary sync after turn completion failed request_id=%s model_call_id=%s err=%v",
			strings.TrimSpace(requestID),
			strings.TrimSpace(modelCallID),
			err,
		)
	}
	return service.publishCheckpointWithCompletion(requestID, conversationID, &completion)
}

func (service *Service) finishSuccessfulTurnAfterCheckpoint(stream *ActiveStream, completion pendingTurnCompletion) error {
	if stream == nil {
		return nil
	}
	requestID := firstNonEmpty(strings.TrimSpace(completion.RequestID), strings.TrimSpace(stream.RequestID))
	usage := completion.Usage
	if err := service.broker.Publish(requestID, StreamEvent{
		Message: buildTurnEndedMessage(usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens, usage.CacheWriteTokens),
	}); err != nil {
		return err
	}
	if err := service.broker.Complete(requestID, "", ""); err != nil {
		return err
	}
	service.setTurnPhase(stream, TurnPhaseCompleted)
	service.recordModelCallFinal(stream, "succeeded")
	return nil
}

func (service *Service) finishFailedTurnAfterCheckpoint(stream *ActiveStream, terminal checkpointTerminalAction) error {
	if stream == nil {
		return nil
	}
	err := service.broker.FailEvent(stream.RequestID, StreamEvent{
		End:                   true,
		TerminalErrorCode:     terminal.ErrorCode,
		TerminalErrorMessage:  terminal.ErrorMessage,
		TerminalRetryable:     terminal.Retryable,
		TerminalHTTPStatus:    terminal.HTTPStatus,
		TerminalErrorCategory: terminal.ErrorCategory,
		TerminalModelCallID:   terminal.ModelCallID,
		TerminalRequestID:     firstNonEmpty(strings.TrimSpace(terminal.RequestID), strings.TrimSpace(stream.RequestID)),
	})
	service.setTurnPhase(stream, TurnPhaseFailed)
	return err
}

func (service *Service) failStreamIfNonTerminal(stream *ActiveStream, terminalCode string, cause error) error {
	if stream == nil || cause == nil {
		return nil
	}
	stream.mu.Lock()
	terminal := isTerminalStreamStatus(stream.Status)
	stream.mu.Unlock()
	if terminal {
		return nil
	}
	return service.failStream(stream, terminalCode, cause)
}

// publishCheckpoint 按当前内存会话镜像投影出 checkpoint，并广播给所有 RunSSE 订阅者。
func (service *Service) publishCheckpoint(requestID string, conversationID string) error {
	return service.publishCheckpointWithCompletion(requestID, conversationID, nil)
}

func (service *Service) publishCheckpointWithCompletion(requestID string, _ string, completion *pendingTurnCompletion) error {
	return service.publishCheckpointWithTerminalAction(requestID, successfulCheckpointTerminalAction(completion))
}

func (service *Service) publishCheckpointWithTerminalAction(requestID string, terminal checkpointTerminalAction) error {
	stream, ok := service.broker.Get(requestID)
	if !ok || stream == nil {
		return fmt.Errorf("request is not active: %s", requestID)
	}
	conversation, pendingExecs, pendingInteractions, err := service.snapshotCheckpointConversation(stream)
	if err != nil {
		return err
	}
	projection, err := service.projector.ProjectCheckpointProjection(conversation)
	if err != nil {
		return err
	}
	if projection == nil || projection.State == nil {
		return fmt.Errorf("checkpoint projection is empty")
	}
	projection.State.PendingToolCalls = buildPendingToolCalls(pendingExecs, pendingInteractions)
	service.rewriteCheckpointTokenDetailsForClient(stream, conversation, projection.State)
	return service.queueCheckpointProjectionWithTerminal(stream, projection, terminal)
}

func (service *Service) rewriteCheckpointTokenDetailsForClient(stream *ActiveStream, conversation *ConversationFile, state *agentv1.ConversationStateStructure) {
	if state == nil {
		return
	}
	if state.TokenDetails == nil {
		state.TokenDetails = &agentv1.ConversationTokenDetails{}
	}
	state.TokenDetails.MaxTokens = clampInt64ToUint32(service.checkpointDisplayMaxTokens(stream, conversation))
	compiled, hasCompiled := service.checkpointCompiledConversation(stream, conversation)
	state.TokenDetails.UsedTokens = clampInt64ToUint32(service.checkpointDisplayUsedTokens(conversation, state, compiled, hasCompiled))
	state.TokenDetails.Breakdown = estimateCheckpointPromptTokenBreakdown(compiled, hasCompiled, state.TokenDetails.UsedTokens, state.TokenDetails.MaxTokens)
}

func (service *Service) checkpointCompiledConversation(stream *ActiveStream, conversation *ConversationFile) (CompiledConversation, bool) {
	if service == nil || service.compiler == nil || conversation == nil {
		return CompiledConversation{}, false
	}
	_, modelName, latestUserText, mode := checkpointPromptContext(stream)
	compiled, err := service.compiler.Compile(conversation, mode, latestUserText, modelName)
	if err != nil {
		log.Printf("forwarder checkpoint token estimate failed request_id=%s conversation_id=%s err=%v", strings.TrimSpace(activeStreamRequestID(stream)), strings.TrimSpace(conversation.ConversationID), err)
		return CompiledConversation{}, false
	}
	return guardCompiledConversationForProvider(compiled), true
}

func (service *Service) checkpointDisplayMaxTokens(stream *ActiveStream, conversation *ConversationFile) int64 {
	_ = stream
	maxTokens := int64(conversationTokenDetailsMaxTokens(conversation))
	if maxTokens < 1 {
		return 1
	}
	return maxTokens
}

func (service *Service) checkpointDisplayUsedTokens(conversation *ConversationFile, state *agentv1.ConversationStateStructure, compiled CompiledConversation, hasCompiled bool) int64 {
	usedTokens := int64(0)
	if state != nil && state.TokenDetails != nil {
		usedTokens = int64(state.TokenDetails.GetUsedTokens())
	}
	if conversation != nil && int64(conversation.TokenDetailsUsedTokens) > usedTokens {
		usedTokens = int64(conversation.TokenDetailsUsedTokens)
	}
	if hasCompiled {
		if estimatedTokens := estimateCompiledPromptTokens(compiled); estimatedTokens > usedTokens {
			usedTokens = estimatedTokens
		}
	}
	return usedTokens
}

func checkpointPromptContext(stream *ActiveStream) (string, string, string, agentv1.AgentMode) {
	if stream == nil {
		return "", "", "", agentv1.AgentMode_AGENT_MODE_AGENT
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.ModelID, stream.ModelName, stream.LatestUserText, stream.Mode
}

func activeStreamRequestID(stream *ActiveStream) string {
	if stream == nil {
		return ""
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.RequestID
}

// flushAssistantText 把本轮累计的 assistant 文本一次性写回 history。
func (service *Service) flushAssistantText(stream *ActiveStream, conversationID string, turnSeq int64, requestID string, text string, reasoningContent string, reasoningSignature string, reasoningSignatureSource string, reasoningItemID string, reasoningStatus string, reasoningSummary json.RawMessage, allowReasoningOnly bool, origin modeladapter.ReasoningOrigin) error {
	if strings.TrimSpace(text) == "" && (!allowReasoningOnly || !hasReplayableReasoningPayload(reasoningContent, reasoningSignature, reasoningSignatureSource)) {
		return nil
	}
	modelCallID := ""
	if stream != nil {
		modelCallID = strings.TrimSpace(stream.CurrentModelCallID)
	}
	_, err := service.appendConversationEntries(stream, conversationID, []HistoryEntry{
		overlayHistoryReasoningOrigin(withHistoryModelCallID(newAssistantTextEntryWithProviderMetadata(turnSeq, requestID, text, reasoningContent, reasoningSignature, reasoningSignatureSource, reasoningItemID, reasoningStatus, reasoningSummary), modelCallID), origin),
	})
	return err
}

// flushFailedProviderOutput 在 provider 失败时落盘累计输出，复用 cancel/interrupted 的幂等键避免重复写入。
func (service *Service) flushFailedProviderOutput(stream *ActiveStream, conversationID string, turnSeq int64, requestID string, modelCallID string, providerPass int, text string, reasoningContent string, reasoningSignature string, reasoningSignatureSource string, reasoningItemID string, reasoningStatus string, reasoningSummary json.RawMessage, allowReasoningOnly bool, origin modeladapter.ReasoningOrigin) error {
	if strings.TrimSpace(text) == "" && (!allowReasoningOnly || !hasReplayableReasoningPayload(reasoningContent, reasoningSignature, reasoningSignatureSource)) {
		return nil
	}
	entry := overlayHistoryReasoningOrigin(withHistoryModelCallID(newAssistantTextEntryWithProviderMetadata(turnSeq, requestID, text, reasoningContent, reasoningSignature, reasoningSignatureSource, reasoningItemID, reasoningStatus, reasoningSummary), modelCallID), origin)
	entry.IdempotencyKey = interruptedProviderOutputIdempotencyKey(turnSeq, requestID, modelCallID, providerPass)
	_, err := service.appendConversationEntries(stream, conversationID, []HistoryEntry{entry})
	return err
}

// failStream 在 provider 或投影失败时把错误写入 history 并收口活动流。
func (service *Service) failStream(stream *ActiveStream, terminalCode string, cause error) error {
	if stream == nil {
		return nil
	}
	errorText := "unknown error"
	if cause != nil && strings.TrimSpace(cause.Error()) != "" {
		errorText = strings.TrimSpace(cause.Error())
	}
	resolvedTerminalCode := resolveTerminalCode(terminalCode, cause)
	metadataType := "failed"
	var providerErr providerTerminalError
	if errors.As(cause, &providerErr) || resolvedTerminalCode == "provider_error" || providerHTTPStatusFromError(cause) != "" {
		metadataType = "provider_error"
		stream.mu.Lock()
		applyProviderTerminalErrorStats(&stream.ProviderStreamStats, cause)
		terminalHTTPStatus := stream.ProviderStreamStats.HTTPStatus
		stream.mu.Unlock()
		errorText = safeProviderTerminalMessageWithHTTPStatus(cause, terminalHTTPStatus)
		if resolvedTerminalCode == "unknown" {
			resolvedTerminalCode = "provider_error"
		}
	}
	_, _ = service.appendConversationEntries(stream, stream.ConversationID, []HistoryEntry{
		newMetadataEntry(stream.TurnSeq, stream.RequestID, metadataType, map[string]any{
			"error": errorText,
		}),
	})
	terminalErr := service.failActiveStream(
		stream,
		stream.ConversationID,
		stream.RequestID,
		stream.CurrentModelCallID,
		resolvedTerminalCode,
		errorText,
	)
	stream.mu.Lock()
	providerTerminalRecorded := stream.ProviderTerminalRecorded
	businessOutcome := providerFailureBusinessOutcome(stream.ProviderStreamStats)
	stream.mu.Unlock()
	if providerTerminalRecorded {
		service.recordModelCallFinal(stream, businessOutcome)
	}
	return terminalErr
}

func resolveTerminalCode(fallback string, cause error) string {
	terminalCode := firstNonEmpty(strings.TrimSpace(fallback), "unknown")
	if cause == nil || terminalCode != "unknown" {
		return terminalCode
	}
	var coded interface{ TerminalCode() string }
	if errors.As(cause, &coded) && strings.TrimSpace(coded.TerminalCode()) != "" {
		return strings.TrimSpace(coded.TerminalCode())
	}
	return terminalCode
}

func (service *Service) failActiveStream(stream *ActiveStream, conversationID string, requestID string, modelCallID string, terminalCode string, terminalMessage string) error {
	if stream == nil {
		return nil
	}
	clearPendingProviderCompletion(stream)
	stream.mu.Lock()
	cancel := stream.ProviderCancel
	stream.ProviderActive = false
	stream.ProviderCancel = nil
	stream.PendingProviderAction = providerActionNone
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if err := service.syncSummaryCarryForward(conversationID, requestID, modelCallID); err != nil {
		log.Printf(
			"forwarder summary sync before failed terminal skipped request_id=%s model_call_id=%s err=%v",
			strings.TrimSpace(requestID),
			strings.TrimSpace(modelCallID),
			err,
		)
	}
	terminal := providerFailedCheckpointTerminal(stream, terminalCode, terminalMessage, requestID, modelCallID)
	if err := service.publishCheckpointWithTerminalAction(requestID, terminal); err != nil {
		log.Printf("forwarder checkpoint queue before failed terminal skipped request_id=%s err=%v", strings.TrimSpace(requestID), err)
		return service.finishFailedTurnAfterCheckpoint(stream, terminal)
	}
	return nil
}

func providerFailedCheckpointTerminal(stream *ActiveStream, terminalCode string, terminalMessage string, requestID string, modelCallID string) checkpointTerminalAction {
	meta := checkpointTerminalAction{
		RequestID:   strings.TrimSpace(requestID),
		ModelCallID: strings.TrimSpace(modelCallID),
	}
	if stream != nil {
		stream.mu.Lock()
		stats := stream.ProviderStreamStats
		stream.mu.Unlock()
		if strings.TrimSpace(meta.RequestID) == "" {
			meta.RequestID = strings.TrimSpace(stream.RequestID)
		}
		if strings.TrimSpace(meta.ModelCallID) == "" {
			meta.ModelCallID = strings.TrimSpace(stream.CurrentModelCallID)
		}
		meta.HTTPStatus = strings.TrimSpace(stats.HTTPStatus)
		meta.ErrorCategory = strings.TrimSpace(stats.ErrorCategory)
		if strings.EqualFold(strings.TrimSpace(terminalCode), "provider_error") || strings.EqualFold(strings.TrimSpace(terminalCode), compactionOverflowTerminalCode) {
			retryable := false
			meta.Retryable = &retryable
		}
	}
	return failedCheckpointTerminalActionWithMeta(terminalCode, terminalMessage, meta)
}

// buildRunEntries 构造一次 run intent 需要写入 history 的首批 entry。
func buildRunEntries(intent InboundIntent, effectiveMode agentv1.AgentMode, turnSeq int64) ([]HistoryEntry, error) {
	entries := make([]HistoryEntry, 0, 4)
	if intent.RequestContext != nil {
		normalized := normalizeRequestContextForStorageMode(intent.RequestContext, turnSeq == 1)
		if normalized != nil {
			payload, err := protojson.Marshal(normalized)
			if err != nil {
				return nil, err
			}
			entries = append(entries, HistoryEntry{
				TurnSeq:   turnSeq,
				RequestID: intent.RequestID,
				Role:      "user",
				Kind:      "request_context",
				Payload:   payload,
			})
		}
	}
	if intent.UserMessage != nil {
		normalized := normalizeUserMessageForStorage(intent.UserMessage)
		payload, err := protojson.Marshal(normalized)
		if err != nil {
			return nil, err
		}
		entries = append(entries, HistoryEntry{
			TurnSeq:   turnSeq,
			RequestID: intent.RequestID,
			Role:      "user",
			Kind:      "user_message",
			Payload:   payload,
		})
		if commandMessage, ok := promptengine.BuildSelectedCursorCommandsReplayMessage(normalized); ok {
			entries = append(entries, newPromptContextEntry(turnSeq, intent.RequestID, newPromptContextMessage(
				promptContextSourceSelectedCursorCommands,
				modeladapter.Message{Role: commandMessage.Role, Content: commandMessage.Content},
				true,
			)))
		}
	}
	modeEntry, err := newModeMetadataEntry(turnSeq, intent.RequestID, effectiveMode, intent.HasExplicitMode, intent.ModeSource)
	if err != nil {
		return nil, err
	}
	entries = append(entries,
		modeEntry,
		newMetadataEntry(turnSeq, intent.RequestID, "run_request", buildRunRequestMetadata(intent)),
	)
	if intent.HasExplicitMode {
		entries = append(entries, newModeChangePromptContextEntry(turnSeq, intent.RequestID, effectiveMode))
	}
	return entries, nil
}

func buildRunRequestMetadata(intent InboundIntent) map[string]any {
	return map[string]any{
		"model_id":   intent.ModelID,
		"model_name": intent.ModelName,
		"prewarm":    intent.Prewarm,
	}
}

func newModeMetadataEntry(turnSeq int64, requestID string, mode agentv1.AgentMode, explicit bool, source ModeSource) (HistoryEntry, error) {
	modeAliasValue, err := modeAlias(mode)
	if err != nil {
		return HistoryEntry{}, err
	}
	payload := map[string]any{
		"mode": modeAliasValue,
	}
	if explicit {
		payload["explicit"] = true
	}
	if strings.TrimSpace(string(source)) != "" {
		payload["source"] = strings.TrimSpace(string(source))
	}
	return newMetadataEntry(turnSeq, requestID, "mode", payload), nil
}

func newModeChangePromptContextEntry(turnSeq int64, requestID string, mode agentv1.AgentMode) HistoryEntry {
	modeAliasValue, err := modeAlias(mode)
	if err != nil {
		modeAliasValue = "agent"
	}
	return newPromptContextEntry(turnSeq, requestID, newPromptContextMessage(
		"mode_change",
		modeladapter.Message{
			Role:    "user",
			Content: wrapSystemReminder(fmt.Sprintf("At this point, the active mode changed to %s; follow later mode reminders if present.", modeAliasValue)),
		},
		true,
	))
}

func withHistoryModelCallID(entry HistoryEntry, modelCallID string) HistoryEntry {
	entry.ModelCallID = strings.TrimSpace(modelCallID)
	return entry
}

func overlayHistoryReasoningOrigin(entry HistoryEntry, origin modeladapter.ReasoningOrigin) HistoryEntry {
	if origin.IsZero() || len(entry.Payload) == 0 {
		return entry
	}
	switch strings.TrimSpace(entry.Kind) {
	case "assistant_text":
		var payload assistantTextPayload
		if err := json.Unmarshal(entry.Payload, &payload); err != nil {
			return entry
		}
		payload.ReasoningOrigin = origin
		encoded, err := json.Marshal(payload)
		if err != nil {
			return entry
		}
		entry.Payload = encoded
	case "tool_call":
		var payload toolCallEntryPayload
		if err := json.Unmarshal(entry.Payload, &payload); err != nil {
			return entry
		}
		payload.ReasoningOrigin = origin
		encoded, err := json.Marshal(payload)
		if err != nil {
			return entry
		}
		entry.Payload = encoded
	case "tool_result":
		var payload toolResultEntryPayload
		if err := json.Unmarshal(entry.Payload, &payload); err != nil {
			return entry
		}
		payload.ReasoningOrigin = origin
		encoded, err := json.Marshal(payload)
		if err != nil {
			return entry
		}
		entry.Payload = encoded
	}
	return entry
}

func activeStreamReasoningOrigin(stream *ActiveStream) modeladapter.ReasoningOrigin {
	if stream == nil {
		return modeladapter.ReasoningOrigin{}
	}
	return stream.ProviderAccumulatedReasoningOrigin
}

// newAssistantTextEntry 构造 assistant 文本 entry。
func newAssistantTextEntry(turnSeq int64, requestID string, text string, reasoningContent string, reasoningSignature string) HistoryEntry {
	return newAssistantTextEntryWithProviderMetadata(turnSeq, requestID, text, reasoningContent, reasoningSignature, "", "", "", nil)
}

func newAssistantTextEntryWithProviderMetadata(turnSeq int64, requestID string, text string, reasoningContent string, reasoningSignature string, reasoningSignatureSource string, reasoningItemID string, reasoningStatus string, reasoningSummary json.RawMessage) HistoryEntry {
	return HistoryEntry{
		TurnSeq:   turnSeq,
		RequestID: strings.TrimSpace(requestID),
		Role:      "assistant",
		Kind:      "assistant_text",
		Payload:   newAssistantTextPayload(text, reasoningContent, reasoningSignature, reasoningSignatureSource, reasoningItemID, reasoningStatus, reasoningSummary),
	}
}

func newAssistantTextPayload(text string, reasoningContent string, reasoningSignature string, reasoningSignatureSource string, reasoningItemID string, reasoningStatus string, reasoningSummary json.RawMessage) json.RawMessage {
	payload, _ := json.Marshal(assistantTextPayload{
		Text:                     text,
		ReasoningContent:         reasoningContent,
		ReasoningSignature:       strings.TrimSpace(reasoningSignature),
		ReasoningSignatureSource: strings.TrimSpace(reasoningSignatureSource),
		ReasoningItemID:          strings.TrimSpace(reasoningItemID),
		ReasoningStatus:          strings.TrimSpace(reasoningStatus),
		ReasoningSummary:         append(json.RawMessage(nil), reasoningSummary...),
	})
	return payload
}

// newToolCallEntry 构造 tool_call entry。
func newToolCallEntry(turnSeq int64, requestID string, toolCallID string, toolName string, reasoningContent string, reasoningSignature string, toolCall json.RawMessage) HistoryEntry {
	return newToolCallEntryWithProviderMetadata(turnSeq, requestID, toolCallID, toolName, reasoningContent, reasoningSignature, "", "", "", nil, "", "", "", toolCall)
}

func newToolCallEntryWithProviderMetadata(turnSeq int64, requestID string, toolCallID string, toolName string, reasoningContent string, reasoningSignature string, reasoningSignatureSource string, reasoningItemID string, reasoningStatus string, reasoningSummary json.RawMessage, providerItemID string, providerCallID string, providerStatus string, toolCall json.RawMessage) HistoryEntry {
	payload, _ := json.Marshal(toolCallEntryPayload{
		ToolCallID:               strings.TrimSpace(toolCallID),
		ToolName:                 strings.TrimSpace(toolName),
		ReasoningContent:         reasoningContent,
		ReasoningSignature:       strings.TrimSpace(reasoningSignature),
		ReasoningSignatureSource: strings.TrimSpace(reasoningSignatureSource),
		ReasoningItemID:          strings.TrimSpace(reasoningItemID),
		ReasoningStatus:          strings.TrimSpace(reasoningStatus),
		ReasoningSummary:         append(json.RawMessage(nil), reasoningSummary...),
		ProviderItemID:           strings.TrimSpace(providerItemID),
		ProviderCallID:           strings.TrimSpace(providerCallID),
		ProviderStatus:           strings.TrimSpace(providerStatus),
		ToolCall:                 append(json.RawMessage(nil), toolCall...),
	})
	return HistoryEntry{
		TurnSeq:    turnSeq,
		RequestID:  strings.TrimSpace(requestID),
		Role:       "assistant",
		Kind:       "tool_call",
		ToolCallID: strings.TrimSpace(toolCallID),
		Payload:    payload,
	}
}

// newToolResultEntry 构造 tool_result entry。
func newToolResultEntry(turnSeq int64, requestID string, toolCallID string, toolName string, arguments string, resultText string, reasoningContent string, toolCall json.RawMessage) HistoryEntry {
	payload, _ := json.Marshal(toolResultEntryPayload{
		ToolCallID:       strings.TrimSpace(toolCallID),
		ToolName:         strings.TrimSpace(toolName),
		Arguments:        strings.TrimSpace(arguments),
		ResultText:       strings.TrimSpace(resultText),
		ReasoningContent: strings.TrimSpace(reasoningContent),
		ToolCall:         append(json.RawMessage(nil), toolCall...),
	})
	return HistoryEntry{
		TurnSeq:    turnSeq,
		RequestID:  strings.TrimSpace(requestID),
		Role:       "tool",
		Kind:       "tool_result",
		ToolCallID: strings.TrimSpace(toolCallID),
		Payload:    payload,
	}
}

// newMetadataEntry 构造 metadata entry。
func newMetadataEntry(turnSeq int64, requestID string, eventType string, values map[string]any) HistoryEntry {
	payload, _ := json.Marshal(metadataPayload{
		Type:  strings.TrimSpace(eventType),
		Value: values,
	})
	return HistoryEntry{
		TurnSeq:   turnSeq,
		RequestID: strings.TrimSpace(requestID),
		Role:      "system",
		Kind:      "metadata",
		Payload:   payload,
	}
}

// extractUserMessage 从 legacy run_request 中提取用户消息。
func extractUserMessage(message *agentv1.AgentClientMessage) *agentv1.UserMessage {
	if message == nil || message.GetRunRequest() == nil || message.GetRunRequest().GetAction() == nil {
		return nil
	}
	switch item := message.GetRunRequest().GetAction().GetAction().(type) {
	case *agentv1.ConversationAction_UserMessageAction:
		return item.UserMessageAction.GetUserMessage()
	case *agentv1.ConversationAction_StartPlanAction:
		return item.StartPlanAction.GetUserMessage()
	default:
		return nil
	}
}

// extractRequestContext 从 legacy 请求中提取 request_context。
func extractRequestContext(message *agentv1.AgentClientMessage) *agentv1.RequestContext {
	if message == nil || message.GetRunRequest() == nil || message.GetRunRequest().GetAction() == nil {
		return nil
	}
	switch item := message.GetRunRequest().GetAction().GetAction().(type) {
	case *agentv1.ConversationAction_UserMessageAction:
		return item.UserMessageAction.GetRequestContext()
	case *agentv1.ConversationAction_ResumeAction:
		return item.ResumeAction.GetRequestContext()
	case *agentv1.ConversationAction_StartPlanAction:
		return item.StartPlanAction.GetRequestContext()
	case *agentv1.ConversationAction_ExecutePlanAction:
		return item.ExecutePlanAction.GetRequestContext()
	default:
		return nil
	}
}

func (service *Service) shouldIgnoreEmptyResumeRunRequest(requestID string, runRequest *agentv1.AgentRunRequest, userMessage *agentv1.UserMessage, requestContext *agentv1.RequestContext) bool {
	if runRequest == nil || !conversationActionIsResume(runRequest.GetAction()) {
		return false
	}
	if userMessage != nil || requestContextHasPayload(requestContext) {
		return false
	}
	state := runRequest.GetConversationState()
	if state != nil && len(state.GetPendingToolCalls()) > 0 {
		return false
	}
	conversationID := strings.TrimSpace(runRequest.GetConversationId())
	if conversationID == "" || service.hasActiveConversationStream(conversationID, requestID) {
		return false
	}
	conversation, err := service.loadConversationForResumeGuard(conversationID)
	if err != nil || conversation == nil {
		return false
	}
	return emptyResumeCanBeIgnoredForConversation(conversation)
}

func requestContextHasPayload(requestContext *agentv1.RequestContext) bool {
	return requestContext != nil && proto.Size(requestContext) > 0
}

func (service *Service) loadConversationForResumeGuard(conversationID string) (*ConversationFile, error) {
	if service == nil || service.store == nil {
		return nil, nil
	}
	conversationID = strings.TrimSpace(conversationID)
	if conversationID == "" {
		return nil, nil
	}
	return service.store.LoadConversation(conversationID)
}

func (service *Service) hasActiveConversationStream(conversationID string, requestID string) bool {
	conversationID = strings.TrimSpace(conversationID)
	if service == nil || service.broker == nil || conversationID == "" {
		return false
	}
	if len(service.broker.OtherConversationRequestIDs(conversationID, requestID)) > 0 {
		return true
	}
	stream, ok := service.broker.Get(requestID)
	if !ok || stream == nil {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if strings.TrimSpace(stream.ConversationID) != conversationID {
		return false
	}
	if isTerminalStreamStatus(stream.Status) {
		return false
	}
	switch stream.Phase {
	case TurnPhaseCanceled, TurnPhaseCompleted, TurnPhaseFailed:
		return false
	default:
		return true
	}
}

func emptyResumeCanBeIgnoredForConversation(conversation *ConversationFile) bool {
	if conversation == nil {
		return false
	}
	status := strings.TrimSpace(conversation.CurrentLoopStatus)
	currentRequestID := strings.TrimSpace(conversation.CurrentRequestID)
	if status == "" {
		return currentRequestID == ""
	}
	switch status {
	case "completed", "idle":
		return true
	default:
		return false
	}
}

func extractConversationActionUserMessage(action *agentv1.ConversationAction) *agentv1.UserMessage {
	if action == nil {
		return nil
	}
	switch item := action.GetAction().(type) {
	case *agentv1.ConversationAction_UserMessageAction:
		return item.UserMessageAction.GetUserMessage()
	case *agentv1.ConversationAction_StartPlanAction:
		return item.StartPlanAction.GetUserMessage()
	default:
		return nil
	}
}

func extractConversationActionRequestContext(action *agentv1.ConversationAction) *agentv1.RequestContext {
	if action == nil {
		return nil
	}
	switch item := action.GetAction().(type) {
	case *agentv1.ConversationAction_UserMessageAction:
		return item.UserMessageAction.GetRequestContext()
	case *agentv1.ConversationAction_ResumeAction:
		return item.ResumeAction.GetRequestContext()
	case *agentv1.ConversationAction_StartPlanAction:
		return item.StartPlanAction.GetRequestContext()
	case *agentv1.ConversationAction_ExecutePlanAction:
		return item.ExecutePlanAction.GetRequestContext()
	default:
		return nil
	}
}

func conversationActionIsResume(action *agentv1.ConversationAction) bool {
	if action == nil {
		return false
	}
	_, ok := action.GetAction().(*agentv1.ConversationAction_ResumeAction)
	return ok
}

func inboundConversationAction(message *agentv1.AgentClientMessage) *agentv1.ConversationAction {
	if message == nil {
		return nil
	}
	if action := message.GetConversationAction(); action != nil {
		return action
	}
	if runRequest := message.GetRunRequest(); runRequest != nil {
		return runRequest.GetAction()
	}
	return nil
}

func conversationActionIsSummarize(action *agentv1.ConversationAction) bool {
	if action == nil {
		return false
	}
	_, ok := action.GetAction().(*agentv1.ConversationAction_SummarizeAction)
	return ok
}

func resolveInboundManualCompaction(message *agentv1.AgentClientMessage, userMessage *agentv1.UserMessage) manualCompactionDirective {
	instruction, requested := parseManualCompactionRequest(userMessage)
	if conversationActionIsSummarize(inboundConversationAction(message)) {
		requested = true
	}
	return manualCompactionDirective{
		Requested:   requested,
		Instruction: instruction,
	}
}

func conversationActionStartsRun(action *agentv1.ConversationAction) bool {
	if action == nil {
		return false
	}
	switch action.GetAction().(type) {
	case *agentv1.ConversationAction_UserMessageAction,
		*agentv1.ConversationAction_ResumeAction,
		*agentv1.ConversationAction_SummarizeAction,
		*agentv1.ConversationAction_StartPlanAction,
		*agentv1.ConversationAction_ExecutePlanAction:
		return true
	default:
		return false
	}
}

// extractRunMode 推导本轮应使用的 mode。
func extractRunMode(message *agentv1.AgentClientMessage) (agentv1.AgentMode, ModeSource, bool, error) {
	if userMessage := extractUserMessage(message); userMessage != nil && userMessage.GetMode() != agentv1.AgentMode_AGENT_MODE_UNSPECIFIED {
		return resolveExplicitMode(userMessage.GetMode(), ModeSourceUserMessage)
	}
	if message != nil && message.GetRunRequest() != nil && message.GetRunRequest().GetAction() != nil {
		if item, ok := message.GetRunRequest().GetAction().GetAction().(*agentv1.ConversationAction_ExecutePlanAction); ok && item.ExecutePlanAction != nil {
			if mode := item.ExecutePlanAction.GetExecutionMode(); mode != agentv1.AgentMode_AGENT_MODE_UNSPECIFIED {
				return resolveExplicitMode(mode, ModeSourceExecutePlanAction)
			}
		}
	}
	if message != nil && message.GetRunRequest() != nil && message.GetRunRequest().GetConversationState() != nil {
		if mode := message.GetRunRequest().GetConversationState().GetMode(); mode != agentv1.AgentMode_AGENT_MODE_UNSPECIFIED {
			return resolveExplicitMode(mode, ModeSourceConversationState)
		}
	}
	return agentv1.AgentMode_AGENT_MODE_AGENT, ModeSourceUnknown, false, nil
}

func extractPrewarmMode(request *agentv1.PrewarmRequest) (agentv1.AgentMode, ModeSource, bool, error) {
	if request == nil || request.GetConversationState() == nil {
		return agentv1.AgentMode_AGENT_MODE_AGENT, ModeSourceUnknown, false, nil
	}
	mode := request.GetConversationState().GetMode()
	if mode == agentv1.AgentMode_AGENT_MODE_UNSPECIFIED {
		return agentv1.AgentMode_AGENT_MODE_AGENT, ModeSourceUnknown, false, nil
	}
	return resolveExplicitMode(mode, ModeSourceConversationState)
}

func extractConversationActionMode(action *agentv1.ConversationAction) (agentv1.AgentMode, ModeSource, bool, error) {
	if userMessage := extractConversationActionUserMessage(action); userMessage != nil && userMessage.GetMode() != agentv1.AgentMode_AGENT_MODE_UNSPECIFIED {
		return resolveExplicitMode(userMessage.GetMode(), ModeSourceUserMessage)
	}
	if action == nil {
		return agentv1.AgentMode_AGENT_MODE_AGENT, ModeSourceUnknown, false, nil
	}
	switch item := action.GetAction().(type) {
	case *agentv1.ConversationAction_ExecutePlanAction:
		if item.ExecutePlanAction != nil && item.ExecutePlanAction.GetExecutionMode() != agentv1.AgentMode_AGENT_MODE_UNSPECIFIED {
			return resolveExplicitMode(item.ExecutePlanAction.GetExecutionMode(), ModeSourceExecutePlanAction)
		}
	}
	return agentv1.AgentMode_AGENT_MODE_AGENT, ModeSourceUnknown, false, nil
}

// extractRequestedModelID 提取本轮显式请求的模型 ID。
func extractRequestedModelID(message *agentv1.AgentClientMessage) string {
	if message == nil {
		return ""
	}
	if runRequest := message.GetRunRequest(); runRequest != nil {
		return firstNonEmpty(extractRequestedModelIDFromRequestedModel(runRequest.GetRequestedModel()), runRequest.GetModelDetails().GetModelId())
	}
	if prewarm := message.GetPrewarmRequest(); prewarm != nil {
		return firstNonEmpty(extractRequestedModelIDFromRequestedModel(prewarm.GetRequestedModel()), prewarm.GetModelDetails().GetModelId())
	}
	return ""
}

func extractRequestedModelIDFromRequestedModel(model *agentv1.RequestedModel) string {
	if model == nil {
		return ""
	}
	if protocol.IsLegacyVariantStringRepresentation(model) {
		modelID, _ := splitRuntimeThinkingEffortVariantString(model.GetModelId())
		return modelID
	}
	return strings.TrimSpace(model.GetModelId())
}

func extractRuntimeThinkingEffort(message *agentv1.AgentClientMessage) string {
	if message == nil {
		return ""
	}
	if runRequest := message.GetRunRequest(); runRequest != nil {
		return extractRuntimeThinkingEffortFromRequestedModel(runRequest.GetRequestedModel())
	}
	if prewarm := message.GetPrewarmRequest(); prewarm != nil {
		return extractRuntimeThinkingEffortFromRequestedModel(prewarm.GetRequestedModel())
	}
	return ""
}

func extractRuntimeThinkingEffortFromRequestedModel(model *agentv1.RequestedModel) string {
	if model == nil {
		return ""
	}
	for _, parameter := range model.GetParameters() {
		if parameter == nil || !isRuntimeThinkingEffortParameterID(parameter.GetId()) {
			continue
		}
		if effort := normalizeRuntimeThinkingEffort(parameter.GetValue()); effort != "" {
			return effort
		}
	}
	if protocol.IsLegacyVariantStringRepresentation(model) {
		if _, effort := splitRuntimeThinkingEffortVariantString(model.GetModelId()); effort != "" {
			return effort
		}
		return normalizeRuntimeThinkingEffort(model.GetModelId())
	}
	return ""
}

func isRuntimeThinkingEffortParameterID(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case runtimeThinkingEffortParameterID,
		"reasoning",
		"reasoning_effort",
		"thinking_intensity",
		"anthropic_thinking_effort",
		"openai_reasoning_effort":
		return true
	default:
		return false
	}
}

func normalizeRuntimeThinkingEffort(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "disabled", "low", "medium", "high", "xhigh", "max":
		return strings.ToLower(strings.TrimSpace(raw))
	case "disable", "off", "none", "false", "no", "0":
		return "disabled"
	case "very_high", "very-high", "veryhigh", "x-high", "extra_high", "extra-high", "extrahigh":
		return "xhigh"
	case "maximum":
		return "max"
	default:
		return ""
	}
}

func splitRuntimeThinkingEffortVariantString(raw string) (string, string) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return "", ""
	}
	if effort := normalizeRuntimeThinkingEffort(text); effort != "" {
		return "", effort
	}
	index := strings.LastIndex(text, ":")
	if index <= 0 || index >= len(text)-1 {
		return "", ""
	}
	modelID := strings.TrimSpace(text[:index])
	effort := normalizeRuntimeThinkingEffort(text[index+1:])
	if modelID == "" || effort == "" {
		return "", ""
	}
	return modelID, effort
}

func (service *Service) resolveRequestedModelName(message *agentv1.AgentClientMessage, modelID string) string {
	if message != nil {
		if runRequest := message.GetRunRequest(); runRequest != nil {
			if name := firstNonEmpty(
				runRequest.GetModelDetails().GetDisplayName(),
				runRequest.GetModelDetails().GetDisplayModelId(),
			); name != "" {
				return name
			}
		}
		if prewarm := message.GetPrewarmRequest(); prewarm != nil {
			if name := firstNonEmpty(
				prewarm.GetModelDetails().GetDisplayName(),
				prewarm.GetModelDetails().GetDisplayModelId(),
			); name != "" {
				return name
			}
		}
	}
	if service != nil && service.resolver != nil {
		channel, err := service.resolver.SelectChannelForModel(context.Background(), strings.TrimSpace(modelID))
		if err == nil && channel != nil {
			if name := firstNonEmpty(channel.Name, channel.Model); name != "" {
				return name
			}
		}
	}
	return strings.TrimSpace(modelID)
}

func (service *Service) resolveContextWindowTokens(modelID string) uint32 {
	if service == nil || service.resolver == nil {
		return projectedConversationMaxTokens
	}
	channel, err := service.resolver.SelectChannelForModel(context.Background(), strings.TrimSpace(modelID))
	if err != nil || channel == nil || channel.ContextWindowTokens <= 0 {
		return projectedConversationMaxTokens
	}
	return clampInt64ToUint32(int64(channel.ContextWindowTokens))
}

// resolveProviderConnectTimeoutSeconds 取当前模型渠道计划的建连超时，用于推导请求体预算。
func (service *Service) resolveProviderConnectTimeoutSeconds(modelID string) int64 {
	if service != nil && service.resolver != nil {
		if planResolver, ok := service.resolver.(modeladapter.ChannelPlanResolver); ok {
			plan, err := planResolver.SelectChannelPlanForModel(context.Background(), strings.TrimSpace(modelID))
			if err == nil && plan != nil && plan.ConnectTimeoutSeconds > 0 {
				return int64(plan.ConnectTimeoutSeconds)
			}
		}
	}
	return providerRequestDefaultConnectTimeoutSeconds
}

// applyProviderImageRetention 按渠道建连超时推导字节预算，必要时裁剪自动补入的历史图片。
func (service *Service) applyProviderImageRetention(compiled CompiledConversation, modelID string, currentTurnSeq int64) (CompiledConversation, string) {
	budgetBytes := providerRequestByteBudget(service.resolveProviderConnectTimeoutSeconds(modelID))
	if budgetBytes <= 0 {
		return compiled, ""
	}
	var retention providerImageRetention
	compiled.Messages, retention = applyProviderImageBudget(compiled.Messages, compiled.Tools, budgetBytes, currentTurnSeq)
	return compiled, retention.Summary()
}

func (service *Service) syncConversationContextWindowTokens(stream *ActiveStream, conversationID string, conversation *ConversationFile) (*ConversationFile, error) {
	if stream == nil || conversation == nil {
		return conversation, nil
	}
	stream.mu.Lock()
	modelID := stream.ModelID
	stream.mu.Unlock()
	target := service.resolveContextWindowTokens(modelID)
	if target == 0 || conversation.TokenDetailsMaxTokens == target {
		return conversation, nil
	}
	return service.updateConversationMetaAndCheckpoint(stream, conversationID, func(item *ConversationFile) error {
		if item == nil {
			return nil
		}
		item.TokenDetailsMaxTokens = target
		return nil
	})
}

// userMessageText 返回用户消息中的纯文本。
func userMessageText(message *agentv1.UserMessage) string {
	if message == nil {
		return ""
	}
	return strings.TrimSpace(message.GetText())
}

func currentProviderPass(stream *ActiveStream) int {
	if stream == nil {
		return 0
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.ProviderPassCount
}

func currentStreamMode(stream *ActiveStream) agentv1.AgentMode {
	if stream == nil {
		return agentv1.AgentMode_AGENT_MODE_AGENT
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if normalized, err := validateSupportedActiveMode(stream.Mode); err == nil {
		return normalized
	}
	return stream.Mode
}

// selectPendingExec 按 exec_id 或 message_id 在当前代次挂起执行桥中查找。
func selectPendingExec(execID string, messageID uint32, stream *ActiveStream) (runtimecore.PendingExec, bool) {
	if stream == nil {
		return runtimecore.PendingExec{}, false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	normalizedID := strings.TrimSpace(execID)
	if normalizedID != "" {
		item, ok := stream.PendingExecs[normalizedID]
		if !ok || !pendingExecIsCurrentLocked(stream, normalizedID) {
			return runtimecore.PendingExec{}, false
		}
		return item, true
	}
	if messageID != 0 {
		// 只有 message_id 的回执无法携带代次；若旧代仍保留同编号记录或该编号已回收为墓碑，
		// 不能把它匹配到新代复用的同编号 pending，否则旧回执会误命中新轮工具。
		if stream.RetiredPendingExecTombstones.contains(pendingExecMessageTombstoneKey(messageID)) {
			return runtimecore.PendingExec{}, false
		}
		for key, item := range stream.PendingExecs {
			if item.MessageID != messageID {
				continue
			}
			if !pendingExecIsCurrentLocked(stream, key) {
				return runtimecore.PendingExec{}, false
			}
		}
		for key, item := range stream.PendingExecs {
			if pendingExecIsCurrentLocked(stream, key) && item.MessageID == messageID {
				return item, true
			}
		}
	}
	return runtimecore.PendingExec{}, false
}

func selectPendingInteraction(message *agentv1.InteractionResponse, stream *ActiveStream) (runtimecore.PendingInteraction, bool) {
	if stream == nil || message == nil {
		return runtimecore.PendingInteraction{}, false
	}
	interactionID := fmt.Sprintf("%d", message.GetId())
	stream.mu.Lock()
	defer stream.mu.Unlock()
	item, ok := stream.PendingInteractions[interactionID]
	if !ok || !pendingInteractionIsCurrentLocked(stream, interactionID) {
		return runtimecore.PendingInteraction{}, false
	}
	return item, true
}

// selectPendingExecByControl 根据控制消息的桥消息 ID 查找挂起执行桥。
func selectPendingExecByControl(message *agentv1.ExecClientControlMessage, stream *ActiveStream) (runtimecore.PendingExec, bool) {
	messageID, ok := execControlMessageID(message)
	if !ok {
		return runtimecore.PendingExec{}, false
	}
	return selectPendingExec("", messageID, stream)
}

func execControlMessageID(message *agentv1.ExecClientControlMessage) (uint32, bool) {
	if message == nil {
		return 0, false
	}
	switch item := message.GetMessage().(type) {
	case *agentv1.ExecClientControlMessage_StreamClose:
		return item.StreamClose.GetId(), true
	case *agentv1.ExecClientControlMessage_Throw:
		return item.Throw.GetId(), true
	case *agentv1.ExecClientControlMessage_Heartbeat:
		return item.Heartbeat.GetId(), true
	default:
		return 0, false
	}
}

func shouldIgnoreMissingExecResult(message *agentv1.ExecClientMessage, stream *ActiveStream) bool {
	if message == nil {
		return false
	}
	return recentlyCompletedExecExists(stream, message.GetId())
}

func shouldIgnoreMissingExecControl(message *agentv1.ExecClientControlMessage, stream *ActiveStream) bool {
	if shouldIgnoreStaleExecControl(message) {
		return true
	}
	messageID, ok := execControlMessageID(message)
	if !ok {
		return false
	}
	return recentlyCompletedExecExists(stream, messageID)
}

func shouldIgnoreStaleExecControl(message *agentv1.ExecClientControlMessage) bool {
	if message == nil {
		return false
	}
	switch message.GetMessage().(type) {
	case *agentv1.ExecClientControlMessage_Heartbeat, *agentv1.ExecClientControlMessage_StreamClose:
		// Reconnecting Cursor clients may keep sending transport-level exec
		// heartbeats / close acks after the original in-memory pending state is gone.
		// Treat these as idempotent noise instead of surfacing protocol 400s.
		return true
	default:
		return false
	}
}

type pendingAssistantMessage struct {
	ID      string                    `json:"id,omitempty"`
	Role    string                    `json:"role,omitempty"`
	Content []pendingAssistantContent `json:"content,omitempty"`
}

type pendingAssistantContent struct {
	Type       string          `json:"type,omitempty"`
	Text       string          `json:"text,omitempty"`
	Signature  string          `json:"signature,omitempty"`
	ToolCallID string          `json:"toolCallId,omitempty"`
	ToolName   string          `json:"toolName,omitempty"`
	Args       json.RawMessage `json:"args,omitempty"`
}

type pendingToolCallReplay struct {
	OpenedAt time.Time
	SortKey  string
	Raw      string
}

func buildPendingToolCalls(pendingExecs []runtimecore.PendingExec, pendingInteractions []runtimecore.PendingInteraction) []string {
	if len(pendingExecs) == 0 && len(pendingInteractions) == 0 {
		return nil
	}

	items := make([]pendingToolCallReplay, 0, len(pendingExecs)+len(pendingInteractions))
	for _, pending := range pendingExecs {
		raw, ok := encodePendingExecAsAssistantOutput(pending)
		if !ok {
			continue
		}
		items = append(items, pendingToolCallReplay{
			OpenedAt: pending.OpenedAt,
			SortKey:  fmt.Sprintf("exec-%020d", pending.MessageID),
			Raw:      raw,
		})
	}
	for _, pending := range pendingInteractions {
		raw, ok := encodePendingInteractionAsAssistantOutput(pending)
		if !ok {
			continue
		}
		items = append(items, pendingToolCallReplay{
			OpenedAt: pending.OpenedAt,
			SortKey:  "interaction-" + strings.TrimSpace(pending.InteractionID),
			Raw:      raw,
		})
	}
	if len(items) == 0 {
		return nil
	}

	sort.SliceStable(items, func(i, j int) bool {
		left := items[i]
		right := items[j]
		switch {
		case left.OpenedAt.Equal(right.OpenedAt):
			return left.SortKey < right.SortKey
		case left.OpenedAt.IsZero():
			return false
		case right.OpenedAt.IsZero():
			return true
		default:
			return left.OpenedAt.Before(right.OpenedAt)
		}
	})

	encoded := make([]string, 0, len(items))
	for _, item := range items {
		encoded = append(encoded, item.Raw)
	}
	return encoded
}

func encodePendingExecAsAssistantOutput(pending runtimecore.PendingExec) (string, bool) {
	toolCallID := strings.TrimSpace(pending.ToolCallID)
	toolName, argsJSON, ok := pendingAssistantToolShape(pending)
	if toolCallID == "" || !ok || strings.TrimSpace(toolName) == "" {
		return "", false
	}

	payload, err := json.Marshal(pendingAssistantMessage{
		ID:      "1",
		Role:    "assistant",
		Content: buildPendingAssistantContents(pending.ReasoningContent, pending.ReasoningSignature, toolCallID, toolName, argsJSON),
	})
	if err != nil {
		return "", false
	}
	return string(payload), true
}

func encodePendingInteractionAsAssistantOutput(pending runtimecore.PendingInteraction) (string, bool) {
	toolCallID := strings.TrimSpace(pending.ToolCallID)
	toolName := strings.TrimSpace(deriveToolNameFromPendingInteraction(pending))
	if toolCallID == "" || toolName == "" {
		return "", false
	}
	payload, err := json.Marshal(pendingAssistantMessage{
		ID:      "1",
		Role:    "assistant",
		Content: buildPendingAssistantContents(pending.ReasoningContent, pending.ReasoningSignature, toolCallID, toolName, pending.ArgsJSON),
	})
	if err != nil {
		return "", false
	}
	return string(payload), true
}

func buildPendingAssistantContents(reasoningContent string, reasoningSignature string, toolCallID string, toolName string, argsJSON []byte) []pendingAssistantContent {
	items := make([]pendingAssistantContent, 0, 2)
	if strings.TrimSpace(reasoningContent) != "" {
		items = append(items, pendingAssistantContent{
			Type:      "reasoning",
			Text:      reasoningContent,
			Signature: strings.TrimSpace(reasoningSignature),
		})
	}
	items = append(items, pendingAssistantContent{
		Type:       "tool-call",
		ToolCallID: toolCallID,
		ToolName:   strings.TrimSpace(toolName),
		Args:       append(json.RawMessage(nil), argsJSON...),
	})
	return items
}

func pendingAssistantToolShape(pending runtimecore.PendingExec) (string, []byte, bool) {
	switch strings.TrimSpace(pending.ExecKind) {
	case patchEditReadExecKindName, patchEditWriteExecKindName, patchEditPostReadExecKindName:
		payload, err := decodePendingPatchEditPayload(pending.ArgsJSON)
		if err != nil {
			return "", nil, false
		}
		argsJSON, err := patchEditPayloadArgsJSON(payload)
		if err != nil {
			return "", nil, false
		}
		return firstNonEmpty(strings.TrimSpace(payload.ToolName), patchEditToolName), argsJSON, true
	case writeReadExecKind, writeWriteExecKind, writePostReadExecKind:
		payload, err := decodePendingWritePayload(pending.ArgsJSON)
		if err != nil {
			return "", nil, false
		}
		argsJSON, err := payload.VisibleArgs.MarshalJSON()
		if err != nil {
			return "", nil, false
		}
		return "Write", argsJSON, true
	default:
		toolName := strings.TrimSpace(deriveToolNameFromPendingExec(pending))
		if toolName == "" {
			return "", nil, false
		}
		return toolName, append([]byte(nil), pending.ArgsJSON...), true
	}
}

// markExecCompleted 保留一个短时 tombstone，避免迟到的 transport-level control 被误判为协议错误。
func markExecCompleted(stream *ActiveStream, pending runtimecore.PendingExec) {
	if stream == nil {
		return
	}
	now := time.Now().UTC()
	cutoff := now.Add(-completedExecRetention)

	stream.mu.Lock()
	removePendingExecLocked(stream, pending.ExecID)
	if pending.MessageID != 0 {
		if stream.RecentCompletedExecs == nil {
			stream.RecentCompletedExecs = make(map[uint32]time.Time)
		}
		for messageID, completedAt := range stream.RecentCompletedExecs {
			if completedAt.Before(cutoff) {
				delete(stream.RecentCompletedExecs, messageID)
			}
		}
		stream.RecentCompletedExecs[pending.MessageID] = now
	}
	stream.UpdatedAt = now
	stream.mu.Unlock()
}

func recentlyCompletedExecExists(stream *ActiveStream, messageID uint32) bool {
	if stream == nil || messageID == 0 {
		return false
	}
	now := time.Now().UTC()
	cutoff := now.Add(-completedExecRetention)

	stream.mu.Lock()
	defer stream.mu.Unlock()
	if len(stream.RecentCompletedExecs) == 0 {
		return false
	}
	completedAt, ok := stream.RecentCompletedExecs[messageID]
	for id, ts := range stream.RecentCompletedExecs {
		if ts.Before(cutoff) {
			delete(stream.RecentCompletedExecs, id)
		}
	}
	if !ok {
		return false
	}
	if completedAt.Before(cutoff) {
		delete(stream.RecentCompletedExecs, messageID)
		return false
	}
	return true
}

func (service *Service) updateStreamMCPToolServers(stream *ActiveStream, requestContext *agentv1.RequestContext) {
	if stream == nil {
		return
	}
	servers := collectMCPToolServers(requestContext)
	if len(servers) == 0 {
		return
	}
	stream.mu.Lock()
	if stream.MCPToolServers == nil {
		stream.MCPToolServers = make(map[string]string, len(servers))
	}
	for toolName, serverIdentifier := range servers {
		trimmedToolName := strings.TrimSpace(toolName)
		trimmedServerIdentifier := strings.TrimSpace(serverIdentifier)
		if trimmedToolName == "" || trimmedServerIdentifier == "" {
			continue
		}
		stream.MCPToolServers[trimmedToolName] = trimmedServerIdentifier
	}
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
}

func (service *Service) rewriteDirectMCPToolInvocation(stream *ActiveStream, invocation runtimecore.ToolInvocation) (runtimecore.ToolInvocation, error) {
	toolName := strings.TrimSpace(invocation.ToolName)
	if toolName == "" || isExecTool(toolName) {
		return invocation, nil
	}
	serverIdentifier := lookupMCPToolServer(stream, toolName)
	if serverIdentifier == "" {
		return invocation, nil
	}

	arguments := make(map[string]any)
	if len(invocation.ArgsJSON) > 0 {
		if err := json.Unmarshal(invocation.ArgsJSON, &arguments); err != nil {
			return invocation, fmt.Errorf("invalid MCP arguments: expected valid JSON object")
		}
	}
	payload := struct {
		Server    string         `json:"server"`
		ToolName  string         `json:"toolName"`
		Arguments map[string]any `json:"arguments,omitempty"`
	}{
		Server:    serverIdentifier,
		ToolName:  toolName,
		Arguments: arguments,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return invocation, fmt.Errorf("invalid MCP arguments: cannot encode JSON object")
	}
	invocation.ToolName = "CallMcpTool"
	invocation.ArgsJSON = encoded
	return invocation, nil
}

func (service *Service) normalizeCallMCPToolInvocation(stream *ActiveStream, invocation runtimecore.ToolInvocation) runtimecore.ToolInvocation {
	if strings.TrimSpace(invocation.ToolName) != "CallMcpTool" {
		return invocation
	}

	payload, err := runtimecore.DecodeMCPToolPayload(invocation.ArgsJSON)
	if err != nil {
		return invocation
	}

	serverIdentifier := firstNonEmpty(payload.Server, payload.ProviderIdentifier)
	toolName := strings.TrimSpace(payload.ToolName)
	name := strings.TrimSpace(payload.Name)
	if toolName == "" {
		toolName = runtimecore.InferMCPToolName(serverIdentifier, name)
	}
	if serverIdentifier == "" {
		serverIdentifier = lookupMCPToolServer(stream, toolName)
		if serverIdentifier == "" && name != "" {
			serverIdentifier = runtimecore.InferMCPServerIdentifier(name)
		}
	}

	if toolName == "" {
		return invocation
	}

	normalized := struct {
		Server    string         `json:"server"`
		ToolName  string         `json:"toolName"`
		Arguments map[string]any `json:"arguments,omitempty"`
	}{
		Server:    serverIdentifier,
		ToolName:  toolName,
		Arguments: payload.Arguments,
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return invocation
	}
	invocation.ArgsJSON = encoded
	return invocation
}

func lookupMCPToolServer(stream *ActiveStream, toolName string) string {
	trimmedToolName := strings.TrimSpace(toolName)
	if trimmedToolName == "" {
		return ""
	}
	if stream != nil {
		stream.mu.Lock()
		serverIdentifier := strings.TrimSpace(stream.MCPToolServers[trimmedToolName])
		stream.mu.Unlock()
		if serverIdentifier != "" {
			return serverIdentifier
		}
	}
	return ""
}

func readStringAny(value any) string {
	text, ok := value.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(text)
}

func readMapAny(value any) map[string]any {
	switch item := value.(type) {
	case map[string]any:
		return item
	case nil:
		return map[string]any{}
	default:
		return map[string]any{}
	}
}

// inferToolName 从完整 ToolCall proto 中反推出 canonical 工具名。
func inferToolName(toolCall *agentv1.ToolCall) string {
	if toolCall == nil || toolCall.GetTool() == nil {
		return ""
	}
	switch toolCall.GetTool().(type) {
	case *agentv1.ToolCall_ReadToolCall:
		return "Read"
	case *agentv1.ToolCall_UpdateTodosToolCall:
		return "TodoWrite"
	case *agentv1.ToolCall_ReadTodosToolCall:
		return "ReadTodos"
	case *agentv1.ToolCall_DeleteToolCall:
		return "Delete"
	case *agentv1.ToolCall_GrepToolCall:
		return "Grep"
	case *agentv1.ToolCall_GlobToolCall:
		return "Glob"
	case *agentv1.ToolCall_ShellToolCall:
		return "Shell"
	case *agentv1.ToolCall_AwaitToolCall:
		return "AwaitShell"
	case *agentv1.ToolCall_WriteShellStdinToolCall:
		return "WriteShellStdin"
	case *agentv1.ToolCall_EditToolCall:
		return inferEditToolNameFromToolCall(toolCall.GetEditToolCall())
	case *agentv1.ToolCall_LsToolCall:
		return "Ls"
	case *agentv1.ToolCall_McpToolCall:
		return "CallMcpTool"
	case *agentv1.ToolCall_ListMcpResourcesToolCall:
		return "ListMcpResources"
	case *agentv1.ToolCall_ReadMcpResourceToolCall:
		return "FetchMcpResource"
	case *agentv1.ToolCall_CreatePlanToolCall:
		return "CreatePlan"
	case *agentv1.ToolCall_AskQuestionToolCall:
		return "AskQuestion"
	case *agentv1.ToolCall_WebSearchToolCall:
		return "WebSearch"
	case *agentv1.ToolCall_WebFetchToolCall:
		return "WebFetch"
	case *agentv1.ToolCall_SwitchModeToolCall:
		return "SwitchMode"
	case *agentv1.ToolCall_GenerateImageToolCall:
		return "GenerateImage"
	case *agentv1.ToolCall_TaskToolCall:
		return "Task"
	default:
		return ""
	}
}

// deriveToolNameFromPendingExec 根据执行桥种类反推出 canonical 工具名。
func deriveToolNameFromPendingExec(pending runtimecore.PendingExec) string {
	switch strings.TrimSpace(pending.ExecKind) {
	case "read":
		return "Read"
	case "write":
		return "Write"
	case "delete":
		return "Delete"
	case "glob":
		return "Glob"
	case "grep":
		return "Grep"
	case "diagnostics":
		return "ReadLints"
	case "ls":
		return "Ls"
	case "mcp":
		return "CallMcpTool"
	case "list_mcp_resources":
		return "ListMcpResources"
	case "read_mcp_resource":
		return "FetchMcpResource"
	case "shell":
		return "Shell"
	case "await_shell":
		return "AwaitShell"
	case "write_shell_stdin":
		return "WriteShellStdin"
	case "force_background_shell":
		return "ForceBackgroundShell"
	case "subagent":
		return "Task"
	default:
		return ""
	}
}

func execKindFromToolName(name string) (string, bool) {
	switch strings.TrimSpace(name) {
	case "Read":
		return "read", true
	case "Write":
		return "write", true
	case "PatchEdit":
		return "patch_edit", true
	case "Delete":
		return "delete", true
	case "Glob":
		return "glob", true
	case "Grep":
		return "grep", true
	case "Ls":
		return "ls", true
	case "ReadLints":
		return "diagnostics", true
	case "CallMcpTool":
		return "mcp", true
	case "FetchMcpResource":
		return "read_mcp_resource", true
	case "Shell":
		return "shell", true
	case "AwaitShell":
		return "await_shell", true
	case "WriteShellStdin":
		return "write_shell_stdin", true
	case "ForceBackgroundShell":
		return "force_background_shell", true
	case "Task":
		return "subagent", true
	default:
		return "", false
	}
}

func isExecTool(name string) bool {
	switch strings.TrimSpace(name) {
	case "Read", "Write", "PatchEdit", "Delete", "Shell", "WriteShellStdin", "ForceBackgroundShell", "Grep", "Glob", "Ls", "ReadLints", "CallMcpTool", "FetchMcpResource", "Task":
		return true
	default:
		return false
	}
}

func inferEditToolName(args *agentv1.EditArgs) string {
	if args != nil && args.StreamContent != nil {
		return "Write"
	}
	return "Edit"
}

func inferEditToolNameFromToolCall(toolCall *agentv1.EditToolCall) string {
	if toolCall == nil {
		return ""
	}
	if editResultLooksLikeStructuredEdit(toolCall.GetResult()) {
		return "Edit"
	}
	return inferEditToolName(toolCall.GetArgs())
}

func editResultLooksLikeStructuredEdit(result *agentv1.EditResult) bool {
	success := result.GetSuccess()
	if success == nil {
		return false
	}
	return success.BeforeFullFileContent != nil || success.DiffString != nil
}

// buildTerminalStreamError 把 broker 终态事件转换成 Connect endstream 错误。
func buildTerminalStreamError(event StreamEvent) error {
	if !event.End {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(event.TerminalErrorCode)) {
	case "":
		return nil
	case "canceled":
		return connect.NewError(connect.CodeCanceled, errors.New(strings.TrimSpace(event.TerminalErrorMessage)))
	case "invalid_argument":
		return connect.NewError(connect.CodeInvalidArgument, errors.New(strings.TrimSpace(event.TerminalErrorMessage)))
	case "failed_precondition":
		return connect.NewError(connect.CodeFailedPrecondition, errors.New(strings.TrimSpace(event.TerminalErrorMessage)))
	case compactionOverflowTerminalCode:
		return buildRunSSEStructuredErrorWithDetail(connect.CodeInvalidArgument, "Context Too Large After Compaction", "", errors.New(strings.TrimSpace(event.TerminalErrorMessage)), aiserverv1.ErrorDetails_ERROR_CUSTOM_MESSAGE, false, false, nil)
	case "provider_error":
		return buildRunSSEProviderError(event)
	default:
		return connect.NewError(connect.CodeUnknown, errors.New(strings.TrimSpace(event.TerminalErrorMessage)))
	}
}

func terminalEventRetryable(event StreamEvent) bool {
	if event.TerminalRetryable != nil {
		return *event.TerminalRetryable
	}
	switch strings.ToLower(strings.TrimSpace(event.TerminalErrorCode)) {
	case "provider_error", compactionOverflowTerminalCode:
		return false
	default:
		return true
	}
}

func runSSEAdditionalInfo(event StreamEvent) map[string]string {
	info := make(map[string]string, 4)
	if status := strings.TrimSpace(event.TerminalHTTPStatus); status != "" && status != "not_recorded" {
		info["http_status"] = status
	}
	if category := strings.TrimSpace(event.TerminalErrorCategory); category != "" && category != "not_recorded" {
		info["error_category"] = category
	}
	if modelCallID := strings.TrimSpace(event.TerminalModelCallID); modelCallID != "" {
		info["model_call_id"] = modelCallID
	}
	if requestID := strings.TrimSpace(event.TerminalRequestID); requestID != "" {
		info["request_id"] = requestID
	}
	if len(info) == 0 {
		return nil
	}
	return info
}

// buildRunSSEProviderError 构造 provider 专用的 RunSSE 错误包。
func buildRunSSEProviderError(event StreamEvent) error {
	if strings.EqualFold(strings.TrimSpace(event.TerminalErrorCategory), modeladapter.ProviderErrorQuotaExhausted) {
		return buildRunSSEQuotaExhaustedError(event)
	}
	cause := errors.New(firstNonEmpty(strings.TrimSpace(event.TerminalErrorMessage), "provider_error"))
	return buildRunSSEStructuredErrorWithDetail(
		connect.CodeUnavailable,
		"Server Error",
		strings.TrimSpace(event.TerminalErrorMessage),
		cause,
		aiserverv1.ErrorDetails_ERROR_PROVIDER_ERROR,
		false,
		terminalEventRetryable(event),
		runSSEAdditionalInfo(event),
	)
}

// buildRunSSEQuotaExhaustedError 使用固定文案说明额度耗尽，避免透传上游正文，
// 同时给出用户可执行的下一步。
func buildRunSSEQuotaExhaustedError(event StreamEvent) error {
	const detail = "The upstream provider reports its quota or billing is unavailable for this channel. Check the account balance for this API key, then retry."
	return buildRunSSEStructuredErrorWithDetail(
		connect.CodeUnavailable,
		"Provider Quota Exhausted",
		detail,
		errors.New(detail),
		aiserverv1.ErrorDetails_ERROR_PROVIDER_ERROR,
		false,
		false,
		runSSEAdditionalInfo(event),
	)
}

// buildRunSSECustomError 构造带有 CustomErrorDetails 的 RunSSE 结构化错误。
func buildRunSSECustomError(code connect.Code, title string, cause error) error {
	return buildRunSSEStructuredErrorWithDetail(code, title, "", cause, aiserverv1.ErrorDetails_ERROR_CUSTOM_MESSAGE, false, true, nil)
}

// buildRunSSEStructuredError 统一构造带有 ErrorDetails 的 Connect endstream 错误。
func buildRunSSEStructuredErrorWithDetail(code connect.Code, title string, detailText string, cause error, errorKind aiserverv1.ErrorDetails_Error, expected bool, retryable bool, additionalInfo map[string]string) error {
	if cause == nil {
		cause = fmt.Errorf("unknown RunSSE error")
	}
	trimmedDetail := strings.TrimSpace(detailText)
	if trimmedDetail == "" {
		trimmedDetail = cause.Error()
	}
	isRetryable := retryable
	allowUnsafeCommandLinks := true
	showRequestID := true
	shouldShowImmediateError := false
	isExpected := expected
	payload := &aiserverv1.ErrorDetails{
		Error: errorKind,
		Details: &aiserverv1.CustomErrorDetails{
			Title:       strings.TrimSpace(title),
			Detail:      trimmedDetail,
			IsRetryable: &isRetryable,
			AllowCommandLinksPotentiallyUnsafePleaseOnlyUseForHandwrittenTrustedMarkdown: &allowUnsafeCommandLinks,
			ShowRequestId:            &showRequestID,
			ShouldShowImmediateError: &shouldShowImmediateError,
			AdditionalInfo:           additionalInfo,
		},
		IsExpected: &isExpected,
	}
	result := connect.NewError(code, cause)
	detail, detailErr := connect.NewErrorDetail(payload)
	if detailErr == nil {
		result.AddDetail(detail)
	}
	return result
}
