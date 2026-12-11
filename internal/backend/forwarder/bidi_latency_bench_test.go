package forwarder

// AC-2 隔离 HTTP 尾延迟夹具。仅在 BYOK_BIDI_BENCH=1 时运行，不进入默认测试套件。
//
// 链路：真实 connect HTTP BidiAppend -> append sequence -> per-stream actor -> RunSSE。
// provider 是 127.0.0.1:18200 上的真实 HTTP SSE 替身，返回固定 Ls 工具循环；客户端收到
// ExecServerMessage 后回 LsResult，收到 SetBlob 后回 SetBlobResult ACK。所有 append 由
// 客户端在发起 HTTP 时计时，样本不受服务端 5s 慢日志阈值影响。
//
// 本文件只用于隔离测量，不接触真实会话、配置或外部网络。

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/gen/agentv1"
	"cursor/gen/aiserverv1"
	modeladapter "cursor/internal/backend/agent/model"
	"cursor/internal/observability"
	legacyruntime "cursor/internal/runtime"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const (
	benchBackendAddr = "127.0.0.1:18190"
	benchProxyAddr   = "127.0.0.1:18180"
	benchMockAddr    = "127.0.0.1:18200"

	benchBackendBaseURL = "http://" + benchBackendAddr
	benchMockBaseURL    = "http://" + benchMockAddr

	benchAppendPath = "/aiserver.v1.BidiService/BidiAppend"
	benchRunSSEPath = "/agent.v1.AgentService/RunSSE"

	benchEntryCount = 40
	benchConvID     = "bench-conv"

	benchAppendKindRun       = "run"
	benchAppendKindExec      = "exec_result"
	benchAppendKindBlobACK   = "blob_ack"
	benchAppendKindOther     = "other"
	benchAppendKindUnknown   = "unknown"
	benchVersionBaseline     = "A"
	benchVersionCandidate    = "B"
	benchDiagnosticsEventMax = 20000
)

type benchConfig struct {
	sizes       []int
	groups      int
	target      int
	maxInflight int
	runTimeout  time.Duration
	outPath     string
}

func TestBidiLatencyBench(t *testing.T) {
	if strings.TrimSpace(os.Getenv("BYOK_BIDI_BENCH")) != "1" {
		t.Skip("set BYOK_BIDI_BENCH=1 to run the isolated Bidi latency bench")
	}
	cfg := loadBenchConfig(t)
	t.Setenv("HOME", t.TempDir())
	// 夹具只允许访问 127.0.0.1；清空代理环境，避免请求被外部代理接管。
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		t.Setenv(key, "")
	}
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")

	loadBefore := readLoadAverage()
	mock := newBenchMockProvider(t)
	proxyReservation := reserveBenchPort(t, benchProxyAddr)
	defer proxyReservation.Close()

	allResults := make([]*benchRunResult, 0, len(cfg.sizes)*cfg.groups*2)
	for _, size := range cfg.sizes {
		templateRoot := buildBenchTemplate(t, size)
		t.Logf("bench size=%dMB template=%s bytes=%d entries=%d", size, templateRoot.path, templateRoot.bytes, templateRoot.entries)
		sizeResults := make([]*benchRunResult, 0, cfg.groups*2)
		for group := 0; group < cfg.groups; group++ {
			for _, version := range benchVersionOrder(group) {
				label := version + strconv.Itoa(group)
				result := runBenchOnce(t, cfg, size, group, label, version, templateRoot, mock)
				sizeResults = append(sizeResults, result)
				allResults = append(allResults, result)
				t.Logf("bench size=%d group=%d version=%s planned=%d completed=%d failed=%d canceled=%d not_entered=%d p95=%.1fms p99=%.1fms checkpoints=%d execs=%d ack=%d duration=%s",
					size, group, label, result.Planned, result.Completed, result.Failed, result.Canceled, result.NotEntered,
					result.P95MS, result.P99MS, result.Checkpoints, result.ExecResults, result.BlobACKs, time.Duration(result.DurationMS)*time.Millisecond)
			}
		}
		reportBenchStability(t, size, sizeResults)
	}
	reportBenchReproduction(t, cfg, allResults)
	writeBenchResults(t, cfg.outPath, allResults, loadBefore, readLoadAverage())
}

