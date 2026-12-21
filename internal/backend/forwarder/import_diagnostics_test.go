package forwarder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"cursor/gen/agentv1"
	legacyruntime "cursor/internal/runtime"
)

// importDiagTestResolver 只返回固定渠道 ID，用来验证 planned_channel_id 取自 resolver 当前计划选中的渠道（不是实际 provider 渠道）。
type importDiagTestResolver struct{ id string }

func (resolver importDiagTestResolver) SelectChannelForModel(context.Context, string) (*legacyruntime.ResolvedChannel, error) {
	return &legacyruntime.ResolvedChannel{ID: resolver.id, BaseURL: "https://secret.example/v1", APIKey: "sk-should-never-appear"}, nil
}

// combineAttachmentTurnStates 把多组附件夹具各自构造成一个回合，并按顺序合并成多回合历史。
func combineAttachmentTurnStates(t *testing.T, groups ...[]attachmentFixture) (*agentv1.ConversationStateStructure, []*agentv1.PreFetchedBlob) {
	t.Helper()
	combined := &agentv1.ConversationStateStructure{}
	var blobs []*agentv1.PreFetchedBlob
	for _, group := range groups {
		state, groupBlobs, _, _, _ := attachmentTurnState(t, group...)
		combined.Turns = append(combined.Turns, state.GetTurns()...)
		blobs = append(blobs, groupBlobs...)
	}
	return combined, blobs
}

func bootstrapForImportDiag(service *Service, conversationID string, state *agentv1.ConversationStateStructure, blobs []*agentv1.PreFetchedBlob, diag importDiagContext) error {
	_, _, _, _, err := service.bootstrapRuntimeConversationWithDiag(InboundIntent{
		RequestID: "req-diag", ConversationID: conversationID, Mode: agentv1.AgentMode_AGENT_MODE_AGENT,
		ConversationState: state, PreFetchedBlobs: blobs,
	}, diag)
	return err
}

func TestImportBlobResolvedEventsReportSourceAndDeduplicate(t *testing.T) {
	prefetchedData := []byte("PREFETCHED-SECRET-BYTES")
	localData := []byte("LOCAL-SECRET-BYTES")
	inlineData := []byte("INLINE-SECRET-BYTES")

	capture := &stageTestCapture{}
	service := newStageTestService(t, capture)
	service.resolver = importDiagTestResolver{id: "adapter-7"}
	service.contentBlobs = NewContentBlobStore(t.TempDir())
	if err := service.contentBlobs.Put(digestTestBytes(localData), localData); err != nil {
		t.Fatal(err)
	}

	state, blobs := combineAttachmentTurnStates(t,
		[]attachmentFixture{
			{kind: "image", form: formBareBlobID, data: prefetchedData},
			{kind: "document", form: formBlobIDWithEmptyData, data: localData},
			{kind: "video", form: formBlobIDWithData, data: inlineData},
		},
		// 第二个回合再次引用同一个预取附件：只计引用次数，不重复发事件。
		[]attachmentFixture{{kind: "image", form: formBareBlobID, data: prefetchedData}},
	)
	blobs = append(blobs, &agentv1.PreFetchedBlob{Id: digestTestBytes(prefetchedData), Value: prefetchedData})

	diag := importDiagContext{StreamGeneration: 7, GenerationBound: true}
	if err := bootstrapForImportDiag(service, "conv-diag-resolved", state, blobs, diag); err != nil {
		t.Fatalf("import error = %v", err)
	}

	resolved := capture.eventNamed(conversationImportBlobResolvedEvent)
	if len(resolved) != 2 {
		t.Fatalf("blob_resolved events = %d, want 2 (prefetched + local, inline only counted): %+v", len(resolved), resolved)
	}
	bySource := map[string]map[string]any{}
	for _, event := range resolved {
		source, _ := event.Fields["blob_source"].(string)
		bySource[source] = event.Fields
		if event.ConversationID != "conv-diag-resolved" || event.CursorRequestID != "req-diag" {
			t.Fatalf("event missing request/conversation association: %#v", event)
		}
		if fmt.Sprint(event.Fields["stream_generation"]) != "7" || event.Fields["planned_channel_id"] != "adapter-7" {
			t.Fatalf("event missing stream_generation/planned_channel_id: %#v", event.Fields)
		}
		// 导入发生在 provider 调用之前，只能给出“计划”渠道；不得出现易误解的裸 channel_id，
		// 也不得冒充实际渠道（actual_channel_id 只属于 provider 终态事件）。
		for _, forbidden := range []string{"channel_id", "actual_channel_id", "actual_channel_name", "fallback_used"} {
			if _, exists := event.Fields[forbidden]; exists {
				t.Fatalf("import event must not carry %q: %#v", forbidden, event.Fields)
			}
		}
	}
	prefetched, local := bySource["prefetched"], bySource["local"]
	if prefetched == nil || local == nil {
		t.Fatalf("sources = %#v, want prefetched and local", bySource)
	}
	if prefetched["attachment_type"] != "image" || fmt.Sprint(prefetched["reference_count"]) != "2" || fmt.Sprint(prefetched["turn_index"]) != "1" || fmt.Sprint(prefetched["data_size"]) != fmt.Sprint(len(prefetchedData)) {
		t.Fatalf("prefetched event fields = %#v", prefetched)
	}
	if local["attachment_type"] != "document" || local["blob_field"] != "blob_id_with_data" || fmt.Sprint(local["reference_count"]) != "1" || fmt.Sprint(local["turn_index"]) != "1" {
		t.Fatalf("local event fields = %#v", local)
	}

	completed := capture.eventNamed(conversationImportCompletedEvent)
	if len(completed) != 1 {
		t.Fatalf("completed events = %d, want 1", len(completed))
	}
	fields := completed[0].Fields
	if fmt.Sprint(fields["attachment_count"]) != "4" || fmt.Sprint(fields["resolved_attachment_count"]) != "3" || fmt.Sprint(fields["deduplicated_attachment_count"]) != "1" {
		t.Fatalf("completed summary = %#v, want attachment 4 / resolved 3 / dedup 1", fields)
	}

	encoded, err := json.Marshal(capture.events())
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"SECRET-BYTES", "sk-should-never-appear", "secret.example"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("diagnostics leaked %q: %s", forbidden, encoded)
		}
	}
}

