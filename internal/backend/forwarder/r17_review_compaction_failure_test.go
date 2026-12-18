package forwarder

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/gen/agentv1"
	runtimecore "cursor/internal/backend/agent/core"
	modeladapter "cursor/internal/backend/agent/model"
)

// 本文件覆盖 R17 审查缺陷 FIX-06 / WP-07：压缩摘要启动的提交、失败认领与终态闭环。
// 入口均为真实 BidiAppend 触发的 pre-compact pending exec，再经 actor 的
// exec_result / exec_control 入站命令进入 handleExecResult / handleExecControl。
// 全部使用临时 HOME/USERPROFILE/history 与本地 provider 替身，不接触真实环境。

type r17CompactionFixture struct {
	harness        *r17Harness
	requestID      string
	conversationID string
	stream         *ActiveStream
	pending        runtimecore.PendingExec
	summaryCalls   *atomic.Int32
	mainCalls      *atomic.Int32
}

func r17CompactionExecResultIntent(requestID string, conversationID string, pending runtimecore.PendingExec, userMessage string) InboundIntent {
	var message *agentv1.PreCompactRequestResponse
	if userMessage != "" {
		message = &agentv1.PreCompactRequestResponse{UserMessage: stringPtr(userMessage)}
	} else {
		message = &agentv1.PreCompactRequestResponse{}
	}
	return InboundIntent{
		Kind:           "exec_result",
		RequestID:      requestID,
		ConversationID: conversationID,
		ExecClientMessage: &agentv1.ExecClientMessage{
			Id:     pending.MessageID,
			ExecId: pending.ExecID,
			Message: &agentv1.ExecClientMessage_ExecuteHookResult{
				ExecuteHookResult: &agentv1.ExecuteHookResult{
					Response: &agentv1.ExecuteHookResponse{
						Response: &agentv1.ExecuteHookResponse_PreCompact{PreCompact: message},
					},
				},
			},
		},
	}
}

func r17CompactionExecControlThrowIntent(requestID string, conversationID string, pending runtimecore.PendingExec) InboundIntent {
	return InboundIntent{
		Kind:           "exec_control",
		RequestID:      requestID,
		ConversationID: conversationID,
		ExecClientControlMessage: &agentv1.ExecClientControlMessage{
			Message: &agentv1.ExecClientControlMessage_Throw{
				Throw: &agentv1.ExecClientThrow{
					Id:    pending.MessageID,
					Error: "synthetic pre-compact hook throw",
				},
			},
		},
	}
}

func r17SetupPreCompactPending(t *testing.T, name string) *r17CompactionFixture {
	return r17SetupPreCompactPendingWithAck(t, name, true)
}

func r17SetupPreCompactPendingWithUnackedBlobs(t *testing.T, name string) *r17CompactionFixture {
	return r17SetupPreCompactPendingWithAck(t, name, false)
}

func r17SetupPreCompactPendingWithAck(t *testing.T, name string, acknowledgeBlobs bool) *r17CompactionFixture {
	t.Helper()
	harness := newR17Harness(t)
	summaryCalls := &atomic.Int32{}
	mainCalls := &atomic.Int32{}
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if req.EnforceOutputLimit || strings.Contains(req.CompileSummary, "compaction") {
			summaryCalls.Add(1)
			return r17SuccessReply("synthetic compacted summary")(call, ctx, req, sink)
		}
		mainCalls.Add(1)
		return r17SuccessReply("seed reply")(call, ctx, req, sink)
	})
	safe := r17SwitchModeSafeName(name)
	requestID := "req-wp07-" + safe
	conversationID := "conv-wp07-" + safe
	fixture := &r17CompactionFixture{
		harness:        harness,
		requestID:      requestID,
		conversationID: conversationID,
		summaryCalls:   summaryCalls,
		mainCalls:      mainCalls,
	}
	t.Cleanup(func() {
		_ = harness.service.broker.Cancel(requestID, "wp07 test cleanup")
	})

	payload1 := runPayload(t, conversationID, "run-"+requestID+"-1", "msg-"+requestID+"-1", "seed question for compaction")
	if err := r17Append(t, harness.service, requestID, 1, payload1, 10*time.Second); err != nil {
		t.Fatalf("seed BidiAppend() error = %v", err)
	}
	r17WaitTerminal(t, harness, requestID)
	if got := mainCalls.Load(); got != 1 {
		t.Fatalf("seed main provider calls = %d, want 1", got)
	}
	if got := summaryCalls.Load(); got != 0 {
		t.Fatalf("seed summary provider calls = %d, want 0", got)
	}

	payload2 := runPayload(t, conversationID, "run-"+requestID+"-2", "msg-"+requestID+"-2", "/summarize keep decisions")
	if err := r17Append(t, harness.service, requestID, 1, payload2, 10*time.Second); err != nil {
		t.Fatalf("manual summarize BidiAppend() error = %v", err)
	}
	stream := r17Stream(t, harness, requestID)
	fixture.stream = stream
	r17Wait(t, 10*time.Second, "pre-compact pending exec was not opened", func() bool {
		stream.mu.Lock()
		defer stream.mu.Unlock()
		if stream.PendingCompaction == nil {
			return false
		}
		for key, item := range stream.PendingExecs {
			if strings.TrimSpace(item.ExecKind) == "execute_hook_pre_compact" && pendingExecIsCurrentLocked(stream, key) {
				fixture.pending = item
				return true
			}
		}
		return false
	})
	if acknowledgeBlobs {
		// 先通过真实 kv_result 排空开始压缩时排队的 checkpoint blob，保证后续故障只发生在本轮提交。
		r17AcknowledgeCheckpointBlobs(t, harness.service, stream)
		r17Wait(t, 10*time.Second, "pending checkpoint blobs were not acknowledged before exec dispatch", func() bool {
			stream.mu.Lock()
			defer stream.mu.Unlock()
			return len(stream.PendingCheckpointBlobWrites) == 0 && !stream.ProviderActive
		})
	} else {
		// 保留开始压缩时尚未确认的 checkpoint blob，供故障终态的 ACK/超时链路真实消费。
		r17Wait(t, 10*time.Second, "pre-compact checkpoint blobs were not queued before exec dispatch", func() bool {
			stream.mu.Lock()
			defer stream.mu.Unlock()
			return len(stream.PendingCheckpointBlobWrites) > 0 && !stream.ProviderActive
		})
	}
	return fixture
}

func r17CompactionSnapshot(stream *ActiveStream) (status StreamStatus, phase TurnPhase, pending *PendingCompaction, token uint64, modelCallID string, providerActive bool, providerCancel bool, pendingBlobs int) {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.Status, stream.Phase, stream.PendingCompaction, stream.CurrentCompactionToken, stream.CurrentModelCallID, stream.ProviderActive, stream.ProviderCancel != nil, len(stream.PendingCheckpointBlobWrites)
}

func r17CompactionEndStats(stream *ActiveStream) (ends int, failedEnds int, canceledEnds int, failedCodes []string) {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	for _, event := range stream.Backlog {
		if !event.End {
			continue
		}
		ends++
		code := strings.TrimSpace(event.TerminalErrorCode)
		if code == "canceled" {
			canceledEnds++
			continue
		}
		if code != "" || strings.TrimSpace(event.TerminalErrorMessage) != "" {
			failedEnds++
			failedCodes = append(failedCodes, code)
		}
	}
	return ends, failedEnds, canceledEnds, failedCodes
}

func r17CompactionBacklogLen(stream *ActiveStream) int {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return len(stream.Backlog)
}

func r17CompactionEndStatsSince(stream *ActiveStream, start int) (ends int, failedEnds int, canceledEnds int, failedCodes []string) {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if start < 0 {
		start = 0
	}
	if start > len(stream.Backlog) {
		start = len(stream.Backlog)
	}
	for _, event := range stream.Backlog[start:] {
		if !event.End {
			continue
		}
		ends++
		code := strings.TrimSpace(event.TerminalErrorCode)
		if code == "canceled" {
			canceledEnds++
			continue
		}
		if code != "" || strings.TrimSpace(event.TerminalErrorMessage) != "" {
			failedEnds++
			failedCodes = append(failedCodes, code)
		}
	}
	return ends, failedEnds, canceledEnds, failedCodes
}

func r17CompactionPayloadSummaryModelCallID(t *testing.T, entry HistoryEntry) string {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(entry.Payload, &payload); err != nil {
		t.Fatalf("decode compaction_request payload: %v", err)
	}
	value, _ := payload["summary_model_call_id"].(string)
	return strings.TrimSpace(value)
}

func r17CompactionRequestEntries(entries []HistoryEntry) []HistoryEntry {
	var result []HistoryEntry
	for _, entry := range entries {
		if strings.TrimSpace(entry.Kind) == "compaction_request" {
			result = append(result, entry)
		}
	}
	return result
}

