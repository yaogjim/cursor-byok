package forwarder

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"cursor/gen/agentv1"
	modeladapter "cursor/internal/backend/agent/model"
	"google.golang.org/protobuf/encoding/protojson"
)

func realContinuationCompiler() *DefaultPromptCompiler {
	return NewPromptCompiler(NewHistoryProjector(), NewToolCatalog(), NewReminderInjector(), nil)
}

func compileContinuationConversation(t *testing.T, service *Service, stream *ActiveStream) (*ConversationFile, CompiledConversation) {
	t.Helper()
	conversation, _, _, err := service.snapshotCheckpointConversation(stream)
	if err != nil {
		t.Fatalf("snapshotCheckpointConversation() error = %v", err)
	}
	compiled, err := service.compiler.Compile(conversation, agentv1.AgentMode_AGENT_MODE_AGENT, "hello", "default")
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	return conversation, compiled
}

func continuationInstructionCount(messages []modeladapter.Message) int {
	count := 0
	for _, message := range messages {
		if strings.Contains(message.Content, continuationInstructionMarker) {
			count++
		}
	}
	return count
}

func assertSingleTrailingContinuationInstruction(t *testing.T, compiled CompiledConversation) {
	t.Helper()
	if count := continuationInstructionCount(compiled.Messages); count != 1 {
		t.Fatalf("continuation instruction count = %d, want 1", count)
	}
	last := compiled.Messages[len(compiled.Messages)-1]
	if !strings.Contains(last.Content, continuationInstructionMarker) || strings.TrimSpace(last.Role) != "user" {
		t.Fatalf("instruction is not the single trailing user message: %+v", last)
	}
	if len(compiled.Tools) != 0 {
		t.Fatalf("continuation request advertised %d tools, want 0", len(compiled.Tools))
	}
}

// 真实 compiler 下，续写重试的每一次 freshly compiled 请求都必须各自拿到恰好一个操作指令，
// 且 tools 被禁用；不能因为上一次请求已注入（或复用同一 model_call_id）而提前返回裸请求。
func TestStreamContinuationRetryInjectsPromptPerCompiledRequest(t *testing.T) {
	service, stream, _ := testCheckpointBlobProjection(t)
	service.compiler = realContinuationCompiler()

	stream.mu.Lock()
	stream.ContinuationIndex = 1
	stream.ContinuationParentText = "Hello world from parent"
	stream.ContinuationOverlapWindow = 2048
	stream.mu.Unlock()

	conversation, firstCompile := compileContinuationConversation(t, service, stream)
	if len(firstCompile.Tools) == 0 {
		t.Fatal("real compiler advertised no tools; cannot prove continuation disables them")
	}
	if continuationInstructionCount(firstCompile.Messages) != 0 {
		t.Fatal("Compile() already contained the continuation instruction")
	}

	// 第一次 provider pass。
	first := service.applyStreamContinuationInstruction(stream, firstCompile, stream.TurnSeq, "model-call-retry")
	assertSingleTrailingContinuationInstruction(t, first)

	stream.mu.Lock()
	binding := stream.ContinuationPrompt
	stream.mu.Unlock()
	if binding.TurnSeq != stream.TurnSeq || binding.Index != 1 || binding.ModelCallID != "model-call-retry" {
		t.Fatalf("instruction binding = %+v, want turn=%d index=1 model_call=model-call-retry", binding, stream.TurnSeq)
	}

	// 模拟同 turn 重试：重新 Compile（fresh compile），复用同一 model_call_id。
	retryCompile, err := service.compiler.Compile(conversation, agentv1.AgentMode_AGENT_MODE_AGENT, "hello", "default")
	if err != nil {
		t.Fatalf("retry Compile() error = %v", err)
	}
	if len(retryCompile.Tools) == 0 {
		t.Fatal("retry compile advertised no tools before injection; cannot prove tools are disabled per request")
	}
	retried := service.applyStreamContinuationInstruction(stream, retryCompile, stream.TurnSeq, "model-call-retry")
	assertSingleTrailingContinuationInstruction(t, retried)
	if got := continuationInstructionCount(retried.Messages[:len(retryCompile.Messages)]); got != 0 {
		t.Fatalf("retry compile prefix carried %d instructions, want 0", got)
	}
}

func testSecondTurnUserEntry(t *testing.T) HistoryEntry {
	t.Helper()
	payload, err := protojson.Marshal(&agentv1.UserMessage{Text: "second question", MessageId: "message-2"})
	if err != nil {
		t.Fatalf("marshal second user message: %v", err)
	}
	return HistoryEntry{
		Seq:       3,
		TurnSeq:   2,
		RequestID: "request-2",
		Role:      "user",
		Kind:      "user_message",
		Payload:   payload,
	}
}

