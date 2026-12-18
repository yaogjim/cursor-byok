package forwarder

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cursor/gen/agentv1"
	runtimecore "cursor/internal/backend/agent/core"
)

// 本文件覆盖 WP-08 独立复审第 2 项剩余旁路：真实 BidiAppend 已通过 actor
// beginActorCommand、即将/正在进入 handleExecResult 的窗口内，原流终态后移除或同 request
// 被替换。生产绑定 handler 必须使用首次 expected/source 与可信恢复快照精确恢复可恢复 Task，
// 不重查 broker、不刷新替代流、不放宽 FindDispatch；非 Task 维持既有 stale/错误语义。

func r17StartExecResultBidiAppend(t *testing.T, service *Service, requestID string, seq int64, payload []byte) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := service.BidiAppend(ctx, appendRequestFor(requestID, seq, payload))
		done <- err
	}()
	return done
}

func r17WaitExecResultBidiAppend(t *testing.T, done <-chan error, what string) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(15 * time.Second):
		t.Fatalf("%s: BidiAppend did not finish", what)
		return nil
	}
}

// r17ActorExecCommandGate 停在 actor 已通过 beginActorCommand、尚未绑定/调用 handler 的位置。
func r17ActorExecCommandGate(t *testing.T, harness *r17Harness, expected *ActiveStream) *r17Gate {
	t.Helper()
	gate := newR17Gate(t)
	harness.service.setActorCommandTestHook(func(stream *ActiveStream, command streamCommand) {
		if command.Kind != streamCommandExecResult || stream != expected {
			return
		}
		gate.arrive()
	})
	t.Cleanup(func() { harness.service.setActorCommandTestHook(nil) })
	return gate
}

func r17AssertActorCommandBegunFor(t *testing.T, stream *ActiveStream, generation uint64) {
	t.Helper()
	stream.mu.Lock()
	active := stream.ActorCommandActive
	commandGeneration := stream.ActorCommandGeneration
	currentGeneration := stream.Generation
	detached := stream.Detached
	stream.mu.Unlock()
	if detached {
		t.Fatal("old stream detached before beginActorCommand gate was released")
	}
	if !active || commandGeneration != generation || currentGeneration != generation {
		t.Fatalf("actor command not begun on old source: active=%v commandGen=%d currentGen=%d want=%d",
			active, commandGeneration, currentGeneration, generation)
	}
}

