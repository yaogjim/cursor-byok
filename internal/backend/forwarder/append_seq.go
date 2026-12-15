package forwarder

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"strings"
	"sync"
	"time"

	"cursor/gen/agentv1"

	"google.golang.org/protobuf/proto"
)

const (
	// appendSequenceRetention 决定单个 request_id 的序号状态空闲多久后被回收。
	appendSequenceRetention = 10 * time.Minute
	// appendSequenceRecordLimit 限制当前代次保留的已消费身份数量：
	// 长会话的 append 数量可达数千，只保留代次起点与最近若干条即可覆盖重传判定。
	appendSequenceRecordLimit = 8
)

// appendSequenceDisposition 是 append 序号门的判定结果。
type appendSequenceDisposition string

const (
	// appendSequenceAccepted 表示该序号按顺序获得执行权，调用方必须最终 Commit 或 Fail。
	appendSequenceAccepted appendSequenceDisposition = "accepted"
	// appendSequenceRestarted 表示同 request_id 用 seqno=1 携带新内容，属于合法重启。
	appendSequenceRestarted appendSequenceDisposition = "restarted"
	// appendSequenceDuplicate 表示当前代次内同序号同身份已经完整收口，只需 ack。
	appendSequenceDuplicate appendSequenceDisposition = "duplicate"
	// appendSequenceRecoverable 表示同序号同身份的用户回合已经落盘，但命令没有走到收口
	// （例如落盘后 checkpoint 发布或 provider 启动失败）。此时绝不能重写历史，
	// 只能在确认安全时复用已落盘数据恢复本轮 run。
	appendSequenceRecoverable appendSequenceDisposition = "recoverable"
	// appendSequenceStale 表示序号或内容已被越过，不能再执行。
	appendSequenceStale appendSequenceDisposition = "stale"
)

// appendSequenceIdentity 是完整解码后的一条入站消息身份。
// 同一客户端消息的重传必须得到完全相同的四元组；任一字段不同都视为不同消息，
// 从而把“重传”和“复用 request_id 的新回合”区分开。
type appendSequenceIdentity struct {
	RequestID      string
	ConversationID string
	MessageID      string
	Digest         string
}

func (identity appendSequenceIdentity) key() string {
	return strings.Join([]string{
		strings.TrimSpace(identity.RequestID),
		strings.TrimSpace(identity.ConversationID),
		strings.TrimSpace(identity.MessageID),
		strings.TrimSpace(identity.Digest),
	}, "\x00")
}

// tracked 判断身份是否足以参与幂等比较：没有摘要的身份不记账，保持旧的按序号语义。
func (identity appendSequenceIdentity) tracked() bool {
	return strings.TrimSpace(identity.Digest) != ""
}

// appendSequenceRecord 记录当前代次内某个序号被消费时的身份与落盘/收口结果。
type appendSequenceRecord struct {
	seq int64
	key string
	// committed 表示该序号对应的用户回合已经落盘。
	committed bool
	// completed 表示该序号对应的命令已经全程成功收口。
	completed bool
	// failed 表示该序号在落盘之后失败（例如 checkpoint 发布或 provider 启动失败）。
	failed bool
	// turnSeq 是该序号实际落盘到的真实 turn 序号；0 表示没有登记过落盘。
	// 恢复时必须用它核对落盘 turn，不能只凭 request_id / conversation_id 判断。
	turnSeq int64
}

type appendSequenceTracker struct {
	mu     sync.Mutex
	states map[string]*appendSequenceState
}

type appendSequenceState struct {
	mu         sync.Mutex
	next       int64
	processing bool
	pending    appendSequenceIdentity
	generation int64
	// holding 记录当前持有执行权（或恢复权）的序号；0 表示没有持有者。
	// 执行权从 Acquire 一直保留到真实收口（Commit/Complete/Fail），
	// 因此新一代次只可能在上一代次真正收口之后开始。
	holding int64
	// persistedTurn 是当前持票人实际落盘到的 turn 序号；0 表示尚未落盘。
	// 恢复路径必须把它与磁盘上的落盘 turn 精确比对，避免恢复错的回合。
	persistedTurn int64
	records       []appendSequenceRecord
	ready         chan struct{}
	updatedAt     time.Time
}

type appendSequenceTicket struct {
	state *appendSequenceState
	seq   int64
	// generation 是取票时的代次快照：过期代次的票绝不允许结算新代次。
	generation int64
}

