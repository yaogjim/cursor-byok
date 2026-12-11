package modeladapter

import (
	"context"
	"net/http"
	"strings"
	"testing"

	legacyruntime "cursor/internal/runtime"
)

// 历史 reasoning 诊断只统计数量与字节长度，必须与可回放条件一致：
// TrimSpace 后非空的 assistant ReasoningContent 才计入。
func TestAnalyzeFallbackHistoryReasoningCountsPlainReasoningLengths(t *testing.T) {
	messages := []Message{
		{Role: "user", Content: "hi"},
		{Role: "assistant", ReasoningContent: "abc"},
		{Role: "tool", ToolCallID: "call_1", Content: "ok"},
		{Role: "assistant", ReasoningContent: "   "},
		{Role: "assistant", ReasoningContent: "长推理"},
		{Role: "assistant", ReasoningContent: ""},
	}

	stats := analyzeFallbackHistoryReasoning(messages)

	if stats.Messages != len(messages) {
		t.Fatalf("messages = %d, want %d", stats.Messages, len(messages))
	}
	if stats.AssistantMessages != 4 {
		t.Fatalf("assistant messages = %d, want 4", stats.AssistantMessages)
	}
	if stats.PlainReasoningMessages != 2 {
		t.Fatalf("plain reasoning messages = %d, want 2 (whitespace-only must not count)", stats.PlainReasoningMessages)
	}
	wantBytes := len("abc") + len("长推理")
	if stats.PlainReasoningBytes != wantBytes {
		t.Fatalf("plain reasoning bytes = %d, want %d", stats.PlainReasoningBytes, wantBytes)
	}
	if stats.PlainReasoningMaxBytes != len("长推理") {
		t.Fatalf("plain reasoning max bytes = %d, want %d", stats.PlainReasoningMaxBytes, len("长推理"))
	}
}

// fallback 渠道尝试事件必须携带历史明文 reasoning 的安全长度指标，
// 且任何字段都不得包含 reasoning 正文。
func TestFallbackAttemptRecordsHistoryReasoningLengthsWithoutContent(t *testing.T) {
	sink := installFallbackSink(t)
	primary, _ := startOpenAIScript(t, []httpScriptStep{{status: http.StatusTooManyRequests}})
	candidate, _ := startOpenAIScript(t, []httpScriptStep{{status: http.StatusOK}})
	plan := &legacyruntime.ChannelPlan{
		Channels: []legacyruntime.ResolvedChannel{
			openaiHTTPChannel("ch-a", primary),
			openaiHTTPChannel("ch-b", candidate),
		},
		FallbackEnabled: true,
		MaxHttpAttempts: 5,
		MaxWaitSeconds:  8,
	}

	const reasoning = "synthetic reasoning"
	request := fallbackHTTPRequest()
	request.Messages = []Message{
		{Role: "user", Content: "Call probe once, then reply OK."},
		{Role: "assistant", ReasoningContent: reasoning, ToolCalls: []ToolCallDescriptor{{
			ID: "call_probe", Type: "function", Function: ToolCallFunctionShape{Name: "probe", Arguments: "{}"},
		}}},
		{Role: "tool", ToolCallID: "call_probe", Content: "OK"},
	}

	if err := newHTTPFallbackRouter(plan, fallbackTestRetry()).Stream(context.Background(), request, func(ModelEvent) error {
		return nil
	}); err != nil {
		t.Fatalf("fallback should complete: %v", err)
	}

	event := fallbackAttemptByChannel(t, sink.named("provider_fallback_attempt"), "ch-a")
	requireFallbackIntField(t, event, "history_messages", 3)
	requireFallbackIntField(t, event, "history_assistant_messages", 1)
	requireFallbackIntField(t, event, "history_plain_reasoning_messages", 1)
	requireFallbackIntField(t, event, "history_plain_reasoning_bytes", len(reasoning))
	requireFallbackIntField(t, event, "history_plain_reasoning_max_bytes", len(reasoning))

	for key, value := range event.Fields {
		if text, ok := value.(string); ok && strings.Contains(text, reasoning) {
			t.Fatalf("field %q leaks reasoning content: %q", key, text)
		}
	}
}
