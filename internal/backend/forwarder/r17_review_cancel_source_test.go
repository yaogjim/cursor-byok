package forwarder

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cursor/gen/agentv1"
)

// 本文件是 WP-03 / FIX-02 的验收测试：跨请求取消在最终选择目标时固定 expected 对象与 source，
// 快照后、入队前由实例级锁外 stage 暂停；替换会话、删除重建、同会话换代都不得取消新任务，
// 未换代对照仍必须取消一次，ctx 已取消仍必须投递已捕获目标。

func r17CancelSeedInFlight(t *testing.T, harness *r17Harness, requestID string, conversationID string) (*ActiveStream, *atomic.Int32) {
	t.Helper()
	if _, err := harness.store.CreateConversation(conversationID, agentv1.AgentMode_AGENT_MODE_AGENT, "", "", ""); err != nil {
		t.Fatalf("CreateConversation(%q) error = %v", conversationID, err)
	}
	conversation, err := harness.reopenStore().LoadConversation(conversationID)
	if err != nil || conversation == nil {
		t.Fatalf("LoadConversation(%q) = %v, %v", conversationID, conversation, err)
	}
	stream, err := harness.service.broker.OpenStream(
		requestID, conversationID, 1, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "seeded old task",
	)
	if err != nil || stream == nil {
		t.Fatalf("OpenStream(%q) error = %v", requestID, err)
	}
	if err := harness.service.replaceCheckpointConversation(stream, conversation); err != nil {
		t.Fatalf("replaceCheckpointConversation(%q) error = %v", requestID, err)
	}
	var cancelCalls atomic.Int32
	stream.mu.Lock()
	stream.Status = StreamStatusStreaming
	stream.Phase = TurnPhaseProviderRunning
	stream.ProviderActive = true
	stream.ProviderCancel = func() { cancelCalls.Add(1) }
	stream.mu.Unlock()
	return stream, &cancelCalls
}

// r17CancelDecorateActiveReplacement 把捕获点之后创建/换代的流标记成另一个仍在进行的新任务；
// 返回一个可观察其 ProviderCancel 调用次数的计数器（已有 ProviderCancel 时保留原闭包）。
func r17CancelDecorateActiveReplacement(t *testing.T, stream *ActiveStream, marker string) *atomic.Int32 {
	t.Helper()
	r17ReviewDecorateReplacement(t, stream, marker)
	var cancelCalls atomic.Int32
	stream.mu.Lock()
	if stream.ProviderCancel == nil {
		stream.ProviderCancel = func() { cancelCalls.Add(1) }
	}
	stream.Status = StreamStatusStreaming
	stream.Phase = TurnPhaseProviderRunning
	stream.ProviderActive = true
	stream.mu.Unlock()
	return &cancelCalls
}

func r17CancelHistoryForRequest(t *testing.T, harness *r17Harness, conversationID string, requestID string) (interrupted int, canceled int) {
	t.Helper()
	conversation, err := harness.reopenStore().LoadConversation(conversationID)
	if err != nil || conversation == nil {
		return 0, 0
	}
	for _, entry := range conversation.Entries {
		if strings.TrimSpace(entry.RequestID) != strings.TrimSpace(requestID) {
			continue
		}
		if strings.HasPrefix(entry.IdempotencyKey, "provider-interrupted-output:") {
			interrupted++
		}
		if entry.Kind == "metadata" && r17MetadataValue(entry, "control", "status") == "canceled" {
			canceled++
		}
	}
	return interrupted, canceled
}

func r17CancelEndEvents(stream *ActiveStream) int {
	if stream == nil {
		return 0
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	count := 0
	for _, event := range stream.Backlog {
		if event.End && event.TerminalErrorCode == "canceled" {
			count++
		}
	}
	return count
}

func r17CancelStreamState(stream *ActiveStream) (status StreamStatus, phase TurnPhase) {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.Status, stream.Phase
}

// r17CancelStopStreamActor 在用例结束后终止仍存活的种子流 actor，避免留下空闲 goroutine。
func r17CancelStopStreamActor(t *testing.T, harness *r17Harness, expected *ActiveStream) {
	t.Helper()
	if harness == nil || harness.service == nil || harness.service.broker == nil || expected == nil {
		return
	}
	current, ok := harness.service.broker.Get(expected.RequestID)
	if !ok || current != expected {
		return
	}
	_ = harness.service.broker.Cancel(expected.RequestID, "r17 wp-03 cleanup")
	_ = harness.service.postStreamCommandAsync(expected, streamCommand{
		Kind:   streamCommandCancel,
		Intent: InboundIntent{Kind: "cancel", RequestID: expected.RequestID, CancelReason: "r17 wp-03 cleanup"},
	})
}

type r17CancelCapture struct {
	expected *ActiveStream
	source   streamSource
}

func r17CancelStartNewRun(t *testing.T, harness *r17Harness, requestID string, conversationID string) <-chan error {
	t.Helper()
	payload := runPayload(t, conversationID, "run-"+requestID, "msg-"+requestID, "newer task question")
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, payload))
		done <- err
	}()
	return done
}

