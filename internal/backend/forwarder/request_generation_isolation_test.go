package forwarder

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/gen/agentv1"
	modeladapter "cursor/internal/backend/agent/model"
)

// 本文件覆盖“同 request_id 快速重试/换代”下的取消与并发不变量（方案 8.3）。
// 注意：这里的“切换”只是同一 request_id 的 generation 换代，provider 替身始终是同一个渠道；
// 它不是“切换到不同渠道/不同模型”的测试。真实换渠道场景见后续的 channel switch 测试。
//
//	同一个 (request_id, stream_generation) 只能产生一个有效终态；
//	旧 generation 不能修改当前 generation。
//
// 同一个 request_id 被合法重试时，新 generation 拥有自己的终态。
// 所有时序都由 gate/channel 确定，不依赖 sleep 猜测；复用 R17 的 provider 替身与临时目录夹具。

// generationIsolationStartTurn 以真实 BidiAppend 投递“同 request_id、不同首包”的第 n 轮。
func generationIsolationStartTurn(t *testing.T, harness *r17Harness, requestID string, conversationID string, turn int) <-chan error {
	t.Helper()
	payload := runPayload(t, conversationID,
		fmt.Sprintf("run-%s-%d", requestID, turn),
		fmt.Sprintf("msg-%s-%d", requestID, turn),
		fmt.Sprintf("question %d", turn))
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, payload))
		done <- err
	}()
	return done
}

// generationIsolationBarrier 用同代 metadata 命令做 actor 队列屏障；返回时此前入队的事件已被处理。
func generationIsolationBarrier(t *testing.T, harness *r17Harness, stream *ActiveStream, requestID string, conversationID string) {
	t.Helper()
	if err := harness.service.postStreamCommandWait(stream, streamCommand{
		Kind:   streamCommandMetadata,
		Intent: InboundIntent{Kind: "metadata", RequestID: requestID, ConversationID: conversationID},
	}); err != nil {
		t.Fatalf("barrier command error = %v", err)
	}
}

// generationIsolationWaitTerminal 等待流进入终态且 provider 不再运行，期间代客户端确认 checkpoint Blob。
// 与 r17WaitTerminal 不同：不要求待确认表清空。终态之后到达的非必需中间 Blob 的确认会被
// 静默忽略（现有行为），若按 map 迭代顺序先确认了终态所需的 Blob，剩下的中间 Blob 永远清不掉。
func generationIsolationWaitTerminal(t *testing.T, harness *r17Harness, requestID string) {
	t.Helper()
	stream := r17Stream(t, harness, requestID)
	r17Wait(t, 10*time.Second, "stream did not reach terminal state in time", func() bool {
		stream.mu.Lock()
		ids := make([]uint32, 0, len(stream.PendingCheckpointBlobWrites))
		for id := range stream.PendingCheckpointBlobWrites {
			ids = append(ids, id)
		}
		status, active := stream.Status, stream.ProviderActive
		stream.mu.Unlock()
		if isTerminalStreamStatus(status) && !active {
			return true
		}
		for _, id := range ids {
			_ = harness.service.dispatchInboundIntent(InboundIntent{
				Kind: "kv_result", RequestID: stream.RequestID, ConversationID: stream.ConversationID,
				KVClientMessage: &agentv1.KvClientMessage{
					Id:      id,
					Message: &agentv1.KvClientMessage_SetBlobResult{SetBlobResult: &agentv1.SetBlobResult{}},
				},
			})
		}
		return false
	})
}

func generationIsolationCaptureService(t *testing.T, harness *r17Harness) *stageTestCapture {
	t.Helper()
	capture := &stageTestCapture{}
	debug := newDebugRecorder(t.TempDir(), harness.service.broker, debugRecorderTestConfig("basic"), capture)
	t.Cleanup(debug.Close)
	harness.service.debug = debug
	return capture
}

// blockedProviderTurn 描述一个被换代取消后仍会“迟到返回”的旧 provider。
type blockedProviderTurn struct {
	started  chan struct{}
	release  chan struct{}
	lateDone chan struct{}
	once     sync.Once
}

func newBlockedProviderTurn(t *testing.T) *blockedProviderTurn {
	turn := &blockedProviderTurn{
		started:  make(chan struct{}),
		release:  make(chan struct{}),
		lateDone: make(chan struct{}),
	}
	t.Cleanup(turn.open)
	return turn
}

func (turn *blockedProviderTurn) open() { turn.once.Do(func() { close(turn.release) }) }

