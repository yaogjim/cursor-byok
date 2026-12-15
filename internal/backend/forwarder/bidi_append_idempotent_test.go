package forwarder

import (
	"context"
	"errors"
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

// 本文件覆盖 R02：同一 request_id 复用 append_seqno=1 时的 run 幂等判定。
// 所有用例只使用临时 HOME、临时 history 目录、合成 BidiAppend 载荷和本地 provider 替身，
// 不读取真实会话、不访问真实上游，也不依赖真实 Cursor 客户端。
//
// 判定契约（与实现一致的验收口径）：
//   - 只有 seq=1 的普通用户 run（稳定 user message ID）生成身份：
//     request_id + conversation_id + 稳定 message_id + 确定性摘要；
//   - 命中当前代次已完整收口身份 => 重复，只 ack，不 OpenStream、不取消其他请求、不落盘、不重置 next；
//   - 命中已落盘但落盘后失败的身份 => 只复用已落盘数据恢复，不重写历史；
//   - 身份不同且 seq=1 => 合法重启，允许重开代次（同 ID 新 turn、编辑回退都走这条）；
//   - 未落盘的失败重传 => 允许重试；
//   - 预热、工具/控制回执等不参与身份去重，保持按序号推进。

type appendIdempotentHarness struct {
	service  *Service
	store    *ConversationFileStore
	provider *atomic.Int32
}

// newAppendIdempotentHarness 构造隔离服务：provider 替身先发一次文本增量，
// 再发 turn_finished 完成标记，保证 run 能正常收口。
func newAppendIdempotentHarness(t *testing.T) *appendIdempotentHarness {
	t.Helper()
	// 隔离 HOME：避免读取真实用户目录下的规则/配置影响存储路径判定。
	t.Setenv("HOME", t.TempDir())

	harness := &appendIdempotentHarness{provider: new(atomic.Int32)}
	gateway := &DefaultProviderGateway{router: providerGatewayTestRouter{
		stream: func(_ context.Context, _ modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
			harness.provider.Add(1)
			if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "ok"}); err != nil {
				return err
			}
			return sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, FinishReason: "stop"})
		},
	}}
	store := NewConversationFileStore(t.TempDir())
	projector := NewHistoryProjector()
	service := newServiceWithDependencies(
		store, projector,
		NewPromptCompiler(projector, NewToolCatalog(), NewReminderInjector(), nil),
		gateway, NewStreamBroker(),
	)
	harness.service = service
	harness.store = store
	t.Cleanup(func() {
		// 清理阶段只要求没有在飞 provider 写入，避免临时目录在后台写入时被删除；
		// 预热 stream 不会进入终态，因此这里不要求 terminal。
		waitForAppendIdempotentProviderIdle(t, service, "req-append-idempotent")
	})
	return harness
}

// runPayload 生成一条普通用户 run：run_id、user message_id、正文都固定，
// 只有可变的正文/会话由调用方覆盖。
func runPayload(t *testing.T, conversationID string, runID string, messageID string, text string) []byte {
	t.Helper()
	payload, err := proto.Marshal(&agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_RunRequest{
		RunRequest: &agentv1.AgentRunRequest{
			ConversationId: stringPtr(conversationID),
			RunId:          stringPtr(runID),
			RequestedModel: &agentv1.RequestedModel{ModelId: "append-idempotent-model"},
			Action: &agentv1.ConversationAction{Action: &agentv1.ConversationAction_UserMessageAction{
				UserMessageAction: &agentv1.UserMessageAction{
					UserMessage: &agentv1.UserMessage{Text: text, MessageId: messageID},
				},
			}},
		},
	}})
	if err != nil {
		t.Fatalf("marshal run payload: %v", err)
	}
	return payload
}

func heartbeatPayload(t *testing.T) []byte {
	t.Helper()
	payload, err := proto.Marshal(&agentv1.AgentClientMessage{
		Message: &agentv1.AgentClientMessage_ClientHeartbeat{ClientHeartbeat: &agentv1.ClientHeartbeat{}},
	})
	if err != nil {
		t.Fatalf("marshal heartbeat payload: %v", err)
	}
	return payload
}

