package forwarder

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/gen/agentv1"
	runtimecore "cursor/internal/backend/agent/core"
	modeladapter "cursor/internal/backend/agent/model"

	"connectrpc.com/connect"
)

// 本文件通过真实 BidiAppend 入口覆盖 R17：同一 request_id 以不同首包开新轮次时，
// 分别验证旧轮已结束、旧轮仍流式、旧轮迟到事件和完全相同首包。
// 全部使用临时 HOME/临时 history 与本地 provider 替身，不访问真实环境。

type r17ProviderFunc func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error

type r17Harness struct {
	service *Service
	store   *ConversationFileStore
	// historyDir 是 store 使用的临时历史目录；reopenStore 用它构造全新的文件存储实例，
	// 以便从磁盘读回而不是读同一个实例的内存状态。
	historyDir string
	calls      atomic.Int32

	mu      sync.Mutex
	handler r17ProviderFunc
}

func newR17Harness(t *testing.T) *r17Harness {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	// Windows 以 USERPROFILE 解析用户目录；两者都指向临时目录，避免任何路径落到真实环境。
	t.Setenv("USERPROFILE", home)
	harness := &r17Harness{}
	gateway := &DefaultProviderGateway{router: providerGatewayTestRouter{
		stream: func(ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
			call := int(harness.calls.Add(1))
			harness.mu.Lock()
			handler := harness.handler
			harness.mu.Unlock()
			if handler == nil {
				return r17SuccessReply("default")(call, ctx, req, sink)
			}
			return handler(call, ctx, req, sink)
		},
	}}
	harness.historyDir = t.TempDir()
	store := NewConversationFileStore(harness.historyDir)
	projector := NewHistoryProjector()
	service := newServiceWithDependencies(
		store, projector,
		NewPromptCompiler(projector, NewToolCatalog(), NewReminderInjector(), nil),
		gateway, NewStreamBroker(),
	)
	harness.service = service
	harness.store = store
	t.Cleanup(func() {
		harness.mu.Lock()
		harness.handler = r17SuccessReply("cleanup")
		harness.mu.Unlock()
	})
	return harness
}

// reopenStore 返回指向同一历史目录的全新文件存储实例，用于验证真实落盘内容。
func (h *r17Harness) reopenStore() *ConversationFileStore {
	return NewConversationFileStore(h.historyDir)
}

func (h *r17Harness) setHandler(handler r17ProviderFunc) {
	h.mu.Lock()
	h.handler = handler
	h.mu.Unlock()
}

func r17SuccessReply(text string) r17ProviderFunc {
	return func(_ int, _ context.Context, _ modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: text}); err != nil {
			return err
		}
		return sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, FinishReason: "stop", UsagePresent: true})
	}
}

func r17Append(t *testing.T, service *Service, requestID string, seq int64, payload []byte, timeout time.Duration) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	started := time.Now()
	_, err := service.BidiAppend(ctx, appendRequestFor(requestID, seq, payload))
	if err != nil && connect.CodeOf(err) == connect.CodeCanceled && time.Since(started) >= timeout {
		t.Fatalf("append seqno=%d did not finish within %s: %v", seq, timeout, err)
	}
	return err
}

func r17Wait(t *testing.T, timeout time.Duration, message string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if condition() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal(message)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func r17AcknowledgeCheckpointBlobs(t *testing.T, service *Service, stream *ActiveStream) {
	t.Helper()
	for {
		stream.mu.Lock()
		requestIDs := make([]uint32, 0, len(stream.PendingCheckpointBlobWrites))
		for requestID := range stream.PendingCheckpointBlobWrites {
			requestIDs = append(requestIDs, requestID)
		}
		stream.mu.Unlock()
		if len(requestIDs) == 0 {
			return
		}
		for _, requestID := range requestIDs {
			// 通过真实 actor 路径确认 Blob，避免测试线程与 provider 事件并发写调度。
			if err := service.dispatchInboundIntent(InboundIntent{
				Kind:           "kv_result",
				RequestID:      stream.RequestID,
				ConversationID: stream.ConversationID,
				KVClientMessage: &agentv1.KvClientMessage{
					Id: requestID,
					Message: &agentv1.KvClientMessage_SetBlobResult{
						SetBlobResult: &agentv1.SetBlobResult{},
					},
				},
			}); err != nil {
				t.Fatalf("dispatch kv_result(%d) error = %v", requestID, err)
			}
		}
	}
}

func r17WaitTerminal(t *testing.T, harness *r17Harness, requestID string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		stream, ok := harness.service.broker.Get(requestID)
		if ok && stream != nil {
			r17AcknowledgeCheckpointBlobs(t, harness.service, stream)
			stream.mu.Lock()
			status := stream.Status
			active := stream.ProviderActive
			pendingBlobs := len(stream.PendingCheckpointBlobWrites)
			actorDone := stream.ActorDone
			stream.mu.Unlock()
			if isTerminalStreamStatus(status) && !active && pendingBlobs == 0 {
				if actorDone == nil {
					return
				}
				select {
				case <-actorDone:
					return
				default:
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("stream did not reach terminal state in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func r17UserMessageCount(t *testing.T, store *ConversationFileStore, conversationID string) int {
	t.Helper()
	conversation, err := store.LoadConversation(conversationID)
	if err != nil || conversation == nil {
		return 0
	}
	return countEntriesOfKind(conversation, "user_message")
}

func r17AssistantTexts(t *testing.T, store *ConversationFileStore, conversationID string) []string {
	t.Helper()
	conversation, err := store.LoadConversation(conversationID)
	if err != nil || conversation == nil {
		return nil
	}
	texts := make([]string, 0, len(conversation.Entries))
	for _, entry := range conversation.Entries {
		if strings.TrimSpace(entry.Kind) != "assistant_text" {
			continue
		}
		var payload assistantTextPayload
		if err := json.Unmarshal(entry.Payload, &payload); err != nil {
			t.Fatalf("decode assistant_text: %v", err)
		}
		texts = append(texts, payload.Text)
	}
	return texts
}

func r17WaitNewTurn(t *testing.T, harness *r17Harness, conversationID string, wantUserMessages int, wantProviderCalls int) {
	t.Helper()
	r17Wait(t, 10*time.Second, "new turn was not persisted once", func() bool {
		return r17UserMessageCount(t, harness.store, conversationID) == wantUserMessages
	})
	r17Wait(t, 10*time.Second, "new turn provider was not started once", func() bool {
		return int(harness.calls.Load()) == wantProviderCalls
	})
}

func TestBidiAppendSameRequestIDNewTurnAfterOldEnded(t *testing.T) {
	harness := newR17Harness(t)
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		return r17SuccessReply("reply-"+strconv.Itoa(call))(call, ctx, req, sink)
	})
	const (
		requestID      = "req-r17-ended"
		conversationID = "conv-r17-ended"
	)
	subscriberID, _, err := harness.service.broker.Subscribe(requestID)
	if err != nil {
		t.Fatalf("Subscribe() error = %v", err)
	}
	payload1 := runPayload(t, conversationID, "run-r17-1", "msg-r17-1", "first question")
	if err := r17Append(t, harness.service, requestID, 1, payload1, 10*time.Second); err != nil {
		t.Fatalf("first BidiAppend() error = %v", err)
	}
	r17WaitNewTurn(t, harness, conversationID, 1, 1)
	r17WaitTerminal(t, harness, requestID)

	payload2 := runPayload(t, conversationID, "run-r17-2", "msg-r17-2", "second question")
	if err := r17Append(t, harness.service, requestID, 1, payload2, 10*time.Second); err != nil {
		t.Fatalf("new-turn BidiAppend() error = %v", err)
	}
	r17WaitNewTurn(t, harness, conversationID, 2, 2)
	r17WaitTerminal(t, harness, requestID)

	if got := int(harness.calls.Load()); got != 2 {
		t.Fatalf("provider calls = %d, want 2 (one per turn)", got)
	}
	texts := r17AssistantTexts(t, harness.store, conversationID)
	if strings.Join(texts, "|") != "reply-1|reply-2" {
		t.Fatalf("assistant texts = %#v, want reply-1 and reply-2 once each", texts)
	}
	stream, ok := harness.service.broker.Get(requestID)
	if !ok || stream == nil {
		t.Fatal("stream disappeared after new turn")
	}
	stream.mu.Lock()
	_, subscribed := stream.Subscribers[subscriberID]
	stream.mu.Unlock()
	if !subscribed {
		t.Fatal("new generation dropped existing RunSSE subscription")
	}
}

func TestBidiAppendSameRequestIDNewTurnWhileOldStillStreaming(t *testing.T) {
	harness := newR17Harness(t)
	oldStarted := make(chan struct{})
	oldCanceled := make(chan struct{})
	releaseOld := make(chan struct{})
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if call == 1 {
			close(oldStarted)
			select {
			case <-ctx.Done():
				close(oldCanceled)
				return ctx.Err()
			case <-releaseOld:
				return nil
			}
		}
		return r17SuccessReply("new-reply")(call, ctx, req, sink)
	})
	const (
		requestID      = "req-r17-streaming"
		conversationID = "conv-r17-streaming"
	)
	payload1 := runPayload(t, conversationID, "run-r17-s1", "msg-r17-s1", "first question")
	if err := r17Append(t, harness.service, requestID, 1, payload1, 10*time.Second); err != nil {
		t.Fatalf("first BidiAppend() error = %v", err)
	}
	waitSignal(t, oldStarted, 5*time.Second, "old provider did not start")
	closeOldOnce := sync.Once{}
	t.Cleanup(func() { closeOldOnce.Do(func() { close(releaseOld) }) })

	payload2 := runPayload(t, conversationID, "run-r17-s2", "msg-r17-s2", "second question")
	if err := r17Append(t, harness.service, requestID, 1, payload2, 10*time.Second); err != nil {
		t.Fatalf("new-turn BidiAppend() while old streaming error = %v", err)
	}
	r17WaitNewTurn(t, harness, conversationID, 2, 2)
	r17WaitTerminal(t, harness, requestID)
	closeOldOnce.Do(func() { close(releaseOld) })

	if got := int(harness.calls.Load()); got != 2 {
		t.Fatalf("provider calls = %d, want 2", got)
	}
	texts := r17AssistantTexts(t, harness.store, conversationID)
	if len(texts) != 1 || texts[0] != "new-reply" {
		t.Fatalf("assistant texts = %#v, want new-reply once", texts)
	}
	select {
	case <-oldCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("old generation provider context was not canceled")
	}
}

func TestBidiAppendSameRequestIDOldLateEventsDoNotAffectNewTurn(t *testing.T) {
	harness := newR17Harness(t)
	oldStarted := make(chan struct{})
	oldEventsDispatched := make(chan struct{})
	releaseOld := make(chan struct{})
	newStarted := make(chan struct{})
	releaseNew := make(chan struct{})
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if call == 1 {
			close(oldStarted)
			<-releaseOld
			// 模拟旧 provider 在新轮次已开始后仍投递迟到事件；不能污染新轮次。
			_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "old-late"})
			_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, FinishReason: "stop"})
			close(oldEventsDispatched)
			return nil
		}
		close(newStarted)
		<-releaseNew
		if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "new-answer"}); err != nil {
			return err
		}
		return sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, FinishReason: "stop"})
	})
	const (
		requestID      = "req-r17-late"
		conversationID = "conv-r17-late"
	)
	payload1 := runPayload(t, conversationID, "run-r17-l1", "msg-r17-l1", "first question")
	if err := r17Append(t, harness.service, requestID, 1, payload1, 10*time.Second); err != nil {
		t.Fatalf("first BidiAppend() error = %v", err)
	}
	waitSignal(t, oldStarted, 5*time.Second, "old provider did not start")

	payload2 := runPayload(t, conversationID, "run-r17-l2", "msg-r17-l2", "second question")
	if err := r17Append(t, harness.service, requestID, 1, payload2, 10*time.Second); err != nil {
		t.Fatalf("new-turn BidiAppend() error = %v", err)
	}
	waitSignal(t, newStarted, 5*time.Second, "new provider did not start while old streaming")
	close(releaseOld)
	waitSignal(t, oldEventsDispatched, 5*time.Second, "old provider did not dispatch late events")
	if stream, ok := harness.service.broker.Get(requestID); ok && stream != nil {
		// 用同代 metadata 作为 actor 队列屏障，确保旧事件已进入队列并被处理后再放行新 provider。
		if err := harness.service.postStreamCommandWait(stream, streamCommand{
			Kind: streamCommandMetadata,
			Intent: InboundIntent{
				Kind:           "metadata",
				RequestID:      requestID,
				ConversationID: conversationID,
			},
		}); err != nil {
			t.Fatalf("late-event barrier command error = %v", err)
		}
	}
	close(releaseNew)
	r17WaitNewTurn(t, harness, conversationID, 2, 2)
	r17WaitTerminal(t, harness, requestID)

	if got := int(harness.calls.Load()); got != 2 {
		t.Fatalf("provider calls = %d, want 2", got)
	}
	texts := r17AssistantTexts(t, harness.store, conversationID)
	if strings.Contains(strings.Join(texts, "|"), "old-late") {
		t.Fatalf("late old event polluted new turn history: %#v", texts)
	}
	if len(texts) != 1 || texts[0] != "new-answer" {
		t.Fatalf("assistant texts = %#v, want new-answer once", texts)
	}
	stream, ok := harness.service.broker.Get(requestID)
	if !ok || stream == nil {
		t.Fatal("stream disappeared")
	}
	stream.mu.Lock()
	status := stream.Status
	stream.mu.Unlock()
	if !isTerminalStreamStatus(status) {
		t.Fatalf("new turn did not finish, status=%s", status)
	}
}

