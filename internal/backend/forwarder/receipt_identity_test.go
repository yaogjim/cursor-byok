package forwarder

import (
	"fmt"
	"log"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"cursor/gen/agentv1"
	execbridge "cursor/internal/backend/agent/bridge/exec"
	runtimecore "cursor/internal/backend/agent/core"
)

// ---- 墓碑账本：每个退役工具一条记录、双索引、有界、精确区间摘要 ----

func ledgerAddExec(ledger *retiredPendingLedger, index int) {
	ledger.add(retiredPendingRecord{Generation: uint64(index), ID: fmt.Sprintf("exec-%04d", index), Number: uint32(1000 + index)})
}

// 127、128、129 条：按工具条数计数而不是按 key 数；第 129 条淘汰最旧一条，
// 两个索引同步淘汰，被淘汰编号并入区间摘要，被淘汰的 exec_id 不再命中。
func TestRetiredLedgerCountsOneRecordPerToolAtBoundary(t *testing.T) {
	for _, tc := range []struct {
		name          string
		tools         int
		wantRecords   int
		wantFirstID   bool
		wantRanges    int
		wantFirstSeen bool
	}{
		{name: "127", tools: pendingRetiredTombstoneLimit - 1, wantRecords: 127, wantFirstID: true, wantRanges: 0, wantFirstSeen: true},
		{name: "128", tools: pendingRetiredTombstoneLimit, wantRecords: 128, wantFirstID: true, wantRanges: 0, wantFirstSeen: true},
		{name: "129", tools: pendingRetiredTombstoneLimit + 1, wantRecords: 128, wantFirstID: false, wantRanges: 1, wantFirstSeen: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ledger retiredPendingLedger
			for i := 0; i < tc.tools; i++ {
				ledgerAddExec(&ledger, i)
			}
			if ledger.recordCount() != tc.wantRecords || len(ledger.byID) != tc.wantRecords || len(ledger.byNumber) != tc.wantRecords {
				t.Fatalf("records=%d byID=%d byNumber=%d, want all %d", ledger.recordCount(), len(ledger.byID), len(ledger.byNumber), tc.wantRecords)
			}
			if got := ledger.containsID("exec-0000"); got != tc.wantFirstID {
				t.Fatalf("containsID(first) = %v, want %v", got, tc.wantFirstID)
			}
			if got := ledger.containsNumber(1000); got != tc.wantFirstSeen {
				t.Fatalf("containsNumber(first) = %v, want %v (record or range summary)", got, tc.wantFirstSeen)
			}
			if ledger.rangeCount() != tc.wantRanges {
				t.Fatalf("ranges = %d, want %d", ledger.rangeCount(), tc.wantRanges)
			}
			if tc.tools == pendingRetiredTombstoneLimit+1 && ledger.containsRecordNumber(1000) {
				t.Fatal("evicted record must not keep a per-record number index")
			}
		})
	}
}

// 多轮重复编号：编号被后来的记录复用后，淘汰旧记录只移除仍指向它的索引，新记录的编号索引保留。
func TestRetiredLedgerEvictionOnlyRemovesIndexesPointingAtEvictedRecord(t *testing.T) {
	var ledger retiredPendingLedger
	ledger.add(retiredPendingRecord{Generation: 1, ID: "exec-old", Number: 5})
	ledger.add(retiredPendingRecord{Generation: 3, ID: "exec-reused", Number: 5})
	for i := 0; i < pendingRetiredTombstoneLimit-2; i++ {
		ledger.add(retiredPendingRecord{Generation: 4, ID: fmt.Sprintf("fill-%03d", i), Number: uint32(100 + i)})
	}
	if ledger.recordCount() != pendingRetiredTombstoneLimit {
		t.Fatalf("records = %d, want %d", ledger.recordCount(), pendingRetiredTombstoneLimit)
	}
	// 再加一条淘汰 exec-old：编号 5 仍由更新的记录持有。
	ledger.add(retiredPendingRecord{Generation: 5, ID: "fill-last", Number: 900})
	if ledger.containsID("exec-old") {
		t.Fatal("evicted record id still indexed")
	}
	if !ledger.containsID("exec-reused") || !ledger.containsRecordNumber(5) {
		t.Fatal("newer record lost its id or number index when the older same-number record was evicted")
	}
	if len(ledger.byID) != ledger.recordCount() {
		t.Fatalf("byID = %d, records = %d: index leaked", len(ledger.byID), ledger.recordCount())
	}
}

func TestRetiredLedgerRangesMergeOnlyAdjacentAndStayExact(t *testing.T) {
	var ledger retiredPendingLedger
	for _, n := range []uint32{3, 4, 5, 7} {
		ledger.addRange(n)
	}
	if ledger.rangeCount() != 2 {
		t.Fatalf("ranges = %v, want [3,5] and [7,7]", ledger.ranges)
	}
	for number, want := range map[uint32]bool{2: false, 3: true, 5: true, 6: false, 7: true, 8: false, 0: false} {
		if got := ledger.containsNumber(number); got != want {
			t.Fatalf("containsNumber(%d) = %v, want %v (must not cross holes)", number, got, want)
		}
	}
	ledger.addRange(6) // 填平空洞后合并为一个区间
	if ledger.rangeCount() != 1 || !ledger.containsNumber(6) || ledger.containsNumber(2) || ledger.containsNumber(8) {
		t.Fatalf("after filling the hole ranges = %v", ledger.ranges)
	}
	ledger.addRange(4) // 重复编号不产生新区间
	if ledger.rangeCount() != 1 {
		t.Fatalf("duplicate number changed ranges: %v", ledger.ranges)
	}
	var edge retiredPendingLedger
	edge.addRange(math.MaxUint32)
	edge.addRange(math.MaxUint32 - 1)
	if edge.rangeCount() != 1 || !edge.containsNumber(math.MaxUint32) || edge.containsNumber(1) {
		t.Fatalf("uint32 upper edge ranges = %v", edge.ranges)
	}
}

