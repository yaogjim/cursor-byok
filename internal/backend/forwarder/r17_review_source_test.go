package forwarder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cursor/gen/agentv1"
	runtimecore "cursor/internal/backend/agent/core"
	modeladapter "cursor/internal/backend/agent/model"

	"google.golang.org/protobuf/encoding/prototext"
)

// 本文件是 WP-02 / FIX-01 的验收测试：旧流对象退役后，旧来源不能在 replacement 上
// 发布、终态、提交历史或重新拉起 actor；首次 run 与恢复路径必须沿用选中时捕获的对象+来源。

type r17ReviewSnapshot struct {
	pointer              *ActiveStream
	generation           uint64
	status               StreamStatus
	phase                TurnPhase
	mode                 agentv1.AgentMode
	turnSeq              int64
	modelID              string
	modelName            string
	latestUserText       string
	backlogLen           int
	backlogText          string
	pendingExecs         int
	pendingInteractions  int
	checkpoint           string
	accumulatedText      string
	providerActive       bool
	pendingCheckpoint    bool
	pendingCompaction    bool
	providerToken        uint64
	providerStreamSource string
}

func r17ReviewSnapshotOf(stream *ActiveStream) r17ReviewSnapshot {
	if stream == nil {
		return r17ReviewSnapshot{}
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	backlog := make([]string, 0, len(stream.Backlog))
	for _, event := range stream.Backlog {
		if event.Message != nil {
			backlog = append(backlog, prototext.Format(event.Message))
			continue
		}
		backlog = append(backlog, fmt.Sprintf("end=%v code=%s msg=%s", event.End, event.TerminalErrorCode, event.TerminalErrorMessage))
	}
	checkpoint := ""
	if stream.CheckpointConversation != nil {
		if data, err := json.Marshal(stream.CheckpointConversation); err == nil {
			checkpoint = string(data)
		}
	}
	return r17ReviewSnapshot{
		pointer:              stream,
		generation:           stream.Generation,
		status:               stream.Status,
		phase:                stream.Phase,
		mode:                 stream.Mode,
		turnSeq:              stream.TurnSeq,
		modelID:              stream.ModelID,
		modelName:            stream.ModelName,
		latestUserText:       stream.LatestUserText,
		backlogLen:           len(stream.Backlog),
		backlogText:          strings.Join(backlog, "\n---\n"),
		pendingExecs:         len(stream.PendingExecs),
		pendingInteractions:  len(stream.PendingInteractions),
		checkpoint:           checkpoint,
		accumulatedText:      stream.ProviderAccumulatedText,
		providerActive:       stream.ProviderActive,
		pendingCheckpoint:    stream.PendingCheckpoint != nil,
		pendingCompaction:    stream.PendingCompaction != nil,
		providerToken:        stream.CurrentProviderToken,
		providerStreamSource: stream.StreamSource,
	}
}

func r17ReviewAssertSnapshotUnchanged(t *testing.T, label string, want, got r17ReviewSnapshot) {
	t.Helper()
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("%s mutated replacement state:\nwant=%+v\ngot =%+v\nbacklog want=%q\ngot =%q", label, want, got, want.backlogText, got.backlogText)
	}
}

func r17ReviewDecorateReplacement(t *testing.T, stream *ActiveStream, marker string) {
	t.Helper()
	if stream == nil {
		t.Fatal("replacement stream is nil")
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	stream.Mode = agentv1.AgentMode_AGENT_MODE_PLAN
	stream.Status = StreamStatusCreated
	stream.Phase = TurnPhaseIdle
	stream.LatestUserText = "new-only-" + marker
	stream.Backlog = append(stream.Backlog, StreamEvent{Message: buildTextDeltaMessage("new-only-" + marker)})
	stream.PendingExecs["new-pending-exec"] = runtimecore.PendingExec{MessageID: 4242, ExecID: "new-pending-exec"}
	stream.PendingInteractions["new-pending-interaction"] = runtimecore.PendingInteraction{}
	stream.CheckpointConversation = &ConversationFile{
		ConversationID: stream.ConversationID,
		CurrentTurnSeq: 1,
		Entries:        []HistoryEntry{newMetadataEntry(1, stream.RequestID, "new_only_marker", map[string]any{"marker": marker})},
	}
}

func r17ReviewStoreEntryCount(t *testing.T, harness *r17Harness, conversationID, needle string) int {
	t.Helper()
	conversation, err := harness.reopenStore().LoadConversation(conversationID)
	if err != nil || conversation == nil {
		return 0
	}
	count := 0
	for _, entry := range conversation.Entries {
		if needle == "" || strings.Contains(string(entry.Payload), needle) {
			count++
		}
	}
	return count
}

func r17ReviewWaitProviderDone(t *testing.T, done <-chan struct{}, message string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal(message)
	}
}

