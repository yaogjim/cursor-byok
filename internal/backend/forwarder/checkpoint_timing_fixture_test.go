package forwarder

// AC-3 基线时序夹具：在修改前的代码上固定 checkpoint 发布与恢复语义。
// 链路使用真实 connect HTTP BidiAppend（kv_result ACK）与 RunSSE；只有需要
// 制造确定性竞争时才使用现有 actor 测试钩子与短 timer，不新增生产钩子。

import (
	"context"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/gen/agentv1"
	"cursor/gen/aiserverv1"
	"cursor/internal/observability"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
)

const (
	checkpointTimingAppendPath = "/aiserver.v1.BidiService/BidiAppend"
	checkpointTimingRunSSEPath = "/agent.v1.AgentService/RunSSE"
)

type checkpointTimingCapture struct {
	mu     sync.Mutex
	events []observability.Capture
}

func (capture *checkpointTimingCapture) Record(_ context.Context, value observability.Capture) bool {
	capture.mu.Lock()
	capture.events = append(capture.events, value)
	capture.mu.Unlock()
	return true
}

func (capture *checkpointTimingCapture) byEvent(name string) []observability.Capture {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	matched := make([]observability.Capture, 0, len(capture.events))
	for _, event := range capture.events {
		if event.Event.Event == name {
			matched = append(matched, event)
		}
	}
	return matched
}

type checkpointTimingFixture struct {
	t            *testing.T
	service      *Service
	stream       *ActiveStream
	capture      *checkpointTimingCapture
	server       *httptest.Server
	appendClient *connect.Client[aiserverv1.BidiAppendRequest, aiserverv1.BidiAppendResponse]
	seqno        int64

	sseMu     sync.Mutex
	sseCancel context.CancelFunc
	sseDone   chan struct{}
}

func newCheckpointTimingFixture(t *testing.T) *checkpointTimingFixture {
	t.Helper()
	service, stream, _ := testCheckpointBlobProjection(t)
	service.appendSeq = newAppendSequenceTracker()
	capture := &checkpointTimingCapture{}
	service.debug = newDebugRecorder(t.TempDir(), service.broker, debugRecorderTestConfig("basic"), capture)
	t.Cleanup(service.debug.Close)

	mux := http.NewServeMux()
	mux.Handle(checkpointTimingAppendPath, connect.NewUnaryHandler(checkpointTimingAppendPath, service.BidiAppend))
	mux.Handle(checkpointTimingRunSSEPath, connect.NewServerStreamHandler(checkpointTimingRunSSEPath, service.RunSSE))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	fixture := &checkpointTimingFixture{
		t:       t,
		service: service,
		stream:  stream,
		capture: capture,
		server:  server,
	}
	fixture.appendClient = connect.NewClient[aiserverv1.BidiAppendRequest, aiserverv1.BidiAppendResponse](
		server.Client(), server.URL+checkpointTimingAppendPath,
	)
	t.Cleanup(fixture.stopSubscriber)
	t.Cleanup(func() {
		service.setActorCommandTestHook(nil)
		service.broker.CancelActiveProviders("fixture cleanup")
		stream.mu.Lock()
		done, status := stream.ActorDone, stream.Status
		stream.mu.Unlock()
		if done != nil && !isTerminalStreamStatus(status) {
			_ = service.dispatchInboundIntent(InboundIntent{Kind: "cancel", RequestID: stream.RequestID, CancelReason: "fixture cleanup"})
		}
		if done != nil {
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Error("stream actor did not stop")
			}
		}
	})
	return fixture
}

