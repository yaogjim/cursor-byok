package forwarder

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"cursor/gen/agentv1"
	modeladapter "cursor/internal/backend/agent/model"
	promptengine "cursor/internal/backend/agent/prompt"
	"google.golang.org/protobuf/proto"
)

type turnUsageSnapshot struct {
	Provider          string
	Model             string
	InputTokens       int64
	OutputTokens      int64
	CacheReadTokens   int64
	CacheWriteTokens  int64
	UsagePresent      bool
	CacheReadPresent  bool
	CacheWritePresent bool
}

func (snapshot turnUsageSnapshot) hasAny() bool {
	return snapshot.InputTokens > 0 ||
		snapshot.OutputTokens > 0 ||
		snapshot.CacheReadTokens > 0 ||
		snapshot.CacheWriteTokens > 0
}

func (snapshot turnUsageSnapshot) cacheUsageComplete() bool {
	return snapshot.CacheReadPresent && snapshot.CacheWritePresent
}

func (snapshot turnUsageSnapshot) promptTokensTotal() int64 {
	return nonNegativeInt64(snapshot.InputTokens) +
		nonNegativeInt64(snapshot.CacheReadTokens) +
		nonNegativeInt64(snapshot.CacheWriteTokens)
}

func (service *Service) importConversationState(item *ConversationFile, state *agentv1.ConversationStateStructure, prefetchedBlobs []*agentv1.PreFetchedBlob) ([]HistoryEntry, error) {
	return service.importConversationStateWithReport(item, state, prefetchedBlobs, nil)
}

// importConversationStateWithReport 与 importConversationState 相同，并把成功校验/解析的
// 历史附件登记到 report（nil 表示不累积诊断）。
func (service *Service) importConversationStateWithReport(item *ConversationFile, state *agentv1.ConversationStateStructure, prefetchedBlobs []*agentv1.PreFetchedBlob, report *importedAttachmentReport) ([]HistoryEntry, error) {
	return service.importConversationStateWithCheckpoint(item, state, prefetchedBlobs, report, nil)
}

