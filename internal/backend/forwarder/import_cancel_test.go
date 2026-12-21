package forwarder

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"cursor/gen/agentv1"
	modeladapter "cursor/internal/backend/agent/model"
)

// 本文件覆盖阶段 5：历史导入期间的取消。
//
// 取消 intent 在入队时就把来源提交到 CancellationState；导入在固定检查点读取它并立即中止，
// 终态是 canceled（不是 import_failed），不写会话条目；已写入的内容寻址 blob 是可接受的孤儿。
// 时序全部由检查点同步点（commandStageTestHook）和 gate 控制，不使用 sleep。

// importGate 在指定阶段的第 N 次出现时阻塞 actor，直到 release 被关闭。
type importGate struct {
	stage      string
	occurrence int32
	seen       atomic.Int32
	reached    chan struct{}
	release    chan struct{}
	once       sync.Once
}

func newImportGate(t *testing.T, service *Service, stage string, occurrence int) *importGate {
	t.Helper()
	gate := &importGate{
		stage:      stage,
		occurrence: int32(occurrence),
		reached:    make(chan struct{}),
		release:    make(chan struct{}),
	}
	service.setCommandStageTestHook(func(current string, _ *ActiveStream) {
		if current != gate.stage || gate.seen.Add(1) != gate.occurrence {
			return
		}
		close(gate.reached)
		<-gate.release
	})
	t.Cleanup(func() {
		service.setCommandStageTestHook(nil)
		gate.open()
	})
	return gate
}

func (gate *importGate) open() { gate.once.Do(func() { close(gate.release) }) }

func importCancelPayload(t *testing.T, modelID, conversationID, requestID string, state *agentv1.ConversationStateStructure, blobs []*agentv1.PreFetchedBlob, text string) []byte {
	t.Helper()
	payload, err := proto.Marshal(&agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_RunRequest{
		RunRequest: &agentv1.AgentRunRequest{
			ConversationId:    stringPtr(conversationID),
			RunId:             stringPtr("run-" + requestID),
			RequestedModel:    &agentv1.RequestedModel{ModelId: modelID},
			ConversationState: state,
			PreFetchedBlobs:   blobs,
			Action: &agentv1.ConversationAction{Action: &agentv1.ConversationAction_UserMessageAction{
				UserMessageAction: &agentv1.UserMessageAction{
					UserMessage: &agentv1.UserMessage{Text: text, MessageId: "msg-" + requestID + "-" + text},
				},
			}},
		},
	}})
	if err != nil {
		t.Fatalf("marshal run payload: %v", err)
	}
	return payload
}

func importCancelStartRun(t *testing.T, harness *r17Harness, requestID, conversationID string, state *agentv1.ConversationStateStructure, blobs []*agentv1.PreFetchedBlob, text string) <-chan error {
	t.Helper()
	payload := importCancelPayload(t, "import-cancel-model", conversationID, requestID, state, blobs, text)
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, payload))
		done <- err
	}()
	return done
}

// importCancelFixture 构造一个带 3 个唯一 blob（turn/user/step）和 1 个内联附件的导入历史。
func importCancelFixture(t *testing.T, tag string) (*agentv1.ConversationStateStructure, []*agentv1.PreFetchedBlob) {
	t.Helper()
	state, blobs, _, _, _ := attachmentTurnState(t, attachmentFixture{kind: "image", form: formBlobIDWithData, data: []byte("import-cancel-image-" + tag)})
	return state, blobs
}

func importCancelStoredBlobCount(harness *r17Harness, blobs []*agentv1.PreFetchedBlob) int {
	count := 0
	for _, blob := range blobs {
		if data, err := harness.service.contentBlobs.Get(blob.GetId()); err == nil && len(data) > 0 {
			count++
		}
	}
	return count
}

func importCancelHistoryEntries(harness *r17Harness, conversationID string) int {
	conversation, err := harness.reopenStore().LoadConversation(conversationID)
	if err != nil || conversation == nil {
		return 0
	}
	return len(conversation.Entries)
}

