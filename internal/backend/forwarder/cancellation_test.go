package forwarder

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"cursor/gen/agentv1"
	modeladapter "cursor/internal/backend/agent/model"
	legacyruntime "cursor/internal/runtime"
)

// 本文件覆盖阶段 4：取消来源由“已提交的 CancellationState”给出，而不是从 context.Canceled 推断。
// 所有时序都用 gate/channel 控制，不依赖 sleep 猜测。

// cancelMapResolver 按模型返回固定渠道 ID；未配置的模型返回错误（模拟无法确认计划渠道）。
type cancelMapResolver struct{ channels map[string]string }

func (resolver cancelMapResolver) SelectChannelForModel(_ context.Context, modelID string) (*legacyruntime.ResolvedChannel, error) {
	id, ok := resolver.channels[modelID]
	if !ok {
		return nil, fmt.Errorf("no channel for model %q", modelID)
	}
	return &legacyruntime.ResolvedChannel{ID: id}, nil
}

// panicCancelResolver 证明 supersede 分类不会为了旧请求去查询可变 resolver/事后配置。
type panicCancelResolver struct{ t *testing.T }

func (resolver panicCancelResolver) SelectChannelForModel(_ context.Context, modelID string) (*legacyruntime.ResolvedChannel, error) {
	resolver.t.Helper()
	resolver.t.Fatalf("supersede classification must not resolve old channel for model %q from mutable configuration", modelID)
	return nil, nil
}

// cancelRunPayload 与 runPayload 相同，但可指定模型，用来驱动真实的“换模型/换渠道”。
func cancelRunPayload(t *testing.T, modelID, conversationID, runID, messageID, text string) []byte {
	t.Helper()
	payload, err := proto.Marshal(&agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_RunRequest{
		RunRequest: &agentv1.AgentRunRequest{
			ConversationId: stringPtr(conversationID),
			RunId:          stringPtr(runID),
			RequestedModel: &agentv1.RequestedModel{ModelId: modelID},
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

func cancelStartRun(t *testing.T, harness *r17Harness, requestID, modelID, conversationID, text string) <-chan error {
	t.Helper()
	payload := cancelRunPayload(t, modelID, conversationID, "run-"+requestID, "msg-"+requestID, text)
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, payload))
		done <- err
	}()
	return done
}

// capturedFor 返回某请求的指定名称事件 payload（含 stage 事件的 Fields）。
func capturedFor(capture *stageTestCapture, name string, requestID string) []map[string]any {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	var matched []map[string]any
	for _, item := range capture.capture {
		if item.Event.Event != name {
			continue
		}
		merged := map[string]any{"status": item.Event.Status, "error_category": item.Event.ErrorCategory}
		for key, value := range item.Event.Fields {
			merged[key] = value
		}
		if item.Payload != nil {
			if data, ok := item.Payload.Data.(map[string]any); ok {
				for key, value := range data {
					merged[key] = value
				}
			}
		}
		// stage 事件的请求 ID 在 Event 上；debug 事件（provider_stream_finished 等）在 payload 的 request_id 里。
		if item.Event.CursorRequestID != requestID && fmt.Sprint(merged["request_id"]) != requestID {
			continue
		}
		matched = append(matched, merged)
	}
	return matched
}

// cancelBarrier 用 metadata 命令冲刷 actor 队列。终态流的 actor 可能已经退出，
// 此时迟到事件已被丢弃，errProviderLoopInterrupted 同样表示“没有更多待处理命令”。
func cancelBarrier(t *testing.T, harness *r17Harness, stream *ActiveStream, requestID string, conversationID string) {
	t.Helper()
	err := harness.service.postStreamCommandWait(stream, streamCommand{
		Kind:   streamCommandMetadata,
		Intent: InboundIntent{Kind: "metadata", RequestID: requestID, ConversationID: conversationID},
	})
	if err != nil && !errors.Is(err, errProviderLoopInterrupted) {
		t.Fatalf("barrier command error = %v", err)
	}
}

func cancelCommittedState(stream *ActiveStream) *CancellationState {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.Cancellation == nil {
		return nil
	}
	copied := *stream.Cancellation
	return &copied
}

func TestProviderTerminalCancelSourceUsesCommittedSourceAndTypedTimeouts(t *testing.T) {
	committed := &CancellationState{Source: cancelSourceChannelSwitch}
	typed := []struct {
		name string
		err  error
	}{
		{"connect", &modeladapter.LivenessTimeoutError{Phase: modeladapter.LivenessPhaseConnect, Timeout: time.Second}},
		{"first_event", &modeladapter.LivenessTimeoutError{Phase: modeladapter.LivenessPhaseFirstEvent, Timeout: time.Second}},
		{"call", &modeladapter.LivenessTimeoutError{Phase: modeladapter.LivenessPhaseCall, Timeout: time.Second}},
		{"idle", &modeladapter.StreamIdleTimeoutError{Timeout: time.Second}},
	}
	for _, test := range typed {
		t.Run("typed_"+test.name, func(t *testing.T) {
			wrapped := providerTerminalError{cause: fmt.Errorf("attempt failed: %w", test.err)}
			for _, state := range []*CancellationState{nil, committed} {
				if got := providerTerminalCancelSource(state, wrapped); got != cancelSourceProviderTimeout {
					t.Fatalf("typed %s timeout = %q, want provider_timeout (committed=%v)", test.name, got, state != nil)
				}
			}
		})
	}
	for _, test := range []struct {
		name      string
		committed *CancellationState
		err       error
		want      string
	}{
		{"deadline exceeded", nil, context.DeadlineExceeded, cancelSourceProviderTimeout},
		{"canceled with committed source", committed, context.Canceled, cancelSourceChannelSwitch},
		{"canceled wrapped with committed source", &CancellationState{Source: cancelSourceUser}, providerTerminalError{cause: fmt.Errorf("x: %w", context.Canceled)}, cancelSourceUser},
		{"canceled without committed source is not a user cancel", nil, context.Canceled, cancelSourceContext},
		{"provider failure is not a cancel", nil, &modeladapter.HTTPStatusError{StatusCode: 503, Attempt: 1}, cancelSourceNotApplicable},
		{"provider failure not rewritten by a later cancel", committed, &modeladapter.HTTPStatusError{StatusCode: 503, Attempt: 1}, cancelSourceNotApplicable},
		{"success", committed, nil, cancelSourceNotApplicable},
		{"unrelated error", nil, errors.New("boom"), cancelSourceNotApplicable},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := providerTerminalCancelSource(test.committed, test.err); got != test.want {
				t.Fatalf("providerTerminalCancelSource() = %q, want %q", got, test.want)
			}
		})
	}
	// Attribution 保持原有取值，续写逻辑不受新增 CancelSource 影响。
	if got := providerTerminalAttribution(context.Canceled); got != "client" {
		t.Fatalf("Attribution(context.Canceled) = %q, want client (unchanged)", got)
	}
	if got := providerTerminalAttribution(context.DeadlineExceeded); got != "deadline" {
		t.Fatalf("Attribution(DeadlineExceeded) = %q, want deadline (unchanged)", got)
	}
}

