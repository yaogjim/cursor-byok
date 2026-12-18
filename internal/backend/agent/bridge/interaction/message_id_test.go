package interaction

import (
	"errors"
	"math"
	"testing"

	runtimecore "cursor/internal/backend/agent/core"
)

func TestInteractionBridgeMessageIDExhaustionFailsExplicitly(t *testing.T) {
	bridge := NewBridge()
	bridge.messageIDs.Seed(math.MaxUint32 - 1)
	invocation := runtimecore.ToolInvocation{
		CallID: "call-1", ToolName: "WebSearch", ArgsJSON: []byte(`{"search_term":"synthetic"}`),
	}

	message, pending, err := bridge.OpenQuery(invocation)
	if err != nil {
		t.Fatalf("OpenQuery() at the last id error = %v", err)
	}
	if got := message.GetInteractionQuery().GetId(); got != math.MaxUint32 || pending.InteractionID != "4294967295" {
		t.Fatalf("last id = (query %d, pending %q)", got, pending.InteractionID)
	}

	for _, tool := range []struct{ name, args string }{
		{"WebSearch", `{"search_term":"synthetic"}`},
		{"WebFetch", `{"url":"https://example.invalid/"}`},
		{"AskQuestion", `{"questions":[]}`},
		{"SwitchMode", `{"target_mode_id":"plan"}`},
	} {
		message, pending, err := bridge.OpenQuery(runtimecore.ToolInvocation{CallID: "c", ToolName: tool.name, ArgsJSON: []byte(tool.args)})
		if !errors.Is(err, runtimecore.ErrMessageIDExhausted) {
			t.Fatalf("OpenQuery(%s) after exhaustion error = %v, want ErrMessageIDExhausted", tool.name, err)
		}
		if message != nil || pending.InteractionID != "" {
			t.Fatalf("OpenQuery(%s) after exhaustion leaked a message or pending", tool.name)
		}
	}
}

func TestInteractionBridgeNeverIssuesZeroOrDuplicateIDs(t *testing.T) {
	bridge := NewBridge()
	seen := map[string]struct{}{}
	for i := 0; i < 50; i++ {
		_, pending, err := bridge.OpenQuery(runtimecore.ToolInvocation{
			CallID: "c", ToolName: "WebSearch", ArgsJSON: []byte(`{"search_term":"x"}`),
		})
		if err != nil {
			t.Fatalf("OpenQuery() error = %v", err)
		}
		if pending.InteractionID == "" || pending.InteractionID == "0" {
			t.Fatalf("invalid interaction id %q", pending.InteractionID)
		}
		if _, dup := seen[pending.InteractionID]; dup {
			t.Fatalf("duplicate interaction id %q", pending.InteractionID)
		}
		seen[pending.InteractionID] = struct{}{}
	}
}
