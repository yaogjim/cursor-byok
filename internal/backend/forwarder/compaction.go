package forwarder

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"cursor/gen/agentv1"
	modeladapter "cursor/internal/backend/agent/model"
	promptengine "cursor/internal/backend/agent/prompt"
	promptassets "cursor/prompt"
)

const (
	compactionAutoReserveTokens      = 10000
	compactionTriggerRemainingTokens = 8192
	compactionPreferredTailTurns     = 4
	compactionMinimumTailTurns       = 1
	compactionReserveFloorTokens     = 8192
	compactionSummaryMaxChars        = 12000
	compactionSummaryOutputMaxTokens = 4096
	compactionSummaryRetryMaxTokens  = 8192
	compactionTurnSnippetMaxChars    = 900

	autoCompactionPreservedToolResultLimitBytes = 16 * 1024
	autoCompactionFallbackToolResultLimitBytes  = 4 * 1024
)

const (
	compactionRequestSourcePromptAsset = "prompt_asset"
	compactionRequestSourceCurrentTurn = "current_turn_compaction"
	compactionOverflowTerminalCode     = "context_overflow_after_compaction"
	compactionSummaryUserMessage       = "现在上下文已满，触发了压缩对话。请把我们到目前为止的对话历史整理成一个 Markdown 表格返回给我。你的回复会直接作为后续对话的压缩内容，请只保留继续协作必需的事实、约束、决定、文件路径、命令、报错、结果和待办。不要调用工具，不要输出表格外说明。"
)

// compactionSummaryPreAppendTestHook 仅供测试在摘要请求历史提交前注入换代交错；生产路径恒为空。
var compactionSummaryPreAppendTestHook atomic.Pointer[func(*ActiveStream)]

// compactionSummaryPostCommitTestHook 仅供测试在摘要请求历史提交成功后、启动摘要任务前注入取消交错；生产路径恒为空。
var compactionSummaryPostCommitTestHook atomic.Pointer[func(*ActiveStream)]

// compactionSummaryBeforeProviderTestHook 仅供测试在摘要 runner 已启动但调用外部 provider 前注入取消/换代交错；生产路径恒为空。
var compactionSummaryBeforeProviderTestHook atomic.Pointer[func(*ActiveStream)]

// compactionSummaryRunnerFinishedTestHook 仅供测试在摘要 runner 返回前同步观测结束；生产路径恒为空。
var compactionSummaryRunnerFinishedTestHook atomic.Pointer[func(*ActiveStream)]

// compactionStartFailureCleanupTestHook 仅供测试在摘要提交存储失败后、失败认领清理前注入同代/跨代交错；生产路径恒为空。
var compactionStartFailureCleanupTestHook atomic.Pointer[func(*ActiveStream)]

// compactionStartSettledError 表示摘要启动的普通存储错误已由启动 helper 收口处理，
// 或原 plan 已失效而明确无需收口；不代表客户端已收到终态事件。保留原 IO 因果，阻止通用失败分支二次失败。
type compactionStartSettledError struct {
	cause error
}

func (err *compactionStartSettledError) Error() string {
	if err == nil || err.cause == nil {
		return "compaction start settled error"
	}
	return err.cause.Error()
}

func (err *compactionStartSettledError) Unwrap() error {
	if err == nil {
		return nil
	}
	return err.cause
}

func isCompactionStartSettledError(err error) bool {
	if err == nil {
		return false
	}
	var target *compactionStartSettledError
	return errors.As(err, &target)
}

func newCompactionFailureClaimedSettledError() error {
	return &compactionStartSettledError{cause: errors.New("compaction failure already claimed")}
}

func isTerminalTurnPhase(phase TurnPhase) bool {
	switch phase {
	case TurnPhaseCanceled, TurnPhaseCompleted, TurnPhaseFailed:
		return true
	default:
		return false
	}
}

type compactionPlan struct {
	Trigger                   string
	ContextTokens             int64
	CompiledTokensBefore      int64
	ForcedOverflowRecovery    bool
	ContextWindowSize         int64
	ContextUsagePercent       float64
	ReserveTokens             int64
	MessageCount              int32
	MessagesToCompact         int32
	CompactTurnCount          int32
	IsFirstCompaction         bool
	ExistingSummary           string
	CompactedTurns            []compactedTurnSummary
	ManualInstruction         string
	RequestSource             string
	CurrentTurnSeq            int64
	CurrentRequestID          string
	CurrentUserText           string
	PreserveCurrentTurnInputs bool
	HomologousPrefixFrozen    bool
	FrozenPrefixStart         int
	FrozenPrefixEnd           int
	FrozenPrefixEntries       []HistoryEntry
	NativeArchiveSource       *compactionNativeArchiveSource
	Layout                    *compactionLayout
}

type compactedTurnSummary struct {
	UserText string
	Steps    []string
}

type compactionCandidateTurn struct {
	Summary         compactedTurnSummary
	ReplayCount     int32
	EstimatedTokens int64
}

func (service *Service) maybeCompactBeforeProvider(stream *ActiveStream, source streamSource, conversation *ConversationFile, compiled CompiledConversation) (bool, error) {
	if service == nil || stream == nil || conversation == nil {
		return false, nil
	}
	manualInstruction, manual := streamManualCompactionDirective(stream)
	plan, err := service.buildCompactionPlan(stream, conversation, compiled, manual, manualInstruction)
	if err != nil {
		return false, err
	}
	if plan == nil {
		if manual {
			return true, service.finishManualCompactionNoopAtSource(stream, source)
		}
		return false, nil
	}
	plan.CompiledTokensBefore = estimateCompiledPromptTokens(compiled)
	return true, service.beginPendingCompaction(stream, plan)
}

func (service *Service) buildCompactionPlan(stream *ActiveStream, conversation *ConversationFile, compiled CompiledConversation, manual bool, manualInstruction string) (*compactionPlan, error) {
	if stream == nil || conversation == nil {
		return nil, nil
	}
	if manual {
		return service.buildManualCompactionPlan(stream, conversation, compiled, manualInstruction)
	}
	return service.buildAutoCompactionPlan(stream, conversation, compiled)
}

func (service *Service) buildManualCompactionPlan(stream *ActiveStream, conversation *ConversationFile, compiled CompiledConversation, manualInstruction string) (*compactionPlan, error) {
	if stream == nil || conversation == nil {
		return nil, nil
	}
	stream.mu.Lock()
	conversationID := stream.ConversationID
	turnSeq := stream.TurnSeq
	requestID := strings.TrimSpace(stream.RequestID)
	latestUserText := strings.TrimSpace(stream.LatestUserText)
	stream.mu.Unlock()
	contextWindowSize := compactionContextWindowSize(conversation)
	if contextWindowSize <= 0 {
		return nil, nil
	}
	contextTokens, err := service.resolveCompactionBaselineTokens(conversationID, compiled, conversation)
	if err != nil {
		return nil, err
	}
	if contextTokens <= 0 {
		return nil, nil
	}
	usagePercent := 0.0
	if contextWindowSize > 0 {
		usagePercent = float64(contextTokens) / float64(contextWindowSize)
	}
	base := &compactionPlan{
		Trigger:                   "manual",
		ContextTokens:             contextTokens,
		ContextWindowSize:         contextWindowSize,
		ContextUsagePercent:       usagePercent,
		ReserveTokens:             compactionReserveTokens(contextWindowSize),
		MessageCount:              clampInt64ToInt32(int64(len(compiled.Messages))),
		IsFirstCompaction:         len(compactionSummaryTexts(conversation)) == 0,
		ExistingSummary:           existingConversationSummaryText(conversation),
		ManualInstruction:         strings.TrimSpace(manualInstruction),
		CurrentTurnSeq:            turnSeq,
		CurrentRequestID:          requestID,
		CurrentUserText:           latestUserText,
		PreserveCurrentTurnInputs: false,
	}
	return service.buildLegacyCompactionPlan(base, conversation, true, 0)
}

func (service *Service) buildAutoCompactionPlan(stream *ActiveStream, conversation *ConversationFile, compiled CompiledConversation) (*compactionPlan, error) {
	return service.buildAutoCompactionPlanWithForce(stream, conversation, compiled, false)
}

func (service *Service) buildAutoCompactionPlanWithForce(stream *ActiveStream, conversation *ConversationFile, compiled CompiledConversation, force bool) (*compactionPlan, error) {
	if stream == nil || conversation == nil {
		return nil, nil
	}
	contextWindowSize := compactionContextWindowSize(conversation)
	if contextWindowSize <= 0 {
		return nil, nil
	}
	estimatedCompiledTokens := estimateCompiledPromptTokens(compiled)
	reserveTokens := compactionReserveTokens(contextWindowSize)
	budgetTokens := compactionBudgetTokens(contextWindowSize)
	if budgetTokens <= 0 {
		return nil, compactionTerminalError{
			code: compactionOverflowTerminalCode,
			message: fmt.Sprintf(
				"context window leaves no compaction budget (window=%d reserve=%d)",
				contextWindowSize,
				reserveTokens,
			),
		}
	}
	preflightExceeded := estimatedCompiledTokens > 0 && estimatedCompiledTokens > budgetTokens
	contextTokens := maxPositiveInt64(
		conversation.AutoCompactionPromptTokens,
		estimatedCompiledTokens,
		int64(conversation.TokenDetailsUsedTokens),
	)
	pendingExceeded := conversation.AutoCompactionPending && contextTokens > 0 && contextTokens > budgetTokens
	if !force && !pendingExceeded && !preflightExceeded {
		return nil, nil
	}
	usagePercent := 0.0
	if contextWindowSize > 0 && contextTokens > 0 {
		usagePercent = float64(contextTokens) / float64(contextWindowSize)
	}
	stream.mu.Lock()
	turnSeq := stream.TurnSeq
	requestID := strings.TrimSpace(stream.RequestID)
	latestUserText := strings.TrimSpace(stream.LatestUserText)
	stream.mu.Unlock()
	base := &compactionPlan{
		Trigger:                   "auto",
		ContextTokens:             contextTokens,
		CompiledTokensBefore:      estimatedCompiledTokens,
		ForcedOverflowRecovery:    force,
		ContextWindowSize:         contextWindowSize,
		ContextUsagePercent:       usagePercent,
		ReserveTokens:             reserveTokens,
		MessageCount:              clampInt64ToInt32(int64(len(compiled.Messages))),
		IsFirstCompaction:         len(compactionSummaryTexts(conversation)) == 0,
		ExistingSummary:           existingConversationSummaryText(conversation),
		CurrentTurnSeq:            turnSeq,
		CurrentRequestID:          requestID,
		CurrentUserText:           latestUserText,
		PreserveCurrentTurnInputs: true,
	}
	plan, err := service.buildAutoCompactionPlanFromHistory(base, conversation)
	if err != nil {
		return nil, err
	}
	if plan == nil && (preflightExceeded || force) {
		fields := compactionPlanDiagnosticFields(conversation, newPendingCompaction(base))
		fields["compiled_tokens_before"] = estimatedCompiledTokens
		fields["blocked_reason"] = "no_compactable_execution"
		if compactionCurrentInputTokens(conversation.Entries, base.CurrentTurnSeq, base.CurrentRequestID) > budgetTokens {
			fields["blocked_reason"] = "current_input_exceeds_budget"
		}
		service.recordCompactionDecisionAtSource(stream, actorCommandSource(stream), compactionDiagnosticEventBlocked, fields)
		return nil, compactionTerminalError{
			code: compactionOverflowTerminalCode,
			message: fmt.Sprintf(
				"compiled prompt exceeds context budget before provider request (estimated=%d budget=%d)",
				estimatedCompiledTokens,
				budgetTokens,
			),
		}
	}
	return plan, nil
}

func (service *Service) resolveCompactionBaselineTokens(conversationID string, compiled CompiledConversation, conversation *ConversationFile) (int64, error) {
	contextTokens := estimateCompiledPromptTokens(compiled)
	if contextTokens > 0 {
		return contextTokens, nil
	}
	if conversation != nil && conversation.TokenDetailsUsedTokens > 0 {
		return int64(conversation.TokenDetailsUsedTokens), nil
	}
	if conversationHasLocalCarryForwardState(conversation) {
		return 0, nil
	}
	if service != nil && strings.TrimSpace(conversationID) != "" {
		promptTokens, ok, err := service.loadLatestSummaryPromptTokens(conversationID)
		if err != nil {
			return 0, err
		}
		if ok && promptTokens > 0 {
			return promptTokens, nil
		}
	}
	return 0, nil
}

func conversationHasLocalCarryForwardState(conversation *ConversationFile) bool {
	if conversation == nil {
		return false
	}
	return len(compactionSummaryTexts(conversation)) > 0
}

func (service *Service) buildLegacyCompactionPlan(base *compactionPlan, conversation *ConversationFile, _ bool, _ int64) (*compactionPlan, error) {
	return service.finalizeProductionCompactionPlan(service.buildLegacyCompactionPlanBase(base, conversation), conversation)
}

func (service *Service) buildLegacyCompactionPlanBase(base *compactionPlan, conversation *ConversationFile) *compactionPlan {
	if conversation == nil || base == nil {
		return nil
	}
	candidates := buildContextCompactionCandidates(replayablePromptProjectionEntries(conversation.Entries), base.CurrentTurnSeq, base.CurrentRequestID)
	plan := cloneCompactionPlanBase(base)
	plan.RequestSource = compactionRequestSourcePromptAsset
	if len(candidates) == 0 {
		return &plan
	}
	compactedTurns := make([]compactedTurnSummary, 0, len(candidates))
	messagesToCompact := int32(0)
	for _, candidate := range candidates {
		compactedTurns = append(compactedTurns, candidate.Summary)
		messagesToCompact += candidate.ReplayCount
	}
	plan.MessagesToCompact = messagesToCompact
	plan.CompactTurnCount = clampInt64ToInt32(int64(len(candidates)))
	plan.CompactedTurns = compactedTurns
	return &plan
}

func (service *Service) buildAutoCompactionPlanFromHistory(base *compactionPlan, conversation *ConversationFile) (*compactionPlan, error) {
	if conversation == nil || base == nil {
		return nil, nil
	}
	if err := validateCompactionLayouts(conversation.Entries); err != nil {
		return nil, err
	}
	legacyPlan := service.buildLegacyCompactionPlanBase(base, conversation)
	currentCandidate, hasCurrentCandidate := buildCurrentTurnCompactionCandidate(replayablePromptProjectionEntries(conversation.Entries), base.CurrentTurnSeq, base.CurrentRequestID)
	if !hasCurrentCandidate {
		return service.finalizeProductionCompactionPlan(legacyPlan, conversation)
	}
	if legacyPlan == nil {
		plan := cloneCompactionPlanBase(base)
		plan.RequestSource = compactionRequestSourceCurrentTurn
		plan.MessagesToCompact = currentCandidate.ReplayCount
		plan.CompactTurnCount = 1
		plan.CompactedTurns = []compactedTurnSummary{currentCandidate.Summary}
		return service.finalizeProductionCompactionPlan(&plan, conversation)
	}
	legacyPlan.RequestSource = compactionRequestSourceCurrentTurn
	legacyPlan.MessagesToCompact += currentCandidate.ReplayCount
	legacyPlan.CompactTurnCount++
	legacyPlan.CompactedTurns = append(legacyPlan.CompactedTurns, currentCandidate.Summary)
	return service.finalizeProductionCompactionPlan(legacyPlan, conversation)
}