func TestImportBlobResolvedEventsAreCapped(t *testing.T) {
	capture := &stageTestCapture{}
	service := newStageTestService(t, capture)
	service.contentBlobs = NewContentBlobStore(t.TempDir())
	total := maxImportedBlobResolvedEvents + 8
	fixtures := make([]attachmentFixture, 0, total)
	for index := 0; index < total; index++ {
		data := []byte(fmt.Sprintf("capped-image-%d", index))
		if err := service.contentBlobs.Put(digestTestBytes(data), data); err != nil {
			t.Fatal(err)
		}
		fixtures = append(fixtures, attachmentFixture{kind: "image", form: formBareBlobID, data: data})
	}
	state, blobs := combineAttachmentTurnStates(t, fixtures)
	if err := bootstrapForImportDiag(service, "conv-diag-capped", state, blobs, importDiagContext{}); err != nil {
		t.Fatalf("import error = %v", err)
	}
	if got := len(capture.eventNamed(conversationImportBlobResolvedEvent)); got != maxImportedBlobResolvedEvents {
		t.Fatalf("blob_resolved events = %d, want cap %d", got, maxImportedBlobResolvedEvents)
	}
	completed := capture.eventNamed(conversationImportCompletedEvent)
	if len(completed) != 1 || fmt.Sprint(completed[0].Fields["attachment_count"]) != fmt.Sprint(total) || fmt.Sprint(completed[0].Fields["resolved_attachment_count"]) != fmt.Sprint(total) {
		t.Fatalf("completed summary must still count every attachment: %+v", completed)
	}
}

func TestImportFailureEventCarriesTurnIndexAndGeneration(t *testing.T) {
	capture := &stageTestCapture{}
	service := newStageTestService(t, capture)
	service.contentBlobs = NewContentBlobStore(t.TempDir())
	missing := attachmentFixture{kind: "video", form: formBareBlobID, data: []byte("never-stored")}
	state, blobs := combineAttachmentTurnStates(t,
		[]attachmentFixture{{kind: "image", form: formBlobIDWithData, data: []byte("fine")}},
		[]attachmentFixture{missing},
	)
	diag := importDiagContext{StreamGeneration: 3, GenerationBound: true}
	if err := bootstrapForImportDiag(service, "conv-diag-failed", state, blobs, diag); err == nil {
		t.Fatal("missing attachment must fail the import")
	}
	failed := capture.eventNamed(conversationImportFailedEvent)
	if len(failed) != 1 {
		t.Fatalf("failed events = %d, want 1", len(failed))
	}
	fields := failed[0].Fields
	if fmt.Sprint(fields["turn_index"]) != "2" || fields["attachment_type"] != "video" || fields["blob_source"] != "unresolved" || fmt.Sprint(fields["stream_generation"]) != "3" {
		t.Fatalf("failed event fields = %#v, want turn_index 2 / video / unresolved / generation 3", fields)
	}
	if got := len(capture.eventNamed(conversationImportBlobResolvedEvent)); got != 0 {
		t.Fatalf("failed import emitted %d blob_resolved events", got)
	}
}

