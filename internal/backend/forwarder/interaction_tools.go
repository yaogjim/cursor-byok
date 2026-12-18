package forwarder

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"cursor/gen/agentv1"
	runtimecore "cursor/internal/backend/agent/core"

	"google.golang.org/protobuf/proto"
)

// handleInteractionToolInvocation 保留给旧测试的兼容包装器。
func (service *Service) handleInteractionToolInvocation(stream *ActiveStream, invocation runtimecore.ToolInvocation) error {
	return service.handleInteractionToolInvocationAtSource(stream, handlerSourceForStream(stream), invocation)
}

func (service *Service) handleInteractionToolInvocationAtSource(stream *ActiveStream, source streamSource, invocation runtimecore.ToolInvocation) error {
	if service == nil || stream == nil {
		return fmt.Errorf("active stream is required")
	}
	if !source.bound {
		return errStreamSourceSuperseded
	}
	serverMessage, pendingInteraction, err := service.interactionBridge.OpenQuery(invocation)
	if err != nil {
		return newRecoverableToolInvocationError(err)
	}
	pendingInteraction.ModelCallID = invocation.ModelCallID
	pendingInteraction.ReasoningContent = invocation.ReasoningContent
	pendingInteraction.ReasoningSignature = invocation.ReasoningSignature
	pendingInteraction.ReasoningSignatureSource = invocation.ReasoningSignatureSource
	if pendingInteraction.OpenedAt.IsZero() {
		pendingInteraction.OpenedAt = time.Now().UTC()
	}

	stream.mu.Lock()
	if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	pendingInteraction.ProviderPass = stream.ProviderPassCount
	// 登记前复核编号冲突：与现存记录、墓碑或区间摘要重合时在发布前失败，不覆盖旧记录。
	if err := reservePendingInteractionLocked(stream, pendingInteraction); err != nil {
		stream.mu.Unlock()
		return newRecoverableToolInvocationError(err)
	}
	conversationID := stream.ConversationID
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()

	removePending := func() {
		stream.mu.Lock()
		if !sourceRejectsLocked(stream, source) && !stream.commandSupersededLocked() {
			removePendingInteractionLocked(stream, pendingInteraction.InteractionID)
			stream.UpdatedAt = time.Now().UTC()
		}
		stream.mu.Unlock()
	}
	if err := service.publishCheckpointAtSource(stream, source, conversationID); err != nil {
		removePending()
		return err
	}
	if err := service.broker.publishAtSource(stream, source, StreamEvent{Message: serverMessage}); err != nil {
		removePending()
		return err
	}
	return nil
}

func (service *Service) handleInteractionResult(intent InboundIntent) error {
	stream, ok := service.broker.Get(intent.RequestID)
	if !ok || stream == nil {
		return fmt.Errorf("request is not active: %s", intent.RequestID)
	}
	if !streamIntentGenerationMatches(stream, intent) {
		return nil
	}
	source := intentStreamSource(intent, stream)
	if !source.bound || failIfSourceSuperseded(stream, source) != nil {
		return errStreamSourceSuperseded
	}
	if intent.InteractionResponse == nil {
		return fmt.Errorf("interaction response is required")
	}
	receipt := classifyInteractionReceipt(stream, intent.InteractionResponse.GetId())
	pending, found := receipt.Pending, receipt.Verdict == receiptCurrent
	if !found {
		switch receipt.Verdict {
		case receiptRetired:
			return nil
		case receiptAmbiguous:
			// 同号既有当前项又有旧证据：无法判断属于哪一轮，不修改任何待处理项。
			logReceiptIdentity(stream, "interaction_response", receipt.Verdict, receipt.Reason, "", intent.InteractionResponse.GetId())
			return nil
		}
		logReceiptIdentity(stream, "interaction_response", receipt.Verdict, receipt.Reason, "", intent.InteractionResponse.GetId())
		return fmt.Errorf("pending interaction not found")
	}
	service.notifyCommandStage(commandStageInteractionPendingSelected, stream)
	if err := failIfSourceSuperseded(stream, source); err != nil {
		return err
	}
	if strings.TrimSpace(pending.InteractionKind) == "switch_mode" {
		return service.handleSwitchModeInteractionResult(intent, stream, source, pending)
	}
	result, err := service.interactionBridge.ApplyInteractionResponse(intent.InteractionResponse, pending)
	if err != nil {
		return err
	}
	if !markInteractionCompletedAtSource(stream, source, pending) {
		return errStreamSourceSuperseded
	}
	requestID, conversationID, turnSeq, _, ok := sourceIdentitySnapshot(stream, source)
	if !ok {
		return errStreamSourceSuperseded
	}
	toolName := strings.TrimSpace(deriveToolNameFromPendingInteraction(pending))
	if result.ToolCall != nil {
		applySwitchModeMetadata(stream, result.ToolCall)
		if err := service.appendToolResultAtSource(stream, source, result.ToolCallID, toolName, pending.ArgsJSON, result.ToolResultPayload, pending.ReasoningContent, result.ToolCall, pending.ModelCallID); err != nil {
			return err
		}
	} else if strings.TrimSpace(result.ToolResultPayload) != "" {
		if err := service.appendToolResultAtSource(stream, source, pending.ToolCallID, toolName, pending.ArgsJSON, result.ToolResultPayload, pending.ReasoningContent, nil, pending.ModelCallID); err != nil {
			return err
		}
	}
	if err := service.publishToolCallCompletedAtSource(stream, source, result.ToolCallID, pending.ModelCallID, result.ToolCall); err != nil {
		return err
	}
	if err := service.syncSummaryCarryForwardAtSource(stream, source, requestID, pending.ModelCallID); err != nil {
		return err
	}
	if err := service.publishCheckpointAtSource(stream, source, conversationID); err != nil {
		return err
	}
	if !shouldAutoResumeAfterInteraction(pending) {
		rememberPendingProviderCompletion(stream, pendingTurnCompletion{
			ConversationID: conversationID,
			RequestID:      requestID,
			TurnSeq:        turnSeq,
			ModelCallID:    pending.ModelCallID,
			ProviderPass:   pending.ProviderPass,
			Disposition:    completionDispositionCompleteAfterExternal,
		})
	}
	return service.reconcileStreamAtSource(stream, source)
}