// importConversationStateWithCheckpoint 与 importConversationStateWithReport 相同，并在固定位置调用 checkpoint：
// 读取预取 blob 后、root messages 解析后、model entries 构造后、每个 turn 解析前、
// 每个内容 blob 写入前、返回前。checkpoint 返回错误时立即中止，且不修改 item（失败不留下半份导入）。
// 已写入的内容寻址 blob 是可接受的孤儿（见 import_checkpoint.go）。
func (service *Service) importConversationStateWithCheckpoint(item *ConversationFile, state *agentv1.ConversationStateStructure, prefetchedBlobs []*agentv1.PreFetchedBlob, report *importedAttachmentReport, checkpoint importCheckpointFunc) ([]HistoryEntry, error) {
	if item == nil || state == nil {
		return nil, nil
	}
	prefetched, err := newImportedBlobStore(prefetchedBlobs)
	if err != nil {
		return nil, err
	}
	if err := runImportCheckpoint(checkpoint, importCheckpointPrefetchedBlobs); err != nil {
		return nil, err
	}
	blobs := importedBlobSources{prefetched: prefetched}
	if service != nil && contentBlobStoreReady(service.contentBlobs) {
		blobs.local = contentBlobResolver{store: service.contentBlobs}
	}
	rootMessages, nativeRoot, err := resolveImportedRootMessages(state.GetRootPromptMessagesJson(), blobs)
	if err != nil {
		return nil, err
	}
	if err := runImportCheckpoint(checkpoint, importCheckpointRootMessages); err != nil {
		return nil, err
	}
	nativeComplete := nativeRoot && len(rootMessages) > 0
	entries := make([]HistoryEntry, 0, 2)
	modelEntries, err := importedConversationStateModelEntries(state, blobs)
	if err != nil {
		return nil, err
	}
	if err := runImportCheckpoint(checkpoint, importCheckpointModelEntries); err != nil {
		return nil, err
	}
	entries = append(entries, modelEntries...)
	if len(entries) == 0 && !nativeComplete {
		summary, ok, err := importedConversationStateSummary(state)
		if err != nil {
			return nil, err
		}
		if ok {
			payload, err := json.Marshal(compactionSummaryEntryPayload{
				Summary: strings.TrimSpace(summary),
				Trigger: "imported_conversation_state",
			})
			if err != nil {
				return nil, fmt.Errorf("encode imported summary context: %w", err)
			}
			entries = append(entries, HistoryEntry{
				TurnSeq: 0,
				Role:    "system",
				Kind:    "compacted_summary",
				Payload: payload,
			})
		}
	}
	var summarySource runtimeStateEntryPayload
	var summaryNodes []importedContentNode
	if nativeComplete {
		summarySource, summaryNodes, err = collectImportedSummaryGraph(state, blobs)
		if err != nil {
			return nil, err
		}
	}
	runtimeState, ok, err := runtimeStatePayloadFromConversationState(state, blobs)
	if err != nil {
		return nil, err
	}
	if hasNativeSummarySource(summarySource) {
		runtimeState.NativeSummary = summarySource.NativeSummary
		runtimeState.NativeSummaryArchive = summarySource.NativeSummaryArchive
		runtimeState.NativeSummaryArchives = summarySource.NativeSummaryArchives
		ok = true
	}
	if ok {
		payload, err := json.Marshal(runtimeState)
		if err != nil {
			return nil, fmt.Errorf("encode imported runtime state context: %w", err)
		}
		entries = append(entries, HistoryEntry{
			TurnSeq: 0,
			Role:    "system",
			Kind:    "runtime_state",
			Payload: payload,
		})
	}
	importedIDs, nodes, err := collectImportedTurnGraphCheckpoint(state.GetTurns(), blobs, report, checkpoint)
	if err != nil {
		return nil, err
	}
	nodes = append(nodes, summaryNodes...)
	var store *ContentBlobStore
	if service != nil {
		store = service.contentBlobs
	}
	if err := persistImportedTurnGraphCheckpoint(store, nodes, checkpoint); err != nil {
		return nil, err
	}
	if err := runImportCheckpoint(checkpoint, importCheckpointBeforeReturn); err != nil {
		return nil, err
	}
	// 所有输入和 entry 编码成功后才更新调用者元数据，失败不留下半份导入。
	item.TokenDetailsUsedTokens = state.GetTokenDetails().GetUsedTokens()
	item.ImportedTurnIDs = importedIDs
	if minimumNextTurnSeq := int64(len(importedIDs)) + 1; item.NextTurnSeq < minimumNextTurnSeq {
		item.NextTurnSeq = minimumNextTurnSeq
	}
	return entries, nil
}

