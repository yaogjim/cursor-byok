package forwarder

import (
	"fmt"
	"strings"
	"time"

	runtimecore "cursor/internal/backend/agent/core"
)

func (service *Service) replaceCheckpointConversation(stream *ActiveStream, conversation *ConversationFile) error {
	if stream == nil {
		return fmt.Errorf("active stream is required")
	}
	if conversation == nil {
		return fmt.Errorf("checkpoint conversation is required")
	}
	stream.mu.Lock()
	if stream.commandSupersededLocked() {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	stream.CheckpointConversation = cloneConversationFile(conversation)
	rebuildStreamExecutionEvidenceLocked(stream)
	stream.mu.Unlock()
	return nil
}

func checkpointConversationInitialized(stream *ActiveStream) bool {
	if stream == nil {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.CheckpointConversation != nil
}

func (service *Service) appendCheckpointEntries(stream *ActiveStream, entries []HistoryEntry) error {
	if len(entries) == 0 {
		return nil
	}
	if stream == nil {
		return fmt.Errorf("active stream is required")
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.commandSupersededLocked() {
		return errStreamSourceSuperseded
	}
	if stream.CheckpointConversation == nil {
		return fmt.Errorf("checkpoint conversation is not initialized")
	}
	appendEntriesInPlace(stream.CheckpointConversation, entries)
	return nil
}

func (service *Service) snapshotCheckpointConversation(stream *ActiveStream) (*ConversationFile, []runtimecore.PendingExec, []runtimecore.PendingInteraction, error) {
	if stream == nil {
		return nil, nil, nil, fmt.Errorf("active stream is required")
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.CheckpointConversation == nil {
		return nil, nil, nil, fmt.Errorf("checkpoint conversation is not initialized")
	}
	conversation := cloneConversationFile(stream.CheckpointConversation)
	pendingExecs := make([]runtimecore.PendingExec, 0, len(stream.PendingExecs))
	for key, pending := range stream.PendingExecs {
		if pendingExecIsCurrentLocked(stream, key) {
			pendingExecs = append(pendingExecs, pending)
		}
	}
	pendingInteractions := make([]runtimecore.PendingInteraction, 0, len(stream.PendingInteractions))
	for key, pending := range stream.PendingInteractions {
		if pendingInteractionIsCurrentLocked(stream, key) {
			pendingInteractions = append(pendingInteractions, pending)
		}
	}
	return conversation, pendingExecs, pendingInteractions, nil
}

// appendConversationEntries 追加历史并同步检查点镜像。当前 actor 命令已被换代取代时
// 不写任何状态并返回 errStreamSourceSuperseded，调用链据此中止后续步骤。
func (service *Service) appendConversationEntries(stream *ActiveStream, conversationID string, entries []HistoryEntry) ([]HistoryEntry, error) {
	assigned, applied, err := service.appendConversationEntriesAtGeneration(stream, conversationID, entries, 0, false)
	if err == nil && !applied {
		return nil, errStreamSourceSuperseded
	}
	return assigned, err
}

// appendConversationEntriesAtSource 在固定来源的写入边界内提交历史条目。
func (service *Service) appendConversationEntriesAtSource(stream *ActiveStream, source streamSource, conversationID string, entries []HistoryEntry) ([]HistoryEntry, error) {
	if !source.bound {
		return nil, errStreamSourceSuperseded
	}
	assigned, applied, err := service.appendConversationEntriesAtGeneration(stream, conversationID, entries, source.generation, true)
	if err == nil && !applied {
		return nil, errStreamSourceSuperseded
	}
	return assigned, err
}

// appendConversationEntriesAtGeneration 在同一个 stream.mu 临界区内校验代次并追加历史；
// 已换代时返回 applied=false 且不写任何状态，供取消等锁外副作用走忽略路径。
// bound=false 时按当前 actor 命令来源校验；没有登记命令来源时不校验。
func (service *Service) appendConversationEntriesAtGeneration(stream *ActiveStream, conversationID string, entries []HistoryEntry, generation uint64, bound bool) ([]HistoryEntry, bool, error) {
	return service.commitConversationEntries(stream, conversationID, entries, generation, bound, nil, nil, nil)
}

// commitConversationEntries 是历史追加的唯一提交点：
// 在持有 stream.mu 的同一临界区内完成“代次校验 → 可选锁内前置条件 → 落盘（可选同批元数据更新）→ 更新内存镜像 → onCommit”。
// update 与 entries 走同一次存储提交（单批，不是跨文件事务）：存储层先写 context.json 再写 state.json，
// 若 state 写入失败，context 可能已包含本批条目而 state 尚未更新；相同幂等键重试会跳过已有条目并补写元数据。
// precondition 在仍持有 stream.mu、代次校验之后、写盘之前调用：返回 (false,nil) 表示放弃本次提交且不改状态，
// 返回 err 表示前置条件失败；nil 保持既有调用语义。onCommit 仅在提交成功后、仍持有 stream.mu 时执行。
func (service *Service) commitConversationEntries(stream *ActiveStream, conversationID string, entries []HistoryEntry, generation uint64, bound bool, update func(*ConversationFile) error, onCommit func(), precondition func() (apply bool, err error)) ([]HistoryEntry, bool, error) {
	if len(entries) == 0 && update == nil && precondition == nil {
		return nil, true, nil
	}
	if stream == nil {
		return nil, false, fmt.Errorf("active stream is required")
	}
	stream.mu.Lock()
	if generationRejectsLocked(stream, generation, bound) {
		stream.mu.Unlock()
		return nil, false, nil
	}
	if precondition != nil {
		apply, err := precondition()
		if err != nil {
			stream.mu.Unlock()
			return nil, false, err
		}
		if !apply {
			stream.mu.Unlock()
			return nil, false, nil
		}
	}
	if len(entries) == 0 && update == nil {
		stream.mu.Unlock()
		return nil, true, nil
	}
	if stream.CheckpointConversation == nil {
		stream.mu.Unlock()
		return nil, true, fmt.Errorf("checkpoint conversation is not initialized")
	}
	working := cloneConversationFile(stream.CheckpointConversation)
	if service.store != nil {
		persisted, assigned, err := service.store.AppendEntriesWithUpdate(conversationID, resetEntrySequences(entries), update)
		if err != nil {
			stream.mu.Unlock()
			return nil, true, err
		}
		if persisted != nil {
			working = persisted
		} else {
			appendEntriesInPlace(working, assigned)
		}
		stream.CheckpointConversation = working
		stream.UpdatedAt = time.Now().UTC()
		if onCommit != nil {
			onCommit()
		}
		stream.mu.Unlock()
		return assigned, true, nil
	}
	assigned := appendEntriesInPlace(working, entries)
	if update != nil {
		if err := update(working); err != nil {
			stream.mu.Unlock()
			return nil, true, err
		}
	}
	stream.CheckpointConversation = working
	stream.UpdatedAt = time.Now().UTC()
	if onCommit != nil {
		onCommit()
	}
	stream.mu.Unlock()
	return assigned, true, nil
}

func resetEntrySequences(entries []HistoryEntry) []HistoryEntry {
	if len(entries) == 0 {
		return nil
	}
	reset := make([]HistoryEntry, 0, len(entries))
	for _, entry := range entries {
		next := entry
		next.Seq = 0
		reset = append(reset, next)
	}
	return reset
}

func firstWorkspacePath(paths []string) string {
	for _, path := range paths {
		if strings.TrimSpace(path) != "" {
			return strings.TrimSpace(path)
		}
	}
	return ""
}

func (service *Service) updateConversationMetaAndCheckpoint(stream *ActiveStream, conversationID string, update func(*ConversationFile) error) (*ConversationFile, error) {
	return service.updateConversationMetaAndCheckpointAtSource(stream, handlerSourceForStream(stream), conversationID, update)
}

func (service *Service) updateConversationMetaAndCheckpointAtSource(stream *ActiveStream, source streamSource, conversationID string, update func(*ConversationFile) error) (*ConversationFile, error) {
	if stream == nil {
		return nil, fmt.Errorf("active stream is required")
	}
	if !source.bound {
		return nil, errStreamSourceSuperseded
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
		return nil, errStreamSourceSuperseded
	}
	return service.updateConversationMetaAndCheckpointLocked(stream, conversationID, update)
}

// updateConversationMetaAndCheckpointLocked 在已持有 stream.mu 且已完成代次校验时提交会话元数据。
// 供需要把同一临界区扩展到其他写入（usage 汇总、请求索引）后仍保持“复核并修改”的调用方复用。
func (service *Service) updateConversationMetaAndCheckpointLocked(stream *ActiveStream, conversationID string, update func(*ConversationFile) error) (*ConversationFile, error) {
	if stream == nil {
		return nil, fmt.Errorf("active stream is required")
	}
	if stream.CheckpointConversation == nil {
		return nil, fmt.Errorf("checkpoint conversation is not initialized")
	}
	conversation := cloneConversationFile(stream.CheckpointConversation)
	if err := update(conversation); err != nil {
		return nil, err
	}
	if err := service.syncConversationRecord(conversationID, conversation); err != nil {
		return nil, err
	}
	stream.CheckpointConversation = conversation
	stream.UpdatedAt = time.Now().UTC()
	return cloneConversationFile(conversation), nil
}
