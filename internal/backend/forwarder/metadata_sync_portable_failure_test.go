package forwarder

// GAP-10：元数据同步写失败的可移植注入。
//
// TestMetadataSyncFastPath_StateWriteFailureKeepsOldStateAndMirror 依赖 macOS 的
// `chflags uchg`，其它平台直接跳过。这里沿用取消批次用例（cancel_batch_test.go）已有的
// “用目录占住目标文件名”方式，不依赖文件标志、ACL 或进程权限：
//   - 写阶段：在 syncConversationMetadata 的 update 回调里（已读完旧状态、尚未写入时）
//     把 state.json 换成目录，原子写的 rename 必然失败；
//   - 读阶段：在 service 层的 update 回调里把 state.json 换成目录，同步在读取阶段失败。
//
// 两种注入都只使用临时目录，失败后还原原字节再验证旧状态可读、合法重试可提交。
// 这些用例不证明跨 state.json/context.json 的断电原子性。

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type metadataPortableFixture struct {
	service      *Service
	store        *ConversationFileStore
	convID       string
	dir          string
	statePath    string
	contextPath  string
	stateBefore  []byte
	contextBefor []byte
}

func newMetadataPortableFixture(t *testing.T) metadataPortableFixture {
	t.Helper()
	root := t.TempDir()
	store := NewConversationFileStore(root)
	convID := "conv-metadata-portable-failure"
	if _, err := store.SaveConversationWithEntries(convID, &ConversationFile{
		ConversationID: convID, RootConversationID: convID, Mode: "agent",
	}, []HistoryEntry{
		transcriptTestUserMessageEntry(t, 1, "req-1", "hello"),
		newAssistantTextEntry(1, "req-1", "hi", "", ""),
	}); err != nil {
		t.Fatalf("SaveConversationWithEntries() error = %v", err)
	}
	fixture := metadataPortableFixture{
		service:     &Service{store: store},
		store:       store,
		convID:      convID,
		dir:         filepath.Join(root, convID),
		statePath:   filepath.Join(root, convID, conversationStateFileName),
		contextPath: filepath.Join(root, convID, conversationContextFileName),
	}
	fixture.stateBefore = metadataSyncReadFile(t, fixture.statePath)
	fixture.contextBefor = metadataSyncReadFile(t, fixture.contextPath)
	return fixture
}

// replaceWithDirectory 把常规文件换成目录，使其既不能被读成文件，也不能被原子写覆盖。
func replaceWithDirectory(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove %s: %v", path, err)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatalf("replace %s with directory: %v", path, err)
	}
}

func (fixture metadataPortableFixture) restoreState(t *testing.T) {
	t.Helper()
	if info, err := os.Stat(fixture.statePath); err == nil && info.IsDir() {
		if err := os.Remove(fixture.statePath); err != nil {
			t.Fatalf("remove directory placeholder: %v", err)
		}
	}
	if err := os.WriteFile(fixture.statePath, fixture.stateBefore, 0o644); err != nil {
		t.Fatalf("restore state.json: %v", err)
	}
}

func (fixture metadataPortableFixture) assertNoTempLeftovers(t *testing.T) {
	t.Helper()
	leftovers, err := filepath.Glob(filepath.Join(fixture.dir, "*.tmp-*"))
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("temp files left after failed write: %v (glob err %v)", leftovers, err)
	}
}

func (fixture metadataPortableFixture) loadTokenUsed(t *testing.T) uint32 {
	t.Helper()
	loaded, err := NewConversationFileStore(fixture.store.HistoryDir()).LoadConversation(fixture.convID)
	if err != nil || loaded == nil {
		t.Fatalf("reopened LoadConversation() = (%v, %v)", loaded, err)
	}
	return loaded.TokenDetailsUsedTokens
}

