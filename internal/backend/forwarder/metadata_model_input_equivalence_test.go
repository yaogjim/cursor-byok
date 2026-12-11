package forwarder

// 本文件只新增回归测试，不修改产品代码。
//
// 目标：用真实 Run 路径编译器（DefaultPromptCompiler.Compile）比较
// D2 元数据快路径（syncConversationRecord → syncConversationMetadata）
// 与旧路径（CreateConversation + UpdateConversationMeta）在完全相同的
// 初始会话上产生的模型消息列表。
//
// 旧路径在测试内按 HEAD 版本逐行复刻，避免为了对照而改产品代码。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"cursor/gen/agentv1"
	modeladapter "cursor/internal/backend/agent/model"
)

type metadataModelInputScenario struct {
	store           *ConversationFileStore
	root            string
	conversationID  string
	contextPath     string
	transcriptPath  string
	contextBytes    []byte
	transcriptBytes []byte
	initial         *ConversationFile
	loaded          *ConversationFile
	compiled        CompiledConversation
}

// metadataModelInputFixtureEntries 构造覆盖以下内容的会话历史：
// 多轮 user/assistant 文本、工具调用及结果、reasoning 字段、重复相同文本、
// Unicode、plan/todo、结构化内容块（图片）以及快路径不会触碰的普通文本。
// runtime_state 本身不投影为模型消息，但会经 refreshConversationRuntimeState
// 写入 state，因此同时覆盖 state 侧语义。
func metadataModelInputFixtureEntries(t *testing.T) []HistoryEntry {
	t.Helper()
	editCall := transcriptTestEditToolCall(t, "notes/报告.txt")
	entries := []HistoryEntry{
		transcriptTestUserMessageEntry(t, 1, "req-1", "第一轮：请总结 café ☕"),
		newAssistantTextEntryWithProviderMetadata(
			1,
			"req-1",
			"第一轮回答：重复文本",
			"reasoning-α：先检查重复文本",
			"sig-assistant-1",
			modeladapter.ReasoningSignatureSourceAnthropic,
			"rsn-assistant-1",
			"completed",
			json.RawMessage(`[{"type":"summary_text","text":"assistant 理由摘要"}]`),
		),
		transcriptTestUserMessageEntry(t, 2, "req-2", "重复文本"),
		newToolCallEntryWithProviderMetadata(
			2,
			"req-2",
			"tool-call-1",
			"Edit",
			"工具调用前的推理",
			"sig-tool-1",
			modeladapter.ReasoningSignatureSourceAnthropic,
			"rsn-tool-1",
			"completed",
			json.RawMessage(`[{"type":"summary_text","text":"tool 理由摘要"}]`),
			"provider-item-1",
			"provider-call-1",
			"completed",
			editCall,
		),
		newToolResultEntry(
			2,
			"req-2",
			"tool-call-1",
			"Edit",
			`{"path":"notes/报告.txt"}`,
			"工具结果 ✅ 已写入",
			"工具结果推理",
			editCall,
		),
		{
			TurnSeq:   2,
			RequestID: "req-2",
			Role:      "user",
			Kind:      "model_message",
			Payload:   json.RawMessage(`{"message":{"role":"user","content":"结构化内容与图片","content_parts":[{"type":"text","text":"请看图"},{"type":"image","image":{"mime_type":"image/png","path":"fixture/red.png","data":"iVBORw0KGgo="}}]}}`),
		},
		{
			TurnSeq:   2,
			RequestID: "req-2",
			Role:      "system",
			Kind:      "runtime_state",
			Payload:   json.RawMessage(`{"plan_text":"计划：保持模型输入一致","todos":[{"id":"todo-1","content":"检查重复文本"},{"id":"todo-2","content":"检查 Unicode ✓"}]}`),
		},
		transcriptTestUserMessageEntry(t, 3, "req-3", "重复文本"),
		newAssistantTextEntry(3, "req-3", "最终回答 🎉", "", ""),
	}
	// 固定条目时间，避免两个隔离 root 的 seed 时刻不同破坏“同一初态”。
	// appendEntriesInPlace 只在 CreatedAt 为零时填充当前时间。
	for index := range entries {
		entries[index].CreatedAt = time.Unix(1700000000, 0).UTC().Add(time.Duration(index) * time.Second)
	}
	return entries
}

