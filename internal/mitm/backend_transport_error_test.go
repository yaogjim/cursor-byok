package mitm

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"cursor/internal/observability"
)

type testNetTimeoutError struct {
	message string
}

func (err testNetTimeoutError) Error() string   { return err.message }
func (err testNetTimeoutError) Timeout() bool   { return true }
func (err testNetTimeoutError) Temporary() bool { return true }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestClassifyBackendTransportError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{name: "nil", err: nil, want: ""},
		{name: "request canceled", err: context.Canceled, want: "request_canceled"},
		{name: "refused", err: &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}, want: "connection_refused"},
		{name: "reset", err: &url.Error{Op: "Post", URL: "http://127.0.0.1/x", Err: &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}}, want: "connection_reset"},
		{name: "response header timeout", err: testNetTimeoutError{message: "net/http: timeout awaiting response headers"}, want: "response_header_timeout"},
		{name: "deadline", err: context.DeadlineExceeded, want: "upstream_timeout"},
		{name: "other", err: errors.New("boom"), want: "other"},
	}
	for _, test := range cases {
		if got := classifyBackendTransportError(test.err); got != test.want {
			t.Fatalf("%s: classify = %q, want %q", test.name, got, test.want)
		}
	}
}

func TestBackendForwardTransportErrorKindReachesCapture(t *testing.T) {
	capture := &recordingCapture{}
	server, err := NewProxyServer("127.0.0.1:0", "http://127.0.0.1:1", "", "", nil, capture)
	if err != nil {
		t.Fatalf("NewProxyServer() error = %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "https://api2.cursor.sh/aiserver.v1.BidiService/BidiAppend", strings.NewReader("{}"))
	request.Host = "api2.cursor.sh"
	if _, err := server.forwardToServer(request, &connectState{ConnectionID: "conn-refused"}); err == nil {
		t.Fatal("expected backend unavailable")
	}
	finished := findFinishedEvent(t, capture.snapshot(), redactObservabilityPath("/aiserver.v1.BidiService/BidiAppend"))
	if finished.ErrorCategory != "backend_unavailable" || fieldString(finished, "transport_error_kind") != "connection_refused" {
		t.Fatalf("unexpected refused event: %+v fields=%#v", finished, finished.Fields)
	}

	timeoutCapture := &recordingCapture{}
	timeoutServer, err := NewProxyServer("127.0.0.1:0", "http://127.0.0.1:1", "", "", nil, timeoutCapture)
	if err != nil {
		t.Fatalf("NewProxyServer() error = %v", err)
	}
	timeoutServer.upstreamClient = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return nil, &url.Error{Op: "Post", URL: request.URL.String(), Err: testNetTimeoutError{message: "net/http: timeout awaiting response headers"}}
	})}
	timeoutRequest := httptest.NewRequest(http.MethodPost, "https://api2.cursor.sh/aiserver.v1.BidiService/BidiAppend", strings.NewReader("{}"))
	timeoutRequest.Host = "api2.cursor.sh"
	if _, err := timeoutServer.forwardToServer(timeoutRequest, &connectState{ConnectionID: "conn-timeout"}); err == nil {
		t.Fatal("expected response header timeout")
	}
	timeoutFinished := findFinishedEvent(t, timeoutCapture.snapshot(), redactObservabilityPath("/aiserver.v1.BidiService/BidiAppend"))
	if fieldString(timeoutFinished, "transport_error_kind") != "response_header_timeout" {
		t.Fatalf("unexpected timeout event: %+v fields=%#v", timeoutFinished, timeoutFinished.Fields)
	}
}

func findFinishedEvent(t *testing.T, events []observability.Event, route string) observability.Event {
	t.Helper()
	for _, event := range events {
		if event.Event == "backend_forward_finished" && event.Route == route {
			return event
		}
	}
	t.Fatalf("missing backend_forward_finished for %s: %+v", route, events)
	return observability.Event{}
}

// TestBackendUnavailableDiagnosticsPersistTransportKind 用真实 Recorder 验证
// 分类字段进入 diagnostics JSONL，并确认查询参数不会落盘。
func TestBackendUnavailableDiagnosticsPersistTransportKind(t *testing.T) {
	root := t.TempDir()
	recorder, err := observability.NewRecorder(root, observability.Settings{Mode: observability.ModeBasic, QueueSize: 512})
	if err != nil {
		t.Fatalf("new recorder: %v", err)
	}
	server, err := NewProxyServer("127.0.0.1:0", "http://127.0.0.1:1", "", "", nil, recorder)
	if err != nil {
		t.Fatalf("NewProxyServer() error = %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "https://api2.cursor.sh/aiserver.v1.BidiService/BidiAppend?api_key=query-secret-marker&token=token-secret-marker", strings.NewReader("{}"))
	request.Host = "api2.cursor.sh"
	if _, err := server.forwardToServer(request, &connectState{ConnectionID: "conn-persist"}); err == nil {
		t.Fatal("expected backend unavailable")
	}
	if err := recorder.Close(); err != nil {
		t.Fatalf("close recorder: %v", err)
	}

	events := readMitmDiagnostics(t, root)
	var finished observability.Event
	for _, event := range events {
		if event.Event == "backend_forward_finished" {
			finished = event
			break
		}
	}
	if finished.Event == "" {
		t.Fatalf("diagnostics missing backend_forward_finished: %+v", events)
	}
	if finished.Severity != observability.SeverityError || finished.ErrorCategory != "backend_unavailable" {
		t.Fatalf("unexpected persisted event: %+v", finished)
	}
	if kind, _ := finished.Fields["transport_error_kind"].(string); kind != "connection_refused" {
		t.Fatalf("transport_error_kind = %#v, want connection_refused", finished.Fields["transport_error_kind"])
	}
	if finished.Route != redactObservabilityPath("/aiserver.v1.BidiService/BidiAppend") {
		t.Fatalf("route was not normalized: %q", finished.Route)
	}
	raw := readMitmDiagnosticsRaw(t, root)
	if strings.Contains(raw, "query-secret-marker") || strings.Contains(raw, "token-secret-marker") {
		t.Fatalf("diagnostics persisted query secrets: %s", raw)
	}
}

func readMitmDiagnostics(t *testing.T, root string) []observability.Event {
	t.Helper()
	raw := readMitmDiagnosticsRaw(t, root)
	var events []observability.Event
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var event observability.Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("decode diagnostics line: %v", err)
		}
		events = append(events, event)
	}
	return events
}

func readMitmDiagnosticsRaw(t *testing.T, root string) string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, "diagnostics"))
	if err != nil {
		t.Fatalf("read diagnostics dir: %v", err)
	}
	var builder strings.Builder
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		payload, err := os.ReadFile(filepath.Join(root, "diagnostics", entry.Name()))
		if err != nil {
			t.Fatalf("read diagnostics shard: %v", err)
		}
		builder.Write(payload)
	}
	return builder.String()
}
