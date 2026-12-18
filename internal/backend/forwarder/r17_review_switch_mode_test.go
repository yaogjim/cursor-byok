package forwarder

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/gen/agentv1"
	runtimecore "cursor/internal/backend/agent/core"
	modeladapter "cursor/internal/backend/agent/model"

	"google.golang.org/protobuf/encoding/protojson"
)

// 本文件覆盖 R17 审查缺陷 FIX-05 / WP-06：SwitchMode 响应的专用单批提交路径。
// 全部通过真实 actor interaction_result 响应链路或直接调用同一 handler 入口，
// 使用临时 HOME/USERPROFILE/history 与本地 provider 替身，不接触真实环境。
//
// 单批提交只约束“一次写入调用、固定幂等键与 onCommit 内存状态”，
// 不把跨 context.json / state.json 两个文件的一次写入包装成事务或断电原子性。

type r17SwitchModeSetup struct {
	harness        *r17Harness
	stream         *ActiveStream
	requestID      string
	conversationID string
	callID         string
	targetMode     string
	pending        runtimecore.PendingInteraction
	turnSeq        int64
	originalMode   agentv1.AgentMode
	originalAlias  string
	baseKey        string
	secondGate     *r17Gate
}

func r17SwitchModeSafeName(name string) string {
	replacer := strings.NewReplacer("/", "-", " ", "-", "_", "-")
	return strings.Trim(replacer.Replace(name), "-")
}

// r17SwitchModeBaseKey 用独立公式计算设计约定的稳定键：
// base = "switch-mode:" + hex(sha256(json.Marshal([]any{conversationID, requestID, turnSeq, interactionID, toolCallID, modelCallID})))
func r17SwitchModeBaseKey(t *testing.T, conversationID string, requestID string, turnSeq int64, interactionID string, toolCallID string, modelCallID string) string {
	t.Helper()
	payload, err := json.Marshal([]any{conversationID, requestID, turnSeq, interactionID, toolCallID, modelCallID})
	if err != nil {
		t.Fatalf("marshal switch-mode key identity: %v", err)
	}
	sum := sha256.Sum256(payload)
	return "switch-mode:" + hex.EncodeToString(sum[:])
}

func r17SwitchModeApprovedResponse(id uint32) *agentv1.InteractionResponse {
	return &agentv1.InteractionResponse{
		Id: id,
		Result: &agentv1.InteractionResponse_SwitchModeRequestResponse{
			SwitchModeRequestResponse: &agentv1.SwitchModeRequestResponse{
				Result: &agentv1.SwitchModeRequestResponse_Approved_{
					Approved: &agentv1.SwitchModeRequestResponse_Approved{},
				},
			},
		},
	}
}

func r17SwitchModeRejectedResponse(id uint32, reason string) *agentv1.InteractionResponse {
	return &agentv1.InteractionResponse{
		Id: id,
		Result: &agentv1.InteractionResponse_SwitchModeRequestResponse{
			SwitchModeRequestResponse: &agentv1.SwitchModeRequestResponse{
				Result: &agentv1.SwitchModeRequestResponse_Rejected_{
					Rejected: &agentv1.SwitchModeRequestResponse_Rejected{Reason: reason},
				},
			},
		},
	}
}

func r17SwitchModePendingNumber(t *testing.T, pending runtimecore.PendingInteraction) uint32 {
	t.Helper()
	parsed, err := strconv.ParseUint(strings.TrimSpace(pending.InteractionID), 10, 32)
	if err != nil {
		t.Fatalf("pending interaction id %q is not numeric: %v", pending.InteractionID, err)
	}
	return uint32(parsed)
}

func r17SwitchModeIntent(requestID, conversationID string, response *agentv1.InteractionResponse) InboundIntent {
	return InboundIntent{
		Kind:                "interaction_result",
		RequestID:           requestID,
		ConversationID:      conversationID,
		InteractionResponse: response,
	}
}

func r17SetupSwitchModePending(t *testing.T, harness *r17Harness, name, target, reasoning, prefix string) *r17SwitchModeSetup {
	t.Helper()
	safe := r17SwitchModeSafeName(name)
	requestID := "req-switch-" + safe
	conversationID := "conv-switch-" + safe
	callID := "call-switch-" + safe
	setup := &r17SwitchModeSetup{
		harness:        harness,
		requestID:      requestID,
		conversationID: conversationID,
		callID:         callID,
		targetMode:     strings.ToLower(strings.TrimSpace(target)),
	}
	t.Cleanup(func() {
		_ = harness.service.broker.Cancel(requestID, "r17 switch mode test cleanup")
	})
	// 清理按注册逆序执行：先放行 gate，再取消请求，避免 provider 卡在 gate 上。
	setup.secondGate = newR17Gate(t)
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if call >= 2 {
			setup.secondGate.arrive()
			return r17SuccessReply("post-switch-reply")(call, ctx, req, sink)
		}
		if reasoning != "" {
			if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindThinkingDelta, Text: reasoning}); err != nil {
				return err
			}
		}
		if prefix != "" {
			if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: prefix}); err != nil {
				return err
			}
		}
		argsJSON, err := json.Marshal(map[string]string{
			"target_mode_id": target,
			"tool_call_id":   callID,
			"explanation":    "synthetic switch",
		})
		if err != nil {
			return err
		}
		if err := sink(modeladapter.ModelEvent{
			Kind: modeladapter.ModelEventKindToolLikeCompleted,
			ToolInvocation: &runtimecore.ToolInvocation{
				CallID:   callID,
				ToolName: "SwitchMode",
				ArgsJSON: argsJSON,
			},
		}); err != nil {
			return err
		}
		return sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, FinishReason: "stop", UsagePresent: true})
	})
	payload := runPayload(t, conversationID, "run-"+requestID, "msg-"+requestID, "switch mode question")
	if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("BidiAppend() error = %v", err)
	}
	var pending runtimecore.PendingInteraction
	var turnSeq int64
	var originalMode agentv1.AgentMode
	r17Wait(t, 10*time.Second, "switch_mode pending interaction was not registered and settled", func() bool {
		stream, ok := harness.service.broker.Get(requestID)
		if !ok || stream == nil {
			return false
		}
		stream.mu.Lock()
		defer stream.mu.Unlock()
		if stream.ProviderActive || stream.PendingProviderCompletion == nil {
			return false
		}
		for key, item := range stream.PendingInteractions {
			if strings.TrimSpace(item.InteractionKind) != "switch_mode" {
				continue
			}
			if !pendingInteractionIsCurrentLocked(stream, key) {
				continue
			}
			pending = item
			pending.ArgsJSON = append([]byte(nil), item.ArgsJSON...)
			turnSeq = stream.TurnSeq
			originalMode = stream.Mode
			return true
		}
		return false
	})
	stream := r17Stream(t, harness, requestID)
	alias, err := modeAlias(originalMode)
	if err != nil {
		t.Fatalf("modeAlias(original mode %v) error = %v", originalMode, err)
	}
	setup.stream = stream
	setup.pending = pending
	setup.turnSeq = turnSeq
	setup.originalMode = originalMode
	setup.originalAlias = alias
	setup.baseKey = r17SwitchModeBaseKey(t, conversationID, requestID, turnSeq, pending.InteractionID, pending.ToolCallID, pending.ModelCallID)
	// pass1 在挂起 interaction 时会排队一次 checkpoint blob 写入；在派发响应前由测试
	// 通过真实 kv_result 路径确认，确保测试从无悬挂 checkpoint 的状态开始，且终端后
	// 不会因终端流不再处理 kv_result 而留下无法确认的 blob。
	r17AcknowledgeCheckpointBlobs(t, harness.service, stream)
	return setup
}

func r17SwitchModeStreamMode(stream *ActiveStream) agentv1.AgentMode {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.Mode
}

func r17SwitchModePendingState(stream *ActiveStream, interactionID string) (runtimecore.PendingInteraction, bool) {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	item, ok := stream.PendingInteractions[interactionID]
	if !ok {
		return runtimecore.PendingInteraction{}, false
	}
	if !pendingInteractionIsCurrentLocked(stream, interactionID) {
		return item, false
	}
	item.ArgsJSON = append([]byte(nil), item.ArgsJSON...)
	return item, true
}

func r17SwitchModePendingSwitchCount(stream *ActiveStream) int {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	count := 0
	for key, item := range stream.PendingInteractions {
		if strings.TrimSpace(item.InteractionKind) == "switch_mode" && pendingInteractionIsCurrentLocked(stream, key) {
			count++
		}
	}
	return count
}

func r17SwitchModePreparedCount(stream *ActiveStream) int {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return len(stream.PendingSwitchModeCommits)
}

func r17SwitchModeSetPendingArgs(t *testing.T, stream *ActiveStream, interactionID string, argsJSON []byte) {
	t.Helper()
	stream.mu.Lock()
	defer stream.mu.Unlock()
	item, ok := stream.PendingInteractions[interactionID]
	if !ok {
		t.Fatalf("pending interaction %q missing when mutating args", interactionID)
	}
	item.ArgsJSON = append([]byte(nil), argsJSON...)
	stream.PendingInteractions[interactionID] = item
}

type r17SwitchModeEventStats struct {
	completed  int
	ends       int
	failedEnds int
}

func r17SwitchModeBacklogStats(stream *ActiveStream, callID string) r17SwitchModeEventStats {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	var stats r17SwitchModeEventStats
	for _, event := range stream.Backlog {
		if event.End {
			stats.ends++
			if strings.TrimSpace(event.TerminalErrorCode) != "" || strings.TrimSpace(event.TerminalErrorMessage) != "" {
				stats.failedEnds++
			}
		}
		if event.Message == nil {
			continue
		}
		if completed := event.Message.GetInteractionUpdate().GetToolCallCompleted(); completed != nil && completed.GetCallId() == callID {
			stats.completed++
		}
	}
	return stats
}

// r17SwitchModeObserver 在存储写入观察点计数；成功写入后可触发一次性钩子。
// 观察者回调可能在 stream.mu 持有期间执行，因此钩子不得获取 stream 锁。
type r17SwitchModeObserver struct {
	store               *ConversationFileStore
	contextWrites       atomic.Int32
	stateWrites         atomic.Int32
	afterContextSuccess atomic.Pointer[func()]
	afterStateSuccess   atomic.Pointer[func()]
}

