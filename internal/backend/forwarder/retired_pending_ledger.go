package forwarder

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

const (
	// pendingRetiredTombstoneLimit 限定 exec/interaction 各自保留的退役工具记录条数上限（每个工具一条）。
	pendingRetiredTombstoneLimit = 128
	// pendingRetiredRangeLimit 限定记录被淘汰后保留的数字编号区间摘要条数上限。
	pendingRetiredRangeLimit = 64
)

// retiredPendingRecord 是一个已回收代次的待处理工具的墓碑，同时被标识索引和数字编号索引引用。
type retiredPendingRecord struct {
	// Generation 是该工具所属的（已回收）代次。
	Generation uint64
	// ID 是 exec_id，或交互编号的十进制字符串。
	ID string
	// Number 是桥消息编号（exec 的 message_id、交互的数字 id）；0 表示没有。
	Number uint32
}

// retiredNumberRange 是被淘汰记录的数字编号摘要：闭区间 [Lo, Hi]，区间内每个编号都确实在本流退役过。
type retiredNumberRange struct {
	Lo  uint32
	Hi  uint32
	Seq uint64
}

// retiredPendingLedger 保存一个流内已退役工具的有界证据：
//   - records 按退役顺序最多 pendingRetiredTombstoneLimit 条，每个工具一条，byID 与 byNumber 两个索引共同指向它；
//   - 记录被淘汰时只移除仍指向该记录的索引，并把数字编号并入有界的精确区间摘要 ranges；
//   - ranges 只合并相邻编号，不跨越空洞，条数超限时淘汰最早更新的区间。
//
// 零值可用；调用方必须持有所属 ActiveStream 的 mu。
type retiredPendingLedger struct {
	records  []*retiredPendingRecord
	byID     map[string]*retiredPendingRecord
	byNumber map[uint32]*retiredPendingRecord
	ranges   []retiredNumberRange
	seq      uint64
}

// add 登记一个退役工具。ID 与 Number 至少要有一个；同一 ID 已登记时不重复登记。
func (l *retiredPendingLedger) add(record retiredPendingRecord) {
	if l == nil {
		return
	}
	record.ID = strings.TrimSpace(record.ID)
	if record.ID == "" && record.Number == 0 {
		return
	}
	if record.ID != "" {
		if _, exists := l.byID[record.ID]; exists {
			return
		}
	}
	item := record
	if l.byID == nil {
		l.byID = make(map[string]*retiredPendingRecord)
	}
	if l.byNumber == nil {
		l.byNumber = make(map[uint32]*retiredPendingRecord)
	}
	if len(l.records) >= pendingRetiredTombstoneLimit {
		l.evictOldest()
	}
	l.records = append(l.records, &item)
	if item.ID != "" {
		l.byID[item.ID] = &item
	}
	if item.Number != 0 {
		// 编号被复用时索引指向最新记录；旧记录仍可由自己的 ID 命中。
		l.byNumber[item.Number] = &item
	}
}

func (l *retiredPendingLedger) evictOldest() {
	if len(l.records) == 0 {
		return
	}
	oldest := l.records[0]
	copy(l.records, l.records[1:])
	l.records[len(l.records)-1] = nil
	l.records = l.records[:len(l.records)-1]
	if oldest.ID != "" && l.byID[oldest.ID] == oldest {
		delete(l.byID, oldest.ID)
	}
	if oldest.Number != 0 {
		if l.byNumber[oldest.Number] == oldest {
			delete(l.byNumber, oldest.Number)
		}
		l.addRange(oldest.Number)
	}
}