func r17CompactionBreakPath(t *testing.T, path string) (restore func()) {
	t.Helper()
	original := cancelBatchRawFile(t, path)
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove %s for write fault: %v", path, err)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatalf("mkdir %s for write fault: %v", path, err)
	}
	var once sync.Once
	restore = func() {
		once.Do(func() {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("remove fault placeholder %s: %v", path, err)
				return
			}
			if err := os.WriteFile(path, original, 0o644); err != nil {
				t.Errorf("restore %s: %v", path, err)
			}
		})
	}
	t.Cleanup(restore)
	return restore
}

func r17CompactionInstallBlockingPreAppendHook(t *testing.T, stream *ActiveStream, mutate func(*ActiveStream)) (entered <-chan struct{}, release func()) {
	t.Helper()
	enteredCh := make(chan struct{})
	releaseCh := make(chan struct{})
	var enteredOnce sync.Once
	var releaseOnce sync.Once
	release = func() { releaseOnce.Do(func() { close(releaseCh) }) }
	hook := func(hookStream *ActiveStream) {
		enteredOnce.Do(func() { close(enteredCh) })
		<-releaseCh
		if mutate != nil {
			mutate(hookStream)
		}
	}
	compactionSummaryPreAppendTestHook.Store(&hook)
	t.Cleanup(func() {
		compactionSummaryPreAppendTestHook.Store(nil)
		release()
	})
	return enteredCh, release
}

func r17CompactionInstallBlockingHook(t *testing.T, target *atomic.Pointer[func(*ActiveStream)], mutate func(*ActiveStream)) (entered <-chan struct{}, release func()) {
	t.Helper()
	enteredCh := make(chan struct{})
	releaseCh := make(chan struct{})
	var enteredOnce sync.Once
	var releaseOnce sync.Once
	release = func() { releaseOnce.Do(func() { close(releaseCh) }) }
	hook := func(hookStream *ActiveStream) {
		enteredOnce.Do(func() { close(enteredCh) })
		<-releaseCh
		if mutate != nil {
			mutate(hookStream)
		}
	}
	target.Store(&hook)
	t.Cleanup(func() {
		target.Store(nil)
		release()
	})
	return enteredCh, release
}

func r17CompactionAssertSettledCause(t *testing.T, err error, contextPath string) *compactionStartSettledError {
	t.Helper()
	var settled *compactionStartSettledError
	if !errors.As(err, &settled) {
		t.Fatalf("dispatch error = %T %v, want *compactionStartSettledError preserving original IO", err, err)
	}
	if settled.cause == nil {
		t.Fatalf("compactionStartSettledError cause is nil: %v", err)
	}
	if !strings.Contains(settled.cause.Error(), contextPath) && !strings.Contains(settled.cause.Error(), "context.json") {
		t.Fatalf("settled error cause %q does not preserve original IO path %q", settled.cause.Error(), contextPath)
	}
	return settled
}

