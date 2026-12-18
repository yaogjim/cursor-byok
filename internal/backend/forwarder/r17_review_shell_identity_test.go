package forwarder

import (
	"log"
	"reflect"
	"strings"
	"testing"
	"time"

	"cursor/gen/agentv1"
	execbridge "cursor/internal/backend/agent/bridge/exec"
	runtimecore "cursor/internal/backend/agent/core"
)

// 本文件是 WP-04 / FIX-03 的验收测试：后台 shell 的迟到结果必须按 canonical 身份匹配，
// 错误 exec_id 不能借数字编号改写已有后台记录；合法后台生命周期仍须完成。

type r17ShellIdentitySnapshot struct {
	shells    map[string]BackgroundShellState
	byMsg     map[uint32]string
	byExec    map[string]string
	pending   map[string]runtimecore.PendingExec
	recent    map[uint32]time.Time
	recentIDs map[uint32]completedExecIdentity
	updated   time.Time
	gen       uint64
	detached  bool
}

func r17CopyBackgroundShellState(state *BackgroundShellState) BackgroundShellState {
	cloned := *state
	if state.PID != nil {
		pid := *state.PID
		cloned.PID = &pid
	}
	if state.ExitCode != nil {
		exitCode := *state.ExitCode
		cloned.ExitCode = &exitCode
	}
	cloned.ArgsJSON = append([]byte(nil), state.ArgsJSON...)
	return cloned
}

func r17SnapshotShellIdentity(stream *ActiveStream) r17ShellIdentitySnapshot {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	snapshot := r17ShellIdentitySnapshot{
		shells:    make(map[string]BackgroundShellState, len(stream.BackgroundShells)),
		byMsg:     make(map[uint32]string, len(stream.BackgroundShellsByMessageID)),
		byExec:    make(map[string]string, len(stream.BackgroundShellsByExecID)),
		pending:   make(map[string]runtimecore.PendingExec, len(stream.PendingExecs)),
		recent:    make(map[uint32]time.Time, len(stream.RecentCompletedExecs)),
		recentIDs: make(map[uint32]completedExecIdentity, len(stream.RecentCompletedExecIdentities)),
		updated:   stream.UpdatedAt,
		gen:       stream.Generation,
		detached:  stream.Detached,
	}
	for shellID, state := range stream.BackgroundShells {
		if state == nil {
			continue
		}
		snapshot.shells[shellID] = r17CopyBackgroundShellState(state)
	}
	for messageID, shellID := range stream.BackgroundShellsByMessageID {
		snapshot.byMsg[messageID] = shellID
	}
	for execID, shellID := range stream.BackgroundShellsByExecID {
		snapshot.byExec[execID] = shellID
	}
	for key, pending := range stream.PendingExecs {
		cloned := pending
		cloned.ArgsJSON = append([]byte(nil), pending.ArgsJSON...)
		snapshot.pending[key] = cloned
	}
	for messageID, completedAt := range stream.RecentCompletedExecs {
		snapshot.recent[messageID] = completedAt
	}
	for messageID, identity := range stream.RecentCompletedExecIdentities {
		snapshot.recentIDs[messageID] = identity
	}
	return snapshot
}

func r17SeedBackgroundShellRecord(stream *ActiveStream, state BackgroundShellState) {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.BackgroundShells == nil {
		stream.BackgroundShells = make(map[string]*BackgroundShellState)
	}
	if stream.BackgroundShellsByMessageID == nil {
		stream.BackgroundShellsByMessageID = make(map[uint32]string)
	}
	if stream.BackgroundShellsByExecID == nil {
		stream.BackgroundShellsByExecID = make(map[string]string)
	}
	state.ShellID = strings.TrimSpace(state.ShellID)
	if state.Status == "" {
		state.Status = backgroundShellStatusRunning
	}
	if state.CreatedAt.IsZero() {
		state.CreatedAt = time.Now().UTC()
	}
	if state.LastActivityAt.IsZero() {
		state.LastActivityAt = state.CreatedAt
	}
	state.ArgsJSON = append([]byte(nil), state.ArgsJSON...)
	stored := state
	stream.BackgroundShells[state.ShellID] = &stored
	if state.OriginalMessageID != 0 {
		stream.BackgroundShellsByMessageID[state.OriginalMessageID] = state.ShellID
	}
	if strings.TrimSpace(state.OriginalExecID) != "" {
		stream.BackgroundShellsByExecID[strings.TrimSpace(state.OriginalExecID)] = state.ShellID
	}
}

func r17DefaultBackgroundShell(messageID uint32, shellID string, execID string, toolCallID string) BackgroundShellState {
	return BackgroundShellState{
		ShellID:            shellID,
		Command:            "synthetic background command",
		WorkingDirectory:   "/synthetic",
		OriginalToolCallID: toolCallID,
		OriginalExecID:     execID,
		OriginalMessageID:  messageID,
		ModelCallID:        "model-call-shell",
		ArgsJSON:           []byte(`{"command":"synthetic background command"}`),
		Status:             backgroundShellStatusRunning,
		StdoutBuffer:       "before\n",
	}
}

func r17ShellExitMessage(messageID uint32, execID string, code uint32, cwd string) *agentv1.ExecClientMessage {
	return &agentv1.ExecClientMessage{
		Id:     messageID,
		ExecId: execID,
		Message: &agentv1.ExecClientMessage_ShellStream{ShellStream: &agentv1.ShellStream{
			Event: &agentv1.ShellStream_Exit{Exit: &agentv1.ShellStreamExit{Code: code, Cwd: cwd}},
		}},
	}
}

func r17ShellStdoutMessage(messageID uint32, execID string, data string) *agentv1.ExecClientMessage {
	return &agentv1.ExecClientMessage{
		Id:     messageID,
		ExecId: execID,
		Message: &agentv1.ExecClientMessage_ShellStream{ShellStream: &agentv1.ShellStream{
			Event: &agentv1.ShellStream_Stdout{Stdout: &agentv1.ShellStreamStdout{Data: data}},
		}},
	}
}

