package forwarder

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/gen/agentv1"
	execbridge "cursor/internal/backend/agent/bridge/exec"
	runtimecore "cursor/internal/backend/agent/core"
	modeladapter "cursor/internal/backend/agent/model"
)

// 本文件补记独立复审发现的 R17 后续边界：
//   - provider 工具调用在最终登记前换代时，不得先持久化子任务 run；
//   - exec 选中后、写 shell 观察状态前换代时，旧命令不得改写新代 shell 状态；
//   - 隐藏 Write/PatchEdit 的 OpenExec 失败必须按可恢复工具错误收尾，而不是打断整轮。

func TestR17InterleaveProviderTaskBeforeRegistrationDoesNotPersistSubagentRun(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-il-task"
		conversationID = "conv-r17-il-task"
	)
	// gate 必须在首次 BidiAppend 启动 provider 之前安装，否则 Task 工具调用可能在
	// 钩子登记前就到达暂停点并直接穿过。
	gate := r17StageGate(t, harness, commandStageExecBeforeRegistration)
	started := make(chan struct{})
	oldHandlerSettled := make(chan struct{})
	var startedOnce sync.Once
	var oldHandlerSettledOnce sync.Once
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if call != 1 {
			return r17SuccessReply("new-reply")(call, ctx, req, sink)
		}
		startedOnce.Do(func() { close(started) })
		err := sink(modeladapter.ModelEvent{
			Kind: modeladapter.ModelEventKindToolLikeCompleted,
			ToolInvocation: &runtimecore.ToolInvocation{
				CallID:   "call-r17-task-old",
				ToolName: "Task",
				ArgsJSON: []byte(`{"subagent_type":"generalPurpose","prompt":"synthetic task"}`),
			},
		})
		if err != nil {
			return err
		}
		<-ctx.Done()
		oldHandlerSettledOnce.Do(func() { close(oldHandlerSettled) })
		return ctx.Err()
	})
	payload := runPayload(t, conversationID, "run-"+requestID+"-1", "msg-"+requestID+"-1", "first question")
	if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("first BidiAppend() error = %v", err)
	}
	waitSignal(t, started, 5*time.Second, "first provider did not start")
	stream := r17Stream(t, harness, requestID)
	baseGeneration := currentStreamGeneration(stream)
	gate.waitEntered(t, "Task tool invocation did not reach the pre-registration stage")
	if hits := gate.hits.Load(); hits != 1 {
		t.Fatalf("pre-registration stage hits = %d, want 1", hits)
	}

	secondDone := r17StartSecondTurn(t, harness, requestID, conversationID)
	r17WaitGenerationAbove(t, stream, baseGeneration)
	if generation := currentStreamGeneration(stream); generation <= baseGeneration {
		t.Fatalf("stream generation = %d after second turn, want > %d", generation, baseGeneration)
	}
	gate.open()
	r17WaitAppendOK(t, secondDone, "second turn BidiAppend")
	r17WaitNewTurn(t, harness, conversationID, 2, 2)
	r17WaitTerminalWithOrderedBlobAcks(t, harness, requestID)
	// 放行后等待旧命令处理器真正结算，再断言落盘结果，避免把尚未发生的异步写入当作不存在。
	waitSignal(t, oldHandlerSettled, 5*time.Second, "superseded Task handler did not settle after release")

	stream.mu.Lock()
	status := stream.Status
	generation := stream.Generation
	stream.mu.Unlock()
	if status != StreamStatusCompleted {
		t.Fatalf("new turn status = %s, want %s", status, StreamStatusCompleted)
	}
	if generation <= baseGeneration {
		t.Fatalf("stream generation = %d, want > %d", generation, baseGeneration)
	}
	if texts := r17AssistantTexts(t, harness.reopenStore(), conversationID); len(texts) != 1 || texts[0] != "new-reply" {
		t.Fatalf("new turn assistant texts = %#v, want new-reply once", texts)
	}
	runRoot := filepath.Join(harness.historyDir, subagentStoreDirName)
	entries, err := os.ReadDir(runRoot)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("ReadDir(%q) error = %v", runRoot, err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("superseded Task invocation persisted %d subagent run entries (%v), want 0", len(entries), names)
	}
}