func TestImportDiagnosticsOffDoesNotAccumulateOrEmit(t *testing.T) {
	// 没有诊断捕获时，导入照常成功，且不会发生 nil 报告上的 panic。
	service := &Service{contentBlobs: NewContentBlobStore(t.TempDir()), broker: NewStreamBroker(), appendSeq: newAppendSequenceTracker()}
	data := []byte("no-capture")
	if err := service.contentBlobs.Put(digestTestBytes(data), data); err != nil {
		t.Fatal(err)
	}
	state, blobs := combineAttachmentTurnStates(t, []attachmentFixture{{kind: "image", form: formBareBlobID, data: data}})
	if err := bootstrapForImportDiag(service, "conv-diag-off", state, blobs, importDiagContext{}); err != nil {
		t.Fatalf("import error = %v", err)
	}
}

func TestImportedBlobSourcesReportOrigin(t *testing.T) {
	prefetchedData := []byte("p")
	localData := []byte("l")
	store := NewContentBlobStore(t.TempDir())
	if err := store.Put(digestTestBytes(localData), localData); err != nil {
		t.Fatal(err)
	}
	prefetched, err := newImportedBlobStore([]*agentv1.PreFetchedBlob{{Id: digestTestBytes(prefetchedData), Value: prefetchedData}})
	if err != nil {
		t.Fatal(err)
	}
	sources := importedBlobSources{prefetched: prefetched, local: contentBlobResolver{store: store}}
	for _, test := range []struct {
		name       string
		id         []byte
		wantSource string
		wantOK     bool
	}{
		{"prefetched", digestTestBytes(prefetchedData), importedBlobSourcePrefetched, true},
		{"local", digestTestBytes(localData), importedBlobSourceLocal, true},
		{"unresolved", digestTestBytes([]byte("absent")), importedBlobSourceUnresolved, false},
	} {
		_, source, ok := resolveImportedBlobWithSource(sources, test.id)
		if source != test.wantSource || ok != test.wantOK {
			t.Errorf("%s: source=%q ok=%v, want %q/%v", test.name, source, ok, test.wantSource, test.wantOK)
		}
	}
	// 不报告来源的 resolver 成功时按 local 归类；nil 视为未解析。
	if _, source, ok := resolveImportedBlobWithSource(importedPlainResolver{data: prefetchedData}, []byte("x")); !ok || source != importedBlobSourceLocal {
		t.Errorf("plain resolver source=%q ok=%v, want local/true", source, ok)
	}
	if _, source, ok := resolveImportedBlobWithSource(nil, []byte("x")); ok || source != importedBlobSourceUnresolved {
		t.Errorf("nil resolver source=%q ok=%v, want unresolved/false", source, ok)
	}
}

type importedPlainResolver struct{ data []byte }

func (resolver importedPlainResolver) resolve([]byte) ([]byte, bool) { return resolver.data, true }

func TestCancelDiagnosticPrefersTypedOriginOverReasonText(t *testing.T) {
	for _, test := range []struct {
		name   string
		intent InboundIntent
		want   string
	}{
		{"typed origin wins over reason text", InboundIntent{CancelOrigin: cancelSourceChannelSwitch, CancelReason: "user aborted"}, cancelSourceChannelSwitch},
		{"typed superseded", InboundIntent{CancelOrigin: cancelSourceSuperseded, CancelReason: "anything"}, cancelSourceSuperseded},
		{"typed disconnect with opaque reason", InboundIntent{CancelOrigin: cancelSourceDisconnect, CancelReason: "opaque"}, cancelSourceDisconnect},
		{"empty origin falls back to reason", InboundIntent{CancelReason: "user aborted"}, cancelSourceUser},
		{"empty origin unknown reason stays unknown", InboundIntent{CancelReason: "mystery"}, cancelSourceUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := cancelSourceForIntent(test.intent); got != test.want {
				t.Fatalf("cancelSourceForIntent() = %q, want %q", got, test.want)
			}
			capture := &stageTestCapture{}
			service := newStageTestService(t, capture)
			test.intent.RequestID, test.intent.ConversationID = "req-cancel-diag", "conv-cancel-diag"
			service.recordCancelDiagnostic(test.intent, requestCancelReceivedEvent, "accepted")
			events := capture.eventNamed(requestCancelReceivedEvent)
			if len(events) != 1 || events[0].Fields["cancel_source"] != test.want {
				t.Fatalf("event cancel_source = %+v, want %q", events, test.want)
			}
		})
	}
}