func loadBenchConfig(t *testing.T) benchConfig {
	t.Helper()
	cfg := benchConfig{
		sizes:       []int{3, 6},
		groups:      1,
		target:      200,
		maxInflight: 64,
		runTimeout:  5 * time.Minute,
	}
	if raw := strings.TrimSpace(os.Getenv("BYOK_BIDI_BENCH_SIZES")); raw != "" {
		cfg.sizes = nil
		for _, part := range strings.Split(raw, ",") {
			value, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil || (value != 3 && value != 6) {
				t.Fatalf("BYOK_BIDI_BENCH_SIZES must contain 3 and/or 6, got %q", raw)
			}
			cfg.sizes = append(cfg.sizes, value)
		}
	}
	if raw := strings.TrimSpace(os.Getenv("BYOK_BIDI_BENCH_GROUPS")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value <= 0 {
			t.Fatalf("BYOK_BIDI_BENCH_GROUPS must be a positive integer, got %q", raw)
		}
		cfg.groups = value
	}
	if raw := strings.TrimSpace(os.Getenv("BYOK_BIDI_BENCH_TARGET")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value <= 0 {
			t.Fatalf("BYOK_BIDI_BENCH_TARGET must be a positive integer, got %q", raw)
		}
		cfg.target = value
	}
	if raw := strings.TrimSpace(os.Getenv("BYOK_BIDI_BENCH_MAX_INFLIGHT")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value <= 0 {
			t.Fatalf("BYOK_BIDI_BENCH_MAX_INFLIGHT must be a positive integer, got %q", raw)
		}
		cfg.maxInflight = value
	}
	if raw := strings.TrimSpace(os.Getenv("BYOK_BIDI_BENCH_TIMEOUT")); raw != "" {
		value, err := time.ParseDuration(raw)
		if err != nil || value <= 0 {
			t.Fatalf("BYOK_BIDI_BENCH_TIMEOUT must be a positive duration, got %q", raw)
		}
		cfg.runTimeout = value
	}
	cfg.outPath = strings.TrimSpace(os.Getenv("BYOK_BIDI_BENCH_OUT"))
	return cfg
}

func benchVersionOrder(group int) []string {
	if group%2 == 0 {
		return []string{benchVersionBaseline, benchVersionCandidate}
	}
	return []string{benchVersionCandidate, benchVersionBaseline}
}

// close 保留占位监听器，避免运行时被其他进程抢占。
func reserveBenchPort(t *testing.T, addr string) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("bench port %s is not available: %v", addr, err)
	}
	return listener
}

type benchTemplate struct {
	root    string
	path    string
	bytes   int64
	entries int
}

func buildBenchTemplate(t *testing.T, sizeMB int) benchTemplate {
	t.Helper()
	root := t.TempDir()
	store := NewConversationFileStore(root)
	entries := benchHistoryEntries(sizeMB)
	if _, err := store.SaveConversationWithEntries(benchConvID, &ConversationFile{
		ConversationID:     benchConvID,
		Mode:               "agent",
		RootConversationID: benchConvID,
	}, entries); err != nil {
		t.Fatalf("seed bench conversation: %v", err)
	}
	path := filepath.Join(root, benchConvID)
	info, err := os.Stat(filepath.Join(path, "context.json"))
	if err != nil {
		t.Fatalf("stat seeded context: %v", err)
	}
	return benchTemplate{root: root, path: path, bytes: info.Size(), entries: len(entries)}
}

// benchHistoryEntries 使用固定分布：偶数条为 user_message，奇数条为 assistant_text；
// 两档只有 assistant_text 文本长度不同，条目数量与种类完全一致。
func benchHistoryEntries(sizeMB int) []HistoryEntry {
	textBytes := 160000
	if sizeMB >= 6 {
		textBytes = 320000
	}
	entries := make([]HistoryEntry, 0, benchEntryCount)
	for i := 0; i < benchEntryCount; i++ {
		seq := int64(i + 1)
		entry := HistoryEntry{
			Seq:       seq,
			TurnSeq:   seq,
			RequestID: "bench-history",
			CreatedAt: time.Unix(1700000000+seq, 0).UTC(),
		}
		if i%2 == 0 {
			entry.Role = "user"
			entry.Kind = "user_message"
			raw, err := protojson.Marshal(&agentv1.UserMessage{
				Text:      fmt.Sprintf("bench question %d", i),
				MessageId: fmt.Sprintf("bench-message-%d", i),
			})
			if err != nil {
				panic(err)
			}
			entry.Payload = raw
		} else {
			entry.Role = "assistant"
			entry.Kind = "assistant_text"
			raw, err := json.Marshal(map[string]any{"text": strings.Repeat("x", textBytes)})
			if err != nil {
				panic(err)
			}
			entry.Payload = raw
		}
		entries = append(entries, entry)
	}
	return entries
}

