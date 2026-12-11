package forwarder

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/gen/agentv1"
	"cursor/internal/observability"
)

// stageTestCapture 线程安全地收集 capture 事件，供取消 watcher 等并发路径使用。
type stageTestCapture struct {
	mu      sync.Mutex
	capture []observability.Capture
}

func (capture *stageTestCapture) Record(_ context.Context, value observability.Capture) bool {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	capture.capture = append(capture.capture, value)
	return true
}

func (capture *stageTestCapture) events() []observability.Event {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	events := make([]observability.Event, 0, len(capture.capture))
	for _, item := range capture.capture {
		events = append(events, item.Event)
	}
	return events
}

func (capture *stageTestCapture) eventNamed(name string) []observability.Event {
	var matched []observability.Event
	for _, event := range capture.events() {
		if event.Event == name {
			matched = append(matched, event)
		}
	}
	return matched
}

func newStageTestService(t *testing.T, capture captureRecorder) *Service {
	t.Helper()
	debug := newDebugRecorder(t.TempDir(), NewStreamBroker(), debugRecorderTestConfig("basic"), capture)
	t.Cleanup(debug.Close)
	return &Service{debug: debug, broker: NewStreamBroker(), appendSeq: newAppendSequenceTracker()}
}

func setStageThresholds(t *testing.T) {
	t.Helper()
	oldBidi := bidiStageSlowThreshold
	oldActor := actorCommandSlowThreshold
	oldStore := sessionStoreSlowThreshold
	bidiStageSlowThreshold = 10 * time.Millisecond
	actorCommandSlowThreshold = 10 * time.Millisecond
	sessionStoreSlowThreshold = 10 * time.Millisecond
	t.Cleanup(func() {
		bidiStageSlowThreshold = oldBidi
		actorCommandSlowThreshold = oldActor
		sessionStoreSlowThreshold = oldStore
	})
}

func TestBidiStageTimingEmitsOnlySafeFields(t *testing.T) {
	setStageThresholds(t)
	capture := &stageTestCapture{}
	service := newStageTestService(t, capture)

	trace := service.beginBidiRequestTrace(context.Background(), "req-1", 7)
	trace.setConversation("conv-1")
	trace.setStage("actor_wait")
	trace.observe("actor_wait", time.Now().Add(-25*time.Millisecond), nil, map[string]any{
		"command_kind": "exec_result",
		"prompt":       "TOP-SECRET-PROMPT",
		"body":         "TOP-SECRET-BODY",
	})
	trace.finish()

	events := capture.eventNamed(bidiStageEventName)
	if len(events) == 0 {
		t.Fatalf("missing %s event", bidiStageEventName)
	}
	var stageEvent observability.Event
	for _, event := range events {
		if event.Fields["stage"] == "actor_wait" {
			stageEvent = event
			break
		}
	}
	if stageEvent.Event == "" {
		t.Fatalf("missing actor_wait stage event: %+v", events)
	}
	if stageEvent.Fields["stage"] != "actor_wait" || stageEvent.Fields["result"] != "slow" || stageEvent.Fields["command_kind"] != "exec_result" {
		t.Fatalf("unexpected stage fields: %#v", stageEvent.Fields)
	}
	if stageEvent.DurationMS < 25 {
		t.Fatalf("duration_ms = %d, want >= 25", stageEvent.DurationMS)
	}
	if _, ok := stageEvent.Fields["prompt"]; ok {
		t.Fatalf("prompt leaked into stage fields: %#v", stageEvent.Fields)
	}
	encoded, err := json.Marshal(stageEvent)
	if err != nil {
		t.Fatalf("marshal stage event: %v", err)
	}
	if strings.Contains(string(encoded), "TOP-SECRET") {
		t.Fatalf("stage event persisted business text: %s", encoded)
	}
}

