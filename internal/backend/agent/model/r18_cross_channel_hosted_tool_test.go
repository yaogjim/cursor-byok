package modeladapter

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	legacyruntime "cursor/internal/runtime"
)

// R18 离线现状验证：只使用本地 httptest 渠道、真实 FallbackAwareRouter/OpenAIAdapter
// 路由链与合成 token，不访问真实上游或用户资料。
const r18SyntheticToken = "synthetic-r18-token"

func r18FunctionToolJSON() json.RawMessage {
	return json.RawMessage(`{"type":"function","function":{"name":"Read","parameters":{"type":"object"}}}`)
}

func r18FallbackPlan(primary, secondary *httptest.Server) *legacyruntime.ChannelPlan {
	primaryChannel := openaiHTTPChannel("r18-primary", primary)
	primaryChannel.APIKey = r18SyntheticToken
	secondaryChannel := openaiHTTPChannel("r18-secondary", secondary)
	secondaryChannel.APIKey = r18SyntheticToken
	return &legacyruntime.ChannelPlan{
		Channels:        []legacyruntime.ResolvedChannel{primaryChannel, secondaryChannel},
		FallbackEnabled: true,
		MaxHttpAttempts: 5,
		MaxWaitSeconds:  8,
	}
}

func r18HostedFallbackPlan(primary, secondary *httptest.Server, extraParamsJSON string) *legacyruntime.ChannelPlan {
	plan := r18FallbackPlan(primary, secondary)
	for index := range plan.Channels {
		// 渠道级配置才会映射到最终请求体（applyChannelToRequest 覆盖请求级字段）。
		plan.Channels[index].OpenAIExtraParamsEnabled = true
		plan.Channels[index].OpenAIExtraParamsJSON = extraParamsJSON
	}
	return plan
}

func startR18EmptyOpenAIStream(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		writer.Header().Set("Content-Type", "text/event-stream")
		writer.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	return server, &hits
}

func r18SSEContent(body string) string {
	return "data: {\"choices\":[{\"delta\":{\"content\":\"" + body + "\"},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: [DONE]\n\n"
}

