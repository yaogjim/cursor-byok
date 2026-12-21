package forwarder

import "sync/atomic"

// 本文件只提供测试同步点（test seam）：生产路径从不注入，调用开销为一次原子读取。
// 它们让测试能在“命令已出队但尚未首次代次比较”以及“命令已通过入口检查后、写入前”的
// 精确位置暂停旧轮命令，用实例级通道控制放行，而不是依赖固定休眠推断执行顺序。

// 处理阶段名称：与 notifyCommandStage 的调用点一一对应。
const (
	// commandStageProviderTokenPassed：handleProviderEvent 已通过 provider 令牌校验，尚未应用事件。
	commandStageProviderTokenPassed = "provider_token_passed"
	// commandStageExecPendingSelected：handleExecResult 已选中待处理 exec，尚未应用结果。
	commandStageExecPendingSelected = "exec_pending_selected"
	// commandStageExecObservation：handleExecResult 已通过选中后的首次代次校验，尚未把 shell 观察结果写入流状态。
	commandStageExecObservation = "exec_observation"
	// commandStageExecBeforeRegistration：handleToolInvocation 已打开 exec 桥，尚未在锁内复核代次并登记待处理项/子任务记录。
	commandStageExecBeforeRegistration = "exec_before_registration"
	// commandStageExecControlPendingSelected：handleExecControl 已选中待处理 exec，尚未应用控制消息。
	commandStageExecControlPendingSelected = "exec_control_pending_selected"
	// commandStageInteractionPendingSelected：handleInteractionResult 已选中待处理交互，尚未应用响应。
	commandStageInteractionPendingSelected = "interaction_pending_selected"
	// commandStageMetadataSnapshotRead：handleMetadataIntent 已按当前轮次快照构造条目，尚未写入。
	commandStageMetadataSnapshotRead = "metadata_snapshot_read"
	// commandStageTimerValidated：handleTimerEvent 已通过定时器令牌校验并清除令牌，尚未执行动作。
	commandStageTimerValidated = "timer_validated"
	// commandStageRunBeforePersist：handleRunIntent 已完成 bootstrap/rewind 构造，尚未执行首次存储写入。
	commandStageRunBeforePersist = "run_before_persist"
	// commandStageExecResultSelectionFailedBeforeRecovery：exec_result 首次目标选择失败或无可用流后，尚未调用迟到恢复。
	commandStageExecResultSelectionFailedBeforeRecovery = "exec_result_selection_failed_before_recovery"
	// commandStageExecResultInterruptedBeforeRecovery：exec_result 投递后 actor 中断，尚未调用迟到恢复。
	commandStageExecResultInterruptedBeforeRecovery = "exec_result_interrupted_before_recovery"
	// commandStageSubagentRecoveryCommitted：子任务迟到结果已完成 durable 父历史提交，尚未刷新活跃流镜像。
	commandStageSubagentRecoveryCommitted = "subagent_recovery_committed"
	// commandStageSubagentRecoveryLegacyAfterLookup：兼容恢复入口已从 broker 取得流指针并释放 broker 锁，尚未获取流锁。
	commandStageSubagentRecoveryLegacyAfterLookup = "subagent_recovery_legacy_after_lookup"
	// commandStageAwaitShellTerminalFileRead：AwaitShell 已在流锁外读完终端文件，尚未重新加锁复核来源并写入后台 shell 状态。
	commandStageAwaitShellTerminalFileRead = "await_shell_terminal_file_read"
	// commandStageMailboxFullWait：取消/命令入队时 mailbox 已满，已释放 stream.mu，尚未等待重试。
	commandStageMailboxFullWait = "mailbox_full_wait"
)

// actorDequeueTestHookFunc 在 actor 收到信封之后、首次代次比较之前被调用。
type actorDequeueTestHookFunc func(*ActiveStream, streamCommand)

// commandStageTestHookFunc 在命令处理器内部的命名阶段被调用。
type commandStageTestHookFunc func(stage string, stream *ActiveStream)

func (service *Service) setActorDequeueTestHook(hook actorDequeueTestHookFunc) {
	if service == nil {
		return
	}
	if hook == nil {
		service.actorDequeueTestHook.Store(nil)
		return
	}
	service.actorDequeueTestHook.Store(&hook)
}

func (service *Service) setCommandStageTestHook(hook commandStageTestHookFunc) {
	if service == nil {
		return
	}
	if hook == nil {
		service.commandStageTestHook.Store(nil)
		return
	}
	service.commandStageTestHook.Store(&hook)
}

func (service *Service) notifyActorDequeue(stream *ActiveStream, command streamCommand) {
	if service == nil {
		return
	}
	if hook := service.actorDequeueTestHook.Load(); hook != nil {
		(*hook)(stream, command)
	}
}

func (service *Service) notifyCommandStage(stage string, stream *ActiveStream) {
	if service == nil {
		return
	}
	if hook := service.commandStageTestHook.Load(); hook != nil {
		(*hook)(stage, stream)
	}
}

// subscribeAfterLookupTestHook 仅由测试注入：Subscribe 已取得目标流指针、
// 尚未加流锁前暂停，用确定性交错验证目标退役/替换时的订阅行为。
var subscribeAfterLookupTestHook atomic.Pointer[func(*ActiveStream)]

// runSSEAfterUnsubscribeTestHook 仅由测试注入：RunSSE 断连清理已移除订阅、
// 尚未按目标安排孤儿取消/空闲移除前暂停，验证旧清理不操作替代流。
var runSSEAfterUnsubscribeTestHook atomic.Pointer[func(*ActiveStream)]

func setSubscribeAfterLookupTestHook(hook func(*ActiveStream)) {
	if hook == nil {
		subscribeAfterLookupTestHook.Store(nil)
		return
	}
	subscribeAfterLookupTestHook.Store(&hook)
}

func setRunSSEAfterUnsubscribeTestHook(hook func(*ActiveStream)) {
	if hook == nil {
		runSSEAfterUnsubscribeTestHook.Store(nil)
		return
	}
	runSSEAfterUnsubscribeTestHook.Store(&hook)
}

func notifySubscribeAfterLookup(stream *ActiveStream) {
	if hook := subscribeAfterLookupTestHook.Load(); hook != nil {
		(*hook)(stream)
	}
}

func notifyRunSSEAfterUnsubscribe(stream *ActiveStream) {
	if hook := runSSEAfterUnsubscribeTestHook.Load(); hook != nil {
		(*hook)(stream)
	}
}

// cancelTargetCapturedTestHookFunc 在跨请求取消已完成最终目标快照（expected 与 source 已固定）、
// 尚未把取消命令入队之前被调用；此时不持有 broker 或 stream 锁。
type cancelTargetCapturedTestHookFunc func(expected *ActiveStream, source streamSource)

func (service *Service) setCancelTargetCapturedTestHook(hook cancelTargetCapturedTestHookFunc) {
	if service == nil {
		return
	}
	if hook == nil {
		service.cancelTargetCapturedTestHook.Store(nil)
		return
	}
	service.cancelTargetCapturedTestHook.Store(&hook)
}

func (service *Service) notifyCancelTargetCaptured(expected *ActiveStream, source streamSource) {
	if service == nil {
		return
	}
	if hook := service.cancelTargetCapturedTestHook.Load(); hook != nil {
		(*hook)(expected, source)
	}
}