func TestRetiredLedgerMemoryBoundedUnderLongChurn(t *testing.T) {
	var ledger retiredPendingLedger
	// 每个编号都间隔一位，区间无法合并，最坏情况下也不能超过上限。
	for i := 0; i < 10*pendingRetiredTombstoneLimit; i++ {
		ledger.add(retiredPendingRecord{Generation: uint64(i), ID: fmt.Sprintf("exec-%05d", i), Number: uint32(2*i + 1)})
	}
	if ledger.recordCount() != pendingRetiredTombstoneLimit || len(ledger.byID) != pendingRetiredTombstoneLimit || len(ledger.byNumber) != pendingRetiredTombstoneLimit {
		t.Fatalf("records=%d byID=%d byNumber=%d, want %d", ledger.recordCount(), len(ledger.byID), len(ledger.byNumber), pendingRetiredTombstoneLimit)
	}
	if ledger.rangeCount() != pendingRetiredRangeLimit {
		t.Fatalf("ranges = %d, want capped at %d", ledger.rangeCount(), pendingRetiredRangeLimit)
	}
	// 最早的编号区间被淘汰后不再命中，最近淘汰的仍命中。
	if ledger.containsNumber(1) {
		t.Fatal("stalest range should have been dropped at the bound")
	}
	newestEvicted := uint32(2*(10*pendingRetiredTombstoneLimit-pendingRetiredTombstoneLimit-1) + 1)
	if !ledger.containsNumber(newestEvicted) {
		t.Fatalf("most recently evicted number %d should still be summarized", newestEvicted)
	}
}

// ---- 统一判定 ----

func newReceiptTestStream(t *testing.T, harness *r17Harness, name string) *ActiveStream {
	t.Helper()
	stream, err := harness.service.broker.OpenStream("req-receipt-"+name, "conv-receipt-"+name, 1, "model", "model-name",
		agentv1.AgentMode_AGENT_MODE_AGENT, "turn")
	if err != nil || stream == nil {
		t.Fatalf("OpenStream() error = %v stream=%v", err, stream)
	}
	return stream
}

// advanceGenerations 让流经过 n 次换代，使此前登记的记录依次退役进账本。
func advanceGenerations(t *testing.T, harness *r17Harness, stream *ActiveStream, turns int) {
	t.Helper()
	next := stream.TurnSeq
	for i := 0; i < turns; i++ {
		next++
		if _, err := harness.service.broker.OpenStream(stream.RequestID, stream.ConversationID, next, "model", "model-name",
			agentv1.AgentMode_AGENT_MODE_AGENT, fmt.Sprintf("turn %d", next)); err != nil {
			t.Fatalf("OpenStream(turn %d) error = %v", next, err)
		}
	}
}

func TestClassifyExecReceiptVerdicts(t *testing.T) {
	harness := newR17Harness(t)
	stream := newReceiptTestStream(t, harness, "verdicts")

	stream.mu.Lock()
	registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-retired", MessageID: 10, ExecKind: "read"})
	stream.mu.Unlock()
	advanceGenerations(t, harness, stream, 3) // 第三次换代后 exec-retired 进入墓碑账本

	stream.mu.Lock()
	registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-cur", MessageID: 20, ExecKind: "read"})
	registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-reuse", MessageID: 10, ExecKind: "read"}) // 绕过登记检查，模拟编号复用
	registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-dup-a", MessageID: 30, ExecKind: "read"})
	registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-dup-b", MessageID: 30, ExecKind: "read"})
	stream.RecentCompletedExecs[40] = time.Now()
	stream.RecentCompletedExecs[41] = time.Now().Add(-completedExecRetention - time.Minute)
	stream.mu.Unlock()

	for _, tc := range []struct {
		name   string
		execID string
		number uint32
		want   receiptVerdict
		exec   string
	}{
		{"exec_id 与编号都匹配当前项", "exec-cur", 20, receiptCurrent, "exec-cur"},
		{"仅 exec_id 匹配当前项", "exec-cur", 0, receiptCurrent, "exec-cur"},
		{"仅编号且唯一", "", 20, receiptCurrent, "exec-cur"},
		{"exec_id 命中当前项但编号指向别的工具", "exec-cur", 99, receiptIdentityConflict, ""},
		{"退役 exec_id 命中墓碑", "exec-retired", 0, receiptRetired, ""},
		{"退役 exec_id 带旧编号，而新项复用了该编号：不得落到新项", "exec-retired", 10, receiptRetired, ""},
		{"仅编号但与新项复用的旧编号同号", "", 10, receiptAmbiguous, ""},
		{"同号多个当前项", "", 30, receiptAmbiguous, ""},
		{"近期完成编号", "", 40, receiptCompleted, ""},
		{"过期的近期完成编号", "", 41, receiptUnknown, ""},
		{"exec_id 未知且编号恰为当前项：不得降级按编号认定", "exec-ghost", 20, receiptUnknown, ""},
		{"exec_id 未知但编号属于近期完成项：只用于忽略", "exec-ghost", 40, receiptCompleted, ""},
		{"exec_id 未知但编号命中旧证据：只用于忽略", "exec-ghost", 10, receiptRetired, ""},
		{"完全未知", "exec-ghost", 777, receiptUnknown, ""},
		{"无任何标识", "", 0, receiptUnknown, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			match := classifyExecReceipt(stream, tc.execID, tc.number)
			if match.Verdict != tc.want {
				t.Fatalf("verdict = %s (%s), want %s", match.Verdict, match.Reason, tc.want)
			}
			if match.Verdict == receiptCurrent && match.Pending.ExecID != tc.exec {
				t.Fatalf("matched %q, want %q", match.Pending.ExecID, tc.exec)
			}
			if match.Verdict != receiptCurrent && match.Pending.ExecID != "" {
				t.Fatalf("non-current verdict leaked a pending: %+v", match.Pending)
			}
			if strings.TrimSpace(match.Reason) == "" {
				t.Fatal("every verdict must carry a diagnosable reason")
			}
		})
	}
}

