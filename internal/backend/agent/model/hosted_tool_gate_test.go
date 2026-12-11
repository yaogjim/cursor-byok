package modeladapter

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestOpenAIProviderHostedToolRiskInFinalBody(t *testing.T) {
	tests := []struct {
		name string
		body map[string]any
		want bool
	}{
		{name: "no body", body: nil, want: false},
		{name: "no tools", body: map[string]any{"model": "gpt-test"}, want: false},
		{name: "function tool", body: map[string]any{"tools": []any{map[string]any{"type": "function", "name": "Read"}}}, want: false},
		{name: "empty type", body: map[string]any{"tools": []any{map[string]any{"type": " ", "name": "Read"}}}, want: false},
		{name: "hosted web search", body: map[string]any{"tools": []any{map[string]any{"type": "web_search"}}}, want: true},
		{name: "hosted image generation", body: map[string]any{"tools": []any{map[string]any{"type": "image_generation"}}}, want: true},
		{name: "non-string type", body: map[string]any{"tools": []any{map[string]any{"type": json.Number("1")}}}, want: true},
		{name: "non-object tool", body: map[string]any{"tools": []any{"web_search"}}, want: true},
		{name: "tools not array", body: map[string]any{"tools": map[string]any{"type": "web_search"}}, want: true},
		{name: "tools malformed string", body: map[string]any{"tools": `[{"type":"web_search"}]`}, want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := openAIProviderHostedToolRiskInBody(test.body); got != test.want {
				t.Fatalf("risk = %v, want %v for %#v", got, test.want, test.body)
			}
		})
	}
}

func TestAnthropicProviderHostedToolRiskInFinalBody(t *testing.T) {
	tests := []struct {
		name string
		body map[string]any
		want bool
	}{
		{name: "no body", body: nil, want: false},
		{name: "no tools", body: map[string]any{"model": "claude-test"}, want: false},
		{name: "client function without type", body: map[string]any{"tools": []any{map[string]any{"name": "Read"}}}, want: false},
		{name: "client function type", body: map[string]any{"tools": []any{map[string]any{"type": "function", "name": "Read"}}}, want: false},
		{name: "client custom type", body: map[string]any{"tools": []any{map[string]any{"type": "custom", "name": "Read"}}}, want: false},
		{name: "server web search", body: map[string]any{"tools": []any{map[string]any{"type": "web_search_20250305", "name": "web_search"}}}, want: true},
		{name: "server bash", body: map[string]any{"tools": []any{map[string]any{"type": "bash_20250124", "name": "bash"}}}, want: true},
		{name: "non-string type", body: map[string]any{"tools": []any{map[string]any{"type": true}}}, want: true},
		{name: "non-object tool", body: map[string]any{"tools": []any{"web_search"}}, want: true},
		{name: "tools not array", body: map[string]any{"tools": "web_search"}, want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := anthropicProviderHostedToolRiskInBody(test.body); got != test.want {
				t.Fatalf("risk = %v, want %v for %#v", got, test.want, test.body)
			}
		})
	}
}

