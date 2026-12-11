package forwarder

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/gen/agentv1"
)

// AC-1：从 syncConversationRecord 驱动真实 store，验证 D2 的文件状态矩阵。
// RED 阶段曾因旧实现全量重写而失败；GREEN 后保留为回归。

type metadataSyncTestObserver struct {
	mu     sync.Mutex
	events []sessionStoreIOEvent
}

func (observer *metadataSyncTestObserver) observe(event sessionStoreIOEvent) {
	observer.mu.Lock()
	defer observer.mu.Unlock()
	observer.events = append(observer.events, event)
}

func (observer *metadataSyncTestObserver) writeCount(category string) int {
	observer.mu.Lock()
	defer observer.mu.Unlock()
	count := 0
	for _, event := range observer.events {
		if event.Stage == "write" && event.Category == category {
			count++
		}
	}
	return count
}

func metadataSyncReadFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

func metadataSyncWriteJSON(t *testing.T, path string, payload any) []byte {
	t.Helper()
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		t.Fatalf("marshal fixture %s: %v", path, err)
	}
	data = append(data, '\n')
	metadataSyncWriteRaw(t, path, data)
	return data
}

func metadataSyncWriteRaw(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create fixture dir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write fixture %s: %v", path, err)
	}
}

func metadataSyncAssertFileContent(t *testing.T, path string, want []byte) {
	t.Helper()
	if want == nil {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s should stay absent, stat err = %v", path, err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s changed despite rejected metadata sync\n--- before ---\n%s\n--- after ---\n%s", path, want, got)
	}
}

func metadataSyncFixtureEntries() []HistoryEntry {
	return []HistoryEntry{
		{
			Seq:       1,
			TurnSeq:   1,
			RequestID: "req-1",
			Role:      "user",
			Kind:      "user_message",
			Payload:   json.RawMessage(`{"text":"hello"}`),
			CreatedAt: time.Unix(1700000000, 0).UTC(),
		},
		{
			Seq:       2,
			TurnSeq:   1,
			RequestID: "req-1",
			Role:      "assistant",
			Kind:      "assistant_text",
			Payload:   json.RawMessage(`{"text":"hi"}`),
			CreatedAt: time.Unix(1700000010, 0).UTC(),
		},
	}
}

func metadataSyncValidState(convID string) *ConversationFile {
	return &ConversationFile{
		SchemaVersion:      conversationSchemaVersion,
		ConversationID:     convID,
		RootConversationID: convID,
		Mode:               "agent",
		ContextVersion:     2,
		NextTurnSeq:        2,
		NextEntrySeq:       3,
		CurrentLoopStatus:  "idle",
		CreatedAt:          time.Unix(1700000000, 0).UTC(),
		UpdatedAt:          time.Unix(1700000100, 0).UTC(),
	}
}

func metadataSyncValidContext(convID string) *conversationContextFile {
	return &conversationContextFile{
		SchemaVersion:  conversationSchemaVersion,
		ConversationID: convID,
		Version:        2,
		UpdatedAt:      time.Unix(1700000100, 0).UTC(),
		Items:          metadataSyncFixtureEntries(),
	}
}

type metadataSyncCompleteFixture struct {
	conversation    *ConversationFile
	statePath       string
	contextPath     string
	transcript      string
	stateBytes      []byte
	contextBytes    []byte
	transcriptBytes []byte
}

