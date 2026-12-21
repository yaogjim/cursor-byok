package forwarder

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	modeladapter "cursor/internal/backend/agent/model"
	"cursor/internal/observability"
)

// 本文件验证“实际渠道事实”链路：provider 层 OnChannelResolved → 流统计 → 终态事件。
// 约束：只有当前 provider pass、当前 generation 的回调才能写入；旧 pass/旧代的迟到回调一律丢弃。

func channelResolution(id string, attempt int, fallbackFrom string) modeladapter.ChannelResolution {
	return modeladapter.ChannelResolution{
		ID:             id,
		Name:           "name-" + id,
		Provider:       "openai",
		ProviderModel:  "model-" + id,
		AttemptIndex:   attempt,
		IsFallback:     fallbackFrom != "",
		FallbackFromID: fallbackFrom,
	}
}

// channelFactsPayload 取指定名称的最后一条已捕获事件的 payload 字段。
func channelFactsPayload(t *testing.T, capture *stageTestCapture, eventName string) map[string]any {
	t.Helper()
	capture.mu.Lock()
	defer capture.mu.Unlock()
	var found *observability.Capture
	for index := range capture.capture {
		if capture.capture[index].Event.Event == eventName {
			found = &capture.capture[index]
		}
	}
	if found == nil {
		t.Fatalf("missing captured event %q", eventName)
	}
	payload, ok := found.Payload.Data.(map[string]any)
	if !ok {
		t.Fatalf("event %q payload = %#v, want map", eventName, found.Payload.Data)
	}
	return payload
}

func channelFactsStats(stream *ActiveStream) ProviderStreamStats {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.ProviderStreamStats
}

func TestRecordResolvedChannelRequiresCurrentTokenGenerationAndAttachment(t *testing.T) {
	service, stream, _ := testCheckpointBlobProjection(t)
	stream.mu.Lock()
	stream.CurrentProviderToken = 5
	generation := stream.Generation
	stream.ProviderStreamStats = ProviderStreamStats{Attempt: 1}
	stream.mu.Unlock()
	source := boundStreamSource(generation)

	if !service.recordResolvedChannel(stream, source, 5, channelResolution("ch-a", 1, "")) {
		t.Fatal("current pass callback rejected")
	}
	stats := channelFactsStats(stream)
	if stats.ResolvedChannelID != "ch-a" || stats.ResolvedChannelName != "name-ch-a" || stats.ResolvedProvider != "openai" ||
		stats.ResolvedProviderModel != "model-ch-a" || stats.ChannelAttemptIndex != 1 || stats.FallbackUsed {
		t.Fatalf("stats after first channel = %#v", stats)
	}

	// fallback：后一次上报覆盖前一次，并带上切换来源。
	if !service.recordResolvedChannel(stream, source, 5, channelResolution("ch-b", 2, "ch-a")) {
		t.Fatal("fallback callback rejected")
	}
	stats = channelFactsStats(stream)
	if stats.ResolvedChannelID != "ch-b" || stats.ChannelAttemptIndex != 2 || !stats.FallbackUsed || stats.FallbackFromChannelID != "ch-a" {
		t.Fatalf("stats after fallback = %#v", stats)
	}

	// 旧 provider pass（token 已被新 pass 取代）的迟到回调不得改写当前 pass。
	if service.recordResolvedChannel(stream, source, 4, channelResolution("ch-stale-pass", 1, "")) {
		t.Fatal("stale provider token callback accepted")
	}
	if service.recordResolvedChannel(stream, source, 0, channelResolution("ch-zero-token", 1, "")) {
		t.Fatal("zero token callback accepted")
	}
	// 旧 generation 的回调同样被丢弃。
	if service.recordResolvedChannel(stream, boundStreamSource(generation+1), 5, channelResolution("ch-stale-gen", 1, "")) {
		t.Fatal("stale generation callback accepted")
	}
	if got := channelFactsStats(stream); got.ResolvedChannelID != "ch-b" {
		t.Fatalf("stale callbacks changed resolved channel to %q", got.ResolvedChannelID)
	}

	// 退役（Detached）后的流不再接收。
	stream.mu.Lock()
	stream.Detached = true
	stream.mu.Unlock()
	if service.recordResolvedChannel(stream, source, 5, channelResolution("ch-detached", 3, "ch-b")) {
		t.Fatal("detached stream accepted callback")
	}
	if got := channelFactsStats(stream); got.ResolvedChannelID != "ch-b" {
		t.Fatalf("detached callback changed resolved channel to %q", got.ResolvedChannelID)
	}
}

