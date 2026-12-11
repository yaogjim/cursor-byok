package modeladapter

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"testing"
	"time"
)

func rawByteTruncatedError() error {
	return &StreamTruncatedError{Provider: "openai", Err: io.ErrUnexpectedEOF, RawBytesObserved: true}
}

func TestRunStreamWithZeroEventRecoveryAllowsHTTP200RawBytes(t *testing.T) {
	diagnostics := &StreamDiagnostics{}
	messages := []Message{{Role: "user", Content: "hello"}}
	tools := []json.RawMessage{json.RawMessage(`{"type":"function","function":{"name":"Read","parameters":{"type":"object"}}}`)}
	requests := make([]StreamRequest, 0, 2)
	calls := 0
	firstSinkCalls := 0
	secondSinkCalls := 0

	err := runStreamWithZeroEventRecovery(context.Background(), StreamRequest{
		Messages:          messages,
		Tools:             tools,
		StreamDiagnostics: diagnostics,
	}, func(ModelEvent) error {
		if calls == 1 {
			firstSinkCalls++
		} else {
			secondSinkCalls++
		}
		return nil
	}, func(_ context.Context, req StreamRequest, sink func(ModelEvent) error) error {
		calls++
		requests = append(requests, req)
		if calls == 1 {
			req.StreamDiagnostics.RecordHTTPResponse(&http.Response{StatusCode: http.StatusOK, Proto: "HTTP/2.0", Header: make(http.Header)}, 1, time.Now())
			req.StreamDiagnostics.RecordSSEEvent("response.created", "resp-1", 1, "in_progress")
			req.StreamDiagnostics.RecordBytes(14, time.Now())
			truncated := rawByteTruncatedError()
			req.StreamDiagnostics.RecordClose(truncated)
			return truncated
		}
		if req.StreamRecoveryAttempt != 1 || req.FallbackMaxAttempts != 1 {
			t.Fatalf("recovery request = %#v", req)
		}
		return sink(ModelEvent{Kind: ModelEventKindTextDelta, Text: "ok"})
	})
	if err != nil {
		t.Fatalf("recovery error = %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
	if firstSinkCalls != 0 || secondSinkCalls != 1 {
		t.Fatalf("sink calls = first:%d second:%d, want 0/1", firstSinkCalls, secondSinkCalls)
	}
	if !reflect.DeepEqual(requests[0].Messages, requests[1].Messages) {
		t.Fatalf("recovery changed messages: %#v vs %#v", requests[0].Messages, requests[1].Messages)
	}
	if !reflect.DeepEqual(requests[0].Tools, requests[1].Tools) {
		t.Fatalf("recovery changed tools: %#v vs %#v", requests[0].Tools, requests[1].Tools)
	}

	snapshot := diagnostics.Snapshot()
	if snapshot.StreamRecoveryAttempts != 1 {
		t.Fatalf("stream_recovery_attempts = %d, want 1", snapshot.StreamRecoveryAttempts)
	}
	if snapshot.RecoveryTrigger != RecoveryTriggerRawBytesEOF {
		t.Fatalf("recovery_trigger = %q, want %q", snapshot.RecoveryTrigger, RecoveryTriggerRawBytesEOF)
	}
	if snapshot.PreRecoveryByteCount != 14 || snapshot.PreRecoverySSEType != "response.created" {
		t.Fatalf("pre-recovery bytes/event = %#v", snapshot)
	}
	if snapshot.PreRecoveryHTTPStatus != http.StatusOK || snapshot.PreRecoveryHTTPAttempt != 1 {
		t.Fatalf("pre-recovery HTTP = status:%d attempt:%d", snapshot.PreRecoveryHTTPStatus, snapshot.PreRecoveryHTTPAttempt)
	}
	if snapshot.PreRecoveryCloseCause != StreamCloseCauseUnexpectedEOF {
		t.Fatalf("pre_recovery_close_cause = %q, want %q", snapshot.PreRecoveryCloseCause, StreamCloseCauseUnexpectedEOF)
	}
}

func TestRunStreamWithZeroEventRecoveryRawByteGate(t *testing.T) {
	okResponse := func() *http.Response {
		return &http.Response{StatusCode: http.StatusOK, Proto: "HTTP/2.0", Header: make(http.Header)}
	}

	cases := []struct {
		name              string
		prepare           func(*StreamDiagnostics, func(ModelEvent) error) error
		wantAttemptsAfter int
	}{
		{
			name: "model event observed",
			prepare: func(diagnostics *StreamDiagnostics, sink func(ModelEvent) error) error {
				diagnostics.RecordHTTPResponse(okResponse(), 1, time.Now())
				diagnostics.RecordBytes(14, time.Now())
				_ = sink(ModelEvent{Kind: ModelEventKindTextDelta, Text: "partial"})
				return rawByteTruncatedError()
			},
		},
		{
			name: "non 2xx status",
			prepare: func(diagnostics *StreamDiagnostics, _ func(ModelEvent) error) error {
				diagnostics.RecordHTTPResponse(&http.Response{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header)}, 1, time.Now())
				diagnostics.RecordBytes(14, time.Now())
				return rawByteTruncatedError()
			},
		},
		{
			name: "missing HTTP status",
			prepare: func(diagnostics *StreamDiagnostics, _ func(ModelEvent) error) error {
				diagnostics.RecordBytes(14, time.Now())
				return rawByteTruncatedError()
			},
		},
		{
			name: "recovery already attempted",
			prepare: func(diagnostics *StreamDiagnostics, _ func(ModelEvent) error) error {
				diagnostics.BeginStreamRecoveryAttemptWithTrigger(RecoveryTriggerZeroByteEOF)
				diagnostics.RecordHTTPResponse(okResponse(), 1, time.Now())
				diagnostics.RecordBytes(14, time.Now())
				return rawByteTruncatedError()
			},
			wantAttemptsAfter: 1,
		},
		{
			name: "HTTP attempt budget exhausted",
			prepare: func(diagnostics *StreamDiagnostics, _ func(ModelEvent) error) error {
				diagnostics.RecordHTTPResponse(okResponse(), 2, time.Now())
				diagnostics.RecordBytes(14, time.Now())
				return rawByteTruncatedError()
			},
		},
		{
			name: "JSON syntax error",
			prepare: func(diagnostics *StreamDiagnostics, _ func(ModelEvent) error) error {
				diagnostics.RecordHTTPResponse(okResponse(), 1, time.Now())
				diagnostics.RecordBytes(14, time.Now())
				return &json.SyntaxError{}
			},
		},
		{
			name: "provider terminal",
			prepare: func(diagnostics *StreamDiagnostics, _ func(ModelEvent) error) error {
				diagnostics.RecordHTTPResponse(okResponse(), 1, time.Now())
				diagnostics.RecordBytes(14, time.Now())
				return &ProviderTerminalStatusError{Provider: "openai", Status: "failed"}
			},
		},
		{
			name: "idle timeout",
			prepare: func(diagnostics *StreamDiagnostics, _ func(ModelEvent) error) error {
				diagnostics.RecordHTTPResponse(okResponse(), 1, time.Now())
				diagnostics.RecordBytes(14, time.Now())
				return &StreamIdleTimeoutError{Timeout: time.Second}
			},
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			diagnostics := &StreamDiagnostics{}
			calls := 0
			err := runStreamWithZeroEventRecovery(context.Background(), StreamRequest{StreamDiagnostics: diagnostics}, func(ModelEvent) error {
				return nil
			}, func(_ context.Context, _ StreamRequest, sink func(ModelEvent) error) error {
				calls++
				if calls > 1 {
					t.Fatal("unexpected recovery request")
				}
				return test.prepare(diagnostics, sink)
			})
			if err == nil || calls != 1 || diagnostics.Snapshot().StreamRecoveryAttempts != test.wantAttemptsAfter {
				t.Fatalf("err=%v calls=%d snapshot=%#v", err, calls, diagnostics.Snapshot())
			}
		})
	}
}

func TestRunStreamWithZeroEventRecoveryContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	diagnostics := &StreamDiagnostics{}
	calls := 0
	err := runStreamWithZeroEventRecovery(ctx, StreamRequest{StreamDiagnostics: diagnostics}, func(ModelEvent) error {
		return nil
	}, func(_ context.Context, _ StreamRequest, _ func(ModelEvent) error) error {
		calls++
		diagnostics.RecordHTTPResponse(&http.Response{StatusCode: http.StatusOK, Header: make(http.Header)}, 1, time.Now())
		diagnostics.RecordBytes(14, time.Now())
		cancel()
		return rawByteTruncatedError()
	})
	if err == nil || calls != 1 || diagnostics.Snapshot().StreamRecoveryAttempts != 0 {
		t.Fatalf("err=%v calls=%d snapshot=%#v", err, calls, diagnostics.Snapshot())
	}
}

func TestRunStreamWithZeroEventRecoveryStopsAfterOneRecoveryFailure(t *testing.T) {
	diagnostics := &StreamDiagnostics{}
	calls := 0
	err := runStreamWithZeroEventRecovery(context.Background(), StreamRequest{StreamDiagnostics: diagnostics}, func(ModelEvent) error {
		return nil
	}, func(_ context.Context, req StreamRequest, _ func(ModelEvent) error) error {
		calls++
		if calls > 2 {
			t.Fatalf("unexpected extra recovery request: calls=%d", calls)
		}
		if calls == 2 && (req.StreamRecoveryAttempt != 1 || req.FallbackMaxAttempts != 1) {
			t.Fatalf("recovery request = %#v", req)
		}
		diagnostics.RecordHTTPResponse(&http.Response{StatusCode: http.StatusOK, Header: make(http.Header)}, 1, time.Now())
		diagnostics.RecordBytes(14, time.Now())
		return rawByteTruncatedError()
	})
	if err == nil || calls != 2 {
		t.Fatalf("err=%v calls=%d, want error/2", err, calls)
	}
	if snapshot := diagnostics.Snapshot(); snapshot.StreamRecoveryAttempts != 1 {
		t.Fatalf("stream_recovery_attempts = %d, want 1", snapshot.StreamRecoveryAttempts)
	}
}

