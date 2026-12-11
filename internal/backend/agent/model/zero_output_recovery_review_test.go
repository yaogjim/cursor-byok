package modeladapter

// 本文件是独立复核（2026-12-10）的对抗性测试。
// 修复后这些用例统一断言“存在托管工具/托管 output item 时只发一次请求”，
// 实际请求体检查保留为额外断言，防止门禁被最终序列化请求体绕过。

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

func reviewToolsContainType(t *testing.T, tools any, wantType string) bool {
	t.Helper()
	items, ok := tools.([]any)
	if !ok {
		t.Fatalf("request tools type = %T, want []any", tools)
	}
	for _, item := range items {
		tool, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if tool["type"] == wantType {
			return true
		}
	}
	return false
}

func TestReviewResponsesExtraParamsHostedToolBlocksRecovery(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	hashes := make([]string, 0, 2)
	requestTools := make([]any, 0, 2)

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

		mu.Lock()
		hits++
		current := hits
		hashes = append(hashes, fmt.Sprintf("%x", sha256.Sum256(body)))
		requestTools = append(requestTools, payload["tools"])
		mu.Unlock()

		writer.Header().Set("Content-Type", "text/event-stream")
		if current == 1 {
			// 14 字节、无 data 行；模拟现场“有字节但零 ModelEvent”。
			_, _ = io.WriteString(writer, "event: message")
			return
		}
		_, _ = io.WriteString(writer, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp-1\",\"model\":\"gpt-test\",\"status\":\"completed\",\"output_text\":\"done\"}}\n\n")
	}))
	defer server.Close()

	diagnostics := &StreamDiagnostics{}
	adapter := &OpenAIAdapter{client: server.Client()}
	err := adapter.Stream(context.Background(), StreamRequest{
		RequestID:       "request-1",
		RunID:           "run-1",
		ModelCallID:     "model-call-1",
		BaseURL:         server.URL,
		APIKey:          "test-key",
		ProviderModelID: "gpt-test",
		OpenAIEndpoint:  "/v1/responses",
		Messages:        []Message{{Role: "user", Content: "hello"}},
		Tools: []json.RawMessage{
			json.RawMessage(`{"type":"function","function":{"name":"Read","parameters":{"type":"object"}}}`),
		},
		MaxTokens:                128,
		OpenAIExtraParamsEnabled: true,
		// 通过 extra params 覆盖最终请求体，把托管 web_search 工具注入实际发出的请求。
		OpenAIExtraParamsJSON: `{"tools":[{"type":"web_search"}]}`,
		StreamDiagnostics:     diagnostics,
	}, func(ModelEvent) error { return nil })
	if err == nil {
		t.Fatal("expected truncated error when hosted tool blocks recovery")
	}

	mu.Lock()
	gotHits := hits
	gotHashes := append([]string(nil), hashes...)
	gotTools := append([]any(nil), requestTools...)
	mu.Unlock()

	// 门禁按最终请求体判定：extra params 注入的 web_search 必须阻断恢复。
	if gotHits != 1 {
		t.Fatalf("hits = %d, want 1 (hosted tool must block recovery)", gotHits)
	}
	if len(gotTools) != 1 || !reviewToolsContainType(t, gotTools[0], "web_search") {
		t.Fatalf("actual request tools do not contain hosted web_search: %#v", gotTools)
	}
	if len(gotHashes) != 1 {
		t.Fatalf("unexpected recovery request bodies: %#v", gotHashes)
	}
	if snapshot := diagnostics.Snapshot(); snapshot.StreamRecoveryAttempts != 0 || snapshot.RecoveryTrigger != "" || !snapshot.HostedToolPresent {
		t.Fatalf("diagnostics = %#v", snapshot)
	}
	t.Logf("extra params injected hosted web_search; zero-event raw-byte recovery was blocked")
}