// importCancelAtGate 驱动“导入在 gate 处阻塞 → 取消入队并提交来源 → 放行”，并返回两个命令的结果。
func importCancelAtGate(t *testing.T, harness *r17Harness, gate *importGate, requestID, conversationID string, runDone <-chan error, cancelReason string) {
	t.Helper()
	waitSignal(t, gate.reached, 10*time.Second, "import did not reach the gate")
	stream := r17Stream(t, harness, requestID)
	cancelDone := make(chan error, 1)
	go func() {
		cancelDone <- harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "cancel", RequestID: requestID, ConversationID: conversationID, CancelReason: cancelReason,
			CancelOrigin: classifyClientCancelOrigin(cancelReason),
		})
	}()
	// 取消命令还排在 actor 邮箱里（actor 正阻塞在导入中），来源已经在入队时提交。
	r17Wait(t, 5*time.Second, "cancel source was not committed while the import was running", func() bool {
		return cancelCommittedState(stream) != nil
	})
	stream.mu.Lock()
	status := stream.Status
	stream.mu.Unlock()
	if isTerminalStreamStatus(status) {
		t.Fatalf("stream already terminal (%s) before the import was released", status)
	}
	gate.open()
	r17WaitAppendOK(t, runDone, "run append")
	select {
	case err := <-cancelDone:
		// 导入已把请求收口为终态，排在邮箱里的取消命令随 actor 退出被丢弃（errProviderLoopInterrupted），
		// BidiAppend 对取消命令的这种结果按“已处理”确认（shouldAcknowledgeInterruptedInboundIntent）。
		if err != nil && !errors.Is(err, errProviderLoopInterrupted) {
			t.Fatalf("cancel dispatch error = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cancel dispatch did not return")
	}
}

type importCancelExpect struct {
	requestID      string
	conversationID string
	source         string
	reason         string
	checkpoint     string
	// importFinished：取消发生在导入已在内存中完成之后、持久化提交之前。此时导入阶段本身已正常结束
	// （conversation_import_completed 已发出，且没有 conversation_import_failed），
	// 取消只体现在终态上；其余检查点都在导入过程中，导入以 conversation_import_failed(canceled) 收口。
	importFinished bool
}

