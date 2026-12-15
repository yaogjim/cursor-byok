package requestlog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func writeShardBody(t *testing.T, store *Store, at time.Time, body string) string {
	t.Helper()
	if err := os.MkdirAll(store.Dir(), 0o700); err != nil {
		t.Fatalf("create shard dir: %v", err)
	}
	path := filepath.Join(store.Dir(), shardName(at, store.loc))
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write shard: %v", err)
	}
	return path
}

func recordLine(t *testing.T, record Record) string {
	t.Helper()
	line, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("marshal record: %v", err)
	}
	return string(line)
}

func namedRecord(at time.Time, id string) Record {
	record := sampleRecord(at, "deepseek-flash")
	record.ModelCallID = id
	record.RequestID = "req-" + id
	return record
}

// 写入中断只落下半行时，已有记录仍可读；崩溃后的第一条追加与该半行拼成坏行被跳过，
// 随后的完整行恢复正常。
func TestListSkipsHalfWrittenTailLine(t *testing.T) {
	store := testStore(t)
	base := fixedNow()
	complete := namedRecord(base.Add(-time.Minute), "complete-call")
	path := writeShardBody(t, store, complete.At, recordLine(t, complete)+"\n")

	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("open shard: %v", err)
	}
	if _, err := file.WriteString(`{"request_id":"half-written","model_call_id":"half`); err != nil {
		t.Fatalf("write half line: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close shard: %v", err)
	}

	result := listAll(t, store, Query{Range: "24h"})
	if result.Total != 1 || result.Items[0].ModelCallID != "complete-call" {
		t.Fatalf("half-written tail must be skipped: %+v", result.Items)
	}

	// 崩溃后继续追加：第一条新记录与半行拼接成坏行，第二条及以上恢复。
	appendRecord(t, store, namedRecord(base.Add(-30*time.Second), "after-crash-1"))
	appendRecord(t, store, namedRecord(base.Add(-20*time.Second), "after-crash-2"))

	result = listAll(t, store, Query{Range: "24h"})
	if result.Total != 2 {
		t.Fatalf("expected 2 readable rows after crash recovery, got %d", result.Total)
	}
	if result.Items[0].ModelCallID != "after-crash-2" || result.Items[1].ModelCallID != "complete-call" {
		t.Fatalf("unexpected rows after crash recovery: %+v", result.Items)
	}
}

// 最后一行缺少换行符是正常的 EOF 收尾，必须被当作完整行读入。
func TestListReadsFinalLineWithoutTrailingNewline(t *testing.T) {
	store := testStore(t)
	base := fixedNow()
	older := namedRecord(base.Add(-2*time.Minute), "older-call")
	newer := namedRecord(base.Add(-time.Minute), "newer-call")
	writeShardBody(t, store, newer.At, recordLine(t, older)+"\n"+recordLine(t, newer))

	result := listAll(t, store, Query{Range: "24h"})
	if result.Total != 2 || len(result.Items) != 2 {
		t.Fatalf("expected 2 rows, got %+v", result.Items)
	}
	if result.Items[0].ModelCallID != "newer-call" || result.Items[1].ModelCallID != "older-call" {
		t.Fatalf("unexpected rows: %+v", result.Items)
	}
}

// 单行文件且没有换行符时同样可读。
func TestListReadsSingleLineWithoutTrailingNewline(t *testing.T) {
	store := testStore(t)
	base := fixedNow()
	only := namedRecord(base.Add(-time.Minute), "only-call")
	writeShardBody(t, store, only.At, recordLine(t, only))

	result := listAll(t, store, Query{Range: "24h"})
	if result.Total != 1 || result.Items[0].ModelCallID != "only-call" {
		t.Fatalf("single line without newline must be readable: %+v", result.Items)
	}
}

// 固定块倒序读取按字节切行；跨块边界的多字节 UTF-8 序列必须原样还原。
func TestScanReverseReassemblesUTF8AcrossBlocks(t *testing.T) {
	store := testStore(t)
	base := fixedNow()
	older := namedRecord(base.Add(-2*time.Minute), "utf8-older")
	older.Model = "模型-日本語-русский-🚀-Ω"
	newer := namedRecord(base.Add(-time.Minute), "utf8-newer")
	newer.Model = "中文模型-🙂-данные"
	newer.RequestModelName = "混合-model-名称"
	path := writeShardBody(t, store, newer.At, recordLine(t, older)+"\n"+recordLine(t, newer)+"\n")

	var got []Record
	// 7 字节的块会在多字节字符与行中间切分，暴露任何按字节拼行的错误。
	if err := scanShardReverse(path, 7, nil, func(record Record) {
		got = append(got, record)
	}); err != nil {
		t.Fatalf("scan shard reverse: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 records, got %d", len(got))
	}
	if got[0].ModelCallID != "utf8-newer" || got[0].Model != newer.Model || got[0].RequestModelName != newer.RequestModelName {
		t.Fatalf("newest record corrupted across blocks: %+v", got[0])
	}
	if got[1].ModelCallID != "utf8-older" || got[1].Model != older.Model {
		t.Fatalf("older record corrupted across blocks: %+v", got[1])
	}
}

