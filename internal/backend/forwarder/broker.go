// broker.go 负责 request 维度活动流的订阅、广播、取消和终态收口。
package forwarder

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cursor/gen/agentv1"
	runtimecore "cursor/internal/backend/agent/core"
	modeladapter "cursor/internal/backend/agent/model"
)

const subscriberSignalBufferSize = 1
const orphanSubscriberGracePeriod = 30 * time.Second
const terminalStreamRetentionPeriod = 30 * time.Second

type StreamBroker struct {
	mu      sync.RWMutex
	streams map[string]*ActiveStream
	nextID  atomic.Uint64
	// nextGeneration 在 broker 级单调分配流代号，保证流删除后同 request_id 重建也不复用旧代号；
	// 由 broker.mu 保护。
	nextGeneration uint64
}

// NewStreamBroker 创建活动流注册表。
func NewStreamBroker() *StreamBroker {
	return &StreamBroker{
		streams: make(map[string]*ActiveStream),
	}
}

// OpenStream 打开或复用指定 request 的活动流，并刷新其最新上下文。
func (broker *StreamBroker) OpenStream(requestID string, conversationID string, turnSeq int64, modelID string, modelName string, mode agentv1.AgentMode, latestUserText string) (*ActiveStream, error) {
	normalizedRequestID := strings.TrimSpace(requestID)
	if normalizedRequestID == "" {
		return nil, nil
	}
	normalizedMode, err := validateSupportedActiveMode(mode)
	if err != nil {
		return nil, err
	}
	broker.mu.Lock()
	if existing, ok := broker.streams[normalizedRequestID]; ok {
		existing.mu.Lock()
		// 同一个 request_id 开始新轮次时，旧轮次的 provider/actor 生命周期必须按代次隔离：
		// 旧 provider 可能已退出，也可能仍在流式执行；取消旧 provider，保留订阅与待处理工具，
		// 递增 token/代次让迟到事件失效，并清理上一轮的续写诊断字段。
		oldTurnSeq := existing.TurnSeq
		newGeneration := false
		if turnSeq > 0 {
			newGeneration = isTerminalStreamStatus(existing.Status) || (oldTurnSeq > 0 && oldTurnSeq != turnSeq)
		} else {
			// turnSeq == 0 是 streamForIntent 为 run 打开流；占位流（订阅先到）
			// 与 BeginActiveProvider 的空白上下文刷新不算旧代次。
			meaningfulRunOpen := strings.TrimSpace(conversationID) != "" || strings.TrimSpace(modelID) != "" || strings.TrimSpace(latestUserText) != ""
			newGeneration = meaningfulRunOpen && (oldTurnSeq > 0 || isTerminalStreamStatus(existing.Status) || existing.ProviderActive)
		}
		var oldCancel func()
		if newGeneration {
			oldCancel = broker.resetStreamForNewGenerationLocked(existing)
		} else if turnSeq > 0 && (oldTurnSeq != turnSeq || isTerminalStreamStatus(existing.Status)) {
			resetStreamContinuationForNewTurnLocked(existing)
		}
		existing.ConversationID = strings.TrimSpace(conversationID)
		existing.TurnSeq = turnSeq
		existing.ModelID = strings.TrimSpace(modelID)
		existing.ModelName = strings.TrimSpace(modelName)
		existing.Mode = normalizedMode
		existing.LatestUserText = strings.TrimSpace(latestUserText)
		if existing.Status == "" {
			existing.Status = StreamStatusCreated
		}
		if existing.PendingExecs == nil {
			existing.PendingExecs = make(map[string]runtimecore.PendingExec)
		}
		if existing.PendingExecGenerations == nil {
			existing.PendingExecGenerations = make(map[string]uint64)
		}
		if existing.PendingInteractions == nil {
			existing.PendingInteractions = make(map[string]runtimecore.PendingInteraction)
		}
		if existing.PendingInteractionGenerations == nil {
			existing.PendingInteractionGenerations = make(map[string]uint64)
		}
		if existing.PartialToolCallIDs == nil {
			existing.PartialToolCallIDs = make(map[string]struct{})
		}
		if existing.PatchEditQueues == nil {
			existing.PatchEditQueues = make(map[string][]queuedPatchEditOperation)
		}
		if existing.BackgroundShells == nil {
			existing.BackgroundShells = make(map[string]*BackgroundShellState)
		}
		if existing.BackgroundShellsByMessageID == nil {
			existing.BackgroundShellsByMessageID = make(map[uint32]string)
		}
		if existing.BackgroundShellsByExecID == nil {
			existing.BackgroundShellsByExecID = make(map[string]string)
		}
		if existing.BackgroundShellActions == nil {
			existing.BackgroundShellActions = make(map[string]time.Time)
		}
		if existing.PendingCheckpointBlobWrites == nil {
			existing.PendingCheckpointBlobWrites = make(map[uint32]string)
		}
		if existing.ConfirmedCheckpointBlobs == nil {
			existing.ConfirmedCheckpointBlobs = make(map[string]struct{})
		}
		if existing.FinalizedModelCallIDs == nil {
			existing.FinalizedModelCallIDs = make(map[string]struct{})
		}
		existing.UpdatedAt = time.Now().UTC()
		existing.mu.Unlock()
		broker.mu.Unlock()
		if oldCancel != nil {
			oldCancel()
		}
		return existing, nil
	}
	now := time.Now().UTC()
	stream := &ActiveStream{
		RequestID:                     normalizedRequestID,
		Generation:                    broker.allocateGenerationLocked(),
		ConversationID:                strings.TrimSpace(conversationID),
		TurnSeq:                       turnSeq,
		ModelID:                       strings.TrimSpace(modelID),
		ModelName:                     strings.TrimSpace(modelName),
		Mode:                          normalizedMode,
		LatestUserText:                strings.TrimSpace(latestUserText),
		Status:                        StreamStatusCreated,
		Backlog:                       make([]StreamEvent, 0, 64),
		Subscribers:                   make(map[string]*StreamSubscriber),
		PendingExecs:                  make(map[string]runtimecore.PendingExec),
		PendingExecGenerations:        make(map[string]uint64),
		PendingInteractions:           make(map[string]runtimecore.PendingInteraction),
		PendingInteractionGenerations: make(map[string]uint64),
		PartialToolCallIDs:            make(map[string]struct{}),
		PatchEditQueues:               make(map[string][]queuedPatchEditOperation),
		MCPToolServers:                make(map[string]string),
		RecentCompletedExecs:          make(map[uint32]time.Time),
		BackgroundShells:              make(map[string]*BackgroundShellState),
		BackgroundShellsByMessageID:   make(map[uint32]string),
		BackgroundShellsByExecID:      make(map[string]string),
		BackgroundShellActions:        make(map[string]time.Time),
		PendingCheckpointBlobWrites:   make(map[uint32]string),
		ConfirmedCheckpointBlobs:      make(map[string]struct{}),
		FinalizedModelCallIDs:         make(map[string]struct{}),
		StreamSource:                  streamSourceRunSSE,
		CreatedAt:                     now,
		UpdatedAt:                     now,
	}
	broker.streams[normalizedRequestID] = stream
	broker.mu.Unlock()
	return stream, nil
}