func TestBidiAppendSameRequestIDIdenticalFirstPacketDoesNotRestart(t *testing.T) {
	harness := newR17Harness(t)
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		return r17SuccessReply("only-reply")(call, ctx, req, sink)
	})
	const (
		requestID      = "req-r17-same"
		conversationID = "conv-r17-same"
	)
	payload := runPayload(t, conversationID, "run-r17-same", "msg-r17-same", "same question")
	if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("first BidiAppend() error = %v", err)
	}
	r17WaitNewTurn(t, harness, conversationID, 1, 1)
	r17WaitTerminal(t, harness, requestID)

	if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("duplicate BidiAppend() error = %v", err)
	}
	if stream, ok := harness.service.broker.Get(requestID); ok && stream != nil {
		// 同步 actor 队列，若重复首包误触发了新命令会在屏障前完成，无需固定 sleep。
		if err := harness.service.postStreamCommandWait(stream, streamCommand{
			Kind: streamCommandMetadata,
			Intent: InboundIntent{
				Kind:           "metadata",
				RequestID:      requestID,
				ConversationID: conversationID,
			},
		}); err != nil {
			t.Fatalf("duplicate barrier command error = %v", err)
		}
	}
	if got := int(harness.calls.Load()); got != 1 {
		t.Fatalf("duplicate first packet restarted provider: calls=%d, want 1", got)
	}
	if got := r17UserMessageCount(t, harness.store, conversationID); got != 1 {
		t.Fatalf("duplicate first packet rewrote user message: count=%d, want 1", got)
	}
	texts := r17AssistantTexts(t, harness.store, conversationID)
	if len(texts) != 1 || texts[0] != "only-reply" {
		t.Fatalf("duplicate first packet changed assistant output: %#v", texts)
	}
	if err := r17Append(t, harness.service, requestID, 2, heartbeatPayload(t), 10*time.Second); err != nil {
		t.Fatalf("heartbeat after duplicate seq=1 failed: %v", err)
	}
}