func seedMetadataSyncCompleteConversation(t *testing.T, store *ConversationFileStore, root string) metadataSyncCompleteFixture {
	t.Helper()
	convID := "conv-metadata-fastpath"
	transcriptsFolder := transcriptTestFolder(t)
	entries := []HistoryEntry{
		transcriptTestUserMessageEntry(t, 1, "req-1", "hello"),
		newAssistantTextEntry(1, "req-1", "hi", "", ""),
		{
			TurnSeq:   1,
			RequestID: "req-1",
			Role:      "system",
			Kind:      "runtime_state",
			Payload:   json.RawMessage(`{"plan_text":"metadata sync plan","todos":[{"id":"todo-1","content":"keep todo"}]}`),
			CreatedAt: time.Unix(1700000020, 0).UTC(),
		},
	}
	source := &ConversationFile{
		ConversationID:         convID,
		RootConversationID:     convID,
		ParentConversationID:   "parent-1",
		ParentToolCallID:       "tc-parent-1",
		SubagentTypeName:       "worker",
		AgentTranscriptsFolder: transcriptsFolder,
		Mode:                   "agent",
		TokenDetailsMaxTokens:  200000,
		LatestRequestPrefix:    &ConversationRequestPrefix{RequestID: "req-1", ModelCallID: "model-call-1", PromptTokensTotal: 100},
		LastProviderCall:       &ConversationProviderCall{RequestID: "req-1", ModelCallID: "model-call-1", Status: "ok"},
	}
	persisted, err := store.SaveConversationWithEntries(convID, source, entries)
	if err != nil {
		t.Fatalf("SaveConversationWithEntries() error = %v", err)
	}
	transcriptPath, err := cursorTranscriptPath(transcriptsFolder, convID)
	if err != nil {
		t.Fatalf("cursorTranscriptPath() error = %v", err)
	}
	return metadataSyncCompleteFixture{
		conversation:    persisted,
		statePath:       filepath.Join(root, convID, conversationStateFileName),
		contextPath:     filepath.Join(root, convID, conversationContextFileName),
		transcript:      transcriptPath,
		stateBytes:      metadataSyncReadFile(t, filepath.Join(root, convID, conversationStateFileName)),
		contextBytes:    metadataSyncReadFile(t, filepath.Join(root, convID, conversationContextFileName)),
		transcriptBytes: metadataSyncReadFile(t, transcriptPath),
	}
}