type benchCapture struct {
	mu     sync.Mutex
	events []observability.Capture
}

func (capture *benchCapture) Record(_ context.Context, value observability.Capture) bool {
	switch value.Event.Event {
	case bidiStageEventName, actorCommandEventName, sessionStoreEventName:
	default:
		return false
	}
	capture.mu.Lock()
	if len(capture.events) < benchDiagnosticsEventMax {
		value.Event.Fields = cloneBenchFields(value.Event.Fields)
		capture.events = append(capture.events, value)
	}
	capture.mu.Unlock()
	return true
}

func cloneBenchFields(fields map[string]any) map[string]any {
	if len(fields) == 0 {
		return nil
	}
	cloned := make(map[string]any, len(fields))
	for key, value := range fields {
		cloned[key] = value
	}
	return cloned
}

func (capture *benchCapture) snapshot() []observability.Capture {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	return append([]observability.Capture(nil), capture.events...)
}

type benchLogConfig struct{}

func (benchLogConfig) ObservabilityLogMode(context.Context) string { return "" }

type benchResolver struct {
	baseURL string
	modelID string
}

func (resolver benchResolver) SelectChannelForModel(_ context.Context, modelID string) (*legacyruntime.ResolvedChannel, error) {
	if strings.TrimSpace(modelID) != resolver.modelID {
		return nil, fmt.Errorf("bench model %q is not configured", modelID)
	}
	return &legacyruntime.ResolvedChannel{
		ID:             "bench-channel",
		Name:           "bench-channel",
		Provider:       "openai",
		BaseURL:        resolver.baseURL,
		APIKey:         "bench-key",
		Model:          resolver.modelID,
		OpenAIEndpoint: "/v1/responses",
		// 合成历史约 3MB/6MB；放大窗口只用于避免 auto-compaction 改写测量链路。
		ContextWindowTokens: 10_000_000,
		MaxTokens:           8192,
	}, nil
}

// benchMockProvider 是 127.0.0.1:18200 上的真实 HTTP SSE 替身，只返回 Ls 工具调用。
type benchMockProvider struct {
	server  *http.Server
	calls   atomic.Int64
	maxCall atomic.Int64
}

func newBenchMockProvider(t *testing.T) *benchMockProvider {
	t.Helper()
	provider := &benchMockProvider{}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/responses", func(writer http.ResponseWriter, request *http.Request) {
		callIndex := provider.calls.Add(1)
		if _, err := io.Copy(io.Discard, request.Body); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		provider.maxCall.Store(callIndex)
		writer.Header().Set("Content-Type", "text/event-stream")
		writer.Header().Set("Cache-Control", "no-cache")
		flusher, _ := writer.(http.Flusher)
		callID := fmt.Sprintf("bench-call-%d", callIndex)
		arguments := `{\"path\":\".\"}`
		item := fmt.Sprintf(`{"type":"function_call","id":"bench-fc-%d","call_id":"%s","name":"Ls","arguments":"%s","status":"completed"}`, callIndex, callID, arguments)
		_, _ = fmt.Fprintf(writer, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"bench-resp-%d\",\"model\":\"bench-model\",\"status\":\"completed\",\"output\":[%s]}}\n\n", callIndex, item)
		_, _ = fmt.Fprint(writer, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	})
	listener, err := net.Listen("tcp", benchMockAddr)
	if err != nil {
		t.Fatalf("mock provider listen %s: %v", benchMockAddr, err)
	}
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	provider.server = server
	return provider
}

type benchAppendRecord struct {
	Seq       int64         `json:"seq"`
	Kind      string        `json:"kind"`
	StartedAt time.Time     `json:"started_at"`
	Duration  time.Duration `json:"duration"`
	Err       string        `json:"err,omitempty"`
	Status    string        `json:"status"` // completed / failed / canceled / not_entered / unfinished
}

