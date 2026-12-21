package forwarder

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// 本文件锁定取消命令“成功入队才提交 CancellationState”的拒绝路径：
// ctx 已取消、满邮箱等待超时、actor 退出都不得留下取消状态，
// 因而不能中止历史导入检查点，也不能让 provider 渠道回调被误丢弃。
// 已成功入队的取消即使等待方随后取消上下文仍必须生效，并保持来源先到先得。

func TestCancelRejectedByCanceledContextDoesNotAbortImport(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-cancel-reject-ctx"
		conversationID = "conv-cancel-reject-ctx"
	)
	state, blobs := importCancelFixture(t, "reject-ctx")
	gate := newImportGate(t, harness.service, commandStageImportCheckpointPrefix+importCheckpointTurnGraph, 1)
	runDone := importCancelStartRun(t, harness, requestID, conversationID, state, blobs, "first")
	waitSignal(t, gate.reached, 10*time.Second, "import did not reach the checkpoint gate")
	stream := r17Stream(t, harness, requestID)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	trace := harness.service.beginBidiRequestTrace(ctx, requestID, 2)
	defer trace.finish()
	settled := make(chan error, 1)
	dispatchDone := make(chan error, 1)
	go func() {
		dispatchDone <- harness.service.dispatchInboundIntentWithSettle(trace, InboundIntent{
			Kind:           "cancel",
			RequestID:      requestID,
			ConversationID: conversationID,
			CancelOrigin:   cancelSourceUser,
		}, func(err error) {
			settled <- err
		})
	}()
	select {
	case err := <-dispatchDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel dispatch error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel dispatch did not return")
	}
	select {
	case err := <-settled:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel settle error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel settle was not called")
	}
	if state := cancelCommittedState(stream); state != nil {
		t.Fatalf("rejected cancel committed state = %+v, want nil", state)
	}

	gate.open()
	r17WaitAppendOK(t, runDone, "run append")
	generationIsolationWaitTerminal(t, harness, requestID)
	status, phase := r17CancelStreamState(stream)
	if status != StreamStatusCompleted || phase != TurnPhaseCompleted {
		t.Fatalf("stream state = (%s, %s), want (%s, %s)", status, phase, StreamStatusCompleted, TurnPhaseCompleted)
	}
	if got := len(capturedFor(capture, conversationImportCompletedEvent, requestID)); got != 1 {
		t.Fatalf("conversation_import_completed = %d, want 1", got)
	}
	if got := len(capturedFor(capture, conversationImportFailedEvent, requestID)); got != 0 {
		t.Fatalf("conversation_import_failed = %d, want 0", got)
	}
	if got := len(capturedFor(capture, requestCancelReceivedEvent, requestID)); got != 0 {
		t.Fatalf("request_cancel_received = %d, want 0", got)
	}
	if got := len(capturedFor(capture, requestTerminalCommittedEvent, requestID)); got != 0 {
		t.Fatalf("request_terminal_committed = %d, want 0", got)
	}
	if got := r17CancelEndEvents(stream); got != 0 {
		t.Fatalf("canceled end events = %d, want 0", got)
	}
	if entries := importCancelHistoryEntries(harness, conversationID); entries == 0 {
		t.Fatal("imported history and user turn should be persisted after rejected cancel")
	}
	if calls := harness.calls.Load(); calls != 1 {
		t.Fatalf("provider calls = %d, want 1", calls)
	}
}

