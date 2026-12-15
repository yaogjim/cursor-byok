package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	runtimecore "cursor/internal/backend/agent/core"
	modeladapter "cursor/internal/backend/agent/model"
	"cursor/internal/backend/forwarder"
	legacyruntime "cursor/internal/runtime"
)

func TestParseResponsesRequestMapsTypedInputAndTools(t *testing.T) {
	parsed, err := parseResponsesRequest([]byte(`{
		"model":"public-a","instructions":"be concise","stream":true,"store":false,
		"prompt_cache_key":"conversation-a","reasoning":{"effort":"high","summary":"auto"},
		"tools":[{"type":"function","name":"read_file","description":"read","parameters":{"type":"object"},"strict":true}],
		"input":[
			{"type":"message","role":"user","content":[{"type":"input_text","text":"read it"}]},
			{"type":"reasoning","id":"rs_1","status":"completed","encrypted_content":"opaque","summary":[]},
			{"type":"function_call","id":"fc_1","call_id":"call_1","name":"read_file","arguments":"{\"path\":\"a\"}"},
			{"type":"function_call_output","call_id":"call_1","output":"done"}
		]
	}`))
	if err != nil {
		t.Fatalf("parseResponsesRequest() error = %v", err)
	}
	if parsed.Model != "public-a" || parsed.ConversationID != "conversation-a" || parsed.ThinkingEffort != "high" {
		t.Fatalf("parsed identity = %#v", parsed)
	}
	if len(parsed.Messages) != 5 || parsed.Messages[0].Role != "system" || parsed.Messages[1].Content != "read it" {
		t.Fatalf("messages = %#v", parsed.Messages)
	}
	reasoning := parsed.Messages[2]
	if reasoning.ReasoningSignature != "opaque" || reasoning.OpenAIResponsesReasoningID != "rs_1" {
		t.Fatalf("reasoning = %#v", reasoning)
	}
	call := parsed.Messages[3].ToolCalls[0]
	if call.OpenAIResponsesCallID != "call_1" || call.OpenAIResponsesID != "fc_1" || parsed.Messages[4].ToolCallID != "call_1" {
		t.Fatalf("call=%#v output=%#v", call, parsed.Messages[4])
	}
	if len(parsed.Tools) != 1 || !strings.Contains(string(parsed.Tools[0]), `"function"`) {
		t.Fatalf("tools = %s", parsed.Tools)
	}
}

func TestGatewayResponsesStreamsTextToolsUsageAndCompleted(t *testing.T) {
	cfg, _ := gatewayTestConfig(t, "secret-token")
	fake := &fakeStreamer{start: func(_ context.Context, req forwarder.ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
		if req.Messages[0].Content != "hello" || len(req.Tools) != 1 {
			t.Fatalf("provider request = %#v", req)
		}
		if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "hi"}); err != nil {
			return err
		}
		if err := sink(modeladapter.ModelEvent{
			Kind: modeladapter.ModelEventKindToolLikeCompleted,
			ToolInvocation: &runtimecore.ToolInvocation{
				CallID: "internal", ProviderCallID: "call_original", ProviderItemID: "fc_original",
				ToolName: "read_file", ArgsJSON: []byte(`{"path":"a"}`), ProviderStatus: "completed",
			},
		}); err != nil {
			return err
		}
		return sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, UsagePresent: true, InputTokens: 8, OutputTokens: 3, CacheReadTokens: 2})
	}}
	server := New(fake, staticConfig{cfg: cfg})
	body := `{"model":"public-a","stream":true,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}],"tools":[{"type":"function","name":"read_file","parameters":{"type":"object"}}]}`
	response := doGatewayRequest(t, server.Handler(), http.MethodPost, responsesPath, "secret-token", body)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	stream := response.Body.String()
	for _, required := range []string{
		`"type":"response.created"`, `"type":"response.output_text.delta"`, `"delta":"hi"`,
		`"type":"response.output_item.done"`, `"call_id":"call_original"`, `"id":"fc_original"`,
		`"type":"response.completed"`, `"input_tokens":8`, `"cached_tokens":2`, `"output_tokens":3`, `"total_tokens":11`,
	} {
		if !strings.Contains(stream, required) {
			t.Fatalf("stream missing %s: %s", required, stream)
		}
	}
	if strings.Count(stream, `"type":"response.completed"`) != 1 {
		t.Fatalf("completed count stream=%s", stream)
	}
}