func TestMetadataSyncFastPath_CompleteConversationWritesStateOnly(t *testing.T) {
	t.Run("non_empty_history", func(t *testing.T) {
		root := t.TempDir()
		store := NewConversationFileStore(root)
		fixture := seedMetadataSyncCompleteConversation(t, store, root)
		planBefore := fixture.conversation.CurrentPlanText
		todosBefore := cloneTodoItems(fixture.conversation.CurrentTodos)

		observer := &metadataSyncTestObserver{}
		store.observe = observer.observe

		update := cloneConversationFile(fixture.conversation)
		update.ParentConversationID = ""
		update.ParentToolCallID = ""
		update.SubagentTypeName = ""
		update.LatestRequestPrefix = nil
		update.LastProviderCall = nil
		update.TokenDetailsUsedTokens = 12345
		update.TokenDetailsMaxTokens = 200000
		update.AutoCompactionPending = true
		update.AutoCompactionPromptTokens = 150000
		update.AutoCompactionReserveTokens = 20000
		update.AutoCompactionTriggeredAt = "2026-12-10T00:00:00Z"
		update.AutoCompactionSourceModelCallID = "model-call-compact"
		update.NextTurnSeq = 1
		update.NextEntrySeq = 1

		service := &Service{store: store}
		if err := service.syncConversationRecord(fixture.conversation.ConversationID, update); err != nil {
			t.Fatalf("syncConversationRecord() error = %v", err)
		}

		if got := observer.writeCount("conversation_state"); got != 1 {
			t.Fatalf("conversation_state writes = %d, want 1", got)
		}
		if got := observer.writeCount("conversation_context"); got != 0 {
			t.Fatalf("conversation_context writes = %d, want 0", got)
		}
		if got := observer.writeCount("transcript"); got != 0 {
			t.Fatalf("transcript writes = %d, want 0", got)
		}
		metadataSyncAssertFileContent(t, fixture.contextPath, fixture.contextBytes)
		metadataSyncAssertFileContent(t, fixture.transcript, fixture.transcriptBytes)

		reloaded, err := store.LoadConversation(fixture.conversation.ConversationID)
		if err != nil {
			t.Fatalf("LoadConversation() error = %v", err)
		}
		if reloaded.ParentConversationID != "" || reloaded.ParentToolCallID != "" || reloaded.SubagentTypeName != "" {
			t.Fatalf("cleared parent fields not preserved: parent=%q tool=%q subagent=%q", reloaded.ParentConversationID, reloaded.ParentToolCallID, reloaded.SubagentTypeName)
		}
		if reloaded.LatestRequestPrefix != nil || reloaded.LastProviderCall != nil {
			t.Fatalf("cleared request/provider call not preserved")
		}
		if reloaded.TokenDetailsUsedTokens != 12345 || reloaded.TokenDetailsMaxTokens != 200000 {
			t.Fatalf("token fields = (%d,%d), want (12345,200000)", reloaded.TokenDetailsUsedTokens, reloaded.TokenDetailsMaxTokens)
		}
		if !reloaded.AutoCompactionPending || reloaded.AutoCompactionPromptTokens != 150000 || reloaded.AutoCompactionReserveTokens != 20000 || reloaded.AutoCompactionTriggeredAt != "2026-12-10T00:00:00Z" || reloaded.AutoCompactionSourceModelCallID != "model-call-compact" {
			t.Fatalf("compaction fields not persisted: %+v", reloaded)
		}
		if reloaded.NextEntrySeq != 4 {
			t.Fatalf("NextEntrySeq = %d, want 4 (sequence correction)", reloaded.NextEntrySeq)
		}
		if reloaded.NextTurnSeq != 2 {
			t.Fatalf("NextTurnSeq = %d, want 2", reloaded.NextTurnSeq)
		}
		if reloaded.CurrentLoopID != "1:req-1" || reloaded.CurrentLoopStatus != "running" || reloaded.CurrentRequestID != "req-1" || reloaded.CurrentTurnSeq != 1 {
			t.Fatalf("loop state = id=%q status=%q request=%q turn=%d", reloaded.CurrentLoopID, reloaded.CurrentLoopStatus, reloaded.CurrentRequestID, reloaded.CurrentTurnSeq)
		}
		if reloaded.CurrentPlanText != planBefore || !reflect.DeepEqual(reloaded.CurrentTodos, todosBefore) {
			t.Fatalf("Plan/Todo changed: got plan=%q todos=%+v, want plan=%q todos=%+v", reloaded.CurrentPlanText, reloaded.CurrentTodos, planBefore, todosBefore)
		}
	})

	t.Run("legal_empty_history", func(t *testing.T) {
		root := t.TempDir()
		store := NewConversationFileStore(root)
		convID := "conv-metadata-empty"
		created, err := store.CreateConversation(convID, agentv1.AgentMode_AGENT_MODE_AGENT, "", "", convID)
		if err != nil {
			t.Fatalf("CreateConversation() error = %v", err)
		}
		contextPath := filepath.Join(root, convID, conversationContextFileName)
		contextBefore := metadataSyncReadFile(t, contextPath)

		observer := &metadataSyncTestObserver{}
		store.observe = observer.observe

		update := cloneConversationFile(created)
		update.TokenDetailsUsedTokens = 7
		service := &Service{store: store}
		if err := service.syncConversationRecord(convID, update); err != nil {
			t.Fatalf("syncConversationRecord() error = %v", err)
		}
		if got := observer.writeCount("conversation_state"); got != 1 {
			t.Fatalf("conversation_state writes = %d, want 1", got)
		}
		if got := observer.writeCount("conversation_context"); got != 0 {
			t.Fatalf("conversation_context writes = %d, want 0", got)
		}
		metadataSyncAssertFileContent(t, contextPath, contextBefore)

		reloaded, err := store.LoadConversation(convID)
		if err != nil {
			t.Fatalf("LoadConversation() error = %v", err)
		}
		if reloaded.TokenDetailsUsedTokens != 7 {
			t.Fatalf("TokenDetailsUsedTokens = %d, want 7", reloaded.TokenDetailsUsedTokens)
		}
		if reloaded.ContextVersion != 0 || len(reloaded.Entries) != 0 {
			t.Fatalf("empty history changed: version=%d entries=%d", reloaded.ContextVersion, len(reloaded.Entries))
		}
	})
}