// TestR17BrokerNewGenerationResetsTurnFieldsAndIsolatesPendingTools 验证复用同一活动流开始新代次时，
// 上一轮的 provider 计时/checkpoint blob 确认/终态校验等字段全部清理，订阅保留，
// 旧 pending 工具仍可按旧代次识别但不会再被新轮匹配或计数。
func TestR17BrokerNewGenerationResetsTurnFieldsAndIsolatesPendingTools(t *testing.T) {
	broker := NewStreamBroker()
	stream, err := broker.OpenStream(
		"req-r17-broker-reset",
		"conv-r17-broker-reset",
		1,
		"model",
		"model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT,
		"first turn",
	)
	if err != nil || stream == nil {
		t.Fatalf("OpenStream() error = %v stream=%v", err, stream)
	}
	subscriberID, _, err := broker.Subscribe(stream.RequestID)
	if err != nil {
		t.Fatalf("Subscribe() error = %v", err)
	}
	var oldCanceled atomic.Bool
	oldGeneration := currentStreamGeneration(stream)
	stream.mu.Lock()
	stream.TurnProviderStartedAt = time.Now().Add(-time.Minute)
	stream.ConfirmedCheckpointBlobs["blob-old"] = struct{}{}
	stream.PendingCheckpointBlobWrites[9] = "blob-old"
	stream.FinalizedModelCallIDs["model-call-old"] = struct{}{}
	stream.RecentCompletedExecs[9] = time.Now()
	stream.ProviderPassCount = 3
	stream.ProviderActive = true
	stream.ProviderCancel = func() {
		// 旧 provider 取消回调必须在不持有 stream.mu 时触发；若在锁内回调此处会立即死锁。
		stream.mu.Lock()
		oldCanceled.Store(true)
		stream.mu.Unlock()
	}
	stream.ProviderStreamStats = ProviderStreamStats{Model: "old"}
	stream.ProviderTerminalRecorded = true
	stream.ToolInvocationCount = 2
	stream.PartialToolCallIDs["partial-old"] = struct{}{}
	stream.PatchEditQueues["/tmp/old"] = []queuedPatchEditOperation{{}}
	stream.MCPToolServers["OldTool"] = "old-server"
	stream.ManualCompaction = manualCompactionDirective{Requested: true, Instruction: "old"}
	stream.ThinkingEffort = "high"
	stream.OverflowRecoveryAttempted = true
	registerPendingExecLocked(stream, runtimecore.PendingExec{
		ExecID:     "exec-old",
		MessageID:  41,
		ExecKind:   "shell",
		ToolCallID: "call-old",
	})
	registerPendingInteractionLocked(stream, runtimecore.PendingInteraction{
		InteractionID:   "55",
		InteractionKind: "create_plan",
		ToolCallID:      "interaction-old",
	})
	stream.mu.Unlock()

	reused, err := broker.OpenStream(
		stream.RequestID,
		stream.ConversationID,
		2,
		"model",
		"model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT,
		"second turn",
	)
	if err != nil || reused != stream {
		t.Fatalf("reused OpenStream() error = %v reused=%v", err, reused == stream)
	}
	if !oldCanceled.Load() {
		t.Fatal("old provider cancel function was not invoked on new generation")
	}
	stream.mu.Lock()
	if stream.Generation != oldGeneration+1 {
		stream.mu.Unlock()
		t.Fatalf("generation = %d, want %d", stream.Generation, oldGeneration+1)
	}
	if !stream.TurnProviderStartedAt.IsZero() {
		stream.mu.Unlock()
		t.Fatalf("TurnProviderStartedAt = %v, want zero", stream.TurnProviderStartedAt)
	}
	if len(stream.ConfirmedCheckpointBlobs) != 0 || len(stream.PendingCheckpointBlobWrites) != 0 {
		confirmed, pending := len(stream.ConfirmedCheckpointBlobs), len(stream.PendingCheckpointBlobWrites)
		stream.mu.Unlock()
		t.Fatalf("checkpoint blobs not reset: confirmed=%d pending=%d", confirmed, pending)
	}
	if len(stream.FinalizedModelCallIDs) != 0 || len(stream.RecentCompletedExecs) != 0 {
		finalized, recent := len(stream.FinalizedModelCallIDs), len(stream.RecentCompletedExecs)
		stream.mu.Unlock()
		t.Fatalf("terminal/model-call fields not reset: finalized=%d recent=%d", finalized, recent)
	}
	if stream.ProviderPassCount != 0 || stream.ProviderActive || stream.ProviderCancel != nil || stream.ToolInvocationCount != 0 ||
		stream.ProviderTerminalRecorded || stream.OverflowRecoveryAttempted {
		pass, active, cancelSet, tools := stream.ProviderPassCount, stream.ProviderActive, stream.ProviderCancel != nil, stream.ToolInvocationCount
		terminalRecorded, overflow := stream.ProviderTerminalRecorded, stream.OverflowRecoveryAttempted
		stream.mu.Unlock()
		t.Fatalf("provider fields not reset: pass=%d active=%v cancel=%v tools=%d terminal=%v overflow=%v",
			pass, active, cancelSet, tools, terminalRecorded, overflow)
	}
	if len(stream.PartialToolCallIDs) != 0 || len(stream.PatchEditQueues) != 0 || len(stream.MCPToolServers) != 0 {
		partial, patch, mcp := len(stream.PartialToolCallIDs), len(stream.PatchEditQueues), len(stream.MCPToolServers)
		stream.mu.Unlock()
		t.Fatalf("per-turn tool state not reset: partial=%d patch=%d mcp=%d", partial, patch, mcp)
	}
	if stream.ManualCompaction.Requested || stream.ThinkingEffort != "" {
		compaction, effort := stream.ManualCompaction.Requested, stream.ThinkingEffort
		stream.mu.Unlock()
		t.Fatalf("per-turn request directives not reset: compaction=%v effort=%q", compaction, effort)
	}
	if stream.TurnSeq != 2 || stream.LatestUserText != "second turn" {
		turnSeq, latest := stream.TurnSeq, stream.LatestUserText
		stream.mu.Unlock()
		t.Fatalf("turn context = (%d, %q), want (2, second turn)", turnSeq, latest)
	}
	if _, ok := stream.Subscribers[subscriberID]; !ok {
		stream.mu.Unlock()
		t.Fatal("new generation dropped existing subscription")
	}
	if pendingExecGenerationLocked(stream, "exec-old") != oldGeneration {
		got := pendingExecGenerationLocked(stream, "exec-old")
		stream.mu.Unlock()
		t.Fatalf("old exec generation = %d, want %d", got, oldGeneration)
	}
	if pendingInteractionGenerationLocked(stream, "55") != oldGeneration {
		got := pendingInteractionGenerationLocked(stream, "55")
		stream.mu.Unlock()
		t.Fatalf("old interaction generation = %d, want %d", got, oldGeneration)
	}
	stream.mu.Unlock()
	if pendingBridgeCount(stream) != 0 {
		t.Fatalf("old pending tools counted as current: %d", pendingBridgeCount(stream))
	}
	if _, ok := selectPendingExec("exec-old", 41, stream); ok {
		t.Fatal("old pending exec matched in new generation")
	}
	if _, ok := selectPendingInteraction(&agentv1.InteractionResponse{Id: 55}, stream); ok {
		t.Fatal("old pending interaction matched in new generation")
	}
	if !stalePendingExecExists(&agentv1.ExecClientMessage{ExecId: "exec-old", Id: 41}, stream) {
		t.Fatal("old pending exec was not recognizable as stale")
	}
	if !stalePendingInteractionExists(&agentv1.InteractionResponse{Id: 55}, stream) {
		t.Fatal("old pending interaction was not recognizable as stale")
	}
	stream.mu.Lock()
	registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-new", MessageID: 41, ExecKind: "read"})
	stream.mu.Unlock()
	if selected, ok := selectPendingExec("exec-new", 41, stream); !ok || selected.ExecID != "exec-new" {
		t.Fatalf("new pending exec not selectable: %+v ok=%v", selected, ok)
	}
	if _, ok := selectPendingExec("exec-old", 41, stream); ok {
		t.Fatal("old exec id matched new pending with reused message id")
	}
	if _, ok := selectPendingExec("", 41, stream); ok {
		t.Fatal("message_id-only receipt matched new pending while old generation retained the same message id")
	}
	if !stalePendingExecExists(&agentv1.ExecClientMessage{Id: 41}, stream) {
		t.Fatal("message_id-only old receipt was not recognizable as stale")
	}
	stream.mu.Lock()
	registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-new-unique", MessageID: 99, ExecKind: "read"})
	stream.mu.Unlock()
	if selected, ok := selectPendingExec("", 99, stream); !ok || selected.ExecID != "exec-new-unique" {
		t.Fatalf("unambiguous message_id-only receipt did not match current pending: %+v ok=%v", selected, ok)
	}
}

