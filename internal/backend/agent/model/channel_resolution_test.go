// channel_resolution_test.go 验证“实际渠道事实”回调：
// 每次真正向某个渠道发起调用前触发一次，覆盖单渠道、fallback、全部失败与已有输出后禁止切换。
package modeladapter

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	legacyruntime "cursor/internal/runtime"
)

// resolutionRecorder 记录回调与适配器调用的相对顺序，用于证明“回调发生在派发之前”。
type resolutionRecorder struct {
	mu          sync.Mutex
	resolutions []ChannelResolution
	order       []string
}

func (recorder *resolutionRecorder) callback(resolution ChannelResolution) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.resolutions = append(recorder.resolutions, resolution)
	recorder.order = append(recorder.order, "resolved:"+resolution.ID)
}

func (recorder *resolutionRecorder) snapshot() []ChannelResolution {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return append([]ChannelResolution(nil), recorder.resolutions...)
}

func (recorder *resolutionRecorder) orderSnapshot() []string {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return append([]string(nil), recorder.order...)
}

// orderedAdapter 在适配器入口记录“收到的渠道”，其余行为委托给 controlledAdapter。
type orderedAdapter struct {
	inner    *controlledAdapter
	recorder *resolutionRecorder
}

func (adapter *orderedAdapter) Stream(ctx context.Context, req StreamRequest, sink func(ModelEvent) error) error {
	adapter.recorder.mu.Lock()
	adapter.recorder.order = append(adapter.recorder.order, "dispatch:"+req.ResolvedChannelID)
	adapter.recorder.mu.Unlock()
	return adapter.inner.Stream(ctx, req, sink)
}

func resolutionTestChannel(id, provider, model string) legacyruntime.ResolvedChannel {
	channel := makeTestChannel(id, provider)
	channel.Name = "name-" + id
	channel.Model = model
	return channel
}

func service503() error {
	return &HTTPStatusError{StatusCode: http.StatusServiceUnavailable, Attempt: 1}
}

func streamWithResolutionRecorder(t *testing.T, errs []error, emitAt int, channels ...legacyruntime.ResolvedChannel) (*resolutionRecorder, *controlledAdapter, error) {
	t.Helper()
	recorder := &resolutionRecorder{}
	controlled := &controlledAdapter{errs: errs, emitAt: emitAt}
	adapter := &orderedAdapter{inner: controlled, recorder: recorder}
	plan := &legacyruntime.ChannelPlan{Channels: channels, FallbackEnabled: true}
	router := newFallbackRouterForTest(adapter, plan)
	err := router.Stream(context.Background(), StreamRequest{
		ModelID:           "m1",
		OnChannelResolved: recorder.callback,
	}, func(ModelEvent) error { return nil })
	return recorder, controlled, err
}

func TestChannelResolutionSingleChannelRouterReportsOnce(t *testing.T) {
	recorder := &resolutionRecorder{}
	controlled := &controlledAdapter{errs: []error{nil}}
	channel := resolutionTestChannel("ch-only", "openai", "gpt-x")
	router := &Router{
		openai:    &orderedAdapter{inner: controlled, recorder: recorder},
		anthropic: &orderedAdapter{inner: controlled, recorder: recorder},
		resolver:  staticChannelResolver{channel: &channel},
	}
	if err := router.Stream(context.Background(), StreamRequest{ModelID: "m1", OnChannelResolved: recorder.callback}, func(ModelEvent) error { return nil }); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	got := recorder.snapshot()
	if len(got) != 1 {
		t.Fatalf("callback count = %d, want 1: %#v", len(got), got)
	}
	want := ChannelResolution{ID: "ch-only", Name: "name-ch-only", Provider: "openai", ProviderModel: "gpt-x", AttemptIndex: 1}
	if got[0] != want {
		t.Fatalf("resolution = %#v, want %#v", got[0], want)
	}
	// 回调必须先于适配器派发，才能代表“实际尝试”的事实。
	if order := recorder.orderSnapshot(); len(order) != 2 || order[0] != "resolved:ch-only" || order[1] != "dispatch:ch-only" {
		t.Fatalf("order = %v, want resolved before dispatch", order)
	}
}

func TestChannelResolutionFallbackDisabledSingleChannelPlanReportsPlannedChannel(t *testing.T) {
	recorder := &resolutionRecorder{}
	controlled := &controlledAdapter{errs: []error{nil}}
	plan := &legacyruntime.ChannelPlan{
		Channels:        []legacyruntime.ResolvedChannel{resolutionTestChannel("ch-a", "openai", "m-a"), resolutionTestChannel("ch-b", "openai", "m-b")},
		FallbackEnabled: false,
	}
	router := newFallbackRouterForTest(&orderedAdapter{inner: controlled, recorder: recorder}, plan)
	if err := router.Stream(context.Background(), StreamRequest{ModelID: "m1", OnChannelResolved: recorder.callback}, func(ModelEvent) error { return nil }); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	got := recorder.snapshot()
	if len(got) != 1 || got[0].ID != "ch-a" || got[0].IsFallback || got[0].AttemptIndex != 1 {
		t.Fatalf("resolutions = %#v, want single non-fallback ch-a", got)
	}
}