// 真实 compiler 下，下一轮不受续写影响：tools 恢复、请求中不含操作指令，且此前消息保持为稳定前缀。
func TestStreamContinuationNextTurnRestoresToolsAndKeepsPrefix(t *testing.T) {
	service, stream, _ := testCheckpointBlobProjection(t)
	service.compiler = realContinuationCompiler()

	stream.mu.Lock()
	stream.ContinuationIndex = 1
	stream.ContinuationParentText = "Hello world from parent"
	stream.ContinuationOverlapWindow = 2048
	stream.mu.Unlock()

	conversation, firstCompile := compileContinuationConversation(t, service, stream)
	injected := service.applyStreamContinuationInstruction(stream, firstCompile, stream.TurnSeq, "model-call-turn-1")
	assertSingleTrailingContinuationInstruction(t, injected)

	// 新 turn 落盘后 broker 会清空续写诊断字段（见 next 测试），这里直接构造下一轮状态。
	stream.mu.Lock()
	stream.TurnSeq = 2
	stream.ContinuationIndex = 0
	stream.mu.Unlock()

	nextConversation := cloneConversationFile(conversation)
	nextConversation.Entries = append(nextConversation.Entries, testSecondTurnUserEntry(t))
	nextConversation.NextEntrySeq = 4
	nextConversation.NextTurnSeq = 3
	nextCompile, err := service.compiler.Compile(nextConversation, agentv1.AgentMode_AGENT_MODE_AGENT, "second question", "default")
	if err != nil {
		t.Fatalf("next turn Compile() error = %v", err)
	}

	if len(nextCompile.Tools) == 0 {
		t.Fatal("next turn advertised no tools, want restored tool catalog")
	}
	if count := continuationInstructionCount(nextCompile.Messages); count != 0 {
		t.Fatalf("next turn carried %d continuation instructions, want 0", count)
	}
	if len(nextCompile.Messages) <= len(firstCompile.Messages) {
		t.Fatalf("next turn messages = %d, want more than previous %d", len(nextCompile.Messages), len(firstCompile.Messages))
	}
	prefix := nextCompile.Messages[:len(firstCompile.Messages)]
	if !reflect.DeepEqual(prefix, firstCompile.Messages) {
		t.Fatalf("next turn prefix changed:\nprev=%+v\nnext=%+v", firstCompile.Messages, prefix)
	}
	// 注入只发生在请求尾部，不能改写稳定前缀。
	if !reflect.DeepEqual(injected.Messages[:len(firstCompile.Messages)], firstCompile.Messages) {
		t.Fatal("continuation injection rewrote the compiled prefix")
	}
}

func seedStreamContinuationDiagnostics(stream *ActiveStream, status StreamStatus) {
	stream.mu.Lock()
	stream.Status = status
	stream.ContinuationIndex = 1
	stream.ContinuationSpawned = true
	stream.ContinuedFromModelCallID = "model-call-parent"
	stream.ContinuationParentText = "partial answer"
	stream.ContinuationParentReasoning = "reasoning"
	stream.ContinuationOverlapWindow = 2048
	stream.ContinuationOverlapResolved = true
	stream.ContinuationOverlapMismatch = true
	stream.ContinuationRemainderText = "remainder"
	stream.ContinuationRemainderReasoning = "remainder reasoning"
	stream.ContinuationNewVisibleBytes = 12
	stream.ContinuationDeadline = time.Now().UTC().Add(time.Minute)
	stream.ContinuationAbortReason = "abort"
	stream.ContinuationPrompt = streamContinuationPromptBinding{
		TurnSeq:     1,
		Index:       1,
		ModelCallID: "model-call-child",
		Key:         "stream_continuation_prompt:1:request-1:1",
	}
	stream.mu.Unlock()
}