func (service *Service) finalizeProductionCompactionPlan(plan *compactionPlan, conversation *ConversationFile) (*compactionPlan, error) {
	if plan == nil {
		return nil, nil
	}
	if err := freezeHomologousCompactionPlan(plan, conversation); err != nil {
		return nil, err
	}
	if len(plan.CompactedTurns) == 0 && plan.MessagesToCompact == 0 {
		return nil, nil
	}
	return plan, nil
}

func (service *Service) beginPendingCompaction(stream *ActiveStream, plan *compactionPlan) error {
	if service == nil || stream == nil || plan == nil {
		return nil
	}
	source := handlerSourceForStream(stream)
	if !source.bound {
		return errStreamSourceSuperseded
	}
	stream.mu.Lock()
	if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	if stream.CompactionStartFailureClaimed {
		stream.mu.Unlock()
		return newCompactionFailureClaimedSettledError()
	}
	diagnosticConversation := cloneConversationFile(stream.CheckpointConversation)
	requestID := stream.RequestID
	conversationID := stream.ConversationID
	hookIdentity := preCompactHookIdentity{
		ConversationID:     stream.ConversationID,
		ModelID:            stream.ModelID,
		CurrentModelCallID: stream.CurrentModelCallID,
	}
	stream.mu.Unlock()
	service.recordCompactionDecisionAtSource(stream, source, compactionDiagnosticEventPlanned, compactionPlanDiagnosticFields(diagnosticConversation, newPendingCompaction(plan)))
	request := buildPreCompactHookRequestFromSnapshot(hookIdentity, plan)
	serverMessage, pendingExec, err := service.execBridge.OpenExecuteHook(request, "execute_hook_pre_compact")
	if err != nil {
		return err
	}
	stream.mu.Lock()
	if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	if stream.CompactionStartFailureClaimed {
		stream.mu.Unlock()
		return newCompactionFailureClaimedSettledError()
	}
	pendingExec.ModelCallID = strings.TrimSpace(stream.CurrentModelCallID)
	pendingExec.ProviderPass = stream.ProviderPassCount
	if err := reservePendingExecLocked(stream, pendingExec); err != nil {
		stream.mu.Unlock()
		return err
	}
	stream.PendingCompaction = newPendingCompaction(plan)
	stream.PendingProviderAction = providerActionNone
	stream.Phase = TurnPhaseCompacting
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	if err := publishBrokerEventAtSource(service.broker, stream, source, requestID, StreamEvent{
		Message: buildSummaryStartedMessage(),
	}); err != nil {
		return err
	}
	if err := service.publishCheckpointAtSource(stream, source, conversationID); err != nil {
		return err
	}
	return publishBrokerEventAtSource(service.broker, stream, source, requestID, StreamEvent{Message: serverMessage})
}

// publishBrokerEventAtSource 归并到 broker 的来源感知写入边界：不再先检查再按 request_id 发布。
func publishBrokerEventAtSource(broker *StreamBroker, stream *ActiveStream, source streamSource, requestID string, event StreamEvent) error {
	return broker.publishAtSource(stream, source, event)
}

// handlePreCompactTerminal 保留旧签名（直接调用 handler 的测试使用），内部一次性捕获来源。
func (service *Service) handlePreCompactTerminal(stream *ActiveStream, sourcePass int, hookMessage string) error {
	return service.handlePreCompactTerminalAtSource(stream, handlerSourceForStream(stream), sourcePass, hookMessage)
}

func (service *Service) handlePreCompactTerminalAtSource(stream *ActiveStream, source streamSource, sourcePass int, hookMessage string) error {
	if service == nil || stream == nil {
		return nil
	}
	_ = sourcePass
	if !source.bound {
		return errStreamSourceSuperseded
	}
	stream.mu.Lock()
	if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	if stream.CompactionStartFailureClaimed {
		stream.mu.Unlock()
		return newCompactionFailureClaimedSettledError()
	}
	if stream.PendingCompaction == nil {
		stream.mu.Unlock()
		if strings.TrimSpace(hookMessage) != "" {
			if err := service.publishSummaryCompleted(stream, source, hookMessage); err != nil {
				return err
			}
		}
		return service.requestProviderActionAtSource(stream, source, providerActionResume)
	}
	// 在同一把流锁内固定原 plan 指针、token 与来源，再克隆本地 plan；不能改写
	// stream.PendingCompaction 指针来承载本地 hook guidance，否则原 plan 身份丢失。
	expectedPlan := stream.PendingCompaction
	expectedToken := stream.CurrentCompactionToken
	localPlan := clonePendingCompaction(expectedPlan)
	localPlan.HookMessage = strings.TrimSpace(hookMessage)
	stream.mu.Unlock()
	return service.startPendingCompactionSummaryAtSource(stream, source, expectedPlan, expectedToken, localPlan)
}

