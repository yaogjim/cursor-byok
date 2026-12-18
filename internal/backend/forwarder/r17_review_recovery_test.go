package forwarder

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/gen/agentv1"
	modeladapter "cursor/internal/backend/agent/model"

	"google.golang.org/protobuf/proto"
)

// 本文件覆盖 WP-08 复核补验第 1 项：失效的旧 recoverable 票据不能先经普通 OpenStream
// 换代、取消当前 provider 或覆盖当前活动流的 Mode/TurnSeq/backlog。
// 全部使用临时 HOME/USERPROFILE/history、合成 BidiAppend 载荷与本地 provider 替身。

func r17RecoveryRunPayload(t *testing.T, conversationID string, runID string, messageID string, text string, mode agentv1.AgentMode) []byte {
	t.Helper()
	payload, err := proto.Marshal(&agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_RunRequest{
		RunRequest: &agentv1.AgentRunRequest{
			ConversationId: stringPtr(conversationID),
			RunId:          stringPtr(runID),
			RequestedModel: &agentv1.RequestedModel{ModelId: "append-idempotent-model"},
			Action: &agentv1.ConversationAction{Action: &agentv1.ConversationAction_UserMessageAction{
				UserMessageAction: &agentv1.UserMessageAction{
					UserMessage: &agentv1.UserMessage{Text: text, MessageId: messageID, Mode: mode},
				},
			}},
		},
	}})
	if err != nil {
		t.Fatalf("marshal run payload: %v", err)
	}
	return payload
}

// TestR17RecoveryInvalidOldTicketDoesNotResetActiveTurn 命中分支：序号账本 recoverable 但落盘 turn 已过期。
// 先用真实 BidiAppend 构造：第一轮落盘后失败（留下 failed+committed 记录与 turn=1），
// 同 request 的 seq=2 新轮正在流式（CurrentTurnSeq=2、provider 活跃、Mode=PLAN、backlog 非空）；
// 再用真实 BidiAppend 重传旧 seq=1 同身份载荷，得到失效旧票据。修复前 dispatch 先 OpenStream(turnSeq=0)
// 会按旧轮次换代：取消当前 provider、递增 generation、覆盖 Mode/TurnSeq/LatestUserText。
func TestR17RecoveryInvalidOldTicketDoesNotResetActiveTurn(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-recovery-invalid-ticket"
		conversationID = "conv-r17-recovery-invalid-ticket"
		activeMarker   = "ACTIVE-TURN2-MARKER"
	)
	var failOnce atomic.Bool
	failOnce.Store(true)
	harness.service.setRunPersistedTestHook(func() error {
		if failOnce.CompareAndSwap(true, false) {
			return errors.New("injected post-persist failure")
		}
		return nil
	})
	t.Cleanup(func() { harness.service.setRunPersistedTestHook(nil) })

	oldPayload := r17RecoveryRunPayload(t, conversationID, "run-old", "msg-old", "old question", agentv1.AgentMode_AGENT_MODE_AGENT)
	if err := r17Append(t, harness.service, requestID, 1, oldPayload, 10*time.Second); err == nil {
		t.Fatal("post-persist failure was acknowledged as success")
	}
	if got := r17UserMessageCount(t, harness.reopenStore(), conversationID); got != 1 {
		t.Fatalf("persisted user messages after first failed run = %d, want 1", got)
	}
	if got := int(harness.calls.Load()); got != 0 {
		t.Fatalf("provider starts after first failed run = %d, want 0", got)
	}

	started := make(chan struct{})
	activeCtxCh := make(chan context.Context, 1)
	release := make(chan struct{})
	providerDone := make(chan struct{})
	var releaseOnce sync.Once
	var startedOnce sync.Once
	var doneOnce sync.Once
	var providerStarted atomic.Bool
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if call != 1 {
			return r17SuccessReply("later-reply")(call, ctx, req, sink)
		}
		if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: activeMarker}); err != nil {
			return err
		}
		providerStarted.Store(true)
		startedOnce.Do(func() { close(started) })
		activeCtxCh <- ctx
		select {
		case <-ctx.Done():
			doneOnce.Do(func() { close(providerDone) })
			return ctx.Err()
		case <-release:
			doneOnce.Do(func() { close(providerDone) })
			return r17SuccessReply("released-reply")(call, ctx, req, sink)
		}
	})
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		select {
		case <-providerDone:
		case <-time.After(5 * time.Second):
		}
		if providerStarted.Load() {
			r17WaitTerminal(t, harness, requestID)
		}
	})

	newPayload := r17RecoveryRunPayload(t, conversationID, "run-new", "msg-new", "new active question", agentv1.AgentMode_AGENT_MODE_PLAN)
	if err := r17Append(t, harness.service, requestID, 2, newPayload, 10*time.Second); err != nil {
		t.Fatalf("second turn BidiAppend(seq=2) error = %v", err)
	}
	waitSignal(t, started, 5*time.Second, "second turn provider did not start")
	var activeCtx context.Context
	select {
	case activeCtx = <-activeCtxCh:
	case <-time.After(5 * time.Second):
		t.Fatal("second turn provider context was not captured")
	}
	active := r17Stream(t, harness, requestID)
	r17Wait(t, 10*time.Second, "second turn active stream did not become active", func() bool {
		active.mu.Lock()
		defer active.mu.Unlock()
		return active.TurnSeq == 2 && active.ProviderActive && active.Mode == agentv1.AgentMode_AGENT_MODE_PLAN
	})
	if err := harness.service.broker.Publish(requestID, StreamEvent{Message: buildTextDeltaMessage(activeMarker + "-BACKLOG")}); err != nil {
		t.Fatalf("publish active backlog marker error = %v", err)
	}
	r17Wait(t, 5*time.Second, "active backlog marker not observed", func() bool {
		return r17BacklogContains(active, activeMarker+"-BACKLOG")
	})
	before := r17ReviewSnapshotOf(active)

	// 重传旧 seq=1 同身份载荷：账本给出失效旧票据 recoverable（persisted turn=1，磁盘当前 turn=2）。
	retryErr := r17Append(t, harness.service, requestID, 1, oldPayload, 10*time.Second)
	if retryErr == nil {
		t.Fatal("invalid old recoverable ticket was acknowledged as success")
	}
	after := r17ReviewSnapshotOf(active)
	r17ReviewAssertSnapshotUnchanged(t, "invalid old recoverable ticket", before, after)
	if activeCtx.Err() != nil {
		t.Fatalf("invalid old recoverable ticket canceled active provider context: %v", activeCtx.Err())
	}
	if got := r17UserMessageCount(t, harness.reopenStore(), conversationID); got != 2 {
		t.Fatalf("user messages after invalid old ticket = %d, want 2", got)
	}
	if got := int(harness.calls.Load()); got != 1 {
		t.Fatalf("provider starts after invalid old ticket = %d, want 1", got)
	}
}