func TestClientCancelActionOriginIsClassifiedAtSource(t *testing.T) {
	for reason, want := range map[string]string{
		"":                      cancelSourceUser,
		"new_message_submitted": cancelSourceSuperseded,
		"something odd":         cancelSourceUnknown,
	} {
		if got := classifyClientCancelOrigin(reason); got != want {
			t.Errorf("classifyClientCancelOrigin(%q) = %q, want %q", reason, got, want)
		}
	}
}

// 导入失败是请求失败而不是取消：终态事件的 cancel_source 必须是 not_applicable，
// terminal_reason 为 import_failed，不能伪造成某种取消来源。
func TestImportFailureTerminalIsNotACancelSource(t *testing.T) {
	capture := &stageTestCapture{}
	service := newStageTestService(t, capture)
	expected, source, err := service.broker.openStreamWithSource("req-terminal", "conv-terminal", 0, "model", "model-name", agentv1.AgentMode_AGENT_MODE_AGENT, "hi")
	if err != nil || expected == nil {
		t.Fatalf("openStreamWithSource() = %v, %v", expected, err)
	}
	service.commitImportFailureTerminal(InboundIntent{RequestID: "req-terminal", ConversationID: "conv-terminal"}, expected, source, errors.New("boom"))
	events := capture.eventNamed(requestTerminalCommittedEvent)
	if len(events) != 1 {
		t.Fatalf("terminal events = %d, want 1", len(events))
	}
	fields := events[0].Fields
	if fields["cancel_source"] != cancelSourceNotApplicable || fields["terminal_reason"] != "import_failed" || fmt.Sprint(fields["stream_generation"]) != fmt.Sprint(source.generation) {
		t.Fatalf("terminal fields = %#v", fields)
	}
}

// native root 图片目前被严格拒绝（不放宽解析器）；失败必须带脱敏的块类型/字段名诊断，
// 便于从真实失败里收集协议样本。诊断只含固定词表值，不含图片数据、URL 或原始错误串。
func TestNativeRootRejectionReportsSanitizedPartDiagnostics(t *testing.T) {
	for _, test := range []struct {
		name       string
		raw        string
		wantType   string
		wantFields string
	}{
		{"image block with data", `{"role":"user","content":[{"type":"image","image":"SECRET-IMAGE-BASE64","mimeType":"image/png"}]}`, "image", "image,mimeType"},
		{"image_url block", `{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://secret.example/x.png"}}]}`, "image_url", "image_url"},
		{"unknown block type", `{"role":"assistant","content":[{"type":"text","text":"before"},{"type":"weird-block-SECRET","text":"x"}]}`, "other", ""},
		{"known type with unknown field", `{"role":"user","content":[{"type":"text","text":"part","futureContent":"SECRET"}]}`, "text", "other"},
		{"reasoning block", `{"role":"assistant","content":[{"type":"text","text":"before"},{"type":"reasoning","text":"reasoning"}]}`, "reasoning", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			state, blobs := prefetchedNativeRootTestState(test.raw)
			conversation, err := newRuntimeConversation("conv-native-part", agentv1.AgentMode_AGENT_MODE_AGENT)
			if err != nil {
				t.Fatal(err)
			}
			entries, err := (&Service{}).importConversationState(conversation, state, blobs)
			if err == nil || entries != nil {
				t.Fatal("native root image/unknown block must stay rejected")
			}
			category, fields := importFailureDiagnostics(err)
			if category != "unsupported_native_content" || fields["import_stage"] != "native_root" || fields["part_type"] != test.wantType {
				t.Fatalf("diagnostics = %q %#v, want unsupported_native_content / native_root / %q", category, fields, test.wantType)
			}
			gotFields, _ := fields["part_fields"].(string)
			if gotFields != test.wantFields {
				t.Fatalf("part_fields = %q, want %q", gotFields, test.wantFields)
			}
			encoded, _ := json.Marshal(fields)
			if strings.Contains(string(encoded), "SECRET") || strings.Contains(string(encoded), "secret.example") {
				t.Fatalf("diagnostic fields leaked payload: %s", encoded)
			}
		})
	}
}