func appendRequestFor(requestID string, seqno int64, payload []byte) *connect.Request[aiserverv1.BidiAppendRequest] {
	return connect.NewRequest(&aiserverv1.BidiAppendRequest{
		RequestId:   &aiserverv1.BidiRequestId{RequestId: requestID},
		AppendSeqno: seqno,
		DataBinary:  payload,
	})
}

// appendWithTimeout 以显式截止时间执行一次 BidiAppend，超时即判定为“序号被卡住”。
func appendWithTimeout(t *testing.T, service *Service, requestID string, seqno int64, payload []byte, timeout time.Duration) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	started := time.Now()
	_, err := service.BidiAppend(ctx, appendRequestFor(requestID, seqno, payload))
	if err != nil && connect.CodeOf(err) == connect.CodeCanceled && time.Since(started) >= timeout {
		t.Fatalf("append seqno=%d 在 %s 内未推进（序号被重复误判卡住）: %v", seqno, timeout, err)
	}
	return err
}

func countEntriesOfKind(conversation *ConversationFile, kind string) int {
	if conversation == nil {
		return 0
	}
	count := 0
	for _, entry := range conversation.Entries {
		if strings.TrimSpace(entry.Kind) == kind {
			count++
		}
	}
	return count
}

func loadConversationForAppendTest(t *testing.T, store *ConversationFileStore, conversationID string) *ConversationFile {
	t.Helper()
	conversation, err := store.LoadConversation(conversationID)
	if err != nil {
		t.Fatalf("load conversation: %v", err)
	}
	if conversation == nil {
		t.Fatal("conversation 未创建")
	}
	return conversation
}