// importedConversationStateModelEntries 在规范化前逐条绑定原生 root 原文；
// 其余情况沿用既有整段解码与 newModelMessageEntry 过滤。
func importedConversationStateModelEntries(state *agentv1.ConversationStateStructure, blobs importedBlobResolver) ([]HistoryEntry, error) {
	if state == nil {
		return nil, nil
	}
	rootMessages, nativeRoot, err := resolveImportedRootMessages(state.GetRootPromptMessagesJson(), blobs)
	if err != nil {
		return nil, err
	}
	if nativeRoot && len(rootMessages) > 0 {
		entries, err := importedNativeRootEntries(rootMessages)
		if err != nil {
			return nil, fmt.Errorf("decode imported replay messages: %w", err)
		}
		return entries, nil
	}
	messages, err := importedConversationStateModelMessagesWithBlobs(state, blobs)
	if err != nil {
		return nil, err
	}
	entries := make([]HistoryEntry, 0, len(messages))
	for _, message := range messages {
		entry, ok, err := newModelMessageEntry(0, "", message)
		if err != nil {
			return nil, err
		}
		if ok {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// importedNativeRootEntries 在完整序列工具配对校验通过后，为每条原文绑定其解码视图。
// 首条保存未包装原文与 parts，其余连续条目只保留各自 Message；空原文视图不省略。
func importedNativeRootEntries(rawItems [][]byte) ([]HistoryEntry, error) {
	decodedPerRaw := make([][]promptengine.Message, len(rawItems))
	combined := make([]promptengine.Message, 0, len(rawItems))
	for index, raw := range rawItems {
		decoded, err := parseImportedNativeMessage(raw)
		if err != nil {
			return nil, err
		}
		decodedPerRaw[index] = decoded
		combined = append(combined, decoded...)
	}
	if err := validateImportedNativeToolSequence(combined); err != nil {
		return nil, err
	}
	entries := make([]HistoryEntry, 0, len(combined))
	for index, raw := range rawItems {
		filtered := filterInternalPromptContextReplay(decodedPerRaw[index])
		if len(filtered) == 0 {
			continue
		}
		parts := len(filtered)
		for messageIndex, message := range filtered {
			modelMessage := toModelMessage(message)
			payload := modelMessageEntryPayload{Message: modelMessage}
			if messageIndex == 0 {
				payload.NativeMessage = append(json.RawMessage(nil), raw...)
				payload.NativeMessageParts = parts
			}
			encoded, err := json.Marshal(payload)
			if err != nil {
				return nil, fmt.Errorf("encode imported model message context: %w", err)
			}
			entries = append(entries, HistoryEntry{
				TurnSeq: 0,
				Role:    modelMessage.Role,
				Kind:    "model_message",
				Payload: encoded,
			})
		}
	}
	return entries, nil
}

func importedConversationStateModelMessages(state *agentv1.ConversationStateStructure) ([]modeladapter.Message, error) {
	return importedConversationStateModelMessagesWithBlobs(state, emptyImportedBlobResolver{})
}

func importedConversationStateModelMessagesWithBlobs(state *agentv1.ConversationStateStructure, blobs importedBlobResolver) ([]modeladapter.Message, error) {
	if state == nil {
		return nil, nil
	}
	rootPromptMessages, nativeRoot, err := resolveImportedRootMessages(state.GetRootPromptMessagesJson(), blobs)
	if err != nil {
		return nil, err
	}
	if nativeRoot && len(rootPromptMessages) == 0 && len(state.GetTurns()) == 0 {
		return nil, fmt.Errorf("missing imported root message blobs")
	}
	if len(rootPromptMessages) > 0 {
		var decoded []promptengine.Message
		if nativeRoot {
			decoded, err = decodeImportedNativeMessages(rootPromptMessages)
		} else {
			decoded, err = promptengine.DecodeReplayMessages(rootPromptMessages)
		}
		if err != nil {
			return nil, fmt.Errorf("decode imported replay messages: %w", err)
		}
		if !nativeRoot {
			decoded = restoreImportedReplayUserMessages(decoded, state.GetTurns(), blobs)
			decoded = filterLegacyPlainWriteReplay(decoded)
		}
		decoded = filterInternalPromptContextReplay(decoded)
		messages := make([]modeladapter.Message, 0, len(decoded))
		for _, item := range decoded {
			messages = append(messages, toModelMessage(item))
		}
		return normalizeReplayMessageSequence(messages), nil
	}
	if len(state.GetSummary()) > 0 {
		return nil, nil
	}
	if len(state.GetTurns()) == 0 {
		return nil, nil
	}
	messages := make([]modeladapter.Message, 0, len(state.GetTurns())*2)
	for _, rawTurn := range state.GetTurns() {
		if len(rawTurn) == 0 {
			continue
		}
		turn, turnID, err := decodeImportedTurn(rawTurn, blobs)
		if err != nil {
			return nil, err
		}
		if turn == nil && len(turnID) > 0 {
			return nil, fmt.Errorf("missing imported turn blob %x", turnID)
		}
		turnMessages, err := importedBlobTurnMessages(turn, blobs)
		if err != nil {
			return nil, err
		}
		messages = append(messages, turnMessages...)
	}
	return normalizeReplayMessageSequence(messages), nil
}

func importedConversationStateSummary(state *agentv1.ConversationStateStructure) (string, bool, error) {
	if state == nil || len(state.GetSummary()) == 0 {
		return "", false, nil
	}
	item := &agentv1.ConversationSummary{}
	if err := proto.Unmarshal(state.GetSummary(), item); err != nil {
		return "", false, fmt.Errorf("decode imported summary: %w", err)
	}
	text := strings.TrimSpace(item.GetSummary())
	return text, text != "", nil
}

func newModelMessageEntry(turnSeq int64, requestID string, message modeladapter.Message) (HistoryEntry, bool, error) {
	message.Role = strings.TrimSpace(message.Role)
	if message.Role == "" {
		return HistoryEntry{}, false, nil
	}
	if strings.TrimSpace(message.Content) == "" &&
		len(message.ContentParts) == 0 &&
		len(message.ToolCalls) == 0 &&
		strings.TrimSpace(message.ToolCallID) == "" &&
		!hasReplayableReasoningPayload(message.ReasoningContent, message.ReasoningSignature, message.ReasoningSignatureSource) &&
		len(message.OpenAIResponsesReasoningSummary) == 0 {
		return HistoryEntry{}, false, nil
	}
	payload, err := json.Marshal(modelMessageEntryPayload{Message: message})
	if err != nil {
		return HistoryEntry{}, false, fmt.Errorf("encode imported model message context: %w", err)
	}
	return HistoryEntry{
		TurnSeq:   turnSeq,
		RequestID: strings.TrimSpace(requestID),
		Role:      message.Role,
		Kind:      "model_message",
		Payload:   payload,
	}, true, nil
}

func runtimeStatePayloadFromConversationState(state *agentv1.ConversationStateStructure, blobs importedBlobResolver) (runtimeStateEntryPayload, bool, error) {
	if state == nil {
		return runtimeStateEntryPayload{}, false, nil
	}
	payload := runtimeStateEntryPayload{
		Plans: clonePlanRegistryEntries(state.GetPlans()),
	}
	if len(state.GetPlan()) > 0 {
		plan, err := decodeImportedPlan(state.GetPlan(), blobs)
		if err != nil {
			return runtimeStateEntryPayload{}, false, err
		}
		payload.PlanText = strings.TrimSpace(plan.GetPlan())
	}
	if len(state.GetTodos()) > 0 {
		todos := make([]*agentv1.TodoItem, 0, len(state.GetTodos()))
		for _, raw := range state.GetTodos() {
			if len(raw) == 0 {
				continue
			}
			item, err := decodeImportedTodo(raw, blobs)
			if err != nil {
				return runtimeStateEntryPayload{}, false, err
			}
			todos = append(todos, cloneTodoItem(item))
		}
		payload.Todos = todos
	}
	ok := strings.TrimSpace(payload.PlanText) != "" || len(payload.Plans) > 0 || len(payload.Todos) > 0
	return payload, ok, nil
}

func (service *Service) updateConversationTokenState(stream *ActiveStream, conversationID string, usage turnUsageSnapshot, modelCallID string, finalizeAutoCompaction bool) error {
	if service == nil || !usage.hasAny() {
		return nil
	}
	now := time.Now().UTC()
	_, err := service.updateConversationMetaAndCheckpoint(stream, conversationID, func(item *ConversationFile) error {
		if item == nil {
			return nil
		}
		promptTokensTotal := usage.promptTokensTotal()
		if promptTokensTotal > 0 {
			item.TokenDetailsUsedTokens = clampInt64ToUint32(promptTokensTotal)
		}
		if item.TokenDetailsMaxTokens == 0 {
			item.TokenDetailsMaxTokens = projectedConversationMaxTokens
		}
		if finalizeAutoCompaction {
			updateConversationAutoCompactionState(item, promptTokensTotal, compactionReserveTokens(int64(item.TokenDetailsMaxTokens)), modelCallID, now)
		}
		return nil
	})
	return err
}

func activeStreamModelID(stream *ActiveStream) string {
	if stream == nil {
		return ""
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.ModelID
}

func updateConversationAutoCompactionState(conversation *ConversationFile, promptTokensTotal int64, reserveTokens int64, modelCallID string, triggeredAt time.Time) {
	if conversation == nil {
		return
	}
	if promptTokensTotal <= 0 {
		clearConversationAutoCompactionState(conversation)
		return
	}
	contextWindowTokens := int64(conversation.TokenDetailsMaxTokens)
	if contextWindowTokens <= 0 {
		contextWindowTokens = projectedConversationMaxTokens
	}
	if reserveTokens <= 0 {
		reserveTokens = compactionAutoReserveTokens
	}
	remainingTokens := contextWindowTokens - promptTokensTotal
	if remainingTokens > reserveTokens {
		clearConversationAutoCompactionState(conversation)
		return
	}
	conversation.AutoCompactionPending = true
	conversation.AutoCompactionPromptTokens = promptTokensTotal
	conversation.AutoCompactionReserveTokens = reserveTokens
	conversation.AutoCompactionTriggeredAt = triggeredAt.UTC().Format(time.RFC3339Nano)
	conversation.AutoCompactionSourceModelCallID = strings.TrimSpace(modelCallID)
}

func clearConversationAutoCompactionState(conversation *ConversationFile) {
	if conversation == nil {
		return
	}
	conversation.AutoCompactionPending = false
	conversation.AutoCompactionPromptTokens = 0
	conversation.AutoCompactionReserveTokens = 0
	conversation.AutoCompactionTriggeredAt = ""
	conversation.AutoCompactionSourceModelCallID = ""
}

func (service *Service) recordTurnUsageSnapshot(stream *ActiveStream, conversationID string, turnSeq int64, requestID string, modelCallID string, status string, usage turnUsageSnapshot, errorText string, turnFinalized bool) error {
	return service.recordTurnUsageSnapshotAtSource(stream, streamSource{}, conversationID, turnSeq, requestID, modelCallID, status, usage, errorText, turnFinalized)
}

// recordTurnUsageSnapshotAtSource 在同一个 stream.mu 临界区内完成代次复核、字段快照、
// usage 汇总、请求索引与会话元数据写入：换代后旧完成事件不得向新轮写入统计，
// 也不得把新一代的 purpose/stats 混入旧 model call 的记录。
// source 未绑定时按当前 actor 命令来源校验；压缩摘要等异步任务传入启动时捕获的来源代次。
func (service *Service) recordTurnUsageSnapshotAtSource(stream *ActiveStream, source streamSource, conversationID string, turnSeq int64, requestID string, modelCallID string, status string, usage turnUsageSnapshot, errorText string, turnFinalized bool) error {
	_ = turnFinalized
	if service == nil || strings.TrimSpace(requestID) == "" {
		return nil
	}
	if stream == nil {
		return service.recordTurnUsageSnapshotWithoutStream(conversationID, turnSeq, requestID, modelCallID, status, usage, errorText)
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if sourceRejectsLocked(stream, source) {
		return errStreamSourceSuperseded
	}
	modelID := strings.TrimSpace(stream.ModelID)
	modelName := strings.TrimSpace(stream.ModelName)
	lastEventAt := time.Now().UTC()
	if !stream.UpdatedAt.IsZero() {
		lastEventAt = stream.UpdatedAt
	}
	if strings.TrimSpace(modelName) == "" {
		modelName = modelID
	}
	provider := strings.TrimSpace(usage.Provider)
	if strings.TrimSpace(usage.Model) != "" {
		modelName = strings.TrimSpace(usage.Model)
	}
	effectiveModelCallID := firstNonEmpty(strings.TrimSpace(modelCallID), strings.TrimSpace(requestID))
	if service.usageStore != nil {
		if err := service.usageStore.UpsertEvent(usageFileEvent{
			EventID:          usageEventID(requestID, effectiveModelCallID),
			Kind:             usageEventKindProvider,
			Status:           strings.TrimSpace(status),
			At:               lastEventAt,
			InputTokens:      usage.InputTokens,
			OutputTokens:     usage.OutputTokens,
			CacheReadTokens:  usage.CacheReadTokens,
			CacheWriteTokens: usage.CacheWriteTokens,
			UsagePresent:     usage.UsagePresent,
		}); err != nil {
			return err
		}
	}
	// 请求列表索引独立于 usage 汇总：写入失败只降级列表，不影响会话与统计落盘。
	service.recordRequestIndexLocked(stream, requestID, effectiveModelCallID, status, usage, lastEventAt)
	if strings.TrimSpace(conversationID) != "" {
		_, err := service.updateConversationMetaAndCheckpointLocked(stream, conversationID, func(item *ConversationFile) error {
			if item == nil {
				return nil
			}
			item.LastProviderCall = &ConversationProviderCall{
				RequestID:   strings.TrimSpace(requestID),
				ModelCallID: effectiveModelCallID,
				Provider:    provider,
				Model:       modelName,
				Status:      strings.TrimSpace(status),
				ErrorText:   strings.TrimSpace(errorText),
				UpdatedAt:   lastEventAt,
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	_ = turnSeq
	return nil
}

// recordTurnUsageSnapshotWithoutStream 保留无活动流（测试或已退场记录）时的既有行为：
// 无代次可校验，只写独立 usage 汇总与会话元数据错误路径。
func (service *Service) recordTurnUsageSnapshotWithoutStream(conversationID string, turnSeq int64, requestID string, modelCallID string, status string, usage turnUsageSnapshot, errorText string) error {
	lastEventAt := time.Now().UTC()
	modelName := ""
	if strings.TrimSpace(usage.Model) != "" {
		modelName = strings.TrimSpace(usage.Model)
	}
	_ = modelName
	effectiveModelCallID := firstNonEmpty(strings.TrimSpace(modelCallID), strings.TrimSpace(requestID))
	if service.usageStore != nil {
		if err := service.usageStore.UpsertEvent(usageFileEvent{
			EventID:          usageEventID(requestID, effectiveModelCallID),
			Kind:             usageEventKindProvider,
			Status:           strings.TrimSpace(status),
			At:               lastEventAt,
			InputTokens:      usage.InputTokens,
			OutputTokens:     usage.OutputTokens,
			CacheReadTokens:  usage.CacheReadTokens,
			CacheWriteTokens: usage.CacheWriteTokens,
			UsagePresent:     usage.UsagePresent,
		}); err != nil {
			return err
		}
	}
	service.recordRequestIndex(nil, requestID, effectiveModelCallID, status, usage, lastEventAt)
	if strings.TrimSpace(conversationID) != "" {
		_, err := service.updateConversationMetaAndCheckpoint(nil, conversationID, func(item *ConversationFile) error {
			if item == nil {
				return nil
			}
			item.LastProviderCall = &ConversationProviderCall{
				RequestID:   strings.TrimSpace(requestID),
				ModelCallID: effectiveModelCallID,
				Provider:    strings.TrimSpace(usage.Provider),
				Model:       modelName,
				Status:      strings.TrimSpace(status),
				ErrorText:   strings.TrimSpace(errorText),
				UpdatedAt:   lastEventAt,
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	_ = turnSeq
	return nil
}

func (service *Service) recordTurnFinalizedSnapshot(stream *ActiveStream, conversationID string, turnSeq int64, requestID string, status string, errorText string) error {
	_ = errorText
	if service == nil || service.usageStore == nil || strings.TrimSpace(requestID) == "" {
		return nil
	}
	if stream != nil {
		stream.mu.Lock()
		defer stream.mu.Unlock()
		if stream.commandSupersededLocked() {
			return errStreamSourceSuperseded
		}
	}
	eventID := turnUsageEventID(conversationID, turnSeq, requestID)
	usage := usageFileEvent{}
	if aggregate, ok, err := service.usageStore.LookupEvent(strings.TrimSpace(requestID)); err != nil {
		return err
	} else if ok {
		usage = aggregate
	}
	return service.usageStore.UpsertEvent(usageFileEvent{
		EventID:          eventID,
		Kind:             usageEventKindTurn,
		Status:           normalizeUsageTurnStatus(status),
		At:               time.Now().UTC(),
		InputTokens:      usage.InputTokens,
		OutputTokens:     usage.OutputTokens,
		CacheReadTokens:  usage.CacheReadTokens,
		CacheWriteTokens: usage.CacheWriteTokens,
		UsagePresent:     usage.UsagePresent,
	})
}

func normalizeUsageTurnStatus(status string) string {
	if strings.TrimSpace(status) == usageTurnStatusDone {
		return usageTurnStatusDone
	}
	return strings.TrimSpace(status)
}

func turnUsageEventID(conversationID string, turnSeq int64, requestID string) string {
	conversationID = strings.TrimSpace(conversationID)
	requestID = strings.TrimSpace(requestID)
	if conversationID != "" && turnSeq > 0 {
		return fmt.Sprintf("turn::%s::%d", conversationID, turnSeq)
	}
	return "turn::" + requestID
}

func usageEventID(requestID string, modelCallID string) string {
	requestID = strings.TrimSpace(requestID)
	modelCallID = strings.TrimSpace(modelCallID)
	if modelCallID == "" || modelCallID == requestID {
		return requestID
	}
	return requestID + "::" + modelCallID
}

func clampInt64ToUint32(value int64) uint32 {
	if value <= 0 {
		return 0
	}
	if value > int64(^uint32(0)) {
		return ^uint32(0)
	}
	return uint32(value)
}

func nonNegativeInt64(value int64) int64 {
	if value < 0 {
		return 0
	}
	return value
}

func maxPositiveInt64(values ...int64) int64 {
	maxValue := int64(0)
	for _, value := range values {
		if value > maxValue {
			maxValue = value
		}
	}
	return maxValue
}