// 超过块大小的合法行由 carry 跨块拼接；超过单行上限的坏行被跳过且不影响相邻行。
func TestScanReverseHandlesLongLines(t *testing.T) {
	store := testStore(t)
	base := fixedNow()
	longModel := strings.Repeat("长", 70_000) // 约 210KB，横跨多个 64KB 块
	long := namedRecord(base.Add(-time.Minute), "long-call")
	long.Model = longModel
	newestLine := recordLine(t, long)
	oldestLine := recordLine(t, namedRecord(base.Add(-10*time.Minute), "oldest-call"))
	oversized := strings.Repeat("x", maxScanLineBytes+1024)
	path := writeShardBody(t, store, long.At, oldestLine+"\n"+oversized+"\n"+newestLine+"\n")

	var got []Record
	if err := scanShardReverse(path, scanBlockBytes, nil, func(record Record) {
		got = append(got, record)
	}); err != nil {
		t.Fatalf("scan shard reverse: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 records around the oversized line, got %d", len(got))
	}
	if got[0].ModelCallID != "long-call" || got[0].Model != longModel {
		t.Fatalf("long line not reassembled across blocks")
	}
	if got[1].ModelCallID != "oldest-call" {
		t.Fatalf("unexpected record after oversized line: %+v", got[1])
	}
}

// 跨本地日分片时仍按时间倒序返回，分页可以跨越分片边界，时间窗口只统计窗口内记录。
func TestListOrdersAcrossDayShards(t *testing.T) {
	store := testStore(t)
	local := fixedNow().In(time.Local)
	today := time.Date(local.Year(), local.Month(), local.Day(), 1, 0, 0, 0, time.Local)
	yesterday := today.AddDate(0, 0, -1)
	lateYesterday := yesterday.Add(22 * time.Hour)
	earlyToday := today.Add(time.Hour)
	lateToday := today.Add(2 * time.Hour)
	for _, record := range []Record{
		namedRecord(lateYesterday.UTC(), "yesterday-late"),
		namedRecord(earlyToday.UTC(), "today-early"),
		namedRecord(lateToday.UTC(), "today-late"),
	} {
		appendRecord(t, store, record)
	}
	if entries, err := os.ReadDir(store.Dir()); err != nil || len(entries) != 2 {
		t.Fatalf("expected 2 day shards, entries=%d err=%v", len(entries), err)
	}

	first := listAll(t, store, Query{Range: "7d", Page: 1, PageSize: 2})
	if first.Total != 3 || len(first.Items) != 2 {
		t.Fatalf("page 1 = %+v", first)
	}
	if first.Items[0].ModelCallID != "today-late" || first.Items[1].ModelCallID != "today-early" {
		t.Fatalf("page 1 must be newest first across shards: %+v", first.Items)
	}
	second := listAll(t, store, Query{Range: "7d", Page: 2, PageSize: 2})
	if len(second.Items) != 1 || second.Items[0].ModelCallID != "yesterday-late" {
		t.Fatalf("page 2 must cross the shard boundary: %+v", second.Items)
	}

	todayOnly := listAll(t, store, Query{Range: "today"})
	if todayOnly.Total != 2 || todayOnly.Items[0].ModelCallID != "today-late" {
		t.Fatalf("today window must exclude yesterday shard: %+v", todayOnly.Items)
	}
}

// 追加到达顺序与 At 不一致（批处理补写、时钟回拨）时，列表仍以 At 倒序并保持分页切片。
func TestListSortsOutOfOrderAppends(t *testing.T) {
	store := testStore(t)
	base := fixedNow()
	order := []struct {
		minutes int
		id      string
	}{
		{10, "ten"},
		{5, "five"},
		{8, "eight"},
		{12, "twelve"},
	}
	for _, entry := range order {
		appendRecord(t, store, namedRecord(base.Add(-time.Duration(entry.minutes)*time.Minute), entry.id))
	}

	first := listAll(t, store, Query{Page: 1, PageSize: 3})
	if first.Total != 4 {
		t.Fatalf("expected 4 rows, got %d", first.Total)
	}
	want := []string{"five", "eight", "ten"}
	for index, id := range want {
		if first.Items[index].ModelCallID != id {
			t.Fatalf("page 1 = %+v, want %v", first.Items, want)
		}
	}
	second := listAll(t, store, Query{Page: 2, PageSize: 3})
	if len(second.Items) != 1 || second.Items[0].ModelCallID != "twelve" {
		t.Fatalf("page 2 = %+v, want [twelve]", second.Items)
	}
	if second.Summary.Requests != 4 {
		t.Fatalf("summary must cover all out-of-order rows: %+v", second.Summary)
	}
}