func TestCancellationCommitIsFirstWinsAndGenerationScoped(t *testing.T) {
	capture := &stageTestCapture{}
	service := newStageTestService(t, capture)
	stream, oldSource, err := service.broker.openStreamWithSource("req-commit", "conv-commit", 1, "m", "m", agentv1.AgentMode_AGENT_MODE_AGENT, "old")
	if err != nil || stream == nil {
		t.Fatalf("open stream: %v", err)
	}
	intent := InboundIntent{Kind: "cancel", RequestID: "req-commit", ConversationID: "conv-commit"}

	if !service.commitCancellationAtEnqueue(stream, oldSource, intent, cancelSourceChannelSwitch) {
		t.Fatal("first commit should succeed")
	}
	if service.commitCancellationAtEnqueue(stream, oldSource, intent, cancelSourceUser) {
		t.Fatal("second commit must not overwrite the first")
	}
	state := cancelCommittedState(stream)
	if state == nil || state.Source != cancelSourceChannelSwitch || state.ReasonCode != cancelReasonChannelChanged || state.Generation != oldSource.generation || state.RequestedAt.IsZero() {
		t.Fatalf("committed state = %+v", state)
	}

	// 取消目标会话不匹配：handler 会忽略它，入队时也不得提交。
	other, otherSource, err := service.broker.openStreamWithSource("req-other", "conv-other", 1, "m", "m", agentv1.AgentMode_AGENT_MODE_AGENT, "x")
	if err != nil {
		t.Fatal(err)
	}
	if service.commitCancellationAtEnqueue(other, otherSource, InboundIntent{ConversationID: "conv-elsewhere"}, cancelSourceUser) || cancelCommittedState(other) != nil {
		t.Fatal("conversation mismatch must not commit a cancellation")
	}

	// 换代：旧代状态被清空；以旧代 source 迟到入队的取消不得提交到新代。
	_, newSource, err := service.broker.openStreamWithSource("req-commit", "conv-commit", 2, "m", "m", agentv1.AgentMode_AGENT_MODE_AGENT, "new")
	if err != nil {
		t.Fatal(err)
	}
	if newSource.generation == oldSource.generation {
		t.Fatal("expected a new generation")
	}
	if cancelCommittedState(stream) != nil {
		t.Fatal("new generation inherited the old generation's cancellation")
	}
	if service.commitCancellationAtEnqueue(stream, oldSource, intent, cancelSourceUser) {
		t.Fatal("late enqueue for the old generation must not commit")
	}
	if cancelCommittedState(stream) != nil {
		t.Fatal("old-generation cancel polluted the new generation")
	}
	if !service.commitCancellationAtEnqueue(stream, newSource, intent, cancelSourceUser) {
		t.Fatal("current generation commit should succeed")
	}
	// 终态流不再接受提交。
	stream.mu.Lock()
	stream.Cancellation = nil
	stream.Status = StreamStatusCompleted
	stream.mu.Unlock()
	if service.commitCancellationAtEnqueue(stream, newSource, intent, cancelSourceUser) {
		t.Fatal("terminal stream must not accept a cancellation")
	}
}