// subscribe 通过真实 HTTP RunSSE 订阅当前 request，并返回每条下行消息的通道。
// 每次重连都会从 backlog 游标 0 重放，模拟活跃流短暂断开后的恢复。
func (fixture *checkpointTimingFixture) subscribe() (<-chan *agentv1.AgentServerMessage, context.CancelFunc) {
	fixture.t.Helper()
	fixture.stopSubscriber()
	ctx, cancel := context.WithCancel(context.Background())
	client := connect.NewClient[aiserverv1.BidiRequestId, agentv1.AgentServerMessage](
		fixture.server.Client(), fixture.server.URL+checkpointTimingRunSSEPath,
	)
	sse, err := client.CallServerStream(ctx, connect.NewRequest(&aiserverv1.BidiRequestId{RequestId: fixture.stream.RequestID}))
	if err != nil {
		cancel()
		fixture.t.Fatalf("RunSSE subscribe failed: %v", err)
	}
	messages := make(chan *agentv1.AgentServerMessage, 512)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(messages)
		for sse.Receive() {
			if message := sse.Msg(); message != nil {
				messages <- message
			}
		}
		_ = sse.Close()
	}()
	fixture.sseMu.Lock()
	fixture.sseCancel = cancel
	fixture.sseDone = done
	fixture.sseMu.Unlock()
	return messages, cancel
}

func (fixture *checkpointTimingFixture) stopSubscriber() {
	fixture.sseMu.Lock()
	cancel := fixture.sseCancel
	done := fixture.sseDone
	fixture.sseCancel = nil
	fixture.sseDone = nil
	fixture.sseMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}

func (fixture *checkpointTimingFixture) queueProjection(projection *CheckpointProjection, completion *pendingTurnCompletion) {
	fixture.t.Helper()
	if err := fixture.service.queueCheckpointProjectionWithTerminal(
		fixture.stream, projection, successfulCheckpointTerminalAction(completion),
	); err != nil {
		fixture.t.Fatalf("queueCheckpointProjectionWithTerminal() error = %v", err)
	}
}

// collectSetBlobs 收集下行 SetBlob，直到静默 quiet 或超时。
func (fixture *checkpointTimingFixture) collectSetBlobs(messages <-chan *agentv1.AgentServerMessage, quiet time.Duration) []uint32 {
	fixture.t.Helper()
	ids := make([]uint32, 0, 4)
	deadline := time.After(5 * time.Second)
	for {
		select {
		case message, ok := <-messages:
			if !ok {
				return ids
			}
			if args := message.GetKvServerMessage().GetSetBlobArgs(); args != nil {
				ids = append(ids, message.GetKvServerMessage().GetId())
				continue
			}
			if message.GetConversationCheckpointUpdate() != nil {
				fixture.t.Fatalf("checkpoint published before all Blob acknowledgements")
			}
		case <-time.After(quiet):
			return ids
		case <-deadline:
			fixture.t.Fatalf("timed out collecting SetBlob messages (got %d)", len(ids))
		}
	}
}

// drainMessages 在给定窗口内收集消息，用于断言“没有提前发布”。
func (fixture *checkpointTimingFixture) drainMessages(messages <-chan *agentv1.AgentServerMessage, window time.Duration) []*agentv1.AgentServerMessage {
	fixture.t.Helper()
	collected := make([]*agentv1.AgentServerMessage, 0, 4)
	deadline := time.After(window)
	for {
		select {
		case message, ok := <-messages:
			if !ok {
				return collected
			}
			collected = append(collected, message)
		case <-deadline:
			return collected
		}
	}
}

func (fixture *checkpointTimingFixture) waitForCheckpoint(messages <-chan *agentv1.AgentServerMessage, timeout time.Duration) *agentv1.ConversationStateStructure {
	fixture.t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case message, ok := <-messages:
			if !ok {
				fixture.t.Fatalf("RunSSE ended before checkpoint publish")
			}
			if checkpoint := message.GetConversationCheckpointUpdate(); checkpoint != nil {
				return checkpoint
			}
			if message.GetKvServerMessage().GetSetBlobArgs() != nil {
				continue
			}
			if message.GetInteractionUpdate().GetTurnEnded() != nil {
				fixture.t.Fatalf("turn ended before checkpoint publish")
			}
		case <-deadline:
			fixture.t.Fatalf("timed out waiting for checkpoint")
		}
	}
}

