package forwarder

// GAP-14（可离线部分）：连续两轮真实出站 HTTP 请求的前缀稳定性。
//
// 链路：真实 BidiAppend → 真实 PromptCompiler/ToolCatalog → 真实 ProviderGateway/Router/OpenAI
// 适配器 → 本机 httptest 模拟服务（OpenAI Chat Completions 形状）。捕获两轮实际请求体，检查
// 固定历史、工具定义和动态提示的位置。这只比较请求字节的稳定性，**不是**真实供应商缓存命中率，
// 也不证明任何供应商会命中缓存。全部使用合成数据、临时 HOME 和本机端口。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	legacyruntime "cursor/internal/runtime"
)

type prefixCapturedRequest struct {
	path string
	body []byte
}

type prefixStaticResolver struct {
	channel *legacyruntime.ResolvedChannel
}

func (resolver prefixStaticResolver) SelectChannelForModel(context.Context, string) (*legacyruntime.ResolvedChannel, error) {
	copied := *resolver.channel
	return &copied, nil
}

// startPrefixProviderServer 返回按顺序记录请求体的本机 OpenAI Chat 兼容服务，每轮回复固定文本。
func startPrefixProviderServer(t *testing.T, replies []string) (*httptest.Server, func() []prefixCapturedRequest) {
	t.Helper()
	var (
		mu       sync.Mutex
		captured []prefixCapturedRequest
	)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			http.Error(writer, "read body failed", http.StatusBadRequest)
			return
		}
		mu.Lock()
		index := len(captured)
		captured = append(captured, prefixCapturedRequest{path: request.URL.Path, body: body})
		mu.Unlock()
		reply := "fallback-reply"
		if index < len(replies) {
			reply = replies[index]
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		chunk, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"delta": map[string]any{"content": reply}, "finish_reason": "stop"}}})
		fmt.Fprintf(writer, "data: %s\n\n", chunk)
		fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	t.Cleanup(server.Close)
	return server, func() []prefixCapturedRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]prefixCapturedRequest(nil), captured...)
	}
}

func newPrefixHTTPHarness(t *testing.T, serverURL string) *r17Harness {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		t.Setenv(name, "")
	}
	t.Setenv("NO_PROXY", "*")
	gateway := NewProviderGateway(prefixStaticResolver{channel: &legacyruntime.ResolvedChannel{
		ID:             "prefix-local-channel",
		Provider:       "openai",
		BaseURL:        serverURL,
		APIKey:         "synthetic-test-key",
		Model:          "synthetic-model",
		OpenAIEndpoint: "/v1/chat/completions",
	}})
	historyDir := t.TempDir()
	store := NewConversationFileStore(historyDir)
	projector := NewHistoryProjector()
	service := newServiceWithDependencies(
		store, projector,
		NewPromptCompiler(projector, NewToolCatalog(), NewReminderInjector(), nil),
		gateway, NewStreamBroker(),
	)
	return &r17Harness{service: service, store: store, historyDir: historyDir}
}

// prefixRequestParts 把 Chat Completions 请求体拆成逐条消息的原始字节和“除 messages 外”的规范化字节。
func prefixRequestParts(t *testing.T, request prefixCapturedRequest) (messages []json.RawMessage, others []byte, tools []json.RawMessage) {
	t.Helper()
	var body map[string]json.RawMessage
	if err := json.Unmarshal(request.body, &body); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	if err := json.Unmarshal(body["messages"], &messages); err != nil || len(messages) == 0 {
		t.Fatalf("decode messages: %v (count %d)", err, len(messages))
	}
	if err := json.Unmarshal(body["tools"], &tools); err != nil {
		t.Fatalf("decode tools: %v", err)
	}
	delete(body, "messages")
	others, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("re-encode request without messages: %v", err)
	}
	return messages, others, tools
}

func prefixMessageText(t *testing.T, raw json.RawMessage) (role string, content string) {
	t.Helper()
	var message struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	}
	if err := json.Unmarshal(raw, &message); err != nil {
		t.Fatalf("decode message: %v", err)
	}
	return message.Role, fmt.Sprint(message.Content)
}

func prefixToolNames(t *testing.T, tools []json.RawMessage) []string {
	t.Helper()
	names := make([]string, 0, len(tools))
	for _, raw := range tools {
		var tool struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		}
		if err := json.Unmarshal(raw, &tool); err != nil || tool.Function.Name == "" {
			t.Fatalf("decode tool definition: %v (%s)", err, raw)
		}
		names = append(names, tool.Function.Name)
	}
	return names
}