func TestMetadataSyncFastPath_InitializesBothMissingFiles(t *testing.T) {
	root := t.TempDir()
	store := NewConversationFileStore(root)
	convID := "conv-metadata-init"
	observer := &metadataSyncTestObserver{}
	store.observe = observer.observe

	source := &ConversationFile{
		ConversationID:         convID,
		RootConversationID:     convID,
		ParentConversationID:   "parent-init",
		ParentToolCallID:       "tc-init",
		Mode:                   "agent",
		TokenDetailsUsedTokens: 11,
		TokenDetailsMaxTokens:  128000,
	}
	if err := (&Service{store: store}).syncConversationRecord(convID, source); err != nil {
		t.Fatalf("syncConversationRecord() error = %v", err)
	}
	metadataSyncReadFile(t, filepath.Join(root, convID, conversationStateFileName))
	metadataSyncReadFile(t, filepath.Join(root, convID, conversationContextFileName))
	if got := observer.writeCount("transcript"); got != 0 {
		t.Fatalf("initialization transcript writes = %d, want 0", got)
	}

	reloaded, err := store.LoadConversation(convID)
	if err != nil || reloaded == nil {
		t.Fatalf("LoadConversation() = (%v,%v)", reloaded, err)
	}
	if reloaded.SchemaVersion != conversationSchemaVersion {
		t.Fatalf("schema_version = %d, want %d", reloaded.SchemaVersion, conversationSchemaVersion)
	}
	if reloaded.ConversationID != convID || reloaded.RootConversationID != convID {
		t.Fatalf("conversation IDs = (%q,%q), want %q", reloaded.ConversationID, reloaded.RootConversationID, convID)
	}
	if reloaded.ParentConversationID != "parent-init" || reloaded.ParentToolCallID != "tc-init" {
		t.Fatalf("parent fields = (%q,%q)", reloaded.ParentConversationID, reloaded.ParentToolCallID)
	}
	if reloaded.TokenDetailsUsedTokens != 11 || reloaded.TokenDetailsMaxTokens != 128000 {
		t.Fatalf("token fields = (%d,%d)", reloaded.TokenDetailsUsedTokens, reloaded.TokenDetailsMaxTokens)
	}
	if len(reloaded.Entries) != 0 || reloaded.ContextVersion != 0 {
		t.Fatalf("initialized history = entries:%d version:%d, want empty/0", len(reloaded.Entries), reloaded.ContextVersion)
	}
	if reloaded.NextTurnSeq != 1 || reloaded.NextEntrySeq != 1 {
		t.Fatalf("initialized sequence = (%d,%d), want (1,1)", reloaded.NextTurnSeq, reloaded.NextEntrySeq)
	}
	if reloaded.CurrentLoopStatus != "idle" {
		t.Fatalf("initialized loop status = %q, want idle", reloaded.CurrentLoopStatus)
	}
}