func (fixture *checkpointTimingFixture) nextAppendSeq() int64 {
	fixture.seqno++
	return fixture.seqno
}

func (fixture *checkpointTimingFixture) ackViaHTTP(blobRequestID uint32) error {
	return fixture.appendViaHTTP(checkpointTimingBlobACKPayload(blobRequestID))
}

func (fixture *checkpointTimingFixture) appendViaHTTP(payload []byte) error {
	fixture.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := fixture.appendClient.CallUnary(ctx, connect.NewRequest(&aiserverv1.BidiAppendRequest{
		RequestId:   &aiserverv1.BidiRequestId{RequestId: fixture.stream.RequestID},
		AppendSeqno: fixture.nextAppendSeq(),
		Data:        hex.EncodeToString(payload),
	}))
	return err
}

func checkpointTimingBlobACKPayload(blobRequestID uint32) []byte {
	payload, err := proto.Marshal(&agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_KvClientMessage{
		KvClientMessage: &agentv1.KvClientMessage{
			Id:      blobRequestID,
			Message: &agentv1.KvClientMessage_SetBlobResult{SetBlobResult: &agentv1.SetBlobResult{}},
		},
	}})
	if err != nil {
		panic(err)
	}
	return payload
}

func checkpointTimingBlobRejectPayload(blobRequestID uint32) []byte {
	payload, err := proto.Marshal(&agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_KvClientMessage{
		KvClientMessage: &agentv1.KvClientMessage{
			Id: blobRequestID,
			Message: &agentv1.KvClientMessage_SetBlobResult{SetBlobResult: &agentv1.SetBlobResult{
				Error: &agentv1.Error{Message: "synthetic rejection"},
			}},
		},
	}})
	if err != nil {
		panic(err)
	}
	return payload
}

func checkpointTimingCancelPayload(reason string) []byte {
	payload, err := proto.Marshal(&agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_ConversationAction{
		ConversationAction: &agentv1.ConversationAction{Action: &agentv1.ConversationAction_CancelAction{
			CancelAction: &agentv1.CancelAction{Reason: reason},
		}},
	}})
	if err != nil {
		panic(err)
	}
	return payload
}

func checkpointTimingEventsAfter(capture []observability.Capture, cursor int) []observability.Capture {
	if cursor >= len(capture) {
		return nil
	}
	return capture[cursor:]
}

