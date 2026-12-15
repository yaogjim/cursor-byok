package requestlog

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
	_ "time/tzdata"
)

// 固定 UTC+8：本地今天 10:00 查询最近 24 小时，昨天 12:00 的记录必须出现在
// 列表、汇总与模型筛选项中，且逐条记录仍保留原始绝对时间。
func TestRecent24HoursAcrossLocalMidnightAtUTCPlus8(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*60*60)
	now := time.Date(2026, 11, 17, 10, 0, 0, 0, loc)
	store := NewStore(t.TempDir(), 30*24*time.Hour)
	store.loc = loc
	store.now = func() time.Time { return now.UTC() }

	yesterdayNoon := time.Date(2026, 11, 16, 12, 0, 0, 0, loc)
	record := namedRecord(yesterdayNoon, "yesterday-noon")
	record.Provider = "yesterday-provider"
	record.Model = "yesterday-model"
	record.RequestModel = "yesterday-request-model"
	record.RequestModelName = "yesterday-model-name"
	appendRecord(t, store, record)
	// 同一昨天分片内但早于滚动 24 小时边界的记录仍须被过滤。
	tooOld := namedRecord(time.Date(2026, 11, 16, 9, 59, 59, 0, loc), "yesterday-too-old")
	tooOld.Provider = "too-old-provider"
	tooOld.Model = "too-old-model"
	appendRecord(t, store, tooOld)

	entries, err := os.ReadDir(store.Dir())
	if err != nil {
		t.Fatalf("read shard dir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "requests-20261116.jsonl" {
		t.Fatalf("expected yesterday local shard, got %v", entries)
	}

	result := listAll(t, store, Query{Range: "24h"})
	if result.Total != 1 || len(result.Items) != 1 {
		t.Fatalf("24h list total=%d items=%+v, want yesterday noon record", result.Total, result.Items)
	}
	if result.Summary.Requests != 1 || result.Summary.InputTokens != 500 || result.Summary.OutputTokens != 20 {
		t.Fatalf("summary = %+v, want one record with 500 input / 20 output tokens", result.Summary)
	}
	item := result.Items[0]
	if item.ModelCallID != "yesterday-noon" {
		t.Fatalf("model call id = %q, want yesterday-noon", item.ModelCallID)
	}
	if !item.At.Equal(yesterdayNoon.UTC()) {
		t.Fatalf("absolute time = %s, want %s", item.At.Format(time.RFC3339Nano), yesterdayNoon.UTC().Format(time.RFC3339Nano))
	}
	if item.At.Location() != time.UTC {
		t.Fatalf("absolute time location = %v, want UTC", item.At.Location())
	}
	if got := item.At.Format(time.RFC3339); got != "2026-11-16T04:00:00Z" {
		t.Fatalf("absolute time = %s, want 2026-11-16T04:00:00Z", got)
	}

	byModel := listAll(t, store, Query{Range: "24h", Model: "yesterday-model"})
	if byModel.Total != 1 || len(byModel.Items) != 1 || !byModel.Items[0].At.Equal(yesterdayNoon.UTC()) {
		t.Fatalf("model filtered list = %+v, want yesterday record with absolute time", byModel)
	}

	providers, models, err := store.Distinct("24h")
	if err != nil {
		t.Fatalf("distinct: %v", err)
	}
	if !containsString(providers, "yesterday-provider") || containsString(providers, "too-old-provider") {
		t.Fatalf("providers = %v, want only yesterday-provider within rolling 24h", providers)
	}
	for _, want := range []string{"yesterday-model", "yesterday-request-model", "yesterday-model-name"} {
		if !containsString(models, want) {
			t.Fatalf("models = %v, want %q", models, want)
		}
	}
	if containsString(models, "too-old-model") {
		t.Fatalf("models = %v, must exclude too-old-model outside rolling 24h", models)
	}
}