// switchModePendingIdentityFrom 提取 pending 的完整身份，用于判断仍是同一 pending。
func switchModePendingIdentityFrom(pending runtimecore.PendingInteraction) switchModePendingIdentity {
	return switchModePendingIdentity{
		InteractionID:            pending.InteractionID,
		ProviderPass:             pending.ProviderPass,
		ModelCallID:              pending.ModelCallID,
		ToolCallID:               pending.ToolCallID,
		ArgsJSON:                 string(pending.ArgsJSON),
		InteractionKind:          pending.InteractionKind,
		ReasoningContent:         pending.ReasoningContent,
		ReasoningSignature:       pending.ReasoningSignature,
		ReasoningSignatureSource: pending.ReasoningSignatureSource,
		OpenedAt:                 pending.OpenedAt,
	}
}

func cloneSwitchModeHistoryEntries(entries []HistoryEntry) []HistoryEntry {
	if entries == nil {
		return nil
	}
	cloned := make([]HistoryEntry, len(entries))
	for index, entry := range entries {
		cloned[index] = entry
		if entry.Payload != nil {
			cloned[index].Payload = append(json.RawMessage(nil), entry.Payload...)
		}
	}
	return cloned
}

func cloneSwitchModeToolCall(toolCall *agentv1.ToolCall) *agentv1.ToolCall {
	if toolCall == nil {
		return nil
	}
	cloned, ok := proto.Clone(toolCall).(*agentv1.ToolCall)
	if !ok {
		return nil
	}
	return cloned
}

func clonePendingSwitchModeCommit(commit pendingSwitchModeCommit) pendingSwitchModeCommit {
	commit.Entries = cloneSwitchModeHistoryEntries(commit.Entries)
	commit.ToolCall = cloneSwitchModeToolCall(commit.ToolCall)
	return commit
}

// switchModeCommitBaseKey 按设计约定计算稳定基础键：
// "switch-mode:" + SHA-256(JSON 数组 [conversationID, requestID, turnSeq, interactionID, toolCallID, modelCallID])。
func switchModeCommitBaseKey(conversationID string, requestID string, turnSeq int64, interactionID string, toolCallID string, modelCallID string) string {
	payload, _ := json.Marshal([]any{conversationID, requestID, turnSeq, interactionID, toolCallID, modelCallID})
	sum := sha256.Sum256(payload)
	return "switch-mode:" + hex.EncodeToString(sum[:])
}

// parseSwitchModeInteractionResponse 严格校验 SwitchMode 响应结构；无效结构不修改任何状态。
func parseSwitchModeInteractionResponse(response *agentv1.InteractionResponse) (approved bool, err error) {
	if response == nil {
		return false, fmt.Errorf("interaction response is required")
	}
	switchResponse := response.GetSwitchModeRequestResponse()
	if switchResponse == nil {
		return false, fmt.Errorf("invalid switch mode response: switch mode payload is required")
	}
	switch item := switchResponse.GetResult().(type) {
	case *agentv1.SwitchModeRequestResponse_Approved_:
		if item == nil || item.Approved == nil {
			return false, fmt.Errorf("invalid switch mode response: approved payload is required")
		}
		return true, nil
	case *agentv1.SwitchModeRequestResponse_Rejected_:
		if item == nil || item.Rejected == nil {
			return false, fmt.Errorf("invalid switch mode response: rejected payload is required")
		}
		return false, nil
	default:
		return false, fmt.Errorf("invalid switch mode response: approved or rejected is required")
	}
}

