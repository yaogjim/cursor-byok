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
	"cursor/gen/aiserverv1"
	modeladapter "cursor/internal/backend/agent/model"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
)

// B2 隔离复现与 B3 回归：只使用临时目录、合成请求与本地替身，不接触真实会话或运行实例。
// B2 用例保留机制证据；B3 用例断言定向修复后的行为。

func newReproService(t *testing.T) (*Service, *ConversationFileStore) {
	t.Helper()
	store := NewConversationFileStore(t.TempDir())
	projector := NewHistoryProjector()
	// 回归用例会让 run 命令真正执行到 handler 下游；提供本地 compiler 与立即返回的
	// provider 替身，避免 nil 依赖，同时不触达真实网络或会话。
	gateway := &DefaultProviderGateway{router: providerGatewayTestRouter{
		stream: func(context.Context, modeladapter.StreamRequest, func(modeladapter.ModelEvent) error) error {
			return nil
		},
	}}
	service := newServiceWithDependencies(
		store, projector,
		NewPromptCompiler(projector, NewToolCatalog(), NewReminderInjector(), nil),
		gateway, NewStreamBroker(),
	)
	return service, store
}

func seedReproStream(t *testing.T, service *Service, requestID string, conversationID string) *ActiveStream {
	t.Helper()
	return seedReproStreamWithTurn(t, service, requestID, conversationID, 1)
}

func seedReproStreamWithTurn(t *testing.T, service *Service, requestID string, conversationID string, turnSeq int64) *ActiveStream {
	t.Helper()
	if _, err := service.store.CreateConversation(conversationID, agentv1.AgentMode_AGENT_MODE_AGENT, "", "", ""); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	stream, err := service.broker.OpenStream(requestID, conversationID, turnSeq, "default", "test", agentv1.AgentMode_AGENT_MODE_AGENT, "synthetic")
	if err != nil || stream == nil {
		t.Fatalf("open stream: %v", err)
	}
	conversation, err := service.store.LoadConversation(conversationID)
	if err != nil || conversation == nil {
		t.Fatalf("load conversation: %v", err)
	}
	if err := service.replaceCheckpointConversation(stream, conversation); err != nil {
		t.Fatalf("seed checkpoint: %v", err)
	}
	return stream
}

func waitSignal(t *testing.T, signal <-chan struct{}, timeout time.Duration, message string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(timeout):
		t.Fatal(message)
	}
}

func waitResult(t *testing.T, results <-chan error, timeout time.Duration, message string) error {
	t.Helper()
	select {
	case err := <-results:
		return err
	case <-time.After(timeout):
		t.Fatal(message)
		return nil
	}
}