// 各时区与夏令时场景下，窗口起点必须落在当地日历零点（24h 保持滚动 24 小时），
// 边界包含起点、排除起点前 1ns 与当前时间之后；List 与 Distinct 口径一致。
func TestRangeWindowsUseLocalCalendarMidnight(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("load America/New_York: %v", err)
	}
	plus8 := time.FixedZone("UTC+8", 8*60*60)
	minus5 := time.FixedZone("UTC-5", -5*60*60)
	plus530 := time.FixedZone("UTC+5:30", 5*60*60+30*60)

	scenarios := []struct {
		name string
		loc  *time.Location
		now  time.Time
	}{
		{"utc", time.UTC, time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)},
		{"utc_plus_8", plus8, time.Date(2026, 11, 17, 10, 0, 0, 0, plus8)},
		{"utc_minus_5", minus5, time.Date(2026, 11, 17, 10, 0, 0, 0, minus5)},
		{"utc_plus_5_30", plus530, time.Date(2026, 11, 17, 10, 0, 0, 0, plus530)},
		{"dst_spring_forward", ny, time.Date(2026, 3, 10, 10, 0, 0, 0, ny)},
		{"dst_spring_day", ny, time.Date(2026, 3, 8, 10, 0, 0, 0, ny)},
		{"dst_fall_back", ny, time.Date(2026, 11, 5, 10, 0, 0, 0, ny)},
		{"dst_fall_day", ny, time.Date(2026, 11, 1, 10, 0, 0, 0, ny)},
	}

	for _, scenario := range scenarios {
		scenario := scenario
		t.Run(scenario.name, func(t *testing.T) {
			for _, rangeName := range []string{"today", "24h", "7d", "30d"} {
				rangeName := rangeName
				t.Run(rangeName, func(t *testing.T) {
					store := NewStore(t.TempDir(), 30*24*time.Hour)
					store.loc = scenario.loc
					now := scenario.now
					store.now = func() time.Time { return now.UTC() }

					localNow := now.In(scenario.loc)
					dayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, scenario.loc)
					var start time.Time
					switch rangeName {
					case "today":
						start = dayStart
					case "24h":
						start = now.Add(-24 * time.Hour)
					case "7d":
						start = dayStart.AddDate(0, 0, -6)
					case "30d":
						start = dayStart.AddDate(0, 0, -(shardRetentionDays - 1))
					}
					start = start.UTC()

					inRecord := namedRecord(start, "in-"+rangeName)
					inRecord.Provider = "in-provider"
					inRecord.Model = "in-model"
					nowRecord := namedRecord(now, "at-now-"+rangeName)
					nowRecord.Provider = "in-provider"
					nowRecord.Model = "at-now-model"
					outRecord := namedRecord(start.Add(-time.Nanosecond), "out-"+rangeName)
					outRecord.Provider = "out-provider"
					outRecord.Model = "out-model"
					future := namedRecord(now.Add(time.Nanosecond), "future-"+rangeName)
					future.Provider = "future-provider"
					future.Model = "future-model"
					for _, record := range []Record{inRecord, nowRecord, outRecord, future} {
						appendRecord(t, store, record)
					}

					result := listAll(t, store, Query{Range: rangeName})
					if result.Total != 2 || len(result.Items) != 2 ||
						result.Items[0].ModelCallID != "at-now-"+rangeName ||
						result.Items[1].ModelCallID != "in-"+rangeName {
						t.Fatalf("%s window items = %+v, want at-now and in-%s only", rangeName, result.Items, rangeName)
					}
					if !result.Items[0].At.Equal(now.UTC()) || !result.Items[1].At.Equal(start) {
						t.Fatalf("absolute times = [%s %s], want [%s %s]",
							result.Items[0].At.Format(time.RFC3339Nano),
							result.Items[1].At.Format(time.RFC3339Nano),
							now.UTC().Format(time.RFC3339Nano),
							start.Format(time.RFC3339Nano))
					}

					providers, models, distinctErr := store.Distinct(rangeName)
					if distinctErr != nil {
						t.Fatalf("distinct: %v", distinctErr)
					}
					if len(providers) != 1 || providers[0] != "in-provider" {
						t.Fatalf("%s providers = %v, want [in-provider]", rangeName, providers)
					}
					if !containsString(models, "in-model") || !containsString(models, "at-now-model") ||
						containsString(models, "out-model") || containsString(models, "future-model") {
						t.Fatalf("%s models = %v, want in-window models only", rangeName, models)
					}
				})
			}
		})
	}
}

