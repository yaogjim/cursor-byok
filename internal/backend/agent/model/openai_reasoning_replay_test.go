package modeladapter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// 刻画跨渠道历史不含目标原生 reasoning 时，两条路径当前发出的请求差异。
// 本地服务只捕获请求，不代表 DeepSeek 接受任何一种格式。
func TestOpenAIDeepSeekToolHistoryReasoningReplayGap(t *testing.T) {
	const callID = "call_probe"
	messages := []Message{
		{Role: "user", Content: "Call probe, then reply OK."},
		{Role: "assistant", ToolCalls: []ToolCallDescriptor{{
			ID: callID, Type: "function", Function: ToolCallFunctionShape{Name: "probe", Arguments: "{}"},
		}}},
		{Role: "tool", ToolCallID: callID, Content: "OK"},
	}

	for _, path := range []string{"/v1/responses", "/v1/chat/completions"} {
		t.Run(path, func(t *testing.T) {
			type capturedRequest struct {
				path string
				body []byte
			}
			captured := make(chan capturedRequest, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				payload, err := io.ReadAll(r.Body)
				if err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				select {
				case captured <- capturedRequest{path: r.URL.Path, body: payload}:
				default:
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if path == "/v1/responses" {
					fmt.Fprint(w, `data: {"type":"response.completed","response":{"id":"resp_probe","status":"completed","output_text":"OK"}}`, "\n\n")
				} else {
					fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"OK"},"finish_reason":"stop"}]}`, "\n\n")
				}
				fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer server.Close()

			adapter := NewOpenAIAdapterWithClient(server.Client())
			if err := adapter.Stream(t.Context(), StreamRequest{
				BaseURL: server.URL, APIKey: "test-key", ProviderModelID: "deepseek-v4-flash",
				OpenAIEndpoint: path, ReasoningEffort: "high", Messages: messages, MaxTokens: 128,
			}, func(ModelEvent) error { return nil }); err != nil {
				t.Fatalf("发送合成请求失败：%v", err)
			}
			var request capturedRequest
			select {
			case request = <-captured:
			default:
				t.Fatal("未捕获到适配器发出的请求")
			}
			if request.path != path {
				t.Fatalf("请求路径 = %q，预期 %q", request.path, path)
			}
			var body struct {
				Input    []map[string]any `json:"input"`
				Messages []struct {
					Role             string               `json:"role"`
					ToolCalls        []ToolCallDescriptor `json:"tool_calls"`
					ToolCallID       string               `json:"tool_call_id"`
					ReasoningContent *string              `json:"reasoning_content"`
				} `json:"messages"`
			}
			if err := json.Unmarshal(request.body, &body); err != nil {
				t.Fatalf("无法解码请求：%v", err)
			}
			if path == "/v1/responses" {
				if len(body.Input) != 3 || body.Input[1]["type"] != "function_call" || body.Input[2]["type"] != "function_call_output" ||
					body.Input[1]["call_id"] != callID || body.Input[2]["call_id"] != callID {
					t.Fatalf("Responses 未保留配对的工具历史：%s", request.body)
				}
				if bytes.Contains(request.body, []byte(`"reasoning_text"`)) {
					t.Fatal("Responses 已包含 reasoning_text，当前序列化缺口证据不再成立")
				}
				t.Log("已保留 function_call / function_call_output，但缺少 reasoning 回放项及 reasoning_text")
				return
			}
			if len(body.Messages) != 3 || body.Messages[1].Role != "assistant" || body.Messages[2].Role != "tool" ||
				len(body.Messages[1].ToolCalls) != 1 || body.Messages[1].ToolCalls[0].ID != callID || body.Messages[2].ToolCallID != callID {
				t.Fatalf("Chat Completions 未保留配对的工具历史：%s", request.body)
			}
			if got := body.Messages[1].ReasoningContent; got == nil || *got != "" {
				t.Fatalf("Chat Completions 应显式发出 reasoning_content 空字符串：%s", request.body)
			}
			t.Log(`已保留 assistant / tool 历史，且 assistant 发出了 "reasoning_content":""`)
		})
	}
}
