package forwarder

// GAP-04：RunSSE 响应写端（stream.Send）失败的独立注入。
//
// 与 TestCheckpointTimingFixturePublishFailureSkipsSnapshot 的分工：
//   - 发布失败：服务端 broker.Publish 失败，进入 checkpoint 同步失败降级；
//   - 发送失败（本文件）：订阅侧 HTTP 响应写端失败，RunSSE 返回错误、释放订阅，
//     不进入 checkpoint 同步失败分支，也不终止流。
//
// 注入方式：在真实 connect 服务端流处理器前包一层 http.ResponseWriter，
// 打开开关后 Write 一律返回错误；客户端、broker、actor 均为真实实现。
// 全部使用合成数据和本机 httptest 服务，不触达任何外部端点。

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"cursor/gen/agentv1"
	"cursor/gen/aiserverv1"

	"connectrpc.com/connect"
)

// failingSSEResponseWriter 在 fail 打开后让每次 Write 失败，并记录失败次数。
type failingSSEResponseWriter struct {
	http.ResponseWriter
	fail     *atomic.Bool
	failures *atomic.Int32
}

var errInjectedRunSSESend = errors.New("injected RunSSE response write failure")

func (writer *failingSSEResponseWriter) Write(body []byte) (int, error) {
	if writer.fail.Load() {
		writer.failures.Add(1)
		return 0, errInjectedRunSSESend
	}
	return writer.ResponseWriter.Write(body)
}

