package forwarder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cursor/gen/agentv1"

	"google.golang.org/protobuf/proto"
)

// 本文件覆盖复核补验第 2 项：exec_result 在首次目标选择失败/无可用流以及 actor 中断后，
// 迟到恢复不得通过第二次 broker lookup 采用同 request 的替代会话；必须使用首次选择固定的
// 对象/source/可信会话，无可用流时沿既有 request 匹配合同。全部为临时 HOME/USERPROFILE/history
// 与真实 BidiAppend/dispatch 可控交错，不接触真实环境。

func r17ExecResultAppendPayload(t *testing.T, msg *agentv1.ExecClientMessage) []byte {
	t.Helper()
	payload, err := proto.Marshal(&agentv1.AgentClientMessage{
		Message: &agentv1.AgentClientMessage_ExecClientMessage{ExecClientMessage: msg},
	})
	if err != nil {
		t.Fatalf("marshal exec_client_message payload: %v", err)
	}
	return payload
}

type r17RecoveryLookupFixture struct {
	harness         *r17Harness
	requestID       string
	conversationID  string
	replacementConv string
	execID          string
	messageID       uint32
	resultText      string
	record          *SubagentRunRecord
	trapRecord      *SubagentRunRecord
	msg             *agentv1.ExecClientMessage
}

func r17NewRecoveryLookupFixture(t *testing.T, name string, withTrap bool) *r17RecoveryLookupFixture {
	t.Helper()
	harness := newR17Harness(t)
	fixture := &r17RecoveryLookupFixture{
		harness:         harness,
		requestID:       "req-r17-lookup-" + name,
		conversationID:  "conv-r17-lookup-" + name,
		replacementConv: "conv-r17-lookup-" + name + "-replacement",
		execID:          "exec-r17-lookup-" + name,
		messageID:       912,
		resultText:      "synthetic lookup recovery result " + name,
	}
	if _, err := harness.store.CreateConversation(fixture.conversationID, agentv1.AgentMode_AGENT_MODE_AGENT, "", "", fixture.conversationID); err != nil {
		t.Fatalf("CreateConversation(old) error = %v", err)
	}
	if _, err := harness.store.CreateConversation(fixture.replacementConv, agentv1.AgentMode_AGENT_MODE_AGENT, "", "", fixture.replacementConv); err != nil {
		t.Fatalf("CreateConversation(replacement) error = %v", err)
	}
	identity := SubagentIdentity{
		SubagentRunID:        "run-r17-lookup-" + name,
		ParentConversationID: fixture.conversationID,
		RootConversationID:   fixture.conversationID,
		ParentToolCallID:     "call-r17-lookup-" + name,
		ParentRequestID:      fixture.requestID,
		ParentModelCallID:    "model-r17-lookup-" + name,
		ParentTurnSeq:        3,
		SubagentType:         "generalPurpose",
		ModelID:              "model",
	}
	dispatch := SubagentDispatch{
		ExecID:    fixture.execID,
		MessageID: fixture.messageID,
		ArgsJSON:  json.RawMessage(`{"subagent_type":"generalPurpose","prompt":"synthetic lookup recovery task"}`),
	}
	var err error
	fixture.record, err = harness.service.subagentRuns.CreateRun(identity, dispatch)
	if err != nil {
		t.Fatalf("CreateRun(old) error = %v", err)
	}
	if withTrap {
		trapIdentity := identity
		trapIdentity.SubagentRunID = identity.SubagentRunID + "-replacement-trap"
		trapIdentity.ParentConversationID = fixture.replacementConv
		trapIdentity.RootConversationID = fixture.replacementConv
		trapIdentity.ParentToolCallID = identity.ParentToolCallID + "-trap"
		trapIdentity.ParentModelCallID = identity.ParentModelCallID + "-trap"
		trapIdentity.ParentTurnSeq = 4
		fixture.trapRecord, err = harness.service.subagentRuns.CreateRun(trapIdentity, dispatch)
		if err != nil {
			t.Fatalf("CreateRun(replacement trap) error = %v", err)
		}
	}
	fixture.msg = r17SubagentResultMessage(fixture.execID, fixture.messageID, fixture.resultText)
	t.Cleanup(func() {
		_ = harness.service.broker.Cancel(fixture.requestID, "r17 lookup recovery test cleanup")
	})
	return fixture
}