// waitReproStreamsSettled 等待异步 provider 收尾完成，避免测试临时目录在
// 后台写入仍在进行时被清理。
func waitReproStreamsSettled(t *testing.T, service *Service, requestIDs ...string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		settled := true
		detail := ""
		for _, requestID := range requestIDs {
			stream, ok := service.broker.Get(requestID)
			if !ok || stream == nil {
				continue
			}
			stream.mu.Lock()
			status := stream.Status
			active := stream.ProviderActive
			stream.mu.Unlock()
			if !isTerminalStreamStatus(status) || active {
				settled = false
				detail += fmt.Sprintf("%s=%s/active=%v ", requestID, status, active)
			}
		}
		if settled {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("streams 未在限时内收敛: %s", detail)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type reproDispatch struct {
	name string
	done chan error
}

// TestReproSlowStoreBlocksBidiAppendCancelAndResult 验证假设 A 的机制：
// 持 stream.mu 的同步存储写入一旦变慢，其他 BidiAppend（metadata/结果/取消）
// 都停在 stream 查找或 actor 入口，直到存储释放。
func TestReproSlowStoreBlocksBidiAppendCancelAndResult(t *testing.T) {
	service, store := newReproService(t)
	stream := seedReproStream(t, service, "req-slow", "conv-slow")

	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	store.observe = func(event sessionStoreIOEvent) {
		if event.Stage == "write" && event.Category == "conversation_context" {
			once.Do(func() {
				close(entered)
				<-release
			})
		}
	}

	appendDone := make(chan error, 1)
	go func() {
		_, err := service.appendConversationEntries(stream, stream.ConversationID, []HistoryEntry{
			newMetadataEntry(1, stream.RequestID, "metadata", map[string]any{"kind": "metadata"}),
		})
		appendDone <- err
	}()
	waitSignal(t, entered, 2*time.Second, "慢存储未进入临界区")

	dispatches := []reproDispatch{
		{name: "metadata", done: make(chan error, 1)},
		{name: "exec_result", done: make(chan error, 1)},
		{name: "cancel", done: make(chan error, 1)},
	}
	started := make(chan struct{}, len(dispatches))
	intents := map[string]InboundIntent{
		"metadata":    {Kind: "metadata", RequestID: stream.RequestID, ConversationID: stream.ConversationID},
		"exec_result": {Kind: "exec_result", RequestID: stream.RequestID},
		"cancel":      {Kind: "cancel", RequestID: stream.RequestID, CancelReason: "repro"},
	}
	for _, dispatch := range dispatches {
		go func(done chan error, intent InboundIntent) {
			started <- struct{}{}
			done <- service.dispatchInboundIntent(intent)
		}(dispatch.done, intents[dispatch.name])
	}
	for range dispatches {
		<-started
	}
	blockedFor := 500 * time.Millisecond
	for _, dispatch := range dispatches {
		select {
		case err := <-dispatch.done:
			t.Fatalf("%s 在存储持锁期间完成，未复现阻塞: %v", dispatch.name, err)
		case <-time.After(blockedFor):
		}
	}

	close(release)
	if err := waitResult(t, appendDone, 5*time.Second, "存储写入未在释放后完成"); err != nil {
		t.Fatalf("append entries: %v", err)
	}
	for _, dispatch := range dispatches {
		// 释放后各请求应返回确定的成功或业务错误，而不是继续等待。
		_ = waitResult(t, dispatch.done, 5*time.Second, dispatch.name+" 未在存储释放后返回")
	}
}

// TestRegressionConcurrentRunsWithPrecreatedStreamsDoNotKillEachOther 验证 B3 修复后的回归约束：
// 同会话两个 stream 均预先创建时并发派发 run，占位 stream 不应被对方的取消逻辑杀掉；
// 两个 run 都能按各自 FIFO 入队执行，派发不再互相等待。
// 修复前：run handler 内互发取消，两个 actor 会卡在 cancelOtherConversationActors。
func TestRegressionConcurrentRunsWithPrecreatedStreamsDoNotKillEachOther(t *testing.T) {
	service, _ := newReproService(t)
	// 生产入口预创建占位流时使用 turnSeq=0；若预置为 1，run 的 streamForIntent
	// 会用 turnSeq=0 打开同一流并判定为换代，使先入队的标记命令成为旧代命令被丢弃。
	streamA := seedReproStreamWithTurn(t, service, "req-a", "conv-cross", 0)
	streamB := seedReproStreamWithTurn(t, service, "req-b", "conv-cross", 0)

	var orderMu sync.Mutex
	order := map[string][]streamCommandKind{}
	recordOrder := func(requestID string, kind streamCommandKind) {
		orderMu.Lock()
		order[requestID] = append(order[requestID], kind)
		orderMu.Unlock()
	}
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	fifoMarkerKind := streamCommandKind("test_fifo_marker")
	service.setActorCommandTestHook(func(_ *ActiveStream, command streamCommand) {
		requestID := strings.TrimSpace(command.Intent.RequestID)
		if requestID != "req-a" && requestID != "req-b" {
			return
		}
		recordOrder(requestID, command.Kind)
		if command.Kind == streamCommandRun {
			entered <- struct{}{}
			<-release
		}
	})
	t.Cleanup(func() { service.setActorCommandTestHook(nil) })

	mailboxA, _, err := service.ensureStreamActor(streamA)
	if err != nil {
		t.Fatalf("start actor A: %v", err)
	}
	mailboxB, _, err := service.ensureStreamActor(streamB)
	if err != nil {
		t.Fatalf("start actor B: %v", err)
	}
	// 各自先入队一条不影响 stream 状态的标记命令（带 result，避免触发 failStream），
	// run 必须排在其后并保持 FIFO。
	mailboxA <- streamCommandEnvelope{
		command:    streamCommand{Kind: fifoMarkerKind, Intent: InboundIntent{Kind: "metadata", RequestID: "req-a"}},
		generation: currentStreamGeneration(streamA),
		result:     make(chan error, 1),
	}
	mailboxB <- streamCommandEnvelope{
		command:    streamCommand{Kind: fifoMarkerKind, Intent: InboundIntent{Kind: "metadata", RequestID: "req-b"}},
		generation: currentStreamGeneration(streamB),
		result:     make(chan error, 1),
	}

	dispatchDone := make(chan error, 2)
	dispatch := func(intent InboundIntent) {
		dispatchDone <- service.dispatchInboundIntentWithTrace(nil, intent)
	}
	go dispatch(InboundIntent{
		Kind:           "run",
		RequestID:      "req-a",
		ConversationID: "conv-cross",
		ModelID:        "default",
		ModelName:      "test",
		Mode:           agentv1.AgentMode_AGENT_MODE_AGENT,
	})
	go dispatch(InboundIntent{
		Kind:           "run",
		RequestID:      "req-b",
		ConversationID: "conv-cross",
		ModelID:        "default",
		ModelName:      "test",
		Mode:           agentv1.AgentMode_AGENT_MODE_AGENT,
	})

	// 两个 run 都已被各自 actor 取到：占位 stream 未被对方取消。
	waitSignal(t, entered, 5*time.Second, "run A 未进入 actor")
	waitSignal(t, entered, 5*time.Second, "run B 未进入 actor")
	close(release)

	firstErr := waitResult(t, dispatchDone, 5*time.Second, "run A 派发未在限时内返回（疑似循环等待）")
	secondErr := waitResult(t, dispatchDone, 5*time.Second, "run B 派发未在限时内返回（疑似循环等待）")
	if firstErr != nil || secondErr != nil {
		t.Fatalf("并发 run 被互相取消或失败：errA=%v errB=%v", firstErr, secondErr)
	}
	waitReproStreamsSettled(t, service, "req-a", "req-b")

	orderMu.Lock()
	defer orderMu.Unlock()
	for _, requestID := range []string{"req-a", "req-b"} {
		got := order[requestID]
		if len(got) != 2 || got[0] != fifoMarkerKind || got[1] != streamCommandRun {
			t.Fatalf("%s 命令未按 FIFO 入队：%v", requestID, got)
		}
	}
}

// TestSequenceMissingNumberWaitsUntilDeadline 验证缺号请求不会绕过 sequence 门：
// 等待由调用方 ctx 截止时间释放，返回 DeadlineExceeded。
func TestSequenceMissingNumberWaitsUntilDeadline(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, disposition, err := tracker.Acquire(ctx, "req-missing", 2, appendSequenceIdentity{}); !errors.Is(err, context.DeadlineExceeded) || appendRejected(disposition) {
		t.Fatalf("missing number acquire = err %v disposition %v", err, disposition)
	}
	if elapsed := time.Since(started); elapsed < 100*time.Millisecond {
		t.Fatalf("缺号请求提前返回: %s", elapsed)
	}
}

// TestSequenceOutOfOrderReleaseUnblocks 验证前序释放后等待可正常推进，
// 且乱序到达不会在前序完成前获得执行权。
func TestSequenceOutOfOrderReleaseUnblocks(t *testing.T) {
	tracker := newAppendSequenceTracker()
	first, disposition, err := tracker.Acquire(context.Background(), "req-order", 1, appendSequenceIdentity{})
	if err != nil || appendRejected(disposition) {
		t.Fatalf("acquire 1: err=%v disposition=%v", err, disposition)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if _, _, err := tracker.Acquire(ctx, "req-order", 2, appendSequenceIdentity{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("seq 2 should wait for seq 1, got %v", err)
	}
	first.Release()
	second, disposition, err := tracker.Acquire(context.Background(), "req-order", 2, appendSequenceIdentity{})
	if err != nil || appendRejected(disposition) {
		t.Fatalf("acquire 2 after release: err=%v disposition=%v", err, disposition)
	}
	second.Release()
}

// TestSequenceDuplicateSemantics 固化“没有身份信息时”的兼容语义：
// seq=1 在前序完成后会被当成 request_id 复用的“新一代重启”重新处理；
// seq>1 的重复在前序完成后被识别为 stale，不会二次派发；前序未完成前重复只能等待。
// 携带完整身份（AppendSequenceIdentity）时，同序号同身份会先被识别为重复，
// 见 TestAppendSequenceIdentityDeduplicatesRetransmittedRun。
func TestSequenceDuplicateSemantics(t *testing.T) {
	tracker := newAppendSequenceTracker()

	first, disposition, err := tracker.Acquire(context.Background(), "req-dup", 1, appendSequenceIdentity{})
	if err != nil || appendRejected(disposition) {
		t.Fatalf("acquire 1: err=%v disposition=%v", err, disposition)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if _, _, err := tracker.Acquire(ctx, "req-dup", 1, appendSequenceIdentity{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("duplicate while processing should wait, got %v", err)
	}
	first.Release()

	restarted, disposition, err := tracker.Acquire(context.Background(), "req-dup", 1, appendSequenceIdentity{})
	if err != nil {
		t.Fatalf("seq 1 after completion = err %v", err)
	}
	if disposition != appendSequenceRestarted {
		t.Fatalf("seq 1 after completion = disposition %v, want restart semantics", disposition)
	}
	restarted.Release()

	second, disposition, err := tracker.Acquire(context.Background(), "req-dup", 2, appendSequenceIdentity{})
	if err != nil || appendRejected(disposition) {
		t.Fatalf("acquire 2: err=%v disposition=%v", err, disposition)
	}
	dupCtx, dupCancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer dupCancel()
	if _, _, err := tracker.Acquire(dupCtx, "req-dup", 2, appendSequenceIdentity{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("duplicate seq 2 while processing should wait, got %v", err)
	}
	second.Release()

	if _, disposition, err := tracker.Acquire(context.Background(), "req-dup", 2, appendSequenceIdentity{}); err != nil || disposition != appendSequenceStale {
		t.Fatalf("duplicate seq 2 after release = err %v disposition %v, want stale", err, disposition)
	}
}

// TestSequenceUnreleasedHolderBlocksLaterAppends 只验证 ticket 级机制：
// 前序 handler 未 Release 时，无截止时间的后续 append 会无界等待；释放后立即推进。
// 本用例没有真实 HTTP 取消链，不能单独证明“取消后仍持有 ticket”，
// 真实链路回归见 TestRegressionBidiAppendCancelReturnsAndQueuedCommandExecutesOnce。
func TestSequenceUnreleasedHolderBlocksLaterAppends(t *testing.T) {
	tracker := newAppendSequenceTracker()
	holder, disposition, err := tracker.Acquire(context.Background(), "req-cancel", 1, appendSequenceIdentity{})
	if err != nil || appendRejected(disposition) {
		t.Fatalf("acquire 1: err=%v disposition=%v", err, disposition)
	}
	result := make(chan error, 1)
	go func() {
		next, _, err := tracker.Acquire(context.Background(), "req-cancel", 2, appendSequenceIdentity{})
		if err == nil {
			next.Release()
		}
		result <- err
	}()
	select {
	case err := <-result:
		t.Fatalf("后续 append 在前序持有时提前返回: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	holder.Release()
	if err := waitResult(t, result, 2*time.Second, "前序释放后后续 append 仍未推进"); err != nil {
		t.Fatalf("acquire 2 after release: %v", err)
	}
}

// TestRegressionBidiAppendCancelReturnsAndQueuedCommandExecutesOnce 验证 B3 修复后的回归约束：
// 请求 ctx 在 actor 等待期间取消时，BidiAppend 有界返回 canceled 并释放 sequence ticket；
// 已入队命令不被丢弃，仍按 FIFO 恰好执行一次；seq=2 在 ticket 释放后推进。
func TestRegressionBidiAppendCancelReturnsAndQueuedCommandExecutesOnce(t *testing.T) {
	service, store := newReproService(t)
	stream := seedReproStream(t, service, "req-cancel-chain", "conv-cancel-chain")

	var dequeued atomic.Int32
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	var once sync.Once
	service.setActorCommandTestHook(func(_ *ActiveStream, command streamCommand) {
		if command.Kind != streamCommandMetadata {
			return
		}
		dequeued.Add(1)
		entered <- struct{}{}
		once.Do(func() { <-release })
	})
	t.Cleanup(func() { service.setActorCommandTestHook(nil) })
	if _, _, err := service.ensureStreamActor(stream); err != nil {
		t.Fatalf("start actor: %v", err)
	}

	payload, err := proto.Marshal(&agentv1.AgentClientMessage{
		Message: &agentv1.AgentClientMessage_ClientHeartbeat{ClientHeartbeat: &agentv1.ClientHeartbeat{}},
	})
	if err != nil {
		t.Fatalf("marshal heartbeat payload: %v", err)
	}
	appendRequest := func(seqno int64) *connect.Request[aiserverv1.BidiAppendRequest] {
		return connect.NewRequest(&aiserverv1.BidiAppendRequest{
			RequestId:   &aiserverv1.BidiRequestId{RequestId: "req-cancel-chain"},
			AppendSeqno: seqno,
			DataBinary:  payload,
		})
	}

	firstCtx, firstCancel := context.WithCancel(context.Background())
	firstDone := make(chan error, 1)
	go func() {
		_, err := service.BidiAppend(firstCtx, appendRequest(1))
		firstDone <- err
	}()
	waitSignal(t, entered, 2*time.Second, "actor 未取到第一个 metadata 命令")

	// 请求 ctx 取消：handler 立即有界返回，而不是等命令执行完。
	firstCancel()
	firstErr := waitResult(t, firstDone, 2*time.Second, "取消后 BidiAppend 未在有界时间内返回")
	if firstErr == nil {
		t.Fatalf("取消后 BidiAppend 返回成功")
	}
	if code := connect.CodeOf(firstErr); code != connect.CodeCanceled {
		t.Fatalf("取消后 BidiAppend 错误码 = %v, want canceled: %v", code, firstErr)
	}
	if got := dequeued.Load(); got != 1 {
		t.Fatalf("第一条命令出队次数 = %d, want 1（已入队且未被丢弃）", got)
	}
	conversation, err := store.LoadConversation("conv-cancel-chain")
	if err != nil || conversation == nil {
		t.Fatalf("load conversation: %v", err)
	}
	if entries := metadataEntriesOfType(conversation.Entries, "metadata"); len(entries) != 0 {
		t.Fatalf("取消返回时已入队命令已执行，无法证明“先返回后执行”: %d", len(entries))
	}

	// ticket 已释放，seq=2 可以推进并排在第一条命令之后。
	secondCtx, secondCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer secondCancel()
	secondDone := make(chan error, 1)
	go func() {
		_, err := service.BidiAppend(secondCtx, appendRequest(2))
		secondDone <- err
	}()
	select {
	case err := <-secondDone:
		t.Fatalf("seq=2 在第一条命令执行前提前返回: %v", err)
	case <-time.After(300 * time.Millisecond):
	}

	close(release)
	if err := waitResult(t, secondDone, 5*time.Second, "seq=1 ticket 释放后 seq=2 仍未推进"); err != nil {
		t.Fatalf("seq=2 after cancel: %v", err)
	}
	// 两条已入队 metadata 命令各执行一次，落盘条目应为 2。
	deadline := time.Now().Add(5 * time.Second)
	for {
		conversation, err = store.LoadConversation("conv-cancel-chain")
		if err == nil && conversation != nil && len(metadataEntriesOfType(conversation.Entries, "metadata")) == 2 {
			break
		}
		if time.Now().After(deadline) {
			entryCount := 0
			if conversation != nil {
				entryCount = len(conversation.Entries)
			}
			t.Fatalf("已入队命令未恰好执行一次：entries=%d err=%v dequeued=%d", entryCount, err, dequeued.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := dequeued.Load(); got != 2 {
		t.Fatalf("metadata 命令出队次数 = %d, want 2", got)
	}
}

// TestPostStreamCommandWaitContextCancelBeforeEnqueueDoesNotPost 验证入队前取消：
// 命令不会进入 mailbox，也不会被执行。
func TestPostStreamCommandWaitContextCancelBeforeEnqueueDoesNotPost(t *testing.T) {
	service, _ := newReproService(t)
	stream := seedReproStream(t, service, "req-pre", "conv-pre")
	var executed atomic.Int32
	service.setActorCommandTestHook(func(_ *ActiveStream, _ streamCommand) {
		executed.Add(1)
	})
	t.Cleanup(func() { service.setActorCommandTestHook(nil) })
	mailbox, _, err := service.ensureStreamActor(stream)
	if err != nil {
		t.Fatalf("start actor: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = service.postStreamCommandWaitContext(ctx, stream, streamCommand{
		Kind:   streamCommandMetadata,
		Intent: InboundIntent{Kind: "metadata", RequestID: "req-pre"},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("入队前取消返回值 = %v, want context.Canceled", err)
	}
	time.Sleep(100 * time.Millisecond)
	if len(mailbox) != 0 {
		t.Fatalf("入队前取消仍投递了命令：mailbox=%d", len(mailbox))
	}
	if got := executed.Load(); got != 0 {
		t.Fatalf("入队前取消仍执行了命令：%d", got)
	}
}

// TestRegressionRunDispatchCancelWaitHonorsRequestContext 验证 B3 补充约束：
// 旧 actor 被慢命令占住时，run 派发前的同步取消等待必须监听请求 ctx；
// 请求取消后 BidiAppend 有界返回并释放 ticket，已入队的 cancel 不丢失并继续执行。
func TestRegressionRunDispatchCancelWaitHonorsRequestContext(t *testing.T) {
	service, store := newReproService(t)
	streamOld := seedReproStream(t, service, "req-old-ctx", "conv-old-ctx")

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	service.setActorCommandTestHook(func(_ *ActiveStream, command streamCommand) {
		if command.Kind != streamCommandMetadata || strings.TrimSpace(command.Intent.RequestID) != "req-old-ctx" {
			return
		}
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
	})
	t.Cleanup(func() { service.setActorCommandTestHook(nil) })

	mailboxOld, _, err := service.ensureStreamActor(streamOld)
	if err != nil {
		t.Fatalf("start old actor: %v", err)
	}
	// 旧 stream 处于在途 provider 阶段，才会被新 run 的取消逻辑选中。
	service.setTurnPhase(streamOld, TurnPhaseProviderRunning)
	// 旧 actor 被一条 metadata 占住（模拟慢处理），后续 cancel 只能排队。
	if err := service.postStreamCommandAsync(streamOld, streamCommand{
		Kind: streamCommandMetadata,
		Intent: InboundIntent{
			Kind:           "metadata",
			RequestID:      "req-old-ctx",
			ConversationID: "conv-old-ctx",
		},
	}); err != nil {
		t.Fatalf("post blocking metadata: %v", err)
	}
	waitSignal(t, entered, 2*time.Second, "旧 actor 未被慢命令占住")

	payload, err := proto.Marshal(&agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_RunRequest{
		RunRequest: &agentv1.AgentRunRequest{
			ConversationId: stringPtr("conv-old-ctx"),
			RequestedModel: &agentv1.RequestedModel{ModelId: "byok-test-model"},
			Action: &agentv1.ConversationAction{Action: &agentv1.ConversationAction_UserMessageAction{
				UserMessageAction: &agentv1.UserMessageAction{UserMessage: &agentv1.UserMessage{
					Text: "synthetic", MessageId: "synthetic-message",
				}},
			}},
		},
	}})
	if err != nil {
		t.Fatalf("marshal run payload: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := service.BidiAppend(ctx, connect.NewRequest(&aiserverv1.BidiAppendRequest{
			RequestId:   &aiserverv1.BidiRequestId{RequestId: "req-new-ctx"},
			AppendSeqno: 0,
			DataBinary:  payload,
		}))
		done <- err
	}()

	// 等 cancel 命令进入旧 actor mailbox，确认 BidiAppend 停在同步取消等待。
	queueDeadline := time.Now().Add(5 * time.Second)
	for len(mailboxOld) == 0 {
		if time.Now().After(queueDeadline) {
			t.Fatal("cancel 命令未进入旧 actor mailbox")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	err = waitResult(t, done, 2*time.Second, "取消后 BidiAppend 仍被旧 actor 卡住")
	if connect.CodeOf(err) != connect.CodeCanceled {
		t.Fatalf("取消后 BidiAppend 错误码 = %v, want canceled: %v", connect.CodeOf(err), err)
	}

	// cancel 未丢失：放行旧 actor 后，旧 stream 取消且取消条目落盘。
	close(release)
	cancelDeadline := time.Now().Add(5 * time.Second)
	for {
		terminal := false
		if stream, ok := service.broker.Get("req-old-ctx"); ok && stream != nil {
			stream.mu.Lock()
			terminal = isTerminalStreamStatus(stream.Status)
			stream.mu.Unlock()
		}
		persisted := false
		if conversation, err := store.LoadConversation("conv-old-ctx"); err == nil && conversation != nil {
			for _, entry := range metadataEntriesOfType(conversation.Entries, "control") {
				if strings.TrimSpace(entry.RequestID) == "req-old-ctx" {
					persisted = true
				}
			}
		}
		if terminal && persisted {
			break
		}
		if time.Now().After(cancelDeadline) {
			t.Fatalf("已入队 cancel 未执行：terminal=%v persisted=%v", terminal, persisted)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestRegressionOldStreamCancellationPersistsBeforeRunExecutes 验证取消落盘顺序与 FIFO：
// 新 run 命令在 actor 中开始执行时，同会话旧 stream 已取消且取消条目已持久化；
// 新 run 之前的已入队命令仍先执行，run 不插队。
func TestRegressionOldStreamCancellationPersistsBeforeRunExecutes(t *testing.T) {
	service, store := newReproService(t)
	seedReproStream(t, service, "req-old", "conv-order")
	// 旧 stream 处于在途 provider 阶段，才会被新 run 的取消逻辑选中。
	if oldStream, ok := service.broker.Get("req-old"); ok && oldStream != nil {
		service.setTurnPhase(oldStream, TurnPhaseProviderRunning)
	}
	streamNew, err := service.broker.OpenStream(
		"req-new", "conv-order", 1, "default", "test", agentv1.AgentMode_AGENT_MODE_AGENT, "synthetic",
	)
	if err != nil || streamNew == nil {
		t.Fatalf("open new stream: %v", err)
	}
	conversation, err := store.LoadConversation("conv-order")
	if err != nil || conversation == nil {
		t.Fatalf("load conversation: %v", err)
	}
	if err := service.replaceCheckpointConversation(streamNew, conversation); err != nil {
		t.Fatalf("seed new checkpoint: %v", err)
	}

	type observation struct {
		oldTerminal     bool
		cancelPersisted bool
	}
	observed := make(chan observation, 1)
	metadataEntered := make(chan struct{}, 1)
	metadataRelease := make(chan struct{})
	var orderMu sync.Mutex
	var order []streamCommandKind
	service.setActorCommandTestHook(func(_ *ActiveStream, command streamCommand) {
		if strings.TrimSpace(command.Intent.RequestID) != "req-new" {
			return
		}
		orderMu.Lock()
		order = append(order, command.Kind)
		orderMu.Unlock()
		if command.Kind == streamCommandMetadata {
			metadataEntered <- struct{}{}
			<-metadataRelease
			return
		}
		if command.Kind != streamCommandRun {
			return
		}
		oldTerminal := false
		if oldStream, ok := service.broker.Get("req-old"); ok && oldStream != nil {
			oldStream.mu.Lock()
			oldTerminal = isTerminalStreamStatus(oldStream.Status)
			oldStream.mu.Unlock()
		}
		cancelPersisted := false
		if conversation, err := store.LoadConversation("conv-order"); err == nil && conversation != nil {
			for _, entry := range metadataEntriesOfType(conversation.Entries, "control") {
				if strings.TrimSpace(entry.RequestID) != "req-old" {
					continue
				}
				var payload metadataPayload
				if json.Unmarshal(entry.Payload, &payload) != nil {
					continue
				}
				if status, ok := payload.Value["status"].(string); ok && status == "canceled" {
					cancelPersisted = true
				}
			}
		}
		observed <- observation{oldTerminal: oldTerminal, cancelPersisted: cancelPersisted}
	})
	t.Cleanup(func() { service.setActorCommandTestHook(nil) })

	if _, _, err := service.ensureStreamActor(streamNew); err != nil {
		t.Fatalf("start new actor: %v", err)
	}
	// 先在 run 之前入队一条 metadata 并让它占住 actor，run 只能排在它后面。
	if err := service.postStreamCommandAsync(streamNew, streamCommand{
		Kind: streamCommandMetadata,
		Intent: InboundIntent{
			Kind:           "metadata",
			RequestID:      "req-new",
			ConversationID: "conv-order",
		},
	}); err != nil {
		t.Fatalf("post leading metadata: %v", err)
	}
	waitSignal(t, metadataEntered, 5*time.Second, "前置 metadata 未先于 run 出队")

	done := make(chan error, 1)
	go func() {
		done <- service.dispatchInboundIntent(InboundIntent{
			Kind:           "run",
			RequestID:      "req-new",
			ConversationID: "conv-order",
			ModelID:        "default",
			ModelName:      "test",
			Mode:           agentv1.AgentMode_AGENT_MODE_AGENT,
		})
	}()

	// 等旧 stream 取消完成：这既证明取消先于 run 入队/执行，也通过 stream.mu
	// 建立与 OpenStream 写入的同步，避免测试自身制造无锁读竞争。
	cancelDeadline := time.Now().Add(5 * time.Second)
	for {
		canceled := false
		if oldStream, ok := service.broker.Get("req-old"); ok && oldStream != nil {
			oldStream.mu.Lock()
			canceled = isTerminalStreamStatus(oldStream.Status)
			oldStream.mu.Unlock()
		}
		if canceled {
			break
		}
		if time.Now().After(cancelDeadline) {
			t.Fatal("旧 stream 未在限时内取消")
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(metadataRelease)

	select {
	case obs := <-observed:
		if !obs.oldTerminal || !obs.cancelPersisted {
			t.Fatalf("新 run 执行时旧 stream 取消未闭合：terminal=%v persisted=%v", obs.oldTerminal, obs.cancelPersisted)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("新 run 未在限时内执行到 actor")
	}
	_ = waitResult(t, done, 5*time.Second, "新 run 派发未在限时内返回")
	waitReproStreamsSettled(t, service, "req-old", "req-new")

	orderMu.Lock()
	gotOrder := append([]streamCommandKind(nil), order...)
	orderMu.Unlock()
	if len(gotOrder) < 2 || gotOrder[0] != streamCommandMetadata || gotOrder[1] != streamCommandRun {
		t.Fatalf("新 run 命令未保持 FIFO：%v", gotOrder)
	}
}