// metadataModelInputSeed 在独立 history root 中写入同一份确认过的初态。
func metadataModelInputSeed(t *testing.T, entries []HistoryEntry) metadataModelInputScenario {
	t.Helper()
	root := t.TempDir()
	store := NewConversationFileStore(root)
	conversationID := "conv-model-input"
	transcriptsFolder := transcriptTestFolder(t)
	source := &ConversationFile{
		ConversationID:                  conversationID,
		RootConversationID:              conversationID,
		ParentConversationID:            "parent-model-input",
		ParentToolCallID:                "parent-tool-call",
		SubagentTypeName:                "worker",
		AgentTranscriptsFolder:          transcriptsFolder,
		Mode:                            "agent",
		TokenDetailsUsedTokens:          4096,
		TokenDetailsMaxTokens:           200000,
		AutoCompactionPending:           true,
		AutoCompactionPromptTokens:      150000,
		AutoCompactionReserveTokens:     20000,
		AutoCompactionTriggeredAt:       "2026-12-10T00:00:00Z",
		AutoCompactionSourceModelCallID: "model-call-compact-1",
		ImportedTurnIDs:                 [][]byte{[]byte("turn-imported-1")},
		LatestRequestPrefix: &ConversationRequestPrefix{
			RequestID:          "req-3",
			ModelCallID:        "model-call-3",
			PromptTokensTotal:  321,
			ReplayMessageCount: 3,
		},
		LastProviderCall: &ConversationProviderCall{
			RequestID:   "req-3",
			ModelCallID: "model-call-3",
			Status:      "ok",
		},
	}
	if _, err := store.SaveConversationWithEntries(conversationID, source, entries); err != nil {
		t.Fatalf("SaveConversationWithEntries() error = %v", err)
	}
	transcriptPath, err := cursorTranscriptPath(transcriptsFolder, conversationID)
	if err != nil {
		t.Fatalf("cursorTranscriptPath() error = %v", err)
	}
	initial, err := store.LoadConversation(conversationID)
	if err != nil {
		t.Fatalf("LoadConversation() after seed error = %v", err)
	}
	return metadataModelInputScenario{
		store:           store,
		root:            root,
		conversationID:  conversationID,
		contextPath:     store.contextPath(conversationID),
		transcriptPath:  transcriptPath,
		contextBytes:    metadataSyncReadFile(t, store.contextPath(conversationID)),
		transcriptBytes: metadataSyncReadFile(t, transcriptPath),
		initial:         initial,
	}
}

// metadataModelInputUpdate 是旧/新路径共同使用的逐字段元数据快照。
// 其中 ParentConversationID/ParentToolCallID/SubagentTypeName/LatestRequestPrefix/
// LastProviderCall 被有意清空，覆盖“快路径会清空字段”的语义。
func metadataModelInputUpdate(source *ConversationFile) *ConversationFile {
	update := cloneConversationFile(source)
	update.ParentConversationID = ""
	update.ParentToolCallID = ""
	update.SubagentTypeName = ""
	update.LatestRequestPrefix = nil
	update.LastProviderCall = nil
	update.TokenDetailsUsedTokens = 12345
	update.TokenDetailsMaxTokens = 200000
	update.AutoCompactionPending = true
	update.AutoCompactionPromptTokens = 151000
	update.AutoCompactionReserveTokens = 20000
	update.AutoCompactionTriggeredAt = "2026-12-10T00:00:01Z"
	update.AutoCompactionSourceModelCallID = "model-call-compact-2"
	return update
}

