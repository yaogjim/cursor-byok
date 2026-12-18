package forwarder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/gen/agentv1"
	runtimecore "cursor/internal/backend/agent/core"
	modeladapter "cursor/internal/backend/agent/model"

	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
)

// 本文件覆盖 WP-08 FIX-04：旧 AwaitShell 在流锁外读完终端文件后必须沿用初始
// stream/source，在同一 stream.mu 临界区内复核后才允许写入缓存、ExitCode、输出偏移
// 与 UpdatedAt；失效立即返回 errStreamSourceSuperseded，不重捕获新代、不按普通结果继续。
//
// 全部通过真实 BidiAppend → actor → provider 工具事件 → AwaitShell 接线，并用阶段 gate
// 确定性地停在锁外文件读取之后。仅使用临时 HOME/USERPROFILE/history、临时终端目录与本地 provider 替身。
// 同代读取/超时/终态作为正对照，证明修复未破坏合法 AwaitShell 行为。

const (
	r17AwaitShellFixShellID = "42"
)

type r17AwaitShellFixFixture struct {
	harness          *r17Harness
	requestID        string
	conversationID   string
	callID           string
	toolReturned     chan struct{}
	providerReturned chan struct{}
	gate             *r17Gate
	stream           *ActiveStream
}

// r17AwaitShellFixRunPayload 生成带 terminals_folder 的真实 run 载荷，
// 让生产 handler 从 RequestContext.Env.TerminalsFolder 填充流字段。
func r17AwaitShellFixRunPayload(t *testing.T, conversationID string, runID string, messageID string, text string, terminalsFolder string) []byte {
	t.Helper()
	payload, err := proto.Marshal(&agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_RunRequest{
		RunRequest: &agentv1.AgentRunRequest{
			ConversationId: stringPtr(conversationID),
			RunId:          stringPtr(runID),
			RequestedModel: &agentv1.RequestedModel{ModelId: "append-idempotent-model"},
			Action: &agentv1.ConversationAction{Action: &agentv1.ConversationAction_UserMessageAction{
				UserMessageAction: &agentv1.UserMessageAction{
					UserMessage: &agentv1.UserMessage{Text: text, MessageId: messageID},
					RequestContext: &agentv1.RequestContext{
						Env: &agentv1.RequestContextEnv{TerminalsFolder: terminalsFolder},
					},
				},
			}},
		},
	}})
	if err != nil {
		t.Fatalf("marshal await shell run payload: %v", err)
	}
	return payload
}

// r17AwaitShellFixWriteTerminalFile 写入 parser 约定的终端文件格式，返回 output 的期望值
// （parser 会去掉结尾换行，这里 output 约定不含尾随换行）。
func r17AwaitShellFixWriteTerminalFile(t *testing.T, folder string, shellID string, command string, cwd string, pid int, startedAt time.Time, endedAt time.Time, output string, exitCode int) {
	t.Helper()
	content := fmt.Sprintf("---\ncommand: %q\ncwd: %q\npid: %d\nstarted_at: %s\n---\n%s\n---\nexit_code: %d\nended_at: %s\n---\n",
		command, cwd, pid, startedAt.UTC().Format(time.RFC3339Nano), output, exitCode, endedAt.UTC().Format(time.RFC3339Nano))
	path := filepath.Join(folder, shellID+".txt")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", path, err)
	}
}

func r17AwaitShellFixResetNewRoundShells(stream *ActiveStream, updatedAt time.Time, states ...BackgroundShellState) {
	stream.mu.Lock()
	stream.BackgroundShells = make(map[string]*BackgroundShellState)
	stream.BackgroundShellsByMessageID = make(map[uint32]string)
	stream.BackgroundShellsByExecID = make(map[string]string)
	stream.UpdatedAt = updatedAt
	stream.mu.Unlock()
	for _, state := range states {
		r17SeedBackgroundShellRecord(stream, state)
	}
	if len(states) > 0 {
		stream.mu.Lock()
		stream.UpdatedAt = updatedAt
		stream.mu.Unlock()
	}
}

func r17AwaitShellFixBacklogSnapshot(stream *ActiveStream) (int, string) {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	parts := make([]string, 0, len(stream.Backlog))
	for _, event := range stream.Backlog {
		if event.Message != nil {
			parts = append(parts, prototext.Format(event.Message))
			continue
		}
		parts = append(parts, fmt.Sprintf("end=%v code=%s msg=%s", event.End, event.TerminalErrorCode, event.TerminalErrorMessage))
	}
	return len(stream.Backlog), strings.Join(parts, "\n---\n")
}

