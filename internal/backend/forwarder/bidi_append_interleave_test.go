package forwarder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/gen/agentv1"
	runtimecore "cursor/internal/backend/agent/core"
	modeladapter "cursor/internal/backend/agent/model"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/prototext"
)

// 本文件是 R17 后续范围（r17-followup-repro）的可控交错测试：
//
//  1. 旧 run 命令在 actor 出队后、首次代次比较前换代 → 必须在执行钩子之前被拒绝；
//  2. 命令已通过入口检查（provider 令牌 / exec 选中待处理项 / metadata 快照 / 定时器校验）后换代
//     → 旧命令不得向新轮写入历史、状态或事件、也不得再启动模型；
//  3. 取消 handler 的真实文件存储写入分支（store 非空，新建存储实例读回磁盘）。
//
// 全部用实例级通道暂停/放行，不用固定休眠推断顺序；超时只用于报告卡死。
// 仅使用临时 HOME/USERPROFILE/history 与本地 provider 替身。
//
// 判定约定（对应计划“检查点”）：
//   - 每个用例在注释里写明命中的分支；
//   - 用例失败即表示该窗口当前被复现（修前反例），不得把“未复现”写成已证实。

// r17Gate 是实例级的一次性暂停点：首次到达者登记并阻塞到 open；后续到达者直接通过。
type r17Gate struct {
	entered     chan struct{}
	release     chan struct{}
	hits        atomic.Int32
	releaseOnce sync.Once
}

func newR17Gate(t *testing.T) *r17Gate {
	t.Helper()
	gate := &r17Gate{entered: make(chan struct{}), release: make(chan struct{})}
	// 清理时无条件放行，避免失败用例遗留被阻塞的 actor/provider goroutine。
	t.Cleanup(gate.open)
	return gate
}

func (g *r17Gate) arrive() {
	if g.hits.Add(1) != 1 {
		return
	}
	close(g.entered)
	<-g.release
}

func (g *r17Gate) open() {
	g.releaseOnce.Do(func() { close(g.release) })
}

func (g *r17Gate) waitEntered(t *testing.T, message string) {
	t.Helper()
	waitSignal(t, g.entered, 5*time.Second, message)
}

// r17StageGate 在命名处理阶段暂停首个到达的命令。
func r17StageGate(t *testing.T, harness *r17Harness, stage string) *r17Gate {
	t.Helper()
	gate := newR17Gate(t)
	harness.service.setCommandStageTestHook(func(got string, _ *ActiveStream) {
		if got == stage {
			gate.arrive()
		}
	})
	t.Cleanup(func() { harness.service.setCommandStageTestHook(nil) })
	return gate
}

// r17DequeueGate 在 actor 出队、首次代次比较之前暂停首个满足 match 的命令。
func r17DequeueGate(t *testing.T, harness *r17Harness, match func(streamCommand) bool) *r17Gate {
	t.Helper()
	gate := newR17Gate(t)
	harness.service.setActorDequeueTestHook(func(_ *ActiveStream, command streamCommand) {
		if match(command) {
			gate.arrive()
		}
	})
	t.Cleanup(func() { harness.service.setActorDequeueTestHook(nil) })
	return gate
}

func r17Stream(t *testing.T, harness *r17Harness, requestID string) *ActiveStream {
	t.Helper()
	stream, ok := harness.service.broker.Get(requestID)
	if !ok || stream == nil {
		t.Fatalf("stream %q missing", requestID)
	}
	return stream
}

// r17ForceNewGeneration 通过 OpenStream 强制同一流换代（先补齐轮次再递增轮次），返回新代号。
func r17ForceNewGeneration(t *testing.T, harness *r17Harness, stream *ActiveStream, conversationID string) uint64 {
	t.Helper()
	before := currentStreamGeneration(stream)
	stream.mu.Lock()
	turnSeq := stream.TurnSeq
	stream.mu.Unlock()
	if turnSeq <= 0 {
		turnSeq = 1
		if _, err := harness.service.broker.OpenStream(stream.RequestID, conversationID, turnSeq, "model", "model-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "forced turn 1"); err != nil {
			t.Fatalf("OpenStream(forced turn 1) error = %v", err)
		}
	}
	if _, err := harness.service.broker.OpenStream(stream.RequestID, conversationID, turnSeq+1, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "forced next turn"); err != nil {
		t.Fatalf("OpenStream(forced next turn) error = %v", err)
	}
	after := currentStreamGeneration(stream)
	if after <= before {
		t.Fatalf("forced generation %d -> %d did not advance", before, after)
	}
	return after
}

func r17WaitGenerationAbove(t *testing.T, stream *ActiveStream, generation uint64) {
	t.Helper()
	r17Wait(t, 10*time.Second, "stream generation did not advance", func() bool {
		return currentStreamGeneration(stream) > generation
	})
}

// r17BlockedFirstTurn 启动第一轮并让其 provider 阻塞到上下文取消，
// 此时流处于进行中、检查点已初始化，是“旧轮仍在处理”的标准夹具。
// 第二次及之后的 provider 调用返回 new-reply。partial 非空时第一轮先发出该文本增量。
func r17BlockedFirstTurn(t *testing.T, harness *r17Harness, requestID string, conversationID string, partial string) *ActiveStream {
	t.Helper()
	started := make(chan struct{})
	var startedOnce sync.Once
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if call != 1 {
			return r17SuccessReply("new-reply")(call, ctx, req, sink)
		}
		if partial != "" {
			if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: partial}); err != nil {
				return err
			}
		}
		startedOnce.Do(func() { close(started) })
		<-ctx.Done()
		return ctx.Err()
	})
	payload := runPayload(t, conversationID, "run-"+requestID+"-1", "msg-"+requestID+"-1", "first question")
	if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("first BidiAppend() error = %v", err)
	}
	waitSignal(t, started, 5*time.Second, "first provider did not start")
	stream := r17Stream(t, harness, requestID)
	if partial != "" {
		r17Wait(t, 10*time.Second, "partial output was not accumulated", func() bool {
			stream.mu.Lock()
			defer stream.mu.Unlock()
			return strings.Contains(stream.ProviderAccumulatedText, partial)
		})
	}
	return stream
}