func newAppendSequenceTracker() *appendSequenceTracker {
	return &appendSequenceTracker{
		states: make(map[string]*appendSequenceState),
	}
}

// Acquire 在序号门前排队并返回判定：
//   - accepted / restarted：调用方获得执行权，直到真实收口前一直持有：
//     Persisted 只登记落盘事实，Complete（成功）或 Fail（未落盘/落盘后失败）才释放；
//   - recoverable：同身份的用户回合已经落盘但未收口。恢复同样持有同一把门，
//     同一时刻只可能有一个重传获得恢复权，避免并发重传重复启动；
//   - duplicate / stale：调用方只需 ack，不得 OpenStream、取消其他请求或落盘。
func (tracker *appendSequenceTracker) Acquire(ctx context.Context, requestID string, appendSeq int64, identity appendSequenceIdentity) (appendSequenceTicket, appendSequenceDisposition, error) {
	if tracker == nil || strings.TrimSpace(requestID) == "" || appendSeq <= 0 {
		return appendSequenceTicket{}, appendSequenceAccepted, nil
	}
	requestID = strings.TrimSpace(requestID)
	identity.RequestID = requestID
	state := tracker.state(requestID)
	disposition, generation, err := state.acquire(ctx, requestID, appendSeq, identity)
	if err != nil {
		return appendSequenceTicket{}, disposition, err
	}
	switch disposition {
	case appendSequenceDuplicate, appendSequenceStale:
		return appendSequenceTicket{}, disposition, nil
	default:
		// accepted / restarted / recoverable 都返回带代次的句柄：
		// 恢复权也由这个句柄归还，避免并发重传同时恢复。
		return appendSequenceTicket{state: state, seq: appendSeq, generation: generation}, disposition, nil
	}
}

// Skip 推进一条永远不会提交的序号（例如无法解码的载荷），
// 避免该 request 的后续 append 永久等待缺号。
// 跳过同样必须按序等待：前序序号仍在执行或有缺号时先等待，不能把跳过操作直接丢掉。
func (tracker *appendSequenceTracker) Skip(ctx context.Context, requestID string, appendSeq int64) {
	if tracker == nil || strings.TrimSpace(requestID) == "" || appendSeq <= 0 {
		return
	}
	tracker.state(strings.TrimSpace(requestID)).skip(ctx, appendSeq)
}

func (tracker *appendSequenceTracker) state(requestID string) *appendSequenceState {
	now := time.Now().UTC()
	cutoff := now.Add(-appendSequenceRetention)

	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	for key, state := range tracker.states {
		if state == nil || state.expired(cutoff) {
			delete(tracker.states, key)
		}
	}
	if state, ok := tracker.states[requestID]; ok && state != nil {
		state.touch(now)
		return state
	}
	state := &appendSequenceState{
		next:      1,
		ready:     make(chan struct{}),
		updatedAt: now,
	}
	tracker.states[requestID] = state
	return state
}

