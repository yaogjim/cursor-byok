package forwarder

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/gen/agentv1"
	modeladapter "cursor/internal/backend/agent/model"
)

// 本文件补充“命令来源代次”原语的确定性回归：
// 旧命令已通过 actor 入口校验后，OpenStream 在处理器队列之外换代，
// 其后续的终态、检查点、历史、定时器写入必须在各自的 stream.mu 临界区内被拒绝。

func openR17SourceStream(t *testing.T, harness *r17Harness, requestID string, conversationID string) (*ActiveStream, uint64) {
	t.Helper()
	stream, err := harness.service.broker.OpenStream(
		requestID, conversationID, 1, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "first turn",
	)
	if err != nil || stream == nil {
		t.Fatalf("OpenStream() error = %v stream=%v", err, stream)
	}
	stream.mu.Lock()
	stream.CheckpointConversation = &ConversationFile{
		ConversationID: conversationID,
		CurrentTurnSeq: 1,
		Entries:        []HistoryEntry{{TurnSeq: 1, RequestID: requestID, Role: "user", Kind: "user_message"}},
	}
	stream.mu.Unlock()
	return stream, currentStreamGeneration(stream)
}

// supersedeStream 模拟：旧命令已登记为 actor 当前命令后，新一轮同 request_id 开始。
func supersedeStream(t *testing.T, harness *r17Harness, stream *ActiveStream, requestID string, conversationID string, oldGeneration uint64) {
	t.Helper()
	if !beginActorCommand(stream, oldGeneration) {
		t.Fatal("beginActorCommand(old generation) = false")
	}
	t.Cleanup(func() { endActorCommand(stream) })
	reused, err := harness.service.broker.OpenStream(
		requestID, conversationID, 2, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "second turn",
	)
	if err != nil || reused != stream {
		t.Fatalf("OpenStream(new generation) error = %v reused=%v", err, reused == stream)
	}
	stream.mu.Lock()
	stream.CheckpointConversation = &ConversationFile{
		ConversationID: conversationID,
		CurrentTurnSeq: 2,
		Entries:        []HistoryEntry{},
	}
	stream.mu.Unlock()
}

func TestR17StaleCommandTerminalWritesRejectedAtomically(t *testing.T) {
	harness := newR17Harness(t)
	harness.service.store = nil
	const (
		requestID      = "req-r17-source-terminal"
		conversationID = "conv-r17-source-terminal"
	)
	stream, oldGeneration := openR17SourceStream(t, harness, requestID, conversationID)
	supersedeStream(t, harness, stream, requestID, conversationID, oldGeneration)

	stream.mu.Lock()
	backlogBefore := len(stream.Backlog)
	stream.mu.Unlock()

	if err := harness.service.broker.Complete(requestID, "", ""); !errors.Is(err, errStreamSourceSuperseded) {
		t.Fatalf("stale Complete() error = %v, want errStreamSourceSuperseded", err)
	}
	if err := harness.service.broker.FailEvent(requestID, StreamEvent{TerminalErrorCode: "stale"}); !errors.Is(err, errStreamSourceSuperseded) {
		t.Fatalf("stale FailEvent() error = %v, want errStreamSourceSuperseded", err)
	}
	if err := harness.service.failStream(stream, "stale", errors.New("old failure")); !errors.Is(err, errStreamSourceSuperseded) {
		t.Fatalf("stale failStream() error = %v, want errStreamSourceSuperseded", err)
	}
	if err := harness.service.broker.Publish(requestID, StreamEvent{}); !errors.Is(err, errStreamSourceSuperseded) {
		t.Fatalf("stale Publish() error = %v, want errStreamSourceSuperseded", err)
	}

	stream.mu.Lock()
	status := stream.Status
	backlogAfter := len(stream.Backlog)
	stream.mu.Unlock()
	if isTerminalStreamStatus(status) {
		t.Fatalf("stale terminal write changed new generation status to %s", status)
	}
	if backlogAfter != backlogBefore {
		t.Fatalf("stale terminal write enqueued events: before=%d after=%d", backlogBefore, backlogAfter)
	}
}

