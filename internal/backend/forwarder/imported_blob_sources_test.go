package forwarder

// GAP-08 / GAP-09（可离线部分）：导入历史的 Blob 来源契约。
//
// 解析顺序（imported_blobs.go）：请求预取优先，其次宿主本地内容存储；
// 预取项先整体做 ID/SHA-256 校验，失败即整体失败，不回退本机同 ID 内容；
// 本机内容读取时再校验 SHA-256，损坏与缺失在导入层折叠为同一种“缺失”。
// 这里补 docs/features/subagent-runtime-stability/evidence/blob-read-contract.md §7
// 列出的组合：本机损坏→缺失、预取与本机并存、nil/空预取项、请求入口缺失即停。
// 只使用合成 Blob、临时目录和本机替身，不触达网络。

import (
	"bytes"
	"crypto/sha256"
	"os"
	"strings"
	"testing"

	"cursor/gen/agentv1"

	"google.golang.org/protobuf/proto"
)

const importedCorruptedLocalBlobText = "corrupted-local-blob-payload"

// importedSourcesTurnsState 复制图状态并去掉 root 引用，强制走 turns 引用图。
func importedSourcesTurnsState(graph testImportedTurnGraph) *agentv1.ConversationStateStructure {
	state := proto.Clone(graph.state).(*agentv1.ConversationStateStructure)
	state.RootPromptMessagesJson = nil
	return state
}

func putImportedGraphBlobs(t *testing.T, store *ContentBlobStore, blobs []*agentv1.PreFetchedBlob) {
	t.Helper()
	for _, blob := range blobs {
		if err := store.Put(blob.Id, blob.Value); err != nil {
			t.Fatalf("local Put(%x) error = %v", blob.Id, err)
		}
	}
}

// corruptLocalBlob 直接改写磁盘文件，使 ID 与内容的 SHA-256 不再匹配，并确认读取层已经拒绝它。
func corruptLocalBlob(t *testing.T, store *ContentBlobStore, id []byte) {
	t.Helper()
	if err := os.WriteFile(store.blobPath(id), []byte(importedCorruptedLocalBlobText), 0o600); err != nil {
		t.Fatalf("corrupt local blob %x: %v", id, err)
	}
	if _, err := store.Get(id); err == nil || !strings.Contains(err.Error(), "sha256 verification failed") {
		t.Fatalf("corrupted blob Get() error = %v, want sha256 verification failure", err)
	}
}

func importEntriesSignature(entries []HistoryEntry) [][3]string {
	signature := make([][3]string, 0, len(entries))
	for _, entry := range entries {
		signature = append(signature, [3]string{entry.Kind, entry.Role, string(entry.Payload)})
	}
	return signature
}

func newImportConversationForTest(t *testing.T) *ConversationFile {
	t.Helper()
	conversation, err := newRuntimeConversation("sources-conversation", agentv1.AgentMode_AGENT_MODE_AGENT)
	if err != nil {
		t.Fatalf("newRuntimeConversation() error = %v", err)
	}
	return conversation
}

// 本机内容损坏必须被当成缺失：导入失败、会话不变，损坏字节不出现在错误里。
func TestImportedLocalBlobCorruptionFoldsToMissingAndKeepsConversation(t *testing.T) {
	graph := newTestImportedTurnGraph(t)
	for _, test := range []struct {
		name string
		id   []byte
		want string
	}{
		{name: "turn", id: graph.turnID, want: "missing imported turn blob"},
		{name: "user-message-child", id: graph.userID, want: "missing imported user message blob"},
		{name: "step-child", id: graph.stepID, want: "missing imported conversation step blob"},
	} {
		t.Run(test.name, func(t *testing.T) {
			local := NewContentBlobStore(t.TempDir())
			putImportedGraphBlobs(t, local, graph.blobs)
			corruptLocalBlob(t, local, test.id)
			service := &Service{contentBlobs: local}
			conversation := newImportConversationForTest(t)
			before := snapshotConversation(t, conversation)

			entries, err := service.importConversationState(conversation, importedSourcesTurnsState(graph), nil)
			if err == nil {
				t.Fatalf("importConversationState() error = nil, entries=%d; corrupted local blob must not be accepted", len(entries))
			}
			if !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %q, want contains %q", err, test.want)
			}
			if strings.Contains(err.Error(), importedCorruptedLocalBlobText) {
				t.Fatalf("error leaked corrupted payload: %v", err)
			}
			if len(entries) != 0 {
				t.Fatalf("entries on failure = %d, want 0", len(entries))
			}
			assertConversationUnchanged(t, before, conversation)
		})
	}
}