// TestCheckpointTimingFixtureFullACKThroughHTTP 固定正常路径：全部 Blob 经真实
// BidiAppend 确认前不发布；确认后、终态前恰好一份快照，且终态只出现一次。
func TestCheckpointTimingFixtureFullACKThroughHTTP(t *testing.T) {
	fixture := newCheckpointTimingFixture(t)
	conversation, _, _, err := fixture.service.snapshotCheckpointConversation(fixture.stream)
	if err != nil {
		t.Fatalf("snapshotCheckpointConversation() error = %v", err)
	}
	projection, err := fixture.service.projector.ProjectCheckpointProjection(conversation)
	if err != nil {
		t.Fatalf("ProjectCheckpointProjection() error = %v", err)
	}
	if len(projection.Blobs) < 2 {
		t.Fatalf("projection blobs = %d, want >= 2", len(projection.Blobs))
	}
	messages, _ := fixture.subscribe()
	completion := &pendingTurnCompletion{RequestID: fixture.stream.RequestID, Usage: turnUsageSnapshot{InputTokens: 11, OutputTokens: 7}}
	fixture.queueProjection(projection, completion)

	blobIDs := fixture.collectSetBlobs(messages, 100*time.Millisecond)
	if len(blobIDs) != len(projection.Blobs) {
		t.Fatalf("SetBlob messages = %d, want %d", len(blobIDs), len(projection.Blobs))
	}
	if events := fixture.drainMessages(messages, 100*time.Millisecond); len(events) != 0 {
		t.Fatalf("published %d messages before any acknowledgement", len(events))
	}

	for _, blobID := range blobIDs[:len(blobIDs)-1] {
		if err := fixture.ackViaHTTP(blobID); err != nil {
			t.Fatalf("partial ACK BidiAppend failed: %v", err)
		}
	}
	if events := fixture.drainMessages(messages, 100*time.Millisecond); len(events) != 0 {
		t.Fatalf("published %d messages after partial acknowledgement", len(events))
	}

	lastBlobID := blobIDs[len(blobIDs)-1]
	if err := fixture.ackViaHTTP(lastBlobID); err != nil {
		t.Fatalf("final ACK BidiAppend failed: %v", err)
	}
	state := fixture.waitForCheckpoint(messages, 5*time.Second)
	if state == nil {
		t.Fatal("checkpoint carried no state")
	}
	order := make([]string, 0, 3)
	order = append(order, "checkpoint")
	terminalDeadline := time.After(5 * time.Second)
terminalOrderLoop:
	for {
		select {
		case message, ok := <-messages:
			if !ok {
				t.Fatalf("RunSSE ended without turn_ended; order = %v", order)
			}
			if message.GetInteractionUpdate().GetTurnEnded() != nil {
				order = append(order, "turn_ended")
				break terminalOrderLoop
			}
			if message.GetKvServerMessage().GetSetBlobArgs() != nil {
				continue
			}
			if message.GetConversationCheckpointUpdate() != nil {
				order = append(order, "checkpoint_duplicate")
			}
		case <-terminalDeadline:
			t.Fatalf("timed out waiting for turn_ended; order = %v", order)
		}
	}
	if len(order) != 2 || order[0] != "checkpoint" || order[1] != "turn_ended" {
		t.Fatalf("terminal order = %v, want checkpoint -> turn_ended", order)
	}

	// 重复/迟到 ACK 不再发布快照或终态。
	if err := fixture.ackViaHTTP(lastBlobID); err != nil {
		t.Fatalf("duplicate ACK BidiAppend failed: %v", err)
	}
	for _, message := range fixture.drainMessages(messages, 200*time.Millisecond) {
		if message.GetConversationCheckpointUpdate() != nil || message.GetInteractionUpdate().GetTurnEnded() != nil {
			t.Fatalf("duplicate ACK republished terminal state: %#v", message)
		}
	}
}