// r17StartSecondTurn 以真实 BidiAppend 投递“同 request_id、不同首包”的新轮，异步返回结果。
func r17StartSecondTurn(t *testing.T, harness *r17Harness, requestID string, conversationID string) <-chan error {
	t.Helper()
	payload := runPayload(t, conversationID, "run-"+requestID+"-2", "msg-"+requestID+"-2", "second question")
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, payload))
		done <- err
	}()
	return done
}

func r17LoadConversation(t *testing.T, harness *r17Harness, conversationID string) *ConversationFile {
	t.Helper()
	conversation, err := harness.reopenStore().LoadConversation(conversationID)
	if err != nil || conversation == nil {
		t.Fatalf("reopened LoadConversation(%q) = %v, %v", conversationID, conversation, err)
	}
	return conversation
}

func r17EntryPayloadContains(conversation *ConversationFile, kind string, needle string) int {
	count := 0
	for _, entry := range conversation.Entries {
		if entry.Kind == kind && strings.Contains(string(entry.Payload), needle) {
			count++
		}
	}
	return count
}

func r17BacklogContains(stream *ActiveStream, needle string) bool {
	stream.mu.Lock()
	events := append([]StreamEvent(nil), stream.Backlog...)
	stream.mu.Unlock()
	for _, event := range events {
		if event.Message != nil && strings.Contains(prototext.Format(event.Message), needle) {
			return true
		}
	}
	return false
}

func r17WaitAppendOK(t *testing.T, done <-chan error, message string) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: error = %v", message, err)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("%s: timed out", message)
	}
}

// ---------------------------------------------------------------------------
// 一、旧 run 命令出队即被拒绝
// ---------------------------------------------------------------------------

// TestR17DequeuedOldRunIsRejectedBeforeExecutionHook 命中分支：actor 出队后第一处代次比较
// （supersededCommandResult）。旧 run 绑定旧代后被强制换代，必须：
//   - 不进入 actorCommandTestHook（该钩子位于两次比较之后，等价于“进入执行路径”）；
//   - 返回 errStreamCommandSuperseded；
//   - 历史与模型调用均为零；
//   - 同序号重传一次后再重复发送，恰有一轮历史和一次模型启动。
func TestR17DequeuedOldRunIsRejectedBeforeExecutionHook(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-dequeue-run"
		conversationID = "conv-r17-dequeue-run"
	)
	var executedRuns atomic.Int32
	harness.service.setActorCommandTestHook(func(_ *ActiveStream, command streamCommand) {
		if command.Kind == streamCommandRun {
			executedRuns.Add(1)
		}
	})
	t.Cleanup(func() { harness.service.setActorCommandTestHook(nil) })
	gate := r17DequeueGate(t, harness, func(command streamCommand) bool { return command.Kind == streamCommandRun })

	// 低层直接验证返回值身份：BidiAppend 会把错误包装成 connect 错误。
	payload := runPayload(t, conversationID, "run-r17-dq", "msg-r17-dq", "question")
	settled := make(chan error, 2)
	settleCalls := atomic.Int32{}
	intent := InboundIntent{
		Kind:           "run",
		RequestID:      requestID,
		ConversationID: conversationID,
		UserMessage:    &agentv1.UserMessage{Text: "question", MessageId: "msg-r17-dq"},
		ModelID:        "append-idempotent-model",
		Mode:           agentv1.AgentMode_AGENT_MODE_AGENT,
	}
	dispatchDone := make(chan error, 1)
	go func() {
		dispatchDone <- harness.service.dispatchInboundIntentWithSettle(nil, intent, func(err error) {
			settleCalls.Add(1)
			settled <- err
		})
	}()
	gate.waitEntered(t, "old run did not reach dequeue hook")
	stream := r17Stream(t, harness, requestID)
	r17ForceNewGeneration(t, harness, stream, conversationID)
	gate.open()

	select {
	case err := <-dispatchDone:
		if !errors.Is(err, errStreamCommandSuperseded) {
			t.Fatalf("dispatch error = %v, want errStreamCommandSuperseded", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("superseded run dispatch hung")
	}
	select {
	case err := <-settled:
		if !errors.Is(err, errStreamCommandSuperseded) {
			t.Fatalf("settle error = %v, want errStreamCommandSuperseded", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("settle was not invoked")
	}
	if got := settleCalls.Load(); got != 1 {
		t.Fatalf("settle calls = %d, want exactly 1", got)
	}
	if got := executedRuns.Load(); got != 0 {
		t.Fatalf("superseded run reached the execution hook %d times, want 0", got)
	}
	if got := int(harness.calls.Load()); got != 0 {
		t.Fatalf("model calls = %d, want 0", got)
	}
	if got := r17UserMessageCount(t, harness.store, conversationID); got != 0 {
		t.Fatalf("user messages = %d, want 0 (superseded run must not write history)", got)
	}

	// 真实 BidiAppend：同序号重传一次，再重复发送一次。
	if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("retransmitted BidiAppend() error = %v", err)
	}
	r17WaitNewTurn(t, harness, conversationID, 1, 1)
	r17WaitTerminal(t, harness, requestID)
	if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("repeated BidiAppend() error = %v", err)
	}
	if got := int(harness.calls.Load()); got != 1 {
		t.Fatalf("model starts after retransmit+repeat = %d, want 1", got)
	}
	if got := r17UserMessageCount(t, harness.reopenStore(), conversationID); got != 1 {
		t.Fatalf("user messages after retransmit+repeat = %d, want 1", got)
	}
}

// TestR17BidiAppendDequeuedOldRunReportsErrorAndRetryRunsOnce 命中分支：同上，但经真实 BidiAppend。
// 额外覆盖“调用方取消后账本只结算一次”：请求 ctx 在旧 run 仍被挡在出队处时取消，
// handler 立即以取消返回；命令的真实终态（被拒绝）之后才由 settle 回写账本，
// 序号随后可由同载荷重传执行恰好一次，账本最终无遗留持有者。
func TestR17BidiAppendDequeuedOldRunReportsErrorAndRetryRunsOnce(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-dequeue-cancel"
		conversationID = "conv-r17-dequeue-cancel"
	)
	gate := r17DequeueGate(t, harness, func(command streamCommand) bool { return command.Kind == streamCommandRun })
	payload := runPayload(t, conversationID, "run-r17-dc", "msg-r17-dc", "question")

	ctx, cancel := context.WithCancel(context.Background())
	firstDone := make(chan error, 1)
	go func() {
		_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, payload))
		firstDone <- err
	}()
	gate.waitEntered(t, "old run did not reach dequeue hook")
	stream := r17Stream(t, harness, requestID)
	cancel()
	select {
	case err := <-firstDone:
		if err == nil || connect.CodeOf(err) != connect.CodeCanceled {
			t.Fatalf("caller-canceled BidiAppend error = %v, want CodeCanceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("caller-canceled BidiAppend did not return")
	}
	// 命令仍持有序号执行权：账本不得因调用方取消被提前结算。
	if !r17AppendProcessing(harness, requestID) {
		t.Fatal("ledger released the sequence before the queued command settled")
	}

	r17ForceNewGeneration(t, harness, stream, conversationID)
	gate.open()
	r17Wait(t, 10*time.Second, "ledger was not settled after the superseded command finished", func() bool {
		return !r17AppendProcessing(harness, requestID)
	})
	if got := int(harness.calls.Load()); got != 0 {
		t.Fatalf("model calls after superseded run = %d, want 0", got)
	}
	if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("retransmitted BidiAppend() error = %v", err)
	}
	r17WaitNewTurn(t, harness, conversationID, 1, 1)
	r17WaitTerminal(t, harness, requestID)
	if r17AppendProcessing(harness, requestID) {
		t.Fatal("ledger still holds the sequence after retry completed")
	}
	if got := int(harness.calls.Load()); got != 1 {
		t.Fatalf("model starts = %d, want 1", got)
	}
}