func TestMetadataSyncFastPath_RejectsIncompleteCorruptAndMismatchedRecords(t *testing.T) {
	type rejectCase struct {
		name  string
		group string
		setup func(t *testing.T, dir string, convID string) (stateBefore []byte, contextBefore []byte)
	}
	cases := []rejectCase{
		{
			name:  "missing_state_context_only",
			group: "incomplete",
			setup: func(t *testing.T, dir string, convID string) ([]byte, []byte) {
				return nil, metadataSyncWriteJSON(t, filepath.Join(dir, conversationContextFileName), metadataSyncValidContext(convID))
			},
		},
		{
			name:  "missing_context_state_only",
			group: "incomplete",
			setup: func(t *testing.T, dir string, convID string) ([]byte, []byte) {
				return metadataSyncWriteJSON(t, filepath.Join(dir, conversationStateFileName), metadataSyncValidState(convID)), nil
			},
		},
		{
			name:  "corrupt_state",
			group: "corrupt",
			setup: func(t *testing.T, dir string, convID string) ([]byte, []byte) {
				state := []byte(`{"schema_version":1,`)
				metadataSyncWriteRaw(t, filepath.Join(dir, conversationStateFileName), state)
				return state, metadataSyncWriteJSON(t, filepath.Join(dir, conversationContextFileName), metadataSyncValidContext(convID))
			},
		},
		{
			name:  "corrupt_context",
			group: "corrupt",
			setup: func(t *testing.T, dir string, convID string) ([]byte, []byte) {
				context := []byte(`{"schema_version":1,`)
				metadataSyncWriteRaw(t, filepath.Join(dir, conversationContextFileName), context)
				return metadataSyncWriteJSON(t, filepath.Join(dir, conversationStateFileName), metadataSyncValidState(convID)), context
			},
		},
		{
			name:  "state_conversation_id_mismatch",
			group: "identity",
			setup: func(t *testing.T, dir string, convID string) ([]byte, []byte) {
				state := metadataSyncValidState(convID)
				state.ConversationID = "other-conversation"
				return metadataSyncWriteJSON(t, filepath.Join(dir, conversationStateFileName), state), metadataSyncWriteJSON(t, filepath.Join(dir, conversationContextFileName), metadataSyncValidContext(convID))
			},
		},
		{
			name:  "context_conversation_id_mismatch",
			group: "identity",
			setup: func(t *testing.T, dir string, convID string) ([]byte, []byte) {
				context := metadataSyncValidContext(convID)
				context.ConversationID = "other-conversation"
				return metadataSyncWriteJSON(t, filepath.Join(dir, conversationStateFileName), metadataSyncValidState(convID)), metadataSyncWriteJSON(t, filepath.Join(dir, conversationContextFileName), context)
			},
		},
		{
			name:  "state_schema_mismatch",
			group: "identity",
			setup: func(t *testing.T, dir string, convID string) ([]byte, []byte) {
				state := metadataSyncValidState(convID)
				state.SchemaVersion = conversationSchemaVersion + 1
				return metadataSyncWriteJSON(t, filepath.Join(dir, conversationStateFileName), state), metadataSyncWriteJSON(t, filepath.Join(dir, conversationContextFileName), metadataSyncValidContext(convID))
			},
		},
		{
			name:  "context_schema_mismatch",
			group: "identity",
			setup: func(t *testing.T, dir string, convID string) ([]byte, []byte) {
				context := metadataSyncValidContext(convID)
				context.SchemaVersion = conversationSchemaVersion + 1
				return metadataSyncWriteJSON(t, filepath.Join(dir, conversationStateFileName), metadataSyncValidState(convID)), metadataSyncWriteJSON(t, filepath.Join(dir, conversationContextFileName), context)
			},
		},
		{
			name:  "state_context_version_mismatch",
			group: "version",
			setup: func(t *testing.T, dir string, convID string) ([]byte, []byte) {
				state := metadataSyncValidState(convID)
				state.ContextVersion = 3
				return metadataSyncWriteJSON(t, filepath.Join(dir, conversationStateFileName), state), metadataSyncWriteJSON(t, filepath.Join(dir, conversationContextFileName), metadataSyncValidContext(convID))
			},
		},
		{
			name:  "context_version_mismatch",
			group: "version",
			setup: func(t *testing.T, dir string, convID string) ([]byte, []byte) {
				context := metadataSyncValidContext(convID)
				context.Version = 3
				return metadataSyncWriteJSON(t, filepath.Join(dir, conversationStateFileName), metadataSyncValidState(convID)), metadataSyncWriteJSON(t, filepath.Join(dir, conversationContextFileName), context)
			},
		},
		{
			name:  "three_way_version_disagreement",
			group: "version",
			setup: func(t *testing.T, dir string, convID string) ([]byte, []byte) {
				state := metadataSyncValidState(convID)
				state.ContextVersion = 3
				context := metadataSyncValidContext(convID)
				context.Version = 1
				return metadataSyncWriteJSON(t, filepath.Join(dir, conversationStateFileName), state), metadataSyncWriteJSON(t, filepath.Join(dir, conversationContextFileName), context)
			},
		},
	}

	groupErrors := make(map[string]string)
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			root := t.TempDir()
			store := NewConversationFileStore(root)
			convID := "conv-metadata-reject"
			dir := filepath.Join(root, convID)
			stateBefore, contextBefore := testCase.setup(t, dir, convID)

			service := &Service{store: store}
			err := service.syncConversationRecord(convID, metadataSyncValidState(convID))
			if err == nil {
				t.Fatalf("syncConversationRecord() error = nil, want distinguishable rejection")
			}
			if errors.Is(err, errConversationNotFound) {
				t.Fatalf("rejection must not be ordinary conversation-not-found: %v", err)
			}
			wantErr := map[string]error{
				"incomplete": errConversationRecordIncomplete,
				"corrupt":    errConversationRecordCorrupt,
				"identity":   errConversationRecordIdentity,
				"version":    errConversationRecordVersion,
			}[testCase.group]
			if wantErr == nil {
				t.Fatalf("unknown rejection group %q", testCase.group)
			}
			if !errors.Is(err, wantErr) {
				t.Fatalf("error = %v, want errors.Is(%v)", err, wantErr)
			}
			metadataSyncAssertFileContent(t, filepath.Join(dir, conversationStateFileName), stateBefore)
			metadataSyncAssertFileContent(t, filepath.Join(dir, conversationContextFileName), contextBefore)
			t.Logf("rejection: %v", err)
			if _, exists := groupErrors[testCase.group]; !exists {
				groupErrors[testCase.group] = err.Error()
			}
		})
	}

	groups := []string{"incomplete", "corrupt", "identity", "version"}
	for i := 0; i < len(groups); i++ {
		for j := i + 1; j < len(groups); j++ {
			left, leftOK := groupErrors[groups[i]]
			right, rightOK := groupErrors[groups[j]]
			if !leftOK || !rightOK {
				continue
			}
			if left == right {
				t.Errorf("error categories %q and %q are not distinguishable: %q", groups[i], groups[j], left)
			}
		}
	}
}

