package forwarder

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/gen/agentv1"
	modeladapter "cursor/internal/backend/agent/model"
)

// 本文件覆盖 P1 取消终态的两个关键合同：
//  1. request_terminal_committed 取消终态原子记录同 request/generation 已解析的实际渠道 ID/name；
//     未解析留空，fallback 取最后一次实际尝试；终态后的迟到回调不得改终态或新一代。
//  2. 取消来源只认有仓库协议证据的类型化信号：客户端 CancelAction 只有自由文本 reason，
//     任何文案（含空 reason 与看似枚举的值）都归 unknown_cancel；真实断连/supersede/typed timeout 仍可区分。

func assertCancelTerminalActualChannel(t *testing.T, event map[string]any, wantID string, wantName string) {
	t.Helper()
	for key, want := range map[string]string{
		"actual_channel_id":   wantID,
		"actual_channel_name": wantName,
	} {
		value, exists := event[key]
		if !exists {
			t.Fatalf("cancel terminal missing %s: %+v", key, event)
		}
		if value != want {
			t.Fatalf("cancel terminal %s = %#v, want %q: %+v", key, value, want, event)
		}
	}
}

// 取消终态取 provider（含 fallback）上报的最后实际渠道；终态提交后的迟到回调
// 既不能改写已提交终态，也不能改写流上的渠道事实。
func TestCancelTerminalCapturesFallbackChannelAndRejectsLateCallback(t *testing.T) {
	harness := newR17Harness(t)
	harness.service.resolver = cancelMapResolver{channels: map[string]string{
		"model-fallback": "chan-plan",
	}}
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-cancel-fallback"
		conversationID = "conv-cancel-fallback"
	)
	started := make(chan struct{})
	releaseLate := make(chan struct{})
	lateDone := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(releaseLate) }) })
	harness.setHandler(func(_ int, ctx context.Context, req modeladapter.StreamRequest, _ func(modeladapter.ModelEvent) error) error {
		req.OnChannelResolved(channelResolution("chan-primary", 1, ""))
		req.OnChannelResolved(channelResolution("chan-fallback", 2, "chan-primary"))
		close(started)
		<-ctx.Done()
		<-releaseLate // 等测试断言完终态后再投递迟到回调
		req.OnChannelResolved(channelResolution("chan-late", 3, "chan-fallback"))
		close(lateDone)
		return context.Canceled
	})

	r17WaitAppendOK(t, cancelStartRun(t, harness, requestID, "model-fallback", conversationID, "question fallback"), "run append")
	waitSignal(t, started, 5*time.Second, "provider did not start")
	stream := r17Stream(t, harness, requestID)
	if stats := channelFactsStats(stream); stats.ResolvedChannelID != "chan-fallback" || stats.ResolvedChannelName != "name-chan-fallback" ||
		!stats.FallbackUsed || stats.FallbackFromChannelID != "chan-primary" || stats.ChannelAttemptIndex != 2 {
		t.Fatalf("stats before cancel = %#v, want fallback chan-fallback", stats)
	}
	stream.mu.Lock()
	generation := stream.Generation
	token := stream.CurrentProviderToken
	stream.mu.Unlock()

	if err := r17Append(t, harness.service, requestID, 2, checkpointTimingCancelPayload(""), 10*time.Second); err != nil {
		t.Fatalf("cancel BidiAppend error = %v", err)
	}
	generationIsolationWaitTerminal(t, harness, requestID)

	terminals := capturedFor(capture, requestTerminalCommittedEvent, requestID)
	if len(terminals) != 1 {
		t.Fatalf("cancel terminal events = %d, want exactly 1: %+v", len(terminals), terminals)
	}
	if terminals[0]["cancel_source"] != cancelSourceUnknown || terminals[0]["cancel_reason_code"] != cancelReasonUnspecifiedSource ||
		terminals[0]["result"] != "canceled" || fmt.Sprint(terminals[0]["stream_generation"]) != fmt.Sprint(generation) {
		t.Fatalf("cancel terminal = %+v", terminals[0])
	}
	assertCancelTerminalActualChannel(t, terminals[0], "chan-fallback", "name-chan-fallback")

	// 直接模拟终态之后仍持有旧 token 的迟到回调：必须被拒绝。
	if harness.service.recordResolvedChannel(stream, boundStreamSource(generation), token, channelResolution("chan-direct-late", 4, "chan-fallback")) {
		t.Fatal("callback after cancel terminal must be rejected")
	}
	if stats := channelFactsStats(stream); stats.ResolvedChannelID != "chan-fallback" || stats.ResolvedChannelName != "name-chan-fallback" ||
		!stats.FallbackUsed || stats.ChannelAttemptIndex != 2 {
		t.Fatalf("direct late callback changed channel facts after terminal: %#v", stats)
	}

	releaseOnce.Do(func() { close(releaseLate) })
	waitSignal(t, lateDone, 5*time.Second, "provider did not deliver late channel callback")
	cancelBarrier(t, harness, stream, requestID, conversationID)

	after := capturedFor(capture, requestTerminalCommittedEvent, requestID)
	if len(after) != 1 {
		t.Fatalf("late callback produced extra cancel terminal events: %+v", after)
	}
	if after[0]["cancel_source"] != cancelSourceUnknown || after[0]["cancel_reason_code"] != cancelReasonUnspecifiedSource {
		t.Fatalf("late callback rewrote cancel terminal: %+v", after[0])
	}
	assertCancelTerminalActualChannel(t, after[0], "chan-fallback", "name-chan-fallback")
	if stats := channelFactsStats(stream); stats.ResolvedChannelID != "chan-fallback" || stats.ResolvedChannelName != "name-chan-fallback" ||
		!stats.FallbackUsed || stats.ChannelAttemptIndex != 2 {
		t.Fatalf("late provider callback changed channel facts after terminal: %#v", stats)
	}
}