// 写阶段失败：旧 state.json/context.json 字节不变，临时文件被清理，旧状态可读，
// 合法重试之后只改 state.json。
func TestMetadataSyncPortableWriteFailureKeepsOldStateAndRetryCommits(t *testing.T) {
	fixture := newMetadataPortableFixture(t)
	observer := &metadataSyncTestObserver{}
	fixture.store.observe = observer.observe

	_, err := fixture.store.syncConversationMetadata(fixture.convID, func(item *ConversationFile) error {
		item.TokenDetailsUsedTokens = 999
		// update 在旧状态读取完成后、写入前执行：此刻让 state.json 无法被原子替换。
		replaceWithDirectory(t, fixture.statePath)
		return nil
	})
	if err == nil {
		t.Fatal("syncConversationMetadata() error = nil, want state write failure")
	}
	if errors.Is(err, errConversationRecordCorrupt) || errors.Is(err, errConversationRecordIncomplete) {
		t.Fatalf("error = %v, want a write-stage failure rather than a read-stage record error", err)
	}
	if got := observer.writeCount("conversation_state"); got != 1 {
		t.Fatalf("state write attempts = %d, want exactly 1 failed attempt", got)
	}
	failedAttempt := false
	observer.mu.Lock()
	for _, event := range observer.events {
		if event.Category == "conversation_state" && event.Stage == "write" && event.Err != nil {
			failedAttempt = true
		}
	}
	observer.mu.Unlock()
	if !failedAttempt {
		t.Fatal("no failed conversation_state write event was observed")
	}
	metadataSyncAssertFileContent(t, fixture.contextPath, fixture.contextBefor)
	fixture.assertNoTempLeftovers(t)

	fixture.restoreState(t)
	metadataSyncAssertFileContent(t, fixture.statePath, fixture.stateBefore)
	if got := fixture.loadTokenUsed(t); got != 0 {
		t.Fatalf("token used after failed write = %d, want old value 0", got)
	}

	// 合法重试：同一入口提交成功，只改 state.json。
	loaded, err := fixture.store.LoadConversation(fixture.convID)
	if err != nil || loaded == nil {
		t.Fatalf("LoadConversation() = (%v, %v)", loaded, err)
	}
	retry := cloneConversationFile(loaded)
	retry.TokenDetailsUsedTokens = 999
	if err := fixture.service.syncConversationRecord(fixture.convID, retry); err != nil {
		t.Fatalf("retry syncConversationRecord() error = %v", err)
	}
	if got := fixture.loadTokenUsed(t); got != 999 {
		t.Fatalf("token used after retry = %d, want 999", got)
	}
	metadataSyncAssertFileContent(t, fixture.contextPath, fixture.contextBefor)
	fixture.assertNoTempLeftovers(t)
}

// service 层：持久化失败时不替换流上的检查点镜像、不返回半成品；还原后同一调用可重试提交。
// 注入发生在读取阶段（见文件头注释），写阶段由上一个用例直接在存储入口覆盖。
func TestMetadataSyncPortableFailureKeepsStreamMirrorAndRetryCommits(t *testing.T) {
	fixture := newMetadataPortableFixture(t)
	loaded, err := fixture.store.LoadConversation(fixture.convID)
	if err != nil || loaded == nil {
		t.Fatalf("LoadConversation() = (%v, %v)", loaded, err)
	}
	original := cloneConversationFile(loaded)
	original.TokenDetailsUsedTokens = 111
	stream := &ActiveStream{
		RequestID:              "req-portable-write-failure",
		ConversationID:         fixture.convID,
		TurnSeq:                1,
		CheckpointConversation: original,
	}

	updated, err := fixture.service.updateConversationMetaAndCheckpoint(stream, fixture.convID, func(item *ConversationFile) error {
		item.TokenDetailsUsedTokens = 999
		replaceWithDirectory(t, fixture.statePath)
		return nil
	})
	if err == nil {
		t.Fatal("updateConversationMetaAndCheckpoint() error = nil, want persistence failure")
	}
	if updated != nil {
		t.Fatalf("updated conversation = %+v, want nil on failure", updated)
	}
	if stream.CheckpointConversation != original || stream.CheckpointConversation.TokenDetailsUsedTokens != 111 {
		t.Fatalf("stream mirror changed on failure: same=%v token=%d", stream.CheckpointConversation == original, stream.CheckpointConversation.TokenDetailsUsedTokens)
	}
	metadataSyncAssertFileContent(t, fixture.contextPath, fixture.contextBefor)

	fixture.restoreState(t)
	metadataSyncAssertFileContent(t, fixture.statePath, fixture.stateBefore)
	fixture.assertNoTempLeftovers(t)

	updated, err = fixture.service.updateConversationMetaAndCheckpoint(stream, fixture.convID, func(item *ConversationFile) error {
		item.TokenDetailsUsedTokens = 999
		return nil
	})
	if err != nil || updated == nil {
		t.Fatalf("retry updateConversationMetaAndCheckpoint() = (%v, %v)", updated, err)
	}
	if stream.CheckpointConversation == original || stream.CheckpointConversation.TokenDetailsUsedTokens != 999 {
		t.Fatalf("stream mirror after retry: replaced=%v token=%d, want replaced with 999", stream.CheckpointConversation != original, stream.CheckpointConversation.TokenDetailsUsedTokens)
	}
	if got := fixture.loadTokenUsed(t); got != 999 {
		t.Fatalf("token used on disk after retry = %d, want 999", got)
	}
	metadataSyncAssertFileContent(t, fixture.contextPath, fixture.contextBefor)
}