// metadataOldSyncConversationRecord 逐行复刻 HEAD 中的旧实现：
// CreateConversation 全量写入后再 UpdateConversationMeta 写 state。
// 这是测试内的对照 oracle，不参与产品构建。
func metadataOldSyncConversationRecord(store *ConversationFileStore, conversationID string, conversation *ConversationFile) error {
	if store == nil || conversation == nil {
		return nil
	}
	mode, err := parseModeAlias(conversation.Mode)
	if err != nil {
		return err
	}
	if _, err := store.CreateConversation(
		conversationID,
		mode,
		conversation.ParentConversationID,
		conversation.ParentToolCallID,
		conversation.RootConversationID,
	); err != nil {
		return err
	}
	_, err = store.UpdateConversationMeta(conversationID, func(item *ConversationFile) error {
		if item == nil {
			return nil
		}
		item.ConversationID = conversation.ConversationID
		item.RootConversationID = conversation.RootConversationID
		item.ParentConversationID = conversation.ParentConversationID
		item.ParentToolCallID = conversation.ParentToolCallID
		item.SubagentTypeName = conversation.SubagentTypeName
		item.Mode = conversation.Mode
		item.TokenDetailsUsedTokens = conversation.TokenDetailsUsedTokens
		item.TokenDetailsMaxTokens = conversation.TokenDetailsMaxTokens
		item.AutoCompactionPending = conversation.AutoCompactionPending
		item.AutoCompactionPromptTokens = conversation.AutoCompactionPromptTokens
		item.AutoCompactionReserveTokens = conversation.AutoCompactionReserveTokens
		item.AutoCompactionTriggeredAt = conversation.AutoCompactionTriggeredAt
		item.AutoCompactionSourceModelCallID = conversation.AutoCompactionSourceModelCallID
		item.ImportedTurnIDs = cloneByteSlices(conversation.ImportedTurnIDs)
		item.LatestRequestPrefix = cloneConversationRequestPrefix(conversation.LatestRequestPrefix)
		item.LastProviderCall = cloneConversationProviderCall(conversation.LastProviderCall)
		item.CreatedAt = conversation.CreatedAt
		item.UpdatedAt = conversation.UpdatedAt
		item.NextTurnSeq = conversation.NextTurnSeq
		item.NextEntrySeq = conversation.NextEntrySeq
		item.CurrentLoopID = conversation.CurrentLoopID
		item.CurrentLoopStatus = conversation.CurrentLoopStatus
		item.CurrentRequestID = conversation.CurrentRequestID
		item.CurrentTurnSeq = conversation.CurrentTurnSeq
		return nil
	})
	return err
}

func metadataModelInputCompile(t *testing.T, conversation *ConversationFile) CompiledConversation {
	t.Helper()
	compiler := NewPromptCompiler(NewHistoryProjector(), NewToolCatalog(), NewReminderInjector(), nil)
	compiled, err := compiler.Compile(
		conversation,
		agentv1.AgentMode_AGENT_MODE_AGENT,
		"最后一轮：重复文本",
		"test-model",
	)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	return compiled
}

// metadataCompareModelMessages 逐条逐序比较完整 modeladapter.Message。
// 比较字段：Role、Content、ContentParts（含图片 MIME/路径/数据）、
// ReasoningContent、ReasoningSignature、ReasoningSignatureSource、
// OpenAIResponsesReasoningID/Status/Summary、ReasoningOrigin、
// ToolCalls（ID/Index/Type/Function/Responses 元数据）、ToolCallID、Name、
// SourceTurnSeq。未做任何字段归一化。
func metadataCompareModelMessages(want, got []modeladapter.Message) error {
	if len(want) != len(got) {
		return fmt.Errorf("model message count mismatch: want %d, got %d", len(want), len(got))
	}
	for index := range want {
		if !reflect.DeepEqual(want[index], got[index]) {
			return fmt.Errorf(
				"model message %d mismatch:\n  want=%#v\n  got =%#v",
				index,
				want[index],
				got[index],
			)
		}
	}
	return nil
}