// 损坏的 root 引用与缺失等价：不把损坏字节当作原生根消息，改用完整 turns 引用图。
func TestImportedLocalRootBlobCorruptionFallsBackToTurnsWithoutLeaking(t *testing.T) {
	graph := newTestImportedTurnGraph(t)
	local := NewContentBlobStore(t.TempDir())
	putImportedGraphBlobs(t, local, graph.blobs)
	corruptLocalBlob(t, local, graph.rootID)
	service := &Service{contentBlobs: local}
	conversation := newImportConversationForTest(t)

	entries, err := service.importConversationState(conversation, proto.Clone(graph.state).(*agentv1.ConversationStateStructure), nil)
	if err != nil {
		t.Fatalf("importConversationState() error = %v, want turns fallback", err)
	}
	if len(entries) == 0 || len(conversation.ImportedTurnIDs) != 2 {
		t.Fatalf("entries=%d importedTurnIDs=%d, want turns restored", len(entries), len(conversation.ImportedTurnIDs))
	}
	for _, entry := range entries {
		if bytes.Contains(entry.Payload, []byte(importedCorruptedLocalBlobText)) {
			t.Fatalf("corrupted root bytes reached imported entry %s/%s", entry.Role, entry.Kind)
		}
	}
}

// 预取与本机并存：预取先被消费；本机同 ID 内容损坏不影响，也不改变导入结果。
func TestImportedPrefetchedBlobsWinOverLocalCopies(t *testing.T) {
	graph := newTestImportedTurnGraph(t)

	baseline := func() []HistoryEntry {
		service := &Service{contentBlobs: NewContentBlobStore(t.TempDir())}
		entries, err := service.importConversationState(newImportConversationForTest(t), importedSourcesTurnsState(graph), graph.blobs)
		if err != nil {
			t.Fatalf("prefetch-only baseline error = %v", err)
		}
		return entries
	}()

	t.Run("local-valid", func(t *testing.T) {
		local := NewContentBlobStore(t.TempDir())
		putImportedGraphBlobs(t, local, graph.blobs)
		service := &Service{contentBlobs: local}
		entries, err := service.importConversationState(newImportConversationForTest(t), importedSourcesTurnsState(graph), graph.blobs)
		if err != nil {
			t.Fatalf("importConversationState() error = %v", err)
		}
		if got, want := importEntriesSignature(entries), importEntriesSignature(baseline); !equalSignatures(got, want) {
			t.Fatalf("entries differ from prefetch-only baseline:\n got=%v\nwant=%v", got, want)
		}
	})

	// 解析阶段预取先于本机：本机同 ID 副本不被读取。
	t.Run("resolve-order-does-not-consult-local-for-prefetched-ids", func(t *testing.T) {
		prefetched, err := newImportedBlobStore(graph.blobs)
		if err != nil {
			t.Fatalf("newImportedBlobStore() error = %v", err)
		}
		local := &countingBlobResolver{data: map[string][]byte{string(graph.turnID): []byte("local-should-not-win")}}
		sources := importedBlobSources{prefetched: prefetched, local: local}
		got, ok := sources.resolve(graph.turnID)
		if !ok || !bytes.Equal(got, graph.turnBody) {
			t.Fatalf("resolve(prefetched id) = (%q, %v), want prefetched bytes", got, ok)
		}
		if local.calls != 0 {
			t.Fatalf("local resolver consulted %d times for a prefetched id, want 0", local.calls)
		}
		missing := sha256.Sum256([]byte("only local"))
		local.data[string(missing[:])] = []byte("only local")
		got, ok = sources.resolve(missing[:])
		if !ok || string(got) != "only local" || local.calls != 1 {
			t.Fatalf("resolve(local-only id) = (%q, %v) calls=%d, want local bytes after one lookup", got, ok, local.calls)
		}
	})

	// 现状（待产品决策，见 docs/testing-coverage-ledger.md F-1）：导入成功解析后会把整张引用图
	// 写回本机内容存储；ContentBlobStore.Put 对“已存在但损坏”的同 ID 副本直接返回校验错误，
	// 不覆盖修复。结果是 fail-closed：导入失败、会话不变、损坏字节不进入历史，
	// 但本机副本一旦损坏，同一图的再次 fork 永远失败，错误文本也不指出是本机副本损坏。
	t.Run("local-corrupt-same-id-fails-closed-at-persist", func(t *testing.T) {
		local := NewContentBlobStore(t.TempDir())
		putImportedGraphBlobs(t, local, graph.blobs)
		corruptLocalBlob(t, local, graph.stepID)
		service := &Service{contentBlobs: local}
		conversation := newImportConversationForTest(t)
		before := snapshotConversation(t, conversation)
		entries, err := service.importConversationState(conversation, importedSourcesTurnsState(graph), graph.blobs)
		if err == nil || !strings.Contains(err.Error(), "content blob sha256 verification failed") {
			t.Fatalf("importConversationState() = (%d entries, %v), want persist-stage sha256 verification failure", len(entries), err)
		}
		if len(entries) != 0 {
			t.Fatalf("entries on failure = %d, want 0", len(entries))
		}
		assertConversationUnchanged(t, before, conversation)
		// 损坏文件保持原样：没有被静默覆盖，也没有被读成合法内容。
		raw, readErr := os.ReadFile(local.blobPath(graph.stepID))
		if readErr != nil || string(raw) != importedCorruptedLocalBlobText {
			t.Fatalf("corrupted local blob after failed import = %q, %v; want untouched", raw, readErr)
		}
	})

	t.Run("sources-complement-each-other", func(t *testing.T) {
		// 预取只带回合 Blob，本机补子节点：两个来源按引用逐项解析并合并。
		local := NewContentBlobStore(t.TempDir())
		putImportedGraphBlobs(t, local, []*agentv1.PreFetchedBlob{
			{Id: graph.userID, Value: graph.userBody},
			{Id: graph.stepID, Value: graph.stepBody},
		})
		prefetched := []*agentv1.PreFetchedBlob{{Id: graph.turnID, Value: graph.turnBody}}
		service := &Service{contentBlobs: local}
		entries, err := service.importConversationState(newImportConversationForTest(t), importedSourcesTurnsState(graph), prefetched)
		if err != nil {
			t.Fatalf("importConversationState() error = %v", err)
		}
		if got, want := importEntriesSignature(entries), importEntriesSignature(baseline); !equalSignatures(got, want) {
			t.Fatalf("entries differ from prefetch-only baseline:\n got=%v\nwant=%v", got, want)
		}
	})
}