// 场景：A -> B -> C 连续快速切换通道（同一 request_id 依次开新轮）。
// 旧 provider 在新轮次进行时迟到返回文本、完成与关闭事件，不得改变当前 generation，
// 最终只有最新一轮的输出与终态。
func TestSameRequestGenerationRapidSwitchOnlyLatestGenerationSurvives(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-switch-rapid"
		conversationID = "conv-switch-rapid"
	)
	turns := map[int]*blockedProviderTurn{1: newBlockedProviderTurn(t), 2: newBlockedProviderTurn(t)}
	startedC := make(chan struct{})
	releaseC := make(chan struct{})
	var releaseCOnce sync.Once
	releaseLatest := func() { releaseCOnce.Do(func() { close(releaseC) }) }
	t.Cleanup(releaseLatest)
	var canceledOld atomic.Int32
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		turn, isOld := turns[call]
		if !isOld {
			close(startedC)
			<-releaseC
			return r17SuccessReply("reply-C")(call, ctx, req, sink)
		}
		close(turn.started)
		<-ctx.Done() // 被下一代取消
		canceledOld.Add(1)
		<-turn.release
		// 旧 provider 迟到投递：文本、完成；之后 stream_close 由返回触发。
		_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: fmt.Sprintf("late-%d", call)})
		_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, FinishReason: "stop", UsagePresent: true})
		close(turn.lateDone)
		return nil
	})

	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 1), "turn A BidiAppend")
	waitSignal(t, turns[1].started, 5*time.Second, "provider A did not start")
	stream := r17Stream(t, harness, requestID)
	baseGeneration := currentStreamGeneration(stream)

	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 2), "turn B BidiAppend")
	waitSignal(t, turns[2].started, 5*time.Second, "provider B did not start")
	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 3), "turn C BidiAppend")
	waitSignal(t, startedC, 5*time.Second, "provider C did not start")

	if got := currentStreamGeneration(stream); got != baseGeneration+2 {
		t.Fatalf("generation = %d, want %d after two switches", got, baseGeneration+2)
	}
	// A、B 的 provider 上下文必须已被取消。
	r17Wait(t, 5*time.Second, "old providers were not canceled", func() bool { return canceledOld.Load() == 2 })

	// 让两个旧 provider 在 C 仍在进行时迟到返回，再用屏障确保这些事件已被 actor 处理。
	turns[1].open()
	turns[2].open()
	waitSignal(t, turns[1].lateDone, 5*time.Second, "provider A did not deliver late events")
	waitSignal(t, turns[2].lateDone, 5*time.Second, "provider B did not deliver late events")
	generationIsolationBarrier(t, harness, stream, requestID, conversationID)

	stream.mu.Lock()
	statusMid := stream.Status
	phaseMid := stream.Phase
	stream.mu.Unlock()
	if isTerminalStreamStatus(statusMid) || phaseMid == TurnPhaseCompleted || phaseMid == TurnPhaseCanceled {
		t.Fatalf("late old-generation events terminated the current generation: status=%s phase=%s", statusMid, phaseMid)
	}

	releaseLatest()
	r17WaitNewTurn(t, harness, conversationID, 3, 3)
	generationIsolationWaitTerminal(t, harness, requestID)

	if got := currentStreamGeneration(stream); got != baseGeneration+2 {
		t.Fatalf("final generation = %d, want %d", got, baseGeneration+2)
	}
	texts := r17AssistantTexts(t, harness.store, conversationID)
	if strings.Join(texts, "|") != "reply-C" {
		t.Fatalf("assistant texts = %#v, want only reply-C", texts)
	}
	stream.mu.Lock()
	status := stream.Status
	stream.mu.Unlock()
	if status != StreamStatusCompleted {
		t.Fatalf("final status = %s, want %s", status, StreamStatusCompleted)
	}
	if got := int(harness.calls.Load()); got != 3 {
		t.Fatalf("provider calls = %d, want 3", got)
	}
}