type benchRunResult struct {
	SizeMB             int                 `json:"size_mb"`
	Group              int                 `json:"group"`
	Version            string              `json:"version"`
	Order              int                 `json:"order"`
	RequestID          string              `json:"request_id"`
	Conversation       string              `json:"conversation"`
	ContextBytes       int64               `json:"context_bytes"`
	Entries            int                 `json:"entries"`
	Planned            int                 `json:"planned"`
	Completed          int                 `json:"completed"`
	Failed             int                 `json:"failed"`
	Canceled           int                 `json:"canceled"`
	NotEntered         int                 `json:"not_entered"`
	Unfinished         int                 `json:"unfinished"`
	BlobACKs           int                 `json:"blob_acks"`
	ExecResults        int                 `json:"exec_results"`
	Checkpoints        int                 `json:"checkpoints"`
	CheckpointMessages int                 `json:"checkpoint_messages"`
	ExecMessages       int                 `json:"exec_messages"`
	SetBlobMessages    int                 `json:"set_blob_messages"`
	ProviderCall       int64               `json:"provider_calls"`
	P50MS              float64             `json:"p50_ms"`
	P95MS              float64             `json:"p95_ms"`
	P99MS              float64             `json:"p99_ms"`
	MaxMS              float64             `json:"max_ms"`
	DurationMS         int64               `json:"duration_ms"`
	WarmupMS           int64               `json:"warmup_ms"`
	SlowHandler        int                 `json:"slow_handler_total"`
	SlowSequence       int                 `json:"slow_sequence_wait"`
	SlowActor          int                 `json:"slow_actor_wait"`
	MaxActorKind       string              `json:"max_actor_kind,omitempty"`
	MaxActorMS         float64             `json:"max_actor_command_ms"`
	MaxStoreMS         float64             `json:"max_session_store_ms"`
	Appends            []benchAppendRecord `json:"appends"`
}

type benchDebugProvider struct {
	inner   *DefaultProviderGateway
	started atomic.Int64
	ended   atomic.Int64
	errMu   sync.Mutex
	lastErr string
}

func (provider *benchDebugProvider) StartStream(ctx context.Context, req ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
	provider.started.Add(1)
	err := provider.inner.StartStream(ctx, req, sink)
	provider.ended.Add(1)
	if err != nil {
		provider.errMu.Lock()
		provider.lastErr = err.Error()
		provider.errMu.Unlock()
	}
	return err
}

func runBenchOnce(t *testing.T, cfg benchConfig, sizeMB int, group int, label string, version string, template benchTemplate, mock *benchMockProvider) *benchRunResult {
	t.Helper()
	runID := fmt.Sprintf("bench-%d-%d-%s-%d", sizeMB, group, strings.ToLower(version), time.Now().UnixNano())
	historyRoot := t.TempDir()
	copyBenchConversation(t, template.path, filepath.Join(historyRoot, benchConvID))

	store := NewConversationFileStore(historyRoot)
	projector := NewHistoryProjector()
	resolver := benchResolver{baseURL: benchMockBaseURL, modelID: "bench-model"}
	debugProvider := &benchDebugProvider{inner: NewProviderGateway(resolver)}
	service := newServiceWithDependencies(
		store, projector,
		NewPromptCompiler(projector, NewToolCatalog(), NewReminderInjector(), nil),
		debugProvider, NewStreamBroker(),
	)
	service.resolver = resolver
	capture := &benchCapture{}
	service.debug = newDebugRecorder(historyRoot, service.broker, benchLogConfig{}, capture)
	t.Cleanup(service.debug.Close)

	requestID := runID
	server, listener := startBenchBackend(t, service)
	defer func() {
		_ = server.Close()
		_ = listener.Close()
	}()

	httpClient := &http.Client{
		Transport: &http.Transport{
			Proxy:               nil,
			MaxIdleConns:        256,
			MaxIdleConnsPerHost: 256,
			DisableCompression:  true,
		},
	}
	appendClient := connect.NewClient[aiserverv1.BidiAppendRequest, aiserverv1.BidiAppendResponse](
		httpClient, benchBackendBaseURL+benchAppendPath,
	)
	runSSEClient := connect.NewClient[aiserverv1.BidiRequestId, agentv1.AgentServerMessage](
		httpClient, benchBackendBaseURL+benchRunSSEPath,
	)

	driver := &benchDriver{
		t:            t,
		requestID:    requestID,
		appendClient: appendClient,
		slots:        make(chan struct{}, cfg.maxInflight),
		target:       cfg.target,
	}
	runCtx, runCancel := context.WithTimeout(context.Background(), cfg.runTimeout)
	defer runCancel()

	runPayload := benchRunRequestPayload(benchConvID)
	startedAt := time.Now()
	if err := driver.sendRunSync(runCtx, runPayload); err != nil {
		t.Fatalf("run BidiAppend failed: %v", err)
	}

	sseCtx, sseCancel := context.WithCancel(context.Background())
	defer sseCancel()
	sse, err := runSSEClient.CallServerStream(sseCtx, connect.NewRequest(&aiserverv1.BidiRequestId{RequestId: requestID}))
	if err != nil {
		t.Fatalf("RunSSE subscribe failed: %v", err)
	}
	defer func() { _ = sse.Close() }()

	readerDone := make(chan error, 1)
	go func() {
		readerDone <- driver.consumeRunSSE(sse)
	}()

	waitErr := driver.waitForTarget(runCtx)
	driver.stop()
	runCancel()
	sseCancel()
	service.CancelActiveProviders("bench stop")
	service.WaitForProvidersIdle(context.Background())

	var readerErr error
	select {
	case readerErr = <-readerDone:
	case <-time.After(10 * time.Second):
	}
	driver.waitAppends(30 * time.Second)
	if stream, ok := service.broker.Get(requestID); ok && stream != nil {
		stream.mu.Lock()
		t.Logf("bench stream request=%s status=%s phase=%s provider_active=%v pending_execs=%d reader_err=%v provider_calls=%d provider_started=%d provider_ended=%d provider_err=%s",
			requestID, stream.Status, stream.Phase, stream.ProviderActive, len(stream.PendingExecs),
			readerErr, mock.maxCall.Load(), debugProvider.started.Load(), debugProvider.ended.Load(), debugProvider.lastErr)
		stream.mu.Unlock()
	} else {
		t.Logf("bench stream request=%s missing reader_err=%v provider_calls=%d provider_started=%d provider_ended=%d provider_err=%s",
			requestID, readerErr, mock.maxCall.Load(), debugProvider.started.Load(), debugProvider.ended.Load(), debugProvider.lastErr)
	}

	result := driver.result(sizeMB, group, version, label, template)
	result.DurationMS = time.Since(startedAt).Milliseconds()
	if !driver.warmupDone.IsZero() {
		result.WarmupMS = driver.warmupDone.Sub(driver.warmupStart).Milliseconds()
	}
	result.ContextBytes = template.bytes
	result.Entries = template.entries
	result.ProviderCall = mock.maxCall.Load()
	if waitErr != nil {
		t.Logf("bench run %s ended without reaching target: %v", runID, waitErr)
	}
	applyBenchDiagnostics(result, capture.snapshot())
	return result
}

