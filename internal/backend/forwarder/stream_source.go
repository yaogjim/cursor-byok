package forwarder

import (
	"errors"
	"strings"
	"time"
)

// 本文件实现“命令来源代次”：同一 request_id 可以在旧命令仍在执行时开始新一代
// （broker.OpenStream 在处理器队列之外换代）。因此代次不能只在入口检查，
// 必须在真正修改流状态、写入历史或发布事件的同一个 stream.mu 临界区内再次校验。
//
// 设计：
//   - 每个命令的来源代次在入队/调度时固定（streamCommandEnvelope.generation，
//     异步任务在启动或调度时捕获 streamSource，回调投递时沿用，不临时取新代号；代号 0 合法）。
//   - actor 在执行命令前，于 stream.mu 内复核代次并登记“当前命令来源”
//     （ActorCommandActive/ActorCommandGeneration），命令结束后清除。
//   - 所有写入类原语（追加历史、发布事件、终态、相位、检查点、定时器）在各自的临界区内
//     调用 commandSupersededLocked 判断：登记的命令来源已不是流的当前代次时，拒绝写入并返回
//     errStreamSourceSuperseded，调用链据此中止后续步骤，而不是把“未应用”当作成功继续。
//   - 不让 OpenStream 等待旧处理器（避免处理器等待同步回调它的旧模型、或同会话两个处理器
//     互相等待取消形成死锁）；锁序保持 broker.mu → stream.mu，不持流锁回调 broker。

// errStreamSourceSuperseded 表示命令在执行中途发现自己的来源代次已被新一轮取代：
// 其后续写入必须被丢弃。actor 把它折叠为 supersededCommandResult，不当作失败处理。
var errStreamSourceSuperseded = errors.New("stream command source superseded by newer generation")

// streamSource 是命令来源的只读凭据：流对象在创建时已绑定，这里只记录固定下来的代次。
type streamSource struct {
	generation uint64
	bound      bool
}

func boundStreamSource(generation uint64) streamSource {
	return streamSource{generation: generation, bound: true}
}

// matchesLocked 在持有 stream.mu 时判断流是否仍处于该来源代次；未绑定的来源恒为真。
func (source streamSource) matchesLocked(stream *ActiveStream) bool {
	if stream == nil || stream.Detached {
		return false
	}
	if !source.bound {
		return true
	}
	return stream.Generation == source.generation
}