// metadataModelInputComparableState 生成 state 语义快照。
// 排除项及理由：
//   - CreatedAt/UpdatedAt：两个隔离 root 的 seed/写入时刻不同，不参与模型请求；
//   - AgentTranscriptsFolder：两个隔离 root 下的 transcript 路径天然不同；
//   - Entries 保留比较：A 的旧路径允许重写 context 字节，但条目语义必须一致。
func metadataModelInputComparableState(t *testing.T, conversation *ConversationFile) []byte {
	t.Helper()
	if conversation == nil {
		t.Fatalf("comparable state: conversation is nil")
	}
	comparable := cloneConversationFile(conversation)
	comparable.CreatedAt = time.Time{}
	comparable.UpdatedAt = time.Time{}
	comparable.AgentTranscriptsFolder = ""
	payload, err := json.Marshal(comparable)
	if err != nil {
		t.Fatalf("marshal comparable state: %v", err)
	}
	return payload
}

func metadataModelInputAssertNotVacuous(t *testing.T, messages []modeladapter.Message) {
	t.Helper()
	if len(messages) < 3 {
		t.Fatalf("model input is suspiciously short: %d messages", len(messages))
	}
	var hasSystem, hasImagePart bool
	toolCallIndex, toolResultIndex := -1, -1
	toolCallID, toolResultCallID := "", ""
	exactRepeatedUserMessages := 0
	for index, message := range messages {
		if message.Role == "system" {
			hasSystem = true
		}
		if len(message.ToolCalls) > 0 && toolCallIndex < 0 {
			toolCallIndex = index
			toolCallID = message.ToolCalls[0].ID
		}
		if message.Role == "tool" && toolResultIndex < 0 {
			toolResultIndex = index
			toolResultCallID = message.ToolCallID
		}
		if message.Role == "user" && strings.Contains(message.Content, "重复文本") {
			exactRepeatedUserMessages++
		}
		for _, part := range message.ContentParts {
			if part.Type != "image" {
				continue
			}
			if part.Image == nil || part.Image.MIMEType != "image/png" || len(part.Image.Data) == 0 {
				t.Fatalf("image content part was not preserved: %#v", part)
			}
			hasImagePart = true
		}
	}
	if !hasSystem {
		t.Fatalf("model input has no system message")
	}
	if toolCallIndex < 0 {
		t.Fatalf("model input has no assistant tool call")
	}
	if toolResultIndex < 0 {
		t.Fatalf("model input has no tool result message")
	}
	if toolCallIndex >= toolResultIndex {
		t.Fatalf("tool call/result order changed: tool call index=%d, result index=%d", toolCallIndex, toolResultIndex)
	}
	if strings.TrimSpace(toolCallID) == "" || toolCallID != toolResultCallID {
		t.Fatalf("tool call/result ID mismatch: call=%q result=%q", toolCallID, toolResultCallID)
	}
	if !hasImagePart {
		t.Fatalf("model input has no image content part (image fixture was not replayed)")
	}
	if exactRepeatedUserMessages < 2 {
		var userContents []string
		for _, message := range messages {
			if message.Role == "user" {
				userContents = append(userContents, message.Content)
			}
		}
		t.Fatalf("repeated user message coverage lost: count = %d, want >= 2; user contents=%q", exactRepeatedUserMessages, userContents)
	}
}