// prepareSwitchModeCommit 在 stream.mu 内复核来源与同一 pending，读取或固定整批提交内容。
// 返回错误时不修改内存或磁盘状态；冲突重传不会覆盖已固定的 prepared batch。
func (service *Service) prepareSwitchModeCommit(stream *ActiveStream, source streamSource, pending runtimecore.PendingInteraction, approved bool, targetMode agentv1.AgentMode, targetAlias string, resultText string, resultToolCall *agentv1.ToolCall) (pendingSwitchModeCommit, error) {
	if stream == nil || !source.bound {
		return pendingSwitchModeCommit{}, errStreamSourceSuperseded
	}
	identity := switchModePendingIdentityFrom(pending)
	stream.mu.Lock()
	if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
		stream.mu.Unlock()
		return pendingSwitchModeCommit{}, errStreamSourceSuperseded
	}
	current, ok := stream.PendingInteractions[pending.InteractionID]
	if !ok || !pendingInteractionIsCurrentLocked(stream, pending.InteractionID) || switchModePendingIdentityFrom(current) != identity {
		stream.mu.Unlock()
		return pendingSwitchModeCommit{}, fmt.Errorf("pending interaction not found")
	}
	requestID := stream.RequestID
	conversationID := stream.ConversationID
	turnSeq := stream.TurnSeq
	originalMode := stream.Mode
	if normalized, err := validateSupportedActiveMode(originalMode); err == nil {
		originalMode = normalized
	}
	if existing, ok := stream.PendingSwitchModeCommits[pending.InteractionID]; ok {
		if existing.Generation != stream.Generation ||
			existing.ConversationID != conversationID ||
			existing.RequestID != requestID ||
			existing.TurnSeq != turnSeq ||
			existing.Identity != identity ||
			existing.Approved != approved ||
			existing.TargetMode != targetMode ||
			existing.ResultText != resultText {
			stream.mu.Unlock()
			return pendingSwitchModeCommit{}, fmt.Errorf("switch mode response conflict: retransmitted response differs from prepared commit")
		}
		prepared := clonePendingSwitchModeCommit(existing)
		stream.mu.Unlock()
		return prepared, nil
	}
	baseKey := switchModeCommitBaseKey(conversationID, requestID, turnSeq, pending.InteractionID, pending.ToolCallID, pending.ModelCallID)
	toolCall := cloneSwitchModeToolCall(resultToolCall)
	if toolCall == nil {
		stream.mu.Unlock()
		return pendingSwitchModeCommit{}, fmt.Errorf("switch mode response tool call is missing")
	}
	applySwitchModeMetadataFromMode(toolCall, originalMode)
	entries, err := buildToolResultHistoryEntries(turnSeq, requestID, pending.ToolCallID, deriveToolNameFromPendingInteraction(current), current.ArgsJSON, resultText, current.ReasoningContent, toolCall, pending.ModelCallID, "", "")
	if err != nil {
		stream.mu.Unlock()
		return pendingSwitchModeCommit{}, err
	}
	for index := range entries {
		switch index {
		case 0:
			entries[index].IdempotencyKey = baseKey + ":result"
		case 1:
			entries[index].IdempotencyKey = baseKey + ":evidence"
		default:
			entries[index].IdempotencyKey = fmt.Sprintf("%s:evidence:%d", baseKey, index)
		}
	}
	if approved {
		modeEntry, err := newModeMetadataEntry(turnSeq, requestID, targetMode, true, ModeSourceSwitchModeTool)
		if err != nil {
			stream.mu.Unlock()
			return pendingSwitchModeCommit{}, err
		}
		modeEntry.IdempotencyKey = baseKey + ":mode"
		promptEntry := newModeChangePromptContextEntry(turnSeq, requestID, targetMode)
		promptEntry.IdempotencyKey = baseKey + ":prompt"
		entries = append(entries, modeEntry, promptEntry)
	}
	prepared := pendingSwitchModeCommit{
		Generation:     stream.Generation,
		ConversationID: conversationID,
		RequestID:      requestID,
		TurnSeq:        turnSeq,
		Approved:       approved,
		TargetMode:     targetMode,
		TargetAlias:    targetAlias,
		OriginalMode:   originalMode,
		ResultText:     resultText,
		ToolCallID:     pending.ToolCallID,
		ModelCallID:    pending.ModelCallID,
		Identity:       identity,
		Entries:        cloneSwitchModeHistoryEntries(entries),
		ToolCall:       cloneSwitchModeToolCall(toolCall),
	}
	if stream.PendingSwitchModeCommits == nil {
		stream.PendingSwitchModeCommits = make(map[string]pendingSwitchModeCommit)
	}
	stream.PendingSwitchModeCommits[pending.InteractionID] = clonePendingSwitchModeCommit(prepared)
	stream.mu.Unlock()
	return clonePendingSwitchModeCommit(prepared), nil
}

