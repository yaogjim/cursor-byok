package forwarder

import (
	"strings"
	"testing"

	modeladapter "cursor/internal/backend/agent/model"
)

const (
	legacyContinuationPromptCanary = "legacy continuation breakpoint canary"
	keptPromptContextCanary        = "keep selected cursor commands context"
)

func legacyContinuationPromptConversation(t *testing.T) *ConversationFile {
	t.Helper()
	legacy := newPromptContextEntry(1, "request-1", newPromptContextMessage(
		promptContextSourceStreamContinuation,
		modeladapter.Message{Role: "user", Content: legacyContinuationPromptCanary},
		true,
	))
	kept := newPromptContextEntry(1, "request-1", newPromptContextMessage(
		promptContextSourceSelectedCursorCommands,
		modeladapter.Message{Role: "user", Content: keptPromptContextCanary},
		true,
	))
	return &ConversationFile{
		ConversationID:     "conversation-1",
		RootConversationID: "conversation-1",
		Mode:               "agent",
		NextTurnSeq:        2,
		NextEntrySeq:       5,
		Entries: []HistoryEntry{
			testCheckpointUserEntry(t),
			legacy,
			kept,
			newAssistantTextEntry(1, "request-1", "hi", "", ""),
		},
	}
}

// 普通 prompt 投影必须按结构化 source 排除旧的 stream_continuation 条目，
// 不能靠正文文字匹配，也不能连带丢弃其他 prompt_context 或普通消息。
func TestProjectPromptReplayExcludesLegacyStreamContinuationPrompt(t *testing.T) {
	t.Parallel()
	conversation := legacyContinuationPromptConversation(t)
	messages, err := NewHistoryProjector().ProjectPromptReplay(conversation)
	if err != nil {
		t.Fatalf("ProjectPromptReplay() error = %v", err)
	}
	assertContinuationPromptProjection(t, messages)
}

// 原生回放（保存正文与 native root）同样只按 source 排除旧条目。
func TestNativeReplayExcludesLegacyStreamContinuationPrompt(t *testing.T) {
	t.Parallel()
	conversation := legacyContinuationPromptConversation(t)
	messages, err := nativeCheckpointMessages(conversation)
	if err != nil {
		t.Fatalf("nativeCheckpointMessages() error = %v", err)
	}
	assertContinuationPromptProjection(t, messages)

	graph := newCheckpointBlobGraph()
	if _, err := encodeNativeCheckpointRootItems(conversation, graph); err != nil {
		t.Fatalf("encodeNativeCheckpointRootItems() error = %v", err)
	}
	joined := string(joinNativeBlobData(graph))
	if strings.Contains(joined, legacyContinuationPromptCanary) {
		t.Fatalf("native root replay leaked legacy continuation prompt: %s", joined)
	}
	if !strings.Contains(joined, keptPromptContextCanary) {
		t.Fatalf("native root replay dropped other prompt context: %s", joined)
	}
}

func joinNativeBlobData(graph *checkpointBlobGraph) []byte {
	joined := make([]byte, 0, 256)
	for _, blob := range graph.list() {
		joined = append(joined, blob.Data...)
		joined = append(joined, '\n')
	}
	return joined
}

// 兼容性：旧续写指令不进入压缩归档正文，但仍计入 total，保持压缩源计数与布局校验一致。
func TestNativeArchiveTotalsKeepLegacyContinuationPromptCount(t *testing.T) {
	t.Parallel()
	conversation := legacyContinuationPromptConversation(t)
	status, total, err := nativeCoreMessagesFromCanonicalPrefix(conversation.Entries, 0, len(conversation.Entries), nil)
	if err != nil {
		t.Fatalf("nativeCoreMessagesFromCanonicalPrefix() error = %v", err)
	}
	want := ordinaryPromptCountInPrefix(conversation.Entries, 0, len(conversation.Entries))
	if int32(total) != want {
		t.Fatalf("native archive total = %d, want ordinary prompt count %d", total, want)
	}
	if len(status) != total-1 {
		t.Fatalf("native archive messages = %d, want total-excluded = %d", len(status), total-1)
	}
}

func assertContinuationPromptProjection(t *testing.T, messages []modeladapter.Message) {
	t.Helper()
	sawKept := false
	sawUser := false
	sawAssistant := false
	for _, message := range messages {
		if strings.Contains(message.Content, legacyContinuationPromptCanary) {
			t.Fatalf("legacy continuation prompt leaked: %+v", message)
		}
		if strings.Contains(message.Content, keptPromptContextCanary) {
			sawKept = true
		}
		if message.Role == "user" && strings.Contains(message.Content, "hello") {
			sawUser = true
		}
		if message.Role == "assistant" && strings.Contains(message.Content, "hi") {
			sawAssistant = true
		}
	}
	if !sawKept {
		t.Fatal("other prompt_context facts were dropped")
	}
	if !sawUser || !sawAssistant {
		t.Fatalf("user/assistant facts dropped: user=%v assistant=%v", sawUser, sawAssistant)
	}
}