func (writer *failingSSEResponseWriter) Flush() {
	if flusher, ok := writer.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Unwrap 让 http.ResponseController 能继续访问底层写端。
func (writer *failingSSEResponseWriter) Unwrap() http.ResponseWriter {
	return writer.ResponseWriter
}

type runSSESendFailureHarness struct {
	server   *httptest.Server
	fail     atomic.Bool
	failures atomic.Int32
	// served 每个 RunSSE 处理器返回（含 defer 的订阅释放）后发一个信号。
	served chan struct{}
}

func newRunSSESendFailureHarness(t *testing.T, service *Service) *runSSESendFailureHarness {
	t.Helper()
	harness := &runSSESendFailureHarness{served: make(chan struct{}, 8)}
	handler := connect.NewServerStreamHandler(checkpointTimingRunSSEPath, service.RunSSE)
	mux := http.NewServeMux()
	mux.HandleFunc(checkpointTimingRunSSEPath, func(w http.ResponseWriter, r *http.Request) {
		defer func() { harness.served <- struct{}{} }()
		handler.ServeHTTP(&failingSSEResponseWriter{
			ResponseWriter: w,
			fail:           &harness.fail,
			failures:       &harness.failures,
		}, r)
	})
	harness.server = httptest.NewServer(mux)
	t.Cleanup(harness.server.Close)
	return harness
}

func runSSEFailureStreamSnapshot(stream *ActiveStream) (subscribers int, status StreamStatus, orphanTimer bool, backlog int) {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	_, orphanTimer = stream.TimerTokens[providerTimerKey(streamTimerOrphanCancel, "")]
	return len(stream.Subscribers), stream.Status, orphanTimer, len(stream.Backlog)
}

func runSSEFailureWaitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// runSSEFailureSubscribe 通过 URL 对应的 RunSSE 订阅 requestID，返回消息通道与取消函数。
func runSSEFailureSubscribe(t *testing.T, baseURL string, httpClient *http.Client, requestID string) (<-chan *agentv1.AgentServerMessage, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	client := connect.NewClient[aiserverv1.BidiRequestId, agentv1.AgentServerMessage](httpClient, baseURL+checkpointTimingRunSSEPath)
	sse, err := client.CallServerStream(ctx, connect.NewRequest(&aiserverv1.BidiRequestId{RequestId: requestID}))
	if err != nil {
		cancel()
		t.Fatalf("RunSSE subscribe %s failed: %v", requestID, err)
	}
	messages := make(chan *agentv1.AgentServerMessage, 32)
	go func() {
		defer close(messages)
		for sse.Receive() {
			if message := sse.Msg(); message != nil {
				messages <- message
			}
		}
		_ = sse.Close()
	}()
	stop := func() {
		cancel()
		for range messages {
		}
	}
	t.Cleanup(stop)
	return messages, stop
}

func runSSEFailureExpectMessage(t *testing.T, messages <-chan *agentv1.AgentServerMessage, what string) *agentv1.AgentServerMessage {
	t.Helper()
	select {
	case message, ok := <-messages:
		if !ok || message == nil {
			t.Fatalf("%s: stream closed before a message arrived", what)
		}
		return message
	case <-time.After(3 * time.Second):
		t.Fatalf("%s: no message within 3s", what)
	}
	return nil
}

func TestRunSSESendFailureClosesConnectionAndKeepsOtherSessionsIntact(t *testing.T) {
	fixture := newCheckpointTimingFixture(t)
	service := fixture.service
	streamA := fixture.stream

	streamB, err := service.broker.OpenStream(
		"request-other-session", "conversation-other-session", 1, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "other session",
	)
	if err != nil {
		t.Fatalf("OpenStream(other session) error = %v", err)
	}
	t.Cleanup(func() { _ = service.broker.Cancel(streamB.RequestID, "test cleanup") })

	// 会话 B 的订阅走健康服务端：证明 A 的发送失败不会影响它。
	// 先发布一条事件：connect 服务端流在首条消息前不会刷出响应头，否则订阅调用会等到 5 秒心跳。
	if err := service.broker.Publish(streamB.RequestID, StreamEvent{Message: buildHeartbeatMessage()}); err != nil {
		t.Fatalf("Publish(B initial) error = %v", err)
	}
	messagesB, _ := runSSEFailureSubscribe(t, fixture.server.URL, fixture.server.Client(), streamB.RequestID)
	runSSEFailureExpectMessage(t, messagesB, "session B initial delivery")
	runSSEFailureWaitFor(t, "session B subscription", func() bool {
		subscribers, _, _, _ := runSSEFailureStreamSnapshot(streamB)
		return subscribers == 1
	})

	harness := newRunSSESendFailureHarness(t, service)

	// 会话 A 先产生一条待发送事件，再让订阅侧响应写端失效。
	if err := service.broker.Publish(streamA.RequestID, StreamEvent{Message: buildHeartbeatMessage()}); err != nil {
		t.Fatalf("Publish(A) error = %v", err)
	}
	harness.fail.Store(true)
	failingContext, cancelFailing := context.WithCancel(context.Background())
	defer cancelFailing()
	failingClient := connect.NewClient[aiserverv1.BidiRequestId, agentv1.AgentServerMessage](
		harness.server.Client(), harness.server.URL+checkpointTimingRunSSEPath,
	)
	if sse, err := failingClient.CallServerStream(failingContext, connect.NewRequest(&aiserverv1.BidiRequestId{RequestId: streamA.RequestID})); err == nil {
		// 响应写端已失效，客户端不会收到任何消息；只需要排空并关闭。
		for sse.Receive() {
			t.Fatalf("client received a message through a failed response writer: %v", sse.Msg())
		}
		_ = sse.Close()
	}

	select {
	case <-harness.served:
	case <-time.After(3 * time.Second):
		t.Fatal("RunSSE handler did not return after the send failure")
	}

	// 注入确实命中（而不是客户端主动断开）：写端失败至少一次，且 RunSSE 记录了 send_error。
	if harness.failures.Load() < 1 {
		t.Fatalf("injected write failures = %d, want >= 1", harness.failures.Load())
	}
	// 只有 A 经过失效写端，B 走健康服务端，因此全局恰好一条 send_error 即来自 A。
	if sendErrors := fixture.capture.byEvent("send_error"); len(sendErrors) != 1 {
		t.Fatalf("send_error records = %d, want 1", len(sendErrors))
	}
	// 与发布失败分支不等价：不得出现 checkpoint 同步失败降级或终态记录。
	if skipped := fixture.capture.byEvent("checkpoint_blob_sync_skipped"); len(skipped) != 0 {
		t.Fatalf("checkpoint_blob_sync_skipped = %d, want 0 (publish branch must stay separate)", len(skipped))
	}
	if terminal := fixture.capture.byEvent("terminal"); len(terminal) != 0 {
		t.Fatalf("terminal records = %d, want 0", len(terminal))
	}

	// 连接收口：A 的订阅已释放，流本身未终止，未发送成功的事件仍保留在 backlog，
	// 孤立订阅宽限定时器已登记（30 秒宽限期内允许重连）。
	runSSEFailureWaitFor(t, "session A orphan grace timer", func() bool {
		subscribers, status, orphanTimer, backlog := runSSEFailureStreamSnapshot(streamA)
		return subscribers == 0 && !isTerminalStreamStatus(status) && orphanTimer && backlog == 1
	})

	// 其它会话不受影响：B 仍有订阅，无孤立定时器，之后发布的事件照常送达。
	subscribersB, statusB, orphanB, _ := runSSEFailureStreamSnapshot(streamB)
	if subscribersB != 1 || isTerminalStreamStatus(statusB) || orphanB {
		t.Fatalf("session B after A failure: subscribers=%d status=%q orphanTimer=%v", subscribersB, statusB, orphanB)
	}
	if err := service.broker.Publish(streamB.RequestID, StreamEvent{Message: buildHeartbeatMessage()}); err != nil {
		t.Fatalf("Publish(B) error = %v", err)
	}
	delivered := runSSEFailureExpectMessage(t, messagesB, "session B delivery")
	if got, want := agentServerMessageCase(delivered), agentServerMessageCase(buildHeartbeatMessage()); got != want {
		t.Fatalf("session B message case = %s, want %s", got, want)
	}

	// 恢复：写端恢复后重新订阅 A，从游标 0 回放尚未成功送达的事件。
	harness.fail.Store(false)
	messagesA, _ := runSSEFailureSubscribe(t, harness.server.URL, harness.server.Client(), streamA.RequestID)
	replayed := runSSEFailureExpectMessage(t, messagesA, "session A replay after reconnect")
	if agentServerMessageCase(replayed) != agentServerMessageCase(buildHeartbeatMessage()) {
		t.Fatalf("replayed message case = %s, want %s", agentServerMessageCase(replayed), agentServerMessageCase(buildHeartbeatMessage()))
	}
}