// TestR17QueuedOldCancelCommandCannotCancelNewGeneration 验证旧代次入队后尚未执行的取消命令，
// 在新代次创建后会被 actor 按代次丢弃，不会取消新轮。
func TestR17QueuedOldCancelCommandCannotCancelNewGeneration(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-stale-cancel"
		conversationID = "conv-r17-stale-cancel"
	)
	stream, err := harness.service.broker.OpenStream(
		requestID,
		conversationID,
		1,
		"model",
		"model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT,
		"first turn",
	)
	if err != nil || stream == nil {
		t.Fatalf("OpenStream() error = %v stream=%v", err, stream)
	}
	baseGeneration := currentStreamGeneration(stream)
	cancelEntered := make(chan struct{})
	releaseCancel := make(chan struct{})
	var releaseOnce sync.Once
	harness.service.setActorCommandTestHook(func(_ *ActiveStream, command streamCommand) {
		if command.Kind != streamCommandCancel {
			return
		}
		close(cancelEntered)
		<-releaseCancel
	})
	t.Cleanup(func() {
		harness.service.setActorCommandTestHook(nil)
		releaseOnce.Do(func() { close(releaseCancel) })
	})
	if err := harness.service.postStreamCommandAsync(stream, streamCommand{
		Kind:   streamCommandCancel,
		Intent: InboundIntent{Kind: "cancel", RequestID: requestID, CancelReason: "old generation cancel"},
	}); err != nil {
		t.Fatalf("post old cancel error = %v", err)
	}
	waitSignal(t, cancelEntered, 5*time.Second, "old cancel command did not reach actor")

	if _, err := harness.service.broker.OpenStream(
		requestID,
		conversationID,
		2,
		"model",
		"model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT,
		"second turn",
	); err != nil {
		t.Fatalf("OpenStream(new generation) error = %v", err)
	}
	releaseOnce.Do(func() { close(releaseCancel) })
	// 任意同代命令作为屏障：它完成后旧 cancel 必然已经出队并被丢弃。
	if err := harness.service.postStreamCommandWait(stream, streamCommand{
		Kind: streamCommandMetadata,
		Intent: InboundIntent{
			Kind:           "metadata",
			RequestID:      requestID,
			ConversationID: conversationID,
		},
	}); err != nil {
		t.Fatalf("barrier command error = %v", err)
	}
	stream.mu.Lock()
	generation := stream.Generation
	status := stream.Status
	phase := stream.Phase
	turnSeq := stream.TurnSeq
	stream.mu.Unlock()
	if generation != baseGeneration+1 || turnSeq != 2 {
		t.Fatalf("generation/turn = (%d, %d), want (%d, 2)", generation, turnSeq, baseGeneration+1)
	}
	if isTerminalStreamStatus(status) || phase == TurnPhaseCanceled {
		t.Fatalf("stale old cancel polluted new generation: status=%s phase=%s", status, phase)
	}
}

// TestR17NewTurnIgnoresOldPendingExecResult 通过真实 Bidi 新轮次验证：
// 旧轮 pending 工具跨代保留并按旧代次隔离，新轮不因旧工具被阻塞计数，
// 旧工具回执被忽略且不会进入新轮历史或匹配到新轮同消息编号的 pending。
func TestR17NewTurnIgnoresOldPendingExecResult(t *testing.T) {
	harness := newR17Harness(t)
	newStarted := make(chan struct{})
	releaseNew := make(chan struct{})
	var releaseOnce sync.Once
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if call == 1 {
			return r17SuccessReply("first-reply")(call, ctx, req, sink)
		}
		close(newStarted)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-releaseNew:
			return r17SuccessReply("second-reply")(call, ctx, req, sink)
		}
	})
	t.Cleanup(func() { releaseOnce.Do(func() { close(releaseNew) }) })
	const (
		requestID      = "req-r17-old-exec"
		conversationID = "conv-r17-old-exec"
	)
	payload1 := runPayload(t, conversationID, "run-r17-old-exec-1", "msg-r17-old-exec-1", "first question")
	if err := r17Append(t, harness.service, requestID, 1, payload1, 10*time.Second); err != nil {
		t.Fatalf("first BidiAppend() error = %v", err)
	}
	r17WaitNewTurn(t, harness, conversationID, 1, 1)
	r17WaitTerminal(t, harness, requestID)

	stream, ok := harness.service.broker.Get(requestID)
	if !ok || stream == nil {
		t.Fatal("stream missing after first turn")
	}
	stream.mu.Lock()
	registerPendingExecLocked(stream, runtimecore.PendingExec{
		ExecID:     "exec-old",
		MessageID:  41,
		ExecKind:   "shell",
		ToolCallID: "call-old",
	})
	stream.mu.Unlock()
	oldGeneration := currentStreamGeneration(stream)

	payload2 := runPayload(t, conversationID, "run-r17-old-exec-2", "msg-r17-old-exec-2", "second question")
	if err := r17Append(t, harness.service, requestID, 1, payload2, 10*time.Second); err != nil {
		t.Fatalf("second BidiAppend() error = %v", err)
	}
	waitSignal(t, newStarted, 5*time.Second, "new provider did not start")
	if currentStreamGeneration(stream) != oldGeneration+1 {
		t.Fatalf("new generation = %d, want %d", currentStreamGeneration(stream), oldGeneration+1)
	}
	if pendingBridgeCount(stream) != 0 {
		t.Fatalf("old pending tool leaked into new turn pending count: %d", pendingBridgeCount(stream))
	}
	if err := harness.service.dispatchInboundIntent(InboundIntent{
		Kind:           "exec_result",
		RequestID:      requestID,
		ConversationID: conversationID,
		ExecClientMessage: &agentv1.ExecClientMessage{
			Id:     41,
			ExecId: "exec-old",
		},
	}); err != nil {
		t.Fatalf("old generation exec result should be ignored, got error = %v", err)
	}
	if err := harness.service.dispatchInboundIntent(InboundIntent{
		Kind:           "exec_result",
		RequestID:      requestID,
		ConversationID: conversationID,
		ExecClientMessage: &agentv1.ExecClientMessage{
			Id:     42,
			ExecId: "exec-unknown",
		},
	}); err == nil {
		t.Fatal("unknown exec result in active turn should still be reported as missing")
	}

	releaseOnce.Do(func() { close(releaseNew) })
	r17WaitNewTurn(t, harness, conversationID, 2, 2)
	r17WaitTerminal(t, harness, requestID)
	texts := r17AssistantTexts(t, harness.store, conversationID)
	if strings.Join(texts, "|") != "first-reply|second-reply" {
		t.Fatalf("assistant texts = %#v, want only both clean replies", texts)
	}
	if selectPending, ok := selectPendingExec("exec-old", 41, stream); ok {
		t.Fatalf("old pending exec became visible in new generation: %+v", selectPending)
	}
}

