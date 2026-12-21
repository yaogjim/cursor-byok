package forwarder

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http/httptest"
	"time"

	"connectrpc.com/connect"

	"bytes"
	"crypto/sha256"
	"cursor/gen/aiserverv1"
	modeladapter "cursor/internal/backend/agent/model"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"cursor/gen/agentv1"
)

// attachmentForm 描述 oneof data_or_blob_id 的四种历史表达方式。
type attachmentForm int

const (
	formInlineData attachmentForm = iota
	formBlobIDWithData
	formBlobIDWithEmptyData
	formBareBlobID
)

type attachmentFixture struct {
	kind string // image / document / video
	form attachmentForm
	data []byte
	// idOverride 非空时替换 blob_id，用于构造摘要不匹配或长度异常。
	idOverride []byte
}

func (fixture attachmentFixture) blobID() []byte {
	if fixture.idOverride != nil {
		return fixture.idOverride
	}
	return digestTestBytes(fixture.data)
}

func (fixture attachmentFixture) apply(t *testing.T, selected *agentv1.SelectedContext) {
	t.Helper()
	id := fixture.blobID()
	switch fixture.kind {
	case "image":
		item := &agentv1.SelectedImage{Uuid: "img", MimeType: "image/png"}
		switch fixture.form {
		case formInlineData:
			item.DataOrBlobId = &agentv1.SelectedImage_Data{Data: fixture.data}
		case formBlobIDWithData:
			item.DataOrBlobId = &agentv1.SelectedImage_BlobIdWithData_{BlobIdWithData: &agentv1.SelectedImage_BlobIdWithData{BlobId: id, Data: fixture.data}}
		case formBlobIDWithEmptyData:
			item.DataOrBlobId = &agentv1.SelectedImage_BlobIdWithData_{BlobIdWithData: &agentv1.SelectedImage_BlobIdWithData{BlobId: id}}
		case formBareBlobID:
			item.DataOrBlobId = &agentv1.SelectedImage_BlobId{BlobId: id}
		}
		selected.SelectedImages = append(selected.SelectedImages, item)
	case "document":
		item := &agentv1.SelectedDocument{Uuid: "doc", Filename: "a.pdf", MimeType: "application/pdf"}
		switch fixture.form {
		case formInlineData:
			item.DataOrBlobId = &agentv1.SelectedDocument_Data{Data: fixture.data}
		case formBlobIDWithData:
			item.DataOrBlobId = &agentv1.SelectedDocument_BlobIdWithData_{BlobIdWithData: &agentv1.SelectedDocument_BlobIdWithData{BlobId: id, Data: fixture.data}}
		case formBlobIDWithEmptyData:
			item.DataOrBlobId = &agentv1.SelectedDocument_BlobIdWithData_{BlobIdWithData: &agentv1.SelectedDocument_BlobIdWithData{BlobId: id}}
		case formBareBlobID:
			item.DataOrBlobId = &agentv1.SelectedDocument_BlobId{BlobId: id}
		}
		selected.SelectedDocuments = append(selected.SelectedDocuments, item)
	case "video":
		item := &agentv1.SelectedVideo{Uuid: "vid", MimeType: "video/mp4", Filename: "a.mp4"}
		switch fixture.form {
		case formInlineData:
			item.DataOrBlobId = &agentv1.SelectedVideo_Data{Data: fixture.data}
		case formBlobIDWithData:
			item.DataOrBlobId = &agentv1.SelectedVideo_BlobIdWithData_{BlobIdWithData: &agentv1.SelectedVideo_BlobIdWithData{BlobId: id, Data: fixture.data}}
		case formBlobIDWithEmptyData:
			item.DataOrBlobId = &agentv1.SelectedVideo_BlobIdWithData_{BlobIdWithData: &agentv1.SelectedVideo_BlobIdWithData{BlobId: id}}
		case formBareBlobID:
			item.DataOrBlobId = &agentv1.SelectedVideo_BlobId{BlobId: id}
		}
		selected.SelectedVideos = append(selected.SelectedVideos, item)
	default:
		t.Fatalf("unknown attachment kind %q", fixture.kind)
	}
}