func r17ShellBackgroundedMessage(messageID uint32, execID string, shellID uint32, command string) *agentv1.ExecClientMessage {
	return &agentv1.ExecClientMessage{
		Id:     messageID,
		ExecId: execID,
		Message: &agentv1.ExecClientMessage_ShellStream{ShellStream: &agentv1.ShellStream{
			Event: &agentv1.ShellStream_Backgrounded{Backgrounded: &agentv1.ShellStreamBackgrounded{
				ShellId:          shellID,
				Command:          command,
				WorkingDirectory: "/synthetic",
			}},
		}},
	}
}

func r17ForceBackgroundShellMessage(messageID uint32, execID string, shellID uint32) *agentv1.ExecClientMessage {
	value := shellID
	return &agentv1.ExecClientMessage{
		Id:     messageID,
		ExecId: execID,
		Message: &agentv1.ExecClientMessage_ForceBackgroundShellResult{
			ForceBackgroundShellResult: &agentv1.ForceBackgroundShellResult{
				Status: agentv1.ForceBackgroundShellStatus_FORCE_BACKGROUND_SHELL_STATUS_ACCEPTED,
				ShellResult: &agentv1.ShellResult{
					Result: &agentv1.ShellResult_Success{Success: &agentv1.ShellSuccess{ShellId: &value}},
				},
			},
		},
	}
}

func r17DispatchExecResult(service *Service, stream *ActiveStream, message *agentv1.ExecClientMessage) error {
	return service.dispatchInboundIntent(InboundIntent{
		Kind:              "exec_result",
		RequestID:         stream.RequestID,
		ConversationID:    stream.ConversationID,
		ExecClientMessage: message,
	})
}

func r17DispatchExecControl(service *Service, stream *ActiveStream, control *agentv1.ExecClientControlMessage) error {
	return service.dispatchInboundIntent(InboundIntent{
		Kind:                     "exec_control",
		RequestID:                stream.RequestID,
		ConversationID:           stream.ConversationID,
		ExecClientControlMessage: control,
	})
}

func r17AssertShellIdentityUnchanged(t *testing.T, label string, want, got r17ShellIdentitySnapshot) {
	t.Helper()
	if reflect.DeepEqual(want, got) {
		return
	}
	for shellID, wantState := range want.shells {
		gotState, ok := got.shells[shellID]
		if !ok {
			t.Fatalf("%s removed BackgroundShells[%s]", label, shellID)
		}
		if !reflect.DeepEqual(wantState, gotState) {
			t.Fatalf("%s mutated BackgroundShells[%s]:\nwant=%+v\ngot =%+v", label, shellID, wantState, gotState)
		}
	}
	for shellID := range got.shells {
		if _, ok := want.shells[shellID]; !ok {
			t.Fatalf("%s created BackgroundShells[%s]", label, shellID)
		}
	}
	if !reflect.DeepEqual(want.byMsg, got.byMsg) {
		t.Fatalf("%s mutated BackgroundShellsByMessageID:\nwant=%+v\ngot =%+v", label, want.byMsg, got.byMsg)
	}
	if !reflect.DeepEqual(want.byExec, got.byExec) {
		t.Fatalf("%s mutated BackgroundShellsByExecID:\nwant=%+v\ngot =%+v", label, want.byExec, got.byExec)
	}
	if !reflect.DeepEqual(want.pending, got.pending) {
		t.Fatalf("%s mutated PendingExecs:\nwant=%+v\ngot =%+v", label, want.pending, got.pending)
	}
	if !reflect.DeepEqual(want.recent, got.recent) {
		t.Fatalf("%s mutated RecentCompletedExecs:\nwant=%+v\ngot =%+v", label, want.recent, got.recent)
	}
	if !reflect.DeepEqual(want.recentIDs, got.recentIDs) {
		t.Fatalf("%s mutated RecentCompletedExecIdentities:\nwant=%+v\ngot =%+v", label, want.recentIDs, got.recentIDs)
	}
	if want.updated != got.updated || want.gen != got.gen || want.detached != got.detached {
		t.Fatalf("%s mutated stream metadata: updated %v->%v gen %d->%d detached %v->%v",
			label, want.updated, got.updated, want.gen, got.gen, want.detached, got.detached)
	}
	t.Fatalf("%s snapshot changed:\nwant=%+v\ngot =%+v", label, want, got)
}

func r17AssertBackgroundShellState(t *testing.T, stream *ActiveStream, shellID string, check func(BackgroundShellState)) {
	t.Helper()
	stream.mu.Lock()
	state := stream.BackgroundShells[shellID]
	var copied BackgroundShellState
	if state != nil {
		copied = r17CopyBackgroundShellState(state)
	}
	stream.mu.Unlock()
	if state == nil {
		t.Fatalf("BackgroundShells[%s] is missing", shellID)
	}
	check(copied)
}

func r17NewShellIdentityStream(t *testing.T, name string) (*r17Harness, *ActiveStream) {
	t.Helper()
	harness := newR17Harness(t)
	stream := newReceiptTestStream(t, harness, name)
	return harness, stream
}