func TestCancelReasonCodeIsFixedEnum(t *testing.T) {
	for source, want := range map[string]string{
		cancelSourceUser:            cancelReasonUserRequested,
		cancelSourceSuperseded:      cancelReasonNewRequest,
		cancelSourceChannelSwitch:   cancelReasonChannelChanged,
		cancelSourceDisconnect:      cancelReasonClientDisconnect,
		cancelSourceProviderTimeout: cancelReasonProviderTimeout,
		cancelSourceContext:         cancelReasonContextCanceled,
		cancelSourceUnknown:         cancelReasonUnspecifiedSource,
		"anything the client sent":  cancelReasonUnspecifiedSource,
	} {
		if got := cancelReasonCodeForSource(source); got != want {
			t.Errorf("cancelReasonCodeForSource(%q) = %q, want %q", source, got, want)
		}
	}
}

func TestSupersedeCancelSourceNeverFabricatesChannelSwitch(t *testing.T) {
	service := newStageTestService(t, &stageTestCapture{})
	service.resolver = cancelMapResolver{channels: map[string]string{"model-a": "chan-a", "model-b": "chan-b", "model-a2": "chan-a"}}
	newOld := func(modelID string, active bool, resolved string) *ActiveStream {
		stream := &ActiveStream{ModelID: modelID, ProviderActive: active}
		stream.ProviderStreamStats.ResolvedChannelID = resolved
		return stream
	}
	for _, test := range []struct {
		name         string
		old          *ActiveStream
		newPlannedID string
		want         string
	}{
		{"actual channel differs", newOld("model-a", true, "chan-a"), "chan-b", cancelSourceChannelSwitch},
		{"actual channel same", newOld("model-a", true, "chan-a"), "chan-a", cancelSourceSuperseded},
		{"actual channel (fallback) wins over old plan", newOld("model-a", true, "chan-fallback"), "chan-a", cancelSourceChannelSwitch},
		{"no actual channel ignores old resolver plan: differs", newOld("model-a", true, ""), "chan-b", cancelSourceSuperseded},
		{"no actual channel ignores old resolver plan: same", newOld("model-a2", true, ""), "chan-a", cancelSourceSuperseded},
		{"inactive provider ignores a stale resolved channel", newOld("model-a", false, "chan-stale"), "chan-a", cancelSourceSuperseded},
		{"old channel unknown", newOld("model-unknown", false, ""), "chan-b", cancelSourceSuperseded},
		{"new channel unknown", newOld("model-a", true, "chan-a"), "", cancelSourceSuperseded},
		{"nil old stream", nil, "chan-b", cancelSourceSuperseded},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := service.supersedeCancelSource(test.old, test.newPlannedID); got != test.want {
				t.Fatalf("supersedeCancelSource() = %q, want %q", got, test.want)
			}
		})
	}
	t.Run("never consults mutable resolver for old channel", func(t *testing.T) {
		service.resolver = panicCancelResolver{t: t}
		old := newOld("model-a", true, "")
		if got := service.supersedeCancelSource(old, "chan-b"); got != cancelSourceSuperseded {
			t.Fatalf("unresolved old channel with mutable resolver = %q, want request_superseded", got)
		}
		// 即使旧模型事后被重新映射到与旧计划不同的渠道，也不能把配置当成旧请求的实际渠道。
		service.resolver = cancelMapResolver{channels: map[string]string{"model-a": "chan-moved"}}
		if got := service.supersedeCancelSource(old, "chan-b"); got != cancelSourceSuperseded {
			t.Fatalf("unresolved old channel after config move = %q, want request_superseded", got)
		}
	})
}