// live 判断流是否仍处于该来源代次（自行加锁）。
func (source streamSource) live(stream *ActiveStream) bool {
	if stream == nil {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return source.matchesLocked(stream)
}

// commandSupersededLocked 在持有 stream.mu 时判断 actor 正在执行的命令是否已被换代取代。
// 没有登记命令（非 actor 路径或直接调用 handler 的单元测试）时恒为 false，保持原行为。
func (stream *ActiveStream) commandSupersededLocked() bool {
	if stream == nil {
		return false
	}
	if stream.Detached {
		return true
	}
	return stream.ActorCommandActive && stream.ActorCommandGeneration != stream.Generation
}

// generationRejectsLocked 统一“显式绑定代次”与“当前 actor 命令来源”两种校验。
func generationRejectsLocked(stream *ActiveStream, generation uint64, bound bool) bool {
	if stream == nil || stream.Detached {
		return true
	}
	if bound {
		return stream.Generation != generation
	}
	return stream.commandSupersededLocked()
}

// sourceRejectsLocked 按显式捕获的来源代次校验；未绑定来源时退回当前 actor 命令来源校验。
// 同一写入原语既可能运行在 actor 命令内，也可能运行在已捕获来源代次的异步任务（压缩摘要）中，
// 后者不能用“当前 actor 命令”判定，否则会被新一轮命令误认为仍属当前代次。
func sourceRejectsLocked(stream *ActiveStream, source streamSource) bool {
	if stream == nil || stream.Detached {
		return true
	}
	if source.bound {
		return stream.Generation != source.generation
	}
	return stream.commandSupersededLocked()
}

// streamCommandSuperseded 判断 actor 当前命令是否已被换代取代（自行加锁）。
func streamCommandSuperseded(stream *ActiveStream) bool {
	if stream == nil {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.commandSupersededLocked()
}

// intentStreamSource 为入站 handler 取得固定来源：actor 注入的绑定代次优先，
// 直接调用 handler 的旧测试退回当前 actor 命令来源或流当前代次（兼容路径）。
func intentStreamSource(intent InboundIntent, stream *ActiveStream) streamSource {
	if intent.streamGenerationBound {
		return boundStreamSource(intent.streamGeneration)
	}
	return handlerSourceForStream(stream)
}

// failIfSourceSuperseded 在重新加锁时复核固定来源、Detached 与 actor 命令来源。
func failIfSourceSuperseded(stream *ActiveStream, source streamSource) error {
	if stream == nil || !source.bound {
		return errStreamSourceSuperseded
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if sourceRejectsLocked(stream, source) || stream.commandSupersededLocked() {
		return errStreamSourceSuperseded
	}
	return nil
}

// failIfCommandSuperseded 在两个写入步骤之间作为廉价闸门：已换代则中止后续步骤。
func failIfCommandSuperseded(stream *ActiveStream) error {
	if streamCommandSuperseded(stream) {
		return errStreamSourceSuperseded
	}
	return nil
}

// beginActorCommand 在 stream.mu 内复核来源代次并登记当前命令来源。
// 返回 false 表示命令在出队后已被换代，调用方必须丢弃命令。
func beginActorCommand(stream *ActiveStream, generation uint64) bool {
	if stream == nil {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.Detached || stream.Generation != generation {
		return false
	}
	stream.ActorCommandActive = true
	stream.ActorCommandGeneration = generation
	return true
}

// endActorCommand 清除当前命令来源。
func endActorCommand(stream *ActiveStream) {
	if stream == nil {
		return
	}
	stream.mu.Lock()
	stream.ActorCommandActive = false
	stream.ActorCommandGeneration = 0
	stream.mu.Unlock()
}

// claimStreamTimer 在同一个临界区内完成“来源代次 + 令牌比较 + 删除令牌”，
// 防止旧命令比较令牌通过后、删除前换代，误删新一代同名定时器。
func claimStreamTimer(stream *ActiveStream, payload *streamTimerEvent) bool {
	if stream == nil || payload == nil || strings.TrimSpace(payload.Key) == "" {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.commandSupersededLocked() {
		return false
	}
	if stream.TimerTokens[payload.Key] != payload.Token {
		return false
	}
	delete(stream.TimerTokens, payload.Key)
	stream.UpdatedAt = time.Now().UTC()
	return true
}

// actorCommandSource 返回 actor 正在执行的命令的来源代次；没有登记命令来源时返回未绑定来源。
func actorCommandSource(stream *ActiveStream) streamSource {
	if stream == nil {
		return streamSource{}
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if !stream.ActorCommandActive {
		return streamSource{}
	}
	return boundStreamSource(stream.ActorCommandGeneration)
}

// handlerSourceForStream 在生产 actor 命令内返回已登记的固定来源；
// 仅在直接调用 handler 的旧单元测试（没有 actor 登记）中退回当前流代次，
// 作为兼容路径，不构成生产新入口。
func handlerSourceForStream(stream *ActiveStream) streamSource {
	if stream == nil {
		return streamSource{}
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return handlerSourceLocked(stream)
}

// handlerSourceLocked 在已持有 stream.mu 时固定当前命令来源，供同锁读取 plan/token 的入口使用。
func handlerSourceLocked(stream *ActiveStream) streamSource {
	if stream == nil || stream.Detached {
		return streamSource{}
	}
	if stream.ActorCommandActive {
		return boundStreamSource(stream.ActorCommandGeneration)
	}
	return boundStreamSource(stream.Generation)
}

// sourceIdentitySnapshot 在 stream.mu 内按固定来源复核代次并读取标识字段。
func sourceIdentitySnapshot(stream *ActiveStream, source streamSource) (requestID string, conversationID string, turnSeq int64, modelCallID string, ok bool) {
	if stream == nil || !source.bound {
		return "", "", 0, "", false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if sourceRejectsLocked(stream, source) {
		return "", "", 0, "", false
	}
	return stream.RequestID, stream.ConversationID, stream.TurnSeq, stream.CurrentModelCallID, true
}

// streamCommandIdentitySnapshot 在 stream.mu 内复核当前命令来源代次并读取固定标识。
// ok=false 表示命令已被换代取代，调用方必须中止后续步骤而不是继续使用新一代字段。
func streamCommandIdentitySnapshot(stream *ActiveStream) (requestID string, conversationID string, turnSeq int64, modelCallID string, ok bool) {
	if stream == nil {
		return "", "", 0, "", false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.commandSupersededLocked() {
		return "", "", 0, "", false
	}
	return stream.RequestID, stream.ConversationID, stream.TurnSeq, stream.CurrentModelCallID, true
}

// streamSourceIdentitySnapshot 在 stream.mu 内校验来源代次并读取固定标识。
// ok=false 表示来源已被换代取代，旧异步任务不得继续读取流字段或写诊断日志。
func streamSourceIdentitySnapshot(stream *ActiveStream, source streamSource) (requestID string, conversationID string, ok bool) {
	if stream == nil {
		return "", "", false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if sourceRejectsLocked(stream, source) {
		return "", "", false
	}
	return stream.RequestID, stream.ConversationID, true
}

// streamIdentitySnapshot 在 stream.mu 内读取流的标识字段；OpenStream 换代会重写这些字段，
// 不持锁读取会与之产生数据竞态。
func streamIdentitySnapshot(stream *ActiveStream) (requestID string, conversationID string, turnSeq int64, modelCallID string) {
	if stream == nil {
		return "", "", 0, ""
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.RequestID, stream.ConversationID, stream.TurnSeq, stream.CurrentModelCallID
}