func TestR17ReviewBackgroundShellReceiptIdentity(t *testing.T) {
	t.Run("unknown_exec_id_with_matching_number_exit_has_no_side_effect", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-unknown-exec")
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))
		before := r17SnapshotShellIdentity(stream)

		err := r17DispatchExecResult(harness.service, stream, r17ShellExitMessage(41, "exec-shell-ghost", 9, "/synthetic/ghost"))
		after := r17SnapshotShellIdentity(stream)
		r17AssertShellIdentityUnchanged(t, "unknown exec_id exit", before, after)
		if err == nil || !strings.Contains(err.Error(), "pending exec not found") {
			t.Fatalf("unknown exec_id with matching number error = %v, want pending exec not found", err)
		}
	})

	t.Run("unknown_exec_id_with_matching_number_stdout_has_no_side_effect", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-unknown-exec-stdout")
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))
		before := r17SnapshotShellIdentity(stream)

		err := r17DispatchExecResult(harness.service, stream, r17ShellStdoutMessage(41, "exec-shell-ghost", "ghost output\n"))
		after := r17SnapshotShellIdentity(stream)
		r17AssertShellIdentityUnchanged(t, "unknown exec_id stdout", before, after)
		if err == nil || !strings.Contains(err.Error(), "pending exec not found") {
			t.Fatalf("unknown exec_id with matching number error = %v, want pending exec not found", err)
		}
	})

	t.Run("exact_exec_id_and_number_completes_background_shell", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-exact-both")
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))

		err := r17DispatchExecResult(harness.service, stream, r17ShellExitMessage(41, "exec-shell-own", 0, "/synthetic"))
		if err != nil {
			t.Fatalf("exact exec_id+number exit error = %v", err)
		}
		r17AssertBackgroundShellState(t, stream, "17", func(state BackgroundShellState) {
			if state.Status != backgroundShellStatusCompleted {
				t.Fatalf("status = %q, want completed", state.Status)
			}
			if state.ExitCode == nil || *state.ExitCode != 0 {
				t.Fatalf("ExitCode = %v, want 0", state.ExitCode)
			}
			if state.OriginalExecID != "exec-shell-own" || state.OriginalToolCallID != "call-shell-own" || state.OriginalMessageID != 41 {
				t.Fatalf("canonical identity mutated: %+v", state)
			}
		})
		stream.mu.Lock()
		defer stream.mu.Unlock()
		if len(stream.PendingExecs) != 0 {
			t.Fatalf("background result created pending execs: %+v", stream.PendingExecs)
		}
		if stream.BackgroundShellsByMessageID[41] != "17" || stream.BackgroundShellsByExecID["exec-shell-own"] != "17" {
			t.Fatalf("canonical indexes changed: byMsg=%+v byExec=%+v", stream.BackgroundShellsByMessageID, stream.BackgroundShellsByExecID)
		}
	})

	t.Run("exact_exec_id_only_completes_background_shell", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-exact-id")
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))

		err := r17DispatchExecResult(harness.service, stream, r17ShellStdoutMessage(0, "exec-shell-own", "late output\n"))
		if err != nil {
			t.Fatalf("exec_id-only stdout error = %v", err)
		}
		r17AssertBackgroundShellState(t, stream, "17", func(state BackgroundShellState) {
			if state.Status != backgroundShellStatusRunning {
				t.Fatalf("status = %q, want running", state.Status)
			}
			if state.StdoutBuffer != "before\nlate output\n" {
				t.Fatalf("stdout buffer = %q", state.StdoutBuffer)
			}
			if state.OriginalExecID != "exec-shell-own" || state.OriginalToolCallID != "call-shell-own" || state.OriginalMessageID != 41 {
				t.Fatalf("canonical identity mutated: %+v", state)
			}
		})
	})

	t.Run("exec_id_and_number_conflict_is_rejected_without_side_effect", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-conflict")
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))
		before := r17SnapshotShellIdentity(stream)

		err := r17DispatchExecResult(harness.service, stream, r17ShellExitMessage(99, "exec-shell-own", 7, "/synthetic/other"))
		after := r17SnapshotShellIdentity(stream)
		r17AssertShellIdentityUnchanged(t, "conflicting exec_id and number", before, after)
		if err == nil || !strings.Contains(err.Error(), "identity conflict") {
			t.Fatalf("conflict error = %v, want identity conflict", err)
		}
	})

	t.Run("numeric_only_scans_actual_records_and_uses_canonical_identity", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-numeric-scan")
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(99, "17", "exec-other", "call-other"))
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "18", "exec-shell-own", "call-shell-own"))
		stream.mu.Lock()
		// ByMessageID 索引故意指向错误记录，分类必须扫描 BackgroundShells 实际记录。
		stream.BackgroundShellsByMessageID[41] = "17"
		stream.mu.Unlock()
		beforeOther := r17CopyBackgroundShellState(stream.BackgroundShells["17"])
		beforeOwn := r17CopyBackgroundShellState(stream.BackgroundShells["18"])

		err := r17DispatchExecResult(harness.service, stream, r17ShellStdoutMessage(41, "", "numeric output\n"))
		if err != nil {
			t.Fatalf("numeric-only unique stdout error = %v", err)
		}
		r17AssertBackgroundShellState(t, stream, "17", func(state BackgroundShellState) {
			if !reflect.DeepEqual(beforeOther, state) {
				t.Fatalf("numeric match mutated wrong shell 17:\nwant=%+v\ngot =%+v", beforeOther, state)
			}
		})
		r17AssertBackgroundShellState(t, stream, "18", func(state BackgroundShellState) {
			if !reflect.DeepEqual(beforeOwn.OriginalExecID, state.OriginalExecID) || state.OriginalToolCallID != "call-shell-own" {
				t.Fatalf("numeric match lost canonical identity: %+v", state)
			}
			if state.StdoutBuffer != "before\nnumeric output\n" || state.Status != backgroundShellStatusRunning {
				t.Fatalf("numeric match did not apply to actual shell: %+v", state)
			}
		})
		stream.mu.Lock()
		defer stream.mu.Unlock()
		if stream.BackgroundShellsByMessageID[41] != "18" || stream.BackgroundShellsByExecID["exec-shell-own"] != "18" {
			t.Fatalf("canonical indexes not repaired: byMsg=%+v byExec=%+v", stream.BackgroundShellsByMessageID, stream.BackgroundShellsByExecID)
		}
		if len(stream.PendingExecs) != 0 {
			t.Fatalf("numeric background result created pending execs: %+v", stream.PendingExecs)
		}
	})

	t.Run("numeric_only_duplicate_background_records_is_ambiguous_and_ignored", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-numeric-duplicate")
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-a", "call-shell-a"))
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "18", "exec-shell-b", "call-shell-b"))
		stream.mu.Lock()
		stream.BackgroundShellsByMessageID[41] = "17"
		stream.mu.Unlock()
		before := r17SnapshotShellIdentity(stream)
		var logs strings.Builder
		previous := log.Writer()
		log.SetOutput(&logs)
		defer log.SetOutput(previous)

		err := r17DispatchExecResult(harness.service, stream, r17ShellExitMessage(41, "", 3, "/synthetic/dup"))
		if err != nil {
			t.Fatalf("ambiguous numeric background result error = %v, want ignored", err)
		}
		after := r17SnapshotShellIdentity(stream)
		r17AssertShellIdentityUnchanged(t, "duplicate background numeric", before, after)
		if !strings.Contains(logs.String(), "verdict=ambiguous") {
			t.Fatalf("ambiguous duplicate did not log diagnosable reason: %q", logs.String())
		}
	})

	t.Run("empty_identity_keeps_missing_behavior_without_side_effect", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-empty")
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))
		before := r17SnapshotShellIdentity(stream)

		err := r17DispatchExecResult(harness.service, stream, r17ShellExitMessage(0, "", 2, "/synthetic/empty"))
		after := r17SnapshotShellIdentity(stream)
		r17AssertShellIdentityUnchanged(t, "empty identity", before, after)
		if err == nil || !strings.Contains(err.Error(), "pending exec not found") {
			t.Fatalf("empty identity error = %v, want pending exec not found", err)
		}
	})

	t.Run("recent_completion_of_same_tool_allows_numeric_only_late_result", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-recent-same")
		state := r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own")
		r17SeedBackgroundShellRecord(stream, state)
		pending := runtimecore.PendingExec{
			MessageID:   41,
			ExecID:      "exec-shell-own",
			ExecKind:    "shell",
			ToolCallID:  "call-shell-own",
			ArgsJSON:    append([]byte(nil), state.ArgsJSON...),
			ModelCallID: state.ModelCallID,
		}
		stream.mu.Lock()
		registerPendingExecLocked(stream, pending)
		stream.mu.Unlock()
		if !markExecCompleted(stream, pending) {
			t.Fatal("markExecCompleted() returned false")
		}

		err := r17DispatchExecResult(harness.service, stream, r17ShellExitMessage(41, "", 0, "/synthetic"))
		if err != nil {
			t.Fatalf("numeric-only late exit after real completion error = %v", err)
		}
		r17AssertBackgroundShellState(t, stream, "17", func(got BackgroundShellState) {
			if got.Status != backgroundShellStatusCompleted || got.ExitCode == nil || *got.ExitCode != 0 {
				t.Fatalf("late exit did not complete canonical shell: %+v", got)
			}
		})
	})

	t.Run("recent_completion_of_other_tool_is_ambiguous_without_side_effect", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-recent-other")
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))
		other := runtimecore.PendingExec{
			MessageID:  41,
			ExecID:     "exec-other",
			ExecKind:   "read",
			ToolCallID: "call-other",
			ArgsJSON:   []byte(`{"path":"/synthetic/other"}`),
		}
		stream.mu.Lock()
		registerPendingExecLocked(stream, other)
		stream.mu.Unlock()
		if !markExecCompleted(stream, other) {
			t.Fatal("markExecCompleted(other) returned false")
		}
		before := r17SnapshotShellIdentity(stream)
		var logs strings.Builder
		previous := log.Writer()
		log.SetOutput(&logs)
		defer log.SetOutput(previous)

		err := r17DispatchExecResult(harness.service, stream, r17ShellExitMessage(41, "", 6, "/synthetic/other-exit"))
		if err != nil {
			t.Fatalf("other-tool completion numeric exit error = %v, want ignored", err)
		}
		after := r17SnapshotShellIdentity(stream)
		r17AssertShellIdentityUnchanged(t, "other tool recent completion", before, after)
		if !strings.Contains(logs.String(), "verdict=ambiguous") {
			t.Fatalf("other-tool completion did not classify ambiguous: %q", logs.String())
		}
	})

	t.Run("recent_completion_timestamp_without_identity_is_ambiguous_without_side_effect", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-recent-time-only")
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))
		stream.mu.Lock()
		// 旧夹具只手填时间、不提供真实 pending 写入的身份；只能按 ambiguous 处理，不能当合法证明。
		stream.RecentCompletedExecs[41] = time.Now().UTC()
		stream.mu.Unlock()
		before := r17SnapshotShellIdentity(stream)
		var logs strings.Builder
		previous := log.Writer()
		log.SetOutput(&logs)
		defer log.SetOutput(previous)

		err := r17DispatchExecResult(harness.service, stream, r17ShellExitMessage(41, "", 5, "/synthetic/time-only"))
		if err != nil {
			t.Fatalf("time-only recent completion error = %v, want ignored", err)
		}
		after := r17SnapshotShellIdentity(stream)
		r17AssertShellIdentityUnchanged(t, "time-only recent completion", before, after)
		if !strings.Contains(logs.String(), "verdict=ambiguous") {
			t.Fatalf("time-only recent completion did not classify ambiguous: %q", logs.String())
		}
	})

	t.Run("recent_completion_with_empty_tool_identity_is_ambiguous_without_side_effect", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-recent-empty-tool")
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))
		pending := runtimecore.PendingExec{
			MessageID: 41,
			ExecID:    "exec-shell-own",
			ExecKind:  "shell",
		}
		stream.mu.Lock()
		registerPendingExecLocked(stream, pending)
		stream.mu.Unlock()
		if !markExecCompleted(stream, pending) {
			t.Fatal("markExecCompleted(empty tool id) returned false")
		}
		before := r17SnapshotShellIdentity(stream)
		var logs strings.Builder
		previous := log.Writer()
		log.SetOutput(&logs)
		defer log.SetOutput(previous)

		err := r17DispatchExecResult(harness.service, stream, r17ShellExitMessage(41, "", 5, "/synthetic/empty-tool"))
		if err != nil {
			t.Fatalf("empty-identity completion error = %v, want ignored", err)
		}
		after := r17SnapshotShellIdentity(stream)
		r17AssertShellIdentityUnchanged(t, "empty completion identity", before, after)
		if !strings.Contains(logs.String(), "verdict=ambiguous") {
			t.Fatalf("empty completion identity did not classify ambiguous: %q", logs.String())
		}
	})

	t.Run("numeric_only_with_retired_number_is_ambiguous_without_side_effect", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-retired")
		stream.mu.Lock()
		registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-old", MessageID: 41, ExecKind: "read"})
		stream.mu.Unlock()
		advanceGenerations(t, harness, stream, 3)
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))
		before := r17SnapshotShellIdentity(stream)
		var logs strings.Builder
		previous := log.Writer()
		log.SetOutput(&logs)
		defer log.SetOutput(previous)

		err := r17DispatchExecResult(harness.service, stream, r17ShellExitMessage(41, "", 4, "/synthetic/retired"))
		if err != nil {
			t.Fatalf("retired numeric background result error = %v, want ignored", err)
		}
		after := r17SnapshotShellIdentity(stream)
		r17AssertShellIdentityUnchanged(t, "retired numeric", before, after)
		if !strings.Contains(logs.String(), "verdict=ambiguous") {
			t.Fatalf("retired numeric background result did not classify ambiguous: %q", logs.String())
		}
	})

	t.Run("numeric_only_with_conflicting_current_pending_is_ambiguous", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-current-pending")
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))
		stream.mu.Lock()
		registerPendingExecLocked(stream, runtimecore.PendingExec{
			MessageID:  41,
			ExecID:     "exec-current-other",
			ExecKind:   "shell",
			ToolCallID: "call-current-other",
			ArgsJSON:   []byte(`{"command":"synthetic other"}`),
		})
		stream.mu.Unlock()
		before := r17SnapshotShellIdentity(stream)
		var logs strings.Builder
		previous := log.Writer()
		log.SetOutput(&logs)
		defer log.SetOutput(previous)

		err := r17DispatchExecResult(harness.service, stream, r17ShellExitMessage(41, "", 8, "/synthetic/current-other"))
		if err != nil {
			t.Fatalf("current pending conflict numeric exit error = %v, want ignored", err)
		}
		after := r17SnapshotShellIdentity(stream)
		r17AssertShellIdentityUnchanged(t, "current pending conflict", before, after)
		if !strings.Contains(logs.String(), "verdict=ambiguous") {
			t.Fatalf("current pending conflict did not classify ambiguous: %q", logs.String())
		}
	})

	t.Run("unknown_exec_id_backgrounded_has_no_side_effect", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-unknown-backgrounded")
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))
		before := r17SnapshotShellIdentity(stream)

		err := r17DispatchExecResult(harness.service, stream, r17ShellBackgroundedMessage(41, "exec-shell-ghost", 99, "ghost command"))
		after := r17SnapshotShellIdentity(stream)
		r17AssertShellIdentityUnchanged(t, "unknown exec_id backgrounded", before, after)
		if err == nil || !strings.Contains(err.Error(), "pending exec not found") {
			t.Fatalf("unknown exec_id backgrounded error = %v, want pending exec not found", err)
		}
	})

	t.Run("empty_identity_backgrounded_does_not_create_record", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-empty-backgrounded")
		before := r17SnapshotShellIdentity(stream)

		err := r17DispatchExecResult(harness.service, stream, r17ShellBackgroundedMessage(0, "", 55, "no identity command"))
		after := r17SnapshotShellIdentity(stream)
		r17AssertShellIdentityUnchanged(t, "empty identity backgrounded", before, after)
		if len(after.shells) != 0 || len(after.byMsg) != 0 || len(after.byExec) != 0 {
			t.Fatalf("empty identity backgrounded created background record: shells=%+v byMsg=%+v byExec=%+v", after.shells, after.byMsg, after.byExec)
		}
		if err == nil || !strings.Contains(err.Error(), "pending exec not found") {
			t.Fatalf("empty identity backgrounded error = %v, want pending exec not found", err)
		}
	})

	t.Run("exact_exec_id_matching_background_shell_wins_over_retired_number", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-exact-retired")
		stream.mu.Lock()
		registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-old", MessageID: 41, ExecKind: "read"})
		stream.mu.Unlock()
		advanceGenerations(t, harness, stream, 3)
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))

		err := r17DispatchExecResult(harness.service, stream, r17ShellStdoutMessage(41, "exec-shell-own", "exact retired-number output\n"))
		if err != nil {
			t.Fatalf("exact exec_id stdout with retired number error = %v", err)
		}
		r17AssertBackgroundShellState(t, stream, "17", func(state BackgroundShellState) {
			if state.Status != backgroundShellStatusRunning || !strings.Contains(state.StdoutBuffer, "exact retired-number output\n") {
				t.Fatalf("exact exec_id matching background shell was not applied: %+v", state)
			}
			if state.OriginalExecID != "exec-shell-own" || state.OriginalToolCallID != "call-shell-own" || state.OriginalMessageID != 41 {
				t.Fatalf("exact exec_id mutated canonical identity: %+v", state)
			}
		})
	})

	t.Run("exact_exec_id_matching_background_shell_wins_over_other_tool_recent_completion", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-exact-recent-other")
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))
		other := runtimecore.PendingExec{MessageID: 41, ExecID: "exec-other", ExecKind: "read", ToolCallID: "call-other"}
		stream.mu.Lock()
		registerPendingExecLocked(stream, other)
		stream.mu.Unlock()
		if !markExecCompleted(stream, other) {
			t.Fatal("markExecCompleted(other) returned false")
		}

		err := r17DispatchExecResult(harness.service, stream, r17ShellStdoutMessage(41, "exec-shell-own", "exact recent output\n"))
		if err != nil {
			t.Fatalf("exact exec_id stdout with other recent completion error = %v", err)
		}
		r17AssertBackgroundShellState(t, stream, "17", func(state BackgroundShellState) {
			if !strings.Contains(state.StdoutBuffer, "exact recent output\n") {
				t.Fatalf("exact exec_id matching background shell was not applied: %+v", state)
			}
			if state.OriginalExecID != "exec-shell-own" || state.OriginalToolCallID != "call-shell-own" {
				t.Fatalf("exact exec_id mutated canonical identity: %+v", state)
			}
		})
	})

	t.Run("recent_completion_identity_completed_at_mismatch_is_ambiguous_without_side_effect", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-recent-time-mismatch")
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))
		pending := runtimecore.PendingExec{MessageID: 41, ExecID: "exec-shell-own", ExecKind: "shell", ToolCallID: "call-shell-own"}
		stream.mu.Lock()
		registerPendingExecLocked(stream, pending)
		stream.mu.Unlock()
		if !markExecCompleted(stream, pending) {
			t.Fatal("markExecCompleted() returned false")
		}
		stream.mu.Lock()
		identity := stream.RecentCompletedExecIdentities[41]
		identity.CompletedAt = identity.CompletedAt.Add(-time.Second)
		stream.RecentCompletedExecIdentities[41] = identity
		stream.mu.Unlock()
		before := r17SnapshotShellIdentity(stream)
		var logs strings.Builder
		previous := log.Writer()
		log.SetOutput(&logs)
		defer log.SetOutput(previous)

		err := r17DispatchExecResult(harness.service, stream, r17ShellExitMessage(41, "", 5, "/synthetic/time-mismatch"))
		if err != nil {
			t.Fatalf("completion identity time mismatch error = %v, want ignored", err)
		}
		after := r17SnapshotShellIdentity(stream)
		r17AssertShellIdentityUnchanged(t, "completion identity time mismatch", before, after)
		if !strings.Contains(logs.String(), "verdict=ambiguous") {
			t.Fatalf("completion identity time mismatch did not classify ambiguous: %q", logs.String())
		}
	})

	t.Run("recent_completion_identity_generation_mismatch_is_ambiguous_without_side_effect", func(t *testing.T) {
		harness, stream := r17NewShellIdentityStream(t, "shell-identity-recent-generation-mismatch")
		r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))
		pending := runtimecore.PendingExec{MessageID: 41, ExecID: "exec-shell-own", ExecKind: "shell", ToolCallID: "call-shell-own"}
		stream.mu.Lock()
		registerPendingExecLocked(stream, pending)
		stream.mu.Unlock()
		if !markExecCompleted(stream, pending) {
			t.Fatal("markExecCompleted() returned false")
		}
		stream.mu.Lock()
		identity := stream.RecentCompletedExecIdentities[41]
		identity.Generation = stream.Generation + 1
		stream.RecentCompletedExecIdentities[41] = identity
		stream.mu.Unlock()
		before := r17SnapshotShellIdentity(stream)
		var logs strings.Builder
		previous := log.Writer()
		log.SetOutput(&logs)
		defer log.SetOutput(previous)

		err := r17DispatchExecResult(harness.service, stream, r17ShellExitMessage(41, "", 5, "/synthetic/generation-mismatch"))
		if err != nil {
			t.Fatalf("completion identity generation mismatch error = %v, want ignored", err)
		}
		after := r17SnapshotShellIdentity(stream)
		r17AssertShellIdentityUnchanged(t, "completion identity generation mismatch", before, after)
		if !strings.Contains(logs.String(), "verdict=ambiguous") {
			t.Fatalf("completion identity generation mismatch did not classify ambiguous: %q", logs.String())
		}
	})
}

