package forwarder

import (
	"fmt"
	"reflect"
	"testing"

	"cursor/gen/agentv1"
	execbridge "cursor/internal/backend/agent/bridge/exec"
	runtimecore "cursor/internal/backend/agent/core"
)

type hiddenFixedReceiptBridge struct {
	execbridge.ExecBridge
	messageID uint32
	next      int
}

func (bridge *hiddenFixedReceiptBridge) OpenExec(openContext execbridge.OpenExecContext, invocation runtimecore.ToolInvocation) (*agentv1.AgentServerMessage, runtimecore.PendingExec, error) {
	message, pending, err := bridge.ExecBridge.OpenExec(openContext, invocation)
	if err == nil {
		bridge.next++
		execID := fmt.Sprintf("exec-hidden-dup-%d", bridge.next)
		message.GetExecServerMessage().Id = bridge.messageID
		message.GetExecServerMessage().ExecId = execID
		pending.MessageID = bridge.messageID
		pending.ExecID = execID
	}
	return message, pending, err
}

func newHiddenEditTestService(t *testing.T) (*Service, *ActiveStream) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	service, stream, _ := testCheckpointBlobProjection(t)
	service.execBridge = execbridge.NewBridge()
	return service, stream
}

func hiddenPendingExecMap(stream *ActiveStream) map[string]runtimecore.PendingExec {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	result := make(map[string]runtimecore.PendingExec, len(stream.PendingExecs))
	for key, pending := range stream.PendingExecs {
		result[key] = pending
	}
	return result
}

func hiddenCurrentPendingExecCount(stream *ActiveStream) int {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return currentPendingExecCountLocked(stream)
}

func TestR17HiddenWriteRejectsDuplicateExecMessageID(t *testing.T) {
	service, stream := newHiddenEditTestService(t)
	service.execBridge = &hiddenFixedReceiptBridge{ExecBridge: execbridge.NewBridge(), messageID: 77}
	stream.mu.Lock()
	registerPendingExecLocked(stream, runtimecore.PendingExec{
		ExecID: "exec-existing", MessageID: 77, ExecKind: "read", ToolCallID: "call-existing",
		ArgsJSON: []byte(`{"path":"/tmp/synthetic"}`),
	})
	stream.mu.Unlock()
	before := hiddenPendingExecMap(stream)

	if err := service.handleWriteToolInvocation(stream, runtimecore.ToolInvocation{
		CallID: "call-hidden-write", ToolName: "Write", ModelCallID: "call-model",
		ArgsJSON: []byte(`{"path":"/tmp/synthetic","contents":"new"}`),
	}); err != nil {
		t.Fatalf("handleWriteToolInvocation() error = %v", err)
	}
	after := hiddenPendingExecMap(stream)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("duplicate hidden write message id changed pending execs:\nbefore=%+v\nafter=%+v", before, after)
	}
	if got := countExecServerMessages(stream); got != 0 {
		t.Fatalf("hidden write duplicate dispatch sent %d exec messages, want 0", got)
	}
}

func TestR17HiddenPatchEditRejectsDuplicateExecMessageID(t *testing.T) {
	service, stream := newHiddenEditTestService(t)
	service.execBridge = &hiddenFixedReceiptBridge{ExecBridge: execbridge.NewBridge(), messageID: 77}
	stream.mu.Lock()
	registerPendingExecLocked(stream, runtimecore.PendingExec{
		ExecID: "exec-existing", MessageID: 77, ExecKind: "read", ToolCallID: "call-existing",
		ArgsJSON: []byte(`{"path":"/tmp/synthetic"}`),
	})
	stream.mu.Unlock()
	before := hiddenPendingExecMap(stream)

	if err := service.handlePatchEditToolInvocation(stream, runtimecore.ToolInvocation{
		CallID: "call-hidden-patch", ToolName: "PatchEdit", ModelCallID: "call-model",
		ArgsJSON: []byte(`{"path":"/tmp/synthetic","old_string":"a","new_string":"b"}`),
	}); err != nil {
		t.Fatalf("handlePatchEditToolInvocation() error = %v", err)
	}
	after := hiddenPendingExecMap(stream)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("duplicate hidden patch edit message id changed pending execs:\nbefore=%+v\nafter=%+v", before, after)
	}
	if got := countExecServerMessages(stream); got != 0 {
		t.Fatalf("hidden patch edit duplicate dispatch sent %d exec messages, want 0", got)
	}
}