// assertImportCanceledTerminal 断言导入取消的全部可观察结果。
func assertImportCanceledTerminal(t *testing.T, harness *r17Harness, capture *stageTestCapture, want importCancelExpect) {
	t.Helper()
	stream := r17Stream(t, harness, want.requestID)
	stream.mu.Lock()
	status, phase := stream.Status, stream.Phase
	stream.mu.Unlock()
	if status != StreamStatusCanceled || phase != TurnPhaseCanceled {
		t.Fatalf("status=%s phase=%s, want canceled/canceled", status, phase)
	}
	if got := r17CancelEndEvents(stream); got != 1 {
		t.Fatalf("canceled end events = %d, want exactly 1", got)
	}
	completed := capturedFor(capture, conversationImportCompletedEvent, want.requestID)
	failed := capturedFor(capture, conversationImportFailedEvent, want.requestID)
	if want.importFinished {
		if len(completed) != 1 || len(failed) != 0 {
			t.Fatalf("finished import: completed=%+v failed=%+v, want exactly one completed and no failed", completed, failed)
		}
	} else {
		if len(completed) != 0 {
			t.Fatalf("canceled import emitted conversation_import_completed: %+v", completed)
		}
		if len(failed) != 1 || failed[0]["error_category"] != "canceled" ||
			failed[0]["cancel_source"] != want.source || failed[0]["cancel_reason_code"] != want.reason ||
			failed[0]["import_checkpoint"] != want.checkpoint || failed[0]["status"] != "canceled" {
			t.Fatalf("conversation_import_failed = %+v, want one canceled event from %s at %s", failed, want.source, want.checkpoint)
		}
	}
	terminals := capturedFor(capture, requestTerminalCommittedEvent, want.requestID)
	if len(terminals) != 1 || terminals[0]["result"] != "canceled" || terminals[0]["cancel_source"] != want.source ||
		terminals[0]["import_checkpoint"] != want.checkpoint {
		t.Fatalf("terminal events = %+v, want exactly one canceled/%s", terminals, want.source)
	}
	// 导入取消从未解析 provider 渠道：实际渠道字段存在但留空，不得回落成计划渠道。
	for _, key := range []string{"actual_channel_id", "actual_channel_name"} {
		value, exists := terminals[0][key]
		if !exists || value != "" {
			t.Fatalf("terminal %s = %#v (exists=%v), want present and empty for canceled import: %+v", key, value, exists, terminals[0])
		}
	}
	for _, terminal := range terminals {
		if terminal["result"] == "import_failed" {
			t.Fatalf("canceled import was recorded as import_failed: %+v", terminal)
		}
	}
	// 排在邮箱里的取消命令之后只会被忽略（或在 actor 已退出时被丢弃），绝不会被当作有效取消再次执行。
	if received := capturedFor(capture, requestCancelReceivedEvent, want.requestID); len(received) != 0 {
		t.Fatalf("cancel was accepted again after the import terminal: %+v", received)
	}
	for _, ignored := range capturedFor(capture, requestCancelIgnoredEvent, want.requestID) {
		if ignored["result"] != "already_terminal" {
			t.Fatalf("queued cancel ignored for %v, want already_terminal", ignored["result"])
		}
	}
	// 没有半份历史、没有 provider 调用。
	if entries := importCancelHistoryEntries(harness, want.conversationID); entries != 0 {
		t.Fatalf("canceled import left %d history entries", entries)
	}
	if calls := harness.calls.Load(); calls != 0 {
		t.Fatalf("provider was called %d times for a canceled import", calls)
	}
	state := cancelCommittedState(stream)
	if state == nil || state.Source != want.source || !state.Terminalized {
		t.Fatalf("cancellation state = %+v, want terminalized %s", state, want.source)
	}
}

func TestImportCancelAtEachCheckpointCommitsCanceledTerminalWithoutHistory(t *testing.T) {
	for _, test := range []struct {
		name       string
		stage      string
		occurrence int
		checkpoint string
		// wantOrphans 是取消时已写入内容 blob 存储的唯一 blob 数（可接受的孤儿）。
		wantOrphans int
		finished    bool
	}{
		{"before attachments are resolved", commandStageImportCheckpointPrefix + importCheckpointPrefetchedBlobs, 1, importCheckpointPrefetchedBlobs, 0, false},
		{"after root messages", commandStageImportCheckpointPrefix + importCheckpointRootMessages, 1, importCheckpointRootMessages, 0, false},
		{"after model entries", commandStageImportCheckpointPrefix + importCheckpointModelEntries, 1, importCheckpointModelEntries, 0, false},
		{"before turn graph", commandStageImportCheckpointPrefix + importCheckpointTurnGraph, 1, importCheckpointTurnGraph, 0, false},
		{"before the first blob is written", commandStageImportCheckpointPrefix + importCheckpointBlobPersist, 1, importCheckpointBlobPersist, 0, false},
		{"after the first blob was written", commandStageImportCheckpointPrefix + importCheckpointBlobPersist, 2, importCheckpointBlobPersist, 1, false},
		{"before the last blob is written", commandStageImportCheckpointPrefix + importCheckpointBlobPersist, 3, importCheckpointBlobPersist, 2, false},
		{"after all blobs, before import returns", commandStageImportCheckpointPrefix + importCheckpointBeforeReturn, 1, importCheckpointBeforeReturn, 3, false},
		{"import finished, before persistence commit", commandStageRunBeforePersist, 1, importCheckpointBeforePersist, 3, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			harness := newR17Harness(t)
			capture := generationIsolationCaptureService(t, harness)
			requestID := "req-import-cancel-" + strings.ReplaceAll(test.name, " ", "-")
			conversationID := "conv-" + requestID
			state, blobs := importCancelFixture(t, test.name)
			gate := newImportGate(t, harness.service, test.stage, test.occurrence)

			runDone := importCancelStartRun(t, harness, requestID, conversationID, state, blobs, "first")
			importCancelAtGate(t, harness, gate, requestID, conversationID, runDone, "")

			assertImportCanceledTerminal(t, harness, capture, importCancelExpect{
				requestID: requestID, conversationID: conversationID,
				source: cancelSourceUnknown, reason: cancelReasonUnspecifiedSource, checkpoint: test.checkpoint, importFinished: test.finished,
			})
			// 孤儿 blob 约定：已写入的内容寻址 blob 保留（允许），但会话没有任何条目。
			if got := importCancelStoredBlobCount(harness, blobs); got != test.wantOrphans {
				t.Fatalf("orphan blobs = %d, want %d", got, test.wantOrphans)
			}
		})
	}
}

