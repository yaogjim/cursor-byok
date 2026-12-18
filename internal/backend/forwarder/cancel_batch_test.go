package forwarder

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	modeladapter "cursor/internal/backend/agent/model"
)

// 本文件验证取消历史的“一次提交”合同（计划 r17-cancel-batch）：
//   - 中断输出与 control/canceled 取自同一份快照，作为一个批次只调用一次提交点；
//   - 无有效输出时只写取消条目；无检查点时不写历史；
//   - 写入失败时返回错误、不清除待处理状态，同键重试后无重复且状态一致；
//   - 写入先完成时两条都在新轮首条之前，下一轮真实编译前缀包含中断输出且历史保持追加。
//
// 全部使用临时目录与本地 provider 替身。单批只能解决换代造成的拆分，
// 不证明跨 context.json/state.json 两个文件的断电原子性。

const (
	cancelBatchInterruptedKeyPrefix = "provider-interrupted-output:"
	cancelBatchCancelKeyPrefix      = "cancel:"
)

// cancelBatchObserver 在存储写入观察点计数；afterContext 在 context.json 写完、state.json 写入前触发。
type cancelBatchObserver struct {
	contextWrites atomic.Int32
	stateWrites   atomic.Int32
	afterContext  atomic.Pointer[func()]
}

// installCancelBatchObserver 必须在任何并发写入开始前调用，并保留原有观察者。
func installCancelBatchObserver(store *ConversationFileStore) *cancelBatchObserver {
	observer := &cancelBatchObserver{}
	previous := store.observe
	store.observe = func(event sessionStoreIOEvent) {
		if previous != nil {
			previous(event)
		}
		if event.Stage != "write" {
			return
		}
		switch event.Category {
		case "conversation_context":
			observer.contextWrites.Add(1)
			if hook := observer.afterContext.Load(); hook != nil {
				(*hook)()
			}
		case "conversation_state":
			observer.stateWrites.Add(1)
		}
	}
	return observer
}

func (o *cancelBatchObserver) setAfterContext(hook func()) {
	if hook == nil {
		o.afterContext.Store(nil)
		return
	}
	o.afterContext.Store(&hook)
}

func (o *cancelBatchObserver) writes() (contextWrites int32, stateWrites int32) {
	return o.contextWrites.Load(), o.stateWrites.Load()
}

// seedCancelBatchStream 构造带真实文件存储和已落盘会话的流，并写入一段尚未提交的 provider 输出。
func seedCancelBatchStream(t *testing.T, text string) (*Service, *ActiveStream) {
	t.Helper()
	service, stream, _ := testCheckpointBlobProjection(t)
	conversation, _, _, err := service.snapshotCheckpointConversation(stream)
	if err != nil {
		t.Fatalf("snapshotCheckpointConversation() error = %v", err)
	}
	if _, err := service.store.SaveConversationWithEntries(stream.ConversationID, conversation, conversation.Entries); err != nil {
		t.Fatalf("SaveConversationWithEntries() error = %v", err)
	}
	stream.mu.Lock()
	stream.CurrentModelCallID = "model-call-batch"
	stream.ProviderPassCount = 1
	stream.ProviderAccumulatedText = text
	stream.mu.Unlock()
	return service, stream
}

func cancelBatchLoad(t *testing.T, store *ConversationFileStore, conversationID string) *ConversationFile {
	t.Helper()
	// 全新存储实例，确保读到的是磁盘内容而不是原实例内存。
	conversation, err := NewConversationFileStore(store.HistoryDir()).LoadConversation(conversationID)
	if err != nil || conversation == nil {
		t.Fatalf("reopened LoadConversation(%q) = %v, %v", conversationID, conversation, err)
	}
	return conversation
}

// cancelBatchKeyIndexes 返回中断输出键与取消键在条目中的下标（不存在为空）。
func cancelBatchKeyIndexes(entries []HistoryEntry) (interrupted []int, canceled []int) {
	for index, entry := range entries {
		switch {
		case strings.HasPrefix(entry.IdempotencyKey, cancelBatchInterruptedKeyPrefix):
			interrupted = append(interrupted, index)
		case strings.HasPrefix(entry.IdempotencyKey, cancelBatchCancelKeyPrefix):
			canceled = append(canceled, index)
		}
	}
	return interrupted, canceled
}

func cancelBatchRawFile(t *testing.T, path string) []byte {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return body
}