func TestOpenAIResponsesFunctionToolsOnlyRecoversOnce(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	hashes := make([]string, 0, 2)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		hits++
		current := hits
		hashes = append(hashes, fmt.Sprintf("%x", sha256.Sum256(body)))
		mu.Unlock()

		writer.Header().Set("Content-Type", "text/event-stream")
		if current == 1 {
			_, _ = io.WriteString(writer, "event: message")
			return
		}
		_, _ = io.WriteString(writer, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp-1\",\"model\":\"gpt-test\",\"status\":\"completed\",\"output_text\":\"done\"}}\n\n")
	}))
	defer server.Close()

	diagnostics := &StreamDiagnostics{}
	adapter := &OpenAIAdapter{client: server.Client()}
	events := make([]ModelEvent, 0, 4)
	err := adapter.Stream(context.Background(), StreamRequest{
		RequestID:         "request-1",
		RunID:             "run-1",
		ModelCallID:       "model-call-1",
		BaseURL:           server.URL,
		APIKey:            "test-key",
		ProviderModelID:   "gpt-test",
		OpenAIEndpoint:    "/v1/responses",
		Messages:          []Message{{Role: "user", Content: "hello"}},
		Tools:             []json.RawMessage{json.RawMessage(`{"type":"function","function":{"name":"Read","parameters":{"type":"object"}}}`)},
		MaxTokens:         128,
		StreamDiagnostics: diagnostics,
	}, func(event ModelEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatalf("stream failed: %v", err)
	}
	mu.Lock()
	gotHits := hits
	gotHashes := append([]string(nil), hashes...)
	mu.Unlock()
	if gotHits != 2 {
		t.Fatalf("hits = %d, want 2", gotHits)
	}
	if len(gotHashes) != 2 || gotHashes[0] != gotHashes[1] {
		t.Fatalf("recovery request bodies differ: %#v", gotHashes)
	}
	assertOpenAIEventKindCount(t, events, ModelEventKindTextDelta, 1)
	assertOpenAIEventKindCount(t, events, ModelEventKindTurnFinished, 1)
	snapshot := diagnostics.Snapshot()
	if snapshot.StreamRecoveryAttempts != 1 || snapshot.HostedToolPresent || snapshot.HostedItemObserved {
		t.Fatalf("snapshot = %#v", snapshot)
	}
}

func TestOpenAIChatExtraParamsHostedToolBlocksRecovery(t *testing.T) {
	hits := 0
	var actualTools any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		hits++
		actualTools = payload["tools"]
		writer.Header().Set("Content-Type", "text/event-stream")
		if hits == 1 {
			// 14 字节、无 data 行：Chat 路径可恢复截断，但托管工具门禁必须先阻断。
			_, _ = io.WriteString(writer, "event: message")
			return
		}
		_, _ = io.WriteString(writer, "data: {\"model\":\"gpt-test\",\"choices\":[{\"delta\":{\"content\":\"hello\"},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = io.WriteString(writer, "data: [DONE]\n\n")
	}))
	defer server.Close()

	diagnostics := &StreamDiagnostics{}
	adapter := &OpenAIAdapter{client: server.Client()}
	err := adapter.Stream(context.Background(), StreamRequest{
		RequestID:                "request-1",
		RunID:                    "run-1",
		ModelCallID:              "model-call-1",
		BaseURL:                  server.URL,
		APIKey:                   "test-key",
		ProviderModelID:          "gpt-test",
		OpenAIEndpoint:           "/v1/chat/completions",
		Messages:                 []Message{{Role: "user", Content: "hello"}},
		Tools:                    []json.RawMessage{json.RawMessage(`{"type":"function","function":{"name":"Read","parameters":{"type":"object"}}}`)},
		MaxTokens:                128,
		OpenAIExtraParamsEnabled: true,
		OpenAIExtraParamsJSON:    `{"tools":[{"type":"web_search"}]}`,
		StreamDiagnostics:        diagnostics,
	}, func(ModelEvent) error { return nil })
	if err == nil {
		t.Fatal("expected truncated error when Chat final body contains hosted tool")
	}
	if hits != 1 {
		t.Fatalf("hits = %d, want 1", hits)
	}
	tools, ok := actualTools.([]any)
	if !ok || len(tools) != 1 {
		t.Fatalf("actual tools = %#v", actualTools)
	}
	tool, ok := tools[0].(map[string]any)
	if !ok || tool["type"] != "web_search" {
		t.Fatalf("actual tool = %#v", tools[0])
	}
	snapshot := diagnostics.Snapshot()
	if !snapshot.HostedToolPresent || snapshot.StreamRecoveryAttempts != 0 {
		t.Fatalf("snapshot = %#v", snapshot)
	}
}