func TestActorCommandTimingOnlyRecordsSlowCommands(t *testing.T) {
	setStageThresholds(t)
	capture := &stageTestCapture{}
	service := newStageTestService(t, capture)
	stream, err := service.broker.OpenStream("req-actor", "conv-actor", 1, "default", "test", agentv1.AgentMode_AGENT_MODE_AGENT, "hi")
	if err != nil || stream == nil {
		t.Fatalf("open stream: %v", err)
	}

	service.observeActorCommandTiming(stream, streamCommand{Kind: streamCommandMetadata}, 20*time.Millisecond, nil)
	service.observeActorCommandTiming(stream, streamCommand{Kind: streamCommandCancel}, 0, nil)

	events := capture.eventNamed(actorCommandEventName)
	if len(events) != 1 {
		t.Fatalf("actor timing events = %d, want 1: %+v", len(events), events)
	}
	if events[0].Fields["command_kind"] != "metadata" || events[0].Fields["result"] != "slow" {
		t.Fatalf("unexpected actor timing fields: %#v", events[0].Fields)
	}
}

func TestConversationStoreObserverReportsActualBytesAndLockWait(t *testing.T) {
	store := NewConversationFileStore(t.TempDir())
	var mu sync.Mutex
	var observed []sessionStoreIOEvent
	store.observe = func(event sessionStoreIOEvent) {
		mu.Lock()
		defer mu.Unlock()
		observed = append(observed, event)
	}

	if _, err := store.CreateConversation("conv-store", agentv1.AgentMode_AGENT_MODE_AGENT, "", "", ""); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	if _, _, err := store.AppendEntries("conv-store", []HistoryEntry{newMetadataEntry(1, "req-store", "metadata", map[string]any{"kind": "metadata"})}); err != nil {
		t.Fatalf("append entries: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	categories := map[string]bool{}
	for _, event := range observed {
		categories[event.Category+"/"+event.Stage] = true
		switch {
		case event.Stage == "lock_wait" && event.Category != "conversation_lock":
			t.Fatalf("unexpected lock category: %+v", event)
		case event.Stage == "write" && event.Category != "conversation_state" && event.Category != "conversation_context" && event.Category != "transcript":
			t.Fatalf("unexpected write category: %+v", event)
		case event.Stage == "write" && event.WrittenBytes <= 0:
			t.Fatalf("write event without actual bytes: %+v", event)
		case event.Err != nil:
			t.Fatalf("unexpected store error event: %+v", event)
		}
	}
	if !categories["conversation_lock/lock_wait"] {
		t.Fatalf("missing lock wait observation: %+v", categories)
	}
	if !categories["conversation_context/write"] || !categories["conversation_state/write"] {
		t.Fatalf("missing write observations: %+v", categories)
	}
}

func TestPendingExecObservationKeepsFixedCategories(t *testing.T) {
	capture := &stageTestCapture{}
	service := newStageTestService(t, capture)
	stream, err := service.broker.OpenStream("req-pending", "conv-pending", 1, "default", "test", agentv1.AgentMode_AGENT_MODE_AGENT, "hi")
	if err != nil || stream == nil {
		t.Fatalf("open stream: %v", err)
	}
	service.setTurnPhase(stream, TurnPhaseProviderRunning)

	service.observePendingExecObservation(stream, "result", "subagent_result", "missing")

	events := capture.eventNamed(pendingExecEventName)
	if len(events) != 1 {
		t.Fatalf("pending exec events = %d, want 1", len(events))
	}
	fields := events[0].Fields
	if fields["message_class"] != "result" || fields["kind"] != "subagent_result" || fields["phase"] != string(TurnPhaseProviderRunning) || fields["disposition"] != "missing" {
		t.Fatalf("unexpected pending exec fields: %#v", fields)
	}
	if events[0].ErrorCategory != "pending_exec_not_found" || events[0].Status != "failed" {
		t.Fatalf("unexpected pending exec status: %+v", events[0])
	}
}

// readDiagnosticsJSONL 读取真实 Recorder 落盘的 diagnostics 分片。
func TestBidiRequestTraceCancelReportsActiveStage(t *testing.T) {
	setStageThresholds(t)
	capture := &stageTestCapture{}
	service := newStageTestService(t, capture)

	ctx, cancel := context.WithCancel(context.Background())
	trace := service.beginBidiRequestTrace(ctx, "req-cancel-stage", 4)
	trace.setConversation("conv-cancel-stage")
	// 模拟真实阻塞点：先进入 actor_wait，再收到 HTTP 取消。
	trace.setStage("actor_wait")
	time.Sleep(20 * time.Millisecond)
	cancel()

	deadline := time.Now().Add(2 * time.Second)
	for {
		canceled := false
		for _, event := range capture.eventNamed(bidiStageEventName) {
			if event.Fields["stage"] == "actor_wait" && event.Fields["result"] == "canceled" {
				canceled = true
				if event.ErrorCategory != "request_canceled" || event.Severity != observability.SeverityWarning {
					t.Fatalf("unexpected cancel event: %+v", event)
				}
			}
		}
		if canceled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("取消后未记录活跃阶段: %+v", capture.events())
		}
		time.Sleep(5 * time.Millisecond)
	}
	trace.finish()

	// handler_total 也应标记请求在等待中被取消，而不是普通慢事件。
	foundHandlerCancel := false
	for _, event := range capture.eventNamed(bidiStageEventName) {
		if event.Fields["stage"] == "handler_total" && event.Fields["result"] == "canceled" {
			foundHandlerCancel = true
		}
	}
	if !foundHandlerCancel {
		t.Fatalf("missing canceled handler_total: %+v", capture.events())
	}
}

func readDiagnosticsJSONL(t *testing.T, root string) []observability.Event {
	t.Helper()
	dir := filepath.Join(root, "diagnostics")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read diagnostics dir: %v", err)
	}
	var events []observability.Event
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		payload, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatalf("read diagnostics shard: %v", err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(payload)), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var event observability.Event
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatalf("decode diagnostics line %q: %v", line, err)
			}
			events = append(events, event)
		}
	}
	return events
}