// cancelBatchAssertVersionsConsistent 直接解码两份文件，核对 state/context 版本与最大序号一致。
func cancelBatchAssertVersionsConsistent(t *testing.T, store *ConversationFileStore, conversationID string) {
	t.Helper()
	var state ConversationFile
	if err := json.Unmarshal(cancelBatchRawFile(t, store.statePath(conversationID)), &state); err != nil {
		t.Fatalf("decode state.json: %v", err)
	}
	var context conversationContextFile
	if err := json.Unmarshal(cancelBatchRawFile(t, store.contextPath(conversationID)), &context); err != nil {
		t.Fatalf("decode context.json: %v", err)
	}
	maxSeq := contextVersionForEntries(context.Items)
	if state.ContextVersion != maxSeq || context.Version != maxSeq {
		t.Fatalf("version mismatch: state=%d context=%d max entry seq=%d", state.ContextVersion, context.Version, maxSeq)
	}
	if state.NextEntrySeq <= maxSeq {
		t.Fatalf("state next_entry_seq=%d must exceed max entry seq=%d", state.NextEntrySeq, maxSeq)
	}
	seen := map[int64]struct{}{}
	for _, entry := range context.Items {
		if _, dup := seen[entry.Seq]; dup {
			t.Fatalf("duplicate entry seq %d in context.json", entry.Seq)
		}
		seen[entry.Seq] = struct{}{}
	}
}

func cancelBatchIntent(stream *ActiveStream) InboundIntent {
	return InboundIntent{Kind: "cancel", RequestID: stream.RequestID, ConversationID: stream.ConversationID, CancelReason: "user aborted"}
}

// TestCancelCommitsInterruptedOutputAndControlAsOneBatch
// 命中分支：handleCancelIntent 有检查点且有中断输出 → 单次 appendConversationEntriesAtGeneration
// → 存储一次 AppendEntriesWithUpdate。修前（两次提交）本用例的 context/state 写入计数为 2/2。
func TestCancelCommitsInterruptedOutputAndControlAsOneBatch(t *testing.T) {
	const partial = "batch partial answer"
	service, stream := seedCancelBatchStream(t, partial)
	observer := installCancelBatchObserver(service.store)
	before := cancelBatchLoad(t, service.store, stream.ConversationID)

	if err := service.handleCancelIntent(cancelBatchIntent(stream)); err != nil {
		t.Fatalf("handleCancelIntent() error = %v", err)
	}

	contextWrites, stateWrites := observer.writes()
	if contextWrites != 1 || stateWrites != 1 {
		t.Fatalf("cancel store writes = (context %d, state %d), want exactly one batch (1, 1)", contextWrites, stateWrites)
	}
	after := cancelBatchLoad(t, service.store, stream.ConversationID)
	if got := len(after.Entries) - len(before.Entries); got != 2 {
		t.Fatalf("cancel appended %d entries, want 2 (interrupted output + control/canceled)", got)
	}
	tail := after.Entries[len(before.Entries):]
	wantInterruptedKey := interruptedProviderOutputIdempotencyKey(stream.TurnSeq, stream.RequestID, "model-call-batch", 1)
	wantCancelKey := cancelMetadataIdempotencyKey(stream.TurnSeq, stream.RequestID)
	if tail[0].Kind != "assistant_text" || tail[0].IdempotencyKey != wantInterruptedKey {
		t.Fatalf("tail[0] = kind %q key %q, want interrupted assistant_text %q", tail[0].Kind, tail[0].IdempotencyKey, wantInterruptedKey)
	}
	if tail[1].Kind != "metadata" || tail[1].IdempotencyKey != wantCancelKey {
		t.Fatalf("tail[1] = kind %q key %q, want control/canceled %q", tail[1].Kind, tail[1].IdempotencyKey, wantCancelKey)
	}
	if tail[1].Seq != tail[0].Seq+1 {
		t.Fatalf("batch entries are not adjacent: seq %d then %d", tail[0].Seq, tail[1].Seq)
	}
	var text assistantTextPayload
	if err := json.Unmarshal(tail[0].Payload, &text); err != nil || text.Text != partial {
		t.Fatalf("interrupted payload = %q (err %v), want %q", text.Text, err, partial)
	}
	if got := r17MetadataValue(tail[1], "control", "replay_policy"); got != cancelReplayPolicyKeepInterrupted {
		t.Fatalf("cancel replay_policy = %q, want %q", got, cancelReplayPolicyKeepInterrupted)
	}
	cancelBatchAssertVersionsConsistent(t, service.store, stream.ConversationID)
}