// attachmentTurnState 构造仅含 turns（无 native root）的引用式回合，
// 这样模型历史来自回合图，能同时覆盖导入校验与图片回放。
func attachmentTurnState(t *testing.T, fixtures ...attachmentFixture) (state *agentv1.ConversationStateStructure, blobs []*agentv1.PreFetchedBlob, userBody, userID, turnID []byte) {
	t.Helper()
	selected := &agentv1.SelectedContext{}
	for _, fixture := range fixtures {
		fixture.apply(t, selected)
	}
	userBody = marshalTestProto(t, &agentv1.UserMessage{Text: "look at this", MessageId: "attach-user", SelectedContext: selected})
	userID = digestTestBytes(userBody)
	stepBody := marshalTestProto(t, &agentv1.ConversationStep{
		Message: &agentv1.ConversationStep_AssistantMessage{AssistantMessage: &agentv1.AssistantMessage{Text: "seen"}},
	})
	stepID := digestTestBytes(stepBody)
	turnBody := marshalTestProto(t, &agentv1.ConversationTurnStructure{
		Turn: &agentv1.ConversationTurnStructure_AgentConversationTurn{
			AgentConversationTurn: &agentv1.AgentConversationTurnStructure{UserMessage: userID, Steps: [][]byte{stepID}},
		},
	})
	turnID = digestTestBytes(turnBody)
	state = &agentv1.ConversationStateStructure{Turns: [][]byte{turnID}}
	blobs = []*agentv1.PreFetchedBlob{
		{Id: turnID, Value: turnBody},
		{Id: userID, Value: userBody},
		{Id: stepID, Value: stepBody},
	}
	return state, blobs, userBody, userID, turnID
}

func importAttachmentState(t *testing.T, service *Service, state *agentv1.ConversationStateStructure, blobs []*agentv1.PreFetchedBlob) (*ConversationFile, []HistoryEntry, error) {
	t.Helper()
	conversation, err := newRuntimeConversation("attachment-import", agentv1.AgentMode_AGENT_MODE_AGENT)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := service.importConversationState(conversation, state, blobs)
	return conversation, entries, err
}

func TestImportedAttachmentsAcceptBlobIDWithDataForAllKinds(t *testing.T) {
	for _, kind := range []string{"image", "document", "video"} {
		for _, form := range []attachmentForm{formInlineData, formBlobIDWithData} {
			kind, form := kind, form
			t.Run(kind, func(t *testing.T) {
				data := []byte("payload-" + kind)
				state, blobs, userBody, userID, turnID := attachmentTurnState(t, attachmentFixture{kind: kind, form: form, data: data})
				service := newImportServiceWithBlobStore(t)
				conversation, entries, err := importAttachmentState(t, service, state, blobs)
				if err != nil {
					t.Fatalf("合法 %s 附件导入失败: %v", kind, err)
				}
				if len(entries) == 0 {
					t.Fatal("导入未产生模型历史")
				}
				if len(conversation.ImportedTurnIDs) != 1 || !bytes.Equal(conversation.ImportedTurnIDs[0], turnID) {
					t.Fatalf("ImportedTurnIDs 异常: %x", conversation.ImportedTurnIDs)
				}
				got, err := service.contentBlobs.Get(userID)
				if err != nil {
					t.Fatalf("用户消息未持久化: %v", err)
				}
				if !bytes.Equal(got, userBody) {
					t.Fatal("原始用户消息字节被改写")
				}
			})
		}
	}
}

func TestImportedAttachmentsResolveIDOnlyReferences(t *testing.T) {
	for _, kind := range []string{"image", "document", "video"} {
		for _, form := range []attachmentForm{formBlobIDWithEmptyData, formBareBlobID} {
			kind, form := kind, form
			t.Run(kind, func(t *testing.T) {
				data := []byte("resolved-" + kind)
				attachmentID := digestTestBytes(data)
				state, blobs, _, _, _ := attachmentTurnState(t, attachmentFixture{kind: kind, form: form, data: data})
				blobs = append(blobs, &agentv1.PreFetchedBlob{Id: attachmentID, Value: data})
				service := newImportServiceWithBlobStore(t)
				conversation, _, err := importAttachmentState(t, service, state, blobs)
				if err != nil {
					t.Fatalf("预取解析失败: %v", err)
				}
				got, err := service.contentBlobs.Get(attachmentID)
				if err != nil || !bytes.Equal(got, data) {
					t.Fatalf("附件内容未持久化: err=%v", err)
				}
				// 重启后仅凭本地 store 重建回合图仍可通过。
				nodes, err := loadImportedTurnGraph(conversation.ImportedTurnIDs, service.contentBlobs)
				if err != nil {
					t.Fatalf("重建回合图失败: %v", err)
				}
				found := false
				for _, node := range nodes {
					found = found || bytes.Equal(node.ID, attachmentID)
				}
				if !found {
					t.Fatal("重建的回合图缺少附件节点")
				}
			})
		}
	}
}