// 后台清理的“每天至多一次”必须按当地日历日判定；UTC+8 同一本地日内
// 07:00 与 23:00 跨过 UTC 日期边界，不得触发第二次目录扫描。
func TestPruneRunsAtMostOncePerLocalCalendarDay(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*60*60)
	store := NewStore(t.TempDir(), 30*24*time.Hour)
	store.loc = loc
	day := time.Date(2026, 11, 17, 0, 0, 0, 0, loc)
	store.now = func() time.Time { return day.Add(7 * time.Hour).UTC() }

	appendRecord(t, store, namedRecord(day.Add(7*time.Hour), "early"))
	store.WaitPrune()
	store.mu.Lock()
	firstPrune := store.lastPrune
	store.mu.Unlock()
	if firstPrune.IsZero() {
		t.Fatal("expected a prune to be scheduled on first append")
	}

	appendRecord(t, store, namedRecord(day.Add(23*time.Hour), "late-same-local-day"))
	store.WaitPrune()
	store.mu.Lock()
	secondPrune := store.lastPrune
	store.mu.Unlock()
	if !secondPrune.Equal(firstPrune) {
		t.Fatalf("prune rescheduled within the same local day: %v -> %v", firstPrune, secondPrune)
	}

	nextDay := day.AddDate(0, 0, 1).Add(time.Hour)
	appendRecord(t, store, namedRecord(nextDay, "next-local-day"))
	store.WaitPrune()
	store.mu.Lock()
	thirdPrune := store.lastPrune
	store.mu.Unlock()
	if !thirdPrune.After(firstPrune) {
		t.Fatalf("prune was not rescheduled on the next local day: %v -> %v", firstPrune, thirdPrune)
	}
}

// 清理截止日必须按当地日历日判定：只删除整日都早于保留窗口的分片，
// 截止时刻所在当地日期的分片仍可能包含保留期内记录，不得扩大删除范围。
func TestPruneKeepsCutoffLocalDateShard(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("load America/New_York: %v", err)
	}
	plus8 := time.FixedZone("UTC+8", 8*60*60)
	minus5 := time.FixedZone("UTC-5", -5*60*60)

	scenarios := []struct {
		name string
		loc  *time.Location
		now  time.Time
	}{
		{"utc", time.UTC, time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)},
		{"utc_plus_8", plus8, time.Date(2026, 11, 17, 10, 0, 0, 0, plus8)},
		{"utc_minus_5", minus5, time.Date(2026, 11, 17, 10, 0, 0, 0, minus5)},
		{"dst_fall_back", ny, time.Date(2026, 11, 5, 10, 0, 0, 0, ny)},
	}

	for _, scenario := range scenarios {
		scenario := scenario
		t.Run(scenario.name, func(t *testing.T) {
			store := NewStore(t.TempDir(), 30*24*time.Hour)
			store.loc = scenario.loc
			now := scenario.now
			store.now = func() time.Time { return now.UTC() }
			if err := os.MkdirAll(store.Dir(), 0o700); err != nil {
				t.Fatalf("create shard dir: %v", err)
			}

			cutoff := now.Add(-store.retention)
			cutoffLocal := cutoff.In(scenario.loc)
			cutoffDay := time.Date(cutoffLocal.Year(), cutoffLocal.Month(), cutoffLocal.Day(), 0, 0, 0, 0, scenario.loc)
			shardPath := func(at time.Time) string {
				return filepath.Join(store.Dir(), shardName(at, store.loc))
			}
			expired := shardPath(cutoffDay.AddDate(0, 0, -1))
			boundary := shardPath(cutoffDay)
			kept := shardPath(cutoffDay.AddDate(0, 0, 1))
			for _, path := range []string{expired, boundary, kept} {
				if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
					t.Fatalf("write shard %s: %v", path, err)
				}
			}

			appendRecord(t, store, namedRecord(now, "trigger-prune"))
			store.WaitPrune()

			if _, err := os.Stat(expired); !os.IsNotExist(err) {
				t.Fatalf("fully expired shard should be pruned, stat err=%v", err)
			}
			if _, err := os.Stat(boundary); err != nil {
				t.Fatalf("cutoff local date shard must be kept, stat err=%v", err)
			}
			if _, err := os.Stat(kept); err != nil {
				t.Fatalf("newer shard must be kept, stat err=%v", err)
			}
		})
	}
}