// handleSwitchModeInteractionResult 是 SwitchMode 成功/拒绝响应的专用提交分支：
// 验证响应 → 固定 prepared batch → 单次提交（onCommit 才更新内存 Mode 并移除 pending）→ 解锁后一次完成发布。
func (service *Service) handleSwitchModeInteractionResult(intent InboundIntent, stream *ActiveStream, source streamSource, pending runtimecore.PendingInteraction) error {
	approved, err := parseSwitchModeInteractionResponse(intent.InteractionResponse)
	if err != nil {
		return err
	}
	var args agentv1.SwitchModeArgs
	if err := json.Unmarshal(pending.ArgsJSON, &args); err != nil {
		return fmt.Errorf("decode switch mode args failed: %w", err)
	}
	targetMode, err := switchModeTarget(&args)
	if err != nil {
		return err
	}
	targetAlias, err := modeAlias(targetMode)
	if err != nil {
		return err
	}
	result, err := service.interactionBridge.ApplyInteractionResponse(intent.InteractionResponse, pending)
	if err != nil {
		return err
	}
	if result.ToolCall == nil {
		return fmt.Errorf("switch mode response tool call is missing")
	}
	resultText := strings.TrimSpace(result.ToolResultPayload)
	prepared, err := service.prepareSwitchModeCommit(stream, source, pending, approved, targetMode, targetAlias, resultText, result.ToolCall)
	if err != nil {
		return err
	}
	interactionID := pending.InteractionID
	entries := cloneSwitchModeHistoryEntries(prepared.Entries)
	var update func(*ConversationFile) error
	if prepared.Approved {
		targetAliasValue := prepared.TargetAlias
		update = func(item *ConversationFile) error {
			if item != nil {
				item.Mode = targetAliasValue
			}
			return nil
		}
	}
	onCommit := func() {
		if prepared.Approved {
			stream.Mode = prepared.TargetMode
		}
		removePendingInteractionLocked(stream, interactionID)
		delete(stream.PendingSwitchModeCommits, interactionID)
		stream.UpdatedAt = time.Now().UTC()
		rebuildStreamExecutionEvidenceLocked(stream)
	}
	precondition := func() (bool, error) {
		if stream.Detached || sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
			return false, nil
		}
		current, ok := stream.PendingInteractions[interactionID]
		if !ok || !pendingInteractionIsCurrentLocked(stream, interactionID) {
			return false, nil
		}
		if switchModePendingIdentityFrom(current) != prepared.Identity {
			return false, nil
		}
		stored, ok := stream.PendingSwitchModeCommits[interactionID]
		if !ok {
			return false, nil
		}
		if stored.Generation != prepared.Generation ||
			stored.ConversationID != prepared.ConversationID ||
			stored.RequestID != prepared.RequestID ||
			stored.TurnSeq != prepared.TurnSeq ||
			stored.Approved != prepared.Approved ||
			stored.TargetMode != prepared.TargetMode ||
			stored.ResultText != prepared.ResultText ||
			stored.Identity != prepared.Identity {
			return false, nil
		}
		if stream.ConversationID != prepared.ConversationID || stream.RequestID != prepared.RequestID || stream.TurnSeq != prepared.TurnSeq {
			return false, nil
		}
		return true, nil
	}
	_, applied, err := service.commitConversationEntries(stream, prepared.ConversationID, entries, prepared.Generation, true, update, onCommit, precondition)
	if err != nil {
		return err
	}
	if !applied {
		return errStreamSourceSuperseded
	}
	if err := service.publishToolCallCompletedAtSource(stream, source, prepared.ToolCallID, prepared.ModelCallID, cloneSwitchModeToolCall(prepared.ToolCall)); err != nil {
		if errors.Is(err, errStreamSourceSuperseded) {
			return err
		}
		return service.failSwitchModeCommitAfterFailure(stream, source, prepared, err)
	}
	if err := service.syncSummaryCarryForwardAtSource(stream, source, prepared.RequestID, prepared.ModelCallID); err != nil {
		if errors.Is(err, errStreamSourceSuperseded) {
			return err
		}
		return service.failSwitchModeCommitAfterFailure(stream, source, prepared, err)
	}
	if err := service.publishCheckpointAtSource(stream, source, prepared.ConversationID); err != nil {
		if errors.Is(err, errStreamSourceSuperseded) {
			return err
		}
		return service.failSwitchModeCommitAfterFailure(stream, source, prepared, err)
	}
	if !shouldAutoResumeAfterInteraction(pending) {
		if err := failIfSourceSuperseded(stream, source); err != nil {
			return err
		}
		rememberPendingProviderCompletion(stream, pendingTurnCompletion{
			ConversationID: prepared.ConversationID,
			RequestID:      prepared.RequestID,
			TurnSeq:        prepared.TurnSeq,
			ModelCallID:    prepared.ModelCallID,
			ProviderPass:   pending.ProviderPass,
			Disposition:    completionDispositionCompleteAfterExternal,
		})
	}
	if err := service.reconcileStreamAtSource(stream, source); err != nil {
		if errors.Is(err, errStreamSourceSuperseded) {
			return err
		}
		return service.failSwitchModeCommitAfterFailure(stream, source, prepared, err)
	}
	return nil
}