func TestStageDiagnosticsPersistToRealDiagnosticsJSONL(t *testing.T) {
	setStageThresholds(t)
	root := t.TempDir()
	recorder, err := observability.NewRecorder(root, observability.Settings{Mode: observability.ModeBasic, QueueSize: 512})
	if err != nil {
		t.Fatalf("new recorder: %v", err)
	}
	debug := newDebugRecorder(root, NewStreamBroker(), debugRecorderTestConfig("basic"), recorder)
	service := &Service{debug: debug, broker: NewStreamBroker(), appendSeq: newAppendSequenceTracker()}

	trace := service.beginBidiRequestTrace(context.Background(), "req-persist", 3)
	trace.setConversation("conv-persist")
	trace.setStage("actor_wait")
	trace.observe("actor_wait", time.Now().Add(-25*time.Millisecond), nil, map[string]any{
		"command_kind": "exec_result",
		"prompt":       "TOP-SECRET-PROMPT",
	})
	trace.finish()
	service.observeSessionStoreIO(sessionStoreIOEvent{
		ConversationID: "conv-persist",
		Category:       "conversation_context",
		Stage:          "write",
		Duration:       25 * time.Millisecond,
		WrittenBytes:   4321,
	})
	stream, err := service.broker.OpenStream("req-persist", "conv-persist", 1, "default", "test", agentv1.AgentMode_AGENT_MODE_AGENT, "hi")
	if err != nil || stream == nil {
		t.Fatalf("open stream: %v", err)
	}
	service.setTurnPhase(stream, TurnPhaseProviderRunning)
	service.observePendingExecObservation(stream, "result", "subagent_result", "missing")

	if err := recorder.Close(); err != nil {
		t.Fatalf("close recorder: %v", err)
	}
	debug.Close()

	events := readDiagnosticsJSONL(t, root)
	found := map[string]observability.Event{}
	for _, event := range events {
		found[event.Event] = event
	}

	stageEvent, ok := found[bidiStageEventName]
	if !ok {
		t.Fatalf("diagnostics missing %s: %+v", bidiStageEventName, events)
	}
	if stageEvent.Severity != observability.SeverityWarning || stageEvent.Fields["stage"] != "actor_wait" || stageEvent.Fields["command_kind"] != "exec_result" {
		t.Fatalf("unexpected persisted stage event: %+v", stageEvent)
	}
	storeEvent, ok := found[sessionStoreEventName]
	if !ok {
		t.Fatalf("diagnostics missing %s: %+v", sessionStoreEventName, events)
	}
	if storeEvent.Severity != observability.SeverityWarning || storeEvent.Fields["store_category"] != "conversation_context" {
		t.Fatalf("unexpected persisted store event: %+v", storeEvent)
	}
	if written, _ := storeEvent.Fields["written_bytes"].(float64); written != 4321 {
		t.Fatalf("written_bytes = %#v, want 4321", storeEvent.Fields["written_bytes"])
	}
	pendingEvent, ok := found[pendingExecEventName]
	if !ok {
		t.Fatalf("diagnostics missing %s: %+v", pendingExecEventName, events)
	}
	if pendingEvent.Severity != observability.SeverityError || pendingEvent.Fields["kind"] != "subagent_result" || pendingEvent.Fields["phase"] != string(TurnPhaseProviderRunning) {
		t.Fatalf("unexpected persisted pending event: %+v", pendingEvent)
	}

	raw, err := os.ReadFile(filepath.Join(root, "diagnostics", diagnosticShardName(t, root)))
	if err != nil {
		t.Fatalf("read diagnostics shard: %v", err)
	}
	if strings.Contains(string(raw), "TOP-SECRET") {
		t.Fatalf("diagnostics persisted business text: %s", raw)
	}
}