func r17OpenOldHandlerRecoveryStream(t *testing.T, fixture *r17RecoveryLookupFixture, label string) *ActiveStream {
	t.Helper()
	stream, err := fixture.harness.service.broker.OpenStream(fixture.requestID, fixture.conversationID, 1,
		"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, label)
	if err != nil || stream == nil {
		t.Fatalf("OpenStream(old) error = %v stream=%v", err, stream)
	}
	return stream
}

func r17InstallNewObjectReplacementAfterRemovingOld(t *testing.T, fixture *r17RecoveryLookupFixture, oldStream *ActiveStream, marker string) (*ActiveStream, r17RecoveryStreamSnapshot) {
	t.Helper()
	if err := fixture.harness.service.broker.Cancel(fixture.requestID, "old parent terminal before handler"); err != nil {
		t.Fatalf("Cancel(old) error = %v", err)
	}
	if !fixture.harness.service.broker.RemoveIfIdle(fixture.requestID) {
		t.Fatal("RemoveIfIdle(old) = false, want terminal old stream removed")
	}
	oldStream.mu.Lock()
	detached := oldStream.Detached
	status := oldStream.Status
	oldStream.mu.Unlock()
	if !detached || status != StreamStatusCanceled {
		t.Fatalf("old stream after terminal/removal = detached:%v status:%s, want true/canceled", detached, status)
	}
	replacement, before, err := r17InstallLookupReplacement(t, fixture.harness, fixture.requestID, fixture.replacementConv, marker, false)
	if err != nil {
		t.Fatalf("install replacement: %v", err)
	}
	if replacement == oldStream {
		t.Fatal("new-object replacement unexpectedly reused old stream pointer")
	}
	return replacement, before
}

func r17ReplaceOldWithSameObjectNewGeneration(t *testing.T, fixture *r17RecoveryLookupFixture, oldStream *ActiveStream, marker string) (*ActiveStream, r17RecoveryStreamSnapshot) {
	t.Helper()
	oldStream.mu.Lock()
	oldGeneration := oldStream.Generation
	oldStream.mu.Unlock()
	if err := fixture.harness.service.broker.Cancel(fixture.requestID, "old parent terminal before same-object replacement"); err != nil {
		t.Fatalf("Cancel(old) error = %v", err)
	}
	replacement, err := fixture.harness.service.broker.OpenStream(fixture.requestID, fixture.replacementConv, 2,
		"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "same-object replacement stream "+marker)
	if err != nil || replacement == nil {
		t.Fatalf("OpenStream(same-object replacement) error = %v stream=%v", err, replacement)
	}
	if replacement != oldStream {
		t.Fatal("same-object replacement did not reuse old stream pointer")
	}
	replacement.mu.Lock()
	newGeneration := replacement.Generation
	conversationID := replacement.ConversationID
	detached := replacement.Detached
	replacement.mu.Unlock()
	if detached || newGeneration <= oldGeneration || conversationID != fixture.replacementConv {
		t.Fatalf("same-object replacement state = detached:%v generation:%d->%d conversation:%q, want active new generation %q",
			detached, oldGeneration, newGeneration, conversationID, fixture.replacementConv)
	}
	r17DecorateRecoveryNewGeneration(t, replacement, marker)
	return replacement, r17RecoveryStreamSnapshotOf(replacement)
}

func r17RegisterLookupTaskPending(t *testing.T, fixture *r17RecoveryLookupFixture, stream *ActiveStream) runtimecore.PendingExec {
	t.Helper()
	pending := runtimecore.PendingExec{
		ExecID:        fixture.execID,
		MessageID:     fixture.messageID,
		ExecKind:      "subagent",
		SubagentRunID: fixture.record.Identity.SubagentRunID,
		ToolCallID:    fixture.record.Identity.ParentToolCallID,
		ModelCallID:   fixture.record.Identity.ParentModelCallID,
		ArgsJSON:      append([]byte(nil), fixture.record.Dispatch.ArgsJSON...),
	}
	stream.mu.Lock()
	registerPendingExecLocked(stream, pending)
	stream.mu.Unlock()
	return pending
}

func TestR17RecoveryHandlerBoundActorAfterBeginCommand(t *testing.T) {
	for _, tc := range []struct {
		name      string
		sameStore bool
	}{
		{name: "terminal_removed_replaced_new_object"},
		{name: "terminal_replaced_same_object_new_generation", sameStore: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := strings.ReplaceAll(tc.name, "_", "-")
			fixture := r17NewRecoveryLookupFixture(t, "handler-"+name, true)
			oldStream := r17OpenOldHandlerRecoveryStream(t, fixture, "old parent active turn")
			oldStream.mu.Lock()
			oldGeneration := oldStream.Generation
			oldStream.mu.Unlock()
			gate := r17ActorExecCommandGate(t, fixture.harness, oldStream)

			payload := r17ExecResultAppendPayload(t, fixture.msg)
			appendDone := r17StartExecResultBidiAppend(t, fixture.harness.service, fixture.requestID, 1, payload)
			gate.waitEntered(t, "exec_result did not reach actorCommandTestHook after beginActorCommand")
			r17AssertActorCommandBegunFor(t, oldStream, oldGeneration)

			var (
				replacement *ActiveStream
				before      r17RecoveryStreamSnapshot
			)
			if tc.sameStore {
				replacement, before = r17ReplaceOldWithSameObjectNewGeneration(t, fixture, oldStream, name)
			} else {
				replacement, before = r17InstallNewObjectReplacementAfterRemovingOld(t, fixture, oldStream, name)
			}
			gate.open()
			appendErr := r17WaitExecResultBidiAppend(t, appendDone, "handler-bound Task recovery")
			r17AssertLookupRecoveryOutcome(t, fixture, replacement, before, appendErr)
		})
	}
}

func TestR17RecoveryHandlerBoundActorLateSourceExitStillRecoversTask(t *testing.T) {
	for _, tc := range []struct {
		name  string
		stage string
	}{
		{name: "after_pending_selected", stage: commandStageExecPendingSelected},
		{name: "after_observation", stage: commandStageExecObservation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := strings.ReplaceAll(tc.name, "_", "-")
			fixture := r17NewRecoveryLookupFixture(t, "handler-late-"+name, true)
			oldStream := r17OpenOldHandlerRecoveryStream(t, fixture, "old parent active turn")
			r17RegisterLookupTaskPending(t, fixture, oldStream)
			gate := r17StageGate(t, fixture.harness, tc.stage)

			payload := r17ExecResultAppendPayload(t, fixture.msg)
			appendDone := r17StartExecResultBidiAppend(t, fixture.harness.service, fixture.requestID, 1, payload)
			gate.waitEntered(t, "exec_result did not reach handler late source exit stage "+tc.stage)
			replacement, before := r17InstallNewObjectReplacementAfterRemovingOld(t, fixture, oldStream, name)
			gate.open()
			appendErr := r17WaitExecResultBidiAppend(t, appendDone, "handler-bound late exit recovery")
			r17AssertLookupRecoveryOutcome(t, fixture, replacement, before, appendErr)
		})
	}
}

