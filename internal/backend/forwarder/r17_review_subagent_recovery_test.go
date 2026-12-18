package forwarder

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/gen/agentv1"
	runtimecore "cursor/internal/backend/agent/core"
	modeladapter "cursor/internal/backend/agent/model"

	"google.golang.org/protobuf/encoding/prototext"
)

// 本文件是 WP-05 / FIX-04 的验收测试：退役 Task 的合法结果仍须沿既有 durable
// 身份精确恢复，但不得影响新轮执行状态，提交后的镜像刷新也必须复核来源。
// 全部使用临时 HOME/USERPROFILE/history 与本地 provider 替身。

func r17SubagentResultMessage(execID string, messageID uint32, finalMessage string) *agentv1.ExecClientMessage {
	return &agentv1.ExecClientMessage{
		ExecId: execID,
		Id:     messageID,
		Message: &agentv1.ExecClientMessage_SubagentResult{
			SubagentResult: &agentv1.SubagentResult{
				Result: &agentv1.SubagentResult_Success{
					Success: &agentv1.SubagentSuccess{FinalMessage: stringPtr(finalMessage)},
				},
			},
		},
	}
}

func r17ForceBackgroundSubagentResultMessage(execID string, messageID uint32) *agentv1.ExecClientMessage {
	return &agentv1.ExecClientMessage{
		ExecId: execID,
		Id:     messageID,
		Message: &agentv1.ExecClientMessage_ForceBackgroundSubagentResult{
			ForceBackgroundSubagentResult: &agentv1.ForceBackgroundSubagentResult{},
		},
	}
}

func r17InstallBlockedTaskProvider(t *testing.T, harness *r17Harness, taskCallID string) <-chan int {
	t.Helper()
	started := make(chan int, 32)
	harness.setHandler(func(call int, ctx context.Context, _ modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		select {
		case started <- call:
		default:
		}
		if call == 1 {
			if err := sink(modeladapter.ModelEvent{
				Kind: modeladapter.ModelEventKindToolLikeCompleted,
				ToolInvocation: &runtimecore.ToolInvocation{
					CallID:   taskCallID,
					ToolName: "Task",
					ArgsJSON: []byte(`{"subagent_type":"generalPurpose","prompt":"synthetic task"}`),
				},
			}); err != nil {
				return err
			}
		}
		<-ctx.Done()
		return ctx.Err()
	})
	return started
}

func r17WaitProviderCallStarted(t *testing.T, started <-chan int, wantCall int, message string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case got := <-started:
			if got >= wantCall {
				return
			}
		case <-deadline:
			t.Fatal(message)
		}
	}
}

func r17StartBlockedProviderTurn(t *testing.T, harness *r17Harness, requestID, conversationID string, turn int, started <-chan int) {
	t.Helper()
	payload := runPayload(t, conversationID,
		fmt.Sprintf("run-%s-%d", requestID, turn),
		fmt.Sprintf("msg-%s-%d", requestID, turn),
		fmt.Sprintf("turn %d question", turn))
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, payload))
		done <- err
	}()
	r17WaitProviderCallStarted(t, started, turn, fmt.Sprintf("turn %d provider did not start", turn))
	r17WaitAppendOK(t, done, fmt.Sprintf("turn %d BidiAppend", turn))
}

// r17CreateRealTaskDispatch 通过真实 BidiAppend + provider Task 事件建立 durable run 与 pending。
func r17CreateRealTaskDispatch(t *testing.T, harness *r17Harness, requestID, conversationID, taskCallID string) (*ActiveStream, runtimecore.PendingExec, *SubagentRunRecord, <-chan int) {
	t.Helper()
	started := r17InstallBlockedTaskProvider(t, harness, taskCallID)
	payload := runPayload(t, conversationID, "run-"+requestID+"-1", "msg-"+requestID+"-1", "first question")
	if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("first BidiAppend() error = %v", err)
	}
	r17WaitProviderCallStarted(t, started, 1, "first provider did not start")
	t.Cleanup(func() {
		_ = harness.service.broker.Cancel(requestID, "r17 wp05 test cleanup")
	})
	stream := r17Stream(t, harness, requestID)
	var (
		pending runtimecore.PendingExec
		record  *SubagentRunRecord
	)
	r17Wait(t, 10*time.Second, "Task pending/durable run was not created", func() bool {
		stream.mu.Lock()
		for _, candidate := range stream.PendingExecs {
			if candidate.ExecKind == "subagent" && candidate.ToolCallID == taskCallID && candidate.SubagentRunID != "" {
				pending = candidate
				stream.mu.Unlock()
				loaded, err := harness.service.subagentRuns.LoadRun(pending.SubagentRunID)
				if err == nil && loaded != nil && loaded.Dispatch != nil {
					record = loaded
					return true
				}
				return false
			}
		}
		stream.mu.Unlock()
		return false
	})
	if pending.ExecID == "" || pending.MessageID == 0 || pending.ModelCallID == "" || pending.SubagentRunID == "" {
		t.Fatalf("incomplete Task pending fixture: %+v", pending)
	}
	if record.Identity.ParentRequestID != requestID ||
		record.Identity.ParentConversationID != conversationID ||
		record.Identity.ParentToolCallID != pending.ToolCallID ||
		record.Identity.ParentModelCallID != pending.ModelCallID ||
		record.Identity.ParentTurnSeq != 1 {
		t.Fatalf("durable identity does not match dispatch fixture: identity=%+v pending=%+v", record.Identity, pending)
	}
	if record.Dispatch.ExecID != pending.ExecID || record.Dispatch.MessageID != pending.MessageID {
		t.Fatalf("durable dispatch does not match pending: dispatch=%+v pending=%+v", record.Dispatch, pending)
	}
	stream.mu.Lock()
	generation := stream.Generation
	pendingGeneration := stream.PendingExecGenerations[pending.ExecID]
	stream.mu.Unlock()
	if pendingGeneration != generation {
		t.Fatalf("fresh Task pending generation = %d, want current %d", pendingGeneration, generation)
	}
	return stream, pending, record, started
}

func r17AssertRetiredClassification(t *testing.T, stream *ActiveStream, msg *agentv1.ExecClientMessage, wantReason string) {
	t.Helper()
	match := classifyExecReceipt(stream, msg.GetExecId(), msg.GetId())
	if match.Verdict != receiptRetired {
		t.Fatalf("receipt verdict = %v (%s), want receiptRetired", match.Verdict, match.Reason)
	}
	if wantReason != "" && match.Reason != wantReason {
		t.Fatalf("receipt reason = %q, want %q", match.Reason, wantReason)
	}
}