func (state *appendSequenceState) acquire(ctx context.Context, requestID string, appendSeq int64, identity appendSequenceIdentity) (appendSequenceDisposition, int64, error) {
	for {
		state.mu.Lock()
		now := time.Now().UTC()
		if state.next <= 0 {
			state.next = 1
		}
		if state.ready == nil {
			state.ready = make(chan struct{})
		}
		state.updatedAt = now

		if appendSeq < state.next {
			record, found := state.recordLocked(appendSeq)
			matches := found && record.key == identity.key()
			switch {
			case matches && record.completed:
				// 当前代次内同序号同身份已经完整收口：这是重传，不是新回合。
				state.mu.Unlock()
				return appendSequenceDuplicate, 0, nil
			case matches && record.failed && !state.processing:
				// 已落盘但上一轮在落盘之后失败：恢复必须持有同一把门，
				// 保证同一时刻只有一个重传能去恢复，不会重复启动。
				// 同时把真实落盘 turn 交给恢复方，用于精确核对落盘记录。
				generation := state.holdLocked(appendSeq, identity)
				state.persistedTurn = record.turnSeq
				state.mu.Unlock()
				return appendSequenceRecoverable, generation, nil
			case matches && record.failed:
				// 另一个重传已经在恢复：排队等它收口后再判定。
				ready := state.ready
				state.mu.Unlock()
				select {
				case <-ctx.Done():
					return "", 0, ctx.Err()
				case <-ready:
				}
			case matches && record.committed:
				// 已落盘、命令仍在推进中：重传只 ack，不得抢着恢复或重复执行。
				state.mu.Unlock()
				return appendSequenceDuplicate, 0, nil
			case matches && !record.committed && appendSeq == state.next-1 && !state.processing:
				// 上一次同身份执行未落盘（写失败）：允许重试同一序号。
				state.next = appendSeq
				generation := state.holdLocked(appendSeq, identity)
				state.mu.Unlock()
				return appendSequenceAccepted, generation, nil
			case !matches && appendSeq == 1 && !state.processing:
				// 新内容复用 append_seqno=1：Cursor 换回合的合法重启，开新代次。
				previousNext := state.next
				generation := state.beginGenerationLocked(appendSeq, identity)
				state.mu.Unlock()
				log.Printf("forwarder restarted append sequence request_id=%s previous_next=%d append_seqno=1 generation=%d", requestID, previousNext, generation)
				return appendSequenceRestarted, generation, nil
			case !matches && appendSeq == 1:
				// 新内容的重启必须等前序真正收口，避免与在飞命令交错。
				ready := state.ready
				state.mu.Unlock()
				select {
				case <-ctx.Done():
					return "", 0, ctx.Err()
				case <-ready:
				}
			default:
				// 低于 next 且身份不同（含缺号回退）保持 stale，不重新派发。
				state.mu.Unlock()
				return appendSequenceStale, 0, nil
			}
			continue
		}

		if appendSeq == state.next && !state.processing {
			generation := state.holdLocked(appendSeq, identity)
			state.mu.Unlock()
			return appendSequenceAccepted, generation, nil
		}

		// 序号超前或前序仍在执行（含持有执行权但尚未收口）：等前序收口后重新判定。
		ready := state.ready
		state.mu.Unlock()
		select {
		case <-ctx.Done():
			return "", 0, ctx.Err()
		case <-ready:
		}
	}
}