// TestR17ActorCommandPassedGenerationCheckDoesNotMutateNewTurn 构造确定性交错：
// 旧代 cancel 命令通过 actor 代次校验后停在同步点，此期间 OpenStream 建立新代次；
// 放行后旧命令不得改写新轮的 pending 工具、provider 统计/待完成状态、阶段/终态，
// 也不得发布取消事件，且命令自身必须有界返回，不能悬挂。
func TestR17ActorCommandPassedGenerationCheckDoesNotMutateNewTurn(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-running-command"
		conversationID = "conv-r17-running-command"
	)
	stream, err := harness.service.broker.OpenStream(
		requestID,
		conversationID,
		1,
		"model",
		"model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT,
		"first turn",
	)
	if err != nil || stream == nil {
		t.Fatalf("OpenStream() error = %v stream=%v", err, stream)
	}
	baseGeneration := currentStreamGeneration(stream)

	cancelEntered := make(chan struct{})
	releaseCancel := make(chan struct{})
	var releaseOnce sync.Once
	harness.service.setActorCommandTestHook(func(_ *ActiveStream, command streamCommand) {
		if command.Kind != streamCommandCancel {
			return
		}
		select {
		case <-cancelEntered:
		default:
			close(cancelEntered)
		}
		<-releaseCancel
	})
	t.Cleanup(func() {
		harness.service.setActorCommandTestHook(nil)
		releaseOnce.Do(func() { close(releaseCancel) })
	})

	dispatchDone := make(chan error, 1)
	go func() {
		dispatchDone <- harness.service.postStreamCommandWait(stream, streamCommand{
			Kind:   streamCommandCancel,
			Intent: InboundIntent{Kind: "cancel", RequestID: requestID, CancelReason: "stale running cancel"},
		})
	}()
	waitSignal(t, cancelEntered, 5*time.Second, "old cancel command did not stop after generation check")

	if _, err := harness.service.broker.OpenStream(
		requestID,
		conversationID,
		2,
		"model",
		"model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT,
		"second turn",
	); err != nil {
		t.Fatalf("OpenStream(new generation) error = %v", err)
	}

	// 在新轮上准备可被旧 cancel 误伤的当前代状态。
	var newProviderCanceled atomic.Bool
	stream.mu.Lock()
	registerPendingExecLocked(stream, runtimecore.PendingExec{
		ExecID:     "exec-new-turn",
		MessageID:  88,
		ExecKind:   "shell",
		ToolCallID: "call-new-turn",
	})
	registerPendingInteractionLocked(stream, runtimecore.PendingInteraction{
		InteractionID:   "89",
		InteractionKind: "create_plan",
		ToolCallID:      "interaction-new-turn",
	})
	stream.ProviderStreamStats.ProtocolFinalStatus = "new-turn-stats"
	stream.PendingProviderAction = providerActionResume
	stream.PendingProviderCompletion = &pendingTurnCompletion{
		ConversationID: conversationID,
		RequestID:      requestID,
		TurnSeq:        2,
		ModelCallID:    "new-turn-model-call",
	}
	stream.ConfirmedCheckpointBlobs["new-turn-blob"] = struct{}{}
	stream.PendingCheckpointBlobWrites[77] = "new-turn-blob"
	stream.PendingCheckpoint = &pendingCheckpointPublish{State: &agentv1.ConversationStateStructure{}}
	stream.ProviderCancel = func() { newProviderCanceled.Store(true) }
	backlogBefore := len(stream.Backlog)
	stream.mu.Unlock()

	releaseOnce.Do(func() { close(releaseCancel) })
	select {
	case err := <-dispatchDone:
		if err != nil {
			t.Fatalf("old cancel command returned error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("old cancel command hung after new generation started")
	}

	stream.mu.Lock()
	generation := stream.Generation
	turnSeq := stream.TurnSeq
	status := stream.Status
	phase := stream.Phase
	protocolStatus := stream.ProviderStreamStats.ProtocolFinalStatus
	pendingAction := stream.PendingProviderAction
	pendingCompletion := stream.PendingProviderCompletion
	_, pendingExecPresent := stream.PendingExecs["exec-new-turn"]
	_, pendingInteractionPresent := stream.PendingInteractions["89"]
	_, confirmedBlobPresent := stream.ConfirmedCheckpointBlobs["new-turn-blob"]
	pendingBlob, pendingBlobPresent := stream.PendingCheckpointBlobWrites[77]
	pendingCheckpointPresent := stream.PendingCheckpoint != nil
	providerCancelPresent := stream.ProviderCancel != nil
	backlogAfter := len(stream.Backlog)
	var publishedEnd bool
	var publishedAbort bool
	for _, event := range stream.Backlog {
		if event.End || strings.TrimSpace(event.TerminalErrorCode) != "" {
			publishedEnd = true
		}
		if event.Message != nil {
			publishedAbort = true
		}
	}
	stream.mu.Unlock()

	if generation != baseGeneration+1 || turnSeq != 2 {
		t.Fatalf("generation/turn = (%d, %d), want (%d, 2)", generation, turnSeq, baseGeneration+1)
	}
	if isTerminalStreamStatus(status) || phase == TurnPhaseCanceled {
		t.Fatalf("old command canceled new generation: status=%s phase=%s", status, phase)
	}
	if !pendingExecPresent || !pendingInteractionPresent {
		t.Fatalf("new-turn pending tools changed: exec=%v interaction=%v", pendingExecPresent, pendingInteractionPresent)
	}
	if protocolStatus != "new-turn-stats" {
		t.Fatalf("new-turn provider stats overwritten: protocol_status=%q", protocolStatus)
	}
	if pendingAction != providerActionResume {
		t.Fatalf("new-turn pending provider action overwritten: %q", pendingAction)
	}
	if pendingCompletion == nil || pendingCompletion.ModelCallID != "new-turn-model-call" {
		t.Fatalf("new-turn pending completion overwritten: %+v", pendingCompletion)
	}
	if !confirmedBlobPresent || !pendingBlobPresent || pendingBlob != "new-turn-blob" || !pendingCheckpointPresent {
		t.Fatalf("new-turn checkpoint state overwritten: confirmed=%v pending_blob=%q present=%v checkpoint=%v",
			confirmedBlobPresent, pendingBlob, pendingBlobPresent, pendingCheckpointPresent)
	}
	if newProviderCanceled.Load() || !providerCancelPresent {
		t.Fatalf("old cancel touched new-turn provider cancel: canceled=%v present=%v",
			newProviderCanceled.Load(), providerCancelPresent)
	}
	if backlogAfter != backlogBefore || publishedEnd || publishedAbort {
		t.Fatalf("old command published events into new generation: backlog %d->%d end=%v abort=%v",
			backlogBefore, backlogAfter, publishedEnd, publishedAbort)
	}

	// 同代次取消必须保持原语义：正常取消当前轮并发布终态。
	if err := harness.service.postStreamCommandWait(stream, streamCommand{
		Kind:   streamCommandCancel,
		Intent: InboundIntent{Kind: "cancel", RequestID: requestID, CancelReason: "same-generation cancel"},
	}); err != nil {
		t.Fatalf("same-generation cancel error = %v", err)
	}
	stream.mu.Lock()
	status = stream.Status
	phase = stream.Phase
	backlogAfter = len(stream.Backlog)
	stream.mu.Unlock()
	if !isTerminalStreamStatus(status) || phase != TurnPhaseCanceled {
		t.Fatalf("same-generation cancel did not cancel stream: status=%s phase=%s", status, phase)
	}
	if backlogAfter <= backlogBefore {
		t.Fatalf("same-generation cancel did not publish terminal event: backlog %d->%d", backlogBefore, backlogAfter)
	}
}

// TestR17BrokerNewGenerationPrunesOlderRetiredPendingTools 验证 pending 记录跨多代有界：
// 新代启动保留紧邻上一代用于忽略迟到回执，但会回收更早代次的 exec/interaction，
// 同时清理代次映射中的孤儿项，避免同一 request_id 多轮复用后无限累积。
func TestR17BrokerNewGenerationPrunesOlderRetiredPendingTools(t *testing.T) {
	broker := NewStreamBroker()
	stream, err := broker.OpenStream(
		"req-r17-prune-pending",
		"conv-r17-prune-pending",
		1,
		"model",
		"model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT,
		"first turn",
	)
	if err != nil || stream == nil {
		t.Fatalf("OpenStream() error = %v stream=%v", err, stream)
	}
	stream.mu.Lock()
	// 显式使用非零代次基线，避免依赖 Generation 初值为 0 的脆弱假设。
	stream.Generation = 7
	baseGeneration := stream.Generation
	registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-gen0", MessageID: 10, ExecKind: "read"})
	registerPendingInteractionLocked(stream, runtimecore.PendingInteraction{InteractionID: "20", InteractionKind: "create_plan"})
	// 制造只有代次映射、没有 pending 记录的孤儿键，验证 reset 会清理它们。
	stream.PendingExecGenerations["exec-orphan"] = baseGeneration
	stream.PendingInteractionGenerations["interaction-orphan"] = baseGeneration
	// 制造缺少显式代次映射的记录，验证回退为“当前即将退役的上一代”并保留一轮。
	stream.PendingExecs["exec-unmapped"] = runtimecore.PendingExec{ExecID: "exec-unmapped", MessageID: 12, ExecKind: "read"}
	stream.PendingInteractions["22"] = runtimecore.PendingInteraction{InteractionID: "22", InteractionKind: "create_plan"}
	stream.mu.Unlock()

	if _, err := broker.OpenStream(stream.RequestID, stream.ConversationID, 2, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "second turn"); err != nil {
		t.Fatalf("OpenStream(turn 2) error = %v", err)
	}
	stream.mu.Lock()
	if _, ok := stream.PendingExecGenerations["exec-orphan"]; ok {
		stream.mu.Unlock()
		t.Fatal("orphan exec generation key was not cleaned")
	}
	if _, ok := stream.PendingInteractionGenerations["interaction-orphan"]; ok {
		stream.mu.Unlock()
		t.Fatal("orphan interaction generation key was not cleaned")
	}
	if _, ok := stream.PendingExecs["exec-gen0"]; !ok {
		stream.mu.Unlock()
		t.Fatal("immediately retired exec record was pruned too early; late receipt would no longer be ignorable")
	}
	if _, ok := stream.PendingInteractions["20"]; !ok {
		stream.mu.Unlock()
		t.Fatal("immediately retired interaction record was pruned too early")
	}
	if _, ok := stream.PendingExecs["exec-unmapped"]; !ok {
		stream.mu.Unlock()
		t.Fatal("exec record without generation mapping was not retained as previous generation")
	}
	if _, ok := stream.PendingInteractions["22"]; !ok {
		stream.mu.Unlock()
		t.Fatal("interaction record without generation mapping was not retained as previous generation")
	}
	if got := pendingExecGenerationLocked(stream, "exec-unmapped"); got != baseGeneration {
		stream.mu.Unlock()
		t.Fatalf("unmapped exec fallback generation = %d, want %d", got, baseGeneration)
	}
	if got := pendingInteractionGenerationLocked(stream, "22"); got != baseGeneration {
		stream.mu.Unlock()
		t.Fatalf("unmapped interaction fallback generation = %d, want %d", got, baseGeneration)
	}
	registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-gen1", MessageID: 11, ExecKind: "read"})
	registerPendingInteractionLocked(stream, runtimecore.PendingInteraction{InteractionID: "21", InteractionKind: "create_plan"})
	stream.mu.Unlock()
	if !stalePendingExecExists(&agentv1.ExecClientMessage{ExecId: "exec-gen0", Id: 10}, stream) {
		t.Fatal("previous-generation exec should remain recognizable as stale")
	}

	if _, err := broker.OpenStream(stream.RequestID, stream.ConversationID, 3, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "third turn"); err != nil {
		t.Fatalf("OpenStream(turn 3) error = %v", err)
	}
	stream.mu.Lock()
	_, oldExecPresent := stream.PendingExecs["exec-gen0"]
	_, oldInteractionPresent := stream.PendingInteractions["21"]
	_, unmappedExecPresent := stream.PendingExecs["exec-unmapped"]
	_, unmappedInteractionPresent := stream.PendingInteractions["22"]
	_, gen1ExecPresent := stream.PendingExecs["exec-gen1"]
	_, gen0InteractionPresent := stream.PendingInteractions["20"]
	execGenerations := len(stream.PendingExecGenerations)
	interactionGenerations := len(stream.PendingInteractionGenerations)
	gen1ExecGeneration := pendingExecGenerationLocked(stream, "exec-gen1")
	gen1InteractionGeneration := pendingInteractionGenerationLocked(stream, "21")
	stream.mu.Unlock()

	if oldExecPresent || gen0InteractionPresent || unmappedExecPresent || unmappedInteractionPresent {
		t.Fatalf("older generation pending records were not pruned: exec0=%v interaction0=%v unmapped_exec=%v unmapped_interaction=%v",
			oldExecPresent, gen0InteractionPresent, unmappedExecPresent, unmappedInteractionPresent)
	}
	if !gen1ExecPresent || !oldInteractionPresent {
		t.Fatalf("immediately previous generation pending records were pruned too early: exec1=%v interaction1=%v",
			gen1ExecPresent, oldInteractionPresent)
	}
	if execGenerations != 1 || interactionGenerations != 1 {
		t.Fatalf("generation maps not compacted: exec_generations=%d interaction_generations=%d",
			execGenerations, interactionGenerations)
	}
	if gen1ExecGeneration != baseGeneration+1 {
		t.Fatalf("gen1 exec generation = %d, want %d", gen1ExecGeneration, baseGeneration+1)
	}
	if gen1InteractionGeneration != baseGeneration+1 {
		t.Fatalf("gen1 interaction generation = %d, want %d", gen1InteractionGeneration, baseGeneration+1)
	}
	if !stalePendingExecExists(&agentv1.ExecClientMessage{ExecId: "exec-gen0", Id: 10}, stream) {
		t.Fatal("pruned exec from two generations ago lost its stale tombstone")
	}
	if !stalePendingInteractionExists(&agentv1.InteractionResponse{Id: 20}, stream) {
		t.Fatal("pruned interaction from two generations ago lost its stale tombstone")
	}
	if !stalePendingExecExists(&agentv1.ExecClientMessage{ExecId: "exec-gen1", Id: 11}, stream) {
		t.Fatal("previous-generation exec was not reported as stale")
	}
	if !stalePendingInteractionExists(&agentv1.InteractionResponse{Id: 21}, stream) {
		t.Fatal("previous-generation interaction was not reported as stale")
	}
}

// TestR17RetiredPendingTombstonesIgnoreOlderGenerationReceiptsWithBound 验证：
// 更早代次 pending 工具被回收后，跨两代以上的迟到 exec/interaction 回执仍按静默忽略处理，
// 同时墓碑容量有上界，最旧标识会被淘汰，不会随轮次无限累积。
func TestR17RetiredPendingTombstonesIgnoreOlderGenerationReceiptsWithBound(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-tombstone"
		conversationID = "conv-r17-tombstone"
	)
	stream, err := harness.service.broker.OpenStream(
		requestID,
		conversationID,
		1,
		"model",
		"model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT,
		"first turn",
	)
	if err != nil || stream == nil {
		t.Fatalf("OpenStream() error = %v stream=%v", err, stream)
	}
	stream.mu.Lock()
	stream.Generation = 4
	registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-old", MessageID: 10, ExecKind: "shell"})
	registerPendingInteractionLocked(stream, runtimecore.PendingInteraction{InteractionID: "20", InteractionKind: "create_plan"})
	stream.mu.Unlock()
	for turn := int64(2); turn <= 3; turn++ {
		if _, err := harness.service.broker.OpenStream(
			requestID, conversationID, turn, "model", "model-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, fmt.Sprintf("turn %d", turn),
		); err != nil {
			t.Fatalf("OpenStream(turn %d) error = %v", turn, err)
		}
	}
	stream.mu.Lock()
	_, execRecordPresent := stream.PendingExecs["exec-old"]
	_, interactionRecordPresent := stream.PendingInteractions["20"]
	execTombstones := stream.RetiredPendingExecTombstones.recordCount()
	interactionTombstones := stream.RetiredPendingInteractionTombstones.recordCount()
	stream.mu.Unlock()
	if execRecordPresent || interactionRecordPresent {
		t.Fatalf("old pending records were not pruned: exec=%v interaction=%v", execRecordPresent, interactionRecordPresent)
	}
	if execTombstones == 0 || interactionTombstones == 0 {
		t.Fatalf("retired tombstones missing: exec=%d interaction=%d", execTombstones, interactionTombstones)
	}
	if err := harness.service.dispatchInboundIntent(InboundIntent{
		Kind:           "exec_result",
		RequestID:      requestID,
		ConversationID: conversationID,
		ExecClientMessage: &agentv1.ExecClientMessage{
			Id:     10,
			ExecId: "exec-old",
		},
	}); err != nil {
		t.Fatalf("late exec receipt after two generations should be ignored, error = %v", err)
	}
	if err := harness.service.dispatchInboundIntent(InboundIntent{
		Kind:                "interaction_result",
		RequestID:           requestID,
		ConversationID:      conversationID,
		InteractionResponse: &agentv1.InteractionResponse{Id: 20},
	}); err != nil {
		t.Fatalf("late interaction receipt after two generations should be ignored, error = %v", err)
	}

	// 再制造超过墓碑上界的已回收标识，验证容量有上界且最旧项被淘汰、最新项保留。
	const interactionBaseID = 10000
	stream.mu.Lock()
	stream.Generation = 40
	baseGeneration := stream.Generation
	for i := 0; i < pendingRetiredTombstoneLimit+20; i++ {
		execID := fmt.Sprintf("exec-bound-%03d", i)
		registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: execID, ExecKind: "read"})
		interactionID := fmt.Sprintf("%d", interactionBaseID+i)
		registerPendingInteractionLocked(stream, runtimecore.PendingInteraction{InteractionID: interactionID, InteractionKind: "create_plan"})
	}
	stream.mu.Unlock()
	for turn := int64(2); turn <= 3; turn++ {
		if _, err := harness.service.broker.OpenStream(
			requestID, conversationID, int64(baseGeneration)+turn, "model", "model-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, fmt.Sprintf("bounded turn %d", turn),
		); err != nil {
			t.Fatalf("bounded OpenStream(turn %d) error = %v", turn, err)
		}
	}
	stream.mu.Lock()
	execRecords := stream.RetiredPendingExecTombstones.recordCount()
	execIDIndex := len(stream.RetiredPendingExecTombstones.byID)
	interactionRecords := stream.RetiredPendingInteractionTombstones.recordCount()
	interactionIDIndex := len(stream.RetiredPendingInteractionTombstones.byID)
	interactionRanges := stream.RetiredPendingInteractionTombstones.rangeCount()
	stream.mu.Unlock()
	// 每个退役工具只占一条记录：148 个工具回收后恰好保留 128 条，而不是按 key 数折半。
	if execRecords != pendingRetiredTombstoneLimit || execIDIndex != pendingRetiredTombstoneLimit {
		t.Fatalf("exec tombstone bound = (records %d, id index %d), want %d", execRecords, execIDIndex, pendingRetiredTombstoneLimit)
	}
	if interactionRecords != pendingRetiredTombstoneLimit || interactionIDIndex != pendingRetiredTombstoneLimit {
		t.Fatalf("interaction tombstone bound = (records %d, id index %d), want %d",
			interactionRecords, interactionIDIndex, pendingRetiredTombstoneLimit)
	}
	// 淘汰了两段互不相邻的编号：开头的 {20} 与 [10000,10019]，区间不会跨越空洞合并。
	if interactionRanges != 2 {
		t.Fatalf("evicted interaction ids should be summarized as two exact ranges, got %d", interactionRanges)
	}
	newestExec := fmt.Sprintf("exec-bound-%03d", pendingRetiredTombstoneLimit+19)
	newestInteractionID := interactionBaseID + pendingRetiredTombstoneLimit + 19
	oldestInteractionID := interactionBaseID + 20
	evictedInteractionID := interactionBaseID
	if stalePendingExecExists(&agentv1.ExecClientMessage{ExecId: "exec-bound-000"}, stream) {
		t.Fatal("oldest exec tombstone should have been evicted at capacity bound")
	}
	if !stalePendingExecExists(&agentv1.ExecClientMessage{ExecId: newestExec}, stream) {
		t.Fatalf("newest exec tombstone %q should be retained", newestExec)
	}
	if stalePendingInteractionExists(&agentv1.InteractionResponse{Id: 0}, stream) {
		t.Fatal("non-numeric interaction id 0 should not match a tombstone")
	}
	// 被淘汰的记录不再有逐条证据，但它们是本流确证退役过的连续编号，由精确区间摘要继续识别。
	if !stalePendingInteractionExists(&agentv1.InteractionResponse{Id: uint32(evictedInteractionID)}, stream) {
		t.Fatalf("evicted interaction Id=%d should still be recognized by the exact range summary", evictedInteractionID)
	}
	// 区间不跨越空洞：紧邻区间之外、从未退役的编号不能被判为旧回执。
	if stalePendingInteractionExists(&agentv1.InteractionResponse{Id: uint32(interactionBaseID - 1)}, stream) {
		t.Fatal("range summary leaked below the first retired id")
	}
	if stalePendingInteractionExists(&agentv1.InteractionResponse{Id: uint32(interactionBaseID + pendingRetiredTombstoneLimit + 20)}, stream) {
		t.Fatal("range summary leaked above the last retired id")
	}
	if !stalePendingInteractionExists(&agentv1.InteractionResponse{Id: uint32(oldestInteractionID)}, stream) {
		t.Fatalf("first retained interaction tombstone Id=%d should be retained", oldestInteractionID)
	}
	if !stalePendingInteractionExists(&agentv1.InteractionResponse{Id: uint32(newestInteractionID)}, stream) {
		t.Fatalf("newest interaction tombstone Id=%d should be retained", newestInteractionID)
	}
}