// 真实 BidiAppend 入口的客户端取消：proto/agent_v1.proto 的 CancelAction 只有自由文本 reason，
// 空 reason 不是用户停止证据，文案/未证实枚举也不能推出来源；全部保守归 unknown_cancel，
// 同时终态携带本次真实解析渠道与 generation。
func TestClientCancelActionWithoutEvidenceIsAlwaysUnknown(t *testing.T) {
	for index, test := range []struct {
		name       string
		reason     string
		wantSource string
		wantCode   string
	}{
		{"empty_reason_is_not_user_evidence", "", cancelSourceUnknown, cancelReasonUnspecifiedSource},
		{"user_stop_text_is_not_protocol_evidence", "user aborted", cancelSourceUnknown, cancelReasonUnspecifiedSource},
		{"reason_cannot_claim_channel_switch", "channel_switch", cancelSourceUnknown, cancelReasonUnspecifiedSource},
		{"reason_cannot_claim_switch_channel", "switch to another channel", cancelSourceUnknown, cancelReasonUnspecifiedSource},
		{"reason_cannot_claim_provider_timeout", "provider_timeout", cancelSourceUnknown, cancelReasonUnspecifiedSource},
		{"reason_cannot_claim_client_disconnect", "client_disconnect", cancelSourceUnknown, cancelReasonUnspecifiedSource},
		{"new_message_text_cannot_claim_superseded", "new_message_submitted", cancelSourceUnknown, cancelReasonUnspecifiedSource},
		{"opaque_reason_is_unknown", "something odd", cancelSourceUnknown, cancelReasonUnspecifiedSource},
	} {
		t.Run(test.name, func(t *testing.T) {
			harness := newR17Harness(t)
			capture := generationIsolationCaptureService(t, harness)
			requestID := fmt.Sprintf("req-client-cancel-%d", index)
			conversationID := "conv-" + requestID
			started := make(chan struct{})
			harness.setHandler(func(_ int, ctx context.Context, req modeladapter.StreamRequest, _ func(modeladapter.ModelEvent) error) error {
				req.OnChannelResolved(channelResolution("chan-real", 1, ""))
				close(started)
				<-ctx.Done()
				return ctx.Err()
			})
			r17WaitAppendOK(t, cancelStartRun(t, harness, requestID, "model-a", conversationID, "question"), "run append")
			waitSignal(t, started, 5*time.Second, "provider did not start")
			stream := r17Stream(t, harness, requestID)
			stream.mu.Lock()
			generation := stream.Generation
			stream.mu.Unlock()

			if err := r17Append(t, harness.service, requestID, 2, checkpointTimingCancelPayload(test.reason), 10*time.Second); err != nil {
				t.Fatalf("cancel BidiAppend error = %v", err)
			}
			generationIsolationWaitTerminal(t, harness, requestID)

			terminals := capturedFor(capture, requestTerminalCommittedEvent, requestID)
			if len(terminals) != 1 {
				t.Fatalf("cancel terminal events = %d, want 1: %+v", len(terminals), terminals)
			}
			if terminals[0]["cancel_source"] != test.wantSource || terminals[0]["cancel_reason_code"] != test.wantCode {
				t.Fatalf("cancel source/code = (%v, %v), want (%q, %q): %+v",
					terminals[0]["cancel_source"], terminals[0]["cancel_reason_code"], test.wantSource, test.wantCode, terminals[0])
			}
			if terminals[0]["cancel_source"] == cancelSourceChannelSwitch || terminals[0]["cancel_source"] == cancelSourceUser {
				t.Fatalf("client-provided reason forged a trusted source: %+v", terminals[0])
			}
			if fmt.Sprint(terminals[0]["stream_generation"]) != fmt.Sprint(generation) {
				t.Fatalf("stream_generation = %v, want %d", terminals[0]["stream_generation"], generation)
			}
			assertCancelTerminalActualChannel(t, terminals[0], "chan-real", "name-chan-real")
			received := capturedFor(capture, requestCancelReceivedEvent, requestID)
			if len(received) != 1 || received[0]["cancel_source"] != test.wantSource {
				t.Fatalf("request_cancel_received = %+v, want one %q", received, test.wantSource)
			}
		})
	}
}