// r17AssertRecoveryBatchOnce 从新建文件存储实例读回整个恢复批次，而不是读取服务内存镜像。
func r17AssertRecoveryBatchOnce(t *testing.T, harness *r17Harness, conversationID string, record *SubagentRunRecord, wantPayload string, wantCategory SubagentTerminalCategory) {
	t.Helper()
	freshStore := harness.reopenStore()
	conversation, err := freshStore.LoadConversation(conversationID)
	if err != nil || conversation == nil {
		t.Fatalf("fresh store LoadConversation(%q) = %v, %v", conversationID, conversation, err)
	}
	freshRuns := NewSubagentRunStore(harness.historyDir)
	runRecord, err := freshRuns.LoadRun(record.Identity.SubagentRunID)
	if err != nil || runRecord == nil {
		t.Fatalf("fresh run store LoadRun() = %v, %v", runRecord, err)
	}
	if runRecord.Status != SubagentRunParentCommitted {
		t.Fatalf("fresh run status = %s, want %s", runRecord.Status, SubagentRunParentCommitted)
	}
	envelope, err := freshRuns.LoadResult(record.Identity.SubagentRunID)
	if err != nil || envelope == nil {
		t.Fatalf("fresh run store LoadResult() = %v, %v", envelope, err)
	}
	if wantCategory != "" && envelope.TerminalCategory != wantCategory {
		t.Fatalf("fresh result category = %q, want %q", envelope.TerminalCategory, wantCategory)
	}
	if wantPayload != "" && strings.TrimSpace(envelope.ToolResultPayload) != strings.TrimSpace(wantPayload) {
		t.Fatalf("fresh result payload = %q, want %q", envelope.ToolResultPayload, wantPayload)
	}
	id := record.Identity
	var toolResults, handoffs, evidences []HistoryEntry
	for _, entry := range conversation.Entries {
		if entry.Kind == "tool_result" && entry.ToolCallID == id.ParentToolCallID {
			toolResults = append(toolResults, entry)
			continue
		}
		if entry.Kind != "metadata" {
			continue
		}
		var payload metadataPayload
		if err := json.Unmarshal(entry.Payload, &payload); err != nil {
			continue
		}
		switch payload.Type {
		case "subagent_handoff_recovery":
			if valueString(payload.Value, "subagent_run_id") == id.SubagentRunID {
				handoffs = append(handoffs, entry)
			}
		case executionEvidencePayloadType:
			if evidence, ok := decodeExecutionEvidence(entry); ok &&
				evidence.ToolCallID == id.ParentToolCallID && evidence.ToolKind == executionEvidenceToolKindTask {
				evidences = append(evidences, entry)
			}
		}
	}
	if len(toolResults) != 1 || len(handoffs) != 1 || len(evidences) != 1 {
		t.Fatalf("fresh recovery batch counts = tool_result:%d handoff:%d evidence:%d, want 1/1/1 (entries=%d)",
			len(toolResults), len(handoffs), len(evidences), len(conversation.Entries))
	}
	trEntry := toolResults[0]
	if trEntry.RequestID != id.ParentRequestID || trEntry.TurnSeq != id.ParentTurnSeq || trEntry.ModelCallID != id.ParentModelCallID || trEntry.ToolCallID != id.ParentToolCallID {
		t.Fatalf("tool_result attribution = {request:%q turn:%d model:%q tool:%q}, want {request:%q turn:%d model:%q tool:%q}",
			trEntry.RequestID, trEntry.TurnSeq, trEntry.ModelCallID, trEntry.ToolCallID,
			id.ParentRequestID, id.ParentTurnSeq, id.ParentModelCallID, id.ParentToolCallID)
	}
	if trEntry.IdempotencyKey != envelope.ParentCommitKey || strings.TrimSpace(envelope.ParentCommitKey) == "" {
		t.Fatalf("tool_result idempotency key = %q, envelope key = %q", trEntry.IdempotencyKey, envelope.ParentCommitKey)
	}
	var trPayload toolResultEntryPayload
	if err := json.Unmarshal(trEntry.Payload, &trPayload); err != nil {
		t.Fatalf("decode tool_result payload: %v", err)
	}
	if trPayload.ToolCallID != id.ParentToolCallID || trPayload.ToolName != "Task" {
		t.Fatalf("tool_result payload identity = {tool:%q name:%q}, want Task/%q", trPayload.ToolCallID, trPayload.ToolName, id.ParentToolCallID)
	}
	if wantPayload != "" && strings.TrimSpace(trPayload.ResultText) != strings.TrimSpace(wantPayload) {
		t.Fatalf("tool_result payload text = %q, want %q", trPayload.ResultText, wantPayload)
	}

	handoff := handoffs[0]
	if handoff.RequestID != id.ParentRequestID || handoff.TurnSeq != id.ParentTurnSeq {
		t.Fatalf("handoff attribution = {request:%q turn:%d}, want {request:%q turn:%d}",
			handoff.RequestID, handoff.TurnSeq, id.ParentRequestID, id.ParentTurnSeq)
	}
	var handoffPayload metadataPayload
	if err := json.Unmarshal(handoff.Payload, &handoffPayload); err != nil {
		t.Fatalf("decode handoff metadata: %v", err)
	}
	if got := valueString(handoffPayload.Value, "parent_commit_key"); got != envelope.ParentCommitKey {
		t.Fatalf("handoff parent_commit_key = %q, want %q", got, envelope.ParentCommitKey)
	}
	if got := valueString(handoffPayload.Value, "parent_model_call_id"); got != id.ParentModelCallID {
		t.Fatalf("handoff parent_model_call_id = %q, want %q", got, id.ParentModelCallID)
	}
	if got := valueString(handoffPayload.Value, "parent_tool_call_id"); got != id.ParentToolCallID {
		t.Fatalf("handoff parent_tool_call_id = %q, want %q", got, id.ParentToolCallID)
	}
	if got := valueString(handoffPayload.Value, "parent_conversation_id"); got != id.ParentConversationID {
		t.Fatalf("handoff parent_conversation_id = %q, want %q", got, id.ParentConversationID)
	}
	if got := valueString(handoffPayload.Value, "terminal_category"); got != string(envelope.TerminalCategory) {
		t.Fatalf("handoff terminal_category = %q, want %q", got, envelope.TerminalCategory)
	}

	ev := evidences[0]
	if ev.RequestID != id.ParentRequestID || ev.TurnSeq != id.ParentTurnSeq || ev.ModelCallID != id.ParentModelCallID || ev.ToolCallID != id.ParentToolCallID {
		t.Fatalf("evidence attribution = {request:%q turn:%d model:%q tool:%q}, want {request:%q turn:%d model:%q tool:%q}",
			ev.RequestID, ev.TurnSeq, ev.ModelCallID, ev.ToolCallID,
			id.ParentRequestID, id.ParentTurnSeq, id.ParentModelCallID, id.ParentToolCallID)
	}
	evidenceRecord, ok := decodeExecutionEvidence(ev)
	if !ok {
		t.Fatalf("decode evidence entry failed: %+v", ev)
	}
	wantTerminal := executionEvidenceTerminalSuccess
	if envelope.TerminalCategory == SubagentTerminalCanceled {
		wantTerminal = executionEvidenceTerminalCanceled
	}
	if evidenceRecord.TerminalStatus != wantTerminal || evidenceRecord.ToolKind != executionEvidenceToolKindTask {
		t.Fatalf("evidence payload = {status:%q kind:%q}, want {%q task}", evidenceRecord.TerminalStatus, evidenceRecord.ToolKind, wantTerminal)
	}
}

func valueString(values map[string]any, key string) string {
	if values == nil {
		return ""
	}
	value, _ := values[key].(string)
	return value
}

type r17RecoveryStreamSnapshot struct {
	Generation                uint64
	Status                    StreamStatus
	Phase                     TurnPhase
	Mode                      agentv1.AgentMode
	TurnSeq                   int64
	ConversationID            string
	LatestUserText            string
	ProviderActive            bool
	PendingProviderAction     providerAction
	PendingProviderCompletion bool
	ProviderPassCount         int
	CurrentProviderToken      uint64
	StreamSource              string
	ProviderAccumulatedText   string
	Backlog                   []string
	PendingExecs              map[string]runtimecore.PendingExec
	PendingExecGenerations    map[string]uint64
	PendingInteractionCount   int
	PendingCheckpoint         bool
	PendingCompaction         bool
	Checkpoint                string
	ActorMailbox              bool
}

func r17RecoveryStreamSnapshotOf(stream *ActiveStream) r17RecoveryStreamSnapshot {
	if stream == nil {
		return r17RecoveryStreamSnapshot{}
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	backlog := make([]string, 0, len(stream.Backlog))
	for _, event := range stream.Backlog {
		if event.Message != nil {
			backlog = append(backlog, prototext.Format(event.Message))
			continue
		}
		backlog = append(backlog, fmt.Sprintf("end=%v code=%s msg=%s", event.End, event.TerminalErrorCode, event.TerminalErrorMessage))
	}
	pending := make(map[string]runtimecore.PendingExec, len(stream.PendingExecs))
	for key, item := range stream.PendingExecs {
		item.ArgsJSON = append([]byte(nil), item.ArgsJSON...)
		pending[key] = item
	}
	pendingGenerations := make(map[string]uint64, len(stream.PendingExecGenerations))
	for key, generation := range stream.PendingExecGenerations {
		pendingGenerations[key] = generation
	}
	checkpoint := ""
	if stream.CheckpointConversation != nil {
		if data, err := json.Marshal(stream.CheckpointConversation); err == nil {
			checkpoint = string(data)
		}
	}
	return r17RecoveryStreamSnapshot{
		Generation:                stream.Generation,
		Status:                    stream.Status,
		Phase:                     stream.Phase,
		Mode:                      stream.Mode,
		TurnSeq:                   stream.TurnSeq,
		ConversationID:            stream.ConversationID,
		LatestUserText:            stream.LatestUserText,
		ProviderActive:            stream.ProviderActive,
		PendingProviderAction:     stream.PendingProviderAction,
		PendingProviderCompletion: stream.PendingProviderCompletion != nil,
		ProviderPassCount:         stream.ProviderPassCount,
		CurrentProviderToken:      stream.CurrentProviderToken,
		StreamSource:              stream.StreamSource,
		ProviderAccumulatedText:   stream.ProviderAccumulatedText,
		Backlog:                   backlog,
		PendingExecs:              pending,
		PendingExecGenerations:    pendingGenerations,
		PendingInteractionCount:   len(stream.PendingInteractions),
		PendingCheckpoint:         stream.PendingCheckpoint != nil,
		PendingCompaction:         stream.PendingCompaction != nil,
		Checkpoint:                checkpoint,
		ActorMailbox:              stream.ActorMailbox != nil,
	}
}

func r17AssertRecoveryStreamSnapshotUnchanged(t *testing.T, label string, want, got r17RecoveryStreamSnapshot) {
	t.Helper()
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("%s mutated new generation state:\nwant=%+v\ngot =%+v", label, want, got)
	}
}

