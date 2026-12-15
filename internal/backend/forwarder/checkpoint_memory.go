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

func (service *Service) appendConversationEntries(stream *ActiveStream, conversationID string, entries []HistoryEntry) ([]HistoryEntry, error) {
	assigned, _, err := service.appendConversationEntriesAtGeneration(stream, conversationID, entries, 0, false)
	return assigned, err
}

// appendConversationEntriesAtGeneration 在同一个 stream.mu 临界区内校验代次并追加历史；
// 已换代时返回 applied=false 且不写任何状态，供取消等锁外副作用走忽略路径。
func (service *Service) appendConversationEntriesAtGeneration(stream *ActiveStream, conversationID string, entries []HistoryEntry, generation uint64, bound bool) ([]HistoryEntry, bool, error) {
	if len(entries) == 0 {
		return nil, true, nil
	}
	if stream == nil {
		return nil, false, fmt.Errorf("active stream is required")
	}
	stream.mu.Lock()
	if bound && stream.Generation != generation {
		stream.mu.Unlock()
		return nil, false, nil
	}
	if stream.CheckpointConversation == nil {
		stream.mu.Unlock()
		return nil, true, fmt.Errorf("checkpoint conversation is not initialized")
	}
	working := cloneConversationFile(stream.CheckpointConversation)
	if service.store != nil {
		persisted, assigned, err := service.store.AppendEntries(conversationID, resetEntrySequences(entries))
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
		stream.mu.Unlock()
		return assigned, true, nil
	}
	assigned := appendEntriesInPlace(working, entries)
	stream.CheckpointConversation = working
	stream.UpdatedAt = time.Now().UTC()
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
	if stream == nil {
		return nil, fmt.Errorf("active stream is required")
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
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