// 客户端 CancelAction 只有自由文本 reason，仓库协议里没有可验证的用户停止信号：
// 无论 reason 为空、像已知枚举还是自由文案，终态都保持保守的 unknown_cancel。
func TestImportCancelReportsCommittedSourceIsConservativeUnknown(t *testing.T) {
	for _, test := range []struct {
		name       string
		reason     string
		wantSource string
		wantCode   string
	}{
		{"empty reason is not user evidence", "", cancelSourceUnknown, cancelReasonUnspecifiedSource},
		{"user stop text is not verified protocol evidence", "user aborted", cancelSourceUnknown, cancelReasonUnspecifiedSource},
		{"new message text cannot claim superseded", "new_message_submitted", cancelSourceUnknown, cancelReasonUnspecifiedSource},
		{"channel switch text cannot claim channel switch", "channel_switch", cancelSourceUnknown, cancelReasonUnspecifiedSource},
		{"provider timeout text cannot claim timeout", "provider_timeout", cancelSourceUnknown, cancelReasonUnspecifiedSource},
		{"disconnect text cannot claim disconnect", "client_disconnect", cancelSourceUnknown, cancelReasonUnspecifiedSource},
		{"opaque reason is unknown", "mystery", cancelSourceUnknown, cancelReasonUnspecifiedSource},
	} {
		t.Run(test.name, func(t *testing.T) {
			harness := newR17Harness(t)
			capture := generationIsolationCaptureService(t, harness)
			requestID := "req-import-source-" + strings.ReplaceAll(test.name, " ", "-")
			conversationID := "conv-" + requestID
			state, blobs := importCancelFixture(t, test.name)
			gate := newImportGate(t, harness.service, commandStageImportCheckpointPrefix+importCheckpointTurnGraph, 1)
			runDone := importCancelStartRun(t, harness, requestID, conversationID, state, blobs, "first")
			importCancelAtGate(t, harness, gate, requestID, conversationID, runDone, test.reason)
			assertImportCanceledTerminal(t, harness, capture, importCancelExpect{
				requestID: requestID, conversationID: conversationID,
				source: test.wantSource, reason: test.wantCode, checkpoint: importCheckpointTurnGraph,
			})
		})
	}
}