// 数字摘要淘汰旧记录后会丢失 exec_id，只保留编号区间；带精确 exec_id 的回执必须优先按 exec_id
// 认定当前唯一待处理项，不能因为编号同时落在旧区间摘要或墓碑里被误判为旧包而吞掉。
func TestClassifyExecReceiptExactExecIDWinsOverNumericRetiredEvidence(t *testing.T) {
	for _, tc := range []struct {
		name          string
		retiredIndex  int
		number        uint32
		otherNumber   uint32
		wantRetiredID bool
	}{
		{name: "记录已淘汰仅剩区间摘要", retiredIndex: 0, number: 500, otherNumber: 501, wantRetiredID: false},
		{name: "记录仍在墓碑中", retiredIndex: pendingRetiredTombstoneLimit + 2, number: 500 + pendingRetiredTombstoneLimit + 2, otherNumber: 503, wantRetiredID: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			harness := newReceiptHarnessWithRetiredExecs(t, "exact-"+tc.name, pendingRetiredTombstoneLimit+5)
			stream := harness.stream
			oldID := fmt.Sprintf("exec-bulk-%04d", tc.retiredIndex)
			stream.mu.Lock()
			hasRetiredID := stream.RetiredPendingExecTombstones.containsID(oldID)
			hasRecordNumber := stream.RetiredPendingExecTombstones.containsRecordNumber(tc.number)
			hasNumber := stream.RetiredPendingExecTombstones.containsNumber(tc.number)
			hasOtherNumber := stream.RetiredPendingExecTombstones.containsNumber(tc.otherNumber)
			stream.mu.Unlock()
			if hasRetiredID != tc.wantRetiredID {
				t.Fatalf("containsID(%q) = %v, want %v", oldID, hasRetiredID, tc.wantRetiredID)
			}
			if hasRecordNumber != tc.wantRetiredID {
				t.Fatalf("containsRecordNumber(%d) = %v, want %v", tc.number, hasRecordNumber, tc.wantRetiredID)
			}
			if !hasNumber || !hasOtherNumber {
				t.Fatalf("numeric evidence must exist for %d and %d", tc.number, tc.otherNumber)
			}

			// 仅 exec_id 的旧回执：记录仍在时命中墓碑，记录被淘汰后证据耗尽保持未知。
			if got := classifyExecReceipt(stream, oldID, 0).Verdict; got != receiptRetired && !(got == receiptUnknown && !tc.wantRetiredID) {
				t.Fatalf("old exec_id-only verdict = %s, want retired (or unknown after eviction)", got)
			}

			const currentID = "exec-exact-current"
			stream.mu.Lock()
			registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: currentID, MessageID: tc.number, ExecKind: "read"})
			stream.mu.Unlock()

			for _, receiptNumber := range []uint32{tc.number, 0} {
				match := classifyExecReceipt(stream, currentID, receiptNumber)
				if match.Verdict != receiptCurrent || match.Pending.ExecID != currentID {
					t.Fatalf("exact exec_id with number %d verdict = %s (%s), want current", receiptNumber, match.Verdict, match.Reason)
				}
			}
			if stalePendingExecExists(&agentv1.ExecClientMessage{Id: tc.number, ExecId: currentID}, stream) {
				t.Fatal("exact current exec_id was treated as stale because its number has retired evidence")
			}
			if selected, ok := selectPendingExec(currentID, tc.number, stream); !ok || selected.ExecID != currentID {
				t.Fatalf("selectPendingExec(exact current exec_id) = (%+v, %v), want current item", selected, ok)
			}

			// 精确 exec_id 命中当前项但数字指向另一个带旧证据的编号：显式冲突，既不完成当前项也不落到旧证据。
			if conflict := classifyExecReceipt(stream, currentID, tc.otherNumber); conflict.Verdict != receiptIdentityConflict {
				t.Fatalf("exact exec_id with mismatched retired number verdict = %s (%s), want identity_conflict", conflict.Verdict, conflict.Reason)
			}

			// 仅数字编号同时命中当前项和旧证据时仍保持歧义，不静默忽略也不误选。
			if numeric := classifyExecReceipt(stream, "", tc.number); numeric.Verdict != receiptAmbiguous {
				t.Fatalf("numeric-only reused number verdict = %s (%s), want ambiguous", numeric.Verdict, numeric.Reason)
			}
		})
	}
}

func TestClassifyExecReceiptRetiredRangeSummaryAfterRecordEviction(t *testing.T) {
	harness := newReceiptHarnessWithRetiredExecs(t, "range", pendingRetiredTombstoneLimit+5)
	stream := harness.stream
	// 记录已被淘汰的最早 5 个：exec_id 回执不再有证据（保留原有缺失处理），仅编号回执由区间摘要继续识别为旧包。
	if got := classifyExecReceipt(stream, "exec-bulk-0000", 0).Verdict; got != receiptUnknown {
		t.Fatalf("evicted exec_id verdict = %s, want unknown (evidence exhausted)", got)
	}
	first := uint32(500)
	if got := classifyExecReceipt(stream, "", first).Verdict; got != receiptRetired {
		t.Fatalf("evicted number verdict = %s, want retired via exact range", got)
	}
	if got := classifyExecReceipt(stream, "", first+uint32(pendingRetiredTombstoneLimit+5)).Verdict; got != receiptUnknown {
		t.Fatalf("number never retired verdict = %s, want unknown (ranges must not cross holes)", got)
	}
	if got := classifyExecReceipt(stream, "", first-1).Verdict; got != receiptUnknown {
		t.Fatalf("number below the first retired = %s, want unknown", got)
	}
	newest := fmt.Sprintf("exec-bulk-%04d", pendingRetiredTombstoneLimit+4)
	if got := classifyExecReceipt(stream, newest, 0).Verdict; got != receiptRetired {
		t.Fatalf("newest exec_id verdict = %s, want retired", got)
	}
}