// failSwitchModeCommitAfterFailure 处理提交成功后的非 superseded 下游错误：
// 不回滚已提交 Mode/结果，按原 source 转入唯一失败终态；收口自身失败且非 superseded 时
// 以 broker.failAtSource 直接终止同来源作兜底，并返回原始错误。
func (service *Service) failSwitchModeCommitAfterFailure(stream *ActiveStream, source streamSource, prepared pendingSwitchModeCommit, cause error) error {
	if cause == nil || errors.Is(cause, errStreamSourceSuperseded) {
		return cause
	}
	if failureErr := service.failStreamIfNonTerminalAtSource(stream, source, "unknown", cause); failureErr != nil && !errors.Is(failureErr, errStreamSourceSuperseded) {
		if service.broker != nil {
			_ = service.broker.failAtSource(stream, source, StreamEvent{
				End:                  true,
				TerminalErrorCode:    "unknown",
				TerminalErrorMessage: strings.TrimSpace(cause.Error()),
				TerminalModelCallID:  prepared.ModelCallID,
				TerminalRequestID:    prepared.RequestID,
			})
		}
	}
	return cause
}

// applyApprovedSwitchMode 保留给旧测试的兼容包装器。
func (service *Service) applyApprovedSwitchMode(stream *ActiveStream, conversationID string, toolCall *agentv1.ToolCall) error {
	return service.applyApprovedSwitchModeAtSource(stream, handlerSourceForStream(stream), conversationID, toolCall)
}

func (service *Service) applyApprovedSwitchModeAtSource(stream *ActiveStream, source streamSource, conversationID string, toolCall *agentv1.ToolCall) error {
	switchToolCall := toolCall.GetSwitchModeToolCall()
	if switchToolCall == nil || switchToolCall.GetResult().GetSuccess() == nil {
		return nil
	}
	targetMode, err := switchModeTarget(switchToolCall.GetArgs())
	if err != nil {
		return err
	}
	targetAlias, err := modeAlias(targetMode)
	if err != nil {
		return err
	}
	if !source.bound {
		return errStreamSourceSuperseded
	}
	stream.mu.Lock()
	if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	stream.Mode = targetMode
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	_, err = service.updateConversationMetaAndCheckpointAtSource(stream, source, conversationID, func(item *ConversationFile) error {
		if item == nil {
			return nil
		}
		item.Mode = targetAlias
		return nil
	})
	return err
}

func applySwitchModeMetadata(stream *ActiveStream, toolCall *agentv1.ToolCall) {
	applySwitchModeMetadataFromMode(toolCall, currentStreamMode(stream))
}

func applySwitchModeMetadataFromMode(toolCall *agentv1.ToolCall, fromMode agentv1.AgentMode) {
	switchToolCall := toolCall.GetSwitchModeToolCall()
	if switchToolCall == nil {
		return
	}
	success := switchToolCall.GetResult().GetSuccess()
	if success == nil {
		return
	}
	if fromAlias, err := modeAlias(fromMode); err == nil {
		success.FromModeId = fromAlias
	}
}

func switchModeTarget(args *agentv1.SwitchModeArgs) (agentv1.AgentMode, error) {
	if args == nil {
		return agentv1.AgentMode_AGENT_MODE_UNSPECIFIED, fmt.Errorf("switch mode args are required")
	}
	return parseTargetModeID(args.GetTargetModeId())
}

// markInteractionCompleted 保留给旧测试的兼容包装器。
func markInteractionCompleted(stream *ActiveStream, pending runtimecore.PendingInteraction) bool {
	return markInteractionCompletedAtSource(stream, handlerSourceForStream(stream), pending)
}

// markInteractionCompletedAtSource 移除已完成的待处理交互；返回 false 表示命令来源已被换代取代，未做任何改动。
func markInteractionCompletedAtSource(stream *ActiveStream, source streamSource, pending runtimecore.PendingInteraction) bool {
	if stream == nil {
		return true
	}
	if !source.bound {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
		return false
	}
	removePendingInteractionLocked(stream, pending.InteractionID)
	stream.UpdatedAt = time.Now().UTC()
	return true
}

func deriveToolNameFromPendingInteraction(pending runtimecore.PendingInteraction) string {
	switch strings.TrimSpace(pending.InteractionKind) {
	case "ask_question":
		return "AskQuestion"
	case "create_plan":
		return "CreatePlan"
	case "web_search":
		return "WebSearch"
	case "web_fetch":
		return "WebFetch"
	case "switch_mode":
		return "SwitchMode"
	default:
		return ""
	}
}

func isInteractionTool(name string) bool {
	switch strings.TrimSpace(name) {
	case "AskQuestion", "CreatePlan", "WebSearch", "WebFetch", "SwitchMode":
		return true
	default:
		return false
	}
}

func shouldAutoResumeAfterInteraction(pending runtimecore.PendingInteraction) bool {
	switch strings.TrimSpace(pending.InteractionKind) {
	case "create_plan":
		return false
	default:
		return true
	}
}

type generateImageToolCarrier struct {
	Description         string   `json:"description,omitempty"`
	FilePath            string   `json:"file_path,omitempty"`
	ReferenceImagePaths []string `json:"reference_image_paths,omitempty"`
	ImageData           string   `json:"image_data,omitempty"`
}