func TestR17StaleCommandHistoryAndCheckpointWritesRejected(t *testing.T) {
	harness := newR17Harness(t)
	harness.service.store = nil
	const (
		requestID      = "req-r17-source-history"
		conversationID = "conv-r17-source-history"
	)
	stream, oldGeneration := openR17SourceStream(t, harness, requestID, conversationID)
	supersedeStream(t, harness, stream, requestID, conversationID, oldGeneration)

	_, err := harness.service.appendConversationEntries(stream, conversationID, []HistoryEntry{
		newMetadataEntry(1, requestID, "stale_marker", map[string]any{"from": "old"}),
	})
	if !errors.Is(err, errStreamSourceSuperseded) {
		t.Fatalf("stale appendConversationEntries() error = %v, want errStreamSourceSuperseded", err)
	}
	_, applied, err := harness.service.commitConversationEntries(stream, conversationID, []HistoryEntry{
		newMetadataEntry(1, requestID, "stale_marker", map[string]any{"from": "old"}),
	}, 0, false, nil, func() { t.Error("stale onCommit must not run") }, nil)
	if err != nil || applied {
		t.Fatalf("stale commitConversationEntries() applied=%v err=%v, want applied=false err=nil", applied, err)
	}
	// 显式绑定旧代次的提交同样被拒绝，且不依赖 actor 登记。
	endActorCommand(stream)
	_, applied, err = harness.service.commitConversationEntries(stream, conversationID, []HistoryEntry{
		newMetadataEntry(1, requestID, "stale_marker", map[string]any{"from": "old-bound"}),
	}, oldGeneration, true, nil, func() { t.Error("stale bound onCommit must not run") }, nil)
	if err != nil || applied {
		t.Fatalf("stale bound commitConversationEntries() applied=%v err=%v", applied, err)
	}

	stream.mu.Lock()
	entries := append([]HistoryEntry(nil), stream.CheckpointConversation.Entries...)
	stream.mu.Unlock()
	for _, entry := range entries {
		if strings.Contains(string(entry.Payload), "stale_marker") || strings.Contains(string(entry.Payload), "old") {
			t.Fatalf("stale history entry leaked into new generation: %+v", entry)
		}
	}
	if len(entries) != 0 {
		t.Fatalf("new generation checkpoint entries = %d, want 0", len(entries))
	}
}

func TestR17StaleCommandCannotClaimOrClearNewGenerationTimer(t *testing.T) {
	harness := newR17Harness(t)
	harness.service.store = nil
	const (
		requestID      = "req-r17-source-timer"
		conversationID = "conv-r17-source-timer"
	)
	stream, oldGeneration := openR17SourceStream(t, harness, requestID, conversationID)
	if !beginActorCommand(stream, oldGeneration) {
		t.Fatal("beginActorCommand(old generation) = false")
	}
	t.Cleanup(func() { endActorCommand(stream) })
	reused, err := harness.service.broker.OpenStream(
		requestID, conversationID, 2, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "second turn",
	)
	if err != nil || reused != stream {
		t.Fatalf("OpenStream(new generation) error = %v", err)
	}

	const key = "provider_resume:"
	stream.mu.Lock()
	if stream.TimerTokens == nil {
		stream.TimerTokens = make(map[string]uint64)
	}
	stream.TimerTokens[key] = 42
	stream.mu.Unlock()

	if claimStreamTimer(stream, &streamTimerEvent{Key: key, Token: 42}) {
		t.Fatal("stale command claimed new generation timer token")
	}
	clearStreamTimer(stream, key)
	harness.service.scheduleStreamTimer(stream, key, time.Hour, streamTimerProviderResume, "", 0, "")

	stream.mu.Lock()
	token := stream.TimerTokens[key]
	stream.mu.Unlock()
	if token != 42 {
		t.Fatalf("new generation timer token = %d, want 42 (stale command touched it)", token)
	}

	// 回到未换代的命令来源时，同一原语恢复正常行为。
	endActorCommand(stream)
	if !beginActorCommand(stream, currentStreamGeneration(stream)) {
		t.Fatal("beginActorCommand(new generation) = false")
	}
	if !claimStreamTimer(stream, &streamTimerEvent{Key: key, Token: 42}) {
		t.Fatal("current generation command failed to claim its own timer")
	}
	if claimStreamTimer(stream, &streamTimerEvent{Key: key, Token: 42}) {
		t.Fatal("timer token claimed twice")
	}
}