func (service *Service) startPendingCompactionSummary(stream *ActiveStream, plan *PendingCompaction) error {
	if service == nil || stream == nil || plan == nil {
		return nil
	}
	stream.mu.Lock()
	source := handlerSourceLocked(stream)
	if !source.bound {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	if stream.CompactionStartFailureClaimed {
		stream.mu.Unlock()
		return newCompactionFailureClaimedSettledError()
	}
	expectedPlan := stream.PendingCompaction
	if expectedPlan == nil {
		stream.mu.Unlock()
		return nil
	}
	expectedToken := stream.CurrentCompactionToken
	localPlan := clonePendingCompaction(expectedPlan)
	if localPlan.HookMessage == "" && strings.TrimSpace(plan.HookMessage) != "" {
		localPlan.HookMessage = strings.TrimSpace(plan.HookMessage)
	}
	stream.mu.Unlock()
	return service.startPendingCompactionSummaryAtSource(stream, source, expectedPlan, expectedToken, localPlan)
}

func (service *Service) startPendingCompactionSummaryAtSource(stream *ActiveStream, compactionSource streamSource, expectedPlan *PendingCompaction, expectedToken uint64, plan *PendingCompaction) error {
	if service == nil || stream == nil || plan == nil {
		return nil
	}
	if !compactionSource.bound {
		return errStreamSourceSuperseded
	}
	// 局部凭据直到提交成功后才写入流；本地 plan 携带本次摘要 ID 参与提交，流字段只在 onCommit 更新。
	summaryModelCallID := uuid.NewString()
	plan.SummaryModelCallID = summaryModelCallID
	ctx, cancel := context.WithCancel(context.Background())
	stream.mu.Lock()
	if sourceRejectsLocked(stream, compactionSource) || stream.commandSupersededLocked() {
		stream.mu.Unlock()
		cancel()
		return errStreamSourceSuperseded
	}
	if stream.CompactionStartFailureClaimed {
		stream.mu.Unlock()
		cancel()
		return newCompactionFailureClaimedSettledError()
	}
	if expectedPlan == nil || stream.PendingCompaction != expectedPlan || stream.CurrentCompactionToken != expectedToken ||
		strings.TrimSpace(expectedPlan.SummaryModelCallID) != "" {
		stream.mu.Unlock()
		cancel()
		return nil
	}
	if isTerminalStreamStatus(stream.Status) || isTerminalTurnPhase(stream.Phase) {
		// 同代已取消/完成的原 plan 不再可能启动摘要，清掉残留 pending 保持既有取消语义。
		stream.PendingCompaction = nil
		stream.mu.Unlock()
		cancel()
		return nil
	}
	conversationID := stream.ConversationID
	stream.mu.Unlock()
	if hook := compactionSummaryPreAppendTestHook.Load(); hook != nil {
		(*hook)(stream)
	}
	var token uint64
	_, applied, commitErr := service.commitConversationEntries(
		stream,
		conversationID,
		[]HistoryEntry{newCompactionRequestEntry(plan)},
		compactionSource.generation,
		true,
		nil,
		func() {
			stream.CurrentCompactionToken++
			token = stream.CurrentCompactionToken
			stream.CurrentModelCallID = summaryModelCallID
			stream.ProviderActive = true
			stream.ProviderCancel = cancel
			stream.PendingProviderAction = providerActionNone
			stream.PendingCompaction.SummaryModelCallID = summaryModelCallID
			plan.SummaryModelCallID = summaryModelCallID
			stream.Phase = TurnPhaseCompacting
			stream.UpdatedAt = time.Now().UTC()
		},
		func() (bool, error) {
			if sourceRejectsLocked(stream, compactionSource) || stream.commandSupersededLocked() {
				return false, nil
			}
			if stream.CompactionStartFailureClaimed {
				return false, nil
			}
			if expectedPlan == nil || stream.PendingCompaction != expectedPlan || stream.CurrentCompactionToken != expectedToken ||
				strings.TrimSpace(expectedPlan.SummaryModelCallID) != "" ||
				isTerminalStreamStatus(stream.Status) || isTerminalTurnPhase(stream.Phase) {
				return false, nil
			}
			return true, nil
		},
	)
	if commitErr != nil {
		if hook := compactionStartFailureCleanupTestHook.Load(); hook != nil {
			(*hook)(stream)
		}
		return service.settleCompactionSummaryStartFailureAtSource(stream, compactionSource, expectedPlan, expectedToken, summaryModelCallID, cancel, commitErr)
	}
	if !applied {
		stream.mu.Lock()
		superseded := sourceRejectsLocked(stream, compactionSource) || stream.commandSupersededLocked()
		claimed := stream.CompactionStartFailureClaimed
		if !superseded && !claimed && expectedPlan != nil &&
			stream.PendingCompaction == expectedPlan && stream.CurrentCompactionToken == expectedToken &&
			strings.TrimSpace(expectedPlan.SummaryModelCallID) == "" &&
			(isTerminalStreamStatus(stream.Status) || isTerminalTurnPhase(stream.Phase)) {
			// 同代在 pre-append 窗口被取消/完成：仅清本代原 plan，不触碰替换 plan 或新代。
			stream.PendingCompaction = nil
		}
		stream.mu.Unlock()
		cancel()
		if superseded {
			return errStreamSourceSuperseded
		}
		if claimed {
			return newCompactionFailureClaimedSettledError()
		}
		return nil
	}
	if hook := compactionSummaryPostCommitTestHook.Load(); hook != nil {
		(*hook)(stream)
	}
	// 真正启动 goroutine 前再次固定来源、plan/token、当前 model call 与局部 ctx。
	stream.mu.Lock()
	if sourceRejectsLocked(stream, compactionSource) || stream.commandSupersededLocked() {
		stream.mu.Unlock()
		cancel()
		return errStreamSourceSuperseded
	}
	if stream.CompactionStartFailureClaimed {
		stream.mu.Unlock()
		cancel()
		return newCompactionFailureClaimedSettledError()
	}
	if ctx.Err() != nil || isTerminalStreamStatus(stream.Status) || isTerminalTurnPhase(stream.Phase) ||
		stream.CurrentCompactionToken != token ||
		strings.TrimSpace(stream.CurrentModelCallID) != summaryModelCallID ||
		stream.PendingCompaction != expectedPlan {
		stream.mu.Unlock()
		cancel()
		return nil
	}
	stream.mu.Unlock()
	go service.runPendingCompaction(stream, compactionSource, token, clonePendingCompaction(plan), summaryModelCallID, ctx)
	return nil
}

// settleCompactionSummaryStartFailureAtSource 仅对仍属本次的普通存储错误认领失败收口；
// 已换代返回裸 superseded，同代已取消/plan 已替换不清理也不 fail，但保留原 IO 因果。
func (service *Service) settleCompactionSummaryStartFailureAtSource(stream *ActiveStream, compactionSource streamSource, expectedPlan *PendingCompaction, expectedToken uint64, summaryModelCallID string, cancel context.CancelFunc, cause error) error {
	if cause == nil {
		cause = errors.New("compaction summary request commit failed")
	}
	if cancel != nil {
		// 先复核并决定是否认领，锁外再取消局部 ctx，避免持锁回调取消函数。
	}
	if stream == nil {
		if cancel != nil {
			cancel()
		}
		return &compactionStartSettledError{cause: cause}
	}
	if !compactionSource.bound {
		if cancel != nil {
			cancel()
		}
		return errStreamSourceSuperseded
	}
	stream.mu.Lock()
	if sourceRejectsLocked(stream, compactionSource) || stream.commandSupersededLocked() {
		stream.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return errStreamSourceSuperseded
	}
	if stream.CompactionStartFailureClaimed {
		stream.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return newCompactionFailureClaimedSettledError()
	}
	if isTerminalStreamStatus(stream.Status) || isTerminalTurnPhase(stream.Phase) ||
		expectedPlan == nil || stream.PendingCompaction != expectedPlan ||
		stream.CurrentCompactionToken != expectedToken ||
		strings.TrimSpace(expectedPlan.SummaryModelCallID) != "" {
		stream.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return &compactionStartSettledError{cause: cause}
	}
	// 同一流锁内认领并清理本 plan；之后锁外完成既有失败 checkpoint/end 链路。
	stream.CompactionStartFailureClaimed = true
	stream.PendingCompaction = nil
	if stream.ProviderActive && (stream.CurrentModelCallID == summaryModelCallID || stream.ProviderCancel != nil) {
		stream.ProviderActive = false
		stream.ProviderCancel = nil
	}
	if stream.PendingProviderAction != providerActionNone {
		stream.PendingProviderAction = providerActionNone
	}
	stream.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	failErr := service.failStreamAtSource(stream, compactionSource, "unknown", cause)
	if errors.Is(failErr, errStreamSourceSuperseded) {
		return errStreamSourceSuperseded
	}
	return &compactionStartSettledError{cause: cause}
}

func (service *Service) runPendingCompaction(stream *ActiveStream, source streamSource, token uint64, plan *PendingCompaction, modelCallID string, ctx context.Context) {
	if service == nil || stream == nil || plan == nil {
		return
	}
	defer func() {
		if hook := compactionSummaryRunnerFinishedTestHook.Load(); hook != nil {
			(*hook)(stream)
		}
	}()
	summaryText, err := service.generateCompactionSummaryAtSource(ctx, stream, source, plan, modelCallID)
	if interrupted := providerLoopInterruptErrAtSource(ctx, stream, plan.SummaryModelCallID, source); interrupted != nil {
		err = interrupted
	}
	fallbackReason := compactionSummaryFallbackReason(err)
	if err == nil && strings.TrimSpace(summaryText) == "" {
		fallbackReason = "empty_summary"
	}
	summaryText, err = resolveCompactionSummaryResult(plan, summaryText, err)
	if err == nil && fallbackReason != "" {
		service.recordCompactionSummaryFallbackAtSource(ctx, stream, source, plan.SummaryModelCallID, fallbackReason)
	}
	// 压缩事件的处理失败由 actor 在命令作用域内终止本代流（settleActorCommandError）。
	if postErr := service.postStreamCommandWait(stream, streamCommand{
		Kind:   streamCommandCompactionEvent,
		source: source,
		Compaction: &streamCompactionEvent{
			Token:       token,
			Plan:        clonePendingCompaction(plan),
			SummaryText: strings.TrimSpace(summaryText),
			Err:         err,
		},
	}); postErr != nil && !errors.Is(postErr, errProviderLoopInterrupted) && !errors.Is(postErr, errStreamSourceSuperseded) {
		if requestID, _, ok := streamSourceIdentitySnapshot(stream, source); ok {
			log.Printf("forwarder compaction completion post failed request_id=%s token=%d err=%v", strings.TrimSpace(requestID), token, postErr)
		}
	}
}

func (service *Service) handleCompactionEvent(stream *ActiveStream, payload *streamCompactionEvent) error {
	return service.handleCompactionEventAtSource(stream, handlerSourceForStream(stream), payload)
}

func (service *Service) handleCompactionEventAtSource(stream *ActiveStream, source streamSource, payload *streamCompactionEvent) error {
	if service == nil || stream == nil || payload == nil {
		return nil
	}
	if !source.bound {
		return errStreamSourceSuperseded
	}
	stream.mu.Lock()
	if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	if stream.CurrentCompactionToken != payload.Token {
		stream.mu.Unlock()
		return nil
	}
	status := stream.Status
	requestID := stream.RequestID
	conversationID := stream.ConversationID
	turnSeq := stream.TurnSeq
	modelCallID := stream.CurrentModelCallID
	stream.ProviderActive = false
	stream.ProviderCancel = nil
	stream.PendingProviderAction = providerActionNone
	stream.PendingCompaction = nil
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	if errors.Is(payload.Err, errProviderLoopInterrupted) || isTerminalStreamStatus(status) {
		return nil
	}
	if payload.Err != nil {
		fields := map[string]any{"phase": "compaction", "blocked_reason": "summary_failed"}
		service.recordCompactionDecisionAtSource(stream, source, compactionDiagnosticEventBlocked, fields)
		if _, _, err := service.appendConversationEntriesAtGeneration(stream, conversationID, []HistoryEntry{
			newCompactionFailedEntry(payload.Plan, payload.Err),
		}, source.generation, true); err != nil {
			return err
		}
		service.setTurnPhase(stream, TurnPhaseFailed)
		return service.failStreamAtSource(stream, source, "unknown", payload.Err)
	}
	if payload.Plan == nil {
		return fmt.Errorf("pending compaction plan is missing")
	}
	if err := service.applyCompactionPlan(stream, conversationID, payload.Plan, payload.SummaryText); err != nil {
		if errors.Is(err, errStreamSourceSuperseded) {
			return err
		}
		service.setTurnPhase(stream, TurnPhaseFailed)
		return service.failStreamAtSource(stream, source, "unknown", err)
	}
	if err := service.syncSummaryCarryForwardAtSource(stream, source, requestID, modelCallID); err != nil {
		if errors.Is(err, errStreamSourceSuperseded) {
			return err
		}
		service.setTurnPhase(stream, TurnPhaseFailed)
		return service.failStreamAtSource(stream, source, "unknown", err)
	}
	if err := service.broker.publishAtSource(stream, source, StreamEvent{
		Message: buildSummaryMessage(payload.SummaryText),
	}); err != nil {
		if errors.Is(err, errStreamSourceSuperseded) {
			return err
		}
		service.setTurnPhase(stream, TurnPhaseFailed)
		return service.failStreamAtSource(stream, source, "unknown", err)
	}
	if err := service.publishCheckpointAtSource(stream, source, conversationID); err != nil {
		if errors.Is(err, errStreamSourceSuperseded) {
			return err
		}
		service.setTurnPhase(stream, TurnPhaseFailed)
		return service.failStreamAtSource(stream, source, "unknown", err)
	}
	if err := service.publishSummaryCompleted(stream, source, firstNonEmpty(payload.Plan.HookMessage, "Conversation context compacted.")); err != nil {
		if errors.Is(err, errStreamSourceSuperseded) {
			return err
		}
		service.setTurnPhase(stream, TurnPhaseFailed)
		return service.failStreamAtSource(stream, source, "unknown", err)
	}
	if payload.Plan.Trigger == "manual" {
		if err := service.completeManualCompactionTurn(stream, source); err != nil {
			if errors.Is(err, errStreamSourceSuperseded) {
				return err
			}
			return service.failStreamAtSource(stream, source, "unknown", err)
		}
		completion := manualCompactionTurnCompletionFor(requestID, conversationID, turnSeq)
		return service.publishCheckpointWithCompletionAtSource(stream, source, conversationID, &completion)
	}
	return service.requestProviderActionAtSource(stream, source, providerActionResume)
}

func (service *Service) finishManualCompactionNoop(stream *ActiveStream) error {
	if service == nil || stream == nil {
		return nil
	}
	return service.finishManualCompactionNoopAtSource(stream, handlerSourceForStream(stream))
}

func (service *Service) finishManualCompactionNoopAtSource(stream *ActiveStream, source streamSource) error {
	if service == nil || stream == nil {
		return nil
	}
	if !source.bound || failIfSourceSuperseded(stream, source) != nil {
		return errStreamSourceSuperseded
	}
	stream.mu.Lock()
	requestID, conversationID, turnSeq := stream.RequestID, stream.ConversationID, stream.TurnSeq
	stream.mu.Unlock()
	requestID = strings.TrimSpace(requestID)
	conversationID = strings.TrimSpace(conversationID)
	if err := service.broker.publishAtSource(stream, source, StreamEvent{
		Message: buildSummaryStartedMessage(),
	}); err != nil {
		return err
	}
	if err := service.publishCheckpointAtSource(stream, source, conversationID); err != nil {
		return err
	}
	if err := service.publishSummaryCompleted(stream, source, "Nothing to compact."); err != nil {
		return err
	}
	if err := service.completeManualCompactionTurn(stream, source); err != nil {
		return err
	}
	completion := manualCompactionTurnCompletionFor(requestID, conversationID, turnSeq)
	return service.publishCheckpointWithCompletionAtSource(stream, source, conversationID, &completion)
}

func (service *Service) completeManualCompactionTurn(stream *ActiveStream, source streamSource) error {
	if service == nil || stream == nil {
		return nil
	}
	if !source.bound {
		return errStreamSourceSuperseded
	}
	requestID, conversationID, turnSeq, _, ok := sourceIdentitySnapshot(stream, source)
	if !ok {
		return errStreamSourceSuperseded
	}
	requestID = strings.TrimSpace(requestID)
	conversationID = strings.TrimSpace(conversationID)
	modelCallID := "turn:" + requestID
	if conversationID == "" {
		return nil
	}
	if _, err := service.appendConversationEntriesAtSource(stream, source, conversationID, []HistoryEntry{
		newMetadataEntry(turnSeq, requestID, "turn_completed", map[string]any{
			"model_call_id": modelCallID,
			"provider_call": false,
		}),
	}); err != nil {
		return err
	}
	if err := service.syncSummaryCarryForwardAtSource(stream, source, requestID, modelCallID); err != nil {
		return err
	}
	return nil
}

func manualCompactionTurnCompletionFor(requestID string, conversationID string, turnSeq int64) pendingTurnCompletion {
	return pendingTurnCompletion{
		ConversationID: strings.TrimSpace(conversationID),
		RequestID:      strings.TrimSpace(requestID),
		TurnSeq:        turnSeq,
		ModelCallID:    "turn:" + strings.TrimSpace(requestID),
	}
}

func (service *Service) publishSummaryCompleted(stream *ActiveStream, source streamSource, hookMessage string) error {
	if service == nil || stream == nil {
		return nil
	}
	if !source.bound || failIfSourceSuperseded(stream, source) != nil {
		return errStreamSourceSuperseded
	}
	stream.mu.Lock()
	requestID, conversationID, turnSeq, modelCallID := stream.RequestID, stream.ConversationID, stream.TurnSeq, stream.CurrentModelCallID
	stream.mu.Unlock()
	requestID = strings.TrimSpace(requestID)
	conversationID = strings.TrimSpace(conversationID)
	thought := strings.TrimSpace(hookMessage)
	if thought == "" {
		thought = defaultSummaryCompletedThought
	}
	if conversationID != "" {
		if _, _, err := service.appendConversationEntriesAtGeneration(stream, conversationID, []HistoryEntry{
			newMetadataEntry(turnSeq, requestID, "thought_annotation", map[string]any{
				"kind":    "summary_completed",
				"thought": thought,
			}),
		}, source.generation, true); err != nil {
			return err
		}
		if err := service.syncSummaryCarryForwardAtSource(stream, source, requestID, modelCallID); err != nil {
			return err
		}
	}
	return service.broker.publishAtSource(stream, source, StreamEvent{
		Message: buildSummaryCompletedMessage(requestID),
	})
}

func (service *Service) applyCompactionPlan(stream *ActiveStream, conversationID string, plan *PendingCompaction, summaryText string) (resultErr error) {
	if service == nil || stream == nil || service.compiler == nil || plan == nil {
		return nil
	}
	fields := map[string]any{"phase": "compaction"}
	blockedReason := "commit_failed"
	defer func() {
		if errors.Is(resultErr, errStreamSourceSuperseded) {
			return
		}
		if resultErr != nil {
			fields["blocked_reason"] = blockedReason
			service.recordCompactionDecisionAtSource(stream, actorCommandSource(stream), compactionDiagnosticEventBlocked, fields)
		} else {
			service.recordCompactionDecisionAtSource(stream, actorCommandSource(stream), compactionDiagnosticEventApplied, fields)
		}
	}()
	candidateConversation, err := service.snapshotCompactionCandidate(stream, conversationID)
	if err != nil {
		return err
	}
	fields = compactionPlanDiagnosticFields(candidateConversation, plan)
	originalEntryCount := len(candidateConversation.Entries)
	if err := applyCompactionToConversation(candidateConversation, plan, summaryText); err != nil {
		blockedReason = "source_mismatch"
		return err
	}
	latestUserText := ""
	if plan.PreserveCurrentTurnInputs {
		latestUserText = plan.CurrentUserText
	}
	stream.mu.Lock()
	if stream.commandSupersededLocked() {
		stream.mu.Unlock()
		blockedReason = "superseded"
		return errStreamSourceSuperseded
	}
	mode := stream.Mode
	modelName := stream.ModelName
	stream.mu.Unlock()
	recompiled, err := service.compiler.Compile(candidateConversation, mode, latestUserText, modelName)
	if err != nil {
		blockedReason = "compile_failed"
		return err
	}
	recompiled = guardCompiledConversationForProvider(recompiled)
	afterTokens := estimateCompiledPromptTokens(recompiled)
	fields["compiled_tokens_after"] = afterTokens
	if validationErr := validateCompactionCandidateBudget(recompiled, plan); validationErr != nil {
		blockedReason = "candidate_exceeds_budget"
		return validationErr
	}
	// 上游真实溢出仍沿既有的一次性恢复合同；它可能发生在本地估算预算内，
	// 不能用乐观的本地 before 估算废止已获准的恢复。正常自动压缩须实际缩减。
	if plan.Layout != nil && plan.Trigger == "auto" && !plan.ForcedOverflowRecovery && plan.CompiledTokensBefore > 0 && afterTokens >= plan.CompiledTokensBefore {
		blockedReason = "summary_not_reduced"
		return compactionTerminalError{code: compactionOverflowTerminalCode, message: "compaction summary did not reduce compiled prompt"}
	}
	compactionEntries := append([]HistoryEntry(nil), candidateConversation.Entries[originalEntryCount:]...)
	if service.store != nil {
		// 代次校验、落盘与内存镜像更新在同一个 stream.mu 临界区内完成，
		// 旧命令的压缩结果不得写入换代后的历史。
		stream.mu.Lock()
		if stream.commandSupersededLocked() {
			stream.mu.Unlock()
			return errStreamSourceSuperseded
		}
		persisted, _, err := service.store.AppendEntriesWithUpdate(conversationID, resetEntrySequences(compactionEntries), func(item *ConversationFile) error {
			if item == nil || len(item.Entries) != originalEntryCount+len(compactionEntries) {
				return fmt.Errorf("compaction history changed before commit")
			}
			if err := verifyFrozenCompactionSource(item, plan); err != nil {
				return err
			}
			item.TokenDetailsUsedTokens = 0
			clearConversationAutoCompactionState(item)
			return nil
		})
		if err != nil {
			stream.mu.Unlock()
			return err
		}
		stream.CheckpointConversation = persisted
		stream.UpdatedAt = time.Now().UTC()
		stream.mu.Unlock()
		return nil
	}
	_, err = service.updateConversationMetaAndCheckpoint(stream, conversationID, func(item *ConversationFile) error {
		if item == nil || len(item.Entries) != originalEntryCount {
			return fmt.Errorf("compaction history changed before commit")
		}
		if err := verifyFrozenCompactionSource(item, plan); err != nil {
			return err
		}
		appendEntriesInPlace(item, resetEntrySequences(compactionEntries))
		item.TokenDetailsUsedTokens = 0
		clearConversationAutoCompactionState(item)
		return nil
	})
	return err
}

func (service *Service) snapshotCompactionCandidate(stream *ActiveStream, conversationID string) (*ConversationFile, error) {
	if service == nil {
		return nil, nil
	}
	candidate, _, _, err := service.snapshotCheckpointConversation(stream)
	if err == nil && candidate != nil {
		return candidate, nil
	}
	if service.recorder != nil {
		latestState, ok, loadErr := service.loadLatestSummaryState(conversationID)
		if loadErr != nil {
			return nil, loadErr
		}
		if ok && latestState != nil && latestState.RuntimeSnapshot != nil {
			return cloneConversationFile(latestState.RuntimeSnapshot), nil
		}
	}
	if err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("conversation %q not found for compaction", strings.TrimSpace(conversationID))
}

func applyCompactionToConversation(conversation *ConversationFile, plan *PendingCompaction, summaryText string) error {
	if conversation == nil || plan == nil {
		return nil
	}
	if err := verifyFrozenCompactionSource(conversation, plan); err != nil {
		return err
	}
	compactionEntries, err := buildCompactedContextEntries(conversation, plan, summaryText)
	if err != nil {
		return err
	}
	// Canonical history stays append-only. The prompt projector applies the
	// latest summary marker when constructing model-visible replay.
	appendEntriesInPlace(conversation, resetEntrySequences(compactionEntries))
	conversation.TokenDetailsUsedTokens = 0
	clearConversationAutoCompactionState(conversation)
	if conversation.TokenDetailsMaxTokens == 0 {
		conversation.TokenDetailsMaxTokens = projectedConversationMaxTokens
	}
	return nil
}

func buildCompactedContextEntries(conversation *ConversationFile, plan *PendingCompaction, summaryText string) ([]HistoryEntry, error) {
	if plan == nil {
		return nil, nil
	}
	entries := []HistoryEntry{newCompactionSummaryEntry(plan, summaryText)}
	runtimeEntry, ok, err := newCompactedRuntimeStateEntry(conversation, plan)
	if err != nil {
		return nil, err
	}
	if ok {
		entries = append(entries, runtimeEntry)
	}
	return entries, nil
}

func newCompactionSummaryEntry(plan *PendingCompaction, summaryText string) HistoryEntry {
	payload := compactionSummaryEntryPayload{
		Summary:                   strings.TrimSpace(summaryText),
		Trigger:                   strings.TrimSpace(plan.Trigger),
		CurrentTurnSeq:            plan.CurrentTurnSeq,
		CurrentRequestID:          strings.TrimSpace(plan.CurrentRequestID),
		CompactTurnCount:          plan.CompactTurnCount,
		MessagesToCompact:         plan.MessagesToCompact,
		PreserveCurrentTurnInputs: plan.PreserveCurrentTurnInputs,
	}
	if plan.Layout != nil {
		payload.LayoutVersion = compactionLayoutVersion
		payload.Layout, _ = json.Marshal(plan.Layout)
	}
	if plan != nil && plan.NativeArchiveSource != nil {
		if encoded, err := json.Marshal(plan.NativeArchiveSource); err == nil {
			payload.NativeArchiveSource = encoded
		}
	}
	encoded, _ := json.Marshal(payload)
	return HistoryEntry{
		TurnSeq:   plan.CurrentTurnSeq,
		RequestID: strings.TrimSpace(plan.CurrentRequestID),
		Role:      "system",
		Kind:      "compacted_summary",
		Payload:   encoded,
	}
}

func newCompactedRuntimeStateEntry(conversation *ConversationFile, plan *PendingCompaction) (HistoryEntry, bool, error) {
	state, err := projectConversationStructuredState(conversation)
	if err != nil {
		return HistoryEntry{}, false, err
	}
	payload := runtimeStateEntryPayload{
		PlanText: state.PlanText,
		Plans:    clonePlanRegistryEntries(state.Plans),
		Todos:    cloneTodoItems(state.Todos),
	}
	if strings.TrimSpace(payload.PlanText) == "" && len(payload.Plans) == 0 && len(payload.Todos) == 0 {
		return HistoryEntry{}, false, nil
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return HistoryEntry{}, false, fmt.Errorf("encode compacted runtime state: %w", err)
	}
	return HistoryEntry{
		TurnSeq:   plan.CurrentTurnSeq,
		RequestID: strings.TrimSpace(plan.CurrentRequestID),
		Role:      "system",
		Kind:      "runtime_state",
		Payload:   encoded,
	}, true, nil
}

func newCompactionRequestEntry(plan *PendingCompaction) HistoryEntry {
	payload, _ := json.Marshal(map[string]any{
		"trigger":               strings.TrimSpace(plan.Trigger),
		"context_tokens":        plan.ContextTokens,
		"context_window_size":   plan.ContextWindowSize,
		"reserve_tokens":        plan.ReserveTokens,
		"messages_to_compact":   plan.MessagesToCompact,
		"compact_turn_count":    plan.CompactTurnCount,
		"request_source":        strings.TrimSpace(plan.RequestSource),
		"summary_model_call_id": strings.TrimSpace(plan.SummaryModelCallID),
	})
	return HistoryEntry{
		TurnSeq:   plan.CurrentTurnSeq,
		RequestID: strings.TrimSpace(plan.CurrentRequestID),
		Role:      "system",
		Kind:      "compaction_request",
		Payload:   payload,
	}
}

func newCompactionFailedEntry(plan *PendingCompaction, cause error) HistoryEntry {
	payload := map[string]any{
		"error": "compaction failed",
	}
	entry := HistoryEntry{
		Role: "system",
		Kind: "compaction_failed",
	}
	if cause != nil && strings.TrimSpace(cause.Error()) != "" {
		var providerErr providerTerminalError
		if errors.As(cause, &providerErr) {
			payload["error"] = safeProviderTerminalMessage(providerErr)
		} else {
			payload["error"] = strings.TrimSpace(cause.Error())
		}
	}
	if plan != nil {
		payload["trigger"] = strings.TrimSpace(plan.Trigger)
		payload["request_source"] = strings.TrimSpace(plan.RequestSource)
		payload["summary_model_call_id"] = strings.TrimSpace(plan.SummaryModelCallID)
		entry.TurnSeq = plan.CurrentTurnSeq
		entry.RequestID = strings.TrimSpace(plan.CurrentRequestID)
	}
	entry.Payload, _ = json.Marshal(payload)
	return entry
}

func buildFallbackCompactionSummary(plan *PendingCompaction) string {
	sections := []string{
		"Conversation summary",
		"Earlier context was compacted into this summary. Preserve the facts, decisions, tool results, and user intent below when continuing the conversation.",
	}
	if plan == nil {
		return strings.Join(sections, "\n\n")
	}
	if strings.TrimSpace(plan.ExistingSummary) != "" {
		sections = append(sections, "Previous summary:\n"+truncateCompactionText(plan.ExistingSummary, compactionSummaryMaxChars/4))
	}
	lines := make([]string, 0, len(plan.CompactedTurns))
	for index, item := range plan.CompactedTurns {
		parts := make([]string, 0, len(item.Steps)+1)
		if strings.TrimSpace(item.UserText) != "" {
			parts = append(parts, "user="+truncateCompactionText(item.UserText, 400))
		}
		for _, step := range item.Steps {
			if strings.TrimSpace(step) == "" {
				continue
			}
			parts = append(parts, truncateCompactionText(step, 400))
		}
		if len(parts) == 0 {
			continue
		}
		lines = append(lines, fmt.Sprintf("%d. %s", index+1, strings.Join(parts, " | ")))
	}
	if len(lines) > 0 {
		sections = append(sections, "Compacted turns:\n"+truncateCompactionText(strings.Join(lines, "\n"), compactionSummaryMaxChars/2))
	}
	if strings.TrimSpace(plan.HookMessage) != "" {
		sections = append(sections, "Compaction note:\n"+truncateCompactionText(plan.HookMessage, 800))
	}
	if strings.TrimSpace(plan.ManualInstruction) != "" {
		sections = append(sections, "Manual summarize instruction:\n"+truncateCompactionText(plan.ManualInstruction, 800))
	}
	return strings.TrimSpace(truncateCompactionText(strings.Join(sections, "\n\n"), compactionSummaryMaxChars))
}

func validateCompactionCandidateBudget(compiled CompiledConversation, plan *PendingCompaction) error {
	if plan == nil {
		return nil
	}
	budgetTokens := compactionBudgetTokens(plan.ContextWindowSize)
	estimatedTokens := estimateCompiledPromptTokens(compiled)
	if budgetTokens > 0 && estimatedTokens <= budgetTokens {
		return nil
	}
	message := fmt.Sprintf(
		"compaction result still exceeds context budget after rebuilding the summary (estimated=%d budget=%d)",
		estimatedTokens,
		budgetTokens,
	)
	if plan.PreserveCurrentTurnInputs {
		message = fmt.Sprintf(
			"compaction result still exceeds context budget after preserving the current user input (estimated=%d budget=%d)",
			estimatedTokens,
			budgetTokens,
		)
	}
	return compactionTerminalError{
		code:    compactionOverflowTerminalCode,
		message: message,
	}
}

func compactionContextWindowSize(conversation *ConversationFile) int64 {
	if conversation == nil {
		return projectedConversationMaxTokens
	}
	if conversation.TokenDetailsMaxTokens > 0 {
		return int64(conversation.TokenDetailsMaxTokens)
	}
	return projectedConversationMaxTokens
}

func (service *Service) resolveCompactionReserveTokens(modelID string) int64 {
	_ = service
	_ = modelID
	return compactionAutoReserveTokens
}

func compactionReserveTokens(windowSize int64) int64 {
	if windowSize <= 0 {
		return compactionAutoReserveTokens
	}
	proportional := windowSize / 10
	if proportional < compactionAutoReserveTokens {
		return compactionAutoReserveTokens
	}
	return proportional
}

func compactionBudgetTokens(windowSize int64) int64 {
	budget := windowSize - compactionReserveTokens(windowSize)
	if budget < 0 {
		return 0
	}
	return budget
}

func parseManualCompactionRequest(userMessage *agentv1.UserMessage) (string, bool) {
	if userMessage == nil {
		return "", false
	}
	userText := strings.TrimSpace(userMessage.GetText())
	if instruction, ok := parseManualCompactionDirective(userText); ok {
		return instruction, true
	}
	if userText != "" {
		return "", false
	}
	selectedContext := userMessage.GetSelectedContext()
	if selectedContext == nil {
		return "", false
	}
	for _, command := range selectedContext.GetCursorCommands() {
		if !isCursorSummarizeCommand(command) {
			continue
		}
		instruction, _ := parseManualCompactionDirective(command.GetContent())
		return instruction, true
	}
	return "", false
}

func streamManualCompactionDirective(stream *ActiveStream) (string, bool) {
	if stream == nil {
		return "", false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.ManualCompaction.Requested {
		return strings.TrimSpace(stream.ManualCompaction.Instruction), true
	}
	return parseManualCompactionDirective(stream.LatestUserText)
}

func isCursorSummarizeCommand(command *agentv1.SelectedCursorCommand) bool {
	if command == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(command.GetName()), "glass-action-summarize") {
		return true
	}
	_, ok := parseManualCompactionDirective(command.GetContent())
	return ok
}

func parseManualCompactionDirective(latestUserText string) (string, bool) {
	trimmed := strings.TrimSpace(latestUserText)
	const directive = "/summarize"
	switch {
	case trimmed == directive:
		return "", true
	case strings.HasPrefix(trimmed, directive+" "):
		return strings.TrimSpace(strings.TrimPrefix(trimmed, directive)), true
	default:
		return "", false
	}
}

type preCompactHookIdentity struct {
	ConversationID     string
	ModelID            string
	CurrentModelCallID string
}

func buildPreCompactHookRequest(stream *ActiveStream, plan *compactionPlan) *agentv1.ExecuteHookRequest {
	if stream == nil || plan == nil {
		return nil
	}
	stream.mu.Lock()
	identity := preCompactHookIdentity{
		ConversationID:     stream.ConversationID,
		ModelID:            stream.ModelID,
		CurrentModelCallID: stream.CurrentModelCallID,
	}
	stream.mu.Unlock()
	return buildPreCompactHookRequestFromSnapshot(identity, plan)
}

func buildPreCompactHookRequestFromSnapshot(identity preCompactHookIdentity, plan *compactionPlan) *agentv1.ExecuteHookRequest {
	if plan == nil {
		return nil
	}
	conversationID := identity.ConversationID
	modelID := identity.ModelID
	query := &agentv1.PreCompactRequestQuery{
		Trigger:             strings.TrimSpace(plan.Trigger),
		ContextUsagePercent: plan.ContextUsagePercent,
		ContextTokens:       plan.ContextTokens,
		ContextWindowSize:   plan.ContextWindowSize,
		MessageCount:        plan.MessageCount,
		MessagesToCompact:   plan.MessagesToCompact,
		IsFirstCompaction:   plan.IsFirstCompaction,
		ConversationId:      &conversationID,
		Model:               &modelID,
	}
	if generationID := strings.TrimSpace(identity.CurrentModelCallID); generationID != "" {
		query.GenerationId = &generationID
	}
	return &agentv1.ExecuteHookRequest{
		Request: &agentv1.ExecuteHookRequest_PreCompact{
			PreCompact: query,
		},
	}
}

func newPendingCompaction(plan *compactionPlan) *PendingCompaction {
	if plan == nil {
		return nil
	}
	clonedTurns := append([]compactedTurnSummary(nil), plan.CompactedTurns...)
	return &PendingCompaction{
		Trigger:                   plan.Trigger,
		ContextTokens:             plan.ContextTokens,
		CompiledTokensBefore:      plan.CompiledTokensBefore,
		ForcedOverflowRecovery:    plan.ForcedOverflowRecovery,
		ContextWindowSize:         plan.ContextWindowSize,
		ContextUsagePercent:       plan.ContextUsagePercent,
		ReserveTokens:             plan.ReserveTokens,
		MessageCount:              plan.MessageCount,
		MessagesToCompact:         plan.MessagesToCompact,
		CompactTurnCount:          plan.CompactTurnCount,
		IsFirstCompaction:         plan.IsFirstCompaction,
		ExistingSummary:           plan.ExistingSummary,
		CompactedTurns:            clonedTurns,
		ManualInstruction:         plan.ManualInstruction,
		RequestSource:             plan.RequestSource,
		CurrentTurnSeq:            plan.CurrentTurnSeq,
		CurrentRequestID:          plan.CurrentRequestID,
		CurrentUserText:           plan.CurrentUserText,
		PreserveCurrentTurnInputs: plan.PreserveCurrentTurnInputs,
		HomologousPrefixFrozen:    plan.HomologousPrefixFrozen,
		FrozenPrefixStart:         plan.FrozenPrefixStart,
		FrozenPrefixEnd:           plan.FrozenPrefixEnd,
		FrozenPrefixEntries:       cloneFrozenHistoryEntries(plan.FrozenPrefixEntries),
		NativeArchiveSource:       cloneNativeArchiveSource(plan.NativeArchiveSource),
		Layout:                    cloneCompactionLayout(plan.Layout),
	}
}

func clonePendingCompaction(plan *PendingCompaction) *PendingCompaction {
	if plan == nil {
		return nil
	}
	clonedTurns := append([]compactedTurnSummary(nil), plan.CompactedTurns...)
	return &PendingCompaction{
		Trigger:                   plan.Trigger,
		ContextTokens:             plan.ContextTokens,
		CompiledTokensBefore:      plan.CompiledTokensBefore,
		ForcedOverflowRecovery:    plan.ForcedOverflowRecovery,
		ContextWindowSize:         plan.ContextWindowSize,
		ContextUsagePercent:       plan.ContextUsagePercent,
		ReserveTokens:             plan.ReserveTokens,
		MessageCount:              plan.MessageCount,
		MessagesToCompact:         plan.MessagesToCompact,
		CompactTurnCount:          plan.CompactTurnCount,
		IsFirstCompaction:         plan.IsFirstCompaction,
		ExistingSummary:           plan.ExistingSummary,
		CompactedTurns:            clonedTurns,
		ManualInstruction:         plan.ManualInstruction,
		RequestSource:             plan.RequestSource,
		CurrentTurnSeq:            plan.CurrentTurnSeq,
		CurrentRequestID:          plan.CurrentRequestID,
		CurrentUserText:           plan.CurrentUserText,
		PreserveCurrentTurnInputs: plan.PreserveCurrentTurnInputs,
		HookMessage:               plan.HookMessage,
		SummaryModelCallID:        plan.SummaryModelCallID,
		StartedAt:                 plan.StartedAt,
		HomologousPrefixFrozen:    plan.HomologousPrefixFrozen,
		FrozenPrefixStart:         plan.FrozenPrefixStart,
		FrozenPrefixEnd:           plan.FrozenPrefixEnd,
		FrozenPrefixEntries:       cloneFrozenHistoryEntries(plan.FrozenPrefixEntries),
		NativeArchiveSource:       cloneNativeArchiveSource(plan.NativeArchiveSource),
		Layout:                    cloneCompactionLayout(plan.Layout),
	}
}

func cloneCompactionPlanBase(base *compactionPlan) compactionPlan {
	if base == nil {
		return compactionPlan{}
	}
	return compactionPlan{
		Trigger:                   base.Trigger,
		ContextTokens:             base.ContextTokens,
		CompiledTokensBefore:      base.CompiledTokensBefore,
		ForcedOverflowRecovery:    base.ForcedOverflowRecovery,
		ContextWindowSize:         base.ContextWindowSize,
		ContextUsagePercent:       base.ContextUsagePercent,
		ReserveTokens:             base.ReserveTokens,
		MessageCount:              base.MessageCount,
		MessagesToCompact:         base.MessagesToCompact,
		CompactTurnCount:          base.CompactTurnCount,
		IsFirstCompaction:         base.IsFirstCompaction,
		ExistingSummary:           base.ExistingSummary,
		CompactedTurns:            append([]compactedTurnSummary(nil), base.CompactedTurns...),
		ManualInstruction:         base.ManualInstruction,
		RequestSource:             base.RequestSource,
		CurrentTurnSeq:            base.CurrentTurnSeq,
		CurrentRequestID:          base.CurrentRequestID,
		CurrentUserText:           base.CurrentUserText,
		PreserveCurrentTurnInputs: base.PreserveCurrentTurnInputs,
		HomologousPrefixFrozen:    base.HomologousPrefixFrozen,
		FrozenPrefixStart:         base.FrozenPrefixStart,
		FrozenPrefixEnd:           base.FrozenPrefixEnd,
		FrozenPrefixEntries:       cloneFrozenHistoryEntries(base.FrozenPrefixEntries),
		NativeArchiveSource:       cloneNativeArchiveSource(base.NativeArchiveSource),
		Layout:                    cloneCompactionLayout(base.Layout),
	}
}

func cloneNativeArchiveSource(source *compactionNativeArchiveSource) *compactionNativeArchiveSource {
	if source == nil {
		return nil
	}
	cloned := *source
	return &cloned
}

func cloneFrozenHistoryEntries(entries []HistoryEntry) []HistoryEntry {
	if len(entries) == 0 {
		return nil
	}
	cloned := make([]HistoryEntry, len(entries))
	for index, entry := range entries {
		cloned[index] = entry
		if len(entry.Payload) > 0 {
			cloned[index].Payload = append(json.RawMessage(nil), entry.Payload...)
		}
	}
	return cloned
}

func freezeHomologousCompactionPlan(plan *compactionPlan, conversation *ConversationFile) error {
	if plan == nil || conversation == nil {
		return nil
	}
	start, end, err := homologousCompactionPrefixBounds(conversation.Entries, plan)
	if err != nil {
		return err
	}
	plan.HomologousPrefixFrozen = true
	plan.FrozenPrefixStart = start
	plan.FrozenPrefixEnd = end
	plan.FrozenPrefixEntries = cloneFrozenHistoryEntries(conversation.Entries[start:end])
	freezeCompactionLayout(conversation.Entries, plan)
	plan.CompactedTurns = compactedTurnsFromCanonicalPrefix(conversation.Entries, start, end)
	plan.CompactTurnCount = clampInt64ToInt32(int64(len(plan.CompactedTurns)))
	plan.MessagesToCompact = ordinaryPromptCountInPrefix(conversation.Entries, start, end)
	plan.NativeArchiveSource = nil
	_, total, err := nativeCoreMessagesFromCanonicalPrefix(conversation.Entries, start, end, nil)
	if err != nil {
		return nil
	}
	oldSummaryCount := uint32(0)
	if strings.TrimSpace(plan.ExistingSummary) != "" {
		oldSummaryCount = 1
	}
	actual := oldSummaryCount + uint32(total)
	plan.NativeArchiveSource = &compactionNativeArchiveSource{
		PrefixStart:    start,
		PrefixEnd:      end,
		CandidateCount: actual,
		ActualCount:    actual,
		WindowTail:     0,
	}
	return nil
}

func homologousCompactionPrefixBounds(entries []HistoryEntry, plan *compactionPlan) (int, int, error) {
	if plan == nil {
		return 0, 0, fmt.Errorf("compaction prefix missing plan")
	}
	prevTail := 0
	latestSummary := latestCompactionSummaryIndex(entries)
	if latestSummary >= 0 {
		payload, err := decodeCompactionSummaryPayload(entries[latestSummary].Payload)
		if err != nil {
			return 0, 0, err
		}
		source, err := parseNativeArchiveSource(payload.NativeArchiveSource)
		if err != nil {
			return 0, 0, err
		}
		layout, _, err := validateCompactionLayout(entries, latestSummary, payload)
		if err != nil {
			return 0, 0, err
		}
		if layout != nil {
			prevTail = layout.PrefixEnd
		} else if source != nil {
			prevTail = source.PrefixEnd
		} else {
			preservedPrev := map[int]struct{}{}
			if payload.PreserveCurrentTurnInputs {
				prefix := entries[:latestSummary]
				latestToolCallID := latestCompletedToolCallIDForTurn(prefix, payload.CurrentTurnSeq, payload.CurrentRequestID)
				preservedPrev = autoCompactionPreservedEntryIndexes(prefix, payload.CurrentTurnSeq, payload.CurrentRequestID, latestToolCallID)
			}
			prevTail = continuousTailStartIndex(entries, latestSummary, preservedPrev)
		}
	}
	preserved := map[int]struct{}{}
	if plan.PreserveCurrentTurnInputs {
		latestToolCallID := latestCompletedToolCallIDForTurn(entries, plan.CurrentTurnSeq, plan.CurrentRequestID)
		preserved = autoCompactionPreservedEntryIndexes(entries, plan.CurrentTurnSeq, plan.CurrentRequestID, latestToolCallID)
	}
	thisTail := continuousTailStartIndex(entries, len(entries), preserved)
	if plan.PreserveCurrentTurnInputs && latestCompletedToolCallIDForTurn(entries, plan.CurrentTurnSeq, plan.CurrentRequestID) != "" {
		thisTail = executionTailStart(entries, preserved, prevTail, plan.CurrentTurnSeq, plan.CurrentRequestID)
	}
	if thisTail < prevTail {
		return 0, 0, fmt.Errorf("compaction prefix inverted")
	}
	if err := ensureCompactionPrefixClosed(entries, prevTail, thisTail); err != nil {
		return 0, 0, err
	}
	return prevTail, thisTail, nil
}

func latestCompactionSummaryIndex(entries []HistoryEntry) int {
	for index := len(entries) - 1; index >= 0; index-- {
		if isCompactionSummaryKind(entries[index].Kind) {
			return index
		}
	}
	return -1
}

func compactedTurnsFromCanonicalPrefix(entries []HistoryEntry, start, end int) []compactedTurnSummary {
	if start < 0 || end > len(entries) || start >= end {
		return nil
	}
	dropped := canceledReplayDroppedIndexes(entries)
	turnOrder := make([]int64, 0)
	grouped := make(map[int64][]HistoryEntry)
	for index := start; index < end; index++ {
		if _, skip := dropped[index]; skip {
			continue
		}
		entry := entries[index]
		if isCompactionSummaryKind(entry.Kind) || !isOrdinaryPromptReplayEntryKind(entry.Kind) {
			continue
		}
		if _, ok := grouped[entry.TurnSeq]; !ok {
			turnOrder = append(turnOrder, entry.TurnSeq)
		}
		grouped[entry.TurnSeq] = append(grouped[entry.TurnSeq], entry)
	}
	turns := make([]compactedTurnSummary, 0, len(turnOrder))
	for _, turnSeq := range turnOrder {
		if candidate, ok := buildContextTurnCompactionCandidate(grouped[turnSeq]); ok {
			turns = append(turns, candidate.Summary)
		}
	}
	return turns
}

func ordinaryPromptCountInPrefix(entries []HistoryEntry, start, end int) int32 {
	dropped := canceledReplayDroppedIndexes(entries)
	count := int32(0)
	for index := start; index < end; index++ {
		if _, skip := dropped[index]; skip {
			continue
		}
		if isOrdinaryPromptReplayEntryKind(entries[index].Kind) {
			count++
		}
	}
	return count
}

func ensureCompactionPrefixClosed(entries []HistoryEntry, start, end int) error {
	if start < 0 || end > len(entries) || start > end {
		return fmt.Errorf("compaction prefix out of range")
	}
	if err := ensureCompactionToolBoundaryClosed(entries, start); err != nil {
		return err
	}
	if err := ensureCompactionToolBoundaryClosed(entries, end); err != nil {
		return err
	}
	if start < len(entries) {
		if aligned := extendContinuousTailToNativeGroupStart(entries, start); aligned != start {
			return fmt.Errorf("compaction prefix splits a complete group")
		}
	}
	if end < len(entries) {
		if aligned := extendContinuousTailToNativeGroupStart(entries, end); aligned != end {
			return fmt.Errorf("compaction prefix splits a complete group")
		}
	}
	return nil
}

func ensureCompactionToolBoundaryClosed(entries []HistoryEntry, boundary int) error {
	if boundary <= 0 || boundary >= len(entries) {
		return nil
	}
	aligned, err := compactionToolBoundaryStart(entries, boundary)
	if err != nil {
		return err
	}
	if aligned != boundary {
		return fmt.Errorf("compaction prefix splits a complete group")
	}
	return nil
}

func parseNativeArchiveSource(raw json.RawMessage) (*compactionNativeArchiveSource, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, nil
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &keys); err != nil {
		return nil, fmt.Errorf("native checkpoint: invalid native archive source")
	}
	for _, key := range []string{"prefix_start", "prefix_end", "candidate_count", "actual_count", "window_tail"} {
		value, ok := keys[key]
		if !ok || !jsonRawStrictInteger(value) {
			return nil, fmt.Errorf("native checkpoint: invalid native archive source")
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	var source compactionNativeArchiveSource
	if err := decoder.Decode(&source); err != nil {
		return nil, fmt.Errorf("native checkpoint: invalid native archive source")
	}
	return &source, nil
}

func jsonRawStrictInteger(raw json.RawMessage) bool {
	token := bytes.TrimSpace(raw)
	if len(token) == 0 {
		return false
	}
	if token[0] == '-' {
		token = token[1:]
		if len(token) == 0 {
			return false
		}
	}
	if token[0] < '0' || token[0] > '9' {
		return false
	}
	if token[0] == '0' && len(token) != 1 {
		return false
	}
	for _, b := range token[1:] {
		if b < '0' || b > '9' {
			return false
		}
	}
	return true
}

func decodeCompactionSummaryPayload(raw json.RawMessage) (compactionSummaryEntryPayload, error) {
	var payload compactionSummaryEntryPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return compactionSummaryEntryPayload{}, fmt.Errorf("native checkpoint: invalid native archive source")
	}
	// 只有两个新版键都缺省才是旧格式；int 解码会把显式 null/0 与缺省混为一谈，
	// 因而在原始对象上检查存在性，避免损坏版本标记静默绕过冻结布局校验。
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return compactionSummaryEntryPayload{}, fmt.Errorf("invalid compaction summary payload")
	}
	_, hasVersion := fields["compaction_layout_version"]
	_, hasLayout := fields["compaction_layout"]
	if (hasVersion || hasLayout) && (!hasVersion || !hasLayout || payload.LayoutVersion != compactionLayoutVersion) {
		return compactionSummaryEntryPayload{}, fmt.Errorf("missing or unsupported compaction layout version")
	}
	return payload, nil
}