func r17AwaitShellFixHistorySnapshot(t *testing.T, harness *r17Harness, conversationID string) string {
	t.Helper()
	conversation, err := harness.reopenStore().LoadConversation(conversationID)
	if err != nil {
		t.Fatalf("reopen LoadConversation(%q) error = %v", conversationID, err)
	}
	if conversation == nil {
		return "null"
	}
	data, err := json.Marshal(conversation.Entries)
	if err != nil {
		t.Fatalf("marshal conversation entries: %v", err)
	}
	return string(data)
}

func r17AwaitShellFixStoreContains(harness *r17Harness, conversationID string, needle string) bool {
	conversation, err := harness.reopenStore().LoadConversation(conversationID)
	if err != nil || conversation == nil {
		return false
	}
	for _, entry := range conversation.Entries {
		if strings.Contains(string(entry.Payload), needle) {
			return true
		}
	}
	return false
}

func r17AwaitShellFixToolResults(t *testing.T, harness *r17Harness, conversationID string, callID string) []awaitShellResult {
	t.Helper()
	conversation, err := harness.reopenStore().LoadConversation(conversationID)
	if err != nil || conversation == nil {
		t.Fatalf("reopen LoadConversation(%q) = %v, %v", conversationID, conversation, err)
	}
	results := make([]awaitShellResult, 0, 1)
	for _, entry := range conversation.Entries {
		if strings.TrimSpace(entry.Kind) != "tool_result" {
			continue
		}
		var payload toolResultEntryPayload
		if err := json.Unmarshal(entry.Payload, &payload); err != nil {
			t.Fatalf("decode tool_result entry: %v", err)
		}
		if strings.TrimSpace(payload.ToolCallID) != callID || strings.TrimSpace(payload.ToolName) != "AwaitShell" {
			continue
		}
		var result awaitShellResult
		if err := json.Unmarshal([]byte(payload.ResultText), &result); err != nil {
			t.Fatalf("decode AwaitShell result_text %q: %v", payload.ResultText, err)
		}
		results = append(results, result)
	}
	return results
}

// r17AwaitShellFixStartRun 启动真实 run → provider → AwaitShell 工具事件，
// 并确定性暂停在句柄锁外读完终端文件之后。finishFirstPass=false 时第一轮 provider
// 只发工具事件、不发 TurnFinished，避免旧代额外事件干扰换代断言。
func r17AwaitShellFixStartRun(t *testing.T, name string, argsJSON []byte, finishFirstPass bool, prepareTerminal func(folder string)) *r17AwaitShellFixFixture {
	t.Helper()
	harness := newR17Harness(t)
	requestID := "req-r17-await-" + name
	conversationID := "conv-r17-await-" + name
	callID := "call-await-" + name
	// 先注册取消清理，再安装 gate（r17StageGate 后注册其 open 清理，按 LIFO 先放行 gate 再取消）。
	t.Cleanup(func() { _ = harness.service.broker.Cancel(requestID, "r17 await shell test cleanup") })
	terminalsFolder := t.TempDir()
	if prepareTerminal != nil {
		prepareTerminal(terminalsFolder)
	}
	toolReturned := make(chan struct{})
	providerReturned := make(chan struct{})
	var toolOnce sync.Once
	var providerOnce sync.Once
	harness.setHandler(func(call int, ctx context.Context, req modeladapter.StreamRequest, sink func(modeladapter.ModelEvent) error) error {
		if call != 1 {
			return r17SuccessReply("await-shell-followup")(call, ctx, req, sink)
		}
		defer providerOnce.Do(func() { close(providerReturned) })
		err := sink(modeladapter.ModelEvent{
			Kind: modeladapter.ModelEventKindToolLikeCompleted,
			ToolInvocation: &runtimecore.ToolInvocation{
				CallID:   callID,
				ToolName: "AwaitShell",
				ArgsJSON: argsJSON,
			},
		})
		toolOnce.Do(func() { close(toolReturned) })
		if err != nil {
			return err
		}
		if !finishFirstPass {
			return nil
		}
		return sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, FinishReason: "stop", UsagePresent: true})
	})
	gate := r17StageGate(t, harness, commandStageAwaitShellTerminalFileRead)
	payload := r17AwaitShellFixRunPayload(t, conversationID, "run-"+requestID+"-1", "msg-"+requestID+"-1", "await shell question", terminalsFolder)
	if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
		t.Fatalf("first BidiAppend() error = %v", err)
	}
	gate.waitEntered(t, "AwaitShell did not reach post-terminal-file-read stage")
	if hits := gate.hits.Load(); hits != 1 {
		t.Fatalf("AwaitShell terminal-file stage hits = %d, want 1", hits)
	}
	return &r17AwaitShellFixFixture{
		harness:          harness,
		requestID:        requestID,
		conversationID:   conversationID,
		callID:           callID,
		toolReturned:     toolReturned,
		providerReturned: providerReturned,
		gate:             gate,
		stream:           r17Stream(t, harness, requestID),
	}
}