// 场景：旧通道的取消晚于新通道启动。旧 generation 的取消必须被忽略并留下诊断，
// 新流保持 active，新 provider 不被取消。
func TestSameRequestGenerationStaleCancelAfterNewGenerationIsIgnoredWithDiagnostic(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-switch-stale-cancel"
		conversationID = "conv-switch-stale-cancel"
	)
	oldTurn := newBlockedProviderTurn(t)
	newStarted := make(chan struct{})
	releaseNew := make(chan struct{})
	var releaseNewOnce sync.Once
	t.Cleanup(func() { releaseNewOnce.Do(func() { close(releaseNew) }) })
	var newCanceled atomic.Bool
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if call == 1 {
			close(oldTurn.started)
			<-ctx.Done()
			return ctx.Err()
		}
		close(newStarted)
		select {
		case <-ctx.Done():
			newCanceled.Store(true)
			return ctx.Err()
		case <-releaseNew:
			return r17SuccessReply("new-reply")(call, ctx, req, sink)
		}
	})

	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 1), "old turn BidiAppend")
	waitSignal(t, oldTurn.started, 5*time.Second, "old provider did not start")
	stream := r17Stream(t, harness, requestID)
	oldGeneration := currentStreamGeneration(stream)

	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 2), "new turn BidiAppend")
	waitSignal(t, newStarted, 5*time.Second, "new provider did not start")
	if got := currentStreamGeneration(stream); got != oldGeneration+1 {
		t.Fatalf("generation = %d, want %d", got, oldGeneration+1)
	}

	// 旧来源的取消（固定为旧代次）在新代次启动之后才到达。
	if err := harness.service.handleCancelIntent(InboundIntent{
		Kind:                  "cancel",
		RequestID:             requestID,
		ConversationID:        conversationID,
		CancelReason:          "[canceled] Superseded by newer request",
		CancelOrigin:          cancelSourceSuperseded,
		streamGeneration:      oldGeneration,
		streamGenerationBound: true,
		expectedStream:        stream,
	}); err != nil {
		t.Fatalf("stale cancel returned error = %v, want silent nil", err)
	}

	if received := capture.eventNamed(requestCancelReceivedEvent); len(received) != 0 {
		t.Fatalf("stale cancel was accepted: %+v", received)
	}
	ignored := capture.eventNamed(requestCancelIgnoredEvent)
	if len(ignored) != 1 || ignored[0].Fields["result"] != "generation_mismatch" || ignored[0].Fields["cancel_source"] != cancelSourceSuperseded {
		t.Fatalf("request_cancel_ignored = %+v, want one generation_mismatch/request_superseded", ignored)
	}
	stream.mu.Lock()
	status := stream.Status
	phase := stream.Phase
	stream.mu.Unlock()
	if isTerminalStreamStatus(status) || phase == TurnPhaseCanceled {
		t.Fatalf("stale cancel terminated the new generation: status=%s phase=%s", status, phase)
	}
	if newCanceled.Load() {
		t.Fatal("stale cancel canceled the new provider")
	}

	releaseNewOnce.Do(func() { close(releaseNew) })
	r17WaitNewTurn(t, harness, conversationID, 2, 2)
	generationIsolationWaitTerminal(t, harness, requestID)
	if texts := r17AssistantTexts(t, harness.store, conversationID); strings.Join(texts, "|") != "new-reply" {
		t.Fatalf("assistant texts = %#v, want only new-reply", texts)
	}
}