func r17DecorateRecoveryNewGeneration(t *testing.T, stream *ActiveStream, marker string) {
	t.Helper()
	stream.mu.Lock()
	defer stream.mu.Unlock()
	stream.Mode = agentv1.AgentMode_AGENT_MODE_PLAN
	stream.Status = StreamStatusCreated
	stream.Phase = TurnPhaseIdle
	stream.LatestUserText = "new-generation-" + marker
	stream.ProviderActive = true
	stream.PendingProviderAction = providerActionStart
	stream.ProviderPassCount = 3
	stream.ProviderAccumulatedText = "new-generation-text-" + marker
	stream.Backlog = append(stream.Backlog, StreamEvent{Message: buildTextDeltaMessage("new-only-" + marker)})
	if stream.PendingExecs == nil {
		stream.PendingExecs = map[string]runtimecore.PendingExec{}
	}
	if stream.PendingExecGenerations == nil {
		stream.PendingExecGenerations = map[string]uint64{}
	}
	if stream.PendingInteractions == nil {
		stream.PendingInteractions = map[string]runtimecore.PendingInteraction{}
	}
	execID := "new-pending-" + marker
	stream.PendingExecs[execID] = runtimecore.PendingExec{
		ExecID: execID, MessageID: 4242, ExecKind: "read", ToolCallID: "new-call-" + marker,
	}
	stream.PendingExecGenerations[execID] = stream.Generation
	stream.PendingInteractions["new-interaction-"+marker] = runtimecore.PendingInteraction{}
	stream.CheckpointConversation = &ConversationFile{
		ConversationID:     stream.ConversationID,
		RootConversationID: stream.ConversationID,
		CurrentTurnSeq:     stream.TurnSeq,
		Entries: []HistoryEntry{
			newMetadataEntry(stream.TurnSeq, stream.RequestID, "new_generation_only", map[string]any{"marker": marker}),
		},
	}
}

func r17SeedNewGenerationPending(t *testing.T, stream *ActiveStream, marker string) runtimecore.PendingExec {
	t.Helper()
	pending := runtimecore.PendingExec{
		ExecID:      "exec-sentinel-" + marker,
		MessageID:   4242,
		ExecKind:    "read",
		ToolCallID:  "call-sentinel-" + marker,
		ModelCallID: "model-sentinel-" + marker,
	}
	stream.mu.Lock()
	registerPendingExecLocked(stream, pending)
	stream.mu.Unlock()
	return pending
}

func r17AssertCheckpointMatchesFreshStore(t *testing.T, harness *r17Harness, stream *ActiveStream, conversationID string) {
	t.Helper()
	freshConversation, err := harness.reopenStore().LoadConversation(conversationID)
	if err != nil || freshConversation == nil {
		t.Fatalf("fresh LoadConversation(%q) = %v, %v", conversationID, freshConversation, err)
	}
	freshJSON, err := json.Marshal(freshConversation)
	if err != nil {
		t.Fatalf("marshal fresh conversation: %v", err)
	}
	stream.mu.Lock()
	var checkpointJSON []byte
	if stream.CheckpointConversation != nil {
		checkpointJSON, err = json.Marshal(stream.CheckpointConversation)
	}
	stream.mu.Unlock()
	if err != nil {
		t.Fatalf("marshal checkpoint conversation: %v", err)
	}
	if string(checkpointJSON) != string(freshJSON) {
		t.Fatalf("checkpoint mirror does not match fresh store conversation:\ncheckpoint=%s\nfresh     =%s", checkpointJSON, freshJSON)
	}
}

func r17AssertSnapshotUnchangedExceptCheckpoint(t *testing.T, label string, want, got r17RecoveryStreamSnapshot) {
	t.Helper()
	want.Checkpoint = ""
	got.Checkpoint = ""
	r17AssertRecoveryStreamSnapshotUnchanged(t, label, want, got)
}

// r17AssertSnapshotUnchangedExceptCheckpointAndActor 忽略首次激活 actor 带来的 mailbox/phase 初始化，
// 仍严格比较 Mode、ProviderActive、ProviderAction、pending 与 checkpoint 以外的执行状态。
func r17AssertSnapshotUnchangedExceptCheckpointAndActor(t *testing.T, label string, want, got r17RecoveryStreamSnapshot) {
	t.Helper()
	normalize := func(snapshot *r17RecoveryStreamSnapshot) {
		snapshot.Checkpoint = ""
		snapshot.ActorMailbox = false
		if snapshot.Phase == "" {
			snapshot.Phase = TurnPhaseIdle
		}
	}
	normalize(&want)
	normalize(&got)
	r17AssertRecoveryStreamSnapshotUnchanged(t, label, want, got)
}

func r17AssertNoExtraTaskDispatch(t *testing.T, harness *r17Harness, conversationID string, record *SubagentRunRecord, callsBefore int) {
	t.Helper()
	if got := int(harness.calls.Load()); got != callsBefore {
		t.Fatalf("provider calls after recovery = %d, want unchanged %d", got, callsBefore)
	}
	freshStore := harness.reopenStore()
	conversation, err := freshStore.LoadConversation(conversationID)
	if err != nil || conversation == nil {
		t.Fatalf("fresh store LoadConversation() = %v, %v", conversation, err)
	}
	toolCalls := 0
	for _, entry := range conversation.Entries {
		if entry.Kind == "tool_call" && entry.ToolCallID == record.Identity.ParentToolCallID {
			toolCalls++
		}
	}
	if toolCalls != 1 {
		t.Fatalf("Task tool_call entries = %d, want exactly initial dispatch once", toolCalls)
	}
}

func r17AssertNoRecoveryEntries(t *testing.T, harness *r17Harness, conversationID string, record *SubagentRunRecord) {
	t.Helper()
	freshStore := harness.reopenStore()
	conversation, err := freshStore.LoadConversation(conversationID)
	if err != nil {
		t.Fatalf("fresh LoadConversation(%q) error = %v", conversationID, err)
	}
	if conversation != nil {
		id := record.Identity
		for _, entry := range conversation.Entries {
			if entry.Kind == "tool_result" && entry.ToolCallID == id.ParentToolCallID {
				t.Fatalf("rejected identity wrote tool_result: %+v", entry)
			}
			if entry.Kind != "metadata" {
				continue
			}
			var payload metadataPayload
			if err := json.Unmarshal(entry.Payload, &payload); err != nil {
				continue
			}
			if payload.Type == "subagent_handoff_recovery" && valueString(payload.Value, "subagent_run_id") == id.SubagentRunID {
				t.Fatalf("rejected identity wrote handoff metadata: %+v", entry)
			}
			if payload.Type == executionEvidencePayloadType {
				if evidence, ok := decodeExecutionEvidence(entry); ok && evidence.ToolCallID == id.ParentToolCallID {
					t.Fatalf("rejected identity wrote execution evidence: %+v", entry)
				}
			}
		}
	}
	freshRuns := NewSubagentRunStore(harness.historyDir)
	runRecord, err := freshRuns.LoadRun(record.Identity.SubagentRunID)
	if err != nil || runRecord == nil {
		t.Fatalf("fresh LoadRun() = %v, %v", runRecord, err)
	}
	if runRecord.Status == SubagentRunParentCommitted || runRecord.Status == SubagentRunAcknowledged {
		t.Fatalf("rejected identity advanced run status to %s", runRecord.Status)
	}
	envelope, err := freshRuns.LoadResult(record.Identity.SubagentRunID)
	if err != nil || envelope != nil {
		t.Fatalf("rejected identity wrote result envelope: %+v %v", envelope, err)
	}
}