func TestGatewayResponsesMixedTextAndToolOutputIndicesStayOrdered(t *testing.T) {
	cfg, _ := gatewayTestConfig(t, "secret-token")
	fake := &fakeStreamer{start: func(_ context.Context, _ forwarder.ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
		for _, event := range []modeladapter.ModelEvent{
			{Kind: modeladapter.ModelEventKindTextDelta, Text: "before"},
			{Kind: modeladapter.ModelEventKindToolLikeCompleted, ToolInvocation: &runtimecore.ToolInvocation{
				CallID: "internal", ProviderCallID: "call_mixed", ProviderItemID: "fc_mixed",
				ToolName: "read_file", ArgsJSON: []byte(`{"path":"a"}`), ProviderStatus: "completed",
			}},
			{Kind: modeladapter.ModelEventKindTextDelta, Text: "after"},
		} {
			if err := sink(event); err != nil {
				return err
			}
		}
		return sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished})
	}}
	body := `{"model":"public-a","stream":true,"input":"hello","tools":[{"type":"function","name":"read_file"}]}`
	response := doGatewayRequest(t, New(fake, staticConfig{cfg: cfg}).Handler(), http.MethodPost, responsesPath, "secret-token", body)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}

	var events []map[string]any
	scanner := bufio.NewScanner(strings.NewReader(response.Body.String()))
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") || strings.TrimSpace(strings.TrimPrefix(line, "data: ")) == "[DONE]" {
			continue
		}
		var event map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event); err != nil {
			t.Fatalf("decode SSE event %q: %v", line, err)
		}
		events = append(events, event)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	var deltaIndex, toolIndex, textDoneIndex float64
	var completed map[string]any
	for _, event := range events {
		switch event["type"] {
		case "response.output_text.delta":
			if event["delta"] == "before" {
				deltaIndex = event["output_index"].(float64)
			}
		case "response.output_item.done":
			item := event["item"].(map[string]any)
			if item["type"] == "function_call" {
				toolIndex = event["output_index"].(float64)
			}
			if item["type"] == "message" {
				textDoneIndex = event["output_index"].(float64)
			}
		case "response.completed":
			completed = event["response"].(map[string]any)
		}
	}
	if deltaIndex != 0 || toolIndex != 1 || textDoneIndex != 0 {
		t.Fatalf("SSE output indices delta=%v tool=%v text_done=%v stream=%s", deltaIndex, toolIndex, textDoneIndex, response.Body.String())
	}
	output := completed["output"].([]any)
	if len(output) != 2 || output[0].(map[string]any)["type"] != "message" || output[1].(map[string]any)["type"] != "function_call" {
		t.Fatalf("completed output order = %#v", output)
	}
}

func TestGatewayResponsesFailedHasNoCompleted(t *testing.T) {
	cfg, _ := gatewayTestConfig(t, "secret-token")
	fake := &fakeStreamer{start: func(_ context.Context, _ forwarder.ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
		if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "partial"}); err != nil {
			return err
		}
		return errors.New("fixture provider failed")
	}}
	response := doGatewayRequest(t, New(fake, staticConfig{cfg: cfg}).Handler(), http.MethodPost, responsesPath, "secret-token", `{"model":"public-a","stream":true,"input":"hello"}`)
	stream := response.Body.String()
	if response.Code != http.StatusOK || !strings.Contains(stream, `"type":"response.failed"`) || strings.Contains(stream, `"type":"response.completed"`) {
		t.Fatalf("status=%d stream=%s", response.Code, stream)
	}
}

func TestCodexWriteToolAgainstGateway(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real Codex CLI smoke in short mode")
	}
	codexPath := "/opt/homebrew/bin/codex"
	if _, err := os.Stat(codexPath); err != nil {
		t.Skipf("Codex not installed at %s", codexPath)
	}
	token := "smoke-token"
	cfg, _ := gatewayTestConfig(t, token)
	var calls atomic.Int32
	fake := &fakeStreamer{start: func(_ context.Context, req forwarder.ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
		if calls.Add(1) == 1 {
			return sink(modeladapter.ModelEvent{
				Kind: modeladapter.ModelEventKindToolLikeCompleted,
				ToolInvocation: &runtimecore.ToolInvocation{
					CallID: "codex-write-1", ProviderCallID: "codex-write-1", ProviderItemID: "fc_codex_write_1",
					ToolName: "exec_command", ArgsJSON: []byte(`{"cmd":"printf CODEX_WRITE_OK > gateway-codex-write.txt"}`), ProviderStatus: "completed",
				},
			})
		}
		if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "CODEX_GATEWAY_WRITE_DONE"}); err != nil {
			return err
		}
		return sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, UsagePresent: true, InputTokens: 10, OutputTokens: 2})
	}}
	server := New(fake, staticConfig{cfg: cfg})
	gatewayCfg := cfg.Gateway
	gatewayCfg.ListenAddr = "127.0.0.1:0"
	if err := server.Start(gatewayCfg); err != nil {
		t.Fatalf("start Gateway: %v", err)
	}
	t.Cleanup(func() { _ = server.Stop(context.Background()) })

	root := t.TempDir()
	codexHome := filepath.Join(root, ".codex-smoke")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	config := `model = "public-a"
model_provider = "gateway"

[model_providers.gateway]
name = "Gateway"
base_url = "http://` + server.ListenAddr() + `/v1"
env_key = "GATEWAY_SMOKE_TOKEN"
wire_api = "responses"
requires_openai_auth = false
supports_websockets = false
`
	if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatalf("write Codex config: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, codexPath, "exec", "Create the exact file requested by the model, then return its exact completion marker.", "--json", "--ephemeral", "--skip-git-repo-check", "--sandbox", "workspace-write", "--cd", root)
	command.Env = append(os.Environ(), "CODEX_HOME="+codexHome, "GATEWAY_SMOKE_TOKEN="+token)
	output, err := command.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("Codex write smoke timed out: %v output=%s", ctx.Err(), output)
	}
	if err != nil {
		t.Fatalf("Codex write smoke failed: %v output=%s", err, output)
	}
	written, readErr := os.ReadFile(filepath.Join(root, "gateway-codex-write.txt"))
	if readErr != nil || string(written) != "CODEX_WRITE_OK" || calls.Load() < 2 || !strings.Contains(string(output), "CODEX_GATEWAY_WRITE_DONE") {
		t.Fatalf("Codex write calls=%d file=%q read_err=%v output=%s", calls.Load(), written, readErr, output)
	}
}