func diagnosticShardName(t *testing.T, root string) string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, "diagnostics"))
	if err != nil {
		t.Fatalf("read diagnostics dir: %v", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".jsonl") {
			return entry.Name()
		}
	}
	t.Fatalf("no diagnostics shard found")
	return ""
}

// TestStageDiagnosticsCaptureModeBehavior 明确阶段诊断在 basic/full/off 下的落盘语义：
// 阶段诊断直接进入 Capture，不产生会话 payload；off 由用户全局关闭诊断，事件被拒绝但不 panic。
func TestStageDiagnosticsCaptureModeBehavior(t *testing.T) {
	setStageThresholds(t)
	for _, mode := range []string{observability.ModeBasic, observability.ModeFull} {
		mode := mode
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			recorder, err := observability.NewRecorder(root, observability.Settings{Mode: mode, QueueSize: 256})
			if err != nil {
				t.Fatalf("new recorder: %v", err)
			}
			debug := newDebugRecorder(root, NewStreamBroker(), debugRecorderTestConfig(mode), recorder)
			service := &Service{debug: debug, broker: NewStreamBroker(), appendSeq: newAppendSequenceTracker()}

			service.observeSessionStoreIO(sessionStoreIOEvent{
				ConversationID: "conv-mode",
				Category:       "conversation_context",
				Stage:          "write",
				Duration:       25 * time.Millisecond,
				WrittenBytes:   1234,
			})

			if err := recorder.Close(); err != nil {
				t.Fatalf("close recorder: %v", err)
			}
			debug.Close()

			events := readDiagnosticsJSONL(t, root)
			found := false
			for _, event := range events {
				if event.Event == sessionStoreEventName {
					found = true
					if event.Fields["store_category"] != "conversation_context" {
						t.Fatalf("unexpected persisted fields: %#v", event.Fields)
					}
				}
			}
			if !found {
				t.Fatalf("mode %s did not persist %s: %+v", mode, sessionStoreEventName, events)
			}
			if matches, _ := filepath.Glob(filepath.Join(root, "payloads", "*")); len(matches) != 0 {
				t.Fatalf("mode %s created payload files: %v", mode, matches)
			}
		})
	}

	t.Run(observability.ModeOff, func(t *testing.T) {
		root := t.TempDir()
		recorder, err := observability.NewRecorder(root, observability.Settings{Mode: observability.ModeOff, QueueSize: 64})
		if err != nil {
			t.Fatalf("new recorder: %v", err)
		}
		debug := newDebugRecorder(root, NewStreamBroker(), debugRecorderTestConfig(observability.ModeOff), recorder)
		service := &Service{debug: debug, broker: NewStreamBroker(), appendSeq: newAppendSequenceTracker()}

		service.observeSessionStoreIO(sessionStoreIOEvent{
			ConversationID: "conv-off",
			Category:       "transcript",
			Stage:          "write",
			Duration:       25 * time.Millisecond,
			WrittenBytes:   7,
		})
		service.observePendingExecObservation(nil, "result", "subagent_result", "missing")

		if err := recorder.Close(); err != nil {
			t.Fatalf("close recorder: %v", err)
		}
		debug.Close()

		entries, err := os.ReadDir(filepath.Join(root, "diagnostics"))
		if err != nil && !os.IsNotExist(err) {
			t.Fatalf("read diagnostics dir: %v", err)
		}
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".jsonl") {
				t.Fatalf("mode off persisted diagnostics: %s", entry.Name())
			}
		}
	})
}