func r17InstallSwitchModeObserver(store *ConversationFileStore) *r17SwitchModeObserver {
	observer := &r17SwitchModeObserver{store: store}
	previous := store.observe
	store.observe = func(event sessionStoreIOEvent) {
		if previous != nil {
			previous(event)
		}
		if event.Stage != "write" {
			return
		}
		switch event.Category {
		case "conversation_context":
			observer.contextWrites.Add(1)
			if event.Err == nil {
				if hook := observer.afterContextSuccess.Load(); hook != nil {
					(*hook)()
				}
			}
		case "conversation_state":
			observer.stateWrites.Add(1)
			if event.Err == nil {
				if hook := observer.afterStateSuccess.Load(); hook != nil {
					(*hook)()
				}
			}
		}
	}
	return observer
}

func (o *r17SwitchModeObserver) setAfterContextSuccess(hook func()) {
	if hook == nil {
		o.afterContextSuccess.Store(nil)
		return
	}
	o.afterContextSuccess.Store(&hook)
}

func (o *r17SwitchModeObserver) setAfterStateSuccess(hook func()) {
	if hook == nil {
		o.afterStateSuccess.Store(nil)
		return
	}
	o.afterStateSuccess.Store(&hook)
}

func (o *r17SwitchModeObserver) writes() (contextWrites int32, stateWrites int32) {
	return o.contextWrites.Load(), o.stateWrites.Load()
}

type r17SwitchModeContextCapture struct {
	mu   sync.Mutex
	raws [][]byte
	err  error
}

func (c *r17SwitchModeContextCapture) record(path string) {
	body, err := os.ReadFile(path)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		if c.err == nil {
			c.err = err
		}
		return
	}
	c.raws = append(c.raws, body)
}

func (c *r17SwitchModeContextCapture) snapshots() ([][]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	copied := make([][]byte, len(c.raws))
	for i, raw := range c.raws {
		copied[i] = append([]byte(nil), raw...)
	}
	return copied, c.err
}

func r17SwitchModeCaptureContextSnapshots(observer *r17SwitchModeObserver, contextPath string) *r17SwitchModeContextCapture {
	capture := &r17SwitchModeContextCapture{}
	observer.setAfterContextSuccess(func() {
		capture.record(contextPath)
	})
	return capture
}

func r17SwitchModeRawContextItems(t *testing.T, store *ConversationFileStore, conversationID string) []HistoryEntry {
	t.Helper()
	var contextFile conversationContextFile
	if err := json.Unmarshal(cancelBatchRawFile(t, store.contextPath(conversationID)), &contextFile); err != nil {
		t.Fatalf("decode context.json: %v", err)
	}
	return contextFile.Items
}

func r17SwitchModeRawState(t *testing.T, store *ConversationFileStore, conversationID string) ConversationFile {
	t.Helper()
	var state ConversationFile
	if err := json.Unmarshal(cancelBatchRawFile(t, store.statePath(conversationID)), &state); err != nil {
		t.Fatalf("decode state.json: %v", err)
	}
	return state
}

func r17SwitchModeKeyCounts(entries []HistoryEntry, base string) (result, mode, prompt, total int) {
	for _, entry := range entries {
		if !strings.HasPrefix(entry.IdempotencyKey, "switch-mode:") {
			continue
		}
		total++
		switch entry.IdempotencyKey {
		case base + ":result":
			result++
		case base + ":mode":
			mode++
		case base + ":prompt":
			prompt++
		}
	}
	return result, mode, prompt, total
}

func r17SwitchModeEntryByKey(t *testing.T, entries []HistoryEntry, key string) HistoryEntry {
	t.Helper()
	var matches []HistoryEntry
	for _, entry := range entries {
		if entry.IdempotencyKey == key {
			matches = append(matches, entry)
		}
	}
	if len(matches) != 1 {
		t.Fatalf("entry key %q count = %d, want 1", key, len(matches))
	}
	return matches[0]
}

func r17SwitchModeAssertKeyCounts(t *testing.T, label string, entries []HistoryEntry, base string, wantResult, wantMode, wantPrompt int) {
	t.Helper()
	result, mode, prompt, total := r17SwitchModeKeyCounts(entries, base)
	wantTotal := wantResult + wantMode + wantPrompt
	if result != wantResult || mode != wantMode || prompt != wantPrompt || total != wantTotal {
		t.Fatalf("%s switch-mode key counts result=%d mode=%d prompt=%d total=%d, want result=%d mode=%d prompt=%d total=%d",
			label, result, mode, prompt, total, wantResult, wantMode, wantPrompt, wantTotal)
	}
}

func r17SwitchModeAssertToolResultEntry(t *testing.T, entry HistoryEntry, wantCallID, wantModelCallID, wantReasoning, wantResultText string, approved bool, wantTarget, wantFromAlias, wantRejectReason string) {
	t.Helper()
	if entry.Role != "tool" || entry.Kind != "tool_result" {
		t.Fatalf("result entry role/kind = %q/%q, want tool/tool_result", entry.Role, entry.Kind)
	}
	if entry.ToolCallID != wantCallID {
		t.Fatalf("result entry tool_call_id = %q, want %q", entry.ToolCallID, wantCallID)
	}
	if entry.ModelCallID != wantModelCallID {
		t.Fatalf("result entry model_call_id = %q, want %q", entry.ModelCallID, wantModelCallID)
	}
	var payload toolResultEntryPayload
	if err := json.Unmarshal(entry.Payload, &payload); err != nil {
		t.Fatalf("decode tool_result payload: %v", err)
	}
	if payload.ToolCallID != wantCallID || payload.ToolName != "SwitchMode" {
		t.Fatalf("tool_result payload id/name = %q/%q, want %q/SwitchMode", payload.ToolCallID, payload.ToolName, wantCallID)
	}
	if payload.ResultText != strings.TrimSpace(wantResultText) {
		t.Fatalf("tool_result result_text = %q, want %q", payload.ResultText, strings.TrimSpace(wantResultText))
	}
	if payload.ReasoningContent != strings.TrimSpace(wantReasoning) {
		t.Fatalf("tool_result reasoning_content = %q, want %q", payload.ReasoningContent, strings.TrimSpace(wantReasoning))
	}
	if !strings.Contains(payload.Arguments, `"target_mode_id"`) || !strings.Contains(payload.Arguments, wantCallID) {
		t.Fatalf("tool_result arguments %q missing target_mode_id or call id %q", payload.Arguments, wantCallID)
	}
	var toolCall agentv1.ToolCall
	if err := protojson.Unmarshal(payload.ToolCall, &toolCall); err != nil {
		t.Fatalf("decode tool_call payload: %v", err)
	}
	switchToolCall := toolCall.GetSwitchModeToolCall()
	if switchToolCall == nil {
		t.Fatalf("tool_call payload has no switch_mode tool call: %s", string(payload.ToolCall))
	}
	if switchToolCall.GetArgs().GetToolCallId() != wantCallID {
		t.Fatalf("tool_call args tool_call_id = %q, want %q", switchToolCall.GetArgs().GetToolCallId(), wantCallID)
	}
	if gotTarget := strings.ToLower(strings.TrimSpace(switchToolCall.GetArgs().GetTargetModeId())); gotTarget != wantTarget {
		t.Fatalf("tool_call args target_mode_id = %q, want %q", gotTarget, wantTarget)
	}
	if approved {
		success := switchToolCall.GetResult().GetSuccess()
		if success == nil {
			t.Fatalf("tool_call switch result success is nil: %s", string(payload.ToolCall))
		}
		if success.GetToModeId() != wantTarget {
			t.Fatalf("switch success to_mode_id = %q, want %q", success.GetToModeId(), wantTarget)
		}
		if success.GetFromModeId() != wantFromAlias {
			t.Fatalf("switch success from_mode_id = %q, want %q", success.GetFromModeId(), wantFromAlias)
		}
		return
	}
	rejected := switchToolCall.GetResult().GetRejected()
	if rejected == nil {
		t.Fatalf("tool_call switch result rejected is nil: %s", string(payload.ToolCall))
	}
	if rejected.GetReason() != wantRejectReason {
		t.Fatalf("switch rejected reason = %q, want %q", rejected.GetReason(), wantRejectReason)
	}
	if success := switchToolCall.GetResult().GetSuccess(); success != nil {
		t.Fatalf("rejected switch tool_call unexpectedly has success: %+v", success)
	}
}

func r17SwitchModeAssertModeMetadataEntry(t *testing.T, entry HistoryEntry, wantMode string) {
	t.Helper()
	if entry.Role != "system" || entry.Kind != "metadata" {
		t.Fatalf("mode entry role/kind = %q/%q, want system/metadata", entry.Role, entry.Kind)
	}
	var payload metadataPayload
	if err := json.Unmarshal(entry.Payload, &payload); err != nil {
		t.Fatalf("decode mode metadata payload: %v", err)
	}
	if payload.Type != "mode" {
		t.Fatalf("mode metadata type = %q, want mode", payload.Type)
	}
	if got, _ := payload.Value["mode"].(string); got != wantMode {
		t.Fatalf("mode metadata value.mode = %v, want %q", payload.Value["mode"], wantMode)
	}
	if explicit, _ := payload.Value["explicit"].(bool); !explicit {
		t.Fatalf("mode metadata value.explicit = %v, want true", payload.Value["explicit"])
	}
	if source, _ := payload.Value["source"].(string); source != string(ModeSourceSwitchModeTool) {
		t.Fatalf("mode metadata value.source = %v, want %q", payload.Value["source"], ModeSourceSwitchModeTool)
	}
}

func r17SwitchModeAssertPromptContextEntry(t *testing.T, entry HistoryEntry, wantMode string) {
	t.Helper()
	if entry.Role != "system" || entry.Kind != "prompt_context" {
		t.Fatalf("prompt entry role/kind = %q/%q, want system/prompt_context", entry.Role, entry.Kind)
	}
	var payload promptContextEntryPayload
	if err := json.Unmarshal(entry.Payload, &payload); err != nil {
		t.Fatalf("decode prompt_context payload: %v", err)
	}
	if payload.Source != "mode_change" {
		t.Fatalf("prompt_context source = %q, want mode_change", payload.Source)
	}
	if !strings.Contains(payload.Content, wantMode) {
		t.Fatalf("prompt_context content %q missing mode %q", payload.Content, wantMode)
	}
}