func r17AppendProcessing(harness *r17Harness, requestID string) bool {
	tracker := harness.service.appendSeq
	tracker.mu.Lock()
	state := tracker.states[requestID]
	tracker.mu.Unlock()
	if state == nil {
		return false
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.processing
}

// TestR17DequeuedOldNonRunCommandsReturnSilently 命中分支：actor 出队后第一处代次比较，
// 非 run 命令走 supersededCommandResult → nil（静默），不进入执行钩子，也不改变新轮状态。
func TestR17DequeuedOldNonRunCommandsReturnSilently(t *testing.T) {
	cases := []struct {
		name    string
		kind    streamCommandKind
		command streamCommand
	}{
		{"cancel", streamCommandCancel, streamCommand{Kind: streamCommandCancel,
			Intent: InboundIntent{Kind: "cancel", CancelReason: "old cancel"}}},
		{"metadata", streamCommandMetadata, streamCommand{Kind: streamCommandMetadata,
			Intent: InboundIntent{Kind: "metadata", HasExplicitMode: true, Mode: agentv1.AgentMode_AGENT_MODE_PLAN}}},
		{"exec_result", streamCommandExecResult, streamCommand{Kind: streamCommandExecResult,
			Intent: InboundIntent{Kind: "exec_result", ExecClientMessage: &agentv1.ExecClientMessage{Id: 7, ExecId: "exec-unknown-old"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			harness := newR17Harness(t)
			requestID := "req-r17-dequeue-" + tc.name
			conversationID := "conv-r17-dequeue-" + tc.name
			stream, err := harness.service.broker.OpenStream(requestID, conversationID, 1, "model", "model-name",
				agentv1.AgentMode_AGENT_MODE_AGENT, "first turn")
			if err != nil || stream == nil {
				t.Fatalf("OpenStream() error = %v", err)
			}
			var executed atomic.Int32
			harness.service.setActorCommandTestHook(func(_ *ActiveStream, command streamCommand) {
				if command.Kind == tc.kind {
					executed.Add(1)
				}
			})
			t.Cleanup(func() { harness.service.setActorCommandTestHook(nil) })
			gate := r17DequeueGate(t, harness, func(command streamCommand) bool { return command.Kind == tc.kind })

			command := tc.command
			command.Intent.RequestID = requestID
			command.Intent.ConversationID = conversationID
			done := make(chan error, 1)
			go func() { done <- harness.service.postStreamCommandWait(stream, command) }()
			gate.waitEntered(t, "old command did not reach dequeue hook")
			generation := r17ForceNewGeneration(t, harness, stream, conversationID)
			stream.mu.Lock()
			modeBefore := stream.Mode
			statusBefore := stream.Status
			stream.mu.Unlock()
			gate.open()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("superseded %s command error = %v, want silent nil", tc.name, err)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("superseded %s command hung", tc.name)
			}
			if got := executed.Load(); got != 0 {
				t.Fatalf("superseded %s reached execution hook %d times", tc.name, got)
			}
			stream.mu.Lock()
			defer stream.mu.Unlock()
			if stream.Generation != generation || stream.Mode != modeBefore || stream.Status != statusBefore {
				t.Fatalf("superseded %s mutated stream: generation=%d mode=%s status=%s", tc.name,
					stream.Generation, stream.Mode, stream.Status)
			}
		})
	}
}

// TestR17SequenceGateBlocksDifferentFirstPacketWhileOldRunInFlight 是“序号门阻塞”对照：
// 旧 run 命令仍在 actor 中执行（持有序号执行权）时，同 request_id 不同首包的 seq=1 必须等待前序收口，
// 因此换代不会发生在旧 run 执行期间——这与上面“强制换代”的用例是不同路径。
// 负向观察使用有界窗口：只会漏判（序号门失效时可能恰好未命中窗口），不会误报。
func TestR17SequenceGateBlocksDifferentFirstPacketWhileOldRunInFlight(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-seq-gate"
		conversationID = "conv-r17-seq-gate"
	)
	// 第一轮 provider 一直阻塞到被换代取消：旧 provider 的收尾因此一定发生在 OpenStream 之后，
	// 两者之间存在 happens-before，不会把与本用例无关的收尾/换代并发读写带进来。
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if call == 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		return r17SuccessReply("new-reply")(call, ctx, req, sink)
	})
	gate := newR17Gate(t)
	harness.service.setActorCommandTestHook(func(_ *ActiveStream, command streamCommand) {
		if command.Kind == streamCommandRun {
			gate.arrive()
		}
	})
	t.Cleanup(func() { harness.service.setActorCommandTestHook(nil) })

	payload1 := runPayload(t, conversationID, "run-r17-sg-1", "msg-r17-sg-1", "first question")
	firstDone := make(chan error, 1)
	go func() {
		_, err := harness.service.BidiAppend(context.Background(), appendRequestFor(requestID, 1, payload1))
		firstDone <- err
	}()
	gate.waitEntered(t, "first run did not reach the actor execution hook")
	stream := r17Stream(t, harness, requestID)
	baseGeneration := currentStreamGeneration(stream)

	secondDone := r17StartSecondTurn(t, harness, requestID, conversationID)
	select {
	case err := <-secondDone:
		t.Fatalf("different first packet bypassed the sequence gate while the old run was in flight: err=%v", err)
	case <-time.After(250 * time.Millisecond):
	}
	if got := currentStreamGeneration(stream); got != baseGeneration {
		t.Fatalf("generation advanced to %d while the old run held the sequence gate (base %d)", got, baseGeneration)
	}
	gate.open()
	r17WaitAppendOK(t, firstDone, "first run")
	r17WaitAppendOK(t, secondDone, "second run after gate release")
	r17WaitTerminal(t, harness, requestID)
	if got := currentStreamGeneration(stream); got <= baseGeneration {
		t.Fatalf("second turn did not start a new generation after the gate released (%d <= %d)", got, baseGeneration)
	}
}