func assertStreamContinuationDiagnosticsCleared(t *testing.T, stream *ActiveStream) {
	t.Helper()
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.ContinuationIndex != 0 || stream.ContinuationSpawned || stream.ContinuedFromModelCallID != "" {
		t.Fatalf("continuation index/spawned/source residue = %d/%v/%q", stream.ContinuationIndex, stream.ContinuationSpawned, stream.ContinuedFromModelCallID)
	}
	if stream.ContinuationParentText != "" || stream.ContinuationParentReasoning != "" || stream.ContinuationOverlapWindow != 0 ||
		stream.ContinuationOverlapResolved || stream.ContinuationOverlapMismatch {
		t.Fatalf("continuation parent/overlap residue: %+v", stream)
	}
	if stream.ContinuationRemainderText != "" || stream.ContinuationRemainderReasoning != "" || stream.ContinuationNewVisibleBytes != 0 {
		t.Fatalf("continuation remainder residue text=%q reasoning=%q bytes=%d", stream.ContinuationRemainderText, stream.ContinuationRemainderReasoning, stream.ContinuationNewVisibleBytes)
	}
	if !stream.ContinuationDeadline.IsZero() || stream.ContinuationAbortReason != "" {
		t.Fatalf("continuation deadline/abort residue deadline=%v reason=%q", stream.ContinuationDeadline, stream.ContinuationAbortReason)
	}
	if stream.ContinuationPrompt != (streamContinuationPromptBinding{}) {
		t.Fatalf("continuation prompt binding residue = %+v", stream.ContinuationPrompt)
	}
}

// broker 复用既有流承载新 turn 时，必须清空上一轮续写诊断字段，避免新轮次被误判为续写。
func TestBrokerOpenStreamNewTurnClearsContinuationDiagnostics(t *testing.T) {
	broker := NewStreamBroker()
	stream, err := broker.OpenStream("request-reuse", "conversation-1", 1, "default", "default", agentv1.AgentMode_AGENT_MODE_AGENT, "first question")
	if err != nil {
		t.Fatalf("OpenStream(turn 1) error = %v", err)
	}
	seedStreamContinuationDiagnostics(stream, StreamStatusStreaming)

	reused, err := broker.OpenStream("request-reuse", "conversation-1", 2, "default", "default", agentv1.AgentMode_AGENT_MODE_AGENT, "second question")
	if err != nil {
		t.Fatalf("OpenStream(turn 2) error = %v", err)
	}
	if reused != stream {
		t.Fatal("OpenStream did not reuse the existing stream")
	}
	assertStreamContinuationDiagnosticsCleared(t, stream)
	if stream.TurnSeq != 2 {
		t.Fatalf("reused stream turn_seq = %d, want 2", stream.TurnSeq)
	}

	// 同一 turn 的断线重连（流仍非终态）必须保留续写状态，不能被误清。
	seedStreamContinuationDiagnostics(stream, StreamStatusStreaming)
	if _, err := broker.OpenStream("request-reuse", "conversation-1", 2, "default", "default", agentv1.AgentMode_AGENT_MODE_AGENT, "second question"); err != nil {
		t.Fatalf("OpenStream(reconnect) error = %v", err)
	}
	stream.mu.Lock()
	index := stream.ContinuationIndex
	parentText := stream.ContinuationParentText
	stream.mu.Unlock()
	if index != 1 || parentText == "" {
		t.Fatalf("same-turn reconnect cleared continuation state index=%d parent=%q", index, parentText)
	}

	// 终态流被同一 turn 重新打开（失败后 resume）同样必须清空，不能沿用旧续写状态。
	seedStreamContinuationDiagnostics(stream, StreamStatusFailed)
	if _, err := broker.OpenStream("request-reuse", "conversation-1", 2, "default", "default", agentv1.AgentMode_AGENT_MODE_AGENT, "second question"); err != nil {
		t.Fatalf("OpenStream(resume failed) error = %v", err)
	}
	assertStreamContinuationDiagnosticsCleared(t, stream)
}

// 续写 provider pass 失败后，瞬时状态与指令绑定必须清理，且不写入持久历史。
func TestStreamContinuationFailureClearsTransientAndBinding(t *testing.T) {
	service, stream, provider, _ := continuationFixture(t, true)
	service.compiler = realContinuationCompiler()
	provider.handler = func(context.Context, ProviderRequest, func(modeladapter.ModelEvent) error) error {
		return fmt.Errorf("provider boom")
	}

	parentID := prepareTruncatedParent(t, service, stream, "Hello world from parent")
	if err := service.handleProviderDoneEvent(stream, &streamProviderEvent{Token: 1, Done: true}); err != nil {
		t.Fatalf("parent handleProviderDoneEvent() error = %v", err)
	}
	waitForContinuationTurn(t, service, stream, parentID)

	stream.mu.Lock()
	status := stream.Status
	childID := stream.CurrentModelCallID
	stream.mu.Unlock()
	if status != StreamStatusFailed {
		t.Fatalf("stream status = %s, want failed", status)
	}
	if childID == parentID {
		t.Fatal("continuation child never started")
	}
	assertStreamContinuationNoResidue(t, stream)
	assertNoPersistedContinuationPrompt(t, service, stream.ConversationID)
}