// 场景：用户停止后立即用同一 request_id 重试。
// 旧 generation 只有一个 canceled 终态，其后迟到的 completed 不覆盖它，新 generation 正常完成。
// lateBeforeRetry=true：A 的 completed 在重试之前迟到（同 generation，命中“已终态”）；
// lateBeforeRetry=false：A 的 completed 在新 generation 启动之后迟到（旧 generation 被拒绝）。
func TestSameRequestGenerationUserStopThenImmediateRetry(t *testing.T) {
	for _, lateBeforeRetry := range []bool{true, false} {
		name := "late_completed_after_retry"
		if lateBeforeRetry {
			name = "late_completed_before_retry"
		}
		t.Run(name, func(t *testing.T) {
			harness := newR17Harness(t)
			const (
				requestID      = "req-switch-stop-retry"
				conversationID = "conv-switch-stop-retry"
			)
			oldTurn := newBlockedProviderTurn(t)
			harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
				if call != 1 {
					return r17SuccessReply("B-reply")(call, ctx, req, sink)
				}
				if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "A-partial"}); err != nil {
					return err
				}
				close(oldTurn.started)
				// 忽略取消，模拟上游在用户停止之后仍然返回 completed。
				<-oldTurn.release
				_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "A-late"})
				_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, FinishReason: "stop", UsagePresent: true})
				close(oldTurn.lateDone)
				return nil
			})

			r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 1), "turn A BidiAppend")
			waitSignal(t, oldTurn.started, 5*time.Second, "provider A did not start")
			stream := r17Stream(t, harness, requestID)
			baseGeneration := currentStreamGeneration(stream)
			r17Wait(t, 10*time.Second, "partial output was not accumulated", func() bool {
				stream.mu.Lock()
				defer stream.mu.Unlock()
				return strings.Contains(stream.ProviderAccumulatedText, "A-partial")
			})

			if err := harness.service.postStreamCommandWait(stream, streamCommand{
				Kind: streamCommandCancel,
				Intent: InboundIntent{
					Kind: "cancel", RequestID: requestID, ConversationID: conversationID,
					CancelOrigin: cancelSourceUser,
				},
			}); err != nil {
				t.Fatalf("user cancel error = %v", err)
			}
			stream.mu.Lock()
			statusAfterCancel := stream.Status
			stream.mu.Unlock()
			if statusAfterCancel != StreamStatusCanceled {
				t.Fatalf("status after user stop = %s, want %s", statusAfterCancel, StreamStatusCanceled)
			}

			releaseLate := func() {
				oldTurn.open()
				waitSignal(t, oldTurn.lateDone, 5*time.Second, "provider A did not deliver its late completed")
			}
			if lateBeforeRetry {
				releaseLate()
				// 终态后的迟到事件不能改写 canceled；actor 可能已退出，屏障失败不构成错误。
				_ = harness.service.postStreamCommandWait(stream, streamCommand{
					Kind:   streamCommandMetadata,
					Intent: InboundIntent{Kind: "metadata", RequestID: requestID, ConversationID: conversationID},
				})
				stream.mu.Lock()
				status := stream.Status
				stream.mu.Unlock()
				if status != StreamStatusCanceled {
					t.Fatalf("late completed overwrote canceled terminal: status=%s", status)
				}
			}

			r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 2), "retry BidiAppend")
			r17WaitNewTurn(t, harness, conversationID, 2, 2)
			if !lateBeforeRetry {
				releaseLate()
				generationIsolationBarrierBestEffort(harness, stream, requestID, conversationID)
			}
			generationIsolationWaitTerminal(t, harness, requestID)

			if got := currentStreamGeneration(stream); got != baseGeneration+1 {
				t.Fatalf("generation = %d, want %d", got, baseGeneration+1)
			}
			stream.mu.Lock()
			finalStatus := stream.Status
			stream.mu.Unlock()
			if finalStatus != StreamStatusCompleted {
				t.Fatalf("retry final status = %s, want %s", finalStatus, StreamStatusCompleted)
			}
			conversation := r17LoadConversation(t, harness, conversationID)
			interrupted, canceled := r17CancelEntryCounts(conversation)
			if canceled != 1 || interrupted != 1 {
				t.Fatalf("cancel entries = (interrupted %d, canceled %d), want (1, 1): A has exactly one canceled terminal", interrupted, canceled)
			}
			if got := r17EntryPayloadContains(conversation, "assistant_text", "A-late"); got != 0 {
				t.Fatalf("late completed text from canceled A reached history %d times", got)
			}
			if got := r17EntryPayloadContains(conversation, "assistant_text", "B-reply"); got != 1 {
				t.Fatalf("B reply entries = %d, want 1", got)
			}
		})
	}
}

func generationIsolationBarrierBestEffort(harness *r17Harness, stream *ActiveStream, requestID string, conversationID string) {
	_ = harness.service.postStreamCommandWait(stream, streamCommand{
		Kind:   streamCommandMetadata,
		Intent: InboundIntent{Kind: "metadata", RequestID: requestID, ConversationID: conversationID},
	})
}