// TestR17ReviewRemovedProviderCannotPublishToReplacement 覆盖真实 actor/provider 路径：
// 旧 provider 已通过令牌检查或旧 actor 已退出后，旧来源不得向同 request_id 的新对象写入。
func TestR17ReviewRemovedProviderCannotPublishToReplacement(t *testing.T) {
	t.Run("event_paused_after_token_check", func(t *testing.T) {
		harness := newR17Harness(t)
		const (
			requestID      = "req-r17-review-token"
			conversationID = "conv-r17-review-token"
			oldMarker      = "old-only-marker-token"
		)
		gate := r17StageGate(t, harness, commandStageProviderTokenPassed)
		started := make(chan struct{})
		providerDone := make(chan struct{})
		var startedOnce atomic.Bool
		harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
			if call != 1 {
				return r17SuccessReply("replacement-reply")(call, ctx, req, sink)
			}
			if startedOnce.CompareAndSwap(false, true) {
				close(started)
			}
			_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: oldMarker})
			<-ctx.Done()
			close(providerDone)
			return ctx.Err()
		})
		payload := runPayload(t, conversationID, "run-r17-review-token", "msg-r17-review-token", "first question")
		firstDone := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, payload))
			firstDone <- err
		}()
		waitSignal(t, started, 5*time.Second, "old provider did not start")
		gate.waitEntered(t, "old provider event did not reach token-passed stage")

		old := r17Stream(t, harness, requestID)
		oldSource := boundStreamSource(currentStreamGeneration(old))
		if oldSource.generation != 0 {
			// 首个流允许非 0 代次，这里只记录来源供原语断言；不假设具体编号。
		}
		if got := r17UserMessageCount(t, harness.reopenStore(), conversationID); got != 1 {
			t.Fatalf("legal history before removal = %d, want 1", got)
		}

		if err := harness.service.broker.Cancel(requestID, "old canceled"); err != nil {
			t.Fatalf("Cancel(old) error = %v", err)
		}
		if !harness.service.broker.RemoveIfIdle(requestID) {
			t.Fatal("RemoveIfIdle(old) = false, want true")
		}
		replacement, err := harness.service.broker.OpenStream(
			requestID, conversationID, 1, "replacement-model", "replacement-model-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "replacement question",
		)
		if err != nil || replacement == nil {
			t.Fatalf("OpenStream(replacement) error = %v", err)
		}
		if replacement == old {
			t.Fatal("replacement reused removed old stream pointer")
		}
		r17ReviewDecorateReplacement(t, replacement, "token-case")
		snapshot := r17ReviewSnapshotOf(replacement)
		replacementSource := boundStreamSource(currentStreamGeneration(replacement))

		// 旧指针也不能在退役后提交历史（新 store 重读验证零新增旧写入）。
		if _, err := harness.service.appendConversationEntries(old, conversationID, []HistoryEntry{
			newMetadataEntry(1, requestID, "old-only-history", map[string]any{"marker": oldMarker}),
		}); !errors.Is(err, errStreamSourceSuperseded) {
			t.Fatalf("retired appendConversationEntries() error = %v, want errStreamSourceSuperseded", err)
		}

		gate.open()
		r17ReviewWaitProviderDone(t, providerDone, "old provider did not finish after release")
		select {
		case <-firstDone:
		case <-time.After(5 * time.Second):
			t.Fatal("first BidiAppend did not return after old provider release")
		}

		r17ReviewAssertSnapshotUnchanged(t, "old provider event after replacement", snapshot, r17ReviewSnapshotOf(replacement))
		if got := r17ReviewStoreEntryCount(t, harness, conversationID, oldMarker); got != 0 {
			t.Fatalf("old marker history entries after removal = %d, want 0", got)
		}
		if got := int(harness.calls.Load()); got != 1 {
			t.Fatalf("provider starts after old event = %d, want 1", got)
		}

		// 独立的新来源事件仍可写入：证明不是简单丢弃全部消息。
		if err := harness.service.broker.publishAtSource(replacement, replacementSource, StreamEvent{
			Message: buildTextDeltaMessage("new-source-ok"),
		}); err != nil {
			t.Fatalf("publishAtSource(replacement) error = %v", err)
		}
		replacement.mu.Lock()
		foundNew := false
		for _, event := range replacement.Backlog {
			if event.Message != nil && strings.Contains(prototext.Format(event.Message), "new-source-ok") {
				foundNew = true
				break
			}
		}
		replacement.mu.Unlock()
		if !foundNew {
			t.Fatal("new-source event was not published to replacement")
		}
		if r17BacklogContains(replacement, oldMarker) {
			t.Fatal("old marker leaked into replacement backlog")
		}
	})

	t.Run("old_actor_already_exited", func(t *testing.T) {
		harness := newR17Harness(t)
		const (
			requestID      = "req-r17-review-actor-exit"
			conversationID = "conv-r17-review-actor-exit"
			oldMarker      = "old-only-marker-actor-exit"
		)
		providerReady := make(chan struct{})
		providerRelease := make(chan struct{})
		providerDone := make(chan struct{})
		var readyOnce atomic.Bool
		harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
			if call != 1 {
				return r17SuccessReply("replacement-reply")(call, ctx, req, sink)
			}
			if readyOnce.CompareAndSwap(false, true) {
				close(providerReady)
			}
			<-providerRelease
			_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: oldMarker})
			close(providerDone)
			return ctx.Err()
		})
		payload := runPayload(t, conversationID, "run-r17-review-actor-exit", "msg-r17-review-actor-exit", "first question")
		if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
			t.Fatalf("first BidiAppend() error = %v", err)
		}
		waitSignal(t, providerReady, 5*time.Second, "old provider did not start")
		old := r17Stream(t, harness, requestID)
		old.mu.Lock()
		actorDone := old.ActorDone
		old.mu.Unlock()
		if actorDone == nil {
			t.Fatal("old actor done channel missing before cancellation")
		}
		if err := harness.service.dispatchInboundIntent(InboundIntent{
			Kind:           "cancel",
			RequestID:      requestID,
			ConversationID: conversationID,
			CancelReason:   "old actor exit",
		}); err != nil {
			t.Fatalf("cancel dispatch error = %v", err)
		}
		select {
		case <-actorDone:
		case <-time.After(5 * time.Second):
			t.Fatal("old actor did not exit after cancellation")
		}
		if !harness.service.broker.RemoveIfIdle(requestID) {
			t.Fatal("RemoveIfIdle(old) = false, want true")
		}
		replacement, err := harness.service.broker.OpenStream(
			requestID, conversationID, 1, "replacement-model", "replacement-model-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "replacement question",
		)
		if err != nil || replacement == nil {
			t.Fatalf("OpenStream(replacement) error = %v", err)
		}
		if replacement == old {
			t.Fatal("replacement reused retired old pointer")
		}
		r17ReviewDecorateReplacement(t, replacement, "actor-exit-case")
		snapshot := r17ReviewSnapshotOf(replacement)

		close(providerRelease)
		r17ReviewWaitProviderDone(t, providerDone, "old provider did not finish after release")
		r17Wait(t, 5*time.Second, "retired old actor was rebuilt after exit", func() bool {
			old.mu.Lock()
			defer old.mu.Unlock()
			return old.ActorMailbox == nil
		})

		r17ReviewAssertSnapshotUnchanged(t, "old provider after actor exit", snapshot, r17ReviewSnapshotOf(replacement))
		if r17BacklogContains(replacement, oldMarker) {
			t.Fatal("old marker leaked into replacement after old actor exit")
		}
	})
}