func TestGatewayResponsesRejectsUnsupportedStateAndTools(t *testing.T) {
	cfg, _ := gatewayTestConfig(t, "secret-token")
	handler := New(&fakeStreamer{}, staticConfig{cfg: cfg}).Handler()
	cases := []string{
		`{"model":"public-a","stream":false,"input":"hi"}`,
		`{"model":"public-a","stream":true,"store":true,"input":"hi"}`,
		`{"model":"public-a","stream":true,"previous_response_id":"resp_1","input":"hi"}`,
		`{"model":"public-a","stream":true,"input":"hi","tools":[{"type":"custom","name":"x"}]}`,
		`{"model":"public-a","stream":true,"input":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"x"}]}]}`,
	}
	for _, body := range cases {
		response := doGatewayRequest(t, handler, http.MethodPost, responsesPath, "secret-token", body)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("status=%d body=%s response=%s", response.Code, body, response.Body.String())
		}
	}
}

func TestCodexToolLoopAgainstGateway(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real Codex CLI smoke in short mode")
	}
	codexPath := "/opt/homebrew/bin/codex"
	if _, err := os.Stat(codexPath); err != nil {
		t.Skipf("Codex not installed at %s", codexPath)
	}
	token := "smoke-token"
	cfg, _ := gatewayTestConfig(t, token)
	var calls atomic.Int32
	var sawToolOutput atomic.Bool
	fake := &fakeStreamer{start: func(_ context.Context, req forwarder.ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
		call := calls.Add(1)
		if call == 1 {
			return sink(modeladapter.ModelEvent{
				Kind: modeladapter.ModelEventKindToolLikeCompleted,
				ToolInvocation: &runtimecore.ToolInvocation{
					CallID: "codex-call-1", ProviderCallID: "codex-call-1", ProviderItemID: "fc_codex_1",
					ToolName: "exec_command", ArgsJSON: []byte(`{"cmd":"cat gateway-codex.txt"}`), ProviderStatus: "completed",
				},
			})
		}
		for _, message := range req.Messages {
			if message.Role == "tool" && message.ToolCallID == "codex-call-1" && strings.Contains(message.Content, "fixture-codex") {
				sawToolOutput.Store(true)
			}
		}
		if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "CODEX_GATEWAY_OK"}); err != nil {
			return err
		}
		return sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, UsagePresent: true, InputTokens: 10, OutputTokens: 2, FinishReason: "stop"})
	}}
	server := New(fake, staticConfig{cfg: cfg})
	gatewayCfg := cfg.Gateway
	gatewayCfg.ListenAddr = "127.0.0.1:0"
	if err := server.Start(gatewayCfg); err != nil {
		t.Fatalf("start Gateway: %v", err)
	}
	t.Cleanup(func() { _ = server.Stop(context.Background()) })

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "gateway-codex.txt"), []byte("fixture-codex\n"), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	codexHome := filepath.Join(root, ".codex-smoke")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	config := `model = "public-a"
model_provider = "gateway"

[model_providers.gateway]
name = "Gateway"
base_url = "http://` + server.ListenAddr() + `/v1"
env_key = "GATEWAY_SMOKE_TOKEN"
wire_api = "responses"
requires_openai_auth = false
supports_websockets = false
`
	if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatalf("write Codex config: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, codexPath, "exec", "Read gateway-codex.txt using the shell tool, then return the exact marker requested by the model.", "--json", "--ephemeral", "--skip-git-repo-check", "--sandbox", "read-only", "--cd", root)
	command.Env = append(os.Environ(), "CODEX_HOME="+codexHome, "GATEWAY_SMOKE_TOKEN="+token)
	output, err := command.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("Codex smoke timed out: %v output=%s", ctx.Err(), output)
	}
	if err != nil {
		t.Fatalf("Codex smoke failed: %v output=%s", err, output)
	}
	if calls.Load() < 2 || !sawToolOutput.Load() || !strings.Contains(string(output), "CODEX_GATEWAY_OK") {
		t.Fatalf("Codex calls=%d tool_output=%t output=%s", calls.Load(), sawToolOutput.Load(), output)
	}

	var decoded map[string]any
	_ = json.Unmarshal([]byte(`{"ok":true}`), &decoded)
}

// gatewayOpaqueProviderError 隐藏底层错误文本，只暴露 Unwrap，
// 用于证明 Gateway 通过 errors.As 而不是错误字符串识别 provider 终态。
type gatewayOpaqueProviderError struct {
	cause error
}

func (err gatewayOpaqueProviderError) Error() string { return "provider failure" }

func (err gatewayOpaqueProviderError) Unwrap() error { return err.cause }

type gatewayStaticChannelResolver struct {
	channel *legacyruntime.ResolvedChannel
}

func (resolver gatewayStaticChannelResolver) SelectChannelForModel(context.Context, string) (*legacyruntime.ResolvedChannel, error) {
	return resolver.channel, nil
}

func decodeGatewaySSE(t *testing.T, stream string) []map[string]any {
	t.Helper()
	var events []map[string]any
	scanner := bufio.NewScanner(strings.NewReader(stream))
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data: "))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var event map[string]any
		if err := json.Unmarshal([]byte(payload), &event); err != nil {
			t.Fatalf("decode SSE event %q: %v\nstream=%s", line, err, stream)
		}
		events = append(events, event)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return events
}