func TestImportedAttachmentsResolveFromLocalContentStore(t *testing.T) {
	data := []byte("local-image")
	id := digestTestBytes(data)
	state, blobs, _, _, _ := attachmentTurnState(t, attachmentFixture{kind: "image", form: formBareBlobID, data: data})
	service := newImportServiceWithBlobStore(t)
	if err := service.contentBlobs.Put(id, data); err != nil {
		t.Fatal(err)
	}
	if _, _, err := importAttachmentState(t, service, state, blobs); err != nil {
		t.Fatalf("本地 store 解析失败: %v", err)
	}
}

func TestImportedAttachmentsRejectInvalidReferences(t *testing.T) {
	data := []byte("some-data")
	wrongDigest := digestTestBytes([]byte("other"))
	for _, test := range []struct {
		name      string
		fixture   attachmentFixture
		wantError string
	}{
		{"mismatch-with-data", attachmentFixture{kind: "image", form: formBlobIDWithData, data: data, idOverride: wrongDigest}, "does not match"},
		{"short-id-with-data", attachmentFixture{kind: "document", form: formBlobIDWithData, data: data, idOverride: []byte{1, 2, 3}}, "invalid attachment blob id"},
		{"short-id-bare", attachmentFixture{kind: "video", form: formBareBlobID, data: data, idOverride: []byte{1, 2, 3}}, "invalid attachment blob id"},
		{"missing-empty-data", attachmentFixture{kind: "image", form: formBlobIDWithEmptyData, data: data}, "missing imported attachment blob"},
		{"missing-bare", attachmentFixture{kind: "document", form: formBareBlobID, data: data}, "missing imported attachment blob"},
	} {
		t.Run(test.name, func(t *testing.T) {
			state, blobs, _, _, _ := attachmentTurnState(t, test.fixture)
			service := newImportServiceWithBlobStore(t)
			conversation := preserveImportConversation(t)
			before := snapshotConversation(t, conversation)
			entries, err := service.importConversationState(conversation, state, blobs)
			if err == nil || entries != nil {
				t.Fatalf("非法附件被接受: err=%v", err)
			}
			if !strings.Contains(err.Error(), test.wantError) {
				t.Fatalf("错误分类不符: got=%v want-contains=%q", err, test.wantError)
			}
			assertConversationUnchanged(t, before, conversation)
		})
	}
}