func TestRunStreamWithZeroEventRecoveryHostedToolFactGate(t *testing.T) {
	for _, hosted := range []bool{true, false} {
		name := "function tools only"
		if hosted {
			name = "hosted tool present"
		}
		t.Run(name, func(t *testing.T) {
			diagnostics := &StreamDiagnostics{}
			// 适配器在最终请求体定型后写入该事实；直接调用 L2 时由测试模拟。
			diagnostics.RecordProviderHostedToolPresence(hosted)
			calls := 0
			err := runStreamWithZeroEventRecovery(context.Background(), StreamRequest{StreamDiagnostics: diagnostics}, func(ModelEvent) error {
				return nil
			}, func(_ context.Context, _ StreamRequest, _ func(ModelEvent) error) error {
				calls++
				if calls == 1 {
					diagnostics.RecordHTTPResponse(&http.Response{StatusCode: http.StatusOK, Header: make(http.Header)}, 1, time.Now())
					diagnostics.RecordBytes(14, time.Now())
					return rawByteTruncatedError()
				}
				return nil
			})
			if hosted {
				if err == nil || calls != 1 || diagnostics.Snapshot().StreamRecoveryAttempts != 0 {
					t.Fatalf("blocked recovery err=%v calls=%d snapshot=%#v", err, calls, diagnostics.Snapshot())
				}
				return
			}
			if err != nil || calls != 2 || diagnostics.Snapshot().StreamRecoveryAttempts != 1 {
				t.Fatalf("allowed recovery err=%v calls=%d snapshot=%#v", err, calls, diagnostics.Snapshot())
			}
		})
	}
}