func TestReviewAnthropicExtraParamsHostedToolBlocksRecovery(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	hashes := make([]string, 0, 2)
	requestTools := make([]any, 0, 2)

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

		mu.Lock()
		hits++
		current := hits
		hashes = append(hashes, fmt.Sprintf("%x", sha256.Sum256(body)))
		requestTools = append(requestTools, payload["tools"])
		mu.Unlock()

		writer.Header().Set("Content-Type", "text/event-stream")
		if current == 1 {
			_, _ = io.WriteString(writer, "event: message")
			return
		}
		_, _ = io.WriteString(writer, "event: content_block_delta\n")
		_, _ = io.WriteString(writer, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hello\"}}\n\n")
		_, _ = io.WriteString(writer, "event: message_stop\n")
		_, _ = io.WriteString(writer, "data: {\"type\":\"message_stop\"}\n\n")
	}))
	defer server.Close()

	diagnostics := &StreamDiagnostics{}
	req := anthropicTestRequest(server.URL)
	req.AnthropicExtraParamsEnabled = true
	// Anthropic server tool：由 provider 执行，不是客户端函数工具。
	req.AnthropicExtraParamsJSON = `{"tools":[{"type":"web_search_20250305","name":"web_search","max_uses":1}]}`
	req.StreamDiagnostics = diagnostics

	adapter := &AnthropicAdapter{client: server.Client()}
	if err := adapter.Stream(context.Background(), req, func(ModelEvent) error { return nil }); err == nil {
		t.Fatal("expected truncated error when hosted server tool blocks recovery")
	}

	mu.Lock()
	gotHits := hits
	gotHashes := append([]string(nil), hashes...)
	gotTools := append([]any(nil), requestTools...)
	mu.Unlock()

	// 门禁按最终请求体判定：Anthropic server tool 必须阻断恢复。
	if gotHits != 1 {
		t.Fatalf("hits = %d, want 1 (hosted server tool must block recovery)", gotHits)
	}
	if len(gotTools) != 1 || !reviewToolsContainType(t, gotTools[0], "web_search_20250305") {
		t.Fatalf("actual request tools do not contain Anthropic server tool: %#v", gotTools)
	}
	if len(gotHashes) != 1 {
		t.Fatalf("unexpected recovery request bodies: %#v", gotHashes)
	}
	if snapshot := diagnostics.Snapshot(); snapshot.StreamRecoveryAttempts != 0 || snapshot.RecoveryTrigger != "" || !snapshot.HostedToolPresent {
		t.Fatalf("diagnostics = %#v", snapshot)
	}
	t.Logf("Anthropic extra params injected provider-hosted web_search tool; zero-event raw-byte recovery was blocked")
}

func TestReviewResponsesUnrequestedHostedItemBlocksRecovery(t *testing.T) {
	var mu sync.Mutex
	hits := 0

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		hits++
		current := hits
		mu.Unlock()

		writer.Header().Set("Content-Type", "text/event-stream")
		if current == 1 {
			// 请求里没有托管工具，但响应流出现了 web_search_call item；
			// 适配器对未知 item 类型走 default 分支，不产生 ModelEvent。
			_, _ = io.WriteString(writer, "data: {\"type\":\"response.output_item.added\",\"output_index\":0,\"item\":{\"type\":\"web_search_call\",\"id\":\"ws_1\",\"status\":\"in_progress\"}}\n\n")
			return
		}
		_, _ = io.WriteString(writer, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp-1\",\"model\":\"gpt-test\",\"status\":\"completed\",\"output_text\":\"done\"}}\n\n")
	}))
	defer server.Close()

	diagnostics := &StreamDiagnostics{}
	adapter := &OpenAIAdapter{client: server.Client()}
	err := adapter.Stream(context.Background(), StreamRequest{
		RequestID:       "request-1",
		RunID:           "run-1",
		ModelCallID:     "model-call-1",
		BaseURL:         server.URL,
		APIKey:          "test-key",
		ProviderModelID: "gpt-test",
		OpenAIEndpoint:  "/v1/responses",
		Messages:        []Message{{Role: "user", Content: "hello"}},
		Tools: []json.RawMessage{
			json.RawMessage(`{"type":"function","function":{"name":"Read","parameters":{"type":"object"}}}`),
		},
		MaxTokens:         128,
		StreamDiagnostics: diagnostics,
	}, func(ModelEvent) error { return nil })
	if err == nil {
		t.Fatal("expected truncated error when hosted tool blocks recovery")
	}

	mu.Lock()
	gotHits := hits
	mu.Unlock()
	if gotHits != 1 {
		t.Fatalf("hits = %d, want 1 (hosted output item must block recovery)", gotHits)
	}
	snapshot := diagnostics.Snapshot()
	if snapshot.StreamRecoveryAttempts != 0 || snapshot.RecoveryTrigger != "" {
		t.Fatalf("diagnostics = %#v", snapshot)
	}
	if !snapshot.HostedItemObserved || snapshot.HostedToolPresent {
		t.Fatalf("hosted item/tool flags = %#v", snapshot)
	}
	if snapshot.LastSSEEventType != "response.output_item.added" {
		t.Fatalf("last SSE type = %q, want response.output_item.added", snapshot.LastSSEEventType)
	}
	if snapshot.PreRecoverySSEType != "" {
		t.Fatalf("pre-recovery SSE type = %q, want empty without recovery", snapshot.PreRecoverySSEType)
	}
	t.Logf("provider-reported web_search_call item blocked zero-event raw-byte recovery")
}