func startBenchBackend(t *testing.T, service *Service) (*http.Server, net.Listener) {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(benchAppendPath, connect.NewUnaryHandler(benchAppendPath, service.BidiAppend))
	mux.Handle(benchRunSSEPath, connect.NewServerStreamHandler(benchRunSSEPath, service.RunSSE))
	listener, err := net.Listen("tcp", benchBackendAddr)
	if err != nil {
		t.Fatalf("backend listen %s: %v", benchBackendAddr, err)
	}
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	return server, listener
}

func copyBenchConversation(t *testing.T, source string, destination string) {
	t.Helper()
	if err := os.MkdirAll(destination, 0o755); err != nil {
		t.Fatalf("create bench conversation dir: %v", err)
	}
	for _, name := range []string{"state.json", "context.json"} {
		data, err := os.ReadFile(filepath.Join(source, name))
		if err != nil {
			t.Fatalf("read template %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(destination, name), data, 0o644); err != nil {
			t.Fatalf("write run %s: %v", name, err)
		}
	}
}

func benchRunRequestPayload(conversationID string) []byte {
	payload, err := proto.Marshal(&agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_RunRequest{
		RunRequest: &agentv1.AgentRunRequest{
			ConversationId: stringPtr(conversationID),
			RequestedModel: &agentv1.RequestedModel{ModelId: "bench-model"},
			Action: &agentv1.ConversationAction{Action: &agentv1.ConversationAction_UserMessageAction{
				UserMessageAction: &agentv1.UserMessageAction{UserMessage: &agentv1.UserMessage{
					Text:      "bench tool loop",
					MessageId: "bench-user-message",
				}},
			}},
		},
	}})
	if err != nil {
		panic(err)
	}
	return payload
}

func benchExecResultPayload(message *agentv1.ExecServerMessage) []byte {
	payload, err := proto.Marshal(&agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_ExecClientMessage{
		ExecClientMessage: &agentv1.ExecClientMessage{
			Id:     message.GetId(),
			ExecId: message.GetExecId(),
			Message: &agentv1.ExecClientMessage_LsResult{
				LsResult: &agentv1.LsResult{Result: &agentv1.LsResult_Success{Success: &agentv1.LsSuccess{}}},
			},
		},
	}})
	if err != nil {
		panic(err)
	}
	return payload
}