func TestR17ReviewRetiredSubagentResultPersists(t *testing.T) {
	t.Run("previous_generation", func(t *testing.T) {
		harness := newR17Harness(t)
		const (
			requestID      = "req-r17-retired-prev"
			conversationID = "conv-r17-retired-prev"
			taskCallID     = "call-r17-retired-task"
			resultText     = "synthetic retired task result"
		)
		stream, pending, record, started := r17CreateRealTaskDispatch(t, harness, requestID, conversationID, taskCallID)
		oldGeneration := currentStreamGeneration(stream)
		r17StartBlockedProviderTurn(t, harness, requestID, conversationID, 2, started)
		r17WaitGenerationAbove(t, stream, oldGeneration)
		msg := r17SubagentResultMessage(pending.ExecID, pending.MessageID, resultText)
		r17AssertRetiredClassification(t, stream, msg, "exec_id_prior_generation_record")
		stream.mu.Lock()
		_, stillListed := stream.PendingExecs[pending.ExecID]
		pendingGen := stream.PendingExecGenerations[pending.ExecID]
		currentGen := stream.Generation
		newGenerationMode := stream.Mode
		newGenerationActive := stream.ProviderActive
		stream.mu.Unlock()
		if !stillListed || pendingGen != oldGeneration || currentGen == oldGeneration {
			t.Fatalf("old Task pending must remain as previous generation: listed=%v pendingGen=%d oldGen=%d currentGen=%d",
				stillListed, pendingGen, oldGeneration, currentGen)
		}
		if !newGenerationActive {
			t.Fatal("new turn provider must be active before retired result dispatch")
		}
		_ = newGenerationMode
		sentinel := r17SeedNewGenerationPending(t, stream, "prev")
		before := r17RecoveryStreamSnapshotOf(stream)
		callsBefore := int(harness.calls.Load())

		if err := harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "exec_result", RequestID: requestID, ConversationID: conversationID, ExecClientMessage: msg,
		}); err != nil {
			t.Fatalf("retired Task result dispatch error = %v", err)
		}
		r17AssertRecoveryBatchOnce(t, harness, conversationID, record, resultText, SubagentTerminalSucceeded)
		r17AssertNoExtraTaskDispatch(t, harness, conversationID, record, callsBefore)
		r17AssertCheckpointMatchesFreshStore(t, harness, stream, conversationID)
		after := r17RecoveryStreamSnapshotOf(stream)
		r17AssertSnapshotUnchangedExceptCheckpoint(t, "previous_generation recovery", before, after)
		stream.mu.Lock()
		oldPending, oldStillListed := stream.PendingExecs[pending.ExecID]
		oldPendingGen := stream.PendingExecGenerations[pending.ExecID]
		_, sentinelListed := stream.PendingExecs[sentinel.ExecID]
		sentinelGen := stream.PendingExecGenerations[sentinel.ExecID]
		finalGeneration := stream.Generation
		stream.mu.Unlock()
		if !oldStillListed || oldPendingGen != oldGeneration || oldPending.ExecID != pending.ExecID {
			t.Fatalf("old pending must remain unmodified in prior generation: listed=%v gen=%d pending=%+v", oldStillListed, oldPendingGen, oldPending)
		}
		if !sentinelListed || sentinelGen != finalGeneration {
			t.Fatalf("new generation pending must remain untouched: listed=%v gen=%d current=%d", sentinelListed, sentinelGen, finalGeneration)
		}
	})

	t.Run("tombstone_after_multiple_turns", func(t *testing.T) {
		harness := newR17Harness(t)
		const (
			requestID      = "req-r17-retired-tomb"
			conversationID = "conv-r17-retired-tomb"
			taskCallID     = "call-r17-tombstone-task"
			resultText     = "synthetic tombstone result"
		)
		stream, pending, record, started := r17CreateRealTaskDispatch(t, harness, requestID, conversationID, taskCallID)
		oldGeneration := currentStreamGeneration(stream)
		r17StartBlockedProviderTurn(t, harness, requestID, conversationID, 2, started)
		r17StartBlockedProviderTurn(t, harness, requestID, conversationID, 3, started)
		r17WaitGenerationAbove(t, stream, oldGeneration)
		msg := r17SubagentResultMessage(pending.ExecID, pending.MessageID, resultText)
		r17AssertRetiredClassification(t, stream, msg, "exec_id_tombstone")
		stream.mu.Lock()
		_, stillListed := stream.PendingExecs[pending.ExecID]
		tombstonePresent := stream.RetiredPendingExecTombstones.containsID(pending.ExecID)
		currentGen := stream.Generation
		stream.mu.Unlock()
		if stillListed || !tombstonePresent || currentGen <= oldGeneration {
			t.Fatalf("tombstone fixture invalid: listed=%v tombstone=%v oldGen=%d currentGen=%d",
				stillListed, tombstonePresent, oldGeneration, currentGen)
		}
		sentinel := r17SeedNewGenerationPending(t, stream, "tomb")
		before := r17RecoveryStreamSnapshotOf(stream)
		callsBefore := int(harness.calls.Load())

		if err := harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "exec_result", RequestID: requestID, ConversationID: conversationID, ExecClientMessage: msg,
		}); err != nil {
			t.Fatalf("tombstone Task result dispatch error = %v", err)
		}
		r17AssertRecoveryBatchOnce(t, harness, conversationID, record, resultText, SubagentTerminalSucceeded)
		r17AssertNoExtraTaskDispatch(t, harness, conversationID, record, callsBefore)
		r17AssertCheckpointMatchesFreshStore(t, harness, stream, conversationID)
		after := r17RecoveryStreamSnapshotOf(stream)
		r17AssertSnapshotUnchangedExceptCheckpoint(t, "tombstone recovery", before, after)
		stream.mu.Lock()
		_, oldListed := stream.PendingExecs[pending.ExecID]
		_, sentinelListed := stream.PendingExecs[sentinel.ExecID]
		sentinelGen := stream.PendingExecGenerations[sentinel.ExecID]
		finalGeneration := stream.Generation
		stream.mu.Unlock()
		if oldListed {
			t.Fatalf("tombstoned old pending must not reappear: %+v", pending)
		}
		if !sentinelListed || sentinelGen != finalGeneration {
			t.Fatalf("new generation pending must remain untouched: listed=%v gen=%d current=%d", sentinelListed, sentinelGen, finalGeneration)
		}
	})

	t.Run("force_background_result", func(t *testing.T) {
		harness := newR17Harness(t)
		const (
			requestID      = "req-r17-retired-bg"
			conversationID = "conv-r17-retired-bg"
			taskCallID     = "call-r17-background-task"
			resultText     = "[canceled] Subagent moved to background"
		)
		stream, pending, record, started := r17CreateRealTaskDispatch(t, harness, requestID, conversationID, taskCallID)
		oldGeneration := currentStreamGeneration(stream)
		r17StartBlockedProviderTurn(t, harness, requestID, conversationID, 2, started)
		r17WaitGenerationAbove(t, stream, oldGeneration)
		msg := r17ForceBackgroundSubagentResultMessage(pending.ExecID, pending.MessageID)
		r17AssertRetiredClassification(t, stream, msg, "exec_id_prior_generation_record")
		sentinel := r17SeedNewGenerationPending(t, stream, "bg")
		before := r17RecoveryStreamSnapshotOf(stream)
		callsBefore := int(harness.calls.Load())

		if err := harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "exec_result", RequestID: requestID, ConversationID: conversationID, ExecClientMessage: msg,
		}); err != nil {
			t.Fatalf("retired ForceBackgroundSubagentResult dispatch error = %v", err)
		}
		r17AssertRecoveryBatchOnce(t, harness, conversationID, record, resultText, SubagentTerminalCanceled)
		r17AssertNoExtraTaskDispatch(t, harness, conversationID, record, callsBefore)
		r17AssertCheckpointMatchesFreshStore(t, harness, stream, conversationID)
		after := r17RecoveryStreamSnapshotOf(stream)
		r17AssertSnapshotUnchangedExceptCheckpoint(t, "force background recovery", before, after)
		stream.mu.Lock()
		oldPending, oldStillListed := stream.PendingExecs[pending.ExecID]
		oldPendingGen := stream.PendingExecGenerations[pending.ExecID]
		_, sentinelListed := stream.PendingExecs[sentinel.ExecID]
		sentinelGen := stream.PendingExecGenerations[sentinel.ExecID]
		finalGeneration := stream.Generation
		stream.mu.Unlock()
		if !oldStillListed || oldPendingGen != oldGeneration || oldPending.ExecID != pending.ExecID {
			t.Fatalf("old pending must remain unmodified in prior generation: listed=%v gen=%d pending=%+v", oldStillListed, oldPendingGen, oldPending)
		}
		if !sentinelListed || sentinelGen != finalGeneration {
			t.Fatalf("new generation pending must remain untouched: listed=%v gen=%d current=%d", sentinelListed, sentinelGen, finalGeneration)
		}
	})
}

type r17RetiredTaskFixture struct {
	harness        *r17Harness
	stream         *ActiveStream
	pending        runtimecore.PendingExec
	record         *SubagentRunRecord
	oldGeneration  uint64
	requestID      string
	conversationID string
	started        <-chan int
}

func r17SetupRetiredTaskFixture(t *testing.T, name, taskCallID string) *r17RetiredTaskFixture {
	t.Helper()
	harness := newR17Harness(t)
	requestID := "req-r17-" + name
	conversationID := "conv-r17-" + name
	stream, pending, record, started := r17CreateRealTaskDispatch(t, harness, requestID, conversationID, taskCallID)
	oldGeneration := currentStreamGeneration(stream)
	r17StartBlockedProviderTurn(t, harness, requestID, conversationID, 2, started)
	r17WaitGenerationAbove(t, stream, oldGeneration)
	return &r17RetiredTaskFixture{
		harness:        harness,
		stream:         stream,
		pending:        pending,
		record:         record,
		oldGeneration:  oldGeneration,
		requestID:      requestID,
		conversationID: conversationID,
		started:        started,
	}
}

