package forwarder

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"cursor/gen/agentv1"
)

func TestClassifyCancelSource(t *testing.T) {
	for reason, want := range map[string]string{
		"":                                       cancelSourceUser,
		"user aborted":                           cancelSourceUser,
		"[canceled] Superseded by newer request": cancelSourceSuperseded,
		"new_message_submitted":                  cancelSourceSuperseded,
		"[canceled] RunSSE client disconnected":  cancelSourceDisconnect,
		"something else entirely":                cancelSourceUnknown,
	} {
		if got := classifyCancelSource(reason); got != want {
			t.Errorf("classifyCancelSource(%q)=%q want %q", reason, got, want)
		}
	}
}

func TestConversationImportDiagnosticsAreSafeAndCategorized(t *testing.T) {
	secret := []byte("TOP-SECRET-IMAGE-BYTES")
	for _, test := range []struct {
		name         string
		fixture      attachmentFixture
		wantCategory string
		wantSource   string
	}{
		{"integrity", attachmentFixture{kind: "image", form: formBlobIDWithData, data: secret, idOverride: digestTestBytes([]byte("other"))}, "attachment_integrity", "inline"},
		{"missing", attachmentFixture{kind: "video", form: formBareBlobID, data: secret}, "attachment_missing", "unresolved"},
	} {
		t.Run(test.name, func(t *testing.T) {
			capture := &stageTestCapture{}
			service := newStageTestService(t, capture)
			service.contentBlobs = NewContentBlobStore(t.TempDir())
			state, blobs, _, _, _ := attachmentTurnState(t, test.fixture)
			_, _, _, _, err := service.bootstrapRuntimeConversation(InboundIntent{
				RequestID: "req-import", ConversationID: "conv-import", Mode: agentv1.AgentMode_AGENT_MODE_AGENT,
				ConversationState: state, PreFetchedBlobs: blobs,
			})
			if err == nil {
				t.Fatal("非法附件导入应失败")
			}
			if len(capture.eventNamed(conversationImportStartedEvent)) != 1 {
				t.Fatalf("缺少 started 事件: %+v", capture.events())
			}
			failed := capture.eventNamed(conversationImportFailedEvent)
			if len(failed) != 1 {
				t.Fatalf("failed 事件数=%d", len(failed))
			}
			event := failed[0]
			if event.ErrorCategory != test.wantCategory || event.Fields["attachment_type"] != test.fixture.kind || event.Fields["blob_source"] != test.wantSource || event.ConversationID != "conv-import" || event.CursorRequestID != "req-import" {
				t.Fatalf("failed 事件字段异常: %#v", event)
			}
			encoded, err := json.Marshal(capture.events())
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), "TOP-SECRET") || strings.Contains(string(encoded), "decode imported") {
				t.Fatalf("诊断泄漏了内容或原始错误串: %s", encoded)
			}
		})
	}

	t.Run("completed", func(t *testing.T) {
		capture := &stageTestCapture{}
		service := newStageTestService(t, capture)
		service.contentBlobs = NewContentBlobStore(t.TempDir())
		state, blobs, _, _, _ := attachmentTurnState(t, attachmentFixture{kind: "document", form: formBlobIDWithData, data: secret})
		if _, _, _, _, err := service.bootstrapRuntimeConversation(InboundIntent{
			RequestID: "req-ok", ConversationID: "conv-ok", Mode: agentv1.AgentMode_AGENT_MODE_AGENT,
			ConversationState: state, PreFetchedBlobs: blobs,
		}); err != nil {
			t.Fatal(err)
		}
		done := capture.eventNamed(conversationImportCompletedEvent)
		if len(done) != 1 || done[0].Fields["imported_turns"] != 1 || len(capture.eventNamed(conversationImportFailedEvent)) != 0 {
			t.Fatalf("completed 事件异常: %+v", capture.events())
		}
	})
}

