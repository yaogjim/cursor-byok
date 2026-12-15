// Package requestlog 维护本机请求索引：每次业务模型调用追加一行，供请求列表分页查询。
//
// 索引按本地日期分片（requests-YYYYMMDD.jsonl），只追加不重写；行内不含消息正文、
// prompt、tool result、图片字节或费用，只保留计数与标识。写入与读取失败都只影响
// 列表展示，不阻断主链路。
package requestlog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	shardDirname    = "requests"
	shardPrefix     = "requests-"
	shardExtension  = ".jsonl"
	shardDateLayout = "20060102"

	defaultPageSize = 50
	maxPageSize     = 500
	// maxScanRecords 限制单次查询解析的行数：时间范围越大命中越多，
	// 超过上限的旧行不再计入，保证界面查询耗时有界。
	maxScanRecords = 200_000
	// scanBlockBytes 是倒序读取分片的固定块大小：查询从文件尾部逐块向前，
	// 最近的记录总是先被读到，不受历史规模影响。
	scanBlockBytes = 64 * 1024
	// maxScanLineBytes 是单行上限：超过它的行视为损坏行跳过，
	// 避免一条异常长行把整次列表查询拖成无界内存。
	maxScanLineBytes = 1024 * 1024
)

// statusFailed 是所有非成功收口的统一筛选值。
const statusFailed = "failed"

type Record struct {
	RequestID        string    `json:"request_id"`
	ConversationID   string    `json:"conversation_id,omitempty"`
	ModelCallID      string    `json:"model_call_id"`
	RequestModel     string    `json:"request_model,omitempty"`
	RequestModelName string    `json:"request_model_name,omitempty"`
	Provider         string    `json:"provider,omitempty"`
	Model            string    `json:"model,omitempty"`
	InputTokens      int64     `json:"input_tokens"`
	OutputTokens     int64     `json:"output_tokens"`
	CacheReadTokens  int64     `json:"cache_read_tokens"`
	CacheWriteTokens int64     `json:"cache_write_tokens"`
	TTFTMS           int64     `json:"ttft_ms"`
	DurationMS       int64     `json:"duration_ms"`
	StatusCode       int       `json:"status_code,omitempty"`
	ErrorCategory    string    `json:"error_category,omitempty"`
	Status           string    `json:"status"`
	At               time.Time `json:"at"`
}

// Query 描述一次列表查询。Page 从 1 开始；PageSize<=0 时使用默认页大小。
type Query struct {
	Range    string
	Provider string
	Model    string
	Status   string
	Page     int
	PageSize int
}

type Summary struct {
	Requests         int   `json:"requests"`
	InputTokens      int64 `json:"inputTokens"`
	OutputTokens     int64 `json:"outputTokens"`
	CacheReadTokens  int64 `json:"cacheReadTokens"`
	CacheWriteTokens int64 `json:"cacheWriteTokens"`
}

// Result 的 Items 只含当前页；Total 与 Summary 覆盖全部命中行。
type Result struct {
	Items    []Record `json:"items"`
	Total    int      `json:"total"`
	Page     int      `json:"page"`
	PageSize int      `json:"pageSize"`
	Summary  Summary  `json:"summary"`
}

type Store struct {
	dir       string
	retention time.Duration
	now       func() time.Time
	// loc 在构造时捕获本地时区，分片命名、窗口与清理共享同一时区，
	// 不随后续全局 time.Local 变化漂移。
	loc *time.Location

	mu sync.Mutex
	// lastPrune 记录上次清理的日期，把目录扫描从每次追加降为每天一次，
	// 避免主链路每次模型调用收口都承担可变磁盘开销。
	lastPrune time.Time
	pruneBusy bool
	// pruneDone 在后台清理结束时被关闭，供 Close/测试等待，避免进程退出时清理未落地。
	pruneDone chan struct{}
}

func NewStore(historyRoot string, retention time.Duration) *Store {
	loc := time.Local
	if loc == nil {
		loc = time.UTC
	}
	return &Store{
		dir:       filepath.Join(strings.TrimSpace(historyRoot), shardDirname),
		retention: retention,
		now:       time.Now,
		loc:       loc,
	}
}

func (store *Store) Dir() string {
	if store == nil {
		return ""
	}
	return store.dir
}

// Append 追加一条请求记录。缺少 ModelCallID 的记录视为无效并直接忽略。
func (store *Store) Append(record Record) error {
	if store == nil || strings.TrimSpace(store.dir) == "" {
		return nil
	}
	record = normalizeRecord(record)
	if record.ModelCallID == "" {
		return nil
	}
	line, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("marshal request record: %w", err)
	}
	line = append(line, '\n')

	store.mu.Lock()
	defer store.mu.Unlock()
	if err := os.MkdirAll(store.dir, 0o755); err != nil {
		return fmt.Errorf("create request index dir: %w", err)
	}
	store.maybePruneLocked(record.At)

	path := filepath.Join(store.dir, shardName(record.At, store.loc))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open request shard: %w", err)
	}
	defer file.Close()
	if _, err := file.Write(line); err != nil {
		return fmt.Errorf("append request shard: %w", err)
	}
	return nil
}