func TestR17ActorCommandSourceDefaultsToUnboundWithoutActor(t *testing.T) {
	harness := newR17Harness(t)
	harness.service.store = nil
	stream, generation := openR17SourceStream(t, harness, "req-r17-source-default", "conv-r17-source-default")
	if source := actorCommandSource(stream); source.bound {
		t.Fatalf("actorCommandSource() without actor = %+v, want unbound", source)
	}
	if !beginActorCommand(stream, generation) {
		t.Fatal("beginActorCommand() = false")
	}
	source := actorCommandSource(stream)
	if !source.bound || source.generation != generation {
		t.Fatalf("actorCommandSource() = %+v, want bound generation %d", source, generation)
	}
	endActorCommand(stream)
	if beginActorCommand(stream, generation+1) {
		t.Fatal("beginActorCommand(wrong generation) = true")
	}
}

// 摘要携带同步必须使用调用方已持有的原流，不得按 requestID 重新取得活动流；
// 绑定的旧代来源在同一把流锁内被拒绝，且不写入任何会话元数据。
func TestR17SummaryCarryForwardUsesProvidedStreamAndRejectsSuperseded(t *testing.T) {
	harness := newR17Harness(t)
	const requestID = "req-r17-summary-stream"
	const oldConversationID = "conv-r17-summary-old"
	const newConversationID = "conv-r17-summary-new"

	newStream, err := harness.service.broker.OpenStream(
		requestID, newConversationID, 2, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "new generation",
	)
	if err != nil || newStream == nil {
		t.Fatalf("OpenStream(new) error = %v stream=%v", err, newStream)
	}
	newConversation := &ConversationFile{
		ConversationID:         newConversationID,
		RootConversationID:     newConversationID,
		Mode:                   "agent",
		TokenDetailsUsedTokens: 11,
	}
	newStream.mu.Lock()
	newStream.CheckpointConversation = newConversation
	newStream.mu.Unlock()

	oldConversation := &ConversationFile{
		ConversationID:         oldConversationID,
		RootConversationID:     oldConversationID,
		Mode:                   "agent",
		TokenDetailsUsedTokens: 9876,
	}
	oldStream := &ActiveStream{
		RequestID:              requestID,
		ConversationID:         oldConversationID,
		Generation:             77,
		CheckpointConversation: oldConversation,
	}
	if err := harness.service.syncSummaryCarryForwardAtSource(oldStream, boundStreamSource(77), requestID, "model-call-old"); err != nil {
		t.Fatalf("syncSummaryCarryForwardAtSource(old stream) error = %v", err)
	}
	store := harness.reopenStore()
	oldRecord, err := store.LoadConversation(oldConversationID)
	if err != nil || oldRecord == nil {
		t.Fatalf("LoadConversation(old) error = %v record=%v", err, oldRecord)
	}
	if oldRecord.TokenDetailsUsedTokens != 9876 {
		t.Fatalf("old stream conversation tokens = %d, want 9876", oldRecord.TokenDetailsUsedTokens)
	}
	newRecord, err := store.LoadConversation(newConversationID)
	if err != nil {
		t.Fatalf("LoadConversation(new) error = %v", err)
	}
	if newRecord != nil && newRecord.TokenDetailsUsedTokens != 0 {
		t.Fatalf("new stream conversation was overwritten by old sync: %+v", newRecord)
	}

	const staleConversationID = "conv-r17-summary-stale"
	staleConversation := &ConversationFile{
		ConversationID:         staleConversationID,
		RootConversationID:     staleConversationID,
		Mode:                   "agent",
		TokenDetailsUsedTokens: 555,
	}
	staleStream := &ActiveStream{
		RequestID:              requestID,
		ConversationID:         staleConversationID,
		Generation:             10,
		CheckpointConversation: staleConversation,
	}
	err = harness.service.syncSummaryCarryForwardAtSource(staleStream, boundStreamSource(9), requestID, "model-call-stale")
	if !errors.Is(err, errStreamSourceSuperseded) {
		t.Fatalf("stale summary sync error = %v, want errStreamSourceSuperseded", err)
	}
	staleRecord, err := store.LoadConversation(staleConversationID)
	if err != nil {
		t.Fatalf("LoadConversation(stale) error = %v", err)
	}
	if staleRecord != nil {
		t.Fatalf("stale bound source wrote conversation metadata: %+v", staleRecord)
	}
}