func TestMetadataFastPathPreservesModelInput(t *testing.T) {
	entries := metadataModelInputFixtureEntries(t)

	oldScenario := metadataModelInputSeed(t, entries)
	newScenario := metadataModelInputSeed(t, entries)

	if !reflect.DeepEqual(oldScenario.initial.Entries, newScenario.initial.Entries) {
		t.Fatalf("A/B seed entries differ:\n old=%#v\n new=%#v", oldScenario.initial.Entries, newScenario.initial.Entries)
	}
	oldInitialState := metadataModelInputComparableState(t, oldScenario.initial)
	newInitialState := metadataModelInputComparableState(t, newScenario.initial)
	if !bytes.Equal(oldInitialState, newInitialState) {
		t.Fatalf("A/B initial state differs beyond isolated paths/timestamps:\n old=%s\n new=%s", oldInitialState, newInitialState)
	}
	if oldScenario.initial.CurrentPlanText == "" || len(oldScenario.initial.CurrentTodos) == 0 {
		t.Fatalf("fixture plan/todo did not reach state: plan=%q todos=%d", oldScenario.initial.CurrentPlanText, len(oldScenario.initial.CurrentTodos))
	}

	oldObserver := &metadataSyncTestObserver{}
	oldScenario.store.observe = oldObserver.observe
	oldUpdate := metadataModelInputUpdate(oldScenario.initial)
	if err := metadataOldSyncConversationRecord(oldScenario.store, oldScenario.conversationID, oldUpdate); err != nil {
		t.Fatalf("old syncConversationRecord oracle error = %v", err)
	}
	if oldObserver.writeCount("conversation_context") == 0 {
		t.Fatalf("old path did not exercise its full context rewrite; oracle did not run")
	}

	newObserver := &metadataSyncTestObserver{}
	newScenario.store.observe = newObserver.observe
	newUpdate := metadataModelInputUpdate(newScenario.initial)
	if err := (&Service{store: newScenario.store}).syncConversationRecord(newScenario.conversationID, newUpdate); err != nil {
		t.Fatalf("new syncConversationRecord() error = %v", err)
	}
	if got := newObserver.writeCount("conversation_state"); got != 1 {
		t.Fatalf("new path conversation_state writes = %d, want 1", got)
	}
	if got := newObserver.writeCount("conversation_context"); got != 0 {
		t.Fatalf("new path conversation_context writes = %d, want 0", got)
	}
	if got := newObserver.writeCount("transcript"); got != 0 {
		t.Fatalf("new path transcript writes = %d, want 0", got)
	}
	metadataSyncAssertFileContent(t, newScenario.contextPath, newScenario.contextBytes)
	metadataSyncAssertFileContent(t, newScenario.transcriptPath, newScenario.transcriptBytes)

	oldLoaded, err := oldScenario.store.LoadConversation(oldScenario.conversationID)
	if err != nil || oldLoaded == nil {
		t.Fatalf("old LoadConversation() = (%v,%v)", oldLoaded, err)
	}
	newLoaded, err := newScenario.store.LoadConversation(newScenario.conversationID)
	if err != nil || newLoaded == nil {
		t.Fatalf("new LoadConversation() = (%v,%v)", newLoaded, err)
	}
	oldScenario.loaded = oldLoaded
	newScenario.loaded = newLoaded

	oldCompiled := metadataModelInputCompile(t, oldLoaded)
	newCompiled := metadataModelInputCompile(t, newLoaded)
	oldScenario.compiled = oldCompiled
	newScenario.compiled = newCompiled

	metadataModelInputAssertNotVacuous(t, oldCompiled.Messages)
	metadataModelInputAssertNotVacuous(t, newCompiled.Messages)

	if err := metadataCompareModelMessages(oldCompiled.Messages, newCompiled.Messages); err != nil {
		t.Fatalf("old/new model input diverged: %v", err)
	}
	if oldCompiled.StableMessageCount != newCompiled.StableMessageCount {
		t.Fatalf("stable message count diverged: old=%d new=%d", oldCompiled.StableMessageCount, newCompiled.StableMessageCount)
	}

	oldState := metadataModelInputComparableState(t, oldLoaded)
	newState := metadataModelInputComparableState(t, newLoaded)
	if !bytes.Equal(oldState, newState) {
		t.Fatalf("old/new state semantics diverged:\n old=%s\n new=%s", oldState, newState)
	}
	if !reflect.DeepEqual(oldScenario.initial.Entries, oldLoaded.Entries) {
		t.Fatalf("old path unexpectedly changed history entries:\n before=%#v\n after =%#v", oldScenario.initial.Entries, oldLoaded.Entries)
	}
	oldTodosBefore, err := json.Marshal(oldScenario.initial.CurrentTodos)
	if err != nil {
		t.Fatalf("marshal initial old todos: %v", err)
	}
	oldTodosAfter, err := json.Marshal(oldLoaded.CurrentTodos)
	if err != nil {
		t.Fatalf("marshal loaded old todos: %v", err)
	}
	if oldScenario.initial.CurrentPlanText != oldLoaded.CurrentPlanText || !bytes.Equal(oldTodosBefore, oldTodosAfter) {
		t.Fatalf(
			"old path unexpectedly changed plan/todo semantics: plan before=%q after=%q, todos before=%s after=%s",
			oldScenario.initial.CurrentPlanText,
			oldLoaded.CurrentPlanText,
			oldTodosBefore,
			oldTodosAfter,
		)
	}

	t.Logf(
		"compared %d messages; stable=%d; old context bytes changed=%t; new context/transcript bytes unchanged",
		len(oldCompiled.Messages),
		oldCompiled.StableMessageCount,
		!bytes.Equal(metadataSyncReadFile(t, oldScenario.contextPath), oldScenario.contextBytes),
	)

	t.Run("comparator_detects_reorder_of_old_messages", func(t *testing.T) {
		reordered := append([]modeladapter.Message(nil), oldCompiled.Messages...)
		if len(reordered) < 2 {
			t.Fatalf("need at least 2 messages to reorder, got %d", len(reordered))
		}
		reordered[0], reordered[1] = reordered[1], reordered[0]
		if err := metadataCompareModelMessages(oldCompiled.Messages, reordered); err == nil {
			t.Fatal("comparator did not detect reordered old-path messages")
		}
	})

	t.Run("comparator_detects_content_change_of_old_messages", func(t *testing.T) {
		changed := append([]modeladapter.Message(nil), oldCompiled.Messages...)
		changed[len(changed)-1].Content += "被篡改"
		if err := metadataCompareModelMessages(oldCompiled.Messages, changed); err == nil {
			t.Fatal("comparator did not detect changed old-path message content")
		}
	})
}