func r17AwaitShellFixWaitStaleReleased(t *testing.T, fixture *r17AwaitShellFixFixture) {
	t.Helper()
	fixture.gate.open()
	waitSignal(t, fixture.toolReturned, 5*time.Second, "stale AwaitShell tool event did not return after release")
	waitSignal(t, fixture.providerReturned, 5*time.Second, "stale provider did not return after release")
}

func r17AwaitShellFixReleaseControl(t *testing.T, fixture *r17AwaitShellFixFixture) {
	t.Helper()
	fixture.gate.open()
	waitSignal(t, fixture.toolReturned, 5*time.Second, "AwaitShell tool event did not return after release")
	r17WaitTerminalWithOrderedBlobAcks(t, fixture.harness, fixture.requestID)
	waitSignal(t, fixture.providerReturned, 5*time.Second, "provider did not return after release")
}

func r17AwaitShellFixInt32Ptr(value int32) *int32 {
	return &value
}

func r17AwaitShellFixUint32Ptr(value uint32) *uint32 {
	return &value
}

// TestR17ReviewAwaitShellStaleGenerationAfterTerminalFileReadHasNoImpact
// 覆盖真实工具接线与确定性 gate：旧 AwaitShell 锁外读完终端文件后，同一流已换代并有新一轮状态。
// 修复前旧 handler 会重新创建/改写 BackgroundShells、ExitCode、输出偏移、时间与 stream.UpdatedAt；
// 修复后旧来源必须立即停止，对新轮缓存/offset/事件/历史零影响。
func TestR17ReviewAwaitShellStaleGenerationAfterTerminalFileReadHasNoImpact(t *testing.T) {
	stdoutMarker := "AWAIT_SHELL_STALE_OUTPUT_MARKER"
	argsJSON := []byte(`{"shell_id":"42","block_until_ms":0}`)
	fixedUpdated := time.Date(2020, 5, 6, 7, 8, 9, 0, time.UTC)
	newCreated := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	newActivity := time.Date(2030, 1, 2, 3, 4, 6, 0, time.UTC)
	oldStarted := time.Date(2021, 2, 3, 4, 5, 6, 0, time.UTC)
	oldEnded := oldStarted.Add(2 * time.Second)
	oldOutput := stdoutMarker + "\nSECOND_LINE"

	cases := []struct {
		name   string
		states func() []BackgroundShellState
	}{
		{
			name: "new_round_cache_absent",
			states: func() []BackgroundShellState {
				return nil
			},
		},
		{
			name: "new_round_state_with_output_buffers",
			states: func() []BackgroundShellState {
				return []BackgroundShellState{{
					ShellID:            r17AwaitShellFixShellID,
					Command:            "new-round-command",
					WorkingDirectory:   "/new/round/cwd",
					PID:                r17AwaitShellFixUint32Ptr(9001),
					OriginalToolCallID: "new-round-tool-call",
					OriginalExecID:     "new-round-exec",
					OriginalMessageID:  9101,
					ModelCallID:        "new-round-model-call",
					ArgsJSON:           []byte(`{"command":"new-round-command"}`),
					Status:             backgroundShellStatusRunning,
					StdoutBuffer:       "NEW_ROUND_STDOUT\n",
					StderrBuffer:       "NEW_ROUND_STDERR\n",
					AwaitStdoutOffset:  5,
					AwaitStderrOffset:  4,
					CreatedAt:          newCreated,
					LastActivityAt:     newActivity,
				}}
			},
		},
		{
			name: "new_round_state_with_empty_buffers",
			states: func() []BackgroundShellState {
				return []BackgroundShellState{{
					ShellID:            r17AwaitShellFixShellID,
					Command:            "new-round-empty-buffer-command",
					WorkingDirectory:   "/new/round/empty-buffer",
					PID:                r17AwaitShellFixUint32Ptr(9002),
					OriginalToolCallID: "new-round-empty-tool-call",
					OriginalExecID:     "new-round-empty-exec",
					OriginalMessageID:  9102,
					ModelCallID:        "new-round-empty-model-call",
					ArgsJSON:           []byte(`{"command":"new-round-empty-buffer-command"}`),
					Status:             backgroundShellStatusBackgrounded,
					CreatedAt:          newCreated,
					LastActivityAt:     newActivity,
				}}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := r17AwaitShellFixStartRun(t, "stale-"+tc.name, argsJSON, false, func(folder string) {
				r17AwaitShellFixWriteTerminalFile(t, folder, r17AwaitShellFixShellID,
					"stale-old-command", "/stale/old/cwd", 4242, oldStarted, oldEnded, oldOutput, 7)
			})
			baseGeneration := currentStreamGeneration(fixture.stream)
			newGeneration := r17ForceNewGeneration(t, fixture.harness, fixture.stream, fixture.conversationID)
			if newGeneration <= baseGeneration {
				t.Fatalf("generation after OpenStream = %d, want > %d", newGeneration, baseGeneration)
			}
			r17AwaitShellFixResetNewRoundShells(fixture.stream, fixedUpdated, tc.states()...)

			beforeShells := r17SnapshotShellIdentity(fixture.stream)
			beforeBacklogLen, beforeBacklog := r17AwaitShellFixBacklogSnapshot(fixture.stream)
			beforeHistory := r17AwaitShellFixHistorySnapshot(t, fixture.harness, fixture.conversationID)

			r17AwaitShellFixWaitStaleReleased(t, fixture)

			r17AssertShellIdentityUnchanged(t, "stale AwaitShell after generation switch", beforeShells, r17SnapshotShellIdentity(fixture.stream))
			afterBacklogLen, afterBacklog := r17AwaitShellFixBacklogSnapshot(fixture.stream)
			if afterBacklogLen != beforeBacklogLen || afterBacklog != beforeBacklog {
				t.Fatalf("stale AwaitShell mutated new-generation backlog:\nbefore_len=%d after_len=%d\nbefore=%s\nafter=%s",
					beforeBacklogLen, afterBacklogLen, beforeBacklog, afterBacklog)
			}
			afterHistory := r17AwaitShellFixHistorySnapshot(t, fixture.harness, fixture.conversationID)
			if afterHistory != beforeHistory {
				t.Fatalf("stale AwaitShell mutated durable history:\nbefore=%s\nafter=%s", beforeHistory, afterHistory)
			}
			if r17AwaitShellFixStoreContains(fixture.harness, fixture.conversationID, stdoutMarker) {
				t.Fatalf("stale terminal output marker %q leaked into durable history", stdoutMarker)
			}
			if strings.Contains(afterBacklog, stdoutMarker) {
				t.Fatalf("stale terminal output marker %q leaked into backlog", stdoutMarker)
			}
		})
	}
}