// Persisted 表示该序号对应的用户回合已经实际落盘到 turnSeq。
// 它只登记落盘事实，不推进 next、不释放执行权：后续序号与新代次都必须等真实收口，
// 这样旧命令的 Complete/Fail 绝不会落到新一代次上。
func (state *appendSequenceState) Persisted(seq int64, generation int64, turnSeq int64) {
	if state == nil || seq <= 0 {
		return
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	state.updatedAt = time.Now().UTC()
	if !state.holdsLocked(seq, generation) {
		return
	}
	if turnSeq > 0 {
		state.persistedTurn = turnSeq
	}
	state.rememberLocked(seq, state.pending, true, false, false, state.persistedTurn)
}

// Commit 表示该序号对应的命令已经全程成功收口：记录身份、标记已收口、释放执行权并推进 next，
// 让同一载荷的重传被识别为重复。
func (state *appendSequenceState) Commit(seq int64, generation int64) {
	state.settle(seq, generation, true, true)
}

// Complete 是恢复路径的收口：复用已落盘数据恢复成功后标记已收口并释放恢复权。
func (state *appendSequenceState) Complete(seq int64, generation int64) {
	state.settle(seq, generation, true, true)
}

// Fail 表示该序号对应的命令没有成功收口：释放执行权并推进 next，避免一次失败把后续 append 卡死。
// 已落盘的失败不会被撤销：落盘事实优先，重传只能恢复、不能重写。
func (state *appendSequenceState) Fail(seq int64, generation int64) {
	state.settle(seq, generation, false, false)
}

func (state *appendSequenceState) settle(seq int64, generation int64, committed bool, completed bool) {
	if state == nil || seq <= 0 {
		return
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	state.updatedAt = time.Now().UTC()
	if !state.holdsLocked(seq, generation) {
		// 过期代次的票、或已经不是持有者的票：一律不允许结算当前代次。
		return
	}
	record, found := state.recordLocked(seq)
	// 落盘事实优先：已经登记过落盘就不能被后续失败降级。
	effectiveCommitted := committed || (found && record.committed)
	state.rememberLocked(seq, state.pending, effectiveCommitted, effectiveCommitted && completed, effectiveCommitted && !completed, state.persistedTurn)
	state.releaseLocked(seq)
}

// holdLocked 把执行权/恢复权交给调用方，并返回当前代次快照。
// 新的执行权从“尚未落盘”开始；恢复路径会随后写入已知的落盘 turn。
func (state *appendSequenceState) holdLocked(seq int64, identity appendSequenceIdentity) int64 {
	state.processing = true
	state.holding = seq
	state.pending = identity
	state.persistedTurn = 0
	return state.generation
}

// holdsLocked 判断这张票是否仍然是当前执行权/恢复权的持有者：
// 序号、代次、持有者必须同时匹配，否则就是过期票。
func (state *appendSequenceState) holdsLocked(seq int64, generation int64) bool {
	return state.processing && state.holding == seq && state.generation == generation
}

// releaseLocked 归还执行权/恢复权，并按需推进 next。
// 恢复权持有期间 next 已经越过 seq，此时只回收权利，不回退也不重复推进。
func (state *appendSequenceState) releaseLocked(seq int64) {
	state.processing = false
	state.holding = 0
	state.pending = appendSequenceIdentity{}
	state.persistedTurn = 0
	if state.next == seq {
		state.next = seq + 1
	}
	state.wakeLocked()
}

// skip 在按序等待之后把一条永远不会提交的序号推进过去。
// 前序序号仍在执行或有缺号时先等待，调用方 ctx 取消才放弃；绝不静默丢过，
// 否则后续序号会永久等待一个永远不会到达的号。
func (state *appendSequenceState) skip(ctx context.Context, seq int64) {
	if state == nil || seq <= 0 {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		state.mu.Lock()
		now := time.Now().UTC()
		state.updatedAt = now
		if state.ready == nil {
			state.ready = make(chan struct{})
		}
		if seq < state.next {
			state.mu.Unlock()
			return
		}
		if seq == state.next && !state.processing {
			state.next = seq + 1
			state.wakeLocked()
			state.mu.Unlock()
			return
		}
		ready := state.ready
		state.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-ready:
		}
	}
}

func (state *appendSequenceState) beginGenerationLocked(appendSeq int64, identity appendSequenceIdentity) int64 {
	state.generation++
	state.next = appendSeq
	generation := state.holdLocked(appendSeq, identity)
	// 代次隔离：上一代次的已消费身份不再参与比较。
	state.records = nil
	return generation
}

func (state *appendSequenceState) rememberLocked(seq int64, identity appendSequenceIdentity, committed bool, completed bool, failed bool, turnSeq int64) {
	if !identity.tracked() {
		return
	}
	record := appendSequenceRecord{seq: seq, key: identity.key(), committed: committed, completed: completed, failed: failed, turnSeq: turnSeq}
	state.replaceRecordLocked(record)
}

func (state *appendSequenceState) replaceRecordLocked(record appendSequenceRecord) {
	for index := range state.records {
		if state.records[index].seq == record.seq {
			// 已落盘/已收口的事实只能向上累积，不能被后续失败覆盖。
			if state.records[index].committed {
				record.committed = true
			}
			if state.records[index].completed {
				record.completed = true
				record.failed = false
			}
			if record.turnSeq <= 0 {
				record.turnSeq = state.records[index].turnSeq
			}
			state.records[index] = record
			return
		}
	}
	state.records = append(state.records, record)
	if len(state.records) <= appendSequenceRecordLimit {
		return
	}
	// 保留代次起点（通常是 seq=1 的 run）与最近记录，避免长会话无界增长。
	start := state.records[0]
	tail := append([]appendSequenceRecord(nil), state.records[len(state.records)-(appendSequenceRecordLimit-1):]...)
	state.records = append([]appendSequenceRecord{start}, tail...)
}

func (state *appendSequenceState) recordLocked(seq int64) (appendSequenceRecord, bool) {
	for index := range state.records {
		if state.records[index].seq == seq {
			return state.records[index], true
		}
	}
	return appendSequenceRecord{}, false
}

func (state *appendSequenceState) wakeLocked() {
	close(state.ready)
	state.ready = make(chan struct{})
}

func (state *appendSequenceState) expired(cutoff time.Time) bool {
	if state == nil {
		return true
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.processing {
		return false
	}
	return !state.updatedAt.IsZero() && state.updatedAt.Before(cutoff)
}

func (state *appendSequenceState) touch(now time.Time) {
	if state == nil {
		return
	}
	state.mu.Lock()
	state.updatedAt = now
	state.mu.Unlock()
}

// Release 是 Commit 的等价入口，保留旧调用点的语义：成功收口并推进序号。
func (ticket appendSequenceTicket) Release() {
	if ticket.state == nil || ticket.seq <= 0 {
		return
	}
	ticket.state.Commit(ticket.seq, ticket.generation)
}

// Persisted 在用户回合实际落盘到 turnSeq 后立即调用；只登记落盘事实，不归还执行权。
// 可以重复调用，第二次为空操作。
func (ticket appendSequenceTicket) Persisted(turnSeq int64) {
	if ticket.state == nil || ticket.seq <= 0 {
		return
	}
	ticket.state.Persisted(ticket.seq, ticket.generation, turnSeq)
}

// PersistedTurn 返回本票登记的真实落盘 turn 序号；0 表示尚未落盘或本票已过期。
// 恢复路径用它核对磁盘上的落盘 turn，避免只凭 request/conversation 恢复错的回合。
func (ticket appendSequenceTicket) PersistedTurn() int64 {
	if ticket.state == nil || ticket.seq <= 0 {
		return 0
	}
	ticket.state.mu.Lock()
	defer ticket.state.mu.Unlock()
	if !ticket.state.holdsLocked(ticket.seq, ticket.generation) {
		return 0
	}
	return ticket.state.persistedTurn
}

// Complete 在命令真正收口后调用：标记已收口并归还执行权/恢复权。
func (ticket appendSequenceTicket) Complete() {
	if ticket.state == nil || ticket.seq <= 0 {
		return
	}
	ticket.state.Complete(ticket.seq, ticket.generation)
}

// Commit 在命令全程成功收口后调用；可以重复调用，第二次为空操作。
func (ticket appendSequenceTicket) Commit() {
	if ticket.state == nil || ticket.seq <= 0 {
		return
	}
	ticket.state.Commit(ticket.seq, ticket.generation)
}

// Fail 在命令没有成功收口时调用：归还执行权/恢复权，后续同载荷重试仍可执行（或恢复）。
func (ticket appendSequenceTicket) Fail() {
	if ticket.state == nil || ticket.seq <= 0 {
		return
	}
	ticket.state.Fail(ticket.seq, ticket.generation)
}

// buildAppendSequenceIdentity 为一次 append 生成可比对的幂等身份。
//
// 只有 seq=1 的“普通用户 run”才参与身份记账：这类载荷自带稳定的 user message ID，
// 可以用确定性摘要区分“同一条消息的重传”和“同一会话的新回合”。
// 预热、工具结果、exec/kv/交互控制回执等一律不记账，保持旧的“按序号推进”语义，
// 避免把合法的重复上行（例如同一 exec/心跳 id 的再次送达）误判成重传而静默丢过。
func buildAppendSequenceIdentity(requestID string, appendSeq int64, clientKind string, message *agentv1.AgentClientMessage) appendSequenceIdentity {
	identity := appendSequenceIdentity{RequestID: strings.TrimSpace(requestID)}
	if appendSeq != 1 || message == nil || message.GetMessage() == nil {
		return identity
	}
	conversationID, messageID := appendSequenceRunIdentity(clientKind, message)
	if messageID == "" {
		return identity
	}
	identity.ConversationID = conversationID
	identity.MessageID = messageID
	identity.Digest = deterministicAgentClientMessageDigest(message)
	return identity
}

// appendSequenceRunIdentity 从普通用户 run 载荷里取会话与稳定 user message ID。
// 没有稳定 user message ID 的载荷（例如没有 action 的 run、非用户消息的 conversation_action）
// 不参与身份记账。
func appendSequenceRunIdentity(clientKind string, message *agentv1.AgentClientMessage) (string, string) {
	switch strings.TrimSpace(clientKind) {
	case "run_request":
		runRequest := message.GetRunRequest()
		if runRequest == nil {
			return "", ""
		}
		return strings.TrimSpace(runRequest.GetConversationId()), runRequestUserMessageID(runRequest)
	case "conversation_action":
		// conversation_action 的会话 ID 由当前活跃 request 决定，载荷里只有用户消息本体。
		action := message.GetConversationAction().GetUserMessageAction()
		if action == nil {
			return "", ""
		}
		return "", strings.TrimSpace(action.GetUserMessage().GetMessageId())
	default:
		return "", ""
	}
}

func runRequestUserMessageID(runRequest *agentv1.AgentRunRequest) string {
	if runRequest == nil {
		return ""
	}
	if action := runRequest.GetAction().GetUserMessageAction(); action != nil {
		return strings.TrimSpace(action.GetUserMessage().GetMessageId())
	}
	return ""
}

func deterministicAgentClientMessageDigest(message *agentv1.AgentClientMessage) string {
	if message == nil {
		return ""
	}
	payload, err := proto.MarshalOptions{Deterministic: true}.Marshal(message)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}
