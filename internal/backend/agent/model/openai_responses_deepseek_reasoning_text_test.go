package modeladapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// responsesCaptureTransport 把发往目标 host 的请求重写到本地 httptest，
// 便于在保持 BaseURL host 语义（例如 api.deepseek.com）的同时捕获请求体。
type responsesCaptureTransport struct {
	target *url.URL
	base   http.RoundTripper
}

func (transport *responsesCaptureTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	cloned := request.Clone(request.Context())
	cloned.URL.Scheme = transport.target.Scheme
	cloned.URL.Host = transport.target.Host
	return transport.base.RoundTrip(cloned)
}

func runResponsesCaptureRequest(t *testing.T, targetBaseURL string, request StreamRequest) []byte {
	t.Helper()
	captured := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, incoming *http.Request) {
		body, err := io.ReadAll(incoming.Body)
		if err != nil {
			http.Error(writer, "read body failed", http.StatusBadRequest)
			return
		}
		select {
		case captured <- body:
		default:
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, `data: {"type":"response.completed","response":{"id":"resp_probe","status":"completed","output_text":"OK"}}`, "\n\n")
		fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer server.Close()

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}
	request.BaseURL = targetBaseURL
	request.APIKey = "test-key"
	request.OpenAIEndpoint = "/v1/responses"
	request.Stream = true
	adapter := &OpenAIAdapter{client: &http.Client{Transport: &responsesCaptureTransport{target: parsed, base: http.DefaultTransport}}}
	if err := adapter.Stream(context.Background(), request, func(ModelEvent) error { return nil }); err != nil {
		t.Fatalf("stream failed: %v", err)
	}
	select {
	case body := <-captured:
		return body
	default:
		t.Fatal("request not captured")
	}
	return nil
}

