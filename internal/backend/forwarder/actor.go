package forwarder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	"cursor/gen/agentv1"
	"cursor/internal/audit"
	runtimecore "cursor/internal/backend/agent/core"
	modeladapter "cursor/internal/backend/agent/model"
)

type TurnPhase string

const (
	TurnPhaseIdle            TurnPhase = "idle"
	TurnPhaseProviderRunning TurnPhase = "provider_running"
	TurnPhaseWaitingExternal TurnPhase = "waiting_external"
	TurnPhaseAwaitingUser    TurnPhase = "awaiting_user"
	TurnPhaseCompacting      TurnPhase = "compacting"
	TurnPhaseCheckpointing   TurnPhase = "checkpointing"
	TurnPhaseCompleted       TurnPhase = "completed"
	TurnPhaseFailed          TurnPhase = "failed"
	TurnPhaseCanceled        TurnPhase = "canceled"
)

type providerAction string

const (
	providerActionNone     providerAction = ""
	providerActionStart    providerAction = "start"
	providerActionResume   providerAction = "resume"
	providerActionContinue providerAction = "continue"
)

type pendingCompletionDisposition string

const (
	completionDispositionNone                  pendingCompletionDisposition = ""
	completionDispositionResumeAfterExternal   pendingCompletionDisposition = "resume_after_external"
	completionDispositionCompleteAfterExternal pendingCompletionDisposition = "complete_after_external"
)

type streamCommandKind string

const (
	streamCommandRun               streamCommandKind = "run"
	streamCommandResumeRun         streamCommandKind = "resume_run"
	streamCommandCancel            streamCommandKind = "cancel"
	streamCommandMetadata          streamCommandKind = "metadata"
	streamCommandExecResult        streamCommandKind = "exec_result"
	streamCommandExecControl       streamCommandKind = "exec_control"
	streamCommandInteractionResult streamCommandKind = "interaction_result"
	streamCommandProviderEvent     streamCommandKind = "provider_event"
	streamCommandTimerFired        streamCommandKind = "timer_fired"
	streamCommandCompactionEvent   streamCommandKind = "compaction_event"
	streamCommandMaybeOrphaned     streamCommandKind = "maybe_orphaned"
)

type streamTimerKind string

const (
	streamTimerProviderResume       streamTimerKind = "provider_resume"
	streamTimerNonStreamingRecovery streamTimerKind = "non_streaming_recovery"
	streamTimerShellForeground      streamTimerKind = "shell_foreground"
	streamTimerShellTransportClose  streamTimerKind = "shell_transport_close"
	streamTimerCheckpointBlobs      streamTimerKind = "checkpoint_blobs"
	streamTimerOrphanCancel         streamTimerKind = "orphan_cancel"
)

type streamProviderEvent struct {
	Token uint64
	Event modeladapter.ModelEvent
	Done  bool
	Err   error
}

type streamTimerEvent struct {
	Key       string
	Kind      streamTimerKind
	Token     uint64
	ExecID    string
	MessageID uint32
	Reason    string
}

type streamCompactionEvent struct {
	Token       uint64
	Plan        *PendingCompaction
	SummaryText string
	Err         error
}

type streamCommand struct {
	Kind       streamCommandKind
	Intent     InboundIntent
	Provider   *streamProviderEvent
	Timer      *streamTimerEvent
	Compaction *streamCompactionEvent
	// PersistedTurn 仅用于 streamCommandResumeRun：序号账本记录的已落盘 turn。
	PersistedTurn int64
	// bindingRevision/bindingRevisionBound 固定恢复命令选中目标时的流绑定边界，
	// 只读校验期间若流被新轮重新 OpenStream 绑定，则拒绝刷新或在条件创建时拒绝绑定。
	bindingRevision      uint64
	bindingRevisionBound bool
	Reason               string
	// source 在启动、调度或选择目标时固定（provider、定时器、压缩、跨请求取消）；
	// 绑定后入队沿用该代次，不再临时读取流的当前代次。普通命令保持未绑定，在入队时取当前代次。
	source streamSource
	// enqueueCancelSource 非空表示取消来源必须在命令成功进入 mailbox 的同一个 stream.mu
	// 临界区内提交：入队失败/被拒绝时不提交；成功入队后 actor 才能出队执行，后到来源也不能抢先。
	enqueueCancelSource string
}

type streamCommandEnvelope struct {
	command    streamCommand
	generation uint64
	result     chan error
}

// errStreamCommandSuperseded 表示命令已通过入队校验但执行前流已换代。
// run 命令需要该错误让 appendSeq 走 Fail/回滚而非误提交；其他命令保持静默忽略。
var errStreamCommandSuperseded = errors.New("stream command superseded by newer generation")

func supersededCommandResult(command streamCommand) error {
	if command.Kind == streamCommandRun || command.Kind == streamCommandResumeRun {
		return errStreamCommandSuperseded
	}
	return nil
}

func commandKindForIntent(intent InboundIntent) (streamCommandKind, error) {
	switch strings.TrimSpace(intent.Kind) {
	case "run":
		return streamCommandRun, nil
	case "cancel":
		return streamCommandCancel, nil
	case "metadata", "kv_result":
		return streamCommandMetadata, nil
	case "exec_result":
		return streamCommandExecResult, nil
	case "exec_control":
		return streamCommandExecControl, nil
	case "interaction_result":
		return streamCommandInteractionResult, nil
	default:
		return "", fmt.Errorf("unsupported inbound intent: %s", intent.Kind)
	}
}

func (service *Service) dispatchInboundIntent(intent InboundIntent) error {
	return service.dispatchInboundIntentWithTrace(nil, intent)
}

func (service *Service) dispatchInboundIntentWithTrace(trace *bidiRequestTrace, intent InboundIntent) error {
	return service.dispatchInboundIntentWithSettle(trace, intent, nil)
}

// dispatchInboundIntentWithSettle 与 dispatchInboundIntentWithTrace 语义一致，
// 但把“命令终态”通过 settle 回调交给调用方：HTTP 请求 ctx 只决定 handler 何时返回，
// 命令是否成功由 actor 实际执行结果决定。settle 恰好被调用一次。
func (service *Service) dispatchInboundIntentWithSettle(trace *bidiRequestTrace, intent InboundIntent, settle func(error)) error {
	if service == nil {
		if settle != nil {
			settle(fmt.Errorf("forwarder service is nil"))
		}
		return fmt.Errorf("forwarder service is nil")
	}
	trace.setStage("stream_lookup")
	lookupStarted := time.Now()
	target, err := service.streamForIntentTarget(intent)
	stream, source := target.stream, target.source
	trace.observe("stream_lookup", lookupStarted, err, nil)
	if (err != nil || stream == nil) && strings.TrimSpace(intent.Kind) == "exec_result" {
		trace.setStage("late_recovery")
		service.notifyCommandStage(commandStageExecResultSelectionFailedBeforeRecovery, stream)
		if handled, recoveryErr := service.recoverLateSubagentResultFromSelection(intent, target); handled || recoveryErr != nil {
			if settle != nil {
				settle(recoveryErr)
			}
			return recoveryErr
		}
	}
	if err != nil {
		if settle != nil {
			settle(err)
		}
		return err
	}
	if stream == nil {
		if settle != nil {
			settle(nil)
		}
		return nil
	}
	commandKind, err := commandKindForIntent(intent)
	if err != nil {
		if settle != nil {
			settle(err)
		}
		return err
	}
	// run 的跨 actor 取消必须在投递本 run 命令之前完成：
	// 避免新 run 的 actor 在 handler 内同步等待其他 actor 处理取消，形成 actor→actor 循环等待。
	// 仅 run 且非 prewarm 需要取消同会话旧请求；取消仍走 handleCancelIntent 并同步等待落盘。
	if commandKind == streamCommandRun && !intent.Prewarm {
		service.cancelOtherConversationActorsForModel(
			trace.requestContext(),
			intent.ConversationID,
			intent.RequestID,
			"[canceled] Superseded by newer request",
			intent.ModelID,
		)
	}
	if target.recoveryCaptured {
		intent.execRecoverySnapshot = target.recoverySnapshot
		intent.execRecoveryCaptured = true
		intent.execRecoveryErr = target.recoveryErr
	}
	command := streamCommand{
		Kind:   commandKind,
		Intent: intent,
		source: source,
	}
	// 取消来源只在命令成功入队时提交（见 enqueueStreamCommandEnvelope）：
	// actor 正忙于历史导入时检查点能立即看到已入队的取消；ctx.Err、满队列放弃或 actor 退出
	// 等未入队拒绝路径不会留下取消状态。
	if commandKind == streamCommandCancel {
		command.enqueueCancelSource = cancelSourceForIntent(intent)
	}
	trace.setStage("actor_wait")
	waitStarted := time.Now()
	err = service.postStreamCommandWaitSettled(trace.requestContext(), stream, command, settle)
	trace.observe("actor_wait", waitStarted, err, map[string]any{"command_kind": string(commandKind)})
	if errors.Is(err, errProviderLoopInterrupted) && commandKind == streamCommandExecResult {
		trace.setStage("late_recovery")
		service.notifyCommandStage(commandStageExecResultInterruptedBeforeRecovery, stream)
		if handled, recoveryErr := service.recoverLateSubagentResultFromSelection(intent, target); handled || recoveryErr != nil {
			return recoveryErr
		}
	}
	return err
}

// dispatchRecoverableRunWithSettle 处理序号账本 recoverable：只读捕获固定目标对象/source 与绑定边界，
// 投递内部 resume 命令给 actor 由其只读校验落盘 turn 后再复用流；失效旧票据不得经 OpenStream 换代、
// 取消当前 provider 或覆盖当前活动流。当前无注册流时先只读校验磁盘，再以“仍不存在”为条件创建。
func (service *Service) dispatchRecoverableRunWithSettle(trace *bidiRequestTrace, intent InboundIntent, persistedTurn int64, settle func(error)) error {
	if service == nil {
		if settle != nil {
			settle(fmt.Errorf("forwarder service is nil"))
		}
		return fmt.Errorf("forwarder service is nil")
	}
	if service.broker == nil {
		err := fmt.Errorf("stream broker is nil")
		if settle != nil {
			settle(err)
		}
		return err
	}
	trace.setStage("stream_lookup")
	lookupStarted := time.Now()
	stream, source, revision, err := service.broker.selectExistingStreamForRecovery(intent.RequestID)
	if err == nil && stream == nil {
		// 只有当前没有注册流时才需要先做只读磁盘校验并在通过后条件创建；
		// 校验期间若新轮已注册流，条件创建拒绝且不触碰该流。
		if _, _, _, validateErr := service.validateResumePersistedRun(intent, persistedTurn); validateErr != nil {
			err = validateErr
		} else {
			stream, source, revision, err = service.broker.openRecoveryStreamIfAbsent(
				intent.RequestID,
				intent.ConversationID,
				intent.ModelID,
				intent.ModelName,
				intent.Mode,
				userMessageText(intent.UserMessage),
			)
		}
	}
	trace.observe("stream_lookup", lookupStarted, err, nil)
	if err != nil {
		if settle != nil {
			settle(err)
		}
		return err
	}
	if stream == nil {
		err := fmt.Errorf("open stream failed")
		if settle != nil {
			settle(err)
		}
		return err
	}
	trace.setStage("actor_wait")
	waitStarted := time.Now()
	err = service.postStreamCommandWaitSettled(trace.requestContext(), stream, streamCommand{
		Kind:                 streamCommandResumeRun,
		Intent:               intent,
		PersistedTurn:        persistedTurn,
		bindingRevision:      revision,
		bindingRevisionBound: true,
		source:               source,
	}, settle)
	trace.observe("actor_wait", waitStarted, err, map[string]any{"command_kind": string(streamCommandResumeRun)})
	return err
}

// streamIntentTarget 是 streamForIntent 一次目标选择固定的结果。exec_result 在首次选择同一
// stream.mu 临界区内捕获可观测对象/来源/可信会话，供选择失败/无可用流及 actor 中断后的
// 迟到恢复使用，不得在恢复时再次按 request_id 查询 broker 或使用替代流字段。
type streamIntentTarget struct {
	stream           *ActiveStream
	source           streamSource
	recoverySnapshot subagentRecoverySnapshot
	recoveryCaptured bool
	recoveryErr      error
}

func (service *Service) streamForIntent(intent InboundIntent) (*ActiveStream, streamSource, error) {
	target, err := service.streamForIntentTarget(intent)
	return target.stream, target.source, err
}

func (service *Service) streamForIntentTarget(intent InboundIntent) (streamIntentTarget, error) {
	switch strings.TrimSpace(intent.Kind) {
	case "run":
		stream, source, err := service.broker.openStreamWithSource(
			intent.RequestID,
			intent.ConversationID,
			0,
			intent.ModelID,
			intent.ModelName,
			intent.Mode,
			userMessageText(intent.UserMessage),
		)
		if err != nil {
			return streamIntentTarget{}, err
		}
		if stream == nil {
			return streamIntentTarget{}, fmt.Errorf("open stream failed")
		}
		return streamIntentTarget{stream: stream, source: source}, nil
	case "metadata", "kv_result":
		stream, ok := service.broker.Get(intent.RequestID)
		if !ok || stream == nil {
			if intent.HasExplicitMode || intent.StartsRun {
				return streamIntentTarget{}, fmt.Errorf("metadata intent requires active request context: %s", intent.RequestID)
			}
			return streamIntentTarget{}, nil
		}
		stream.mu.Lock()
		if stream.Detached {
			stream.mu.Unlock()
			if intent.HasExplicitMode || intent.StartsRun {
				return streamIntentTarget{}, fmt.Errorf("metadata intent requires active request context: %s", intent.RequestID)
			}
			return streamIntentTarget{}, nil
		}
		terminal := isTerminalIntentStreamLocked(stream)
		source := boundStreamSource(stream.Generation)
		stream.mu.Unlock()
		if terminal {
			return streamIntentTarget{}, nil
		}
		return streamIntentTarget{stream: stream, source: source}, nil
	default:
		stream, ok := service.broker.Get(intent.RequestID)
		if !ok || stream == nil {
			return streamIntentTarget{}, fmt.Errorf("request is not active: %s", intent.RequestID)
		}
		stream.mu.Lock()
		if stream.Detached {
			stream.mu.Unlock()
			return streamIntentTarget{}, fmt.Errorf("request is not active: %s", intent.RequestID)
		}
		terminal := isTerminalIntentStreamLocked(stream)
		source := boundStreamSource(stream.Generation)
		target := streamIntentTarget{}
		if strings.TrimSpace(intent.Kind) == "exec_result" {
			snapshot, snapshotErr := captureSubagentRecoverySelectionSnapshotLocked(stream, source, intent)
			target.recoverySnapshot = snapshot
			target.recoveryCaptured = true
			target.recoveryErr = snapshotErr
		}
		stream.mu.Unlock()
		if terminal {
			return target, nil
		}
		target.stream = stream
		target.source = source
		return target, nil
	}
}