// 从未解析出渠道就取消：终态 actual_channel_id/name 字段存在且留空，不得回落到计划渠道。
func TestCancelTerminalWithoutResolvedChannelLeavesActualChannelEmpty(t *testing.T) {
	harness := newR17Harness(t)
	harness.service.resolver = cancelMapResolver{channels: map[string]string{"model-planned": "chan-plan"}}
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-cancel-unresolved"
		conversationID = "conv-cancel-unresolved"
	)
	started := make(chan struct{})
	done := make(chan struct{})
	harness.setHandler(func(_ int, ctx context.Context, _ modeladapter.StreamRequest, _ func(modeladapter.ModelEvent) error) error {
		close(started)
		<-ctx.Done()
		close(done)
		return ctx.Err()
	})
	r17WaitAppendOK(t, cancelStartRun(t, harness, requestID, "model-planned", conversationID, "question"), "run append")
	waitSignal(t, started, 5*time.Second, "provider did not start")
	stream := r17Stream(t, harness, requestID)
	if err := r17Append(t, harness.service, requestID, 2, checkpointTimingCancelPayload(""), 10*time.Second); err != nil {
		t.Fatalf("cancel BidiAppend error = %v", err)
	}
	generationIsolationWaitTerminal(t, harness, requestID)
	waitSignal(t, done, 5*time.Second, "provider did not stop")
	cancelBarrier(t, harness, stream, requestID, conversationID)

	terminals := capturedFor(capture, requestTerminalCommittedEvent, requestID)
	if len(terminals) != 1 {
		t.Fatalf("cancel terminal events = %d, want 1: %+v", len(terminals), terminals)
	}
	if terminals[0]["cancel_source"] != cancelSourceUnknown || terminals[0]["cancel_reason_code"] != cancelReasonUnspecifiedSource {
		t.Fatalf("cancel terminal = %+v, want unknown_cancel/unspecified_source", terminals[0])
	}
	assertCancelTerminalActualChannel(t, terminals[0], "", "")
	if stats := channelFactsStats(stream); stats.ResolvedChannelID != "" || stats.ResolvedChannelName != "" {
		t.Fatalf("stats = %#v, want no resolved channel", stats)
	}
}