func verifyFrozenCompactionSource(conversation *ConversationFile, plan *PendingCompaction) error {
	if plan == nil || !plan.HomologousPrefixFrozen {
		return nil
	}
	if conversation == nil {
		return fmt.Errorf("compaction native archive source mismatch")
	}
	if err := validateCompactionLayouts(conversation.Entries); err != nil {
		return err
	}
	if plan.Layout != nil {
		raw, _ := json.Marshal(plan.Layout)
		payload := compactionSummaryEntryPayload{Trigger: plan.Trigger, Layout: raw, LayoutVersion: compactionLayoutVersion, CurrentTurnSeq: plan.CurrentTurnSeq, CurrentRequestID: plan.CurrentRequestID, PreserveCurrentTurnInputs: plan.PreserveCurrentTurnInputs}
		if _, _, err := validateCompactionLayout(conversation.Entries, len(conversation.Entries), payload); err != nil {
			return err
		}
	}
	start, end := plan.FrozenPrefixStart, plan.FrozenPrefixEnd
	if plan.Layout != nil && (plan.Layout.PrefixStart != start || plan.Layout.PrefixEnd != end) {
		return fmt.Errorf("compaction layout frozen range mismatch")
	}
	if start < 0 || end > len(conversation.Entries) || start > end {
		return fmt.Errorf("compaction native archive source mismatch")
	}
	if end-start != len(plan.FrozenPrefixEntries) {
		return fmt.Errorf("compaction native archive source mismatch")
	}
	for index, frozen := range plan.FrozenPrefixEntries {
		if err := frozenHistoryEntryMatches(frozen, conversation.Entries[start+index]); err != nil {
			return err
		}
	}
	if plan.NativeArchiveSource == nil {
		return nil
	}
	src := plan.NativeArchiveSource
	if src.PrefixStart != start || src.PrefixEnd != end {
		return fmt.Errorf("compaction native archive source mismatch")
	}
	_, total, err := nativeCoreMessagesFromCanonicalPrefix(conversation.Entries, src.PrefixStart, src.PrefixEnd, nil)
	if err != nil {
		return fmt.Errorf("compaction native archive source mismatch: %w", err)
	}
	oldSummaryCount := uint32(0)
	if strings.TrimSpace(plan.ExistingSummary) != "" {
		oldSummaryCount = 1
	}
	actual := oldSummaryCount + uint32(total)
	if actual != src.ActualCount || src.CandidateCount != src.ActualCount || src.WindowTail != 0 {
		return fmt.Errorf("compaction native archive source mismatch")
	}
	return nil
}