func findReasoningReplayItem(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var request struct {
		Input []map[string]any `json:"input"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	for _, item := range request.Input {
		if item["type"] == "reasoning" {
			return item
		}
	}
	return nil
}

// 目标为 DeepSeek Responses 时，跨渠道 assistant 工具历史的明文 reasoning
// 应回放为 reasoning_text item。探针确认 DeepSeek 拒绝空 reasoning_text，
// 因此没有非空明文 reasoning 的工具历史不回放 reasoning item。
func TestOpenAIResponsesDeepSeekReplaysPlainReasoningText(t *testing.T) {
	const callID = "call_probe"
	tests := []struct {
		name             string
		reasoningContent string
		wantText         string
		wantReplay       bool
	}{
		{name: "plain reasoning content", reasoningContent: "synthetic reasoning", wantText: "synthetic reasoning", wantReplay: true},
		{name: "padded reasoning content", reasoningContent: "  padded reasoning  ", wantText: "  padded reasoning  ", wantReplay: true},
		{name: "tool call without reasoning", reasoningContent: "", wantReplay: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			body := runResponsesCaptureRequest(t, "https://api.deepseek.com", StreamRequest{
				ProviderModelID: "deepseek-v4-flash",
				ReasoningEffort: "xhigh",
				MaxTokens:       1024,
				Tools:           []json.RawMessage{json.RawMessage(`{"type":"function","function":{"name":"probe","description":"Returns OK.","parameters":{"type":"object","properties":{},"additionalProperties":false}}}`)},
				Messages: []Message{
					{Role: "user", Content: "Call probe once, then reply OK."},
					{Role: "assistant", ReasoningContent: test.reasoningContent, ToolCalls: []ToolCallDescriptor{{
						ID: callID, Type: "function", Function: ToolCallFunctionShape{Name: "probe", Arguments: "{}"},
					}}},
					{Role: "tool", ToolCallID: callID, Content: "OK"},
				},
			})
			item := findReasoningReplayItem(t, body)
			if !test.wantReplay {
				if item != nil {
					t.Fatalf("empty reasoning must not produce a reasoning item (DeepSeek rejects empty reasoning_text): %#v", item)
				}
				return
			}
			if item == nil {
				t.Fatalf("missing reasoning replay item: %s", body)
			}
			content, ok := item["content"].([]any)
			if !ok || len(content) != 1 {
				t.Fatalf("reasoning content = %#v, want one reasoning_text part", item["content"])
			}
			part, ok := content[0].(map[string]any)
			if !ok || part["type"] != "reasoning_text" || part["text"] != test.wantText {
				t.Fatalf("reasoning part = %#v, want reasoning_text %q", content[0], test.wantText)
			}
			if _, exists := item["encrypted_content"]; exists {
				t.Fatalf("DeepSeek reasoning item must not carry encrypted_content: %#v", item)
			}
			if summary, ok := item["summary"].([]any); !ok || len(summary) != 0 {
				t.Fatalf("reasoning summary = %#v, want empty array", item["summary"])
			}
		})
	}
}

// OpenAI Responses 目标必须保持 encrypted reasoning 回放，且不得改成明文 reasoning_text。
func TestOpenAIResponsesEncryptedReasoningReplayUnchanged(t *testing.T) {
	const callID = "call_probe"
	body := runResponsesCaptureRequest(t, "https://api.openai.com", StreamRequest{
		ProviderModelID: "gpt-5.6",
		ReasoningEffort: "high",
		MaxTokens:       1024,
		Messages: []Message{
			{Role: "user", Content: "Call probe once, then reply OK."},
			{Role: "assistant", ReasoningSignature: "encrypted-blob", ReasoningSignatureSource: ReasoningSignatureSourceOpenAIResponses,
				ToolCalls: []ToolCallDescriptor{{ID: callID, Type: "function", Function: ToolCallFunctionShape{Name: "probe", Arguments: "{}"}}}},
			{Role: "tool", ToolCallID: callID, Content: "OK"},
		},
	})
	item := findReasoningReplayItem(t, body)
	if item == nil || item["encrypted_content"] != "encrypted-blob" {
		t.Fatalf("encrypted reasoning replay changed: %#v (%s)", item, body)
	}
	if bytes.Contains(body, []byte(`"reasoning_text"`)) {
		t.Fatalf("OpenAI target must not use plain reasoning_text: %s", body)
	}
}

// 相邻的两个 assistant 轮次若明文 reasoning 相同，去重 key 必须包含
// tool call ID（或消息稳定序号），否则第二个 reasoning item 会被错误吞掉。
func TestOpenAIResponsesDeepSeekReasoningKeySeparatesToolCallTurns(t *testing.T) {
	messages := []Message{
		{Role: "user", Content: "Call probe twice."},
		{Role: "assistant", ReasoningContent: "same reasoning", ToolCalls: []ToolCallDescriptor{{
			ID: "call_1", Type: "function", Function: ToolCallFunctionShape{Name: "probe", Arguments: "{}"},
		}}},
		{Role: "assistant", ReasoningContent: "same reasoning", ToolCalls: []ToolCallDescriptor{{
			ID: "call_2", Type: "function", Function: ToolCallFunctionShape{Name: "probe", Arguments: "{}"},
		}}},
	}
	_, items, err := normalizeOpenAIResponsesInputForTarget(messages, true)
	if err != nil {
		t.Fatalf("normalize input: %v", err)
	}
	reasoningTexts := make([]string, 0, 2)
	for _, item := range items {
		if item["type"] != "reasoning" {
			continue
		}
		content, ok := item["content"].([]map[string]any)
		if !ok || len(content) != 1 {
			t.Fatalf("reasoning content = %#v, want one reasoning_text part", item["content"])
		}
		text, _ := content[0]["text"].(string)
		reasoningTexts = append(reasoningTexts, text)
	}
	if len(reasoningTexts) != 2 {
		t.Fatalf("reasoning items = %d %#v, want 2 (same plaintext in different tool call turns must both replay)", len(reasoningTexts), reasoningTexts)
	}
	for _, text := range reasoningTexts {
		if text != "same reasoning" {
			t.Fatalf("reasoning text = %q, want %q", text, "same reasoning")
		}
	}
}