func metadataSyncAssertErrorRedacted(t *testing.T, err error, leaked ...string) {
	t.Helper()
	message := err.Error()
	if !strings.Contains(message, "stage=") {
		t.Fatalf("error does not expose a fixed stage: %v", err)
	}
	for _, token := range leaked {
		if token == "" {
			continue
		}
		if strings.Contains(message, token) {
			t.Fatalf("error leaked %q: %v", token, err)
		}
	}
}

func TestMetadataSyncFastPath_ErrorsDoNotLeakRecordDetails(t *testing.T) {
	t.Run("identity_mismatch_does_not_echo_id", func(t *testing.T) {
		root := t.TempDir()
		store := NewConversationFileStore(root)
		convID := "conv-metadata-leak-id"
		dir := filepath.Join(root, convID)
		const leakedID = "SECRET-embedded-id-/private/canary"
		state := metadataSyncValidState(convID)
		state.ConversationID = leakedID
		metadataSyncWriteJSON(t, filepath.Join(dir, conversationStateFileName), state)
		metadataSyncWriteJSON(t, filepath.Join(dir, conversationContextFileName), metadataSyncValidContext(convID))

		err := (&Service{store: store}).syncConversationRecord(convID, metadataSyncValidState(convID))
		if err == nil {
			t.Fatal("syncConversationRecord() error = nil, want identity rejection")
		}
		if !errors.Is(err, errConversationRecordIdentity) {
			t.Fatalf("error = %v, want errors.Is(%v)", err, errConversationRecordIdentity)
		}
		metadataSyncAssertErrorRedacted(t, err, leakedID, convID, root, "conversation_id")
	})

	t.Run("corrupt_json_does_not_echo_parser_error", func(t *testing.T) {
		root := t.TempDir()
		store := NewConversationFileStore(root)
		convID := "conv-metadata-leak-json"
		dir := filepath.Join(root, convID)
		corrupt := []byte(`{"schema_version":1,"marker":"SECRET-FILE-CONTENT",`)
		metadataSyncWriteRaw(t, filepath.Join(dir, conversationStateFileName), corrupt)
		metadataSyncWriteJSON(t, filepath.Join(dir, conversationContextFileName), metadataSyncValidContext(convID))

		err := (&Service{store: store}).syncConversationRecord(convID, metadataSyncValidState(convID))
		if err == nil {
			t.Fatal("syncConversationRecord() error = nil, want corrupt rejection")
		}
		if !errors.Is(err, errConversationRecordCorrupt) {
			t.Fatalf("error = %v, want errors.Is(%v)", err, errConversationRecordCorrupt)
		}
		metadataSyncAssertErrorRedacted(t, err, "SECRET-FILE-CONTENT", "unexpected end of JSON input", "schema_version", convID, root)
	})

	t.Run("state_read_error_does_not_echo_os_error", func(t *testing.T) {
		root := t.TempDir()
		store := NewConversationFileStore(root)
		convID := "conv-metadata-leak-read"
		dir := filepath.Join(root, convID)
		if err := os.MkdirAll(filepath.Join(dir, conversationStateFileName), 0o755); err != nil {
			t.Fatalf("create state directory: %v", err)
		}
		metadataSyncWriteJSON(t, filepath.Join(dir, conversationContextFileName), metadataSyncValidContext(convID))

		err := (&Service{store: store}).syncConversationRecord(convID, metadataSyncValidState(convID))
		if err == nil {
			t.Fatal("syncConversationRecord() error = nil, want read rejection")
		}
		if !errors.Is(err, errConversationRecordCorrupt) {
			t.Fatalf("error = %v, want errors.Is(%v)", err, errConversationRecordCorrupt)
		}
		metadataSyncAssertErrorRedacted(t, err, "is a directory", convID, root)
	})
}