// TestR17PersistedRunWithPostPersistFailureOnlyRecovers 命中分支：序号账本 recoverable。
// 用户回合已落盘但随后失败，重传只能复用已落盘数据恢复，从新建存储实例读回恰有一个用户回合。
func TestR17PersistedRunWithPostPersistFailureOnlyRecovers(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-recover"
		conversationID = "conv-r17-recover"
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
	payload := runPayload(t, conversationID, "run-r17-rec", "msg-r17-rec", "question")
	if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err == nil {
		t.Fatal("post-persist failure was acknowledged as success")
	}
	if got := r17UserMessageCount(t, harness.reopenStore(), conversationID); got != 1 {
		t.Fatalf("persisted user messages = %d, want 1", got)
	}
	if got := int(harness.calls.Load()); got != 0 {
		t.Fatalf("model calls before recovery = %d, want 0", got)
	}
	if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("recovery BidiAppend() error = %v", err)
	}
	r17WaitNewTurn(t, harness, conversationID, 1, 1)
	r17WaitTerminal(t, harness, requestID)
	if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("repeat after recovery error = %v", err)
	}
	if got := r17UserMessageCount(t, harness.reopenStore(), conversationID); got != 1 {
		t.Fatalf("user messages after recovery = %d, want 1", got)
	}
	if got := int(harness.calls.Load()); got != 1 {
		t.Fatalf("model starts after recovery = %d, want 1", got)
	}
}

// ---------------------------------------------------------------------------
// 二、已通过入口检查的旧命令：处理中换代
// ---------------------------------------------------------------------------