// 同一 request_id 的新 generation 取消时，不能继承上一代已解析的实际渠道。
func TestNewGenerationCancelTerminalDoesNotInheritOldResolvedChannel(t *testing.T) {
	harness := newR17Harness(t)
	harness.service.resolver = cancelMapResolver{channels: map[string]string{"append-idempotent-model": "chan-plan"}}
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-generation-channel"
		conversationID = "conv-generation-channel"
	)
	startedSecond := make(chan struct{})
	doneSecond := make(chan struct{})
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if call == 1 {
			req.OnChannelResolved(channelResolution("chan-old", 1, ""))
			return r17SuccessReply("old-reply")(call, ctx, req, sink)
		}
		close(startedSecond)
		<-ctx.Done()
		close(doneSecond)
		return ctx.Err()
	})

	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 1), "first BidiAppend")
	generationIsolationWaitTerminal(t, harness, requestID)
	stream := r17Stream(t, harness, requestID)
	stream.mu.Lock()
	oldGeneration := stream.Generation
	stream.mu.Unlock()
	if stats := channelFactsStats(stream); stats.ResolvedChannelID != "chan-old" {
		t.Fatalf("first generation channel = %q, want chan-old", stats.ResolvedChannelID)
	}

	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 2), "second BidiAppend")
	waitSignal(t, startedSecond, 5*time.Second, "second provider did not start")
	stream.mu.Lock()
	newGeneration := stream.Generation
	stream.mu.Unlock()
	if newGeneration <= oldGeneration {
		t.Fatalf("generation did not advance: %d <= %d", newGeneration, oldGeneration)
	}
	if stats := channelFactsStats(stream); stats.ResolvedChannelID != "" || stats.ResolvedChannelName != "" {
		t.Fatalf("second generation inherited channel facts: %#v", stats)
	}

	if err := harness.service.dispatchInboundIntent(InboundIntent{
		Kind: "cancel", RequestID: requestID, ConversationID: conversationID, CancelOrigin: cancelSourceUser,
	}); err != nil {
		t.Fatalf("cancel dispatch error = %v", err)
	}
	generationIsolationWaitTerminal(t, harness, requestID)
	waitSignal(t, doneSecond, 5*time.Second, "second provider did not stop")
	cancelBarrier(t, harness, stream, requestID, conversationID)

	terminals := capturedFor(capture, requestTerminalCommittedEvent, requestID)
	if len(terminals) != 1 {
		t.Fatalf("cancel terminal events = %d, want 1: %+v", len(terminals), terminals)
	}
	if terminals[0]["cancel_source"] != cancelSourceUser || fmt.Sprint(terminals[0]["stream_generation"]) != fmt.Sprint(newGeneration) {
		t.Fatalf("cancel terminal = %+v, want user_cancel on generation %d", terminals[0], newGeneration)
	}
	assertCancelTerminalActualChannel(t, terminals[0], "", "")
	if stats := channelFactsStats(stream); stats.ResolvedChannelID != "" || stats.ResolvedChannelName != "" {
		t.Fatalf("second generation channel facts = %#v, want empty", stats)
	}
}