// allocateGenerationLocked 分配一个 broker 生命周期内从未使用过的流代号。
func (broker *StreamBroker) allocateGenerationLocked() uint64 {
	generation := broker.nextGeneration
	broker.nextGeneration++
	return generation
}

// reserveGenerationLocked 确保后续新流代号严格越过已使用的代次，避免手工设置或对象内递增产生碰撞。
func (broker *StreamBroker) reserveGenerationLocked(used uint64) {
	if broker.nextGeneration <= used {
		broker.nextGeneration = used + 1
	}
}

// resetStreamForNewGenerationLocked 复用同一个活动流对象开始新代次：
// 只隔离旧 provider/定时器生命周期，保留订阅者、待处理工具与既有 backlog。
// 返回旧 provider 的取消函数，调用方需在释放锁后调用。
func (broker *StreamBroker) resetStreamForNewGenerationLocked(stream *ActiveStream) func() {
	if stream == nil {
		return nil
	}
	oldGeneration := stream.Generation
	if stream.PendingExecGenerations == nil {
		stream.PendingExecGenerations = make(map[string]uint64)
	}
	pendingExecKeys := make([]string, 0, len(stream.PendingExecs))
	for key := range stream.PendingExecs {
		pendingExecKeys = append(pendingExecKeys, key)
	}
	sort.Strings(pendingExecKeys)
	for _, key := range pendingExecKeys {
		if generation, ok := stream.PendingExecGenerations[key]; !ok {
			// 缺失显式代次的旧记录默认属于即将退役的当前代。
			stream.PendingExecGenerations[key] = oldGeneration
		} else if generation < oldGeneration {
			// 只保留紧邻的上一代用于忽略迟到回执，更早代次在新代启动时回收，
			// 避免跨多个轮次无限累积 pending 工具记录；回收前写入有界墓碑，
			// 让更晚到达的回执仍保持静默忽略而不是报 pending not found。
			rememberRetiredPendingExecLocked(stream, key, stream.PendingExecs[key])
			delete(stream.PendingExecs, key)
			delete(stream.PendingExecGenerations, key)
		}
	}
	for key := range stream.PendingExecGenerations {
		if _, ok := stream.PendingExecs[key]; !ok {
			delete(stream.PendingExecGenerations, key)
		}
	}
	if stream.PendingInteractionGenerations == nil {
		stream.PendingInteractionGenerations = make(map[string]uint64)
	}
	pendingInteractionKeys := make([]string, 0, len(stream.PendingInteractions))
	for key := range stream.PendingInteractions {
		pendingInteractionKeys = append(pendingInteractionKeys, key)
	}
	sort.Strings(pendingInteractionKeys)
	for _, key := range pendingInteractionKeys {
		if generation, ok := stream.PendingInteractionGenerations[key]; !ok {
			stream.PendingInteractionGenerations[key] = oldGeneration
		} else if generation < oldGeneration {
			rememberRetiredPendingInteractionLocked(stream, key, stream.PendingInteractions[key])
			delete(stream.PendingInteractions, key)
			delete(stream.PendingInteractionGenerations, key)
		}
	}
	for key := range stream.PendingInteractionGenerations {
		if _, ok := stream.PendingInteractions[key]; !ok {
			delete(stream.PendingInteractionGenerations, key)
		}
	}
	oldCancel := stream.ProviderCancel
	stream.Generation++
	broker.reserveGenerationLocked(stream.Generation)
	stream.Status = StreamStatusCreated
	stream.Phase = TurnPhaseIdle
	stream.ProviderActive = false
	stream.ProviderCancel = nil
	stream.ProviderPassCount = 0
	stream.TurnProviderStartedAt = time.Time{}
	stream.ConfirmedCheckpointBlobs = make(map[string]struct{})
	stream.FinalizedModelCallIDs = make(map[string]struct{})
	stream.RecentCompletedExecs = make(map[uint32]time.Time)
	stream.PendingCompaction = nil
	stream.ProviderStreamStats = ProviderStreamStats{}
	stream.CurrentProviderPurpose = ""
	// token 单调递增，避免旧 provider/compaction 的迟到事件与新一代 token 重合。
	stream.CurrentProviderToken++
	stream.CurrentCompactionToken++
	stream.TimerTokens = make(map[string]uint64)
	stream.PendingProviderAction = providerActionNone
	stream.PendingProviderCompletion = nil
	stream.PendingCheckpoint = nil
	stream.PendingCheckpointBlobWrites = make(map[uint32]string)
	stream.PartialToolCallIDs = make(map[string]struct{})
	stream.PatchEditQueues = make(map[string][]queuedPatchEditOperation)
	stream.MCPToolServers = make(map[string]string)
	stream.ExecutionEvidence = executionEvidenceIndex{}
	stream.ManualCompaction = manualCompactionDirective{}
	stream.ThinkingEffort = ""
	stream.SubagentModelOverrides = nil
	stream.OverflowRecoveryAttempted = false
	stream.ProviderAccumulatedText = ""
	stream.ProviderAccumulatedReasoning = ""
	stream.ProviderAccumulatedReasoningSignature = ""
	stream.ProviderAccumulatedReasoningSignatureSource = ""
	stream.ProviderAccumulatedReasoningItemID = ""
	stream.ProviderAccumulatedReasoningStatus = ""
	stream.ProviderAccumulatedReasoningSummary = nil
	stream.ProviderAccumulatedReasoningOrigin = modeladapter.ReasoningOrigin{}
	stream.ProviderSyntheticThinkingStartedAt = time.Time{}
	stream.ProviderSyntheticThinkingPublished = false
	stream.ProviderPublishedToolArgs = false
	stream.ProviderFinishReason = ""
	stream.ProviderUsage = turnUsageSnapshot{}
	stream.ProviderStreamDiagnostics = nil
	stream.ProviderTerminalRecorded = false
	stream.ProviderTerminalToolInvocation = false
	stream.ToolInvocationCount = 0
	stream.CurrentModelCallID = ""
	resetStreamContinuationForNewTurnLocked(stream)
	broker.stopTerminalCleanupTimerLocked(stream)
	return oldCancel
}