func r17CancelReleaseAndWait(t *testing.T, harness *r17Harness, gate *r17Gate, newRunDone <-chan error, keepRequestID string) {
	t.Helper()
	gate.open()
	select {
	case err := <-newRunDone:
		if err != nil {
			t.Fatalf("newer BidiAppend error = %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("newer BidiAppend did not finish after release")
	}
	r17WaitTerminal(t, harness, keepRequestID)
}

// TestR17ReviewCrossRequestCancelKeepsCapturedSource 覆盖真实 BidiAppend 派发的新 run 触发跨请求取消，
// 在最终快照完成、尚未入队时暂停并替换目标：同对象换 B、删除重建、同会话新代都不得取消替换任务。
func TestR17ReviewCrossRequestCancelKeepsCapturedSource(t *testing.T) {
	const (
		conversationA = "conv-r17-cancel-a"
		conversationB = "conv-r17-cancel-b"
		targetRequest = "req-r17-cancel-target"
		keepRequest   = "req-r17-cancel-keep"
	)

	t.Run("same_object_switches_to_other_conversation", func(t *testing.T) {
		harness := newR17Harness(t)
		oldStream, oldCancelCalls := r17CancelSeedInFlight(t, harness, targetRequest, conversationA)
		oldGeneration := currentStreamGeneration(oldStream)
		gate := newR17Gate(t)
		captured := make(chan r17CancelCapture, 1)
		harness.service.setCancelTargetCapturedTestHook(func(expected *ActiveStream, source streamSource) {
			select {
			case captured <- r17CancelCapture{expected: expected, source: source}:
			default:
			}
			gate.arrive()
		})
		t.Cleanup(func() { harness.service.setCancelTargetCapturedTestHook(nil) })

		newRunDone := r17CancelStartNewRun(t, harness, keepRequest, conversationA)
		gate.waitEntered(t, "cross-request cancel did not reach captured target stage")
		var capture r17CancelCapture
		select {
		case capture = <-captured:
		default:
			t.Fatal("cancel target stage did not expose captured target")
		}
		if capture.expected != oldStream {
			t.Fatal("captured target is not the selected old stream")
		}
		if !capture.source.bound || capture.source.generation != oldGeneration {
			t.Fatalf("captured source = %+v, want bound generation %d", capture.source, oldGeneration)
		}

		replacement, err := harness.service.broker.OpenStream(
			targetRequest, conversationB, 1, "model-b", "model-b-name",
			agentv1.AgentMode_AGENT_MODE_PLAN, "replacement task b",
		)
		if err != nil || replacement == nil {
			gate.open()
			t.Fatalf("OpenStream(same object B) error = %v", err)
		}
		if replacement != oldStream {
			gate.open()
			t.Fatal("same-object conversation switch replaced the stream pointer")
		}
		if got := currentStreamGeneration(oldStream); got != oldGeneration {
			gate.open()
			t.Fatalf("same-object conversation switch generation = %d, want %d", got, oldGeneration)
		}
		replacementCancelCalls := r17CancelDecorateActiveReplacement(t, replacement, "same-object-b")
		before := r17ReviewSnapshotOf(replacement)
		t.Cleanup(func() { r17CancelStopStreamActor(t, harness, replacement) })

		r17CancelReleaseAndWait(t, harness, gate, newRunDone, keepRequest)
		r17ReviewAssertSnapshotUnchanged(t, "same-object conversation switch", before, r17ReviewSnapshotOf(replacement))
		if got := replacementCancelCalls.Load(); got != 0 {
			t.Fatalf("replacement ProviderCancel calls = %d, want 0", got)
		}
		if got := oldCancelCalls.Load(); got != 0 {
			t.Fatalf("old ProviderCancel calls = %d, want 0", got)
		}
		if interrupted, canceled := r17CancelHistoryForRequest(t, harness, conversationB, targetRequest); interrupted != 0 || canceled != 0 {
			t.Fatalf("conversation B cancel history = interrupted %d canceled %d, want 0", interrupted, canceled)
		}
	})

	t.Run("deleted_and_recreated", func(t *testing.T) {
		harness := newR17Harness(t)
		oldStream, _ := r17CancelSeedInFlight(t, harness, targetRequest, conversationA)
		oldGeneration := currentStreamGeneration(oldStream)
		gate := newR17Gate(t)
		captured := make(chan r17CancelCapture, 1)
		harness.service.setCancelTargetCapturedTestHook(func(expected *ActiveStream, source streamSource) {
			select {
			case captured <- r17CancelCapture{expected: expected, source: source}:
			default:
			}
			gate.arrive()
		})
		t.Cleanup(func() { harness.service.setCancelTargetCapturedTestHook(nil) })

		newRunDone := r17CancelStartNewRun(t, harness, keepRequest, conversationA)
		gate.waitEntered(t, "cross-request cancel did not reach captured target stage")
		var capture r17CancelCapture
		select {
		case capture = <-captured:
		default:
			t.Fatal("cancel target stage did not expose captured target")
		}
		if capture.expected != oldStream || !capture.source.bound || capture.source.generation != oldGeneration {
			gate.open()
			t.Fatalf("captured target/source = (%p, %+v), want (%p, bound gen %d)", capture.expected, capture.source, oldStream, oldGeneration)
		}

		if err := harness.service.broker.Cancel(targetRequest, "[canceled] test removal"); err != nil {
			gate.open()
			t.Fatalf("Cancel(old target) error = %v", err)
		}
		if !harness.service.broker.RemoveIfIdle(targetRequest) {
			gate.open()
			t.Fatal("RemoveIfIdle(old target) = false, want true")
		}
		oldStream.mu.Lock()
		detached := oldStream.Detached
		oldStream.mu.Unlock()
		if !detached {
			gate.open()
			t.Fatal("removed old stream was not marked Detached")
		}
		replacement, err := harness.service.broker.OpenStream(
			targetRequest, conversationA, 2, "model-new", "model-new-name",
			agentv1.AgentMode_AGENT_MODE_PLAN, "replacement after delete",
		)
		if err != nil || replacement == nil {
			gate.open()
			t.Fatalf("OpenStream(replacement) error = %v", err)
		}
		if replacement == oldStream {
			gate.open()
			t.Fatal("delete/recreate reused the detached stream pointer")
		}
		replacementCancelCalls := r17CancelDecorateActiveReplacement(t, replacement, "deleted-recreated")
		before := r17ReviewSnapshotOf(replacement)
		t.Cleanup(func() { r17CancelStopStreamActor(t, harness, replacement) })

		r17CancelReleaseAndWait(t, harness, gate, newRunDone, keepRequest)
		r17ReviewAssertSnapshotUnchanged(t, "deleted and recreated target", before, r17ReviewSnapshotOf(replacement))
		if got := replacementCancelCalls.Load(); got != 0 {
			t.Fatalf("replacement ProviderCancel calls = %d, want 0", got)
		}
		if interrupted, canceled := r17CancelHistoryForRequest(t, harness, conversationA, targetRequest); interrupted != 0 || canceled != 0 {
			t.Fatalf("replacement conversation cancel history = interrupted %d canceled %d, want 0", interrupted, canceled)
		}
	})

	t.Run("same_conversation_new_generation", func(t *testing.T) {
		harness := newR17Harness(t)
		oldStream, _ := r17CancelSeedInFlight(t, harness, targetRequest, conversationA)
		oldGeneration := currentStreamGeneration(oldStream)
		gate := newR17Gate(t)
		captured := make(chan r17CancelCapture, 1)
		harness.service.setCancelTargetCapturedTestHook(func(expected *ActiveStream, source streamSource) {
			select {
			case captured <- r17CancelCapture{expected: expected, source: source}:
			default:
			}
			gate.arrive()
		})
		t.Cleanup(func() { harness.service.setCancelTargetCapturedTestHook(nil) })

		newRunDone := r17CancelStartNewRun(t, harness, keepRequest, conversationA)
		gate.waitEntered(t, "cross-request cancel did not reach captured target stage")
		var capture r17CancelCapture
		select {
		case capture = <-captured:
		default:
			t.Fatal("cancel target stage did not expose captured target")
		}
		if capture.expected != oldStream || !capture.source.bound || capture.source.generation != oldGeneration {
			gate.open()
			t.Fatalf("captured target/source = (%p, %+v), want (%p, bound gen %d)", capture.expected, capture.source, oldStream, oldGeneration)
		}

		replacement, err := harness.service.broker.OpenStream(
			targetRequest, conversationA, 2, "model-new", "model-new-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "replacement new generation",
		)
		if err != nil || replacement == nil {
			gate.open()
			t.Fatalf("OpenStream(new generation) error = %v", err)
		}
		if replacement != oldStream {
			gate.open()
			t.Fatal("same-request new generation unexpectedly replaced the stream pointer")
		}
		if got := currentStreamGeneration(oldStream); got <= oldGeneration {
			gate.open()
			t.Fatalf("generation after OpenStream = %d, want > %d", got, oldGeneration)
		}
		replacementCancelCalls := r17CancelDecorateActiveReplacement(t, replacement, "new-generation")
		before := r17ReviewSnapshotOf(replacement)
		t.Cleanup(func() { r17CancelStopStreamActor(t, harness, replacement) })

		r17CancelReleaseAndWait(t, harness, gate, newRunDone, keepRequest)
		r17ReviewAssertSnapshotUnchanged(t, "same conversation new generation", before, r17ReviewSnapshotOf(replacement))
		if got := replacementCancelCalls.Load(); got != 0 {
			t.Fatalf("new generation ProviderCancel calls = %d, want 0", got)
		}
		if interrupted, canceled := r17CancelHistoryForRequest(t, harness, conversationA, targetRequest); interrupted != 0 || canceled != 0 {
			t.Fatalf("new generation cancel history = interrupted %d canceled %d, want 0", interrupted, canceled)
		}
	})
}

// TestR17ReviewCrossRequestCancelControls 保证修复不是“不再发送跨请求取消”：
// 未换代必须取消恰好一次；keep request、其他会话、纯占位不取消；ctx 已取消仍投递已捕获目标命令。
func TestR17ReviewCrossRequestCancelControls(t *testing.T) {
	const (
		conversationA = "conv-r17-cancel-control-a"
		conversationB = "conv-r17-cancel-control-b"
		keepRequest   = "req-r17-cancel-control-keep"
		reason        = "[canceled] Superseded by newer request"
	)

	t.Run("not_superseded_cancels_exactly_once", func(t *testing.T) {
		harness := newR17Harness(t)
		const targetRequest = "req-r17-cancel-control-old"
		stream, cancelCalls := r17CancelSeedInFlight(t, harness, targetRequest, conversationA)
		stream.mu.Lock()
		stream.CurrentModelCallID = "model-call-control"
		stream.ProviderAccumulatedText = "partial-control-output"
		stream.mu.Unlock()

		harness.service.cancelOtherConversationActors(context.Background(), conversationA, keepRequest, reason)
		if got := cancelCalls.Load(); got != 1 {
			t.Fatalf("target ProviderCancel calls = %d, want 1", got)
		}
		if status, phase := r17CancelStreamState(stream); status != StreamStatusCanceled || phase != TurnPhaseCanceled {
			t.Fatalf("target state = (%s, %s), want (%s, %s)", status, phase, StreamStatusCanceled, TurnPhaseCanceled)
		}
		if got := r17CancelEndEvents(stream); got != 1 {
			t.Fatalf("target canceled end events = %d, want 1", got)
		}
		if interrupted, canceled := r17CancelHistoryForRequest(t, harness, conversationA, targetRequest); interrupted != 1 || canceled != 1 {
			t.Fatalf("target cancel history = interrupted %d canceled %d, want 1/1", interrupted, canceled)
		}

		harness.service.cancelOtherConversationActors(context.Background(), conversationA, keepRequest, reason)
		if got := cancelCalls.Load(); got != 1 {
			t.Fatalf("second pass ProviderCancel calls = %d, want 1", got)
		}
		if got := r17CancelEndEvents(stream); got != 1 {
			t.Fatalf("second pass canceled end events = %d, want 1", got)
		}
		if interrupted, canceled := r17CancelHistoryForRequest(t, harness, conversationA, targetRequest); interrupted != 1 || canceled != 1 {
			t.Fatalf("second pass cancel history = interrupted %d canceled %d, want 1/1", interrupted, canceled)
		}
	})

	t.Run("keep_request_not_canceled", func(t *testing.T) {
		harness := newR17Harness(t)
		const (
			keptRequest  = "req-r17-cancel-control-kept"
			otherRequest = "req-r17-cancel-control-other"
		)
		kept, keptCancelCalls := r17CancelSeedInFlight(t, harness, keptRequest, conversationA)
		other, otherCancelCalls := r17CancelSeedInFlight(t, harness, otherRequest, conversationA)
		keptBefore := r17ReviewSnapshotOf(kept)

		harness.service.cancelOtherConversationActors(context.Background(), conversationA, keptRequest, reason)
		r17ReviewAssertSnapshotUnchanged(t, "kept request", keptBefore, r17ReviewSnapshotOf(kept))
		if got := keptCancelCalls.Load(); got != 0 {
			t.Fatalf("kept request ProviderCancel calls = %d, want 0", got)
		}
		if got := otherCancelCalls.Load(); got != 1 {
			t.Fatalf("other request ProviderCancel calls = %d, want 1", got)
		}
		if status, _ := r17CancelStreamState(other); status != StreamStatusCanceled {
			t.Fatalf("other request status = %s, want %s", status, StreamStatusCanceled)
		}
	})

	t.Run("other_conversation_not_canceled", func(t *testing.T) {
		harness := newR17Harness(t)
		other, otherCancelCalls := r17CancelSeedInFlight(t, harness, "req-r17-cancel-control-foreign", conversationB)
		before := r17ReviewSnapshotOf(other)

		harness.service.cancelOtherConversationActors(context.Background(), conversationA, keepRequest, reason)
		r17ReviewAssertSnapshotUnchanged(t, "other conversation", before, r17ReviewSnapshotOf(other))
		if got := otherCancelCalls.Load(); got != 0 {
			t.Fatalf("other conversation ProviderCancel calls = %d, want 0", got)
		}
	})

	t.Run("placeholder_not_canceled", func(t *testing.T) {
		harness := newR17Harness(t)
		const placeholderRequest = "req-r17-cancel-control-placeholder"
		placeholder, err := harness.service.broker.OpenStream(
			placeholderRequest, conversationA, 0, "model", "model-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "placeholder",
		)
		if err != nil || placeholder == nil {
			t.Fatalf("OpenStream(placeholder) error = %v", err)
		}
		before := r17ReviewSnapshotOf(placeholder)
		var hookCalls atomic.Int32
		harness.service.setCancelTargetCapturedTestHook(func(*ActiveStream, streamSource) { hookCalls.Add(1) })
		t.Cleanup(func() { harness.service.setCancelTargetCapturedTestHook(nil) })

		harness.service.cancelOtherConversationActors(context.Background(), conversationA, keepRequest, reason)
		r17ReviewAssertSnapshotUnchanged(t, "placeholder", before, r17ReviewSnapshotOf(placeholder))
		if got := hookCalls.Load(); got != 0 {
			t.Fatalf("placeholder reached cancel target stage %d times, want 0", got)
		}
	})

	t.Run("canceled_context_still_delivers_cancel", func(t *testing.T) {
		harness := newR17Harness(t)
		const targetRequest = "req-r17-cancel-control-ctx"
		stream, cancelCalls := r17CancelSeedInFlight(t, harness, targetRequest, conversationA)
		stream.mu.Lock()
		stream.CurrentModelCallID = "model-call-ctx-cancel"
		stream.ProviderAccumulatedText = "partial-ctx-cancel-output"
		stream.mu.Unlock()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		harness.service.cancelOtherConversationActors(ctx, conversationA, keepRequest, reason)
		r17Wait(t, 5*time.Second, "canceled context dropped the captured cancel command", func() bool {
			status, phase := r17CancelStreamState(stream)
			return status == StreamStatusCanceled && phase == TurnPhaseCanceled && cancelCalls.Load() == 1
		})
		if got := r17CancelEndEvents(stream); got != 1 {
			t.Fatalf("canceled-context target end events = %d, want 1", got)
		}
		if interrupted, canceled := r17CancelHistoryForRequest(t, harness, conversationA, targetRequest); interrupted != 1 || canceled != 1 {
			t.Fatalf("canceled-context target history = interrupted %d canceled %d, want 1/1", interrupted, canceled)
		}
	})
}