// TestR17ReviewRemovedSourceRejectsMutations 覆盖退役/换代对象在 Publish/Complete/Fail/Cancel、
// 历史提交、actor 重建上的正反例，以及首次 run 落盘前后删除重建的真实 BidiAppend 场景。
func TestR17ReviewRemovedSourceRejectsMutations(t *testing.T) {
	type agedStream struct {
		harness       *r17Harness
		old           *ActiveStream
		oldSource     streamSource
		current       *ActiveStream
		currentSource streamSource
		conversation  string
	}

	setupSameObjectNewGeneration := func(t *testing.T, prefix string) agedStream {
		t.Helper()
		harness := newR17Harness(t)
		requestID := "req-" + prefix
		conversationID := "conv-" + prefix
		old, err := harness.service.broker.OpenStream(
			requestID, conversationID, 1, "model", "model-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "first turn",
		)
		if err != nil || old == nil {
			t.Fatalf("OpenStream(first) error = %v", err)
		}
		oldSource := boundStreamSource(currentStreamGeneration(old))
		reused, err := harness.service.broker.OpenStream(
			requestID, conversationID, 2, "model", "model-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "second turn",
		)
		if err != nil || reused != old {
			t.Fatalf("OpenStream(second) error = %v reused=%v", err, reused == old)
		}
		old.mu.Lock()
		old.CheckpointConversation = &ConversationFile{
			ConversationID: conversationID,
			CurrentTurnSeq: 2,
			Entries:        []HistoryEntry{},
		}
		old.mu.Unlock()
		return agedStream{
			harness:       harness,
			old:           old,
			oldSource:     oldSource,
			current:       reused,
			currentSource: boundStreamSource(currentStreamGeneration(reused)),
			conversation:  conversationID,
		}
	}

	setupDifferentObjectRebuild := func(t *testing.T, prefix string) agedStream {
		t.Helper()
		harness := newR17Harness(t)
		requestID := "req-" + prefix
		conversationID := "conv-" + prefix
		old, err := harness.service.broker.OpenStream(
			requestID, conversationID, 1, "model", "model-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "first turn",
		)
		if err != nil || old == nil {
			t.Fatalf("OpenStream(first) error = %v", err)
		}
		old.mu.Lock()
		old.CheckpointConversation = &ConversationFile{
			ConversationID: conversationID,
			CurrentTurnSeq: 1,
			Entries: []HistoryEntry{
				newMetadataEntry(1, requestID, "old_only_marker", map[string]any{"marker": "old"}),
			},
		}
		old.mu.Unlock()
		oldSource := boundStreamSource(currentStreamGeneration(old))
		if err := harness.service.broker.Complete(requestID, "", ""); err != nil {
			t.Fatalf("Complete(old) error = %v", err)
		}
		if !harness.service.broker.RemoveIfIdle(requestID) {
			t.Fatal("RemoveIfIdle(old) = false, want true")
		}
		replacement, err := harness.service.broker.OpenStream(
			requestID, conversationID, 1, "replacement-model", "replacement-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "replacement turn",
		)
		if err != nil || replacement == nil {
			t.Fatalf("OpenStream(replacement) error = %v", err)
		}
		if replacement == old {
			t.Fatal("replacement reused removed old pointer")
		}
		r17ReviewDecorateReplacement(t, replacement, "aged")
		return agedStream{
			harness:       harness,
			old:           old,
			oldSource:     oldSource,
			current:       replacement,
			currentSource: boundStreamSource(currentStreamGeneration(replacement)),
			conversation:  conversationID,
		}
	}

	operations := []struct {
		name string
		run  func(t *testing.T, aged agedStream) error
	}{
		{
			name: "publish",
			run: func(t *testing.T, aged agedStream) error {
				return aged.harness.service.broker.publishAtSource(aged.old, aged.oldSource, StreamEvent{
					Message: buildTextDeltaMessage("stale-publish-marker"),
				})
			},
		},
		{
			name: "complete",
			run: func(t *testing.T, aged agedStream) error {
				return aged.harness.service.broker.completeAtSource(aged.old, aged.oldSource, "stale_complete", "stale complete")
			},
		},
		{
			name: "fail",
			run: func(t *testing.T, aged agedStream) error {
				return aged.harness.service.broker.failAtSource(aged.old, aged.oldSource, StreamEvent{
					TerminalErrorCode:    "stale_fail",
					TerminalErrorMessage: "stale fail",
				})
			},
		},
		{
			name: "cancel",
			run: func(t *testing.T, aged agedStream) error {
				return aged.harness.service.broker.cancelAtSource(aged.old, aged.oldSource, "stale cancel")
			},
		},
	}
	for _, scenario := range []struct {
		name  string
		setup func(t *testing.T, prefix string) agedStream
	}{
		{name: "same_object_new_generation", setup: setupSameObjectNewGeneration},
		{name: "different_object_rebuild", setup: setupDifferentObjectRebuild},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			for _, operation := range operations {
				t.Run(operation.name, func(t *testing.T) {
					aged := scenario.setup(t, "r17-review-"+scenario.name+"-"+operation.name)
					snapshot := r17ReviewSnapshotOf(aged.current)
					err := operation.run(t, aged)
					if !errors.Is(err, errStreamSourceSuperseded) {
						t.Fatalf("%s from stale source error = %v, want errStreamSourceSuperseded", operation.name, err)
					}
					r17ReviewAssertSnapshotUnchanged(t, operation.name+" stale source", snapshot, r17ReviewSnapshotOf(aged.current))
					if aged.current == aged.old {
						// 同对象换代：比较的是旧来源，当前代次对象本身也不得被旧来源改动。
						aged.old.mu.Lock()
						detached := aged.old.Detached
						aged.old.mu.Unlock()
						if detached {
							t.Fatal("same-object generation advance must not detach live stream")
						}
					}
				})
			}
		})
	}

	t.Run("different_object_rebuild_history_commit_rejected", func(t *testing.T) {
		aged := setupDifferentObjectRebuild(t, "r17-review-history-commit")
		_, applied, err := aged.harness.service.appendConversationEntriesAtGeneration(
			aged.old,
			aged.conversation,
			[]HistoryEntry{newMetadataEntry(1, aged.old.RequestID, "stale_history_marker", map[string]any{"from": "old"})},
			aged.oldSource.generation,
			true,
		)
		if err != nil {
			t.Fatalf("retired history commit error = %v", err)
		}
		if applied {
			t.Fatal("retired stream pointer committed history into store/memory")
		}
		if got := r17ReviewStoreEntryCount(t, aged.harness, aged.conversation, "stale_history_marker"); got != 0 {
			t.Fatalf("stale history entries in fresh store = %d, want 0", got)
		}
	})

	t.Run("different_object_rebuild_actor_rebuild_rejected", func(t *testing.T) {
		aged := setupDifferentObjectRebuild(t, "r17-review-actor-rebuild")
		mailbox, done, err := aged.harness.service.ensureStreamActor(aged.old)
		if err == nil {
			// 清理旧实现错误创建的 actor，避免影响后续断言/测试退出。
			aged.old.mu.Lock()
			if aged.old.ActorMailbox == mailbox {
				aged.old.ActorMailbox = nil
				aged.old.ActorDone = nil
			}
			aged.old.mu.Unlock()
			close(mailbox)
			select {
			case <-done:
			case <-time.After(2 * time.Second):
			}
		}
		if !errors.Is(err, errStreamSourceSuperseded) {
			t.Fatalf("ensureStreamActor(retired) error = %v, want errStreamSourceSuperseded", err)
		}
	})

	t.Run("generation_zero_is_valid_and_current_source_can_write", func(t *testing.T) {
		harness := newR17Harness(t)
		requestID := "req-r17-review-gen0"
		stream := &ActiveStream{
			RequestID:           requestID,
			ConversationID:      "conv-r17-review-gen0",
			Generation:          0,
			Status:              StreamStatusCreated,
			Phase:               TurnPhaseIdle,
			Backlog:             make([]StreamEvent, 0, 4),
			Subscribers:         make(map[string]*StreamSubscriber),
			PendingExecs:        make(map[string]runtimecore.PendingExec),
			PendingInteractions: make(map[string]runtimecore.PendingInteraction),
			TimerTokens:         make(map[string]uint64),
		}
		stream.mu.Lock()
		stream.PendingExecGenerations = make(map[string]uint64)
		stream.PendingInteractionGenerations = make(map[string]uint64)
		stream.mu.Unlock()
		harness.service.broker.mu.Lock()
		harness.service.broker.streams[requestID] = stream
		harness.service.broker.mu.Unlock()

		source := boundStreamSource(0)
		if err := harness.service.broker.publishAtSource(stream, source, StreamEvent{
			Message: buildTextDeltaMessage("gen-zero-ok"),
		}); err != nil {
			t.Fatalf("publishAtSource(generation=0) error = %v", err)
		}
		if !r17BacklogContains(stream, "gen-zero-ok") {
			t.Fatal("generation=0 publish did not enqueue event")
		}
		if err := harness.service.broker.completeAtSource(stream, source, "", ""); err != nil {
			t.Fatalf("completeAtSource(generation=0) error = %v", err)
		}
		stream.mu.Lock()
		status := stream.Status
		endCount := 0
		for _, event := range stream.Backlog {
			if event.End {
				endCount++
			}
		}
		stream.mu.Unlock()
		if status != StreamStatusCompleted {
			t.Fatalf("generation=0 complete status = %s, want completed", status)
		}
		if endCount != 1 {
			t.Fatalf("generation=0 end events = %d, want 1", endCount)
		}
		// 当前终态重复 Complete 遵循既有幂等：不再发第二个 end。
		if err := harness.service.broker.completeAtSource(stream, source, "", ""); err != nil {
			t.Fatalf("duplicate completeAtSource error = %v", err)
		}
		stream.mu.Lock()
		endCount = 0
		for _, event := range stream.Backlog {
			if event.End {
				endCount++
			}
		}
		stream.mu.Unlock()
		if endCount != 1 {
			t.Fatalf("duplicate complete enqueued end events = %d, want 1", endCount)
		}
		// 旧来源（同对象换代）对照：推进 generation 后旧 source 被拒绝而新 source 可用。
		stream.mu.Lock()
		stream.Generation = 1
		stream.Status = StreamStatusCreated
		stream.mu.Unlock()
		if err := harness.service.broker.publishAtSource(stream, source, StreamEvent{
			Message: buildTextDeltaMessage("stale-gen-zero-marker"),
		}); !errors.Is(err, errStreamSourceSuperseded) {
			t.Fatalf("stale generation=0 publish error = %v, want errStreamSourceSuperseded", err)
		}
		if err := harness.service.broker.publishAtSource(stream, boundStreamSource(1), StreamEvent{
			Message: buildTextDeltaMessage("gen-one-ok"),
		}); err != nil {
			t.Fatalf("current generation=1 publish error = %v", err)
		}
	})

	t.Run("fail_and_cancel_at_source_accept_current_source", func(t *testing.T) {
		for _, operation := range []string{"fail", "cancel"} {
			t.Run(operation, func(t *testing.T) {
				harness := newR17Harness(t)
				requestID := "req-r17-review-current-" + operation
				stream, err := harness.service.broker.OpenStream(
					requestID, "conv-r17-review-current-"+operation, 1, "model", "model-name",
					agentv1.AgentMode_AGENT_MODE_AGENT, "turn",
				)
				if err != nil || stream == nil {
					t.Fatalf("OpenStream() error = %v", err)
				}
				source := boundStreamSource(currentStreamGeneration(stream))
				if operation == "fail" {
					err = harness.service.broker.failAtSource(stream, source, StreamEvent{
						TerminalErrorCode:    "provider_error",
						TerminalErrorMessage: "provider failed",
					})
				} else {
					err = harness.service.broker.cancelAtSource(stream, source, "user canceled")
				}
				if err != nil {
					t.Fatalf("%sAtSource(current) error = %v", operation, err)
				}
				stream.mu.Lock()
				status := stream.Status
				endEvents := 0
				for _, event := range stream.Backlog {
					if event.End {
						endEvents++
					}
				}
				stream.mu.Unlock()
				wantStatus := StreamStatusFailed
				if operation == "cancel" {
					wantStatus = StreamStatusCanceled
				}
				if status != wantStatus || endEvents != 1 {
					t.Fatalf("%sAtSource status=%s endEvents=%d, want %s/1", operation, status, endEvents, wantStatus)
				}
			})
		}
	})

	t.Run("key_object_mismatch_rejected", func(t *testing.T) {
		harness := newR17Harness(t)
		requestID := "req-r17-review-key-mismatch"
		stream, err := harness.service.broker.OpenStream(
			requestID, "conv-r17-review-key-mismatch", 1, "model", "model-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "turn",
		)
		if err != nil || stream == nil {
			t.Fatalf("OpenStream() error = %v", err)
		}
		source := boundStreamSource(currentStreamGeneration(stream))
		stream.mu.Lock()
		stream.RequestID = "req-r17-review-key-mismatch-alias"
		stream.mu.Unlock()
		snapshot := r17ReviewSnapshotOf(stream)
		aged := agedStream{harness: harness, old: stream, oldSource: source, current: stream}
		for _, operation := range operations {
			if err := operation.run(t, aged); !errors.Is(err, errStreamSourceSuperseded) {
				t.Fatalf("%s with mismatched request key error = %v, want errStreamSourceSuperseded", operation.name, err)
			}
			r17ReviewAssertSnapshotUnchanged(t, operation.name+" key mismatch", snapshot, r17ReviewSnapshotOf(stream))
		}
	})

	t.Run("three_party_parallel_slow_stream_does_not_block_other_stream", func(t *testing.T) {
		harness := newR17Harness(t)
		broker := harness.service.broker
		streamA, err := broker.OpenStream("req-r17-parallel-a", "conv-r17-parallel-a", 1, "model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "a")
		if err != nil || streamA == nil {
			t.Fatalf("OpenStream(A) error = %v", err)
		}
		streamB, err := broker.OpenStream("req-r17-parallel-b", "conv-r17-parallel-b", 1, "model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "b")
		if err != nil || streamB == nil {
			t.Fatalf("OpenStream(B) error = %v", err)
		}
		sourceA := boundStreamSource(currentStreamGeneration(streamA))
		sourceB := boundStreamSource(currentStreamGeneration(streamB))

		// 模拟 A 持流锁进行慢存储写入：发布者会等待 A 的流锁。
		streamA.mu.Lock()
		publishADone := make(chan error, 1)
		go func() {
			publishADone <- broker.publishAtSource(streamA, sourceA, StreamEvent{
				Message: buildTextDeltaMessage("a-event"),
			})
		}()
		r17Wait(t, 2*time.Second, "publisher did not block on A stream lock", func() bool {
			// 通过尝试获取 lock? 不能抢锁；仅让调度器运行，随后观察 A 未收到事件。
			return true
		})
		time.Sleep(20 * time.Millisecond)
		select {
		case err := <-publishADone:
			streamA.mu.Unlock()
			t.Fatalf("publisher returned while A stream lock was held (err=%v)", err)
		default:
		}

		// B 的创建与发布必须在 A 锁仍被占用时完成，证明没有持 broker 锁等待 A。
		startB := time.Now()
		streamC, err := broker.OpenStream("req-r17-parallel-c", "conv-r17-parallel-c", 1, "model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "c")
		if err != nil || streamC == nil {
			streamA.mu.Unlock()
			t.Fatalf("OpenStream(C) while A locked error = %v", err)
		}
		if err := broker.publishAtSource(streamB, sourceB, StreamEvent{
			Message: buildTextDeltaMessage("b-event"),
		}); err != nil {
			streamA.mu.Unlock()
			t.Fatalf("publishAtSource(B) while A locked error = %v", err)
		}
		if time.Since(startB) > 2*time.Second {
			streamA.mu.Unlock()
			t.Fatalf("stream B work blocked on A lock for %s", time.Since(startB))
		}
		streamA.mu.Unlock()
		select {
		case err := <-publishADone:
			if err != nil {
				t.Fatalf("publishAtSource(A) after unlock error = %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("publishAtSource(A) did not finish after unlock")
		}
		if !r17BacklogContains(streamA, "a-event") || !r17BacklogContains(streamB, "b-event") {
			t.Fatal("parallel publications did not both land")
		}
	})

	t.Run("run_first_write_before_delete_rebuild_writes_nothing", func(t *testing.T) {
		harness := newR17Harness(t)
		const (
			requestID      = "req-r17-review-before-write"
			conversationID = "conv-r17-review-before-write"
		)
		gate := r17StageGate(t, harness, commandStageRunBeforePersist)
		payload := runPayload(t, conversationID, "run-r17-review-before-write", "msg-r17-review-before-write", "question")
		firstDone := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, payload))
			firstDone <- err
		}()
		gate.waitEntered(t, "run did not reach before-persist stage")
		old := r17Stream(t, harness, requestID)
		if err := harness.service.broker.Cancel(requestID, "remove before write"); err != nil {
			t.Fatalf("Cancel(old) error = %v", err)
		}
		if !harness.service.broker.RemoveIfIdle(requestID) {
			t.Fatal("RemoveIfIdle(old) = false, want true")
		}
		replacement, err := harness.service.broker.OpenStream(
			requestID, conversationID, 1, "replacement-model", "replacement-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, "replacement question",
		)
		if err != nil || replacement == nil {
			t.Fatalf("OpenStream(replacement) error = %v", err)
		}
		if replacement == old {
			t.Fatal("replacement reused old pointer before first write")
		}
		r17ReviewDecorateReplacement(t, replacement, "before-write")
		snapshot := r17ReviewSnapshotOf(replacement)
		gate.open()
		select {
		case err := <-firstDone:
			if err == nil {
				t.Fatal("run whose stream was removed before first write returned success")
			}
		case <-time.After(10 * time.Second):
			t.Fatal("before-write BidiAppend hung")
		}
		if got := r17UserMessageCount(t, harness.reopenStore(), conversationID); got != 0 {
			t.Fatalf("user messages after pre-write removal = %d, want 0", got)
		}
		if got := int(harness.calls.Load()); got != 0 {
			t.Fatalf("provider starts after pre-write removal = %d, want 0", got)
		}
		r17ReviewAssertSnapshotUnchanged(t, "run after pre-write removal", snapshot, r17ReviewSnapshotOf(replacement))
	})

	t.Run("run_after_write_delete_rebuild_keeps_persisted_ticket", func(t *testing.T) {
		harness := newR17Harness(t)
		const (
			requestID      = "req-r17-review-after-write"
			conversationID = "conv-r17-review-after-write"
		)
		gate := newR17Gate(t)
		harness.service.setRunPersistedTestHook(func() error {
			gate.arrive()
			return nil
		})
		t.Cleanup(func() { harness.service.setRunPersistedTestHook(nil) })
		payload := runPayload(t, conversationID, "run-r17-review-after-write", "msg-r17-review-after-write", "question")
		firstDone := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, payload))
			firstDone <- err
		}()
		gate.waitEntered(t, "run did not reach persisted hook")
		old := r17Stream(t, harness, requestID)
		if got := r17UserMessageCount(t, harness.reopenStore(), conversationID); got != 1 {
			t.Fatalf("persisted user messages before removal = %d, want 1", got)
		}
		if err := harness.service.broker.Cancel(requestID, "remove after write"); err != nil {
			t.Fatalf("Cancel(old) error = %v", err)
		}
		if !harness.service.broker.RemoveIfIdle(requestID) {
			t.Fatal("RemoveIfIdle(old) = false, want true")
		}
		replacement, err := harness.service.broker.OpenStream(
			requestID, conversationID, 1, "replacement-model", "replacement-name",
			agentv1.AgentMode_AGENT_MODE_PLAN, "replacement question",
		)
		if err != nil || replacement == nil {
			t.Fatalf("OpenStream(replacement) error = %v", err)
		}
		if replacement == old {
			t.Fatal("replacement reused old pointer after write")
		}
		snapshot := r17ReviewSnapshotOf(replacement)
		gate.open()
		select {
		case err := <-firstDone:
			if err == nil {
				t.Fatal("run whose stream was removed after write returned success")
			}
		case <-time.After(10 * time.Second):
			t.Fatal("after-write BidiAppend hung")
		}
		r17ReviewAssertSnapshotUnchanged(t, "old run continuation after removal", snapshot, r17ReviewSnapshotOf(replacement))
		if got := r17UserMessageCount(t, harness.reopenStore(), conversationID); got != 1 {
			t.Fatalf("persisted user messages after old continuation = %d, want 1", got)
		}
		if got := int(harness.calls.Load()); got != 0 {
			t.Fatalf("provider starts from old continuation = %d, want 0", got)
		}

		// 同首包再发只能恢复：复用已落盘 turn，不重复写历史，最终只启动一次 provider。
		if err := r17Append(t, harness.service, requestID, 1, payload, 15*time.Second); err != nil {
			t.Fatalf("recovery BidiAppend() error = %v", err)
		}
		r17WaitNewTurn(t, harness, conversationID, 1, 1)
		r17WaitTerminal(t, harness, requestID)
		if got := r17UserMessageCount(t, harness.reopenStore(), conversationID); got != 1 {
			t.Fatalf("user messages after recovery = %d, want 1", got)
		}
		if got := int(harness.calls.Load()); got != 1 {
			t.Fatalf("provider starts after recovery = %d, want 1", got)
		}
	})
}