func TestImportedAttachmentsDedupeSameBlob(t *testing.T) {
	data := []byte("shared-image")
	id := digestTestBytes(data)
	state, blobs, _, _, _ := attachmentTurnState(t,
		attachmentFixture{kind: "image", form: formBareBlobID, data: data},
		attachmentFixture{kind: "image", form: formBlobIDWithEmptyData, data: data},
	)
	blobs = append(blobs, &agentv1.PreFetchedBlob{Id: id, Value: data})
	store, err := newImportedBlobStore(blobs)
	if err != nil {
		t.Fatal(err)
	}
	_, nodes, err := collectImportedTurnGraph(state.GetTurns(), importedBlobSources{prefetched: store})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, node := range nodes {
		if bytes.Equal(node.ID, id) {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("重复附件节点数=%d, want 1", count)
	}
}

// 其余字段的 forbidden 规则不能因附件放行而被绕过。
func TestImportedAttachmentsKeepOtherBlobFieldsForbidden(t *testing.T) {
	data := []byte("img")
	selected := &agentv1.SelectedContext{}
	attachmentFixture{kind: "image", form: formBlobIDWithData, data: data}.apply(t, selected)
	state, blobs := referencedTurnWithUserAndStep(t,
		&agentv1.UserMessage{Text: "x", TextBlobId: bytes.Repeat([]byte{0x33}, sha256.Size), SelectedContext: selected},
		&agentv1.ConversationStep{Message: &agentv1.ConversationStep_AssistantMessage{AssistantMessage: &agentv1.AssistantMessage{Text: "ok"}}},
	)
	_, _, err := importAttachmentState(t, newImportServiceWithBlobStore(t), state, blobs)
	if err == nil || !strings.Contains(err.Error(), "unsupported blob reference text_blob_id") {
		t.Fatalf("text_blob_id 应仍被拒绝: %v", err)
	}
}

func TestImportedAttachmentsHydrateImageForReplayWithoutMutatingSource(t *testing.T) {
	for _, form := range []attachmentForm{formBlobIDWithData, formBlobIDWithEmptyData, formBareBlobID} {
		data := []byte("replay-image-bytes")
		state, blobs, userBody, userID, _ := attachmentTurnState(t, attachmentFixture{kind: "image", form: form, data: data})
		blobs = append(blobs, &agentv1.PreFetchedBlob{Id: digestTestBytes(data), Value: data})
		store, err := newImportedBlobStore(blobs)
		if err != nil {
			t.Fatal(err)
		}
		messages, err := importedConversationStateModelMessagesWithBlobs(state, importedBlobSources{prefetched: store})
		if err != nil {
			t.Fatalf("form=%d 回放构造失败: %v", form, err)
		}
		found := false
		for _, message := range messages {
			for _, part := range message.ContentParts {
				if part.Image != nil && bytes.Equal(part.Image.Data, data) {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("form=%d 模型回放缺少图片数据: %#v", form, messages)
		}
		stored, ok := store.resolve(userID)
		if !ok || !bytes.Equal(stored, userBody) {
			t.Fatal("回放不得改写预取的原始用户消息字节")
		}
		check := &agentv1.UserMessage{}
		if err := proto.Unmarshal(stored, check); err != nil {
			t.Fatal(err)
		}
	}
}

// 附件节点必须随会话落盘，新 store 重建 native 投影后仍包含原用户消息与附件内容，
// 不留下悬空 blob 引用。
func TestImportedAttachmentsSurviveRestartAndNativeProjection(t *testing.T) {
	for _, form := range []attachmentForm{formBlobIDWithData, formBlobIDWithEmptyData, formBareBlobID} {
		data := []byte("restart-image-bytes")
		attachmentID := digestTestBytes(data)
		state, blobs, userBody, userID, turnID := attachmentTurnState(t, attachmentFixture{kind: "image", form: form, data: data})
		rootRaw := `{"role":"user","content":"native root"}`
		rootID := digestTestBytes([]byte(rootRaw))
		state.RootPromptMessagesJson = [][]byte{rootID}
		blobs = append(blobs,
			&agentv1.PreFetchedBlob{Id: rootID, Value: []byte(rootRaw)},
			&agentv1.PreFetchedBlob{Id: attachmentID, Value: data},
		)

		historyRoot := t.TempDir()
		fileStore := NewConversationFileStore(historyRoot)
		conversation, err := newRuntimeConversation("attachment-restart", agentv1.AgentMode_AGENT_MODE_AGENT)
		if err != nil {
			t.Fatal(err)
		}
		entries, err := (&Service{contentBlobs: NewContentBlobStore(historyRoot)}).importConversationState(conversation, state, blobs)
		if err != nil {
			t.Fatalf("form=%d 导入失败: %v", form, err)
		}
		appendEntriesInPlace(conversation, entries)
		if _, err := fileStore.SaveConversationWithEntries(conversation.ConversationID, conversation, conversation.Entries); err != nil {
			t.Fatal(err)
		}

		loaded, err := fileStore.LoadConversation(conversation.ConversationID)
		if err != nil {
			t.Fatal(err)
		}
		projection, err := NewHistoryProjector().projectNativeCheckpointProjection(loaded, NewContentBlobStore(historyRoot))
		if err != nil {
			t.Fatalf("form=%d 重启后 native 投影失败: %v", form, err)
		}
		repo := make(map[string][]byte, len(projection.Blobs))
		for _, blob := range projection.Blobs {
			repo[string(blob.ID)] = blob.Data
		}
		if !bytes.Equal(repo[string(userID)], userBody) {
			t.Fatalf("form=%d native Blobs 缺少原用户消息", form)
		}
		if form != formBlobIDWithData {
			if !bytes.Equal(repo[string(attachmentID)], data) {
				t.Fatalf("form=%d native Blobs 缺少附件内容节点", form)
			}
		}
		turns := projection.State.GetTurns()
		if len(turns) != 1 || !bytes.Equal(turns[0], turnID) {
			t.Fatalf("form=%d 回合 ID 未保留: %x", form, turns)
		}
	}
}

// 带图历史首次导入后进入 provider 请求，图片数据随模型输入发出。
func TestImportedAttachmentImageReachesProviderThroughBidiAppend(t *testing.T) {
	data := []byte("provider-image-bytes")
	state, blobs, _, _, _ := attachmentTurnState(t, attachmentFixture{kind: "image", form: formBareBlobID, data: data})
	blobs = append(blobs, &agentv1.PreFetchedBlob{Id: digestTestBytes(data), Value: data})
	request := nativeRootProviderRequestThroughBidiAppendWithSetup(t, state, blobs, 2, nil)
	found := false
	for _, message := range request.Messages {
		for _, part := range message.ContentParts {
			if part.Image != nil && bytes.Equal(part.Image.Data, data) {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("provider 请求缺少导入的历史图片: %#v", request.Messages)
	}
}

// bidiRunHarness 复用真实 BidiAppend 入口，让同一服务连续接收多次 run。
type bidiRunHarness struct {
	t        *testing.T
	service  *Service
	client   *connect.Client[aiserverv1.BidiAppendRequest, aiserverv1.BidiAppendResponse]
	requests chan modeladapter.StreamRequest
	ids      []string
}

func newBidiRunHarness(t *testing.T) *bidiRunHarness {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	harness := &bidiRunHarness{t: t, requests: make(chan modeladapter.StreamRequest, 8)}
	gateway := &DefaultProviderGateway{router: providerGatewayTestRouter{
		stream: func(ctx context.Context, req modeladapter.StreamRequest, _ func(modeladapter.ModelEvent) error) error {
			harness.requests <- req
			<-ctx.Done()
			return ctx.Err()
		},
	}}
	projector := NewHistoryProjector()
	harness.service = newServiceWithDependencies(
		NewConversationFileStore(t.TempDir()), projector,
		NewPromptCompiler(projector, NewToolCatalog(), NewReminderInjector(), nil),
		gateway, NewStreamBroker(),
	)
	server := httptest.NewServer(connect.NewUnaryHandler("/aiserver.v1.BidiService/BidiAppend", harness.service.BidiAppend))
	t.Cleanup(server.Close)
	harness.client = connect.NewClient[aiserverv1.BidiAppendRequest, aiserverv1.BidiAppendResponse](server.Client(), server.URL+"/aiserver.v1.BidiService/BidiAppend")
	t.Cleanup(func() {
		// 先取消所有仍活跃的请求，再关闭服务端。
		for _, id := range harness.ids {
			if stream, ok := harness.service.broker.Get(id); ok && stream != nil {
				cancelBidiAppendRequestForCleanup(t, harness.service, stream, id, "清理运行请求失败")
				waitForBidiAppendActor(t, stream, "运行消息处理器未结束")
			}
		}
	})
	return harness
}

func (harness *bidiRunHarness) run(requestID string, seqno int64, conversationID string, state *agentv1.ConversationStateStructure, blobs []*agentv1.PreFetchedBlob, text string) error {
	harness.t.Helper()
	harness.ids = append(harness.ids, requestID)
	payload, err := proto.Marshal(&agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_RunRequest{RunRequest: &agentv1.AgentRunRequest{
		ConversationId:    stringPtr(conversationID),
		RequestedModel:    &agentv1.RequestedModel{ModelId: "byok-test-model"},
		ConversationState: state, PreFetchedBlobs: blobs,
		Action: &agentv1.ConversationAction{Action: &agentv1.ConversationAction_UserMessageAction{UserMessageAction: &agentv1.UserMessageAction{
			UserMessage: &agentv1.UserMessage{Text: text, MessageId: "msg-" + requestID},
		}}},
	}}})
	if err != nil {
		harness.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = harness.client.CallUnary(ctx, connect.NewRequest(&aiserverv1.BidiAppendRequest{
		RequestId: &aiserverv1.BidiRequestId{RequestId: requestID}, AppendSeqno: seqno, Data: hex.EncodeToString(payload),
	}))
	return err
}

func (harness *bidiRunHarness) nextProviderRequest() modeladapter.StreamRequest {
	harness.t.Helper()
	select {
	case req := <-harness.requests:
		return req
	case <-time.After(5 * time.Second):
		harness.t.Fatal("provider 未收到请求")
		return modeladapter.StreamRequest{}
	}
}

func requestHasImage(req modeladapter.StreamRequest, data []byte) bool {
	for _, message := range req.Messages {
		for _, part := range message.ContentParts {
			if part.Image != nil && bytes.Equal(part.Image.Data, data) {
				return true
			}
		}
	}
	return false
}

// twoTurnAttachmentState 构造两个引用式回合，各带一张仅有 ID 的图片（内容由预取提供）。
func twoTurnAttachmentState(t *testing.T, first, second []byte) (state *agentv1.ConversationStateStructure, blobs []*agentv1.PreFetchedBlob, firstTurnID, secondTurnID []byte) {
	t.Helper()
	state1, blobs1, _, _, turn1 := attachmentTurnState(t, attachmentFixture{kind: "image", form: formBareBlobID, data: first})
	state2, blobs2, _, _, turn2 := attachmentTurnState(t, attachmentFixture{kind: "image", form: formBlobIDWithEmptyData, data: second})
	state = &agentv1.ConversationStateStructure{Turns: append(append([][]byte{}, state1.GetTurns()...), state2.GetTurns()...)}
	blobs = append(append(blobs1, blobs2...),
		&agentv1.PreFetchedBlob{Id: digestTestBytes(first), Value: first},
		&agentv1.PreFetchedBlob{Id: digestTestBytes(second), Value: second},
	)
	return state, blobs, turn1, turn2
}

// 回退到前缀后，被保留回合的附件节点仍可重建，被丢弃回合的附件不再写出。
func TestImportedAttachmentsRewindKeepsOnlyRetainedTurnNodes(t *testing.T) {
	first, second := []byte("kept-image"), []byte("dropped-image")
	state, blobs, firstTurn, _ := twoTurnAttachmentState(t, first, second)
	root := t.TempDir()
	conversation, err := newRuntimeConversation("attachment-rewind", agentv1.AgentMode_AGENT_MODE_AGENT)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := (&Service{contentBlobs: NewContentBlobStore(root)}).importConversationState(conversation, state, blobs)
	if err != nil {
		t.Fatal(err)
	}
	appendEntriesInPlace(conversation, entries)
	conversation.ImportedTurnIDs = rewindImportedTurnPrefix(conversation.ImportedTurnIDs, runRewindDecision{
		TargetTurnSeq: 9, HasClientTurnCount: true, ClientTurnCount: 1,
	})
	if len(conversation.ImportedTurnIDs) != 1 || !bytes.Equal(conversation.ImportedTurnIDs[0], firstTurn) {
		t.Fatalf("回退后的回合 IDs 异常: %x", conversation.ImportedTurnIDs)
	}
	nodes, err := loadImportedTurnGraph(conversation.ImportedTurnIDs, NewContentBlobStore(root))
	if err != nil {
		t.Fatalf("回退后重建回合图失败: %v", err)
	}
	var hasKept, hasDropped bool
	for _, node := range nodes {
		hasKept = hasKept || bytes.Equal(node.ID, digestTestBytes(first))
		hasDropped = hasDropped || bytes.Equal(node.ID, digestTestBytes(second))
	}
	if !hasKept || hasDropped {
		t.Fatalf("回退后附件节点不符: kept=%t dropped=%t", hasKept, hasDropped)
	}
}

// 分支/另一会话首次接管：请求不再携带预取 Blob，附件内容由本地内容存储（上一次导入落盘）提供。
func TestImportedAttachmentsForkResolvesFromLocalStoreWithoutPrefetch(t *testing.T) {
	first, second := []byte("fork-image-a"), []byte("fork-image-b")
	state, blobs, _, _ := twoTurnAttachmentState(t, first, second)
	service := newImportServiceWithBlobStore(t)
	if _, _, err := importAttachmentState(t, service, state, blobs); err != nil {
		t.Fatalf("首次导入失败: %v", err)
	}
	forked, err := newRuntimeConversation("attachment-fork", agentv1.AgentMode_AGENT_MODE_AGENT)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := service.importConversationState(forked, state, nil)
	if err != nil {
		t.Fatalf("分支会话无预取时导入失败: %v", err)
	}
	if len(entries) == 0 || len(forked.ImportedTurnIDs) != 2 {
		t.Fatalf("分支导入结果异常: entries=%d turns=%d", len(entries), len(forked.ImportedTurnIDs))
	}
}

// 导入成功后继续下一轮：客户端再次携带同一份历史时不得重复导入。
func TestImportedAttachmentsNextTurnDoesNotReimportHistory(t *testing.T) {
	data := []byte("multi-turn-image")
	state, blobs, _, _, _ := attachmentTurnState(t, attachmentFixture{kind: "image", form: formBareBlobID, data: data})
	blobs = append(blobs, &agentv1.PreFetchedBlob{Id: digestTestBytes(data), Value: data})
	harness := newBidiRunHarness(t)
	const conversationID = "multi-turn-conversation"
	if err := harness.run("multi-1", 1, conversationID, state, blobs, "turn one"); err != nil {
		t.Fatal(err)
	}
	if req := harness.nextProviderRequest(); !requestHasImage(req, data) {
		t.Fatal("第一轮缺少历史图片")
	}
	if err := harness.service.dispatchInboundIntent(InboundIntent{Kind: "cancel", RequestID: "multi-1", ConversationID: conversationID, CancelReason: "user aborted"}); err != nil && !errors.Is(err, errProviderLoopInterrupted) {
		t.Fatalf("取消第一轮失败: %v", err)
	}
	if err := harness.run("multi-2", 1, conversationID, state, blobs, "turn two"); err != nil {
		t.Fatal(err)
	}
	req := harness.nextProviderRequest()
	images := 0
	for _, message := range req.Messages {
		for _, part := range message.ContentParts {
			if part.Image != nil && bytes.Equal(part.Image.Data, data) {
				images++
			}
		}
	}
	if images != 1 {
		t.Fatalf("第二轮历史图片出现 %d 次，预期 1（不得重复导入）", images)
	}
	persisted, err := harness.service.store.LoadConversation(conversationID)
	if err != nil || persisted == nil {
		t.Fatal(err)
	}
	importedUsers := 0
	for _, entry := range persisted.Entries {
		if entry.Kind == "model_message" && entry.Role == "user" && strings.Contains(string(entry.Payload), "look at this") {
			importedUsers++
		}
	}
	if importedUsers != 1 {
		t.Fatalf("导入的历史用户消息条数=%d，预期 1", importedUsers)
	}
}

// 同一 request_id、同一序号、同一载荷重复提交：只导入并调用一次。
func TestImportedAttachmentsDuplicateSubmitIsIdempotent(t *testing.T) {
	data := []byte("duplicate-image")
	state, blobs, _, _, _ := attachmentTurnState(t, attachmentFixture{kind: "image", form: formBlobIDWithEmptyData, data: data})
	blobs = append(blobs, &agentv1.PreFetchedBlob{Id: digestTestBytes(data), Value: data})
	harness := newBidiRunHarness(t)
	const conversationID = "duplicate-conversation"
	if err := harness.run("dup-1", 1, conversationID, state, blobs, "same payload"); err != nil {
		t.Fatal(err)
	}
	_ = harness.nextProviderRequest()
	if err := harness.run("dup-1", 1, conversationID, state, blobs, "same payload"); err != nil {
		t.Fatalf("重复提交应被幂等确认: %v", err)
	}
	select {
	case <-harness.requests:
		t.Fatal("重复提交触发了第二次模型调用")
	case <-time.After(300 * time.Millisecond):
	}
	persisted, err := harness.service.store.LoadConversation(conversationID)
	if err != nil || persisted == nil {
		t.Fatal(err)
	}
	importedUsers := 0
	for _, entry := range persisted.Entries {
		if entry.Kind == "model_message" && entry.Role == "user" && strings.Contains(string(entry.Payload), "look at this") {
			importedUsers++
		}
	}
	if importedUsers != 1 {
		t.Fatalf("重复提交后历史用户消息条数=%d，预期 1", importedUsers)
	}
}
