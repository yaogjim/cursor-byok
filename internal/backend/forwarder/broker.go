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
	stream, _, err := broker.openStreamWithSource(requestID, conversationID, turnSeq, modelID, modelName, mode, latestUserText)
	return stream, err
}

// openStreamWithSource 与 OpenStream 语义一致，并在创建/刷新对象的同一临界区返回固定来源。
func (broker *StreamBroker) openStreamWithSource(requestID string, conversationID string, turnSeq int64, modelID string, modelName string, mode agentv1.AgentMode, latestUserText string) (*ActiveStream, streamSource, error) {
	normalizedRequestID := strings.TrimSpace(requestID)
	if normalizedRequestID == "" {
		return nil, streamSource{}, nil
	}
	normalizedMode, err := validateSupportedActiveMode(mode)
	if err != nil {
		return nil, streamSource{}, err
	}
	for {
		broker.mu.Lock()
		if existing, ok := broker.streams[normalizedRequestID]; ok && existing != nil {
			if !existing.mu.TryLock() {
				broker.mu.Unlock()
				// 释放 broker 锁后等待该对象当前临界区结束，再从注册表重新查询。
				existing.mu.Lock()
				existing.mu.Unlock()
				continue
			}
			if existing.Detached {
				existing.mu.Unlock()
				broker.mu.Unlock()
				return nil, streamSource{}, errStreamSourceSuperseded
			}
			// 每次重新选中并刷新已有流都推进绑定边界：恢复路径在锁外做只读磁盘校验期间，
			// 任何新的 OpenStream 绑定（即使没有递增 generation）都会使旧恢复边界失效。
			existing.bindingRevision++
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
			if existing.PendingSwitchModeCommits == nil {
				existing.PendingSwitchModeCommits = make(map[string]pendingSwitchModeCommit)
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
			if existing.RecentCompletedExecs == nil {
				existing.RecentCompletedExecs = make(map[uint32]time.Time)
			}
			if existing.RecentCompletedExecIdentities == nil {
				existing.RecentCompletedExecIdentities = make(map[uint32]completedExecIdentity)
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
			source := boundStreamSource(existing.Generation)
			existing.mu.Unlock()
			broker.mu.Unlock()
			if oldCancel != nil {
				oldCancel()
			}
			return existing, source, nil
		}
		stream := broker.newStreamLocked(normalizedRequestID, conversationID, turnSeq, modelID, modelName, normalizedMode, latestUserText)
		broker.streams[normalizedRequestID] = stream
		source := boundStreamSource(stream.Generation)
		broker.mu.Unlock()
		return stream, source, nil
	}
}

// newStreamLocked 在持有 broker.mu 时创建并初始化新的活动流对象。
func (broker *StreamBroker) newStreamLocked(normalizedRequestID string, conversationID string, turnSeq int64, modelID string, modelName string, normalizedMode agentv1.AgentMode, latestUserText string) *ActiveStream {
	now := time.Now().UTC()
	return &ActiveStream{
		RequestID:                     normalizedRequestID,
		Generation:                    broker.allocateGenerationLocked(),
		bindingRevision:               1,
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
		PendingSwitchModeCommits:      make(map[string]pendingSwitchModeCommit),
		PartialToolCallIDs:            make(map[string]struct{}),
		PatchEditQueues:               make(map[string][]queuedPatchEditOperation),
		MCPToolServers:                make(map[string]string),
		RecentCompletedExecs:          make(map[uint32]time.Time),
		RecentCompletedExecIdentities: make(map[uint32]completedExecIdentity),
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
}

// selectExistingStreamForRecovery 以只读方式捕获当前已注册流对象、固定来源与绑定边界，
// 不刷新字段、不换代、不取消 provider；当前没有注册对象时返回 nil（由调用方在校验后条件创建）。
func (broker *StreamBroker) selectExistingStreamForRecovery(requestID string) (*ActiveStream, streamSource, uint64, error) {
	normalizedRequestID := strings.TrimSpace(requestID)
	if normalizedRequestID == "" {
		return nil, streamSource{}, 0, fmt.Errorf("request_id is required")
	}
	if broker == nil {
		return nil, streamSource{}, 0, fmt.Errorf("stream broker is nil")
	}
	for {
		stream, ok := broker.Get(normalizedRequestID)
		if !ok || stream == nil {
			return nil, streamSource{}, 0, nil
		}
		stream.mu.Lock()
		if stream.Detached {
			stream.mu.Unlock()
			continue
		}
		source := boundStreamSource(stream.Generation)
		revision := stream.bindingRevision
		stream.mu.Unlock()
		return stream, source, revision, nil
	}
}

// openRecoveryStreamIfAbsent 只在 request_id 仍没有注册流时创建新对象并返回固定来源与边界；
// 若校验期间已有新轮/替代流出现，则拒绝绑定，绝不刷新或重置已出现的流。
func (broker *StreamBroker) openRecoveryStreamIfAbsent(requestID string, conversationID string, modelID string, modelName string, mode agentv1.AgentMode, latestUserText string) (*ActiveStream, streamSource, uint64, error) {
	normalizedRequestID := strings.TrimSpace(requestID)
	if normalizedRequestID == "" {
		return nil, streamSource{}, 0, fmt.Errorf("request_id is required")
	}
	if broker == nil {
		return nil, streamSource{}, 0, fmt.Errorf("stream broker is nil")
	}
	normalizedMode, err := validateSupportedActiveMode(mode)
	if err != nil {
		return nil, streamSource{}, 0, err
	}
	broker.mu.Lock()
	if existing, ok := broker.streams[normalizedRequestID]; ok && existing != nil {
		broker.mu.Unlock()
		return nil, streamSource{}, 0, errStreamSourceSuperseded
	}
	stream := broker.newStreamLocked(normalizedRequestID, conversationID, 0, modelID, modelName, normalizedMode, latestUserText)
	broker.streams[normalizedRequestID] = stream
	source := boundStreamSource(stream.Generation)
	revision := stream.bindingRevision
	broker.mu.Unlock()
	return stream, source, revision, nil
}

// prepareRecoveryActivationAtSource 在恢复只读校验通过后、刷新流之前复核固定目标/来源/绑定边界：
// 非终态沿用同一代次；终态流按既有恢复语义在锁内开始新代次并推进绑定边界，调用方需在锁外执行返回的取消函数。
// 校验期间被换代、重新绑定、替换或退役时返回 superseded，不触碰任何新流。
func (broker *StreamBroker) prepareRecoveryActivationAtSource(expected *ActiveStream, source streamSource, revision uint64) (streamSource, uint64, func(), error) {
	if broker == nil || expected == nil || !source.bound {
		return streamSource{}, 0, nil, errStreamSourceSuperseded
	}
	normalizedRequestID := strings.TrimSpace(expected.RequestID)
	if normalizedRequestID == "" {
		return streamSource{}, 0, nil, errStreamSourceSuperseded
	}
	for {
		broker.mu.Lock()
		current, ok := broker.streams[normalizedRequestID]
		if !ok || current != expected || expected.Detached {
			broker.mu.Unlock()
			return streamSource{}, 0, nil, errStreamSourceSuperseded
		}
		if !expected.mu.TryLock() {
			broker.mu.Unlock()
			expected.mu.Lock()
			expected.mu.Unlock()
			continue
		}
		if sourceRejectsLocked(expected, source) || expected.Detached || expected.bindingRevision != revision {
			expected.mu.Unlock()
			broker.mu.Unlock()
			return streamSource{}, 0, nil, errStreamSourceSuperseded
		}
		if !isTerminalStreamStatus(expected.Status) {
			newSource := boundStreamSource(expected.Generation)
			newRevision := expected.bindingRevision
			expected.mu.Unlock()
			broker.mu.Unlock()
			return newSource, newRevision, nil, nil
		}
		oldGeneration := expected.Generation
		oldCancel := broker.resetStreamForNewGenerationLocked(expected)
		expected.bindingRevision++
		if expected.ActorCommandActive && expected.ActorCommandGeneration == oldGeneration {
			expected.ActorCommandGeneration = expected.Generation
		}
		newSource := boundStreamSource(expected.Generation)
		newRevision := expected.bindingRevision
		expected.mu.Unlock()
		broker.mu.Unlock()
		return newSource, newRevision, oldCancel, nil
	}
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
	// 已固定的 SwitchMode 提交批次不得跨代继承：旧代清理/重试已由 pending 生命周期取代。
	stream.PendingSwitchModeCommits = make(map[string]pendingSwitchModeCommit)
	stream.FinalizedModelCallIDs = make(map[string]struct{})
	stream.RecentCompletedExecs = make(map[uint32]time.Time)
	stream.RecentCompletedExecIdentities = make(map[uint32]completedExecIdentity)
	stream.PendingCompaction = nil
	stream.CompactionStartFailureClaimed = false
	stream.ProviderStreamStats = ProviderStreamStats{}
	// 取消来源按代次隔离：旧代已提交的取消不得被新代继承。
	stream.Cancellation = nil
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
	// 每个退役工具只留一条记录，exec_id 与数字编号两个索引共同指向它。
	stream.RetiredPendingExecTombstones.add(retiredPendingRecord{
		Generation: stream.PendingExecGenerations[key],
		ID:         execID,
		Number:     pending.MessageID,
	})
}

func rememberRetiredPendingInteractionLocked(stream *ActiveStream, key string, pending runtimecore.PendingInteraction) {
	if stream == nil {
		return
	}
	interactionID := strings.TrimSpace(pending.InteractionID)
	if interactionID == "" {
		interactionID = strings.TrimSpace(key)
	}
	stream.RetiredPendingInteractionTombstones.add(retiredPendingRecord{
		Generation: stream.PendingInteractionGenerations[key],
		ID:         interactionID,
		Number:     interactionNumber(interactionID),
	})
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
	_, subscriberID, signal, err := broker.subscribeWithStream(requestID)
	return subscriberID, signal, err
}

// subscribeWithStream 与 Subscribe 语义一致，同时返回订阅所属的流对象供清理路径固定目标。
func (broker *StreamBroker) subscribeWithStream(requestID string) (*ActiveStream, string, <-chan struct{}, error) {
	normalizedRequestID := strings.TrimSpace(requestID)
	if normalizedRequestID == "" {
		return nil, "", nil, fmt.Errorf("request_id is required")
	}
	for {
		stream, ok := broker.Get(normalizedRequestID)
		if !ok || stream == nil {
			// RunSSE 可能先于 BidiAppend 到达。此时先创建一个占位活动流，
			// 等待后续上行把真实 conversation/model/mode 信息补齐。
			var err error
			stream, err = broker.OpenStream(normalizedRequestID, "", 0, "", "", agentv1.AgentMode_AGENT_MODE_AGENT, "")
			if err != nil {
				return nil, "", nil, err
			}
		}
		notifySubscribeAfterLookup(stream)
		stream.mu.Lock()
		if stream.Detached {
			stream.mu.Unlock()
			// 取到目标指针后对象已退役/被替换：重新从注册表解析当前对象，绝不挂到退役对象。
			continue
		}
		subscriberID := fmt.Sprintf("sub-%d", broker.nextID.Add(1))
		subscriber := &StreamSubscriber{Signal: make(chan struct{}, subscriberSignalBufferSize)}
		broker.stopTerminalCleanupTimerLocked(stream)
		stream.Subscribers[subscriberID] = subscriber
		stream.UpdatedAt = time.Now().UTC()
		stream.mu.Unlock()
		return stream, subscriberID, subscriber.Signal, nil
	}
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
	remaining, active := broker.unsubscribeFromStream(stream, subscriberID)
	if !active {
		return 0
	}
	return remaining
}

// unsubscribeFromStream 只在 expected 仍是注册对象且未 Detached 时移除订阅者。
// 返回剩余订阅者数量与流是否仍有效；退役/被替换对象返回 (0, false)，不触碰替代对象。
func (broker *StreamBroker) unsubscribeFromStream(expected *ActiveStream, subscriberID string) (int, bool) {
	if broker == nil || expected == nil {
		return 0, false
	}
	if !broker.expectedRegistered(expected) {
		return 0, false
	}
	normalizedSubscriberID := strings.TrimSpace(subscriberID)
	expected.mu.Lock()
	defer expected.mu.Unlock()
	if expected.Detached {
		return 0, false
	}
	if _, ok := expected.Subscribers[normalizedSubscriberID]; ok {
		delete(expected.Subscribers, normalizedSubscriberID)
	}
	return len(expected.Subscribers), true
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

// scheduleTerminalCleanupLocked 在持有 stream.mu 时安排延迟清理。
// 定时器必须捕获 expected 对象、固定来源与 cleanup sequence，不能按 request_id 回查新对象。
func (broker *StreamBroker) scheduleTerminalCleanupLocked(stream *ActiveStream, source streamSource) bool {
	if stream == nil || stream.Detached || !source.bound {
		return false
	}
	if len(stream.Subscribers) > 0 || !isTerminalStreamStatus(stream.Status) {
		broker.stopTerminalCleanupTimerLocked(stream)
		return false
	}
	sequence := stream.TerminalCleanupSeq.Add(1)
	if stream.TerminalCleanupTimer != nil {
		stream.TerminalCleanupTimer.Stop()
	}
	expected := stream
	stream.TerminalCleanupTimer = time.AfterFunc(terminalStreamRetentionPeriod, func() {
		broker.runScheduledTerminalCleanupAtSource(expected, source, sequence)
	})
	stream.UpdatedAt = time.Now().UTC()
	return true
}

// scheduleTerminalCleanupAtSource 在指定对象与来源上安排延迟清理；对象已被替换时返回 false。
func (broker *StreamBroker) scheduleTerminalCleanupAtSource(expected *ActiveStream, source streamSource) bool {
	if expected == nil || !source.bound || !broker.expectedRegistered(expected) {
		return false
	}
	expected.mu.Lock()
	defer expected.mu.Unlock()
	if sourceRejectsLocked(expected, source) || expected.Detached {
		return false
	}
	return broker.scheduleTerminalCleanupLocked(expected, source)
}

// runScheduledTerminalCleanupAtSource 处理延迟清理回调：先确认注册表仍指向 expected，
// 再按 broker→stream 的 TryLock 协议复核 Detached/来源/sequence 后删除，不操作替换对象。
func (broker *StreamBroker) runScheduledTerminalCleanupAtSource(expected *ActiveStream, source streamSource, sequence uint64) {
	if broker == nil || expected == nil || !source.bound {
		return
	}
	normalizedRequestID := strings.TrimSpace(expected.RequestID)
	if normalizedRequestID == "" {
		return
	}
	for {
		broker.mu.Lock()
		current, ok := broker.streams[normalizedRequestID]
		if !ok || current != expected {
			broker.mu.Unlock()
			return
		}
		if !expected.mu.TryLock() {
			broker.mu.Unlock()
			expected.mu.Lock()
			expected.mu.Unlock()
			continue
		}
		if expected.Detached || sourceRejectsLocked(expected, source) || expected.TerminalCleanupSeq.Load() != sequence {
			expected.mu.Unlock()
			broker.mu.Unlock()
			return
		}
		expected.TerminalCleanupTimer = nil
		if len(expected.Subscribers) > 0 || !isTerminalStreamStatus(expected.Status) {
			expected.mu.Unlock()
			broker.mu.Unlock()
			return
		}
		broker.detachAndDeleteLocked(expected)
		expected.mu.Unlock()
		broker.mu.Unlock()
		return
	}
}

// detachAndDeleteLocked 要求同时持有 broker.mu 与 stream.mu：先置不可逆 Detached 再移除注册项。
func (broker *StreamBroker) detachAndDeleteLocked(stream *ActiveStream) {
	if broker == nil || stream == nil {
		return
	}
	normalizedRequestID := strings.TrimSpace(stream.RequestID)
	if normalizedRequestID == "" || broker.streams[normalizedRequestID] != stream {
		return
	}
	stream.Detached = true
	delete(broker.streams, normalizedRequestID)
}

// removeIfIdleLocked 要求同时持有 broker.mu 与 stream.mu，供两个删除分支共用。
func (broker *StreamBroker) removeIfIdleLocked(stream *ActiveStream) bool {
	if stream == nil || stream.Detached {
		return false
	}
	subscriberCount := len(stream.Subscribers)
	isActive := stream.ProviderActive
	hasBacklog := len(stream.Backlog) > 0
	hasConversation := strings.TrimSpace(stream.ConversationID) != ""
	terminal := isTerminalStreamStatus(stream.Status)
	if terminal {
		broker.stopTerminalCleanupTimerLocked(stream)
	}
	if subscriberCount > 0 {
		return false
	}
	if !terminal && (isActive || hasBacklog || hasConversation) {
		return false
	}
	broker.detachAndDeleteLocked(stream)
	return true
}

// RemoveIfIdle 在没有订阅者时移除终态流，或移除仍为空壳的占位流。
func (broker *StreamBroker) RemoveIfIdle(requestID string) bool {
	normalizedRequestID := strings.TrimSpace(requestID)
	if normalizedRequestID == "" {
		return false
	}
	for {
		broker.mu.Lock()
		stream, ok := broker.streams[normalizedRequestID]
		if !ok || stream == nil || stream.Detached {
			broker.mu.Unlock()
			return false
		}
		if !stream.mu.TryLock() {
			broker.mu.Unlock()
			stream.mu.Lock()
			stream.mu.Unlock()
			continue
		}
		removed := broker.removeIfIdleLocked(stream)
		stream.mu.Unlock()
		broker.mu.Unlock()
		return removed
	}
}

// removeIfIdleForStream 只在注册表仍指向 expected 且两锁内复核未 Detached 时移除该流；
// 旧连接清理传入订阅时捕获的对象，不能按 request_id 删除替代对象。
func (broker *StreamBroker) removeIfIdleForStream(expected *ActiveStream) bool {
	if broker == nil || expected == nil {
		return false
	}
	normalizedRequestID := strings.TrimSpace(expected.RequestID)
	if normalizedRequestID == "" {
		return false
	}
	for {
		broker.mu.Lock()
		current, ok := broker.streams[normalizedRequestID]
		if !ok || current != expected || current == nil {
			broker.mu.Unlock()
			return false
		}
		if !expected.mu.TryLock() {
			broker.mu.Unlock()
			expected.mu.Lock()
			expected.mu.Unlock()
			continue
		}
		if expected.Detached {
			expected.mu.Unlock()
			broker.mu.Unlock()
			return false
		}
		removed := broker.removeIfIdleLocked(expected)
		expected.mu.Unlock()
		broker.mu.Unlock()
		return removed
	}
}

// Publish 把一个事件写入 backlog，并唤醒当前所有订阅者读取 backlog。
func (broker *StreamBroker) Publish(requestID string, event StreamEvent) error {
	return broker.publishForGeneration(requestID, 0, false, event)
}

// publishForGeneration 在写入 backlog 的同一 stream.mu 临界区内校验代次，
// 防止已通过 actor 校验的旧代命令在换代后把事件发布进新轮。
// 显式绑定代次（bound）的调用在已换代时静默丢弃；未绑定时按当前 actor 命令来源校验，
// 已换代则丢弃并返回 errStreamSourceSuperseded，让调用链中止后续步骤。
func (broker *StreamBroker) publishForGeneration(requestID string, generation uint64, bound bool, event StreamEvent) error {
	stream, ok := broker.Get(requestID)
	if !ok || stream == nil {
		return fmt.Errorf("request is not active: %s", strings.TrimSpace(requestID))
	}
	stream.mu.Lock()
	if generationRejectsLocked(stream, generation, bound) {
		stream.mu.Unlock()
		if bound {
			return nil
		}
		return errStreamSourceSuperseded
	}
	if !event.End && isTerminalStreamStatus(stream.Status) {
		stream.mu.Unlock()
		return nil
	}
	subscribers := broker.enqueueEventLocked(stream, event)
	stream.mu.Unlock()
	notifySubscribers(subscribers)
	return nil
}

// enqueueEventLocked 在持有 stream.mu 时把事件写入 backlog，并返回需要在锁外通知的订阅者副本。
func (broker *StreamBroker) enqueueEventLocked(stream *ActiveStream, event StreamEvent) []*StreamSubscriber {
	stream.Backlog = append(stream.Backlog, event)
	stream.UpdatedAt = time.Now().UTC()
	subscribers := make([]*StreamSubscriber, 0, len(stream.Subscribers))
	for _, subscriber := range stream.Subscribers {
		subscribers = append(subscribers, subscriber)
	}
	return subscribers
}

func notifySubscribers(subscribers []*StreamSubscriber) {
	for _, subscriber := range subscribers {
		if subscriber == nil {
			continue
		}
		select {
		case subscriber.Signal <- struct{}{}:
		default:
		}
	}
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
// 状态变更与唯一的结束事件入队在同一个临界区内完成；当前 actor 命令已被换代取代时
// 不修改新一轮状态并返回 errStreamSourceSuperseded。
func (broker *StreamBroker) Complete(requestID string, terminalCode string, terminalMessage string) error {
	stream, ok := broker.Get(requestID)
	if !ok || stream == nil {
		return fmt.Errorf("request is not active: %s", strings.TrimSpace(requestID))
	}
	stream.mu.Lock()
	if stream.commandSupersededLocked() {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	if isTerminalStreamStatus(stream.Status) {
		stream.mu.Unlock()
		return nil
	}
	broker.stopTerminalCleanupTimerLocked(stream)
	stream.Status = StreamStatusCompleted
	clearStreamContinuationTransientLocked(stream)
	subscribers := broker.enqueueEventLocked(stream, StreamEvent{
		End:                  true,
		TerminalErrorCode:    strings.TrimSpace(terminalCode),
		TerminalErrorMessage: strings.TrimSpace(terminalMessage),
	})
	broker.scheduleTerminalCleanupLocked(stream, boundStreamSource(stream.Generation))
	stream.mu.Unlock()
	notifySubscribers(subscribers)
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
// 与 Complete 相同：状态变更与结束事件入队在同一个临界区内完成，已换代的旧命令不得终止新一轮。
func (broker *StreamBroker) FailEvent(requestID string, event StreamEvent) error {
	stream, ok := broker.Get(requestID)
	if !ok || stream == nil {
		return fmt.Errorf("request is not active: %s", strings.TrimSpace(requestID))
	}
	event = normalizeFailureEvent(event)
	stream.mu.Lock()
	if stream.commandSupersededLocked() {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	if isTerminalStreamStatus(stream.Status) {
		stream.mu.Unlock()
		return nil
	}
	broker.stopTerminalCleanupTimerLocked(stream)
	stream.Status = StreamStatusFailed
	clearStreamContinuationTransientLocked(stream)
	subscribers := broker.enqueueEventLocked(stream, event)
	broker.scheduleTerminalCleanupLocked(stream, boundStreamSource(stream.Generation))
	stream.mu.Unlock()
	notifySubscribers(subscribers)
	return nil
}

func normalizeFailureEvent(event StreamEvent) StreamEvent {
	event.End = true
	event.TerminalErrorCode = strings.TrimSpace(event.TerminalErrorCode)
	event.TerminalErrorMessage = strings.TrimSpace(event.TerminalErrorMessage)
	event.TerminalHTTPStatus = strings.TrimSpace(event.TerminalHTTPStatus)
	event.TerminalErrorCategory = strings.TrimSpace(event.TerminalErrorCategory)
	event.TerminalModelCallID = strings.TrimSpace(event.TerminalModelCallID)
	event.TerminalRequestID = strings.TrimSpace(event.TerminalRequestID)
	return event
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
	// request-only Cancel 只按 request_id 定位当前注册对象；无绑定来源（shutdown 等外部即时入口）
	// 不受残留 actor 命令代次影响，只有已 Detached 的退役对象会被拒绝。
	if stream.Detached || (bound && stream.Generation != generation) {
		stream.mu.Unlock()
		if bound {
			return nil
		}
		return errStreamSourceSuperseded
	}
	if isTerminalStreamStatus(stream.Status) {
		stream.mu.Unlock()
		return nil
	}
	broker.stopTerminalCleanupTimerLocked(stream)
	providerCancel := stream.ProviderCancel
	stream.ProviderCancel = nil
	stream.ProviderActive = false
	stream.Status = StreamStatusCanceled
	clearStreamContinuationTransientLocked(stream)
	// 状态变更与唯一的取消结束事件在同一个临界区内入队，不留“已取消但缺少结束事件”的窗口。
	subscribers := broker.enqueueEventLocked(stream, StreamEvent{
		End:                  true,
		TerminalErrorCode:    "canceled",
		TerminalErrorMessage: firstNonEmpty(strings.TrimSpace(terminalMessage), "[canceled] User aborted request"),
	})
	broker.scheduleTerminalCleanupLocked(stream, boundStreamSource(stream.Generation))
	stream.mu.Unlock()
	if providerCancel != nil {
		providerCancel()
	}
	notifySubscribers(subscribers)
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

// expectedRegistered 在短 broker 读锁内确认 expected 仍是其 request_id 对应的注册对象。
// 生产流对象的 RequestID 在 OpenStream 创建时固定，注册键与 RequestID 始终一致；
// 键与对象不对应时按 superseded 拒绝，不遍历注册表兜底。
func (broker *StreamBroker) expectedRegistered(expected *ActiveStream) bool {
	if broker == nil || expected == nil {
		return false
	}
	normalizedRequestID := strings.TrimSpace(expected.RequestID)
	if normalizedRequestID == "" {
		return false
	}
	broker.mu.RLock()
	defer broker.mu.RUnlock()
	current, ok := broker.streams[normalizedRequestID]
	return ok && current == expected
}

// lockExpectedAtSource 按 broker 短查询→释放 broker 锁→expected.mu 的顺序取锁，
// 并在流锁内复核固定来源与不可逆 Detached。调用方负责 unlock。
func (broker *StreamBroker) lockExpectedAtSource(expected *ActiveStream, source streamSource) error {
	if expected == nil || !source.bound {
		return errStreamSourceSuperseded
	}
	if !broker.expectedRegistered(expected) {
		return errStreamSourceSuperseded
	}
	expected.mu.Lock()
	if sourceRejectsLocked(expected, source) || expected.Detached {
		expected.mu.Unlock()
		return errStreamSourceSuperseded
	}
	return nil
}

// publishAtSource 仅在 expected 仍是注册对象、代次匹配且未 Detached 时写入事件。
func (broker *StreamBroker) publishAtSource(expected *ActiveStream, source streamSource, event StreamEvent) error {
	if err := broker.lockExpectedAtSource(expected, source); err != nil {
		return err
	}
	if isTerminalStreamStatus(expected.Status) {
		expected.mu.Unlock()
		return nil
	}
	if event.End {
		expected.mu.Unlock()
		return fmt.Errorf("terminal event must be published via terminal source primitive")
	}
	subscribers := broker.enqueueEventLocked(expected, event)
	expected.mu.Unlock()
	notifySubscribers(subscribers)
	return nil
}

// completeAtSource 在 expected 的同一临界区校验来源后完成流并发布唯一 end。
func (broker *StreamBroker) completeAtSource(expected *ActiveStream, source streamSource, terminalCode string, terminalMessage string) error {
	if err := broker.lockExpectedAtSource(expected, source); err != nil {
		return err
	}
	if isTerminalStreamStatus(expected.Status) {
		expected.mu.Unlock()
		return nil
	}
	broker.stopTerminalCleanupTimerLocked(expected)
	expected.Status = StreamStatusCompleted
	clearStreamContinuationTransientLocked(expected)
	subscribers := broker.enqueueEventLocked(expected, StreamEvent{
		End:                  true,
		TerminalErrorCode:    strings.TrimSpace(terminalCode),
		TerminalErrorMessage: strings.TrimSpace(terminalMessage),
	})
	broker.scheduleTerminalCleanupLocked(expected, source)
	expected.mu.Unlock()
	notifySubscribers(subscribers)
	return nil
}

// failAtSource 在 expected 的同一临界区校验来源后写入失败终态与结束事件。
func (broker *StreamBroker) failAtSource(expected *ActiveStream, source streamSource, event StreamEvent) error {
	if err := broker.lockExpectedAtSource(expected, source); err != nil {
		return err
	}
	if isTerminalStreamStatus(expected.Status) {
		expected.mu.Unlock()
		return nil
	}
	event = normalizeFailureEvent(event)
	broker.stopTerminalCleanupTimerLocked(expected)
	expected.Status = StreamStatusFailed
	clearStreamContinuationTransientLocked(expected)
	subscribers := broker.enqueueEventLocked(expected, event)
	broker.scheduleTerminalCleanupLocked(expected, source)
	expected.mu.Unlock()
	notifySubscribers(subscribers)
	return nil
}

// cancelAtSource 在 expected 的同一临界区校验来源后取消流，锁外执行 provider 取消回调。
func (broker *StreamBroker) cancelAtSource(expected *ActiveStream, source streamSource, terminalMessage string) error {
	if err := broker.lockExpectedAtSource(expected, source); err != nil {
		return err
	}
	if isTerminalStreamStatus(expected.Status) {
		expected.mu.Unlock()
		return nil
	}
	broker.stopTerminalCleanupTimerLocked(expected)
	providerCancel := expected.ProviderCancel
	expected.ProviderCancel = nil
	expected.ProviderActive = false
	expected.Status = StreamStatusCanceled
	clearStreamContinuationTransientLocked(expected)
	subscribers := broker.enqueueEventLocked(expected, StreamEvent{
		End:                  true,
		TerminalErrorCode:    "canceled",
		TerminalErrorMessage: firstNonEmpty(strings.TrimSpace(terminalMessage), "[canceled] User aborted request"),
	})
	broker.scheduleTerminalCleanupLocked(expected, source)
	expected.mu.Unlock()
	if providerCancel != nil {
		providerCancel()
	}
	notifySubscribers(subscribers)
	return nil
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