// 导入失败是请求终态：之后迟到的取消不得改写会话，也不得把失败改记成用户取消。
func TestLateCancelAfterImportFailureDoesNotAlterConversation(t *testing.T) {
	state, blobs, _, _, _ := attachmentTurnState(t, attachmentFixture{kind: "image", form: formBlobIDWithData,
		data: []byte("late-cancel"), idOverride: digestTestBytes([]byte("other"))})
	capture := &stageTestCapture{}
	var service *Service
	assertImportedHistoryFailureThroughBidiAppendWithSetup(t, state, blobs, "does not match payload sha256", func(created *Service) {
		service = created
		debug := newDebugRecorder(t.TempDir(), created.broker, debugRecorderTestConfig("basic"), capture)
		t.Cleanup(debug.Close)
		created.debug = debug
	})
	if len(capture.eventNamed(conversationImportFailedEvent)) != 1 {
		t.Fatalf("缺少导入失败事件: %+v", capture.events())
	}
	if terminal := capture.eventNamed(requestTerminalCommittedEvent); len(terminal) != 1 || terminal[0].Fields["result"] != "import_failed" {
		t.Fatalf("缺少 request_terminal_committed 事件: %+v", capture.events())
	}
	stream, ok := service.broker.Get("native-tool-failure-request")
	if !ok || stream == nil {
		t.Fatal("导入失败的请求应仍在 broker 中等待终态清理")
	}
	stream.mu.Lock()
	status := stream.Status
	stream.mu.Unlock()
	if status != StreamStatusFailed {
		t.Fatalf("导入失败未提交失败终态: status=%s", status)
	}
	// 迟到取消：不能产生取消接受事件、改写终态或历史。
	_ = service.dispatchInboundIntent(InboundIntent{Kind: "cancel", RequestID: "native-tool-failure-request", CancelReason: "late stop"})
	if len(capture.eventNamed(requestCancelReceivedEvent)) != 0 {
		t.Fatalf("导入失败后的迟到取消被当作有效取消: %+v", capture.events())
	}
	stream.mu.Lock()
	status = stream.Status
	stream.mu.Unlock()
	if status != StreamStatusFailed {
		t.Fatalf("迟到取消改写了失败终态: status=%s", status)
	}
	persisted, err := service.store.LoadConversation("native-tool-failure-conversation")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range persisted.Entries {
		if entry.Kind == "control" {
			t.Fatalf("迟到取消写入了 control 条目: %+v", entry)
		}
	}
}

// 导入失败后，修复附件并以同一 request_id 重试必须成功，且历史只导入一次。
func TestImportFailureThenRepairedRetryWithSameRequestID(t *testing.T) {
	data := []byte("repaired-image")
	badState, badBlobs, _, _, _ := attachmentTurnState(t, attachmentFixture{kind: "image", form: formBlobIDWithEmptyData, data: data})
	goodState, goodBlobs, _, _, _ := attachmentTurnState(t, attachmentFixture{kind: "image", form: formBlobIDWithEmptyData, data: data})
	goodBlobs = append(goodBlobs, &agentv1.PreFetchedBlob{Id: digestTestBytes(data), Value: data})

	for _, seqno := range []int64{1, 2} {
		t.Run(fmt.Sprintf("seqno-%d", seqno), func(t *testing.T) {
			harness := newBidiRunHarness(t)
			const requestID, conversationID = "retry-request", "retry-conversation"
			err := harness.run(requestID, 1, conversationID, badState, badBlobs, "first try")
			if err == nil || connect.CodeOf(err) != connect.CodeInternal || !strings.Contains(err.Error(), "missing imported attachment blob") {
				t.Fatalf("缺失附件应导入失败: %v", err)
			}
			if persisted, loadErr := harness.service.store.LoadConversation(conversationID); loadErr == nil && persisted != nil && len(persisted.Entries) > 0 {
				t.Fatalf("导入失败写入了历史: %d 条", len(persisted.Entries))
			}
			if err := harness.run(requestID, seqno, conversationID, goodState, goodBlobs, "second try"); err != nil {
				t.Fatalf("修复后同 request_id 重试失败: %v", err)
			}
			req := harness.nextProviderRequest()
			if !requestHasImage(req, data) {
				t.Fatalf("重试后的 provider 请求缺少历史图片: %#v", req.Messages)
			}
			persisted, err := harness.service.store.LoadConversation(conversationID)
			if err != nil || persisted == nil {
				t.Fatalf("重试后会话未持久化: %v", err)
			}
			assistant, user := 0, 0
			for _, entry := range persisted.Entries {
				if entry.Kind != "model_message" {
					continue
				}
				switch entry.Role {
				case "assistant":
					assistant++
				case "user":
					user++
				}
			}
			if user != 1 || assistant != 1 {
				t.Fatalf("历史被重复导入: user=%d assistant=%d", user, assistant)
			}
		})
	}
}

// 已换代的旧请求导入失败，不得把新一代请求终止掉，也不记录终态事件。
func TestImportFailureTerminalDoesNotTerminateNewerGeneration(t *testing.T) {
	capture := &stageTestCapture{}
	service := newStageTestService(t, capture)
	stream, oldSource, err := service.broker.openStreamWithSource("gen-request", "gen-conv", 1, "m", "m", agentv1.AgentMode_AGENT_MODE_AGENT, "old")
	if err != nil || stream == nil {
		t.Fatalf("open stream: %v", err)
	}
	if _, _, err := service.broker.openStreamWithSource("gen-request", "gen-conv", 2, "m", "m", agentv1.AgentMode_AGENT_MODE_AGENT, "new"); err != nil {
		t.Fatal(err)
	}
	service.commitImportFailureTerminal(InboundIntent{RequestID: "gen-request", ConversationID: "gen-conv"}, stream, oldSource,
		&importedAttachmentError{Kind: "image", Field: "blob_id", Category: "missing", message: "x"})
	stream.mu.Lock()
	status := stream.Status
	stream.mu.Unlock()
	if isTerminalStreamStatus(status) {
		t.Fatalf("旧代次的导入失败终止了新一代请求: status=%s", status)
	}
	if len(capture.eventNamed(requestTerminalCommittedEvent)) != 0 {
		t.Fatal("被换代的旧来源不应记录终态事件")
	}
}