// r17WaitTerminalWithOrderedBlobAcks 按 Blob 请求编号升序确认待写 Blob。
// 本用例会在终态检查点之前先发出一次非终态检查点；若后发出的终态检查点 Blob
// 先被确认，流会立即完成并停止接受旧 Blob 的迟到 ACK，留下无法清理的 pending 项。
// 固定升序确认可保证每个检查点的必需 Blob 在终态前全部收口，而不依赖 map 迭代顺序。
func r17WaitTerminalWithOrderedBlobAcks(t *testing.T, harness *r17Harness, requestID string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		stream, ok := harness.service.broker.Get(requestID)
		if !ok || stream == nil {
			t.Fatalf("stream %q missing while waiting terminal", requestID)
		}
		stream.mu.Lock()
		ids := make([]uint32, 0, len(stream.PendingCheckpointBlobWrites))
		for blobRequestID := range stream.PendingCheckpointBlobWrites {
			ids = append(ids, blobRequestID)
		}
		stream.mu.Unlock()
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, blobRequestID := range ids {
			if err := harness.service.dispatchInboundIntent(InboundIntent{
				Kind:           "kv_result",
				RequestID:      requestID,
				ConversationID: stream.ConversationID,
				KVClientMessage: &agentv1.KvClientMessage{
					Id: blobRequestID,
					Message: &agentv1.KvClientMessage_SetBlobResult{
						SetBlobResult: &agentv1.SetBlobResult{},
					},
				},
			}); err != nil {
				t.Fatalf("dispatch kv_result(%d) error = %v", blobRequestID, err)
			}
		}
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
		if isTerminalStreamStatus(status) && pendingBlobs > 0 {
			t.Fatalf("stream reached %s with %d pending checkpoint blob writes", status, pendingBlobs)
		}
		if time.Now().After(deadline) {
			t.Fatalf("stream did not reach terminal state in time (status=%s active=%v pending=%d)", status, active, pendingBlobs)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestR17InterleaveShellObservationAfterPendingSelectedDoesNotMutateNewGeneration(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-il-shell"
		conversationID = "conv-r17-il-shell"
		oldToolCallID  = "call-r17-old-shell"
		oldShellID     = "777"
	)
	stream := r17BlockedFirstTurn(t, harness, requestID, conversationID, "")
	stream.mu.Lock()
	registerPendingExecLocked(stream, runtimecore.PendingExec{
		ExecID:     "exec-r17-old-shell",
		MessageID:  44,
		ExecKind:   "shell",
		ToolCallID: oldToolCallID,
		ArgsJSON:   []byte(`{"command":"old-shell"}`),
	})
	stream.mu.Unlock()
	gate := r17StageGate(t, harness, commandStageExecObservation)
	newRunGate := newR17Gate(t)
	harness.service.setActorCommandTestHook(func(_ *ActiveStream, command streamCommand) {
		if command.Kind == streamCommandRun {
			newRunGate.arrive()
		}
	})
	t.Cleanup(func() { harness.service.setActorCommandTestHook(nil) })
	baseGeneration := currentStreamGeneration(stream)

	execDone := make(chan error, 1)
	go func() {
		execDone <- harness.service.dispatchInboundIntent(InboundIntent{
			Kind:           "exec_result",
			RequestID:      requestID,
			ConversationID: conversationID,
			ExecClientMessage: &agentv1.ExecClientMessage{
				Id:     44,
				ExecId: "exec-r17-old-shell",
				Message: &agentv1.ExecClientMessage_ShellStream{ShellStream: &agentv1.ShellStream{
					Event: &agentv1.ShellStream_Backgrounded{Backgrounded: &agentv1.ShellStreamBackgrounded{
						ShellId: 777,
						Command: "old-shell",
					}},
				}},
			},
		})
	}()
	gate.waitEntered(t, "old shell result did not reach the observation stage")

	secondDone := r17StartSecondTurn(t, harness, requestID, conversationID)
	r17WaitGenerationAbove(t, stream, baseGeneration)
	gate.open()
	select {
	case <-execDone:
	case <-time.After(10 * time.Second):
		t.Fatal("old shell observation did not return after release")
	}
	newRunGate.waitEntered(t, "new turn run command did not reach the actor execution hook")

	stream.mu.Lock()
	_, leakedShell := stream.BackgroundShells[oldShellID]
	pendingState := stream.PendingExecs["exec-r17-old-shell"].StreamState
	stream.mu.Unlock()
	if leakedShell {
		t.Fatalf("superseded shell observation created new-generation BackgroundShells[%s]", oldShellID)
	}
	if pendingState == "backgrounded" {
		t.Fatalf("superseded shell observation mutated pending exec state to %q", pendingState)
	}

	newRunGate.open()
	r17WaitAppendOK(t, secondDone, "second turn BidiAppend")
	r17WaitNewTurn(t, harness, conversationID, 2, 2)
	r17WaitTerminal(t, harness, requestID)
}

func TestR17HiddenWriteExhaustedMessageIDsFinishAsToolError(t *testing.T) {
	service, stream := newHiddenEditTestService(t)
	service.execBridge = exhaustedExecBridge{ExecBridge: execbridge.NewBridge()}
	stream.mu.Lock()
	stream.ProviderActive = true
	stream.CurrentModelCallID = "call-model"
	stream.mu.Unlock()

	callID := "call-hidden-write-exhausted"
	err := service.handleToolInvocation(stream, runtimecore.ToolInvocation{
		CallID:      callID,
		ToolName:    "Write",
		ModelCallID: "call-model",
		ArgsJSON:    []byte(`{"path":"/tmp/synthetic","contents":"new"}`),
	})
	if err != nil {
		t.Fatalf("handleToolInvocation(Write) error = %v, want nil completed tool error", err)
	}
	if got := hiddenCurrentPendingExecCount(stream); got != 0 {
		t.Fatalf("pending execs after exhausted hidden Write = %d, want 0", got)
	}
	if got := countExecServerMessages(stream); got != 0 {
		t.Fatalf("exec messages after exhausted hidden Write = %d, want 0", got)
	}
	stream.mu.Lock()
	found := false
	if stream.CheckpointConversation != nil {
		for _, entry := range stream.CheckpointConversation.Entries {
			if entry.Kind == "tool_result" && strings.Contains(string(entry.Payload), callID) {
				found = true
				break
			}
		}
	}
	stream.mu.Unlock()
	if !found {
		t.Fatal("exhausted hidden Write did not append a completed tool_result")
	}
}

func TestR17HiddenPatchEditExhaustedMessageIDsFinishAsToolError(t *testing.T) {
	service, stream := newHiddenEditTestService(t)
	service.execBridge = exhaustedExecBridge{ExecBridge: execbridge.NewBridge()}
	stream.mu.Lock()
	stream.ProviderActive = true
	stream.CurrentModelCallID = "call-model"
	stream.mu.Unlock()

	callID := "call-hidden-patch-exhausted"
	err := service.handleToolInvocation(stream, runtimecore.ToolInvocation{
		CallID:      callID,
		ToolName:    "PatchEdit",
		ModelCallID: "call-model",
		ArgsJSON:    []byte(`{"path":"/tmp/synthetic","old_string":"a","new_string":"b"}`),
	})
	if err != nil {
		t.Fatalf("handleToolInvocation(PatchEdit) error = %v, want nil completed tool error", err)
	}
	if got := hiddenCurrentPendingExecCount(stream); got != 0 {
		t.Fatalf("pending execs after exhausted hidden PatchEdit = %d, want 0", got)
	}
	if got := countExecServerMessages(stream); got != 0 {
		t.Fatalf("exec messages after exhausted hidden PatchEdit = %d, want 0", got)
	}
	stream.mu.Lock()
	found := false
	if stream.CheckpointConversation != nil {
		for _, entry := range stream.CheckpointConversation.Entries {
			if entry.Kind == "tool_result" && strings.Contains(string(entry.Payload), callID) {
				found = true
				break
			}
		}
	}
	stream.mu.Unlock()
	if !found {
		t.Fatal("exhausted hidden PatchEdit did not append a completed tool_result")
	}
}

func TestR17SupersededTurnFinalizedUsageIsNotRecorded(t *testing.T) {
	service, stream := newHiddenEditTestService(t)
	service.usageStore = NewUsageFileStore(t.TempDir())
	base := currentStreamGeneration(stream)
	stream.mu.Lock()
	stream.ActorCommandActive = true
	stream.ActorCommandGeneration = base
	stream.Generation = base + 1
	stream.mu.Unlock()

	err := service.recordTurnFinalizedSnapshot(stream, "conversation-1", 1, "request-1", "completed", "")
	if err != errStreamSourceSuperseded {
		t.Fatalf("recordTurnFinalizedSnapshot() error = %v, want errStreamSourceSuperseded", err)
	}
	if _, ok, lookupErr := service.usageStore.LookupEvent("request-1"); lookupErr != nil {
		t.Fatalf("LookupEvent() error = %v", lookupErr)
	} else if ok {
		t.Fatal("superseded turn still recorded finalized usage")
	}
}