func frozenHistoryEntryMatches(frozen HistoryEntry, live HistoryEntry) error {
	if frozen.Seq != live.Seq ||
		frozen.TurnSeq != live.TurnSeq ||
		frozen.RequestID != live.RequestID ||
		frozen.ModelCallID != live.ModelCallID ||
		frozen.IdempotencyKey != live.IdempotencyKey ||
		frozen.Role != live.Role ||
		frozen.Kind != live.Kind ||
		frozen.ToolCallID != live.ToolCallID ||
		frozen.ParentToolCallID != live.ParentToolCallID ||
		!frozen.CreatedAt.Equal(live.CreatedAt) {
		return fmt.Errorf("compaction native archive source mismatch")
	}
	frozenPayload, err := stableCompactionJSON(frozen.Payload)
	if err != nil {
		return fmt.Errorf("compaction native archive source mismatch: %w", err)
	}
	livePayload, err := stableCompactionJSON(live.Payload)
	if err != nil {
		return fmt.Errorf("compaction native archive source mismatch: %w", err)
	}
	if !bytes.Equal(frozenPayload, livePayload) {
		return fmt.Errorf("compaction native archive source mismatch")
	}
	return nil
}

func stableCompactionJSON(raw json.RawMessage) ([]byte, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return []byte("null"), nil
	}
	return json.Marshal(json.RawMessage(trimmed))
}