func TestR17ReviewRetiredSubagentIdentityAndIdempotency(t *testing.T) {
	t.Run("wrong_conversation_foreign_intent", func(t *testing.T) {
		fixture := r17SetupRetiredTaskFixture(t, "identity-foreign-conv", "call-r17-foreign-conv")
		msg := r17SubagentResultMessage(fixture.pending.ExecID, fixture.pending.MessageID, "must not persist foreign conv")
		r17AssertRetiredClassification(t, fixture.stream, msg, "exec_id_prior_generation_record")
		before := r17RecoveryStreamSnapshotOf(fixture.stream)
		callsBefore := int(fixture.harness.calls.Load())

		err := fixture.harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "exec_result", RequestID: fixture.requestID, ConversationID: "conv-r17-foreign-intent", ExecClientMessage: msg,
		})
		if err == nil || !strings.Contains(err.Error(), "subagent result conversation mismatch") {
			t.Fatalf("foreign conversation dispatch error = %v, want conversation mismatch", err)
		}
		r17AssertNoRecoveryEntries(t, fixture.harness, fixture.conversationID, fixture.record)
		r17AssertNoExtraTaskDispatch(t, fixture.harness, fixture.conversationID, fixture.record, callsBefore)
		r17AssertRecoveryStreamSnapshotUnchanged(t, "foreign conversation rejection", before, r17RecoveryStreamSnapshotOf(fixture.stream))
	})

	t.Run("wrong_conversation_live_stream_other_conversation", func(t *testing.T) {
		fixture := r17SetupRetiredTaskFixture(t, "identity-other-conv", "call-r17-other-conv")
		otherConversationID := fixture.conversationID + "-other"
		stream := fixture.stream
		stream.mu.Lock()
		nextTurn := stream.TurnSeq + 1
		stream.mu.Unlock()
		if _, err := fixture.harness.service.broker.OpenStream(fixture.requestID, otherConversationID, nextTurn,
			"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "other conversation"); err != nil {
			t.Fatalf("OpenStream(other conversation) error = %v", err)
		}
		msg := r17SubagentResultMessage(fixture.pending.ExecID, fixture.pending.MessageID, "must not match other conversation")
		r17AssertRetiredClassification(t, stream, msg, "exec_id_tombstone")
		before := r17RecoveryStreamSnapshotOf(stream)
		callsBefore := int(fixture.harness.calls.Load())

		if err := fixture.harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "exec_result", RequestID: fixture.requestID, ConversationID: otherConversationID, ExecClientMessage: msg,
		}); err != nil {
			t.Fatalf("unmatched conversation retired result error = %v, want stale ignore", err)
		}
		r17AssertNoRecoveryEntries(t, fixture.harness, fixture.conversationID, fixture.record)
		r17AssertNoExtraTaskDispatch(t, fixture.harness, fixture.conversationID, fixture.record, callsBefore)
		r17AssertRecoveryStreamSnapshotUnchanged(t, "other conversation stale ignore", before, r17RecoveryStreamSnapshotOf(stream))
	})

	for _, tc := range []struct {
		name   string
		mutate func(*agentv1.ExecClientMessage)
	}{
		{
			name: "wrong_exec_id",
			mutate: func(msg *agentv1.ExecClientMessage) {
				msg.ExecId = "exec-r17-wrong-id"
			},
		},
		{
			name: "wrong_nonzero_message_id",
			mutate: func(msg *agentv1.ExecClientMessage) {
				msg.Id += 7
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := r17SetupRetiredTaskFixture(t, "identity-"+tc.name, "call-r17-"+tc.name)
			msg := r17SubagentResultMessage(fixture.pending.ExecID, fixture.pending.MessageID, "must not persist mismatched identity")
			tc.mutate(msg)
			r17AssertRetiredClassification(t, fixture.stream, msg, "")
			before := r17RecoveryStreamSnapshotOf(fixture.stream)
			callsBefore := int(fixture.harness.calls.Load())

			if err := fixture.harness.service.dispatchInboundIntent(InboundIntent{
				Kind: "exec_result", RequestID: fixture.requestID, ConversationID: fixture.conversationID, ExecClientMessage: msg,
			}); err != nil {
				t.Fatalf("unmatched retired identity error = %v, want stale ignore", err)
			}
			r17AssertNoRecoveryEntries(t, fixture.harness, fixture.conversationID, fixture.record)
			r17AssertNoExtraTaskDispatch(t, fixture.harness, fixture.conversationID, fixture.record, callsBefore)
			r17AssertRecoveryStreamSnapshotUnchanged(t, tc.name+" stale ignore", before, r17RecoveryStreamSnapshotOf(fixture.stream))
		})
	}

	t.Run("ambiguous_dispatch", func(t *testing.T) {
		fixture := r17SetupRetiredTaskFixture(t, "identity-ambiguous", "call-r17-ambiguous")
		otherIdentity := fixture.record.Identity
		otherIdentity.SubagentRunID = fixture.record.Identity.SubagentRunID + "-other"
		otherDispatch := SubagentDispatch{
			ExecID:    fixture.record.Dispatch.ExecID,
			MessageID: fixture.record.Dispatch.MessageID,
			ArgsJSON:  append(json.RawMessage(nil), fixture.record.Dispatch.ArgsJSON...),
		}
		otherRecord, err := fixture.harness.service.subagentRuns.CreateRun(otherIdentity, otherDispatch)
		if err != nil {
			t.Fatalf("create ambiguous second run error = %v", err)
		}
		msg := r17SubagentResultMessage(fixture.pending.ExecID, fixture.pending.MessageID, "ambiguous must not persist")
		r17AssertRetiredClassification(t, fixture.stream, msg, "exec_id_prior_generation_record")
		before := r17RecoveryStreamSnapshotOf(fixture.stream)
		callsBefore := int(fixture.harness.calls.Load())

		err = fixture.harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "exec_result", RequestID: fixture.requestID, ConversationID: fixture.conversationID, ExecClientMessage: msg,
		})
		if err == nil || !strings.Contains(err.Error(), "ambiguous subagent dispatch identity") {
			t.Fatalf("ambiguous dispatch error = %v, want ambiguous identity", err)
		}
		r17AssertNoRecoveryEntries(t, fixture.harness, fixture.conversationID, fixture.record)
		r17AssertNoRecoveryEntries(t, fixture.harness, fixture.conversationID, otherRecord)
		r17AssertNoExtraTaskDispatch(t, fixture.harness, fixture.conversationID, fixture.record, callsBefore)
		r17AssertRecoveryStreamSnapshotUnchanged(t, "ambiguous rejection", before, r17RecoveryStreamSnapshotOf(fixture.stream))
	})

	t.Run("missing_parent_conversation_does_not_write_or_recreate", func(t *testing.T) {
		harness := newR17Harness(t)
		const (
			requestID      = "req-r17-missing-parent"
			conversationID = "conv-r17-missing-parent"
			toolCallID     = "call-r17-missing-parent"
			modelCallID    = "model-r17-missing-parent"
		)
		identity := SubagentIdentity{
			SubagentRunID:        "run-r17-missing-parent",
			ParentConversationID: conversationID,
			RootConversationID:   conversationID,
			ParentToolCallID:     toolCallID,
			ParentRequestID:      requestID,
			ParentModelCallID:    modelCallID,
			ParentTurnSeq:        2,
			SubagentType:         "generalPurpose",
			ModelID:              "model",
		}
		dispatch := SubagentDispatch{
			ExecID:    "exec-r17-missing-parent",
			MessageID: 91,
			ArgsJSON:  json.RawMessage(`{"subagent_type":"generalPurpose","prompt":"synthetic missing parent"}`),
		}
		record, err := harness.service.subagentRuns.CreateRun(identity, dispatch)
		if err != nil {
			t.Fatalf("CreateRun() error = %v", err)
		}
		stream, err := harness.service.broker.OpenStream(requestID, conversationID, 1, "model", "model-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "first turn")
		if err != nil || stream == nil {
			t.Fatalf("OpenStream(first) error = %v stream=%v", err, stream)
		}
		stream.mu.Lock()
		registerPendingExecLocked(stream, runtimecore.PendingExec{
			ExecID: dispatch.ExecID, MessageID: dispatch.MessageID, ExecKind: "subagent",
			SubagentRunID: identity.SubagentRunID, ToolCallID: toolCallID, ModelCallID: modelCallID,
			ArgsJSON: dispatch.ArgsJSON,
		})
		stream.mu.Unlock()
		if _, err := harness.service.broker.OpenStream(requestID, conversationID, 2, "model", "model-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "second turn"); err != nil {
			t.Fatalf("OpenStream(second) error = %v", err)
		}
		t.Cleanup(func() { _ = harness.service.broker.Cancel(requestID, "r17 missing parent cleanup") })
		msg := r17SubagentResultMessage(dispatch.ExecID, dispatch.MessageID, "missing parent durable result")
		r17AssertRetiredClassification(t, stream, msg, "exec_id_prior_generation_record")
		before := r17RecoveryStreamSnapshotOf(stream)

		if err := harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "exec_result", RequestID: requestID, ConversationID: conversationID, ExecClientMessage: msg,
		}); err != nil {
			t.Fatalf("missing parent retired dispatch error = %v", err)
		}
		if freshConv, err := harness.reopenStore().LoadConversation(conversationID); err != nil || freshConv != nil {
			t.Fatalf("missing parent conversation must not be recreated: conv=%+v err=%v", freshConv, err)
		}
		freshRuns := NewSubagentRunStore(harness.historyDir)
		freshRecord, err := freshRuns.LoadRun(identity.SubagentRunID)
		if err != nil || freshRecord == nil {
			t.Fatalf("fresh LoadRun() = %v, %v", freshRecord, err)
		}
		if freshRecord.Status != SubagentRunAwaitingParentResume {
			t.Fatalf("missing parent run status = %s, want %s", freshRecord.Status, SubagentRunAwaitingParentResume)
		}
		envelope, err := freshRuns.LoadResult(identity.SubagentRunID)
		if err != nil || envelope == nil || !strings.Contains(envelope.ToolResultPayload, "missing parent durable result") {
			t.Fatalf("missing parent durable envelope = %+v err=%v", envelope, err)
		}
		if int(harness.calls.Load()) != 0 {
			t.Fatalf("missing parent recovery started provider calls: %d", harness.calls.Load())
		}
		r17AssertSnapshotUnchangedExceptCheckpointAndActor(t, "missing parent recovery", before, r17RecoveryStreamSnapshotOf(stream))
		if record.Identity.SubagentRunID != identity.SubagentRunID {
			t.Fatalf("unexpected run id %q", record.Identity.SubagentRunID)
		}
	})

	t.Run("same_result_repeated_and_concurrent", func(t *testing.T) {
		fixture := r17SetupRetiredTaskFixture(t, "idempotent-duplicate", "call-r17-idempotent")
		const resultText = "synthetic idempotent result"
		sentinel := r17SeedNewGenerationPending(t, fixture.stream, "idem")
		before := r17RecoveryStreamSnapshotOf(fixture.stream)
		callsBefore := int(fixture.harness.calls.Load())
		msg := r17SubagentResultMessage(fixture.pending.ExecID, fixture.pending.MessageID, resultText)
		r17AssertRetiredClassification(t, fixture.stream, msg, "exec_id_prior_generation_record")

		for i := 0; i < 2; i++ {
			if err := fixture.harness.service.dispatchInboundIntent(InboundIntent{
				Kind: "exec_result", RequestID: fixture.requestID, ConversationID: fixture.conversationID,
				ExecClientMessage: r17SubagentResultMessage(fixture.pending.ExecID, fixture.pending.MessageID, resultText),
			}); err != nil {
				t.Fatalf("sequential duplicate dispatch %d error = %v", i, err)
			}
		}
		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs <- fixture.harness.service.dispatchInboundIntent(InboundIntent{
					Kind: "exec_result", RequestID: fixture.requestID, ConversationID: fixture.conversationID,
					ExecClientMessage: r17SubagentResultMessage(fixture.pending.ExecID, fixture.pending.MessageID, resultText),
				})
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Errorf("concurrent duplicate dispatch error = %v", err)
			}
		}
		r17AssertRecoveryBatchOnce(t, fixture.harness, fixture.conversationID, fixture.record, resultText, SubagentTerminalSucceeded)
		r17AssertNoExtraTaskDispatch(t, fixture.harness, fixture.conversationID, fixture.record, callsBefore)
		r17AssertCheckpointMatchesFreshStore(t, fixture.harness, fixture.stream, fixture.conversationID)
		r17AssertSnapshotUnchangedExceptCheckpoint(t, "idempotent recovery", before, r17RecoveryStreamSnapshotOf(fixture.stream))
		fixture.stream.mu.Lock()
		oldPending, oldListed := fixture.stream.PendingExecs[fixture.pending.ExecID]
		oldGen := fixture.stream.PendingExecGenerations[fixture.pending.ExecID]
		_, sentinelListed := fixture.stream.PendingExecs[sentinel.ExecID]
		sentinelGen := fixture.stream.PendingExecGenerations[sentinel.ExecID]
		currentGen := fixture.stream.Generation
		fixture.stream.mu.Unlock()
		if !oldListed || oldPending.ExecID != fixture.pending.ExecID || oldGen != fixture.oldGeneration {
			t.Fatalf("old pending changed after duplicates: listed=%v gen=%d oldGen=%d pending=%+v",
				oldListed, oldGen, fixture.oldGeneration, oldPending)
		}
		if !sentinelListed || sentinelGen != currentGen {
			t.Fatalf("new generation pending changed after duplicates: listed=%v gen=%d current=%d", sentinelListed, sentinelGen, currentGen)
		}
	})

	t.Run("prepared_cancel_wins_over_retired_success", func(t *testing.T) {
		fixture := r17SetupRetiredTaskFixture(t, "first-terminal-prepared", "call-r17-first-terminal")
		const winnerPayload = "prepared cancel winner"
		winnerEnvelope := &SubagentResultEnvelope{
			SchemaVersion:     subagentContractSchemaVersion,
			SubagentRunID:     fixture.record.Identity.SubagentRunID,
			TerminalCategory:  SubagentTerminalCanceled,
			TerminalAt:        time.Now().UTC(),
			ResultDigest:      computeSubagentStringDigest(winnerPayload),
			ToolName:          "Task",
			ToolResultPayload: winnerPayload,
			ArgsJSON:          append([]byte(nil), fixture.record.Dispatch.ArgsJSON...),
			ParentCommitKey:   "prepared-cancel-winner",
		}
		prepared, err := fixture.harness.service.subagentRuns.PrepareTerminal(fixture.record.Identity.SubagentRunID, fixture.record.Version, winnerEnvelope)
		if err != nil {
			t.Fatalf("PrepareTerminal(winner) error = %v", err)
		}
		if prepared.Status != SubagentRunTerminalPrepared {
			t.Fatalf("prepared status = %s, want terminal_prepared", prepared.Status)
		}
		sentinel := r17SeedNewGenerationPending(t, fixture.stream, "prepared")
		before := r17RecoveryStreamSnapshotOf(fixture.stream)
		callsBefore := int(fixture.harness.calls.Load())
		msg := r17SubagentResultMessage(fixture.pending.ExecID, fixture.pending.MessageID, "late success must lose")
		r17AssertRetiredClassification(t, fixture.stream, msg, "exec_id_prior_generation_record")

		if err := fixture.harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "exec_result", RequestID: fixture.requestID, ConversationID: fixture.conversationID, ExecClientMessage: msg,
		}); err != nil {
			t.Fatalf("retired success dispatch after prepared cancel error = %v", err)
		}
		r17AssertRecoveryBatchOnce(t, fixture.harness, fixture.conversationID, fixture.record, winnerPayload, SubagentTerminalCanceled)
		r17AssertNoExtraTaskDispatch(t, fixture.harness, fixture.conversationID, fixture.record, callsBefore)
		r17AssertCheckpointMatchesFreshStore(t, fixture.harness, fixture.stream, fixture.conversationID)
		r17AssertSnapshotUnchangedExceptCheckpoint(t, "prepared cancel winner", before, r17RecoveryStreamSnapshotOf(fixture.stream))
		fixture.stream.mu.Lock()
		_, oldListed := fixture.stream.PendingExecs[fixture.pending.ExecID]
		oldGen := fixture.stream.PendingExecGenerations[fixture.pending.ExecID]
		_, sentinelListed := fixture.stream.PendingExecs[sentinel.ExecID]
		sentinelGen := fixture.stream.PendingExecGenerations[sentinel.ExecID]
		currentGen := fixture.stream.Generation
		fixture.stream.mu.Unlock()
		if !oldListed || oldGen != fixture.oldGeneration {
			t.Fatalf("old pending changed after prepared winner: listed=%v gen=%d oldGen=%d", oldListed, oldGen, fixture.oldGeneration)
		}
		if !sentinelListed || sentinelGen != currentGen {
			t.Fatalf("new generation pending changed after prepared winner: listed=%v gen=%d current=%d", sentinelListed, sentinelGen, currentGen)
		}
	})

	t.Run("force_background_first_wins_over_late_success", func(t *testing.T) {
		fixture := r17SetupRetiredTaskFixture(t, "first-terminal-background", "call-r17-first-bg")
		const winnerPayload = "[canceled] Subagent moved to background"
		sentinel := r17SeedNewGenerationPending(t, fixture.stream, "bg-wins")
		before := r17RecoveryStreamSnapshotOf(fixture.stream)
		callsBefore := int(fixture.harness.calls.Load())
		backgroundMsg := r17ForceBackgroundSubagentResultMessage(fixture.pending.ExecID, fixture.pending.MessageID)
		r17AssertRetiredClassification(t, fixture.stream, backgroundMsg, "exec_id_prior_generation_record")

		if err := fixture.harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "exec_result", RequestID: fixture.requestID, ConversationID: fixture.conversationID, ExecClientMessage: backgroundMsg,
		}); err != nil {
			t.Fatalf("first ForceBackground dispatch error = %v", err)
		}
		if err := fixture.harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "exec_result", RequestID: fixture.requestID, ConversationID: fixture.conversationID,
			ExecClientMessage: r17SubagentResultMessage(fixture.pending.ExecID, fixture.pending.MessageID, "late success must lose"),
		}); err != nil {
			t.Fatalf("later success dispatch error = %v", err)
		}
		r17AssertRecoveryBatchOnce(t, fixture.harness, fixture.conversationID, fixture.record, winnerPayload, SubagentTerminalCanceled)
		r17AssertNoExtraTaskDispatch(t, fixture.harness, fixture.conversationID, fixture.record, callsBefore)
		r17AssertCheckpointMatchesFreshStore(t, fixture.harness, fixture.stream, fixture.conversationID)
		r17AssertSnapshotUnchangedExceptCheckpoint(t, "first background winner", before, r17RecoveryStreamSnapshotOf(fixture.stream))
		fixture.stream.mu.Lock()
		_, oldListed := fixture.stream.PendingExecs[fixture.pending.ExecID]
		oldGen := fixture.stream.PendingExecGenerations[fixture.pending.ExecID]
		_, sentinelListed := fixture.stream.PendingExecs[sentinel.ExecID]
		sentinelGen := fixture.stream.PendingExecGenerations[sentinel.ExecID]
		currentGen := fixture.stream.Generation
		fixture.stream.mu.Unlock()
		if !oldListed || oldGen != fixture.oldGeneration {
			t.Fatalf("old pending changed after background winner: listed=%v gen=%d oldGen=%d", oldListed, oldGen, fixture.oldGeneration)
		}
		if !sentinelListed || sentinelGen != currentGen {
			t.Fatalf("new generation pending changed after background winner: listed=%v gen=%d current=%d", sentinelListed, sentinelGen, currentGen)
		}
	})

	t.Run("cross_request_same_parent_conversation_still_succeeds", func(t *testing.T) {
		harness := newR17Harness(t)
		const (
			oldRequestID   = "req-r17-cross-old"
			liveRequestID  = "req-r17-cross-live"
			conversationID = "conv-r17-cross"
			toolCallID     = "call-r17-cross"
			modelCallID    = "model-r17-cross"
			resultText     = "cross request same parent result"
		)
		if _, err := harness.store.CreateConversation(conversationID, agentv1.AgentMode_AGENT_MODE_AGENT, "", "", conversationID); err != nil {
			t.Fatalf("CreateConversation() error = %v", err)
		}
		identity := SubagentIdentity{
			SubagentRunID:        "run-r17-cross",
			ParentConversationID: conversationID,
			RootConversationID:   conversationID,
			ParentToolCallID:     toolCallID,
			ParentRequestID:      oldRequestID,
			ParentModelCallID:    modelCallID,
			ParentTurnSeq:        2,
		}
		dispatch := SubagentDispatch{
			ExecID:    "exec-r17-cross",
			MessageID: 65,
			ArgsJSON:  json.RawMessage(`{"subagent_type":"generalPurpose","prompt":"cross request task"}`),
		}
		record, err := harness.service.subagentRuns.CreateRun(identity, dispatch)
		if err != nil {
			t.Fatalf("CreateRun() error = %v", err)
		}
		stream, err := harness.service.broker.OpenStream(liveRequestID, conversationID, 1, "model", "model-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "cross request turn")
		if err != nil || stream == nil {
			t.Fatalf("OpenStream() error = %v stream=%v", err, stream)
		}
		t.Cleanup(func() { _ = harness.service.broker.Cancel(liveRequestID, "r17 cross request cleanup") })
		sentinel := r17SeedNewGenerationPending(t, stream, "cross")
		before := r17RecoveryStreamSnapshotOf(stream)
		msg := r17SubagentResultMessage(dispatch.ExecID, dispatch.MessageID, resultText)

		if err := harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "exec_result", RequestID: liveRequestID, ConversationID: conversationID, ExecClientMessage: msg,
		}); err != nil {
			t.Fatalf("cross-request recovery dispatch error = %v", err)
		}
		r17AssertRecoveryBatchOnce(t, harness, conversationID, record, resultText, SubagentTerminalSucceeded)
		r17AssertCheckpointMatchesFreshStore(t, harness, stream, conversationID)
		r17AssertSnapshotUnchangedExceptCheckpointAndActor(t, "cross-request recovery", before, r17RecoveryStreamSnapshotOf(stream))
		if int(harness.calls.Load()) != 0 {
			t.Fatalf("cross-request recovery started provider calls: %d", harness.calls.Load())
		}
		freshConversation, err := harness.reopenStore().LoadConversation(conversationID)
		if err != nil || freshConversation == nil {
			t.Fatalf("fresh LoadConversation() = %v, %v", freshConversation, err)
		}
		for _, entry := range freshConversation.Entries {
			if entry.Kind == "tool_call" {
				t.Fatalf("cross-request recovery re-dispatched a tool call: %+v", entry)
			}
		}
		stream.mu.Lock()
		_, sentinelListed := stream.PendingExecs[sentinel.ExecID]
		sentinelGen := stream.PendingExecGenerations[sentinel.ExecID]
		currentGen := stream.Generation
		stream.mu.Unlock()
		if !sentinelListed || sentinelGen != currentGen {
			t.Fatalf("new stream pending changed by cross-request recovery: listed=%v gen=%d current=%d", sentinelListed, sentinelGen, currentGen)
		}
	})
}