func isGatewayTerminalEventType(eventType string) bool {
	switch eventType {
	case "response.completed", "response.incomplete", "response.failed":
		return true
	default:
		return false
	}
}

func gatewayTerminalEvents(events []map[string]any) []map[string]any {
	var terminals []map[string]any
	for _, event := range events {
		eventType, _ := event["type"].(string)
		if isGatewayTerminalEventType(eventType) {
			terminals = append(terminals, event)
		}
	}
	return terminals
}

func gatewayEventsOfType(events []map[string]any, eventType string) []map[string]any {
	var matches []map[string]any
	for _, event := range events {
		if event["type"] == eventType {
			matches = append(matches, event)
		}
	}
	return matches
}

func gatewayResponseObject(t *testing.T, terminal map[string]any) map[string]any {
	t.Helper()
	response, ok := terminal["response"].(map[string]any)
	if !ok {
		t.Fatalf("terminal %v has no response object", terminal)
	}
	return response
}

func assertGatewaySingleTerminal(t *testing.T, events []map[string]any, wantType string) map[string]any {
	t.Helper()
	terminals := gatewayTerminalEvents(events)
	if len(terminals) != 1 {
		t.Fatalf("terminal event count = %d, want 1: %#v", len(terminals), terminals)
	}
	if got := terminals[0]["type"]; got != wantType {
		t.Fatalf("terminal event = %v, want %s", got, wantType)
	}
	return terminals[0]
}