func selectTurnsForCompaction(candidates []compactionCandidateTurn, manual bool, reclaimTokens int64) (int, int32, []compactedTurnSummary) {
	if len(candidates) <= compactionMinimumTailTurns {
		return 0, 0, nil
	}
	preferredCompactCount := len(candidates) - compactionPreferredTailTurns
	if preferredCompactCount < 0 {
		preferredCompactCount = 0
	}
	maxCompactCount := preferredCompactCount
	if maxCompactCount == 0 {
		maxCompactCount = len(candidates) - compactionMinimumTailTurns
	}
	if maxCompactCount <= 0 {
		return 0, 0, nil
	}

	selectedCount := 0
	messageCount := int32(0)
	summaries := make([]compactedTurnSummary, 0, maxCompactCount)
	if manual {
		for index := 0; index < maxCompactCount; index++ {
			selectedCount++
			messageCount += candidates[index].ReplayCount
			summaries = append(summaries, candidates[index].Summary)
		}
		return selectedCount, messageCount, summaries
	}

	requiredTokens := reclaimTokens
	if requiredTokens <= 0 {
		requiredTokens = 1
	}
	reclaimedTokens := int64(0)
	for index := 0; index < maxCompactCount; index++ {
		selectedCount++
		messageCount += candidates[index].ReplayCount
		reclaimedTokens += candidates[index].EstimatedTokens
		summaries = append(summaries, candidates[index].Summary)
		if reclaimedTokens >= requiredTokens {
			return selectedCount, messageCount, summaries
		}
	}
	for index := maxCompactCount; index < len(candidates)-compactionMinimumTailTurns; index++ {
		selectedCount++
		messageCount += candidates[index].ReplayCount
		reclaimedTokens += candidates[index].EstimatedTokens
		summaries = append(summaries, candidates[index].Summary)
		if reclaimedTokens >= requiredTokens {
			return selectedCount, messageCount, summaries
		}
	}
	if selectedCount <= 0 {
		return 0, 0, nil
	}
	return selectedCount, messageCount, summaries
}

func buildCompactionCandidates(rawTurns [][]byte) ([]compactionCandidateTurn, error) {
	candidates := make([]compactionCandidateTurn, 0, len(rawTurns))
	for _, rawTurn := range rawTurns {
		if len(rawTurn) == 0 {
			continue
		}
		turn := &agentv1.ConversationTurnStructure{}
		if err := proto.Unmarshal(rawTurn, turn); err != nil {
			return nil, fmt.Errorf("decode compacted turn candidate: %w", err)
		}
		agentTurn := turn.GetAgentConversationTurn()
		if agentTurn == nil {
			continue
		}
		replayMessages := buildReplayMessagesFromAgentTurn(agentTurn)
		candidates = append(candidates, compactionCandidateTurn{
			Summary:         buildCompactedTurnSummary(agentTurn),
			ReplayCount:     clampInt64ToInt32(int64(len(replayMessages))),
			EstimatedTokens: estimatePromptReplayMessagesTokens(replayMessages),
		})
	}
	return candidates, nil
}

func buildCurrentTurnCompactionCandidate(entries []HistoryEntry, turnSeq int64, requestID string) (compactionCandidateTurn, bool) {
	if len(entries) == 0 || turnSeq <= 0 || strings.TrimSpace(requestID) == "" {
		return compactionCandidateTurn{}, false
	}
	normalizedRequestID := strings.TrimSpace(requestID)
	latestToolCallID := latestCompletedToolCallIDForTurn(entries, turnSeq, normalizedRequestID)
	if latestToolCallID == "" {
		return compactionCandidateTurn{}, false
	}
	preservedEntryIndexes := autoCompactionPreservedEntryIndexes(entries, turnSeq, normalizedRequestID, latestToolCallID)
	summary := compactedTurnSummary{}
	replayCount := int32(0)
	estimatedTokens := int64(0)
	removedToolHistory := false
	for index, entry := range entries {
		if entry.TurnSeq != turnSeq || strings.TrimSpace(entry.RequestID) != normalizedRequestID {
			continue
		}
		if strings.TrimSpace(entry.Kind) == "user_message" && strings.TrimSpace(summary.UserText) == "" {
			summary.UserText = currentTurnUserText(entry)
		}
		if _, ok := preservedEntryIndexes[index]; ok {
			continue
		}
		switch strings.TrimSpace(entry.Kind) {
		case "assistant_text":
			if step := summarizeCurrentTurnAssistantEntry(entry); step != "" {
				summary.Steps = append(summary.Steps, step)
			}
			replayCount++
			estimatedTokens += estimateTextTokens(string(entry.Payload))
		case "tool_call":
			removedToolHistory = true
			if step := summarizeCurrentTurnToolCallEntry(entry); step != "" {
				summary.Steps = append(summary.Steps, step)
			}
			replayCount++
			estimatedTokens += estimateTextTokens(string(entry.Payload))
		case "tool_result":
			removedToolHistory = true
			if step := summarizeCurrentTurnToolResultEntry(entry); step != "" {
				summary.Steps = append(summary.Steps, step)
			}
			replayCount++
			estimatedTokens += estimateTextTokens(string(entry.Payload))
		}
	}
	if !removedToolHistory || replayCount <= 0 {
		return compactionCandidateTurn{}, false
	}
	if len(summary.Steps) == 0 {
		summary.Steps = append(summary.Steps, "tool_history=earlier current-turn tool history compacted")
	}
	return compactionCandidateTurn{
		Summary:         summary,
		ReplayCount:     replayCount,
		EstimatedTokens: estimatedTokens,
	}, true
}

func buildContextCompactionCandidates(entries []HistoryEntry, currentTurnSeq int64, currentRequestID string) []compactionCandidateTurn {
	if len(entries) == 0 {
		return nil
	}
	turnOrder := make([]int64, 0)
	grouped := make(map[int64][]HistoryEntry)
	for _, entry := range entries {
		if entry.TurnSeq <= 0 || isCompactionSummaryKind(entry.Kind) {
			continue
		}
		if entry.TurnSeq == currentTurnSeq && strings.TrimSpace(entry.RequestID) == strings.TrimSpace(currentRequestID) {
			continue
		}
		if _, ok := grouped[entry.TurnSeq]; !ok {
			turnOrder = append(turnOrder, entry.TurnSeq)
		}
		grouped[entry.TurnSeq] = append(grouped[entry.TurnSeq], entry)
	}
	candidates := make([]compactionCandidateTurn, 0, len(turnOrder))
	for _, turnSeq := range turnOrder {
		if candidate, ok := buildContextTurnCompactionCandidate(grouped[turnSeq]); ok {
			candidates = append(candidates, candidate)
		}
	}
	return candidates
}

func buildContextTurnCompactionCandidate(entries []HistoryEntry) (compactionCandidateTurn, bool) {
	if len(entries) == 0 {
		return compactionCandidateTurn{}, false
	}
	summary := compactedTurnSummary{}
	appendUser := func(text string) {
		if strings.TrimSpace(text) == "" {
			return
		}
		if summary.UserText == "" && len(summary.Steps) == 0 {
			summary.UserText = text
		} else {
			summary.Steps = append(summary.Steps, "user="+text)
		}
	}
	replayCount := int32(0)
	estimatedTokens := int64(0)
	for _, entry := range entries {
		switch strings.TrimSpace(entry.Kind) {
		case "user_message":
			appendUser(currentTurnUserText(entry))
			replayCount++
			estimatedTokens += estimateTextTokens(string(entry.Payload))
		case "assistant_text":
			if step := summarizeCurrentTurnAssistantEntry(entry); step != "" {
				summary.Steps = append(summary.Steps, step)
			}
			replayCount++
			estimatedTokens += estimateTextTokens(string(entry.Payload))
		case "tool_call":
			if step := summarizeCurrentTurnToolCallEntry(entry); step != "" {
				summary.Steps = append(summary.Steps, step)
			}
			replayCount++
			estimatedTokens += estimateTextTokens(string(entry.Payload))
		case "tool_result":
			if step := summarizeCurrentTurnToolResultEntry(entry); step != "" {
				summary.Steps = append(summary.Steps, step)
			}
			replayCount++
			estimatedTokens += estimateTextTokens(string(entry.Payload))
		case "model_message":
			var payload modelMessageEntryPayload
			if json.Unmarshal(entry.Payload, &payload) != nil {
				continue
			}
			switch strings.TrimSpace(payload.Message.Role) {
			case "user":
				appendUser(truncateCompactionText(payload.Message.Content, compactionTurnSnippetMaxChars/3))
			case "assistant":
				if text := truncateCompactionText(payload.Message.Content, compactionTurnSnippetMaxChars/3); text != "" {
					summary.Steps = append(summary.Steps, "assistant="+text)
				}
			case "tool":
				if text := truncateCompactionText(payload.Message.Content, compactionTurnSnippetMaxChars/3); text != "" {
					summary.Steps = append(summary.Steps, firstNonEmpty(payload.Message.Name, "tool")+"="+text)
				}
			}
			replayCount++
			estimatedTokens += estimateTextTokens(string(entry.Payload))
		}
	}
	if replayCount <= 0 || (strings.TrimSpace(summary.UserText) == "" && len(summary.Steps) == 0) {
		return compactionCandidateTurn{}, false
	}
	return compactionCandidateTurn{
		Summary:         summary,
		ReplayCount:     replayCount,
		EstimatedTokens: estimatedTokens,
	}, true
}

func countCompactableContextTurns(entries []HistoryEntry, currentTurnSeq int64, currentRequestID string) int32 {
	return clampInt64ToInt32(int64(len(buildContextCompactionCandidates(entries, currentTurnSeq, currentRequestID))))
}

func currentTurnUserText(entry HistoryEntry) string {
	userMessage := &agentv1.UserMessage{}
	if err := protojson.Unmarshal(entry.Payload, userMessage); err != nil {
		return ""
	}
	return truncateCompactionText(userMessage.GetText(), compactionTurnSnippetMaxChars/3)
}

func summarizeCurrentTurnAssistantEntry(entry HistoryEntry) string {
	var payload assistantTextPayload
	if err := json.Unmarshal(entry.Payload, &payload); err != nil {
		return ""
	}
	if text := truncateCompactionText(payload.Text, compactionTurnSnippetMaxChars/3); text != "" {
		return "assistant=" + text
	}
	if text := truncateCompactionText(payload.ReasoningContent, compactionTurnSnippetMaxChars/4); text != "" {
		return "thinking=" + text
	}
	return ""
}

func summarizeCurrentTurnToolCallEntry(entry HistoryEntry) string {
	var payload toolCallEntryPayload
	if err := json.Unmarshal(entry.Payload, &payload); err != nil {
		return ""
	}
	toolName := strings.TrimSpace(payload.ToolName)
	if toolName == "" {
		toolName = "tool_call"
	}
	return toolName + "=called"
}

func summarizeCurrentTurnToolResultEntry(entry HistoryEntry) string {
	var payload toolResultEntryPayload
	if err := json.Unmarshal(entry.Payload, &payload); err != nil {
		return ""
	}
	if len(payload.ToolCall) > 0 {
		toolCall := &agentv1.ToolCall{}
		if err := protojson.Unmarshal(payload.ToolCall, toolCall); err == nil {
			if toolName, detail := summarizeCompactedToolCall(toolCall); toolName != "" {
				return toolName + "=" + detail
			}
		}
	}
	toolName := strings.TrimSpace(payload.ToolName)
	if toolName == "" {
		toolName = "tool_result"
	}
	if result := truncateCompactionText(payload.ResultText, compactionTurnSnippetMaxChars/3); result != "" {
		return toolName + "=" + result
	}
	return toolName + "=completed"
}

func buildReplayMessagesFromAgentTurn(agentTurn *agentv1.AgentConversationTurnStructure) []promptengine.Message {
	if agentTurn == nil {
		return nil
	}
	messages := make([]promptengine.Message, 0, 4)
	if rawUser := agentTurn.GetUserMessage(); len(rawUser) > 0 {
		userMessage := &agentv1.UserMessage{}
		if err := proto.Unmarshal(rawUser, userMessage); err == nil {
			if replay, ok := promptengine.BuildUserMessageReplayMessage(userMessage); ok {
				messages = append(messages, replay)
			}
		}
	}
	for _, rawStep := range agentTurn.GetSteps() {
		if len(rawStep) == 0 {
			continue
		}
		step := &agentv1.ConversationStep{}
		if err := proto.Unmarshal(rawStep, step); err != nil {
			continue
		}
		messages = append(messages, promptengine.BuildLegacyMessagesFromConversationStep(step)...)
	}
	return messages
}

func estimatePromptReplayMessagesTokens(messages []promptengine.Message) int64 {
	total := int64(0)
	for _, message := range messages {
		total += estimateTextTokens(message.Role)
		total += estimateTextTokens(message.Content)
		total += estimatePromptContentPartsTokens(message.Content, message.ContentParts)
		total += estimateTextTokens(message.ReasoningContent)
		total += estimateTextTokens(message.ReasoningSignature)
		total += estimateTextTokens(message.ToolCallID)
		total += estimateTextTokens(message.Name)
	}
	return total
}

func buildCompactedTurnSummary(agentTurn *agentv1.AgentConversationTurnStructure) compactedTurnSummary {
	if agentTurn == nil {
		return compactedTurnSummary{}
	}
	item := compactedTurnSummary{}
	if rawUser := agentTurn.GetUserMessage(); len(rawUser) > 0 {
		userMessage := &agentv1.UserMessage{}
		if err := proto.Unmarshal(rawUser, userMessage); err == nil {
			item.UserText = truncateCompactionText(userMessage.GetText(), compactionTurnSnippetMaxChars/3)
			if imageCount := len(userMessage.GetSelectedContext().GetSelectedImages()); imageCount > 0 {
				suffix := fmt.Sprintf(" [attached_images=%d]", imageCount)
				if strings.TrimSpace(item.UserText) == "" {
					item.UserText = strings.TrimSpace(suffix)
				} else {
					item.UserText += suffix
				}
			}
		}
	}
	for _, rawStep := range agentTurn.GetSteps() {
		if len(rawStep) == 0 {
			continue
		}
		step := &agentv1.ConversationStep{}
		if err := proto.Unmarshal(rawStep, step); err != nil {
			continue
		}
		switch message := step.GetMessage().(type) {
		case *agentv1.ConversationStep_AssistantMessage:
			if text := truncateCompactionText(message.AssistantMessage.GetText(), compactionTurnSnippetMaxChars/3); text != "" {
				item.Steps = append(item.Steps, "assistant="+text)
			}
		case *agentv1.ConversationStep_ThinkingMessage:
			if text := truncateCompactionText(message.ThinkingMessage.GetText(), compactionTurnSnippetMaxChars/4); text != "" {
				item.Steps = append(item.Steps, "thinking="+text)
			}
		case *agentv1.ConversationStep_ToolCall:
			if toolName, toolDetail := summarizeCompactedToolCall(message.ToolCall); toolName != "" {
				item.Steps = append(item.Steps, toolName+"="+toolDetail)
			}
		}
	}
	return item
}

func rewriteAutoCompactionToolResultEntry(entry HistoryEntry, limitBytes int, minimal bool) (HistoryEntry, bool) {
	if strings.TrimSpace(entry.Kind) != "tool_result" {
		return entry, false
	}
	var payload toolResultEntryPayload
	if err := json.Unmarshal(entry.Payload, &payload); err != nil {
		return entry, false
	}
	toolName := firstNonEmpty(strings.TrimSpace(payload.ToolName), "tool")
	resultText := strings.TrimSpace(payload.ResultText)
	if compacted, ok := compactProjectedEditToolResultReplay(toolName, resultText); ok {
		resultText = compacted
	}
	if minimal {
		resultText = autoCompactionOmittedToolResultText(toolName)
		payload.ToolCall = nil
	} else {
		if resultText == "" {
			resultText = autoCompactionOmittedToolResultText(toolName)
		} else {
			resultText = truncateProjectedReplayText(toolName, resultText, limitBytes)
		}
		if len(payload.ToolCall) > limitBytes || len(payload.ResultText) > limitBytes {
			payload.ToolCall = nil
		}
	}
	payload.ResultText = resultText
	encoded, err := json.Marshal(payload)
	if err != nil {
		return entry, false
	}
	if bytes.Equal(bytes.TrimSpace(entry.Payload), bytes.TrimSpace(encoded)) {
		return entry, false
	}
	entry.Payload = encoded
	return entry, true
}