type r17RecoveryRefreshFixture struct {
	harness        *r17Harness
	stream         *ActiveStream
	record         *SubagentRunRecord
	requestID      string
	oldRequestID   string
	conversationID string
	execID         string
	messageID      uint32
	gate           *r17Gate
	done           chan error
}

func r17StartPausedSubagentRecovery(t *testing.T, name string) *r17RecoveryRefreshFixture {
	t.Helper()
	harness := newR17Harness(t)
	oldRequestID := "req-r17-" + name + "-old"
	liveRequestID := "req-r17-" + name + "-live"
	conversationID := "conv-r17-" + name
	execID := "exec-r17-" + name
	toolCallID := "call-r17-" + name
	modelCallID := "model-r17-" + name
	const (
		messageID  = 73
		resultText = "durable result committed before source change"
	)
	if _, err := harness.store.CreateConversation(conversationID, agentv1.AgentMode_AGENT_MODE_AGENT, "", "", conversationID); err != nil {
		t.Fatalf("CreateConversation() error = %v", err)
	}
	identity := SubagentIdentity{
		SubagentRunID:        "run-r17-" + name,
		ParentConversationID: conversationID,
		RootConversationID:   conversationID,
		ParentToolCallID:     toolCallID,
		ParentRequestID:      oldRequestID,
		ParentModelCallID:    modelCallID,
		ParentTurnSeq:        3,
	}
	dispatch := SubagentDispatch{
		ExecID:    execID,
		MessageID: messageID,
		ArgsJSON:  json.RawMessage(`{"subagent_type":"generalPurpose","prompt":"refresh source task"}`),
	}
	record, err := harness.service.subagentRuns.CreateRun(identity, dispatch)
	if err != nil {
		t.Fatalf("CreateRun() error = %v", err)
	}
	stream, err := harness.service.broker.OpenStream(liveRequestID, conversationID, 1, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "live recovery target turn")
	if err != nil || stream == nil {
		t.Fatalf("OpenStream() error = %v stream=%v", err, stream)
	}
	t.Cleanup(func() { _ = harness.service.broker.Cancel(liveRequestID, "r17 refresh test cleanup") })
	stream.mu.Lock()
	if stream.CheckpointConversation, err = harness.service.store.LoadConversation(conversationID); err != nil {
		stream.mu.Unlock()
		t.Fatalf("LoadConversation() error = %v", err)
	}
	stream.mu.Unlock()
	gate := r17StageGate(t, harness, commandStageSubagentRecoveryCommitted)
	msg := r17SubagentResultMessage(execID, messageID, resultText)
	done := make(chan error, 1)
	go func() {
		done <- harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "exec_result", RequestID: liveRequestID, ConversationID: conversationID, ExecClientMessage: msg,
		})
	}()
	gate.waitEntered(t, "subagent recovery did not pause after durable commit before checkpoint refresh")
	// 到达阶段点时 durable 批次已提交；此时从 fresh store 读回整个批次。
	r17AssertRecoveryBatchOnce(t, harness, conversationID, record, resultText, SubagentTerminalSucceeded)
	return &r17RecoveryRefreshFixture{
		harness: harness, stream: stream, record: record,
		requestID: liveRequestID, oldRequestID: oldRequestID, conversationID: conversationID,
		execID: execID, messageID: messageID, gate: gate, done: done,
	}
}