// 预取项自身损坏（内容与 ID 不符）整体失败，不能被本机同 ID 正确内容掩盖。
func TestImportedCorruptPrefetchIsNotMaskedByValidLocalCopy(t *testing.T) {
	graph := newTestImportedTurnGraph(t)
	local := NewContentBlobStore(t.TempDir())
	putImportedGraphBlobs(t, local, graph.blobs)
	prefetched := make([]*agentv1.PreFetchedBlob, 0, len(graph.blobs))
	for _, blob := range graph.blobs {
		item := &agentv1.PreFetchedBlob{Id: blob.Id, Value: blob.Value}
		if bytes.Equal(blob.Id, graph.stepID) {
			item.Value = []byte("tampered-prefetched-step")
		}
		prefetched = append(prefetched, item)
	}
	service := &Service{contentBlobs: local}
	conversation := newImportConversationForTest(t)
	before := snapshotConversation(t, conversation)

	entries, err := service.importConversationState(conversation, importedSourcesTurnsState(graph), prefetched)
	if err == nil || !strings.Contains(err.Error(), "failed SHA-256 validation") {
		t.Fatalf("importConversationState() = (%d entries, %v), want SHA-256 validation failure", len(entries), err)
	}
	assertConversationUnchanged(t, before, conversation)
}