// TestR17InterleaveProviderEventAfterTokenCheckDoesNotPublishIntoNewGeneration
// 命中分支：handleProviderEvent 通过 providerTokenMatches 之后（commandStageProviderTokenPassed）。
// 旧 provider 事件此刻尚未应用；新轮经真实不同首包 BidiAppend 换代后放行，
// 旧文本不得出现在新代的事件流或持久化历史里，且模型只启动两次（每轮一次）。
func TestR17InterleaveProviderEventAfterTokenCheckDoesNotPublishIntoNewGeneration(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-il-provider"
		conversationID = "conv-r17-il-provider"
		stale          = "STALE-OLD-PROVIDER-TEXT"
	)
	gate := r17StageGate(t, harness, commandStageProviderTokenPassed)
	stream := r17BlockedFirstTurnPublishing(t, harness, requestID, conversationID, stale)
	gate.waitEntered(t, "provider event did not reach the token-passed stage")
	baseGeneration := currentStreamGeneration(stream)

	secondDone := r17StartSecondTurn(t, harness, requestID, conversationID)
	r17WaitGenerationAbove(t, stream, baseGeneration)
	gate.open()
	r17WaitAppendOK(t, secondDone, "second turn BidiAppend")
	r17WaitNewTurn(t, harness, conversationID, 2, 2)
	r17WaitTerminal(t, harness, requestID)

	if r17BacklogContains(stream, stale) {
		t.Fatal("old provider text passed the token check, then was published into the new generation")
	}
	for _, text := range r17AssistantTexts(t, harness.reopenStore(), conversationID) {
		if strings.Contains(text, stale) {
			t.Fatalf("old provider text was persisted into history: %q", text)
		}
	}
	if got := int(harness.calls.Load()); got != 2 {
		t.Fatalf("model starts = %d, want 2", got)
	}
}

// r17BlockedFirstTurnPublishing 与 r17BlockedFirstTurn 相同，但文本由 sink 同步投递，
// 因此阶段钩子会在 provider 事件被 actor 处理时暂停；不等待文本被累计（尚未应用）。
func r17BlockedFirstTurnPublishing(t *testing.T, harness *r17Harness, requestID string, conversationID string, text string) *ActiveStream {
	t.Helper()
	started := make(chan struct{})
	var startedOnce sync.Once
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if call != 1 {
			return r17SuccessReply("new-reply")(call, ctx, req, sink)
		}
		startedOnce.Do(func() { close(started) })
		// sink 返回错误（例如旧代被取消）时直接退出；该错误不是断言对象。
		_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: text})
		<-ctx.Done()
		return ctx.Err()
	})
	payload := runPayload(t, conversationID, "run-"+requestID+"-1", "msg-"+requestID+"-1", "first question")
	if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("first BidiAppend() error = %v", err)
	}
	waitSignal(t, started, 5*time.Second, "first provider did not start")
	return r17Stream(t, harness, requestID)
}

// TestR17InterleaveExecResultAfterPendingSelectedDoesNotWriteIntoNewGeneration
// 命中分支：handleExecResult 选中当前代待处理 exec 之后（commandStageExecPendingSelected）。
// 随后新轮换代；旧命令放行后不得把旧轮工具结果写入历史/事件，也不得消耗新轮状态。
func TestR17InterleaveExecResultAfterPendingSelectedDoesNotWriteIntoNewGeneration(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-il-exec"
		conversationID = "conv-r17-il-exec"
		oldToolCallID  = "call-r17-old-read"
	)
	stream := r17BlockedFirstTurn(t, harness, requestID, conversationID, "")
	stream.mu.Lock()
	registerPendingExecLocked(stream, runtimecore.PendingExec{
		ExecID:     "exec-r17-old-read",
		MessageID:  41,
		ExecKind:   "read",
		ToolCallID: oldToolCallID,
		ArgsJSON:   []byte(`{"path":"/tmp/r17-old-read.txt"}`),
	})
	stream.mu.Unlock()
	gate := r17StageGate(t, harness, commandStageExecPendingSelected)
	baseGeneration := currentStreamGeneration(stream)

	execDone := make(chan error, 1)
	go func() {
		execDone <- harness.service.dispatchInboundIntent(InboundIntent{
			Kind:           "exec_result",
			RequestID:      requestID,
			ConversationID: conversationID,
			ExecClientMessage: &agentv1.ExecClientMessage{
				Id:     41,
				ExecId: "exec-r17-old-read",
				Message: &agentv1.ExecClientMessage_ReadResult{ReadResult: &agentv1.ReadResult{
					Result: &agentv1.ReadResult_Success{Success: &agentv1.ReadSuccess{
						Path:       "/tmp/r17-old-read.txt",
						TotalLines: 1,
						FileSize:   5,
						Output:     &agentv1.ReadSuccess_Content{Content: "STALE"},
					}},
				}},
			},
		})
	}()
	gate.waitEntered(t, "exec result did not reach the pending-selected stage")

	secondDone := r17StartSecondTurn(t, harness, requestID, conversationID)
	r17WaitGenerationAbove(t, stream, baseGeneration)
	gate.open()
	select {
	case <-execDone:
	case <-time.After(10 * time.Second):
		t.Fatal("old exec result did not return after release")
	}
	r17WaitAppendOK(t, secondDone, "second turn BidiAppend")
	r17WaitNewTurn(t, harness, conversationID, 2, 2)
	r17WaitTerminal(t, harness, requestID)

	conversation := r17LoadConversation(t, harness, conversationID)
	if got := r17EntryPayloadContains(conversation, "tool_result", oldToolCallID); got != 0 {
		t.Fatalf("old exec result wrote %d tool_result entries after the generation changed, want 0", got)
	}
	if r17BacklogContains(stream, oldToolCallID) {
		t.Fatalf("old exec result published tool_call completion %q into the new generation", oldToolCallID)
	}
	if got := int(harness.calls.Load()); got != 2 {
		t.Fatalf("model starts = %d, want 2", got)
	}
}