// TestR17ReviewOldCleanupCannotRemoveReplacement 验证延迟清理按 expected 对象/来源/sequence
// 复核：即使 replacement 的 sequence 数值与旧回调相同，旧回调也不得删除 replacement。
func TestR17ReviewOldCleanupCannotRemoveReplacement(t *testing.T) {
	harness := newR17Harness(t)
	broker := harness.service.broker
	const (
		requestID      = "req-r17-review-old-cleanup"
		conversationID = "conv-r17-review-old-cleanup"
	)
	old, err := broker.OpenStream(
		requestID, conversationID, 1, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "old turn",
	)
	if err != nil || old == nil {
		t.Fatalf("OpenStream(old) error = %v", err)
	}
	old.mu.Lock()
	old.Status = StreamStatusCompleted
	old.mu.Unlock()
	oldSource := boundStreamSource(currentStreamGeneration(old))
	if !broker.scheduleTerminalCleanupAtSource(old, oldSource) {
		t.Fatal("scheduleTerminalCleanupAtSource(old) = false, want true")
	}
	oldSequence := old.TerminalCleanupSeq.Load()
	if oldSequence == 0 {
		t.Fatal("old cleanup sequence was not assigned")
	}
	if !broker.RemoveIfIdle(requestID) {
		t.Fatal("RemoveIfIdle(old) = false, want true")
	}
	replacement, err := broker.OpenStream(
		requestID, conversationID, 1, "replacement-model", "replacement-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "replacement turn",
	)
	if err != nil || replacement == nil {
		t.Fatalf("OpenStream(replacement) error = %v", err)
	}
	if replacement == old {
		t.Fatal("replacement reused old pointer")
	}
	// 让新对象的 cleanup sequence 与旧回调捕获的数值完全相同，排除靠数值防误删的假修复。
	replacement.mu.Lock()
	replacement.Status = StreamStatusCompleted
	replacement.TerminalCleanupSeq.Store(oldSequence)
	replacement.mu.Unlock()
	broker.runScheduledTerminalCleanupAtSource(old, oldSource, oldSequence)
	current, ok := broker.Get(requestID)
	if !ok || current != replacement {
		t.Fatal("old cleanup callback removed or replaced the new stream object")
	}
	replacement.mu.Lock()
	detached := replacement.Detached
	status := replacement.Status
	replacement.mu.Unlock()
	if detached {
		t.Fatal("old cleanup callback detached the new stream object")
	}
	if status != StreamStatusCompleted {
		t.Fatalf("replacement status mutated to %s", status)
	}
}