type receiptHarness struct {
	harness *r17Harness
	stream  *ActiveStream
}

// newReceiptHarnessWithRetiredExecs 经真实换代把 count 个连续编号（500 起）的 exec 退役进账本。
func newReceiptHarnessWithRetiredExecs(t *testing.T, name string, count int) *receiptHarness {
	t.Helper()
	harness := newR17Harness(t)
	stream := newReceiptTestStream(t, harness, name)
	stream.mu.Lock()
	for i := 0; i < count; i++ {
		registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: fmt.Sprintf("exec-bulk-%04d", i), MessageID: uint32(500 + i), ExecKind: "read"})
	}
	stream.mu.Unlock()
	advanceGenerations(t, harness, stream, 2)
	return &receiptHarness{harness: harness, stream: stream}
}

func TestClassifyInteractionReceiptVerdicts(t *testing.T) {
	harness := newR17Harness(t)
	stream := newReceiptTestStream(t, harness, "interaction")

	stream.mu.Lock()
	registerPendingInteractionLocked(stream, runtimecore.PendingInteraction{InteractionID: "20", InteractionKind: "create_plan"})
	stream.mu.Unlock()
	advanceGenerations(t, harness, stream, 3)
	stream.mu.Lock()
	registerPendingInteractionLocked(stream, runtimecore.PendingInteraction{InteractionID: "21", InteractionKind: "create_plan"})
	registerPendingInteractionLocked(stream, runtimecore.PendingInteraction{InteractionID: "20", InteractionKind: "create_plan"}) // 编号复用
	stream.mu.Unlock()

	for _, tc := range []struct {
		number uint32
		want   receiptVerdict
	}{
		{21, receiptCurrent},
		{20, receiptAmbiguous},
		{22, receiptUnknown},
		{0, receiptUnknown},
	} {
		if got := classifyInteractionReceipt(stream, tc.number); got.Verdict != tc.want {
			t.Fatalf("interaction %d verdict = %s (%s), want %s", tc.number, got.Verdict, got.Reason, tc.want)
		}
	}
	stream.mu.Lock()
	delete(stream.PendingInteractions, "20")
	delete(stream.PendingInteractionGenerations, "20")
	stream.mu.Unlock()
	if got := classifyInteractionReceipt(stream, 20); got.Verdict != receiptRetired {
		t.Fatalf("retired interaction verdict = %s, want retired", got.Verdict)
	}
}

// ---- 登记冲突 ----

func TestReservePendingExecRejectsEveryIdentityCollisionWithoutMutation(t *testing.T) {
	harness := newReceiptHarnessWithRetiredExecs(t, "reserve", pendingRetiredTombstoneLimit+3)
	stream := harness.stream
	stream.mu.Lock()
	registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-held", MessageID: 9001, ExecKind: "read"})
	stream.RecentCompletedExecs[9002] = time.Now()
	stream.mu.Unlock()

	for _, tc := range []struct {
		name    string
		pending runtimecore.PendingExec
		wantErr string
	}{
		{"exec_id 已登记", runtimecore.PendingExec{ExecID: "exec-held", MessageID: 9100}, "already registered"},
		{"编号被现存项持有", runtimecore.PendingExec{ExecID: "exec-x1", MessageID: 9001}, "message_id 9001 is held"},
		{"exec_id 在墓碑中", runtimecore.PendingExec{ExecID: fmt.Sprintf("exec-bulk-%04d", pendingRetiredTombstoneLimit+2), MessageID: 9101}, "retired"},
		{"编号在记录级墓碑中", runtimecore.PendingExec{ExecID: "exec-x2", MessageID: uint32(500 + pendingRetiredTombstoneLimit + 2)}, "retired"},
		{"编号在区间摘要中", runtimecore.PendingExec{ExecID: "exec-x3", MessageID: 500}, "retired"},
		{"编号近期刚完成", runtimecore.PendingExec{ExecID: "exec-x4", MessageID: 9002}, "completed recently"},
		{"缺少 exec_id", runtimecore.PendingExec{MessageID: 9102}, "exec_id is required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream.mu.Lock()
			before := len(stream.PendingExecs)
			err := reservePendingExecLocked(stream, tc.pending)
			after := len(stream.PendingExecs)
			_, registered := stream.PendingExecs[tc.pending.ExecID]
			stream.mu.Unlock()
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("reservePendingExecLocked() error = %v, want containing %q", err, tc.wantErr)
			}
			if before != after || (tc.pending.ExecID != "exec-held" && registered) {
				t.Fatalf("failed reservation mutated state: before=%d after=%d registered=%v", before, after, registered)
			}
		})
	}
	stream.mu.Lock()
	held := stream.PendingExecs["exec-held"]
	err := reservePendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-fresh", MessageID: 9200, ExecKind: "read"})
	stream.mu.Unlock()
	if err != nil {
		t.Fatalf("collision-free reservation failed: %v", err)
	}
	if held.MessageID != 9001 {
		t.Fatalf("existing record was overwritten: %+v", held)
	}
	if got := classifyExecReceipt(stream, "", 9200); got.Verdict != receiptCurrent || got.Pending.ExecID != "exec-fresh" {
		t.Fatalf("fresh reservation not uniquely matchable: %+v", got)
	}
}