func TestMetadataSyncFastPath_StateWriteFailureKeepsOldStateAndMirror(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("immutable-file failure injection requires chflags (darwin)")
	}
	if _, err := exec.LookPath("chflags"); err != nil {
		t.Skip("chflags not available")
	}
	root := t.TempDir()
	store := NewConversationFileStore(root)
	convID := "conv-metadata-write-failure"
	entries := []HistoryEntry{
		transcriptTestUserMessageEntry(t, 1, "req-1", "hello"),
		newAssistantTextEntry(1, "req-1", "hi", "", ""),
	}
	if _, err := store.SaveConversationWithEntries(convID, &ConversationFile{
		ConversationID: convID, RootConversationID: convID, Mode: "agent",
	}, entries); err != nil {
		t.Fatalf("SaveConversationWithEntries() error = %v", err)
	}
	statePath := filepath.Join(root, convID, conversationStateFileName)
	contextPath := filepath.Join(root, convID, conversationContextFileName)
	stateBefore := metadataSyncReadFile(t, statePath)
	contextBefore := metadataSyncReadFile(t, contextPath)

	loaded, err := store.LoadConversation(convID)
	if err != nil || loaded == nil {
		t.Fatalf("LoadConversation() = (%v,%v)", loaded, err)
	}
	original := cloneConversationFile(loaded)
	original.TokenDetailsUsedTokens = 111
	stream := &ActiveStream{
		RequestID:              "req-write-failure",
		ConversationID:         convID,
		TurnSeq:                1,
		CheckpointConversation: original,
	}
	service := &Service{store: store}

	if err := exec.Command("chflags", "uchg", statePath).Run(); err != nil {
		t.Fatalf("chflags uchg state: %v", err)
	}
	t.Cleanup(func() {
		_ = exec.Command("chflags", "nouchg", statePath).Run()
	})

	updated, err := service.updateConversationMetaAndCheckpoint(stream, convID, func(item *ConversationFile) error {
		item.TokenDetailsUsedTokens = 999
		return nil
	})
	if err == nil {
		t.Fatalf("updateConversationMetaAndCheckpoint() error = nil, want state write failure")
	}
	if updated != nil {
		t.Fatalf("updated conversation = %+v, want nil on failure", updated)
	}
	if stream.CheckpointConversation != original {
		t.Fatalf("stream checkpoint mirror was replaced on write failure")
	}
	if stream.CheckpointConversation.TokenDetailsUsedTokens != 111 {
		t.Fatalf("stream mirror token = %d, want 111", stream.CheckpointConversation.TokenDetailsUsedTokens)
	}
	metadataSyncAssertFileContent(t, statePath, stateBefore)
	metadataSyncAssertFileContent(t, contextPath, contextBefore)
}