func TestR17ReviewCompactionRequestFailureTerminates(t *testing.T) {
	t.Run("execResultContextWriteFailureBlobAck", func(t *testing.T) {
		fixture := r17SetupPreCompactPendingWithUnackedBlobs(t, t.Name())
		stream := fixture.stream
		beforeStatus, _, beforePending, beforeToken, beforeModelCall, beforeActive, _, _ := r17CompactionSnapshot(stream)
		if beforeStatus != StreamStatusCreated && beforeStatus != StreamStatusStreaming {
			t.Fatalf("unexpected pre-dispatch status = %s", beforeStatus)
		}
		if beforePending == nil || beforeModelCall == "" {
			t.Fatalf("pre-dispatch state missing plan/model call: pending=%v modelCall=%q", beforePending != nil, beforeModelCall)
		}
		if beforeToken == 0 {
			t.Fatalf("pre-dispatch compaction token = %d, want > 0", beforeToken)
		}
		if beforeActive {
			t.Fatal("pre-dispatch provider should not be active")
		}
		summaryBefore := fixture.summaryCalls.Load()
		backlogBefore := r17CompactionBacklogLen(stream)
		restore := r17CompactionBreakPath(t, fixture.harness.store.contextPath(fixture.conversationID))
		err := fixture.harness.service.dispatchInboundIntent(r17CompactionExecResultIntent(fixture.requestID, fixture.conversationID, fixture.pending, "hook note"))
		restore()
		if err == nil {
			t.Fatal("context write failure ExecResult dispatch error = nil, want error")
		}
		r17CompactionAssertSettledCause(t, err, fixture.harness.store.contextPath(fixture.conversationID))
		status, phase, pending, token, modelCallID, active, cancelSet, pendingBlobs := r17CompactionSnapshot(stream)
		if pending != nil {
			t.Fatalf("context write failure left PendingCompaction installed: %+v", pending)
		}
		stream.mu.Lock()
		claimed := stream.CompactionStartFailureClaimed
		stream.mu.Unlock()
		if !claimed {
			t.Fatal("context write failure did not claim CompactionStartFailureClaimed")
		}
		if active || cancelSet {
			t.Fatalf("context write failure left provider active=%v cancel=%v", active, cancelSet)
		}
		if isTerminalStreamStatus(status) {
			t.Fatalf("context write failure reached terminal %s before checkpoint blob ACK (phase=%s)", status, phase)
		}
		if pendingBlobs == 0 {
			t.Fatal("context write failure did not queue failed checkpoint blobs for ACK path")
		}
		if ends, failedEnds, _, _ := r17CompactionEndStatsSince(stream, backlogBefore); ends != 0 || failedEnds != 0 {
			t.Fatalf("failed end emitted before blob ACK: ends=%d failedEnds=%d", ends, failedEnds)
		}
		if got := fixture.summaryCalls.Load(); got != summaryBefore {
			t.Fatalf("summary provider calls after storage failure = %d, want %d", got, summaryBefore)
		}
		if modelCallID == "" {
			t.Fatal("current model call id was cleared unexpectedly")
		}
		if token != beforeToken {
			t.Fatalf("compaction token advanced despite pre-commit failure: before=%d after=%d", beforeToken, token)
		}

		r17AcknowledgeCheckpointBlobs(t, fixture.harness.service, stream)
		r17WaitTerminal(t, fixture.harness, fixture.requestID)
		status, _, pending, _, _, active, _, pendingBlobs = r17CompactionSnapshot(stream)
		if status != StreamStatusFailed {
			t.Fatalf("terminal status after blob ACK = %s, want failed", status)
		}
		if pending != nil || active || pendingBlobs != 0 {
			t.Fatalf("post-terminal state pending=%v active=%v pendingBlobs=%d", pending != nil, active, pendingBlobs)
		}
		ends, failedEnds, canceledEnds, failedCodes := r17CompactionEndStatsSince(stream, backlogBefore)
		if ends != 1 || failedEnds != 1 || canceledEnds != 0 {
			t.Fatalf("failed terminal ends=%d failedEnds=%d canceledEnds=%d codes=%v, want exactly one failed end", ends, failedEnds, canceledEnds, failedCodes)
		}
		if got := fixture.summaryCalls.Load(); got != summaryBefore {
			t.Fatalf("summary provider calls after failed terminal = %d, want %d", got, summaryBefore)
		}
		conversation := r17LoadConversation(t, fixture.harness, fixture.conversationID)
		if requests := r17CompactionRequestEntries(conversation.Entries); len(requests) != 0 {
			t.Fatalf("context write-before failure persisted compaction_request entries: %+v", requests)
		}
		rawRequests := r17CompactionRequestEntries(r17SwitchModeRawContextItems(t, fixture.harness.store, fixture.conversationID))
		if len(rawRequests) != 0 {
			t.Fatalf("raw context has compaction_request after context write failure: %+v", rawRequests)
		}
	})

	t.Run("execControlThrowContextWriteFailureTimeout", func(t *testing.T) {
		fixture := r17SetupPreCompactPendingWithUnackedBlobs(t, t.Name())
		stream := fixture.stream
		_, _, beforePending, beforeToken, beforeModelCall, _, _, _ := r17CompactionSnapshot(stream)
		if beforePending == nil || beforeModelCall == "" {
			t.Fatalf("pre-dispatch state missing plan/model call: pending=%v modelCall=%q", beforePending != nil, beforeModelCall)
		}
		if beforeToken == 0 {
			t.Fatalf("pre-dispatch compaction token = %d, want > 0", beforeToken)
		}
		summaryBefore := fixture.summaryCalls.Load()
		backlogBefore := r17CompactionBacklogLen(stream)
		restore := r17CompactionBreakPath(t, fixture.harness.store.contextPath(fixture.conversationID))
		err := fixture.harness.service.dispatchInboundIntent(r17CompactionExecControlThrowIntent(fixture.requestID, fixture.conversationID, fixture.pending))
		restore()
		if err == nil {
			t.Fatal("context write failure ExecControl dispatch error = nil, want error")
		}
		r17CompactionAssertSettledCause(t, err, fixture.harness.store.contextPath(fixture.conversationID))
		status, phase, pending, token, _, active, cancelSet, pendingBlobs := r17CompactionSnapshot(stream)
		if pending != nil {
			t.Fatalf("ExecControl failure left PendingCompaction installed: %+v", pending)
		}
		stream.mu.Lock()
		claimed := stream.CompactionStartFailureClaimed
		stream.mu.Unlock()
		if !claimed {
			t.Fatal("ExecControl failure did not claim CompactionStartFailureClaimed")
		}
		if active || cancelSet {
			t.Fatalf("ExecControl failure left provider active=%v cancel=%v", active, cancelSet)
		}
		if isTerminalStreamStatus(status) {
			t.Fatalf("ExecControl failure reached terminal %s before 5s blob timeout (phase=%s)", status, phase)
		}
		if pendingBlobs == 0 {
			t.Fatal("ExecControl failure did not queue failed checkpoint blobs for timeout path")
		}
		if ends, failedEnds, _, _ := r17CompactionEndStatsSince(stream, backlogBefore); ends != 0 || failedEnds != 0 {
			t.Fatalf("failed end emitted before blob timeout: ends=%d failedEnds=%d", ends, failedEnds)
		}
		if got := fixture.summaryCalls.Load(); got != summaryBefore {
			t.Fatalf("summary provider calls after ExecControl storage failure = %d, want %d", got, summaryBefore)
		}
		if token != beforeToken {
			t.Fatalf("compaction token changed on failed ExecControl start: before=%d after=%d", beforeToken, token)
		}

		started := time.Now()
		r17Wait(t, 8*time.Second, "failed terminal was not finalized after 5s checkpoint blob timeout", func() bool {
			status, _, _, _, _, _, _, _ := r17CompactionSnapshot(stream)
			return isTerminalStreamStatus(status)
		})
		elapsed := time.Since(started)
		if elapsed < 4*time.Second {
			t.Fatalf("failed terminal emitted before 5s blob timeout: elapsed=%s", elapsed)
		}
		r17WaitTerminal(t, fixture.harness, fixture.requestID)
		status, _, pending, _, _, active, _, pendingBlobs = r17CompactionSnapshot(stream)
		if status != StreamStatusFailed {
			t.Fatalf("terminal status after blob timeout = %s, want failed", status)
		}
		if pending != nil || active || pendingBlobs != 0 {
			t.Fatalf("post-timeout state pending=%v active=%v pendingBlobs=%d", pending != nil, active, pendingBlobs)
		}
		ends, failedEnds, canceledEnds, failedCodes := r17CompactionEndStatsSince(stream, backlogBefore)
		if ends != 1 || failedEnds != 1 || canceledEnds != 0 {
			t.Fatalf("timeout terminal ends=%d failedEnds=%d canceledEnds=%d codes=%v, want exactly one failed end", ends, failedEnds, canceledEnds, failedCodes)
		}
		if got := fixture.summaryCalls.Load(); got != summaryBefore {
			t.Fatalf("summary provider calls after timeout failed terminal = %d, want %d", got, summaryBefore)
		}
		conversation := r17LoadConversation(t, fixture.harness, fixture.conversationID)
		if requests := r17CompactionRequestEntries(conversation.Entries); len(requests) != 0 {
			t.Fatalf("ExecControl context write failure persisted compaction_request entries: %+v", requests)
		}
	})

	t.Run("execResultStateHalfWritePreservesDiagnosticHistory", func(t *testing.T) {
		fixture := r17SetupPreCompactPendingWithUnackedBlobs(t, t.Name())
		stream := fixture.stream
		statePath := fixture.harness.store.statePath(fixture.conversationID)
		staleState := cancelBatchRawFile(t, statePath)
		beforeEntries := len(cloneConversationFile(r17LoadConversation(t, fixture.harness, fixture.conversationID)).Entries)
		_, _, beforePending, beforeToken, _, _, _, _ := r17CompactionSnapshot(stream)
		if beforePending == nil {
			t.Fatal("pre-dispatch pending compaction missing")
		}
		summaryBefore := fixture.summaryCalls.Load()
		backlogBefore := r17CompactionBacklogLen(stream)
		observer := r17InstallSwitchModeObserver(fixture.harness.store)
		var once sync.Once
		observer.setAfterContextSuccess(func() {
			once.Do(func() {
				observer.setAfterContextSuccess(nil)
				if err := os.Remove(statePath); err != nil {
					t.Errorf("remove state.json after context success: %v", err)
					return
				}
				if err := os.Mkdir(statePath, 0o755); err != nil {
					t.Errorf("mkdir state.json placeholder: %v", err)
				}
			})
		})
		err := fixture.harness.service.dispatchInboundIntent(r17CompactionExecResultIntent(fixture.requestID, fixture.conversationID, fixture.pending, "hook note"))
		if err == nil {
			t.Fatal("state half-write ExecResult dispatch error = nil, want error")
		}
		r17CompactionAssertSettledCause(t, err, statePath)
		status, phase, pending, token, _, active, cancelSet, pendingBlobs := r17CompactionSnapshot(stream)
		if pending != nil {
			t.Fatalf("state half-write left PendingCompaction installed: %+v", pending)
		}
		stream.mu.Lock()
		claimed := stream.CompactionStartFailureClaimed
		stream.mu.Unlock()
		if !claimed {
			t.Fatal("state half-write did not claim CompactionStartFailureClaimed")
		}
		if active || cancelSet {
			t.Fatalf("state half-write left provider active=%v cancel=%v", active, cancelSet)
		}
		if isTerminalStreamStatus(status) {
			t.Fatalf("state half-write reached terminal %s before blob ACK (phase=%s)", status, phase)
		}
		if pendingBlobs == 0 {
			t.Fatal("state half-write did not queue failed checkpoint blobs for ACK path")
		}
		if token != beforeToken {
			t.Fatalf("compaction token changed on state half-write failure: before=%d after=%d", beforeToken, token)
		}
		if got := fixture.summaryCalls.Load(); got != summaryBefore {
			t.Fatalf("summary provider calls after state half-write = %d, want %d", got, summaryBefore)
		}
		if contextWrites, stateWrites := observer.writes(); contextWrites != 1 || stateWrites != 1 {
			t.Fatalf("half-write observer counts context=%d state=%d, want 1/1 (failed state write counted)", contextWrites, stateWrites)
		}
		// 恢复 stale state 文件后验证 context.json 已落盘诊断历史且未被删除。
		if err := os.Remove(statePath); err != nil {
			t.Fatalf("remove state placeholder dir: %v", err)
		}
		if err := os.WriteFile(statePath, staleState, 0o644); err != nil {
			t.Fatalf("restore stale state.json: %v", err)
		}
		rawEntries := r17SwitchModeRawContextItems(t, fixture.harness.store, fixture.conversationID)
		rawRequests := r17CompactionRequestEntries(rawEntries)
		if len(rawRequests) != 1 {
			t.Fatalf("raw context compaction_request count after state half-write = %d, want 1", len(rawRequests))
		}
		summaryCallID := r17CompactionPayloadSummaryModelCallID(t, rawRequests[0])
		if summaryCallID == "" {
			t.Fatal("half-written compaction_request missing summary_model_call_id")
		}
		if len(rawEntries) != beforeEntries+1 {
			t.Fatalf("raw context entries after state half-write = %d, want %d (only compaction_request landed)", len(rawEntries), beforeEntries+1)
		}
		if gotState := string(cancelBatchRawFile(t, statePath)); gotState != string(staleState) {
			t.Fatal("stale state.json changed unexpectedly after failed state write")
		}
		r17AcknowledgeCheckpointBlobs(t, fixture.harness.service, stream)
		r17WaitTerminal(t, fixture.harness, fixture.requestID)
		status, _, pending, _, _, active, _, pendingBlobs = r17CompactionSnapshot(stream)
		if status != StreamStatusFailed {
			t.Fatalf("terminal status after state half-write ACK = %s, want failed", status)
		}
		if pending != nil || active || pendingBlobs != 0 {
			t.Fatalf("post-terminal state pending=%v active=%v pendingBlobs=%d", pending != nil, active, pendingBlobs)
		}
		ends, failedEnds, canceledEnds, failedCodes := r17CompactionEndStatsSince(stream, backlogBefore)
		if ends != 1 || failedEnds != 1 || canceledEnds != 0 {
			t.Fatalf("half-write terminal ends=%d failedEnds=%d canceledEnds=%d codes=%v, want exactly one failed end", ends, failedEnds, canceledEnds, failedCodes)
		}
		if got := fixture.summaryCalls.Load(); got != summaryBefore {
			t.Fatalf("summary provider calls after half-write failed terminal = %d, want %d", got, summaryBefore)
		}
		conversation := r17LoadConversation(t, fixture.harness, fixture.conversationID)
		requests := r17CompactionRequestEntries(conversation.Entries)
		if len(requests) != 1 {
			t.Fatalf("fresh store compaction_request count after half-write = %d, want 1", len(requests))
		}
		if got := r17CompactionPayloadSummaryModelCallID(t, requests[0]); got != summaryCallID {
			t.Fatalf("fresh store summary_model_call_id = %q, want preserved %q", got, summaryCallID)
		}
		if count := countEntriesOfKind(conversation, "compacted_summary"); count != 0 {
			t.Fatalf("state half-write unexpectedly persisted compacted_summary count = %d", count)
		}
	})

	t.Run("cleanupSameGenPlanReplacedDoesNotClearOrFail", func(t *testing.T) {
		fixture := r17SetupPreCompactPending(t, t.Name())
		stream := fixture.stream
		stream.mu.Lock()
		originalPlan := clonePendingCompaction(stream.PendingCompaction)
		stream.mu.Unlock()
		if originalPlan == nil {
			t.Fatal("pending compaction plan missing before dispatch")
		}
		planB := clonePendingCompaction(originalPlan)
		planB.Trigger = "auto"
		summaryBefore := fixture.summaryCalls.Load()
		backlogBefore := r17CompactionBacklogLen(stream)
		var hookOnce sync.Once
		hook := func(hookStream *ActiveStream) {
			hookOnce.Do(func() {
				hookStream.mu.Lock()
				hookStream.PendingCompaction = planB
				hookStream.mu.Unlock()
			})
		}
		compactionStartFailureCleanupTestHook.Store(&hook)
		t.Cleanup(func() { compactionStartFailureCleanupTestHook.Store(nil) })
		contextPath := fixture.harness.store.contextPath(fixture.conversationID)
		restore := r17CompactionBreakPath(t, contextPath)
		err := fixture.harness.service.dispatchInboundIntent(r17CompactionExecResultIntent(fixture.requestID, fixture.conversationID, fixture.pending, "hook note"))
		restore()
		if err == nil {
			t.Fatal("cleanup plan replacement dispatch error = nil, want settled error")
		}
		r17CompactionAssertSettledCause(t, err, contextPath)
		stream.mu.Lock()
		pending := stream.PendingCompaction
		claimed := stream.CompactionStartFailureClaimed
		active := stream.ProviderActive
		cancelSet := stream.ProviderCancel != nil
		status := stream.Status
		summaryIDOnB := ""
		if pending != nil {
			summaryIDOnB = pending.SummaryModelCallID
		}
		terminalQueued := stream.PendingCheckpoint != nil && stream.PendingCheckpoint.Terminal.Kind != checkpointTerminalActionNone
		stream.mu.Unlock()
		if pending != planB {
			t.Fatalf("same-generation replacement plan was cleared: pending=%p planB=%p", pending, planB)
		}
		if summaryIDOnB != "" {
			t.Fatalf("replacement plan got summary_model_call_id %q", summaryIDOnB)
		}
		if claimed {
			t.Fatal("plan-replaced failure unexpectedly claimed CompactionStartFailureClaimed")
		}
		if active || cancelSet {
			t.Fatalf("plan-replaced failure left provider active=%v cancel=%v", active, cancelSet)
		}
		if isTerminalStreamStatus(status) {
			t.Fatalf("plan-replaced failure terminated stream with status %s", status)
		}
		if terminalQueued {
			t.Fatal("plan-replaced failure queued failed checkpoint terminal")
		}
		if ends, failedEnds, canceledEnds, _ := r17CompactionEndStatsSince(stream, backlogBefore); ends != 0 || failedEnds != 0 || canceledEnds != 0 {
			t.Fatalf("plan-replaced failure emitted ends=%d failed=%d canceled=%d", ends, failedEnds, canceledEnds)
		}
		if got := fixture.summaryCalls.Load(); got != summaryBefore {
			t.Fatalf("plan-replaced failure started summary provider calls = %d, want %d", got, summaryBefore)
		}
		if rawRequests := r17CompactionRequestEntries(r17SwitchModeRawContextItems(t, fixture.harness.store, fixture.conversationID)); len(rawRequests) != 0 {
			t.Fatalf("plan-replaced failure persisted compaction_request: %+v", rawRequests)
		}
	})

	t.Run("cleanupSameGenCancelDoesNotClearOrFail", func(t *testing.T) {
		fixture := r17SetupPreCompactPending(t, t.Name())
		stream := fixture.stream
		summaryBefore := fixture.summaryCalls.Load()
		backlogBefore := r17CompactionBacklogLen(stream)
		var hookOnce sync.Once
		hook := func(*ActiveStream) {
			hookOnce.Do(func() {
				if err := fixture.harness.service.broker.Cancel(fixture.requestID, "same-gen cancel before cleanup"); err != nil {
					t.Errorf("broker.Cancel() in cleanup seam error = %v", err)
				}
			})
		}
		compactionStartFailureCleanupTestHook.Store(&hook)
		t.Cleanup(func() { compactionStartFailureCleanupTestHook.Store(nil) })
		contextPath := fixture.harness.store.contextPath(fixture.conversationID)
		restore := r17CompactionBreakPath(t, contextPath)
		err := fixture.harness.service.dispatchInboundIntent(r17CompactionExecResultIntent(fixture.requestID, fixture.conversationID, fixture.pending, "hook note"))
		restore()
		if err == nil {
			t.Fatal("cleanup same-gen cancel dispatch error = nil, want settled error")
		}
		r17CompactionAssertSettledCause(t, err, contextPath)
		status, _, _, _, _, active, cancelSet, _ := r17CompactionSnapshot(stream)
		stream.mu.Lock()
		claimed := stream.CompactionStartFailureClaimed
		stream.mu.Unlock()
		if status != StreamStatusCanceled {
			t.Fatalf("status after cancel-before-cleanup = %s, want canceled", status)
		}
		if claimed {
			t.Fatal("canceled-before-cleanup failure unexpectedly claimed CompactionStartFailureClaimed")
		}
		if active || cancelSet {
			t.Fatalf("canceled-before-cleanup left provider active=%v cancel=%v", active, cancelSet)
		}
		ends, failedEnds, canceledEnds, failedCodes := r17CompactionEndStatsSince(stream, backlogBefore)
		if ends != 1 || failedEnds != 0 || canceledEnds != 1 {
			t.Fatalf("canceled-before-cleanup ends=%d failed=%d canceled=%d codes=%v, want one canceled end", ends, failedEnds, canceledEnds, failedCodes)
		}
		if got := fixture.summaryCalls.Load(); got != summaryBefore {
			t.Fatalf("canceled-before-cleanup started summary provider calls = %d, want %d", got, summaryBefore)
		}
		if rawRequests := r17CompactionRequestEntries(r17SwitchModeRawContextItems(t, fixture.harness.store, fixture.conversationID)); len(rawRequests) != 0 {
			t.Fatalf("canceled-before-cleanup persisted compaction_request: %+v", rawRequests)
		}
	})

	t.Run("claimedFailureBlocksNewWorkUntilNewGeneration", func(t *testing.T) {
		fixture := r17SetupPreCompactPendingWithUnackedBlobs(t, t.Name())
		stream := fixture.stream
		stream.mu.Lock()
		originalPlan := clonePendingCompaction(stream.PendingCompaction)
		generation := stream.Generation
		beforePass := stream.ProviderPassCount
		beforeToken := stream.CurrentCompactionToken
		beforeModelCallID := stream.CurrentModelCallID
		stream.mu.Unlock()
		if originalPlan == nil {
			t.Fatal("pending compaction plan missing before dispatch")
		}
		summaryBefore := fixture.summaryCalls.Load()
		mainBefore := fixture.mainCalls.Load()
		backlogBefore := r17CompactionBacklogLen(stream)
		contextPath := fixture.harness.store.contextPath(fixture.conversationID)
		restore := r17CompactionBreakPath(t, contextPath)
		err := fixture.harness.service.dispatchInboundIntent(r17CompactionExecResultIntent(fixture.requestID, fixture.conversationID, fixture.pending, "hook note"))
		restore()
		if err == nil {
			t.Fatal("claimed failure dispatch error = nil, want settled error")
		}
		r17CompactionAssertSettledCause(t, err, contextPath)
		status, phase, pending, token, modelCallID, active, cancelSet, pendingBlobs := r17CompactionSnapshot(stream)
		stream.mu.Lock()
		claimed := stream.CompactionStartFailureClaimed
		pendingExecsBefore := len(stream.PendingExecs)
		stream.mu.Unlock()
		if !claimed {
			t.Fatal("storage failure did not claim CompactionStartFailureClaimed before checkpoint terminal")
		}
		if pending != nil || active || cancelSet {
			t.Fatalf("claimed failure state pending=%v active=%v cancel=%v", pending != nil, active, cancelSet)
		}
		if isTerminalStreamStatus(status) || pendingBlobs == 0 {
			t.Fatalf("claimed failure expected nonterminal waiting for blob ACK: status=%s pendingBlobs=%d", status, pendingBlobs)
		}
		if phase != TurnPhaseCheckpointing {
			t.Fatalf("claimed failure phase = %s, want checkpointing waiting for terminal checkpoint", phase)
		}
		if token != beforeToken || modelCallID != beforeModelCallID {
			t.Fatalf("claimed failure mutated token/modelcall: token %d->%d modelcall %q->%q", beforeToken, token, beforeModelCallID, modelCallID)
		}

		newPlan := &compactionPlan{
			Trigger: "auto", RequestSource: compactionRequestSourceCurrentTurn,
			CurrentTurnSeq: stream.TurnSeq, CurrentRequestID: fixture.requestID,
			PreserveCurrentTurnInputs: true, ContextWindowSize: 128_000,
			MessagesToCompact: 1, CompactTurnCount: 1,
		}
		beginErr := fixture.harness.service.beginPendingCompaction(stream, newPlan)
		var settled *compactionStartSettledError
		if beginErr == nil || !errors.As(beginErr, &settled) {
			t.Fatalf("beginPendingCompaction during claimed failure error = %T %v, want settled error", beginErr, beginErr)
		}
		statusAfterBegin, phaseAfterBegin, pendingAfterBegin, _, modelCallAfterBegin, activeAfterBegin, cancelAfterBegin, blobsAfterBegin := r17CompactionSnapshot(stream)
		stream.mu.Lock()
		pendingExecsAfterBegin := len(stream.PendingExecs)
		stream.mu.Unlock()
		if pendingAfterBegin != nil || activeAfterBegin || cancelAfterBegin || statusAfterBegin != status || phaseAfterBegin != phase || blobsAfterBegin != pendingBlobs || pendingExecsAfterBegin != pendingExecsBefore {
			t.Fatalf("beginPendingCompaction after claim produced work: pending=%v active=%v cancel=%v status=%s phase=%s blobs=%d/%d execs=%d/%d modelcall=%q",
				pendingAfterBegin != nil, activeAfterBegin, cancelAfterBegin, statusAfterBegin, phaseAfterBegin, blobsAfterBegin, pendingBlobs, pendingExecsAfterBegin, pendingExecsBefore, modelCallAfterBegin)
		}

		source := boundStreamSource(generation)
		reconcileErr := fixture.harness.service.reconcileStreamAtSource(stream, source)
		if reconcileErr == nil || !errors.As(reconcileErr, &settled) {
			t.Fatalf("reconcileStream after claim error = %T %v, want settled error", reconcileErr, reconcileErr)
		}
		statusAfterReconcile, phaseAfterReconcile, pendingAfterReconcile, _, _, activeAfterReconcile, _, blobsAfterReconcile := r17CompactionSnapshot(stream)
		if pendingAfterReconcile != nil || activeAfterReconcile || statusAfterReconcile != status || phaseAfterReconcile != phase || blobsAfterReconcile != pendingBlobs {
			t.Fatalf("reconcile after claim produced work: pending=%v active=%v status=%s phase=%s blobs=%d/%d",
				pendingAfterReconcile != nil, activeAfterReconcile, statusAfterReconcile, phaseAfterReconcile, blobsAfterReconcile, pendingBlobs)
		}

		driveErr := fixture.harness.service.driveProviderAtSource(stream, source)
		if driveErr == nil || !errors.As(driveErr, &settled) {
			t.Fatalf("driveProvider after claim error = %T %v, want settled error", driveErr, driveErr)
		}
		statusAfterDrive, phaseAfterDrive, pendingAfterDrive, _, _, activeAfterDrive, _, blobsAfterDrive := r17CompactionSnapshot(stream)
		stream.mu.Lock()
		passAfterDrive := stream.ProviderPassCount
		stream.mu.Unlock()
		if pendingAfterDrive != nil || activeAfterDrive || statusAfterDrive != status || phaseAfterDrive != phase || blobsAfterDrive != pendingBlobs || passAfterDrive != beforePass {
			t.Fatalf("driveProvider after claim produced work: pending=%v active=%v status=%s phase=%s pass=%d/%d blobs=%d/%d",
				pendingAfterDrive != nil, activeAfterDrive, statusAfterDrive, phaseAfterDrive, passAfterDrive, beforePass, blobsAfterDrive, pendingBlobs)
		}
		if fixture.summaryCalls.Load() != summaryBefore || fixture.mainCalls.Load() != mainBefore {
			t.Fatalf("claimed-failure guard invoked provider: summary %d/%d main %d/%d", fixture.summaryCalls.Load(), summaryBefore, fixture.mainCalls.Load(), mainBefore)
		}
		if ends, failedEnds, canceledEnds, _ := r17CompactionEndStatsSince(stream, backlogBefore); ends != 0 || failedEnds != 0 || canceledEnds != 0 {
			t.Fatalf("claimed-failure guards emitted terminal ends=%d failed=%d canceled=%d", ends, failedEnds, canceledEnds)
		}

		r17AcknowledgeCheckpointBlobs(t, fixture.harness.service, stream)
		r17WaitTerminal(t, fixture.harness, fixture.requestID)
		status, _, pending, _, _, active, _, pendingBlobs = r17CompactionSnapshot(stream)
		if status != StreamStatusFailed || pending != nil || active || pendingBlobs != 0 {
			t.Fatalf("claimed failure terminal state status=%s pending=%v active=%v blobs=%d", status, pending != nil, active, pendingBlobs)
		}
		ends, failedEnds, canceledEnds, failedCodes := r17CompactionEndStatsSince(stream, backlogBefore)
		if ends != 1 || failedEnds != 1 || canceledEnds != 0 {
			t.Fatalf("claimed failure terminal ends=%d failed=%d canceled=%d codes=%v, want exactly one failed end", ends, failedEnds, canceledEnds, failedCodes)
		}
		if fixture.summaryCalls.Load() != summaryBefore {
			t.Fatalf("claimed failure terminal started summary provider calls = %d, want %d", fixture.summaryCalls.Load(), summaryBefore)
		}

		const newConversationID = "conv-wp07-claimed-new"
		reused, openErr := fixture.harness.service.broker.OpenStream(
			fixture.requestID, newConversationID, 3, "model-new", "model-new-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "new generation after failure",
		)
		if openErr != nil || reused != stream {
			t.Fatalf("OpenStream(new generation after failure) error = %v reused=%v", openErr, reused == stream)
		}
		stream.mu.Lock()
		claimedAfterReset := stream.CompactionStartFailureClaimed
		pendingAfterReset := stream.PendingCompaction
		activeAfterReset := stream.ProviderActive
		stream.mu.Unlock()
		if claimedAfterReset || pendingAfterReset != nil || activeAfterReset {
			t.Fatalf("new generation did not reset claimed state: claimed=%v pending=%v active=%v", claimedAfterReset, pendingAfterReset != nil, activeAfterReset)
		}
	})

	t.Run("settledErrorDoesNotTriggerGenericFail", func(t *testing.T) {
		harness := newR17Harness(t)
		harness.service.store = nil
		const (
			requestID      = "req-wp07-settled-async"
			conversationID = "conv-wp07-settled-async"
		)
		stream, generation := openR17SourceStream(t, harness, requestID, conversationID)
		source := boundStreamSource(generation)
		cause := errors.New("synthetic original IO cause")
		settledErr := &compactionStartSettledError{cause: cause}
		stream.mu.Lock()
		statusBefore := stream.Status
		phaseBefore := stream.Phase
		pendingCheckpointBefore := stream.PendingCheckpoint
		stream.mu.Unlock()
		backlogBefore := r17CompactionBacklogLen(stream)

		returned := harness.service.settleActorCommandError(stream, streamCommand{Kind: streamCommandTimerFired}, false, settledErr)
		var settled *compactionStartSettledError
		if returned == nil || !errors.As(returned, &settled) || !errors.Is(returned, cause) {
			t.Fatalf("settleActorCommandError(async, settled) = %T %v, want preserved settled error wrapping cause", returned, returned)
		}
		stream.mu.Lock()
		statusAfter := stream.Status
		phaseAfter := stream.Phase
		pendingCheckpointAfter := stream.PendingCheckpoint
		claimedAfter := stream.CompactionStartFailureClaimed
		stream.mu.Unlock()
		if statusAfter != statusBefore || phaseAfter != phaseBefore || pendingCheckpointAfter != pendingCheckpointBefore || claimedAfter {
			t.Fatalf("settled error async settle mutated stream: status %s->%s phase %s->%s checkpoint=%v claimed=%v",
				statusBefore, statusAfter, phaseBefore, phaseAfter, pendingCheckpointBefore != nil, claimedAfter)
		}
		if ends, failedEnds, _, _ := r17CompactionEndStatsSince(stream, backlogBefore); ends != 0 || failedEnds != 0 {
			t.Fatalf("settled error async settle emitted ends=%d failed=%d", ends, failedEnds)
		}

		for name, fn := range map[string]func() error{
			"failStreamIfNonTerminalAtSource": func() error {
				return harness.service.failStreamIfNonTerminalAtSource(stream, source, "unknown", settledErr)
			},
			"failStreamAtSource": func() error {
				return harness.service.failStreamAtSource(stream, source, "unknown", settledErr)
			},
		} {
			retErr := fn()
			if retErr == nil || !errors.As(retErr, &settled) || !errors.Is(retErr, cause) {
				t.Fatalf("%s(settled) = %T %v, want preserved settled error", name, retErr, retErr)
			}
		}
		stream.mu.Lock()
		statusAfter = stream.Status
		phaseAfter = stream.Phase
		pendingCheckpointAfter = stream.PendingCheckpoint
		claimedAfter = stream.CompactionStartFailureClaimed
		stream.mu.Unlock()
		if statusAfter != statusBefore || phaseAfter != phaseBefore || pendingCheckpointAfter != pendingCheckpointBefore || claimedAfter {
			t.Fatalf("fail helpers with settled error mutated stream: status %s->%s phase %s->%s checkpoint=%v claimed=%v",
				statusBefore, statusAfter, phaseBefore, phaseAfter, pendingCheckpointAfter != nil, claimedAfter)
		}
		if ends, failedEnds, _, _ := r17CompactionEndStatsSince(stream, backlogBefore); ends != 0 || failedEnds != 0 {
			t.Fatalf("fail helpers with settled error emitted ends=%d failed=%d", ends, failedEnds)
		}
	})
}