func TestRecordResolvedChannelRejectsTerminalStream(t *testing.T) {
	for _, status := range []StreamStatus{StreamStatusCanceled, StreamStatusCompleted, StreamStatusFailed} {
		t.Run(string(status), func(t *testing.T) {
			service, stream, _ := testCheckpointBlobProjection(t)
			stream.mu.Lock()
			stream.CurrentProviderToken = 5
			stream.Status = status
			stream.Generation = 9
			stream.ProviderStreamStats = ProviderStreamStats{
				Attempt:             2,
				ResolvedChannelID:   "ch-before",
				ResolvedChannelName: "name-ch-before",
				FallbackUsed:        true,
				ChannelAttemptIndex: 2,
			}
			stream.mu.Unlock()
			if service.recordResolvedChannel(stream, boundStreamSource(9), 5, channelResolution("ch-after", 3, "ch-before")) {
				t.Fatalf("terminal status %s accepted a late channel callback", status)
			}
			stats := channelFactsStats(stream)
			if stats.ResolvedChannelID != "ch-before" || stats.ResolvedChannelName != "name-ch-before" ||
				!stats.FallbackUsed || stats.ChannelAttemptIndex != 2 {
				t.Fatalf("terminal channel facts were mutated: %#v", stats)
			}
		})
	}
}

func TestProviderTerminalFieldsReportActualChannelNotPlanned(t *testing.T) {
	stats := ProviderStreamStats{
		Provider: "openai", Model: "gpt-x", Attempt: 1,
		ResolvedChannelID: "ch-b", ResolvedChannelName: "name-ch-b", ResolvedProvider: "openai", ResolvedProviderModel: "model-ch-b",
		ChannelAttemptIndex: 2, FallbackUsed: true, FallbackFromChannelID: "ch-a",
	}
	fields := providerTerminalFields("model-call-1", stats)
	want := map[string]any{
		"actual_channel_id": "ch-b", "actual_channel_name": "name-ch-b", "actual_provider": "openai",
		"actual_provider_model": "model-ch-b", "channel_attempt_index": 2, "fallback_used": true, "fallback_from_channel_id": "ch-a",
	}
	for key, value := range want {
		if fields[key] != value {
			t.Fatalf("fields[%q] = %#v, want %#v", key, fields[key], value)
		}
	}
	if _, exists := fields["channel_id"]; exists {
		t.Fatalf("terminal fields must not expose ambiguous bare channel_id: %#v", fields)
	}

	// 尚无渠道上报（例如在选渠道/取凭据阶段就失败）：不得回落到计划渠道。
	empty := providerTerminalFields("model-call-2", ProviderStreamStats{Attempt: 1})
	if empty["actual_channel_id"] != "not_recorded" || empty["channel_attempt_index"] != 0 || empty["fallback_used"] != false {
		t.Fatalf("unrecorded channel fields = %#v", empty)
	}
	if _, exists := empty["fallback_from_channel_id"]; exists {
		t.Fatalf("unrecorded channel must omit fallback_from_channel_id: %#v", empty)
	}
}

func TestProviderTerminalEventsReportFallbackSuccessChannel(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-channel-facts-fallback"
		conversationID = "conv-channel-facts-fallback"
	)
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if req.OnChannelResolved == nil {
			return fmt.Errorf("forwarder did not wire OnChannelResolved")
		}
		// 与 FallbackAwareRouter 一致：第一个渠道失败（尚无输出），再切到第二个渠道成功。
		req.OnChannelResolved(channelResolution("ch-a", 1, ""))
		req.OnChannelResolved(channelResolution("ch-b", 2, "ch-a"))
		return r17SuccessReply("fallback-reply")(call, ctx, req, sink)
	})

	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 1), "BidiAppend")
	generationIsolationWaitTerminal(t, harness, requestID)

	for _, eventName := range []string{"provider_stream_finished", "model_call_final"} {
		payload := channelFactsPayload(t, capture, eventName)
		if payload["actual_channel_id"] != "ch-b" || payload["actual_channel_name"] != "name-ch-b" ||
			payload["fallback_used"] != true || fmt.Sprint(payload["channel_attempt_index"]) != "2" ||
			payload["fallback_from_channel_id"] != "ch-a" {
			t.Fatalf("%s payload channel facts = %#v", eventName, payload)
		}
	}
}

func TestProviderTerminalEventsKeepLastAttemptedChannelOnFailure(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-channel-facts-fail"
		conversationID = "conv-channel-facts-fail"
	)
	harness.setHandler(func(_ int, _ context.Context, req modeladapter.StreamRequest, _ func(modeladapter.ModelEvent) error) error {
		req.OnChannelResolved(channelResolution("ch-a", 1, ""))
		req.OnChannelResolved(channelResolution("ch-b", 2, "ch-a"))
		req.OnChannelResolved(channelResolution("ch-c", 3, "ch-b"))
		return &modeladapter.HTTPStatusError{StatusCode: 503, Attempt: 1}
	})

	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 1), "BidiAppend")
	generationIsolationWaitTerminal(t, harness, requestID)

	payload := channelFactsPayload(t, capture, "provider_stream_finished")
	if payload["actual_channel_id"] != "ch-c" || fmt.Sprint(payload["channel_attempt_index"]) != "3" || payload["fallback_used"] != true || payload["fallback_from_channel_id"] != "ch-b" {
		t.Fatalf("failed terminal must keep the last attempted channel: %#v", payload)
	}
}