// 回归：取消路径先在取消时采 providerTerminal 字段，再进入 broker.cancelAtSource 之前存在窗口。
// 如果迟到 fallback 回调能在这个窗口改写渠道事实，provider_stream_finished 已经记录旧渠道，
// 而后面的 request_terminal_committed / model_call_final 会记录新渠道，导致同一请求的三个事件渠道不一致。
// providerTerminal 先提交实际渠道后，该窗口内的迟到回调必须被拒绝，三个事件保持同一实际渠道。
func TestLateFallbackBetweenProviderTerminalAndCancelDoesNotSplitChannelFacts(t *testing.T) {
	capture := &stageTestCapture{}
	service := newStageTestService(t, capture)
	const (
		requestID      = "req-cancel-late-fallback-gap"
		conversationID = "conv-cancel-late-fallback-gap"
	)
	stream, source, err := service.broker.openStreamWithSource(
		requestID, conversationID, 1, "model-gap", "model-gap", agentv1.AgentMode_AGENT_MODE_AGENT, "question",
	)
	if err != nil || stream == nil {
		t.Fatalf("openStreamWithSource() = %v, %v", stream, err)
	}
	stream.mu.Lock()
	stream.Status = StreamStatusStreaming
	stream.Phase = TurnPhaseProviderRunning
	stream.ProviderActive = true
	stream.CurrentModelCallID = "call-cancel-gap"
	stream.CurrentProviderToken = 7
	stream.ProviderStreamStats = ProviderStreamStats{
		Attempt:             1,
		ProtocolFinalStatus: "canceled",
		Attribution:         "client",
		CancelSource:        cancelSourceUser,
	}
	stream.mu.Unlock()
	if !service.recordResolvedChannel(stream, source, 7, channelResolution("chan-primary", 1, "")) {
		t.Fatal("initial channel resolution was rejected")
	}
	intent := InboundIntent{Kind: "cancel", RequestID: requestID, ConversationID: conversationID, CancelOrigin: cancelSourceUser}
	if !service.commitCancellationAtEnqueue(stream, source, intent, cancelSourceForIntent(intent)) {
		t.Fatal("cancellation commit at enqueue failed")
	}
	// providerTerminal 字段先捕获 chan-primary。
	if !service.recordProviderTerminalAtGeneration(stream, source.generation, true) {
		t.Fatal("provider_stream_finished was not recorded")
	}
	// 窗口内迟到 fallback：若被接受，后续 terminal/model_call 会写成 chan-late，与 provider 事件不一致。
	if service.recordResolvedChannel(stream, source, 7, channelResolution("chan-late", 2, "chan-primary")) {
		t.Fatal("late fallback between provider terminal capture and cancelAtSource must be rejected")
	}
	if !service.setTurnPhaseAtGeneration(stream, TurnPhaseCanceled, source.generation, true) {
		t.Fatal("setTurnPhaseAtGeneration failed")
	}
	if err := service.broker.cancelAtSource(stream, source, "[canceled] User aborted request"); err != nil {
		t.Fatalf("cancelAtSource() = %v", err)
	}
	service.commitCancelTerminalDiagnostic(stream, intent, source.generation, nil)
	if !service.recordModelCallFinalAtGeneration(stream, "canceled", source.generation, true) {
		t.Fatal("model_call_final was not recorded")
	}

	for _, name := range []string{"provider_stream_finished", requestTerminalCommittedEvent, "model_call_final"} {
		events := capturedFor(capture, name, requestID)
		if len(events) != 1 {
			t.Fatalf("%s events = %d, want exactly 1: %+v", name, len(events), events)
		}
		if events[0]["actual_channel_id"] != "chan-primary" || events[0]["actual_channel_name"] != "name-chan-primary" {
			t.Fatalf("%s actual channel = (%v, %v), want chan-primary across provider/terminal/model_call: %+v",
				name, events[0]["actual_channel_id"], events[0]["actual_channel_name"], events[0])
		}
	}
	if stats := channelFactsStats(stream); stats.ResolvedChannelID != "chan-primary" || stats.ResolvedChannelName != "name-chan-primary" || stats.FallbackUsed {
		t.Fatalf("channel facts changed during cancel gap: %+v", stats)
	}
}