// TestCheckpointTimingFixtureTimeoutWinsOverQueuedACK 固定“ACK 已进入服务端但排在
// actor/timer 之后”的竞争：短 timer 先到期时只跳过本轮快照，迟到 ACK 记 unmatched。
func TestCheckpointTimingFixtureTimeoutWinsOverQueuedACK(t *testing.T) {
	fixture := newCheckpointTimingFixture(t)
	conversation, _, _, err := fixture.service.snapshotCheckpointConversation(fixture.stream)
	if err != nil {
		t.Fatalf("snapshotCheckpointConversation() error = %v", err)
	}
	projection, err := fixture.service.projector.ProjectCheckpointProjection(conversation)
	if err != nil {
		t.Fatalf("ProjectCheckpointProjection() error = %v", err)
	}
	mailbox, _, err := fixture.service.ensureStreamActor(fixture.stream)
	if err != nil {
		t.Fatalf("ensureStreamActor() error = %v", err)
	}
	messages, _ := fixture.subscribe()

	// 用一个 metadata 命令占住 actor；后续 timer 与 ACK 只能排队。
	blocked := make(chan struct{})
	release := make(chan struct{})
	var blockOnce sync.Once
	fixture.service.setActorCommandTestHook(func(stream *ActiveStream, command streamCommand) {
		if command.Kind != streamCommandMetadata {
			return
		}
		blockOnce.Do(func() {
			close(blocked)
			<-release
		})
	})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	if err := fixture.service.postStreamCommandAsync(fixture.stream, streamCommand{
		Kind: streamCommandMetadata,
		Intent: InboundIntent{
			Kind:           "metadata",
			RequestID:      fixture.stream.RequestID,
			ConversationID: fixture.stream.ConversationID,
		},
	}); err != nil {
		t.Fatalf("post blocking metadata: %v", err)
	}
	select {
	case <-blocked:
	case <-time.After(2 * time.Second):
		t.Fatal("actor was not occupied by the blocking metadata command")
	}

	fixture.queueProjection(projection, nil)
	blobIDs := fixture.collectSetBlobs(messages, 100*time.Millisecond)
	if len(blobIDs) == 0 {
		t.Fatal("no SetBlob messages queued")
	}
	fixture.service.scheduleStreamTimer(
		fixture.stream,
		providerTimerKey(streamTimerCheckpointBlobs, ""),
		50*time.Millisecond,
		streamTimerCheckpointBlobs,
		"",
		0,
		"fixture short checkpoint timer",
	)
	time.Sleep(80 * time.Millisecond)
	// 确认短 timer 已经入队，再让 ACK 入队，保证 actor 恢复后 timer 先于 ACK 执行。
	waitMailboxDepth(t, mailbox, 1)

	ackErr := make(chan error, 1)
	go func() {
		ackErr <- fixture.ackViaHTTP(blobIDs[0])
	}()
	waitMailboxDepth(t, mailbox, 2)
	close(release)
	if err := <-ackErr; err != nil {
		t.Fatalf("late ACK BidiAppend failed: %v", err)
	}

	for _, message := range fixture.drainMessages(messages, 200*time.Millisecond) {
		if message.GetConversationCheckpointUpdate() != nil {
			t.Fatal("timeout published an incomplete checkpoint")
		}
	}
	timeouts := fixture.capture.byEvent("checkpoint_blob_timeout")
	if len(timeouts) != 1 {
		t.Fatalf("checkpoint_blob_timeout events = %d, want 1", len(timeouts))
	}
	results := fixture.capture.byEvent("checkpoint_blob_result")
	if len(results) == 0 {
		t.Fatal("late ACK produced no checkpoint_blob_result event")
	}
	last := results[len(results)-1]
	if got := checkpointTestFieldString(last.Event, "checkpoint_result"); got != "unmatched" {
		t.Fatalf("late ACK result = %q, want unmatched", got)
	}
	fixture.stream.mu.Lock()
	pending := fixture.stream.PendingCheckpoint != nil
	writes := len(fixture.stream.PendingCheckpointBlobWrites)
	_, timerAlive := fixture.stream.TimerTokens[providerTimerKey(streamTimerCheckpointBlobs, "")]
	fixture.stream.mu.Unlock()
	if pending || writes != 0 || timerAlive {
		t.Fatalf("timeout cleanup pending=%v writes=%d timer_alive=%v", pending, writes, timerAlive)
	}
}