// 取消 intent 入队时就必须提交来源：actor 此时正忙于别的命令，取消命令还排在队列里。
func TestCancelIntentCommitsSourceAtEnqueueWhileActorIsBusy(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-enqueue-commit"
		conversationID = "conv-enqueue-commit"
	)
	stream, _ := r17CancelSeedInFlight(t, harness, requestID, conversationID)
	t.Cleanup(func() { r17CancelStopStreamActor(t, harness, stream) })

	blocked := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseActor := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseActor)
	var blockOnce sync.Once
	harness.service.setActorDequeueTestHook(func(_ *ActiveStream, command streamCommand) {
		if command.Kind == streamCommandMetadata {
			blockOnce.Do(func() {
				close(blocked)
				<-release
			})
		}
	})
	t.Cleanup(func() { harness.service.setActorDequeueTestHook(nil) })

	barrier := make(chan error, 1)
	go func() {
		barrier <- harness.service.postStreamCommandWait(stream, streamCommand{
			Kind:   streamCommandMetadata,
			Intent: InboundIntent{Kind: "metadata", RequestID: requestID, ConversationID: conversationID},
		})
	}()
	waitSignal(t, blocked, 5*time.Second, "actor did not reach the blocking command")

	cancelDone := make(chan error, 1)
	go func() {
		cancelDone <- harness.service.dispatchInboundIntent(InboundIntent{Kind: "cancel", RequestID: requestID, ConversationID: conversationID, CancelOrigin: cancelSourceUser})
	}()
	r17Wait(t, 5*time.Second, "cancel source was not committed at enqueue time", func() bool {
		return cancelCommittedState(stream) != nil
	})
	state := cancelCommittedState(stream)
	if state.Source != cancelSourceUser || state.Terminalized {
		t.Fatalf("state at enqueue = %+v, want user_cancel and not terminalized", state)
	}
	stream.mu.Lock()
	status := stream.Status
	stream.mu.Unlock()
	if isTerminalStreamStatus(status) {
		t.Fatalf("cancel was processed before the actor was released (status=%s); the test would not prove enqueue-time commit", status)
	}

	releaseActor()
	if err := <-cancelDone; err != nil {
		t.Fatalf("cancel dispatch error = %v", err)
	}
	if err := <-barrier; err != nil {
		t.Fatalf("barrier error = %v", err)
	}
	stream.mu.Lock()
	status = stream.Status
	stats := stream.ProviderStreamStats
	stream.mu.Unlock()
	if status != StreamStatusCanceled || stats.CancelSource != cancelSourceUser || stats.Attribution != "client" {
		t.Fatalf("after cancel: status=%s cancel_source=%q attribution=%q", status, stats.CancelSource, stats.Attribution)
	}
	if state := cancelCommittedState(stream); state == nil || !state.Terminalized {
		t.Fatalf("committed state should be terminalized: %+v", state)
	}
	terminals := capturedFor(capture, requestTerminalCommittedEvent, requestID)
	if len(terminals) != 1 || terminals[0]["cancel_source"] != cancelSourceUser || terminals[0]["cancel_reason_code"] != cancelReasonUserRequested || terminals[0]["result"] != "canceled" {
		t.Fatalf("terminal events = %+v", terminals)
	}
	received := capturedFor(capture, requestCancelReceivedEvent, requestID)
	if len(received) != 1 || received[0]["cancel_source"] != cancelSourceUser {
		t.Fatalf("cancel received events = %+v", received)
	}
}