func TestGatewayResponsesIncompleteOnLengthFinishReason(t *testing.T) {
	cfg, _ := gatewayTestConfig(t, "secret-token")
	fake := &fakeStreamer{start: func(_ context.Context, _ forwarder.ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
		if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "partial"}); err != nil {
			return err
		}
		return sink(modeladapter.ModelEvent{
			Kind:            modeladapter.ModelEventKindTurnFinished,
			FinishReason:    "length",
			UsagePresent:    true,
			InputTokens:     8,
			OutputTokens:    3,
			CacheReadTokens: 2,
		})
	}}
	response := doGatewayRequest(t, New(fake, staticConfig{cfg: cfg}).Handler(), http.MethodPost, responsesPath, "secret-token", `{"model":"public-a","stream":true,"input":"hello"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	events := decodeGatewaySSE(t, response.Body.String())
	terminal := assertGatewaySingleTerminal(t, events, "response.incomplete")
	body := gatewayResponseObject(t, terminal)
	if body["status"] != "incomplete" {
		t.Fatalf("response.status = %v, want incomplete", body["status"])
	}
	details, ok := body["incomplete_details"].(map[string]any)
	if !ok || details["reason"] != "max_output_tokens" {
		t.Fatalf("incomplete_details = %#v, want reason max_output_tokens", body["incomplete_details"])
	}
	if len(gatewayEventsOfType(events, "response.completed")) != 0 || len(gatewayEventsOfType(events, "response.failed")) != 0 {
		t.Fatalf("unexpected success/failure terminal in stream: %s", response.Body.String())
	}
	deltas := gatewayEventsOfType(events, "response.output_text.delta")
	if len(deltas) != 1 || deltas[0]["delta"] != "partial" {
		t.Fatalf("text deltas = %#v", deltas)
	}
	doneItems := gatewayEventsOfType(events, "response.output_item.done")
	if len(doneItems) != 1 {
		t.Fatalf("output_item.done count = %d, want 1", len(doneItems))
	}
	if item := doneItems[0]["item"].(map[string]any); item["type"] != "message" || item["status"] != "incomplete" {
		t.Fatalf("partial text item = %#v, want incomplete message", item)
	}
	output, ok := body["output"].([]any)
	if !ok || len(output) != 1 {
		t.Fatalf("output = %#v, want one partial text item", body["output"])
	}
	item := output[0].(map[string]any)
	if item["type"] != "message" || item["status"] != "incomplete" {
		t.Fatalf("output[0] = %#v, want incomplete message", item)
	}
	content := item["content"].([]any)[0].(map[string]any)
	if content["text"] != "partial" {
		t.Fatalf("output[0].content.text = %v, want partial", content["text"])
	}
	usage, ok := body["usage"].(map[string]any)
	if !ok {
		t.Fatalf("usage missing: %#v", body["usage"])
	}
	if usage["input_tokens"] != float64(8) || usage["output_tokens"] != float64(3) || usage["total_tokens"] != float64(11) {
		t.Fatalf("usage = %#v, want input=8 output=3 total=11", usage)
	}
	cached := usage["input_tokens_details"].(map[string]any)["cached_tokens"]
	if cached != float64(2) {
		t.Fatalf("cached_tokens = %v, want 2", cached)
	}
}

func TestGatewayResponsesIncompleteFinishReasonMapping(t *testing.T) {
	cases := []struct {
		finishReason string
		wantType     string
		wantReason   string
	}{
		{"length", "response.incomplete", "max_output_tokens"},
		{"max_tokens", "response.incomplete", "max_output_tokens"},
		{"max_output_tokens", "response.incomplete", "max_output_tokens"},
		{"content_filter", "response.incomplete", "content_filter"},
		{"refusal", "response.completed", ""},
		{"incomplete", "response.incomplete", ""},
		{"stop", "response.completed", ""},
		{"completed", "response.completed", ""},
		{"end_turn", "response.completed", ""},
		{"tool_calls", "response.completed", ""},
		{"tool_use", "response.completed", ""},
		{"", "response.completed", ""},
	}
	for _, test := range cases {
		t.Run(test.finishReason, func(t *testing.T) {
			cfg, _ := gatewayTestConfig(t, "secret-token")
			fake := &fakeStreamer{start: func(_ context.Context, _ forwarder.ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
				if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "partial"}); err != nil {
					return err
				}
				return sink(modeladapter.ModelEvent{
					Kind:            modeladapter.ModelEventKindTurnFinished,
					FinishReason:    test.finishReason,
					UsagePresent:    true,
					InputTokens:     4,
					OutputTokens:    2,
					CacheReadTokens: 1,
				})
			}}
			response := doGatewayRequest(t, New(fake, staticConfig{cfg: cfg}).Handler(), http.MethodPost, responsesPath, "secret-token", `{"model":"public-a","stream":true,"input":"hello"}`)
			events := decodeGatewaySSE(t, response.Body.String())
			terminal := assertGatewaySingleTerminal(t, events, test.wantType)
			body := gatewayResponseObject(t, terminal)
			details, hasDetails := body["incomplete_details"].(map[string]any)
			if test.wantReason == "" {
				if hasDetails {
					t.Fatalf("incomplete_details = %#v, want absent for unknown/inapplicable reason", details)
				}
			} else if !hasDetails || details["reason"] != test.wantReason {
				t.Fatalf("incomplete_details = %#v, want reason %s", body["incomplete_details"], test.wantReason)
			}
			if test.wantType == "response.incomplete" {
				if body["status"] != "incomplete" {
					t.Fatalf("status = %v, want incomplete", body["status"])
				}
				if len(gatewayEventsOfType(events, "response.completed")) != 0 || len(gatewayEventsOfType(events, "response.failed")) != 0 {
					t.Fatalf("unexpected competing terminal: %s", response.Body.String())
				}
			}
			usage, ok := body["usage"].(map[string]any)
			if !ok || usage["input_tokens"] != float64(4) || usage["output_tokens"] != float64(2) || usage["total_tokens"] != float64(6) {
				t.Fatalf("usage = %#v, want input=4 output=2 total=6", body["usage"])
			}
		})
	}
}

func TestGatewayResponsesIncompleteWithEmptyText(t *testing.T) {
	cfg, _ := gatewayTestConfig(t, "secret-token")
	fake := &fakeStreamer{start: func(_ context.Context, _ forwarder.ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
		return sink(modeladapter.ModelEvent{
			Kind:         modeladapter.ModelEventKindTurnFinished,
			FinishReason: "max_output_tokens",
			UsagePresent: true,
			InputTokens:  5,
			OutputTokens: 0,
		})
	}}
	response := doGatewayRequest(t, New(fake, staticConfig{cfg: cfg}).Handler(), http.MethodPost, responsesPath, "secret-token", `{"model":"public-a","stream":true,"input":"hello"}`)
	events := decodeGatewaySSE(t, response.Body.String())
	terminal := assertGatewaySingleTerminal(t, events, "response.incomplete")
	body := gatewayResponseObject(t, terminal)
	output, ok := body["output"].([]any)
	if !ok || len(output) != 0 {
		t.Fatalf("output = %#v, want empty", body["output"])
	}
	if len(gatewayEventsOfType(events, "response.output_item.done")) != 0 || len(gatewayEventsOfType(events, "response.content_part.done")) != 0 {
		t.Fatalf("unexpected text item events for empty text: %s", response.Body.String())
	}
	usage := body["usage"].(map[string]any)
	if usage["total_tokens"] != float64(5) {
		t.Fatalf("usage = %#v, want total 5", usage)
	}
}

func TestGatewayResponsesProviderTerminalIncompleteWrapped(t *testing.T) {
	cases := []struct {
		name       string
		message    string
		wantReason string
	}{
		{"max output tokens", "max_output_tokens", "max_output_tokens"},
		{"content filter", "content_filter", "content_filter"},
		{"prose content filter", "upstream reported content_filter", "content_filter"},
		{"unknown reason", "", ""},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			cfg, _ := gatewayTestConfig(t, "secret-token")
			terminalErr := &modeladapter.ProviderTerminalStatusError{Provider: "openai responses", Status: "incomplete", Message: test.message}
			fake := &fakeStreamer{start: func(_ context.Context, _ forwarder.ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
				if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "partial"}); err != nil {
					return err
				}
				return gatewayOpaqueProviderError{cause: fmt.Errorf("adapter terminal: %w", terminalErr)}
			}}
			response := doGatewayRequest(t, New(fake, staticConfig{cfg: cfg}).Handler(), http.MethodPost, responsesPath, "secret-token", `{"model":"public-a","stream":true,"input":"hello"}`)
			if response.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			events := decodeGatewaySSE(t, response.Body.String())
			terminal := assertGatewaySingleTerminal(t, events, "response.incomplete")
			body := gatewayResponseObject(t, terminal)
			if body["status"] != "incomplete" {
				t.Fatalf("status = %v, want incomplete", body["status"])
			}
			details, hasDetails := body["incomplete_details"].(map[string]any)
			if test.wantReason == "" {
				if hasDetails {
					t.Fatalf("incomplete_details = %#v, want absent when reason unknown", details)
				}
			} else if !hasDetails || details["reason"] != test.wantReason {
				t.Fatalf("incomplete_details = %#v, want reason %s", body["incomplete_details"], test.wantReason)
			}
			if len(gatewayEventsOfType(events, "response.failed")) != 0 || len(gatewayEventsOfType(events, "response.completed")) != 0 {
				t.Fatalf("unexpected competing terminal: %s", response.Body.String())
			}
			output := body["output"].([]any)
			if len(output) != 1 || output[0].(map[string]any)["status"] != "incomplete" {
				t.Fatalf("partial output = %#v, want incomplete message", output)
			}
			usage, ok := body["usage"].(map[string]any)
			if !ok || usage["total_tokens"] != float64(0) {
				t.Fatalf("usage = %#v, want present and consistent zeros", body["usage"])
			}
		})
	}
}

func TestGatewayResponsesProviderTerminalIncompleteCarriesUsage(t *testing.T) {
	cfg, _ := gatewayTestConfig(t, "secret-token")
	fake := &fakeStreamer{start: func(_ context.Context, _ forwarder.ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
		if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "partial"}); err != nil {
			return err
		}
		return gatewayOpaqueProviderError{cause: &modeladapter.ProviderTerminalStatusError{
			Provider: "openai responses", Status: "incomplete", Message: "max_output_tokens",
			UsagePresent: true, InputTokens: 7, OutputTokens: 4, CacheReadTokens: 2,
		}}
	}}
	response := doGatewayRequest(t, New(fake, staticConfig{cfg: cfg}).Handler(), http.MethodPost, responsesPath, "secret-token", `{"model":"public-a","stream":true,"input":"hello"}`)
	events := decodeGatewaySSE(t, response.Body.String())
	terminal := assertGatewaySingleTerminal(t, events, "response.incomplete")
	body := gatewayResponseObject(t, terminal)
	details, ok := body["incomplete_details"].(map[string]any)
	if !ok || details["reason"] != "max_output_tokens" {
		t.Fatalf("incomplete_details = %#v, want reason max_output_tokens", body["incomplete_details"])
	}
	usage, ok := body["usage"].(map[string]any)
	if !ok {
		t.Fatalf("usage missing: %#v", body["usage"])
	}
	if usage["input_tokens"] != float64(7) || usage["output_tokens"] != float64(4) || usage["total_tokens"] != float64(11) {
		t.Fatalf("usage = %#v, want input=7 output=4 total=11", usage)
	}
	cached := usage["input_tokens_details"].(map[string]any)["cached_tokens"]
	if cached != float64(2) {
		t.Fatalf("cached_tokens = %v, want 2", cached)
	}
}

func TestGatewayResponsesTerminalPrecedence(t *testing.T) {
	cases := []struct {
		name       string
		emitReason string
		err        error
		wantType   string
		wantCode   string
	}{
		{
			name:       "cancel after partial text",
			emitReason: "",
			err:        fmt.Errorf("forwarder cancel: %w", context.Canceled),
			wantType:   "response.failed",
			wantCode:   "cancelled",
		},
		{
			name:       "failure wins over length finish reason",
			emitReason: "length",
			err:        errors.New("fixture provider failed after finish"),
			wantType:   "response.failed",
			wantCode:   "provider_error",
		},
		{
			name:       "provider terminal failed stays failed",
			emitReason: "length",
			err:        gatewayOpaqueProviderError{cause: &modeladapter.ProviderTerminalStatusError{Provider: "openai responses", Status: "failed"}},
			wantType:   "response.failed",
			wantCode:   "provider_error",
		},
		{
			name:       "transport truncation stays failed",
			emitReason: "",
			err:        fmt.Errorf("transport: %w", &modeladapter.StreamTruncatedError{Provider: "openai"}),
			wantType:   "response.failed",
			wantCode:   "provider_error",
		},
		{
			name:       "provider terminal cancelled stays cancelled",
			emitReason: "",
			err:        gatewayOpaqueProviderError{cause: &modeladapter.ProviderTerminalStatusError{Provider: "openai responses", Status: "cancelled"}},
			wantType:   "response.failed",
			wantCode:   "cancelled",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			cfg, _ := gatewayTestConfig(t, "secret-token")
			fake := &fakeStreamer{start: func(_ context.Context, _ forwarder.ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
				if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "partial"}); err != nil {
					return err
				}
				if test.emitReason != "" {
					if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTurnFinished, FinishReason: test.emitReason}); err != nil {
						return err
					}
				}
				return test.err
			}}
			response := doGatewayRequest(t, New(fake, staticConfig{cfg: cfg}).Handler(), http.MethodPost, responsesPath, "secret-token", `{"model":"public-a","stream":true,"input":"hello"}`)
			events := decodeGatewaySSE(t, response.Body.String())
			terminal := assertGatewaySingleTerminal(t, events, test.wantType)
			body := gatewayResponseObject(t, terminal)
			errBody, ok := body["error"].(map[string]any)
			if !ok || errBody["code"] != test.wantCode {
				t.Fatalf("response.error = %#v, want code %s", body["error"], test.wantCode)
			}
			if len(gatewayEventsOfType(events, "response.completed")) != 0 || len(gatewayEventsOfType(events, "response.incomplete")) != 0 {
				t.Fatalf("unexpected success/incomplete terminal: %s", response.Body.String())
			}
		})
	}
}

func TestGatewayResponsesIncompleteKeepsCompletedToolItems(t *testing.T) {
	cfg, _ := gatewayTestConfig(t, "secret-token")
	fake := &fakeStreamer{start: func(_ context.Context, _ forwarder.ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
		events := []modeladapter.ModelEvent{
			{Kind: modeladapter.ModelEventKindTextDelta, Text: "before"},
			{Kind: modeladapter.ModelEventKindToolLikeCompleted, ToolInvocation: &runtimecore.ToolInvocation{
				CallID: "internal", ProviderCallID: "call_complete", ProviderItemID: "fc_complete",
				ToolName: "read_file", ArgsJSON: []byte(`{"path":"a"}`), ProviderStatus: "completed",
			}},
			{Kind: modeladapter.ModelEventKindPartialToolCall, ArgsTextDelta: `{"path":`},
			{Kind: modeladapter.ModelEventKindTurnFinished, FinishReason: "max_tokens", UsagePresent: true, InputTokens: 6, OutputTokens: 2},
		}
		for _, event := range events {
			if err := sink(event); err != nil {
				return err
			}
		}
		return nil
	}}
	response := doGatewayRequest(t, New(fake, staticConfig{cfg: cfg}).Handler(), http.MethodPost, responsesPath, "secret-token", `{"model":"public-a","stream":true,"input":"hello","tools":[{"type":"function","name":"read_file"}]}`)
	events := decodeGatewaySSE(t, response.Body.String())
	terminal := assertGatewaySingleTerminal(t, events, "response.incomplete")
	body := gatewayResponseObject(t, terminal)
	output := body["output"].([]any)
	if len(output) != 2 {
		t.Fatalf("output count = %d, want 2 (partial message + completed tool): %#v", len(output), output)
	}
	message := output[0].(map[string]any)
	if message["type"] != "message" || message["status"] != "incomplete" {
		t.Fatalf("output[0] = %#v, want incomplete message", message)
	}
	if text := message["content"].([]any)[0].(map[string]any)["text"]; text != "before" {
		t.Fatalf("partial text = %v, want before", text)
	}
	tool := output[1].(map[string]any)
	if tool["type"] != "function_call" || tool["status"] != "completed" || tool["call_id"] != "call_complete" {
		t.Fatalf("output[1] = %#v, want unchanged completed function_call", tool)
	}
	if tool["arguments"] != `{"path":"a"}` {
		t.Fatalf("tool arguments = %v, want original complete args", tool["arguments"])
	}
	for _, item := range output {
		entry := item.(map[string]any)
		if entry["type"] == "function_call" && entry["call_id"] != "call_complete" {
			t.Fatalf("partial tool args were promoted to a callable item: %#v", entry)
		}
	}
}

func TestGatewayResponsesRealOpenAIAdapterIncompleteThroughWrapping(t *testing.T) {
	var sawRequest atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		sawRequest.Store(true)
		if request.URL.Path != "/v1/responses" {
			t.Errorf("upstream path = %s, want /v1/responses", request.URL.Path)
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(writer, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n")
		_, _ = fmt.Fprint(writer, "data: {\"type\":\"response.incomplete\",\"response\":{\"id\":\"resp-real\",\"model\":\"provider-model\",\"status\":\"incomplete\",\"incomplete_details\":{\"reason\":\"max_output_tokens\"},\"usage\":{\"input_tokens\":9,\"input_tokens_details\":{\"cached_tokens\":2},\"output_tokens\":4}}}\n\n")
		_, _ = fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer upstream.Close()

	cfg, _ := gatewayTestConfig(t, "secret-token")
	providerGateway := forwarder.NewProviderGateway(gatewayStaticChannelResolver{channel: &legacyruntime.ResolvedChannel{
		ID:             "real-openai",
		Provider:       "openai",
		BaseURL:        upstream.URL,
		APIKey:         "test-key",
		Model:          "provider-model",
		OpenAIEndpoint: "/v1/responses",
	}})
	response := doGatewayRequest(t, New(providerGateway, staticConfig{cfg: cfg}).Handler(), http.MethodPost, responsesPath, "secret-token", `{"model":"public-a","stream":true,"input":"hello"}`)
	if !sawRequest.Load() {
		t.Fatalf("local mock upstream was not called; body=%s", response.Body.String())
	}
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	events := decodeGatewaySSE(t, response.Body.String())
	terminal := assertGatewaySingleTerminal(t, events, "response.incomplete")
	body := gatewayResponseObject(t, terminal)
	if body["status"] != "incomplete" {
		t.Fatalf("status = %v, want incomplete", body["status"])
	}
	details, ok := body["incomplete_details"].(map[string]any)
	if !ok || details["reason"] != "max_output_tokens" {
		t.Fatalf("incomplete_details = %#v, want reason max_output_tokens", body["incomplete_details"])
	}
	if len(gatewayEventsOfType(events, "response.failed")) != 0 || len(gatewayEventsOfType(events, "response.completed")) != 0 {
		t.Fatalf("unexpected competing terminal: %s", response.Body.String())
	}
	deltas := gatewayEventsOfType(events, "response.output_text.delta")
	if len(deltas) != 1 || deltas[0]["delta"] != "partial" {
		t.Fatalf("text deltas = %#v, want partial", deltas)
	}
	output := body["output"].([]any)
	if len(output) != 1 || output[0].(map[string]any)["status"] != "incomplete" {
		t.Fatalf("partial output = %#v, want incomplete message", output)
	}
	usage, ok := body["usage"].(map[string]any)
	if !ok {
		t.Fatalf("usage missing: %#v", body["usage"])
	}
	if usage["input_tokens"] != float64(7) || usage["output_tokens"] != float64(4) || usage["total_tokens"] != float64(11) {
		t.Fatalf("usage = %#v, want input=7 output=4 total=11", usage)
	}
	cached := usage["input_tokens_details"].(map[string]any)["cached_tokens"]
	if cached != float64(2) {
		t.Fatalf("cached_tokens = %v, want 2", cached)
	}
}

func TestGatewayResponsesRealAnthropicAdapterMaxTokensThroughWrapping(t *testing.T) {
	var sawRequest atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		sawRequest.Store(true)
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(writer, "event: content_block_delta\n")
		_, _ = fmt.Fprint(writer, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"partial\"}}\n\n")
		_, _ = fmt.Fprint(writer, "event: message_delta\n")
		_, _ = fmt.Fprint(writer, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"max_tokens\"},\"usage\":{\"output_tokens\":4}}\n\n")
		_, _ = fmt.Fprint(writer, "event: message_stop\n")
		_, _ = fmt.Fprint(writer, "data: {\"type\":\"message_stop\"}\n\n")
	}))
	defer upstream.Close()

	cfg, _ := gatewayTestConfig(t, "secret-token")
	providerGateway := forwarder.NewProviderGateway(gatewayStaticChannelResolver{channel: &legacyruntime.ResolvedChannel{
		ID:        "real-anthropic",
		Provider:  "anthropic",
		BaseURL:   upstream.URL,
		APIKey:    "test-key",
		Model:     "provider-model",
		MaxTokens: 128,
	}})
	response := doGatewayRequest(t, New(providerGateway, staticConfig{cfg: cfg}).Handler(), http.MethodPost, responsesPath, "secret-token", `{"model":"public-a","stream":true,"input":"hello"}`)
	if !sawRequest.Load() {
		t.Fatalf("local mock upstream was not called; body=%s", response.Body.String())
	}
	events := decodeGatewaySSE(t, response.Body.String())
	terminal := assertGatewaySingleTerminal(t, events, "response.incomplete")
	body := gatewayResponseObject(t, terminal)
	details, ok := body["incomplete_details"].(map[string]any)
	if !ok || details["reason"] != "max_output_tokens" {
		t.Fatalf("incomplete_details = %#v, want reason max_output_tokens", body["incomplete_details"])
	}
	if len(gatewayEventsOfType(events, "response.completed")) != 0 || len(gatewayEventsOfType(events, "response.failed")) != 0 {
		t.Fatalf("unexpected competing terminal: %s", response.Body.String())
	}
	deltas := gatewayEventsOfType(events, "response.output_text.delta")
	if len(deltas) != 1 || deltas[0]["delta"] != "partial" {
		t.Fatalf("text deltas = %#v, want partial", deltas)
	}
	output := body["output"].([]any)
	if len(output) != 1 || output[0].(map[string]any)["status"] != "incomplete" {
		t.Fatalf("partial output = %#v, want incomplete message", output)
	}
	usage, ok := body["usage"].(map[string]any)
	if !ok || usage["output_tokens"] != float64(4) || usage["total_tokens"] != float64(4) {
		t.Fatalf("usage = %#v, want output=4 total=4", body["usage"])
	}
}

func TestGatewayResponsesFailureFinalizesPartialTextItem(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{name: "failure", err: errors.New("fixture provider failed")},
		{name: "cancel", err: fmt.Errorf("wrapped cancel: %w", context.Canceled)},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			cfg, _ := gatewayTestConfig(t, "secret-token")
			fake := &fakeStreamer{start: func(_ context.Context, _ forwarder.ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
				if err := sink(modeladapter.ModelEvent{Kind: modeladapter.ModelEventKindTextDelta, Text: "partial"}); err != nil {
					return err
				}
				return test.err
			}}
			response := doGatewayRequest(t, New(fake, staticConfig{cfg: cfg}).Handler(), http.MethodPost, responsesPath, "secret-token", `{"model":"public-a","stream":true,"input":"hello"}`)
			events := decodeGatewaySSE(t, response.Body.String())
			terminal := assertGatewaySingleTerminal(t, events, "response.failed")
			body := gatewayResponseObject(t, terminal)
			output, ok := body["output"].([]any)
			if !ok || len(output) != 1 {
				t.Fatalf("failed output = %#v, want one finalized partial item", body["output"])
			}
			item, ok := output[0].(map[string]any)
			if !ok || item["status"] == "in_progress" {
				t.Fatalf("failed output item left in_progress: %#v", output[0])
			}
			if item["status"] != "incomplete" {
				t.Fatalf("failed output item status = %v, want incomplete", item["status"])
			}
			content, ok := item["content"].([]any)
			if !ok || len(content) != 1 || content[0].(map[string]any)["text"] != "partial" {
				t.Fatalf("failed output item content = %#v, want partial text", item["content"])
			}
		})
	}
}
