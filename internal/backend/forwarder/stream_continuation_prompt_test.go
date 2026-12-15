package forwarder

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/gen/agentv1"
	modeladapter "cursor/internal/backend/agent/model"
)

const continuationInstructionMarker = "Continue ONLY from the breakpoint"

type continuationPromptCaptureCompiler struct {
	continuationTestCompiler
	mu       sync.Mutex
	messages []modeladapter.Message
	tools    int
}

func (compiler *continuationPromptCaptureCompiler) Compile(conversation *ConversationFile, mode agentv1.AgentMode, latestUserText string, modelName string) (CompiledConversation, error) {
	compiled, err := compiler.continuationTestCompiler.Compile(conversation, mode, latestUserText, modelName)
	compiler.mu.Lock()
	compiler.messages = append([]modeladapter.Message(nil), compiled.Messages...)
	compiler.tools = len(compiled.Tools)
	compiler.mu.Unlock()
	return compiled, err
}

func (compiler *continuationPromptCaptureCompiler) snapshot() ([]modeladapter.Message, int) {
	compiler.mu.Lock()
	defer compiler.mu.Unlock()
	return append([]modeladapter.Message(nil), compiler.messages...), compiler.tools
}

func waitForProviderRequestCount(t *testing.T, provider *continuationTestProvider, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if provider.requestCount() >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("provider requests = %d, want at least %d", provider.requestCount(), want)
}

func loadConversationOrNil(t *testing.T, service *Service, conversationID string) *ConversationFile {
	t.Helper()
	conversation, err := service.store.LoadConversation(conversationID)
	if err != nil {
		return nil
	}
	return conversation
}

func assertNoPersistedContinuationPrompt(t *testing.T, service *Service, conversationID string) {
	t.Helper()
	conversation := loadConversationOrNil(t, service, conversationID)
	if conversation == nil {
		return
	}
	for _, entry := range conversation.Entries {
		if isStreamContinuationPromptContextEntry(entry) {
			t.Fatalf("legacy shape continuation prompt was persisted: %s", string(entry.Payload))
		}
		if strings.Contains(string(entry.Payload), continuationInstructionMarker) {
			t.Fatalf("continuation instruction leaked into persisted history: %s", string(entry.Payload))
		}
	}
}

func assertStreamContinuationNoResidue(t *testing.T, stream *ActiveStream) {
	t.Helper()
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.ContinuationParentText != "" || stream.ContinuationParentReasoning != "" {
		t.Fatalf("continuation parent text residue = %q", stream.ContinuationParentText)
	}
	if stream.ContinuationRemainderText != "" || stream.ContinuationRemainderReasoning != "" {
		t.Fatalf("continuation remainder residue text=%q reasoning=%q", stream.ContinuationRemainderText, stream.ContinuationRemainderReasoning)
	}
	if !stream.ContinuationDeadline.IsZero() || stream.ContinuationAbortReason != "" {
		t.Fatalf("continuation deadline/abort residue deadline=%v reason=%q", stream.ContinuationDeadline, stream.ContinuationAbortReason)
	}
	if stream.ContinuationPrompt != (streamContinuationPromptBinding{}) {
		t.Fatalf("continuation prompt binding residue = %+v", stream.ContinuationPrompt)
	}
}