// TestCancelWithoutInterruptedOutputWritesOnlyCancelEntry
// 命中分支：有检查点、累积输出为空 → 批次只含取消条目，仍只提交一次。
func TestCancelWithoutInterruptedOutputWritesOnlyCancelEntry(t *testing.T) {
	service, stream := seedCancelBatchStream(t, "")
	observer := installCancelBatchObserver(service.store)
	before := cancelBatchLoad(t, service.store, stream.ConversationID)

	if err := service.handleCancelIntent(cancelBatchIntent(stream)); err != nil {
		t.Fatalf("handleCancelIntent() error = %v", err)
	}

	if contextWrites, stateWrites := observer.writes(); contextWrites != 1 || stateWrites != 1 {
		t.Fatalf("cancel store writes = (context %d, state %d), want (1, 1)", contextWrites, stateWrites)
	}
	after := cancelBatchLoad(t, service.store, stream.ConversationID)
	tail := after.Entries[len(before.Entries):]
	if len(tail) != 1 || tail[0].IdempotencyKey != cancelMetadataIdempotencyKey(stream.TurnSeq, stream.RequestID) {
		t.Fatalf("cancel tail = %#v, want only control/canceled", tail)
	}
	if interrupted, _ := cancelBatchKeyIndexes(after.Entries); len(interrupted) != 0 {
		t.Fatalf("unexpected interrupted output entries at %v", interrupted)
	}
}

// TestCancelWithoutCheckpointWritesNoHistory
// 命中分支：stream.CheckpointConversation 为空 → hasCheckpoint=false，整个历史提交被跳过。
func TestCancelWithoutCheckpointWritesNoHistory(t *testing.T) {
	service, stream, _ := testCheckpointBlobProjection(t)
	observer := installCancelBatchObserver(service.store)
	stream.mu.Lock()
	stream.CheckpointConversation = nil
	stream.CurrentModelCallID = "model-call-batch"
	stream.ProviderPassCount = 1
	stream.ProviderAccumulatedText = "text that must not be persisted"
	stream.mu.Unlock()

	if err := service.handleCancelIntent(cancelBatchIntent(stream)); err != nil {
		t.Fatalf("handleCancelIntent() error = %v", err)
	}
	if contextWrites, stateWrites := observer.writes(); contextWrites != 0 || stateWrites != 0 {
		t.Fatalf("cancel without checkpoint wrote (context %d, state %d), want none", contextWrites, stateWrites)
	}
	if _, err := os.Stat(service.store.contextPath(stream.ConversationID)); !os.IsNotExist(err) {
		t.Fatalf("context.json exists after cancel without checkpoint: err=%v", err)
	}
}

// TestCancelBatchIsIdempotentForRepeatedAndOverlappingOutput 覆盖重复取消与完全重叠输出：
// 键幂等保证批次重放只落一份；先持久化中断输出再取消，结果仍是 1 条输出 + 1 条取消且顺序不变。
func TestCancelBatchIsIdempotentForRepeatedAndOverlappingOutput(t *testing.T) {
	service, stream := seedCancelBatchStream(t, "overlap partial")
	// 完全重叠：失败收尾路径已经提交过同键中断输出。
	if persisted, err := service.persistInterruptedProviderOutput(stream); err != nil || !persisted {
		t.Fatalf("persistInterruptedProviderOutput() = %v, %v", persisted, err)
	}
	if err := service.handleCancelIntent(cancelBatchIntent(stream)); err != nil {
		t.Fatalf("handleCancelIntent() error = %v", err)
	}
	after := cancelBatchLoad(t, service.store, stream.ConversationID)
	interrupted, canceled := cancelBatchKeyIndexes(after.Entries)
	if len(interrupted) != 1 || len(canceled) != 1 || canceled[0] != interrupted[0]+1 {
		t.Fatalf("overlap result interrupted=%v canceled=%v, want one adjacent pair", interrupted, canceled)
	}

	// 重复取消：直接重放同一批次，不得新增条目。
	snap := func() cancelIntentSnapshot {
		stream.mu.Lock()
		defer stream.mu.Unlock()
		return snapshotCancelIntentLocked(stream, stream.RequestID, stream.ConversationID)
	}()
	interruptedEntry, ok := buildInterruptedProviderOutputEntry(snap)
	if !ok {
		t.Fatal("expected interrupted output entry for replay")
	}
	cancelEntry := newMetadataEntry(snap.turnSeq, snap.requestID, "control", map[string]any{
		"status": "canceled", "reason": "user aborted", "replay_policy": cancelReplayPolicyKeepInterrupted,
	})
	cancelEntry.IdempotencyKey = cancelMetadataIdempotencyKey(snap.turnSeq, snap.requestID)
	assigned, applied, err := service.appendConversationEntriesAtGeneration(stream, snap.conversationID, []HistoryEntry{interruptedEntry, cancelEntry}, 0, false)
	if err != nil || !applied || len(assigned) != 0 {
		t.Fatalf("replayed batch assigned=%d applied=%v err=%v, want 0/true/nil", len(assigned), applied, err)
	}
	again := cancelBatchLoad(t, service.store, stream.ConversationID)
	if len(again.Entries) != len(after.Entries) {
		t.Fatalf("replayed cancel batch changed entry count %d -> %d", len(after.Entries), len(again.Entries))
	}
	cancelBatchAssertVersionsConsistent(t, service.store, stream.ConversationID)
}