// get returns the stream for requestID or nil if no active stream exists.
func rememberRetiredPendingExecLocked(stream *ActiveStream, key string, pending runtimecore.PendingExec) {
	if stream == nil {
		return
	}
	execID := strings.TrimSpace(pending.ExecID)
	if execID == "" {
		execID = strings.TrimSpace(key)
	}
	if execID != "" {
		stream.RetiredPendingExecTombstones.add(pendingExecIDTombstoneKey(execID))
	}
	if pending.MessageID != 0 {
		stream.RetiredPendingExecTombstones.add(pendingExecMessageTombstoneKey(pending.MessageID))
	}
}

func rememberRetiredPendingInteractionLocked(stream *ActiveStream, key string, pending runtimecore.PendingInteraction) {
	if stream == nil {
		return
	}
	interactionID := strings.TrimSpace(pending.InteractionID)
	if interactionID == "" {
		interactionID = strings.TrimSpace(key)
	}
	if interactionID != "" {
		stream.RetiredPendingInteractionTombstones.add(pendingInteractionTombstoneKey(interactionID))
	}
}

// Get 返回指定 request 对应的活动流句柄。
func (broker *StreamBroker) Get(requestID string) (*ActiveStream, bool) {
	if broker == nil {
		return nil, false
	}
	broker.mu.RLock()
	defer broker.mu.RUnlock()
	stream, ok := broker.streams[strings.TrimSpace(requestID)]
	return stream, ok
}