func TestR17RecoveryHandlerBoundActorSettlesOnce(t *testing.T) {
	fixture := r17NewRecoveryLookupFixture(t, "handler-settle-once", true)
	oldStream := r17OpenOldHandlerRecoveryStream(t, fixture, "old parent active turn")
	oldStream.mu.Lock()
	oldGeneration := oldStream.Generation
	oldStream.mu.Unlock()
	gate := r17ActorExecCommandGate(t, fixture.harness, oldStream)

	var settleCalls atomic.Int32
	settled := make(chan error, 2)
	dispatchDone := make(chan error, 1)
	intent := InboundIntent{Kind: "exec_result", RequestID: fixture.requestID, ExecClientMessage: fixture.msg}
	go func() {
		dispatchDone <- fixture.harness.service.dispatchInboundIntentWithSettle(nil, intent, func(err error) {
			settleCalls.Add(1)
			settled <- err
		})
	}()
	gate.waitEntered(t, "exec_result did not reach actorCommandTestHook for settle test")
	r17AssertActorCommandBegunFor(t, oldStream, oldGeneration)
	replacement, before := r17InstallNewObjectReplacementAfterRemovingOld(t, fixture, oldStream, "handler-settle-once")
	gate.open()
	var dispatchErr error
	select {
	case dispatchErr = <-dispatchDone:
	case <-time.After(15 * time.Second):
		t.Fatal("dispatchInboundIntentWithSettle did not finish")
	}
	if dispatchErr != nil {
		t.Fatalf("dispatch error = %v, want nil after trusted recovery", dispatchErr)
	}
	if got := settleCalls.Load(); got != 1 {
		t.Fatalf("settle calls = %d, want exactly 1", got)
	}
	select {
	case err := <-settled:
		if err != nil {
			t.Fatalf("settled error = %v, want nil", err)
		}
	default:
		t.Fatal("settle was not invoked synchronously before dispatch return")
	}
	r17AssertLookupRecoveryOutcome(t, fixture, replacement, before, nil)
}