// 已提交的来源先到先得：之后到达的用户取消不改写“换渠道”来源。
func TestCommittedCancelSourceWinsOverLaterCancelIntent(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-committed-wins"
		conversationID = "conv-committed-wins"
	)
	stream, _ := r17CancelSeedInFlight(t, harness, requestID, conversationID)
	t.Cleanup(func() { r17CancelStopStreamActor(t, harness, stream) })
	source := boundStreamSource(currentStreamGeneration(stream))
	if !harness.service.commitCancellationAtEnqueue(stream, source, InboundIntent{ConversationID: conversationID}, cancelSourceChannelSwitch) {
		t.Fatal("commit failed")
	}
	if err := harness.service.dispatchInboundIntent(InboundIntent{Kind: "cancel", RequestID: requestID, ConversationID: conversationID}); err != nil {
		t.Fatalf("cancel dispatch error = %v", err)
	}
	received := capturedFor(capture, requestCancelReceivedEvent, requestID)
	terminals := capturedFor(capture, requestTerminalCommittedEvent, requestID)
	if len(received) != 1 || received[0]["cancel_source"] != cancelSourceChannelSwitch || len(terminals) != 1 || terminals[0]["cancel_source"] != cancelSourceChannelSwitch {
		t.Fatalf("received=%+v terminals=%+v, want channel_switch from the committed state", received, terminals)
	}
	stream.mu.Lock()
	got := stream.ProviderStreamStats.CancelSource
	stream.mu.Unlock()
	if got != cancelSourceChannelSwitch {
		t.Fatalf("stats cancel source = %q", got)
	}
}

// RunSSE 断连的 orphan 取消在 actor 内直接处理：同样提交 client_disconnect 来源。
func TestOrphanCancelCommitsClientDisconnectSource(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-orphan-source"
		conversationID = "conv-orphan-source"
	)
	stream, _ := r17CancelSeedInFlight(t, harness, requestID, conversationID)
	t.Cleanup(func() { r17CancelStopStreamActor(t, harness, stream) })
	if err := harness.service.handleCancelIntent(InboundIntent{
		Kind: "cancel", RequestID: requestID, CancelReason: "[canceled] RunSSE client disconnected", CancelOrigin: cancelSourceDisconnect,
		streamGeneration: currentStreamGeneration(stream), streamGenerationBound: true, expectedStream: stream,
	}); err != nil {
		t.Fatalf("orphan cancel error = %v", err)
	}
	terminals := capturedFor(capture, requestTerminalCommittedEvent, requestID)
	if len(terminals) != 1 || terminals[0]["cancel_source"] != cancelSourceDisconnect || terminals[0]["cancel_reason_code"] != cancelReasonClientDisconnect {
		t.Fatalf("terminal events = %+v", terminals)
	}
}