// TestR18CurrentBehaviorHostedTool2xxEmptyStreamSwitchesChannel 是现状测试，不是策略要求。
// 已知风险：同渠道重试已被托管工具门禁抑制（主渠道只收到 1 次请求），但
// FallbackAwareRouter 的安全门禁不读取该事实，仍把携带上游托管工具的同一请求发往第二渠道。
// 请求重发不等于托管工具已重复执行；这里只记录实际发出的渠道请求计数。
// 如果未来明确限制含托管工具的跨渠道切换，应将本测试改为新策略的回归断言。
func TestR18CurrentBehaviorHostedTool2xxEmptyStreamSwitchesChannel(t *testing.T) {
	var primaryHits, secondaryHits atomic.Int32
	var mu sync.Mutex
	hostedTools := make([]bool, 0, 2)
	authorizations := make([]string, 0, 2)
	recordRequest := func(writer http.ResponseWriter, request *http.Request) bool {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return false
		}
		var payload struct {
			Tools []map[string]any `json:"tools"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return false
		}
		hosted := false
		for _, tool := range payload.Tools {
			if tool["type"] == "web_search" {
				hosted = true
			}
		}
		mu.Lock()
		hostedTools = append(hostedTools, hosted)
		authorizations = append(authorizations, request.Header.Get("Authorization"))
		mu.Unlock()
		return true
	}

	primary := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		primaryHits.Add(1)
		if !recordRequest(writer, request) {
			return
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		writer.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(primary.Close)
	secondary := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		secondaryHits.Add(1)
		if !recordRequest(writer, request) {
			return
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(writer, r18SSEContent("fallback-ok"))
	}))
	t.Cleanup(secondary.Close)

	req := fallbackHTTPRequest()
	req.RequestID = "r18-request-hosted"
	req.ModelCallID = "r18-call-hosted"
	req.Tools = []json.RawMessage{r18FunctionToolJSON()}
	// 通过渠道级 extra params 注入真正由上游执行的托管 web_search 工具。
	hostedExtraParamsJSON := `{"tools":[{"type":"web_search"}]}`
	req.OpenAIExtraParamsEnabled = true
	req.OpenAIExtraParamsJSON = hostedExtraParamsJSON

	events := make([]ModelEvent, 0, 4)
	plan := r18HostedFallbackPlan(primary, secondary, hostedExtraParamsJSON)
	err := newHTTPFallbackRouter(plan, fallbackTestRetry()).Stream(context.Background(), req, func(event ModelEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatalf("stream error = %v, want nil after channel switch", err)
	}
	if got := primaryHits.Load(); got != 1 {
		t.Fatalf("primary hits = %d, want 1 (hosted tool suppresses same-channel retry)", got)
	}
	if got := secondaryHits.Load(); got != 1 {
		t.Fatalf("secondary hits = %d, want 1 (current behavior switches with hosted tool)", got)
	}
	mu.Lock()
	gotHosted := append([]bool(nil), hostedTools...)
	gotAuth := append([]string(nil), authorizations...)
	mu.Unlock()
	if len(gotHosted) != 2 || !gotHosted[0] || !gotHosted[1] {
		t.Fatalf("hosted web_search seen per request = %v, want [true true]", gotHosted)
	}
	for _, auth := range gotAuth {
		if auth != "Bearer "+r18SyntheticToken {
			t.Fatalf("authorization = %q, want synthetic token only", auth)
		}
	}
	assertOpenAIEventKindCount(t, events, ModelEventKindTextDelta, 1)
	assertOpenAIEventKindCount(t, events, ModelEventKindTurnFinished, 1)
}

// TestR18NoTools2xxEmptyStreamRetriesSameChannelThenSwitches 记录普通无工具请求的基线：
// 2xx 空流允许同渠道重试一次，主渠道失败后切换到第二渠道并成功。
func TestR18NoTools2xxEmptyStreamRetriesSameChannelThenSwitches(t *testing.T) {
	primary, primaryHits := startR18EmptyOpenAIStream(t)
	var secondaryHits atomic.Int32
	secondary := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		secondaryHits.Add(1)
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(writer, r18SSEContent("no-tools-ok"))
	}))
	t.Cleanup(secondary.Close)

	req := fallbackHTTPRequest()
	req.RequestID = "r18-request-no-tools"
	req.ModelCallID = "r18-call-no-tools"
	req.Tools = nil

	events := make([]ModelEvent, 0, 4)
	err := newHTTPFallbackRouter(r18FallbackPlan(primary, secondary), fallbackTestRetry()).Stream(context.Background(), req, func(event ModelEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatalf("stream error = %v, want nil after channel switch", err)
	}
	if got := primaryHits.Load(); got != 2 {
		t.Fatalf("primary hits = %d, want 2 (one same-channel retry)", got)
	}
	if got := secondaryHits.Load(); got != 1 {
		t.Fatalf("secondary hits = %d, want 1", got)
	}
	assertOpenAIEventKindCount(t, events, ModelEventKindTextDelta, 1)
	assertOpenAIEventKindCount(t, events, ModelEventKindTurnFinished, 1)
}

// TestR18ExplicitRateLimit429RetriesSameChannelThenSwitches 记录明确限流基线：
// 429 带 Retry-After 时同渠道重试一次，预算耗尽后切换到第二渠道。
func TestR18ExplicitRateLimit429RetriesSameChannelThenSwitches(t *testing.T) {
	primary, primaryHits := startOpenAIScript(t, []httpScriptStep{{
		status:     http.StatusTooManyRequests,
		retryAfter: "1",
		body:       `{"error":"rate_limited"}`,
	}})
	secondary, secondaryHits := startOpenAIScript(t, []httpScriptStep{{
		status: http.StatusOK,
		body:   r18SSEContent("rate-limit-fallback-ok"),
	}})

	req := fallbackHTTPRequest()
	req.RequestID = "r18-request-429"
	req.ModelCallID = "r18-call-429"
	req.Tools = []json.RawMessage{r18FunctionToolJSON()}

	events := make([]ModelEvent, 0, 4)
	err := newHTTPFallbackRouter(r18FallbackPlan(primary, secondary), fallbackTestRetry()).Stream(context.Background(), req, func(event ModelEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatalf("stream error = %v, want nil after channel switch", err)
	}
	if got := primaryHits.Load(); got != 2 {
		t.Fatalf("primary hits = %d, want 2 (429 retries same channel once)", got)
	}
	if got := secondaryHits.Load(); got != 1 {
		t.Fatalf("secondary hits = %d, want 1", got)
	}
	if len(events) == 0 {
		t.Fatal("expected events from secondary channel")
	}
	foundText := false
	for _, event := range events {
		if event.Kind == ModelEventKindTextDelta && strings.Contains(event.Text, "rate-limit-fallback-ok") {
			foundText = true
		}
	}
	if !foundText {
		t.Fatalf("expected secondary text delta, got %#v", events)
	}
	assertOpenAIEventKindCount(t, events, ModelEventKindTurnFinished, 1)
}