// TestR17InterleaveMetadataAfterSnapshotDoesNotMutateNewGeneration
// 命中分支：handleMetadataIntent 已按旧轮快照构造条目之后（commandStageMetadataSnapshotRead）。
// 旧命令携带显式模式 PLAN；新轮是默认 AGENT。放行后新轮模式、会话模式与历史不得出现 PLAN。
func TestR17InterleaveMetadataAfterSnapshotDoesNotMutateNewGeneration(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-il-meta"
		conversationID = "conv-r17-il-meta"
	)
	stream := r17BlockedFirstTurn(t, harness, requestID, conversationID, "")
	gate := r17StageGate(t, harness, commandStageMetadataSnapshotRead)
	baseGeneration := currentStreamGeneration(stream)

	metaDone := make(chan error, 1)
	go func() {
		metaDone <- harness.service.dispatchInboundIntent(InboundIntent{
			Kind:            "metadata",
			RequestID:       requestID,
			ConversationID:  conversationID,
			HasExplicitMode: true,
			Mode:            agentv1.AgentMode_AGENT_MODE_PLAN,
			ModeSource:      ModeSource("r17-test"),
		})
	}()
	gate.waitEntered(t, "metadata did not reach the snapshot-read stage")

	secondDone := r17StartSecondTurn(t, harness, requestID, conversationID)
	r17WaitGenerationAbove(t, stream, baseGeneration)
	gate.open()
	select {
	case <-metaDone:
	case <-time.After(10 * time.Second):
		t.Fatal("old metadata did not return after release")
	}
	r17WaitAppendOK(t, secondDone, "second turn BidiAppend")
	r17WaitNewTurn(t, harness, conversationID, 2, 2)
	r17WaitTerminal(t, harness, requestID)

	stream.mu.Lock()
	mode := stream.Mode
	stream.mu.Unlock()
	if mode != agentv1.AgentMode_AGENT_MODE_AGENT {
		t.Fatalf("stream mode = %s, want AGENT (old metadata overwrote the new turn)", mode)
	}
	conversation := r17LoadConversation(t, harness, conversationID)
	if conversation.Mode == "plan" {
		t.Fatalf("persisted conversation mode = %q, old metadata leaked", conversation.Mode)
	}
	planEntries := 0
	for _, entry := range conversation.Entries {
		if entry.Kind == "metadata" && r17MetadataValue(entry, "mode", "mode") == "plan" {
			planEntries++
		}
	}
	if planEntries != 0 {
		t.Fatalf("old metadata wrote %d plan mode entries after the generation changed", planEntries)
	}
}

// TestR17InterleaveTimerAfterValidationDoesNotStartModelInNewGeneration
// 命中分支：handleTimerEvent 通过令牌校验并清除令牌之后（commandStageTimerValidated）。
// 新代随后（由真实首包换代）进入“等待恢复”状态；旧定时器放行后不得替新轮启动模型，
// 模型启动总数只能是每轮各一次。
func TestR17InterleaveTimerAfterValidationDoesNotStartModelInNewGeneration(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-il-timer"
		conversationID = "conv-r17-il-timer"
	)
	stream := r17BlockedFirstTurn(t, harness, requestID, conversationID, "")
	// 第一轮 provider 已在运行；此后新增的每次模型启动都必须携带新轮用户文本，
	// 否则它是旧定时器在新轮用户消息落盘之前替新代启动的（调用总数相同也能识别）。
	var promptMu sync.Mutex
	var laterCallsMissingNewUserText []int
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if !strings.Contains(fmt.Sprintf("%+v", req.Messages), "second question") {
			promptMu.Lock()
			laterCallsMissingNewUserText = append(laterCallsMissingNewUserText, call)
			promptMu.Unlock()
		}
		return r17SuccessReply("new-reply")(call, ctx, req, sink)
	})
	gate := r17StageGate(t, harness, commandStageTimerValidated)
	baseGeneration := currentStreamGeneration(stream)

	key := providerTimerKey(streamTimerProviderResume, "")
	stream.mu.Lock()
	stream.NextTimerToken++
	token := stream.NextTimerToken
	stream.TimerTokens[key] = token
	stream.mu.Unlock()
	if err := harness.service.postStreamCommandAsync(stream, streamCommand{
		Kind:  streamCommandTimerFired,
		Timer: &streamTimerEvent{Key: key, Kind: streamTimerProviderResume, Token: token},
	}); err != nil {
		t.Fatalf("post timer command error = %v", err)
	}
	gate.waitEntered(t, "timer did not reach the validated stage")

	secondDone := r17StartSecondTurn(t, harness, requestID, conversationID)
	r17WaitGenerationAbove(t, stream, baseGeneration)
	// 模拟新轮合法地登记了一次“工具结果后恢复”：新代自己的状态，不属于旧定时器。
	stream.mu.Lock()
	stream.PendingProviderAction = providerActionResume
	stream.mu.Unlock()
	gate.open()
	r17WaitAppendOK(t, secondDone, "second turn BidiAppend")
	r17WaitNewTurn(t, harness, conversationID, 2, 2)
	r17WaitTerminal(t, harness, requestID)

	if got := int(harness.calls.Load()); got != 2 {
		t.Fatalf("model starts = %d, want 2 (old timer must not start a model in the new generation)", got)
	}
	promptMu.Lock()
	missing := append([]int(nil), laterCallsMissingNewUserText...)
	promptMu.Unlock()
	if len(missing) != 0 {
		t.Fatalf("model calls %v started without the new turn's user message: the old timer drove the new generation", missing)
	}
}