// TestR17ReviewAwaitShellHandlerStaleSourceReturnsSupersededWithoutMutation
// 直接校验同一 handler 的错误契约：旧 source 不得返回普通结果继续，也不得改写新代状态。
func TestR17ReviewAwaitShellHandlerStaleSourceReturnsSupersededWithoutMutation(t *testing.T) {
	harness := newR17Harness(t)
	requestID := "req-r17-await-stale-direct"
	conversationID := "conv-r17-await-stale-direct"
	stream, err := harness.service.broker.OpenStream(
		requestID, conversationID, 1, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "first turn",
	)
	if err != nil || stream == nil {
		t.Fatalf("OpenStream() error = %v stream=%v", err, stream)
	}
	terminalsFolder := t.TempDir()
	oldStarted := time.Date(2021, 2, 3, 4, 5, 6, 0, time.UTC)
	oldEnded := oldStarted.Add(2 * time.Second)
	r17AwaitShellFixWriteTerminalFile(t, terminalsFolder, r17AwaitShellFixShellID,
		"stale-direct-command", "/stale/direct", 5151, oldStarted, oldEnded, "AWAIT_SHELL_DIRECT_STALE_OUTPUT", 7)
	stream.mu.Lock()
	stream.TerminalsFolder = terminalsFolder
	stream.mu.Unlock()
	oldSource := boundStreamSource(currentStreamGeneration(stream))
	r17ForceNewGeneration(t, harness, stream, conversationID)
	fixedUpdated := time.Date(2020, 5, 6, 7, 8, 9, 0, time.UTC)
	r17AwaitShellFixResetNewRoundShells(stream, fixedUpdated, BackgroundShellState{
		ShellID:            r17AwaitShellFixShellID,
		Command:            "new-round-direct-command",
		WorkingDirectory:   "/new/round/direct",
		PID:                r17AwaitShellFixUint32Ptr(6161),
		OriginalToolCallID: "new-round-direct-call",
		OriginalExecID:     "new-round-direct-exec",
		OriginalMessageID:  9201,
		ModelCallID:        "new-round-direct-model-call",
		ArgsJSON:           []byte(`{"command":"new-round-direct-command"}`),
		Status:             backgroundShellStatusRunning,
		StdoutBuffer:       "NEW_ROUND_DIRECT_STDOUT\n",
		StderrBuffer:       "NEW_ROUND_DIRECT_STDERR\n",
		AwaitStdoutOffset:  3,
		AwaitStderrOffset:  2,
		CreatedAt:          time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC),
		LastActivityAt:     time.Date(2030, 1, 2, 3, 4, 6, 0, time.UTC),
	})
	before := r17SnapshotShellIdentity(stream)

	err = harness.service.handleAwaitShellToolInvocationAtSource(stream, oldSource, runtimecore.ToolInvocation{
		CallID:   "call-await-stale-direct",
		ToolName: "AwaitShell",
		ArgsJSON: []byte(`{"shell_id":"42","block_until_ms":0}`),
	})
	if !errors.Is(err, errStreamSourceSuperseded) {
		t.Fatalf("stale AwaitShell handler error = %v, want errStreamSourceSuperseded", err)
	}
	r17AssertShellIdentityUnchanged(t, "stale AwaitShell handler", before, r17SnapshotShellIdentity(stream))
}