func autoCompactionOmittedToolResultText(toolName string) string {
	return fmt.Sprintf(
		"[%s result omitted by auto compaction because the preserved current turn still exceeded the context budget; rerun the relevant tool if exact output is needed]",
		firstNonEmpty(strings.TrimSpace(toolName), "tool"),
	)
}

func autoCompactionPreservedEntryIndexes(entries []HistoryEntry, turnSeq int64, requestID string, latestToolCallID string) map[int]struct{} {
	preserved := make(map[int]struct{})
	if len(entries) == 0 || turnSeq <= 0 {
		return preserved
	}
	normalizedRequestID := strings.TrimSpace(requestID)
	normalizedToolCallID := strings.TrimSpace(latestToolCallID)
	latestToolCallIndex := -1
	for index, entry := range entries {
		if entry.TurnSeq != turnSeq || strings.TrimSpace(entry.RequestID) != normalizedRequestID {
			continue
		}
		if shouldPreserveAutoCompactionEntry(entry, normalizedToolCallID) {
			preserved[index] = struct{}{}
		}
		if strings.TrimSpace(entry.Kind) == "tool_call" && historyEntryToolCallID(entry) == normalizedToolCallID {
			latestToolCallIndex = index
		}
	}
	if latestToolCallIndex < 0 || !toolCallEntryNeedsReasoningCarrier(entries[latestToolCallIndex]) {
		return preserved
	}
	if carrierIndex := latestAssistantReasoningCarrierIndex(entries, latestToolCallIndex, turnSeq, normalizedRequestID); carrierIndex >= 0 {
		preserved[carrierIndex] = struct{}{}
	}
	return preserved
}

func toolCallEntryNeedsReasoningCarrier(entry HistoryEntry) bool {
	if strings.TrimSpace(entry.Kind) != "tool_call" {
		return false
	}
	var payload toolCallEntryPayload
	if err := json.Unmarshal(entry.Payload, &payload); err != nil {
		return false
	}
	return strings.TrimSpace(payload.ReasoningContent) == "" || strings.TrimSpace(payload.ReasoningSignature) == ""
}

func latestAssistantReasoningCarrierIndex(entries []HistoryEntry, beforeIndex int, turnSeq int64, requestID string) int {
	if len(entries) == 0 || beforeIndex <= 0 {
		return -1
	}
	for index := beforeIndex - 1; index >= 0; index-- {
		entry := entries[index]
		if entry.TurnSeq != turnSeq || strings.TrimSpace(entry.RequestID) != strings.TrimSpace(requestID) {
			continue
		}
		switch strings.TrimSpace(entry.Kind) {
		case "assistant_text":
			var payload assistantTextPayload
			if err := json.Unmarshal(entry.Payload, &payload); err != nil {
				continue
			}
			if strings.TrimSpace(payload.ReasoningContent) != "" && strings.TrimSpace(payload.ReasoningSignature) != "" {
				return index
			}
		case "user_message", "request_context":
			return -1
		}
	}
	return -1
}

func historyEntryToolCallID(entry HistoryEntry) string {
	if toolCallID := strings.TrimSpace(entry.ToolCallID); toolCallID != "" {
		return toolCallID
	}
	switch strings.TrimSpace(entry.Kind) {
	case "tool_call":
		var payload toolCallEntryPayload
		if err := json.Unmarshal(entry.Payload, &payload); err == nil {
			return strings.TrimSpace(payload.ToolCallID)
		}
	case "tool_result":
		var payload toolResultEntryPayload
		if err := json.Unmarshal(entry.Payload, &payload); err == nil {
			return strings.TrimSpace(payload.ToolCallID)
		}
	}
	return ""
}

func shouldPreserveAutoCompactionEntry(entry HistoryEntry, latestToolCallID string) bool {
	switch strings.TrimSpace(entry.Kind) {
	case "request_context", "user_message":
		return true
	case "tool_call", "tool_result":
		toolCallID := historyEntryToolCallID(entry)
		return toolCallID != "" && toolCallID == strings.TrimSpace(latestToolCallID)
	case "metadata":
		var payload metadataPayload
		if err := json.Unmarshal(entry.Payload, &payload); err != nil {
			return false
		}
		switch strings.TrimSpace(payload.Type) {
		case "mode", "run_request":
			return true
		default:
			return false
		}
	default:
		return false
	}
}

func latestCompletedToolCallIDForTurn(entries []HistoryEntry, turnSeq int64, requestID string) string {
	normalizedRequestID := strings.TrimSpace(requestID)
	latest := ""
	for _, entry := range entries {
		if entry.TurnSeq != turnSeq || strings.TrimSpace(entry.RequestID) != normalizedRequestID {
			continue
		}
		if strings.TrimSpace(entry.Kind) != "tool_result" {
			continue
		}
		toolCallID := strings.TrimSpace(entry.ToolCallID)
		if toolCallID == "" {
			var payload toolResultEntryPayload
			if err := json.Unmarshal(entry.Payload, &payload); err == nil {
				toolCallID = strings.TrimSpace(payload.ToolCallID)
			}
		}
		if toolCallID != "" {
			latest = toolCallID
		}
	}
	return latest
}

type compactionTerminalError struct {
	code    string
	message string
}

func (err compactionTerminalError) Error() string {
	if strings.TrimSpace(err.message) != "" {
		return strings.TrimSpace(err.message)
	}
	if strings.TrimSpace(err.code) != "" {
		return strings.TrimSpace(err.code)
	}
	return "compaction failed"
}

func (err compactionTerminalError) TerminalCode() string {
	return strings.TrimSpace(err.code)
}

// isCompactionSummaryOutputLimit 识别摘要输出触顶。Responses 规范使用
// incomplete_details.reason=max_output_tokens，但部分聚合网关沿用 chat 风格的
// length；两者都只代表输出额度耗尽，摘要可安全地扩大额度重试一次。
func isCompactionSummaryOutputLimit(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errProviderLoopInterrupted) {
		return false
	}
	var terminal *modeladapter.ProviderTerminalStatusError
	if !errors.As(err, &terminal) || terminal == nil ||
		!strings.EqualFold(strings.TrimSpace(terminal.Status), "incomplete") {
		return false
	}
	for _, reason := range []string{terminal.Message, terminal.Code} {
		switch strings.ToLower(strings.TrimSpace(reason)) {
		case "max_output_tokens", "length":
			return true
		}
	}
	return false
}

func compactionSummaryFallbackReason(err error) string {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errProviderLoopInterrupted) {
		return ""
	}
	if modeladapter.IsContextOverflowError(err) {
		return "context_overflow"
	}
	if isCompactionSummaryOutputLimit(err) {
		return "output_limit"
	}
	// 摘要没有工具副作用，也尚未对客户端发布文本。仅对明确的远端故障
	// 使用本地历史生成替代摘要；不能吞掉鉴权、限流、安全拒绝和本地写入错误。
	var httpErr *modeladapter.HTTPStatusError
	if errors.As(err, &httpErr) && httpErr != nil {
		if httpErr.StatusCode >= 500 && httpErr.StatusCode <= 599 {
			return "upstream_unavailable"
		}
		if httpErr.StatusCode == 400 {
			switch httpErr.Code {
			case "unsupported_value", "unsupported_parameter", "invalid_parameter":
				switch httpErr.Param {
				case "reasoning.effort", "reasoning_effort", "max_tokens", "max_completion_tokens", "max_output_tokens":
					return "summary_parameter_unsupported"
				}
			}
		}
		return ""
	}
	if modeladapter.IsRecoverableTruncatedStreamError(err) {
		return "stream_truncated"
	}
	return ""
}

func resolveCompactionSummaryResult(plan *PendingCompaction, summaryText string, err error) (string, error) {
	if err != nil {
		if compactionSummaryFallbackReason(err) != "" {
			return buildFallbackCompactionSummary(plan), nil
		}
		return "", err
	}
	if trimmed := strings.TrimSpace(summaryText); trimmed != "" {
		return trimmed, nil
	}
	return buildFallbackCompactionSummary(plan), nil
}

func (service *Service) prepareCompactionSummaryMessages(plan *PendingCompaction) ([]modeladapter.Message, bool, error) {
	if plan == nil {
		return nil, false, nil
	}
	if plan.HomologousPrefixFrozen {
		messages, err := service.buildCompactionSummaryMessages(plan)
		if err != nil {
			return nil, false, err
		}
		budget := compactionBudgetTokens(plan.ContextWindowSize)
		estimated := estimateModelMessagesTokens(messages) + compactionSummaryOutputMaxTokens
		if budget > 0 && estimated > budget {
			// 保持冻结源及归档边界不变，不发送必定超限的摘要请求。
			// 本地替代摘要仍需通过 applyCompactionPlan 的重编译预算检查。
			return nil, true, nil
		}
		if len(messages) == 0 {
			return nil, true, nil
		}
		return messages, false, nil
	}
	budget := compactionBudgetTokens(plan.ContextWindowSize)
	turns := append([]compactedTurnSummary(nil), plan.CompactedTurns...)
	startedWithTurns := len(plan.CompactedTurns) > 0
	for {
		view := clonePendingCompaction(plan)
		view.CompactedTurns = turns
		messages, err := service.buildCompactionSummaryMessages(view)
		if err != nil {
			return nil, false, err
		}
		estimated := estimateModelMessagesTokens(messages) + compactionSummaryOutputMaxTokens
		if budget > 0 && estimated <= budget {
			if startedWithTurns && len(turns) == 0 {
				return nil, true, nil
			}
			return messages, false, nil
		}
		if len(turns) == 0 {
			return nil, true, nil
		}
		turns = turns[1:]
	}
}

func (service *Service) buildCompactionSummaryMessages(plan *PendingCompaction) ([]modeladapter.Message, error) {
	if plan == nil {
		return nil, nil
	}
	systemText, err := promptassets.ReadCompactionPrompt()
	if err != nil {
		return nil, err
	}
	systemText = strings.TrimSpace(systemText)
	if systemText == "" {
		return nil, fmt.Errorf("compaction prompt asset is empty")
	}
	sections := make([]string, 0, len(plan.CompactedTurns)+4)
	if strings.TrimSpace(plan.ExistingSummary) != "" {
		sections = append(sections, "Existing summary:\n"+strings.TrimSpace(plan.ExistingSummary))
	}
	lines := make([]string, 0, len(plan.CompactedTurns))
	for index, item := range plan.CompactedTurns {
		parts := make([]string, 0, 1+len(item.Steps))
		if strings.TrimSpace(item.UserText) != "" {
			parts = append(parts, "user="+strings.TrimSpace(item.UserText))
		}
		parts = append(parts, item.Steps...)
		if len(parts) == 0 {
			continue
		}
		lines = append(lines, fmt.Sprintf("%d. %s", index+1, strings.Join(parts, " | ")))
	}
	if len(lines) > 0 {
		sections = append(sections, "History to compact:\n"+strings.Join(lines, "\n"))
	}
	if strings.TrimSpace(plan.HookMessage) != "" {
		sections = append(sections, "Pre-compact hook guidance:\n"+strings.TrimSpace(plan.HookMessage))
	}
	if strings.TrimSpace(plan.ManualInstruction) != "" {
		sections = append(sections, "User emphasis for this manual compact:\n"+strings.TrimSpace(plan.ManualInstruction))
	}
	sections = append(sections, "Return only the replacement summary text.")
	return []modeladapter.Message{
		{Role: "system", Content: systemText},
		{Role: "user", Content: strings.Join(sections, "\n\n")},
	}, nil
}

func (service *Service) generateCompactionSummary(ctx context.Context, stream *ActiveStream, plan *PendingCompaction, modelCallID string) (string, error) {
	return service.generateCompactionSummaryAtSource(ctx, stream, streamSource{}, plan, modelCallID)
}

// generateCompactionSummaryAtSource 在异步压缩任务中沿用启动时捕获的来源代次，
// 避免换代后旧摘要任务继续驱动 provider 或向新轮写入 usage。
func (service *Service) generateCompactionSummaryAtSource(ctx context.Context, stream *ActiveStream, source streamSource, plan *PendingCompaction, modelCallID string) (string, error) {
	if service == nil || stream == nil || plan == nil {
		return "", nil
	}
	if err := providerLoopInterruptErrAtSource(ctx, stream, modelCallID, source); err != nil {
		return "", err
	}
	messages, useFallback, err := service.prepareCompactionSummaryMessages(plan)
	if err != nil {
		return "", err
	}
	if useFallback || len(messages) == 0 {
		service.recordCompactionSummaryFallbackAtSource(ctx, stream, source, modelCallID, "summary_input_budget")
		return buildFallbackCompactionSummary(plan), nil
	}
	if err := providerLoopInterruptErrAtSource(ctx, stream, modelCallID, source); err != nil {
		return "", err
	}
	text, err := service.generateCompactionSummaryAttemptAtSource(ctx, stream, source, plan, modelCallID, messages, compactionSummaryOutputMaxTokens)
	if interrupted := providerLoopInterruptErrAtSource(ctx, stream, modelCallID, source); interrupted != nil {
		return "", interrupted
	}
	if !isCompactionSummaryOutputLimit(err) {
		return text, err
	}

	// 仅重试无工具副作用的摘要请求；不放宽普通 Agent 的 output_observed 保护。
	// 重试保留同一冻结前缀，且输入与输出总量不得超过原压缩预算。
	retryMaxTokens := int64(compactionSummaryRetryMaxTokens)
	if available := compactionBudgetTokens(plan.ContextWindowSize) - estimateModelMessagesTokens(messages); available < retryMaxTokens {
		retryMaxTokens = available
	}
	stream.mu.Lock()
	requestID := stream.RequestID
	budgetInsufficient := retryMaxTokens <= compactionSummaryOutputMaxTokens
	interrupted := isTerminalStreamStatus(stream.Status) || stream.CurrentModelCallID != modelCallID || sourceRejectsLocked(stream, source) || (ctx != nil && ctx.Err() != nil)
	if interrupted {
		stream.mu.Unlock()
		return "", errProviderLoopInterrupted
	}
	if budgetInsufficient {
		stream.mu.Unlock()
		log.Printf("forwarder compaction summary fallback request_id=%s model_call_id=%s reason=output_limit_budget", requestID, modelCallID)
		return "", err
	}
	retryCallID := uuid.NewString()
	// 在切换调用标识前再次检查取消、换代与替换，避免恢复已终止或已被取代的会话。
	stream.CurrentModelCallID = retryCallID
	if stream.PendingCompaction != nil {
		stream.PendingCompaction.SummaryModelCallID = retryCallID
	}
	stream.mu.Unlock()
	plan.SummaryModelCallID = retryCallID
	log.Printf("forwarder compaction summary retry request_id=%s model_call_id=%s max_tokens=%d reason=output_limit", requestID, retryCallID, retryMaxTokens)
	text, err = service.generateCompactionSummaryAttemptAtSource(ctx, stream, source, plan, retryCallID, messages, int(retryMaxTokens))
	if interrupted := providerLoopInterruptErrAtSource(ctx, stream, retryCallID, source); interrupted != nil {
		return "", interrupted
	}
	if isCompactionSummaryOutputLimit(err) {
		log.Printf("forwarder compaction summary fallback request_id=%s model_call_id=%s reason=output_limit_exhausted", requestID, retryCallID)
	}
	return text, err
}