// TestR17RecoveryNewTurnDuringDiskCheckIsNotRebound 命中分支：恢复只读校验读到旧磁盘快照期间，
// 同 request 流被新的 OpenStream(turnSeq=2) 选中（不改 generation 的窗口）；恢复必须以固定目标与边界
// 拒绝，不得把新选中的 Mode/TurnSeq/Model/backlog 覆盖回旧轮或拉起旧 provider。
func TestR17RecoveryNewTurnDuringDiskCheckIsNotRebound(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-recovery-interleave-newturn"
		conversationID = "conv-r17-recovery-interleave-newturn"
		newMarker      = "NEW-TURN-DURING-DISK-CHECK"
	)
	var failOnce atomic.Bool
	failOnce.Store(true)
	harness.service.setRunPersistedTestHook(func() error {
		if failOnce.CompareAndSwap(true, false) {
			return errors.New("injected post-persist failure")
		}
		return nil
	})
	t.Cleanup(func() { harness.service.setRunPersistedTestHook(nil) })
	oldPayload := r17RecoveryRunPayload(t, conversationID, "run-old", "msg-old", "old question", agentv1.AgentMode_AGENT_MODE_AGENT)
	if err := r17Append(t, harness.service, requestID, 1, oldPayload, 10*time.Second); err == nil {
		t.Fatal("post-persist failure was acknowledged as success")
	}
	stream := r17Stream(t, harness, requestID)
	beforeGeneration := currentStreamGeneration(stream)

	gate := newR17Gate(t)
	harness.service.setResumeLoadedConversationTestHook(func(*ConversationFile) {
		gate.arrive()
	})
	t.Cleanup(func() { harness.service.setResumeLoadedConversationTestHook(nil) })

	recoveryDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, oldPayload))
		recoveryDone <- err
	}()
	gate.waitEntered(t, "recovery did not pause after loading disk snapshot")

	forced, err := harness.service.broker.OpenStream(
		requestID, conversationID, 2, "new-turn-model", "new-turn-model-name",
		agentv1.AgentMode_AGENT_MODE_PLAN, "new turn selected during disk check",
	)
	if err != nil || forced == nil {
		t.Fatalf("OpenStream(new turn during validation) error = %v", err)
	}
	if err := harness.service.broker.Publish(requestID, StreamEvent{Message: buildTextDeltaMessage(newMarker)}); err != nil {
		t.Fatalf("Publish(new turn marker) error = %v", err)
	}
	r17Wait(t, 5*time.Second, "new turn marker not observed", func() bool {
		return r17BacklogContains(forced, newMarker)
	})
	before := r17ReviewSnapshotOf(forced)
	gate.open()

	select {
	case err := <-recoveryDone:
		if err == nil {
			t.Fatal("recovery bound/reset a new turn selected while disk validation was in flight")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("recovery BidiAppend did not return after gate release")
	}
	if got := currentStreamGeneration(forced); got != beforeGeneration {
		t.Fatalf("stream generation changed during rejected recovery: got %d, want %d", got, beforeGeneration)
	}
	r17ReviewAssertSnapshotUnchanged(t, "new turn during disk validation", before, r17ReviewSnapshotOf(forced))
	if got := r17UserMessageCount(t, harness.reopenStore(), conversationID); got != 1 {
		t.Fatalf("user messages after rejected recovery = %d, want 1", got)
	}
	if got := int(harness.calls.Load()); got != 0 {
		t.Fatalf("provider starts after rejected recovery = %d, want 0", got)
	}
}