// 取消后同一 request_id 的新一代不受影响：孤儿 blob 被直接复用，历史只导入一次，provider 正常完成。
func TestImportCancelThenRetryOnNewGenerationSucceedsAndReusesOrphans(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-import-cancel-retry"
		conversationID = "conv-import-cancel-retry"
	)
	state, blobs := importCancelFixture(t, "retry")
	gate := newImportGate(t, harness.service, commandStageImportCheckpointPrefix+importCheckpointBlobPersist, 2)
	runDone := importCancelStartRun(t, harness, requestID, conversationID, state, blobs, "first")
	importCancelAtGate(t, harness, gate, requestID, conversationID, runDone, "")
	assertImportCanceledTerminal(t, harness, capture, importCancelExpect{
		requestID: requestID, conversationID: conversationID,
		source: cancelSourceUnknown, reason: cancelReasonUnspecifiedSource, checkpoint: importCheckpointBlobPersist,
	})
	oldStream := r17Stream(t, harness, requestID)
	oldGeneration := currentStreamGeneration(oldStream)
	if got := importCancelStoredBlobCount(harness, blobs); got != 1 {
		t.Fatalf("orphan blobs = %d, want 1", got)
	}

	harness.service.setCommandStageTestHook(nil)
	harness.setHandler(r17SuccessReply("retry-reply"))
	r17WaitAppendOK(t, importCancelStartRun(t, harness, requestID, conversationID, state, blobs, "second"), "retry append")
	generationIsolationWaitTerminal(t, harness, requestID)

	stream := r17Stream(t, harness, requestID)
	if got := currentStreamGeneration(stream); got <= oldGeneration {
		t.Fatalf("retry did not start a new generation: %d <= %d", got, oldGeneration)
	}
	if state := cancelCommittedState(stream); state != nil {
		t.Fatalf("new generation inherited the old cancellation: %+v", state)
	}
	stream.mu.Lock()
	status := stream.Status
	stream.mu.Unlock()
	if status != StreamStatusCompleted {
		t.Fatalf("retry status = %s, want completed", status)
	}
	if got := importCancelStoredBlobCount(harness, blobs); got != 3 {
		t.Fatalf("blobs after retry = %d, want all 3", got)
	}
	if texts := r17AssistantTexts(t, harness.store, conversationID); strings.Join(texts, "|") != "retry-reply" {
		t.Fatalf("assistant texts = %#v", texts)
	}
	// 历史只导入一次：一个导入回合、一条用户消息。
	conversation, err := harness.reopenStore().LoadConversation(conversationID)
	if err != nil || conversation == nil {
		t.Fatalf("load conversation: %v", err)
	}
	if len(conversation.ImportedTurnIDs) != 1 {
		t.Fatalf("imported turns = %d, want 1", len(conversation.ImportedTurnIDs))
	}
	if completed := capturedFor(capture, conversationImportCompletedEvent, requestID); len(completed) != 1 {
		t.Fatalf("conversation_import_completed events = %d, want exactly 1 (from the retry)", len(completed))
	}
}

// 导入期间被换代：旧导入静默退出，不提交任何终态，也不动新一代。
func TestImportSupersededByNewGenerationExitsSilently(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-import-superseded"
		conversationID = "conv-import-superseded"
	)
	state, blobs := importCancelFixture(t, "superseded")
	gate := newImportGate(t, harness.service, commandStageImportCheckpointPrefix+importCheckpointTurnGraph, 1)
	runDone := importCancelStartRun(t, harness, requestID, conversationID, state, blobs, "old")
	waitSignal(t, gate.reached, 10*time.Second, "import did not reach the gate")
	stream := r17Stream(t, harness, requestID)
	oldGeneration := currentStreamGeneration(stream)

	// 在同一对象上推进新一代（旧导入仍持有旧代次的 source）。
	harness.service.broker.mu.Lock()
	stream.mu.Lock()
	oldCancel := harness.service.broker.resetStreamForNewGenerationLocked(stream)
	newSource := boundStreamSource(stream.Generation)
	stream.mu.Unlock()
	harness.service.broker.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
	if newSource.generation == oldGeneration {
		t.Fatalf("generation did not advance: %d", oldGeneration)
	}
	gate.open()
	select {
	case <-runDone: // 旧导入以“已被取代”收口；具体错误码不是本测试的重点。
	case <-time.After(10 * time.Second):
		t.Fatal("old run did not return")
	}
	stream.mu.Lock()
	status, generation := stream.Status, stream.Generation
	stream.mu.Unlock()
	if isTerminalStreamStatus(status) || generation != newSource.generation {
		t.Fatalf("new generation disturbed: status=%s generation=%d", status, generation)
	}
	if terminals := capturedFor(capture, requestTerminalCommittedEvent, requestID); len(terminals) != 0 {
		t.Fatalf("superseded import committed a terminal: %+v", terminals)
	}
	failed := capturedFor(capture, conversationImportFailedEvent, requestID)
	if len(failed) != 1 || failed[0]["error_category"] != "superseded" {
		t.Fatalf("conversation_import_failed = %+v, want one superseded event", failed)
	}
	if entries := importCancelHistoryEntries(harness, conversationID); entries != 0 {
		t.Fatalf("superseded import left %d history entries", entries)
	}
}