// TestR17ReviewAwaitShellSameGenerationControls 保留同代正对照：
// 终端文件读取刷新、运行中超时结果、既有终态结果都必须继续写入合法缓存/offset/历史。
func TestR17ReviewAwaitShellSameGenerationControls(t *testing.T) {
	t.Run("same_generation_terminal_file_read", func(t *testing.T) {
		startedAt := time.Date(2022, 3, 4, 5, 6, 7, 0, time.UTC)
		endedAt := startedAt.Add(2 * time.Second)
		oldCreated := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
		expectedOutput := "SAME_GEN_READ_OUTPUT_LINE1\nSAME_GEN_READ_OUTPUT_LINE2"
		fixture := r17AwaitShellFixStartRun(t, "control-read", []byte(`{"shell_id":"42","block_until_ms":0}`), true, func(folder string) {
			r17AwaitShellFixWriteTerminalFile(t, folder, r17AwaitShellFixShellID,
				"terminal-read-command", "/terminal/read/cwd", 4242, startedAt, endedAt, expectedOutput, 7)
		})
		r17SeedBackgroundShellRecord(fixture.stream, BackgroundShellState{
			ShellID:            r17AwaitShellFixShellID,
			OriginalToolCallID: "read-background-call",
			OriginalExecID:     "read-background-exec",
			OriginalMessageID:  9301,
			ModelCallID:        "read-model-call",
			ArgsJSON:           []byte(`{"command":"background-read"}`),
			Status:             backgroundShellStatusBackgrounded,
			CreatedAt:          oldCreated,
		})

		r17AwaitShellFixReleaseControl(t, fixture)

		results := r17AwaitShellFixToolResults(t, fixture.harness, fixture.conversationID, fixture.callID)
		if len(results) != 1 {
			t.Fatalf("AwaitShell tool_result count = %d, want 1", len(results))
		}
		result := results[0]
		if result.Status != backgroundShellStatusCompleted || result.TimedOut {
			t.Fatalf("AwaitShell result status=%q timed_out=%v, want completed/false", result.Status, result.TimedOut)
		}
		if result.ExitCode == nil || *result.ExitCode != 7 {
			t.Fatalf("AwaitShell result exit_code = %v, want 7", result.ExitCode)
		}
		if result.Stdout != expectedOutput || result.StdoutOffset != len(expectedOutput) {
			t.Fatalf("AwaitShell result stdout=%q offset=%d, want %q/%d", result.Stdout, result.StdoutOffset, expectedOutput, len(expectedOutput))
		}
		r17AssertBackgroundShellState(t, fixture.stream, r17AwaitShellFixShellID, func(state BackgroundShellState) {
			if state.Command != "terminal-read-command" || state.WorkingDirectory != "/terminal/read/cwd" {
				t.Fatalf("refreshed shell command/cwd = %q/%q", state.Command, state.WorkingDirectory)
			}
			if state.PID == nil || *state.PID != 4242 {
				t.Fatalf("refreshed shell pid = %v, want 4242", state.PID)
			}
			if state.Status != backgroundShellStatusCompleted {
				t.Fatalf("refreshed shell status = %q, want %q", state.Status, backgroundShellStatusCompleted)
			}
			if state.ExitCode == nil || *state.ExitCode != 7 {
				t.Fatalf("refreshed shell exit_code = %v, want 7", state.ExitCode)
			}
			if state.StdoutBuffer != expectedOutput || state.AwaitStdoutOffset != len(expectedOutput) {
				t.Fatalf("refreshed shell stdout=%q offset=%d, want %q/%d", state.StdoutBuffer, state.AwaitStdoutOffset, expectedOutput, len(expectedOutput))
			}
			if !state.CreatedAt.Equal(oldCreated) {
				t.Fatalf("refreshed shell created_at = %v, want preserved %v", state.CreatedAt, oldCreated)
			}
			if !state.CompletedAt.Equal(endedAt) {
				t.Fatalf("refreshed shell completed_at = %v, want %v", state.CompletedAt, endedAt)
			}
		})
	})

	t.Run("same_generation_timeout", func(t *testing.T) {
		createdAt := time.Date(2022, 4, 5, 6, 7, 8, 0, time.UTC)
		activityAt := createdAt.Add(time.Second)
		stdout := "SAME_GEN_TIMEOUT_BUFFER"
		stderr := "timeout-stderr\n"
		fixture := r17AwaitShellFixStartRun(t, "control-timeout", []byte(`{"shell_id":"42","block_until_ms":250}`), true, nil)
		r17SeedBackgroundShellRecord(fixture.stream, BackgroundShellState{
			ShellID:            r17AwaitShellFixShellID,
			Command:            "timeout-command",
			WorkingDirectory:   "/timeout/cwd",
			PID:                r17AwaitShellFixUint32Ptr(4243),
			OriginalToolCallID: "timeout-call",
			OriginalExecID:     "timeout-exec",
			OriginalMessageID:  9302,
			ModelCallID:        "timeout-model-call",
			ArgsJSON:           []byte(`{"command":"timeout-command"}`),
			Status:             backgroundShellStatusRunning,
			StdoutBuffer:       stdout,
			StderrBuffer:       stderr,
			CreatedAt:          createdAt,
			LastActivityAt:     activityAt,
		})

		r17AwaitShellFixReleaseControl(t, fixture)

		results := r17AwaitShellFixToolResults(t, fixture.harness, fixture.conversationID, fixture.callID)
		if len(results) != 1 {
			t.Fatalf("AwaitShell tool_result count = %d, want 1", len(results))
		}
		result := results[0]
		if result.Status != backgroundShellStatusRunning || !result.TimedOut {
			t.Fatalf("AwaitShell result status=%q timed_out=%v, want running/true", result.Status, result.TimedOut)
		}
		if result.Stdout != stdout || result.Stderr != stderr {
			t.Fatalf("AwaitShell result stdout=%q stderr=%q, want %q/%q", result.Stdout, result.Stderr, stdout, stderr)
		}
		if result.StdoutOffset != len(stdout) || result.StderrOffset != len(stderr) {
			t.Fatalf("AwaitShell result offsets = %d/%d, want %d/%d", result.StdoutOffset, result.StderrOffset, len(stdout), len(stderr))
		}
		if result.ExitCode != nil {
			t.Fatalf("AwaitShell timeout exit_code = %v, want nil", *result.ExitCode)
		}
		r17AssertBackgroundShellState(t, fixture.stream, r17AwaitShellFixShellID, func(state BackgroundShellState) {
			if state.Status != backgroundShellStatusRunning || state.ExitCode != nil || !state.CompletedAt.IsZero() {
				t.Fatalf("timeout mutated terminal fields: status=%q exit=%v completed=%v", state.Status, state.ExitCode, state.CompletedAt)
			}
			if state.AwaitStdoutOffset != len(stdout) || state.AwaitStderrOffset != len(stderr) {
				t.Fatalf("timeout offsets = %d/%d, want %d/%d", state.AwaitStdoutOffset, state.AwaitStderrOffset, len(stdout), len(stderr))
			}
			if !state.LastActivityAt.Equal(activityAt) {
				t.Fatalf("timeout last_activity_at = %v, want preserved %v", state.LastActivityAt, activityAt)
			}
		})
	})

	t.Run("same_generation_terminal_status", func(t *testing.T) {
		createdAt := time.Date(2022, 5, 6, 7, 8, 9, 0, time.UTC)
		completedAt := createdAt.Add(time.Second)
		stdout := "SAME_GEN_TERMINAL_BUFFER"
		stderr := "terminal-stderr\n"
		fixture := r17AwaitShellFixStartRun(t, "control-terminal", []byte(`{"shell_id":"42","block_until_ms":250}`), true, nil)
		r17SeedBackgroundShellRecord(fixture.stream, BackgroundShellState{
			ShellID:            r17AwaitShellFixShellID,
			Command:            "terminal-command",
			WorkingDirectory:   "/terminal/cwd",
			PID:                r17AwaitShellFixUint32Ptr(4244),
			OriginalToolCallID: "terminal-call",
			OriginalExecID:     "terminal-exec",
			OriginalMessageID:  9303,
			ModelCallID:        "terminal-model-call",
			ArgsJSON:           []byte(`{"command":"terminal-command"}`),
			Status:             backgroundShellStatusCompleted,
			ExitCode:           r17AwaitShellFixInt32Ptr(0),
			StdoutBuffer:       stdout,
			StderrBuffer:       stderr,
			CreatedAt:          createdAt,
			LastActivityAt:     completedAt,
			CompletedAt:        completedAt,
		})

		r17AwaitShellFixReleaseControl(t, fixture)

		results := r17AwaitShellFixToolResults(t, fixture.harness, fixture.conversationID, fixture.callID)
		if len(results) != 1 {
			t.Fatalf("AwaitShell tool_result count = %d, want 1", len(results))
		}
		result := results[0]
		if result.Status != backgroundShellStatusCompleted || result.TimedOut {
			t.Fatalf("AwaitShell result status=%q timed_out=%v, want completed/false", result.Status, result.TimedOut)
		}
		if result.ExitCode == nil || *result.ExitCode != 0 {
			t.Fatalf("AwaitShell result exit_code = %v, want 0", result.ExitCode)
		}
		if result.Stdout != stdout || result.Stderr != stderr {
			t.Fatalf("AwaitShell result stdout=%q stderr=%q, want %q/%q", result.Stdout, result.Stderr, stdout, stderr)
		}
		if result.StdoutOffset != len(stdout) || result.StderrOffset != len(stderr) {
			t.Fatalf("AwaitShell result offsets = %d/%d, want %d/%d", result.StdoutOffset, result.StderrOffset, len(stdout), len(stderr))
		}
		r17AssertBackgroundShellState(t, fixture.stream, r17AwaitShellFixShellID, func(state BackgroundShellState) {
			if state.Status != backgroundShellStatusCompleted {
				t.Fatalf("terminal status = %q, want %q", state.Status, backgroundShellStatusCompleted)
			}
			if state.ExitCode == nil || *state.ExitCode != 0 {
				t.Fatalf("terminal exit_code = %v, want 0", state.ExitCode)
			}
			if !state.CompletedAt.Equal(completedAt) {
				t.Fatalf("terminal completed_at = %v, want preserved %v", state.CompletedAt, completedAt)
			}
			if state.AwaitStdoutOffset != len(stdout) || state.AwaitStderrOffset != len(stderr) {
				t.Fatalf("terminal offsets = %d/%d, want %d/%d", state.AwaitStdoutOffset, state.AwaitStderrOffset, len(stdout), len(stderr))
			}
		})
	})
}