// TestR17RecoveryReplacementDuringDiskCheckIsNotRebound 命中分支：恢复只读校验期间旧流对象被退役，
// 同 request 注册了全新对象；恢复只能按捕获的旧目标/来源判定 superseded，不能重新按 request_id
// 选择并重置 replacement。
func TestR17RecoveryReplacementDuringDiskCheckIsNotRebound(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-recovery-interleave-replace"
		conversationID = "conv-r17-recovery-interleave-replace"
		replacementKey = "REPLACEMENT-DURING-DISK-CHECK"
	)
	var failOnce atomic.Bool
	failOnce.Store(true)
	harness.service.setRunPersistedTestHook(func() error {
		if failOnce.CompareAndSwap(true, false) {
			return errors.New("injected post-persist failure")
		}
		return nil
	})
	t.Cleanup(func() { harness.service.setRunPersistedTestHook(nil) })
	oldPayload := r17RecoveryRunPayload(t, conversationID, "run-old", "msg-old", "old question", agentv1.AgentMode_AGENT_MODE_AGENT)
	if err := r17Append(t, harness.service, requestID, 1, oldPayload, 10*time.Second); err == nil {
		t.Fatal("post-persist failure was acknowledged as success")
	}
	old := r17Stream(t, harness, requestID)

	gate := newR17Gate(t)
	harness.service.setResumeLoadedConversationTestHook(func(*ConversationFile) {
		gate.arrive()
	})
	t.Cleanup(func() { harness.service.setResumeLoadedConversationTestHook(nil) })

	recoveryDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, oldPayload))
		recoveryDone <- err
	}()
	gate.waitEntered(t, "recovery did not pause after loading disk snapshot")

	if err := harness.service.broker.Cancel(requestID, "retire old stream during recovery validation"); err != nil {
		t.Fatalf("Cancel(old) error = %v", err)
	}
	if !harness.service.broker.RemoveIfIdle(requestID) {
		t.Fatal("RemoveIfIdle(old) = false, want true")
	}
	replacement, err := harness.service.broker.OpenStream(
		requestID, conversationID, 2, "replacement-model", "replacement-model-name",
		agentv1.AgentMode_AGENT_MODE_PLAN, "replacement question during disk check",
	)
	if err != nil || replacement == nil {
		t.Fatalf("OpenStream(replacement) error = %v", err)
	}
	if replacement == old {
		t.Fatal("replacement reused retired old pointer")
	}
	if err := harness.service.broker.Publish(requestID, StreamEvent{Message: buildTextDeltaMessage(replacementKey)}); err != nil {
		t.Fatalf("Publish(replacement marker) error = %v", err)
	}
	r17Wait(t, 5*time.Second, "replacement marker not observed", func() bool {
		return r17BacklogContains(replacement, replacementKey)
	})
	before := r17ReviewSnapshotOf(replacement)
	gate.open()

	select {
	case err := <-recoveryDone:
		if err == nil {
			t.Fatal("recovery rebound/reset a replacement registered while disk validation was in flight")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("recovery BidiAppend did not return after gate release")
	}
	r17ReviewAssertSnapshotUnchanged(t, "replacement during disk validation", before, r17ReviewSnapshotOf(replacement))
	if got := r17UserMessageCount(t, harness.reopenStore(), conversationID); got != 1 {
		t.Fatalf("user messages after rejected recovery = %d, want 1", got)
	}
	if got := int(harness.calls.Load()); got != 0 {
		t.Fatalf("provider starts after rejected recovery = %d, want 0", got)
	}
}

