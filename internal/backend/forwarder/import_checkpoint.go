package forwarder

import (
	"errors"
	"strings"
	"sync/atomic"
)

// 历史导入检查点。
//
// handleRunIntent 在 per-stream actor 内同步执行，取消命令排在同一个邮箱里，所以导入期间
// 到达的取消不能依赖 ctx。取消 intent 在入队时就把来源提交到 CancellationState（见 cancellation.go），
// 导入在固定的检查点读取这份状态并立即中止。
//
// 原子性约定：导入阶段只产生内存态的 []HistoryEntry 与会话元数据，entries 只在 handleRunIntent 的
// 持久化临界区写入，所以中止导入天然不会留下半份历史。唯一的外部副作用是内容寻址 blob
// （persistImportedTurnGraph）：已写入的 blob 视为“可接受的孤儿”——它们按 SHA-256 寻址、
// 内容不可变、不关联任何会话，之后相同导入会直接复用；不需要 staging 目录或回滚。

// 导入检查点阶段名（固定词表，同时用作测试同步点的后缀，不含任何业务内容）。
const (
	importCheckpointPrefetchedBlobs = "prefetched_blobs"
	importCheckpointRootMessages    = "root_messages"
	importCheckpointModelEntries    = "model_entries"
	importCheckpointTurnGraph       = "turn_graph"
	importCheckpointBlobPersist     = "blob_persist"
	importCheckpointBeforeReturn    = "before_return"
	importCheckpointBeforePersist   = "before_persist"

	// commandStageImportCheckpointPrefix + 阶段名 是测试同步点：检查点读取取消状态之前触发。
	commandStageImportCheckpointPrefix = "import_checkpoint:"
)

// importCheckpointFunc 在导入的固定位置被调用；返回非 nil 表示导入必须立即中止。
type importCheckpointFunc func(stage string) error

// importCanceledError 表示导入被已提交的取消打断。它不是导入失败：
// 终态是 canceled，来源取自 CancellationState。
type importCanceledError struct {
	Source     string
	ReasonCode string
	Stage      string
}

func (err *importCanceledError) Error() string {
	return "conversation history import canceled"
}

// runImportCheckpoint 对可为 nil 的检查点安全调用。
func runImportCheckpoint(checkpoint importCheckpointFunc, stage string) error {
	if checkpoint == nil {
		return nil
	}
	return checkpoint(stage)
}

// importGuard 把检查点绑定到固定的 (stream, source)，并记录导入是否真的执行过。
type importGuard struct {
	service *Service
	stream  *ActiveStream
	source  streamSource
	ran     atomic.Bool
}

func (service *Service) newImportGuard(stream *ActiveStream, source streamSource) *importGuard {
	return &importGuard{service: service, stream: stream, source: source}
}

// checkpointFunc 返回传给导入器的检查点；guard 为 nil 时返回 nil（不做任何检查）。
func (guard *importGuard) checkpointFunc() importCheckpointFunc {
	if guard == nil {
		return nil
	}
	return guard.check
}

// executed 表示导入检查点至少被调用过一次（即本次运行确实执行了历史导入）。
func (guard *importGuard) executed() bool {
	return guard != nil && guard.ran.Load()
}

// check 在 stream.mu 内读取：
//   - 流已退役或来源代次已被换代 → errStreamSourceSuperseded（新一代拥有该请求，旧导入静默退出）；
//   - 流已被其他路径终止 → errStreamSourceSuperseded；
//   - 当前代次已提交取消来源 → *importCanceledError。
func (guard *importGuard) check(stage string) error {
	if guard == nil || guard.stream == nil {
		return nil
	}
	guard.ran.Store(true)
	guard.service.notifyCommandStage(commandStageImportCheckpointPrefix+stage, guard.stream)
	return guard.verify(stage)
}

func (guard *importGuard) verify(stage string) error {
	guard.stream.mu.Lock()
	defer guard.stream.mu.Unlock()
	return guard.verifyLocked(stage)
}

// verifyLocked 要求调用方已持有 stream.mu（例如 handleRunIntent 的持久化临界区）。
func (guard *importGuard) verifyLocked(stage string) error {
	stream := guard.stream
	if stream.Detached || sourceRejectsLocked(stream, guard.source) || isTerminalStreamStatus(stream.Status) {
		return errStreamSourceSuperseded
	}
	if state := currentCancellationLocked(stream); state != nil && state.Generation == guard.source.generation {
		return &importCanceledError{Source: state.Source, ReasonCode: state.ReasonCode, Stage: stage}
	}
	return nil
}

// importCanceledFromError 取出导入取消错误（含被包装的情况）。
func importCanceledFromError(err error) (*importCanceledError, bool) {
	var canceled *importCanceledError
	if errors.As(err, &canceled) && canceled != nil {
		return canceled, true
	}
	return nil, false
}

// importCancelTerminalMessage 是导入被取消时发布给订阅者的终态文案，只由固定来源枚举决定，
// 不包含客户端传来的任何文本。
func importCancelTerminalMessage(source string) string {
	switch strings.TrimSpace(source) {
	case cancelSourceSuperseded, cancelSourceChannelSwitch:
		return "[canceled] Superseded by newer request"
	case cancelSourceDisconnect:
		return "[canceled] RunSSE client disconnected"
	case cancelSourceUser:
		return "[canceled] User aborted request"
	default:
		return "[canceled] Request canceled"
	}
}

// commitImportCancelTerminal 把“导入期间被取消”提交为请求终态 canceled（不是 import_failed）。
// 不写会话历史；与 commitImportFailureTerminal 一样用 cancelAtSource 的来源校验保证只提交一次，
// 旧来源被换代后不得终止新一代。其后排在邮箱里的取消命令只会命中 already_terminal 并被忽略。
func (service *Service) commitImportCancelTerminal(intent InboundIntent, expected *ActiveStream, source streamSource, canceled *importCanceledError) {
	if service == nil || service.broker == nil || expected == nil || !source.bound || canceled == nil {
		return
	}
	if err := service.broker.cancelAtSource(expected, source, importCancelTerminalMessage(canceled.Source)); err != nil {
		// 已被换代取代：旧来源不得终止新一轮，也不记录终态。
		return
	}
	service.setTurnPhaseAtGeneration(expected, TurnPhaseCanceled, source.generation, true)
	service.commitCancelTerminalDiagnostic(expected, intent, source.generation, map[string]any{
		"import_stage":      "terminal",
		"import_checkpoint": canceled.Stage,
	})
}