func r17SwitchModeAssertApprovedPersisted(t *testing.T, label string, conversation *ConversationFile, setup *r17SwitchModeSetup, wantReasoning string) {
	t.Helper()
	if conversation.Mode != setup.targetMode {
		t.Fatalf("%s persisted mode = %q, want %q", label, conversation.Mode, setup.targetMode)
	}
	r17SwitchModeAssertKeyCounts(t, label, conversation.Entries, setup.baseKey, 1, 1, 1)
	resultEntry := r17SwitchModeEntryByKey(t, conversation.Entries, setup.baseKey+":result")
	if resultEntry.TurnSeq != setup.turnSeq || resultEntry.RequestID != setup.requestID {
		t.Fatalf("%s result entry identity turn=%d request=%q, want %d/%q", label, resultEntry.TurnSeq, resultEntry.RequestID, setup.turnSeq, setup.requestID)
	}
	r17SwitchModeAssertToolResultEntry(t, resultEntry, setup.callID, setup.pending.ModelCallID, wantReasoning,
		"switch mode success to="+setup.targetMode, true, setup.targetMode, setup.originalAlias, "")
	modeEntry := r17SwitchModeEntryByKey(t, conversation.Entries, setup.baseKey+":mode")
	if modeEntry.TurnSeq != setup.turnSeq || modeEntry.RequestID != setup.requestID {
		t.Fatalf("%s mode entry identity turn=%d request=%q, want %d/%q", label, modeEntry.TurnSeq, modeEntry.RequestID, setup.turnSeq, setup.requestID)
	}
	r17SwitchModeAssertModeMetadataEntry(t, modeEntry, setup.targetMode)
	promptEntry := r17SwitchModeEntryByKey(t, conversation.Entries, setup.baseKey+":prompt")
	if promptEntry.TurnSeq != setup.turnSeq || promptEntry.RequestID != setup.requestID {
		t.Fatalf("%s prompt entry identity turn=%d request=%q, want %d/%q", label, promptEntry.TurnSeq, promptEntry.RequestID, setup.turnSeq, setup.requestID)
	}
	r17SwitchModeAssertPromptContextEntry(t, promptEntry, setup.targetMode)
}

func r17SwitchModeAssertRejectedPersisted(t *testing.T, label string, conversation *ConversationFile, setup *r17SwitchModeSetup, wantReasoning, wantRejectReason string) {
	t.Helper()
	if conversation.Mode != setup.originalAlias {
		t.Fatalf("%s persisted mode = %q, want unchanged %q", label, conversation.Mode, setup.originalAlias)
	}
	r17SwitchModeAssertKeyCounts(t, label, conversation.Entries, setup.baseKey, 1, 0, 0)
	resultEntry := r17SwitchModeEntryByKey(t, conversation.Entries, setup.baseKey+":result")
	r17SwitchModeAssertToolResultEntry(t, resultEntry, setup.callID, setup.pending.ModelCallID, wantReasoning,
		wantRejectReason, false, setup.targetMode, setup.originalAlias, wantRejectReason)
	for _, entry := range conversation.Entries {
		if entry.Kind == "prompt_context" {
			var payload promptContextEntryPayload
			if err := json.Unmarshal(entry.Payload, &payload); err == nil && payload.Source == "mode_change" {
				t.Fatalf("%s rejected switch mode unexpectedly wrote mode_change prompt_context", label)
			}
		}
	}
}