func isImmediateNativeTool(name string) bool {
	switch strings.TrimSpace(name) {
	case "GenerateImage", "AwaitShell":
		return true
	default:
		return false
	}
}

// handleImmediateNativeToolInvocation 保留给旧测试的兼容包装器。
func (service *Service) handleImmediateNativeToolInvocation(stream *ActiveStream, invocation runtimecore.ToolInvocation) error {
	return service.handleImmediateNativeToolInvocationAtSource(stream, handlerSourceForStream(stream), invocation)
}

func (service *Service) handleImmediateNativeToolInvocationAtSource(stream *ActiveStream, source streamSource, invocation runtimecore.ToolInvocation) error {
	switch strings.TrimSpace(invocation.ToolName) {
	case "GenerateImage":
		return service.handleGenerateImageToolInvocationAtSource(stream, source, invocation)
	case "AwaitShell":
		return service.handleAwaitShellToolInvocationAtSource(stream, source, invocation)
	default:
		return fmt.Errorf("unsupported immediate native tool: %s", invocation.ToolName)
	}
}

// handleGenerateImageToolInvocation 保留给旧测试的兼容包装器。
func (service *Service) handleGenerateImageToolInvocation(stream *ActiveStream, invocation runtimecore.ToolInvocation) error {
	return service.handleGenerateImageToolInvocationAtSource(stream, handlerSourceForStream(stream), invocation)
}

func (service *Service) handleGenerateImageToolInvocationAtSource(stream *ActiveStream, source streamSource, invocation runtimecore.ToolInvocation) error {
	carrier, decodeErr := decodeGenerateImageToolCarrier(invocation.ArgsJSON)
	args := buildGenerateImageArgsFromCarrier(carrier)
	sanitizedInvocation := invocation
	sanitizedInvocation.ArgsJSON = encodeGenerateImageArgsForHistory(args)
	if decodeErr != nil {
		result, payload := buildGenerateImageErrorResult(decodeErr.Error())
		return service.completeImmediateToolResultAtSource(stream, source, sanitizedInvocation, payload, buildGenerateImageToolCall(args, result))
	}
	imageData, err := normalizeGenerateImageBase64(carrier.ImageData)
	if err != nil {
		result, payload := buildGenerateImageErrorResult(err.Error())
		return service.completeImmediateToolResultAtSource(stream, source, sanitizedInvocation, payload, buildGenerateImageToolCall(args, result))
	}
	result, payload := buildGenerateImageSuccessResult(args.GetFilePath(), imageData)
	if err := service.completeImmediateToolResultAtSource(stream, source, sanitizedInvocation, payload, buildGenerateImageToolCall(args, result)); err != nil {
		return err
	}
	markProviderTerminalToolInvocationAtSource(stream, source)
	return nil
}

func markProviderTerminalToolInvocation(stream *ActiveStream) {
	markProviderTerminalToolInvocationAtSource(stream, handlerSourceForStream(stream))
}

func markProviderTerminalToolInvocationAtSource(stream *ActiveStream, source streamSource) {
	if stream == nil || !source.bound {
		return
	}
	stream.mu.Lock()
	if sourceRejectsLocked(stream, source) {
		stream.mu.Unlock()
		return
	}
	stream.ProviderTerminalToolInvocation = true
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
}

func decodeGenerateImageToolCarrier(raw []byte) (generateImageToolCarrier, error) {
	var carrier generateImageToolCarrier
	if len(raw) == 0 {
		return carrier, nil
	}
	if err := json.Unmarshal(raw, &carrier); err != nil {
		return carrier, fmt.Errorf("decode GenerateImage args failed: %w", err)
	}
	carrier.Description = strings.TrimSpace(carrier.Description)
	carrier.FilePath = strings.TrimSpace(carrier.FilePath)
	carrier.ImageData = strings.TrimSpace(carrier.ImageData)
	carrier.ReferenceImagePaths = compactTrimmedStrings(carrier.ReferenceImagePaths)
	return carrier, nil
}

func compactTrimmedStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	items := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed != "" {
			items = append(items, trimmed)
		}
	}
	return items
}

func buildGenerateImageArgsFromCarrier(carrier generateImageToolCarrier) *agentv1.GenerateImageArgs {
	args := &agentv1.GenerateImageArgs{
		Description:         strings.TrimSpace(carrier.Description),
		ReferenceImagePaths: append([]string(nil), carrier.ReferenceImagePaths...),
	}
	if filePath := strings.TrimSpace(carrier.FilePath); filePath != "" {
		args.FilePath = &filePath
	}
	return args
}

func encodeGenerateImageArgsForHistory(args *agentv1.GenerateImageArgs) []byte {
	payload := map[string]any{}
	if args != nil {
		if description := strings.TrimSpace(args.GetDescription()); description != "" {
			payload["description"] = description
		}
		if filePath := strings.TrimSpace(args.GetFilePath()); filePath != "" {
			payload["file_path"] = filePath
		}
		if referenceImagePaths := compactTrimmedStrings(args.GetReferenceImagePaths()); len(referenceImagePaths) > 0 {
			payload["reference_image_paths"] = referenceImagePaths
		}
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return []byte("{}")
	}
	return encoded
}