func waitForAppendIdempotentStreams(t *testing.T, service *Service, requestID string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		stream, ok := service.broker.Get(requestID)
		if !ok || stream == nil {
			return
		}
		stream.mu.Lock()
		status, active := stream.Status, stream.ProviderActive
		stream.mu.Unlock()
		if isTerminalStreamStatus(status) && !active {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("stream 未在限时内收敛: status=%s provider_active=%v", status, active)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitForAppendIdempotentProviderIdle 只等待 provider 不再在飞，用于清理阶段。
func waitForAppendIdempotentProviderIdle(t *testing.T, service *Service, requestID string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		stream, ok := service.broker.Get(requestID)
		if !ok || stream == nil {
			return
		}
		stream.mu.Lock()
		active := stream.ProviderActive
		stream.mu.Unlock()
		if !active {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("provider 未在限时内停止，临时目录可能被后台写入")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestBidiAppendDuplicateInFlightRunAckedWithoutRestart 复现 R02 基线：
// 同一 request_id 的普通 run 已入队执行、但响应丢失（请求 ctx 取消）后，
// 客户端用 append_seqno=1 重传同一载荷。修复前该重传被当成“新一代重启”再次派发/落盘，
// 并把 next 重置为 1，导致后续 seq 卡住；修复后只 ack，不重复落盘、不重置 next。
// 顺序断言：1（run）→ 2 → 重复 1 → 3。
func TestBidiAppendDuplicateInFlightRunAckedWithoutRestart(t *testing.T) {
	harness := newAppendIdempotentHarness(t)
	const (
		requestID      = "req-append-idempotent"
		conversationID = "conv-append-idempotent"
	)
	payload := runPayload(t, conversationID, "run-append-idempotent", "msg-append-idempotent", "同一普通用户 run")

	// 让 run 命令在落盘前停住，模拟“已入队但 handler 响应丢失”的真实窗口。
	entered := make(chan struct{}, 1)
	releaseActor := make(chan struct{})
	var once sync.Once
	harness.service.setActorCommandTestHook(func(_ *ActiveStream, command streamCommand) {
		if command.Kind != streamCommandRun {
			return
		}
		once.Do(func() { entered <- struct{}{} })
		<-releaseActor
	})
	t.Cleanup(func() { harness.service.setActorCommandTestHook(nil) })

	firstCtx, firstCancel := context.WithCancel(context.Background())
	firstDone := make(chan error, 1)
	go func() {
		_, err := harness.service.BidiAppend(firstCtx, appendRequestFor(requestID, 1, payload))
		firstDone <- err
	}()
	waitSignal(t, entered, 5*time.Second, "run 命令未进入 actor")

	// 请求 ctx 取消：handler 有界返回 canceled，但已入队命令仍由 actor 继续执行。
	firstCancel()
	firstErr := waitResult(t, firstDone, 5*time.Second, "取消后 BidiAppend 未在有界时间内返回")
	if connect.CodeOf(firstErr) != connect.CodeCanceled {
		t.Fatalf("首条 run 取消后错误码 = %v, want canceled: %v", connect.CodeOf(firstErr), firstErr)
	}

	// 释放 actor：run 真正落盘并提交身份。
	close(releaseActor)
	deadline := time.Now().Add(10 * time.Second)
	for {
		conversation, err := harness.store.LoadConversation(conversationID)
		if err == nil && conversation != nil && countEntriesOfKind(conversation, "user_message") == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run 未在限时内落盘用户消息")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// seq=2：不同载荷，必须按正常顺序推进。
	if err := appendWithTimeout(t, harness.service, requestID, 2, heartbeatPayload(t), 10*time.Second); err != nil {
		t.Fatalf("seq=2 被拒绝: %v", err)
	}

	// 重复 seq=1：完全相同的载荷，只能被识别为重复并 ack。
	if err := appendWithTimeout(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("重复 seq=1 未被 ack: %v", err)
	}

	// seq=3：重复消息不得重置 next，否则这里会等待缺失的 seq=2 直到超时。
	if err := appendWithTimeout(t, harness.service, requestID, 3, heartbeatPayload(t), 5*time.Second); err != nil {
		t.Fatalf("重复 seq=1 之后 seq=3 无法推进（next 被重置）: %v", err)
	}
	waitForAppendIdempotentStreams(t, harness.service, requestID)

	if got := harness.provider.Load(); got != 1 {
		t.Fatalf("provider 调用次数 = %d, want 1（重复 run 不得再次拉起模型）", got)
	}
	conversation := loadConversationForAppendTest(t, harness.store, conversationID)
	if userMessages := countEntriesOfKind(conversation, "user_message"); userMessages != 1 {
		t.Fatalf("已落盘 user_message = %d, want 1（重复 run 不得重复落盘）", userMessages)
	}
}

// TestBidiAppendPrewarmKeepsSequenceOnlySemantics 记录“摘要收窄”之后的契约：
// 预热不属于“seq=1 普通 run + 稳定 user message ID”，因此不再参与身份去重。
// 幂等收窄只给普通用户 run 提供“同载荷重传只 ack”的保护；
// 预热重复只重新准备一次 stream：不得拉起 provider、不得写用户消息、不得卡住后续序号。
func TestBidiAppendPrewarmKeepsSequenceOnlySemantics(t *testing.T) {
	harness := newAppendIdempotentHarness(t)
	const (
		requestID      = "req-append-idempotent"
		conversationID = "conv-append-prewarm"
	)
	payload, err := proto.Marshal(&agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_PrewarmRequest{
		PrewarmRequest: &agentv1.PrewarmRequest{
			ConversationId: stringPtr(conversationID),
			AgentSessionId: stringPtr("session-append-prewarm"),
			RequestedModel: &agentv1.RequestedModel{ModelId: "append-idempotent-model"},
		},
	}})
	if err != nil {
		t.Fatalf("marshal prewarm payload: %v", err)
	}

	if err := appendWithTimeout(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("prewarm seq=1 被拒绝: %v", err)
	}
	before := loadConversationForAppendTest(t, harness.store, conversationID)

	// 重复预热：不再走身份去重，但也不得拉起模型、不得写用户消息。
	if err := appendWithTimeout(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("重复 prewarm seq=1 被拒绝: %v", err)
	}
	after := loadConversationForAppendTest(t, harness.store, conversationID)
	if countEntriesOfKind(after, "user_message") != countEntriesOfKind(before, "user_message") {
		t.Fatalf("重复 prewarm 写入了用户消息: before=%d after=%d",
			countEntriesOfKind(before, "user_message"), countEntriesOfKind(after, "user_message"))
	}
	if err := appendWithTimeout(t, harness.service, requestID, 2, heartbeatPayload(t), 10*time.Second); err != nil {
		t.Fatalf("prewarm 重复之后 seq=2 无法推进: %v", err)
	}
	if got := harness.provider.Load(); got != 0 {
		t.Fatalf("provider 调用次数 = %d, want 0（预热不得拉起模型）", got)
	}
}

// TestBidiAppendDuplicateAfterCompletedRunDoesNotRewrite 覆盖已收口后的重传：
// run 已完成并落盘，客户端仍以 seq=1 重传同一载荷。修复前会重置 next 并尝试重开回合
// （终态 stream 上派发失败），导致该 request 后续 seq 永久等待；修复后只 ack。
func TestBidiAppendDuplicateAfterCompletedRunDoesNotRewrite(t *testing.T) {
	harness := newAppendIdempotentHarness(t)
	const (
		requestID      = "req-append-idempotent"
		conversationID = "conv-append-completed"
	)
	payload := runPayload(t, conversationID, "run-append-completed", "msg-append-completed", "已完成回合的重传")

	// 首条 run 正常收口。
	if err := appendWithTimeout(t, harness.service, requestID, 1, payload, 5*time.Second); err != nil {
		t.Fatalf("首条 run 被拒绝: %v", err)
	}
	waitForAppendIdempotentStreams(t, harness.service, requestID)

	// 重复 seq=1：已落盘同身份消息，只能 ack。
	for attempt := 1; attempt <= 2; attempt++ {
		if err := appendWithTimeout(t, harness.service, requestID, 1, payload, 5*time.Second); err != nil {
			t.Fatalf("第 %d 次重复 seq=1 未被 ack: %v", attempt, err)
		}
	}
	// 后续序号仍须按顺序推进。
	if err := appendWithTimeout(t, harness.service, requestID, 2, heartbeatPayload(t), 5*time.Second); err != nil {
		t.Fatalf("重复之后 seq=2 无法推进: %v", err)
	}

	if got := harness.provider.Load(); got != 1 {
		t.Fatalf("provider 调用次数 = %d, want 1", got)
	}
	conversation := loadConversationForAppendTest(t, harness.store, conversationID)
	if userMessages := countEntriesOfKind(conversation, "user_message"); userMessages != 1 {
		t.Fatalf("已落盘 user_message = %d, want 1", userMessages)
	}
}

// TestBidiRunRedelivery 是 R02 的正式红绿用例：
// 普通用户 run 已入队但 handler 在等待期间被取消（客户端拿不到响应），
// 客户端立刻用同一 append_seqno=1 重传完全相同的载荷。
//
// 修复前的错误兜底（handler defer 抢先 Fail）会把“已经入队、尚未落盘”的序号记成失败，
// 于是这次重传被当成“可重试的新执行”，把同一个用户回合再落盘一次、再调用一次模型。
// 修复后：handler 退出不再替已入队命令收口，序号由 actor 的真实终态决定，
// 重传与在飞命令按序排队，最终只能是 duplicate ack。
func TestBidiRunRedelivery(t *testing.T) {
	harness := newAppendIdempotentHarness(t)
	const (
		requestID      = "req-append-idempotent"
		conversationID = "conv-append-redelivery"
	)
	payload := runPayload(t, conversationID, "run-append-redelivery", "msg-append-redelivery", "响应丢失后的同一载荷重传")

	// 让 run 命令在落盘前停住，模拟“命令已入队、响应在客户端丢失”的真实窗口。
	var hookEntries atomic.Int32
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var once sync.Once
	harness.service.setActorCommandTestHook(func(_ *ActiveStream, command streamCommand) {
		if command.Kind != streamCommandRun {
			return
		}
		hookEntries.Add(1)
		once.Do(func() { entered <- struct{}{} })
		<-release
	})
	t.Cleanup(func() { harness.service.setActorCommandTestHook(nil) })

	firstCtx, firstCancel := context.WithCancel(context.Background())
	firstDone := make(chan error, 1)
	go func() {
		_, err := harness.service.BidiAppend(firstCtx, appendRequestFor(requestID, 1, payload))
		firstDone <- err
	}()
	waitSignal(t, entered, 5*time.Second, "run 命令未进入 actor")

	firstCancel()
	if err := waitResult(t, firstDone, 5*time.Second, "取消后 BidiAppend 未在有界时间内返回"); connect.CodeOf(err) != connect.CodeCanceled {
		t.Fatalf("首条 run 取消后错误码 = %v, want canceled: %v", connect.CodeOf(err), err)
	}

	// 立刻重传同一 seq=1：此时首条命令仍在执行、尚未落盘。
	redelivered := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, payload))
		redelivered <- err
	}()

	// 放行首条 run：落盘并收口，重传只能被识别为重复。
	close(release)
	if err := waitResult(t, redelivered, 20*time.Second, "重传的同一载荷未在有界时间内返回"); err != nil {
		t.Fatalf("重传同一载荷被拒绝: %v", err)
	}

	if got := hookEntries.Load(); got != 1 {
		t.Fatalf("run 命令进入 actor 的次数 = %d, want 1（重传不得再次派发 run）", got)
	}
	waitForAppendIdempotentStreams(t, harness.service, requestID)
	if got := harness.provider.Load(); got != 1 {
		t.Fatalf("provider 调用次数 = %d, want 1（重传不得重复调用模型）", got)
	}
	conversation := loadConversationForAppendTest(t, harness.store, conversationID)
	if userMessages := countEntriesOfKind(conversation, "user_message"); userMessages != 1 {
		t.Fatalf("已落盘 user_message = %d, want 1（重传不得重复落盘）", userMessages)
	}
	// next 没有被重置：重传之后 seq=2 仍须按序推进。
	if err := appendWithTimeout(t, harness.service, requestID, 2, heartbeatPayload(t), 10*time.Second); err != nil {
		t.Fatalf("重传之后 seq=2 无法推进（序号被卡住）: %v", err)
	}
}

// TestBidiRunRedeliveryRecoversPersistedRun 覆盖“落盘后失败”：
// 用户回合已经落盘、但 run 没有启动完成（这里注入落盘后失败）。
// 契约：首次必须如实报错（不静默成功），重传复用已落盘数据恢复（不重写、不重复落盘），
// 恢复只拉起一次模型，恢复成功之后再重传只 ack。
func TestBidiRunRedeliveryRecoversPersistedRun(t *testing.T) {
	harness := newAppendIdempotentHarness(t)
	const (
		requestID      = "req-append-idempotent"
		conversationID = "conv-append-recover"
	)
	payload := runPayload(t, conversationID, "run-append-recover", "msg-append-recover", "落盘后失败的重传恢复")

	var failOnce atomic.Bool
	failOnce.Store(true)
	harness.service.setRunPersistedTestHook(func() error {
		if failOnce.CompareAndSwap(true, false) {
			return errors.New("injected post-persist failure")
		}
		return nil
	})
	t.Cleanup(func() { harness.service.setRunPersistedTestHook(nil) })

	if err := appendWithTimeout(t, harness.service, requestID, 1, payload, 20*time.Second); err == nil {
		t.Fatal("落盘后失败被判为成功：错误被静默吞掉")
	}
	before := loadConversationForAppendTest(t, harness.store, conversationID)
	if userMessages := countEntriesOfKind(before, "user_message"); userMessages != 1 {
		t.Fatalf("首次 run 未落盘用户消息: got %d, want 1", userMessages)
	}
	if got := harness.provider.Load(); got != 0 {
		t.Fatalf("落盘后失败不应拉起模型: provider=%d", got)
	}

	// 重传同一载荷：复用已落盘数据恢复，不得重写历史。
	if err := appendWithTimeout(t, harness.service, requestID, 1, payload, 20*time.Second); err != nil {
		t.Fatalf("落盘后失败的重传未被恢复: %v", err)
	}
	waitForAppendIdempotentStreams(t, harness.service, requestID)
	recovered := loadConversationForAppendTest(t, harness.store, conversationID)
	for index := 0; index < len(before.Entries); index++ {
		if index >= len(recovered.Entries) {
			t.Fatalf("恢复后历史条目变少: before=%d after=%d", len(before.Entries), len(recovered.Entries))
		}
		if recovered.Entries[index].Seq != before.Entries[index].Seq ||
			recovered.Entries[index].Kind != before.Entries[index].Kind ||
			string(recovered.Entries[index].Payload) != string(before.Entries[index].Payload) {
			t.Fatalf("恢复重写了已落盘条目 index=%d", index)
		}
	}
	if userMessages := countEntriesOfKind(recovered, "user_message"); userMessages != 1 {
		t.Fatalf("恢复后 user_message = %d, want 1（恢复不得重写历史）", userMessages)
	}
	if got := harness.provider.Load(); got != 1 {
		t.Fatalf("恢复后 provider 调用次数 = %d, want 1", got)
	}

	// 恢复成功后再重传：只 ack，不重复恢复。
	if err := appendWithTimeout(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("恢复成功后的重传被拒绝: %v", err)
	}
	if got := harness.provider.Load(); got != 1 {
		t.Fatalf("恢复后重传再次拉起模型: provider=%d, want 1", got)
	}
}

// TestBidiRunRedeliveryRejectsMismatchedPersistedTurn 覆盖“恢复必须绑定准确落盘 turn”：
// 首轮落盘后失败，但重传携带的落盘 turn 与磁盘上的落盘 turn 不一致。
// 即使 request/conversation 都能对上，也绝不能按“当前 turn”恢复，必须如实报错、
// 不拉起模型、不重写历史。
func TestBidiRunRedeliveryRejectsMismatchedPersistedTurn(t *testing.T) {
	harness := newAppendIdempotentHarness(t)
	const (
		requestID      = "req-append-idempotent"
		conversationID = "conv-append-recover-mismatch"
	)
	payload := runPayload(t, conversationID, "run-append-recover-mismatch", "msg-append-recover-mismatch", "落盘 turn 不匹配时不得恢复")

	var failOnce atomic.Bool
	failOnce.Store(true)
	harness.service.setRunPersistedTestHook(func() error {
		if failOnce.CompareAndSwap(true, false) {
			return errors.New("injected post-persist failure")
		}
		return nil
	})
	t.Cleanup(func() { harness.service.setRunPersistedTestHook(nil) })

	if err := appendWithTimeout(t, harness.service, requestID, 1, payload, 20*time.Second); err == nil {
		t.Fatal("落盘后失败被判为成功：错误被静默吞掉")
	}
	persisted := loadConversationForAppendTest(t, harness.store, conversationID)
	if persisted == nil || persisted.CurrentTurnSeq <= 0 {
		t.Fatalf("首轮未记录落盘 turn: %+v", persisted)
	}
	persistedTurn := persisted.CurrentTurnSeq
	entriesBefore := len(persisted.Entries)

	// request/conversation 都匹配，只有落盘 turn 不匹配：必须拒绝恢复。
	intent := InboundIntent{Kind: "run", RequestID: requestID, ConversationID: conversationID}
	err := harness.service.resumePersistedRun(intent, persistedTurn+1)
	if err == nil {
		t.Fatal("落盘 turn 不匹配的恢复被接受：恢复校验只看 request/conversation")
	}
	if !strings.Contains(err.Error(), "turn") {
		t.Fatalf("落盘 turn 不匹配的错误未指明 turn: %v", err)
	}
	if got := harness.provider.Load(); got != 0 {
		t.Fatalf("落盘 turn 不匹配仍拉起了模型: provider=%d, want 0", got)
	}
	after := loadConversationForAppendTest(t, harness.store, conversationID)
	if after == nil || len(after.Entries) != entriesBefore || after.CurrentTurnSeq != persistedTurn {
		t.Fatalf("落盘 turn 不匹配的恢复改写了历史: turn=%d before=%d after=%d", after.CurrentTurnSeq, entriesBefore, len(after.Entries))
	}
	if userMessages := countEntriesOfKind(after, "user_message"); userMessages != 1 {
		t.Fatalf("落盘 turn 不匹配的恢复重复落盘: user_message=%d, want 1", userMessages)
	}
}