func TestR17ReviewBackgroundShellLifecycleStillCompletes(t *testing.T) {
	service, stream := testExecutionEvidenceStream(t)
	service.execBridge = execbridge.NewBridge()
	stream.mu.Lock()
	registerPendingExecLocked(stream, runtimecore.PendingExec{
		MessageID:   77,
		ExecID:      "exec-shell-life",
		ExecKind:    "shell",
		ToolCallID:  "call-shell-life",
		ArgsJSON:    []byte(`{"command":"synthetic lifecycle"}`),
		ModelCallID: "model-call-shell-life",
		StreamState: "opened",
	})
	stream.mu.Unlock()

	if err := r17DispatchExecResult(service, stream, r17ShellBackgroundedMessage(77, "exec-shell-life", 42, "synthetic lifecycle")); err != nil {
		t.Fatalf("backgrounded result error = %v", err)
	}
	stream.mu.Lock()
	if _, stillPending := stream.PendingExecs["exec-shell-life"]; stillPending {
		stream.mu.Unlock()
		t.Fatal("foreground shell pending was not removed after backgrounded result")
	}
	if _, completed := stream.RecentCompletedExecs[77]; !completed {
		stream.mu.Unlock()
		t.Fatal("foreground completion evidence missing after backgrounded result")
	}
	state := stream.BackgroundShells["42"]
	if state == nil {
		stream.mu.Unlock()
		t.Fatal("backgrounded shell 42 was not recorded")
	}
	copied := r17CopyBackgroundShellState(state)
	stream.mu.Unlock()
	if copied.Status != backgroundShellStatusBackgrounded {
		t.Fatalf("backgrounded status = %q", copied.Status)
	}
	if copied.OriginalExecID != "exec-shell-life" || copied.OriginalToolCallID != "call-shell-life" || copied.OriginalMessageID != 77 {
		t.Fatalf("backgrounded canonical identity = %+v", copied)
	}

	// 运行中的后台 shell 收到控制消息不得绕过身份分类改写已有记录。
	beforeRunningControl := r17SnapshotShellIdentity(stream)
	for name, control := range map[string]*agentv1.ExecClientControlMessage{
		"stream_close": {Message: &agentv1.ExecClientControlMessage_StreamClose{StreamClose: &agentv1.ExecClientStreamClose{Id: 77}}},
		"heartbeat":    {Message: &agentv1.ExecClientControlMessage_Heartbeat{Heartbeat: &agentv1.ExecClientHeartbeat{Id: 77}}},
		"throw":        {Message: &agentv1.ExecClientControlMessage_Throw{Throw: &agentv1.ExecClientThrow{Id: 77, Error: "synthetic running throw"}}},
	} {
		if err := r17DispatchExecControl(service, stream, control); err != nil {
			t.Fatalf("running %s control error = %v", name, err)
		}
		afterControl := r17SnapshotShellIdentity(stream)
		r17AssertShellIdentityUnchanged(t, "running "+name+" control", beforeRunningControl, afterControl)
	}

	// 前台 pending 已移除后的迟到 Stdout：纯数字兼容路径必须仍能命中 canonical 记录。
	if err := r17DispatchExecResult(service, stream, r17ShellStdoutMessage(77, "", "late lifecycle output\n")); err != nil {
		t.Fatalf("late numeric stdout error = %v", err)
	}
	r17AssertBackgroundShellState(t, stream, "42", func(got BackgroundShellState) {
		if got.Status != backgroundShellStatusRunning {
			t.Fatalf("late stdout status = %q, want running", got.Status)
		}
		if !strings.Contains(got.StdoutBuffer, "late lifecycle output\n") {
			t.Fatalf("late stdout buffer = %q", got.StdoutBuffer)
		}
	})

	if err := r17DispatchExecResult(service, stream, r17ShellExitMessage(77, "exec-shell-life", 0, "/synthetic")); err != nil {
		t.Fatalf("late exit error = %v", err)
	}
	r17AssertBackgroundShellState(t, stream, "42", func(got BackgroundShellState) {
		if got.Status != backgroundShellStatusCompleted {
			t.Fatalf("late exit status = %q, want completed", got.Status)
		}
		if got.ExitCode == nil || *got.ExitCode != 0 {
			t.Fatalf("late exit code = %v, want 0", got.ExitCode)
		}
	})

	beforeControl := r17SnapshotShellIdentity(stream)
	for name, control := range map[string]*agentv1.ExecClientControlMessage{
		"stream_close": {Message: &agentv1.ExecClientControlMessage_StreamClose{StreamClose: &agentv1.ExecClientStreamClose{Id: 77}}},
		"heartbeat":    {Message: &agentv1.ExecClientControlMessage_Heartbeat{Heartbeat: &agentv1.ExecClientHeartbeat{Id: 77}}},
		"throw":        {Message: &agentv1.ExecClientControlMessage_Throw{Throw: &agentv1.ExecClientThrow{Id: 77, Error: "synthetic late throw"}}},
	} {
		if err := r17DispatchExecControl(service, stream, control); err != nil {
			t.Fatalf("late %s control error = %v", name, err)
		}
		afterControl := r17SnapshotShellIdentity(stream)
		r17AssertShellIdentityUnchanged(t, "late "+name+" control", beforeControl, afterControl)
	}
}