type r17GenerationFlippingProviderError struct {
	once sync.Once
	flip func()
}

func (e *r17GenerationFlippingProviderError) Error() string {
	if e.flip != nil {
		e.once.Do(e.flip)
	}
	return "synthetic provider failure"
}

func (e *r17GenerationFlippingProviderError) TerminalCode() string {
	return "provider_error"
}

// failStream 在首次代次检查通过后、写入 provider 统计前换代时，
// 锁内复核必须拒绝把旧错误写入新一代统计，并保持新一代状态。
func TestR17FailStreamProviderStatsRejectedAfterGenerationSwitch(t *testing.T) {
	harness := newR17Harness(t)
	harness.service.store = nil
	const (
		requestID      = "req-r17-failstream-stats"
		conversationID = "conv-r17-failstream-stats"
	)
	stream, oldGeneration := openR17SourceStream(t, harness, requestID, conversationID)
	if !beginActorCommand(stream, oldGeneration) {
		t.Fatal("beginActorCommand(old generation) = false")
	}
	t.Cleanup(func() { endActorCommand(stream) })

	cause := &r17GenerationFlippingProviderError{
		flip: func() {
			if _, err := harness.service.broker.OpenStream(
				requestID, conversationID, 2, "model", "model-name",
				agentv1.AgentMode_AGENT_MODE_AGENT, "second turn",
			); err != nil {
				t.Errorf("OpenStream(new generation) error = %v", err)
			}
		},
	}
	err := harness.service.failStream(stream, "unknown", cause)
	if !errors.Is(err, errStreamSourceSuperseded) {
		t.Fatalf("failStream() error = %v, want errStreamSourceSuperseded", err)
	}
	stream.mu.Lock()
	stats := stream.ProviderStreamStats
	status := stream.Status
	stream.mu.Unlock()
	if stats.ErrorCategory != "" || stats.HTTPStatus != "" || stats.ProviderErrorCode != "" {
		t.Fatalf("stale provider failure polluted new generation stats: %+v", stats)
	}
	if isTerminalStreamStatus(status) {
		t.Fatalf("stale failStream changed new generation status to %s", status)
	}
}

// 无绑定的取消（shutdown 路径）不受旧 actor 命令代次影响，仍必须取消活动流。
func TestR17UnboundCancelStillCancelsWithStaleBoundActor(t *testing.T) {
	harness := newR17Harness(t)
	harness.service.store = nil
	const (
		requestID      = "req-r17-unbound-cancel"
		conversationID = "conv-r17-unbound-cancel"
	)
	stream, oldGeneration := openR17SourceStream(t, harness, requestID, conversationID)
	if !beginActorCommand(stream, oldGeneration) {
		t.Fatal("beginActorCommand(old generation) = false")
	}
	t.Cleanup(func() { endActorCommand(stream) })
	if _, err := harness.service.broker.OpenStream(
		requestID, conversationID, 2, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "second turn",
	); err != nil {
		t.Fatalf("OpenStream(new generation) error = %v", err)
	}
	if err := harness.service.broker.Cancel(requestID, "[shutdown] test cancel"); err != nil {
		t.Fatalf("unbound Cancel() error = %v", err)
	}
	stream.mu.Lock()
	status := stream.Status
	stream.mu.Unlock()
	if status != StreamStatusCanceled {
		t.Fatalf("stream status after unbound Cancel = %s, want canceled", status)
	}
}

