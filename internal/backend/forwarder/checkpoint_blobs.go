package forwarder

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	"cursor/gen/agentv1"
)

const checkpointBlobWriteTimeout = 5 * time.Second

type pendingCheckpointBlobWrite struct {
	requestID uint32
	blob      CheckpointBlob
}

func successfulCheckpointTerminalAction(completion *pendingTurnCompletion) checkpointTerminalAction {
	if completion == nil {
		return checkpointTerminalAction{}
	}
	return checkpointTerminalAction{
		Kind:       checkpointTerminalActionComplete,
		Completion: *completion,
	}
}

func failedCheckpointTerminalAction(errorCode string, errorMessage string) checkpointTerminalAction {
	return failedCheckpointTerminalActionWithMeta(errorCode, errorMessage, checkpointTerminalAction{})
}

func failedCheckpointTerminalActionWithMeta(errorCode string, errorMessage string, meta checkpointTerminalAction) checkpointTerminalAction {
	return checkpointTerminalAction{
		Kind:          checkpointTerminalActionFail,
		ErrorCode:     strings.TrimSpace(errorCode),
		ErrorMessage:  strings.TrimSpace(errorMessage),
		Retryable:     meta.Retryable,
		HTTPStatus:    strings.TrimSpace(meta.HTTPStatus),
		ErrorCategory: strings.TrimSpace(meta.ErrorCategory),
		ModelCallID:   strings.TrimSpace(meta.ModelCallID),
		RequestID:     strings.TrimSpace(meta.RequestID),
	}
}

func checkpointActionWithSubagentAcknowledgement(runID string) checkpointTerminalAction {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return checkpointTerminalAction{}
	}
	return checkpointTerminalAction{AcknowledgeSubagentRunIDs: []string{runID}}
}

func mergeCheckpointTerminalAction(existing checkpointTerminalAction, incoming checkpointTerminalAction) checkpointTerminalAction {
	merged := existing
	if incoming.Kind != checkpointTerminalActionNone {
		merged.Kind = incoming.Kind
		merged.Completion = incoming.Completion
		merged.ErrorCode = incoming.ErrorCode
		merged.ErrorMessage = incoming.ErrorMessage
		merged.Retryable = incoming.Retryable
		merged.HTTPStatus = incoming.HTTPStatus
		merged.ErrorCategory = incoming.ErrorCategory
		merged.ModelCallID = incoming.ModelCallID
		merged.RequestID = incoming.RequestID
	}
	seen := make(map[string]struct{}, len(existing.AcknowledgeSubagentRunIDs)+len(incoming.AcknowledgeSubagentRunIDs))
	merged.AcknowledgeSubagentRunIDs = nil
	for _, runID := range append(append([]string(nil), existing.AcknowledgeSubagentRunIDs...), incoming.AcknowledgeSubagentRunIDs...) {
		runID = strings.TrimSpace(runID)
		if runID == "" {
			continue
		}
		if _, ok := seen[runID]; ok {
			continue
		}
		seen[runID] = struct{}{}
		merged.AcknowledgeSubagentRunIDs = append(merged.AcknowledgeSubagentRunIDs, runID)
	}
	return merged
}

// queueCheckpointProjection 保留给直接调用 handler 的旧测试的兼容包装器。
func (service *Service) queueCheckpointProjection(stream *ActiveStream, projection *CheckpointProjection, completion *pendingTurnCompletion) error {
	return service.queueCheckpointProjectionWithTerminal(stream, projection, successfulCheckpointTerminalAction(completion))
}