func (service *Service) generateCompactionSummaryAttempt(ctx context.Context, stream *ActiveStream, plan *PendingCompaction, modelCallID string, messages []modeladapter.Message, maxTokens int) (summary string, resultErr error) {
	return service.generateCompactionSummaryAttemptAtSource(ctx, stream, streamSource{}, plan, modelCallID, messages, maxTokens)
}

func (service *Service) generateCompactionSummaryAttemptAtSource(ctx context.Context, stream *ActiveStream, source streamSource, plan *PendingCompaction, modelCallID string, messages []modeladapter.Message, maxTokens int) (summary string, resultErr error) {
	started := time.Now()
	service.recordCompactionSummaryAttemptAtSource(ctx, stream, source, plan, modelCallID, "started", 0, nil)
	defer func() {
		status := "completed"
		if resultErr != nil {
			status = "failed"
			if errors.Is(resultErr, errProviderLoopInterrupted) || errors.Is(resultErr, context.Canceled) || errors.Is(resultErr, errStreamSourceSuperseded) {
				status = "canceled"
			}
		}
		service.recordCompactionSummaryAttemptAtSource(ctx, stream, source, plan, modelCallID, status, time.Since(started).Milliseconds(), resultErr)
	}()
	if hook := compactionSummaryBeforeProviderTestHook.Load(); hook != nil {
		(*hook)(stream)
	}
	stream.mu.Lock()
	if sourceRejectsLocked(stream, source) {
		stream.mu.Unlock()
		return "", errStreamSourceSuperseded
	}
	if stream.CompactionStartFailureClaimed || (ctx != nil && ctx.Err() != nil) ||
		isTerminalStreamStatus(stream.Status) || isTerminalTurnPhase(stream.Phase) {
		stream.mu.Unlock()
		return "", errProviderLoopInterrupted
	}
	expectedModelCallID := strings.TrimSpace(modelCallID)
	currentModelCallID := strings.TrimSpace(stream.CurrentModelCallID)
	if expectedModelCallID != "" && currentModelCallID != "" && currentModelCallID != expectedModelCallID {
		stream.mu.Unlock()
		return "", errProviderLoopInterrupted
	}
	requestID := stream.RequestID
	conversationID := stream.ConversationID
	turnSeq := stream.TurnSeq
	modelID := stream.ModelID
	stream.mu.Unlock()
	accumulated := ""
	usage := turnUsageSnapshot{}
	var outputLimitErr error
	err := service.provider.StartStream(ctx, ProviderRequest{
		RequestID:      requestID,
		ConversationID: conversationID,
		RunID:          requestID,
		ModelCallID:    modelCallID,
		ModelID:        modelID,
		Purpose:        purposeSummary,
		ThinkingEffort: "disabled",
		Mode:           agentv1.AgentMode_AGENT_MODE_AGENT,
		Messages:       messages,
		MaxTokens:      maxTokens,
		// 摘要必须让 provider 真正收到 4096/8192 的输出预算，不能被渠道额度省略或夹回。
		EnforceOutputLimit: true,
		CompileSummary:     fmt.Sprintf("compaction trigger=%s source=%s turns=%d messages=%d", plan.Trigger, plan.RequestSource, plan.CompactTurnCount, plan.MessagesToCompact),
		Observer:           service.recorder,
		ArtifactPaths:      &modeladapter.LLMArtifactPaths{},
	}, func(event modeladapter.ModelEvent) error {
		if err := providerLoopInterruptErrAtSource(ctx, stream, modelCallID, source); err != nil {
			return err
		}
		switch event.Kind {
		case modeladapter.ModelEventKindTextDelta:
			// 未完成的摘要不得发布为有效内容；成功后由 handleCompactionEvent 统一发布。
			accumulated += event.Text
			return nil
		case modeladapter.ModelEventKindThinkingDelta, modeladapter.ModelEventKindThinkingCompleted:
			return nil
		case modeladapter.ModelEventKindPartialToolCall, modeladapter.ModelEventKindToolCallDelta, modeladapter.ModelEventKindToolLikeCompleted:
			return fmt.Errorf("compaction summary generation must not invoke tools")
		case modeladapter.ModelEventKindTurnFinished:
			usage = turnUsageSnapshot{
				Provider:          event.Provider,
				Model:             event.Model,
				InputTokens:       event.InputTokens,
				OutputTokens:      event.OutputTokens,
				CacheReadTokens:   event.CacheReadTokens,
				CacheWriteTokens:  event.CacheWriteTokens,
				UsagePresent:      event.UsagePresent,
				CacheReadPresent:  event.CacheReadPresent,
				CacheWritePresent: event.CacheWritePresent,
			}
			switch strings.ToLower(strings.TrimSpace(event.FinishReason)) {
			case "length", "max_tokens", "max_output_tokens":
				outputLimitErr = &modeladapter.ProviderTerminalStatusError{Status: "incomplete", Code: "max_output_tokens"}
			}
			return nil
		case modeladapter.ModelEventKindProviderError:
			if event.Err != nil {
				return providerTerminalError{cause: event.Err}
			}
			return providerTerminalError{cause: fmt.Errorf("provider error")}
		default:
			return nil
		}
	})
	if err == nil {
		err = outputLimitErr
	}
	if err != nil {
		if !errors.Is(err, errProviderLoopInterrupted) {
			if usageErr := service.recordTurnUsageSnapshotAtSource(stream, source, conversationID, turnSeq, requestID, modelCallID, "provider_error", usage, safeProviderTerminalMessage(err), false); usageErr != nil {
				return "", fmt.Errorf("record compaction provider error usage: %w", usageErr)
			}
		}
		return "", err
	}
	if err := service.recordTurnUsageSnapshotAtSource(stream, source, conversationID, turnSeq, requestID, modelCallID, "completed", usage, "", false); err != nil {
		return "", fmt.Errorf("record compaction provider usage: %w", err)
	}
	return strings.TrimSpace(accumulated), nil
}

// 摘要单独标记阶段与结果，仅保留关联和状态元数据，不记录输入、摘要或上游错误正文。
func (service *Service) recordCompactionSummaryAttempt(ctx context.Context, stream *ActiveStream, plan *PendingCompaction, modelCallID, status string, durationMS int64, err error) {
	service.recordCompactionSummaryAttemptAtSource(ctx, stream, streamSource{}, plan, modelCallID, status, durationMS, err)
}

func (service *Service) recordCompactionSummaryAttemptAtSource(ctx context.Context, stream *ActiveStream, source streamSource, plan *PendingCompaction, modelCallID, status string, durationMS int64, err error) {
	if service == nil || service.debug == nil || errors.Is(err, errStreamSourceSuperseded) {
		return
	}
	requestID, conversationID, ok := streamSourceIdentitySnapshot(stream, source)
	if !ok {
		return
	}
	fields := map[string]any{
		"model_call_id": modelCallID, "phase": "compaction_summary", "status": status,
		"reason": plan.Trigger, "duration_ms": durationMS,
	}
	if status == "failed" {
		fields["status"] = "error"
		fields["error_category"] = "compaction_summary_failed"
		var httpErr *modeladapter.HTTPStatusError
		if errors.As(err, &httpErr) {
			fields["http_status"] = httpErr.StatusCode
		}
	}
	service.debug.LogRuntime(ctx, requestID, conversationID, "compaction_summary_"+status, fields)
}

func (service *Service) recordCompactionSummaryFallback(ctx context.Context, stream *ActiveStream, modelCallID, reason string) {
	service.recordCompactionSummaryFallbackAtSource(ctx, stream, streamSource{}, modelCallID, reason)
}

func (service *Service) recordCompactionSummaryFallbackAtSource(ctx context.Context, stream *ActiveStream, source streamSource, modelCallID, reason string) {
	if service == nil || service.debug == nil {
		return
	}
	requestID, conversationID, ok := streamSourceIdentitySnapshot(stream, source)
	if !ok {
		return
	}
	service.debug.LogRuntime(ctx, requestID, conversationID, "compaction_summary_fallback", map[string]any{
		"model_call_id": modelCallID, "phase": "compaction_summary", "status": "degraded",
		"reason": reason,
	})
}

func existingConversationSummaryText(conversation *ConversationFile) string {
	texts := compactionSummaryTexts(conversation)
	if len(texts) == 0 {
		return ""
	}
	return strings.TrimSpace(texts[len(texts)-1])
}

func encodeConversationSummaryBytes(summary string) []byte {
	text := strings.TrimSpace(summary)
	if text == "" {
		return nil
	}
	payload, err := proto.Marshal(&agentv1.ConversationSummary{Summary: text})
	if err != nil {
		return nil
	}
	return payload
}

func decodeCompactedTurnSummaries(rawTurns [][]byte) ([]compactedTurnSummary, error) {
	summaries := make([]compactedTurnSummary, 0, len(rawTurns))
	for _, rawTurn := range rawTurns {
		if len(rawTurn) == 0 {
			continue
		}
		turn := &agentv1.ConversationTurnStructure{}
		if err := proto.Unmarshal(rawTurn, turn); err != nil {
			return nil, fmt.Errorf("decode compacted turn: %w", err)
		}
		agentTurn := turn.GetAgentConversationTurn()
		if agentTurn == nil {
			continue
		}
		summaries = append(summaries, buildCompactedTurnSummary(agentTurn))
	}
	return summaries, nil
}

func summarizeCompactedToolCall(toolCall *agentv1.ToolCall) (string, string) {
	shape, ok := extractCompactToolCallShape(toolCall)
	if !ok {
		return "", ""
	}
	return shape.ToolName, truncateCompactionText(shape.ResultJSON, compactionTurnSnippetMaxChars/3)
}

type compactToolCallShape struct {
	ArgsJSON   string
	ToolName   string
	ResultJSON string
}

func extractCompactToolCallShape(toolCall *agentv1.ToolCall) (compactToolCallShape, bool) {
	if toolCall == nil {
		return compactToolCallShape{}, false
	}
	value := toolCall.ProtoReflect()
	oneof := value.Descriptor().Oneofs().ByName("tool")
	if oneof == nil {
		return compactToolCallShape{}, false
	}
	selected := value.WhichOneof(oneof)
	if selected == nil {
		return compactToolCallShape{}, false
	}
	selectedValue := value.Get(selected)
	if !selectedValue.IsValid() {
		return compactToolCallShape{}, false
	}
	selectedMessage := selectedValue.Message()
	if !selectedMessage.IsValid() {
		return compactToolCallShape{}, false
	}
	argsJSON, _ := extractCompactFieldJSON(selectedMessage, "args")
	resultJSON, _ := extractCompactFieldJSON(selectedMessage, "result")
	toolName := canonicalCompactToolName(string(selected.Name()), string(selectedMessage.Descriptor().Name()), argsJSON, resultJSON)
	if toolName == "" {
		return compactToolCallShape{}, false
	}
	return compactToolCallShape{
		ArgsJSON:   argsJSON,
		ToolName:   toolName,
		ResultJSON: resultJSON,
	}, true
}

func canonicalCompactToolName(fieldName string, messageName string, argsJSON string, resultJSON string) string {
	switch strings.TrimSpace(fieldName) {
	case "mcp_tool_call":
		return "CallMcpTool"
	case "read_mcp_resource_tool_call":
		return "FetchMcpResource"
	case "update_todos_tool_call":
		return "TodoWrite"
	case "read_todos_tool_call":
		return "ReadTodos"
	case "sem_search_tool_call":
		return "SemanticSearch"
	case "edit_tool_call":
		return compactEditToolName(argsJSON, resultJSON)
	}
	trimmed := strings.TrimSuffix(strings.TrimSpace(messageName), "ToolCall")
	return strings.TrimSpace(trimmed)
}

func compactEditToolName(argsJSON string, resultJSON string) string {
	if editResultJSONLooksLikeStructuredEdit(resultJSON) {
		return "Edit"
	}
	if compactEditArgsIndicateWrite(argsJSON) {
		return "Write"
	}
	return "Edit"
}

func compactEditArgsIndicateWrite(argsJSON string) bool {
	trimmed := strings.TrimSpace(argsJSON)
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return false
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(trimmed), &args); err != nil {
		return false
	}
	for _, key := range []string{"stream_content", "streamContent"} {
		if _, ok := args[key]; ok {
			return true
		}
	}
	return false
}

func editResultJSONLooksLikeStructuredEdit(resultJSON string) bool {
	trimmed := strings.TrimSpace(resultJSON)
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return false
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return false
	}
	success, ok := payload["success"].(map[string]any)
	if !ok || len(success) == 0 {
		return false
	}
	if _, ok := success["beforeFullFileContent"]; ok {
		return true
	}
	if _, ok := success["before_full_file_content"]; ok {
		return true
	}
	if _, ok := success["diffString"]; ok {
		return true
	}
	if _, ok := success["diff_string"]; ok {
		return true
	}
	return false
}

func extractCompactFieldJSON(message protoreflect.Message, fieldName string) (string, bool) {
	if !message.IsValid() {
		return "", false
	}
	field := message.Descriptor().Fields().ByName(protoreflect.Name(fieldName))
	if field == nil || !message.Has(field) {
		return "", false
	}
	value := message.Get(field)
	if !value.IsValid() {
		return "", false
	}
	child := value.Message()
	if !child.IsValid() {
		return "", false
	}
	item, ok := child.Interface().(proto.Message)
	if !ok {
		return "", false
	}
	payload, err := protojson.MarshalOptions{EmitUnpopulated: false}.Marshal(item)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(payload)), true
}

func buildCompactedConversationSummary(existingSummary string, turns []compactedTurnSummary) string {
	parts := make([]string, 0, len(turns)+1)
	if strings.TrimSpace(existingSummary) != "" {
		parts = append(parts, strings.TrimSpace(existingSummary))
	}
	for index, item := range turns {
		segments := make([]string, 0, 1+len(item.Steps))
		if strings.TrimSpace(item.UserText) != "" {
			segments = append(segments, "user="+strings.TrimSpace(item.UserText))
		}
		segments = append(segments, item.Steps...)
		if len(segments) == 0 {
			continue
		}
		parts = append(parts, fmt.Sprintf("%d. %s", index+1, strings.Join(segments, " | ")))
	}
	return truncateCompactionText(strings.Join(parts, "\n"), compactionSummaryMaxChars)
}

func estimateCompactedTurnSummariesTokens(rawTurns [][]byte) int64 {
	summaries, err := decodeCompactedTurnSummaries(rawTurns)
	if err != nil {
		return 0
	}
	total := int64(0)
	for _, item := range summaries {
		total += estimateTextTokens(item.UserText)
		for _, step := range item.Steps {
			total += estimateTextTokens(step)
		}
	}
	return total
}

func truncateCompactionText(text string, maxChars int) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || maxChars <= 0 {
		return ""
	}
	runes := []rune(trimmed)
	if len(runes) <= maxChars {
		return trimmed
	}
	return string(runes[:maxChars]) + "..."
}