// 旧代 provider 完成路径读取流标识字段时，必须与 OpenStream 重写它们互斥；
// 该用例依赖 -race 暴露不持锁读取。
func TestR17StreamIdentitySnapshotRacesWithOpenStream(t *testing.T) {
	harness := newR17Harness(t)
	harness.service.store = nil
	const (
		requestID      = "req-r17-source-identity"
		conversationID = "conv-r17-source-identity"
	)
	stream, _ := openR17SourceStream(t, harness, requestID, conversationID)

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				streamIdentitySnapshot(stream)
			}
		}
	}()
	for turn := int64(2); turn < 40; turn++ {
		if _, err := harness.service.broker.OpenStream(
			requestID, conversationID, turn, "model", "model-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "next turn",
		); err != nil {
			close(stop)
			wg.Wait()
			t.Fatalf("OpenStream(turn=%d) error = %v", turn, err)
		}
	}
	close(stop)
	wg.Wait()
	_, _, turnSeq, _ := streamIdentitySnapshot(stream)
	if turnSeq != 39 {
		t.Fatalf("turnSeq = %d, want 39", turnSeq)
	}
}

// 旧一代 provider 自然收尾与新一轮 OpenStream 同时发生：
// 收尾路径读取续写/标识字段、写入助手文本和终态，必须与换代重置互斥且不污染新轮。
// 修复前该交错在 -race 下报告 handleProviderDoneEvent/flushAssistantText 的无锁读。
func TestR17OldProviderNaturalFinishRacesWithNewTurnOpenStream(t *testing.T) {
	for iteration := 0; iteration < 8; iteration++ {
		harness := newR17Harness(t)
		oldStarted := make(chan struct{})
		releaseOld := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseOld) }) }
		t.Cleanup(release)
		harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
			if call == 1 {
				close(oldStarted)
				select {
				case <-releaseOld:
				case <-ctx.Done():
					return ctx.Err()
				}
				return r17SuccessReply("old-reply")(call, ctx, req, sink)
			}
			return r17SuccessReply("new-reply")(call, ctx, req, sink)
		})
		requestID := "req-r17-natural-" + strconv.Itoa(iteration)
		conversationID := "conv-r17-natural-" + strconv.Itoa(iteration)

		payload1 := runPayload(t, conversationID, "run-natural-1", "msg-natural-1", "first question")
		if err := r17Append(t, harness.service, requestID, 1, payload1, 10*time.Second); err != nil {
			t.Fatalf("first BidiAppend() error = %v", err)
		}
		waitSignal(t, oldStarted, 5*time.Second, "old provider did not start")

		payload2 := runPayload(t, conversationID, "run-natural-2", "msg-natural-2", "second question")
		appendDone := make(chan error, 1)
		go func() {
			appendDone <- r17Append(t, harness.service, requestID, 1, payload2, 10*time.Second)
		}()
		release()
		if err := <-appendDone; err != nil {
			t.Fatalf("new-turn BidiAppend() error = %v", err)
		}
		r17Wait(t, 10*time.Second, "new turn was not persisted", func() bool {
			return r17UserMessageCount(t, harness.store, conversationID) >= 1 && int(harness.calls.Load()) >= 2
		})
		r17WaitTerminal(t, harness, requestID)

		texts := r17AssistantTexts(t, harness.store, conversationID)
		newReplies, oldReplies := 0, 0
		for _, text := range texts {
			switch text {
			case "new-reply":
				newReplies++
			case "old-reply":
				oldReplies++
			}
		}
		if newReplies != 1 || oldReplies > 1 {
			t.Fatalf("iteration %d assistant texts = %#v, want new-reply exactly once and old-reply at most once", iteration, texts)
		}
		if len(texts) == 0 || texts[len(texts)-1] != "new-reply" {
			t.Fatalf("iteration %d assistant texts = %#v, new-reply must be last", iteration, texts)
		}
	}
}