// TestCancelBatchPreWriteFailureKeepsStateAndRetryWritesOnce
// 命中分支：存储在读取阶段失败（context.json 被目录替换），尚未写入任何文件。
// 要求：返回错误；流未被标记取消/终态；磁盘文件不变；修复后同键重试恰写一批。
func TestCancelBatchPreWriteFailureKeepsStateAndRetryWritesOnce(t *testing.T) {
	service, stream := seedCancelBatchStream(t, "pre-write partial")
	store := service.store
	contextPath := store.contextPath(stream.ConversationID)
	statePath := store.statePath(stream.ConversationID)
	originalContext := cancelBatchRawFile(t, contextPath)
	originalState := cancelBatchRawFile(t, statePath)
	entriesBefore := len(cancelBatchLoad(t, store, stream.ConversationID).Entries)

	if err := os.Remove(contextPath); err != nil {
		t.Fatalf("remove context.json: %v", err)
	}
	if err := os.Mkdir(contextPath, 0o755); err != nil {
		t.Fatalf("replace context.json with directory: %v", err)
	}
	err := service.handleCancelIntent(cancelBatchIntent(stream))
	if err == nil {
		t.Fatal("handleCancelIntent() error = nil, want store failure")
	}
	cancelBatchAssertNotCanceled(t, stream, cancelBatchMemoryEntries(stream))

	if err := os.Remove(contextPath); err != nil {
		t.Fatalf("remove directory placeholder: %v", err)
	}
	if err := os.WriteFile(contextPath, originalContext, 0o644); err != nil {
		t.Fatalf("restore context.json: %v", err)
	}
	if got := cancelBatchRawFile(t, statePath); string(got) != string(originalState) {
		t.Fatal("state.json changed during a failed pre-write cancel")
	}

	if err := service.handleCancelIntent(cancelBatchIntent(stream)); err != nil {
		t.Fatalf("retry handleCancelIntent() error = %v", err)
	}
	after := cancelBatchLoad(t, store, stream.ConversationID)
	interrupted, canceled := cancelBatchKeyIndexes(after.Entries)
	if len(interrupted) != 1 || len(canceled) != 1 || len(after.Entries) != entriesBefore+2 {
		t.Fatalf("after retry interrupted=%v canceled=%v entries=%d (before %d), want one pair", interrupted, canceled, len(after.Entries), entriesBefore)
	}
	cancelBatchAssertVersionsConsistent(t, store, stream.ConversationID)
}