// TestR17InterleaveOpenStreamInjectionControlSequenceGate 是“序号门会阻塞”的对照：
// 在旧 run 执行期间，同序号门禁止真实不同首包交错，因此该窗口只能通过 OpenStream 精确注入。
// 本用例确认注入换代后旧 run 的结果仍遵守出队拒绝/入口拒绝语义，且不产生新轮历史。
func TestR17InterleaveOpenStreamInjectionControlSequenceGate(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-il-inject"
		conversationID = "conv-r17-il-inject"
	)
	gate := newR17Gate(t)
	harness.service.setActorCommandTestHook(func(_ *ActiveStream, command streamCommand) {
		if command.Kind == streamCommandRun {
			gate.arrive()
		}
	})
	t.Cleanup(func() { harness.service.setActorCommandTestHook(nil) })
	payload := runPayload(t, conversationID, "run-r17-inject", "msg-r17-inject", "question")
	done := make(chan error, 1)
	go func() {
		_, err := harness.service.BidiAppend(context.Background(), appendRequestFor(requestID, 1, payload))
		done <- err
	}()
	gate.waitEntered(t, "run did not reach the actor execution hook")
	stream := r17Stream(t, harness, requestID)
	r17ForceNewGeneration(t, harness, stream, conversationID)
	gate.open()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("run superseded by injected OpenStream was acknowledged as success")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run superseded by injected OpenStream hung")
	}
	if got := int(harness.calls.Load()); got != 0 {
		t.Fatalf("model calls = %d, want 0", got)
	}
	if got := r17UserMessageCount(t, harness.reopenStore(), conversationID); got != 0 {
		t.Fatalf("user messages = %d, want 0", got)
	}
}

// ---------------------------------------------------------------------------
// 三、真实取消写入（真实会话 + 真实检查点 + 新建存储实例读回）
// ---------------------------------------------------------------------------

// r17MetadataValue 解码 metadata 条目（持久化时为缩进 JSON），返回 type 匹配时 value[field] 的字符串形式。
func r17MetadataValue(entry HistoryEntry, eventType string, field string) string {
	var payload struct {
		Type  string         `json:"type"`
		Value map[string]any `json:"value"`
	}
	if err := json.Unmarshal(entry.Payload, &payload); err != nil || payload.Type != eventType {
		return ""
	}
	value, _ := payload.Value[field].(string)
	return value
}

func r17CancelEntryCounts(conversation *ConversationFile) (interrupted int, canceled int) {
	for _, entry := range conversation.Entries {
		if strings.HasPrefix(entry.IdempotencyKey, "provider-interrupted-output:") {
			interrupted++
		}
		if entry.Kind == "metadata" && r17MetadataValue(entry, "control", "status") == "canceled" {
			canceled++
		}
	}
	return interrupted, canceled
}

// TestR17RealStoreCancelPersistsInterruptedOutputAndControlAtCurrentGeneration
// 命中分支：handleCancelIntent 同代次 → appendConversationEntriesAtGeneration 真实 AppendEntries。
// store 非空；取消快照钩子计数证明确实走过快照后路径，新建存储实例从磁盘读回
// 一条中断输出与一条 control/canceled。这是下一个用例的正向对照。
func TestR17RealStoreCancelPersistsInterruptedOutputAndControlAtCurrentGeneration(t *testing.T) {
	harness := newR17Harness(t)
	if harness.service.store == nil {
		t.Fatal("harness must use a real file store")
	}
	const (
		requestID      = "req-r17-real-cancel"
		conversationID = "conv-r17-real-cancel"
		partial        = "REAL-PARTIAL-OUTPUT"
	)
	stream := r17BlockedFirstTurn(t, harness, requestID, conversationID, partial)
	var snapshots atomic.Int32
	harness.service.setCancelAfterSnapshotTestHook(func(*ActiveStream) { snapshots.Add(1) })
	t.Cleanup(func() { harness.service.setCancelAfterSnapshotTestHook(nil) })

	if err := harness.service.postStreamCommandWait(stream, streamCommand{
		Kind:   streamCommandCancel,
		Intent: InboundIntent{Kind: "cancel", RequestID: requestID, ConversationID: conversationID, CancelReason: "user aborted"},
	}); err != nil {
		t.Fatalf("cancel command error = %v", err)
	}
	if got := snapshots.Load(); got != 1 {
		t.Fatalf("cancel handler post-snapshot path hits = %d, want 1", got)
	}
	conversation := r17LoadConversation(t, harness, conversationID)
	interrupted, canceled := r17CancelEntryCounts(conversation)
	if interrupted != 1 || canceled != 1 {
		t.Fatalf("persisted cancel entries = (interrupted %d, canceled %d), want (1, 1)", interrupted, canceled)
	}
	if got := r17EntryPayloadContains(conversation, "assistant_text", partial); got != 1 {
		t.Fatalf("persisted interrupted partial text entries = %d, want 1", got)
	}
}