func TestReservePendingInteractionRejectsCollisions(t *testing.T) {
	harness := newR17Harness(t)
	stream := newReceiptTestStream(t, harness, "reserve-interaction")
	stream.mu.Lock()
	registerPendingInteractionLocked(stream, runtimecore.PendingInteraction{InteractionID: "40", InteractionKind: "create_plan"})
	stream.mu.Unlock()
	advanceGenerations(t, harness, stream, 3) // "40" 退役进入账本
	stream.mu.Lock()
	registerPendingInteractionLocked(stream, runtimecore.PendingInteraction{InteractionID: "41", InteractionKind: "create_plan"})
	defer stream.mu.Unlock()
	for id, wantErr := range map[string]string{"41": "already registered", "40": "retired", "": "interaction_id is required"} {
		if err := reservePendingInteractionLocked(stream, runtimecore.PendingInteraction{InteractionID: id}); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("reserve(%q) error = %v, want containing %q", id, err, wantErr)
		}
	}
	if err := reservePendingInteractionLocked(stream, runtimecore.PendingInteraction{InteractionID: "42", InteractionKind: "create_plan"}); err != nil {
		t.Fatalf("collision-free interaction reservation failed: %v", err)
	}
	if len(stream.PendingInteractions) != 2 {
		t.Fatalf("pending interactions = %d, want 2 (41 untouched, 42 added)", len(stream.PendingInteractions))
	}
}

// ---- 入站处理：歧义/冲突/未知不得修改待处理项，也不得吞掉真正的缺失 ----

func snapshotPendingExecs(stream *ActiveStream) map[string]runtimecore.PendingExec {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	out := make(map[string]runtimecore.PendingExec, len(stream.PendingExecs))
	for key, value := range stream.PendingExecs {
		out[key] = value
	}
	return out
}

func TestExecResultAndControlIdentityDispositions(t *testing.T) {
	harness := newR17Harness(t)
	stream := newReceiptTestStream(t, harness, "dispatch")
	stream.mu.Lock()
	registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-old", MessageID: 7, ExecKind: "read", ToolCallID: "call-old"})
	stream.mu.Unlock()
	advanceGenerations(t, harness, stream, 3)
	stream.mu.Lock()
	// 新轮复用了旧编号 7（绕过登记检查构造歧义），另有一个编号唯一的当前项。
	registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-new", MessageID: 7, ExecKind: "read", ToolCallID: "call-new"})
	registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: "exec-solo", MessageID: 8, ExecKind: "read", ToolCallID: "call-solo"})
	stream.mu.Unlock()
	before := snapshotPendingExecs(stream)

	dispatch := func(kind string, mutate func(*InboundIntent)) error {
		intent := InboundIntent{Kind: kind, RequestID: stream.RequestID, ConversationID: stream.ConversationID}
		mutate(&intent)
		return harness.service.dispatchInboundIntent(intent)
	}
	assertUntouched := func(label string) {
		t.Helper()
		if after := snapshotPendingExecs(stream); !reflect.DeepEqual(before, after) {
			t.Fatalf("%s mutated pending execs:\nbefore=%+v\nafter=%+v", label, before, after)
		}
	}

	// 仅数字且同号既有当前项又有旧证据：静默忽略，不触碰新任务。
	if err := dispatch("exec_result", func(i *InboundIntent) { i.ExecClientMessage = &agentv1.ExecClientMessage{Id: 7} }); err != nil {
		t.Fatalf("ambiguous numeric exec result should be ignored, error = %v", err)
	}
	assertUntouched("ambiguous exec result")

	// 带 exec_id 命中当前项但编号指向别的工具：显式拒绝，既不完成它，也不去完成编号对应的工具。
	err := dispatch("exec_result", func(i *InboundIntent) {
		i.ExecClientMessage = &agentv1.ExecClientMessage{Id: 8, ExecId: "exec-new"}
	})
	if err == nil || !strings.Contains(err.Error(), "identity conflict") {
		t.Fatalf("identity conflict error = %v, want explicit conflict", err)
	}
	assertUntouched("identity conflict exec result")

	// 带 exec_id 但未知：不得退化为按编号 8 命中 exec-solo，保持“缺失”报错。
	err = dispatch("exec_result", func(i *InboundIntent) {
		i.ExecClientMessage = &agentv1.ExecClientMessage{Id: 8, ExecId: "exec-ghost"}
	})
	if err == nil || !strings.Contains(err.Error(), "pending exec not found") {
		t.Fatalf("unknown exec_id error = %v, want pending exec not found", err)
	}
	assertUntouched("unknown exec_id with a current number")

	// 控制消息：歧义编号上的 throw / stream_close / heartbeat 都不得作用于新任务。
	for name, control := range map[string]*agentv1.ExecClientControlMessage{
		"throw":        {Message: &agentv1.ExecClientControlMessage_Throw{Throw: &agentv1.ExecClientThrow{Id: 7, Error: "boom"}}},
		"stream_close": {Message: &agentv1.ExecClientControlMessage_StreamClose{StreamClose: &agentv1.ExecClientStreamClose{Id: 7}}},
		"heartbeat":    {Message: &agentv1.ExecClientControlMessage_Heartbeat{Heartbeat: &agentv1.ExecClientHeartbeat{Id: 7}}},
	} {
		control := control
		if err := dispatch("exec_control", func(i *InboundIntent) { i.ExecClientControlMessage = control }); err != nil {
			t.Fatalf("ambiguous %s control should be ignored, error = %v", name, err)
		}
		assertUntouched("ambiguous " + name + " control")
	}

	// 未知编号上的 throw 仍是协议错误，不能被统统改成成功。
	err = dispatch("exec_control", func(i *InboundIntent) {
		i.ExecClientControlMessage = &agentv1.ExecClientControlMessage{Message: &agentv1.ExecClientControlMessage_Throw{Throw: &agentv1.ExecClientThrow{Id: 4242}}}
	})
	if err == nil || !strings.Contains(err.Error(), "pending exec not found for control message") {
		t.Fatalf("unknown throw error = %v, want pending exec not found for control message", err)
	}
	assertUntouched("unknown throw control")
}