// 真实入口 A(chan-a) → B(chan-b) → C(chan-c) 快速连续切换：
// 旧请求均以 channel_switch 取消并记录各自实际渠道；旧 provider 迟到事件不改变 C 的终态/历史。
func TestRapidRealChannelSwitchesRecordActualChannelsAndIsolateLateEvents(t *testing.T) {
	harness := newR17Harness(t)
	harness.service.resolver = cancelMapResolver{channels: map[string]string{
		"model-a": "chan-a",
		"model-b": "chan-b",
		"model-c": "chan-c",
	}}
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestA       = "req-rapid-A"
		requestB       = "req-rapid-B"
		requestC       = "req-rapid-C"
		conversationID = "conv-rapid-switch"
	)
	startedA := make(chan struct{})
	startedB := make(chan struct{})
	releaseA := make(chan struct{})
	releaseB := make(chan struct{})
	lateA := make(chan struct{})
	lateB := make(chan struct{})
	var releaseAOnce, releaseBOnce sync.Once
	releaseACh := func() { releaseAOnce.Do(func() { close(releaseA) }) }
	releaseBCh := func() { releaseBOnce.Do(func() { close(releaseB) }) }
	t.Cleanup(func() {
		releaseACh()
		releaseBCh()
	})
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		switch req.ModelID {
		case "model-a":
			req.OnChannelResolved(channelResolution("chan-a", 1, ""))
			close(startedA)
			<-ctx.Done()
			<-releaseA
			_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "late-from-A"})
			_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, FinishReason: "stop", UsagePresent: true})
			close(lateA)
			return nil
		case "model-b":
			req.OnChannelResolved(channelResolution("chan-b", 1, ""))
			close(startedB)
			<-ctx.Done()
			<-releaseB
			_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "late-from-B"})
			_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, FinishReason: "stop", UsagePresent: true})
			close(lateB)
			return nil
		case "model-c":
			req.OnChannelResolved(channelResolution("chan-c", 1, ""))
			return r17SuccessReply("reply-from-C")(call, ctx, req, sink)
		default:
			return r17SuccessReply("unexpected")(call, ctx, req, sink)
		}
	})

	r17WaitAppendOK(t, cancelStartRun(t, harness, requestA, "model-a", conversationID, "question A"), "request A")
	waitSignal(t, startedA, 5*time.Second, "provider A did not start")
	r17WaitAppendOK(t, cancelStartRun(t, harness, requestB, "model-b", conversationID, "question B"), "request B")
	waitSignal(t, startedB, 5*time.Second, "provider B did not start")
	r17WaitAppendOK(t, cancelStartRun(t, harness, requestC, "model-c", conversationID, "question C"), "request C")
	generationIsolationWaitTerminal(t, harness, requestC)

	streamA := r17Stream(t, harness, requestA)
	streamB := r17Stream(t, harness, requestB)
	streamC := r17Stream(t, harness, requestC)

	// C 已完成时再放行 A/B 的迟到输出，确认旧请求不会影响 C。
	releaseACh()
	releaseBCh()
	waitSignal(t, lateA, 5*time.Second, "provider A did not deliver late events")
	waitSignal(t, lateB, 5*time.Second, "provider B did not deliver late events")
	cancelBarrier(t, harness, streamA, requestA, conversationID)
	cancelBarrier(t, harness, streamB, requestB, conversationID)

	for _, test := range []struct {
		name       string
		requestID  string
		stream     *ActiveStream
		wantID     string
		wantName   string
		wantReason string
	}{
		{"A canceled by B", requestA, streamA, "chan-a", "name-chan-a", cancelReasonChannelChanged},
		{"B canceled by C", requestB, streamB, "chan-b", "name-chan-b", cancelReasonChannelChanged},
	} {
		t.Run(test.name, func(t *testing.T) {
			state := cancelCommittedState(test.stream)
			if state == nil || state.Source != cancelSourceChannelSwitch || state.ReasonCode != test.wantReason {
				t.Fatalf("cancellation state = %+v, want channel_switch/%s", state, test.wantReason)
			}
			test.stream.mu.Lock()
			status := test.stream.Status
			stats := test.stream.ProviderStreamStats
			test.stream.mu.Unlock()
			if status != StreamStatusCanceled || stats.CancelSource != cancelSourceChannelSwitch {
				t.Fatalf("stream status/source = (%s, %q), want canceled/channel_switch", status, stats.CancelSource)
			}
			terminals := capturedFor(capture, requestTerminalCommittedEvent, test.requestID)
			if len(terminals) != 1 || terminals[0]["cancel_source"] != cancelSourceChannelSwitch ||
				terminals[0]["cancel_reason_code"] != test.wantReason {
				t.Fatalf("cancel terminal events = %+v", terminals)
			}
			assertCancelTerminalActualChannel(t, terminals[0], test.wantID, test.wantName)
			finished := capturedFor(capture, "provider_stream_finished", test.requestID)
			if len(finished) != 1 || finished[0]["cancel_source"] != cancelSourceChannelSwitch || finished[0]["actual_channel_id"] != test.wantID {
				t.Fatalf("provider_stream_finished = %+v, want channel_switch/%s", finished, test.wantID)
			}
			received := capturedFor(capture, requestCancelReceivedEvent, test.requestID)
			if len(received) != 1 || received[0]["cancel_source"] != cancelSourceChannelSwitch {
				t.Fatalf("request_cancel_received = %+v", received)
			}
		})
	}

	if terminalsC := capturedFor(capture, requestTerminalCommittedEvent, requestC); len(terminalsC) != 0 {
		t.Fatalf("C produced cancel terminal events: %+v", terminalsC)
	}
	streamC.mu.Lock()
	statusC := streamC.Status
	streamC.mu.Unlock()
	if statusC != StreamStatusCompleted {
		t.Fatalf("C final status = %s, want completed", statusC)
	}
	if stats := channelFactsStats(streamC); stats.ResolvedChannelID != "chan-c" {
		t.Fatalf("C stats = %#v, want chan-c", stats)
	}
	finishedC := capturedFor(capture, "provider_stream_finished", requestC)
	if len(finishedC) != 1 || finishedC[0]["actual_channel_id"] != "chan-c" || finishedC[0]["cancel_source"] != cancelSourceNotApplicable {
		t.Fatalf("C provider_stream_finished = %+v", finishedC)
	}
	if texts := r17AssistantTexts(t, harness.store, conversationID); strings.Join(texts, "|") != "reply-from-C" {
		t.Fatalf("assistant texts = %#v, want only reply-from-C", texts)
	}
}