func TestR17RecoveryHandlerBoundCurrentTaskReceiptStillCommitsOnline(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-handler-current"
		conversationID = "conv-r17-handler-current"
		taskCallID     = "call-r17-handler-current-task"
		resultText     = "synthetic current task receipt result"
	)
	stream, pending, record, _ := r17CreateRealTaskDispatch(t, harness, requestID, conversationID, taskCallID)
	callsBefore := int(harness.calls.Load())

	msg := r17SubagentResultMessage(pending.ExecID, pending.MessageID, resultText)
	payload := r17ExecResultAppendPayload(t, msg)
	if err := r17Append(t, harness.service, requestID, 2, payload, 10*time.Second); err != nil {
		t.Fatalf("current Task result BidiAppend(seq=2) error = %v", err)
	}

	freshConv, err := harness.reopenStore().LoadConversation(conversationID)
	if err != nil || freshConv == nil {
		t.Fatalf("fresh LoadConversation after receipt = %v, %v", freshConv, err)
	}
	id := record.Identity
	var toolResults, handoffs, recoveryHandoffs, evidences []HistoryEntry
	for _, entry := range freshConv.Entries {
		if entry.Kind == "tool_result" && entry.ToolCallID == id.ParentToolCallID {
			toolResults = append(toolResults, entry)
			continue
		}
		if entry.Kind != "metadata" {
			continue
		}
		var meta metadataPayload
		if err := json.Unmarshal(entry.Payload, &meta); err != nil {
			continue
		}
		switch meta.Type {
		case "subagent_handoff":
			if valueString(meta.Value, "subagent_run_id") == id.SubagentRunID {
				handoffs = append(handoffs, entry)
			}
		case "subagent_handoff_recovery":
			if valueString(meta.Value, "subagent_run_id") == id.SubagentRunID {
				recoveryHandoffs = append(recoveryHandoffs, entry)
			}
		case executionEvidencePayloadType:
			if evidence, ok := decodeExecutionEvidence(entry); ok &&
				evidence.ToolCallID == id.ParentToolCallID && evidence.ToolKind == executionEvidenceToolKindTask {
				evidences = append(evidences, entry)
			}
		}
	}
	if len(toolResults) != 1 || len(handoffs) != 1 || len(recoveryHandoffs) != 0 || len(evidences) != 1 {
		t.Fatalf("online handoff counts = tool_result:%d handoff:%d recovery_handoff:%d evidence:%d, want 1/1/0/1",
			len(toolResults), len(handoffs), len(recoveryHandoffs), len(evidences))
	}
	if !json.Valid(toolResults[0].Payload) || !strings.Contains(string(toolResults[0].Payload), resultText) {
		t.Fatalf("online tool_result payload = %q, want JSON carrying %q", toolResults[0].Payload, resultText)
	}
	if toolResults[0].IdempotencyKey == "" {
		t.Fatal("online tool_result missing parent commit idempotency key")
	}
	freshRuns := NewSubagentRunStore(harness.historyDir)
	runRecord, err := freshRuns.LoadRun(id.SubagentRunID)
	if err != nil || runRecord == nil {
		t.Fatalf("fresh LoadRun() = %v, %v", runRecord, err)
	}
	if runRecord.Status != SubagentRunParentCommitted {
		t.Fatalf("fresh run status = %s, want %s", runRecord.Status, SubagentRunParentCommitted)
	}
	envelope, err := freshRuns.LoadResult(id.SubagentRunID)
	if err != nil || envelope == nil {
		t.Fatalf("fresh LoadResult() = %v, %v", envelope, err)
	}
	if strings.TrimSpace(envelope.ToolResultPayload) != resultText ||
		envelope.TerminalCategory != SubagentTerminalSucceeded ||
		envelope.ParentCommitKey != toolResults[0].IdempotencyKey {
		t.Fatalf("fresh result envelope mismatch: category=%q payload=%q key=%q tool_result_key=%q",
			envelope.TerminalCategory, envelope.ToolResultPayload, envelope.ParentCommitKey, toolResults[0].IdempotencyKey)
	}
	stream.mu.Lock()
	_, pendingListed := stream.PendingExecs[pending.ExecID]
	stream.mu.Unlock()
	if pendingListed {
		t.Fatalf("current Task pending %q still listed after online receipt", pending.ExecID)
	}
	r17AssertNoExtraTaskDispatch(t, harness, conversationID, record, callsBefore)
	r17AssertCheckpointMatchesFreshStore(t, harness, stream, conversationID)
}