// TestR17ReviewOldCleanupCannotAffectReplacementViaRunSSE 用确定性交错验证：
// Subscribe 在取得目标指针后若目标已退役/替换，不能把订阅挂到退役对象；
// RunSSE 断连清理只能操作订阅时捕获的 expected 流，不能按 request_id 误伤替代流。
func TestR17ReviewOldCleanupCannotAffectReplacementViaRunSSE(t *testing.T) {
	t.Run("subscribe_rechecks_detached_after_lookup", func(t *testing.T) {
		harness := newR17Harness(t)
		broker := harness.service.broker
		const requestID = "req-r17-review-sse-subscribe"
		old, err := broker.OpenStream(
			requestID, "", 0, "", "", agentv1.AgentMode_AGENT_MODE_AGENT, "",
		)
		if err != nil || old == nil {
			t.Fatalf("OpenStream(old) error = %v", err)
		}
		gate := newR17Gate(t)
		setSubscribeAfterLookupTestHook(func(stream *ActiveStream) {
			if stream == old {
				gate.arrive()
			}
		})
		t.Cleanup(func() { setSubscribeAfterLookupTestHook(nil) })

		type subscribeResult struct {
			stream       *ActiveStream
			subscriberID string
			signal       <-chan struct{}
			err          error
		}
		resultCh := make(chan subscribeResult, 1)
		go func() {
			stream, subscriberID, signal, err := broker.subscribeWithStream(requestID)
			resultCh <- subscribeResult{stream: stream, subscriberID: subscriberID, signal: signal, err: err}
		}()
		gate.waitEntered(t, "Subscribe did not pause after target lookup")
		if !broker.RemoveIfIdle(requestID) {
			t.Fatal("RemoveIfIdle(old) = false, want true")
		}
		replacement, err := broker.OpenStream(
			requestID, "", 0, "", "", agentv1.AgentMode_AGENT_MODE_PLAN, "new-only-marker",
		)
		if err != nil || replacement == nil {
			t.Fatalf("OpenStream(replacement) error = %v", err)
		}
		if replacement == old {
			t.Fatal("replacement reused removed old pointer")
		}
		gate.open()

		var result subscribeResult
		select {
		case result = <-resultCh:
		case <-time.After(5 * time.Second):
			t.Fatal("Subscribe did not return after replacement was ready")
		}
		if result.err != nil {
			t.Fatalf("subscribeWithStream() error = %v", result.err)
		}
		if result.stream != replacement {
			t.Fatalf("Subscribe target = %p, want replacement %p", result.stream, replacement)
		}
		old.mu.Lock()
		oldSubscribers := len(old.Subscribers)
		oldDetached := old.Detached
		old.mu.Unlock()
		if !oldDetached {
			t.Fatal("removed old stream was not marked Detached")
		}
		if oldSubscribers != 0 {
			t.Fatalf("retired old stream subscribers = %d, want 0", oldSubscribers)
		}
		replacement.mu.Lock()
		_, subscribed := replacement.Subscribers[result.subscriberID]
		replacement.mu.Unlock()
		if !subscribed {
			t.Fatal("subscriber was not registered on replacement stream")
		}
		if err := broker.Publish(requestID, StreamEvent{Message: buildTextDeltaMessage("signal-check")}); err != nil {
			t.Fatalf("Publish(replacement) error = %v", err)
		}
		select {
		case <-result.signal:
		default:
			t.Fatal("subscriber signal was not notified by replacement stream publish")
		}
	})

	t.Run("run_sse_disconnect_cleanup_does_not_remove_replacement", func(t *testing.T) {
		harness := newR17Harness(t)
		broker := harness.service.broker
		const requestID = "req-r17-review-sse-disconnect"
		old, err := broker.OpenStream(
			requestID, "", 0, "", "", agentv1.AgentMode_AGENT_MODE_AGENT, "",
		)
		if err != nil || old == nil {
			t.Fatalf("OpenStream(old) error = %v", err)
		}
		subscriberID, _, err := broker.Subscribe(requestID)
		if err != nil {
			t.Fatalf("Subscribe(old) error = %v", err)
		}
		gate := newR17Gate(t)
		setRunSSEAfterUnsubscribeTestHook(func(stream *ActiveStream) {
			if stream == old {
				gate.arrive()
			}
		})
		t.Cleanup(func() { setRunSSEAfterUnsubscribeTestHook(nil) })
		remainingCh := make(chan int, 1)
		go func() {
			remainingCh <- harness.service.releaseRunSSESubscription(old, subscriberID)
		}()
		gate.waitEntered(t, "releaseRunSSESubscription did not pause after unsubscribe")
		if !broker.RemoveIfIdle(requestID) {
			t.Fatal("RemoveIfIdle(old) = false, want true")
		}
		replacement, err := broker.OpenStream(
			requestID, "", 0, "", "", agentv1.AgentMode_AGENT_MODE_PLAN, "new-only-marker",
		)
		if err != nil || replacement == nil {
			t.Fatalf("OpenStream(replacement) error = %v", err)
		}
		if replacement == old {
			t.Fatal("replacement reused removed old pointer")
		}
		before := r17ReviewSnapshotOf(replacement)
		gate.open()

		select {
		case remaining := <-remainingCh:
			if remaining != 0 {
				t.Fatalf("releaseRunSSESubscription() remaining = %d, want 0", remaining)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("releaseRunSSESubscription did not return")
		}
		current, ok := broker.Get(requestID)
		if !ok || current != replacement {
			t.Fatal("old RunSSE disconnect cleanup removed or replaced the new stream object")
		}
		replacement.mu.Lock()
		detached := replacement.Detached
		replacement.mu.Unlock()
		if detached {
			t.Fatal("old RunSSE disconnect cleanup detached the new stream object")
		}
		r17ReviewAssertSnapshotUnchanged(t, "RunSSE disconnect cleanup", before, r17ReviewSnapshotOf(replacement))
	})
}

// TestR17ReviewRemovedSourcePublishAtSourceDoesNotEmitEnd 验证普通来源发布原语不能制造
// 第二个 End：非终态拒绝 End，终态到达后该原语只忽略事件，终态原语保持唯一 End。
func TestR17ReviewRemovedSourcePublishAtSourceDoesNotEmitEnd(t *testing.T) {
	harness := newR17Harness(t)
	broker := harness.service.broker
	const requestID = "req-r17-review-publish-end"
	stream, err := broker.OpenStream(
		requestID, "conv-r17-review-publish-end", 1, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "turn",
	)
	if err != nil || stream == nil {
		t.Fatalf("OpenStream() error = %v", err)
	}
	source := boundStreamSource(currentStreamGeneration(stream))
	countEnds := func() int {
		stream.mu.Lock()
		defer stream.mu.Unlock()
		count := 0
		for _, event := range stream.Backlog {
			if event.End {
				count++
			}
		}
		return count
	}
	if err := broker.publishAtSource(stream, source, StreamEvent{
		End:                  true,
		TerminalErrorCode:    "unexpected",
		TerminalErrorMessage: "publishAtSource must not emit end",
	}); err == nil {
		t.Fatal("publishAtSource(non-terminal, End=true) error = nil, want rejection")
	}
	if got := countEnds(); got != 0 {
		t.Fatalf("publishAtSource(non-terminal, End=true) appended %d end events, want 0", got)
	}
	if err := broker.completeAtSource(stream, source, "", ""); err != nil {
		t.Fatalf("completeAtSource() error = %v", err)
	}
	if err := broker.publishAtSource(stream, source, StreamEvent{
		End:                  true,
		TerminalErrorCode:    "second",
		TerminalErrorMessage: "must be ignored on terminal stream",
	}); err != nil {
		t.Fatalf("publishAtSource(terminal, End=true) error = %v, want nil idempotent ignore", err)
	}
	if err := broker.completeAtSource(stream, source, "", ""); err != nil {
		t.Fatalf("duplicate completeAtSource() error = %v", err)
	}
	if got := countEnds(); got != 1 {
		t.Fatalf("terminal stream end events = %d, want 1", got)
	}
}
