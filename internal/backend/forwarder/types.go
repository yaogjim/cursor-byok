// types.go 定义 forwarder 的核心数据结构与最小接口边界。
package forwarder

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cursor/gen/agentv1"
	runtimecore "cursor/internal/backend/agent/core"
	modeladapter "cursor/internal/backend/agent/model"
)

type ConversationFile struct {
	SchemaVersion                   int                                   `json:"schema_version,omitempty"`
	ConversationID                  string                                `json:"conversation_id"`
	RootConversationID              string                                `json:"root_conversation_id"`
	ParentConversationID            string                                `json:"parent_conversation_id"`
	ParentToolCallID                string                                `json:"parent_tool_call_id"`
	SubagentTypeName                string                                `json:"subagent_type_name,omitempty"`
	AgentTranscriptsFolder          string                                `json:"agent_transcripts_folder,omitempty"`
	Mode                            string                                `json:"mode"`
	ContextVersion                  int64                                 `json:"context_version,omitempty"`
	CurrentLoopID                   string                                `json:"current_loop_id,omitempty"`
	CurrentLoopStatus               string                                `json:"current_loop_status,omitempty"`
	CurrentRequestID                string                                `json:"current_request_id,omitempty"`
	CurrentTurnSeq                  int64                                 `json:"current_turn_seq,omitempty"`
	TokenDetailsUsedTokens          uint32                                `json:"token_details_used_tokens,omitempty"`
	TokenDetailsMaxTokens           uint32                                `json:"token_details_max_tokens,omitempty"`
	AutoCompactionPending           bool                                  `json:"auto_compaction_pending,omitempty"`
	AutoCompactionPromptTokens      int64                                 `json:"auto_compaction_prompt_tokens,omitempty"`
	AutoCompactionReserveTokens     int64                                 `json:"auto_compaction_reserve_tokens,omitempty"`
	AutoCompactionTriggeredAt       string                                `json:"auto_compaction_triggered_at,omitempty"`
	AutoCompactionSourceModelCallID string                                `json:"auto_compaction_source_model_call_id,omitempty"`
	CurrentPlanText                 string                                `json:"current_plan_text,omitempty"`
	CurrentPlans                    map[string]*agentv1.PlanRegistryEntry `json:"current_plans,omitempty"`
	CurrentTodos                    []*agentv1.TodoItem                   `json:"current_todos,omitempty"`
	ImportedTurnIDs                 [][]byte                              `json:"imported_turn_ids,omitempty"`
	LatestRequestPrefix             *ConversationRequestPrefix            `json:"latest_request_prefix,omitempty"`
	LastProviderCall                *ConversationProviderCall             `json:"last_provider_call,omitempty"`
	CreatedAt                       time.Time                             `json:"created_at"`
	UpdatedAt                       time.Time                             `json:"updated_at"`
	NextTurnSeq                     int64                                 `json:"next_turn_seq"`
	NextEntrySeq                    int64                                 `json:"next_entry_seq"`
	Entries                         []HistoryEntry                        `json:"entries,omitempty"`
}

type ConversationRequestPrefix struct {
	RequestID               string    `json:"request_id,omitempty"`
	ModelCallID             string    `json:"model_call_id,omitempty"`
	Provider                string    `json:"provider,omitempty"`
	OpenAIEndpoint          string    `json:"openai_endpoint,omitempty"`
	Model                   string    `json:"model,omitempty"`
	PromptTokensTotal       int64     `json:"prompt_tokens_total,omitempty"`
	ReplayMessageCount      int       `json:"replay_message_count,omitempty"`
	CanonicalBodyHash       string    `json:"canonical_body_hash,omitempty"`
	FrontierHash            string    `json:"frontier_hash,omitempty"`
	FrontierPath            string    `json:"frontier_path,omitempty"`
	BreakpointCount         int       `json:"breakpoint_count,omitempty"`
	ExpectedCacheRead       bool      `json:"expected_cache_read,omitempty"`
	PreviousFrontierMatched bool      `json:"previous_frontier_matched,omitempty"`
	UpdatedAt               time.Time `json:"updated_at,omitempty"`
}