// Subscribe 为指定 request 注册一个新订阅者，并返回用于唤醒 backlog 消费的信号通道。
func (broker *StreamBroker) Subscribe(requestID string) (string, <-chan struct{}, error) {
	normalizedRequestID := strings.TrimSpace(requestID)
	if normalizedRequestID == "" {
		return "", nil, fmt.Errorf("request_id is required")
	}
	stream, ok := broker.Get(normalizedRequestID)
	if !ok || stream == nil {
		// RunSSE 可能先于 BidiAppend 到达。此时先创建一个占位活动流，
		// 等待后续上行把真实 conversation/model/mode 信息补齐。
		var err error
		stream, err = broker.OpenStream(normalizedRequestID, "", 0, "", "", agentv1.AgentMode_AGENT_MODE_AGENT, "")
		if err != nil {
			return "", nil, err
		}
	}
	subscriberID := fmt.Sprintf("sub-%d", broker.nextID.Add(1))
	subscriber := &StreamSubscriber{Signal: make(chan struct{}, subscriberSignalBufferSize)}

	stream.mu.Lock()
	broker.stopTerminalCleanupTimerLocked(stream)
	stream.Subscribers[subscriberID] = subscriber
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()

	return subscriberID, subscriber.Signal, nil
}

func (broker *StreamBroker) stopTerminalCleanupTimerLocked(stream *ActiveStream) {
	if stream == nil {
		return
	}
	stream.TerminalCleanupSeq.Add(1)
	if stream.TerminalCleanupTimer != nil {
		stream.TerminalCleanupTimer.Stop()
		stream.TerminalCleanupTimer = nil
	}
}

// Unsubscribe 移除并关闭指定订阅者，并返回移除后的剩余订阅者数量。
func (broker *StreamBroker) Unsubscribe(requestID string, subscriberID string) int {
	stream, ok := broker.Get(requestID)
	if !ok || stream == nil {
		return 0
	}
	remaining := 0
	stream.mu.Lock()
	if _, ok := stream.Subscribers[strings.TrimSpace(subscriberID)]; ok {
		delete(stream.Subscribers, strings.TrimSpace(subscriberID))
	}
	remaining = len(stream.Subscribers)
	stream.mu.Unlock()
	return remaining
}