// 导入成功之后到达的取消走普通取消路径：历史已导入、provider 已启动，取消写 control 条目。
func TestCancelAfterImportCompletedUsesNormalCancelPath(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-import-then-cancel"
		conversationID = "conv-import-then-cancel"
	)
	started := make(chan struct{})
	harness.setHandler(func(_ int, ctx context.Context, _ modeladapter.StreamRequest, _ func(modeladapter.ModelEvent) error) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	state, blobs := importCancelFixture(t, "late")
	runDone := importCancelStartRun(t, harness, requestID, conversationID, state, blobs, "first")
	r17WaitAppendOK(t, runDone, "run append")
	waitSignal(t, started, 10*time.Second, "provider did not start after the import")

	if err := harness.service.dispatchInboundIntent(InboundIntent{Kind: "cancel", RequestID: requestID, ConversationID: conversationID}); err != nil {
		t.Fatalf("cancel error = %v", err)
	}
	stream := r17Stream(t, harness, requestID)
	stream.mu.Lock()
	status := stream.Status
	stream.mu.Unlock()
	if status != StreamStatusCanceled {
		t.Fatalf("status = %s, want canceled", status)
	}
	if got := len(capturedFor(capture, conversationImportCompletedEvent, requestID)); got != 1 {
		t.Fatalf("conversation_import_completed = %d, want 1", got)
	}
	if got := len(capturedFor(capture, conversationImportFailedEvent, requestID)); got != 0 {
		t.Fatalf("a successful import must not emit conversation_import_failed (%d)", got)
	}
	received := capturedFor(capture, requestCancelReceivedEvent, requestID)
	terminals := capturedFor(capture, requestTerminalCommittedEvent, requestID)
	if len(received) != 1 || received[0]["cancel_source"] != cancelSourceUnknown || len(terminals) != 1 || terminals[0]["cancel_source"] != cancelSourceUnknown {
		t.Fatalf("received=%+v terminals=%+v", received, terminals)
	}
	if entries := importCancelHistoryEntries(harness, conversationID); entries == 0 {
		t.Fatal("imported history and user turn should be persisted before the late cancel")
	}
	_, canceled := r17CancelHistoryForRequest(t, harness, conversationID, requestID)
	if canceled != 1 {
		t.Fatalf("cancel control entries = %d, want 1", canceled)
	}
}

// 没有历史导入的普通运行保持既有行为：取消在持久化之前到达时，仍先落盘用户回合，再由取消命令写 control 条目。
func TestRunWithoutImportIsNotAffectedByPrePersistCancellation(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-plain-run-cancel"
		conversationID = "conv-plain-run-cancel"
	)
	harness.setHandler(func(_ int, ctx context.Context, _ modeladapter.StreamRequest, _ func(modeladapter.ModelEvent) error) error {
		<-ctx.Done()
		return ctx.Err()
	})
	gate := newImportGate(t, harness.service, commandStageRunBeforePersist, 1)
	runDone := importCancelStartRun(t, harness, requestID, conversationID, nil, nil, "plain")
	waitSignal(t, gate.reached, 10*time.Second, "run did not reach the persist gate")
	stream := r17Stream(t, harness, requestID)
	cancelDone := make(chan error, 1)
	go func() {
		cancelDone <- harness.service.dispatchInboundIntent(InboundIntent{Kind: "cancel", RequestID: requestID, ConversationID: conversationID})
	}()
	r17Wait(t, 5*time.Second, "cancel source was not committed", func() bool { return cancelCommittedState(stream) != nil })
	gate.open()
	r17WaitAppendOK(t, runDone, "run append")
	if err := <-cancelDone; err != nil {
		t.Fatalf("cancel error = %v", err)
	}
	if entries := importCancelHistoryEntries(harness, conversationID); entries == 0 {
		t.Fatal("a run without import must still persist its user turn before the cancel is applied")
	}
	if got := len(capturedFor(capture, conversationImportFailedEvent, requestID)); got != 0 {
		t.Fatalf("run without import emitted import events (%d)", got)
	}
}