// Distinct 返回当前窗口内出现过的供应商与实际模型，供筛选下拉使用；不含跨窗口的历史值。
func (store *Store) Distinct(rangeName string) (providers []string, models []string, err error) {
	providers = make([]string, 0)
	models = make([]string, 0)
	if store == nil || strings.TrimSpace(store.dir) == "" {
		return providers, models, nil
	}
	start, end := rangeWindow(rangeName, store.now(), store.loc)
	shards, listErr := store.shardsSince(start)
	if listErr != nil {
		return providers, models, listErr
	}
	providerSet := make(map[string]struct{})
	modelSet := make(map[string]struct{})
	if readErr := scanRecent(shards, func(record Record) {
		if !record.At.Before(start) && !record.At.After(end) {
			if record.Provider != "" {
				providerSet[record.Provider] = struct{}{}
			}
			if record.Model != "" {
				modelSet[record.Model] = struct{}{}
			}
			if record.RequestModel != "" {
				modelSet[record.RequestModel] = struct{}{}
			}
			if record.RequestModelName != "" {
				modelSet[record.RequestModelName] = struct{}{}
			}
		}
	}); readErr != nil {
		return providers, models, readErr
	}
	return sortedKeys(providerSet), sortedKeys(modelSet), nil
}

func sortedKeys(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// List 按时间倒序返回当前页，并给出全部命中行的总数与 token 汇总。
func (store *Store) List(query Query) (Result, error) {
	result := Result{Items: make([]Record, 0)}
	if store == nil || strings.TrimSpace(store.dir) == "" {
		result.Page, result.PageSize = normalizePage(query)
		return result, nil
	}
	result.Page, result.PageSize = normalizePage(query)
	start, end := rangeWindow(query.Range, store.now(), store.loc)
	provider := strings.ToLower(strings.TrimSpace(query.Provider))
	model := strings.TrimSpace(query.Model)
	status := strings.ToLower(strings.TrimSpace(query.Status))
	if status != "" && status != statusFailed {
		// 目前只支持“失败”这一非全量状态；其它取值按全量处理。
		status = ""
	}

	shards, err := store.shardsSince(start)
	if err != nil {
		return result, err
	}
	// 分片按日期升序，倒序读入可优先拿到最新行；扫描行数有界，
	// 保证即便跨 30 天满量历史，单次查询耗时也不会无限增长。
	matched := make([]Record, 0, 256)
	if readErr := scanRecent(shards, func(record Record) {
		if !record.At.Before(start) && !record.At.After(end) &&
			matchesProvider(record, provider) &&
			matchesModel(record, model) &&
			matchesStatus(record, status) {
			matched = append(matched, record)
		}
	}); readErr != nil {
		return result, readErr
	}
	// 分片内按物理写入顺序倒读，通常即时间倒序；乱序或时钟回拨时仍以 At 为准。
	sort.SliceStable(matched, func(left, right int) bool {
		return matched[left].At.After(matched[right].At)
	})

	for _, record := range matched {
		result.Summary.Requests++
		result.Summary.InputTokens += record.InputTokens
		result.Summary.OutputTokens += record.OutputTokens
		result.Summary.CacheReadTokens += record.CacheReadTokens
		result.Summary.CacheWriteTokens += record.CacheWriteTokens
	}
	result.Total = len(matched)

	offset := (result.Page - 1) * result.PageSize
	if offset >= len(matched) {
		return result, nil
	}
	limit := offset + result.PageSize
	if limit > len(matched) {
		limit = len(matched)
	}
	result.Items = append(result.Items, matched[offset:limit]...)
	return result, nil
}

func normalizePage(query Query) (int, int) {
	page := query.Page
	if page <= 0 {
		page = 1
	}
	pageSize := query.PageSize
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}
	return page, pageSize
}

func normalizeRecord(record Record) Record {
	record.RequestID = strings.TrimSpace(record.RequestID)
	record.ConversationID = strings.TrimSpace(record.ConversationID)
	record.ModelCallID = strings.TrimSpace(record.ModelCallID)
	record.RequestModel = strings.TrimSpace(record.RequestModel)
	record.RequestModelName = strings.TrimSpace(record.RequestModelName)
	record.Provider = strings.TrimSpace(record.Provider)
	record.Model = strings.TrimSpace(record.Model)
	record.ErrorCategory = strings.TrimSpace(record.ErrorCategory)
	record.Status = strings.TrimSpace(record.Status)
	record.InputTokens = nonNegative(record.InputTokens)
	record.OutputTokens = nonNegative(record.OutputTokens)
	record.CacheReadTokens = nonNegative(record.CacheReadTokens)
	record.CacheWriteTokens = nonNegative(record.CacheWriteTokens)
	record.TTFTMS = nonNegative(record.TTFTMS)
	record.DurationMS = nonNegative(record.DurationMS)
	if record.StatusCode < 0 {
		record.StatusCode = 0
	}
	if record.At.IsZero() {
		record.At = time.Now().UTC()
	} else {
		record.At = record.At.UTC()
	}
	return record
}