func (fixture *r17RecoveryRefreshFixture) waitDispatchDone(t *testing.T) {
	t.Helper()
	select {
	case err := <-fixture.done:
		if err != nil {
			t.Fatalf("recovery dispatch returned after source change: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("recovery dispatch did not settle after gate release")
	}
}

func r17RunLegacyRecoveryDetachAfterLookup(t *testing.T, name, recordParentRequestID, intentConversationID string) {
	t.Helper()
	harness := newR17Harness(t)
	requestID := "req-r17-" + name
	conversationID := "conv-r17-" + name
	replacementConversationID := "conv-r17-" + name + "-replacement"
	execID := "exec-r17-" + name
	toolCallID := "call-r17-" + name
	modelCallID := "model-r17-" + name
	const (
		messageID  = 91
		resultText = "legacy detached stream fallback result"
	)
	if _, err := harness.store.CreateConversation(conversationID, agentv1.AgentMode_AGENT_MODE_AGENT, "", "", conversationID); err != nil {
		t.Fatalf("CreateConversation(parent) error = %v", err)
	}
	if _, err := harness.store.CreateConversation(replacementConversationID, agentv1.AgentMode_AGENT_MODE_AGENT, "", "", replacementConversationID); err != nil {
		t.Fatalf("CreateConversation(replacement) error = %v", err)
	}
	identity := SubagentIdentity{
		SubagentRunID:        "run-r17-" + name,
		ParentConversationID: conversationID,
		RootConversationID:   conversationID,
		ParentToolCallID:     toolCallID,
		ParentRequestID:      recordParentRequestID,
		ParentModelCallID:    modelCallID,
		ParentTurnSeq:        4,
	}
	dispatch := SubagentDispatch{
		ExecID:    execID,
		MessageID: messageID,
		ArgsJSON:  json.RawMessage(`{"subagent_type":"generalPurpose","prompt":"legacy detach task"}`),
	}
	record, err := harness.service.subagentRuns.CreateRun(identity, dispatch)
	if err != nil {
		t.Fatalf("CreateRun() error = %v", err)
	}
	oldStream, err := harness.service.broker.OpenStream(requestID, conversationID, 1, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "legacy terminal stream before detach")
	if err != nil || oldStream == nil {
		t.Fatalf("OpenStream(old) error = %v stream=%v", err, oldStream)
	}
	oldStream.mu.Lock()
	oldStream.Status = StreamStatusCanceled
	oldStream.Phase = TurnPhaseCanceled
	oldStream.CheckpointConversation = &ConversationFile{
		ConversationID:     conversationID,
		RootConversationID: conversationID,
		CurrentTurnSeq:     1,
		Entries: []HistoryEntry{
			newMetadataEntry(1, requestID, "old_detached_only", map[string]any{"marker": name}),
		},
	}
	oldStream.mu.Unlock()
	oldBefore := r17RecoveryStreamSnapshotOf(oldStream)

	var (
		replacement       *ActiveStream
		replacementBefore r17RecoveryStreamSnapshot
		hookHits          int
		hookErr           string
	)
	harness.service.setCommandStageTestHook(func(stage string, stream *ActiveStream) {
		if stage != commandStageSubagentRecoveryLegacyAfterLookup {
			return
		}
		hookHits++
		if stream != oldStream {
			hookErr = fmt.Sprintf("legacy lookup stage stream = %p, want old stream %p", stream, oldStream)
			return
		}
		if !harness.service.broker.RemoveIfIdle(requestID) {
			hookErr = "RemoveIfIdle(old terminal stream) = false, want removed"
			return
		}
		oldStream.mu.Lock()
		oldDetached := oldStream.Detached
		oldStream.mu.Unlock()
		if !oldDetached {
			hookErr = "old stream was not detached after RemoveIfIdle"
			return
		}
		replacement, err = harness.service.broker.OpenStream(requestID, replacementConversationID, 1,
			"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "replacement stream after detach")
		if err != nil || replacement == nil {
			hookErr = fmt.Sprintf("OpenStream(replacement) error = %v stream=%v", err, replacement)
			return
		}
		if replacement == oldStream {
			hookErr = "replacement stream reused removed old object"
			return
		}
		r17DecorateRecoveryNewGeneration(t, replacement, "legacy-detach-"+name)
		replacementBefore = r17RecoveryStreamSnapshotOf(replacement)
	})
	msg := r17SubagentResultMessage(execID, messageID, resultText)
	t.Cleanup(func() {
		harness.service.setCommandStageTestHook(nil)
		_ = harness.service.broker.Cancel(requestID, "r17 legacy detach test cleanup")
	})
	intent := InboundIntent{
		Kind: "exec_result", RequestID: requestID, ConversationID: intentConversationID,
		ExecClientMessage: msg,
	}
	handled, err := harness.service.recoverLateSubagentResult(intent)
	if err != nil {
		t.Fatalf("legacy detached recovery error = %v", err)
	}
	if !handled {
		t.Fatal("legacy detached recovery handled = false, want true")
	}
	if hookErr != "" {
		t.Fatal(hookErr)
	}
	if hookHits != 1 {
		t.Fatalf("legacy lookup stage hits = %d, want 1", hookHits)
	}
	if replacement == nil {
		t.Fatal("replacement stream was not created in legacy lookup stage")
	}
	if replacementBefore.Mode != agentv1.AgentMode_AGENT_MODE_PLAN ||
		!replacementBefore.ProviderActive ||
		replacementBefore.PendingProviderAction != providerActionStart ||
		!strings.Contains(replacementBefore.Checkpoint, "new_generation_only") {
		t.Fatalf("decorated replacement fixture invalid: %+v", replacementBefore)
	}
	oldStream.mu.Lock()
	oldDetached := oldStream.Detached
	oldStream.mu.Unlock()
	if !oldDetached {
		t.Fatal("old stream should remain detached after recovery")
	}
	current, ok := harness.service.broker.Get(requestID)
	if !ok || current != replacement {
		t.Fatalf("broker current stream = %p ok=%v, want replacement %p", current, ok, replacement)
	}
	r17AssertRecoveryStreamSnapshotUnchanged(t, "replacement stream after legacy lookup detach",
		replacementBefore, r17RecoveryStreamSnapshotOf(replacement))
	r17AssertRecoveryStreamSnapshotUnchanged(t, "detached old stream after legacy lookup detach",
		oldBefore, r17RecoveryStreamSnapshotOf(oldStream))
	r17AssertRecoveryBatchOnce(t, harness, conversationID, record, resultText, SubagentTerminalSucceeded)
	freshOld, err := harness.reopenStore().LoadConversation(conversationID)
	if err != nil || freshOld == nil {
		t.Fatalf("fresh LoadConversation(old) = %v, %v", freshOld, err)
	}
	if len(freshOld.Entries) != 3 {
		t.Fatalf("fresh old conversation entries = %d, want exactly recovery batch of 3", len(freshOld.Entries))
	}
	freshReplacement, err := harness.reopenStore().LoadConversation(replacementConversationID)
	if err != nil || freshReplacement == nil {
		t.Fatalf("fresh LoadConversation(replacement) = %v, %v", freshReplacement, err)
	}
	if len(freshReplacement.Entries) != 0 {
		t.Fatalf("replacement conversation mutated by legacy recovery: entries=%+v", freshReplacement.Entries)
	}
	if got := int(harness.calls.Load()); got != 0 {
		t.Fatalf("legacy detached recovery started provider calls: %d", got)
	}
}

func TestR17ReviewSubagentRecoveryRefreshRespectsSource(t *testing.T) {
	t.Run("legacy_entry_detach_after_lookup_request_fallback", func(t *testing.T) {
		requestID := "req-r17-legacy-detach-request"
		r17RunLegacyRecoveryDetachAfterLookup(t, "legacy-detach-request", requestID, "")
	})

	t.Run("legacy_entry_detach_after_lookup_conversation_fallback", func(t *testing.T) {
		conversationID := "conv-r17-legacy-detach-conversation"
		r17RunLegacyRecoveryDetachAfterLookup(t, "legacy-detach-conversation",
			"req-r17-legacy-detach-conversation-original", conversationID)
	})

	t.Run("generation_switched_before_refresh", func(t *testing.T) {
		fixture := r17StartPausedSubagentRecovery(t, "refresh-gen")
		stream := fixture.stream
		stream.mu.Lock()
		nextTurn := stream.TurnSeq + 1
		stream.mu.Unlock()
		if _, err := fixture.harness.service.broker.OpenStream(fixture.requestID, fixture.conversationID, nextTurn,
			"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "new generation before refresh"); err != nil {
			t.Fatalf("OpenStream(new generation) error = %v", err)
		}
		r17DecorateRecoveryNewGeneration(t, stream, "generation-switch")
		afterSwitch := r17RecoveryStreamSnapshotOf(stream)
		if afterSwitch.Mode != agentv1.AgentMode_AGENT_MODE_PLAN ||
			!afterSwitch.ProviderActive ||
			afterSwitch.PendingProviderAction != providerActionStart {
			t.Fatalf("decorated new generation fixture invalid: %+v", afterSwitch)
		}
		if !strings.Contains(afterSwitch.Checkpoint, "new_generation_only") {
			t.Fatalf("decorated new generation checkpoint missing sentinel: %s", afterSwitch.Checkpoint)
		}

		fixture.gate.open()
		fixture.waitDispatchDone(t)
		r17AssertRecoveryStreamSnapshotUnchanged(t, "generation switch before refresh", afterSwitch, r17RecoveryStreamSnapshotOf(stream))
		r17AssertRecoveryBatchOnce(t, fixture.harness, fixture.conversationID, fixture.record,
			"durable result committed before source change", SubagentTerminalSucceeded)
		if int(fixture.harness.calls.Load()) != 0 {
			t.Fatalf("source-aware refresh started provider calls: %d", fixture.harness.calls.Load())
		}
	})

	t.Run("stream_deleted_and_replaced_before_refresh", func(t *testing.T) {
		fixture := r17StartPausedSubagentRecovery(t, "refresh-delete")
		oldStream := fixture.stream
		if err := fixture.harness.service.broker.Cancel(fixture.requestID, "remove old stream before refresh"); err != nil {
			t.Fatalf("Cancel(old stream) error = %v", err)
		}
		if !fixture.harness.service.broker.RemoveIfIdle(fixture.requestID) {
			t.Fatal("RemoveIfIdle(old stream) = false, want removed terminal stream")
		}
		oldStream.mu.Lock()
		oldDetached := oldStream.Detached
		oldStream.mu.Unlock()
		if !oldDetached {
			t.Fatal("old stream was not detached by removal")
		}
		replacement, err := fixture.harness.service.broker.OpenStream(fixture.requestID, fixture.conversationID, 1,
			"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "replacement stream before refresh")
		if err != nil || replacement == nil {
			t.Fatalf("OpenStream(replacement) error = %v stream=%v", err, replacement)
		}
		if replacement == oldStream {
			t.Fatal("replacement stream reused removed old object")
		}
		r17DecorateRecoveryNewGeneration(t, replacement, "replacement-after-delete")
		beforeRelease := r17RecoveryStreamSnapshotOf(replacement)
		if beforeRelease.Generation == 0 && replacement.Generation == 0 {
			// 首个新对象代次允许为 0，不用它作为唯一依据。
		}

		fixture.gate.open()
		fixture.waitDispatchDone(t)
		current, ok := fixture.harness.service.broker.Get(fixture.requestID)
		if !ok || current != replacement {
			t.Fatalf("broker current stream = %p ok=%v, want replacement %p", current, ok, replacement)
		}
		r17AssertRecoveryStreamSnapshotUnchanged(t, "deleted/replaced stream before refresh", beforeRelease, r17RecoveryStreamSnapshotOf(replacement))
		r17AssertRecoveryBatchOnce(t, fixture.harness, fixture.conversationID, fixture.record,
			"durable result committed before source change", SubagentTerminalSucceeded)
		if int(fixture.harness.calls.Load()) != 0 {
			t.Fatalf("deleted-stream refresh started provider calls: %d", fixture.harness.calls.Load())
		}
	})
}