func r17SwitchModeCorruptAssistantText(t *testing.T, store *ConversationFileStore, conversationID string) {
	t.Helper()
	path := store.contextPath(conversationID)
	var contextFile conversationContextFile
	if err := json.Unmarshal(cancelBatchRawFile(t, path), &contextFile); err != nil {
		t.Fatalf("decode context.json before corrupting assistant_text: %v", err)
	}
	count := 0
	for i := range contextFile.Items {
		if strings.TrimSpace(contextFile.Items[i].Kind) == "assistant_text" {
			contextFile.Items[i].Payload = json.RawMessage(`"corrupted"`)
			count++
		}
	}
	if count == 0 {
		t.Fatal("no assistant_text entry found to corrupt for projection failure")
	}
	body, err := json.Marshal(contextFile)
	if err != nil {
		t.Fatalf("marshal corrupted context.json: %v", err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatalf("write corrupted context.json: %v", err)
	}
}

func TestR17ReviewSwitchModeCommitBeforeCompletion(t *testing.T) {
	t.Run("approved", func(t *testing.T) {
		harness := newR17Harness(t)
		const reasoning = "synthetic switch reasoning"
		setup := r17SetupSwitchModePending(t, harness, t.Name(), "plan", reasoning, "")
		observer := r17InstallSwitchModeObserver(harness.store)
		capture := r17SwitchModeCaptureContextSnapshots(observer, harness.store.contextPath(setup.conversationID))
		gate := r17StageGate(t, harness, commandStageInteractionPendingSelected)
		done := make(chan error, 1)
		response := r17SwitchModeApprovedResponse(r17SwitchModePendingNumber(t, setup.pending))
		intent := r17SwitchModeIntent(setup.requestID, setup.conversationID, response)
		go func() {
			done <- harness.service.dispatchInboundIntent(intent)
		}()
		gate.waitEntered(t, "interaction pending selected stage did not enter")

		// 提交前：pending 仍在、Mode 未改、无 completed、磁盘没有固定键条目。
		pendingBefore, ok := r17SwitchModePendingState(setup.stream, setup.pending.InteractionID)
		if !ok || string(pendingBefore.ArgsJSON) != string(setup.pending.ArgsJSON) {
			t.Fatalf("pending interaction missing or changed before commit: ok=%v", ok)
		}
		if got := r17SwitchModeStreamMode(setup.stream); got != setup.originalMode {
			t.Fatalf("stream mode changed before commit = %v, want %v", got, setup.originalMode)
		}
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 0 || stats.ends != 0 {
			t.Fatalf("backlog changed before commit: %+v", stats)
		}
		if result, mode, prompt, total := r17SwitchModeKeyCounts(r17SwitchModeRawContextItems(t, harness.store, setup.conversationID), setup.baseKey); result != 0 || mode != 0 || prompt != 0 || total != 0 {
			t.Fatalf("disk has switch-mode entries before commit: result=%d mode=%d prompt=%d total=%d", result, mode, prompt, total)
		}

		gate.open()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("interaction response dispatch error = %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("interaction response dispatch did not return")
		}
		setup.secondGate.waitEntered(t, "provider did not resume after approved switch mode commit")

		contextWrites, _ := observer.writes()
		if contextWrites < 1 {
			t.Fatalf("context writes = %d, want at least the commit batch write", contextWrites)
		}
		snapshots, err := capture.snapshots()
		if err != nil {
			t.Fatalf("capture context snapshot: %v", err)
		}
		if len(snapshots) < 1 {
			t.Fatal("no context snapshot captured for switch-mode commit")
		}
		// 提交批次必须一次性包含完整固定键集合；后续 provider resume 可能追加独立的派生 prompt_context。
		for index, raw := range snapshots {
			var snapshot conversationContextFile
			if err := json.Unmarshal(raw, &snapshot); err != nil {
				t.Fatalf("decode context snapshot %d: %v", index, err)
			}
			r17SwitchModeAssertKeyCounts(t, fmt.Sprintf("committed context snapshot %d", index), snapshot.Items, setup.baseKey, 1, 1, 1)
		}

		if got := r17SwitchModeStreamMode(setup.stream); got != agentv1.AgentMode_AGENT_MODE_PLAN {
			t.Fatalf("stream mode after commit = %v, want PLAN", got)
		}
		if count := r17SwitchModePendingSwitchCount(setup.stream); count != 0 {
			t.Fatalf("pending switch_mode count after commit = %d, want 0", count)
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
			t.Fatalf("prepared switch_mode commits after commit = %d, want 0", count)
		}
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 || stats.ends != 0 {
			t.Fatalf("backlog stats after commit = %+v, want completed=1 ends=0", stats)
		}
		if got := harness.calls.Load(); got != 2 {
			t.Fatalf("provider calls when provider blocked at resume = %d, want 2", got)
		}
		conversation := r17LoadConversation(t, harness, setup.conversationID)
		r17SwitchModeAssertApprovedPersisted(t, "fresh store approved", conversation, setup, reasoning)
		cancelBatchAssertVersionsConsistent(t, harness.reopenStore(), setup.conversationID)

		setup.secondGate.open()
		r17WaitTerminal(t, harness, setup.requestID)
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 || stats.ends != 1 || stats.failedEnds != 0 {
			t.Fatalf("backlog stats after successful resume = %+v, want completed=1 ends=1 failedEnds=0", stats)
		}
		conversationAfter := r17LoadConversation(t, harness, setup.conversationID)
		r17SwitchModeAssertApprovedPersisted(t, "fresh store after completed turn", conversationAfter, setup, reasoning)
	})

	t.Run("rejected", func(t *testing.T) {
		harness := newR17Harness(t)
		const reasoning = "synthetic rejection reasoning"
		const reason = "synthetic switch rejection"
		setup := r17SetupSwitchModePending(t, harness, t.Name(), "plan", reasoning, "")
		observer := r17InstallSwitchModeObserver(harness.store)
		response := r17SwitchModeRejectedResponse(r17SwitchModePendingNumber(t, setup.pending), reason)
		if err := harness.service.dispatchInboundIntent(r17SwitchModeIntent(setup.requestID, setup.conversationID, response)); err != nil {
			t.Fatalf("interaction response dispatch error = %v", err)
		}
		setup.secondGate.waitEntered(t, "provider did not resume after rejected switch mode commit")
		contextWrites, _ := observer.writes()
		if contextWrites != 1 {
			t.Fatalf("rejected context writes = %d, want 1", contextWrites)
		}
		if got := r17SwitchModeStreamMode(setup.stream); got != setup.originalMode {
			t.Fatalf("stream mode after rejection = %v, want unchanged %v", got, setup.originalMode)
		}
		if count := r17SwitchModePendingSwitchCount(setup.stream); count != 0 {
			t.Fatalf("pending switch_mode count after rejection = %d, want 0", count)
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
			t.Fatalf("prepared switch_mode commits after rejection = %d, want 0", count)
		}
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 || stats.ends != 0 {
			t.Fatalf("backlog stats after rejection = %+v, want completed=1 ends=0", stats)
		}
		conversation := r17LoadConversation(t, harness, setup.conversationID)
		r17SwitchModeAssertRejectedPersisted(t, "fresh store rejected", conversation, setup, reasoning, reason)
		cancelBatchAssertVersionsConsistent(t, harness.reopenStore(), setup.conversationID)

		setup.secondGate.open()
		r17WaitTerminal(t, harness, setup.requestID)
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 || stats.ends != 1 || stats.failedEnds != 0 {
			t.Fatalf("backlog stats after rejected resume = %+v, want completed=1 ends=1 failedEnds=0", stats)
		}
	})

	t.Run("invalidResponses", func(t *testing.T) {
		cases := []struct {
			name  string
			build func(id uint32) *agentv1.InteractionResponse
		}{
			{
				name:  "nilResponse",
				build: func(uint32) *agentv1.InteractionResponse { return nil },
			},
			{
				name: "wrongOneof",
				build: func(id uint32) *agentv1.InteractionResponse {
					return &agentv1.InteractionResponse{
						Id: id,
						Result: &agentv1.InteractionResponse_AskQuestionInteractionResponse{
							AskQuestionInteractionResponse: &agentv1.AskQuestionInteractionResponse{},
						},
					}
				},
			},
			{
				name: "switchResponseNilResult",
				build: func(id uint32) *agentv1.InteractionResponse {
					return &agentv1.InteractionResponse{
						Id: id,
						Result: &agentv1.InteractionResponse_SwitchModeRequestResponse{
							SwitchModeRequestResponse: &agentv1.SwitchModeRequestResponse{},
						},
					}
				},
			},
			{
				name: "approvedNilPayload",
				build: func(id uint32) *agentv1.InteractionResponse {
					return &agentv1.InteractionResponse{
						Id: id,
						Result: &agentv1.InteractionResponse_SwitchModeRequestResponse{
							SwitchModeRequestResponse: &agentv1.SwitchModeRequestResponse{
								Result: &agentv1.SwitchModeRequestResponse_Approved_{Approved: nil},
							},
						},
					}
				},
			},
			{
				name: "rejectedNilPayload",
				build: func(id uint32) *agentv1.InteractionResponse {
					return &agentv1.InteractionResponse{
						Id: id,
						Result: &agentv1.InteractionResponse_SwitchModeRequestResponse{
							SwitchModeRequestResponse: &agentv1.SwitchModeRequestResponse{
								Result: &agentv1.SwitchModeRequestResponse_Rejected_{Rejected: nil},
							},
						},
					}
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				harness := newR17Harness(t)
				setup := r17SetupSwitchModePending(t, harness, t.Name(), "plan", "invalid response reasoning", "")
				response := tc.build(r17SwitchModePendingNumber(t, setup.pending))
				err := harness.service.dispatchInboundIntent(r17SwitchModeIntent(setup.requestID, setup.conversationID, response))
				if err == nil {
					t.Fatal("invalid switch mode response dispatch error = nil, want error")
				}
				pendingAfter, ok := r17SwitchModePendingState(setup.stream, setup.pending.InteractionID)
				if !ok || string(pendingAfter.ArgsJSON) != string(setup.pending.ArgsJSON) || pendingAfter.ToolCallID != setup.pending.ToolCallID {
					t.Fatalf("invalid response changed or removed pending interaction: ok=%v tags=%+v", ok, pendingAfter)
				}
				if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
					t.Fatalf("invalid response prepared switch_mode commits = %d, want 0", count)
				}
				if got := r17SwitchModeStreamMode(setup.stream); got != setup.originalMode {
					t.Fatalf("invalid response changed stream mode = %v, want %v", got, setup.originalMode)
				}
				if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 0 || stats.ends != 0 {
					t.Fatalf("invalid response published completion/end: %+v", stats)
				}
				if got := harness.calls.Load(); got != 1 {
					t.Fatalf("provider calls after invalid response = %d, want 1", got)
				}
				conversation := r17LoadConversation(t, harness, setup.conversationID)
				if conversation.Mode != setup.originalAlias {
					t.Fatalf("invalid response changed persisted mode = %q, want %q", conversation.Mode, setup.originalAlias)
				}
				r17SwitchModeAssertKeyCounts(t, "fresh store after invalid response", conversation.Entries, setup.baseKey, 0, 0, 0)
			})
		}
	})

	t.Run("summaryFailureAfterCommit", func(t *testing.T) {
		harness := newR17Harness(t)
		const reasoning = "summary failure reasoning"
		setup := r17SetupSwitchModePending(t, harness, t.Name(), "plan", reasoning, "")
		observer := r17InstallSwitchModeObserver(harness.store)
		statePath := harness.store.statePath(setup.conversationID)
		// 在提交批次的 state 成功写入后、释放历史锁前，把磁盘 state 改成不可解码内容，
		// 让随后 summary 元数据同步在读取状态时真实失败；提交批次的 state 字节先保存，供失败后恢复检查。
		var captureMu sync.Mutex
		var committedState []byte
		var injectErr error
		var once sync.Once
		observer.setAfterStateSuccess(func() {
			once.Do(func() {
				observer.setAfterStateSuccess(nil)
				body, err := os.ReadFile(statePath)
				if err != nil {
					captureMu.Lock()
					injectErr = err
					captureMu.Unlock()
					return
				}
				captureMu.Lock()
				committedState = append([]byte(nil), body...)
				captureMu.Unlock()
				if err := os.WriteFile(statePath, []byte("{corrupt summary state"), 0o644); err != nil {
					captureMu.Lock()
					injectErr = err
					captureMu.Unlock()
				}
			})
		})
		response := r17SwitchModeApprovedResponse(r17SwitchModePendingNumber(t, setup.pending))
		err := harness.service.dispatchInboundIntent(r17SwitchModeIntent(setup.requestID, setup.conversationID, response))
		if err == nil {
			t.Fatal("summary failure dispatch error = nil, want error")
		}
		captureMu.Lock()
		gotInjectedState := append([]byte(nil), committedState...)
		gotInjectErr := injectErr
		captureMu.Unlock()
		if gotInjectErr != nil {
			t.Fatalf("capture committed state for summary failure injection: %v", gotInjectErr)
		}
		if len(gotInjectedState) == 0 {
			t.Fatal("summary failure injection did not capture committed state")
		}
		if restoreErr := os.WriteFile(statePath, gotInjectedState, 0o644); restoreErr != nil {
			t.Fatalf("restore committed state after summary failure: %v", restoreErr)
		}
		if got := r17SwitchModeStreamMode(setup.stream); got != agentv1.AgentMode_AGENT_MODE_PLAN {
			t.Fatalf("stream mode after committed summary failure = %v, want PLAN", got)
		}
		if count := r17SwitchModePendingSwitchCount(setup.stream); count != 0 {
			t.Fatalf("pending switch_mode count after committed summary failure = %d, want 0", count)
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
			t.Fatalf("prepared switch_mode commits after committed summary failure = %d, want 0", count)
		}
		if got := harness.calls.Load(); got != 1 {
			t.Fatalf("provider calls after summary failure = %d, want 1 (no resume from failed commit)", got)
		}
		conversation := r17LoadConversation(t, harness, setup.conversationID)
		r17SwitchModeAssertApprovedPersisted(t, "fresh store after summary failure", conversation, setup, reasoning)
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 {
			t.Fatalf("completed events after committed summary failure = %+v, want 1", stats)
		}
		r17WaitTerminal(t, harness, setup.requestID)
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 || stats.ends != 1 || stats.failedEnds != 1 {
			t.Fatalf("final backlog stats after summary failure = %+v, want completed=1 ends=1 failedEnds=1", stats)
		}
		if got := harness.calls.Load(); got != 1 {
			t.Fatalf("provider calls after summary failure terminal = %d, want 1", got)
		}
		assertR17SwitchModeNoSideEffectsAfterFailure(t, harness, setup, response, "summary failure")
	})

	t.Run("projectionFailureAfterCommit", func(t *testing.T) {
		harness := newR17Harness(t)
		const reasoning = "projection failure reasoning"
		const prefix = "pre-switch assistant text"
		setup := r17SetupSwitchModePending(t, harness, t.Name(), "plan", reasoning, prefix)
		r17SwitchModeCorruptAssistantText(t, harness.store, setup.conversationID)
		response := r17SwitchModeApprovedResponse(r17SwitchModePendingNumber(t, setup.pending))
		err := harness.service.dispatchInboundIntent(r17SwitchModeIntent(setup.requestID, setup.conversationID, response))
		if err == nil {
			t.Fatal("projection failure dispatch error = nil, want error")
		}
		if got := r17SwitchModeStreamMode(setup.stream); got != agentv1.AgentMode_AGENT_MODE_PLAN {
			t.Fatalf("stream mode after committed projection failure = %v, want PLAN", got)
		}
		if count := r17SwitchModePendingSwitchCount(setup.stream); count != 0 {
			t.Fatalf("pending switch_mode count after committed projection failure = %d, want 0", count)
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
			t.Fatalf("prepared switch_mode commits after committed projection failure = %d, want 0", count)
		}
		if got := harness.calls.Load(); got != 1 {
			t.Fatalf("provider calls after projection failure = %d, want 1", got)
		}
		conversation := r17LoadConversation(t, harness, setup.conversationID)
		r17SwitchModeAssertApprovedPersisted(t, "fresh store after projection failure", conversation, setup, reasoning)
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 {
			t.Fatalf("completed events after committed projection failure = %+v, want 1", stats)
		}
		r17WaitTerminal(t, harness, setup.requestID)
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 || stats.ends != 1 || stats.failedEnds != 1 {
			t.Fatalf("final backlog stats after projection failure = %+v, want completed=1 ends=1 failedEnds=1", stats)
		}
		if got := harness.calls.Load(); got != 1 {
			t.Fatalf("provider calls after projection failure terminal = %d, want 1", got)
		}
		assertR17SwitchModeNoSideEffectsAfterFailure(t, harness, setup, response, "projection failure")
	})

	t.Run("queueFailureAfterCommit", func(t *testing.T) {
		harness := newR17Harness(t)
		const reasoning = "queue failure reasoning"
		setup := r17SetupSwitchModePending(t, harness, t.Name(), "plan", reasoning, "")
		queueFailure := fmt.Errorf("injected switch mode checkpoint queue failure")
		var hookCalls atomic.Int32
		harness.service.setCheckpointQueueTestHook(func(_ *ActiveStream, conversationID string) error {
			if conversationID != setup.conversationID {
				return nil
			}
			if hookCalls.Add(1) == 1 {
				// 仅让提交后的 checkpoint 排队失败；失败收口自身的终态 checkpoint 正常排队走 Blob 确认链路。
				return queueFailure
			}
			return nil
		})
		t.Cleanup(func() { harness.service.setCheckpointQueueTestHook(nil) })
		response := r17SwitchModeApprovedResponse(r17SwitchModePendingNumber(t, setup.pending))
		err := harness.service.dispatchInboundIntent(r17SwitchModeIntent(setup.requestID, setup.conversationID, response))
		if err == nil || !strings.Contains(err.Error(), queueFailure.Error()) {
			t.Fatalf("queue failure dispatch error = %v, want original queue error", err)
		}
		if got := r17SwitchModeStreamMode(setup.stream); got != agentv1.AgentMode_AGENT_MODE_PLAN {
			t.Fatalf("stream mode after committed queue failure = %v, want PLAN", got)
		}
		if count := r17SwitchModePendingSwitchCount(setup.stream); count != 0 {
			t.Fatalf("pending switch_mode count after committed queue failure = %d, want 0", count)
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
			t.Fatalf("prepared switch_mode commits after committed queue failure = %d, want 0", count)
		}
		if got := harness.calls.Load(); got != 1 {
			t.Fatalf("provider calls after queue failure = %d, want 1 (no resume from failed commit)", got)
		}
		conversation := r17LoadConversation(t, harness, setup.conversationID)
		r17SwitchModeAssertApprovedPersisted(t, "fresh store after queue failure", conversation, setup, reasoning)
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 {
			t.Fatalf("completed events after committed queue failure = %+v, want 1", stats)
		}
		r17WaitTerminal(t, harness, setup.requestID)
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 || stats.ends != 1 || stats.failedEnds != 1 {
			t.Fatalf("final backlog stats after queue failure = %+v, want completed=1 ends=1 failedEnds=1", stats)
		}
		if got := harness.calls.Load(); got != 1 {
			t.Fatalf("provider calls after queue failure terminal = %d, want 1", got)
		}
		assertR17SwitchModeNoSideEffectsAfterFailure(t, harness, setup, response, "queue failure")
	})
}