// queueCheckpointProjectionWithTerminal 保留给直接调用 handler 的旧测试的兼容包装器。
func (service *Service) queueCheckpointProjectionWithTerminal(stream *ActiveStream, projection *CheckpointProjection, terminal checkpointTerminalAction) error {
	source := handlerSourceForStream(stream)
	if !source.bound && stream != nil && stream.Detached {
		// 旧测试用“完成并 RemoveIfIdle 后发布”模拟发布目标缺失。D-01 下退役对象统一由
		// 来源判定拒绝且不得再写 checkpoint/终态；这里仅保留旧兼容路径的可观察降级结果，
		// 不发布到任何替换对象、不写历史或终态。
		if service == nil || projection == nil || projection.State == nil {
			return nil
		}
		publishErr := fmt.Errorf("request is not active: %s", strings.TrimSpace(stream.RequestID))
		stream.mu.Lock()
		stream.PendingCheckpoint = nil
		stream.PendingCheckpointBlobWrites = make(map[uint32]string)
		stream.UpdatedAt = time.Now().UTC()
		stream.mu.Unlock()
		cause := fmt.Errorf("publish checkpoint blob: %w", publishErr)
		service.recordCheckpointSkip(stream, "checkpoint_blob_sync_skipped", "blob_sync", cause, 0)
		return cause
	}
	return service.queueCheckpointProjectionWithTerminalAtSource(stream, source, projection, terminal)
}