func benchBlobACKPayload(blobRequestID uint32) []byte {
	payload, err := proto.Marshal(&agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_KvClientMessage{
		KvClientMessage: &agentv1.KvClientMessage{
			Id: blobRequestID,
			Message: &agentv1.KvClientMessage_SetBlobResult{
				SetBlobResult: &agentv1.SetBlobResult{},
			},
		},
	}})
	if err != nil {
		panic(err)
	}
	return payload
}

type benchDriver struct {
	t            *testing.T
	requestID    string
	appendClient *connect.Client[aiserverv1.BidiAppendRequest, aiserverv1.BidiAppendResponse]
	slots        chan struct{}
	target       int

	nextSeq   atomic.Int64
	measuring atomic.Bool
	stopped   atomic.Bool

	mu                         sync.Mutex
	records                    []*benchAppendRecord
	planned                    int
	completed                  int
	failed                     int
	canceled                   int
	notEntered                 int
	unfinished                 int
	execResults                int
	blobACKs                   int
	checkpoints                int
	execCompletedTotal         int
	execMessagesReceived       int
	setBlobMessagesReceived    int
	checkpointMessagesReceived int
	warmupDone                 time.Time
	warmupStart                time.Time
	appendWG                   sync.WaitGroup
	measureStart               time.Time
}

func (driver *benchDriver) sendRunSync(ctx context.Context, payload []byte) error {
	driver.warmupStart = time.Now()
	driver.nextSeq.Store(1)
	_, err := driver.appendClient.CallUnary(ctx, connect.NewRequest(&aiserverv1.BidiAppendRequest{
		RequestId:   &aiserverv1.BidiRequestId{RequestId: driver.requestID},
		AppendSeqno: 1,
		Data:        hex.EncodeToString(payload),
	}))
	return err
}

func (driver *benchDriver) consumeRunSSE(sse *connect.ServerStreamForClient[agentv1.AgentServerMessage]) error {
	for sse.Receive() {
		message := sse.Msg()
		if message == nil {
			continue
		}
		if driver.stopped.Load() {
			continue
		}
		if checkpoint := message.GetConversationCheckpointUpdate(); checkpoint != nil {
			driver.mu.Lock()
			driver.checkpoints++
			driver.checkpointMessagesReceived++
			driver.mu.Unlock()
			driver.maybeStartMeasuring()
			continue
		}
		if execMessage := message.GetExecServerMessage(); execMessage != nil {
			if execMessage.GetLsArgs() != nil {
				driver.mu.Lock()
				driver.execMessagesReceived++
				driver.mu.Unlock()
				driver.sendAppend(benchAppendKindExec, benchExecResultPayload(execMessage))
			}
			continue
		}
		if kvMessage := message.GetKvServerMessage(); kvMessage != nil {
			if kvMessage.GetSetBlobArgs() != nil {
				driver.mu.Lock()
				driver.setBlobMessagesReceived++
				driver.mu.Unlock()
				driver.sendAppend(benchAppendKindBlobACK, benchBlobACKPayload(kvMessage.GetId()))
			}
		}
	}
	return sse.Err()
}

func (driver *benchDriver) sendAppend(kind string, payload []byte) {
	if driver.stopped.Load() {
		return
	}
	seq := driver.nextSeq.Add(1)
	measuring := driver.measuring.Load()
	record := &benchAppendRecord{Seq: seq, Kind: kind}
	if measuring {
		driver.mu.Lock()
		driver.planned++
		driver.records = append(driver.records, record)
		driver.mu.Unlock()
	}
	driver.appendWG.Add(1)
	go func() {
		defer driver.appendWG.Done()
		select {
		case driver.slots <- struct{}{}:
			defer func() { <-driver.slots }()
		case <-time.After(30 * time.Second):
			if measuring {
				driver.mu.Lock()
				driver.notEntered++
				record.Status = "not_entered"
				driver.mu.Unlock()
			}
			return
		}
		record.StartedAt = time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_, err := driver.appendClient.CallUnary(ctx, connect.NewRequest(&aiserverv1.BidiAppendRequest{
			RequestId:   &aiserverv1.BidiRequestId{RequestId: driver.requestID},
			AppendSeqno: seq,
			Data:        hex.EncodeToString(payload),
		}))
		record.Duration = time.Since(record.StartedAt)
		if err != nil {
			record.Err = err.Error()
			record.Status = "failed"
			if connect.CodeOf(err) == connect.CodeCanceled || strings.Contains(err.Error(), context.Canceled.Error()) {
				record.Status = "canceled"
			}
		} else {
			record.Status = "completed"
		}
		driver.mu.Lock()
		if record.Status == "completed" && kind == benchAppendKindExec {
			driver.execCompletedTotal++
		}
		if !measuring {
			driver.mu.Unlock()
			return
		}
		if measuring {
			switch record.Status {
			case "completed":
				driver.completed++
			case "canceled":
				driver.canceled++
			default:
				driver.failed++
			}
			switch kind {
			case benchAppendKindExec:
				if record.Status == "completed" {
					driver.execResults++
				}
			case benchAppendKindBlobACK:
				if record.Status == "completed" {
					driver.blobACKs++
				}
			}
		}
		driver.mu.Unlock()
		driver.maybeStartMeasuring()
	}()
}