// 跨两个本地日分片时，List 与 Distinct 共享同一份 200k 有效记录预算：
// 最新分片优先、续读旧分片，坏行/空行不占预算，超出预算的最旧记录被裁掉。
func TestScanBudgetSharedAcrossLocalDayShards(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*60*60)
	now := time.Date(2026, 11, 17, 10, 0, 0, 0, loc)
	store := NewStore(t.TempDir(), 30*24*time.Hour)
	store.loc = loc
	store.now = func() time.Time { return now.UTC() }
	if err := os.MkdirAll(store.Dir(), 0o700); err != nil {
		t.Fatalf("create shard dir: %v", err)
	}

	const todayCount = 120_000
	const yesterdayCount = maxScanRecords - todayCount + 1 // 80,001，比预算多 1 条
	const step = 100 * time.Millisecond

	writeShard := func(shardAt, newest time.Time, count int, label string, decorate func(index int, record *Record)) {
		t.Helper()
		path := filepath.Join(store.Dir(), shardName(shardAt, store.loc))
		file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatalf("create shard %s: %v", path, err)
		}
		writer := bufio.NewWriterSize(file, 1<<20)
		for index := count - 1; index >= 0; index-- {
			record := sampleRecord(newest.Add(-time.Duration(index)*step), "bulk-model")
			record.ModelCallID = label + "-" + strconv.Itoa(index)
			record.RequestID = "req-" + label + "-" + strconv.Itoa(index)
			if decorate != nil {
				decorate(index, &record)
			}
			line, marshalErr := json.Marshal(record)
			if marshalErr != nil {
				t.Fatalf("marshal seed record: %v", marshalErr)
			}
			if _, writeErr := writer.Write(line); writeErr != nil {
				t.Fatalf("write seed record: %v", writeErr)
			}
			if writeErr := writer.WriteByte('\n'); writeErr != nil {
				t.Fatalf("write seed newline: %v", writeErr)
			}
			if index%1000 == 0 {
				if _, writeErr := writer.WriteString("{not json\n\n{\"model_call_id\":\"\"}\n"); writeErr != nil {
					t.Fatalf("write corrupt lines: %v", writeErr)
				}
			}
		}
		if _, writeErr := writer.WriteString("{broken tail\n"); writeErr != nil {
			t.Fatalf("write tail corrupt line: %v", writeErr)
		}
		if err := writer.Flush(); err != nil {
			t.Fatalf("flush shard: %v", err)
		}
		if err := file.Close(); err != nil {
			t.Fatalf("close shard: %v", err)
		}
	}

	todayNewest := now
	writeShard(todayNewest, todayNewest, todayCount, "today", func(index int, record *Record) {
		if index == 0 {
			record.Provider = "newest-provider"
			record.Model = "newest-model"
			record.RequestModel = "newest-request-model"
			record.RequestModelName = "newest-model-name"
		}
	})
	yesterdayNewest := time.Date(2026, 11, 16, 23, 59, 59, 0, loc)
	writeShard(yesterdayNewest, yesterdayNewest, yesterdayCount, "yesterday", func(index int, record *Record) {
		switch index {
		case yesterdayCount - 1:
			record.Provider = "trimmed-provider"
			record.Model = "trimmed-model"
		case yesterdayCount - 2:
			record.Provider = "kept-provider"
			record.Model = "kept-model"
			record.RequestModel = "kept-request-model"
			record.RequestModelName = "kept-model-name"
		}
	})

	result := listAll(t, store, Query{Range: "24h", PageSize: 1})
	if result.Total != maxScanRecords {
		t.Fatalf("scanned valid rows across day shards = %d, want shared cap %d", result.Total, maxScanRecords)
	}
	if len(result.Items) != 1 || result.Items[0].ModelCallID != "today-0" {
		t.Fatalf("first page must keep newest cross-day record: %+v", result.Items)
	}
	if !result.Items[0].At.Equal(now.UTC()) {
		t.Fatalf("absolute time = %s, want %s", result.Items[0].At.Format(time.RFC3339Nano), now.UTC().Format(time.RFC3339Nano))
	}

	providers, models, err := store.Distinct("24h")
	if err != nil {
		t.Fatalf("distinct: %v", err)
	}
	for _, want := range []string{"newest-provider", "kept-provider"} {
		if !containsString(providers, want) {
			t.Fatalf("providers = %v, want %q", providers, want)
		}
	}
	if containsString(providers, "trimmed-provider") {
		t.Fatalf("providers = %v, must not contain trimmed-provider beyond shared cap", providers)
	}
	for _, want := range []string{"newest-model", "newest-request-model", "newest-model-name", "kept-model", "kept-request-model", "kept-model-name"} {
		if !containsString(models, want) {
			t.Fatalf("models = %v, want %q", models, want)
		}
	}
	if containsString(models, "trimmed-model") {
		t.Fatalf("models = %v, must not contain trimmed-model beyond shared cap", models)
	}
}