func TestCancelRejectedByFullMailboxTimeoutDoesNotCommitOrDropChannelCallback(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-cancel-reject-mailbox"
		conversationID = "conv-cancel-reject-mailbox"
	)
	stream, _ := r17CancelSeedInFlight(t, harness, requestID, conversationID)
	stream.mu.Lock()
	generation := stream.Generation
	stream.CurrentProviderToken = 7
	stream.mu.Unlock()
	source := boundStreamSource(generation)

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
			Intent: InboundIntent{Kind: "metadata", RequestID: "missing-barrier-request", ConversationID: conversationID},
		})
	}()
	waitSignal(t, blocked, 5*time.Second, "actor did not reach the blocking command")
	mailbox, _, err := harness.service.ensureStreamActor(stream)
	if err != nil {
		t.Fatalf("ensureStreamActor() error = %v", err)
	}
	for i := 0; i < cap(mailbox); i++ {
		if err := harness.service.postStreamCommandAsync(stream, streamCommand{
			Kind:   streamCommandMetadata,
			Intent: InboundIntent{Kind: "metadata", RequestID: "missing-barrier-request", ConversationID: conversationID},
		}); err != nil {
			t.Fatalf("fill mailbox command %d error = %v", i, err)
		}
	}
	if got, want := len(mailbox), cap(mailbox); got != want {
		t.Fatalf("mailbox depth = %d, want %d", got, want)
	}

	fullWait := make(chan struct{})
	var fullOnce sync.Once
	harness.service.setCommandStageTestHook(func(stage string, current *ActiveStream) {
		if stage == commandStageMailboxFullWait && current == stream {
			fullOnce.Do(func() { close(fullWait) })
		}
	})
	t.Cleanup(func() { harness.service.setCommandStageTestHook(nil) })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	trace := harness.service.beginBidiRequestTrace(ctx, requestID, 2)
	defer trace.finish()
	settled := make(chan error, 1)
	dispatchDone := make(chan error, 1)
	go func() {
		dispatchDone <- harness.service.dispatchInboundIntentWithSettle(trace, InboundIntent{
			Kind:           "cancel",
			RequestID:      requestID,
			ConversationID: conversationID,
			CancelOrigin:   cancelSourceUser,
		}, func(err error) {
			settled <- err
		})
	}()
	waitSignal(t, fullWait, 5*time.Second, "cancel did not enter full-mailbox wait")
	if state := cancelCommittedState(stream); state != nil {
		t.Fatalf("cancel state committed before enqueue = %+v, want nil", state)
	}
	cancel()
	select {
	case err := <-dispatchDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel dispatch error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel dispatch did not return after context cancellation")
	}
	select {
	case err := <-settled:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel settle error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel settle was not called")
	}
	if state := cancelCommittedState(stream); state != nil {
		t.Fatalf("rejected cancel committed state = %+v, want nil", state)
	}
	if got := len(capturedFor(capture, requestCancelReceivedEvent, requestID)); got != 0 {
		t.Fatalf("request_cancel_received = %d, want 0", got)
	}
	if got := len(capturedFor(capture, requestTerminalCommittedEvent, requestID)); got != 0 {
		t.Fatalf("request_terminal_committed = %d, want 0", got)
	}
	if !harness.service.recordResolvedChannel(stream, source, 7, channelResolution("chan-kept", 1, "")) {
		t.Fatal("provider channel callback was dropped after rejected cancel")
	}
	if stats := channelFactsStats(stream); stats.ResolvedChannelID != "chan-kept" {
		t.Fatalf("resolved channel = %q, want chan-kept", stats.ResolvedChannelID)
	}

	for len(mailbox) > 0 {
		<-mailbox
	}
	releaseActor()
	select {
	case err := <-barrier:
		if err != nil {
			t.Fatalf("barrier command error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("barrier command did not finish after releasing the actor")
	}
	r17CancelStopStreamActor(t, harness, stream)
	r17Wait(t, 5*time.Second, "stream actor did not stop during cleanup", func() bool {
		status, _ := r17CancelStreamState(stream)
		if status != StreamStatusCanceled {
			return false
		}
		stream.mu.Lock()
		done := stream.ActorDone
		stream.mu.Unlock()
		if done == nil {
			return true
		}
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
}

func TestCancelRejectedByActorDoneDoesNotCommitOrDropChannelCallback(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-cancel-reject-actor-done"
		conversationID = "conv-cancel-reject-actor-done"
	)
	stream, _ := r17CancelSeedInFlight(t, harness, requestID, conversationID)
	stream.mu.Lock()
	generation := stream.Generation
	stream.CurrentProviderToken = 9
	stream.mu.Unlock()
	source := boundStreamSource(generation)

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
			Intent: InboundIntent{Kind: "metadata", RequestID: "missing-barrier-request", ConversationID: conversationID},
		})
	}()
	waitSignal(t, blocked, 5*time.Second, "actor did not reach the blocking command")
	mailbox, done, err := harness.service.ensureStreamActor(stream)
	if err != nil {
		t.Fatalf("ensureStreamActor() error = %v", err)
	}
	for i := 0; i < cap(mailbox); i++ {
		if err := harness.service.postStreamCommandAsync(stream, streamCommand{
			Kind:   streamCommandMetadata,
			Intent: InboundIntent{Kind: "metadata", RequestID: "missing-barrier-request", ConversationID: conversationID},
		}); err != nil {
			t.Fatalf("fill mailbox command %d error = %v", i, err)
		}
	}

	fullWait := make(chan struct{})
	var fullOnce sync.Once
	harness.service.setCommandStageTestHook(func(stage string, current *ActiveStream) {
		if stage == commandStageMailboxFullWait && current == stream {
			fullOnce.Do(func() { close(fullWait) })
		}
	})
	t.Cleanup(func() { harness.service.setCommandStageTestHook(nil) })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	trace := harness.service.beginBidiRequestTrace(ctx, requestID, 2)
	defer trace.finish()
	settled := make(chan error, 1)
	dispatchDone := make(chan error, 1)
	go func() {
		dispatchDone <- harness.service.dispatchInboundIntentWithSettle(trace, InboundIntent{
			Kind:           "cancel",
			RequestID:      requestID,
			ConversationID: conversationID,
			CancelOrigin:   cancelSourceUser,
		}, func(err error) {
			settled <- err
		})
	}()
	waitSignal(t, fullWait, 5*time.Second, "cancel did not enter full-mailbox wait")

	// 让 actor 在处理完当前命令后退出，但保持 Status 非终态，以单独覆盖 actor done 拒绝路径：
	// 若在入队前提交取消状态，旧实现会在这里污染 CancellationState 并拒绝渠道回调。
	stream.mu.Lock()
	stream.Phase = TurnPhaseCompleted
	stream.mu.Unlock()
	releaseActor()

	select {
	case err := <-dispatchDone:
		if !errors.Is(err, errProviderLoopInterrupted) {
			t.Fatalf("cancel dispatch error = %v, want errProviderLoopInterrupted", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel dispatch did not observe actor exit")
	}
	select {
	case err := <-settled:
		if !errors.Is(err, errProviderLoopInterrupted) {
			t.Fatalf("cancel settle error = %v, want errProviderLoopInterrupted", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel settle was not called")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("actor did not exit")
	}
	select {
	case err := <-barrier:
		if err != nil {
			t.Fatalf("barrier command error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("barrier command did not finish after actor exit")
	}
	if state := cancelCommittedState(stream); state != nil {
		t.Fatalf("rejected cancel committed state = %+v, want nil", state)
	}
	if got := len(capturedFor(capture, requestCancelReceivedEvent, requestID)); got != 0 {
		t.Fatalf("request_cancel_received = %d, want 0", got)
	}
	if got := len(capturedFor(capture, requestTerminalCommittedEvent, requestID)); got != 0 {
		t.Fatalf("request_terminal_committed = %d, want 0", got)
	}
	if !harness.service.recordResolvedChannel(stream, source, 9, channelResolution("chan-kept", 1, "")) {
		t.Fatal("provider channel callback was dropped after actor-done rejection")
	}
	if stats := channelFactsStats(stream); stats.ResolvedChannelID != "chan-kept" {
		t.Fatalf("resolved channel = %q, want chan-kept", stats.ResolvedChannelID)
	}
}

func TestCancelEnqueuedThenWaiterTimeoutStillCancelsFirstSourceWins(t *testing.T) {
	harness := newR17Harness(t)
	capture := generationIsolationCaptureService(t, harness)
	const (
		requestID      = "req-cancel-enqueued-timeout"
		conversationID = "conv-cancel-enqueued-timeout"
	)
	stream, cancelCalls := r17CancelSeedInFlight(t, harness, requestID, conversationID)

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
			Intent: InboundIntent{Kind: "metadata", RequestID: "missing-barrier-request", ConversationID: conversationID},
		})
	}()
	waitSignal(t, blocked, 5*time.Second, "actor did not reach the blocking command")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	trace := harness.service.beginBidiRequestTrace(ctx, requestID, 2)
	defer trace.finish()
	settledFirst := make(chan error, 1)
	dispatchFirst := make(chan error, 1)
	go func() {
		dispatchFirst <- harness.service.dispatchInboundIntentWithSettle(trace, InboundIntent{
			Kind:           "cancel",
			RequestID:      requestID,
			ConversationID: conversationID,
			CancelOrigin:   cancelSourceUser,
		}, func(err error) {
			settledFirst <- err
		})
	}()
	r17Wait(t, 5*time.Second, "cancel source was not committed on enqueue", func() bool {
		return cancelCommittedState(stream) != nil
	})
	state := cancelCommittedState(stream)
	if state.Source != cancelSourceUser || state.Terminalized {
		t.Fatalf("state after enqueue = %+v, want user_cancel and not terminalized", state)
	}

	cancel()
	select {
	case err := <-dispatchFirst:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel dispatch error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel dispatch did not return after waiter context cancellation")
	}
	select {
	case err := <-settledFirst:
		t.Fatalf("settle called with %v before queued cancel executed, want no early settle", err)
	default:
	}

	// 第一个取消已排队但等待方超时；第二个不同来源到达也只能排在后面，不能改写来源。
	traceSecond := harness.service.beginBidiRequestTrace(context.Background(), requestID, 3)
	defer traceSecond.finish()
	settledSecond := make(chan error, 1)
	dispatchSecond := make(chan error, 1)
	go func() {
		dispatchSecond <- harness.service.dispatchInboundIntentWithSettle(
			traceSecond,
			InboundIntent{
				Kind:           "cancel",
				RequestID:      requestID,
				ConversationID: conversationID,
				CancelOrigin:   cancelSourceChannelSwitch,
			},
			func(err error) {
				settledSecond <- err
			},
		)
	}()
	mailbox, _, err := harness.service.ensureStreamActor(stream)
	if err != nil {
		t.Fatalf("ensureStreamActor() error = %v", err)
	}
	r17Wait(t, 5*time.Second, "second cancel was not enqueued behind the first", func() bool {
		return len(mailbox) >= 2
	})
	if state := cancelCommittedState(stream); state == nil || state.Source != cancelSourceUser || state.Terminalized {
		t.Fatalf("state with two queued cancels = %+v, want first user source retained", state)
	}

	releaseActor()
	select {
	case err := <-barrier:
		if err != nil {
			t.Fatalf("barrier command error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("barrier command did not finish after releasing actor")
	}
	select {
	case err := <-settledFirst:
		if err != nil {
			t.Fatalf("first cancel settle error = %v, want nil from actor execution", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first cancel settle did not receive the actor result")
	}
	select {
	case err := <-dispatchSecond:
		if err != nil && !errors.Is(err, errProviderLoopInterrupted) {
			t.Fatalf("second cancel dispatch error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second cancel dispatch did not return")
	}
	select {
	case err := <-settledSecond:
		if err != nil && !errors.Is(err, errProviderLoopInterrupted) {
			t.Fatalf("second cancel settle error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second cancel settle was not called")
	}
	status, phase := r17CancelStreamState(stream)
	if status != StreamStatusCanceled || phase != TurnPhaseCanceled {
		t.Fatalf("stream state = (%s, %s), want (%s, %s)", status, phase, StreamStatusCanceled, TurnPhaseCanceled)
	}
	if got := r17CancelEndEvents(stream); got != 1 {
		t.Fatalf("canceled end events = %d, want 1", got)
	}
	if got := cancelCalls.Load(); got != 1 {
		t.Fatalf("ProviderCancel calls = %d, want 1", got)
	}
	state = cancelCommittedState(stream)
	if state == nil || state.Source != cancelSourceUser || !state.Terminalized {
		t.Fatalf("final cancellation state = %+v, want terminalized user_cancel", state)
	}
	terminals := capturedFor(capture, requestTerminalCommittedEvent, requestID)
	if len(terminals) != 1 || terminals[0]["cancel_source"] != cancelSourceUser || terminals[0]["result"] != "canceled" {
		t.Fatalf("terminal events = %+v", terminals)
	}
	received := capturedFor(capture, requestCancelReceivedEvent, requestID)
	if len(received) != 1 || received[0]["cancel_source"] != cancelSourceUser {
		t.Fatalf("cancel received events = %+v", received)
	}
	r17Wait(t, 5*time.Second, "stream actor did not exit after cancel", func() bool {
		stream.mu.Lock()
		done := stream.ActorDone
		stream.mu.Unlock()
		if done == nil {
			return true
		}
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
}

func TestCancelStateVisibleBeforeActorExecutesAndLaterSourceCannotPreempt(t *testing.T) {
	harness := newR17Harness(t)
	const (
		requestID      = "req-cancel-before-exec"
		conversationID = "conv-cancel-before-exec"
	)
	stream, _ := r17CancelSeedInFlight(t, harness, requestID, conversationID)
	if _, _, err := harness.service.ensureStreamActor(stream); err != nil {
		t.Fatalf("ensureStreamActor() error = %v", err)
	}
	t.Cleanup(func() { r17CancelStopStreamActor(t, harness, stream) })

	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseActor := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseActor)
	var firstOnce sync.Once
	harness.service.setActorCommandTestHook(func(_ *ActiveStream, command streamCommand) {
		if command.Kind != streamCommandCancel {
			return
		}
		firstOnce.Do(func() {
			close(entered)
			<-release
		})
	})
	t.Cleanup(func() { harness.service.setActorCommandTestHook(nil) })

	firstDone := make(chan error, 1)
	go func() {
		firstDone <- harness.service.dispatchInboundIntent(InboundIntent{
			Kind:           "cancel",
			RequestID:      requestID,
			ConversationID: conversationID,
			CancelOrigin:   cancelSourceUser,
		})
	}()
	waitSignal(t, entered, 5*time.Second, "first cancel did not reach actor execution hook")
	state := cancelCommittedState(stream)
	if state == nil || state.Source != cancelSourceUser || state.Terminalized {
		t.Fatalf("state at actor execution entry = %+v, want committed user_cancel before handler", state)
	}

	secondDone := make(chan error, 1)
	go func() {
		secondDone <- harness.service.dispatchInboundIntent(InboundIntent{
			Kind:           "cancel",
			RequestID:      requestID,
			ConversationID: conversationID,
			CancelOrigin:   cancelSourceChannelSwitch,
		})
	}()
	mailbox, _, err := harness.service.ensureStreamActor(stream)
	if err != nil {
		t.Fatalf("ensureStreamActor() error = %v", err)
	}
	r17Wait(t, 5*time.Second, "second cancel was not enqueued behind first", func() bool {
		return len(mailbox) >= 1
	})
	if state := cancelCommittedState(stream); state == nil || state.Source != cancelSourceUser || state.Terminalized {
		t.Fatalf("state after second cancel enqueued = %+v, want user_cancel retained", state)
	}

	releaseActor()
	select {
	case err := <-firstDone:
		if err != nil {
			t.Fatalf("first cancel dispatch error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first cancel dispatch did not return")
	}
	select {
	case err := <-secondDone:
		if err != nil && !errors.Is(err, errProviderLoopInterrupted) {
			t.Fatalf("second cancel dispatch error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second cancel dispatch did not return")
	}
	state = cancelCommittedState(stream)
	if state == nil || state.Source != cancelSourceUser || !state.Terminalized {
		t.Fatalf("final cancellation state = %+v, want terminalized user_cancel", state)
	}
	status, phase := r17CancelStreamState(stream)
	if status != StreamStatusCanceled || phase != TurnPhaseCanceled {
		t.Fatalf("stream state = (%s, %s), want (%s, %s)", status, phase, StreamStatusCanceled, TurnPhaseCanceled)
	}
	if got := r17CancelEndEvents(stream); got != 1 {
		t.Fatalf("canceled end events = %d, want 1", got)
	}
}