// TestR17RecoveryAbsentStreamStillRecovers 验证合法恢复在旧流已退役且暂无注册对象时仍可创建新对象并完成，
// 且只复用已落盘 turn，不写第二份历史、只启动一次 provider。
func TestR17RecoveryAbsentStreamStillRecovers(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-recovery-absent-valid"
		conversationID = "conv-r17-recovery-absent-valid"
	)
	var failOnce atomic.Bool
	failOnce.Store(true)
	harness.service.setRunPersistedTestHook(func() error {
		if failOnce.CompareAndSwap(true, false) {
			return errors.New("injected post-persist failure")
		}
		return nil
	})
	t.Cleanup(func() { harness.service.setRunPersistedTestHook(nil) })
	oldPayload := r17RecoveryRunPayload(t, conversationID, "run-old", "msg-old", "old question", agentv1.AgentMode_AGENT_MODE_AGENT)
	if err := r17Append(t, harness.service, requestID, 1, oldPayload, 10*time.Second); err == nil {
		t.Fatal("post-persist failure was acknowledged as success")
	}
	if err := harness.service.broker.Cancel(requestID, "remove idle failed stream before recovery"); err != nil {
		t.Fatalf("Cancel(old) error = %v", err)
	}
	if !harness.service.broker.RemoveIfIdle(requestID) {
		t.Fatal("RemoveIfIdle(old) = false, want true")
	}
	if _, ok := harness.service.broker.Get(requestID); ok {
		t.Fatal("old stream still registered after RemoveIfIdle")
	}

	if err := r17Append(t, harness.service, requestID, 1, oldPayload, 15*time.Second); err != nil {
		t.Fatalf("valid recovery without existing stream BidiAppend() error = %v", err)
	}
	r17WaitNewTurn(t, harness, conversationID, 1, 1)
	r17WaitTerminal(t, harness, requestID)
	if got := r17UserMessageCount(t, harness.reopenStore(), conversationID); got != 1 {
		t.Fatalf("user messages after absent-stream recovery = %d, want 1", got)
	}
	if got := int(harness.calls.Load()); got != 1 {
		t.Fatalf("provider starts after absent-stream recovery = %d, want 1", got)
	}
}