// queueCheckpointProjectionWithTerminalAtSource 按 expected 对象与固定来源登记 checkpoint 投影并派发 Blob 写入。
func (service *Service) queueCheckpointProjectionWithTerminalAtSource(stream *ActiveStream, source streamSource, projection *CheckpointProjection, terminal checkpointTerminalAction) error {
	if !source.bound {
		if stream != nil {
			return errStreamSourceSuperseded
		}
		return nil
	}
	if service == nil || stream == nil || projection == nil || projection.State == nil {
		return nil
	}
	state, ok := proto.Clone(projection.State).(*agentv1.ConversationStateStructure)
	if !ok || state == nil {
		return fmt.Errorf("clone checkpoint state")
	}

	stream.mu.Lock()
	if !source.bound || sourceRejectsLocked(stream, source) {
		// 旧来源不得把检查点或终态动作登记到新一代。
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	if stream.PendingCheckpointBlobWrites == nil {
		stream.PendingCheckpointBlobWrites = make(map[uint32]string)
	}
	if stream.ConfirmedCheckpointBlobs == nil {
		stream.ConfirmedCheckpointBlobs = make(map[string]struct{})
	}
	if stream.PendingCheckpoint != nil {
		terminal = mergeCheckpointTerminalAction(stream.PendingCheckpoint.Terminal, terminal)
	}
	required := make(map[string]struct{}, len(projection.Blobs))
	pendingKeys := make(map[string]struct{}, len(stream.PendingCheckpointBlobWrites))
	for _, key := range stream.PendingCheckpointBlobWrites {
		pendingKeys[key] = struct{}{}
	}
	toWrite := make([]pendingCheckpointBlobWrite, 0, len(projection.Blobs))
	for _, blob := range projection.Blobs {
		key := string(blob.ID)
		if key == "" {
			continue
		}
		required[key] = struct{}{}
		if _, confirmed := stream.ConfirmedCheckpointBlobs[key]; confirmed {
			continue
		}
		if _, pending := pendingKeys[key]; pending {
			continue
		}
		stream.NextCheckpointBlobRequestID++
		if stream.NextCheckpointBlobRequestID == 0 {
			stream.NextCheckpointBlobRequestID++
		}
		requestID := stream.NextCheckpointBlobRequestID
		stream.PendingCheckpointBlobWrites[requestID] = key
		pendingKeys[key] = struct{}{}
		toWrite = append(toWrite, pendingCheckpointBlobWrite{requestID: requestID, blob: blob})
	}
	stream.PendingCheckpoint = &pendingCheckpointPublish{
		State:    state,
		Required: required,
		Terminal: terminal,
	}
	if terminal.Kind != checkpointTerminalActionNone {
		stream.Phase = TurnPhaseCheckpointing
	}
	stream.UpdatedAt = time.Now().UTC()
	pendingCount := len(stream.PendingCheckpointBlobWrites)
	stream.mu.Unlock()

	for _, write := range toWrite {
		// 发布即留存：先落本地内容存储再交给客户端。写盘失败只降级后续 fork
		// 恢复能力，不阻断本轮对话；新流会重新发送全部投影 Blob 并再次尝试。
		if err := service.persistCheckpointBlobLocally(write.blob); err != nil {
			service.recordCheckpointBlobPersistFailure(stream, err)
		}
		if err := service.broker.publishAtSource(stream, source, StreamEvent{
			Message: buildSetCheckpointBlobMessage(write.requestID, write.blob),
		}); err != nil {
			if errors.Is(err, errStreamSourceSuperseded) {
				return err
			}
			service.recordCheckpointBlobDelivery(stream, write.requestID, pendingCount, "publish_failed")
			return service.finishAfterCheckpointSyncFailureAtSource(stream, source, fmt.Errorf("publish checkpoint blob: %w", err))
		}
		service.recordCheckpointBlobDelivery(stream, write.requestID, pendingCount, "sent")
	}
	if service.checkpointProjectionReady(stream) {
		return service.publishReadyCheckpointAtSource(stream, source)
	}
	// Checkpoints reference these Blob IDs, so the client must confirm every
	// required Blob before the checkpoint becomes visible.
	service.scheduleStreamTimer(
		stream,
		providerTimerKey(streamTimerCheckpointBlobs, ""),
		checkpointBlobWriteTimeout,
		streamTimerCheckpointBlobs,
		"",
		0,
		"checkpoint blob write timeout",
	)
	return nil
}

// persistCheckpointBlobLocally 保存本轮即将发送的检查点 Blob。
// 存储未初始化时跳过，保持不依赖历史目录的测试与旧调用路径可用。
func (service *Service) persistCheckpointBlobLocally(blob CheckpointBlob) error {
	if service == nil || !contentBlobStoreReady(service.contentBlobs) {
		return nil
	}
	return service.contentBlobs.Put(blob.ID, blob.Data)
}

// recordCheckpointBlobPersistFailure 只记录阶段与计数，不写 Blob key 或正文。
func (service *Service) recordCheckpointBlobPersistFailure(stream *ActiveStream, _ error) {
	service.recordCheckpointBlobEvent(stream, "checkpoint_blob_local_persist", "error", "persist", "failed", map[string]any{
		"blob_count": 1,
	})
}

func (service *Service) checkpointProjectionReady(stream *ActiveStream) bool {
	if stream == nil {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.PendingCheckpoint == nil {
		return false
	}
	for key := range stream.PendingCheckpoint.Required {
		if _, confirmed := stream.ConfirmedCheckpointBlobs[key]; !confirmed {
			return false
		}
	}
	return true
}

// handleCheckpointBlobResult 保留给旧测试的兼容包装器。
func (service *Service) handleCheckpointBlobResult(stream *ActiveStream, message *agentv1.KvClientMessage) error {
	source := handlerSourceForStream(stream)
	if stream != nil && !source.bound {
		// 退役对象上迟到的 ACK 视为未匹配事件静默忽略：不写入任何状态，也不错误返回失败。
		return nil
	}
	return service.handleCheckpointBlobResultAtSource(stream, source, message)
}

func (service *Service) handleCheckpointBlobResultAtSource(stream *ActiveStream, source streamSource, message *agentv1.KvClientMessage) error {
	if service == nil || stream == nil || message == nil || message.GetSetBlobResult() == nil {
		return nil
	}
	blobErr := message.GetSetBlobResult().GetError()
	stream.mu.Lock()
	if !source.bound || sourceRejectsLocked(stream, source) {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	key, ok := stream.PendingCheckpointBlobWrites[message.GetId()]
	if ok {
		delete(stream.PendingCheckpointBlobWrites, message.GetId())
	}
	required := false
	if ok && stream.PendingCheckpoint != nil {
		_, required = stream.PendingCheckpoint.Required[key]
	}
	if ok && blobErr == nil {
		stream.ConfirmedCheckpointBlobs[key] = struct{}{}
	}
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	if !ok {
		// 不在待确认表说明该 ACK 未匹配本次 pending 写入：可能是正常重复 ACK，
		// 也可能是超时/取消后的迟到 ACK。当前状态无法可靠区分，统一记 unmatched，
		// 不引入持久账本或超出当前进程的 timedOut 集合。
		service.recordCheckpointBlobResultEvent(stream, "degraded", "unmatched", message.GetId())
		return nil
	}
	if blobErr != nil {
		service.recordCheckpointBlobResultEvent(stream, "error", "rejected", message.GetId())
	} else {
		service.recordCheckpointBlobResultEvent(stream, "ok", "ack", message.GetId())
	}
	if blobErr != nil && required {
		// This cause reaches both application logs and structured diagnostics.
		// Keep the rejection category, never the blob key or client-provided text.
		return service.finishAfterCheckpointSyncFailureAtSource(stream, source, errors.New("client rejected checkpoint blob"))
	}
	if service.checkpointProjectionReady(stream) {
		return service.publishReadyCheckpointAtSource(stream, source)
	}
	return nil
}

// publishReadyCheckpoint 保留给旧测试的兼容包装器。
func (service *Service) publishReadyCheckpoint(stream *ActiveStream) error {
	return service.publishReadyCheckpointAtSource(stream, handlerSourceForStream(stream))
}

func (service *Service) publishReadyCheckpointAtSource(stream *ActiveStream, source streamSource) error {
	if service == nil || stream == nil {
		return nil
	}
	stream.mu.Lock()
	if !source.bound || sourceRejectsLocked(stream, source) {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	pending := stream.PendingCheckpoint
	if pending == nil {
		stream.mu.Unlock()
		return nil
	}
	for key := range pending.Required {
		if _, confirmed := stream.ConfirmedCheckpointBlobs[key]; !confirmed {
			stream.mu.Unlock()
			return nil
		}
	}
	stream.PendingCheckpoint = nil
	state := pending.State
	terminal := pending.Terminal
	requestID := stream.RequestID
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	clearStreamTimer(stream, providerTimerKey(streamTimerCheckpointBlobs, ""))
	if err := service.broker.publishAtSource(stream, source, StreamEvent{Message: buildCheckpointMessage(state)}); err != nil {
		if errors.Is(err, errStreamSourceSuperseded) {
			return err
		}
		if terminal.Kind != checkpointTerminalActionNone {
			log.Printf("forwarder checkpoint publish skipped before terminal request_id=%s err=%v", requestID, err)
			service.recordCheckpointSkip(stream, "checkpoint_publish_skipped", "publish_before_terminal", err, 0)
			return service.finishCheckpointTerminalActionAtSource(stream, source, terminal)
		}
		return err
	}
	service.acknowledgeSubagentRunsAfterCheckpoint(terminal.AcknowledgeSubagentRunIDs)
	return service.finishCheckpointTerminalActionAtSource(stream, source, terminal)
}

func (service *Service) acknowledgeSubagentRunsAfterCheckpoint(runIDs []string) {
	if service == nil || service.subagentRuns == nil {
		return
	}
	for _, runID := range runIDs {
		runID = strings.TrimSpace(runID)
		if runID == "" {
			continue
		}
		if _, err := service.subagentRuns.MarkAcknowledged(runID); err != nil {
			log.Printf("subagent_service mark_acknowledged_failed run_id=%s err=%v", runID, err)
		}
	}
}

// handleCheckpointBlobTimeout 保留给旧测试的兼容包装器。
func (service *Service) handleCheckpointBlobTimeout(stream *ActiveStream) error {
	return service.handleCheckpointBlobTimeoutAtSource(stream, handlerSourceForStream(stream))
}

func (service *Service) handleCheckpointBlobTimeoutAtSource(stream *ActiveStream, source streamSource) error {
	if stream == nil {
		return nil
	}
	stream.mu.Lock()
	if !source.bound || sourceRejectsLocked(stream, source) {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	pendingCount := len(stream.PendingCheckpointBlobWrites)
	stream.mu.Unlock()
	service.recordCheckpointBlobEvent(stream, "checkpoint_blob_timeout", "error", "timeout", "timeout", map[string]any{
		"blob_count":         pendingCount,
		"missing_blob_count": pendingCount,
	})
	return service.finishAfterCheckpointSyncFailureAtSource(stream, source, fmt.Errorf("%d checkpoint blob writes timed out", pendingCount))
}

// finishAfterCheckpointSyncFailure 保留给旧测试的兼容包装器。
func (service *Service) finishAfterCheckpointSyncFailure(stream *ActiveStream, cause error) error {
	return service.finishAfterCheckpointSyncFailureAtSource(stream, handlerSourceForStream(stream), cause)
}

func (service *Service) finishAfterCheckpointSyncFailureAtSource(stream *ActiveStream, source streamSource, cause error) error {
	if stream == nil {
		return nil
	}
	stream.mu.Lock()
	if !source.bound || sourceRejectsLocked(stream, source) {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	pending := stream.PendingCheckpoint
	missingKeyCount := checkpointMissingBlobKeyCount(stream.PendingCheckpointBlobWrites)
	stream.PendingCheckpoint = nil
	stream.PendingCheckpointBlobWrites = make(map[uint32]string)
	requestID, conversationID := stream.RequestID, stream.ConversationID
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	clearStreamTimer(stream, providerTimerKey(streamTimerCheckpointBlobs, ""))
	if cause != nil {
		log.Printf("forwarder checkpoint blob sync skipped request_id=%s conversation_id=%s err=%v", requestID, conversationID, cause)
		service.recordCheckpointSkip(stream, "checkpoint_blob_sync_skipped", "blob_sync", cause, missingKeyCount)
	}
	if pending != nil {
		return service.finishCheckpointTerminalActionAtSource(stream, source, pending.Terminal)
	}
	return nil
}

// finishCheckpointTerminalAction 保留给旧测试的兼容包装器。
func (service *Service) finishCheckpointTerminalAction(stream *ActiveStream, terminal checkpointTerminalAction) error {
	return service.finishCheckpointTerminalActionAtSource(stream, handlerSourceForStream(stream), terminal)
}

func (service *Service) finishCheckpointTerminalActionAtSource(stream *ActiveStream, source streamSource, terminal checkpointTerminalAction) error {
	switch terminal.Kind {
	case checkpointTerminalActionComplete:
		return service.finishSuccessfulTurnAfterCheckpointAtSource(stream, source, terminal.Completion)
	case checkpointTerminalActionFail:
		return service.finishFailedTurnAfterCheckpointAtSource(stream, source, terminal)
	default:
		return nil
	}
}

func (service *Service) discardPendingCheckpoint(stream *ActiveStream, reason string) {
	_ = service.discardPendingCheckpointAtGeneration(stream, reason, 0, false)
}

// discardPendingCheckpointAtGeneration 在同一个 stream.mu 临界区内校验代次并清理待确认 checkpoint；
// 已换代时返回 false 且不改写新轮状态、不清理新轮定时器。
func (service *Service) discardPendingCheckpointAtGeneration(stream *ActiveStream, reason string, generation uint64, bound bool) bool {
	if stream == nil {
		return false
	}
	stream.mu.Lock()
	if generationRejectsLocked(stream, generation, bound) {
		stream.mu.Unlock()
		return false
	}
	pendingCount := len(stream.PendingCheckpointBlobWrites)
	stream.PendingCheckpoint = nil
	stream.PendingCheckpointBlobWrites = make(map[uint32]string)
	if stream.TimerTokens != nil {
		delete(stream.TimerTokens, providerTimerKey(streamTimerCheckpointBlobs, ""))
	}
	stream.UpdatedAt = time.Now().UTC()
	requestID, conversationID := stream.RequestID, stream.ConversationID
	stream.mu.Unlock()
	if bound && !streamGenerationMatches(stream, generation) {
		return false
	}
	if strings.TrimSpace(reason) != "" {
		log.Printf("forwarder pending checkpoint discarded request_id=%s conversation_id=%s reason=%s", requestID, conversationID, strings.TrimSpace(reason))
	}
	if pendingCount > 0 {
		result := "discarded"
		if strings.Contains(strings.ToLower(reason), "cancel") {
			result = "canceled"
		}
		service.recordCheckpointBlobEventFor(requestID, conversationID, "checkpoint_blob_canceled", "canceled", "cancel", result, map[string]any{
			"blob_count":         pendingCount,
			"missing_blob_count": pendingCount,
		})
	}
	return true
}

// recordCheckpointBlobDelivery 记录一次 SetBlob 投递；只带请求标识与计数，不带 blob key。
func (service *Service) recordCheckpointBlobDelivery(stream *ActiveStream, requestID uint32, pendingCount int, result string) {
	status := "ok"
	if result != "sent" {
		status = "error"
	}
	service.recordCheckpointBlobEvent(stream, "checkpoint_blob_dispatch", status, "delivery", result, map[string]any{
		"checkpoint_request_id": requestID,
		"blob_count":            1,
		"pending_blob_count":    pendingCount,
	})
}

func (service *Service) recordCheckpointBlobResultEvent(stream *ActiveStream, status string, result string, requestID uint32) {
	service.recordCheckpointBlobEvent(stream, "checkpoint_blob_result", status, "ack", result, map[string]any{
		"checkpoint_request_id": requestID,
		"blob_count":            1,
	})
}

// recordCheckpointBlobEvent 仅投影安全元数据：请求标识、blob 请求 id、计数、阶段与结果。
// 不记录 blob key 数组或正文；missing_blob_keys 已从投影与白名单移除，只保留计数。
func (service *Service) recordCheckpointBlobEvent(stream *ActiveStream, eventName string, status string, phase string, result string, fields map[string]any) {
	if service == nil || stream == nil {
		return
	}
	requestID, conversationID, _, _ := streamIdentitySnapshot(stream)
	service.recordCheckpointBlobEventFor(requestID, conversationID, eventName, status, phase, result, fields)
}

// recordCheckpointBlobEventFor 使用调用方已在流锁内取得的标识记录事件；
// 取消等锁外路径不得再无锁读取 stream.RequestID/ConversationID（同 request_id 换轮会并发改写）。
func (service *Service) recordCheckpointBlobEventFor(requestID string, conversationID string, eventName string, status string, phase string, result string, fields map[string]any) {
	if service == nil {
		return
	}
	payload := map[string]any{
		"phase":             strings.TrimSpace(phase),
		"checkpoint_result": strings.TrimSpace(result),
	}
	if trimmed := strings.TrimSpace(status); trimmed != "" {
		payload["status"] = trimmed
	}
	for key, value := range fields {
		payload[key] = value
	}
	service.debug.LogRuntime(context.Background(), requestID, conversationID, eventName, payload)
}

func (service *Service) recordCheckpointSkip(stream *ActiveStream, eventName string, reason string, cause error, missingBlobKeyCount int) {
	if service == nil || stream == nil {
		return
	}
	reason = strings.TrimSpace(reason)
	fields := map[string]any{
		"status":      "degraded",
		"kind":        reason,
		"skip_reason": reason,
	}
	if cause != nil {
		fields["error_summary"] = cause.Error()
	}
	if missingBlobKeyCount > 0 {
		fields["missing_blob_key_count"] = missingBlobKeyCount
	}
	requestID, conversationID, _, _ := streamIdentitySnapshot(stream)
	service.debug.LogRuntime(context.Background(), requestID, conversationID, eventName, fields)
}

func checkpointMissingBlobKeyCount(writes map[uint32]string) int {
	if len(writes) == 0 {
		return 0
	}
	seen := make(map[string]struct{}, len(writes))
	for _, key := range writes {
		if key == "" {
			continue
		}
		seen[key] = struct{}{}
	}
	return len(seen)
}