func TestR17HiddenWriteStaleResultDoesNotRegisterIntoNewGeneration(t *testing.T) {
	service, stream := newHiddenEditTestService(t)
	payloadJSON, err := (pendingWritePayload{
		VisibleArgs:  writeOperationArgs{Path: "/tmp/synthetic.txt", Contents: "new"},
		ResolvedPath: "/tmp/synthetic.txt",
	}).MarshalJSON()
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	pending := runtimecore.PendingExec{
		ExecID: "exec-old-hidden-write", MessageID: 41, ExecKind: writeReadExecKind,
		ToolCallID: "call-old-write", ArgsJSON: payloadJSON,
	}
	base := stream.Generation
	stream.mu.Lock()
	stream.PendingExecs[pending.ExecID] = pending
	stream.PendingExecGenerations[pending.ExecID] = base
	stream.ActorCommandActive = true
	stream.ActorCommandGeneration = base
	stream.Generation = base + 1
	stream.mu.Unlock()

	message := &agentv1.ExecClientMessage{
		Id: 41, ExecId: pending.ExecID,
		Message: &agentv1.ExecClientMessage_ReadResult{ReadResult: &agentv1.ReadResult{
			Result: &agentv1.ReadResult_Success{Success: &agentv1.ReadSuccess{
				Path: "/tmp/synthetic.txt", TotalLines: 1, FileSize: 3,
				Output: &agentv1.ReadSuccess_Content{Content: "old"},
			}},
		}},
	}
	if err := service.handleHiddenWriteExecResult(stream, pending, message); err != errStreamSourceSuperseded {
		t.Fatalf("handleHiddenWriteExecResult() error = %v, want errStreamSourceSuperseded", err)
	}
	if got := hiddenCurrentPendingExecCount(stream); got != 0 {
		t.Fatalf("stale hidden write result registered %d pending execs in the new generation, want 0", got)
	}
}

func TestR17HiddenPatchEditStaleResultDoesNotRegisterIntoNewGeneration(t *testing.T) {
	service, stream := newHiddenEditTestService(t)
	payloadJSON, err := (pendingPatchEditPayload{
		ToolName: patchEditToolName,
		Args: patchEditArgs{
			Path: "/tmp/synthetic.txt", OldString: "a", NewString: "b", NewStringSet: true,
		},
		ResolvedPath: "/tmp/synthetic.txt",
	}).MarshalJSON()
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	pending := runtimecore.PendingExec{
		ExecID: "exec-old-hidden-patch", MessageID: 42, ExecKind: patchEditReadExecKindName,
		ToolCallID: "call-old-patch", ArgsJSON: payloadJSON,
	}
	base := stream.Generation
	stream.mu.Lock()
	stream.PendingExecs[pending.ExecID] = pending
	stream.PendingExecGenerations[pending.ExecID] = base
	stream.ActorCommandActive = true
	stream.ActorCommandGeneration = base
	stream.Generation = base + 1
	stream.mu.Unlock()

	message := &agentv1.ExecClientMessage{
		Id: 42, ExecId: pending.ExecID,
		Message: &agentv1.ExecClientMessage_ReadResult{ReadResult: &agentv1.ReadResult{
			Result: &agentv1.ReadResult_Success{Success: &agentv1.ReadSuccess{
				Path: "/tmp/synthetic.txt", TotalLines: 1, FileSize: 3,
				Output: &agentv1.ReadSuccess_Content{Content: "a"},
			}},
		}},
	}
	if err := service.handleHiddenPatchEditExecResult(stream, pending, message); err != errStreamSourceSuperseded {
		t.Fatalf("handleHiddenPatchEditExecResult() error = %v, want errStreamSourceSuperseded", err)
	}
	if got := hiddenCurrentPendingExecCount(stream); got != 0 {
		t.Fatalf("stale hidden patch edit result registered %d pending execs in the new generation, want 0", got)
	}
}