// TestCancelBatchStateWriteFailureAfterContextWrittenRetriesWithoutDuplicates
// 命中分支：context.json 已写入整批，state.json 写入失败（在 context 写完的观察点把 state.json 换成目录）。
// 磁盘处于“历史新、状态旧”的半写状态（还原旧 state.json 模拟）。要求：返回错误且流不宣布取消、
// 内存检查点不前进；同键重试后无重复，state/context 版本一致，流镜像含两条条目。
// 这只证明本场景重试可自愈，不证明跨文件断电原子性。
func TestCancelBatchStateWriteFailureAfterContextWrittenRetriesWithoutDuplicates(t *testing.T) {
	service, stream := seedCancelBatchStream(t, "state-fail partial")
	store := service.store
	statePath := store.statePath(stream.ConversationID)
	staleState := cancelBatchRawFile(t, statePath)
	entriesBefore := len(cancelBatchLoad(t, store, stream.ConversationID).Entries)
	memoryBefore := cancelBatchMemoryEntries(stream)

	observer := installCancelBatchObserver(store)
	observer.setAfterContext(func() {
		observer.setAfterContext(nil)
		if err := os.Remove(statePath); err != nil {
			t.Errorf("remove state.json in hook: %v", err)
			return
		}
		if err := os.Mkdir(statePath, 0o755); err != nil {
			t.Errorf("replace state.json with directory in hook: %v", err)
		}
	})

	err := service.handleCancelIntent(cancelBatchIntent(stream))
	if err == nil {
		t.Fatal("handleCancelIntent() error = nil, want state write failure")
	}
	if contextWrites, stateWrites := observer.writes(); contextWrites != 1 || stateWrites != 1 {
		t.Fatalf("failed attempt writes = (context %d, state %d), want one batch attempt (1, 1)", contextWrites, stateWrites)
	}
	cancelBatchAssertNotCanceled(t, stream, memoryBefore)

	// 半写状态：context.json 已含整批，state.json 仍是旧内容。
	if err := os.Remove(statePath); err != nil {
		t.Fatalf("remove directory placeholder: %v", err)
	}
	if err := os.WriteFile(statePath, staleState, 0o644); err != nil {
		t.Fatalf("restore stale state.json: %v", err)
	}
	var halfWritten conversationContextFile
	if err := json.Unmarshal(cancelBatchRawFile(t, store.contextPath(stream.ConversationID)), &halfWritten); err != nil {
		t.Fatalf("decode half-written context.json: %v", err)
	}
	if got := len(halfWritten.Items); got != entriesBefore+2 {
		t.Fatalf("half-written context items = %d, want %d (whole batch landed together)", got, entriesBefore+2)
	}

	if err := service.handleCancelIntent(cancelBatchIntent(stream)); err != nil {
		t.Fatalf("retry handleCancelIntent() error = %v", err)
	}
	after := cancelBatchLoad(t, store, stream.ConversationID)
	interrupted, canceled := cancelBatchKeyIndexes(after.Entries)
	if len(interrupted) != 1 || len(canceled) != 1 || len(after.Entries) != entriesBefore+2 {
		t.Fatalf("after retry interrupted=%v canceled=%v entries=%d, want exactly one pair and %d entries", interrupted, canceled, len(after.Entries), entriesBefore+2)
	}
	cancelBatchAssertVersionsConsistent(t, store, stream.ConversationID)
	stream.mu.Lock()
	memoryEntries := len(stream.CheckpointConversation.Entries)
	stream.mu.Unlock()
	if memoryEntries != entriesBefore+2 {
		t.Fatalf("stream checkpoint mirror entries = %d, want %d", memoryEntries, entriesBefore+2)
	}
}

func cancelBatchMemoryEntries(stream *ActiveStream) int {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.CheckpointConversation == nil {
		return 0
	}
	return len(stream.CheckpointConversation.Entries)
}

// cancelBatchAssertNotCanceled 断言失败的取消没有提前宣布成功：流未终态、未标记取消，且内存镜像未前进。
func cancelBatchAssertNotCanceled(t *testing.T, stream *ActiveStream, wantMemoryEntries int) {
	t.Helper()
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if isTerminalStreamStatus(stream.Status) {
		t.Fatalf("stream status = %s after failed cancel commit, want non-terminal", stream.Status)
	}
	if stream.Phase == TurnPhaseCanceled || stream.ProviderStreamStats.ProtocolFinalStatus == "canceled" {
		t.Fatalf("failed cancel commit already announced cancellation: phase=%s protocol=%q", stream.Phase, stream.ProviderStreamStats.ProtocolFinalStatus)
	}
	if stream.CheckpointConversation == nil || len(stream.CheckpointConversation.Entries) != wantMemoryEntries {
		got := -1
		if stream.CheckpointConversation != nil {
			got = len(stream.CheckpointConversation.Entries)
		}
		t.Fatalf("checkpoint mirror entries = %d after failed commit, want unchanged %d", got, wantMemoryEntries)
	}
}