// 连续两轮同一会话：第二轮请求必须以第一轮请求的消息为逐字节前缀，其后依次是第一轮的模型回复和
// 新一轮用户消息；工具定义与其它请求参数逐字节不变；新一轮文本只出现在新增后缀里。
func TestTwoTurnOutboundRequestsKeepPrefixToolsAndDynamicSuffixBoundary(t *testing.T) {
	const (
		requestID      = "req-prefix-two-turn"
		conversationID = "conv-prefix-two-turn"
		firstQuestion  = "first question about alpha"
		secondQuestion = "second question about beta"
		firstReply     = "reply-from-local-provider-one"
		secondReply    = "reply-from-local-provider-two"
	)
	server, captured := startPrefixProviderServer(t, []string{firstReply, secondReply})
	harness := newPrefixHTTPHarness(t, server.URL)
	for turn, text := range []string{firstQuestion, secondQuestion} {
		payload := runPayload(t, conversationID, fmt.Sprintf("run-prefix-%d", turn), fmt.Sprintf("msg-prefix-%d", turn), text)
		if err := r17Append(t, harness.service, requestID, 1, payload, 10*time.Second); err != nil {
			t.Fatalf("turn %d BidiAppend() error = %v", turn+1, err)
		}
		r17Wait(t, 10*time.Second, fmt.Sprintf("turn %d provider request", turn+1), func() bool { return len(captured()) == turn+1 })
		r17WaitTerminal(t, harness, requestID)
	}
	requests := captured()
	if len(requests) != 2 {
		t.Fatalf("provider requests = %d, want exactly 2 (one per turn, no retry)", len(requests))
	}
	for index, request := range requests {
		if request.path != "/v1/chat/completions" {
			t.Fatalf("request %d path = %q, want /v1/chat/completions", index+1, request.path)
		}
	}

	messages1, others1, tools1 := prefixRequestParts(t, requests[0])
	messages2, others2, tools2 := prefixRequestParts(t, requests[1])

	// 1. 固定历史：第二轮以第一轮的全部消息为逐字节前缀。
	if len(messages2) <= len(messages1) {
		t.Fatalf("second request has %d messages, want more than first (%d)", len(messages2), len(messages1))
	}
	for index := range messages1 {
		if string(messages1[index]) != string(messages2[index]) {
			t.Fatalf("message %d changed between turns (prefix not stable)\nturn1: %s\nturn2: %s", index, messages1[index], messages2[index])
		}
	}

	// 2. 前缀之后依次是：第一轮模型回复（恰好一次）→ 新一轮用户消息 → 新一轮动态提示。
	role, content := prefixMessageText(t, messages2[len(messages1)])
	if role != "assistant" || content != firstReply {
		t.Fatalf("first suffix message = (%s, %q), want assistant reply %q", role, content, firstReply)
	}
	role, content = prefixMessageText(t, messages2[len(messages1)+1])
	if role != "user" || !strings.Contains(content, "<user_query>\n"+secondQuestion+"\n</user_query>") {
		t.Fatalf("second suffix message = (%s, %q), want new user_query", role, content)
	}
	lastRole, lastContent := prefixMessageText(t, messages2[len(messages2)-1])
	if lastRole != "user" || !strings.Contains(lastContent, "<current_user_request>\n"+secondQuestion+"\n</current_user_request>") {
		t.Fatalf("last message = (%s, %q), want current_user_request for the new question", lastRole, lastContent)
	}

	// 3. 动态提示边界：新一轮文本不进入固定前缀；旧问题不被重复注入或搬到新位置。
	for index := 0; index <= len(messages1); index++ {
		_, text := prefixMessageText(t, messages2[index])
		if strings.Contains(text, secondQuestion) || strings.Contains(text, secondReply) {
			t.Fatalf("new-turn content leaked into the fixed prefix at message %d: %q", index, text)
		}
	}
	count := func(messages []json.RawMessage, needle string) int {
		total := 0
		for _, raw := range messages {
			_, text := prefixMessageText(t, raw)
			total += strings.Count(text, needle)
		}
		return total
	}
	for _, check := range []struct {
		needle string
		want   int
	}{
		{"<user_query>\n" + firstQuestion + "\n</user_query>", 1},
		{"<current_user_request>\n" + firstQuestion + "\n</current_user_request>", 1},
		{"<user_query>\n" + secondQuestion + "\n</user_query>", 1},
		{"<current_user_request>\n" + secondQuestion + "\n</current_user_request>", 1},
		{firstReply, 1},
	} {
		if got := count(messages2, check.needle); got != check.want {
			t.Fatalf("second request contains %q %d times, want %d", check.needle, got, check.want)
		}
	}
	if count(messages2, secondReply) != 0 {
		t.Fatal("second request already contains its own reply")
	}

	// 4. 工具定义与其它请求参数（模型、流式选项、输出上限等）逐字节不变，且确实带有工具。
	if len(tools1) == 0 {
		t.Fatal("first request carried no tool definitions; cannot prove tool stability")
	}
	names1, names2 := prefixToolNames(t, tools1), prefixToolNames(t, tools2)
	if strings.Join(names1, ",") != strings.Join(names2, ",") {
		t.Fatalf("tool order changed between turns:\nturn1: %v\nturn2: %v", names1, names2)
	}
	for index := range tools1 {
		if string(tools1[index]) != string(tools2[index]) {
			t.Fatalf("tool %q definition changed between turns", names1[index])
		}
	}
	if string(others1) != string(others2) {
		t.Fatalf("non-message request fields changed between turns:\nturn1: %s\nturn2: %s", others1, others2)
	}
}