// assertR17SwitchModeNoSideEffectsAfterFailure 验证提交成功后的下游失败终态中：
// 重发同一响应对 handler 返回现有 missing；外部终态入口静默忽略；
// 两者都不写盘、不改 Mode、不加历史、不启动 provider、不发第二个终态。
func assertR17SwitchModeNoSideEffectsAfterFailure(t *testing.T, harness *r17Harness, setup *r17SwitchModeSetup, response *agentv1.InteractionResponse, label string) {
	t.Helper()
	stateBefore := string(cancelBatchRawFile(t, harness.store.statePath(setup.conversationID)))
	contextBefore := string(cancelBatchRawFile(t, harness.store.contextPath(setup.conversationID)))
	statsBefore := r17SwitchModeBacklogStats(setup.stream, setup.callID)
	callsBefore := harness.calls.Load()
	modeBefore := r17SwitchModeStreamMode(setup.stream)
	intent := r17SwitchModeIntent(setup.requestID, setup.conversationID, response)

	directErr := harness.service.handleInteractionResult(intent)
	if directErr == nil || !strings.Contains(directErr.Error(), "pending interaction not found") {
		t.Fatalf("%s direct duplicate handler error = %v, want pending interaction not found", label, directErr)
	}
	if externalErr := harness.service.dispatchInboundIntent(intent); externalErr != nil {
		t.Fatalf("%s external terminal duplicate error = %v, want nil silent ignore", label, externalErr)
	}
	if stateAfter := string(cancelBatchRawFile(t, harness.store.statePath(setup.conversationID))); stateAfter != stateBefore {
		t.Fatalf("%s duplicate changed state.json", label)
	}
	if contextAfter := string(cancelBatchRawFile(t, harness.store.contextPath(setup.conversationID))); contextAfter != contextBefore {
		t.Fatalf("%s duplicate changed context.json", label)
	}
	if statsAfter := r17SwitchModeBacklogStats(setup.stream, setup.callID); statsAfter != statsBefore {
		t.Fatalf("%s duplicate changed backlog stats from %+v to %+v", label, statsBefore, statsAfter)
	}
	if callsAfter := harness.calls.Load(); callsAfter != callsBefore {
		t.Fatalf("%s duplicate provider calls = %d, want %d", label, callsAfter, callsBefore)
	}
	if modeAfter := r17SwitchModeStreamMode(setup.stream); modeAfter != modeBefore {
		t.Fatalf("%s duplicate changed mode from %v to %v", label, modeBefore, modeAfter)
	}
	conversation := r17LoadConversation(t, harness, setup.conversationID)
	r17SwitchModeAssertKeyCounts(t, label+" duplicate fresh store", conversation.Entries, setup.baseKey, 1, 1, 1)
}