// TestR17RealStoreStaleCancelWritesNothingAfterGenerationChange
// 命中分支：同上，但换代发生在取消快照之后、真实写盘之前，写入应被 appendConversationEntriesAtGeneration
// 在持流锁的代次比较处拒绝（applied=false），磁盘上不得出现旧轮中断输出或取消控制条目。
// 与正向用例配对，证明“store 非空”确实走到了拒绝分支，而不是因为 store=nil 而短路。
func TestR17RealStoreStaleCancelWritesNothingAfterGenerationChange(t *testing.T) {
	harness := newR17Harness(t)
	if harness.service.store == nil {
		t.Fatal("harness must use a real file store")
	}
	const (
		requestID      = "req-r17-real-stale-cancel"
		conversationID = "conv-r17-real-stale-cancel"
		partial        = "STALE-PARTIAL-OUTPUT"
	)
	stream := r17BlockedFirstTurn(t, harness, requestID, conversationID, partial)
	gate := newR17Gate(t)
	harness.service.setCancelAfterSnapshotTestHook(func(*ActiveStream) { gate.arrive() })
	t.Cleanup(func() { harness.service.setCancelAfterSnapshotTestHook(nil) })
	baseGeneration := currentStreamGeneration(stream)

	cancelDone := make(chan error, 1)
	go func() {
		cancelDone <- harness.service.postStreamCommandWait(stream, streamCommand{
			Kind:   streamCommandCancel,
			Intent: InboundIntent{Kind: "cancel", RequestID: requestID, ConversationID: conversationID, CancelReason: "old cancel"},
		})
	}()
	gate.waitEntered(t, "cancel handler did not reach the post-snapshot hook")

	secondDone := r17StartSecondTurn(t, harness, requestID, conversationID)
	r17WaitGenerationAbove(t, stream, baseGeneration)
	gate.open()
	select {
	case err := <-cancelDone:
		if err != nil {
			t.Fatalf("stale cancel command error = %v, want silent nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("stale cancel command hung")
	}
	r17WaitAppendOK(t, secondDone, "second turn BidiAppend")
	r17WaitNewTurn(t, harness, conversationID, 2, 2)
	r17WaitTerminal(t, harness, requestID)

	conversation := r17LoadConversation(t, harness, conversationID)
	interrupted, canceled := r17CancelEntryCounts(conversation)
	if interrupted != 0 || canceled != 0 {
		t.Fatalf("stale cancel persisted entries after generation change = (interrupted %d, canceled %d), want (0, 0)", interrupted, canceled)
	}
	if got := r17EntryPayloadContains(conversation, "assistant_text", partial); got != 0 {
		t.Fatalf("stale cancel persisted old partial text %d times", got)
	}
	var texts []string
	for _, entry := range conversation.Entries {
		if entry.Kind != "assistant_text" {
			continue
		}
		var payload assistantTextPayload
		if err := json.Unmarshal(entry.Payload, &payload); err == nil {
			texts = append(texts, payload.Text)
		}
	}
	if strings.Join(texts, "|") != "new-reply" {
		t.Fatalf("assistant texts = %#v, want only new-reply", texts)
	}
}

// TestR17InterleaveExecControlAfterPendingSelectedDoesNotTouchNewGeneration
// 命中分支：handleExecControl 选中当前代待处理 exec 之后（commandStageExecControlPendingSelected）。
// 旧代 throw 在换代后放行：不得完成旧项、不得向新代写入 tool_result 或发布完成事件。
// 注意：下游写入原语本身也会拒绝旧命令，因此该用例对本次新增的入口闸门是“覆盖补证”，不是修前红灯。
func TestR17InterleaveExecControlAfterPendingSelectedDoesNotTouchNewGeneration(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-il-ctl"
		conversationID = "conv-r17-il-ctl"
		oldToolCallID  = "call-r17-old-ctl"
	)
	stream := r17BlockedFirstTurn(t, harness, requestID, conversationID, "")
	stream.mu.Lock()
	registerPendingExecLocked(stream, runtimecore.PendingExec{
		ExecID: "exec-r17-old-ctl", MessageID: 43, ExecKind: "read", ToolCallID: oldToolCallID,
		ArgsJSON: []byte(`{"path":"/tmp/r17-old-ctl.txt"}`),
	})
	stream.mu.Unlock()
	gate := r17StageGate(t, harness, commandStageExecControlPendingSelected)
	baseGeneration := currentStreamGeneration(stream)

	done := make(chan error, 1)
	go func() {
		done <- harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "exec_control", RequestID: requestID, ConversationID: conversationID,
			ExecClientControlMessage: &agentv1.ExecClientControlMessage{Message: &agentv1.ExecClientControlMessage_Throw{
				Throw: &agentv1.ExecClientThrow{Id: 43, Error: "STALE-THROW"},
			}},
		})
	}()
	gate.waitEntered(t, "exec control did not reach the pending-selected stage")
	secondDone := r17StartSecondTurn(t, harness, requestID, conversationID)
	r17WaitGenerationAbove(t, stream, baseGeneration)
	gate.open()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("old exec control did not return after release")
	}
	r17WaitAppendOK(t, secondDone, "second turn BidiAppend")
	r17WaitNewTurn(t, harness, conversationID, 2, 2)
	r17WaitTerminal(t, harness, requestID)

	conversation := r17LoadConversation(t, harness, conversationID)
	if got := r17EntryPayloadContains(conversation, "tool_result", oldToolCallID); got != 0 {
		t.Fatalf("old exec control wrote %d tool_result entries after the generation changed, want 0", got)
	}
	if got := r17EntryPayloadContains(conversation, "tool_control", "STALE-THROW"); got != 0 {
		t.Fatalf("old exec control wrote %d tool_control entries after the generation changed, want 0", got)
	}
	if r17BacklogContains(stream, oldToolCallID) {
		t.Fatalf("old exec control published tool_call completion %q into the new generation", oldToolCallID)
	}
	if got := int(harness.calls.Load()); got != 2 {
		t.Fatalf("model starts = %d, want 2", got)
	}
}