func TestR17ReviewCompactionSupersededFailureDoesNotFailNewTurn(t *testing.T) {
	t.Run("preAppendGenerationSwitchRealExecResult", func(t *testing.T) {
		fixture := r17SetupPreCompactPending(t, t.Name())
		stream := fixture.stream
		oldGeneration := currentStreamGeneration(stream)
		summaryBefore := fixture.summaryCalls.Load()
		entered, release := r17CompactionInstallBlockingPreAppendHook(t, stream, nil)
		done := make(chan error, 1)
		go func() {
			done <- fixture.harness.service.dispatchInboundIntent(r17CompactionExecResultIntent(fixture.requestID, fixture.conversationID, fixture.pending, "hook note"))
		}()
		waitSignal(t, entered, 5*time.Second, "ExecResult did not reach pre-append seam")
		const newConversationID = "conv-wp07-superseded-new"
		reused, err := fixture.harness.service.broker.OpenStream(
			fixture.requestID, newConversationID, 3, "model-new", "model-new-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "new generation turn",
		)
		if err != nil || reused != stream {
			t.Fatalf("OpenStream(new generation) error = %v reused=%v", err, reused == stream)
		}
		stream.mu.Lock()
		stream.CurrentModelCallID = "model-call-new"
		stream.CheckpointConversation = &ConversationFile{
			ConversationID: newConversationID,
			CurrentTurnSeq: 2,
			Entries: []HistoryEntry{{
				TurnSeq: 2, RequestID: fixture.requestID, Role: "user", Kind: "user_message",
				Payload: []byte(`{"text":"new generation turn"}`),
			}},
		}
		stream.mu.Unlock()
		release()
		var dispatchErr error
		select {
		case dispatchErr = <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("ExecResult dispatch did not return after generation switch")
		}
		if dispatchErr != nil {
			t.Fatalf("superseded ExecResult dispatch error = %v, want nil", dispatchErr)
		}
		if currentStreamGeneration(stream) == oldGeneration {
			t.Fatalf("generation did not advance: %d", oldGeneration)
		}
		stream.mu.Lock()
		generation := stream.Generation
		pending := stream.PendingCompaction
		active := stream.ProviderActive
		modelCallID := stream.CurrentModelCallID
		entries := append([]HistoryEntry(nil), stream.CheckpointConversation.Entries...)
		stream.mu.Unlock()
		if generation == oldGeneration {
			t.Fatalf("generation did not advance after old handler returned: %d", oldGeneration)
		}
		if pending != nil || active {
			t.Fatalf("stale compaction failure leaked into new generation: pending=%v active=%v", pending != nil, active)
		}
		if modelCallID != "model-call-new" {
			t.Fatalf("new generation model call changed to %q", modelCallID)
		}
		if len(entries) != 1 || entries[0].Kind != "user_message" {
			t.Fatalf("new generation entries modified: %+v", entries)
		}
		if got := fixture.summaryCalls.Load(); got != summaryBefore {
			t.Fatalf("stale generation started summary provider calls = %d, want %d", got, summaryBefore)
		}
		for _, conversationID := range []string{fixture.conversationID, newConversationID} {
			record, loadErr := fixture.harness.reopenStore().LoadConversation(conversationID)
			if loadErr != nil && !errors.Is(loadErr, errConversationNotFound) {
				t.Fatalf("reopened LoadConversation(%s) error = %v", conversationID, loadErr)
			}
			if record != nil && countEntriesOfKind(record, "compaction_request") != 0 {
				t.Fatalf("stale compaction request persisted to %s", conversationID)
			}
		}
	})

	t.Run("preAppendSameGenPlanReplaced", func(t *testing.T) {
		fixture := r17SetupPreCompactPending(t, t.Name())
		stream := fixture.stream
		stream.mu.Lock()
		originalPlan := clonePendingCompaction(stream.PendingCompaction)
		beforeToken := stream.CurrentCompactionToken
		beforeModelCallID := stream.CurrentModelCallID
		stream.mu.Unlock()
		if originalPlan == nil {
			t.Fatal("pending compaction plan missing before dispatch")
		}
		planB := clonePendingCompaction(originalPlan)
		planB.Trigger = "auto"
		summaryBefore := fixture.summaryCalls.Load()
		backlogBefore := r17CompactionBacklogLen(stream)
		entered, release := r17CompactionInstallBlockingPreAppendHook(t, stream, func(hookStream *ActiveStream) {
			hookStream.mu.Lock()
			hookStream.PendingCompaction = planB
			hookStream.mu.Unlock()
		})
		done := make(chan error, 1)
		go func() {
			done <- fixture.harness.service.dispatchInboundIntent(r17CompactionExecResultIntent(fixture.requestID, fixture.conversationID, fixture.pending, "hook note"))
		}()
		waitSignal(t, entered, 5*time.Second, "ExecResult did not reach pre-append seam")
		release()
		var dispatchErr error
		select {
		case dispatchErr = <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("ExecResult dispatch did not return after same-generation plan replacement")
		}
		if dispatchErr != nil {
			t.Fatalf("same-generation plan replacement dispatch error = %v, want nil (not applied)", dispatchErr)
		}
		stream.mu.Lock()
		pending := stream.PendingCompaction
		token := stream.CurrentCompactionToken
		modelCallID := stream.CurrentModelCallID
		active := stream.ProviderActive
		cancelSet := stream.ProviderCancel != nil
		summaryIDOnB := ""
		if pending != nil {
			summaryIDOnB = pending.SummaryModelCallID
		}
		stream.mu.Unlock()
		if pending != planB {
			t.Fatalf("same-generation replacement plan was not preserved: pending=%p planB=%p", pending, planB)
		}
		if summaryIDOnB != "" {
			t.Fatalf("replacement plan got summary_model_call_id %q", summaryIDOnB)
		}
		if token != beforeToken {
			t.Fatalf("compaction token advanced on precondition rejection: before=%d after=%d", beforeToken, token)
		}
		if modelCallID != beforeModelCallID {
			t.Fatalf("current model call id changed on precondition rejection: before=%q after=%q", beforeModelCallID, modelCallID)
		}
		if active || cancelSet {
			t.Fatalf("precondition rejection left provider active=%v cancel=%v", active, cancelSet)
		}
		if ends, failedEnds, _, _ := r17CompactionEndStatsSince(stream, backlogBefore); ends != 0 || failedEnds != 0 {
			t.Fatalf("precondition rejection emitted terminal ends=%d failedEnds=%d", ends, failedEnds)
		}
		if got := fixture.summaryCalls.Load(); got != summaryBefore {
			t.Fatalf("precondition rejection started summary provider calls = %d, want %d", got, summaryBefore)
		}
		rawRequests := r17CompactionRequestEntries(r17SwitchModeRawContextItems(t, fixture.harness.store, fixture.conversationID))
		if len(rawRequests) != 0 {
			t.Fatalf("precondition rejection persisted compaction_request: %+v", rawRequests)
		}
	})

	t.Run("cleanupGenerationSwitchDoesNotFailNewTurn", func(t *testing.T) {
		fixture := r17SetupPreCompactPending(t, t.Name())
		stream := fixture.stream
		summaryBefore := fixture.summaryCalls.Load()
		backlogBefore := r17CompactionBacklogLen(stream)
		const newConversationID = "conv-wp07-cleanup-gen-new"
		var hookOnce sync.Once
		hook := func(hookStream *ActiveStream) {
			hookOnce.Do(func() {
				reused, err := fixture.harness.service.broker.OpenStream(
					fixture.requestID, newConversationID, 3, "model-new", "model-new-name",
					agentv1.AgentMode_AGENT_MODE_AGENT, "new generation turn",
				)
				if err != nil || reused != hookStream {
					t.Errorf("OpenStream(new generation) error = %v reused=%v", err, reused == hookStream)
					return
				}
				hookStream.mu.Lock()
				hookStream.CurrentModelCallID = "model-call-new"
				hookStream.CheckpointConversation = &ConversationFile{
					ConversationID: newConversationID,
					CurrentTurnSeq: 3,
					Entries: []HistoryEntry{{
						TurnSeq: 3, RequestID: fixture.requestID, Role: "user", Kind: "user_message",
						Payload: []byte(`{"text":"new generation turn"}`),
					}},
				}
				hookStream.mu.Unlock()
			})
		}
		compactionStartFailureCleanupTestHook.Store(&hook)
		t.Cleanup(func() { compactionStartFailureCleanupTestHook.Store(nil) })
		contextPath := fixture.harness.store.contextPath(fixture.conversationID)
		restore := r17CompactionBreakPath(t, contextPath)
		err := fixture.harness.service.dispatchInboundIntent(r17CompactionExecResultIntent(fixture.requestID, fixture.conversationID, fixture.pending, "hook note"))
		restore()
		if err != nil {
			t.Fatalf("generation-switched cleanup failure dispatch error = %v, want nil (superseded folded)", err)
		}
		stream.mu.Lock()
		pending := stream.PendingCompaction
		claimed := stream.CompactionStartFailureClaimed
		active := stream.ProviderActive
		status := stream.Status
		modelCallID := stream.CurrentModelCallID
		entries := append([]HistoryEntry(nil), stream.CheckpointConversation.Entries...)
		stream.mu.Unlock()
		if pending != nil || claimed || active {
			t.Fatalf("old generation failure leaked into new generation: pending=%v claimed=%v active=%v", pending != nil, claimed, active)
		}
		if isTerminalStreamStatus(status) {
			t.Fatalf("old generation failure terminated new generation status=%s", status)
		}
		if modelCallID != "model-call-new" {
			t.Fatalf("new generation model call changed to %q", modelCallID)
		}
		if len(entries) != 1 || entries[0].Kind != "user_message" {
			t.Fatalf("new generation entries modified: %+v", entries)
		}
		if ends, failedEnds, canceledEnds, _ := r17CompactionEndStatsSince(stream, backlogBefore); ends != 0 || failedEnds != 0 || canceledEnds != 0 {
			t.Fatalf("generation-switched old failure emitted ends=%d failed=%d canceled=%d", ends, failedEnds, canceledEnds)
		}
		if got := fixture.summaryCalls.Load(); got != summaryBefore {
			t.Fatalf("generation-switched old failure started summary provider calls = %d, want %d", got, summaryBefore)
		}
		for _, conversationID := range []string{fixture.conversationID, newConversationID} {
			record, loadErr := fixture.harness.reopenStore().LoadConversation(conversationID)
			if loadErr != nil && !errors.Is(loadErr, errConversationNotFound) {
				t.Fatalf("reopened LoadConversation(%s) error = %v", conversationID, loadErr)
			}
			if record != nil && countEntriesOfKind(record, "compaction_request") != 0 {
				t.Fatalf("old failure persisted compaction_request to %s", conversationID)
			}
		}
	})
}