// 新的 generation/provider pass 必须从零开始，不能继承上一轮的实际渠道。
func TestProviderTerminalChannelFactsDoNotLeakIntoNextTurn(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-channel-facts-reset"
		conversationID = "conv-channel-facts-reset"
	)
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if call == 1 {
			req.OnChannelResolved(channelResolution("ch-first-turn", 1, ""))
		}
		// 第二轮 provider 在上报渠道之前就产出完成事件（模拟“尚未选定渠道”）。
		return r17SuccessReply("reply")(call, ctx, req, sink)
	})

	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 1), "turn 1 BidiAppend")
	generationIsolationWaitTerminal(t, harness, requestID)
	if got := channelFactsPayload(t, capture, "provider_stream_finished")["actual_channel_id"]; got != "ch-first-turn" {
		t.Fatalf("turn 1 actual_channel_id = %#v, want ch-first-turn", got)
	}

	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 2), "turn 2 BidiAppend")
	generationIsolationWaitTerminal(t, harness, requestID)
	if calls := harness.calls.Load(); calls != 2 {
		t.Fatalf("provider calls = %d, want 2", calls)
	}
	stream := r17Stream(t, harness, requestID)
	if got := channelFactsStats(stream); got.ResolvedChannelID != "" || got.ChannelAttemptIndex != 0 || got.FallbackUsed {
		t.Fatalf("turn 2 inherited previous channel facts: %#v", got)
	}
}

// 旧 generation 的 provider 在被取消之后才迟到上报渠道，不得改写新 generation 的渠道事实。
func TestLateChannelCallbackFromOldGenerationDoesNotOverwriteNewGeneration(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-channel-facts-late"
		conversationID = "conv-channel-facts-late"
	)
	oldTurn := newBlockedProviderTurn(t)
	newReported := make(chan struct{})
	releaseNew := make(chan struct{})
	var releaseNewOnce sync.Once
	t.Cleanup(func() { releaseNewOnce.Do(func() { close(releaseNew) }) })
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if call == 1 {
			close(oldTurn.started)
			<-ctx.Done() // 被新一代取消
			<-oldTurn.release
			req.OnChannelResolved(channelResolution("ch-old-late", 1, ""))
			close(oldTurn.lateDone)
			return ctx.Err()
		}
		req.OnChannelResolved(channelResolution("ch-new", 1, ""))
		close(newReported)
		<-releaseNew
		return r17SuccessReply("new-reply")(call, ctx, req, sink)
	})

	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 1), "old turn BidiAppend")
	waitSignal(t, oldTurn.started, 5*time.Second, "old provider did not start")
	stream := r17Stream(t, harness, requestID)
	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 2), "new turn BidiAppend")
	waitSignal(t, newReported, 5*time.Second, "new provider did not report its channel")

	oldTurn.open()
	waitSignal(t, oldTurn.lateDone, 5*time.Second, "old provider did not deliver the late callback")
	generationIsolationBarrier(t, harness, stream, requestID, conversationID)
	if got := channelFactsStats(stream); got.ResolvedChannelID != "ch-new" {
		t.Fatalf("late old-generation callback changed resolved channel to %q, want ch-new", got.ResolvedChannelID)
	}

	releaseNewOnce.Do(func() { close(releaseNew) })
	generationIsolationWaitTerminal(t, harness, requestID)
	if got := channelFactsPayload(t, capture, "provider_stream_finished")["actual_channel_id"]; got != "ch-new" {
		t.Fatalf("terminal actual_channel_id = %#v, want ch-new", got)
	}
}

// 网关必须把 ProviderRequest.OnChannelResolved 透传到 StreamRequest，否则 provider 层无从上报。
func TestProviderGatewayForwardsOnChannelResolved(t *testing.T) {
	var got []modeladapter.ChannelResolution
	gateway := &DefaultProviderGateway{router: providerGatewayTestRouter{
		stream: func(_ context.Context, req modeladapter.StreamRequest, _ func(modeladapter.ModelEvent) error) error {
			if req.OnChannelResolved == nil {
				t.Fatal("StreamRequest.OnChannelResolved was not forwarded")
			}
			req.OnChannelResolved(channelResolution("ch-gw", 1, ""))
			return nil
		},
	}}
	err := gateway.StartStream(context.Background(), ProviderRequest{
		RequestID: "req-gateway",
		OnChannelResolved: func(resolution modeladapter.ChannelResolution) {
			got = append(got, resolution)
		},
	}, func(modeladapter.ModelEvent) error { return nil })
	if err != nil {
		t.Fatalf("StartStream() error = %v", err)
	}
	if len(got) != 1 || got[0].ID != "ch-gw" {
		t.Fatalf("resolutions = %#v, want one ch-gw", got)
	}
}