// TestR17RecoveryStreamAppearingDuringAbsentDiskCheckIsNotRebound 命中分支：恢复开始时暂无流，
// 只读disk检查期间同 request 出现了新选中的流；条件创建必须以“仍不存在”为边界拒绝，
// 不得按 request_id 绑定/重置该新流。
func TestR17RecoveryStreamAppearingDuringAbsentDiskCheckIsNotRebound(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-recovery-absent-appeared"
		conversationID = "conv-r17-recovery-absent-appeared"
		appearedMarker = "STREAM-APPEARED-DURING-DISK-CHECK"
	)
	var failOnce atomic.Bool
	failOnce.Store(true)
	harness.service.setRunPersistedTestHook(func() error {
		if failOnce.CompareAndSwap(true, false) {
			return errors.New("injected post-persist failure")
		}
		return nil
	})
	t.Cleanup(func() { harness.service.setRunPersistedTestHook(nil) })
	oldPayload := r17RecoveryRunPayload(t, conversationID, "run-old", "msg-old", "old question", agentv1.AgentMode_AGENT_MODE_AGENT)
	if err := r17Append(t, harness.service, requestID, 1, oldPayload, 10*time.Second); err == nil {
		t.Fatal("post-persist failure was acknowledged as success")
	}
	if err := harness.service.broker.Cancel(requestID, "remove idle failed stream before recovery"); err != nil {
		t.Fatalf("Cancel(old) error = %v", err)
	}
	if !harness.service.broker.RemoveIfIdle(requestID) {
		t.Fatal("RemoveIfIdle(old) = false, want true")
	}

	gate := newR17Gate(t)
	harness.service.setResumeLoadedConversationTestHook(func(*ConversationFile) {
		gate.arrive()
	})
	t.Cleanup(func() { harness.service.setResumeLoadedConversationTestHook(nil) })

	recoveryDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, oldPayload))
		recoveryDone <- err
	}()
	gate.waitEntered(t, "recovery did not pause after loading disk snapshot")

	appeared, err := harness.service.broker.OpenStream(
		requestID, conversationID, 2, "appeared-model", "appeared-model-name",
		agentv1.AgentMode_AGENT_MODE_PLAN, "appeared during absent disk check",
	)
	if err != nil || appeared == nil {
		t.Fatalf("OpenStream(appeared) error = %v", err)
	}
	if err := harness.service.broker.Publish(requestID, StreamEvent{Message: buildTextDeltaMessage(appearedMarker)}); err != nil {
		t.Fatalf("Publish(appeared marker) error = %v", err)
	}
	r17Wait(t, 5*time.Second, "appeared marker not observed", func() bool {
		return r17BacklogContains(appeared, appearedMarker)
	})
	before := r17ReviewSnapshotOf(appeared)
	gate.open()

	select {
	case err := <-recoveryDone:
		if err == nil {
			t.Fatal("recovery rebound/reset a stream that appeared while disk validation was in flight")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("recovery BidiAppend did not return after gate release")
	}
	r17ReviewAssertSnapshotUnchanged(t, "stream appearing during absent disk validation", before, r17ReviewSnapshotOf(appeared))
	if got := r17UserMessageCount(t, harness.reopenStore(), conversationID); got != 1 {
		t.Fatalf("user messages after rejected absent recovery = %d, want 1", got)
	}
	if got := int(harness.calls.Load()); got != 0 {
		t.Fatalf("provider starts after rejected absent recovery = %d, want 0", got)
	}
}

// TestR17RecoveryTerminalStreamStillRecovers 验证合法恢复在已有流已进入终态时仍按既有选择语义
// 在只读校验通过后才开始新代次并恢复启动；历史不重写、不追加第二份用户回合。
func TestR17RecoveryTerminalStreamStillRecovers(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-recovery-terminal-valid"
		conversationID = "conv-r17-recovery-terminal-valid"
	)
	var failOnce atomic.Bool
	failOnce.Store(true)
	harness.service.setRunPersistedTestHook(func() error {
		if failOnce.CompareAndSwap(true, false) {
			return errors.New("injected post-persist failure")
		}
		return nil
	})
	t.Cleanup(func() { harness.service.setRunPersistedTestHook(nil) })
	oldPayload := r17RecoveryRunPayload(t, conversationID, "run-old", "msg-old", "old question", agentv1.AgentMode_AGENT_MODE_AGENT)
	if err := r17Append(t, harness.service, requestID, 1, oldPayload, 10*time.Second); err == nil {
		t.Fatal("post-persist failure was acknowledged as success")
	}
	if err := harness.service.broker.Cancel(requestID, "terminalize idle failed stream before valid recovery"); err != nil {
		t.Fatalf("Cancel(old) error = %v", err)
	}
	stream := r17Stream(t, harness, requestID)
	beforeGeneration := currentStreamGeneration(stream)
	stream.mu.Lock()
	beforeStatus := stream.Status
	stream.mu.Unlock()
	if !isTerminalStreamStatus(beforeStatus) {
		t.Fatalf("stream status before recovery = %s, want terminal", beforeStatus)
	}

	if err := r17Append(t, harness.service, requestID, 1, oldPayload, 15*time.Second); err != nil {
		t.Fatalf("valid terminal-stream recovery BidiAppend() error = %v", err)
	}
	r17WaitNewTurn(t, harness, conversationID, 1, 1)
	r17WaitTerminal(t, harness, requestID)
	if got := currentStreamGeneration(stream); got <= beforeGeneration {
		t.Fatalf("terminal-stream recovery did not start a new generation: before=%d after=%d", beforeGeneration, got)
	}
	if got := r17UserMessageCount(t, harness.reopenStore(), conversationID); got != 1 {
		t.Fatalf("user messages after terminal-stream recovery = %d, want 1", got)
	}
	if got := int(harness.calls.Load()); got != 1 {
		t.Fatalf("provider starts after terminal-stream recovery = %d, want 1", got)
	}
}