// TestCheckpointTimingFixtureNewProjectionInvalidatesOldTimer 固定新投影重置同一
// timer key 的 token 后，旧 timer 到期不得清空新投影。
func TestCheckpointTimingFixtureNewProjectionInvalidatesOldTimer(t *testing.T) {
	fixture := newCheckpointTimingFixture(t)
	conversation, _, _, err := fixture.service.snapshotCheckpointConversation(fixture.stream)
	if err != nil {
		t.Fatalf("snapshotCheckpointConversation() error = %v", err)
	}
	projectionA, err := fixture.service.projector.ProjectCheckpointProjection(conversation)
	if err != nil {
		t.Fatalf("projection A error = %v", err)
	}
	messages, _ := fixture.subscribe()
	fixture.queueProjection(projectionA, nil)
	blobIDsA := fixture.collectSetBlobs(messages, 100*time.Millisecond)
	if len(blobIDsA) == 0 {
		t.Fatal("projection A dispatched no SetBlob messages")
	}
	fixture.service.scheduleStreamTimer(
		fixture.stream,
		providerTimerKey(streamTimerCheckpointBlobs, ""),
		50*time.Millisecond,
		streamTimerCheckpointBlobs,
		"",
		0,
		"fixture stale timer",
	)

	updated := cloneConversationFile(conversation)
	updated.Entries = append(updated.Entries, newAssistantTextEntry(1, fixture.stream.RequestID, "second projection", "", ""))
	projectionB, err := fixture.service.projector.ProjectCheckpointProjection(updated)
	if err != nil {
		t.Fatalf("projection B error = %v", err)
	}
	if err := fixture.service.replaceCheckpointConversation(fixture.stream, updated); err != nil {
		t.Fatalf("replaceCheckpointConversation() error = %v", err)
	}
	fixture.queueProjection(projectionB, nil)
	blobIDsB := fixture.collectSetBlobs(messages, 100*time.Millisecond)

	time.Sleep(100 * time.Millisecond)
	if timeouts := fixture.capture.byEvent("checkpoint_blob_timeout"); len(timeouts) != 0 {
		t.Fatalf("stale timer timed out the new projection: %#v", timeouts)
	}
	fixture.stream.mu.Lock()
	pending := fixture.stream.PendingCheckpoint != nil
	fixture.stream.mu.Unlock()
	if !pending {
		t.Fatal("stale timer cleared the new projection")
	}

	allIDs := append(append([]uint32(nil), blobIDsA...), blobIDsB...)
	seen := make(map[uint32]struct{}, len(allIDs))
	for _, blobID := range allIDs {
		if _, exists := seen[blobID]; exists {
			continue
		}
		seen[blobID] = struct{}{}
		if err := fixture.ackViaHTTP(blobID); err != nil {
			t.Fatalf("ACK blob %d failed: %v", blobID, err)
		}
	}
	fixture.waitForCheckpoint(messages, 5*time.Second)
	if timeouts := fixture.capture.byEvent("checkpoint_blob_timeout"); len(timeouts) != 0 {
		t.Fatalf("checkpoint publish raced with a timer timeout: %#v", timeouts)
	}
}

// TestCheckpointTimingFixtureRejectedBlobSkipsSnapshot 固定客户端拒绝必需 Blob 时
// 不发布不完整快照，终态仍只执行一次。
func TestCheckpointTimingFixtureRejectedBlobSkipsSnapshot(t *testing.T) {
	fixture := newCheckpointTimingFixture(t)
	conversation, _, _, err := fixture.service.snapshotCheckpointConversation(fixture.stream)
	if err != nil {
		t.Fatalf("snapshotCheckpointConversation() error = %v", err)
	}
	projection, err := fixture.service.projector.ProjectCheckpointProjection(conversation)
	if err != nil {
		t.Fatalf("ProjectCheckpointProjection() error = %v", err)
	}
	messages, _ := fixture.subscribe()
	completion := &pendingTurnCompletion{RequestID: fixture.stream.RequestID, Usage: turnUsageSnapshot{InputTokens: 3, OutputTokens: 2}}
	fixture.queueProjection(projection, completion)
	blobIDs := fixture.collectSetBlobs(messages, 100*time.Millisecond)
	if len(blobIDs) < 2 {
		t.Fatalf("SetBlob messages = %d, want >= 2", len(blobIDs))
	}
	for _, blobID := range blobIDs[:len(blobIDs)-1] {
		if err := fixture.ackViaHTTP(blobID); err != nil {
			t.Fatalf("ACK blob %d failed: %v", blobID, err)
		}
	}
	if err := fixture.appendViaHTTP(checkpointTimingBlobRejectPayload(blobIDs[len(blobIDs)-1])); err != nil {
		t.Fatalf("reject BidiAppend failed: %v", err)
	}
	for _, message := range fixture.drainMessages(messages, 200*time.Millisecond) {
		if message.GetConversationCheckpointUpdate() != nil {
			t.Fatal("rejected Blob still published a checkpoint")
		}
	}
	rejected := fixture.capture.byEvent("checkpoint_blob_result")
	if len(rejected) == 0 || checkpointTestFieldString(rejected[len(rejected)-1].Event, "checkpoint_result") != "rejected" {
		t.Fatalf("checkpoint_blob_result = %#v, want rejected", rejected)
	}
	fixture.stream.mu.Lock()
	pending := fixture.stream.PendingCheckpoint != nil
	writes := len(fixture.stream.PendingCheckpointBlobWrites)
	fixture.stream.mu.Unlock()
	if pending || writes != 0 {
		t.Fatalf("rejection cleanup pending=%v writes=%d", pending, writes)
	}
}