func TestChannelResolutionFallbackReportsEachAttemptAndFinalChannel(t *testing.T) {
	recorder, controlled, err := streamWithResolutionRecorder(t,
		[]error{service503(), nil}, 0,
		resolutionTestChannel("ch-a", "openai", "m-a"),
		resolutionTestChannel("ch-b", "openai", "m-b"),
	)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if controlled.calls != 2 {
		t.Fatalf("adapter calls = %d, want 2", controlled.calls)
	}
	got := recorder.snapshot()
	if len(got) != 2 {
		t.Fatalf("callback count = %d, want 2: %#v", len(got), got)
	}
	if got[0].ID != "ch-a" || got[0].AttemptIndex != 1 || got[0].IsFallback || got[0].FallbackFromID != "" {
		t.Fatalf("first resolution = %#v", got[0])
	}
	if got[1].ID != "ch-b" || got[1].ProviderModel != "m-b" || got[1].AttemptIndex != 2 || !got[1].IsFallback || got[1].FallbackFromID != "ch-a" {
		t.Fatalf("second resolution = %#v, want fallback ch-b from ch-a", got[1])
	}
	wantOrder := []string{"resolved:ch-a", "dispatch:ch-a", "resolved:ch-b", "dispatch:ch-b"}
	order := recorder.orderSnapshot()
	if len(order) != len(wantOrder) {
		t.Fatalf("order = %v, want %v", order, wantOrder)
	}
	for index := range wantOrder {
		if order[index] != wantOrder[index] {
			t.Fatalf("order = %v, want %v", order, wantOrder)
		}
	}
}

func TestChannelResolutionMultipleFallbacksAllFailKeepsLastAttemptedChannel(t *testing.T) {
	recorder, _, err := streamWithResolutionRecorder(t,
		[]error{service503(), service503(), service503()}, 0,
		resolutionTestChannel("ch-a", "openai", "m-a"),
		resolutionTestChannel("ch-b", "openai", "m-b"),
		resolutionTestChannel("ch-c", "openai", "m-c"),
	)
	if err == nil {
		t.Fatal("expected failure after all channels failed")
	}
	got := recorder.snapshot()
	if len(got) != 3 {
		t.Fatalf("callback count = %d, want 3: %#v", len(got), got)
	}
	last := got[len(got)-1]
	if last.ID != "ch-c" || last.AttemptIndex != 3 || !last.IsFallback || last.FallbackFromID != "ch-b" {
		t.Fatalf("last resolution = %#v, want ch-c fallback from ch-b", last)
	}
}

func TestChannelResolutionNoSwitchAfterOutputKeepsFirstChannel(t *testing.T) {
	recorder, controlled, err := streamWithResolutionRecorder(t,
		[]error{service503(), nil}, 1,
		resolutionTestChannel("ch-a", "openai", "m-a"),
		resolutionTestChannel("ch-b", "openai", "m-b"),
	)
	if err == nil {
		t.Fatal("expected failure: output already observed blocks fallback")
	}
	if controlled.calls != 1 {
		t.Fatalf("adapter calls = %d, want 1", controlled.calls)
	}
	got := recorder.snapshot()
	if len(got) != 1 || got[0].ID != "ch-a" || got[0].IsFallback {
		t.Fatalf("resolutions = %#v, want only ch-a", got)
	}
}

func TestChannelResolutionCallbackPanicDoesNotBreakRequest(t *testing.T) {
	controlled := &controlledAdapter{errs: []error{nil}}
	channel := resolutionTestChannel("ch-a", "openai", "m-a")
	router := &Router{openai: controlled, anthropic: controlled, resolver: staticChannelResolver{channel: &channel}}
	err := router.Stream(context.Background(), StreamRequest{
		ModelID:           "m1",
		OnChannelResolved: func(ChannelResolution) { panic("boom") },
	}, func(ModelEvent) error { return nil })
	if err != nil {
		t.Fatalf("Stream returned %v, want nil despite callback panic", err)
	}
	if controlled.calls != 1 {
		t.Fatalf("adapter calls = %d, want 1", controlled.calls)
	}
}

func TestChannelResolutionManagedCredentialRetryDoesNotReportAgain(t *testing.T) {
	recorder := &resolutionRecorder{}
	controlled := &controlledAdapter{errs: []error{&HTTPStatusError{StatusCode: http.StatusUnauthorized, Attempt: 1}, nil}}
	creds := &stubCredentialResolver{token: "managed-token", accountID: "acct-1", stable: true}
	router := &Router{
		openai:      &orderedAdapter{inner: controlled, recorder: recorder},
		credentials: creds,
		resolver: staticChannelResolver{channel: &legacyruntime.ResolvedChannel{
			ID:               "channel-codex",
			Provider:         "openai",
			BaseURL:          "https://api.openai.com/v1",
			CredentialSource: "codex",
			Model:            "gpt-5",
			OpenAIEndpoint:   "/v1/responses",
		}},
	}
	if err := router.Stream(context.Background(), StreamRequest{ModelID: "channel-codex", OnChannelResolved: recorder.callback}, func(ModelEvent) error { return nil }); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if controlled.calls != 2 {
		t.Fatalf("adapter calls = %d, want 2 (401 then retry with refreshed credential)", controlled.calls)
	}
	if got := recorder.snapshot(); len(got) != 1 || got[0].ID != "channel-codex" {
		t.Fatalf("resolutions = %#v, want exactly one for the unchanged channel", got)
	}
}

func TestChannelResolutionOmitsSecrets(t *testing.T) {
	recorder, _, err := streamWithResolutionRecorder(t, []error{nil}, 0, resolutionTestChannel("ch-a", "openai", "m-a"))
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	got := recorder.snapshot()
	if len(got) != 1 {
		t.Fatalf("resolutions = %#v", got)
	}
	// ChannelResolution 的字段集合是固定的：身份、provider、模型与尝试序号，没有 key/URL/header。
	text := got[0].ID + got[0].Name + got[0].Provider + got[0].ProviderModel + got[0].FallbackFromID
	for _, secret := range []string{"key-ch-a", "api.example.com"} {
		if strings.Contains(text, secret) {
			t.Fatalf("resolution leaks %q: %#v", secret, got[0])
		}
	}
}