func TestR17ReviewSwitchModeWriteFailureRetry(t *testing.T) {
	t.Run("preWriteFailureRetry", func(t *testing.T) {
		harness := newR17Harness(t)
		const reasoning = "pre-write failure reasoning"
		setup := r17SetupSwitchModePending(t, harness, t.Name(), "plan", reasoning, "")
		contextPath := harness.store.contextPath(setup.conversationID)
		originalContext := cancelBatchRawFile(t, contextPath)
		originalState := cancelBatchRawFile(t, harness.store.statePath(setup.conversationID))
		if err := os.Remove(contextPath); err != nil {
			t.Fatalf("remove context.json for write failure: %v", err)
		}
		if err := os.Mkdir(contextPath, 0o755); err != nil {
			t.Fatalf("create context.json directory placeholder: %v", err)
		}
		observer := r17InstallSwitchModeObserver(harness.store)
		response := r17SwitchModeApprovedResponse(r17SwitchModePendingNumber(t, setup.pending))
		intent := r17SwitchModeIntent(setup.requestID, setup.conversationID, response)
		err := harness.service.dispatchInboundIntent(intent)
		if err == nil {
			t.Fatal("pre-write failure dispatch error = nil, want error")
		}
		if pendingAfter, ok := r17SwitchModePendingState(setup.stream, setup.pending.InteractionID); !ok || string(pendingAfter.ArgsJSON) != string(setup.pending.ArgsJSON) {
			t.Fatalf("pre-write failure removed/changed pending interaction: ok=%v", ok)
		}
		if got := r17SwitchModeStreamMode(setup.stream); got != setup.originalMode {
			t.Fatalf("pre-write failure changed stream mode = %v, want %v", got, setup.originalMode)
		}
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 0 || stats.ends != 0 {
			t.Fatalf("pre-write failure published completion/end: %+v", stats)
		}
		if got := harness.calls.Load(); got != 1 {
			t.Fatalf("provider calls after pre-write failure = %d, want 1", got)
		}
		if contextWrites, stateWrites := observer.writes(); contextWrites != 0 || stateWrites != 0 {
			t.Fatalf("pre-write failure write counts context=%d state=%d, want 0/0", contextWrites, stateWrites)
		}
		if gotState := string(cancelBatchRawFile(t, harness.store.statePath(setup.conversationID))); gotState != string(originalState) {
			t.Fatalf("pre-write failure changed state.json")
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 1 {
			t.Fatalf("prepared switch_mode commits after pre-write failure = %d, want 1 retained", count)
		}
		if err := os.Remove(contextPath); err != nil {
			t.Fatalf("remove context placeholder dir: %v", err)
		}
		if err := os.WriteFile(contextPath, originalContext, 0o644); err != nil {
			t.Fatalf("restore context.json: %v", err)
		}
		conversationBefore := r17LoadConversation(t, harness, setup.conversationID)
		if conversationBefore.Mode != setup.originalAlias {
			t.Fatalf("pre-write failure persisted mode = %q, want %q", conversationBefore.Mode, setup.originalAlias)
		}
		r17SwitchModeAssertKeyCounts(t, "fresh store after pre-write failure", conversationBefore.Entries, setup.baseKey, 0, 0, 0)
		capture := r17SwitchModeCaptureContextSnapshots(observer, contextPath)
		if err := harness.service.dispatchInboundIntent(intent); err != nil {
			t.Fatalf("retry after pre-write failure error = %v", err)
		}
		setup.secondGate.waitEntered(t, "provider did not resume after retry success")
		if contextWrites, _ := observer.writes(); contextWrites < 1 {
			t.Fatalf("context writes after successful retry = %d, want at least the commit batch write", contextWrites)
		}
		snapshots, err := capture.snapshots()
		if err != nil {
			t.Fatalf("capture context snapshot after retry: %v", err)
		}
		if len(snapshots) < 1 {
			t.Fatal("no context snapshot captured for retried switch-mode commit")
		}
		for index, raw := range snapshots {
			var snapshot conversationContextFile
			if err := json.Unmarshal(raw, &snapshot); err != nil {
				t.Fatalf("decode retried context snapshot %d: %v", index, err)
			}
			r17SwitchModeAssertKeyCounts(t, fmt.Sprintf("retried context snapshot %d", index), snapshot.Items, setup.baseKey, 1, 1, 1)
		}
		conversationAfter := r17LoadConversation(t, harness, setup.conversationID)
		r17SwitchModeAssertApprovedPersisted(t, "fresh store after pre-write retry", conversationAfter, setup, reasoning)
		cancelBatchAssertVersionsConsistent(t, harness.reopenStore(), setup.conversationID)
		if got := r17SwitchModeStreamMode(setup.stream); got != agentv1.AgentMode_AGENT_MODE_PLAN {
			t.Fatalf("stream mode after retry = %v, want PLAN", got)
		}
		if count := r17SwitchModePendingSwitchCount(setup.stream); count != 0 {
			t.Fatalf("pending switch_mode count after retry = %d, want 0", count)
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
			t.Fatalf("prepared switch_mode commits after retry = %d, want 0", count)
		}
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 {
			t.Fatalf("completed events after retry = %+v, want 1", stats)
		}
		if got := harness.calls.Load(); got != 2 {
			t.Fatalf("provider calls after retry resume = %d, want 2", got)
		}
		setup.secondGate.open()
		r17WaitTerminal(t, harness, setup.requestID)
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 || stats.ends != 1 || stats.failedEnds != 0 {
			t.Fatalf("final backlog stats after retry = %+v, want completed=1 ends=1 failedEnds=0", stats)
		}
	})

	t.Run("contextWrittenStateFailureRetry", func(t *testing.T) {
		harness := newR17Harness(t)
		const reasoning = "state failure reasoning"
		setup := r17SetupSwitchModePending(t, harness, t.Name(), "plan", reasoning, "")
		statePath := harness.store.statePath(setup.conversationID)
		staleState := cancelBatchRawFile(t, statePath)
		conversationBefore := r17LoadConversation(t, harness, setup.conversationID)
		beforeEntryCount := len(conversationBefore.Entries)
		observer := r17InstallSwitchModeObserver(harness.store)
		var once sync.Once
		observer.setAfterContextSuccess(func() {
			once.Do(func() {
				observer.setAfterContextSuccess(nil)
				if err := os.Remove(statePath); err != nil {
					t.Errorf("remove state.json after context success: %v", err)
					return
				}
				if err := os.Mkdir(statePath, 0o755); err != nil {
					t.Errorf("create state.json directory placeholder: %v", err)
				}
			})
		})
		response := r17SwitchModeApprovedResponse(r17SwitchModePendingNumber(t, setup.pending))
		intent := r17SwitchModeIntent(setup.requestID, setup.conversationID, response)
		err := harness.service.dispatchInboundIntent(intent)
		if err == nil {
			t.Fatal("state failure dispatch error = nil, want error")
		}
		if pendingAfter, ok := r17SwitchModePendingState(setup.stream, setup.pending.InteractionID); !ok || string(pendingAfter.ArgsJSON) != string(setup.pending.ArgsJSON) {
			t.Fatalf("state failure removed/changed pending interaction: ok=%v", ok)
		}
		if got := r17SwitchModeStreamMode(setup.stream); got != setup.originalMode {
			t.Fatalf("state failure changed stream mode = %v, want %v", got, setup.originalMode)
		}
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 0 || stats.ends != 0 {
			t.Fatalf("state failure published completion/end: %+v", stats)
		}
		if got := harness.calls.Load(); got != 1 {
			t.Fatalf("provider calls after state failure = %d, want 1", got)
		}
		if contextWrites, stateWrites := observer.writes(); contextWrites != 1 || stateWrites != 1 {
			t.Fatalf("half-write counts context=%d state=%d, want 1/1 (failed state write counted)", contextWrites, stateWrites)
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 1 {
			t.Fatalf("prepared switch_mode commits after state failure = %d, want 1 retained", count)
		}
		setup.stream.mu.Lock()
		memoryEntries := 0
		if setup.stream.CheckpointConversation != nil {
			memoryEntries = len(setup.stream.CheckpointConversation.Entries)
		}
		setup.stream.mu.Unlock()
		if memoryEntries != beforeEntryCount {
			t.Fatalf("memory checkpoint entries after state failure = %d, want unchanged %d", memoryEntries, beforeEntryCount)
		}
		rawContextEntries := r17SwitchModeRawContextItems(t, harness.store, setup.conversationID)
		r17SwitchModeAssertKeyCounts(t, "raw context after state failure", rawContextEntries, setup.baseKey, 1, 1, 1)
		if len(rawContextEntries) != beforeEntryCount+3 {
			t.Fatalf("raw context entries after state failure = %d, want %d (single batch landed in context.json)", len(rawContextEntries), beforeEntryCount+3)
		}
		if err := os.Remove(statePath); err != nil {
			t.Fatalf("remove state placeholder dir: %v", err)
		}
		if err := os.WriteFile(statePath, staleState, 0o644); err != nil {
			t.Fatalf("restore stale state.json: %v", err)
		}
		staleLoaded := r17SwitchModeRawState(t, harness.store, setup.conversationID)
		if staleLoaded.Mode != setup.originalAlias {
			t.Fatalf("restored stale state mode = %q, want %q", staleLoaded.Mode, setup.originalAlias)
		}

		if err := harness.service.dispatchInboundIntent(intent); err != nil {
			t.Fatalf("retry after context/state half-write error = %v", err)
		}
		setup.secondGate.waitEntered(t, "provider did not resume after half-write retry")
		conversationAfter := r17LoadConversation(t, harness, setup.conversationID)
		if conversationAfter.Mode != setup.targetMode {
			t.Fatalf("fresh store mode after half-write retry = %q, want %q", conversationAfter.Mode, setup.targetMode)
		}
		r17SwitchModeAssertKeyCounts(t, "fresh store after half-write retry", conversationAfter.Entries, setup.baseKey, 1, 1, 1)
		// 成功的重试批只补写一次固定键条目（result/mode/prompt 各 1）；随后 pass2 的
		// persistDerivedPromptContexts 会合法追加非 switch-mode 的派生上下文，不再断言总条目数。
		r17SwitchModeAssertApprovedPersisted(t, "fresh store after half-write retry", conversationAfter, setup, reasoning)
		cancelBatchAssertVersionsConsistent(t, harness.reopenStore(), setup.conversationID)
		if rawState := r17SwitchModeRawState(t, harness.store, setup.conversationID); rawState.Mode != setup.targetMode {
			t.Fatalf("raw state mode after retry = %q, want %q", rawState.Mode, setup.targetMode)
		}
		if got := r17SwitchModeStreamMode(setup.stream); got != agentv1.AgentMode_AGENT_MODE_PLAN {
			t.Fatalf("stream mode after half-write retry = %v, want PLAN", got)
		}
		if count := r17SwitchModePendingSwitchCount(setup.stream); count != 0 {
			t.Fatalf("pending switch_mode count after half-write retry = %d, want 0", count)
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
			t.Fatalf("prepared switch_mode commits after half-write retry = %d, want 0", count)
		}
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 {
			t.Fatalf("completed events after half-write retry = %+v, want 1", stats)
		}
		if got := harness.calls.Load(); got != 2 {
			t.Fatalf("provider calls after half-write retry resume = %d, want 2", got)
		}
		setup.secondGate.open()
		r17WaitTerminal(t, harness, setup.requestID)
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 || stats.ends != 1 || stats.failedEnds != 0 {
			t.Fatalf("final backlog stats after half-write retry = %+v, want completed=1 ends=1 failedEnds=0", stats)
		}
	})
}

func TestR17ReviewSwitchModeConflictAndSupersede(t *testing.T) {
	t.Run("conflictAfterPreparedWriteFailure", func(t *testing.T) {
		harness := newR17Harness(t)
		const reasoning = "conflict reasoning"
		setup := r17SetupSwitchModePending(t, harness, t.Name(), "plan", reasoning, "")
		contextPath := harness.store.contextPath(setup.conversationID)
		originalContext := cancelBatchRawFile(t, contextPath)
		if err := os.Remove(contextPath); err != nil {
			t.Fatalf("remove context.json: %v", err)
		}
		if err := os.Mkdir(contextPath, 0o755); err != nil {
			t.Fatalf("mkdir context.json placeholder: %v", err)
		}
		id := r17SwitchModePendingNumber(t, setup.pending)
		approved := r17SwitchModeApprovedResponse(id)
		if err := harness.service.dispatchInboundIntent(r17SwitchModeIntent(setup.requestID, setup.conversationID, approved)); err == nil {
			t.Fatal("first write-failure dispatch error = nil, want error")
		}
		if pendingAfter, ok := r17SwitchModePendingState(setup.stream, setup.pending.InteractionID); !ok || string(pendingAfter.ArgsJSON) != string(setup.pending.ArgsJSON) {
			t.Fatalf("first write failure removed/changed pending interaction: ok=%v", ok)
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 1 {
			t.Fatalf("prepared switch_mode commits after first write failure = %d, want 1 retained", count)
		}
		if err := os.Remove(contextPath); err != nil {
			t.Fatalf("remove placeholder dir: %v", err)
		}
		if err := os.WriteFile(contextPath, originalContext, 0o644); err != nil {
			t.Fatalf("restore context.json: %v", err)
		}
		contextBeforeConflict := string(cancelBatchRawFile(t, contextPath))
		stateBeforeConflict := string(cancelBatchRawFile(t, harness.store.statePath(setup.conversationID)))

		rejected := r17SwitchModeRejectedResponse(id, "conflicting rejection")
		err := harness.service.dispatchInboundIntent(r17SwitchModeIntent(setup.requestID, setup.conversationID, rejected))
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "conflict") {
			t.Fatalf("conflicting rejected response error = %v, want conflict error", err)
		}
		if pendingAfter, ok := r17SwitchModePendingState(setup.stream, setup.pending.InteractionID); !ok || string(pendingAfter.ArgsJSON) != string(setup.pending.ArgsJSON) {
			t.Fatalf("conflict removed/changed pending interaction: ok=%v", ok)
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 1 {
			t.Fatalf("prepared switch_mode commits after conflict = %d, want original 1 retained", count)
		}
		if got := string(cancelBatchRawFile(t, contextPath)); got != contextBeforeConflict {
			t.Fatal("conflicting response wrote context.json")
		}
		if got := string(cancelBatchRawFile(t, harness.store.statePath(setup.conversationID))); got != stateBeforeConflict {
			t.Fatal("conflicting response wrote state.json")
		}
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 0 || stats.ends != 0 {
			t.Fatalf("conflict published completion/end: %+v", stats)
		}

		// 改变 pending 目标后重发 approved：必须识别为冲突，不能覆盖已固定的 prepared batch。
		mutatedArgs, err := json.Marshal(map[string]string{
			"target_mode_id": "ask",
			"tool_call_id":   setup.callID,
			"explanation":    "synthetic switch",
		})
		if err != nil {
			t.Fatalf("marshal mutated pending args: %v", err)
		}
		r17SwitchModeSetPendingArgs(t, setup.stream, setup.pending.InteractionID, mutatedArgs)
		err = harness.service.dispatchInboundIntent(r17SwitchModeIntent(setup.requestID, setup.conversationID, approved))
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "conflict") {
			t.Fatalf("conflicting target approved response error = %v, want conflict error", err)
		}
		if got := string(cancelBatchRawFile(t, contextPath)); got != contextBeforeConflict {
			t.Fatal("conflicting target response wrote context.json")
		}
		if got := string(cancelBatchRawFile(t, harness.store.statePath(setup.conversationID))); got != stateBeforeConflict {
			t.Fatal("conflicting target response wrote state.json")
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 1 {
			t.Fatalf("prepared switch_mode commits after target conflict = %d, want original 1 retained", count)
		}

		r17SwitchModeSetPendingArgs(t, setup.stream, setup.pending.InteractionID, setup.pending.ArgsJSON)
		if err := harness.service.dispatchInboundIntent(r17SwitchModeIntent(setup.requestID, setup.conversationID, approved)); err != nil {
			t.Fatalf("original approved retry after conflicts error = %v", err)
		}
		setup.secondGate.waitEntered(t, "provider did not resume after conflict-free retry")
		if got := r17SwitchModeStreamMode(setup.stream); got != agentv1.AgentMode_AGENT_MODE_PLAN {
			t.Fatalf("stream mode after retry = %v, want PLAN", got)
		}
		if count := r17SwitchModePendingSwitchCount(setup.stream); count != 0 {
			t.Fatalf("pending switch_mode count after retry = %d, want 0", count)
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
			t.Fatalf("prepared switch_mode commits after conflict-free retry = %d, want 0", count)
		}
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 {
			t.Fatalf("completed events after retry = %+v, want 1", stats)
		}
		conversation := r17LoadConversation(t, harness, setup.conversationID)
		r17SwitchModeAssertApprovedPersisted(t, "fresh store after conflict retry", conversation, setup, reasoning)
		cancelBatchAssertVersionsConsistent(t, harness.reopenStore(), setup.conversationID)
		if got := harness.calls.Load(); got != 2 {
			t.Fatalf("provider calls after conflict retry resume = %d, want 2", got)
		}
		setup.secondGate.open()
		r17WaitTerminal(t, harness, setup.requestID)
	})

	t.Run("invalidTarget", func(t *testing.T) {
		harness := newR17Harness(t)
		setup := r17SetupSwitchModePending(t, harness, t.Name(), "plan", "invalid target reasoning", "")
		mutatedArgs, err := json.Marshal(map[string]string{
			"target_mode_id": "bogus",
			"tool_call_id":   setup.callID,
			"explanation":    "synthetic switch",
		})
		if err != nil {
			t.Fatalf("marshal mutated pending args: %v", err)
		}
		r17SwitchModeSetPendingArgs(t, setup.stream, setup.pending.InteractionID, mutatedArgs)
		response := r17SwitchModeApprovedResponse(r17SwitchModePendingNumber(t, setup.pending))
		err = harness.service.dispatchInboundIntent(r17SwitchModeIntent(setup.requestID, setup.conversationID, response))
		if err == nil {
			t.Fatal("invalid target dispatch error = nil, want error")
		}
		pendingAfter, ok := r17SwitchModePendingState(setup.stream, setup.pending.InteractionID)
		if !ok || string(pendingAfter.ArgsJSON) != string(mutatedArgs) {
			t.Fatalf("invalid target removed/changed pending interaction: ok=%v args=%s", ok, string(pendingAfter.ArgsJSON))
		}
		if got := r17SwitchModeStreamMode(setup.stream); got != setup.originalMode {
			t.Fatalf("invalid target changed stream mode = %v, want %v", got, setup.originalMode)
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
			t.Fatalf("invalid target prepared switch_mode commits = %d, want 0", count)
		}
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 0 || stats.ends != 0 {
			t.Fatalf("invalid target published completion/end: %+v", stats)
		}
		if got := harness.calls.Load(); got != 1 {
			t.Fatalf("provider calls after invalid target = %d, want 1", got)
		}
		conversation := r17LoadConversation(t, harness, setup.conversationID)
		if conversation.Mode != setup.originalAlias {
			t.Fatalf("invalid target persisted mode = %q, want %q", conversation.Mode, setup.originalAlias)
		}
		r17SwitchModeAssertKeyCounts(t, "fresh store after invalid target", conversation.Entries, setup.baseKey, 0, 0, 0)
	})

	t.Run("preCommitSupersede", func(t *testing.T) {
		harness := newR17Harness(t)
		setup := r17SetupSwitchModePending(t, harness, t.Name(), "plan", "supersede reasoning", "")
		gate := r17StageGate(t, harness, commandStageInteractionPendingSelected)
		done := make(chan error, 1)
		response := r17SwitchModeApprovedResponse(r17SwitchModePendingNumber(t, setup.pending))
		intent := r17SwitchModeIntent(setup.requestID, setup.conversationID, response)
		go func() {
			done <- harness.service.dispatchInboundIntent(intent)
		}()
		gate.waitEntered(t, "pending selected stage did not enter before supersede")
		r17ForceNewGeneration(t, harness, setup.stream, setup.conversationID)
		r17ReviewDecorateReplacement(t, setup.stream, "pre-commit-supersede")
		snapshot := r17ReviewSnapshotOf(setup.stream)
		gate.open()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("superseded interaction response dispatch error = %v, want nil", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("superseded interaction response dispatch did not return")
		}
		r17ReviewAssertSnapshotUnchanged(t, "pre-commit supersede", snapshot, r17ReviewSnapshotOf(setup.stream))
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 0 || stats.ends != 0 {
			t.Fatalf("superseded commit published events to replacement: %+v", stats)
		}
		if got := harness.calls.Load(); got != 1 {
			t.Fatalf("provider calls after pre-commit supersede = %d, want 1", got)
		}
		conversation := r17LoadConversation(t, harness, setup.conversationID)
		if conversation.Mode != setup.originalAlias {
			t.Fatalf("superseded commit persisted mode = %q, want %q", conversation.Mode, setup.originalAlias)
		}
		r17SwitchModeAssertKeyCounts(t, "fresh store after pre-commit supersede", conversation.Entries, setup.baseKey, 0, 0, 0)
	})

	t.Run("preparedClearedOnSupersede", func(t *testing.T) {
		harness := newR17Harness(t)
		setup := r17SetupSwitchModePending(t, harness, t.Name(), "plan", "supersede prepared reasoning", "")
		contextPath := harness.store.contextPath(setup.conversationID)
		originalContext := cancelBatchRawFile(t, contextPath)
		if err := os.Remove(contextPath); err != nil {
			t.Fatalf("remove context.json: %v", err)
		}
		if err := os.Mkdir(contextPath, 0o755); err != nil {
			t.Fatalf("mkdir context placeholder: %v", err)
		}
		response := r17SwitchModeApprovedResponse(r17SwitchModePendingNumber(t, setup.pending))
		if err := harness.service.dispatchInboundIntent(r17SwitchModeIntent(setup.requestID, setup.conversationID, response)); err == nil {
			t.Fatal("write failure before supersede error = nil, want error")
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 1 {
			t.Fatalf("prepared switch_mode commits after write failure before supersede = %d, want 1 retained", count)
		}
		if err := os.Remove(contextPath); err != nil {
			t.Fatalf("remove context placeholder: %v", err)
		}
		if err := os.WriteFile(contextPath, originalContext, 0o644); err != nil {
			t.Fatalf("restore context.json: %v", err)
		}
		oldGeneration := currentStreamGeneration(setup.stream)
		r17ForceNewGeneration(t, harness, setup.stream, setup.conversationID)
		if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
			t.Fatalf("prepared switch_mode commits after generation reset = %d, want 0", count)
		}
		r17ReviewDecorateReplacement(t, setup.stream, "prepared-cleared-supersede")
		snapshot := r17ReviewSnapshotOf(setup.stream)
		oldIntent := r17SwitchModeIntent(setup.requestID, setup.conversationID, response)
		oldIntent.streamGeneration = oldGeneration
		oldIntent.streamGenerationBound = true
		oldIntent.expectedStream = setup.stream
		if err := harness.service.handleInteractionResult(oldIntent); err != nil {
			t.Fatalf("old-generation direct handler error = %v, want nil superseded ignore", err)
		}
		r17ReviewAssertSnapshotUnchanged(t, "prepared cleared supersede", snapshot, r17ReviewSnapshotOf(setup.stream))
		if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
			t.Fatalf("prepared switch_mode commits after superseded retry = %d, want 0", count)
		}
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 0 || stats.ends != 0 {
			t.Fatalf("superseded prepared published events to replacement: %+v", stats)
		}
		conversation := r17LoadConversation(t, harness, setup.conversationID)
		if conversation.Mode != setup.originalAlias {
			t.Fatalf("superseded prepared persisted mode = %q, want %q", conversation.Mode, setup.originalAlias)
		}
		r17SwitchModeAssertKeyCounts(t, "fresh store after prepared supersede", conversation.Entries, setup.baseKey, 0, 0, 0)
	})

	t.Run("failureClosureSupersede", func(t *testing.T) {
		harness := newR17Harness(t)
		const reasoning = "supersede failure closure reasoning"
		setup := r17SetupSwitchModePending(t, harness, t.Name(), "plan", reasoning, "")
		hookGate := newR17Gate(t)
		queueFailure := fmt.Errorf("injected post-commit queue failure before supersede")
		var hookCalls atomic.Int32
		harness.service.setCheckpointQueueTestHook(func(_ *ActiveStream, conversationID string) error {
			if conversationID != setup.conversationID {
				return nil
			}
			if hookCalls.Add(1) == 1 {
				hookGate.arrive()
			}
			return queueFailure
		})
		t.Cleanup(func() { harness.service.setCheckpointQueueTestHook(nil) })
		response := r17SwitchModeApprovedResponse(r17SwitchModePendingNumber(t, setup.pending))
		done := make(chan error, 1)
		go func() {
			done <- harness.service.dispatchInboundIntent(r17SwitchModeIntent(setup.requestID, setup.conversationID, response))
		}()
		hookGate.waitEntered(t, "post-commit checkpoint queue hook did not enter")
		if got := r17SwitchModeStreamMode(setup.stream); got != agentv1.AgentMode_AGENT_MODE_PLAN {
			t.Fatalf("stream mode after commit before queue hook release = %v, want PLAN", got)
		}
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 {
			t.Fatalf("completed events after commit before queue hook release = %+v, want 1", stats)
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
			t.Fatalf("prepared switch_mode commits after commit before supersede = %d, want 0", count)
		}
		r17ForceNewGeneration(t, harness, setup.stream, setup.conversationID)
		if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
			t.Fatalf("prepared switch_mode commits after generation reset = %d, want 0", count)
		}
		r17ReviewDecorateReplacement(t, setup.stream, "failure-closure-supersede")
		snapshot := r17ReviewSnapshotOf(setup.stream)
		replacementStats := r17SwitchModeBacklogStats(setup.stream, setup.callID)
		hookGate.open()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), queueFailure.Error()) {
				t.Fatalf("superseded failure closure dispatch error = %v, want original failure error", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("superseded failure closure dispatch did not return")
		}
		r17ReviewAssertSnapshotUnchanged(t, "failure closure supersede", snapshot, r17ReviewSnapshotOf(setup.stream))
		if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
			t.Fatalf("prepared switch_mode commits after superseded failure closure = %d, want 0", count)
		}
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats != replacementStats || stats.ends != 0 || stats.failedEnds != 0 {
			t.Fatalf("superseded failure closure wrote events to replacement: got=%+v want=%+v", stats, replacementStats)
		}
		if got := harness.calls.Load(); got != 1 {
			t.Fatalf("provider calls after superseded failure closure = %d, want 1", got)
		}
		conversation := r17LoadConversation(t, harness, setup.conversationID)
		r17SwitchModeAssertApprovedPersisted(t, "fresh store after superseded failure closure", conversation, setup, reasoning)
		if count := r17ReviewStoreEntryCount(t, harness, setup.conversationID, queueFailure.Error()); count != 0 {
			t.Fatalf("superseded failure closure persisted failure metadata %d times", count)
		}
	})

	t.Run("successDuplicate", func(t *testing.T) {
		harness := newR17Harness(t)
		const reasoning = "success duplicate reasoning"
		setup := r17SetupSwitchModePending(t, harness, t.Name(), "plan", reasoning, "")
		response := r17SwitchModeApprovedResponse(r17SwitchModePendingNumber(t, setup.pending))
		intent := r17SwitchModeIntent(setup.requestID, setup.conversationID, response)
		if err := harness.service.dispatchInboundIntent(intent); err != nil {
			t.Fatalf("successful switch mode dispatch error = %v", err)
		}
		setup.secondGate.waitEntered(t, "provider did not resume before duplicate checks")
		if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
			t.Fatalf("prepared switch_mode commits after success = %d, want 0", count)
		}
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 || stats.ends != 0 {
			t.Fatalf("backlog stats after commit before duplicate = %+v, want completed=1 ends=0", stats)
		}
		stateBeforeNonTerminal := string(cancelBatchRawFile(t, harness.store.statePath(setup.conversationID)))
		contextBeforeNonTerminal := string(cancelBatchRawFile(t, harness.store.contextPath(setup.conversationID)))
		directErr := harness.service.handleInteractionResult(intent)
		if directErr == nil || !strings.Contains(directErr.Error(), "pending interaction not found") {
			t.Fatalf("direct duplicate handler error = %v, want pending interaction not found", directErr)
		}
		if got := string(cancelBatchRawFile(t, harness.store.statePath(setup.conversationID))); got != stateBeforeNonTerminal {
			t.Fatal("direct duplicate before terminal changed state.json")
		}
		if got := string(cancelBatchRawFile(t, harness.store.contextPath(setup.conversationID))); got != contextBeforeNonTerminal {
			t.Fatal("direct duplicate before terminal changed context.json")
		}
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 || stats.ends != 0 {
			t.Fatalf("backlog stats after direct duplicate = %+v, want completed=1 ends=0", stats)
		}
		if got := harness.calls.Load(); got != 2 {
			t.Fatalf("provider calls after direct duplicate = %d, want 2", got)
		}
		if got := r17SwitchModeStreamMode(setup.stream); got != agentv1.AgentMode_AGENT_MODE_PLAN {
			t.Fatalf("stream mode after direct duplicate = %v, want PLAN", got)
		}
		if result, mode, prompt, total := r17SwitchModeKeyCounts(r17SwitchModeRawContextItems(t, harness.store, setup.conversationID), setup.baseKey); result != 1 || mode != 1 || prompt != 1 || total != 3 {
			t.Fatalf("direct duplicate changed persisted keys result=%d mode=%d prompt=%d total=%d", result, mode, prompt, total)
		}

		setup.secondGate.open()
		r17WaitTerminal(t, harness, setup.requestID)
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats.completed != 1 || stats.ends != 1 || stats.failedEnds != 0 {
			t.Fatalf("backlog stats after terminal completed = %+v, want completed=1 ends=1 failedEnds=0", stats)
		}
		if got := harness.calls.Load(); got != 2 {
			t.Fatalf("provider calls after terminal completed = %d, want 2", got)
		}
		stateBefore := string(cancelBatchRawFile(t, harness.store.statePath(setup.conversationID)))
		contextBefore := string(cancelBatchRawFile(t, harness.store.contextPath(setup.conversationID)))
		statsBefore := r17SwitchModeBacklogStats(setup.stream, setup.callID)

		directAgain := harness.service.handleInteractionResult(intent)
		if directAgain == nil || !strings.Contains(directAgain.Error(), "pending interaction not found") {
			t.Fatalf("direct duplicate after terminal error = %v, want pending interaction not found", directAgain)
		}
		if externalErr := harness.service.dispatchInboundIntent(intent); externalErr != nil {
			t.Fatalf("external terminal duplicate error = %v, want nil silent ignore", externalErr)
		}
		if got := string(cancelBatchRawFile(t, harness.store.statePath(setup.conversationID))); got != stateBefore {
			t.Fatal("duplicate after terminal changed state.json")
		}
		if got := string(cancelBatchRawFile(t, harness.store.contextPath(setup.conversationID))); got != contextBefore {
			t.Fatal("duplicate after terminal changed context.json")
		}
		if stats := r17SwitchModeBacklogStats(setup.stream, setup.callID); stats != statsBefore {
			t.Fatalf("duplicate after terminal changed backlog stats from %+v to %+v", statsBefore, stats)
		}
		if got := harness.calls.Load(); got != 2 {
			t.Fatalf("provider calls after terminal duplicate = %d, want 2", got)
		}
		if got := r17SwitchModeStreamMode(setup.stream); got != agentv1.AgentMode_AGENT_MODE_PLAN {
			t.Fatalf("stream mode after terminal duplicate = %v, want PLAN", got)
		}
		finalConversation := r17LoadConversation(t, harness, setup.conversationID)
		r17SwitchModeAssertApprovedPersisted(t, "fresh store after duplicate", finalConversation, setup, reasoning)
	})

	t.Run("commitPreconditionContract", func(t *testing.T) {
		harness := newR17Harness(t)
		setup := r17SetupSwitchModePending(t, harness, t.Name(), "plan", "precondition reasoning", "")
		observer := r17InstallSwitchModeObserver(harness.store)
		contextPath := harness.store.contextPath(setup.conversationID)
		statePath := harness.store.statePath(setup.conversationID)
		contextBefore := string(cancelBatchRawFile(t, contextPath))
		stateBefore := string(cancelBatchRawFile(t, statePath))
		generation := currentStreamGeneration(setup.stream)
		probe := HistoryEntry{
			TurnSeq:   setup.turnSeq,
			RequestID: setup.requestID,
			Role:      "system",
			Kind:      "metadata",
			Payload:   json.RawMessage(`{"type":"precondition_probe"}`),
		}

		entries, applied, err := harness.service.commitConversationEntries(
			setup.stream, setup.conversationID, []HistoryEntry{probe}, generation, true, nil, nil,
			func() (bool, error) { return false, nil },
		)
		if err != nil || applied || len(entries) != 0 {
			t.Fatalf("precondition apply=false result entries=%d applied=%v err=%v, want nil/false/nil", len(entries), applied, err)
		}

		preconditionErr := fmt.Errorf("injected precondition error")
		refused := false
		entries, applied, err = harness.service.commitConversationEntries(
			setup.stream, setup.conversationID, []HistoryEntry{probe}, generation, true, nil, nil,
			func() (bool, error) { refused = true; return true, preconditionErr },
		)
		if !refused || err == nil || !strings.Contains(err.Error(), preconditionErr.Error()) || applied || len(entries) != 0 {
			t.Fatalf("precondition error result refused=%v entries=%d applied=%v err=%v, want error/false", refused, len(entries), applied, err)
		}

		var staleCalled atomic.Bool
		entries, applied, err = harness.service.commitConversationEntries(
			setup.stream, setup.conversationID, []HistoryEntry{probe}, generation+1, true, nil, nil,
			func() (bool, error) { staleCalled.Store(true); return true, nil },
		)
		if err != nil || applied || len(entries) != 0 || staleCalled.Load() {
			t.Fatalf("stale generation precondition result entries=%d applied=%v err=%v called=%v, want rejected before precondition", len(entries), applied, err, staleCalled.Load())
		}

		preconditionCalls := 0
		entries, applied, err = harness.service.commitConversationEntries(
			setup.stream, setup.conversationID, nil, generation, true, nil, nil,
			func() (bool, error) {
				preconditionCalls++
				if setup.stream.Generation != generation {
					return false, nil
				}
				return true, nil
			},
		)
		if err != nil || !applied || len(entries) != 0 || preconditionCalls != 1 {
			t.Fatalf("precondition apply=true empty result entries=%d applied=%v err=%v calls=%d, want nil/true/nil/1", len(entries), applied, err, preconditionCalls)
		}

		if contextWrites, stateWrites := observer.writes(); contextWrites != 0 || stateWrites != 0 {
			t.Fatalf("precondition rejections wrote storage context=%d state=%d, want 0/0", contextWrites, stateWrites)
		}
		if got := string(cancelBatchRawFile(t, contextPath)); got != contextBefore {
			t.Fatal("precondition contract changed context.json")
		}
		if got := string(cancelBatchRawFile(t, statePath)); got != stateBefore {
			t.Fatal("precondition contract changed state.json")
		}
		if pendingAfter, ok := r17SwitchModePendingState(setup.stream, setup.pending.InteractionID); !ok || string(pendingAfter.ArgsJSON) != string(setup.pending.ArgsJSON) {
			t.Fatalf("precondition contract disturbed pending interaction: ok=%v", ok)
		}
		if count := r17SwitchModePreparedCount(setup.stream); count != 0 {
			t.Fatalf("precondition contract created prepared switch_mode commits = %d, want 0", count)
		}
	})
}
