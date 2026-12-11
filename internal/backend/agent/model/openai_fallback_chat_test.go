package modeladapter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	legacyruntime "cursor/internal/runtime"
)

// 通过真实 FallbackAwareRouter → Router → OpenAIAdapter 链路验证：
// primary 429 后 fallback 到 Chat endpoint 的 DeepSeek 渠道，
// 工具历史回放保留 assistant/tool 配对并显式携带空 reasoning_content，流式输出完成。
// 该测试只证明本地 mock 链的请求构造与路由行为，不代表真实 DeepSeek 服务恢复。
func TestFallbackHTTP429ToDeepSeekChatReplaysToolHistory(t *testing.T) {
	primary, primaryHits := startOpenAIScript(t, []httpScriptStep{{status: http.StatusTooManyRequests}})

	type capturedRequest struct {
		path string
		body []byte
	}
	captured := make(chan capturedRequest, 1)
	fallbackServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			http.Error(writer, "read body failed", http.StatusBadRequest)
			return
		}
		select {
		case captured <- capturedRequest{path: request.URL.Path, body: body}:
		default:
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, `data: {"choices":[{"delta":{"content":"OK"},"finish_reason":"stop"}]}`, "\n\n")
		fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer fallbackServer.Close()

	const callID = "call_probe"
	plan := &legacyruntime.ChannelPlan{
		Channels: []legacyruntime.ResolvedChannel{
			openaiHTTPChannel("primary", primary),
			{
				ID:              "deepseek-chat",
				Provider:        "openai",
				BaseURL:         fallbackServer.URL,
				APIKey:          "test-key",
				Model:           "deepseek-v4-flash",
				OpenAIEndpoint:  "/v1/chat/completions",
				ReasoningEffort: "xhigh",
			},
		},
		FallbackEnabled: true,
		MaxHttpAttempts: 5,
		MaxWaitSeconds:  8,
	}

	request := fallbackHTTPRequest()
	request.ReasoningEffort = "high"
	request.MaxTokens = 256
	request.Messages = []Message{
		{Role: "user", Content: "Call probe once, then reply OK."},
		{Role: "assistant", ToolCalls: []ToolCallDescriptor{{
			ID: callID, Type: "function", Function: ToolCallFunctionShape{Name: "probe", Arguments: "{}"},
		}}},
		{Role: "tool", ToolCallID: callID, Content: "OK"},
	}

	events := make([]ModelEvent, 0, 8)
	if err := newHTTPFallbackRouter(plan, fallbackTestRetry()).Stream(context.Background(), request, func(event ModelEvent) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatalf("fallback should complete: %v", err)
	}

	if primaryHits.Load() == 0 {
		t.Fatal("primary channel was never called")
	}
	var received capturedRequest
	select {
	case received = <-captured:
	default:
		t.Fatal("fallback channel did not receive the request")
	}
	if received.path != "/v1/chat/completions" {
		t.Fatalf("fallback path = %q, want /v1/chat/completions", received.path)
	}

	var body struct {
		Messages []struct {
			Role             string               `json:"role"`
			ToolCalls        []ToolCallDescriptor `json:"tool_calls"`
			ToolCallID       string               `json:"tool_call_id"`
			ReasoningContent *string              `json:"reasoning_content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(received.body, &body); err != nil {
		t.Fatalf("decode fallback request: %v", err)
	}
	if len(body.Messages) != 3 {
		t.Fatalf("fallback messages = %d, want 3: %s", len(body.Messages), received.body)
	}
	assistant := body.Messages[1]
	if assistant.Role != "assistant" || len(assistant.ToolCalls) != 1 ||
		assistant.ToolCalls[0].ID != callID || assistant.ToolCalls[0].Function.Name != "probe" ||
		assistant.ToolCalls[0].Function.Arguments != "{}" {
		t.Fatalf("assistant tool history not preserved: %+v", assistant)
	}
	if assistant.ReasoningContent == nil || *assistant.ReasoningContent != "" {
		t.Fatalf("assistant reasoning_content = %v, want explicit empty string", assistant.ReasoningContent)
	}
	tool := body.Messages[2]
	if tool.Role != "tool" || tool.ToolCallID != callID {
		t.Fatalf("tool result pairing not preserved: %+v", tool)
	}

	assertOpenAIEventKindCount(t, events, ModelEventKindTurnFinished, 1)
	finished := firstOpenAIEventForTest(events, ModelEventKindTurnFinished)
	if finished == nil || finished.FinishReason != "stop" {
		t.Fatalf("finish reason = %v, want stop", finished)
	}
	var text strings.Builder
	for _, event := range events {
		if event.Kind == ModelEventKindTextDelta {
			text.WriteString(event.Text)
		}
	}
	if strings.TrimSpace(text.String()) != "OK" {
		t.Fatalf("fallback text = %q, want OK", text.String())
	}
}

// deepSeekHostRewriteTransport 只在传输层把发往 DeepSeek 官方 host 的请求
// 重写到本地捕获服务器；渠道 baseURL 仍保持 https://api.deepseek.com，
// 以便验证 shouldReplayDeepSeekPlainReasoning 在真实路由链路中的判定输入。
type deepSeekHostRewriteTransport struct {
	target *url.URL
	base   http.RoundTripper
}

func (transport *deepSeekHostRewriteTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if !strings.EqualFold(request.URL.Hostname(), "api.deepseek.com") {
		return transport.base.RoundTrip(request)
	}
	cloned := request.Clone(request.Context())
	cloned.URL.Scheme = transport.target.Scheme
	cloned.URL.Host = transport.target.Host
	return transport.base.RoundTrip(cloned)
}

// 通过真实 FallbackAwareRouter → Router → OpenAIAdapter 链路验证：
// primary 429 后 fallback 到 DeepSeek 官方 /v1/responses（渠道 baseURL 保持
// https://api.deepseek.com），历史 assistant 的非空明文 ReasoningContent
// 应以 reasoning_text item 回放，且不得携带 encrypted_content，流式输出完成。
func TestFallbackHTTP429ToDeepSeekResponsesReplaysPlainReasoningText(t *testing.T) {
	primary, primaryHits := startOpenAIScript(t, []httpScriptStep{{status: http.StatusTooManyRequests}})
	primaryChannel := openaiHTTPChannel("primary-responses", primary)
	primaryChannel.OpenAIEndpoint = "/v1/responses"

	type capturedRequest struct {
		path string
		body []byte
	}
	captured := make(chan capturedRequest, 1)
	fallbackServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			http.Error(writer, "read body failed", http.StatusBadRequest)
			return
		}
		select {
		case captured <- capturedRequest{path: request.URL.Path, body: body}:
		default:
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, `data: {"type":"response.completed","response":{"id":"resp_probe","status":"completed","output_text":"OK"}}`, "\n\n")
		fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer fallbackServer.Close()
	parsed, err := url.Parse(fallbackServer.URL)
	if err != nil {
		t.Fatalf("parse fallback server url: %v", err)
	}

	const callID = "call_probe"
	plan := &legacyruntime.ChannelPlan{
		Channels: []legacyruntime.ResolvedChannel{
			primaryChannel,
			{
				ID:              "deepseek-responses",
				Provider:        "openai",
				BaseURL:         "https://api.deepseek.com",
				APIKey:          "test-key",
				Model:           "deepseek-v4-flash",
				OpenAIEndpoint:  "/v1/responses",
				ReasoningEffort: "xhigh",
			},
		},
		FallbackEnabled: true,
		MaxHttpAttempts: 5,
		MaxWaitSeconds:  8,
	}

	router := newHTTPFallbackRouter(plan, fallbackTestRetry())
	adapter, ok := router.underlying.openai.(*OpenAIAdapter)
	if !ok {
		t.Fatalf("unexpected openai adapter type %T", router.underlying.openai)
	}
	adapter.client = &http.Client{Transport: &deepSeekHostRewriteTransport{target: parsed, base: http.DefaultTransport}}

	request := fallbackHTTPRequest()
	request.MaxTokens = 256
	request.Messages = []Message{
		{Role: "user", Content: "Call probe once, then reply OK."},
		{Role: "assistant", ReasoningContent: "synthetic reasoning", ToolCalls: []ToolCallDescriptor{{
			ID: callID, Type: "function", Function: ToolCallFunctionShape{Name: "probe", Arguments: "{}"},
		}}},
		{Role: "tool", ToolCallID: callID, Content: "OK"},
	}

	events := make([]ModelEvent, 0, 8)
	if err := router.Stream(context.Background(), request, func(event ModelEvent) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatalf("fallback should complete: %v", err)
	}
	if primaryHits.Load() == 0 {
		t.Fatal("primary channel was never called")
	}
	var received capturedRequest
	select {
	case received = <-captured:
	default:
		t.Fatal("fallback channel did not receive the request")
	}
	if received.path != "/v1/responses" {
		t.Fatalf("fallback path = %q, want /v1/responses", received.path)
	}

	var payload struct {
		Input []map[string]any `json:"input"`
	}
	if err := json.Unmarshal(received.body, &payload); err != nil {
		t.Fatalf("decode fallback request: %v", err)
	}
	var reasoningItem map[string]any
	hasFunctionCall := false
	hasToolOutput := false
	for _, item := range payload.Input {
		switch item["type"] {
		case "reasoning":
			if reasoningItem == nil {
				reasoningItem = item
			}
		case "function_call":
			if item["call_id"] == callID && item["name"] == "probe" {
				hasFunctionCall = true
			}
		case "function_call_output":
			if item["call_id"] == callID {
				hasToolOutput = true
			}
		}
	}
	if reasoningItem == nil {
		t.Fatalf("fallback request missing reasoning item: %s", received.body)
	}
	content, ok := reasoningItem["content"].([]any)
	if !ok || len(content) != 1 {
		t.Fatalf("reasoning content = %#v, want one reasoning_text part", reasoningItem["content"])
	}
	part, ok := content[0].(map[string]any)
	if !ok || part["type"] != "reasoning_text" || part["text"] != "synthetic reasoning" {
		t.Fatalf("reasoning part = %#v, want reasoning_text %q", content[0], "synthetic reasoning")
	}
	if _, exists := reasoningItem["encrypted_content"]; exists {
		t.Fatalf("DeepSeek reasoning item must not carry encrypted_content: %#v", reasoningItem)
	}
	if !hasFunctionCall || !hasToolOutput {
		t.Fatalf("tool history pairing missing: function_call=%v function_call_output=%v (%s)", hasFunctionCall, hasToolOutput, received.body)
	}

	assertOpenAIEventKindCount(t, events, ModelEventKindTurnFinished, 1)
	var text strings.Builder
	for _, event := range events {
		if event.Kind == ModelEventKindTextDelta {
			text.WriteString(event.Text)
		}
	}
	if strings.TrimSpace(text.String()) != "OK" {
		t.Fatalf("fallback text = %q, want OK", text.String())
	}
}