// nil、空 ID 与空切片不能吞掉合法本机数据，也不能被当作可解析的引用；
// 引用确实缺失时仍明确失败，不静默继续。
func TestImportedNilAndEmptyPrefetchItemsHandledSafely(t *testing.T) {
	graph := newTestImportedTurnGraph(t)

	for _, test := range []struct {
		name       string
		prefetched []*agentv1.PreFetchedBlob
	}{
		{name: "nil-slice", prefetched: nil},
		{name: "empty-slice", prefetched: []*agentv1.PreFetchedBlob{}},
		{name: "only-nil-items", prefetched: []*agentv1.PreFetchedBlob{nil, nil}},
		{name: "empty-id-items", prefetched: []*agentv1.PreFetchedBlob{
			nil,
			{Id: nil, Value: []byte("ignored without id")},
			{Id: []byte{}, Value: graph.turnBody},
		}},
	} {
		t.Run("local-data-survives/"+test.name, func(t *testing.T) {
			local := NewContentBlobStore(t.TempDir())
			putImportedGraphBlobs(t, local, graph.blobs)
			service := &Service{contentBlobs: local}
			conversation := newImportConversationForTest(t)
			entries, err := service.importConversationState(conversation, importedSourcesTurnsState(graph), test.prefetched)
			if err != nil {
				t.Fatalf("importConversationState() error = %v; local data must stay usable", err)
			}
			if len(entries) == 0 || len(conversation.ImportedTurnIDs) != 2 {
				t.Fatalf("entries=%d importedTurnIDs=%d, want local graph restored", len(entries), len(conversation.ImportedTurnIDs))
			}
		})
		t.Run("missing-reference-still-fails/"+test.name, func(t *testing.T) {
			// 本机没有任何数据：空项不会凭空解析出引用。
			service := &Service{contentBlobs: NewContentBlobStore(t.TempDir())}
			conversation := newImportConversationForTest(t)
			before := snapshotConversation(t, conversation)
			entries, err := service.importConversationState(conversation, importedSourcesTurnsState(graph), test.prefetched)
			if err == nil {
				t.Fatalf("importConversationState() error = nil, entries=%d; missing required references must fail", len(entries))
			}
			assertConversationUnchanged(t, before, conversation)
		})
	}

	t.Run("empty-id-item-is-not-indexed", func(t *testing.T) {
		store, err := newImportedBlobStore([]*agentv1.PreFetchedBlob{nil, {Id: nil, Value: []byte("x")}, {Id: []byte{}, Value: []byte("y")}})
		if err != nil {
			t.Fatalf("newImportedBlobStore() error = %v", err)
		}
		if len(store) != 0 {
			t.Fatalf("indexed %d blobs from nil/empty-ID items, want 0", len(store))
		}
		if _, ok := store.resolve(nil); ok {
			t.Fatal("resolve(nil) = ok")
		}
		emptyDigest := sha256.Sum256(nil)
		if _, ok := store.resolve(emptyDigest[:]); ok {
			t.Fatal("empty-ID item must not resolve any reference")
		}
	})
	t.Run("wrong-length-id-is-rejected", func(t *testing.T) {
		if _, err := newImportedBlobStore([]*agentv1.PreFetchedBlob{{Id: []byte("short"), Value: []byte("x")}}); err == nil || !strings.Contains(err.Error(), "id length") {
			t.Fatalf("newImportedBlobStore() error = %v, want id length rejection", err)
		}
	})
}

// 请求入口：本机 Blob 损坏、缺失子节点（或预取为空切片）时，BidiAppend 返回明确错误，
// 不启动模型、不写入部分历史、不改会话元数据。
func TestImportedLocalBlobProblemsStopBidiAppendWithoutModelOrWrites(t *testing.T) {
	graph := newTestImportedTurnGraph(t)
	for _, test := range []struct {
		name  string
		setup func(t *testing.T, local *ContentBlobStore)
		blobs []*agentv1.PreFetchedBlob
		want  string
	}{
		{
			name: "corrupted-turn-blob",
			setup: func(t *testing.T, local *ContentBlobStore) {
				putImportedGraphBlobs(t, local, graph.blobs)
				corruptLocalBlob(t, local, graph.turnID)
			},
			want: "missing imported turn blob",
		},
		{
			name: "corrupted-step-blob-with-empty-prefetch",
			setup: func(t *testing.T, local *ContentBlobStore) {
				putImportedGraphBlobs(t, local, graph.blobs)
				corruptLocalBlob(t, local, graph.stepID)
			},
			blobs: []*agentv1.PreFetchedBlob{},
			want:  "missing imported conversation step blob",
		},
		{
			name: "local-store-lacks-required-child",
			setup: func(t *testing.T, local *ContentBlobStore) {
				putImportedGraphBlobs(t, local, []*agentv1.PreFetchedBlob{
					{Id: graph.turnID, Value: graph.turnBody},
					{Id: graph.userID, Value: graph.userBody},
				})
			},
			blobs: []*agentv1.PreFetchedBlob{nil},
			want:  "missing imported conversation step blob",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			assertImportedHistoryFailureThroughBidiAppendWithSetup(t, importedSourcesTurnsState(graph), test.blobs, test.want, func(service *Service) {
				test.setup(t, service.contentBlobs)
			})
		})
	}
}

func equalSignatures(left, right [][3]string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

// countingBlobResolver 记录被询问的次数，用来证明解析来源顺序。
type countingBlobResolver struct {
	data  map[string][]byte
	calls int
}

func (resolver *countingBlobResolver) resolve(id []byte) ([]byte, bool) {
	resolver.calls++
	data, ok := resolver.data[string(id)]
	return append([]byte(nil), data...), ok
}