func isTerminalIntentStreamLocked(stream *ActiveStream) bool {
	if stream == nil {
		return true
	}
	if isTerminalStreamStatus(stream.Status) {
		return true
	}
	switch stream.Phase {
	case TurnPhaseCanceled, TurnPhaseCompleted, TurnPhaseFailed:
		return true
	default:
		return false
	}
}

func isTerminalIntentStream(stream *ActiveStream) bool {
	if stream == nil {
		return true
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return isTerminalIntentStreamLocked(stream)
}

func (service *Service) ensureStreamActor(stream *ActiveStream) (chan streamCommandEnvelope, chan struct{}, error) {
	if stream == nil {
		return nil, nil, fmt.Errorf("active stream is required")
	}
	stream.mu.Lock()
	if stream.Detached {
		stream.mu.Unlock()
		return nil, nil, errStreamSourceSuperseded
	}
	if stream.ActorMailbox != nil && stream.ActorDone != nil {
		mailbox := stream.ActorMailbox
		done := stream.ActorDone
		select {
		case <-done:
			// 旧 actor 已退出；清掉残留句柄，让新代次创建新 actor。
			stream.ActorMailbox = nil
			stream.ActorDone = nil
		default:
			stream.mu.Unlock()
			return mailbox, done, nil
		}
	}
	mailbox := make(chan streamCommandEnvelope, 128)
	done := make(chan struct{})
	stream.ActorMailbox = mailbox
	stream.ActorDone = done
	if stream.TimerTokens == nil {
		stream.TimerTokens = make(map[string]uint64)
	}
	if strings.TrimSpace(string(stream.Phase)) == "" {
		stream.Phase = TurnPhaseIdle
	}
	stream.mu.Unlock()
	go service.runStreamActor(stream, mailbox, done)
	return mailbox, done, nil
}

func (service *Service) postStreamCommandWait(stream *ActiveStream, command streamCommand) error {
	return service.postStreamCommandWaitInternal(context.Background(), stream, command, true)
}

// postStreamCommandWaitContext 与 postStreamCommandWait 语义一致，但额外监听调用方 ctx。
// 入队前取消时不投递命令；入队成功后取消只影响调用方返回，已入队命令仍按 FIFO 执行。
func (service *Service) postStreamCommandWaitContext(ctx context.Context, stream *ActiveStream, command streamCommand) error {
	return service.postStreamCommandWaitInternal(ctx, stream, command, true)
}

// postStreamCommandWaitContextEnqueue 用于取消/清理命令：无论 ctx 是否已取消，
// 都先把命令放入 mailbox，再按 ctx 有界等待结果，避免调用方取消导致 cancel 丢失。
func (service *Service) postStreamCommandWaitContextEnqueue(ctx context.Context, stream *ActiveStream, command streamCommand) error {
	return service.postStreamCommandWaitInternal(ctx, stream, command, false)
}

func currentStreamGeneration(stream *ActiveStream) uint64 {
	if stream == nil {
		return 0
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.Generation
}

// commandEnvelopeGeneration 返回命令信封的来源代次：异步任务沿用启动/调度时固定的代次，
// 其余命令在入队时读取流的当前代次。
func commandEnvelopeGeneration(stream *ActiveStream, command streamCommand) uint64 {
	if command.source.bound {
		return command.source.generation
	}
	return currentStreamGeneration(stream)
}

func streamGenerationMatches(stream *ActiveStream, generation uint64) bool {
	if stream == nil {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.Detached {
		return false
	}
	return stream.Generation == generation
}

func streamGenerationMatchesIntentLocked(stream *ActiveStream, intent InboundIntent) bool {
	if stream == nil || stream.Detached {
		return false
	}
	if intent.expectedStream != nil && intent.expectedStream != stream {
		return false
	}
	if !intent.streamGenerationBound {
		return true
	}
	return stream.Generation == intent.streamGeneration
}

func streamIntentGenerationMatches(stream *ActiveStream, intent InboundIntent) bool {
	if stream == nil {
		return false
	}
	if intent.expectedStream != nil && intent.expectedStream != stream {
		return false
	}
	if !intent.streamGenerationBound {
		stream.mu.Lock()
		detached := stream.Detached
		stream.mu.Unlock()
		return !detached
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return streamGenerationMatchesIntentLocked(stream, intent)
}

// streamMailboxFullRetryInterval 是 mailbox 满时释放 stream.mu 后的等待间隔。
// 只用于极少见的满队列路径，避免持 stream.mu 阻塞发送，同时避免空转。
const streamMailboxFullRetryInterval = time.Millisecond

// enqueueStreamCommandEnvelope 在 mailbox 有空间时于同一个 stream.mu 临界区内完成
// “非阻塞入队 + 取消来源提交”，并返回 actor done 句柄。
//   - 持 stream.mu 时只做非阻塞 select 发送，mailbox 满则释放锁后重试；
//   - 入队成功后 actor 需要先获取 stream.mu 才能开始执行，因此提交一定先于执行；
//   - 后到的取消来源只能在后续入队时尝试提交，first-terminal-wins 不会被改写；
//   - cancelBeforeEnqueue 为 true 时 ctx 取消/actor done 都算未入队拒绝，不提交取消状态；
//   - 满 mailbox 重试只复用首次取得的 actor 句柄，句柄失效或 done 关闭不重建 actor。
func (service *Service) enqueueStreamCommandEnvelope(ctx context.Context, stream *ActiveStream, command streamCommand, envelope streamCommandEnvelope, cancelBeforeEnqueue bool) (chan struct{}, error) {
	if stream == nil {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if cancelBeforeEnqueue {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	// 固定本次投递的 actor 句柄：mailbox 满时只重试同一句柄，
	// 句柄失效/actor 退出立即按未入队拒绝，不重建 actor，也不向失效 mailbox 投递。
	mailbox, done, err := service.ensureStreamActor(stream)
	if err != nil {
		return nil, err
	}
	for {
		stream.mu.Lock()
		if stream.ActorMailbox != mailbox || stream.ActorDone != done {
			stream.mu.Unlock()
			return nil, errProviderLoopInterrupted
		}
		select {
		case <-done:
			stream.mu.Unlock()
			return nil, errProviderLoopInterrupted
		default:
		}
		if cancelBeforeEnqueue {
			if err := ctx.Err(); err != nil {
				stream.mu.Unlock()
				return nil, err
			}
		}
		select {
		case mailbox <- envelope:
			if command.enqueueCancelSource != "" && command.source.bound &&
				cancelTargetConversationMatchesLocked(stream, command.Intent) {
				commitCancellationLocked(stream, command.source.generation, command.enqueueCancelSource, time.Now())
			}
			stream.mu.Unlock()
			return done, nil
		default:
			stream.mu.Unlock()
		}
		// mailbox 满：不持 stream.mu 等待后重试。
		service.notifyCommandStage(commandStageMailboxFullWait, stream)
		timer := time.NewTimer(streamMailboxFullRetryInterval)
		if cancelBeforeEnqueue {
			select {
			case <-done:
				timer.Stop()
				return nil, errProviderLoopInterrupted
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		} else {
			select {
			case <-done:
				timer.Stop()
				return nil, errProviderLoopInterrupted
			case <-timer.C:
			}
		}
	}
}

func (service *Service) postStreamCommandWaitInternal(ctx context.Context, stream *ActiveStream, command streamCommand, cancelBeforeEnqueue bool) error {
	if stream == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	generation := commandEnvelopeGeneration(stream, command)
	result := make(chan error, 1)
	envelope := streamCommandEnvelope{
		command:    command,
		generation: generation,
		result:     result,
	}
	done, err := service.enqueueStreamCommandEnvelope(ctx, stream, command, envelope, cancelBeforeEnqueue)
	if err != nil {
		return err
	}
	return waitPostedStreamCommandContext(ctx, done, result)
}

// postStreamCommandWaitSettled 先入队，再把 actor 的实际终态通过 settle 交给调用方。
// 调用方 ctx 取消只影响 handler 何时返回，不会把“命令未完成”当成成功或失败：
// settle 始终由命令出队执行后的结果驱动，保证 Bidi 序号幂等账本与真实落盘一致。
// settle 为 nil 时退化为 postStreamCommandWaitContext。
func (service *Service) postStreamCommandWaitSettled(ctx context.Context, stream *ActiveStream, command streamCommand, settle func(error)) error {
	if settle == nil {
		return service.postStreamCommandWaitContext(ctx, stream, command)
	}
	if stream == nil {
		settle(nil)
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		settle(err)
		return err
	}
	generation := commandEnvelopeGeneration(stream, command)
	result := make(chan error, 1)
	envelope := streamCommandEnvelope{command: command, generation: generation, result: result}
	done, err := service.enqueueStreamCommandEnvelope(ctx, stream, command, envelope, true)
	if err != nil {
		settle(err)
		return err
	}
	// 命令已入队：无论调用方是否还在等待，都必须记录 actor 的真实终态。
	settled := make(chan error, 1)
	go func() { settled <- waitPostedStreamCommand(done, result) }()
	select {
	case err := <-settled:
		settle(err)
		return err
	case <-ctx.Done():
		go func() { settle(<-settled) }()
		return ctx.Err()
	}
}

func waitPostedStreamCommand(done <-chan struct{}, result <-chan error) error {
	return waitPostedStreamCommandContext(context.Background(), done, result)
}

func waitPostedStreamCommandContext(ctx context.Context, done <-chan struct{}, result <-chan error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-done:
		select {
		case err := <-result:
			return err
		default:
			return errProviderLoopInterrupted
		}
	case err := <-result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (service *Service) postStreamCommandAsync(stream *ActiveStream, command streamCommand) error {
	if stream == nil {
		return nil
	}
	mailbox, done, err := service.ensureStreamActor(stream)
	if err != nil {
		return err
	}
	envelope := streamCommandEnvelope{command: command, generation: commandEnvelopeGeneration(stream, command)}
	select {
	case <-done:
		return errProviderLoopInterrupted
	case mailbox <- envelope:
		return nil
	}
}

// streamActorCommandTestHook 仅由测试通过 Service 实例注入，用于在命令出队后、
// 执行前建立确定性同步点。生产 Service 保持 nil，不改变命令处理语义；调用不计入命令耗时。
func (service *Service) runStreamActor(stream *ActiveStream, mailbox <-chan streamCommandEnvelope, done chan struct{}) {
	defer close(done)
	for {
		envelope, ok := <-mailbox
		if !ok {
			return
		}
		service.notifyActorDequeue(stream, envelope.command)
		// 已出队但尚未执行的命令必须仍属于当前代次；跨代命令直接丢弃，
		// 避免旧轮取消/旧工具回执/旧元数据污染新轮，也避免被当成协议错误。
		if !streamGenerationMatches(stream, envelope.generation) {
			if envelope.result != nil {
				envelope.result <- supersededCommandResult(envelope.command)
			}
			if service.releaseStreamActorIfDone(stream, mailbox, done) {
				return
			}
			continue
		}
		// 真正进入 handler 前在 stream.mu 内复核代次并登记当前命令来源；
		// 同步点位于登记之后，用于复现“校验通过后到 handler 写入前 OpenStream 换代”的窗口。
		if !beginActorCommand(stream, envelope.generation) {
			if envelope.result != nil {
				envelope.result <- supersededCommandResult(envelope.command)
			}
			if service.releaseStreamActorIfDone(stream, mailbox, done) {
				return
			}
			continue
		}
		if hook := service.actorCommandTestHook.Load(); hook != nil {
			(*hook)(stream, envelope.command)
		}
		command := envelope.command
		command.Intent.streamGeneration = envelope.generation
		command.Intent.streamGenerationBound = true
		command.Intent.expectedStream = stream
		commandStarted := time.Now()
		err := service.handleStreamCommand(stream, command)
		service.observeActorCommandTiming(stream, command, time.Since(commandStarted), err)
		// 终态收口必须发生在清除命令来源之前：仍属于本代的失败才能终止流，
		// 已被换代取代的命令只会被丢弃，不得终止新一轮。
		err = service.settleActorCommandError(stream, command, envelope.result != nil, err)
		endActorCommand(stream)
		if envelope.result != nil {
			envelope.result <- err
		}
		if service.releaseStreamActorIfDone(stream, mailbox, done) {
			return
		}
	}
}

// settleActorCommandError 把 handler 返回的错误折叠为命令终态：
//   - 来源已被换代取代的命令按 supersededCommandResult 静默丢弃（run 命令仍返回错误以便序号账本回滚）；
//   - 没有调用方等待结果的异步命令（定时器、孤立订阅检查）出错时直接终止本代流；
//   - provider 完成事件与压缩事件的处理失败由 actor 在命令作用域内终止本代流，
//     provider/压缩 goroutine 不再在锁外无条件 failStream，避免旧回调终止新一轮。
func (service *Service) settleActorCommandError(stream *ActiveStream, command streamCommand, hasResult bool, err error) error {
	if err == nil {
		return nil
	}
	// 摘要启动 helper 已负责失败收口（或确认原 plan 已失效）：透传，绝不再走异步或通用自动失败。
	if isCompactionStartSettledError(err) {
		return err
	}
	if errors.Is(err, errStreamSourceSuperseded) {
		return supersededCommandResult(command)
	}
	source := handlerSourceForStream(stream)
	if !hasResult {
		_ = service.failStreamAtSource(stream, source, "unknown", err)
		return err
	}
	if errors.Is(err, errProviderLoopInterrupted) {
		return err
	}
	switch command.Kind {
	case streamCommandProviderEvent:
		if command.Provider != nil && command.Provider.Done {
			_ = service.failStreamIfNonTerminalAtSource(stream, source, "unknown", err)
		}
	case streamCommandCompactionEvent:
		_ = service.failStreamIfNonTerminalAtSource(stream, source, "unknown", err)
	}
	return err
}

// releaseStreamActorIfDone 在持有流锁时同时判断停止条件并解除当前 actor 句柄，
// 避免“刚判定终止并退出”与“新代次刚好复用流”之间留下失效 mailbox。
func (service *Service) releaseStreamActorIfDone(stream *ActiveStream, mailbox <-chan streamCommandEnvelope, done chan struct{}) bool {
	if stream == nil {
		return true
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if !shouldStopStreamActorLocked(stream) {
		return false
	}
	if stream.ActorMailbox == mailbox && stream.ActorDone == done {
		stream.ActorMailbox = nil
		stream.ActorDone = nil
	}
	return true
}

func shouldStopStreamActor(stream *ActiveStream) bool {
	if stream == nil {
		return true
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return shouldStopStreamActorLocked(stream)
}

func shouldStopStreamActorLocked(stream *ActiveStream) bool {
	if stream == nil {
		return true
	}
	if isTerminalStreamStatus(stream.Status) {
		return true
	}
	switch stream.Phase {
	case TurnPhaseCompleted, TurnPhaseFailed, TurnPhaseCanceled:
		return true
	default:
		return false
	}
}

func (service *Service) handleStreamCommand(stream *ActiveStream, command streamCommand) error {
	switch command.Kind {
	case streamCommandRun:
		return service.handleRunIntent(command.Intent)
	case streamCommandResumeRun:
		stream := command.Intent.expectedStream
		if stream == nil {
			return errStreamSourceSuperseded
		}
		boundary := streamActivationBoundary{}
		if command.bindingRevisionBound {
			boundary = streamActivationBoundary{revision: command.bindingRevision, bound: true}
		}
		return service.resumePersistedRunAtSourceBoundary(stream, boundStreamSource(command.Intent.streamGeneration), command.Intent, command.PersistedTurn, boundary)
	case streamCommandCancel:
		return service.handleCancelIntent(command.Intent)
	case streamCommandMetadata:
		if strings.TrimSpace(command.Intent.Kind) == "kv_result" {
			return service.handleCheckpointBlobResultAtSource(stream, handlerSourceForStream(stream), command.Intent.KVClientMessage)
		}
		return service.handleMetadataIntent(command.Intent)
	case streamCommandExecResult:
		return service.handleExecResult(command.Intent)
	case streamCommandExecControl:
		return service.handleExecControl(command.Intent)
	case streamCommandInteractionResult:
		return service.handleInteractionResult(command.Intent)
	case streamCommandProviderEvent:
		return service.handleProviderEvent(stream, command.Provider)
	case streamCommandTimerFired:
		return service.handleTimerEventAtSource(stream, handlerSourceForStream(stream), command.Timer)
	case streamCommandCompactionEvent:
		return service.handleCompactionEventAtSource(stream, handlerSourceForStream(stream), command.Compaction)
	case streamCommandMaybeOrphaned:
		if stream == nil {
			return nil
		}
		stream.mu.Lock()
		subscriberCount := len(stream.Subscribers)
		status := stream.Status
		stream.mu.Unlock()
		if subscriberCount > 0 || isTerminalStreamStatus(status) {
			return nil
		}
		service.scheduleStreamTimer(stream, providerTimerKey(streamTimerOrphanCancel, ""), orphanSubscriberGracePeriod, streamTimerOrphanCancel, "", 0, command.Reason)
		return nil
	default:
		return fmt.Errorf("unsupported stream command kind: %s", command.Kind)
	}
}

func (service *Service) requestProviderAction(stream *ActiveStream, action providerAction) error {
	if stream == nil {
		return nil
	}
	stream.mu.Lock()
	if stream.commandSupersededLocked() {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	applyProviderActionLocked(stream, action)
	stream.mu.Unlock()
	return service.reconcileStream(stream)
}

// requestProviderActionAtSource 在重新加锁的同一临界区内复核捕获来源后再登记 provider 动作。
func (service *Service) requestProviderActionAtSource(stream *ActiveStream, source streamSource, action providerAction) error {
	if stream == nil {
		return nil
	}
	stream.mu.Lock()
	if !source.bound || sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	if stream.CompactionStartFailureClaimed {
		stream.mu.Unlock()
		return newCompactionFailureClaimedSettledError()
	}
	applyProviderActionLocked(stream, action)
	stream.mu.Unlock()
	return service.reconcileStreamAtSource(stream, source)
}

func applyProviderActionLocked(stream *ActiveStream, action providerAction) {
	switch action {
	case providerActionStart:
		stream.PendingProviderAction = providerActionStart
	case providerActionContinue:
		if stream.PendingProviderAction != providerActionStart {
			stream.PendingProviderAction = providerActionContinue
		}
	case providerActionResume:
		if stream.PendingProviderAction != providerActionStart && stream.PendingProviderAction != providerActionContinue {
			stream.PendingProviderAction = providerActionResume
		}
	default:
		stream.PendingProviderAction = providerActionNone
	}
	stream.UpdatedAt = time.Now().UTC()
}

// reconcileStream 保留给旧测试的兼容包装器。
func (service *Service) reconcileStream(stream *ActiveStream) error {
	return service.reconcileStreamAtSource(stream, handlerSourceForStream(stream))
}

func (service *Service) reconcileStreamAtSource(stream *ActiveStream, source streamSource) error {
	if stream == nil {
		return nil
	}
	if !source.bound {
		return errStreamSourceSuperseded
	}

	stream.mu.Lock()
	if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	if stream.CompactionStartFailureClaimed {
		stream.mu.Unlock()
		return newCompactionFailureClaimedSettledError()
	}
	if isTerminalStreamStatus(stream.Status) {
		stream.mu.Unlock()
		return nil
	}
	providerActive := stream.ProviderActive
	pendingExecCount := currentPendingExecCountLocked(stream)
	pendingInteractionCount := currentPendingInteractionCountLocked(stream)
	hasPendingCompaction := stream.PendingCompaction != nil
	action := stream.PendingProviderAction
	completion := stream.PendingProviderCompletion
	stream.mu.Unlock()

	if providerActive {
		return nil
	}
	if pendingExecCount+pendingInteractionCount > 0 {
		if hasPendingAwaitingUserInteraction(stream) {
			service.setTurnPhaseAtGeneration(stream, TurnPhaseAwaitingUser, source.generation, true)
		} else if hasPendingCompaction {
			service.setTurnPhaseAtGeneration(stream, TurnPhaseCompacting, source.generation, true)
		} else {
			service.setTurnPhaseAtGeneration(stream, TurnPhaseWaitingExternal, source.generation, true)
		}
		return nil
	}
	if hasPendingCompaction {
		service.setTurnPhaseAtGeneration(stream, TurnPhaseCompacting, source.generation, true)
		return nil
	}

	if completion != nil {
		if completion.Disposition == completionDispositionResumeAfterExternal {
			stream.mu.Lock()
			if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
				stream.mu.Unlock()
				return errStreamSourceSuperseded
			}
			stream.PendingProviderCompletion = nil
			if stream.PendingProviderAction != providerActionStart {
				stream.PendingProviderAction = providerActionResume
			}
			stream.UpdatedAt = time.Now().UTC()
			stream.mu.Unlock()
			action = providerActionResume
		} else {
			clearPendingProviderCompletion(stream)
			if err := service.completeSuccessfulTurnAtSource(stream, source, *completion); err != nil {
				if isCompactionStartSettledError(err) {
					return err
				}
				return service.failStreamIfNonTerminalAtSource(stream, source, "unknown", err)
			}
			return nil
		}
	}

	switch action {
	case providerActionStart, providerActionContinue:
		return service.driveProviderAtSource(stream, source)
	case providerActionResume:
		service.setTurnPhaseAtGeneration(stream, TurnPhaseWaitingExternal, source.generation, true)
		service.scheduleStreamTimer(stream, providerTimerKey(streamTimerProviderResume, ""), providerResumeDebounce, streamTimerProviderResume, "", 0, "")
		return nil
	default:
		service.setTurnPhaseAtGeneration(stream, TurnPhaseIdle, source.generation, true)
		return nil
	}
}

func (service *Service) handleProviderEvent(stream *ActiveStream, payload *streamProviderEvent) error {
	if stream == nil || payload == nil {
		return nil
	}
	if !providerTokenMatches(stream, payload.Token) {
		return nil
	}
	// 进入 provider 处理前一次性捕获 actor 命令来源；后续事件发布/终态/checkpoint 全部透传该来源。
	source := handlerSourceForStream(stream)
	service.notifyCommandStage(commandStageProviderTokenPassed, stream)
	if payload.Done {
		return service.handleProviderDoneEventAtSource(stream, source, payload)
	}
	return service.applyProviderModelEventAtSource(stream, source, payload.Event)
}

func streamProviderCompletionMarker(stream *ActiveStream) bool {
	if stream == nil {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.ProviderStreamStats.CompletionMarker
}

func observeProviderModelEvent(stats *ProviderStreamStats, event modeladapter.ModelEvent) {
	if stats == nil {
		return
	}
	stats.ModelEventCount++
	occurred := providerEventTime(event.OccurredAt, time.Now().UTC())
	if stats.FirstEventAt.IsZero() {
		stats.FirstEventAt = occurred
	}
	if stats.FirstEffectiveContentAt.IsZero() && isEffectiveProviderContent(event) {
		stats.FirstEffectiveContentAt = occurred
	}
	if strings.TrimSpace(event.Provider) != "" {
		stats.Provider = strings.TrimSpace(event.Provider)
	}
	if strings.TrimSpace(event.Model) != "" {
		stats.Model = strings.TrimSpace(event.Model)
	}
	switch event.Kind {
	case modeladapter.ModelEventKindTextDelta:
		stats.ChunkCount++
		stats.VisibleTextBytes += len(event.Text)
		stats.LastEffectiveContentAt = occurred
		stats.PartialBoundary = modeladapter.PartialBoundaryText
	case modeladapter.ModelEventKindThinkingDelta:
		stats.ChunkCount++
		stats.ReasoningBytes += len(event.Text)
		stats.LastEffectiveContentAt = occurred
		stats.PartialBoundary = modeladapter.PartialBoundaryReasoning
	case modeladapter.ModelEventKindPartialToolCall:
		stats.PartialToolCount++
		stats.LastEffectiveContentAt = occurred
		stats.PartialBoundary = modeladapter.PartialBoundaryPartialTool
		if stats.ToolDispatchState == "not_dispatched" {
			stats.ToolDispatchState = "partial_not_dispatched"
		}
	case modeladapter.ModelEventKindToolCallDelta:
		if strings.TrimSpace(event.ToolCallID) == "" || event.ToolCallDelta == nil {
			break
		}
		stats.PartialToolCount++
		stats.PartialBoundary = modeladapter.PartialBoundaryPartialTool
		if stats.ToolDispatchState == "not_dispatched" {
			stats.ToolDispatchState = "partial_not_dispatched"
		}
	case modeladapter.ModelEventKindToolLikeCompleted:
		stats.CompletedToolCount++
		stats.LastEffectiveContentAt = occurred
		stats.PartialBoundary = modeladapter.PartialBoundaryCompletedTool
		if stats.ToolDispatchState == "not_dispatched" || stats.ToolDispatchState == "partial_not_dispatched" {
			stats.ToolDispatchState = "completed_not_dispatched"
		}
	case modeladapter.ModelEventKindTurnFinished:
		stats.CompletionMarker = true
	}
}

func isEffectiveProviderContent(event modeladapter.ModelEvent) bool {
	switch event.Kind {
	case modeladapter.ModelEventKindTextDelta, modeladapter.ModelEventKindThinkingDelta:
		return event.Text != ""
	case modeladapter.ModelEventKindPartialToolCall:
		return strings.TrimSpace(event.ToolCallID) != "" && event.ToolCall != nil
	case modeladapter.ModelEventKindToolCallDelta:
		return strings.TrimSpace(event.ToolCallID) != "" && event.ToolCallDelta != nil
	case modeladapter.ModelEventKindToolLikeCompleted:
		return event.ToolInvocation != nil
	default:
		return false
	}
}

func markProviderDownstreamPublished(stream *ActiveStream) {
	markProviderDownstreamPublishedAtSource(stream, handlerSourceForStream(stream))
}

func markProviderDownstreamPublishedAtSource(stream *ActiveStream, source streamSource) {
	if stream == nil || !source.bound {
		return
	}
	stream.mu.Lock()
	if !sourceRejectsLocked(stream, source) && !stream.commandSupersededLocked() {
		stream.ProviderStreamStats.DownstreamPublished = true
	}
	stream.mu.Unlock()
}

func markProviderPublishedToolArgs(stream *ActiveStream) {
	markProviderPublishedToolArgsAtSource(stream, handlerSourceForStream(stream))
}

func markProviderPublishedToolArgsAtSource(stream *ActiveStream, source streamSource) {
	if stream == nil || !source.bound {
		return
	}
	stream.mu.Lock()
	if !sourceRejectsLocked(stream, source) && !stream.commandSupersededLocked() {
		stream.ProviderPublishedToolArgs = true
	}
	stream.mu.Unlock()
}

func providerEventTime(value time.Time, fallback time.Time) time.Time {
	if value.IsZero() {
		return fallback
	}
	return value.UTC()
}

func providerTerminalAttribution(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded), modeladapter.ClassifyProviderError(err) == modeladapter.ProviderErrorStreamIdleTimeout:
		return "deadline"
	case errors.Is(err, context.Canceled):
		return "client"
	default:
		return "provider"
	}
}

func applyProviderTerminalErrorStats(stats *ProviderStreamStats, err error) {
	if stats == nil {
		return
	}
	stats.ErrorCategory = firstNonEmpty(modeladapter.ClassifyProviderError(err), "not_recorded")
	if code := safeProviderErrorCode(err); code != "" {
		stats.ProviderErrorCode = code
	}
	if httpStatus := providerHTTPStatusFromError(err); httpStatus != "" {
		stats.HTTPStatus = httpStatus
	}
	if httpAttempt := providerHTTPAttemptFromError(err); httpAttempt > 0 {
		stats.HTTPAttempt = httpAttempt
	}
	if summary, summaryType := providerHTTPErrorSummary(err); summary != "" || summaryType != "" {
		if summary != "" {
			stats.ProviderErrorSummary = summary
		}
		if summaryType != "" {
			stats.ProviderErrorSummaryType = summaryType
		}
	}
	retryable, reason, suppression := providerRetryObservation(err, *stats)
	stats.Retryable = retryable
	stats.RetryReason = reason
	stats.RetrySuppressionReason = suppression
}

func applyProviderStreamDiagnostics(stats *ProviderStreamStats, diagnostics *modeladapter.StreamDiagnostics, err error, checkpointCommitted bool) {
	if stats == nil {
		return
	}
	snap := diagnostics.Snapshot()
	if !snap.HeaderAt.IsZero() {
		stats.HeaderAt = snap.HeaderAt
	}
	if !snap.FirstByteAt.IsZero() {
		stats.FirstByteAt = snap.FirstByteAt
	}
	if !snap.WroteRequestAt.IsZero() {
		stats.WroteRequestAt = snap.WroteRequestAt
		stats.WroteRequestMS = snap.WroteRequestMS
	}
	// 写入失败没有完成时刻，分类必须单独搬运，否则上传失败在终端事件里不可见。
	if snap.WroteRequestErr != "" {
		stats.WroteRequestErr = snap.WroteRequestErr
	}
	if !snap.FirstResponseByteAt.IsZero() {
		stats.FirstResponseByteAt = snap.FirstResponseByteAt
		stats.FirstResponseByteMS = snap.FirstResponseByteMS
	}
	if !snap.LastByteAt.IsZero() {
		stats.LastByteAt = snap.LastByteAt
	}
	if !snap.BodyEndAt.IsZero() {
		stats.BodyEndAt = snap.BodyEndAt
	}
	if stats.LastEffectiveContentAt.IsZero() && !snap.LastEffectiveContentAt.IsZero() {
		stats.LastEffectiveContentAt = snap.LastEffectiveContentAt
	}
	if snap.HTTPStatus > 0 && (strings.TrimSpace(stats.HTTPStatus) == "" || stats.HTTPStatus == "not_recorded") {
		stats.HTTPStatus = fmt.Sprintf("%d", snap.HTTPStatus)
	}
	if snap.HTTPAttempt > 0 {
		stats.HTTPAttempt = snap.HTTPAttempt
	}
	stats.HTTPProtocol = snap.HTTPProtocol
	stats.ContentEncoding = snap.ContentEncoding
	stats.AutoDecompressed = snap.AutoDecompressed
	stats.ContentLength = snap.ContentLength
	stats.ConnectionReused = snap.ConnectionReused
	stats.ConnectionWasIdle = snap.ConnectionWasIdle
	stats.ConnectionObserved = snap.ConnectionObserved
	stats.RawByteCount = snap.RawByteCount
	stats.LastErrorType = snap.LastErrorType
	stats.LastSSEEventType = snap.LastSSEEventType
	stats.LastSSEEventIDHash = snap.LastSSEEventIDHash
	stats.LastSSESequence = snap.LastSSESequence
	stats.LastResponseStatus = snap.LastResponseStatus
	stats.StreamRecoveryAttempts = snap.StreamRecoveryAttempts
	stats.RecoveryTrigger = snap.RecoveryTrigger
	stats.PreRecoveryByteCount = snap.PreRecoveryByteCount
	stats.PreRecoverySSEType = snap.PreRecoverySSEType
	stats.PreRecoveryHTTPStatus = snap.PreRecoveryHTTPStatus
	stats.PreRecoveryHTTPAttempt = snap.PreRecoveryHTTPAttempt
	stats.PreRecoveryCloseCause = snap.PreRecoveryCloseCause
	stats.HostedToolPresent = snap.HostedToolPresent
	stats.HostedItemObserved = snap.HostedItemObserved
	if snap.RetrySuppressionReason != "" {
		stats.RetrySuppressionReason = snap.RetrySuppressionReason
	}
	if snap.TransportOutcome != "" {
		stats.TransportOutcome = snap.TransportOutcome
	}
	closeCause := snap.CloseCause
	classified := modeladapter.ClassifyStreamCloseCause(err)
	stats.CloseCause = modeladapter.PreferCloseCause(closeCause, classified)
	if stats.TransportOutcome == "" {
		stats.TransportOutcome = modeladapter.TransportOutcomeStarted
	}
	if code := safeProviderErrorCode(err); code != "" {
		stats.ProviderErrorCode = code
	}
	finalizeProviderPartialBoundary(stats, checkpointCommitted)
}

// safeProviderErrorCode 只保留长度受限、已清洗的上游错误码；
// 原始错误正文可能含账号信息，不能直接进入观测。
func safeProviderErrorCode(err error) string {
	var httpErr *modeladapter.HTTPStatusError
	if !errors.As(err, &httpErr) || httpErr == nil {
		return ""
	}
	code := strings.TrimSpace(audit.SanitizeMetadataText(strings.TrimSpace(httpErr.Code)))
	if code == "" {
		return ""
	}
	const maxProviderErrorCodeBytes = 64
	if len(code) > maxProviderErrorCodeBytes {
		code = code[:maxProviderErrorCodeBytes]
	}
	return code
}

func finalizeProviderPartialBoundary(stats *ProviderStreamStats, checkpointCommitted bool) {
	if stats == nil {
		return
	}
	if stats.ProtocolFinalStatus == "completed" {
		stats.PartialBoundary = modeladapter.PartialBoundaryNone
		return
	}
	if checkpointCommitted {
		stats.PartialBoundary = modeladapter.PartialBoundaryCheckpoint
		return
	}
	if strings.TrimSpace(stats.PartialBoundary) == "" {
		stats.PartialBoundary = modeladapter.PartialBoundaryNone
	}
}

func providerHTTPStatusFromError(err error) string {
	var httpErr *modeladapter.HTTPStatusError
	if errors.As(err, &httpErr) && httpErr != nil && httpErr.StatusCode > 0 {
		return fmt.Sprintf("%d", httpErr.StatusCode)
	}
	return ""
}

func providerHTTPAttemptFromError(err error) int {
	var httpErr *modeladapter.HTTPStatusError
	if errors.As(err, &httpErr) && httpErr != nil && httpErr.Attempt > 0 {
		return httpErr.Attempt
	}
	return 0
}

func providerHTTPErrorSummary(err error) (string, string) {
	var httpErr *modeladapter.HTTPStatusError
	if !errors.As(err, &httpErr) || httpErr == nil {
		return "", ""
	}
	summary := strings.TrimSpace(httpErr.Body)
	if summary != "" {
		summary = audit.SanitizeMetadataText(summary)
	}
	return summary, strings.TrimSpace(httpErr.BodySummaryType)
}

func providerRetryObservation(err error, stats ProviderStreamStats) (retryable string, reason string, suppression string) {
	if stats.DownstreamPublished || stats.VisibleTextBytes > 0 || stats.ReasoningBytes > 0 || stats.PartialToolCount > 0 || stats.CompletedToolCount > 0 || stats.DispatchedToolCount > 0 || stats.ModelEventCount > 0 {
		return "false", "not_recorded", "output_or_tool_progress"
	}
	if errors.Is(err, context.Canceled) {
		return "false", "not_recorded", "context_canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) || modeladapter.ClassifyProviderError(err) == modeladapter.ProviderErrorStreamIdleTimeout {
		return "false", "not_recorded", "deadline"
	}
	var truncated *modeladapter.StreamTruncatedError
	if errors.As(err, &truncated) {
		if truncated != nil && truncated.Err == nil {
			return "false", "not_recorded", "missing_completion_marker"
		}
		if stats.ChunkCount > 0 || stats.CompletionMarker {
			return "false", "not_recorded", "stream_raw_bytes"
		}
		return "false", "pre_event_eof", "not_recorded"
	}
	var httpErr *modeladapter.HTTPStatusError
	if errors.As(err, &httpErr) && httpErr != nil && httpErr.StatusCode > 0 {
		// 额度耗尽不是限流：同 key 重试无意义，观测必须与内部策略一致。
		if httpErr.QuotaExhausted {
			return "false", modeladapter.FailureCauseQuotaExhausted, modeladapter.FailureCauseQuotaExhausted
		}
		eligible, retryReason, retrySuppression := modeladapter.HTTPRetryObservation(httpErr.StatusCode)
		if eligible {
			return "true", retryReason, retrySuppression
		}
		return "false", retryReason, retrySuppression
	}
	category := modeladapter.ClassifyProviderError(err)
	switch category {
	case modeladapter.ProviderErrorRateLimited:
		return "true", "http_429", "not_recorded"
	case modeladapter.ProviderErrorServer5xx:
		return "false", "not_recorded", "http_status"
	case modeladapter.ProviderErrorTransport:
		return "true", "transport", "not_recorded"
	case modeladapter.ProviderErrorStatus4xx:
		return "false", "not_recorded", "http_status"
	default:
		return "unknown", "not_recorded", "not_recorded"
	}
}

func providerTerminalFields(modelCallID string, stats ProviderStreamStats) map[string]any {
	duration := stats.StreamDuration
	if duration <= 0 && !stats.StartedAt.IsZero() && !stats.FinishedAt.IsZero() {
		duration = stats.FinishedAt.Sub(stats.StartedAt)
	}
	if duration < 0 {
		duration = 0
	}
	fields := map[string]any{
		"model_call_id": modelCallID, "provider_pass": stats.Attempt,
		"status":       providerProtocolStatus(stats.ProtocolFinalStatus),
		"http_attempt": providerHTTPAttemptField(stats.HTTPAttempt), "http_status": firstNonEmpty(stats.HTTPStatus, "not_recorded"),
		"http_protocol": firstNonEmpty(stats.HTTPProtocol, "not_recorded"), "content_encoding": firstNonEmpty(stats.ContentEncoding, "not_recorded"),
		"auto_decompressed": stats.AutoDecompressed, "content_length": stats.ContentLength,
		"connection_observed": stats.ConnectionObserved, "connection_reused": stats.ConnectionReused, "connection_was_idle": stats.ConnectionWasIdle,
		"raw_byte_count": stats.RawByteCount, "last_error_type": firstNonEmpty(stats.LastErrorType, "not_recorded"),
		"last_sse_event_type": firstNonEmpty(stats.LastSSEEventType, "not_recorded"), "last_sse_event_id_hash": firstNonEmpty(stats.LastSSEEventIDHash, "not_recorded"),
		"last_sse_sequence": stats.LastSSESequence, "last_response_status": firstNonEmpty(stats.LastResponseStatus, "not_recorded"),
		"stream_recovery_attempts":         stats.StreamRecoveryAttempts,
		"recovery_trigger":                 firstNonEmpty(stats.RecoveryTrigger, "not_recorded"),
		"pre_recovery_raw_byte_count":      stats.PreRecoveryByteCount,
		"pre_recovery_last_sse_event_type": firstNonEmpty(stats.PreRecoverySSEType, "not_recorded"),
		"pre_recovery_http_status":         providerHTTPStatusValue(stats.PreRecoveryHTTPStatus),
		"pre_recovery_http_attempt":        providerHTTPAttemptField(stats.PreRecoveryHTTPAttempt),
		"pre_recovery_close_cause":         firstNonEmpty(stats.PreRecoveryCloseCause, "not_recorded"),
		"hosted_tool_present":              stats.HostedToolPresent,
		"hosted_item_observed":             stats.HostedItemObserved,
		"provider":                         firstNonEmpty(stats.Provider, "unknown"), "model": firstNonEmpty(stats.Model, "unknown"), "attribution": firstNonEmpty(stats.Attribution, "unknown"),
		"completion_marker": stats.CompletionMarker, "model_event_count": stats.ModelEventCount,
		"chunk_count": stats.ChunkCount, "visible_text_bytes": stats.VisibleTextBytes,
		"reasoning_bytes": stats.ReasoningBytes, "partial_tool_count": stats.PartialToolCount,
		"completed_tool_count": stats.CompletedToolCount, "dispatched_tool_count": stats.DispatchedToolCount,
		"tool_dispatch_state": firstNonEmpty(stats.ToolDispatchState, "not_recorded"), "downstream_published": stats.DownstreamPublished,
		"potential_side_effect": firstNonEmpty(stats.PotentialSideEffect, "unknown"), "first_event_at": optionalTimeField(stats.FirstEventAt),
		"header_at": optionalTimeField(stats.HeaderAt), "first_byte_at": optionalTimeField(stats.FirstByteAt),
		"wrote_request_at": optionalTimeField(stats.WroteRequestAt), "wrote_request_ms": optionalDurationMSField(stats.WroteRequestAt, stats.WroteRequestMS),
		"wrote_request_err":      firstNonEmpty(stats.WroteRequestErr, "not_recorded"),
		"first_response_byte_at": optionalTimeField(stats.FirstResponseByteAt), "first_response_byte_ms": optionalDurationMSField(stats.FirstResponseByteAt, stats.FirstResponseByteMS),
		"last_byte_at": optionalTimeField(stats.LastByteAt), "body_end_at": optionalTimeField(stats.BodyEndAt),
		"last_effective_content_at":  optionalTimeField(stats.LastEffectiveContentAt),
		"first_effective_content_at": optionalTimeField(stats.FirstEffectiveContentAt),
		"close_cause":                firstNonEmpty(stats.CloseCause, "not_recorded"), "partial_boundary": firstNonEmpty(stats.PartialBoundary, "none"),
		"transport_outcome": firstNonEmpty(stats.TransportOutcome, "started"),
		"duration_ms":       duration.Milliseconds(), "ttfr_ms": providerTTFRMS(stats), "retryable": firstNonEmpty(stats.Retryable, "unknown"),
		"retry_reason": firstNonEmpty(stats.RetryReason, "not_recorded"), "retry_suppression_reason": firstNonEmpty(stats.RetrySuppressionReason, "not_recorded"),
		"protocol_final_status": firstNonEmpty(stats.ProtocolFinalStatus, "unknown"), "model_call_final_status": firstNonEmpty(stats.ModelCallFinalStatus, "not_recorded"),
		"failure_stage":  firstNonEmpty(stats.FailureStage, "not_recorded"),
		"error_category": firstNonEmpty(stats.ErrorCategory, "not_recorded"), "error_summary": safeProviderErrorSummary(stats),
		"provider_error_summary":      firstNonEmpty(stats.ProviderErrorSummary, "not_recorded"),
		"provider_error_summary_type": firstNonEmpty(stats.ProviderErrorSummaryType, "not_recorded"),
		"provider_error_code":         firstNonEmpty(stats.ProviderErrorCode, "not_recorded"),
	}
	if continuedFrom := strings.TrimSpace(stats.ContinuedFromModelCallID); continuedFrom != "" {
		fields["continued_from_model_call_id"] = continuedFrom
	}
	if stats.ContinuationIndex > 0 {
		fields["continuation_index"] = stats.ContinuationIndex
	}
	for key, value := range providerChannelFields(stats) {
		fields[key] = value
	}
	fields["cancel_source"] = firstNonEmpty(stats.CancelSource, cancelSourceNotApplicable)
	return fields
}

func unwrapProviderTerminalCause(err error) error {
	var providerErr providerTerminalError
	if errors.As(err, &providerErr) {
		return providerErr.Unwrap()
	}
	return err
}

func optionalTimeField(value time.Time) any {
	if value.IsZero() {
		return "not_recorded"
	}
	return value.UTC().Format(time.RFC3339Nano)
}

func optionalDurationMSField(at time.Time, ms int64) any {
	if at.IsZero() {
		return "not_recorded"
	}
	return ms
}

func providerTTFRMS(stats ProviderStreamStats) any {
	if stats.StartedAt.IsZero() || stats.FirstEffectiveContentAt.IsZero() {
		return "not_recorded"
	}
	value := stats.FirstEffectiveContentAt.Sub(stats.StartedAt).Milliseconds()
	if value < 0 {
		return int64(0)
	}
	return value
}

func providerHTTPAttemptField(attempt int) any {
	if attempt < 1 {
		return "not_recorded"
	}
	return attempt
}

func providerHTTPStatusValue(status int) any {
	if status < 100 {
		return "not_recorded"
	}
	return fmt.Sprintf("%d", status)
}

func providerProtocolStatus(protocolStatus string) string {
	switch strings.TrimSpace(protocolStatus) {
	case "completed":
		return "completed"
	case "canceled":
		return "canceled"
	case "timeout":
		return "timeout"
	case "truncated", "provider_failed":
		return "error"
	default:
		return "unknown"
	}
}

func (service *Service) recordProviderTerminal(stream *ActiveStream) {
	_ = service.recordProviderTerminalAtGeneration(stream, 0, false)
}

// recordProviderTerminalAtGeneration 在同一个 stream.mu 临界区内校验代次并登记 provider 终态；
// 已换代时返回 false 且不写新轮状态、不输出新轮日志。
func (service *Service) recordProviderTerminalAtGeneration(stream *ActiveStream, generation uint64, bound bool) bool {
	if service == nil || stream == nil {
		return false
	}
	stream.mu.Lock()
	if generationRejectsLocked(stream, generation, bound) {
		stream.mu.Unlock()
		return false
	}
	if service.debug == nil || stream.ProviderTerminalRecorded || strings.TrimSpace(stream.CurrentModelCallID) == "" || stream.ProviderStreamStats.Attempt < 1 {
		stream.mu.Unlock()
		return true
	}
	stream.ProviderTerminalRecorded = true
	stats := stream.ProviderStreamStats
	requestID, conversationID, modelCallID := stream.RequestID, stream.ConversationID, stream.CurrentModelCallID
	stream.mu.Unlock()
	service.debug.LogProvider(context.Background(), requestID, conversationID, "provider_stream_finished", providerTerminalFields(modelCallID, stats))
	return true
}

func (service *Service) recordModelCallFinal(stream *ActiveStream, businessOutcome string) {
	_ = service.recordModelCallFinalAtGeneration(stream, businessOutcome, 0, false)
}

// recordModelCallFinalAtGeneration 在同一个 stream.mu 临界区内校验代次并登记 model_call 终态。
func (service *Service) recordModelCallFinalAtGeneration(stream *ActiveStream, businessOutcome string, generation uint64, bound bool) bool {
	if service == nil || stream == nil {
		return false
	}
	businessOutcome = strings.TrimSpace(businessOutcome)
	if businessOutcome == "" {
		businessOutcome = "failed"
	}
	stream.mu.Lock()
	if generationRejectsLocked(stream, generation, bound) {
		stream.mu.Unlock()
		return false
	}
	if service.debug == nil {
		stream.mu.Unlock()
		return true
	}
	modelCallID := strings.TrimSpace(stream.CurrentModelCallID)
	if modelCallID == "" || stream.ProviderStreamStats.Attempt < 1 {
		stream.mu.Unlock()
		return true
	}
	// Check per-model_call_id deduplication map instead of stream-level bool
	if stream.FinalizedModelCallIDs == nil {
		stream.FinalizedModelCallIDs = make(map[string]struct{})
	}
	if _, alreadyFinalized := stream.FinalizedModelCallIDs[modelCallID]; alreadyFinalized {
		stream.mu.Unlock()
		return true
	}
	stream.FinalizedModelCallIDs[modelCallID] = struct{}{}
	stream.ProviderStreamStats.ModelCallFinalStatus = businessOutcome
	stats := stream.ProviderStreamStats
	requestID, conversationID := stream.RequestID, stream.ConversationID
	stream.mu.Unlock()
	fields := providerTerminalFields(modelCallID, stats)
	fields["status"] = businessOutcome
	fields["business_outcome"] = businessOutcome
	service.debug.LogRuntime(context.Background(), requestID, conversationID, "model_call_final", fields)
	return true
}

func safeProviderErrorSummary(stats ProviderStreamStats) string {
	category := strings.TrimSpace(stats.ErrorCategory)
	if category == "" {
		return "not_recorded"
	}
	status := strings.TrimSpace(stats.HTTPStatus)
	if status == "" || status == "not_recorded" {
		if category == modeladapter.ProviderErrorTransport {
			return "transport error (no HTTP response)"
		}
		return category + " (no HTTP status)"
	}
	return category + " status=" + status
}

func providerFailureBusinessOutcome(stats ProviderStreamStats) string {
	if stats.ModelEventCount > 0 || stats.DownstreamPublished || stats.VisibleTextBytes > 0 || stats.ReasoningBytes > 0 || stats.PartialToolCount > 0 || stats.CompletedToolCount > 0 || stats.DispatchedToolCount > 0 {
		return "partial"
	}
	if stats.ProtocolFinalStatus == "timeout" {
		return "timeout"
	}
	if stats.ProtocolFinalStatus == "canceled" {
		return "canceled"
	}
	return "failed"
}

func providerTokenMatches(stream *ActiveStream, token uint64) bool {
	if stream == nil || token == 0 {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.commandSupersededLocked() {
		return false
	}
	return stream.CurrentProviderToken == token
}

// applyProviderModelEvent 保留给旧测试的兼容包装器。
func (service *Service) applyProviderModelEvent(stream *ActiveStream, event modeladapter.ModelEvent) error {
	return service.applyProviderModelEventAtSource(stream, handlerSourceForStream(stream), event)
}

func (service *Service) applyProviderModelEventAtSource(stream *ActiveStream, source streamSource, event modeladapter.ModelEvent) error {
	if stream == nil {
		return nil
	}
	if !source.bound {
		return errStreamSourceSuperseded
	}
	stream.mu.Lock()
	if sourceRejectsLocked(stream, source) {
		// 令牌校验通过后到应用事件之前已被换代：旧模型的事件不得进入新一代的统计、累计文本或事件流。
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	requestID := stream.RequestID
	conversationID := stream.ConversationID
	turnSeq := stream.TurnSeq
	modelCallID := stream.CurrentModelCallID
	accumulatedText := stream.ProviderAccumulatedText
	accumulatedReasoning := stream.ProviderAccumulatedReasoning
	accumulatedReasoningSignature := stream.ProviderAccumulatedReasoningSignature
	accumulatedReasoningSignatureSource := stream.ProviderAccumulatedReasoningSignatureSource
	accumulatedReasoningItemID := stream.ProviderAccumulatedReasoningItemID
	accumulatedReasoningStatus := stream.ProviderAccumulatedReasoningStatus
	accumulatedReasoningSummary := append([]byte(nil), stream.ProviderAccumulatedReasoningSummary...)
	observeProviderModelEvent(&stream.ProviderStreamStats, event)
	dropChildUnsafe := continuationShouldDropChildEventLocked(stream, event)
	stream.mu.Unlock()
	if dropChildUnsafe {
		return nil
	}

	switch event.Kind {
	case modeladapter.ModelEventKindTextDelta:
		stream.mu.Lock()
		if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
			stream.mu.Unlock()
			return errStreamSourceSuperseded
		}
		stream.ProviderAccumulatedText += event.Text
		publishText := event.Text
		suppressPublish := false
		mismatch := false
		if stream.ContinuationIndex > 0 {
			publishText, suppressPublish, mismatch = consumeContinuationDeltaLocked(stream, "text")
		}
		stream.UpdatedAt = time.Now().UTC()
		stream.mu.Unlock()
		if mismatch || suppressPublish || publishText == "" {
			return nil
		}
		if err := service.broker.publishAtSource(stream, source, StreamEvent{Message: buildTextDeltaMessage(publishText)}); err != nil {
			return err
		}
		markProviderDownstreamPublishedAtSource(stream, source)
		return nil
	case modeladapter.ModelEventKindThinkingDelta:
		stream.mu.Lock()
		if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
			stream.mu.Unlock()
			return errStreamSourceSuperseded
		}
		stream.ProviderAccumulatedReasoning += event.Text
		publishText := event.Text
		suppressPublish := false
		mismatch := false
		if stream.ContinuationIndex > 0 {
			publishText, suppressPublish, mismatch = consumeContinuationDeltaLocked(stream, "reasoning")
		}
		stream.UpdatedAt = time.Now().UTC()
		stream.mu.Unlock()
		if mismatch || suppressPublish || publishText == "" {
			return nil
		}
		if err := service.broker.publishAtSource(stream, source, StreamEvent{Message: buildThinkingDeltaMessage(publishText, event.ThinkingStyle)}); err != nil {
			return err
		}
		markProviderDownstreamPublishedAtSource(stream, source)
		return nil
	case modeladapter.ModelEventKindThinkingCompleted:
		shouldEmitSyntheticThinking := false
		suppressThinkingCompleted := false
		completedDuration := event.ThinkingDurationMS
		if strings.TrimSpace(event.ThinkingSignature) != "" {
			stream.mu.Lock()
			if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
				stream.mu.Unlock()
				return errStreamSourceSuperseded
			}
			stream.ProviderAccumulatedReasoningSignature = strings.TrimSpace(event.ThinkingSignature)
			stream.ProviderAccumulatedReasoningSignatureSource = strings.TrimSpace(event.ThinkingSignatureSource)
			stream.ProviderAccumulatedReasoningItemID = strings.TrimSpace(event.ProviderItemID)
			stream.ProviderAccumulatedReasoningStatus = strings.TrimSpace(event.ProviderStatus)
			stream.ProviderAccumulatedReasoningSummary = append([]byte(nil), event.ProviderSummary...)
			if !event.ReasoningOrigin.IsZero() {
				stream.ProviderAccumulatedReasoningOrigin = event.ReasoningOrigin
			}
			shouldEmitSyntheticThinking = strings.TrimSpace(stream.ProviderAccumulatedReasoning) == "" &&
				strings.TrimSpace(event.ThinkingSignatureSource) == modeladapter.ReasoningSignatureSourceOpenAIResponses
			if shouldEmitSyntheticThinking {
				if stream.ProviderSyntheticThinkingStartedAt.IsZero() {
					stream.ProviderSyntheticThinkingStartedAt = time.Now().UTC()
				}
				if completedDuration <= 0 {
					completedDuration = int32(time.Since(stream.ProviderSyntheticThinkingStartedAt).Milliseconds())
					if completedDuration <= 0 {
						completedDuration = 1
					}
				}
				if !stream.ProviderSyntheticThinkingPublished {
					stream.ProviderSyntheticThinkingPublished = true
				} else {
					shouldEmitSyntheticThinking = false
					suppressThinkingCompleted = true
				}
			}
			stream.UpdatedAt = time.Now().UTC()
			stream.mu.Unlock()
		} else if !event.ReasoningOrigin.IsZero() {
			stream.mu.Lock()
			if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
				stream.mu.Unlock()
				return errStreamSourceSuperseded
			}
			stream.ProviderAccumulatedReasoningOrigin = event.ReasoningOrigin
			stream.UpdatedAt = time.Now().UTC()
			stream.mu.Unlock()
		}
		if shouldEmitSyntheticThinking {
			if err := service.broker.publishAtSource(stream, source, StreamEvent{Message: buildThinkingDeltaMessage("The reasoning process is encrypted. Please wait a moment. (This message does not affect any functionality; it only indicates the current reasoning status.)", event.ThinkingStyle)}); err != nil {
				return err
			}
			markProviderDownstreamPublishedAtSource(stream, source)
		}
		if suppressThinkingCompleted {
			return nil
		}
		if err := service.broker.publishAtSource(stream, source, StreamEvent{Message: buildThinkingCompletedMessage(completedDuration)}); err != nil {
			return err
		}
		markProviderDownstreamPublishedAtSource(stream, source)
		return nil
	case modeladapter.ModelEventKindPartialToolCall:
		toolCallID := strings.TrimSpace(event.ToolCallID)
		if toolCallID == "" || event.ToolCall == nil {
			return nil
		}
		displayToolCall := service.rewriteTaskToolCallModelForDisplay(stream, event.ToolCall)
		stream.mu.Lock()
		if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
			stream.mu.Unlock()
			return errStreamSourceSuperseded
		}
		if stream.PartialToolCallIDs == nil {
			stream.PartialToolCallIDs = make(map[string]struct{})
		}
		stream.PartialToolCallIDs[toolCallID] = struct{}{}
		stream.UpdatedAt = time.Now().UTC()
		stream.mu.Unlock()
		var publishErr error
		if inferToolName(displayToolCall) == "GenerateImage" {
			publishErr = service.broker.publishAtSource(stream, source, StreamEvent{
				Message: buildToolCallStartedMessage(toolCallID, modelCallID, displayToolCall),
			})
		} else {
			publishErr = service.broker.publishAtSource(stream, source, StreamEvent{
				Message: buildPartialToolCallMessage(toolCallID, modelCallID, displayToolCall, event.ArgsTextDelta),
			})
		}
		if publishErr != nil {
			return publishErr
		}
		markProviderDownstreamPublishedAtSource(stream, source)
		return nil
	case modeladapter.ModelEventKindToolCallDelta:
		if strings.TrimSpace(event.ToolCallID) == "" || event.ToolCallDelta == nil {
			return nil
		}
		if err := service.broker.publishAtSource(stream, source, StreamEvent{
			Message: buildToolCallDeltaMessage(event.ToolCallID, modelCallID, event.ToolCallDelta),
		}); err != nil {
			return err
		}
		markProviderPublishedToolArgsAtSource(stream, source)
		markProviderDownstreamPublishedAtSource(stream, source)
		return nil
	case modeladapter.ModelEventKindToolLikeCompleted:
		reasoningForTool := accumulatedReasoning
		reasoningSignatureForTool := accumulatedReasoningSignature
		reasoningSignatureSourceForTool := accumulatedReasoningSignatureSource
		reasoningItemIDForTool := accumulatedReasoningItemID
		reasoningStatusForTool := accumulatedReasoningStatus
		reasoningSummaryForTool := append([]byte(nil), accumulatedReasoningSummary...)
		stream.mu.Lock()
		if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
			stream.mu.Unlock()
			return errStreamSourceSuperseded
		}
		if !event.ReasoningOrigin.IsZero() {
			stream.ProviderAccumulatedReasoningOrigin = event.ReasoningOrigin
		}
		flushOrigin := stream.ProviderAccumulatedReasoningOrigin
		stream.mu.Unlock()
		if strings.TrimSpace(accumulatedText) != "" {
			if err := service.flushAssistantText(stream, source, conversationID, turnSeq, requestID, accumulatedText, accumulatedReasoning, accumulatedReasoningSignature, accumulatedReasoningSignatureSource, accumulatedReasoningItemID, accumulatedReasoningStatus, accumulatedReasoningSummary, false, flushOrigin); err != nil {
				return err
			}
		}
		if event.ToolInvocation == nil {
			return fmt.Errorf("tool invocation is required")
		}
		invocation := *event.ToolInvocation
		invocation.ToolName = runtimecore.CanonicalToolName(strings.TrimSpace(invocation.ToolName))
		invocation.ReasoningContent = reasoningForTool
		invocation.ReasoningSignature = reasoningSignatureForTool
		invocation.ReasoningSignatureSource = reasoningSignatureSourceForTool
		invocation.ReasoningProviderItemID = reasoningItemIDForTool
		invocation.ReasoningProviderStatus = reasoningStatusForTool
		invocation.ReasoningProviderSummary = reasoningSummaryForTool
		invocation.ModelCallID = modelCallID
		stream.mu.Lock()
		if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
			stream.mu.Unlock()
			return errStreamSourceSuperseded
		}
		stream.ProviderAccumulatedText = ""
		stream.UpdatedAt = time.Now().UTC()
		stream.mu.Unlock()
		if err := service.handleToolInvocationAtSource(stream, source, invocation); err != nil {
			return err
		}
		stream.mu.Lock()
		if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
			stream.mu.Unlock()
			return errStreamSourceSuperseded
		}
		stream.ProviderStreamStats.DispatchedToolCount++
		stream.ProviderStreamStats.ToolDispatchState = "dispatched"
		stream.ProviderStreamStats.PotentialSideEffect = "possible"
		stream.mu.Unlock()
		return nil
	case modeladapter.ModelEventKindTurnFinished:
		stream.mu.Lock()
		if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
			stream.mu.Unlock()
			return errStreamSourceSuperseded
		}
		stream.ProviderFinishReason = strings.TrimSpace(event.FinishReason)
		stream.ProviderUsage = turnUsageSnapshot{
			Provider:          event.Provider,
			Model:             event.Model,
			InputTokens:       event.InputTokens,
			OutputTokens:      event.OutputTokens,
			CacheReadTokens:   event.CacheReadTokens,
			CacheWriteTokens:  event.CacheWriteTokens,
			UsagePresent:      event.UsagePresent,
			CacheReadPresent:  event.CacheReadPresent,
			CacheWritePresent: event.CacheWritePresent,
		}
		stream.UpdatedAt = time.Now().UTC()
		stream.mu.Unlock()
		return nil
	case modeladapter.ModelEventKindProviderError:
		if event.Err != nil {
			return providerTerminalError{cause: event.Err}
		}
		return providerTerminalError{cause: fmt.Errorf("provider error")}
	default:
		return nil
	}
}

func (service *Service) rewriteTaskToolCallModelForDisplay(stream *ActiveStream, toolCall *agentv1.ToolCall) *agentv1.ToolCall {
	if service == nil || stream == nil || toolCall == nil {
		return toolCall
	}
	taskToolCall := toolCall.GetTaskToolCall()
	if taskToolCall == nil || taskToolCall.GetArgs() == nil {
		return toolCall
	}
	subagentType := taskSubagentTypeNameForDisplay(taskToolCall.GetArgs().GetSubagentType())
	stream.mu.Lock()
	parentModelID := strings.TrimSpace(stream.ModelID)
	overrides := cloneSubagentModelOverrides(stream.SubagentModelOverrides)
	stream.mu.Unlock()
	effectiveModelID := effectiveTaskDisplayModelID(subagentType, parentModelID, overrides)
	if effectiveModelID == "" {
		return toolCall
	}
	cloned, ok := proto.Clone(toolCall).(*agentv1.ToolCall)
	if !ok || cloned == nil {
		return toolCall
	}
	clonedTaskToolCall := cloned.GetTaskToolCall()
	if clonedTaskToolCall == nil || clonedTaskToolCall.GetArgs() == nil {
		return toolCall
	}
	clonedTaskToolCall.Args.Model = &effectiveModelID
	return cloned
}

func taskSubagentTypeNameForDisplay(subagentType *agentv1.SubagentType) string {
	if subagentType == nil || subagentType.GetType() == nil {
		return ""
	}
	switch item := subagentType.GetType().(type) {
	case *agentv1.SubagentType_Explore:
		return "explore"
	case *agentv1.SubagentType_BrowserUse:
		return "browser-use"
	case *agentv1.SubagentType_Shell:
		return "shell"
	case *agentv1.SubagentType_Custom:
		return strings.TrimSpace(item.Custom.GetName())
	default:
		return ""
	}
}

func effectiveTaskDisplayModelID(subagentType string, parentModelID string, overrides map[string]runtimecore.SubagentModelOverrideSelection) string {
	if override, _, ok := runtimecore.LookupSubagentModelOverride(overrides, subagentType); ok {
		switch strings.TrimSpace(override.Selection) {
		case "model":
			return strings.TrimSpace(override.ModelID)
		case "inherit":
			return strings.TrimSpace(parentModelID)
		case "disabled":
			return ""
		}
	}
	return ""
}

// handleProviderDoneEvent 保留给旧测试的兼容包装器。
func (service *Service) handleProviderDoneEvent(stream *ActiveStream, payload *streamProviderEvent) error {
	return service.handleProviderDoneEventAtSource(stream, handlerSourceForStream(stream), payload)
}

func (service *Service) handleProviderDoneEventAtSource(stream *ActiveStream, source streamSource, payload *streamProviderEvent) error {
	if stream == nil || payload == nil || errors.Is(payload.Err, errProviderLoopInterrupted) {
		return nil
	}
	if !source.bound {
		return errStreamSourceSuperseded
	}

	stream.mu.Lock()
	if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
		// 令牌校验通过后到收尾之前已被换代：旧 provider 的完成事件不得修改新一代的统计、
		// 不得清空新一代的累计输出，也不得写历史、改相位或启动下一轮。
		stream.mu.Unlock()
		return errStreamSourceSuperseded
	}
	if isTerminalStreamStatus(stream.Status) {
		stream.mu.Unlock()
		return nil
	}
	requestID := stream.RequestID
	conversationID := stream.ConversationID
	turnSeq := stream.TurnSeq
	modelCallID := stream.CurrentModelCallID
	accumulatedText := stream.ProviderAccumulatedText
	accumulatedReasoning := stream.ProviderAccumulatedReasoning
	accumulatedReasoningSignature := stream.ProviderAccumulatedReasoningSignature
	accumulatedReasoningSignatureSource := stream.ProviderAccumulatedReasoningSignatureSource
	accumulatedReasoningItemID := stream.ProviderAccumulatedReasoningItemID
	accumulatedReasoningStatus := stream.ProviderAccumulatedReasoningStatus
	accumulatedReasoningSummary := append([]byte(nil), stream.ProviderAccumulatedReasoningSummary...)
	accumulatedReasoningOrigin := stream.ProviderAccumulatedReasoningOrigin
	finishReason := stream.ProviderFinishReason
	usage := stream.ProviderUsage
	hadToolInvocation := stream.ToolInvocationCount > 0
	terminalToolInvocation := stream.ProviderTerminalToolInvocation
	existingCompletion := stream.PendingProviderCompletion
	providerPass := stream.ProviderPassCount
	continuationIndex := stream.ContinuationIndex
	continuationMismatch := stream.ContinuationOverlapMismatch
	continuationRemainderText := stream.ContinuationRemainderText
	continuationRemainderReasoning := stream.ContinuationRemainderReasoning
	overflowState := overflowRecoveryCallState{
		Text:              accumulatedText,
		Reasoning:         accumulatedReasoning,
		SyntheticThinking: stream.ProviderSyntheticThinkingPublished,
		HadTool:           hadToolInvocation || terminalToolInvocation,
		PartialTools:      stream.ProviderStreamStats.PartialToolCount > 0 || stream.ProviderPublishedToolArgs,
		Pending:           currentPendingExecCountLocked(stream) + currentPendingInteractionCountLocked(stream),
		Continuation:      stream.ContinuationIndex > 0 || stream.ContinuationSpawned,
		AlreadyAttempted:  stream.OverflowRecoveryAttempted,
		Terminal:          isTerminalStreamStatus(stream.Status),
	}
	stream.ProviderStreamStats.ContinuedFromModelCallID = stream.ContinuedFromModelCallID
	stream.ProviderStreamStats.ContinuationIndex = stream.ContinuationIndex
	stream.ProviderStreamStats.FinishedAt = time.Now().UTC()
	if !stream.ProviderStreamStats.StartedAt.IsZero() {
		stream.ProviderStreamStats.StreamDuration = stream.ProviderStreamStats.FinishedAt.Sub(stream.ProviderStreamStats.StartedAt)
	}
	if payload.Err != nil {
		stream.ProviderStreamStats.Attribution = providerTerminalAttribution(payload.Err)
		stream.ProviderStreamStats.CancelSource = providerTerminalCancelSource(currentCancellationLocked(stream), payload.Err)
		stream.ProviderStreamStats.FailureStage = "provider_stream"
		applyProviderTerminalErrorStats(&stream.ProviderStreamStats, payload.Err)
		switch stream.ProviderStreamStats.Attribution {
		case "client":
			stream.ProviderStreamStats.ProtocolFinalStatus = "canceled"
		case "deadline":
			stream.ProviderStreamStats.ProtocolFinalStatus = "timeout"
		default:
			stream.ProviderStreamStats.ProtocolFinalStatus = "provider_failed"
		}
	} else if stream.ProviderStreamStats.CompletionMarker {
		stream.ProviderStreamStats.ProtocolFinalStatus = "completed"
		stream.ProviderStreamStats.Attribution = "provider"
		stream.ProviderStreamStats.Retryable = "false"
		stream.ProviderStreamStats.RetryReason = "not_recorded"
		stream.ProviderStreamStats.RetrySuppressionReason = "not_recorded"
	} else {
		stream.ProviderStreamStats.ProtocolFinalStatus = "truncated"
		stream.ProviderStreamStats.Attribution = "protocol"
		stream.ProviderStreamStats.ErrorCategory = "stream_decode"
		stream.ProviderStreamStats.FailureStage = "provider_protocol"
		applyProviderTerminalErrorStats(&stream.ProviderStreamStats, &modeladapter.StreamTruncatedError{Provider: firstNonEmpty(stream.ProviderStreamStats.Provider, "provider")})
	}
	checkpointCommitted := len(stream.ConfirmedCheckpointBlobs) > 0
	diagErr := unwrapProviderTerminalCause(payload.Err)
	if diagErr == nil && stream.ProviderStreamStats.ProtocolFinalStatus == "truncated" {
		diagErr = &modeladapter.StreamTruncatedError{Provider: firstNonEmpty(stream.ProviderStreamStats.Provider, "provider")}
	}
	applyProviderStreamDiagnostics(&stream.ProviderStreamStats, stream.ProviderStreamDiagnostics, diagErr, checkpointCommitted)
	stream.ProviderStreamStats.ModelCallFinalStatus = "not_finalized"
	stream.ProviderActive = false
	stream.ProviderCancel = nil
	stream.PendingProviderAction = providerActionNone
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
	stream.ProviderTerminalToolInvocation = false
	stream.ToolInvocationCount = 0
	status := stream.Status
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()

	if isTerminalStreamStatus(status) {
		return nil
	}
	if payload.Err == nil && !streamProviderCompletionMarker(stream) {
		payload.Err = providerTerminalError{cause: &modeladapter.StreamTruncatedError{Provider: "provider"}}
	}
	service.recordProviderTerminal(stream)
	if payload.Err != nil {
		spawned, spawnErr := service.trySpawnStreamContinuation(
			stream, source, payload, conversationID, turnSeq, requestID, modelCallID, providerPass,
			accumulatedText, accumulatedReasoning, accumulatedReasoningSignature, accumulatedReasoningSignatureSource,
			accumulatedReasoningItemID, accumulatedReasoningStatus, accumulatedReasoningSummary, accumulatedReasoningOrigin, usage, hadToolInvocation,
		)
		if spawnErr != nil {
			return service.failStreamIfNonTerminalAtSource(stream, source, "unknown", spawnErr)
		}
		if spawned {
			return nil
		}
		accepted, recoverErr := service.tryAcceptOverflowRecovery(stream, payload.Err, overflowState, usage)
		if recoverErr != nil {
			return service.failStreamIfNonTerminalAtSource(stream, source, overflowRecoveryFailureCode(recoverErr), recoverErr)
		}
		if accepted {
			return nil
		}
		flushText := continuationFlushText(continuationIndex, continuationMismatch, accumulatedText, continuationRemainderText)
		flushReasoning := continuationFlushText(continuationIndex, continuationMismatch, accumulatedReasoning, continuationRemainderReasoning)
		if fuse, reason := continuationShouldFusePartial(stream, payload); fuse {
			service.logStreamContinuationEvent(stream, "stream_continuation_fused", map[string]any{
				"model_call_id": strings.TrimSpace(modelCallID),
				"reason":        reason,
			})
		}
		stream.mu.Lock()
		businessOutcome := providerFailureBusinessOutcome(stream.ProviderStreamStats)
		stream.mu.Unlock()
		var terminalErr error
		var providerErr providerTerminalError
		if errors.As(payload.Err, &providerErr) {
			service.setTurnPhase(stream, TurnPhaseFailed)
			terminalErr = service.closeStreamWithProviderErrorAtSource(stream, source, conversationID, turnSeq, requestID, flushText, flushReasoning, accumulatedReasoningSignature, accumulatedReasoningSignatureSource, accumulatedReasoningItemID, accumulatedReasoningStatus, accumulatedReasoningSummary, usage, providerErr, !hadToolInvocation, accumulatedReasoningOrigin)
		} else {
			if err := service.flushFailedProviderOutput(stream, source, conversationID, turnSeq, requestID, modelCallID, providerPass, flushText, flushReasoning, accumulatedReasoningSignature, accumulatedReasoningSignatureSource, accumulatedReasoningItemID, accumulatedReasoningStatus, accumulatedReasoningSummary, !hadToolInvocation, accumulatedReasoningOrigin); err != nil {
				terminalErr = service.failStreamAtSource(stream, source, "unknown", fmt.Errorf("flush failed provider output: %w", err))
			} else {
				service.setTurnPhase(stream, TurnPhaseFailed)
				terminalErr = service.failStreamAtSource(stream, source, "unknown", payload.Err)
			}
		}
		service.recordModelCallFinal(stream, businessOutcome)
		return terminalErr
	}
	if fuse, reason := continuationShouldFusePartial(stream, payload); fuse {
		service.logStreamContinuationEvent(stream, "stream_continuation_fused", map[string]any{
			"model_call_id": strings.TrimSpace(modelCallID),
			"reason":        reason,
		})
		flushText := continuationFlushText(continuationIndex, continuationMismatch, accumulatedText, continuationRemainderText)
		flushReasoning := continuationFlushText(continuationIndex, continuationMismatch, accumulatedReasoning, continuationRemainderReasoning)
		if err := service.flushFailedProviderOutput(stream, source, conversationID, turnSeq, requestID, modelCallID, providerPass, flushText, flushReasoning, accumulatedReasoningSignature, accumulatedReasoningSignatureSource, accumulatedReasoningItemID, accumulatedReasoningStatus, accumulatedReasoningSummary, !hadToolInvocation, accumulatedReasoningOrigin); err != nil {
			return service.failStreamIfNonTerminalAtSource(stream, source, "unknown", err)
		}
		if err := service.recordTurnUsageSnapshot(stream, conversationID, turnSeq, requestID, modelCallID, "partial", usage, reason, false); err != nil {
			return service.failStreamIfNonTerminalAtSource(stream, source, "usage_persistence_error", err)
		}
		service.recordModelCallFinal(stream, "partial")
		service.setTurnPhase(stream, TurnPhaseFailed)
		return service.failStreamAtSource(stream, source, "provider_error", errors.New(reason))
	}
	flushText := continuationFlushText(continuationIndex, continuationMismatch, accumulatedText, continuationRemainderText)
	flushReasoning := continuationFlushText(continuationIndex, continuationMismatch, accumulatedReasoning, continuationRemainderReasoning)
	if err := service.flushAssistantText(stream, source, conversationID, turnSeq, requestID, flushText, flushReasoning, accumulatedReasoningSignature, accumulatedReasoningSignatureSource, accumulatedReasoningItemID, accumulatedReasoningStatus, accumulatedReasoningSummary, !hadToolInvocation, accumulatedReasoningOrigin); err != nil {
		return service.failStreamIfNonTerminalAtSource(stream, source, "unknown", err)
	}
	if err := service.recordTurnUsageSnapshot(stream, conversationID, turnSeq, requestID, modelCallID, "completed", usage, "", false); err != nil {
		return service.failStreamIfNonTerminalAtSource(stream, source, "usage_persistence_error", err)
	}
	if err := service.updateConversationTokenState(stream, conversationID, usage, modelCallID, true); err != nil {
		return service.failStreamIfNonTerminalAtSource(stream, source, "unknown", err)
	}
	if err := service.syncSummaryCarryForwardAtSource(stream, source, requestID, modelCallID); err != nil {
		return service.failStreamIfNonTerminalAtSource(stream, source, "unknown", err)
	}

	pendingCount := pendingBridgeCount(stream)
	if pendingCount > 0 {
		awaitingUser := hasPendingAwaitingUserInteraction(stream)
		forceComplete := awaitingUser
		disposition := completionDispositionForExternalResults(finishReason, forceComplete, hadToolInvocation)
		rememberPendingProviderCompletion(stream, pendingTurnCompletion{
			ConversationID: conversationID,
			RequestID:      requestID,
			TurnSeq:        turnSeq,
			ModelCallID:    modelCallID,
			ProviderPass:   currentProviderPass(stream),
			Usage:          usage,
			Disposition:    disposition,
		})
		if awaitingUser {
			service.setTurnPhase(stream, TurnPhaseAwaitingUser)
		} else {
			service.setTurnPhase(stream, TurnPhaseWaitingExternal)
		}
		if err := service.publishCheckpointAtSource(stream, source, conversationID); err != nil {
			return service.failStreamIfNonTerminalAtSource(stream, source, "unknown", err)
		}
		// For terminal disposition, model_call_final recorded in finishSuccessfulTurnAfterCheckpoint
		// For resume disposition, current model call succeeded before next pass
		if disposition == completionDispositionResumeAfterExternal {
			service.recordModelCallFinal(stream, "succeeded")
		}
		return nil
	}

	if existingCompletion == nil {
		handled, err := service.handleSubagentEmptyStopAfterToolResultAtSource(stream, source, conversationID, turnSeq, requestID, modelCallID, finishReason, accumulatedText)
		if err != nil {
			return service.failStreamIfNonTerminalAtSource(stream, source, "unknown", err)
		}
		if handled {
			// Subagent empty stop: either failed (model_call_final in failStream) or resumed (not final yet)
			return nil
		}
	}

	if existingCompletion != nil {
		completion := *existingCompletion
		if strings.TrimSpace(completion.ModelCallID) == "" {
			completion.ModelCallID = modelCallID
		}
		if completion.ProviderPass == 0 {
			completion.ProviderPass = currentProviderPass(stream)
		}
		completion.Usage = usage
		clearPendingProviderCompletion(stream)
		if completion.Disposition == completionDispositionResumeAfterExternal {
			if err := service.publishCheckpointAtSource(stream, source, conversationID); err != nil {
				return service.failStreamIfNonTerminalAtSource(stream, source, "unknown", err)
			}
			if err := service.requestProviderActionAtSource(stream, source, providerActionResume); err != nil {
				return service.failStreamIfNonTerminalAtSource(stream, source, "unknown", err)
			}
			// Current model call completed successfully before next pass starts
			service.recordModelCallFinal(stream, "succeeded")
			return nil
		}
		// Terminal completion: delegate to completeSuccessfulTurn which will queue checkpoint and finalize in finishSuccessfulTurnAfterCheckpoint
		if err := service.completeSuccessfulTurnAtSource(stream, source, completion); err != nil {
			return service.failStreamIfNonTerminalAtSource(stream, source, "unknown", err)
		}
		return nil
	}

	if (hadToolInvocation || shouldResumeAfterToolResults(finishReason)) && !terminalToolInvocation {
		if err := service.publishCheckpointAtSource(stream, source, conversationID); err != nil {
			return service.failStreamIfNonTerminalAtSource(stream, source, "unknown", err)
		}
		if err := service.requestProviderActionAtSource(stream, source, providerActionResume); err != nil {
			return service.failStreamIfNonTerminalAtSource(stream, source, "unknown", err)
		}
		// Current model call completed successfully before next pass starts
		service.recordModelCallFinal(stream, "succeeded")
		return nil
	}

	clearPendingProviderCompletion(stream)
	if err := service.completeSuccessfulTurnAtSource(stream, source, pendingTurnCompletion{
		ConversationID: conversationID,
		RequestID:      requestID,
		TurnSeq:        turnSeq,
		ModelCallID:    modelCallID,
		ProviderPass:   currentProviderPass(stream),
		Usage:          usage,
	}); err != nil {
		return service.failStreamIfNonTerminalAtSource(stream, source, "unknown", err)
	}
	return nil
}

const subagentEmptyStopErrorText = "subagent returned empty response after tool result"

// handleSubagentEmptyStopAfterToolResult 保留给旧测试的兼容包装器。
func (service *Service) handleSubagentEmptyStopAfterToolResult(stream *ActiveStream, conversationID string, turnSeq int64, requestID string, modelCallID string, finishReason string, accumulatedText string) (bool, error) {
	return service.handleSubagentEmptyStopAfterToolResultAtSource(stream, handlerSourceForStream(stream), conversationID, turnSeq, requestID, modelCallID, finishReason, accumulatedText)
}

func (service *Service) handleSubagentEmptyStopAfterToolResultAtSource(stream *ActiveStream, source streamSource, conversationID string, turnSeq int64, requestID string, modelCallID string, finishReason string, accumulatedText string) (bool, error) {
	if stream == nil || strings.TrimSpace(finishReason) != "stop" || strings.TrimSpace(accumulatedText) != "" {
		return false, nil
	}
	if !source.bound {
		return true, errStreamSourceSuperseded
	}
	conversation, _, _, err := service.snapshotCheckpointConversation(stream)
	if err != nil {
		return true, err
	}
	if conversation == nil || !isChildConversationSubagentTypeName(conversation.SubagentTypeName) || !currentTurnHasToolResult(conversation, turnSeq) {
		return false, nil
	}
	if currentTurnHasPromptContextSource(conversation, turnSeq, promptContextSourceSubagentEmptyStopRecovery) {
		service.setTurnPhase(stream, TurnPhaseFailed)
		return true, service.failStreamAtSource(stream, source, "empty_response", errors.New(subagentEmptyStopErrorText))
	}
	context := newPromptContextReminder(promptContextSourceSubagentEmptyStopRecovery, subagentEmptyStopRecoveryText())
	if _, err := service.appendConversationEntriesAtSource(stream, source, conversationID, []HistoryEntry{
		newPromptContextEntry(turnSeq, requestID, context),
	}); err != nil {
		return true, err
	}
	if err := service.syncSummaryCarryForwardAtSource(stream, source, requestID, modelCallID); err != nil {
		return true, err
	}
	if err := service.publishCheckpointAtSource(stream, source, conversationID); err != nil {
		return true, err
	}
	if err := service.requestProviderActionAtSource(stream, source, providerActionResume); err != nil {
		return true, err
	}
	// Current model call (empty stop) completed, recovery prompt injected, next pass will start
	service.recordModelCallFinal(stream, "succeeded")
	return true, nil
}

func subagentEmptyStopRecoveryText() string {
	return "During this subagent turn, a prior provider pass stopped after tool results without visible assistant output. Continue from the latest tool result and return a concise investigation result for the parent. Only call another allowed read-only tool if necessary."
}

func currentTurnHasToolResult(conversation *ConversationFile, turnSeq int64) bool {
	if conversation == nil || turnSeq <= 0 {
		return false
	}
	for _, entry := range conversation.Entries {
		if entry.TurnSeq == turnSeq && strings.TrimSpace(entry.Kind) == "tool_result" {
			return true
		}
	}
	return false
}

func currentTurnHasPromptContextSource(conversation *ConversationFile, turnSeq int64, source string) bool {
	if conversation == nil || turnSeq <= 0 || strings.TrimSpace(source) == "" {
		return false
	}
	for _, entry := range conversation.Entries {
		if entry.TurnSeq != turnSeq || strings.TrimSpace(entry.Kind) != "prompt_context" {
			continue
		}
		var payload promptContextEntryPayload
		if err := json.Unmarshal(entry.Payload, &payload); err != nil {
			continue
		}
		if strings.TrimSpace(payload.Source) == strings.TrimSpace(source) {
			return true
		}
	}
	return false
}

func hasPendingAwaitingUserInteraction(stream *ActiveStream) bool {
	if stream == nil {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	for key, pending := range stream.PendingInteractions {
		if !pendingInteractionIsCurrentLocked(stream, key) {
			continue
		}
		if !shouldAutoResumeAfterInteraction(pending) {
			return true
		}
	}
	return false
}

func providerTimerKey(kind streamTimerKind, execID string) string {
	if strings.TrimSpace(execID) == "" {
		return string(kind)
	}
	return string(kind) + ":" + strings.TrimSpace(execID)
}

func (service *Service) scheduleStreamTimer(stream *ActiveStream, key string, delay time.Duration, kind streamTimerKind, execID string, messageID uint32, reason string) {
	if stream == nil || strings.TrimSpace(key) == "" {
		return
	}
	stream.mu.Lock()
	if stream.commandSupersededLocked() {
		// 旧命令不得为新一代登记定时器令牌。
		stream.mu.Unlock()
		return
	}
	if stream.TimerTokens == nil {
		stream.TimerTokens = make(map[string]uint64)
	}
	stream.NextTimerToken++
	token := stream.NextTimerToken
	stream.TimerTokens[key] = token
	// 调度时固定来源代次：定时器触发后沿用该代次投递，不临时读取新代号。
	source := boundStreamSource(stream.Generation)
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()

	go func() {
		if delay > 0 {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			<-timer.C
		}
		if err := service.postStreamCommandAsync(stream, streamCommand{
			Kind:   streamCommandTimerFired,
			source: source,
			Timer: &streamTimerEvent{
				Key:       key,
				Kind:      kind,
				Token:     token,
				ExecID:    strings.TrimSpace(execID),
				MessageID: messageID,
				Reason:    strings.TrimSpace(reason),
			},
		}); err != nil && !errors.Is(err, errProviderLoopInterrupted) {
			log.Printf("forwarder timer post failed request_id=%s key=%s err=%v", strings.TrimSpace(stream.RequestID), strings.TrimSpace(key), err)
		}
	}()
}

func timerEventMatches(stream *ActiveStream, payload *streamTimerEvent) bool {
	if stream == nil || payload == nil || strings.TrimSpace(payload.Key) == "" {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.TimerTokens[payload.Key] == payload.Token
}

func clearStreamTimer(stream *ActiveStream, key string) {
	if stream == nil || strings.TrimSpace(key) == "" {
		return
	}
	stream.mu.Lock()
	// 已被换代的旧命令不得删除新一代的同名定时器令牌。
	if !stream.commandSupersededLocked() {
		delete(stream.TimerTokens, key)
		stream.UpdatedAt = time.Now().UTC()
	}
	stream.mu.Unlock()
}

// handleTimerEvent 保留给旧测试的兼容包装器。
func (service *Service) handleTimerEvent(stream *ActiveStream, payload *streamTimerEvent) error {
	return service.handleTimerEventAtSource(stream, handlerSourceForStream(stream), payload)
}

func (service *Service) handleTimerEventAtSource(stream *ActiveStream, source streamSource, payload *streamTimerEvent) error {
	if stream == nil || payload == nil {
		return nil
	}
	if !source.bound {
		return errStreamSourceSuperseded
	}
	// 令牌比较与删除必须与代次校验在同一个临界区内完成。
	if !claimStreamTimer(stream, payload) {
		return nil
	}
	service.notifyCommandStage(commandStageTimerValidated, stream)

	switch payload.Kind {
	case streamTimerProviderResume:
		stream.mu.Lock()
		if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
			stream.mu.Unlock()
			return errStreamSourceSuperseded
		}
		providerActive := stream.ProviderActive
		action := stream.PendingProviderAction
		status := stream.Status
		stream.mu.Unlock()
		if providerActive || isTerminalStreamStatus(status) || action != providerActionResume || pendingBridgeCount(stream) > 0 {
			return nil
		}
		return service.driveProviderAtSource(stream, source)
	case streamTimerNonStreamingRecovery:
		current, ok := snapshotPendingExec(stream, payload.ExecID)
		if !ok || current.MessageID != payload.MessageID || current.StreamState != "transport_closed" {
			return nil
		}
		return service.recoverNonStreamingExecAfterStreamCloseAtSource(stream, source, current)
	case streamTimerShellForeground:
		return service.recoverShellWithoutTerminalIfNeededAtSource(stream, source, payload.ExecID, payload.MessageID, shellRecoveryReasonForegroundDeadline)
	case streamTimerShellTransportClose:
		current, status, found := snapshotPendingExecWithStatus(stream, payload.ExecID)
		if !found || current.MessageID != payload.MessageID || current.StreamState != "transport_closed" || isTerminalStreamStatus(status) {
			return nil
		}
		return service.recoverShellWithoutTerminalAtSource(stream, source, current, shellRecoveryReasonTransportClosed)
	case streamTimerCheckpointBlobs:
		return service.handleCheckpointBlobTimeoutAtSource(stream, source)
	case streamTimerOrphanCancel:
		stream.mu.Lock()
		subscriberCount := len(stream.Subscribers)
		status := stream.Status
		stream.mu.Unlock()
		if subscriberCount > 0 || isTerminalStreamStatus(status) {
			return nil
		}
		// 孤立订阅取消继承定时器的原代次与对象身份：换代或删除后不得取消新一轮。
		return service.handleCancelIntent(InboundIntent{
			Kind:                  "cancel",
			RequestID:             stream.RequestID,
			CancelReason:          firstNonEmpty(payload.Reason, "[canceled] RunSSE client disconnected"),
			CancelOrigin:          cancelSourceDisconnect,
			streamGeneration:      source.generation,
			streamGenerationBound: source.bound,
			expectedStream:        stream,
		})
	default:
		return nil
	}
}

func (service *Service) scheduleOrphanCancelActor(expected *ActiveStream, reason string) bool {
	if service == nil || service.broker == nil || expected == nil {
		return false
	}
	if !service.broker.expectedRegistered(expected) {
		return false
	}
	expected.mu.Lock()
	if expected.Detached {
		expected.mu.Unlock()
		return false
	}
	// 在判定孤立的同一临界区内固定来源代次，入队时沿用，不临时取新代号。
	orphanSource := boundStreamSource(expected.Generation)
	placeholder := strings.TrimSpace(expected.ConversationID) == "" &&
		!expected.ProviderActive &&
		currentPendingExecCountLocked(expected) == 0 &&
		currentPendingInteractionCountLocked(expected) == 0 &&
		len(expected.Backlog) == 0
	terminal := isTerminalStreamStatus(expected.Status)
	expected.mu.Unlock()
	if placeholder || terminal {
		return false
	}
	if err := service.postStreamCommandAsync(expected, streamCommand{
		Kind:   streamCommandMaybeOrphaned,
		source: orphanSource,
		Reason: firstNonEmpty(strings.TrimSpace(reason), "[canceled] RunSSE client disconnected"),
	}); err != nil {
		return false
	}
	return true
}

func (service *Service) cancelOtherConversationActors(ctx context.Context, conversationID string, keepRequestID string, reason string) {
	service.cancelOtherConversationActorsForModel(ctx, conversationID, keepRequestID, reason, "")
}

// cancelOtherConversationActorsForModel 取消同会话其他在途请求。newModelID 是触发取消的新 run 的模型，
// 用来区分“同渠道的新请求取代”（request_superseded）与“真的换了渠道”（channel_switch）；为空时一律 request_superseded。
func (service *Service) cancelOtherConversationActorsForModel(ctx context.Context, conversationID string, keepRequestID string, reason string, newModelID string) {
	normalizedConversationID := strings.TrimSpace(conversationID)
	if service == nil || service.broker == nil || normalizedConversationID == "" {
		return
	}
	normalizedKeepRequestID := strings.TrimSpace(keepRequestID)
	newPlannedChannelID, newPlannedResolved := "", false
	for _, requestID := range service.broker.OtherConversationRequestIDs(normalizedConversationID, normalizedKeepRequestID) {
		// 候选枚举不构成最终授权：按 §3.2 先在 broker 读锁取 expected 指针并释放，
		// 再仅持 expected 流锁做一次最终目标捕获（未 Detached、原目标会话、非 keep、
		// 非终态且有在途工作），同时固定该对象的来源代次；之后不再重新捕获。
		expected, ok := service.broker.Get(requestID)
		if !ok || expected == nil {
			continue
		}
		expected.mu.Lock()
		terminalPhase := expected.Phase == TurnPhaseCanceled || expected.Phase == TurnPhaseCompleted || expected.Phase == TurnPhaseFailed
		if expected.Detached ||
			strings.TrimSpace(expected.ConversationID) != normalizedConversationID ||
			strings.TrimSpace(expected.RequestID) == normalizedKeepRequestID ||
			isTerminalStreamStatus(expected.Status) ||
			terminalPhase ||
			!streamHasInFlightWorkLocked(expected) {
			expected.mu.Unlock()
			continue
		}
		source := boundStreamSource(expected.Generation)
		expected.mu.Unlock()
		// 仅由同会话新 run 触发：来源是 request_superseded，或在新旧渠道都能确认且不同时为 channel_switch。
		if !newPlannedResolved {
			newPlannedChannelID, newPlannedResolved = service.plannedChannelIDForModel(newModelID), true
		}
		origin := service.supersedeCancelSource(expected, newPlannedChannelID)
		command := streamCommand{
			Kind: streamCommandCancel,
			Intent: InboundIntent{
				Kind:           "cancel",
				RequestID:      requestID,
				ConversationID: normalizedConversationID,
				CancelReason:   reason,
				CancelOrigin:   origin,
			},
			source: source,
			// 入队成功时才提交取消来源（同一 stream.mu 临界区）；ctx.Err/actor done 拒绝不提交。
			enqueueCancelSource: origin,
		}
		// 最终快照已完成（expected 与 source 均已固定），在入队之前于锁外调用测试 stage。
		service.notifyCancelTargetCaptured(expected, source)
		// 取消命令必须先入队（调用方取消也不丢失），入队后再按请求 ctx 有界等待；
		// 只投递到捕获的 expected，删除/换代由 D-01 来源校验拒绝。
		if err := service.postStreamCommandWaitContextEnqueue(ctx, expected, command); err != nil &&
			!errors.Is(err, errProviderLoopInterrupted) &&
			!errors.Is(err, errStreamSourceSuperseded) &&
			!errors.Is(err, context.Canceled) &&
			!errors.Is(err, context.DeadlineExceeded) {
			log.Printf("forwarder cancel superseded stream failed request_id=%s err=%v", strings.TrimSpace(requestID), err)
		}
	}
}

func streamHasInFlightWork(stream *ActiveStream) bool {
	if stream == nil {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return streamHasInFlightWorkLocked(stream)
}

// streamHasInFlightWorkLocked 要求调用方持有 stream.mu。
func streamHasInFlightWorkLocked(stream *ActiveStream) bool {
	if stream == nil {
		return false
	}
	if isTerminalStreamStatus(stream.Status) {
		return false
	}
	if stream.ProviderActive {
		return true
	}
	if stream.Phase != "" && stream.Phase != TurnPhaseIdle {
		return true
	}
	if stream.PendingProviderAction != providerActionNone {
		return true
	}
	return currentPendingExecCountLocked(stream) > 0 || currentPendingInteractionCountLocked(stream) > 0
}

func (service *Service) setTurnPhase(stream *ActiveStream, phase TurnPhase) {
	_ = service.setTurnPhaseAtGeneration(stream, phase, 0, false)
}

// setTurnPhaseAtGeneration 在同一个 stream.mu 临界区内校验代次并写 phase。
func (service *Service) setTurnPhaseAtGeneration(stream *ActiveStream, phase TurnPhase, generation uint64, bound bool) bool {
	if stream == nil {
		return false
	}
	stream.mu.Lock()
	if generationRejectsLocked(stream, generation, bound) {
		stream.mu.Unlock()
		return false
	}
	stream.Phase = phase
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	return true
}

func rememberPendingProviderCompletion(stream *ActiveStream, completion pendingTurnCompletion) {
	if stream == nil {
		return
	}
	stream.mu.Lock()
	if !stream.commandSupersededLocked() {
		copy := mergePendingProviderCompletion(stream.PendingProviderCompletion, completion)
		stream.PendingProviderCompletion = &copy
		stream.UpdatedAt = time.Now().UTC()
	}
	stream.mu.Unlock()
}

func mergePendingProviderCompletion(existing *pendingTurnCompletion, incoming pendingTurnCompletion) pendingTurnCompletion {
	if existing == nil {
		if incoming.Disposition == completionDispositionNone {
			incoming.Disposition = completionDispositionCompleteAfterExternal
		}
		return incoming
	}
	merged := *existing
	if merged.ConversationID == "" && incoming.ConversationID != "" {
		merged.ConversationID = incoming.ConversationID
	}
	if merged.RequestID == "" && incoming.RequestID != "" {
		merged.RequestID = incoming.RequestID
	}
	if merged.TurnSeq <= 0 && incoming.TurnSeq > 0 {
		merged.TurnSeq = incoming.TurnSeq
	}
	if strings.TrimSpace(merged.ModelCallID) == "" && strings.TrimSpace(incoming.ModelCallID) != "" {
		merged.ModelCallID = incoming.ModelCallID
	}
	if merged.ProviderPass == 0 && incoming.ProviderPass != 0 {
		merged.ProviderPass = incoming.ProviderPass
	}
	if incoming.Usage.hasAny() {
		merged.Usage = incoming.Usage
	}
	merged.Disposition = mergeCompletionDisposition(merged.Disposition, incoming.Disposition)
	return merged
}

func mergeCompletionDisposition(existing pendingCompletionDisposition, incoming pendingCompletionDisposition) pendingCompletionDisposition {
	if existing == completionDispositionCompleteAfterExternal || incoming == completionDispositionCompleteAfterExternal {
		return completionDispositionCompleteAfterExternal
	}
	if existing == completionDispositionResumeAfterExternal || incoming == completionDispositionResumeAfterExternal {
		return completionDispositionResumeAfterExternal
	}
	return completionDispositionCompleteAfterExternal
}

func completionDispositionForExternalResults(finishReason string, forceComplete bool, hadToolInvocation bool) pendingCompletionDisposition {
	if forceComplete {
		return completionDispositionCompleteAfterExternal
	}
	// Some providers may report end_turn even after emitting a valid tool_use block.
	if hadToolInvocation || shouldResumeAfterToolResults(finishReason) {
		return completionDispositionResumeAfterExternal
	}
	return completionDispositionCompleteAfterExternal
}

func clearPendingProviderCompletion(stream *ActiveStream) {
	_ = clearPendingProviderCompletionAtGeneration(stream, 0, false)
}

// clearPendingProviderCompletionAtGeneration 在同一个 stream.mu 临界区内校验代次并清理待完成状态。
func clearPendingProviderCompletionAtGeneration(stream *ActiveStream, generation uint64, bound bool) bool {
	if stream == nil {
		return false
	}
	stream.mu.Lock()
	if generationRejectsLocked(stream, generation, bound) {
		stream.mu.Unlock()
		return false
	}
	stream.PendingProviderCompletion = nil
	stream.UpdatedAt = time.Now().UTC()
	stream.mu.Unlock()
	return true
}