// TestR17BrokerGenerationNotReusedAfterRemoveIfIdle 验证同一 request_id 的流被删除后重建时，
// 不会复用旧流代号；旧流绑定的取消意图不得命中新流。
func TestR17BrokerGenerationNotReusedAfterRemoveIfIdle(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-recreated-generation"
		conversationID = "conv-r17-recreated-generation"
	)
	oldStream, err := harness.service.broker.OpenStream(
		requestID,
		conversationID,
		1,
		"model",
		"model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT,
		"first turn",
	)
	if err != nil || oldStream == nil {
		t.Fatalf("OpenStream(old) error = %v stream=%v", err, oldStream)
	}
	oldGeneration := currentStreamGeneration(oldStream)
	oldStream.mu.Lock()
	oldStream.Status = StreamStatusCompleted
	oldStream.mu.Unlock()
	if !harness.service.broker.RemoveIfIdle(requestID) {
		t.Fatal("RemoveIfIdle() did not remove terminal stream")
	}
	newStream, err := harness.service.broker.OpenStream(
		requestID,
		conversationID,
		1,
		"model",
		"model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT,
		"recreated turn",
	)
	if err != nil || newStream == nil {
		t.Fatalf("OpenStream(recreated) error = %v stream=%v", err, newStream)
	}
	if newStream == oldStream {
		t.Fatal("recreated stream reused old object")
	}
	newGeneration := currentStreamGeneration(newStream)
	if newGeneration == oldGeneration {
		t.Fatalf("recreated stream reused generation %d", newGeneration)
	}
	if err := harness.service.handleCancelIntent(InboundIntent{
		Kind:                  "cancel",
		RequestID:             requestID,
		ConversationID:        conversationID,
		CancelReason:          "stale old-stream cancel",
		streamGeneration:      oldGeneration,
		streamGenerationBound: true,
	}); err != nil {
		t.Fatalf("stale old generation cancel returned error = %v", err)
	}
	newStream.mu.Lock()
	status := newStream.Status
	phase := newStream.Phase
	protocolStatus := newStream.ProviderStreamStats.ProtocolFinalStatus
	pendingAction := newStream.PendingProviderAction
	newStream.mu.Unlock()
	if isTerminalStreamStatus(status) || phase == TurnPhaseCanceled {
		t.Fatalf("old generation intent canceled recreated stream: status=%s phase=%s", status, phase)
	}
	if protocolStatus == "canceled" || pendingAction == providerActionNone && status != StreamStatusCreated {
		t.Fatalf("old generation intent polluted recreated stream: status=%s protocol=%q action=%q", status, protocolStatus, pendingAction)
	}
}