func normalizeGenerateImageBase64(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("GenerateImage image_data is required")
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "data:image/") {
		return "", fmt.Errorf("GenerateImage image_data must be raw base64 without a data URL prefix")
	}
	compact := strings.Join(strings.Fields(trimmed), "")
	if compact == "" {
		return "", fmt.Errorf("GenerateImage image_data is required")
	}
	if _, err := base64.StdEncoding.DecodeString(compact); err != nil {
		return "", fmt.Errorf("GenerateImage image_data must be valid base64: %w", err)
	}
	return compact, nil
}

func buildGenerateImageToolCall(args *agentv1.GenerateImageArgs, result *agentv1.GenerateImageResult) *agentv1.ToolCall {
	return &agentv1.ToolCall{
		Tool: &agentv1.ToolCall_GenerateImageToolCall{
			GenerateImageToolCall: &agentv1.GenerateImageToolCall{
				Args:   args,
				Result: result,
			},
		},
	}
}

func buildGenerateImageSuccessResult(filePath string, imageData string) (*agentv1.GenerateImageResult, string) {
	trimmedFilePath := strings.TrimSpace(filePath)
	payload := fmt.Sprintf("generate image success image_data_bytes=%d", len(imageData))
	if trimmedFilePath != "" {
		payload = fmt.Sprintf("generate image success file_path=%s image_data_bytes=%d", trimmedFilePath, len(imageData))
	}
	return &agentv1.GenerateImageResult{
		Result: &agentv1.GenerateImageResult_Success{
			Success: &agentv1.GenerateImageSuccess{
				FilePath:  trimmedFilePath,
				ImageData: imageData,
			},
		},
	}, payload
}

func buildGenerateImageErrorResult(message string) (*agentv1.GenerateImageResult, string) {
	errorText := strings.TrimSpace(message)
	if errorText == "" {
		errorText = "image generation failed"
	}
	return &agentv1.GenerateImageResult{
		Result: &agentv1.GenerateImageResult_Error{
			Error: &agentv1.GenerateImageError{Error: errorText},
		},
	}, errorText
}

func isLocalStateTool(name string) bool {
	switch strings.TrimSpace(name) {
	case "TodoWrite":
		return true
	default:
		return false
	}
}

// handleLocalStateToolInvocation 保留给旧测试的兼容包装器。
func (service *Service) handleLocalStateToolInvocation(stream *ActiveStream, invocation runtimecore.ToolInvocation) error {
	return service.handleLocalStateToolInvocationAtSource(stream, handlerSourceForStream(stream), invocation)
}

func (service *Service) handleLocalStateToolInvocationAtSource(stream *ActiveStream, source streamSource, invocation runtimecore.ToolInvocation) error {
	switch strings.TrimSpace(invocation.ToolName) {
	case "TodoWrite":
		return service.handleTodoWriteToolInvocationAtSource(stream, source, invocation)
	default:
		return fmt.Errorf("unsupported local state tool: %s", invocation.ToolName)
	}
}

// handleTodoWriteToolInvocation 保留给旧测试的兼容包装器。
func (service *Service) handleTodoWriteToolInvocation(stream *ActiveStream, invocation runtimecore.ToolInvocation) error {
	return service.handleTodoWriteToolInvocationAtSource(stream, handlerSourceForStream(stream), invocation)
}

func (service *Service) handleTodoWriteToolInvocationAtSource(stream *ActiveStream, source streamSource, invocation runtimecore.ToolInvocation) error {
	decodedArgs, err := decodeUpdateTodosArgsJSONWithPresence(invocation.ArgsJSON)
	if err != nil {
		return service.completeImmediateToolResultAtSource(stream, source, invocation, summarizeUpdateTodosResult(&agentv1.UpdateTodosResult{
			Result: &agentv1.UpdateTodosResult_Error{
				Error: &agentv1.UpdateTodosError{Error: err.Error()},
			},
		}), buildUpdateTodosToolCall(&agentv1.UpdateTodosArgs{}, &agentv1.UpdateTodosResult{
			Result: &agentv1.UpdateTodosResult_Error{
				Error: &agentv1.UpdateTodosError{Error: err.Error()},
			},
		}))
	}
	args := decodedArgs.Args
	conversation, _, _, err := service.snapshotCheckpointConversation(stream)
	if err != nil {
		return err
	}
	structuredState, err := projectConversationStructuredState(conversation)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	applyMerge := shouldMergeTodoUpdate(args, decodedArgs.MergeSet, structuredState.Todos)
	args.Merge = applyMerge
	var nextTodos []*agentv1.TodoItem
	if applyMerge {
		nextTodos, err = mergeTodoItems(structuredState.Todos, args.GetTodos(), now)
	} else {
		nextTodos, err = normalizeTodoItems(args.GetTodos(), now, true)
	}
	if err != nil {
		result := buildUpdateTodosErrorResult(args, err.Error())
		return service.completeImmediateToolResultAtSource(stream, source, invocation, summarizeUpdateTodosResult(result), buildUpdateTodosToolCall(args, result))
	}
	if !applyMerge {
		if missingIDs := missingActiveTodoReplacementIDs(structuredState.Todos, nextTodos); len(missingIDs) > 0 {
			result := buildUpdateTodosErrorResult(args, unsafeTodoReplaceError(missingIDs))
			return service.completeImmediateToolResultAtSource(stream, source, invocation, summarizeUpdateTodosResult(result), buildUpdateTodosToolCall(args, result))
		}
	}
	result := &agentv1.UpdateTodosResult{
		Result: &agentv1.UpdateTodosResult_Success{
			Success: &agentv1.UpdateTodosSuccess{
				Todos:      cloneTodoItems(nextTodos),
				TotalCount: int32(len(nextTodos)),
				WasMerge:   applyMerge,
			},
		},
	}
	return service.completeImmediateToolResultAtSource(stream, source, invocation, summarizeUpdateTodosResult(result), buildUpdateTodosToolCall(args, result))
}