// maybeStartMeasuring 在首个 checkpoint 与至少两个工具结果完成后进入测量窗口，
// 让初始全量 Blob bootstrap 与首次投影落在预热段。
func (driver *benchDriver) maybeStartMeasuring() {
	if driver.measuring.Load() || driver.stopped.Load() {
		return
	}
	driver.mu.Lock()
	ready := driver.checkpoints > 0 && driver.execCompletedTotal >= 2
	driver.mu.Unlock()
	if !ready {
		return
	}
	if driver.measuring.CompareAndSwap(false, true) {
		driver.measureStart = time.Now()
		driver.warmupDone = driver.measureStart
	}
}

func (driver *benchDriver) waitForTarget(ctx context.Context) error {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	lastReport := time.Now()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			driver.mu.Lock()
			completed := driver.completed
			planned := driver.planned
			measuring := driver.measuring.Load()
			checkpoints := driver.checkpoints
			execTotal := driver.execCompletedTotal
			execMessages := driver.execMessagesReceived
			setBlobs := driver.setBlobMessagesReceived
			driver.mu.Unlock()
			if time.Since(lastReport) >= 10*time.Second {
				lastReport = time.Now()
				driver.t.Logf("bench progress request=%s measuring=%v planned=%d completed=%d checkpoints=%d execs=%d/%d setblobs=%d",
					driver.requestID, measuring, planned, completed, checkpoints, execMessages, execTotal, setBlobs)
			}
			if measuring && completed >= driver.target {
				return nil
			}
		}
	}
}

func (driver *benchDriver) stop() {
	driver.stopped.Store(true)
}

func (driver *benchDriver) waitAppends(timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		driver.appendWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
	}
	driver.mu.Lock()
	for _, record := range driver.records {
		switch record.Status {
		case "":
			record.Status = "unfinished"
			driver.unfinished++
		case "failed", "canceled", "not_entered":
		}
	}
	driver.mu.Unlock()
}

func (driver *benchDriver) result(sizeMB int, group int, version string, label string, template benchTemplate) *benchRunResult {
	driver.mu.Lock()
	defer driver.mu.Unlock()
	result := &benchRunResult{
		SizeMB:       sizeMB,
		Group:        group,
		Version:      version,
		Order:        0,
		RequestID:    driver.requestID,
		Conversation: "bench conversation (synthetic)",
		Planned:      driver.planned,
		Completed:    driver.completed,
		Failed:       driver.failed,
		Canceled:     driver.canceled,
		NotEntered:   driver.notEntered,
		Unfinished:   driver.unfinished,
		BlobACKs:     driver.blobACKs,
		ExecResults:  driver.execResults,
		Checkpoints:  driver.checkpoints,
	}
	result.CheckpointMessages = driver.checkpointMessagesReceived
	result.ExecMessages = driver.execMessagesReceived
	result.SetBlobMessages = driver.setBlobMessagesReceived
	durations := make([]float64, 0, len(driver.records))
	for _, record := range driver.records {
		if record.Status == "completed" {
			durations = append(durations, float64(record.Duration.Microseconds())/1000)
		}
		result.Appends = append(result.Appends, *record)
	}
	if len(durations) > 0 {
		sort.Float64s(durations)
		result.P50MS = benchPercentile(durations, 50)
		result.P95MS = benchPercentile(durations, 95)
		result.P99MS = benchPercentile(durations, 99)
		result.MaxMS = durations[len(durations)-1]
	}
	return result
}