func TestInteractionResponseIdentityDispositions(t *testing.T) {
	harness := newR17Harness(t)
	stream := newReceiptTestStream(t, harness, "dispatch-interaction")
	stream.mu.Lock()
	registerPendingInteractionLocked(stream, runtimecore.PendingInteraction{InteractionID: "60", InteractionKind: "create_plan", ToolCallID: "call-old"})
	stream.mu.Unlock()
	advanceGenerations(t, harness, stream, 3)
	stream.mu.Lock()
	registerPendingInteractionLocked(stream, runtimecore.PendingInteraction{InteractionID: "60", InteractionKind: "create_plan", ToolCallID: "call-new"})
	before := stream.PendingInteractions["60"]
	stream.mu.Unlock()

	send := func(id uint32) error {
		return harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "interaction_result", RequestID: stream.RequestID, ConversationID: stream.ConversationID,
			InteractionResponse: &agentv1.InteractionResponse{Id: id},
		})
	}
	if err := send(60); err != nil {
		t.Fatalf("ambiguous interaction response should be ignored, error = %v", err)
	}
	stream.mu.Lock()
	after, still := stream.PendingInteractions["60"]
	stream.mu.Unlock()
	if !still || !reflect.DeepEqual(before, after) {
		t.Fatalf("ambiguous interaction response mutated the new pending: %+v -> %+v (present=%v)", before, after, still)
	}
	if err := send(61); err == nil || !strings.Contains(err.Error(), "pending interaction not found") {
		t.Fatalf("unknown interaction error = %v, want pending interaction not found", err)
	}
}

// ---- 派发：登记冲突在任何派发前失败 ----

// fixedMessageIDBridge 把每个 exec 的数字编号固定为同一个值，模拟计数回绕/服务重建/测试手工复用造成的重号。
type fixedMessageIDBridge struct {
	execbridge.ExecBridge
	messageID uint32
}

func (bridge *fixedMessageIDBridge) OpenExec(openContext execbridge.OpenExecContext, invocation runtimecore.ToolInvocation) (*agentv1.AgentServerMessage, runtimecore.PendingExec, error) {
	message, pending, err := bridge.ExecBridge.OpenExec(openContext, invocation)
	if err == nil {
		message.GetExecServerMessage().Id = bridge.messageID
		pending.MessageID = bridge.messageID
	}
	return message, pending, err
}

type exhaustedExecBridge struct{ execbridge.ExecBridge }

func (exhaustedExecBridge) OpenExec(execbridge.OpenExecContext, runtimecore.ToolInvocation) (*agentv1.AgentServerMessage, runtimecore.PendingExec, error) {
	return nil, runtimecore.PendingExec{}, runtimecore.ErrMessageIDExhausted
}

func countExecServerMessages(stream *ActiveStream) int {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	count := 0
	for _, event := range stream.Backlog {
		if event.Message.GetExecServerMessage() != nil {
			count++
		}
	}
	return count
}

func TestHandleToolInvocationRejectsDuplicateExecMessageIDBeforeDispatch(t *testing.T) {
	service, stream, _ := testCheckpointBlobProjection(t)
	service.execBridge = &fixedMessageIDBridge{ExecBridge: execbridge.NewBridge(), messageID: 77}
	stream.mu.Lock()
	stream.ProviderActive = true
	stream.CurrentModelCallID = "call-model"
	stream.mu.Unlock()

	invoke := func(callID string) error {
		return service.handleToolInvocation(stream, runtimecore.ToolInvocation{
			CallID: callID, ToolName: "Read", ModelCallID: "call-model", ArgsJSON: []byte(`{"path":"/tmp/synthetic"}`),
		})
	}
	if err := invoke("call-first"); err != nil {
		t.Fatalf("first dispatch error = %v", err)
	}
	firstPending := snapshotPendingExecs(stream)
	if len(firstPending) != 1 || countExecServerMessages(stream) != 1 {
		t.Fatalf("first dispatch: pending=%d exec messages=%d, want 1 and 1", len(firstPending), countExecServerMessages(stream))
	}

	// 第二个工具拿到同一个编号：必须在发布 exec 消息之前失败，且不覆盖第一个待处理项。
	_ = invoke("call-second")
	secondPending := snapshotPendingExecs(stream)
	if !reflect.DeepEqual(firstPending, secondPending) {
		t.Fatalf("duplicate message id changed pending execs:\nbefore=%+v\nafter=%+v", firstPending, secondPending)
	}
	if got := countExecServerMessages(stream); got != 1 {
		t.Fatalf("exec messages after duplicate dispatch = %d, want 1 (no second dispatch)", got)
	}
	// 编号仍唯一指向第一个工具。
	for _, pending := range secondPending {
		if match := classifyExecReceipt(stream, "", 77); match.Verdict != receiptCurrent || match.Pending.ExecID != pending.ExecID {
			t.Fatalf("number 77 should still uniquely map to the first tool: %+v", match)
		}
	}
}