type ConversationProviderCall struct {
	RequestID   string    `json:"request_id,omitempty"`
	ModelCallID string    `json:"model_call_id,omitempty"`
	Provider    string    `json:"provider,omitempty"`
	Model       string    `json:"model,omitempty"`
	Status      string    `json:"status,omitempty"`
	ErrorText   string    `json:"error_text,omitempty"`
	UpdatedAt   time.Time `json:"updated_at,omitempty"`
}

type HistoryEntry struct {
	Seq              int64           `json:"seq"`
	TurnSeq          int64           `json:"turn_seq"`
	RequestID        string          `json:"request_id,omitempty"`
	ModelCallID      string          `json:"model_call_id,omitempty"`
	IdempotencyKey   string          `json:"idempotency_key,omitempty"`
	Role             string          `json:"role"`
	Kind             string          `json:"kind"`
	ToolCallID       string          `json:"tool_call_id,omitempty"`
	ParentToolCallID string          `json:"parent_tool_call_id,omitempty"`
	Payload          json.RawMessage `json:"payload"`
	CreatedAt        time.Time       `json:"created_at"`
}

func (entry *HistoryEntry) UnmarshalJSON(raw []byte) error {
	type historyEntryAlias HistoryEntry
	var decoded historyEntryAlias
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return err
	}
	*entry = HistoryEntry(decoded)
	if strings.TrimSpace(entry.ModelCallID) != "" {
		return nil
	}
	var extra struct {
		ModelCallIDCamel string `json:"modelCallID"`
	}
	if err := json.Unmarshal(raw, &extra); err != nil {
		return err
	}
	entry.ModelCallID = strings.TrimSpace(extra.ModelCallIDCamel)
	return nil
}

