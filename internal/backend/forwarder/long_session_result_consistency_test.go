// long_session_result_consistency_test.go — 长会话下 subagent 结果一致性压力测试。
//
// 工单缺口：既有测试覆盖了跨请求迟到结果、少量并发重复与单次慢存储阻塞，
// 但没有在“大量历史条目 + 大量 pending exec + 重复/迟到结果夹杂”的规模下
// 验证每个结果恰好落盘一次、无静默丢失，以及诊断字段仍可用。
//
// 本测试只使用临时目录、合成 ID 与本地 file store；不接触真实会话、运行实例
// 或外部模型。测试串行执行：它临时下调全局诊断阈值，不能与并行测试共存。
package forwarder

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"cursor/gen/agentv1"
	runtimecore "cursor/internal/backend/agent/core"
	"cursor/internal/observability"
)

const (
	longSessionSeedEntryCount = 240
	longSessionOnlineRunCount = 200
	longSessionLateRunCount   = 24
	longSessionDuplicateEvery = 5
	// 上限只用于区分“有界完成”和“饥饿/死锁”，不是性能 SLO。
	// 200 个结果共享串行 actor，每个结果都会重写整份会话文件，
	// 因此基线耗时随会话规模增长；-race 下还会进一步放大约 6-8 倍。
	// 实际耗时由 t.Logf 记录，供证据留存与横向比较。
	longSessionMaxDispatchLatency = 300 * time.Second
	longSessionBatchDeadline      = 420 * time.Second
)

type longSessionRunSpec struct {
	runID      string
	execID     string
	toolCallID string
	messageID  uint32
	requestID  string
}

type longSessionDispatchOutcome struct {
	duration time.Duration
	err      error
}

// dispatchLongSessionBatch 并发投递一批结果，并等待全部返回。
// 超时直接失败，避免死锁把测试拖到 go test 全局超时。
func dispatchLongSessionBatch(
	t *testing.T,
	service *Service,
	conversationID string,
	label string,
	intents []InboundIntent,
	deadline time.Duration,
) []longSessionDispatchOutcome {
	t.Helper()
	outcomes := make(chan longSessionDispatchOutcome, len(intents))
	for _, intent := range intents {
		intent := intent
		go func() {
			started := time.Now()
			trace := service.beginBidiRequestTrace(context.Background(), intent.RequestID, 0)
			if trace != nil {
				trace.setConversation(conversationID)
			}
			err := service.dispatchInboundIntentWithTrace(trace, intent)
			if trace != nil {
				trace.finish()
			}
			outcomes <- longSessionDispatchOutcome{duration: time.Since(started), err: err}
		}()
	}
	timer := time.NewTimer(deadline)
	defer timer.Stop()
	collected := make([]longSessionDispatchOutcome, 0, len(intents))
	for len(collected) < len(intents) {
		select {
		case outcome := <-outcomes:
			collected = append(collected, outcome)
		case <-timer.C:
			t.Fatalf("%s: 仅完成 %d/%d 个结果派发（%s 超时），疑似队列饥饿或死锁",
				label, len(collected), len(intents), deadline)
		}
	}
	return collected
}

func TestLongSessionSubagentResultsExactlyOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("长会话结果一致性压力测试在 -short 模式下跳过")
	}
	oldBidi := bidiStageSlowThreshold
	oldActor := actorCommandSlowThreshold
	oldStore := sessionStoreSlowThreshold
	bidiStageSlowThreshold = time.Nanosecond
	actorCommandSlowThreshold = time.Nanosecond
	sessionStoreSlowThreshold = time.Nanosecond
	t.Cleanup(func() {
		bidiStageSlowThreshold = oldBidi
		actorCommandSlowThreshold = oldActor
		sessionStoreSlowThreshold = oldStore
	})

	service, store := newReproService(t)
	capture := &stageTestCapture{}
	debug := newDebugRecorder(t.TempDir(), service.broker, debugRecorderTestConfig("basic"), capture)
	t.Cleanup(debug.Close)
	service.debug = debug

	const (
		conversationID  = "conv-long-session"
		onlineRequestID = "req-long-session-online"
		lateRequestID   = "req-long-session-late"
		modelCallID     = "modelcall-long-session"
	)

	if _, err := store.CreateConversation(conversationID, agentv1.AgentMode_AGENT_MODE_AGENT, "", "", conversationID); err != nil {
		t.Fatalf("创建合成会话: %v", err)
	}
	seedEntries := make([]HistoryEntry, 0, longSessionSeedEntryCount)
	for i := 0; i < longSessionSeedEntryCount; i++ {
		seedEntries = append(seedEntries, newMetadataEntry(
			int64(i+1),
			fmt.Sprintf("seed-request-%03d", i),
			"long_session_seed",
			map[string]any{"index": i},
		))
	}
	if _, _, err := store.AppendEntries(conversationID, seedEntries); err != nil {
		t.Fatalf("写入长会话种子条目: %v", err)
	}

	stream, err := service.broker.OpenStream(onlineRequestID, conversationID, 1, "default", "test", agentv1.AgentMode_AGENT_MODE_AGENT, "long session synthetic")
	if err != nil || stream == nil {
		t.Fatalf("打开在线 stream: stream=%v err=%v", stream, err)
	}
	conversation, err := store.LoadConversation(conversationID)
	if err != nil || conversation == nil {
		t.Fatalf("加载种子会话: conversation=%v err=%v", conversation, err)
	}
	if err := service.replaceCheckpointConversation(stream, conversation); err != nil {
		t.Fatalf("初始化 checkpoint: %v", err)
	}

	argsJSON := json.RawMessage(`{"subagent_type":"explore","description":"synthetic long session result"}`)
	specs := make([]longSessionRunSpec, 0, longSessionOnlineRunCount+longSessionLateRunCount)
	pendingExecs := make(map[string]runtimecore.PendingExec, longSessionOnlineRunCount)
	createRun := func(spec longSessionRunSpec) {
		if _, err := service.subagentRuns.CreateRun(SubagentIdentity{
			SubagentRunID:        spec.runID,
			ParentConversationID: conversationID,
			RootConversationID:   conversationID,
			ParentToolCallID:     spec.toolCallID,
			ParentRequestID:      spec.requestID,
			ParentModelCallID:    modelCallID,
			ParentTurnSeq:        1,
			SubagentType:         "explore",
			ModelID:              "default",
		}, SubagentDispatch{
			ExecID:    spec.execID,
			MessageID: spec.messageID,
			ArgsJSON:  append(json.RawMessage(nil), argsJSON...),
		}); err != nil {
			t.Fatalf("创建合成 run %s: %v", spec.runID, err)
		}
	}

	for i := 0; i < longSessionOnlineRunCount; i++ {
		spec := longSessionRunSpec{
			runID:      fmt.Sprintf("run-long-online-%03d", i),
			execID:     fmt.Sprintf("exec-long-online-%03d", i),
			toolCallID: fmt.Sprintf("tc-long-online-%03d", i),
			messageID:  uint32(i + 1),
			requestID:  onlineRequestID,
		}
		createRun(spec)
		pendingExecs[spec.execID] = runtimecore.PendingExec{
			MessageID:     spec.messageID,
			ExecID:        spec.execID,
			ProviderPass:  1,
			ModelCallID:   modelCallID,
			ToolCallID:    spec.toolCallID,
			ArgsJSON:      append([]byte(nil), argsJSON...),
			ExecKind:      "subagent",
			OpenedAt:      time.Now().UTC(),
			SubagentRunID: spec.runID,
		}
		specs = append(specs, spec)
	}
	for i := 0; i < longSessionLateRunCount; i++ {
		spec := longSessionRunSpec{
			runID:      fmt.Sprintf("run-long-late-%03d", i),
			execID:     fmt.Sprintf("exec-long-late-%03d", i),
			toolCallID: fmt.Sprintf("tc-long-late-%03d", i),
			messageID:  uint32(10_000 + i),
			requestID:  lateRequestID,
		}
		createRun(spec)
		specs = append(specs, spec)
	}

	stream.mu.Lock()
	stream.PendingExecs = pendingExecs
	stream.mu.Unlock()

	makeIntent := func(spec longSessionRunSpec) InboundIntent {
		return InboundIntent{
			Kind:           "exec_result",
			RequestID:      spec.requestID,
			ConversationID: conversationID,
			ExecClientMessage: &agentv1.ExecClientMessage{
				ExecId: spec.execID,
				Id:     spec.messageID,
				Message: &agentv1.ExecClientMessage_SubagentResult{
					SubagentResult: &agentv1.SubagentResult{
						Result: &agentv1.SubagentResult_Success{
							Success: &agentv1.SubagentSuccess{FinalMessage: stringPtr("synthetic result " + spec.runID)},
						},
					},
				},
			},
		}
	}

	onlineIntents := make([]InboundIntent, 0, longSessionOnlineRunCount)
	for _, spec := range specs[:longSessionOnlineRunCount] {
		onlineIntents = append(onlineIntents, makeIntent(spec))
	}
	lateIntents := make([]InboundIntent, 0, longSessionLateRunCount)
	for _, spec := range specs[longSessionOnlineRunCount:] {
		lateIntents = append(lateIntents, makeIntent(spec))
	}

	var maxDispatchLatency time.Duration
	verifyBatch := func(label string, outcomes []longSessionDispatchOutcome) {
		t.Helper()
		var batchMax, batchTotal time.Duration
		errorCount := 0
		for _, outcome := range outcomes {
			if outcome.err != nil {
				errorCount++
				if errorCount <= 5 {
					t.Errorf("%s: 结果派发失败: %v", label, outcome.err)
				}
			}
			if outcome.duration > batchMax {
				batchMax = outcome.duration
			}
			batchTotal += outcome.duration
		}
		if errorCount > 5 {
			t.Errorf("%s: 共 %d 个结果派发失败", label, errorCount)
		}
		if batchMax > longSessionMaxDispatchLatency {
			t.Errorf("%s: 最大派发延迟 %s 超过上限 %s", label, batchMax, longSessionMaxDispatchLatency)
		}
		if batchMax > maxDispatchLatency {
			maxDispatchLatency = batchMax
		}
		t.Logf("%s: results=%d max=%s avg=%s total=%s",
			label, len(outcomes), batchMax, batchTotal/time.Duration(len(outcomes)), batchTotal)
	}

	verifyBatch("online_unique", dispatchLongSessionBatch(t, service, conversationID, "online_unique", onlineIntents, longSessionBatchDeadline))

	// 重复结果与迟到结果并发投递：重复项走 late_recovery 快路径，
	// 迟到项走 FindDispatch + durable prepare + 父会话幂等追加。
	mixedIntents := make([]InboundIntent, 0, len(onlineIntents)/longSessionDuplicateEvery+len(lateIntents))
	for i := 0; i < len(onlineIntents); i += longSessionDuplicateEvery {
		mixedIntents = append(mixedIntents, onlineIntents[i])
	}
	mixedIntents = append(mixedIntents, lateIntents...)
	verifyBatch("online_duplicates_and_late", dispatchLongSessionBatch(t, service, conversationID, "online_duplicates_and_late", mixedIntents, longSessionBatchDeadline))

	lateDuplicateIntents := append([]InboundIntent(nil), lateIntents...)
	verifyBatch("late_duplicates", dispatchLongSessionBatch(t, service, conversationID, "late_duplicates", lateDuplicateIntents, longSessionBatchDeadline))

	// ── 落盘一致性：每个结果恰好一个 tool_result，无丢失、无重复 ──────────────
	conversation, err = store.LoadConversation(conversationID)
	if err != nil || conversation == nil {
		t.Fatalf("重新加载父会话: conversation=%v err=%v", conversation, err)
	}
	toolResultCounts := make(map[string]int, len(specs))
	for _, entry := range conversation.Entries {
		if entry.Kind == "tool_result" {
			toolResultCounts[entry.ToolCallID]++
		}
	}
	if len(toolResultCounts) != len(specs) {
		t.Errorf("唯一 tool_result 数=%d，期望 %d", len(toolResultCounts), len(specs))
	}
	missing := 0
	for _, spec := range specs {
		count := toolResultCounts[spec.toolCallID]
		if count != 1 {
			missing++
			if missing <= 10 {
				t.Errorf("结果 %s: tool_result 计数=%d，期望恰好 1", spec.runID, count)
			}
		}
	}
	if missing > 10 {
		t.Errorf("共 %d 个结果的 tool_result 计数不为 1", missing)
	}

	// ── 运行状态：所有 run 进入终态且 result.json 完整 ────────────────────────
	for _, spec := range specs {
		record, err := service.subagentRuns.LoadRun(spec.runID)
		if err != nil || record == nil {
			t.Errorf("run %s 状态不可读: record=%v err=%v", spec.runID, record, err)
			continue
		}
		if !isTerminalRunStatus(record.Status) {
			t.Errorf("run %s 未进入终态: %s", spec.runID, record.Status)
		}
		envelope, err := service.subagentRuns.LoadResult(spec.runID)
		if err != nil || envelope == nil {
			t.Errorf("run %s result.json 缺失: envelope=%v err=%v", spec.runID, envelope, err)
		}
	}

	// ── 诊断可用性：长会话负载下三类事件仍带安全、可解释字段 ─────────────────
	bidiAllowed := map[string]struct{}{"stage": {}, "result": {}, "command_kind": {}, "append_seqno": {}}
	actorAllowed := map[string]struct{}{"stage": {}, "result": {}, "command_kind": {}}
	storeAllowed := map[string]struct{}{"stage": {}, "result": {}, "store_category": {}, "written_bytes": {}}
	pendingAllowed := map[string]struct{}{"stage": {}, "result": {}, "message_class": {}, "kind": {}, "phase": {}, "disposition": {}}
	verifyFields := func(name string, event observability.Event, allowed map[string]struct{}) {
		for key := range event.Fields {
			if _, ok := allowed[key]; !ok {
				t.Errorf("%s 事件包含非白名单字段 %q", name, key)
			}
		}
	}

	actorWaitExecResults := 0
	for _, event := range capture.eventNamed(bidiStageEventName) {
		verifyFields(bidiStageEventName, event, bidiAllowed)
		if event.Fields["stage"] == "actor_wait" && event.Fields["command_kind"] == "exec_result" {
			actorWaitExecResults++
		}
	}
	if actorWaitExecResults < longSessionOnlineRunCount {
		t.Errorf("%s 中 exec_result 的 actor_wait 事件=%d，期望至少 %d", bidiStageEventName, actorWaitExecResults, longSessionOnlineRunCount)
	}

	actorExecCommands := 0
	for _, event := range capture.eventNamed(actorCommandEventName) {
		verifyFields(actorCommandEventName, event, actorAllowed)
		if event.Fields["command_kind"] == "exec_result" {
			actorExecCommands++
		}
	}
	if actorExecCommands < longSessionOnlineRunCount {
		t.Errorf("%s 中 exec_result 命令=%d，期望至少 %d", actorCommandEventName, actorExecCommands, longSessionOnlineRunCount)
	}

	contextWrites := 0
	for _, event := range capture.eventNamed(sessionStoreEventName) {
		verifyFields(sessionStoreEventName, event, storeAllowed)
		if event.Fields["store_category"] != "conversation_context" {
			continue
		}
		if written, ok := event.Fields["written_bytes"].(int64); ok && written > 0 {
			contextWrites++
		}
	}
	if contextWrites < longSessionOnlineRunCount {
		t.Errorf("%s 中 conversation_context 写入=%d，期望至少 %d", sessionStoreEventName, contextWrites, longSessionOnlineRunCount)
	}

	lateRecovered := 0
	for _, event := range capture.eventNamed(pendingExecEventName) {
		verifyFields(pendingExecEventName, event, pendingAllowed)
		if event.Fields["disposition"] == "late_recovered" {
			lateRecovered++
		}
	}
	// 只有在线流的重复结果会进入 handleExecResult 的 late_recovery 分支；
	// 无活跃 stream 的迟到结果在 dispatch 阶段已被 late_recovery 接管。
	expectedLateRecovered := longSessionOnlineRunCount / longSessionDuplicateEvery
	if lateRecovered < expectedLateRecovered {
		t.Errorf("%s 中 late_recovered=%d，期望至少 %d", pendingExecEventName, lateRecovered, expectedLateRecovered)
	}

	t.Logf("long_session_summary: seeds=%d online_runs=%d late_runs=%d unique_results=%d dispatches=%d max_dispatch=%s tool_results=%d context_writes=%d late_recovered=%d",
		longSessionSeedEntryCount, longSessionOnlineRunCount, longSessionLateRunCount, len(specs),
		len(onlineIntents)+len(mixedIntents)+len(lateDuplicateIntents), maxDispatchLatency,
		len(toolResultCounts), contextWrites, lateRecovered)

	if entries := len(conversation.Entries); entries < longSessionSeedEntryCount+len(specs) {
		t.Errorf("父会话条目数=%d，低于种子+结果的理论下限 %d", entries, longSessionSeedEntryCount+len(specs))
	}
	if conversation.Entries[0].Kind != "metadata" {
		t.Errorf("种子条目被破坏: first kind=%q", conversation.Entries[0].Kind)
	}
}