// benchPercentile 使用 nearest-rank（与设计文档的判定口径一致）。
func benchPercentile(sorted []float64, percentile float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := int(math.Ceil(percentile / 100 * float64(len(sorted))))
	if rank < 1 {
		rank = 1
	}
	if rank > len(sorted) {
		rank = len(sorted)
	}
	return sorted[rank-1]
}

func applyBenchDiagnostics(result *benchRunResult, events []observability.Capture) {
	for _, event := range events {
		switch event.Event.Event {
		case bidiStageEventName:
			stage := benchFieldString(event.Event.Fields, "stage")
			switch stage {
			case "handler_total":
				if event.Event.DurationMS >= 5000 {
					result.SlowHandler++
				}
			case "sequence_wait":
				if event.Event.DurationMS >= 5000 {
					result.SlowSequence++
				}
			case "actor_wait":
				if event.Event.DurationMS >= 5000 {
					result.SlowActor++
				}
			}
		case actorCommandEventName:
			duration := float64(event.Event.DurationMS)
			if duration > result.MaxActorMS {
				result.MaxActorMS = duration
				result.MaxActorKind = benchFieldString(event.Event.Fields, "command_kind")
			}
		case sessionStoreEventName:
			if duration := float64(event.Event.DurationMS); duration > result.MaxStoreMS {
				result.MaxStoreMS = duration
			}
		}
	}
}

func benchFieldString(fields map[string]any, key string) string {
	if value, ok := fields[key].(string); ok {
		return value
	}
	return ""
}

func reportBenchStability(t *testing.T, sizeMB int, results []*benchRunResult) {
	t.Helper()
	if len(results) == 0 {
		return
	}
	p95s := make([]float64, 0, len(results))
	p99s := make([]float64, 0, len(results))
	for _, result := range results {
		p95s = append(p95s, result.P95MS)
		p99s = append(p99s, result.P99MS)
	}
	p95Range := benchRangePercent(p95s)
	p99Range := benchRangePercent(p99s)
	t.Logf("A/A stability size=%dMB runs=%d p95=%.1f..%.1fms (spread=%.1f%%) p99=%.1f..%.1fms (spread=%.1f%%)",
		sizeMB, len(results), benchMin(p95s), benchMax(p95s), p95Range, benchMin(p99s), benchMax(p99s), p99Range)
	if p99Range > 25 {
		t.Logf("A/A UNSTABLE size=%dMB: p99 inter-run spread %.1f%% > 25%%", sizeMB, p99Range)
	}
}

func reportBenchReproduction(t *testing.T, cfg benchConfig, results []*benchRunResult) {
	t.Helper()
	for _, sizeMB := range cfg.sizes {
		reproduced := 0
		total := 0
		for _, result := range results {
			if result.SizeMB != sizeMB {
				continue
			}
			total++
			if result.P99MS >= 5000 && (result.SlowSequence > 0 || result.SlowActor > 0) {
				reproduced++
			}
		}
		t.Logf("baseline reproduction size=%dMB: %d/%d runs p99>=5s with actor->sequence chain", sizeMB, reproduced, total)
		if total > 0 && reproduced < 3 {
			t.Logf("AC-2 STOP CONDITION size=%dMB: baseline did not reproduce in >=3/%d runs; no A/B verdict may be derived", sizeMB, total)
		}
	}
}

func benchRangePercent(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	minimum := benchMin(values)
	maximum := benchMax(values)
	if minimum <= 0 {
		return 0
	}
	return (maximum - minimum) / minimum * 100
}

func benchMin(values []float64) float64 {
	minimum := values[0]
	for _, value := range values[1:] {
		if value < minimum {
			minimum = value
		}
	}
	return minimum
}

func benchMax(values []float64) float64 {
	maximum := values[0]
	for _, value := range values[1:] {
		if value > maximum {
			maximum = value
		}
	}
	return maximum
}

func readLoadAverage() string {
	output, err := exec.Command("sysctl", "-n", "vm.loadavg").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

func writeBenchResults(t *testing.T, path string, results []*benchRunResult, loadBefore string, loadAfter string) {
	t.Helper()
	payload := map[string]any{
		"generated_at": time.Now().UTC().Format(time.RFC3339Nano),
		"load_before":  loadBefore,
		"load_after":   loadAfter,
		"results":      results,
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		t.Fatalf("marshal bench results: %v", err)
	}
	if strings.TrimSpace(path) == "" {
		t.Logf("bench results: %s", data)
		return
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write bench results %s: %v", path, err)
	}
	t.Logf("bench results written to %s", path)
}