func TestR17ReviewBackgroundShellForegroundStillCompletes(t *testing.T) {
	service, stream := testExecutionEvidenceStream(t)
	service.execBridge = execbridge.NewBridge()
	pending := runtimecore.PendingExec{
		MessageID:   73,
		ExecID:      "exec-fg",
		ExecKind:    "shell",
		ToolCallID:  "call-fg",
		ArgsJSON:    []byte(`{"command":"synthetic foreground"}`),
		ModelCallID: "model-call-fg",
		StreamState: "opened",
	}
	stream.mu.Lock()
	registerPendingExecLocked(stream, pending)
	stream.mu.Unlock()

	if err := r17DispatchExecResult(service, stream, r17ShellStdoutMessage(73, "exec-fg", "foreground output\n")); err != nil {
		t.Fatalf("foreground stdout error = %v", err)
	}
	stream.mu.Lock()
	stillPending, ok := stream.PendingExecs["exec-fg"]
	backgroundCount := len(stream.BackgroundShells)
	stream.mu.Unlock()
	if !ok {
		t.Fatal("foreground stdout removed current pending")
	}
	if stillPending.StdoutBuffer != "foreground output\n" {
		t.Fatalf("foreground pending stdout = %q", stillPending.StdoutBuffer)
	}
	if backgroundCount != 0 {
		t.Fatalf("foreground stdout created %d background shell records", backgroundCount)
	}

	if err := r17DispatchExecResult(service, stream, r17ShellExitMessage(73, "exec-fg", 0, "/synthetic")); err != nil {
		t.Fatalf("foreground exit error = %v", err)
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if _, ok := stream.PendingExecs["exec-fg"]; ok {
		t.Fatal("foreground exit did not remove pending")
	}
	completedAt, ok := stream.RecentCompletedExecs[73]
	if !ok {
		t.Fatal("foreground exit did not record recent completion")
	}
	identity, ok := stream.RecentCompletedExecIdentities[73]
	if !ok {
		t.Fatal("foreground exit did not record completion identity")
	}
	if identity.ExecID != "exec-fg" || identity.ToolCallID != "call-fg" || identity.Generation != stream.Generation || !identity.CompletedAt.Equal(completedAt) {
		t.Fatalf("foreground completion identity = %+v, completedAt = %v", identity, completedAt)
	}
	if len(stream.BackgroundShells) != 0 {
		t.Fatalf("foreground exit created background shell records: %+v", stream.BackgroundShells)
	}
}

func TestR17ReviewBackgroundShellForceBackgroundPreservesCanonicalIdentity(t *testing.T) {
	service, stream := testExecutionEvidenceStream(t)
	service.execBridge = execbridge.NewBridge()
	r17SeedBackgroundShellRecord(stream, r17DefaultBackgroundShell(41, "17", "exec-shell-own", "call-shell-own"))
	pending := runtimecore.PendingExec{
		MessageID:   62,
		ExecID:      "exec-force",
		ExecKind:    "force_background_shell",
		ToolCallID:  "call-force",
		ArgsJSON:    []byte(`{"tool_call_id":"call-shell-own"}`),
		ModelCallID: "model-call-force",
	}
	stream.mu.Lock()
	registerPendingExecLocked(stream, pending)
	stream.mu.Unlock()

	if err := r17DispatchExecResult(service, stream, r17ForceBackgroundShellMessage(62, "exec-force", 17)); err != nil {
		t.Fatalf("force background result error = %v", err)
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if _, ok := stream.PendingExecs["exec-force"]; ok {
		t.Fatal("force background result did not complete pending")
	}
	state := stream.BackgroundShells["17"]
	if state == nil {
		t.Fatal("BackgroundShells[17] is missing")
	}
	if state.Status != backgroundShellStatusBackgrounded {
		t.Fatalf("force background status = %q, want backgrounded", state.Status)
	}
	if state.OriginalExecID != "exec-shell-own" || state.OriginalToolCallID != "call-shell-own" || state.OriginalMessageID != 41 {
		t.Fatalf("force background observer overwrote canonical identity: %+v", state)
	}
	if stream.BackgroundShellsByExecID["exec-force"] != "" {
		t.Fatalf("force background observer registered alias exec-force -> %q", stream.BackgroundShellsByExecID["exec-force"])
	}
	if stream.BackgroundShellsByMessageID[62] != "" {
		t.Fatalf("force background observer registered alias message 62 -> %q", stream.BackgroundShellsByMessageID[62])
	}
	if stream.BackgroundShellsByExecID["exec-shell-own"] != "17" || stream.BackgroundShellsByMessageID[41] != "17" {
		t.Fatalf("force background observer lost canonical indexes: byMsg=%+v byExec=%+v", stream.BackgroundShellsByMessageID, stream.BackgroundShellsByExecID)
	}
	identity, ok := stream.RecentCompletedExecIdentities[62]
	if !ok || identity.ExecID != "exec-force" || identity.ToolCallID != "call-force" {
		t.Fatalf("force background completion identity = %+v ok=%v", identity, ok)
	}
}

func TestR17ReviewBackgroundShellCompletionIdentityLifecycle(t *testing.T) {
	harness, stream := r17NewShellIdentityStream(t, "completion-identity-lifecycle")
	stream.mu.Lock()
	if stream.RecentCompletedExecIdentities == nil {
		stream.mu.Unlock()
		t.Fatal("new stream did not initialize RecentCompletedExecIdentities")
	}
	pending := runtimecore.PendingExec{MessageID: 90, ExecID: "exec-done", ExecKind: "read", ToolCallID: "call-done"}
	registerPendingExecLocked(stream, pending)
	stream.mu.Unlock()
	if !markExecCompleted(stream, pending) {
		t.Fatal("markExecCompleted() returned false")
	}
	stream.mu.Lock()
	completedAt, completedOK := stream.RecentCompletedExecs[90]
	identity, identityOK := stream.RecentCompletedExecIdentities[90]
	generation := stream.Generation
	_, pendingStillPresent := stream.PendingExecs["exec-done"]
	stream.mu.Unlock()
	if !completedOK || !identityOK || pendingStillPresent {
		t.Fatalf("completion writes incomplete: completed=%v identity=%v pending=%v", completedOK, identityOK, pendingStillPresent)
	}
	if identity.ExecID != "exec-done" || identity.ToolCallID != "call-done" || identity.Generation != generation || !identity.CompletedAt.Equal(completedAt) {
		t.Fatalf("completion identity mismatch: identity=%+v completedAt=%v generation=%d", identity, completedAt, generation)
	}
	// 过期 pending（已移除）或同 exec_id 但不同工具身份必须拒绝，不得改写完成记录或移除当前 pending。
	recentBefore := r17SnapshotShellIdentity(stream)
	if markExecCompleted(stream, pending) {
		t.Fatal("markExecCompleted(stale pending) returned true")
	}
	r17AssertShellIdentityUnchanged(t, "stale completion", recentBefore, r17SnapshotShellIdentity(stream))
	mismatch := runtimecore.PendingExec{MessageID: 95, ExecID: "exec-mismatch", ExecKind: "read", ToolCallID: "call-mismatch"}
	stream.mu.Lock()
	registerPendingExecLocked(stream, mismatch)
	mismatchedIdentity := mismatch
	mismatchedIdentity.ToolCallID = "call-other"
	stream.mu.Unlock()
	mismatchBefore := r17SnapshotShellIdentity(stream)
	if markExecCompleted(stream, mismatchedIdentity) {
		t.Fatal("markExecCompleted(identity mismatch) returned true")
	}
	r17AssertShellIdentityUnchanged(t, "rejected completion", mismatchBefore, r17SnapshotShellIdentity(stream))
	stream.mu.Lock()
	removePendingExecLocked(stream, "exec-mismatch")
	stream.mu.Unlock()

	// 过期项与无完成记录的孤立身份项必须在同一次清理中同时删除。
	now := time.Now().UTC()
	stream.mu.Lock()
	stream.RecentCompletedExecs[91] = now.Add(-completedExecRetention - time.Minute)
	stream.RecentCompletedExecIdentities[91] = completedExecIdentity{ExecID: "exec-expired", ToolCallID: "call-expired", Generation: generation, CompletedAt: now.Add(-completedExecRetention - time.Minute)}
	stream.RecentCompletedExecIdentities[92] = completedExecIdentity{ExecID: "exec-orphan", ToolCallID: "call-orphan", Generation: generation, CompletedAt: now}
	nextPending := runtimecore.PendingExec{MessageID: 93, ExecID: "exec-done-2", ExecKind: "read", ToolCallID: "call-done-2"}
	registerPendingExecLocked(stream, nextPending)
	stream.mu.Unlock()
	if !markExecCompleted(stream, nextPending) {
		t.Fatal("markExecCompleted(next) returned false")
	}
	stream.mu.Lock()
	_, expiredCompleted := stream.RecentCompletedExecs[91]
	_, expiredIdentity := stream.RecentCompletedExecIdentities[91]
	_, orphanIdentity := stream.RecentCompletedExecIdentities[92]
	completedCount, identityCount := len(stream.RecentCompletedExecs), len(stream.RecentCompletedExecIdentities)
	stream.mu.Unlock()
	if expiredCompleted || expiredIdentity || orphanIdentity {
		t.Fatalf("expired/orphan entries not pruned together: expiredCompleted=%v expiredIdentity=%v orphanIdentity=%v", expiredCompleted, expiredIdentity, orphanIdentity)
	}
	if identityCount > completedCount {
		t.Fatalf("identity map size %d exceeds completion map size %d", identityCount, completedCount)
	}

	// recentlyCompletedExecExists 的惰性过期清理也必须同步删除身份记录。
	stream.mu.Lock()
	stream.RecentCompletedExecs[94] = now.Add(-completedExecRetention - time.Minute)
	stream.RecentCompletedExecIdentities[94] = completedExecIdentity{ExecID: "exec-lazy", ToolCallID: "call-lazy", Generation: generation, CompletedAt: now.Add(-completedExecRetention - time.Minute)}
	stream.mu.Unlock()
	if !recentlyCompletedExecExists(stream, 90) {
		t.Fatal("recentlyCompletedExecExists(90) = false, want true")
	}
	stream.mu.Lock()
	_, lazyCompleted := stream.RecentCompletedExecs[94]
	_, lazyIdentity := stream.RecentCompletedExecIdentities[94]
	_, activeCompleted := stream.RecentCompletedExecs[90]
	_, activeIdentity := stream.RecentCompletedExecIdentities[90]
	stream.mu.Unlock()
	if lazyCompleted || lazyIdentity {
		t.Fatalf("lazy cleanup left expired entries: completed=%v identity=%v", lazyCompleted, lazyIdentity)
	}
	if !activeCompleted || !activeIdentity {
		t.Fatalf("lazy cleanup removed active entries: completed=%v identity=%v", activeCompleted, activeIdentity)
	}

	// 换代重置必须同时清空两份 map。
	advanceGenerations(t, harness, stream, 1)
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if len(stream.RecentCompletedExecs) != 0 || len(stream.RecentCompletedExecIdentities) != 0 {
		t.Fatalf("generation reset left completion maps: completed=%+v identities=%+v", stream.RecentCompletedExecs, stream.RecentCompletedExecIdentities)
	}
}