// provider 终态事件携带 cancel_source：typed 超时 → provider_timeout；无来源的 context.Canceled → context_canceled；
// 普通 provider 失败 → not_applicable。Attribution 不变。
func TestProviderTerminalEventsReportCancelSource(t *testing.T) {
	for _, test := range []struct {
		name            string
		err             error
		wantCancel      string
		wantAttribution string
	}{
		{"connect timeout", &modeladapter.LivenessTimeoutError{Phase: modeladapter.LivenessPhaseConnect, Timeout: time.Second}, cancelSourceProviderTimeout, ""},
		{"first event timeout", &modeladapter.LivenessTimeoutError{Phase: modeladapter.LivenessPhaseFirstEvent, Timeout: time.Second}, cancelSourceProviderTimeout, ""},
		{"call timeout", &modeladapter.LivenessTimeoutError{Phase: modeladapter.LivenessPhaseCall, Timeout: time.Second}, cancelSourceProviderTimeout, ""},
		{"stream idle timeout", &modeladapter.StreamIdleTimeoutError{Timeout: time.Second}, cancelSourceProviderTimeout, "deadline"},
		{"deadline exceeded", context.DeadlineExceeded, cancelSourceProviderTimeout, "deadline"},
		{"canceled without committed source", context.Canceled, cancelSourceContext, "client"},
		{"provider failure", &modeladapter.HTTPStatusError{StatusCode: 503, Attempt: 1}, cancelSourceNotApplicable, "provider"},
	} {
		t.Run(test.name, func(t *testing.T) {
			harness := newR17Harness(t)
			capture := generationIsolationCaptureService(t, harness)
			requestID := "req-term-" + strings.ReplaceAll(test.name, " ", "-")
			harness.setHandler(func(int, context.Context, modeladapter.StreamRequest, func(modeladapter.ModelEvent) error) error {
				return test.err
			})
			r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, "conv-"+requestID, 1), "BidiAppend")
			generationIsolationWaitTerminal(t, harness, requestID)
			finished := capturedFor(capture, "provider_stream_finished", requestID)
			if len(finished) != 1 {
				t.Fatalf("provider_stream_finished events = %d, want 1", len(finished))
			}
			if finished[0]["cancel_source"] != test.wantCancel {
				t.Fatalf("cancel_source = %v, want %q (event=%#v)", finished[0]["cancel_source"], test.wantCancel, finished[0])
			}
			if test.wantAttribution != "" && finished[0]["attribution"] != test.wantAttribution {
				t.Fatalf("attribution = %v, want %q", finished[0]["attribution"], test.wantAttribution)
			}
			// 非用户取消的终态不会产生取消终态事件，也不会提交取消状态。
			if terminals := capturedFor(capture, requestTerminalCommittedEvent, requestID); len(terminals) != 0 {
				t.Fatalf("non-cancel terminal produced cancel terminal events: %+v", terminals)
			}
			if state := cancelCommittedState(r17Stream(t, harness, requestID)); state != nil {
				t.Fatalf("provider failure committed a cancellation: %+v", state)
			}
		})
	}
}

// 取消与 provider completed 竞争：取消先被 actor 处理时，迟到 completed 不产生第二个终态。
func TestCancelWinsRaceAgainstLateProviderCompletedOnlyOneTerminal(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-cancel-race"
		conversationID = "conv-cancel-race"
	)
	started := make(chan struct{})
	release := make(chan struct{})
	lateDone := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	harness.setHandler(func(_ int, _ context.Context, _ modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		close(started)
		<-release // 忽略取消，模拟上游在停止之后仍返回 completed。
		_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "late"})
		_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, FinishReason: "stop", UsagePresent: true})
		close(lateDone)
		return nil
	})
	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 1), "BidiAppend")
	waitSignal(t, started, 5*time.Second, "provider did not start")
	stream := r17Stream(t, harness, requestID)

	if err := harness.service.dispatchInboundIntent(InboundIntent{Kind: "cancel", RequestID: requestID, ConversationID: conversationID, CancelOrigin: cancelSourceUser}); err != nil {
		t.Fatalf("cancel error = %v", err)
	}
	releaseOnce.Do(func() { close(release) })
	waitSignal(t, lateDone, 5*time.Second, "late provider events were not delivered")
	cancelBarrier(t, harness, stream, requestID, conversationID)

	stream.mu.Lock()
	status := stream.Status
	stream.mu.Unlock()
	if status != StreamStatusCanceled {
		t.Fatalf("status = %s, want canceled", status)
	}
	if terminals := capturedFor(capture, requestTerminalCommittedEvent, requestID); len(terminals) != 1 || terminals[0]["cancel_source"] != cancelSourceUser {
		t.Fatalf("terminal events = %+v, want exactly one user_cancel", terminals)
	}
	if got := r17CancelEndEvents(stream); got != 1 {
		t.Fatalf("canceled end events = %d, want 1", got)
	}
	if texts := r17AssistantTexts(t, harness.store, conversationID); len(texts) != 0 {
		t.Fatalf("late completed text was committed after cancel: %#v", texts)
	}
}

// provider 先完成时，之后到达的取消不产生取消终态，也不提交取消状态。
func TestLateCancelAfterProviderCompletedProducesNoCancelTerminal(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-complete-then-cancel"
		conversationID = "conv-complete-then-cancel"
	)
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		return r17SuccessReply("done")(call, ctx, req, sink)
	})
	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 1), "BidiAppend")
	generationIsolationWaitTerminal(t, harness, requestID)
	stream := r17Stream(t, harness, requestID)
	_ = harness.service.dispatchInboundIntent(InboundIntent{Kind: "cancel", RequestID: requestID, ConversationID: conversationID})
	stream.mu.Lock()
	status := stream.Status
	stream.mu.Unlock()
	if status != StreamStatusCompleted {
		t.Fatalf("late cancel rewrote the terminal: status=%s", status)
	}
	if terminals := capturedFor(capture, requestTerminalCommittedEvent, requestID); len(terminals) != 0 {
		t.Fatalf("late cancel produced terminal events: %+v", terminals)
	}
	if state := cancelCommittedState(stream); state != nil {
		t.Fatalf("late cancel committed state on a terminal stream: %+v", state)
	}
}