// TestR17CancelSideEffectsDoNotLeakIntoNewGeneration 验证取消 handler 在采集旧代快照后换代时，
// 锁外持久化、checkpoint 清理、provider 终态与 phase/model_call 写入都不会污染新轮。
func TestR17CancelSideEffectsDoNotLeakIntoNewGeneration(t *testing.T) {
	harness := newR17Harness(t)
	harness.service.store = nil
	const (
		requestID      = "req-r17-cancel-lease"
		conversationID = "conv-r17-cancel-lease"
	)
	stream, err := harness.service.broker.OpenStream(
		requestID,
		conversationID,
		1,
		"model",
		"model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT,
		"first turn",
	)
	if err != nil || stream == nil {
		t.Fatalf("OpenStream() error = %v stream=%v", err, stream)
	}
	oldGeneration := currentStreamGeneration(stream)
	var oldCanceled atomic.Bool
	stream.mu.Lock()
	stream.Status = StreamStatusStreaming
	stream.Phase = TurnPhaseProviderRunning
	stream.CurrentModelCallID = "old-model-call"
	stream.ProviderPassCount = 1
	stream.ProviderActive = true
	stream.ProviderAccumulatedText = "old-partial-output"
	stream.ProviderAccumulatedReasoning = "old-partial-reasoning"
	stream.ProviderAccumulatedReasoningSignature = "old-signature"
	stream.ProviderStreamStats = ProviderStreamStats{
		Attempt:              1,
		StartedAt:            time.Now().Add(-time.Second),
		ProtocolFinalStatus:  "old-running",
		ModelCallFinalStatus: "running",
	}
	stream.PendingProviderCompletion = &pendingTurnCompletion{
		ConversationID: conversationID,
		RequestID:      requestID,
		TurnSeq:        1,
		ModelCallID:    "old-model-call",
	}
	stream.PendingCheckpoint = &pendingCheckpointPublish{State: &agentv1.ConversationStateStructure{}}
	stream.PendingCheckpointBlobWrites[11] = "old-blob"
	stream.CheckpointConversation = &ConversationFile{
		ConversationID: conversationID,
		CurrentTurnSeq: 1,
		Entries: []HistoryEntry{
			{TurnSeq: 1, RequestID: requestID, Role: "user", Kind: "user_message"},
		},
	}
	stream.ProviderCancel = func() { oldCanceled.Store(true) }
	registerPendingExecLocked(stream, runtimecore.PendingExec{
		ExecID:     "exec-old-cancel",
		MessageID:  77,
		ExecKind:   "shell",
		ToolCallID: "call-old-cancel",
	})
	stream.mu.Unlock()

	entered := make(chan struct{})
	release := make(chan struct{})
	var hookOnce sync.Once
	var releaseOnce sync.Once
	harness.service.setCancelAfterSnapshotTestHook(func(*ActiveStream) {
		hookOnce.Do(func() { close(entered) })
		<-release
	})
	t.Cleanup(func() {
		harness.service.setCancelAfterSnapshotTestHook(nil)
		releaseOnce.Do(func() { close(release) })
	})
	cancelDone := make(chan error, 1)
	go func() {
		cancelDone <- harness.service.handleCancelIntent(InboundIntent{
			Kind:                  "cancel",
			RequestID:             requestID,
			ConversationID:        conversationID,
			CancelReason:          "old typed cancel",
			streamGeneration:      oldGeneration,
			streamGenerationBound: true,
		})
	}()
	waitSignal(t, entered, 5*time.Second, "cancel handler did not reach post-snapshot hook")

	reused, err := harness.service.broker.OpenStream(
		requestID,
		conversationID,
		2,
		"model",
		"model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT,
		"second turn",
	)
	if err != nil || reused != stream {
		t.Fatalf("OpenStream(new generation) error = %v reused=%v", err, reused == stream)
	}
	var newProviderCanceled atomic.Bool
	stream.mu.Lock()
	stream.Status = StreamStatusStreaming
	stream.Phase = TurnPhaseProviderRunning
	stream.CurrentModelCallID = "new-model-call"
	stream.ProviderPassCount = 1
	stream.ProviderAccumulatedText = "new-partial-output"
	stream.ProviderAccumulatedReasoning = "new-partial-reasoning"
	stream.ProviderAccumulatedReasoningSignature = "new-signature"
	stream.ProviderStreamStats = ProviderStreamStats{
		Attempt:              1,
		StartedAt:            time.Now(),
		ProtocolFinalStatus:  "new-running",
		ModelCallFinalStatus: "running",
	}
	stream.PendingProviderAction = providerActionContinue
	stream.PendingProviderCompletion = &pendingTurnCompletion{
		ConversationID: conversationID,
		RequestID:      requestID,
		TurnSeq:        2,
		ModelCallID:    "new-model-call",
	}
	stream.PendingCheckpoint = &pendingCheckpointPublish{State: &agentv1.ConversationStateStructure{}}
	stream.PendingCheckpointBlobWrites[99] = "new-blob"
	stream.ConfirmedCheckpointBlobs["new-confirmed-blob"] = struct{}{}
	stream.FinalizedModelCallIDs["new-model-call"] = struct{}{}
	stream.ProviderTerminalRecorded = false
	stream.CheckpointConversation = &ConversationFile{
		ConversationID: conversationID,
		CurrentTurnSeq: 2,
		Entries:        []HistoryEntry{},
	}
	stream.ProviderCancel = func() { newProviderCanceled.Store(true) }
	registerPendingExecLocked(stream, runtimecore.PendingExec{
		ExecID:     "exec-new-cancel",
		MessageID:  88,
		ExecKind:   "shell",
		ToolCallID: "call-new-cancel",
	})
	stream.mu.Unlock()
	releaseOnce.Do(func() { close(release) })

	select {
	case err := <-cancelDone:
		if err != nil {
			t.Fatalf("stale cancel handler returned error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel handler hung after generation switch")
	}

	stream.mu.Lock()
	generation := stream.Generation
	turnSeq := stream.TurnSeq
	status := stream.Status
	phase := stream.Phase
	protocolStatus := stream.ProviderStreamStats.ProtocolFinalStatus
	modelCallFinal := stream.ProviderStreamStats.ModelCallFinalStatus
	pendingAction := stream.PendingProviderAction
	pendingCompletion := stream.PendingProviderCompletion
	pendingCheckpointPresent := stream.PendingCheckpoint != nil
	pendingBlob, pendingBlobPresent := stream.PendingCheckpointBlobWrites[99]
	_, confirmedPresent := stream.ConfirmedCheckpointBlobs["new-confirmed-blob"]
	_, finalizedPresent := stream.FinalizedModelCallIDs["new-model-call"]
	providerCancelPresent := stream.ProviderCancel != nil
	terminalRecorded := stream.ProviderTerminalRecorded
	_, newPendingExecPresent := stream.PendingExecs["exec-new-cancel"]
	var cancelledTurnEntry bool
	var leakedNewPartial bool
	if stream.CheckpointConversation != nil {
		for _, entry := range stream.CheckpointConversation.Entries {
			if entry.TurnSeq == 2 && entry.Kind == "control" && strings.Contains(string(entry.Payload), "canceled") {
				cancelledTurnEntry = true
			}
			if entry.TurnSeq == 2 && strings.Contains(string(entry.Payload), "new-partial-output") {
				leakedNewPartial = true
			}
		}
	}
	stream.mu.Unlock()

	if generation != currentStreamGenerationFromBase(oldGeneration) || turnSeq != 2 {
		t.Fatalf("generation/turn = (%d, %d), want (%d, 2)", generation, turnSeq, oldGeneration+1)
	}
	if status != StreamStatusStreaming || phase != TurnPhaseProviderRunning {
		t.Fatalf("new generation status/phase polluted: status=%s phase=%s", status, phase)
	}
	if protocolStatus != "new-running" || modelCallFinal != "running" {
		t.Fatalf("new generation provider stats polluted: protocol=%q model_final=%q", protocolStatus, modelCallFinal)
	}
	if pendingAction != providerActionContinue {
		t.Fatalf("new generation pending provider action polluted: %q", pendingAction)
	}
	if pendingCompletion == nil || pendingCompletion.ModelCallID != "new-model-call" {
		t.Fatalf("new generation pending completion polluted: %+v", pendingCompletion)
	}
	if !pendingCheckpointPresent || !pendingBlobPresent || pendingBlob != "new-blob" {
		t.Fatalf("new generation checkpoint state polluted: present=%v blob=%q present=%v", pendingCheckpointPresent, pendingBlob, pendingBlobPresent)
	}
	if !confirmedPresent || !finalizedPresent {
		t.Fatalf("new generation checkpoint/model-call sets polluted: confirmed=%v finalized=%v", confirmedPresent, finalizedPresent)
	}
	if !providerCancelPresent || newProviderCanceled.Load() {
		t.Fatalf("new generation provider cancel polluted: present=%v canceled=%v", providerCancelPresent, newProviderCanceled.Load())
	}
	if terminalRecorded {
		t.Fatal("new generation provider terminal flag polluted")
	}
	if !newPendingExecPresent {
		t.Fatal("new generation pending exec removed by stale cancel")
	}
	if cancelledTurnEntry || leakedNewPartial {
		t.Fatalf("stale cancel wrote new-turn history: cancelled=%v leaked_partial=%v", cancelledTurnEntry, leakedNewPartial)
	}
}

func currentStreamGenerationFromBase(base uint64) uint64 {
	return base + 1
}

// TestR17SupersededRunCommandFailsSequenceAndRetryExecutesOnce 验证旧代 run 命令被丢弃时
// appendSeq 账本走失败回滚而非误提交；随后同载荷重传可正常执行一次。
func TestR17SupersededRunCommandFailsSequenceAndRetryExecutesOnce(t *testing.T) {
	harness := newR17Harness(t)
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		return r17SuccessReply("retried-reply")(call, ctx, req, sink)
	})
	const (
		requestID      = "req-r17-superseded-run"
		conversationID = "conv-r17-superseded-run"
	)
	payload := runPayload(t, conversationID, "run-r17-superseded", "msg-r17-superseded", "question")
	runEntered := make(chan struct{})
	releaseRun := make(chan struct{})
	var enteredOnce sync.Once
	var releaseOnce sync.Once
	harness.service.setActorCommandTestHook(func(_ *ActiveStream, command streamCommand) {
		if command.Kind != streamCommandRun {
			return
		}
		enteredOnce.Do(func() { close(runEntered) })
		<-releaseRun
	})
	t.Cleanup(func() {
		harness.service.setActorCommandTestHook(nil)
		releaseOnce.Do(func() { close(releaseRun) })
	})
	firstDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, payload))
		firstDone <- err
	}()
	waitSignal(t, runEntered, 5*time.Second, "old run command did not reach actor hook")
	// 首次 run 在 handler 执行前被挡在 actor 中；切换到新代次使旧 bound run 过期。
	if _, err := harness.service.broker.OpenStream(
		requestID, conversationID, 1, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "first turn",
	); err != nil {
		t.Fatalf("OpenStream(turn 1) error = %v", err)
	}
	if _, err := harness.service.broker.OpenStream(
		requestID, conversationID, 2, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "second turn",
	); err != nil {
		t.Fatalf("OpenStream(turn 2) error = %v", err)
	}
	releaseOnce.Do(func() { close(releaseRun) })
	select {
	case err := <-firstDone:
		if err == nil {
			t.Fatal("superseded run command was acknowledged as success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("superseded run command hung")
	}
	harness.service.setActorCommandTestHook(nil)

	if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("retried BidiAppend() error = %v", err)
	}
	r17WaitNewTurn(t, harness, conversationID, 1, 1)
	r17WaitTerminal(t, harness, requestID)
	if got := int(harness.calls.Load()); got != 1 {
		t.Fatalf("provider calls after retry = %d, want 1", got)
	}
	texts := r17AssistantTexts(t, harness.store, conversationID)
	if len(texts) != 1 || texts[0] != "retried-reply" {
		t.Fatalf("assistant texts after retry = %#v, want retried-reply once", texts)
	}
	if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("duplicate after retry error = %v", err)
	}
	if got := int(harness.calls.Load()); got != 1 {
		t.Fatalf("duplicate retry restarted provider: calls=%d, want 1", got)
	}
}