func r17InstallLookupReplacement(t *testing.T, harness *r17Harness, requestID, replacementConv, marker string, removeOld bool) (*ActiveStream, r17RecoveryStreamSnapshot, error) {
	if removeOld && !harness.service.broker.RemoveIfIdle(requestID) {
		return nil, r17RecoveryStreamSnapshot{}, fmt.Errorf("RemoveIfIdle(%s) = false, old stream not removable", requestID)
	}
	replacement, err := harness.service.broker.OpenStream(requestID, replacementConv, 1,
		"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "replacement stream "+marker)
	if err != nil {
		return nil, r17RecoveryStreamSnapshot{}, fmt.Errorf("OpenStream(replacement) error = %w", err)
	}
	if replacement == nil {
		return nil, r17RecoveryStreamSnapshot{}, fmt.Errorf("OpenStream(replacement) returned nil stream")
	}
	r17DecorateRecoveryNewGeneration(t, replacement, marker)
	return replacement, r17RecoveryStreamSnapshotOf(replacement), nil
}

func r17AssertLookupRecoveryOutcome(t *testing.T, fixture *r17RecoveryLookupFixture, replacement *ActiveStream, replacementBefore r17RecoveryStreamSnapshot, appendErr error) {
	t.Helper()
	if appendErr != nil {
		t.Errorf("exec_result BidiAppend error = %v, want nil after legal recovery", appendErr)
	}
	if replacement != nil {
		freshReplacement, err := fixture.harness.reopenStore().LoadConversation(fixture.replacementConv)
		if err != nil || freshReplacement == nil {
			t.Errorf("fresh LoadConversation(replacement) = %v, %v", freshReplacement, err)
		} else if len(freshReplacement.Entries) != 0 {
			t.Errorf("replacement conversation mutated by old receipt recovery: entries=%+v", freshReplacement.Entries)
		}
		if fixture.trapRecord != nil {
			freshRuns := NewSubagentRunStore(fixture.harness.historyDir)
			trap, err := freshRuns.LoadRun(fixture.trapRecord.Identity.SubagentRunID)
			if err != nil || trap == nil {
				t.Errorf("fresh LoadRun(replacement trap) = %v, %v", trap, err)
			} else if trap.Status == SubagentRunParentCommitted || trap.Status == SubagentRunAcknowledged ||
				trap.Status == SubagentRunTerminalPrepared || trap.Status == SubagentRunAwaitingParentResume {
				t.Errorf("replacement trap run adopted old receipt: status=%s", trap.Status)
			}
			if envelope, err := freshRuns.LoadResult(fixture.trapRecord.Identity.SubagentRunID); err != nil || envelope != nil {
				t.Errorf("replacement trap run wrote result envelope: %+v %v", envelope, err)
			}
		}
		after := r17RecoveryStreamSnapshotOf(replacement)
		if !reflect.DeepEqual(replacementBefore, after) {
			t.Errorf("replacement stream state mutated by old receipt recovery:\nwant=%+v\ngot =%+v", replacementBefore, after)
		}
	}
	freshOld, err := fixture.harness.reopenStore().LoadConversation(fixture.conversationID)
	if err != nil || freshOld == nil {
		t.Errorf("fresh LoadConversation(old) = %v, %v", freshOld, err)
	} else if len(freshOld.Entries) != 3 {
		t.Errorf("fresh old conversation entries = %d, want exactly recovery batch of 3 (entries=%+v)", len(freshOld.Entries), freshOld.Entries)
	}
	r17AssertRecoveryBatchOnce(t, fixture.harness, fixture.conversationID, fixture.record, fixture.resultText, SubagentTerminalSucceeded)
	if calls := int(fixture.harness.calls.Load()); calls != 0 {
		t.Errorf("lookup recovery started provider calls: %d", calls)
	}
}

func TestR17RecoveryLookupTerminalStreamReplacementIsNotAdopted(t *testing.T) {
	fixture := r17NewRecoveryLookupFixture(t, "terminal-replaced", true)
	oldStream, err := fixture.harness.service.broker.OpenStream(fixture.requestID, fixture.conversationID, 1,
		"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "old parent turn")
	if err != nil || oldStream == nil {
		t.Fatalf("OpenStream(old) error = %v stream=%v", err, oldStream)
	}
	if err := fixture.harness.service.broker.Cancel(fixture.requestID, "old parent terminal"); err != nil {
		t.Fatalf("Cancel(old parent) error = %v", err)
	}

	var (
		replacement       *ActiveStream
		replacementBefore r17RecoveryStreamSnapshot
		hookHits          int
		hookErr           string
	)
	fixture.harness.service.setCommandStageTestHook(func(stage string, stream *ActiveStream) {
		if stage != commandStageExecResultSelectionFailedBeforeRecovery {
			return
		}
		hookHits++
		if stream != nil {
			hookErr = fmt.Sprintf("selection-failed hook stream = %p, want nil terminal target", stream)
			return
		}
		replacement, replacementBefore, err = r17InstallLookupReplacement(t, fixture.harness, fixture.requestID, fixture.replacementConv, "terminal-replaced", true)
		if err != nil {
			hookErr = err.Error()
		}
	})
	t.Cleanup(func() { fixture.harness.service.setCommandStageTestHook(nil) })

	payload := r17ExecResultAppendPayload(t, fixture.msg)
	appendErr := r17Append(t, fixture.harness.service, fixture.requestID, 1, payload, 10*time.Second)
	if hookErr != "" {
		t.Fatalf("lookup hook error: %s", hookErr)
	}
	if hookHits != 1 {
		t.Fatalf("selection-failed recovery hook hits = %d, want 1", hookHits)
	}
	if replacement == nil {
		t.Fatal("replacement stream was not created during controlled interleaving")
	}
	r17AssertLookupRecoveryOutcome(t, fixture, replacement, replacementBefore, appendErr)
}

func TestR17RecoveryLookupMissingStreamUsesRequestContract(t *testing.T) {
	fixture := r17NewRecoveryLookupFixture(t, "missing-replaced", false)
	oldStream, err := fixture.harness.service.broker.OpenStream(fixture.requestID, fixture.conversationID, 1,
		"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "old parent turn")
	if err != nil || oldStream == nil {
		t.Fatalf("OpenStream(old) error = %v stream=%v", err, oldStream)
	}
	if err := fixture.harness.service.broker.Cancel(fixture.requestID, "old parent terminal"); err != nil {
		t.Fatalf("Cancel(old parent) error = %v", err)
	}
	if !fixture.harness.service.broker.RemoveIfIdle(fixture.requestID) {
		t.Fatal("RemoveIfIdle(old) = false, want removed terminal stream")
	}

	var (
		replacement       *ActiveStream
		replacementBefore r17RecoveryStreamSnapshot
		hookHits          int
		hookErr           string
	)
	fixture.harness.service.setCommandStageTestHook(func(stage string, stream *ActiveStream) {
		if stage != commandStageExecResultSelectionFailedBeforeRecovery {
			return
		}
		hookHits++
		// 首次选择时没有注册流，hook 记录的是首轮可观测结果（nil）；替代流在检查后才出现。
		if stream != nil {
			hookErr = fmt.Sprintf("missing-stream hook stream = %p, want nil", stream)
			return
		}
		replacement, replacementBefore, err = r17InstallLookupReplacement(t, fixture.harness, fixture.requestID, fixture.replacementConv, "missing-replaced", false)
		if err != nil {
			hookErr = err.Error()
		}
	})
	t.Cleanup(func() { fixture.harness.service.setCommandStageTestHook(nil) })

	payload := r17ExecResultAppendPayload(t, fixture.msg)
	appendErr := r17Append(t, fixture.harness.service, fixture.requestID, 1, payload, 10*time.Second)
	if hookErr != "" {
		t.Fatalf("lookup hook error: %s", hookErr)
	}
	if hookHits != 1 {
		t.Fatalf("missing-stream recovery hook hits = %d, want 1", hookHits)
	}
	if replacement == nil {
		t.Fatal("replacement stream was not created during controlled interleaving")
	}
	r17AssertLookupRecoveryOutcome(t, fixture, replacement, replacementBefore, appendErr)
}

func TestR17RecoveryLookupActorInterruptedReplacementIsNotAdopted(t *testing.T) {
	fixture := r17NewRecoveryLookupFixture(t, "actor-interrupted", true)
	oldStream, err := fixture.harness.service.broker.OpenStream(fixture.requestID, fixture.conversationID, 1,
		"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "old parent active turn")
	if err != nil || oldStream == nil {
		t.Fatalf("OpenStream(old) error = %v stream=%v", err, oldStream)
	}

	cancelEntered := make(chan struct{}, 1)
	releaseCancel := make(chan struct{})
	fixture.harness.service.setActorDequeueTestHook(func(_ *ActiveStream, command streamCommand) {
		if command.Kind != streamCommandCancel {
			return
		}
		select {
		case cancelEntered <- struct{}{}:
		default:
		}
		<-releaseCancel
	})
	t.Cleanup(func() { fixture.harness.service.setActorDequeueTestHook(nil) })

	cancelDone := make(chan error, 1)
	go func() {
		cancelDone <- fixture.harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "cancel", RequestID: fixture.requestID, ConversationID: fixture.conversationID, CancelReason: "old parent terminal",
		})
	}()
	select {
	case <-cancelEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("cancel command did not reach actor dequeue gate")
	}

	type hookResult struct {
		replacement *ActiveStream
		before      r17RecoveryStreamSnapshot
		err         string
	}
	hookDone := make(chan hookResult, 1)
	var interruptedHits int
	fixture.harness.service.setCommandStageTestHook(func(stage string, stream *ActiveStream) {
		if stage != commandStageExecResultInterruptedBeforeRecovery {
			return
		}
		interruptedHits++
		if stream != oldStream {
			hookDone <- hookResult{err: fmt.Sprintf("interrupted hook stream = %p, want old stream %p", stream, oldStream)}
			return
		}
		replacement, before, installErr := r17InstallLookupReplacement(t, fixture.harness, fixture.requestID, fixture.replacementConv, "actor-interrupted", true)
		if installErr != nil {
			hookDone <- hookResult{err: installErr.Error()}
			return
		}
		hookDone <- hookResult{replacement: replacement, before: before}
	})
	t.Cleanup(func() { fixture.harness.service.setCommandStageTestHook(nil) })

	payload := r17ExecResultAppendPayload(t, fixture.msg)
	execDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, appendErr := fixture.harness.service.BidiAppend(ctx, appendRequestFor(fixture.requestID, 1, payload))
		execDone <- appendErr
	}()

	r17Wait(t, 5*time.Second, "exec_result command was not queued behind blocked cancel", func() bool {
		oldStream.mu.Lock()
		mailbox := oldStream.ActorMailbox
		oldStream.mu.Unlock()
		return mailbox != nil && len(mailbox) == 1
	})
	close(releaseCancel)

	select {
	case cancelErr := <-cancelDone:
		if cancelErr != nil {
			t.Fatalf("cancel dispatch error = %v", cancelErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel dispatch did not finish after gate release")
	}
	var installed hookResult
	select {
	case installed = <-hookDone:
	case <-time.After(5 * time.Second):
		t.Fatal("exec_result did not reach interrupted-before-recovery hook")
	}
	if installed.err != "" {
		t.Fatalf("interrupted lookup hook error: %s", installed.err)
	}
	if installed.replacement == nil {
		t.Fatal("replacement stream was not created during interrupted recovery interleaving")
	}
	if interruptedHits != 1 {
		t.Fatalf("interrupted recovery hook hits = %d, want 1", interruptedHits)
	}
	var appendErr error
	select {
	case appendErr = <-execDone:
	case <-time.After(5 * time.Second):
		t.Fatal("exec_result dispatch did not finish after interrupted recovery")
	}
	oldStream.mu.Lock()
	oldDetached := oldStream.Detached
	oldStatus := oldStream.Status
	oldStream.mu.Unlock()
	if !oldDetached || oldStatus != StreamStatusCanceled {
		t.Fatalf("old parent stream after terminal/replacement = detached:%v status:%s, want detached canceled", oldDetached, oldStatus)
	}
	r17AssertLookupRecoveryOutcome(t, fixture, installed.replacement, installed.before, appendErr)
}

func TestR17RecoveryLookupSettlesOnce(t *testing.T) {
	// 失败/无流路径：恢复成功只 settle 一次 nil；取代恢复失败只 settle 一次原错误。
	for _, tc := range []struct {
		name      string
		terminal  bool
		removeOld bool
	}{
		{name: "selection_failed_no_stream", removeOld: true},
		{name: "terminal_stream_no_usable_target", terminal: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := r17NewRecoveryLookupFixture(t, "settle-"+strings.ReplaceAll(tc.name, "_", "-"), false)
			if _, err := fixture.harness.service.broker.OpenStream(fixture.requestID, fixture.conversationID, 1,
				"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "old parent"); err != nil {
				t.Fatalf("OpenStream(old) error = %v", err)
			}
			if tc.terminal || tc.removeOld {
				if err := fixture.harness.service.broker.Cancel(fixture.requestID, "old parent terminal"); err != nil {
					t.Fatalf("Cancel(old) error = %v", err)
				}
			}
			if tc.removeOld && !fixture.harness.service.broker.RemoveIfIdle(fixture.requestID) {
				t.Fatal("RemoveIfIdle(old) = false")
			}
			var settleCalls atomic.Int32
			settled := make(chan error, 2)
			intent := InboundIntent{Kind: "exec_result", RequestID: fixture.requestID, ExecClientMessage: fixture.msg}
			dispatchErr := fixture.harness.service.dispatchInboundIntentWithSettle(nil, intent, func(err error) {
				settleCalls.Add(1)
				settled <- err
			})
			if dispatchErr != nil {
				t.Fatalf("dispatch error = %v, want nil recovery", dispatchErr)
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
				t.Fatal("settle was not invoked synchronously before return")
			}
			r17AssertRecoveryBatchOnce(t, fixture.harness, fixture.conversationID, fixture.record, fixture.resultText, SubagentTerminalSucceeded)
		})
	}

	t.Run("terminal_stream_foreign_conversation_rejected_once", func(t *testing.T) {
		fixture := r17NewRecoveryLookupFixture(t, "settle-foreign-conversation", false)
		if _, err := fixture.harness.service.broker.OpenStream(fixture.requestID, fixture.conversationID, 1,
			"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "old parent"); err != nil {
			t.Fatalf("OpenStream(old) error = %v", err)
		}
		if err := fixture.harness.service.broker.Cancel(fixture.requestID, "old parent terminal"); err != nil {
			t.Fatalf("Cancel(old) error = %v", err)
		}
		var settleCalls atomic.Int32
		settled := make(chan error, 2)
		intent := InboundIntent{
			Kind: "exec_result", RequestID: fixture.requestID,
			ConversationID: "conv-r17-foreign-intent", ExecClientMessage: fixture.msg,
		}
		dispatchErr := fixture.harness.service.dispatchInboundIntentWithSettle(nil, intent, func(err error) {
			settleCalls.Add(1)
			settled <- err
		})
		if dispatchErr == nil || !strings.Contains(dispatchErr.Error(), "subagent result conversation mismatch") {
			t.Fatalf("dispatch error = %v, want conversation mismatch", dispatchErr)
		}
		if got := settleCalls.Load(); got != 1 {
			t.Fatalf("settle calls = %d, want exactly 1", got)
		}
		select {
		case err := <-settled:
			if err == nil || err.Error() != dispatchErr.Error() {
				t.Fatalf("settled error = %v, want dispatch error %v", err, dispatchErr)
			}
		default:
			t.Fatal("settle was not invoked synchronously before return")
		}
		r17AssertNoRecoveryEntries(t, fixture.harness, fixture.conversationID, fixture.record)
	})

	t.Run("terminal_stream_unmatched_receipt_ignored_once", func(t *testing.T) {
		fixture := r17NewRecoveryLookupFixture(t, "settle-unmatched-identity", false)
		if _, err := fixture.harness.service.broker.OpenStream(fixture.requestID, fixture.conversationID, 1,
			"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "old parent"); err != nil {
			t.Fatalf("OpenStream(old) error = %v", err)
		}
		if err := fixture.harness.service.broker.Cancel(fixture.requestID, "old parent terminal"); err != nil {
			t.Fatalf("Cancel(old) error = %v", err)
		}
		wrong := r17SubagentResultMessage("exec-r17-unmatched", fixture.messageID, "must not persist")
		var settleCalls atomic.Int32
		settled := make(chan error, 2)
		intent := InboundIntent{Kind: "exec_result", RequestID: fixture.requestID, ExecClientMessage: wrong}
		dispatchErr := fixture.harness.service.dispatchInboundIntentWithSettle(nil, intent, func(err error) {
			settleCalls.Add(1)
			settled <- err
		})
		if dispatchErr != nil {
			t.Fatalf("dispatch error = %v, want nil ignored receipt", dispatchErr)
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
			t.Fatal("settle was not invoked synchronously before return")
		}
		r17AssertNoRecoveryEntries(t, fixture.harness, fixture.conversationID, fixture.record)
	})
}

func TestR17RecoveryLookupActorInterruptedSettlesOnce(t *testing.T) {
	fixture := r17NewRecoveryLookupFixture(t, "settle-actor-interrupted", false)
	oldStream, err := fixture.harness.service.broker.OpenStream(fixture.requestID, fixture.conversationID, 1,
		"model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "old parent active turn")
	if err != nil || oldStream == nil {
		t.Fatalf("OpenStream(old) error = %v stream=%v", err, oldStream)
	}
	cancelEntered := make(chan struct{}, 1)
	releaseCancel := make(chan struct{})
	fixture.harness.service.setActorDequeueTestHook(func(_ *ActiveStream, command streamCommand) {
		if command.Kind != streamCommandCancel {
			return
		}
		select {
		case cancelEntered <- struct{}{}:
		default:
		}
		<-releaseCancel
	})
	t.Cleanup(func() { fixture.harness.service.setActorDequeueTestHook(nil) })

	cancelDone := make(chan error, 1)
	go func() {
		cancelDone <- fixture.harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "cancel", RequestID: fixture.requestID, ConversationID: fixture.conversationID, CancelReason: "old parent terminal",
		})
	}()
	select {
	case <-cancelEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("cancel command did not reach actor dequeue gate")
	}

	hookHit := make(chan struct{}, 1)
	fixture.harness.service.setCommandStageTestHook(func(stage string, _ *ActiveStream) {
		if stage == commandStageExecResultInterruptedBeforeRecovery {
			select {
			case hookHit <- struct{}{}:
			default:
			}
		}
	})
	t.Cleanup(func() { fixture.harness.service.setCommandStageTestHook(nil) })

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
	r17Wait(t, 5*time.Second, "exec_result command was not queued behind blocked cancel", func() bool {
		oldStream.mu.Lock()
		mailbox := oldStream.ActorMailbox
		oldStream.mu.Unlock()
		return mailbox != nil && len(mailbox) == 1
	})
	close(releaseCancel)
	select {
	case cancelErr := <-cancelDone:
		if cancelErr != nil {
			t.Fatalf("cancel dispatch error = %v", cancelErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel dispatch did not finish after gate release")
	}
	select {
	case <-hookHit:
	case <-time.After(5 * time.Second):
		t.Fatal("exec_result did not reach interrupted-before-recovery hook")
	}
	select {
	case dispatchErr := <-dispatchDone:
		if dispatchErr != nil {
			t.Fatalf("interrupted recovery dispatch error = %v, want nil", dispatchErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("interrupted recovery dispatch did not finish")
	}
	if got := settleCalls.Load(); got != 1 {
		t.Fatalf("settle calls = %d, want exactly 1", got)
	}
	select {
	case err := <-settled:
		if !errors.Is(err, errProviderLoopInterrupted) {
			t.Fatalf("settled error = %v, want errProviderLoopInterrupted", err)
		}
	default:
		t.Fatal("settle was not invoked before return")
	}
	r17AssertRecoveryBatchOnce(t, fixture.harness, fixture.conversationID, fixture.record, fixture.resultText, SubagentTerminalSucceeded)
}