// 真实换渠道/换模型的并发场景：
// A（渠道 chan-a）阻塞中，同会话发起新请求 B；B 的计划渠道不同 → A 以 channel_switch 取消，
// 相同或无法确认 → request_superseded。A 迟到的 completed/文本/stream_close 不影响 B，只有 B 完成。
func TestRealChannelSwitchCancelsOldRequestAndIsolatesLateEvents(t *testing.T) {
	for _, test := range []struct {
		name       string
		newModel   string
		wantSource string
		wantReason string
	}{
		{"different channel", "model-b", cancelSourceChannelSwitch, cancelReasonChannelChanged},
		{"same channel different request", "model-a-again", cancelSourceSuperseded, cancelReasonNewRequest},
		{"new channel cannot be resolved", "model-unresolvable", cancelSourceSuperseded, cancelReasonNewRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			harness := newR17Harness(t)
			harness.service.resolver = cancelMapResolver{channels: map[string]string{
				"model-a": "chan-a", "model-b": "chan-b", "model-a-again": "chan-a",
			}}
			capture := generationIsolationCaptureService(t, harness)
			const (
				requestA       = "req-switch-A"
				requestB       = "req-switch-B"
				conversationID = "conv-real-switch"
			)
			startedA := make(chan struct{})
			releaseA := make(chan struct{})
			lateA := make(chan struct{})
			var releaseOnce sync.Once
			t.Cleanup(func() { releaseOnce.Do(func() { close(releaseA) }) })
			var bStarted, bCanceled atomic.Bool
			harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
				if req.ModelID == "model-a" {
					req.OnChannelResolved(channelResolution("chan-a", 1, ""))
					close(startedA)
					<-ctx.Done() // 被换渠道取消
					<-releaseA   // 之后迟到返回 completed
					_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "late-from-A"})
					_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, FinishReason: "stop", UsagePresent: true})
					close(lateA)
					return nil
				}
				bStarted.Store(true)
				req.OnChannelResolved(channelResolution("chan-b", 1, ""))
				defer func() {
					if ctx.Err() != nil {
						bCanceled.Store(true)
					}
				}()
				return r17SuccessReply("reply-from-B")(call, ctx, req, sink)
			})

			r17WaitAppendOK(t, cancelStartRun(t, harness, requestA, "model-a", conversationID, "question A"), "request A")
			waitSignal(t, startedA, 5*time.Second, "provider A did not start")
			streamA := r17Stream(t, harness, requestA)
			if got := channelFactsStats(streamA).ResolvedChannelID; got != "chan-a" {
				t.Fatalf("A resolved channel = %q, want chan-a", got)
			}

			r17WaitAppendOK(t, cancelStartRun(t, harness, requestB, test.newModel, conversationID, "question B"), "request B")
			// 新请求发起时 A 已被取消并提交了正确的来源。
			stateA := cancelCommittedState(streamA)
			if stateA == nil || stateA.Source != test.wantSource || stateA.ReasonCode != test.wantReason {
				t.Fatalf("A cancellation state = %+v, want source %q", stateA, test.wantSource)
			}

			// A 迟到的 completed/文本/stream_close 在 B 进行/完成之后才到达。
			releaseOnce.Do(func() { close(releaseA) })
			waitSignal(t, lateA, 5*time.Second, "provider A did not deliver late events")
			cancelBarrier(t, harness, streamA, requestA, conversationID)
			generationIsolationWaitTerminal(t, harness, requestB)

			streamB := r17Stream(t, harness, requestB)
			streamA.mu.Lock()
			statusA := streamA.Status
			sourceA := streamA.ProviderStreamStats.CancelSource
			streamA.mu.Unlock()
			streamB.mu.Lock()
			statusB := streamB.Status
			streamB.mu.Unlock()
			if statusA != StreamStatusCanceled || sourceA != test.wantSource {
				t.Fatalf("A: status=%s cancel_source=%q, want canceled/%q", statusA, sourceA, test.wantSource)
			}
			if statusB != StreamStatusCompleted || bCanceled.Load() || !bStarted.Load() {
				t.Fatalf("B: status=%s canceled=%v started=%v, want completed and untouched", statusB, bCanceled.Load(), bStarted.Load())
			}

			// 只有 A 一个取消终态；B 正常完成，没有取消终态。
			terminalsA := capturedFor(capture, requestTerminalCommittedEvent, requestA)
			if len(terminalsA) != 1 || terminalsA[0]["cancel_source"] != test.wantSource || terminalsA[0]["cancel_reason_code"] != test.wantReason {
				t.Fatalf("A terminal events = %+v", terminalsA)
			}
			if terminalsA[0]["actual_channel_id"] != "chan-a" || terminalsA[0]["actual_channel_name"] != "name-chan-a" {
				t.Fatalf("A terminal actual channel = (%#v, %#v), want (chan-a, name-chan-a)",
					terminalsA[0]["actual_channel_id"], terminalsA[0]["actual_channel_name"])
			}
			if terminalsB := capturedFor(capture, requestTerminalCommittedEvent, requestB); len(terminalsB) != 0 {
				t.Fatalf("B produced terminal cancel events: %+v", terminalsB)
			}
			receivedA := capturedFor(capture, requestCancelReceivedEvent, requestA)
			if len(receivedA) != 1 || receivedA[0]["cancel_source"] != test.wantSource {
				t.Fatalf("A cancel received events = %+v", receivedA)
			}
			finishedA := capturedFor(capture, "provider_stream_finished", requestA)
			if len(finishedA) != 1 || finishedA[0]["cancel_source"] != test.wantSource || finishedA[0]["actual_channel_id"] != "chan-a" {
				t.Fatalf("A provider_stream_finished = %+v", finishedA)
			}
			finishedB := capturedFor(capture, "provider_stream_finished", requestB)
			if len(finishedB) != 1 || finishedB[0]["actual_channel_id"] != "chan-b" || finishedB[0]["cancel_source"] != cancelSourceNotApplicable {
				t.Fatalf("B provider_stream_finished = %+v", finishedB)
			}

			// 历史中只有 B 的回复，A 迟到文本没有落盘。
			if texts := r17AssistantTexts(t, harness.store, conversationID); strings.Join(texts, "|") != "reply-from-B" {
				t.Fatalf("assistant texts = %#v, want only reply-from-B", texts)
			}
		})
	}
}