// TestCheckpointTimingFixtureCancelDiscardsSnapshot 固定取消后不发布快照且终态只出现一次。
func TestCheckpointTimingFixtureCancelDiscardsSnapshot(t *testing.T) {
	fixture := newCheckpointTimingFixture(t)
	conversation, _, _, err := fixture.service.snapshotCheckpointConversation(fixture.stream)
	if err != nil {
		t.Fatalf("snapshotCheckpointConversation() error = %v", err)
	}
	projection, err := fixture.service.projector.ProjectCheckpointProjection(conversation)
	if err != nil {
		t.Fatalf("ProjectCheckpointProjection() error = %v", err)
	}
	messages, _ := fixture.subscribe()
	completion := &pendingTurnCompletion{RequestID: fixture.stream.RequestID, Usage: turnUsageSnapshot{InputTokens: 5, OutputTokens: 1}}
	fixture.queueProjection(projection, completion)
	blobIDs := fixture.collectSetBlobs(messages, 100*time.Millisecond)
	if len(blobIDs) == 0 {
		t.Fatal("no SetBlob messages queued")
	}
	if err := fixture.appendViaHTTP(checkpointTimingCancelPayload("fixture cancel")); err != nil {
		t.Fatalf("cancel BidiAppend failed: %v", err)
	}
	collected := fixture.drainMessages(messages, 300*time.Millisecond)
	checkpoints := 0
	turnEnded := 0
	for _, message := range collected {
		if message.GetConversationCheckpointUpdate() != nil {
			checkpoints++
		}
		if message.GetInteractionUpdate().GetTurnEnded() != nil {
			turnEnded++
		}
	}
	if checkpoints != 0 {
		t.Fatalf("cancel published %d checkpoints, want 0", checkpoints)
	}
	if turnEnded > 1 {
		t.Fatalf("cancel published %d turn_ended events, want <= 1", turnEnded)
	}
	canceled := fixture.capture.byEvent("checkpoint_blob_canceled")
	if len(canceled) == 0 {
		t.Fatal("cancel produced no checkpoint_blob_canceled event")
	}
	fixture.stream.mu.Lock()
	pending := fixture.stream.PendingCheckpoint != nil
	writes := len(fixture.stream.PendingCheckpointBlobWrites)
	fixture.stream.mu.Unlock()
	if pending || writes != 0 {
		t.Fatalf("cancel cleanup pending=%v writes=%d", pending, writes)
	}
	// 迟到的 ACK 不得复活快照。
	if err := fixture.ackViaHTTP(blobIDs[0]); err != nil {
		t.Fatalf("late ACK after cancel failed: %v", err)
	}
	for _, message := range fixture.drainMessages(messages, 200*time.Millisecond) {
		if message.GetConversationCheckpointUpdate() != nil || message.GetInteractionUpdate().GetTurnEnded() != nil {
			t.Fatalf("late ACK after cancel republished terminal state: %#v", message)
		}
	}
}