// r17CancelThenNextTurn 在真实 BidiAppend 链路上：第一轮流式输出 partial → 取消 → 同 request_id 开新轮，
// 返回取消后的磁盘快照与第二轮 provider 收到的消息。
func r17CancelThenNextTurn(t *testing.T, harness *r17Harness, requestID string, conversationID string, partial string, duringCommit func(observer *cancelBatchObserver) *r17Gate) (afterCancel *ConversationFile, cancelWrites [2]int32, secondMessages []modeladapter.Message) {
	t.Helper()
	observer := installCancelBatchObserver(harness.store)
	stream := r17BlockedFirstTurn(t, harness, requestID, conversationID, partial)
	messagesCh := make(chan []modeladapter.Message, 4)
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if call == 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		messagesCh <- append([]modeladapter.Message(nil), req.Messages...)
		return r17SuccessReply("new-reply")(call, ctx, req, sink)
	})
	observer.contextWrites.Store(0)
	observer.stateWrites.Store(0)

	var gate *r17Gate
	if duringCommit != nil {
		gate = duringCommit(observer)
	}
	cancelDone := make(chan error, 1)
	go func() {
		cancelDone <- harness.service.postStreamCommandWait(stream, streamCommand{
			Kind:   streamCommandCancel,
			Intent: InboundIntent{Kind: "cancel", RequestID: requestID, ConversationID: conversationID, CancelReason: "user aborted"},
		})
	}()
	var secondDone <-chan error
	if gate != nil {
		gate.waitEntered(t, "cancel did not reach the mid-commit gate")
		// 提交持有流锁；此时开新轮只能在整批提交之后换代。
		secondDone = r17StartSecondTurn(t, harness, requestID, conversationID)
		gate.open()
	}
	select {
	case err := <-cancelDone:
		if err != nil {
			t.Fatalf("cancel command error = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cancel command hung")
	}
	if gate == nil {
		r17WaitTerminal(t, harness, requestID)
		// 第二轮尚未开始：此刻的计数只来自取消提交。
		cancelWrites[0], cancelWrites[1] = observer.writes()
		afterCancel = r17LoadConversation(t, harness, conversationID)
		secondDone = r17StartSecondTurn(t, harness, requestID, conversationID)
	}
	r17WaitAppendOK(t, secondDone, "second turn BidiAppend")
	r17WaitNewTurn(t, harness, conversationID, 2, 2)
	r17WaitTerminal(t, harness, requestID)
	select {
	case secondMessages = <-messagesCh:
	case <-time.After(10 * time.Second):
		t.Fatal("second turn provider request was not captured")
	}
	return afterCancel, cancelWrites, secondMessages
}

// cancelBatchMessageIndexes 在编译消息里定位第一问、中断输出与第二问；找不到为 -1。
func cancelBatchMessageIndexes(messages []modeladapter.Message, partial string) (first int, interrupted int, second int, interruptedCount int) {
	first, interrupted, second = -1, -1, -1
	for index, message := range messages {
		switch {
		case message.Role == "user" && strings.Contains(message.Content, "first question") && first < 0:
			first = index
		case message.Role == "assistant" && strings.Contains(message.Content, partial):
			interruptedCount++
			if interrupted < 0 {
				interrupted = index
			}
		case message.Role == "user" && strings.Contains(message.Content, "second question"):
			second = index
		}
	}
	return first, interrupted, second, interruptedCount
}