// 检查点是纯函数式只读检查：未取消时导入结果与不带检查点完全一致。
func TestImportCheckpointWithoutCancellationDoesNotChangeResult(t *testing.T) {
	harness := newR17Harness(t)
	state, blobs := importCancelFixture(t, "noop")
	stream, source, err := harness.service.broker.openStreamWithSource("req-noop", "conv-noop", 0, "m", "m", agentv1.AgentMode_AGENT_MODE_AGENT, "x")
	if err != nil {
		t.Fatal(err)
	}
	guard := harness.service.newImportGuard(stream, source)
	var stages []string
	counting := func(stage string) error {
		stages = append(stages, stage)
		return guard.check(stage)
	}
	withGuard, err := newRuntimeConversation("conv-noop", agentv1.AgentMode_AGENT_MODE_AGENT)
	if err != nil {
		t.Fatal(err)
	}
	entriesA, err := harness.service.importConversationStateWithCheckpoint(withGuard, state, blobs, nil, counting)
	if err != nil {
		t.Fatalf("import with checkpoint: %v", err)
	}
	plain, _ := newRuntimeConversation("conv-noop", agentv1.AgentMode_AGENT_MODE_AGENT)
	entriesB, err := harness.service.importConversationStateWithReport(plain, state, blobs, nil)
	if err != nil {
		t.Fatalf("import without checkpoint: %v", err)
	}
	if len(entriesA) != len(entriesB) || len(withGuard.ImportedTurnIDs) != len(plain.ImportedTurnIDs) || withGuard.NextTurnSeq != plain.NextTurnSeq {
		t.Fatalf("checkpoint changed the import result: %d/%d entries, %d/%d turns", len(entriesA), len(entriesB), len(withGuard.ImportedTurnIDs), len(plain.ImportedTurnIDs))
	}
	want := []string{
		importCheckpointPrefetchedBlobs, importCheckpointRootMessages, importCheckpointModelEntries,
		importCheckpointTurnGraph,
		importCheckpointBlobPersist, importCheckpointBlobPersist, importCheckpointBlobPersist,
		importCheckpointBeforeReturn,
	}
	if strings.Join(stages, ",") != strings.Join(want, ",") {
		t.Fatalf("checkpoint stages = %v, want %v", stages, want)
	}
}

// 导入被中止时调用者的会话元数据保持原样（失败不留下半份导入）。
func TestImportCheckpointAbortLeavesConversationMetadataUntouched(t *testing.T) {
	harness := newR17Harness(t)
	state, blobs := importCancelFixture(t, "abort")
	conversation, _ := newRuntimeConversation("conv-abort", agentv1.AgentMode_AGENT_MODE_AGENT)
	sentinel := errors.New("stop here")
	for _, stage := range []string{importCheckpointBlobPersist, importCheckpointBeforeReturn} {
		err := func() error {
			_, err := harness.service.importConversationStateWithCheckpoint(conversation, state, blobs, nil, func(current string) error {
				if current == stage {
					return sentinel
				}
				return nil
			})
			return err
		}()
		if !errors.Is(err, sentinel) {
			t.Fatalf("stage %s: error = %v, want sentinel", stage, err)
		}
		if len(conversation.ImportedTurnIDs) != 0 || conversation.TokenDetailsUsedTokens != 0 || conversation.NextTurnSeq != 1 {
			t.Fatalf("stage %s: aborted import modified the conversation: %+v", stage, conversation)
		}
	}
}