type ConversationSummary struct {
	ConversationID string    `json:"conversation_id"`
	Mode           string    `json:"mode"`
	EntriesCount   int       `json:"entries_count"`
	NextTurnSeq    int64     `json:"next_turn_seq"`
	NextEntrySeq   int64     `json:"next_entry_seq"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type StreamStatus string

const (
	StreamStatusCreated   StreamStatus = "created"
	StreamStatusStreaming StreamStatus = "streaming"
	StreamStatusCompleted StreamStatus = "completed"
	StreamStatusCanceled  StreamStatus = "canceled"
	StreamStatusFailed    StreamStatus = "failed"
)

type StreamEvent struct {
	Message               *agentv1.AgentServerMessage
	End                   bool
	TerminalErrorCode     string
	TerminalErrorMessage  string
	TerminalRetryable     *bool
	TerminalHTTPStatus    string
	TerminalErrorCategory string
	TerminalModelCallID   string
	TerminalRequestID     string
}

type StreamSubscriber struct {
	Signal chan struct{}
}

type manualCompactionDirective struct {
	Requested   bool
	Instruction string
}

type ActiveStream struct {
	mu sync.Mutex

	RequestID              string
	ConversationID         string
	TurnSeq                int64
	ModelID                string
	ModelName              string
	Mode                   agentv1.AgentMode
	LatestUserText         string
	ManualCompaction       manualCompactionDirective
	Status                 StreamStatus
	ThinkingEffort         string
	SubagentModelOverrides map[string]runtimecore.SubagentModelOverrideSelection

	CurrentModelCallID                          string
	Generation                                  uint64
	ProviderActive                              bool
	ProviderCancel                              func()
	ProviderPassCount                           int
	ToolInvocationCount                         int
	ActorMailbox                                chan streamCommandEnvelope
	ActorDone                                   chan struct{}
	Phase                                       TurnPhase
	PendingProviderAction                       providerAction
	PendingProviderCompletion                   *pendingTurnCompletion
	CurrentProviderToken                        uint64
	CurrentCompactionToken                      uint64
	TimerTokens                                 map[string]uint64
	NextTimerToken                              uint64 // 同一流内递增；清理或重建 TimerTokens 时不得重置。
	ProviderAccumulatedText                     string
	ProviderAccumulatedReasoning                string
	ProviderAccumulatedReasoningSignature       string
	ProviderAccumulatedReasoningSignatureSource string
	ProviderAccumulatedReasoningItemID          string
	ProviderAccumulatedReasoningStatus          string
	ProviderAccumulatedReasoningSummary         json.RawMessage
	ProviderAccumulatedReasoningOrigin          modeladapter.ReasoningOrigin
	ProviderSyntheticThinkingStartedAt          time.Time
	ProviderSyntheticThinkingPublished          bool
	ProviderPublishedToolArgs                   bool
	ProviderFinishReason                        string
	ProviderUsage                               turnUsageSnapshot
	// CurrentProviderPurpose 标记当前 provider pass 的业务用途，用于请求列表过滤。
	CurrentProviderPurpose         providerPurpose
	ProviderStreamStats            ProviderStreamStats
	ProviderStreamDiagnostics      *modeladapter.StreamDiagnostics
	ProviderTerminalRecorded       bool
	FinalizedModelCallIDs          map[string]struct{}
	ProviderTerminalToolInvocation bool
	StreamSource                   string
	TurnProviderStartedAt          time.Time
	ContinuationIndex              int
	ContinuedFromModelCallID       string
	ContinuationSpawned            bool
	ContinuationParentText         string
	ContinuationParentReasoning    string
	ContinuationOverlapWindow      int
	ContinuationOverlapResolved    bool
	ContinuationOverlapMismatch    bool
	ContinuationRemainderText      string
	ContinuationRemainderReasoning string
	ContinuationNewVisibleBytes    int
	ContinuationDeadline           time.Time
	ContinuationAbortReason        string
	// ContinuationPrompt 记录一次性续写操作指令绑定的轮次、编号与 provider pass；终态时清空。
	ContinuationPrompt          streamContinuationPromptBinding
	PendingCompaction           *PendingCompaction
	OverflowRecoveryAttempted   bool
	PendingCheckpointBlobWrites map[uint32]string
	ConfirmedCheckpointBlobs    map[string]struct{}
	NextCheckpointBlobRequestID uint32
	PendingCheckpoint           *pendingCheckpointPublish

	Backlog                       []StreamEvent
	Subscribers                   map[string]*StreamSubscriber
	CheckpointConversation        *ConversationFile
	ExecutionEvidence             executionEvidenceIndex
	PendingExecs                  map[string]runtimecore.PendingExec
	PendingExecGenerations        map[string]uint64
	PendingInteractions           map[string]runtimecore.PendingInteraction
	PendingInteractionGenerations map[string]uint64
	// RetiredPending*Tombstones 保存已回收代次的有限数量标识，
	// 让迟到回执继续保持静默忽略语义，同时避免跨轮无限累积。
	RetiredPendingExecTombstones        pendingIDTombstones
	RetiredPendingInteractionTombstones pendingIDTombstones
	PartialToolCallIDs                  map[string]struct{}
	PatchEditQueues                     map[string][]queuedPatchEditOperation
	MCPToolServers                      map[string]string
	WorkspacePaths                      []string
	TerminalsFolder                     string
	RequestFileContents                 map[string]string
	RecentCompletedExecs                map[uint32]time.Time
	BackgroundShells                    map[string]*BackgroundShellState
	BackgroundShellsByMessageID         map[uint32]string
	BackgroundShellsByExecID            map[string]string
	BackgroundShellActions              map[string]time.Time
	TerminalCleanupTimer                *time.Timer
	TerminalCleanupSeq                  atomic.Uint64

	CreatedAt time.Time
	UpdatedAt time.Time
}

type BackgroundShellState struct {
	ShellID            string
	Command            string
	WorkingDirectory   string
	PID                *uint32
	OriginalToolCallID string
	OriginalExecID     string
	OriginalMessageID  uint32
	ModelCallID        string
	ArgsJSON           []byte
	Status             string
	ExitCode           *int32
	StdoutBuffer       string
	StderrBuffer       string
	AwaitStdoutOffset  int
	AwaitStderrOffset  int
	CreatedAt          time.Time
	LastActivityAt     time.Time
	CompletedAt        time.Time
	StreamClosed       bool
}

type pendingTurnCompletion struct {
	ConversationID string
	RequestID      string
	TurnSeq        int64
	ModelCallID    string
	ProviderPass   int
	Usage          turnUsageSnapshot
	Disposition    pendingCompletionDisposition
}

type checkpointTerminalActionKind uint8

const (
	checkpointTerminalActionNone checkpointTerminalActionKind = iota
	checkpointTerminalActionComplete
	checkpointTerminalActionFail
)

type checkpointTerminalAction struct {
	Kind                      checkpointTerminalActionKind
	Completion                pendingTurnCompletion
	ErrorCode                 string
	ErrorMessage              string
	AcknowledgeSubagentRunIDs []string
	Retryable                 *bool
	HTTPStatus                string
	ErrorCategory             string
	ModelCallID               string
	RequestID                 string
}

// pendingRetiredTombstoneLimit 限定 exec/interaction 各自保留的过期标识条目数上限。
const pendingRetiredTombstoneLimit = 128

// pendingIDTombstones 是按插入顺序淘汰的有界集合，仅保存标识字符串。
type pendingIDTombstones struct {
	order []string
	set   map[string]struct{}
}

func (t *pendingIDTombstones) add(key string) {
	key = strings.TrimSpace(key)
	if t == nil || key == "" {
		return
	}
	if t.set == nil {
		t.set = make(map[string]struct{})
	}
	if _, exists := t.set[key]; exists {
		return
	}
	if len(t.order) >= pendingRetiredTombstoneLimit {
		oldest := t.order[0]
		delete(t.set, oldest)
		copy(t.order, t.order[1:])
		t.order = t.order[:len(t.order)-1]
	}
	t.order = append(t.order, key)
	t.set[key] = struct{}{}
}

func (t *pendingIDTombstones) contains(key string) bool {
	if t == nil || len(t.set) == 0 {
		return false
	}
	_, exists := t.set[strings.TrimSpace(key)]
	return exists
}

type pendingCheckpointPublish struct {
	State    *agentv1.ConversationStateStructure
	Required map[string]struct{}
	Terminal checkpointTerminalAction
}

type PendingCompaction struct {
	Trigger                   string
	ContextTokens             int64
	CompiledTokensBefore      int64
	ForcedOverflowRecovery    bool
	ContextWindowSize         int64
	ContextUsagePercent       float64
	ReserveTokens             int64
	MessageCount              int32
	MessagesToCompact         int32
	CompactTurnCount          int32
	IsFirstCompaction         bool
	ExistingSummary           string
	CompactedTurns            []compactedTurnSummary
	ManualInstruction         string
	RequestSource             string
	CurrentTurnSeq            int64
	CurrentRequestID          string
	CurrentUserText           string
	PreserveCurrentTurnInputs bool
	HookMessage               string
	SummaryModelCallID        string
	StartedAt                 time.Time
	// HomologousPrefixFrozen 标记生产 plan 已按连续归档前缀冻结；旧单测直接构造的 Pending 保持零值。
	HomologousPrefixFrozen bool
	// FrozenPrefixStart/End/Entries 是 plan 时深拷贝的同源前缀身份、内容和半开区间，
	// 无论 native 能否编码都必须保留，apply 按稳定 JSON 核对。
	FrozenPrefixStart   int
	FrozenPrefixEnd     int
	FrozenPrefixEntries []HistoryEntry
	// NativeArchiveSource 仅在前缀可无损原生编码时设置，经 clone/event 传递到 apply。
	NativeArchiveSource *compactionNativeArchiveSource
	Layout              *compactionLayout
}

type ProviderStreamStats struct {
	Provider                 string
	Model                    string
	Attempt                  int
	HTTPAttempt              int
	HTTPStatus               string
	HTTPProtocol             string
	ContentEncoding          string
	AutoDecompressed         bool
	ContentLength            int64
	ConnectionReused         bool
	ConnectionWasIdle        bool
	ConnectionObserved       bool
	RawByteCount             int64
	LastErrorType            string
	LastSSEEventType         string
	LastSSEEventIDHash       string
	LastSSESequence          int64
	LastResponseStatus       string
	StreamRecoveryAttempts   int
	RecoveryTrigger          string
	PreRecoveryByteCount     int64
	PreRecoverySSEType       string
	PreRecoveryHTTPStatus    int
	PreRecoveryHTTPAttempt   int
	PreRecoveryCloseCause    string
	HostedToolPresent        bool
	HostedItemObserved       bool
	Attribution              string
	CompletionMarker         bool
	ModelEventCount          int
	ChunkCount               int
	VisibleTextBytes         int
	ReasoningBytes           int
	PartialToolCount         int
	CompletedToolCount       int
	DispatchedToolCount      int
	ToolDispatchState        string
	DownstreamPublished      bool
	PotentialSideEffect      string
	FirstEventAt             time.Time
	HeaderAt                 time.Time
	FirstByteAt              time.Time
	WroteRequestAt           time.Time
	WroteRequestMS           int64
	WroteRequestErr          string
	ProviderErrorCode        string
	FirstResponseByteAt      time.Time
	FirstResponseByteMS      int64
	LastByteAt               time.Time
	BodyEndAt                time.Time
	LastEffectiveContentAt   time.Time
	FirstEffectiveContentAt  time.Time
	CloseCause               string
	PartialBoundary          string
	TransportOutcome         string
	StartedAt                time.Time
	FinishedAt               time.Time
	StreamDuration           time.Duration
	Retryable                string
	RetryReason              string
	RetrySuppressionReason   string
	ProtocolFinalStatus      string
	ModelCallFinalStatus     string
	FailureStage             string
	ErrorCategory            string
	ProviderErrorSummary     string
	ProviderErrorSummaryType string
	ContinuedFromModelCallID string
	ContinuationIndex        int
}

// providerPurpose 标识一次上游模型调用的业务用途。
// 只有主对话调用（purposeChat）进入请求列表；摘要、提交信息等内部调用不进入，
// 避免把内部调用混进用户可见的请求列表。
type providerPurpose string

const (
	purposeChat    providerPurpose = "chat"
	purposeSummary providerPurpose = "summary"
)

func (purpose providerPurpose) requestIndexEligible() bool {
	return strings.TrimSpace(string(purpose)) == string(purposeChat)
}

type ProviderRequest struct {
	RequestID      string
	ConversationID string
	RunID          string
	ModelCallID    string
	ModelID        string
	// Purpose 为空时按主对话调用处理。
	Purpose             providerPurpose
	Mode                agentv1.AgentMode
	ThinkingEffort      string
	Messages            []modeladapter.Message
	StableMessageCount  int
	Tools               []json.RawMessage
	MaxTokens           int
	EnforceOutputLimit  bool // 仅摘要等内部调用启用：强制把 MaxTokens 作为输出预算发送。
	RequestKnobs        map[string]any
	CompileSummary      string
	ImageRetention      string
	Observer            modeladapter.LLMArtifactObserver
	ArtifactPaths       *modeladapter.LLMArtifactPaths
	RequestBodyOverride map[string]any
	StreamDiagnostics   *modeladapter.StreamDiagnostics
}

type ProviderGateway interface {
	StartStream(ctx context.Context, req ProviderRequest, sink func(modeladapter.ModelEvent) error) error
}

type ToolCatalog interface {
	Load(mode agentv1.AgentMode, subagentTypeName string) ([]json.RawMessage, []string, error)
}

type PromptReminders struct {
	SystemParts    []string
	TailMessages   []modeladapter.Message
	PromptContexts []PromptContextMessage
}

type ReminderInjector interface {
	Inject(mode agentv1.AgentMode, conversation *ConversationFile, replayMessages []modeladapter.Message, latestUserText string, toolNames []string) PromptReminders
}

type PromptContextMessage struct {
	Source      string
	Message     modeladapter.Message
	ContentHash string
	Persist     bool
}

type CompiledConversation struct {
	Mode               agentv1.AgentMode
	Messages           []modeladapter.Message
	StableMessageCount int
	Tools              []json.RawMessage
	CompileSummary     string
}

type ToolRequestKind string

const (
	ToolRequestExec        ToolRequestKind = "exec"
	ToolRequestInteraction ToolRequestKind = "interaction"
)

// providerTerminalError 表示底层 LLM/provider 返回的真实错误。
type providerTerminalError struct {
	cause error
}

// Error 返回 provider 错误的字符串形式。
func (err providerTerminalError) Error() string {
	if err.cause == nil {
		return "provider error"
	}
	return err.cause.Error()
}

// Unwrap 允许调用方继续取到底层原始错误。
func (err providerTerminalError) Unwrap() error {
	return err.cause
}

type toolResultEntryPayload struct {
	ToolCallID               string                       `json:"tool_call_id"`
	ToolName                 string                       `json:"tool_name"`
	Arguments                string                       `json:"arguments,omitempty"`
	ResultText               string                       `json:"result_text,omitempty"`
	ReasoningContent         string                       `json:"reasoning_content,omitempty"`
	ReasoningSignature       string                       `json:"reasoning_signature,omitempty"`
	ReasoningSignatureSource string                       `json:"reasoning_signature_source,omitempty"`
	ReasoningItemID          string                       `json:"reasoning_item_id,omitempty"`
	ReasoningStatus          string                       `json:"reasoning_status,omitempty"`
	ReasoningSummary         json.RawMessage              `json:"reasoning_summary,omitempty"`
	ReasoningOrigin          modeladapter.ReasoningOrigin `json:"reasoning_origin,omitempty"`
	ProviderItemID           string                       `json:"provider_item_id,omitempty"`
	ProviderCallID           string                       `json:"provider_call_id,omitempty"`
	ProviderStatus           string                       `json:"provider_status,omitempty"`
	ToolCall                 json.RawMessage              `json:"tool_call,omitempty"`
}

type toolCallEntryPayload struct {
	ToolCallID               string                       `json:"tool_call_id"`
	ToolName                 string                       `json:"tool_name"`
	ReasoningContent         string                       `json:"reasoning_content,omitempty"`
	ReasoningSignature       string                       `json:"reasoning_signature,omitempty"`
	ReasoningSignatureSource string                       `json:"reasoning_signature_source,omitempty"`
	ReasoningItemID          string                       `json:"reasoning_item_id,omitempty"`
	ReasoningStatus          string                       `json:"reasoning_status,omitempty"`
	ReasoningSummary         json.RawMessage              `json:"reasoning_summary,omitempty"`
	ReasoningOrigin          modeladapter.ReasoningOrigin `json:"reasoning_origin,omitempty"`
	ProviderItemID           string                       `json:"provider_item_id,omitempty"`
	ProviderCallID           string                       `json:"provider_call_id,omitempty"`
	ProviderStatus           string                       `json:"provider_status,omitempty"`
	ToolCall                 json.RawMessage              `json:"tool_call"`
}

type assistantTextPayload struct {
	Text                     string                       `json:"text"`
	ReasoningContent         string                       `json:"reasoning_content,omitempty"`
	ReasoningSignature       string                       `json:"reasoning_signature,omitempty"`
	ReasoningSignatureSource string                       `json:"reasoning_signature_source,omitempty"`
	ReasoningItemID          string                       `json:"reasoning_item_id,omitempty"`
	ReasoningStatus          string                       `json:"reasoning_status,omitempty"`
	ReasoningSummary         json.RawMessage              `json:"reasoning_summary,omitempty"`
	ReasoningOrigin          modeladapter.ReasoningOrigin `json:"reasoning_origin,omitempty"`
}

type metadataPayload struct {
	Type  string         `json:"type"`
	Value map[string]any `json:"value,omitempty"`
}

type promptContextEntryPayload struct {
	Source      string `json:"source"`
	Role        string `json:"role"`
	Content     string `json:"content"`
	ContentHash string `json:"content_hash,omitempty"`
}

type modelMessageEntryPayload struct {
	Message modeladapter.Message `json:"message"`
	// NativeMessage 保存已支持原生 CoreMessage 的正文，仅在映射首条设置；
	// 随外层 JSON 序列化可规范化空白及 HTML 转义，不保证原始内容哈希不变。
	NativeMessage json.RawMessage `json:"native_message,omitempty"`
	// NativeMessageParts 是该原文对应的连续 model_message 条目数，默认1。
	NativeMessageParts int `json:"native_message_parts,omitempty"`
}

type runtimeStateEntryPayload struct {
	PlanText string                                `json:"plan_text,omitempty"`
	Plans    map[string]*agentv1.PlanRegistryEntry `json:"plans,omitempty"`
	Todos    []*agentv1.TodoItem                   `json:"todos,omitempty"`
	// NativeSummary/NativeSummaryArchive/NativeSummaryArchives 仅记录已保全的
	// 外来摘要/归档父图 raw32 ID；旧内联 root 路径不得绑定这些字段。
	NativeSummary         []byte   `json:"native_summary,omitempty"`
	NativeSummaryArchive  []byte   `json:"native_summary_archive,omitempty"`
	NativeSummaryArchives [][]byte `json:"native_summary_archives,omitempty"`
}

type compactionSummaryEntryPayload struct {
	Summary                   string `json:"summary"`
	Trigger                   string `json:"trigger,omitempty"`
	CurrentTurnSeq            int64  `json:"current_turn_seq,omitempty"`
	CurrentRequestID          string `json:"current_request_id,omitempty"`
	CompactTurnCount          int32  `json:"compact_turn_count,omitempty"`
	MessagesToCompact         int32  `json:"messages_to_compact,omitempty"`
	PreserveCurrentTurnInputs bool   `json:"preserve_current_turn_inputs,omitempty"`
	// NativeArchiveSource 为可选 JSON 对象；缺省走旧本地读，native writer 拒绝。
	NativeArchiveSource json.RawMessage `json:"native_archive_source,omitempty"`
	Layout              json.RawMessage `json:"compaction_layout,omitempty"`
	LayoutVersion       int             `json:"compaction_layout_version,omitempty"`
}

// compactionNativeArchiveSource 是 §19.3k 冻结的同源归档来源。五字段写入不得 omitempty，
// 读取必须逐项检查存在性；0 与缺字段不是同一状态。
type compactionNativeArchiveSource struct {
	PrefixStart    int    `json:"prefix_start"`
	PrefixEnd      int    `json:"prefix_end"`
	CandidateCount uint32 `json:"candidate_count"`
	ActualCount    uint32 `json:"actual_count"`
	WindowTail     uint32 `json:"window_tail"`
}

type ModeSource string

const (
	ModeSourceUnknown           ModeSource = ""
	ModeSourceUserMessage       ModeSource = "user_message"
	ModeSourceExecutePlanAction ModeSource = "execute_plan_action"
	ModeSourceConversationState ModeSource = "conversation_state"
	ModeSourceSwitchModeTool    ModeSource = "switch_mode_tool"
)

type InboundIntent struct {
	Kind                     string
	RequestID                string
	ConversationID           string
	ModelID                  string
	ModelName                string
	ThinkingEffort           string
	Mode                     agentv1.AgentMode
	HasExplicitMode          bool
	ModeSource               ModeSource
	StartsRun                bool
	ManualCompaction         manualCompactionDirective
	SubagentTypeName         string
	SubagentModelOverrides   map[string]runtimecore.SubagentModelOverrideSelection
	ConversationState        *agentv1.ConversationStateStructure
	PreFetchedBlobs          []*agentv1.PreFetchedBlob
	UserMessage              *agentv1.UserMessage
	RequestContext           *agentv1.RequestContext
	ClientMessage            *agentv1.AgentClientMessage
	ExecClientMessage        *agentv1.ExecClientMessage
	ExecClientControlMessage *agentv1.ExecClientControlMessage
	InteractionResponse      *agentv1.InteractionResponse
	KVClientMessage          *agentv1.KvClientMessage
	CancelReason             string
	IgnoredReason            string
	Prewarm                  bool
	// onPersisted 在本条 run 的用户消息与 turn entries 成功落盘后触发，参数是真实落盘的 turn 序号。
	// 它把“已提交”事实交给 BidiAppend 的序号幂等账本：落盘后即使后续步骤失败，
	// 客户端重传同一载荷也只能被识别为重复或按准确 turn 恢复，不会把同一个用户回合写第二遍。
	onPersisted func(turnSeq int64)
	// streamGeneration/streamGenerationBound 由 actor 在执行命令前绑定到出队代次，
	// 让 handler 在写入流状态前把“代次校验 + 状态写入”放在同一个 stream.mu 临界区内。
	streamGeneration      uint64
	streamGenerationBound bool
}

// markPersisted 通知序号账本本条 intent 已经越过落盘点，并带回真实 turn 序号；未注入回调时为空操作。
func (intent InboundIntent) markPersisted(turnSeq int64) {
	if intent.onPersisted != nil {
		intent.onPersisted(turnSeq)
	}
}

// normalizeMode 对外部传入的 mode 做最小归一化，但不再静默降级。
func normalizeMode(mode agentv1.AgentMode) agentv1.AgentMode {
	return mode
}

func isSupportedActiveMode(mode agentv1.AgentMode) bool {
	switch normalizeMode(mode) {
	case agentv1.AgentMode_AGENT_MODE_AGENT,
		agentv1.AgentMode_AGENT_MODE_ASK,
		agentv1.AgentMode_AGENT_MODE_PLAN,
		agentv1.AgentMode_AGENT_MODE_DEBUG,
		agentv1.AgentMode_AGENT_MODE_MULTITASK:
		return true
	default:
		return false
	}
}

func validateSupportedActiveMode(mode agentv1.AgentMode) (agentv1.AgentMode, error) {
	normalized := normalizeMode(mode)
	if !isSupportedActiveMode(normalized) {
		return agentv1.AgentMode_AGENT_MODE_UNSPECIFIED, fmt.Errorf("unsupported active mode: %s", normalized.String())
	}
	return normalized, nil
}

func resolveExplicitMode(mode agentv1.AgentMode, source ModeSource) (agentv1.AgentMode, ModeSource, bool, error) {
	normalized, err := validateSupportedActiveMode(mode)
	if err != nil {
		return agentv1.AgentMode_AGENT_MODE_UNSPECIFIED, source, true, fmt.Errorf("%w (source=%s)", err, strings.TrimSpace(string(source)))
	}
	return normalized, source, true, nil
}

// modeAlias 把协议枚举转换为写入 JSON history 的简短模式名。
func modeAlias(mode agentv1.AgentMode) (string, error) {
	switch normalizeMode(mode) {
	case agentv1.AgentMode_AGENT_MODE_AGENT:
		return "agent", nil
	case agentv1.AgentMode_AGENT_MODE_ASK:
		return "ask", nil
	case agentv1.AgentMode_AGENT_MODE_PLAN:
		return "plan", nil
	case agentv1.AgentMode_AGENT_MODE_DEBUG:
		return "debug", nil
	case agentv1.AgentMode_AGENT_MODE_MULTITASK:
		return "multitask", nil
	default:
		return "", fmt.Errorf("unsupported mode alias: %s", normalizeMode(mode).String())
	}
}

// parseModeAlias 把写入 JSON history 的模式名恢复为协议枚举。
func parseModeAlias(raw string) (agentv1.AgentMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "agent":
		return agentv1.AgentMode_AGENT_MODE_AGENT, nil
	case "ask":
		return agentv1.AgentMode_AGENT_MODE_ASK, nil
	case "plan":
		return agentv1.AgentMode_AGENT_MODE_PLAN, nil
	case "debug":
		return agentv1.AgentMode_AGENT_MODE_DEBUG, nil
	case "multitask":
		return agentv1.AgentMode_AGENT_MODE_MULTITASK, nil
	default:
		return agentv1.AgentMode_AGENT_MODE_UNSPECIFIED, fmt.Errorf("unsupported mode alias: %q", strings.TrimSpace(raw))
	}
}

func parseTargetModeID(raw string) (agentv1.AgentMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "agent":
		return agentv1.AgentMode_AGENT_MODE_AGENT, nil
	case "ask":
		return agentv1.AgentMode_AGENT_MODE_ASK, nil
	case "plan":
		return agentv1.AgentMode_AGENT_MODE_PLAN, nil
	case "debug":
		return agentv1.AgentMode_AGENT_MODE_DEBUG, nil
	case "multitask":
		return agentv1.AgentMode_AGENT_MODE_MULTITASK, nil
	default:
		return agentv1.AgentMode_AGENT_MODE_UNSPECIFIED, fmt.Errorf("unsupported target mode id: %q", strings.TrimSpace(raw))
	}
}