// TestCheckpointTimingFixtureReconnectReplaysBacklog 固定活跃流短暂断开后重连：
// 重连只重放 backlog，不提前发布；补齐 ACK 后仍只发布一份快照。
func TestCheckpointTimingFixtureReconnectReplaysBacklog(t *testing.T) {
	fixture := newCheckpointTimingFixture(t)
	conversation, _, _, err := fixture.service.snapshotCheckpointConversation(fixture.stream)
	if err != nil {
		t.Fatalf("snapshotCheckpointConversation() error = %v", err)
	}
	projection, err := fixture.service.projector.ProjectCheckpointProjection(conversation)
	if err != nil {
		t.Fatalf("ProjectCheckpointProjection() error = %v", err)
	}
	messages, cancel := fixture.subscribe()
	fixture.queueProjection(projection, nil)
	firstIDs := fixture.collectSetBlobs(messages, 100*time.Millisecond)
	if len(firstIDs) == 0 {
		t.Fatal("no SetBlob messages before disconnect")
	}
	cancel()
	fixture.stopSubscriber()

	reconnected, _ := fixture.subscribe()
	replayedIDs := fixture.collectSetBlobs(reconnected, 200*time.Millisecond)
	if len(replayedIDs) != len(firstIDs) {
		t.Fatalf("replayed SetBlob = %d, want %d", len(replayedIDs), len(firstIDs))
	}
	for index := range firstIDs {
		if replayedIDs[index] != firstIDs[index] {
			t.Fatalf("replayed Blob ID at %d = %d, want %d", index, replayedIDs[index], firstIDs[index])
		}
	}
	for _, blobID := range replayedIDs {
		if err := fixture.ackViaHTTP(blobID); err != nil {
			t.Fatalf("ACK after reconnect failed: %v", err)
		}
	}
	fixture.waitForCheckpoint(reconnected, 5*time.Second)
}

// TestCheckpointTimingFixturePublishFailureSkipsSnapshot 用现有 broker 能力制造
// 发布目标缺失：服务端 broker.Publish 失败进入 checkpoint 同步失败降级，不发布快照。
// 说明：真实 HTTP RunSSE 的 Send 失败是订阅侧传输错误，不进入该同步失败分支；
// 本用例只覆盖 broker.Publish 失败，两者不等价。发送失败由
// runsse_send_failure_test.go 的 TestRunSSESendFailureClosesConnectionAndKeepsOtherSessionsIntact
// 经响应写端单独注入。
func TestCheckpointTimingFixturePublishFailureSkipsSnapshot(t *testing.T) {
	fixture := newCheckpointTimingFixture(t)
	conversation, _, _, err := fixture.service.snapshotCheckpointConversation(fixture.stream)
	if err != nil {
		t.Fatalf("snapshotCheckpointConversation() error = %v", err)
	}
	projection, err := fixture.service.projector.ProjectCheckpointProjection(conversation)
	if err != nil {
		t.Fatalf("ProjectCheckpointProjection() error = %v", err)
	}
	if err := fixture.service.broker.Complete(fixture.stream.RequestID, "", ""); err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if !fixture.service.broker.RemoveIfIdle(fixture.stream.RequestID) {
		t.Fatal("terminal stream was not removable")
	}
	err = fixture.service.queueCheckpointProjectionWithTerminal(
		fixture.stream, projection, successfulCheckpointTerminalAction(&pendingTurnCompletion{RequestID: fixture.stream.RequestID}),
	)
	if err == nil {
		t.Fatal("queueCheckpointProjectionWithTerminal() succeeded without a publish target")
	}
	if !strings.Contains(err.Error(), "request is not active") {
		t.Fatalf("publish failure = %v, want request is not active", err)
	}
	skipped := fixture.capture.byEvent("checkpoint_blob_sync_skipped")
	if len(skipped) != 1 {
		t.Fatalf("checkpoint_blob_sync_skipped = %d, want 1", len(skipped))
	}
	fixture.stream.mu.Lock()
	pending := fixture.stream.PendingCheckpoint != nil
	writes := len(fixture.stream.PendingCheckpointBlobWrites)
	fixture.stream.mu.Unlock()
	if pending || writes != 0 {
		t.Fatalf("publish failure cleanup pending=%v writes=%d", pending, writes)
	}
}

func waitMailboxDepth(t *testing.T, mailbox <-chan streamCommandEnvelope, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for len(mailbox) < want {
		if time.Now().After(deadline) {
			t.Fatalf("actor mailbox depth = %d, want >= %d", len(mailbox), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