func (broker *StreamBroker) OtherConversationRequestIDs(conversationID string, keepRequestID string) []string {
	normalizedConversationID := strings.TrimSpace(conversationID)
	normalizedKeepRequestID := strings.TrimSpace(keepRequestID)
	if normalizedConversationID == "" {
		return nil
	}
	type requestStream struct {
		requestID string
		stream    *ActiveStream
	}
	candidates := make([]requestStream, 0, 2)
	broker.mu.RLock()
	for requestID, stream := range broker.streams {
		if stream == nil || strings.TrimSpace(requestID) == normalizedKeepRequestID {
			continue
		}
		candidates = append(candidates, requestStream{
			requestID: requestID,
			stream:    stream,
		})
	}
	broker.mu.RUnlock()
	requestIDs := make([]string, 0, 2)
	for _, candidate := range candidates {
		stream := candidate.stream
		stream.mu.Lock()
		sameConversation := strings.TrimSpace(stream.ConversationID) == normalizedConversationID
		status := stream.Status
		phase := stream.Phase
		stream.mu.Unlock()
		terminalPhase := phase == TurnPhaseCanceled || phase == TurnPhaseCompleted || phase == TurnPhaseFailed
		if !sameConversation || isTerminalStreamStatus(status) || terminalPhase {
			continue
		}
		requestIDs = append(requestIDs, candidate.requestID)
	}
	return requestIDs
}