// TestModelInputComparatorDetectsReorder 是反空断言：内置比较器必须在
// 顺序交换、内容改动和条数变化时报告不一致，否则主测试可能空转通过。
func TestModelInputComparatorDetectsReorder(t *testing.T) {
	base := []modeladapter.Message{
		{Role: "system", Content: "system"},
		{Role: "user", Content: "重复文本"},
		{Role: "assistant", Content: "回答"},
	}

	t.Run("reorder", func(t *testing.T) {
		mutated := append([]modeladapter.Message(nil), base...)
		mutated[1], mutated[2] = mutated[2], mutated[1]
		if err := metadataCompareModelMessages(base, mutated); err == nil {
			t.Fatal("comparator did not detect reorder")
		}
	})

	t.Run("content_change", func(t *testing.T) {
		mutated := append([]modeladapter.Message(nil), base...)
		mutated[2].Content = "被篡改"
		if err := metadataCompareModelMessages(base, mutated); err == nil {
			t.Fatal("comparator did not detect content change")
		}
	})

	t.Run("missing_message", func(t *testing.T) {
		if err := metadataCompareModelMessages(base, base[:len(base)-1]); err == nil {
			t.Fatal("comparator did not detect missing message")
		}
	})

	t.Run("identical", func(t *testing.T) {
		if err := metadataCompareModelMessages(base, append([]modeladapter.Message(nil), base...)); err != nil {
			t.Fatalf("comparator rejected identical messages: %v", err)
		}
	})
}