// TestR17CancelBatchThenNextTurnKeepsAppendOnlyPrefix
// 命中分支：取消在同代次完成（写入先完成）→ 真实 BidiAppend 开第二轮。
// 要求：取消只用一次 context/state 写入；取消后的条目是最终历史的逐条前缀（追加不改写）；
// 两条取消批次条目都在新轮首条用户消息之前；第二轮真实编译前缀含且仅含一份中断输出，顺序为 首问 → 中断输出 → 次问。
func TestR17CancelBatchThenNextTurnKeepsAppendOnlyPrefix(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-cancel-batch-prefix"
		conversationID = "conv-r17-cancel-batch-prefix"
		partial        = "BATCH-PREFIX-PARTIAL"
	)
	afterCancel, cancelWrites, secondMessages := r17CancelThenNextTurn(t, harness, requestID, conversationID, partial, nil)

	interrupted, canceled := cancelBatchKeyIndexes(afterCancel.Entries)
	if len(interrupted) != 1 || len(canceled) != 1 || canceled[0] != interrupted[0]+1 {
		t.Fatalf("cancel snapshot interrupted=%v canceled=%v, want one adjacent pair", interrupted, canceled)
	}
	if got := countEntriesOfKind(afterCancel, "user_message"); got != 1 {
		t.Fatalf("cancel snapshot user messages = %d, want 1 (new turn not yet written)", got)
	}
	if cancelWrites[0] != 1 {
		t.Fatalf("cancel context.json writes = %d (state %d), want exactly 1 batch write", cancelWrites[0], cancelWrites[1])
	}

	final := r17LoadConversation(t, harness, conversationID)
	if len(final.Entries) <= len(afterCancel.Entries) {
		t.Fatalf("final entries %d, want more than cancel snapshot %d", len(final.Entries), len(afterCancel.Entries))
	}
	for index, want := range afterCancel.Entries {
		got := final.Entries[index]
		if got.Seq != want.Seq || got.IdempotencyKey != want.IdempotencyKey || got.Kind != want.Kind ||
			got.TurnSeq != want.TurnSeq || string(got.Payload) != string(want.Payload) {
			t.Fatalf("entry %d rewritten after next turn: before=%#v after=%#v", index, want, got)
		}
	}
	firstNewUser := -1
	for index := len(afterCancel.Entries); index < len(final.Entries); index++ {
		if final.Entries[index].Kind == "user_message" {
			firstNewUser = index
			break
		}
	}
	if firstNewUser < 0 || firstNewUser <= canceled[0] {
		t.Fatalf("new turn first user message at %d, want after cancel batch ending at %d", firstNewUser, canceled[0])
	}

	first, interruptedMsg, second, interruptedCount := cancelBatchMessageIndexes(secondMessages, partial)
	if first < 0 || interruptedMsg < 0 || second < 0 || interruptedCount != 1 || !(first < interruptedMsg && interruptedMsg < second) {
		t.Fatalf("second turn compiled prefix first=%d interrupted=%d (count %d) second=%d, want first < interrupted < second with one interrupted copy; messages=%#v",
			first, interruptedMsg, interruptedCount, second, secondMessages)
	}
	cancelBatchAssertVersionsConsistent(t, harness.store, conversationID)
}

// TestR17CancelBatchCompletesBeforeGenerationChangeWhileCommitInFlight
// 命中分支：取消提交已写完 context.json、尚未写 state.json 时（提交持有流锁）开始新轮，
// 新轮的换代只能在整批提交之后发生。要求：取消批次的两条条目都在新轮首条用户消息之前，
// 中断输出仅一份，写入顺序为 取消批次 → 新轮；取消不拆分。
// 门控位于存储观察点，不触碰流锁，避免自锁。
func TestR17CancelBatchCompletesBeforeGenerationChangeWhileCommitInFlight(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-r17-cancel-batch-inflight"
		conversationID = "conv-r17-cancel-batch-inflight"
		partial        = "INFLIGHT-PARTIAL"
	)
	_, _, secondMessages := r17CancelThenNextTurn(t, harness, requestID, conversationID, partial, func(observer *cancelBatchObserver) *r17Gate {
		gate := newR17Gate(t)
		// 钩子在取消命令投递前才装上，首个到达的 context 写入就是取消批次。
		observer.setAfterContext(gate.arrive)
		return gate
	})

	final := r17LoadConversation(t, harness, conversationID)
	interrupted, canceled := cancelBatchKeyIndexes(final.Entries)
	if len(interrupted) != 1 || len(canceled) != 1 || canceled[0] != interrupted[0]+1 {
		t.Fatalf("final interrupted=%v canceled=%v, want one adjacent pair", interrupted, canceled)
	}
	secondUser := -1
	for index, entry := range final.Entries {
		if entry.Kind == "user_message" && strings.Contains(string(entry.Payload), "second question") {
			secondUser = index
			break
		}
	}
	if secondUser < 0 || secondUser <= canceled[0] {
		t.Fatalf("second-turn user message at %d, want after cancel batch ending at %d", secondUser, canceled[0])
	}
	first, interruptedMsg, second, interruptedCount := cancelBatchMessageIndexes(secondMessages, partial)
	if first < 0 || interruptedMsg < 0 || second < 0 || interruptedCount != 1 || !(first < interruptedMsg && interruptedMsg < second) {
		t.Fatalf("second turn compiled prefix first=%d interrupted=%d (count %d) second=%d; messages=%#v",
			first, interruptedMsg, interruptedCount, second, secondMessages)
	}
	cancelBatchAssertVersionsConsistent(t, harness.store, conversationID)
}