func TestReviewZeroByteRecoveryNowBlockedByHostedToolRisk(t *testing.T) {
	calls := 0
	diagnostics := &StreamDiagnostics{}
	// 直接调用 L2 时没有适配器重建 body；显式写入“最终请求体含托管工具”的事实。
	diagnostics.RecordProviderHostedToolPresence(true)
	req := StreamRequest{
		BaseURL:                      "https://api.openai.com/v1",
		OpenAIEndpoint:               "/v1/responses",
		OpenAIImageGenerationEnabled: true,
		Messages:                     []Message{{Role: "user", Content: "generate an image of a cat"}},
		Tools:                        []json.RawMessage{generateImageToolJSON()},
		StreamDiagnostics:            diagnostics,
	}
	err := runStreamWithZeroEventRecovery(context.Background(), req, func(ModelEvent) error { return nil }, func(context.Context, StreamRequest, func(ModelEvent) error) error {
		calls++
		return &StreamTruncatedError{Provider: "openai"}
	})
	if err == nil {
		t.Fatal("expected truncated error")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1: zero-byte L2 recovery is now also blocked by the hosted-tool gate", calls)
	}
	if snapshot := diagnostics.Snapshot(); !snapshot.HostedToolPresent || snapshot.StreamRecoveryAttempts != 0 {
		t.Fatalf("snapshot = %#v", snapshot)
	}
}

func TestReviewZeroBytePreEventHostedToolBlocksRetry(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	requestTools := make([]any, 0, 2)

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

		mu.Lock()
		hits++
		current := hits
		requestTools = append(requestTools, payload["tools"])
		mu.Unlock()

		writer.Header().Set("Content-Type", "text/event-stream")
		if current == 1 {
			// 200 + 零字节 + EOF：由 retryingStreamBody 的 L1 预事件重发处理，
			// 该路径在 runStreamWithZeroEventRecovery 的托管工具门禁之前执行。
			return
		}
		_, _ = io.WriteString(writer, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp-1\",\"model\":\"gpt-test\",\"status\":\"completed\",\"output_text\":\"done\"}}\n\n")
	}))
	defer server.Close()

	diagnostics := &StreamDiagnostics{}
	adapter := &OpenAIAdapter{client: server.Client()}
	events := make([]ModelEvent, 0, 4)
	err := adapter.Stream(context.Background(), StreamRequest{
		RequestID:                    "request-1",
		RunID:                        "run-1",
		ModelCallID:                  "model-call-1",
		BaseURL:                      server.URL,
		APIKey:                       "test-key",
		ProviderModelID:              "gpt-test",
		OpenAIEndpoint:               "/v1/responses",
		Messages:                     []Message{{Role: "user", Content: "generate an image of a cat"}},
		Tools:                        []json.RawMessage{generateImageToolJSON()},
		MaxTokens:                    128,
		OpenAIImageGenerationEnabled: true,
		StreamDiagnostics:            diagnostics,
	}, func(event ModelEvent) error {
		events = append(events, event)
		return nil
	})
	if err == nil {
		t.Fatal("expected truncated error when L1 hosted tool retry is suppressed")
	}

	mu.Lock()
	gotHits := hits
	gotTools := append([]any(nil), requestTools...)
	mu.Unlock()

	if gotHits != 1 {
		t.Fatalf("hits = %d, want 1 (L1 zero-byte retry must honor hosted tool gate)", gotHits)
	}
	if len(gotTools) != 1 || !reviewToolsContainType(t, gotTools[0], "image_generation") {
		t.Fatalf("actual request tools do not contain injected image_generation: %#v", gotTools)
	}
	textDeltas := 0
	for _, event := range events {
		if event.Kind == ModelEventKindTextDelta {
			textDeltas++
		}
	}
	if textDeltas != 0 {
		t.Fatalf("text deltas = %d, want 0 (no retry request)", textDeltas)
	}
	snapshot := diagnostics.Snapshot()
	if snapshot.StreamRecoveryAttempts != 0 || snapshot.RecoveryTrigger != "" {
		t.Fatalf("diagnostics = %#v, want no recovery", snapshot)
	}
	if !snapshot.HostedToolPresent || snapshot.RetrySuppressionReason != "hosted_tool_present" {
		t.Fatalf("hosted suppression = %#v", snapshot)
	}
	t.Logf("L1 zero-byte pre-event retry was suppressed because the final request contained provider-hosted image_generation")
}
