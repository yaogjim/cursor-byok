package forwarder

import (
	"errors"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"cursor/gen/agentv1"
	execbridge "cursor/internal/backend/agent/bridge/exec"
	runtimecore "cursor/internal/backend/agent/core"
)

// blockingPreCompactHookBridge 在 OpenExecuteHook 处暂停，测试可在此期间触发换代。
type blockingPreCompactHookBridge struct {
	execbridge.ExecBridge
	entered chan struct{}
	release chan struct{}
	once    sync.Once

	mu      sync.Mutex
	request *agentv1.ExecuteHookRequest
}

func (bridge *blockingPreCompactHookBridge) OpenExecuteHook(
	request *agentv1.ExecuteHookRequest,
	execKind string,
) (*agentv1.AgentServerMessage, runtimecore.PendingExec, error) {
	bridge.once.Do(func() { close(bridge.entered) })
	<-bridge.release
	if cloned, ok := proto.Clone(request).(*agentv1.ExecuteHookRequest); ok {
		bridge.mu.Lock()
		bridge.request = cloned
		bridge.mu.Unlock()
	}
	return bridge.ExecBridge.OpenExecuteHook(request, execKind)
}

func (bridge *blockingPreCompactHookBridge) capturedPreCompact() *agentv1.PreCompactRequestQuery {
	bridge.mu.Lock()
	defer bridge.mu.Unlock()
	if bridge.request == nil {
		return nil
	}
	return bridge.request.GetPreCompact()
}

// 预压缩 hook 请求必须在锁内取得不可变快照；旧代调用在换代后必须被显式来源代次拒绝，
// 不能把挂起的压缩/pending exec 写入新代。
func TestR17PreCompactHookSnapshotAndStaleBeginRejected(t *testing.T) {
	harness := newR17Harness(t)
	harness.service.store = nil
	const (
		requestID       = "req-r17-compaction-precompact"
		oldConversation = "conv-r17-compaction-precompact-old"
		newConversation = "conv-r17-compaction-precompact-new"
	)
	stream, oldGeneration := openR17SourceStream(t, harness, requestID, oldConversation)
	stream.mu.Lock()
	stream.ModelID = "model-old"
	stream.CurrentModelCallID = "model-call-old"
	stream.mu.Unlock()

	bridge := &blockingPreCompactHookBridge{
		ExecBridge: execbridge.NewBridge(),
		entered:    make(chan struct{}),
		release:    make(chan struct{}),
	}
	harness.service.execBridge = bridge
	plan := &compactionPlan{
		Trigger:           "auto",
		ContextWindowSize: 128_000,
		CurrentTurnSeq:    1,
		CurrentRequestID:  requestID,
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- harness.service.beginPendingCompaction(stream, plan)
	}()
	select {
	case <-bridge.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("beginPendingCompaction did not reach OpenExecuteHook")
	}

	reused, err := harness.service.broker.OpenStream(
		requestID, newConversation, 2, "model-new", "model-new-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "new generation turn",
	)
	if err != nil || reused != stream {
		t.Fatalf("OpenStream(new generation) error = %v reused=%v", err, reused == stream)
	}
	stream.mu.Lock()
	stream.CheckpointConversation = &ConversationFile{
		ConversationID: newConversation,
		Mode:           "agent",
		CurrentTurnSeq: 2,
		Entries: []HistoryEntry{{
			TurnSeq: 2, RequestID: requestID, Role: "user", Kind: "user_message",
			Payload: []byte(`{"text":"new generation turn"}`),
		}},
	}
	stream.mu.Unlock()
	close(bridge.release)

	var beginErr error
	select {
	case beginErr = <-errCh:
	case <-time.After(5 * time.Second):
		t.Fatal("beginPendingCompaction did not return after generation switch")
	}
	if !errors.Is(beginErr, errStreamSourceSuperseded) {
		t.Fatalf("stale beginPendingCompaction() error = %v, want errStreamSourceSuperseded", beginErr)
	}

	query := bridge.capturedPreCompact()
	if query == nil {
		t.Fatal("pre-compact hook request was not captured")
	}
	if query.GetConversationId() != oldConversation || query.GetModel() != "model-old" || query.GetGenerationId() != "model-call-old" {
		t.Fatalf(
			"pre-compact hook snapshot changed after generation switch: conversation=%q model=%q generation=%q",
			query.GetConversationId(), query.GetModel(), query.GetGenerationId(),
		)
	}

	stream.mu.Lock()
	generation := stream.Generation
	pendingCompaction := stream.PendingCompaction
	phase := stream.Phase
	pendingExecs := len(stream.PendingExecs)
	stream.mu.Unlock()
	if generation == oldGeneration {
		t.Fatalf("generation did not advance: %d", generation)
	}
	if pendingCompaction != nil || phase == TurnPhaseCompacting || pendingExecs != 0 {
		t.Fatalf(
			"stale compaction leaked into new generation: pendingCompaction=%v phase=%s pendingExecs=%d",
			pendingCompaction != nil, phase, pendingExecs,
		)
	}
}