// 预算跨分片共享，且只有有效记录消耗预算：坏行再多也不会挤掉更旧的最近候选。
func TestScanBudgetSharedAcrossShardsAndIgnoresBadLines(t *testing.T) {
	store := testStore(t)
	base := fixedNow()
	local := base.In(time.Local)
	today := time.Date(local.Year(), local.Month(), local.Day(), 1, 0, 0, 0, time.Local)
	yesterday := today.AddDate(0, 0, -1)
	newest, middle, older := "newest-call", "middle-call", "older-call"
	// 真实追加顺序：middle 在前，坏行居中，newest 在文件末尾。
	newerBody := recordLine(t, namedRecord(today.UTC(), middle)) + "\n" +
		"{not json\n{\"model_call_id\":\"\"}\n\n" + recordLine(t, namedRecord(today.Add(time.Hour).UTC(), newest)) + "\n"
	olderPath := writeShardBody(t, store, yesterday, recordLine(t, namedRecord(yesterday.Add(time.Hour).UTC(), older))+"\n")
	newerPath := writeShardBody(t, store, today, newerBody)

	collect := func(budget int) ([]string, int) {
		remaining := budget
		ids := make([]string, 0, budget)
		visit := func(record Record) { ids = append(ids, record.ModelCallID) }
		if err := scanShardReverse(newerPath, 64, &remaining, visit); err != nil {
			t.Fatalf("scan newer shard: %v", err)
		}
		if err := scanShardReverse(olderPath, 64, &remaining, visit); err != nil {
			t.Fatalf("scan older shard: %v", err)
		}
		return ids, remaining
	}

	ids, remaining := collect(2)
	if remaining != 0 {
		t.Fatalf("budget = %d, want 0", remaining)
	}
	if len(ids) != 2 || ids[0] != newest || ids[1] != middle {
		t.Fatalf("ids = %v, want [%s %s] (bad lines must not consume budget)", ids, newest, middle)
	}

	// 预算耗尽后不再读取更旧的分片，也不会越过预算。
	ids, _ = collect(3)
	if len(ids) != 3 || ids[2] != older {
		t.Fatalf("ids = %v, want newest..older across shards", ids)
	}
}

// 并发追加与倒序查询互不干扰：查询不报错、不重复，最终能看到全部完整记录。
func TestConcurrentAppendAndReverseQueries(t *testing.T) {
	store := testStore(t)
	base := fixedNow()
	const seeded = 200
	for index := 0; index < seeded; index++ {
		appendRecord(t, store, namedRecord(base.Add(-time.Duration(index)*time.Second), "seed-"+strconv.Itoa(index)))
	}

	var group sync.WaitGroup
	errorsCh := make(chan error, 8)
	for reader := 0; reader < 4; reader++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for iteration := 0; iteration < 20; iteration++ {
				if _, err := store.List(Query{Range: "24h", Page: 1, PageSize: 50}); err != nil {
					errorsCh <- err
					return
				}
				if _, _, err := store.Distinct("24h"); err != nil {
					errorsCh <- err
					return
				}
			}
		}()
	}
	for writer := 0; writer < 4; writer++ {
		group.Add(1)
		go func(writer int) {
			defer group.Done()
			for index := 0; index < 50; index++ {
				id := "live-" + strconv.Itoa(writer) + "-" + strconv.Itoa(index)
				if err := store.Append(namedRecord(base.Add(-time.Duration(300+index)*time.Millisecond), id)); err != nil {
					errorsCh <- err
					return
				}
			}
		}(writer)
	}
	group.Wait()
	close(errorsCh)
	for err := range errorsCh {
		t.Fatalf("concurrent request log access: %v", err)
	}

	const total = seeded + 4*50
	seen := make(map[string]int, total)
	for page := 1; ; page++ {
		current := listAll(t, store, Query{Range: "24h", Page: page, PageSize: 500})
		if len(current.Items) == 0 {
			if current.Total != total {
				t.Fatalf("total = %d, want %d", current.Total, total)
			}
			break
		}
		for _, item := range current.Items {
			seen[item.ModelCallID]++
		}
	}
	if len(seen) != total {
		t.Fatalf("distinct rows = %d, want %d", len(seen), total)
	}
	for id, count := range seen {
		if count != 1 {
			t.Fatalf("row %q appeared %d times", id, count)
		}
	}
}