func TestHandleToolInvocationExhaustedMessageIDsFailBeforeDispatch(t *testing.T) {
	service, stream, _ := testCheckpointBlobProjection(t)
	service.execBridge = exhaustedExecBridge{ExecBridge: execbridge.NewBridge()}
	stream.mu.Lock()
	stream.ProviderActive = true
	stream.CurrentModelCallID = "call-model"
	stream.mu.Unlock()
	err := service.handleToolInvocation(stream, runtimecore.ToolInvocation{
		CallID: "call-exhausted", ToolName: "Read", ModelCallID: "call-model", ArgsJSON: []byte(`{"path":"/tmp/synthetic"}`),
	})
	if err != nil {
		t.Fatalf("exhausted allocation should surface as a completed tool error, got %v", err)
	}
	if got := len(snapshotPendingExecs(stream)); got != 0 {
		t.Fatalf("pending execs after exhausted allocation = %d, want 0", got)
	}
	if got := countExecServerMessages(stream); got != 0 {
		t.Fatalf("exec messages after exhausted allocation = %d, want 0", got)
	}
}

// ---- 墓碑补充：区间淘汰的新旧顺序、交互 127/128/129、跨请求交错、证据耗尽后的派发 ----

// 区间超限时淘汰“最久未更新”的区间，而不是编号最小或最早创建的区间；被相邻编号延伸过的区间视为刚更新。
func TestRetiredLedgerRangeLimitDropsLeastRecentlyUpdatedRange(t *testing.T) {
	var ledger retiredPendingLedger
	for i := 1; i <= pendingRetiredRangeLimit; i++ {
		ledger.addRange(uint32(3 * i)) // 3、6、9…互不相邻
	}
	if ledger.rangeCount() != pendingRetiredRangeLimit {
		t.Fatalf("ranges = %d, want %d", ledger.rangeCount(), pendingRetiredRangeLimit)
	}
	ledger.addRange(4) // 延伸最早的区间 [3,3] -> [3,4]，使它变成最近更新的
	if ledger.rangeCount() != pendingRetiredRangeLimit {
		t.Fatalf("extending must not add a range: %v", ledger.ranges)
	}
	ledger.addRange(1000) // 第 65 个区间：应淘汰 [6,6]（最久未更新），而不是最早创建的 [3,4]
	if ledger.rangeCount() != pendingRetiredRangeLimit {
		t.Fatalf("ranges = %d, want capped at %d", ledger.rangeCount(), pendingRetiredRangeLimit)
	}
	for number, want := range map[uint32]bool{3: true, 4: true, 6: false, 9: true, 1000: true, 5: false} {
		if got := ledger.containsNumber(number); got != want {
			t.Fatalf("containsNumber(%d) = %v, want %v; ranges=%v", number, got, want, ledger.ranges)
		}
	}
	for i := 1; i < len(ledger.ranges); i++ {
		if uint64(ledger.ranges[i-1].Hi)+1 >= uint64(ledger.ranges[i].Lo) {
			t.Fatalf("ranges must stay sorted, disjoint and non-adjacent: %v", ledger.ranges)
		}
	}
}

// 交互墓碑同样按工具条数计数；被淘汰的交互号由区间摘要继续识别，区间之外不泄漏，登记也同样被拒。
func TestRetiredInteractionLedgerBoundaryAndRangeSummary(t *testing.T) {
	for _, count := range []int{pendingRetiredTombstoneLimit - 1, pendingRetiredTombstoneLimit, pendingRetiredTombstoneLimit + 1} {
		count := count
		t.Run(fmt.Sprintf("%d", count), func(t *testing.T) {
			harness := newR17Harness(t)
			stream := newReceiptTestStream(t, harness, fmt.Sprintf("interaction-bound-%d", count))
			stream.mu.Lock()
			for i := 0; i < count; i++ {
				registerPendingInteractionLocked(stream, runtimecore.PendingInteraction{InteractionID: fmt.Sprintf("%d", 3000+i), InteractionKind: "create_plan"})
			}
			stream.mu.Unlock()
			advanceGenerations(t, harness, stream, 2)

			stream.mu.Lock()
			records := stream.RetiredPendingInteractionTombstones.recordCount()
			ranges := stream.RetiredPendingInteractionTombstones.rangeCount()
			byID := len(stream.RetiredPendingInteractionTombstones.byID)
			stream.mu.Unlock()
			wantRecords := count
			wantRanges := 0
			if count > pendingRetiredTombstoneLimit {
				wantRecords, wantRanges = pendingRetiredTombstoneLimit, 1
			}
			if records != wantRecords || byID != wantRecords || ranges != wantRanges {
				t.Fatalf("records=%d byID=%d ranges=%d, want %d/%d/%d", records, byID, ranges, wantRecords, wantRecords, wantRanges)
			}
			if got := classifyInteractionReceipt(stream, 3000).Verdict; got != receiptRetired {
				t.Fatalf("oldest interaction verdict = %s, want retired (record or exact range)", got)
			}
			if got := classifyInteractionReceipt(stream, uint32(3000+count)).Verdict; got != receiptUnknown {
				t.Fatalf("never-retired interaction verdict = %s, want unknown", got)
			}
			if got := classifyInteractionReceipt(stream, 2999).Verdict; got != receiptUnknown {
				t.Fatalf("interaction below the retired block = %s, want unknown", got)
			}
			stream.mu.Lock()
			err := reservePendingInteractionLocked(stream, runtimecore.PendingInteraction{InteractionID: "3000", InteractionKind: "create_plan"})
			stream.mu.Unlock()
			if err == nil || !strings.Contains(err.Error(), "retired") {
				t.Fatalf("re-registering a retired interaction number error = %v, want retired conflict", err)
			}
		})
	}
}