// 旧代的迟到取消被忽略并记录 request_cancel_ignored，不改变新代的取消状态。
func TestStaleGenerationCancelDoesNotTouchNewGenerationCancellationState(t *testing.T) {
	capture := &stageTestCapture{}
	service := newStageTestService(t, capture)
	stream, oldSource, err := service.broker.openStreamWithSource("req-stale-state", "conv-stale-state", 1, "m", "m", agentv1.AgentMode_AGENT_MODE_AGENT, "old")
	if err != nil {
		t.Fatal(err)
	}
	_, newSource, err := service.broker.openStreamWithSource("req-stale-state", "conv-stale-state", 2, "m", "m", agentv1.AgentMode_AGENT_MODE_AGENT, "new")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.handleCancelIntent(InboundIntent{
		Kind: "cancel", RequestID: "req-stale-state", ConversationID: "conv-stale-state", CancelOrigin: cancelSourceUser,
		streamGeneration: oldSource.generation, streamGenerationBound: true, expectedStream: stream,
	}); err != nil {
		t.Fatalf("stale cancel error = %v", err)
	}
	ignored := capture.eventNamed(requestCancelIgnoredEvent)
	if len(ignored) != 1 || ignored[0].Fields["result"] != "generation_mismatch" {
		t.Fatalf("ignored events = %+v", ignored)
	}
	if state := cancelCommittedState(stream); state != nil {
		t.Fatalf("stale cancel committed state: %+v", state)
	}
	if len(capture.eventNamed(requestTerminalCommittedEvent)) != 0 {
		t.Fatal("stale cancel produced a terminal event")
	}
	stream.mu.Lock()
	status, generation := stream.Status, stream.Generation
	stream.mu.Unlock()
	if isTerminalStreamStatus(status) || generation != newSource.generation {
		t.Fatalf("new generation disturbed: status=%s generation=%d", status, generation)
	}
}