func shouldMergeTodoUpdate(args *agentv1.UpdateTodosArgs, mergeSet bool, existing []*agentv1.TodoItem) bool {
	if args.GetMerge() {
		return true
	}
	if mergeSet || len(existing) == 0 {
		return false
	}
	if len(missingActiveTodoReplacementIDs(existing, args.GetTodos())) > 0 {
		return true
	}
	for _, item := range args.GetTodos() {
		if item == nil {
			continue
		}
		if strings.TrimSpace(item.GetContent()) == "" {
			return true
		}
	}
	return false
}

// handleReadTodosToolInvocation 保留给旧测试的兼容包装器。
func (service *Service) handleReadTodosToolInvocation(stream *ActiveStream, invocation runtimecore.ToolInvocation) error {
	return service.handleReadTodosToolInvocationAtSource(stream, handlerSourceForStream(stream), invocation)
}

func (service *Service) handleReadTodosToolInvocationAtSource(stream *ActiveStream, source streamSource, invocation runtimecore.ToolInvocation) error {
	args, err := decodeReadTodosArgsJSON(invocation.ArgsJSON)
	if err != nil {
		return service.completeImmediateToolResultAtSource(stream, source, invocation, summarizeReadTodosResult(&agentv1.ReadTodosResult{
			Result: &agentv1.ReadTodosResult_Error{
				Error: &agentv1.ReadTodosError{Error: err.Error()},
			},
		}), buildReadTodosToolCall(&agentv1.ReadTodosArgs{}, &agentv1.ReadTodosResult{
			Result: &agentv1.ReadTodosResult_Error{
				Error: &agentv1.ReadTodosError{Error: err.Error()},
			},
		}))
	}
	conversation, _, _, err := service.snapshotCheckpointConversation(stream)
	if err != nil {
		return err
	}
	structuredState, err := projectConversationStructuredState(conversation)
	if err != nil {
		return err
	}
	filtered := filterTodoItems(structuredState.Todos, args.GetStatusFilter(), args.GetIdFilter())
	result := &agentv1.ReadTodosResult{
		Result: &agentv1.ReadTodosResult_Success{
			Success: &agentv1.ReadTodosSuccess{
				Todos:      filtered,
				TotalCount: int32(len(filtered)),
			},
		},
	}
	return service.completeImmediateToolResultAtSource(stream, source, invocation, summarizeReadTodosResult(result), buildReadTodosToolCall(args, result))
}

// completeImmediateToolResult 保留给旧测试的兼容包装器。
func (service *Service) completeImmediateToolResult(stream *ActiveStream, invocation runtimecore.ToolInvocation, resultText string, toolCall *agentv1.ToolCall) error {
	return service.completeImmediateToolResultAtSource(stream, handlerSourceForStream(stream), invocation, resultText, toolCall)
}

func (service *Service) completeImmediateToolResultAtSource(stream *ActiveStream, source streamSource, invocation runtimecore.ToolInvocation, resultText string, toolCall *agentv1.ToolCall) error {
	requestID, conversationID, _, _, ok := sourceIdentitySnapshot(stream, source)
	if !ok {
		return errStreamSourceSuperseded
	}
	if err := service.appendToolResultAtSource(stream, source, invocation.CallID, strings.TrimSpace(invocation.ToolName), invocation.ArgsJSON, resultText, invocation.ReasoningContent, toolCall, invocation.ModelCallID); err != nil {
		return err
	}
	if err := service.publishToolCallCompletedAtSource(stream, source, invocation.CallID, invocation.ModelCallID, toolCall); err != nil {
		return err
	}
	if err := service.syncSummaryCarryForwardAtSource(stream, source, requestID, invocation.ModelCallID); err != nil {
		return err
	}
	if err := service.publishCheckpointAtSource(stream, source, conversationID); err != nil {
		return err
	}
	return service.reconcileStreamAtSource(stream, source)
}