// 跨请求交错：两个请求的编号在全局上交替出现，各自的区间摘要只包含自己确证退役过的编号，
// 不凭另一个请求或全局最大编号把对方的编号认定为旧包。
func TestRetiredLedgerCrossRequestInterleavingKeepsEvidencePerStream(t *testing.T) {
	harness := newR17Harness(t)
	streamA := newReceiptTestStream(t, harness, "cross-a")
	streamB := newReceiptTestStream(t, harness, "cross-b")
	const total = pendingRetiredTombstoneLimit + 5
	for _, tc := range []struct {
		stream *ActiveStream
		offset uint32
		label  string
	}{{streamA, 0, "a"}, {streamB, 1, "b"}} {
		tc.stream.mu.Lock()
		for i := 0; i < total; i++ {
			registerPendingExecLocked(tc.stream, runtimecore.PendingExec{
				ExecID: fmt.Sprintf("exec-%s-%04d", tc.label, i), MessageID: 20000 + 2*uint32(i) + tc.offset, ExecKind: "read",
			})
		}
		tc.stream.mu.Unlock()
		advanceGenerations(t, harness, tc.stream, 2)
	}

	// A 持有偶数编号 20000、20002…，最早 5 个记录已被淘汰成互不相邻的 5 个区间。
	for _, tc := range []struct {
		name   string
		stream *ActiveStream
		number uint32
		want   receiptVerdict
	}{
		{"A 自己被淘汰的编号", streamA, 20000, receiptRetired},
		{"A 仍有记录的编号", streamA, 20000 + 2*uint32(total-1), receiptRetired},
		{"B 的编号不能被 A 的区间认定", streamA, 20001, receiptUnknown},
		{"B 的编号不能被 A 的记录认定", streamA, 20001 + 2*uint32(total-1), receiptUnknown},
		{"B 自己被淘汰的编号", streamB, 20001, receiptRetired},
		{"A 的编号不能被 B 的区间认定", streamB, 20000, receiptUnknown},
		{"全局最大编号之下的空洞", streamB, 20000 + 2*uint32(total-1), receiptUnknown},
	} {
		if got := classifyExecReceipt(tc.stream, "", tc.number); got.Verdict != tc.want {
			t.Fatalf("%s: number %d verdict = %s (%s), want %s", tc.name, tc.number, got.Verdict, got.Reason, tc.want)
		}
	}
	streamA.mu.Lock()
	rangesA := append([]retiredNumberRange(nil), streamA.RetiredPendingExecTombstones.ranges...)
	streamA.mu.Unlock()
	if len(rangesA) != 5 {
		t.Fatalf("stream A ranges = %v, want 5 isolated single-number ranges (no merging across holes)", rangesA)
	}
	for i, r := range rangesA {
		if want := 20000 + 2*uint32(i); r.Lo != want || r.Hi != want {
			t.Fatalf("stream A range %d = [%d,%d], want [%d,%d]", i, r.Lo, r.Hi, want, want)
		}
	}
	// 同一个编号在另一个请求里作为当前项登记不应受 A 的证据影响，并且仍唯一命中。
	streamB.mu.Lock()
	err := reservePendingExecLocked(streamB, runtimecore.PendingExec{ExecID: "exec-b-fresh", MessageID: 20000, ExecKind: "read"})
	streamB.mu.Unlock()
	if err != nil {
		t.Fatalf("number retired only in stream A must be registrable in stream B: %v", err)
	}
	if got := classifyExecReceipt(streamB, "", 20000); got.Verdict != receiptCurrent || got.Pending.ExecID != "exec-b-fresh" {
		t.Fatalf("stream B fresh number match = %+v", got)
	}
	if got := classifyExecReceipt(streamA, "", 20000); got.Verdict != receiptRetired {
		t.Fatalf("stream A must still treat 20000 as retired, got %s", got.Verdict)
	}
}

// 证据耗尽之后：仅数字回执由区间摘要静默忽略；仅 exec_id 的回执保持原有缺失错误并记录 unknown 分类，不伪造成功。
func TestExecReceiptAfterRecordEvictionDispositions(t *testing.T) {
	harness := newR17Harness(t)
	stream := newReceiptTestStream(t, harness, "evicted-dispatch")
	stream.mu.Lock()
	for i := 0; i < pendingRetiredTombstoneLimit+3; i++ {
		registerPendingExecLocked(stream, runtimecore.PendingExec{ExecID: fmt.Sprintf("exec-ev-%04d", i), MessageID: uint32(900 + i), ExecKind: "read"})
	}
	stream.mu.Unlock()
	advanceGenerations(t, harness, stream, 2)
	before := snapshotPendingExecs(stream)

	var logs strings.Builder
	previous := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previous)

	send := func(execID string, id uint32) error {
		return harness.service.dispatchInboundIntent(InboundIntent{
			Kind: "exec_result", RequestID: stream.RequestID, ConversationID: stream.ConversationID,
			ExecClientMessage: &agentv1.ExecClientMessage{Id: id, ExecId: execID},
		})
	}
	// 记录已被淘汰的最早编号：仅数字 -> 区间摘要，静默忽略。
	if err := send("", 900); err != nil {
		t.Fatalf("evicted number-only receipt should be ignored via the range summary, error = %v", err)
	}
	// 记录仍在的 exec_id：静默忽略。
	if err := send(fmt.Sprintf("exec-ev-%04d", pendingRetiredTombstoneLimit+2), 0); err != nil {
		t.Fatalf("retained retired exec_id should be ignored, error = %v", err)
	}
	// 已被淘汰的 exec_id（无编号）：没有任何证据，保持原有缺失错误，不得伪装成功。
	err := send("exec-ev-0000", 0)
	if err == nil || !strings.Contains(err.Error(), "pending exec not found") {
		t.Fatalf("evicted exec_id-only receipt error = %v, want pending exec not found", err)
	}
	if !strings.Contains(logs.String(), "verdict=unknown") || !strings.Contains(logs.String(), `exec_id="exec-ev-0000"`) {
		t.Fatalf("evidence-exhausted receipt must log an unknown classification, got %q", logs.String())
	}
	if after := snapshotPendingExecs(stream); !reflect.DeepEqual(before, after) {
		t.Fatalf("ignored/missing receipts mutated pending execs:\nbefore=%+v\nafter=%+v", before, after)
	}
}
