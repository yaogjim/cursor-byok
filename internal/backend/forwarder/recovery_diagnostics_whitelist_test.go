package forwarder

import (
	"context"
	"testing"
)

func TestDebugRecorderKeepsRecoveryAndHostedDiagnosticFields(t *testing.T) {
	capture := &debugRecorderTestCapture{}
	recorder := newDebugRecorder(t.TempDir(), nil, debugRecorderTestConfig("basic"), capture)
	t.Cleanup(recorder.Close)

	stats := ProviderStreamStats{
		Attempt:                1,
		Provider:               "openai",
		ProtocolFinalStatus:    "truncated",
		RecoveryTrigger:        "raw_bytes_eof",
		PreRecoveryByteCount:   14,
		PreRecoverySSEType:     "response.created",
		PreRecoveryHTTPStatus:  200,
		PreRecoveryHTTPAttempt: 1,
		PreRecoveryCloseCause:  "unexpected_eof",
		HostedToolPresent:      true,
		HostedItemObserved:     true,
		RetrySuppressionReason: "hosted_tool_present",
	}
	fields := providerTerminalFields("model-call-1", stats)
	// 真实 debug recorder 必须只保留白名单字段；这些敏感键即使意外进入
	// fields map 也不能出现在捕获的 Event.Fields 中。
	for _, forbidden := range []string{"body", "tool_name", "tool_args", "authorization", "api_key", "unknown_field"} {
		fields[forbidden] = "SECRET-CANARY"
	}
	recorder.LogProvider(context.Background(), "request-1", "conversation-1", "provider_stream_finished", fields)
	captured := capture.onlyCapture(t)

	expected := map[string]any{
		"recovery_trigger":                 "raw_bytes_eof",
		"pre_recovery_raw_byte_count":      int64(14),
		"pre_recovery_last_sse_event_type": "response.created",
		"pre_recovery_http_status":         "200",
		"pre_recovery_http_attempt":        1,
		"pre_recovery_close_cause":         "unexpected_eof",
		"hosted_tool_present":              true,
		"hosted_item_observed":             true,
		"retry_suppression_reason":         "hosted_tool_present",
	}
	for key, want := range expected {
		got, ok := captured.Event.Fields[key]
		if !ok {
			t.Fatalf("debug recorder whitelist dropped %q: %#v", key, captured.Event.Fields)
		}
		if got != want {
			t.Fatalf("debug recorder field %q = %#v, want %#v", key, got, want)
		}
	}
	for _, forbidden := range []string{"body", "tool_name", "tool_args", "authorization", "api_key", "unknown_field"} {
		if _, ok := captured.Event.Fields[forbidden]; ok {
			t.Fatalf("debug recorder exposed %q: %#v", forbidden, captured.Event.Fields)
		}
	}
}