// 摘要请求历史提交前发生换代时，旧代提交必须被显式来源代次拒绝，且不得继续启动摘要任务。
func TestR17CompactionSummaryAppendRejectedAfterGenerationSwitch(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID       = "req-r17-compaction-append"
		oldConversation = "conv-r17-compaction-append-old"
		newConversation = "conv-r17-compaction-append-new"
	)
	stream, oldGeneration := openR17SourceStream(t, harness, requestID, oldConversation)

	reached := make(chan struct{})
	release := make(chan struct{})
	var reachedOnce sync.Once
	var releaseOnce sync.Once
	unblock := func() {
		releaseOnce.Do(func() { close(release) })
	}
	hook := func(*ActiveStream) {
		reachedOnce.Do(func() { close(reached) })
		<-release
	}
	compactionSummaryPreAppendTestHook.Store(&hook)
	t.Cleanup(func() {
		compactionSummaryPreAppendTestHook.Store(nil)
		unblock()
	})

	plan := &PendingCompaction{
		Trigger:           "auto",
		ContextWindowSize: 128_000,
		CurrentTurnSeq:    1,
		CurrentRequestID:  requestID,
	}
	stream.mu.Lock()
	stream.PendingCompaction = clonePendingCompaction(plan)
	stream.mu.Unlock()
	errCh := make(chan error, 1)
	go func() {
		errCh <- harness.service.startPendingCompactionSummary(stream, plan)
	}()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("startPendingCompactionSummary did not reach pre-append seam")
	}

	reused, err := harness.service.broker.OpenStream(
		requestID, newConversation, 2, "model-new", "model-new-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "new generation turn",
	)
	if err != nil || reused != stream {
		t.Fatalf("OpenStream(new generation) error = %v reused=%v", err, reused == stream)
	}
	newConversationFile := &ConversationFile{
		ConversationID:     newConversation,
		RootConversationID: newConversation,
		CurrentTurnSeq:     2,
		Entries: []HistoryEntry{{
			TurnSeq: 2, RequestID: requestID, Role: "user", Kind: "user_message",
			Payload: []byte(`{"text":"new generation turn"}`),
		}},
	}
	stream.mu.Lock()
	stream.CurrentModelCallID = "model-call-new"
	stream.CheckpointConversation = cloneConversationFile(newConversationFile)
	stream.mu.Unlock()
	unblock()

	var startErr error
	select {
	case startErr = <-errCh:
	case <-time.After(5 * time.Second):
		t.Fatal("startPendingCompactionSummary did not return after generation switch")
	}
	if !errors.Is(startErr, errStreamSourceSuperseded) {
		t.Fatalf("stale startPendingCompactionSummary() error = %v, want errStreamSourceSuperseded", startErr)
	}

	stream.mu.Lock()
	generation := stream.Generation
	entries := append([]HistoryEntry(nil), stream.CheckpointConversation.Entries...)
	modelCallID := stream.CurrentModelCallID
	stream.mu.Unlock()
	if generation == oldGeneration {
		t.Fatalf("generation did not advance: %d", generation)
	}
	if len(entries) != 1 || entries[0].Kind != "user_message" {
		t.Fatalf("stale compaction append modified new generation entries: %+v", entries)
	}
	if modelCallID != "model-call-new" {
		t.Fatalf("new generation model call changed to %q", modelCallID)
	}
	for _, conversationID := range []string{oldConversation, newConversation} {
		record, loadErr := harness.store.LoadConversation(conversationID)
		if loadErr != nil {
			t.Fatalf("LoadConversation(%s) error = %v", conversationID, loadErr)
		}
		if record != nil && countEntriesOfKind(record, "compaction_request") != 0 {
			t.Fatalf("stale compaction request persisted to %s: %+v", conversationID, record.Entries)
		}
	}
}
