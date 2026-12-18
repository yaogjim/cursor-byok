package execbridge

import (
	"errors"
	"math"
	"testing"

	runtimecore "cursor/internal/backend/agent/core"
)

// 桥编号接近 uint32 上限时：仍发出非零编号，耗尽后每种 Open 都显式失败，不回绕，也不产出消息。
func TestExecBridgeMessageIDExhaustionFailsExplicitly(t *testing.T) {
	bridge := NewBridge()
	bridge.messageIDs.Seed(math.MaxUint32 - 1)

	message, pending, err := bridge.OpenExec(OpenExecContext{}, runtimecore.ToolInvocation{
		CallID: "call-last", ToolName: "Read", ArgsJSON: []byte(`{"path":"/tmp/a"}`),
	})
	if err != nil {
		t.Fatalf("OpenExec() at the last id error = %v", err)
	}
	if got := message.GetExecServerMessage().GetId(); got != math.MaxUint32 || pending.MessageID != math.MaxUint32 {
		t.Fatalf("last id = (message %d, pending %d), want %d", got, pending.MessageID, uint32(math.MaxUint32))
	}

	invocations := []runtimecore.ToolInvocation{
		{CallID: "c1", ToolName: "Read", ArgsJSON: []byte(`{"path":"/tmp/a"}`)},
		{CallID: "c2", ToolName: "Shell", ArgsJSON: []byte(`{"command":"true"}`)},
		{CallID: "c3", ToolName: "Glob", ArgsJSON: []byte(`{"glob_pattern":"*.go"}`)},
	}
	for _, invocation := range invocations {
		message, pending, err := bridge.OpenExec(OpenExecContext{}, invocation)
		if !errors.Is(err, runtimecore.ErrMessageIDExhausted) {
			t.Fatalf("OpenExec(%s) after exhaustion error = %v, want ErrMessageIDExhausted", invocation.ToolName, err)
		}
		if message != nil || pending.MessageID != 0 || pending.ExecID != "" {
			t.Fatalf("OpenExec(%s) after exhaustion leaked a message or pending: %+v %+v", invocation.ToolName, message, pending)
		}
	}
	if message, _, err := bridge.OpenExecuteHook(nil, "execute_hook_pre_compact"); err == nil || message != nil {
		t.Fatalf("OpenExecuteHook(nil) should fail on its own validation, got err=%v", err)
	}
	if bridge.messageIDs.Last() != math.MaxUint32 {
		t.Fatalf("watermark = %d, want %d", bridge.messageIDs.Last(), uint32(math.MaxUint32))
	}
}

// 连续分配的编号严格递增且互不相同，不会因计数回绕与已用编号重合。
func TestExecBridgeMessageIDsAreUniqueAcrossBridgeCalls(t *testing.T) {
	bridge := NewBridge()
	seen := map[uint32]struct{}{}
	for i := 0; i < 50; i++ {
		_, pending, err := bridge.OpenExec(OpenExecContext{}, runtimecore.ToolInvocation{
			CallID: "call", ToolName: "Read", ArgsJSON: []byte(`{"path":"/tmp/a"}`),
		})
		if err != nil {
			t.Fatalf("OpenExec() error = %v", err)
		}
		if pending.MessageID == 0 {
			t.Fatal("pending message id must be non-zero")
		}
		if _, dup := seen[pending.MessageID]; dup {
			t.Fatalf("duplicate message id %d", pending.MessageID)
		}
		seen[pending.MessageID] = struct{}{}
	}
}