// 显式开启续写时，只有续写 pass 的 provider 请求会追加一次操作指令：
// 指令在 Compile 之后、输出预算之前进入，tools 被禁用，proxy 请求带 turn/index 绑定，
// 且不写入持久历史；正常结束后不残留续写瞬时状态。
func TestStreamContinuationInjectsOneInstructionWithoutPersistingHistory(t *testing.T) {
	service, stream, provider, capture := continuationFixture(t, true)
	compiler := &continuationPromptCaptureCompiler{}
	service.compiler = compiler
	parentText := "Hello world from parent"
	childRemainder := " and the rest of the answer."
	provider.handler = func(_ context.Context, _ ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
		if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: parentText + childRemainder}); err != nil {
			return err
		}
		return sink(modeladapter.ModelEvent{
			Kind:         modeladapter.ModelEventKindTurnFinished,
			FinishReason: "stop",
			UsagePresent: true,
			InputTokens:  3,
			OutputTokens: 5,
		})
	}
	parentID := prepareTruncatedParent(t, service, stream, parentText)
	if err := service.handleProviderDoneEvent(stream, &streamProviderEvent{Token: 1, Done: true}); err != nil {
		t.Fatalf("parent handleProviderDoneEvent() error = %v", err)
	}
	waitForContinuationTurn(t, service, stream, parentID)
	if provider.requestCount() != 1 {
		t.Fatalf("provider requests = %d, want 1", provider.requestCount())
	}
	provider.mu.Lock()
	req := provider.requests[0]
	provider.mu.Unlock()

	if len(req.Tools) != 0 {
		t.Fatalf("child request advertised %d tools, want 0", len(req.Tools))
	}
	instructionCount := 0
	for _, message := range req.Messages {
		if strings.Contains(message.Content, continuationInstructionMarker) {
			instructionCount++
		}
	}
	if instructionCount != 1 {
		t.Fatalf("child request instruction count = %d, want 1", instructionCount)
	}
	last := req.Messages[len(req.Messages)-1]
	if !strings.Contains(last.Content, continuationInstructionMarker) || strings.TrimSpace(last.Role) != "user" {
		t.Fatalf("instruction is not the single trailing user message: %+v", last)
	}

	// Compile 现场不应包含指令：指令必须在 Compile 之后注入。
	compiledMessages, compiledTools := compiler.snapshot()
	if compiledTools == 0 {
		t.Fatal("test compiler did not advertise tools; cannot prove tools are disabled after Compile")
	}
	for _, message := range compiledMessages {
		if strings.Contains(message.Content, continuationInstructionMarker) {
			t.Fatalf("Compile already contained the continuation instruction: %+v", message)
		}
	}

	// 预算在注入之后计算：预算使用的 prompt 估算必须覆盖实际发送的消息。
	conversation := loadConversationOrNil(t, service, stream.ConversationID)
	usedTokens := int64(0)
	if conversation != nil {
		usedTokens = int64(conversation.TokenDetailsUsedTokens)
	}
	wantEstimate := estimateCompiledPromptTokens(CompiledConversation{Messages: req.Messages})
	if usedTokens > wantEstimate {
		wantEstimate = usedTokens
	}
	gotEstimate, ok := req.RequestKnobs["compiled_prompt_tokens_estimate"].(int64)
	if !ok {
		t.Fatalf("compiled_prompt_tokens_estimate = %#v", req.RequestKnobs["compiled_prompt_tokens_estimate"])
	}
	if gotEstimate != wantEstimate {
		t.Fatalf("budget prompt estimate = %d, want %d (instruction injected before budget)", gotEstimate, wantEstimate)
	}

	// 操作指令只存在于本次 provider 请求，不写入 context.json。
	assertNoPersistedContinuationPrompt(t, service, stream.ConversationID)
	assertStreamContinuationNoResidue(t, stream)

	injected := capturedEventByName(t, capture, "stream_continuation_prompt_injected")
	payload, _ := injected.Payload.Data.(map[string]any)
	if fmt.Sprint(payload["turn_seq"]) != fmt.Sprint(stream.TurnSeq) {
		t.Fatalf("injected turn_seq = %#v, want %d", payload["turn_seq"], stream.TurnSeq)
	}
	if fmt.Sprint(payload["continuation_index"]) != "1" {
		t.Fatalf("injected continuation_index = %#v, want 1", payload["continuation_index"])
	}
	if payload["source"] != promptContextSourceStreamContinuation {
		t.Fatalf("injected source = %#v", payload["source"])
	}
	if payload["tools_disabled"] != true && fmt.Sprint(payload["tools_disabled"]) != "true" {
		t.Fatalf("injected tools_disabled = %#v", payload["tools_disabled"])
	}
}

// 取消续写流后，指令既不写入持久历史，也不留下瞬时续写状态。
func TestStreamContinuationInstructionClearedOnCancel(t *testing.T) {
	service, stream, provider, _ := continuationFixture(t, true)
	release := make(chan struct{})
	finished := make(chan struct{})
	provider.handler = func(_ context.Context, _ ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
		defer close(finished)
		<-release
		if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "late child text"}); err != nil {
			return err
		}
		return sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, FinishReason: "stop"})
	}
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	parentID := prepareTruncatedParent(t, service, stream, "Hello world from parent")
	if err := service.handleProviderDoneEvent(stream, &streamProviderEvent{Token: 1, Done: true}); err != nil {
		t.Fatalf("parent handleProviderDoneEvent() error = %v", err)
	}
	waitForProviderRequestCount(t, provider, 1)
	assertNoPersistedContinuationPrompt(t, service, stream.ConversationID)

	if err := service.broker.Cancel(stream.RequestID, "canceled by test"); err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
	stream.mu.Lock()
	status := stream.Status
	current := stream.CurrentModelCallID
	stream.mu.Unlock()
	if status != StreamStatusCanceled {
		t.Fatalf("stream status = %s, want canceled", status)
	}
	if current == parentID {
		t.Fatal("continuation child never started")
	}
	assertStreamContinuationNoResidue(t, stream)
	assertNoPersistedContinuationPrompt(t, service, stream.ConversationID)

	close(release)
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("provider handler did not finish after cancel")
	}
}

// 兼容读取：解码旧条目时只按 source 排除，未知或畸形载荷保持原样。
func TestStreamContinuationPromptEntryDetectionUsesSourceOnly(t *testing.T) {
	t.Parallel()
	matching := newPromptContextEntry(1, "request-1", newPromptContextMessage(
		promptContextSourceStreamContinuation,
		modeladapter.Message{Role: "user", Content: "anything"},
		true,
	))
	if !isStreamContinuationPromptContextEntry(matching) {
		t.Fatal("source-based detection missed stream_continuation entry")
	}
	textMatching := newPromptContextEntry(1, "request-1", newPromptContextMessage(
		promptContextSourceSelectedCursorCommands,
		modeladapter.Message{Role: "user", Content: continuationInstructionMarker},
		true,
	))
	if isStreamContinuationPromptContextEntry(textMatching) {
		t.Fatal("detection matched text instead of source")
	}
	malformed := HistoryEntry{Kind: "prompt_context", Payload: json.RawMessage(`{"source":`)}
	if isStreamContinuationPromptContextEntry(malformed) {
		t.Fatal("malformed payload must be preserved, not dropped")
	}
	otherKind := HistoryEntry{Kind: "assistant_text", Payload: matching.Payload}
	if isStreamContinuationPromptContextEntry(otherKind) {
		t.Fatal("non prompt_context entry was misclassified")
	}
}