func TestR17ReviewCompactionSuccessStartsOnce(t *testing.T) {
	t.Run("execResultSuccessStartsSummaryOnce", func(t *testing.T) {
		fixture := r17SetupPreCompactPending(t, t.Name())
		stream := fixture.stream
		beforeToken := func() uint64 {
			_, _, _, token, _, _, _, _ := r17CompactionSnapshot(stream)
			return token
		}()
		summaryBefore := fixture.summaryCalls.Load()
		backlogBefore := r17CompactionBacklogLen(stream)
		err := fixture.harness.service.dispatchInboundIntent(r17CompactionExecResultIntent(fixture.requestID, fixture.conversationID, fixture.pending, "hook guidance"))
		if err != nil {
			t.Fatalf("successful ExecResult dispatch error = %v", err)
		}
		r17WaitTerminal(t, fixture.harness, fixture.requestID)
		status, _, pending, token, _, active, _, pendingBlobs := r17CompactionSnapshot(stream)
		if status != StreamStatusCompleted {
			t.Fatalf("manual compaction terminal status = %s, want completed", status)
		}
		if pending != nil || active || pendingBlobs != 0 {
			t.Fatalf("successful terminal state pending=%v active=%v pendingBlobs=%d", pending != nil, active, pendingBlobs)
		}
		if token <= beforeToken {
			t.Fatalf("compaction token = %d, want advanced above pre-dispatch %d on commit", token, beforeToken)
		}
		if got := fixture.summaryCalls.Load(); got != summaryBefore+1 {
			t.Fatalf("summary provider calls = %d, want exactly %d", got, summaryBefore+1)
		}
		if got := fixture.mainCalls.Load(); got != 1 {
			t.Fatalf("main provider calls after manual compaction = %d, want seed call only", got)
		}
		ends, failedEnds, canceledEnds, _ := r17CompactionEndStatsSince(stream, backlogBefore)
		if ends != 1 || failedEnds != 0 || canceledEnds != 0 {
			t.Fatalf("successful terminal ends=%d failedEnds=%d canceledEnds=%d, want one non-failed end", ends, failedEnds, canceledEnds)
		}
		rawRequests := r17CompactionRequestEntries(r17SwitchModeRawContextItems(t, fixture.harness.store, fixture.conversationID))
		if len(rawRequests) != 1 {
			t.Fatalf("raw context compaction_request count = %d, want 1", len(rawRequests))
		}
		rawSummaryID := r17CompactionPayloadSummaryModelCallID(t, rawRequests[0])
		if rawSummaryID == "" {
			t.Fatal("raw compaction_request missing summary_model_call_id")
		}
		conversation := r17LoadConversation(t, fixture.harness, fixture.conversationID)
		requests := r17CompactionRequestEntries(conversation.Entries)
		if len(requests) != 1 {
			t.Fatalf("fresh store compaction_request count = %d, want 1", len(requests))
		}
		if got := r17CompactionPayloadSummaryModelCallID(t, requests[0]); got != rawSummaryID {
			t.Fatalf("fresh store summary_model_call_id = %q, want %q", got, rawSummaryID)
		}
		if count := countEntriesOfKind(conversation, "compacted_summary"); count != 1 {
			t.Fatalf("fresh store compacted_summary count = %d, want 1", count)
		}
		if count := countEntriesOfKind(conversation, "compaction_failed"); count != 0 {
			t.Fatalf("fresh store compaction_failed count = %d, want 0", count)
		}
		// 终态后的重复回执不得再次启动摘要。
		if err := fixture.harness.service.dispatchInboundIntent(r17CompactionExecResultIntent(fixture.requestID, fixture.conversationID, fixture.pending, "hook guidance")); err != nil {
			t.Fatalf("duplicate terminal ExecResult dispatch error = %v", err)
		}
		if got := fixture.summaryCalls.Load(); got != summaryBefore+1 {
			t.Fatalf("duplicate ExecResult restarted summary provider calls = %d, want %d", got, summaryBefore+1)
		}
	})

	t.Run("preAppendSameGenCancelDoesNotPersistOrStart", func(t *testing.T) {
		fixture := r17SetupPreCompactPending(t, t.Name())
		stream := fixture.stream
		beforeStatus, _, beforePending, beforeToken, beforeModelCallID, _, _, _ := r17CompactionSnapshot(stream)
		if beforePending == nil {
			t.Fatal("pending compaction missing before dispatch")
		}
		summaryBefore := fixture.summaryCalls.Load()
		backlogBefore := r17CompactionBacklogLen(stream)
		entered, release := r17CompactionInstallBlockingPreAppendHook(t, stream, nil)
		done := make(chan error, 1)
		go func() {
			done <- fixture.harness.service.dispatchInboundIntent(r17CompactionExecResultIntent(fixture.requestID, fixture.conversationID, fixture.pending, "hook note"))
		}()
		waitSignal(t, entered, 5*time.Second, "ExecResult did not reach pre-append seam")
		if err := fixture.harness.service.broker.Cancel(fixture.requestID, "synthetic same-gen cancel"); err != nil {
			t.Fatalf("broker.Cancel() error = %v", err)
		}
		release()
		var dispatchErr error
		select {
		case dispatchErr = <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("ExecResult dispatch did not return after same-generation cancel")
		}
		if dispatchErr != nil {
			t.Fatalf("same-generation cancel dispatch error = %v, want nil (not applied)", dispatchErr)
		}
		status, _, _, token, modelCallID, active, cancelSet, _ := r17CompactionSnapshot(stream)
		if beforeStatus == StreamStatusCanceled {
			t.Fatalf("unexpected pre-dispatch status = %s", beforeStatus)
		}
		if status != StreamStatusCanceled {
			t.Fatalf("status after same-generation cancel = %s, want canceled", status)
		}
		if token != beforeToken {
			t.Fatalf("compaction token advanced after same-generation cancel: before=%d after=%d", beforeToken, token)
		}
		if modelCallID != beforeModelCallID {
			t.Fatalf("current model call id changed after same-generation cancel: before=%q after=%q", beforeModelCallID, modelCallID)
		}
		if active || cancelSet {
			t.Fatalf("same-generation cancel left provider active=%v cancel=%v", active, cancelSet)
		}
		stream.mu.Lock()
		pendingAfterCancel := stream.PendingCompaction
		stream.mu.Unlock()
		if pendingAfterCancel != nil {
			t.Fatalf("same-generation cancel left PendingCompaction installed: %+v", pendingAfterCancel)
		}
		ends, failedEnds, canceledEnds, _ := r17CompactionEndStatsSince(stream, backlogBefore)
		if failedEnds != 0 || canceledEnds != 1 || ends != 1 {
			t.Fatalf("same-generation cancel ends=%d failedEnds=%d canceledEnds=%d, want one canceled end", ends, failedEnds, canceledEnds)
		}
		if got := fixture.summaryCalls.Load(); got != summaryBefore {
			t.Fatalf("same-generation cancel started summary provider calls = %d, want %d", got, summaryBefore)
		}
		rawRequests := r17CompactionRequestEntries(r17SwitchModeRawContextItems(t, fixture.harness.store, fixture.conversationID))
		if len(rawRequests) != 0 {
			t.Fatalf("same-generation cancel persisted compaction_request: %+v", rawRequests)
		}
	})

	t.Run("postCommitCancelBeforeGoroutineStarts", func(t *testing.T) {
		fixture := r17SetupPreCompactPending(t, t.Name())
		stream := fixture.stream
		_, _, _, beforeToken, _, _, _, _ := r17CompactionSnapshot(stream)
		summaryBefore := fixture.summaryCalls.Load()
		backlogBefore := r17CompactionBacklogLen(stream)
		entered, release := r17CompactionInstallBlockingHook(t, &compactionSummaryPostCommitTestHook, nil)
		done := make(chan error, 1)
		go func() {
			done <- fixture.harness.service.dispatchInboundIntent(r17CompactionExecResultIntent(fixture.requestID, fixture.conversationID, fixture.pending, "hook note"))
		}()
		waitSignal(t, entered, 5*time.Second, "ExecResult did not reach post-commit seam")
		if err := fixture.harness.service.broker.Cancel(fixture.requestID, "cancel after commit before launch"); err != nil {
			t.Fatalf("broker.Cancel() after commit error = %v", err)
		}
		release()
		select {
		case dispatchErr := <-done:
			if dispatchErr != nil {
				t.Fatalf("post-commit cancel dispatch error = %v, want nil", dispatchErr)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("ExecResult dispatch did not return after post-commit cancel")
		}
		status, _, pending, token, modelCallID, active, cancelSet, _ := r17CompactionSnapshot(stream)
		if status != StreamStatusCanceled {
			t.Fatalf("status after post-commit cancel = %s, want canceled", status)
		}
		if token <= beforeToken {
			t.Fatalf("token did not advance on committed request: before=%d after=%d", beforeToken, token)
		}
		if active || cancelSet {
			t.Fatalf("post-commit cancel left provider active=%v cancel=%v", active, cancelSet)
		}
		if pending == nil || pending.SummaryModelCallID == "" || pending.SummaryModelCallID != modelCallID {
			t.Fatalf("committed pending plan/modelcall not preserved on cancel: pending=%v modelCall=%q", pending != nil, modelCallID)
		}
		ends, failedEnds, canceledEnds, failedCodes := r17CompactionEndStatsSince(stream, backlogBefore)
		if ends != 1 || failedEnds != 0 || canceledEnds != 1 {
			t.Fatalf("post-commit cancel ends=%d failed=%d canceled=%d codes=%v, want one canceled end", ends, failedEnds, canceledEnds, failedCodes)
		}
		if got := fixture.summaryCalls.Load(); got != summaryBefore {
			t.Fatalf("post-commit cancel started summary provider calls = %d, want %d", got, summaryBefore)
		}
		rawRequests := r17CompactionRequestEntries(r17SwitchModeRawContextItems(t, fixture.harness.store, fixture.conversationID))
		if len(rawRequests) != 1 {
			t.Fatalf("post-commit cancel raw compaction_request count = %d, want 1 committed", len(rawRequests))
		}
		if rawSummaryID := r17CompactionPayloadSummaryModelCallID(t, rawRequests[0]); rawSummaryID != modelCallID {
			t.Fatalf("committed request summary_model_call_id = %q, want %q", rawSummaryID, modelCallID)
		}
	})

	t.Run("runnerBeforeProviderCancelDoesNotCallProvider", func(t *testing.T) {
		fixture := r17SetupPreCompactPending(t, t.Name())
		stream := fixture.stream
		_, _, _, beforeToken, _, _, _, _ := r17CompactionSnapshot(stream)
		summaryBefore := fixture.summaryCalls.Load()
		backlogBefore := r17CompactionBacklogLen(stream)
		runnerDone := make(chan struct{})
		var runnerOnce sync.Once
		finishHook := func(*ActiveStream) { runnerOnce.Do(func() { close(runnerDone) }) }
		compactionSummaryRunnerFinishedTestHook.Store(&finishHook)
		t.Cleanup(func() { compactionSummaryRunnerFinishedTestHook.Store(nil) })
		providerEntered, releaseProvider := r17CompactionInstallBlockingHook(t, &compactionSummaryBeforeProviderTestHook, nil)
		done := make(chan error, 1)
		go func() {
			done <- fixture.harness.service.dispatchInboundIntent(r17CompactionExecResultIntent(fixture.requestID, fixture.conversationID, fixture.pending, "hook note"))
		}()
		waitSignal(t, providerEntered, 5*time.Second, "summary runner did not reach pre-provider seam")
		if err := fixture.harness.service.broker.Cancel(fixture.requestID, "cancel runner before provider"); err != nil {
			t.Fatalf("broker.Cancel() before provider error = %v", err)
		}
		releaseProvider()
		select {
		case dispatchErr := <-done:
			if dispatchErr != nil {
				t.Fatalf("runner cancel dispatch error = %v, want nil", dispatchErr)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("ExecResult dispatch did not return after runner cancel")
		}
		select {
		case <-runnerDone:
		case <-time.After(5 * time.Second):
			t.Fatal("summary runner did not exit after cancel before provider")
		}
		if got := fixture.summaryCalls.Load(); got != summaryBefore {
			t.Fatalf("runner cancel before provider invoked summary provider calls = %d, want %d", got, summaryBefore)
		}
		status, _, _, token, _, active, cancelSet, _ := r17CompactionSnapshot(stream)
		if status != StreamStatusCanceled {
			t.Fatalf("runner cancel status = %s, want canceled", status)
		}
		if token <= beforeToken {
			t.Fatalf("runner cancel token did not advance on committed request: before=%d after=%d", beforeToken, token)
		}
		if active || cancelSet {
			t.Fatalf("runner cancel left provider active=%v cancel=%v", active, cancelSet)
		}
		ends, failedEnds, canceledEnds, failedCodes := r17CompactionEndStatsSince(stream, backlogBefore)
		if ends != 1 || failedEnds != 0 || canceledEnds != 1 {
			t.Fatalf("runner cancel ends=%d failed=%d canceled=%d codes=%v, want one canceled end", ends, failedEnds, canceledEnds, failedCodes)
		}
		rawRequests := r17CompactionRequestEntries(r17SwitchModeRawContextItems(t, fixture.harness.store, fixture.conversationID))
		if len(rawRequests) != 1 {
			t.Fatalf("runner cancel raw compaction_request count = %d, want 1 committed", len(rawRequests))
		}
		if rawSummaryID := r17CompactionPayloadSummaryModelCallID(t, rawRequests[0]); rawSummaryID == "" {
			t.Fatal("runner cancel committed request missing summary_model_call_id")
		}
	})
}