func nonNegative(value int64) int64 {
	if value < 0 {
		return 0
	}
	return value
}

// localDayStart 返回 at 在 loc 中所在当地日历日的零点。
func localDayStart(at time.Time, loc *time.Location) time.Time {
	local := at.In(loc)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
}

// rangeWindow 返回查询窗口（起始与结束均含）。
// today/7d/30d 先在 loc 的当地日历上定位零点并减天数，再转回 UTC；24h 仍是绝对滚动窗口。
func rangeWindow(rangeName string, now time.Time, loc *time.Location) (time.Time, time.Time) {
	end := now.UTC()
	todayStart := localDayStart(end, loc)
	startDaysAgo := func(days int) time.Time {
		return todayStart.AddDate(0, 0, -days).UTC()
	}
	switch strings.ToLower(strings.TrimSpace(rangeName)) {
	case "", "all", "30d":
		return startDaysAgo(shardRetentionDays - 1), end
	case "today":
		return todayStart.UTC(), end
	case "24h":
		return end.Add(-24 * time.Hour), end
	case "7d":
		return startDaysAgo(6), end
	default:
		return startDaysAgo(shardRetentionDays - 1), end
	}
}

const shardRetentionDays = 30

func matchesProvider(record Record, provider string) bool {
	return provider == "" || strings.ToLower(record.Provider) == provider
}

// matchesModel 同时匹配实际模型、请求模型与请求模型名称，方便按客户端看到的模型名过滤。
func matchesModel(record Record, model string) bool {
	if model == "" {
		return true
	}
	return record.Model == model || record.RequestModel == model || record.RequestModelName == model
}

func matchesStatus(record Record, status string) bool {
	if status == "" {
		return true
	}
	return strings.ToLower(record.Status) != "completed"
}

func shardName(at time.Time, loc *time.Location) string {
	return shardPrefix + at.In(loc).Format(shardDateLayout) + shardExtension
}

func shardDate(name string, loc *time.Location) (time.Time, bool) {
	if !strings.HasPrefix(name, shardPrefix) || !strings.HasSuffix(name, shardExtension) {
		return time.Time{}, false
	}
	value := strings.TrimSuffix(strings.TrimPrefix(name, shardPrefix), shardExtension)
	parsed, err := time.ParseInLocation(shardDateLayout, value, loc)
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
}

// pruneLocked 在写入前删除超出保留期的分片。分片为空目录时无操作。
// maybePruneLocked 每个本地日期至多触发一次清理，且不阻塞调用方：
// 真正删除放入独立 goroutine，只在后台短暂持锁，避免拖慢主链路收口。
func (store *Store) maybePruneLocked(now time.Time) {
	if store.retention <= 0 || store.pruneBusy {
		return
	}
	today := localDayStart(now, store.loc)
	if !store.lastPrune.IsZero() && !today.After(localDayStart(store.lastPrune, store.loc)) {
		return
	}
	store.lastPrune = now
	store.pruneBusy = true
	done := make(chan struct{})
	store.pruneDone = done
	go func(at time.Time) {
		defer close(done)
		store.mu.Lock()
		defer store.mu.Unlock()
		defer func() { store.pruneBusy = false }()
		store.pruneLocked(at)
	}(now)
}