func TestR17RecoveryHandlerBoundNonTaskKeepsStaleAndErrorSemantics(t *testing.T) {
	t.Run("stale_after_source_invalidated", func(t *testing.T) {
		harness := newR17Harness(t)
		const (
			requestID       = "req-r17-handler-nontask-stale"
			conversationID  = "conv-r17-handler-nontask-stale"
			replacementConv = "conv-r17-handler-nontask-stale-replacement"
			execID          = "exec-r17-handler-nontask-stale"
		)
		if _, err := harness.store.CreateConversation(conversationID, agentv1.AgentMode_AGENT_MODE_AGENT, "", "", conversationID); err != nil {
			t.Fatalf("CreateConversation(old) error = %v", err)
		}
		if _, err := harness.store.CreateConversation(replacementConv, agentv1.AgentMode_AGENT_MODE_AGENT, "", "", replacementConv); err != nil {
			t.Fatalf("CreateConversation(replacement) error = %v", err)
		}
		oldStream, err := harness.service.broker.OpenStream(requestID, conversationID, 1,
			"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "old parent non-task")
		if err != nil || oldStream == nil {
			t.Fatalf("OpenStream(old) error = %v stream=%v", err, oldStream)
		}
		oldStream.mu.Lock()
		registerPendingExecLocked(oldStream, runtimecore.PendingExec{
			ExecID: execID, MessageID: 71, ExecKind: "read", ToolCallID: "call-r17-handler-nontask-stale",
			ArgsJSON: []byte(`{"path":"/tmp/r17-handler-nontask-stale.txt"}`),
		})
		oldStream.mu.Unlock()
		gate := r17ActorExecCommandGate(t, harness, oldStream)
		msg := &agentv1.ExecClientMessage{
			ExecId: execID,
			Id:     71,
			Message: &agentv1.ExecClientMessage_ReadResult{ReadResult: &agentv1.ReadResult{
				Result: &agentv1.ReadResult_Success{Success: &agentv1.ReadSuccess{
					Path: "/tmp/r17-handler-nontask-stale.txt", TotalLines: 1, FileSize: 5,
					Output: &agentv1.ReadSuccess_Content{Content: "STALE"},
				}},
			}},
		}
		payload := r17ExecResultAppendPayload(t, msg)
		appendDone := r17StartExecResultBidiAppend(t, harness.service, requestID, 1, payload)
		gate.waitEntered(t, "non-Task exec result did not reach actor after beginActorCommand")

		if err := harness.service.broker.Cancel(requestID, "old parent terminal"); err != nil {
			t.Fatalf("Cancel(old) error = %v", err)
		}
		if !harness.service.broker.RemoveIfIdle(requestID) {
			t.Fatal("RemoveIfIdle(old) = false")
		}
		replacement, err := harness.service.broker.OpenStream(requestID, replacementConv, 1,
			"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "replacement non-task")
		if err != nil || replacement == nil {
			t.Fatalf("OpenStream(replacement) error = %v stream=%v", err, replacement)
		}
		r17DecorateRecoveryNewGeneration(t, replacement, "handler-nontask-stale")
		replacementBefore := r17RecoveryStreamSnapshotOf(replacement)
		oldBefore := r17RecoveryStreamSnapshotOf(oldStream)
		gate.open()
		appendErr := r17WaitExecResultBidiAppend(t, appendDone, "non-Task stale receipt")
		if appendErr != nil {
			t.Fatalf("non-Task stale receipt BidiAppend error = %v, want nil stale ignore", appendErr)
		}
		oldAfter := r17RecoveryStreamSnapshotOf(oldStream)
		r17AssertSnapshotUnchangedExceptCheckpointAndActor(t, "non-Task stale old stream", oldBefore, oldAfter)
		replacementAfter := r17RecoveryStreamSnapshotOf(replacement)
		r17AssertRecoveryStreamSnapshotUnchanged(t, "non-Task stale replacement", replacementBefore, replacementAfter)
		freshOld, err := harness.reopenStore().LoadConversation(conversationID)
		if err != nil || freshOld == nil {
			t.Fatalf("fresh LoadConversation(old) = %v, %v", freshOld, err)
		}
		if len(freshOld.Entries) != 0 {
			t.Fatalf("non-Task stale receipt wrote old conversation entries: %+v", freshOld.Entries)
		}
		freshReplacement, err := harness.reopenStore().LoadConversation(replacementConv)
		if err != nil || freshReplacement == nil {
			t.Fatalf("fresh LoadConversation(replacement) = %v, %v", freshReplacement, err)
		}
		if len(freshReplacement.Entries) != 0 {
			t.Fatalf("non-Task stale receipt wrote replacement conversation entries: %+v", freshReplacement.Entries)
		}
		if calls := int(harness.calls.Load()); calls != 0 {
			t.Fatalf("non-Task stale receipt started provider calls: %d", calls)
		}
	})

	t.Run("active_missing_exec_returns_existing_error", func(t *testing.T) {
		harness := newR17Harness(t)
		const (
			requestID      = "req-r17-handler-nontask-missing"
			conversationID = "conv-r17-handler-nontask-missing"
		)
		if _, err := harness.store.CreateConversation(conversationID, agentv1.AgentMode_AGENT_MODE_AGENT, "", "", conversationID); err != nil {
			t.Fatalf("CreateConversation error = %v", err)
		}
		stream, err := harness.service.broker.OpenStream(requestID, conversationID, 1,
			"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "active non-task missing")
		if err != nil || stream == nil {
			t.Fatalf("OpenStream error = %v stream=%v", err, stream)
		}
		before := r17RecoveryStreamSnapshotOf(stream)
		msg := &agentv1.ExecClientMessage{
			ExecId: "exec-r17-handler-unknown-read",
			Id:     72,
			Message: &agentv1.ExecClientMessage_ReadResult{ReadResult: &agentv1.ReadResult{
				Result: &agentv1.ReadResult_Success{Success: &agentv1.ReadSuccess{
					Path: "/tmp/r17-handler-unknown.txt", TotalLines: 1, FileSize: 5,
					Output: &agentv1.ReadSuccess_Content{Content: "UNKNOWN"},
				}},
			}},
		}
		payload := r17ExecResultAppendPayload(t, msg)
		appendErr := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second)
		if appendErr == nil || !strings.Contains(appendErr.Error(), "pending exec not found") {
			t.Fatalf("missing exec receipt BidiAppend error = %v, want existing pending exec not found error", appendErr)
		}
		after := r17RecoveryStreamSnapshotOf(stream)
		r17AssertSnapshotUnchangedExceptCheckpointAndActor(t, "non-Task missing active receipt", before, after)
		freshConversation, err := harness.reopenStore().LoadConversation(conversationID)
		if err != nil || freshConversation == nil {
			t.Fatalf("fresh LoadConversation = %v, %v", freshConversation, err)
		}
		if len(freshConversation.Entries) != 0 {
			t.Fatalf("missing exec receipt wrote conversation entries: %+v", freshConversation.Entries)
		}
		if calls := int(harness.calls.Load()); calls != 0 {
			t.Fatalf("missing exec receipt started provider calls: %d", calls)
		}
	})
}