// 场景：上游 completed 与用户 cancel 同时到达同一个 generation。
// 取消处理器已通过快照、尚未提交时，provider 已经返回 completed；actor 串行化后
// 只能有一个有效终态（canceled），provider/model_call 终态事件各一次。
func TestSameRequestGenerationCancelAndProviderCompletedRaceYieldsSingleTerminal(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-switch-race"
		conversationID = "conv-switch-race"
	)
	providerStarted := make(chan struct{})
	providerFinishing := make(chan struct{})
	providerReturned := make(chan struct{})
	gate := newR17Gate(t)
	harness.service.setCancelAfterSnapshotTestHook(func(*ActiveStream) { gate.arrive() })
	t.Cleanup(func() { harness.service.setCancelAfterSnapshotTestHook(nil) })
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "race-partial"}); err != nil {
			return err
		}
		close(providerStarted)
		<-gate.entered // 取消处理器已在快照之后暂停
		close(providerFinishing)
		_ = sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, FinishReason: "stop", UsagePresent: true})
		close(providerReturned)
		return nil
	})

	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 1), "BidiAppend")
	waitSignal(t, providerStarted, 5*time.Second, "provider did not start")
	stream := r17Stream(t, harness, requestID)
	r17Wait(t, 10*time.Second, "partial output was not accumulated", func() bool {
		stream.mu.Lock()
		defer stream.mu.Unlock()
		return strings.Contains(stream.ProviderAccumulatedText, "race-partial")
	})

	cancelDone := make(chan error, 1)
	go func() {
		cancelDone <- harness.service.postStreamCommandWait(stream, streamCommand{
			Kind: streamCommandCancel,
			Intent: InboundIntent{
				Kind: "cancel", RequestID: requestID, ConversationID: conversationID,
				CancelOrigin: cancelSourceUser,
			},
		})
	}()
	gate.waitEntered(t, "cancel handler did not reach the post-snapshot hook")
	waitSignal(t, providerFinishing, 5*time.Second, "provider did not start finishing while cancel was in flight")
	gate.open()
	select {
	case err := <-cancelDone:
		if err != nil {
			t.Fatalf("cancel command error = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cancel command hung")
	}
	waitSignal(t, providerReturned, 5*time.Second, "provider did not return")
	generationIsolationBarrierBestEffort(harness, stream, requestID, conversationID)
	generationIsolationWaitTerminal(t, harness, requestID)

	stream.mu.Lock()
	status := stream.Status
	phase := stream.Phase
	stream.mu.Unlock()
	if status != StreamStatusCanceled || phase != TurnPhaseCanceled {
		t.Fatalf("terminal = (status %s, phase %s), want exactly canceled", status, phase)
	}
	if got := len(capture.eventNamed("provider_stream_finished")); got != 1 {
		t.Fatalf("provider_stream_finished events = %d, want 1", got)
	}
	if got := len(capture.eventNamed("model_call_final")); got != 1 {
		t.Fatalf("model_call_final events = %d, want 1", got)
	}
	received := capture.eventNamed(requestCancelReceivedEvent)
	if len(received) != 1 || received[0].Fields["cancel_source"] != cancelSourceUser {
		t.Fatalf("request_cancel_received = %+v, want one user_cancel", received)
	}
	conversation := r17LoadConversation(t, harness, conversationID)
	if _, canceled := r17CancelEntryCounts(conversation); canceled != 1 {
		t.Fatalf("canceled control entries = %d, want 1", canceled)
	}
}

// 反方向：completed 先提交，之后到达的取消只会命中“已终态”，不能改写 completed。
func TestSameRequestGenerationCancelAfterCompletedIsIgnored(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-switch-done-first"
		conversationID = "conv-switch-done-first"
	)
	harness.setHandler(r17SuccessReply("done-first"))
	r17WaitAppendOK(t, generationIsolationStartTurn(t, harness, requestID, conversationID, 1), "BidiAppend")
	r17WaitNewTurn(t, harness, conversationID, 1, 1)
	generationIsolationWaitTerminal(t, harness, requestID)
	stream := r17Stream(t, harness, requestID)
	generation := currentStreamGeneration(stream)

	if err := harness.service.handleCancelIntent(InboundIntent{
		Kind:                  "cancel",
		RequestID:             requestID,
		ConversationID:        conversationID,
		CancelOrigin:          cancelSourceUser,
		streamGeneration:      generation,
		streamGenerationBound: true,
		expectedStream:        stream,
	}); err != nil {
		t.Fatalf("late cancel error = %v", err)
	}
	ignored := capture.eventNamed(requestCancelIgnoredEvent)
	if len(ignored) != 1 || ignored[0].Fields["result"] != "already_terminal" {
		t.Fatalf("request_cancel_ignored = %+v, want one already_terminal", ignored)
	}
	stream.mu.Lock()
	status := stream.Status
	stream.mu.Unlock()
	if status != StreamStatusCompleted {
		t.Fatalf("late cancel rewrote completed terminal: status=%s", status)
	}
	if _, canceled := r17CancelEntryCounts(r17LoadConversation(t, harness, conversationID)); canceled != 0 {
		t.Fatalf("late cancel wrote %d canceled control entries after completion", canceled)
	}
}