// WaitPrune 等待进行中的后台清理结束；没有清理在进行时立即返回。
// 供应用关闭与测试使用，保证清理结果确定性可见。
func (store *Store) WaitPrune() {
	if store == nil {
		return
	}
	store.mu.Lock()
	done := store.pruneDone
	store.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (store *Store) pruneLocked(now time.Time) {
	if store.retention <= 0 {
		return
	}
	// 只删除整日都早于保留截止时刻的分片；截止时刻所在当地日期仍可能有
	// 保留期内的记录，保留该分片，避免按绝对时刻比较扩大删除范围。
	cutoffDay := localDayStart(now.Add(-store.retention), store.loc)
	entries, err := os.ReadDir(store.dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		windowStart, ok := shardDate(entry.Name(), store.loc)
		if !ok || !windowStart.Before(cutoffDay) {
			continue
		}
		_ = os.Remove(filepath.Join(store.dir, entry.Name()))
	}
}

// shards 返回按日期升序排列的分片路径。
func (store *Store) shards() ([]string, error) {
	return store.shardsSince(time.Time{})
}

// shardsSince 只返回窗口起点所在日及之后的分片，避免为小窗口读入全部历史。
func (store *Store) shardsSince(since time.Time) ([]string, error) {
	entries, err := os.ReadDir(store.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read request index dir: %w", err)
	}
	type shardEntry struct {
		path string
		date time.Time
	}
	shards := make([]shardEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		date, ok := shardDate(entry.Name(), store.loc)
		if !ok {
			continue
		}
		if !since.IsZero() && date.Before(localDayStart(since, store.loc)) {
			continue
		}
		shards = append(shards, shardEntry{path: filepath.Join(store.dir, entry.Name()), date: date})
	}
	sort.Slice(shards, func(left, right int) bool {
		return shards[left].date.Before(shards[right].date)
	})
	paths := make([]string, 0, len(shards))
	for _, shard := range shards {
		paths = append(paths, shard.path)
	}
	return paths, nil
}

// scanRecent 按“日期最新的分片先读、分片内最新的行先读”的顺序回调记录。
// 预算 maxScanRecords 在所有分片之间共享，且只有解析成功的有效记录才消耗预算：
// 坏行、空行与跨块残片不会挤占最近数据的名额。
func scanRecent(shards []string, visit func(Record)) error {
	budget := maxScanRecords
	for index := len(shards) - 1; index >= 0 && budget > 0; index-- {
		if err := scanShardReverse(shards[index], scanBlockBytes, &budget, visit); err != nil {
			return err
		}
	}
	return nil
}

// parseRecordLine 解析一行索引；空行、损坏行和缺少模型调用 ID 的行都视为无效。
func parseRecordLine(line []byte) (Record, bool) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return Record{}, false
	}
	var record Record
	if err := json.Unmarshal(line, &record); err != nil {
		return Record{}, false
	}
	if strings.TrimSpace(record.ModelCallID) == "" {
		return Record{}, false
	}
	return record, true
}

// scanShardReverse 从文件尾部按固定大小块倒序读取分片，逐条回调有效记录。
// 倒序是“保留最近记录”的前提：正向读取会被历史行先耗尽预算。
//
// 分片尾部可能出现两类残片：写入中断留下的半行，以及最后一行缺少换行符。
// 前者解析失败被跳过；后者（无换行）在 EOF 处仍按完整行处理。跨块的 UTF-8
// 序列与超长行通过 carry 拼接还原，按字节切行不会截断多字节字符。
func scanShardReverse(path string, blockBytes int, budget *int, visit func(Record)) error {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("open request shard: %w", err)
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("stat request shard: %w", err)
	}
	size := info.Size()
	if size == 0 {
		return nil
	}
	if blockBytes <= 0 {
		blockBytes = scanBlockBytes
	}

	// accept 解析一行并消耗预算；返回 false 表示预算已耗尽。
	accept := func(line []byte) bool {
		record, ok := parseRecordLine(line)
		if !ok {
			return true
		}
		if budget != nil {
			if *budget <= 0 {
				return false
			}
			*budget--
		}
		visit(record)
		return budget == nil || *budget > 0
	}

	// 复用同一块读缓冲：每轮只把上次的行尾残片拼到尾部，
	// 不随历史规模产生额外的整块复制（预算内扫描的内存开销近似常数）。
	// 初始容量覆盖普通行；只有超长行才按需扩容到单行上限。
	buffer := make([]byte, blockBytes+64*1024)
	carry := make([]byte, 0, 1024) // 更靠前块的行尾残片，等待与后续块的块首拼接
	oversized := false
	offset := size
	for offset > 0 {
		step := int64(blockBytes)
		if step > offset {
			step = offset
		}
		offset -= step
		if needed := int(step) + len(carry); needed > len(buffer) {
			buffer = make([]byte, needed)
		}
		if _, err := file.ReadAt(buffer[:step], offset); err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("read request shard: %w", err)
		}
		copy(buffer[step:], carry)
		data := buffer[:step+int64(len(carry))]
		end := len(data)
		for {
			newline := bytes.LastIndexByte(data[:end], '\n')
			if newline < 0 {
				break
			}
			line := data[newline+1 : end]
			if oversized {
				// 超长行的残余，直接丢弃。
				oversized = false
			} else if !accept(line) {
				return nil
			}
			end = newline
		}
		// 残片必须复制出读缓冲：下一轮 ReadAt 会覆盖 buffer。
		carry = append(carry[:0], data[:end]...)
		if len(carry) > maxScanLineBytes {
			carry = carry[:0]
			oversized = true
		}
	}
	// 文件第一行没有前置换行符；可能是缺换行的最后一行，也可能是首行。
	if len(carry) > 0 && !oversized {
		accept(carry)
	}
	return nil
}