func (broker *StreamBroker) scheduleTerminalCleanup(requestID string) bool {
	stream, ok := broker.Get(requestID)
	if !ok || stream == nil {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if len(stream.Subscribers) > 0 {
		broker.stopTerminalCleanupTimerLocked(stream)
		return false
	}
	if stream.Status != StreamStatusCompleted && stream.Status != StreamStatusCanceled && stream.Status != StreamStatusFailed {
		broker.stopTerminalCleanupTimerLocked(stream)
		return false
	}
	sequence := stream.TerminalCleanupSeq.Add(1)
	if stream.TerminalCleanupTimer != nil {
		stream.TerminalCleanupTimer.Stop()
	}
	stream.TerminalCleanupTimer = time.AfterFunc(terminalStreamRetentionPeriod, func() {
		broker.runScheduledTerminalCleanup(requestID, sequence)
	})
	stream.UpdatedAt = time.Now().UTC()
	return true
}

func (broker *StreamBroker) runScheduledTerminalCleanup(requestID string, sequence uint64) {
	stream, ok := broker.Get(requestID)
	if !ok || stream == nil {
		return
	}
	stream.mu.Lock()
	if stream.TerminalCleanupSeq.Load() != sequence {
		stream.mu.Unlock()
		return
	}
	stream.TerminalCleanupTimer = nil
	if len(stream.Subscribers) > 0 {
		stream.mu.Unlock()
		return
	}
	if stream.Status != StreamStatusCompleted && stream.Status != StreamStatusCanceled && stream.Status != StreamStatusFailed {
		stream.mu.Unlock()
		return
	}
	stream.mu.Unlock()
	broker.RemoveIfIdle(requestID)
}

// RemoveIfIdle 在没有订阅者时移除终态流，或移除仍为空壳的占位流。
func (broker *StreamBroker) RemoveIfIdle(requestID string) bool {
	normalizedRequestID := strings.TrimSpace(requestID)
	if normalizedRequestID == "" {
		return false
	}
	broker.mu.Lock()
	defer broker.mu.Unlock()
	stream, ok := broker.streams[normalizedRequestID]
	if !ok || stream == nil {
		return false
	}
	stream.mu.Lock()
	subscriberCount := len(stream.Subscribers)
	isActive := stream.ProviderActive
	hasBacklog := len(stream.Backlog) > 0
	hasConversation := strings.TrimSpace(stream.ConversationID) != ""
	status := stream.Status
	if status == StreamStatusCompleted || status == StreamStatusCanceled || status == StreamStatusFailed {
		broker.stopTerminalCleanupTimerLocked(stream)
	}
	stream.mu.Unlock()
	if subscriberCount > 0 {
		return false
	}
	if status == StreamStatusCompleted || status == StreamStatusCanceled || status == StreamStatusFailed {
		delete(broker.streams, normalizedRequestID)
		return true
	}
	if isActive || hasBacklog || hasConversation {
		return false
	}
	delete(broker.streams, normalizedRequestID)
	return true
}

// Publish 把一个事件写入 backlog，并唤醒当前所有订阅者读取 backlog。
func (broker *StreamBroker) Publish(requestID string, event StreamEvent) error {
	return broker.publishForGeneration(requestID, 0, false, event)
}

// publishForGeneration 在写入 backlog 的同一 stream.mu 临界区内校验代次，
// 防止已通过 actor 校验的旧代命令在换代后把事件发布进新轮。
func (broker *StreamBroker) publishForGeneration(requestID string, generation uint64, bound bool, event StreamEvent) error {
	stream, ok := broker.Get(requestID)
	if !ok || stream == nil {
		return fmt.Errorf("request is not active: %s", strings.TrimSpace(requestID))
	}
	stream.mu.Lock()
	if bound && stream.Generation != generation {
		stream.mu.Unlock()
		return nil
	}
	if !event.End && isTerminalStreamStatus(stream.Status) {
		stream.mu.Unlock()
		return nil
	}
	stream.Backlog = append(stream.Backlog, event)
	stream.UpdatedAt = time.Now().UTC()
	subscribers := make([]*StreamSubscriber, 0, len(stream.Subscribers))
	for _, subscriber := range stream.Subscribers {
		subscribers = append(subscribers, subscriber)
	}
	stream.mu.Unlock()

	for _, subscriber := range subscribers {
		if subscriber == nil {
			continue
		}
		select {
		case subscriber.Signal <- struct{}{}:
		default:
		}
	}
	return nil
}

// ReadFromCursor 返回从 cursor 开始尚未消费的 backlog 事件副本。
func (broker *StreamBroker) ReadFromCursor(requestID string, cursor int) ([]StreamEvent, error) {
	stream, ok := broker.Get(requestID)
	if !ok || stream == nil {
		return nil, fmt.Errorf("request is not active: %s", strings.TrimSpace(requestID))
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= len(stream.Backlog) {
		return nil, nil
	}
	return append([]StreamEvent(nil), stream.Backlog[cursor:]...), nil
}

// Complete 把活动流标记为成功完成，并发布一个成功 endstream 事件。
func (broker *StreamBroker) Complete(requestID string, terminalCode string, terminalMessage string) error {
	stream, ok := broker.Get(requestID)
	if !ok || stream == nil {
		return fmt.Errorf("request is not active: %s", strings.TrimSpace(requestID))
	}
	stream.mu.Lock()
	if stream.Status == StreamStatusCanceled || stream.Status == StreamStatusFailed || stream.Status == StreamStatusCompleted {
		stream.mu.Unlock()
		return nil
	}
	broker.stopTerminalCleanupTimerLocked(stream)
	stream.Status = StreamStatusCompleted
	clearStreamContinuationTransientLocked(stream)
	subscriberCount := len(stream.Subscribers)
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	if err := broker.Publish(requestID, StreamEvent{
		End:                  true,
		TerminalErrorCode:    strings.TrimSpace(terminalCode),
		TerminalErrorMessage: strings.TrimSpace(terminalMessage),
	}); err != nil {
		return err
	}
	if subscriberCount == 0 {
		broker.scheduleTerminalCleanup(requestID)
	}
	return nil
}

// Fail 把活动流标记为失败，并发布一个失败 endstream 事件。
func (broker *StreamBroker) Fail(requestID string, terminalCode string, terminalMessage string) error {
	return broker.FailEvent(requestID, StreamEvent{
		End:                  true,
		TerminalErrorCode:    strings.TrimSpace(terminalCode),
		TerminalErrorMessage: strings.TrimSpace(terminalMessage),
	})
}

// FailEvent 发布带 typed terminal 元数据的失败 endstream，不改公共 proto。
func (broker *StreamBroker) FailEvent(requestID string, event StreamEvent) error {
	stream, ok := broker.Get(requestID)
	if !ok || stream == nil {
		return fmt.Errorf("request is not active: %s", strings.TrimSpace(requestID))
	}
	stream.mu.Lock()
	if stream.Status == StreamStatusCanceled || stream.Status == StreamStatusFailed || stream.Status == StreamStatusCompleted {
		stream.mu.Unlock()
		return nil
	}
	broker.stopTerminalCleanupTimerLocked(stream)
	stream.Status = StreamStatusFailed
	clearStreamContinuationTransientLocked(stream)
	subscriberCount := len(stream.Subscribers)
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	event.End = true
	event.TerminalErrorCode = strings.TrimSpace(event.TerminalErrorCode)
	event.TerminalErrorMessage = strings.TrimSpace(event.TerminalErrorMessage)
	event.TerminalHTTPStatus = strings.TrimSpace(event.TerminalHTTPStatus)
	event.TerminalErrorCategory = strings.TrimSpace(event.TerminalErrorCategory)
	event.TerminalModelCallID = strings.TrimSpace(event.TerminalModelCallID)
	event.TerminalRequestID = strings.TrimSpace(event.TerminalRequestID)
	if err := broker.Publish(requestID, event); err != nil {
		return err
	}
	if subscriberCount == 0 {
		broker.scheduleTerminalCleanup(requestID)
	}
	return nil
}

// Cancel 主动取消活动流，并发布 canceled endstream。
func (broker *StreamBroker) Cancel(requestID string, terminalMessage string) error {
	return broker.cancelForGeneration(requestID, 0, false, terminalMessage)
}

// cancelForGeneration 在同一个 stream.mu 临界区内完成代次校验与取消写入，
// 锁外仅执行 provider 取消回调与发布，避免旧代取消误伤新轮或造成回调死锁。
func (broker *StreamBroker) cancelForGeneration(requestID string, generation uint64, bound bool, terminalMessage string) error {
	stream, ok := broker.Get(requestID)
	if !ok || stream == nil {
		return fmt.Errorf("request is not active: %s", strings.TrimSpace(requestID))
	}
	stream.mu.Lock()
	if bound && stream.Generation != generation {
		stream.mu.Unlock()
		return nil
	}
	if stream.Status == StreamStatusCanceled || stream.Status == StreamStatusFailed || stream.Status == StreamStatusCompleted {
		stream.mu.Unlock()
		return nil
	}
	broker.stopTerminalCleanupTimerLocked(stream)
	providerCancel := stream.ProviderCancel
	stream.ProviderCancel = nil
	stream.ProviderActive = false
	stream.Status = StreamStatusCanceled
	clearStreamContinuationTransientLocked(stream)
	subscriberCount := len(stream.Subscribers)
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	if providerCancel != nil {
		providerCancel()
	}
	if err := broker.publishForGeneration(requestID, generation, bound, StreamEvent{
		End:                  true,
		TerminalErrorCode:    "canceled",
		TerminalErrorMessage: firstNonEmpty(strings.TrimSpace(terminalMessage), "[canceled] User aborted request"),
	}); err != nil {
		return err
	}
	if subscriberCount == 0 {
		broker.scheduleTerminalCleanup(requestID)
	}
	return nil
}

// ActiveProviderCount 返回仍持有在途 provider 取消句柄的活动流数量。
func (broker *StreamBroker) ActiveProviderCount() int {
	return len(broker.activeProviderRequestIDs())
}

// WaitForIdle 等到没有在途 provider，或 ctx 结束。
func (broker *StreamBroker) WaitForIdle(ctx context.Context) {
	if broker == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if broker.ActiveProviderCount() == 0 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// CancelActiveProviders 按 shutdown cause 取消剩余在途 provider，返回实际触发取消的数量。
func (broker *StreamBroker) CancelActiveProviders(message string) int {
	ids := broker.activeProviderRequestIDs()
	if len(ids) == 0 {
		return 0
	}
	canceled := 0
	for _, requestID := range ids {
		if err := broker.Cancel(requestID, message); err == nil {
			canceled++
		}
	}
	return canceled
}

func (broker *StreamBroker) activeProviderRequestIDs() []string {
	if broker == nil {
		return nil
	}
	broker.mu.RLock()
	defer broker.mu.RUnlock()
	ids := make([]string, 0, len(broker.streams))
	for requestID, stream := range broker.streams {
		if stream == nil {
			continue
		}
		stream.mu.Lock()
		active := stream.ProviderActive || stream.ProviderCancel != nil
		terminal := isTerminalStreamStatus(stream.Status)
		stream.mu.Unlock()
		if active && !terminal {
			ids = append(ids, requestID)
		}
	}
	return ids
}

// firstNonEmpty 返回第一个非空白字符串。
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