// addRange 把一个确证退役过的编号并入区间摘要，只合并相邻/重叠的区间。
func (l *retiredPendingLedger) addRange(number uint32) {
	if number == 0 {
		return
	}
	l.seq++
	n := uint64(number)
	index := sort.Search(len(l.ranges), func(i int) bool { return uint64(l.ranges[i].Hi)+1 >= n })
	switch {
	case index < len(l.ranges) && uint64(l.ranges[index].Lo) <= n && n <= uint64(l.ranges[index].Hi):
		return
	case index < len(l.ranges) && uint64(l.ranges[index].Hi)+1 == n:
		l.ranges[index].Hi = number
		l.ranges[index].Seq = l.seq
	case index < len(l.ranges) && n+1 == uint64(l.ranges[index].Lo):
		l.ranges[index].Lo = number
		l.ranges[index].Seq = l.seq
	default:
		l.ranges = append(l.ranges, retiredNumberRange{})
		copy(l.ranges[index+1:], l.ranges[index:])
		l.ranges[index] = retiredNumberRange{Lo: number, Hi: number, Seq: l.seq}
		l.mergeAround(index)
		if len(l.ranges) > pendingRetiredRangeLimit {
			l.dropStalestRange()
		}
		return
	}
	l.mergeAround(index)
}

// mergeAround 合并 index 与其前后相邻（Hi+1==Lo）的区间。
func (l *retiredPendingLedger) mergeAround(index int) {
	if index < 0 || index >= len(l.ranges) {
		return
	}
	for index+1 < len(l.ranges) && uint64(l.ranges[index].Hi)+1 >= uint64(l.ranges[index+1].Lo) {
		next := l.ranges[index+1]
		if next.Hi > l.ranges[index].Hi {
			l.ranges[index].Hi = next.Hi
		}
		if next.Seq > l.ranges[index].Seq {
			l.ranges[index].Seq = next.Seq
		}
		l.ranges = append(l.ranges[:index+1], l.ranges[index+2:]...)
	}
	for index > 0 && uint64(l.ranges[index-1].Hi)+1 >= uint64(l.ranges[index].Lo) {
		prev := l.ranges[index-1]
		if l.ranges[index].Hi < prev.Hi {
			l.ranges[index].Hi = prev.Hi
		}
		l.ranges[index].Lo = prev.Lo
		if prev.Seq > l.ranges[index].Seq {
			l.ranges[index].Seq = prev.Seq
		}
		l.ranges = append(l.ranges[:index-1], l.ranges[index:]...)
		index--
	}
}

func (l *retiredPendingLedger) dropStalestRange() {
	if len(l.ranges) == 0 {
		return
	}
	stalest := 0
	for i := range l.ranges {
		if l.ranges[i].Seq < l.ranges[stalest].Seq {
			stalest = i
		}
	}
	l.ranges = append(l.ranges[:stalest], l.ranges[stalest+1:]...)
}

// containsID 判断标识是否仍有记录；记录被淘汰后不会再命中。
func (l *retiredPendingLedger) containsID(id string) bool {
	if l == nil || len(l.byID) == 0 {
		return false
	}
	_, ok := l.byID[strings.TrimSpace(id)]
	return ok
}

// containsNumber 判断数字编号是否有记录，或落在被淘汰记录留下的精确区间内。
func (l *retiredPendingLedger) containsNumber(number uint32) bool {
	if l == nil || number == 0 {
		return false
	}
	if _, ok := l.byNumber[number]; ok {
		return true
	}
	return l.inRanges(number)
}

func (l *retiredPendingLedger) inRanges(number uint32) bool {
	index := sort.Search(len(l.ranges), func(i int) bool { return l.ranges[i].Hi >= number })
	return index < len(l.ranges) && l.ranges[index].Lo <= number
}

// containsRecordNumber 只在仍保留完整记录时命中（不含区间摘要），用于区分证据层级。
func (l *retiredPendingLedger) containsRecordNumber(number uint32) bool {
	if l == nil || number == 0 {
		return false
	}
	_, ok := l.byNumber[number]
	return ok
}

func (l *retiredPendingLedger) recordCount() int {
	if l == nil {
		return 0
	}
	return len(l.records)
}

func (l *retiredPendingLedger) rangeCount() int {
	if l == nil {
		return 0
	}
	return len(l.ranges)
}

// interactionNumber 把交互标识解析为数字编号；非数字（或越界、零）返回 0。
func interactionNumber(id string) uint32 {
	value, err := strconv.ParseUint(strings.TrimSpace(id), 10, 32)
	if err != nil || value == 0 || value > math.MaxUint32 {
		return 0
	}
	return uint32(value)
}