func TestMetadataSyncFastPath_ConcurrentParentResultAppendPreserved(t *testing.T) {
	root := t.TempDir()
	store := NewConversationFileStore(root)
	convID := "conv-metadata-concurrent"
	seed, err := store.SaveConversationWithEntries(convID, &ConversationFile{
		ConversationID: convID, RootConversationID: convID, Mode: "agent",
	}, []HistoryEntry{transcriptTestUserMessageEntry(t, 1, "req-0", "start")})
	if err != nil {
		t.Fatalf("SaveConversationWithEntries() error = %v", err)
	}
	stale := cloneConversationFile(seed)
	service := &Service{store: store}

	const appendCount = 24
	const syncCount = 12
	errCh := make(chan error, appendCount+syncCount)
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		for index := 0; index < appendCount; index++ {
			key := fmt.Sprintf("parent-commit-%02d", index)
			if _, _, err := store.AppendEntries(convID, []HistoryEntry{{
				TurnSeq:        1,
				RequestID:      "req-0",
				Role:           "tool",
				Kind:           "tool_result",
				ToolCallID:     key,
				IdempotencyKey: key,
				Payload:        json.RawMessage(`{"result":"ok"}`),
			}}); err != nil {
				errCh <- err
				return
			}
		}
	}()

	for index := 0; index < syncCount; index++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			update := cloneConversationFile(stale)
			update.TokenDetailsUsedTokens = uint32(100 + index)
			if err := service.syncConversationRecord(convID, update); err != nil {
				errCh <- err
			}
		}(index)
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent operation error = %v", err)
	}

	reloaded, err := store.LoadConversation(convID)
	if err != nil || reloaded == nil {
		t.Fatalf("LoadConversation() = (%v,%v)", reloaded, err)
	}
	seen := make(map[string]int, appendCount)
	for _, entry := range reloaded.Entries {
		if key := entry.IdempotencyKey; key != "" {
			seen[key]++
		}
	}
	for index := 0; index < appendCount; index++ {
		key := fmt.Sprintf("parent-commit-%02d", index)
		if seen[key] != 1 {
			t.Fatalf("commit key %q persisted %d times, want 1", key, seen[key])
		}
	}
	var maxSeq int64
	for _, entry := range reloaded.Entries {
		if entry.Seq > maxSeq {
			maxSeq = entry.Seq
		}
	}
	if reloaded.NextEntrySeq <= maxSeq {
		t.Fatalf("NextEntrySeq = %d, max seq = %d; stale mirror regressed sequence", reloaded.NextEntrySeq, maxSeq)
	}
	if len(reloaded.Entries) != appendCount+1 {
		t.Fatalf("entries = %d, want %d (seed + appends)", len(reloaded.Entries), appendCount+1)
	}
}

func TestMetadataSyncFastPath_HistoryAppendStillSyncsTranscript(t *testing.T) {
	root := t.TempDir()
	store := NewConversationFileStore(root)
	convID := "conv-metadata-transcript"
	transcriptsFolder := transcriptTestFolder(t)
	seed, err := store.SaveConversationWithEntries(convID, &ConversationFile{
		ConversationID:         convID,
		RootConversationID:     convID,
		Mode:                   "agent",
		AgentTranscriptsFolder: transcriptsFolder,
	}, []HistoryEntry{
		transcriptTestUserMessageEntry(t, 1, "req-1", "hello"),
		newAssistantTextEntry(1, "req-1", "hi", "", ""),
	})
	if err != nil {
		t.Fatalf("SaveConversationWithEntries() error = %v", err)
	}
	transcriptPath, err := cursorTranscriptPath(transcriptsFolder, convID)
	if err != nil {
		t.Fatalf("cursorTranscriptPath() error = %v", err)
	}
	transcriptBefore := metadataSyncReadFile(t, transcriptPath)

	observer := &metadataSyncTestObserver{}
	store.observe = observer.observe
	update := cloneConversationFile(seed)
	update.TokenDetailsUsedTokens = 321
	if err := (&Service{store: store}).syncConversationRecord(convID, update); err != nil {
		t.Fatalf("syncConversationRecord() error = %v", err)
	}
	if got := observer.writeCount("transcript"); got != 0 {
		t.Fatalf("metadata sync transcript writes = %d, want 0", got)
	}
	metadataSyncAssertFileContent(t, transcriptPath, transcriptBefore)

	if _, _, err := store.AppendEntries(convID, []HistoryEntry{transcriptTestUserMessageEntry(t, 2, "req-2", "next question")}); err != nil {
		t.Fatalf("AppendEntries() error = %v", err)
	}
	transcriptAfter := metadataSyncReadFile(t, transcriptPath)
	lines := decodeCursorTranscriptLines(t, transcriptAfter)
	if len(lines) == 0 {
		t.Fatalf("transcript is empty after history append")
	}
	last := lines[len(lines)-1]
	if last.Role != "user" || transcriptLineText(last) != "next question" {
		t.Fatalf("transcript after history append = %s", transcriptAfter)
	}
}
