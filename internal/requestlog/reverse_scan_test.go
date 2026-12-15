package requestlog

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// realOrderStep 让 maxScanRecords+1 条记录仍落在同一个本地日分片内：
// 200001 × 200ms ≈ 11.1 小时，从本地正午向前回推不会跨日。
const realOrderStep = 200 * time.Millisecond

// newRealOrderStore 返回一个以本地正午为“当前时间”的 Store，
// 并把测试写入时间固定在这个本地日内，避免依赖运行机器的时区。
func newRealOrderStore(t *testing.T) (*Store, time.Time) {
	t.Helper()
	store := NewStore(t.TempDir(), 30*24*time.Hour)
	base := time.Date(2026, 11, 17, 12, 0, 0, 0, time.Local).UTC()
	store.now = func() time.Time { return base }
	return store, base
}

// seedRealAppendOrder 按真实收口顺序写同一个分片：旧记录先追加，最新记录在文件末尾。
// 字节与 Append 完全一致（同样的 JSON 编码 + 换行），只是用单条追加流写入，
// 避免 20 万次 open/close 把测试耗时变成 fs 基准。
// 最新一条记录使用独有的供应商与模型，便于断言预算裁剪后仍保留最近数据。
func seedRealAppendOrder(tb testing.TB, store *Store, base time.Time, total int) {
	tb.Helper()
	if err := os.MkdirAll(store.Dir(), 0o700); err != nil {
		tb.Fatalf("create shard dir: %v", err)
	}
	path := filepath.Join(store.Dir(), shardName(base, store.loc))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		tb.Fatalf("open shard: %v", err)
	}
	writer := bufio.NewWriterSize(file, 1<<20)
	for index := 0; index < total; index++ {
		at := base.Add(-time.Duration(total-1-index) * realOrderStep)
		record := sampleRecord(at, "bulk-model")
		record.ModelCallID = "cap-" + strconv.Itoa(index)
		if index == total-1 {
			record.Provider = "newest-provider"
			record.Model = "newest-model"
			record.RequestModel = "newest-request-model"
		}
		line, marshalErr := json.Marshal(record)
		if marshalErr != nil {
			tb.Fatalf("marshal seed record: %v", marshalErr)
		}
		if _, writeErr := writer.Write(line); writeErr != nil {
			tb.Fatalf("write seed record: %v", writeErr)
		}
		if writeErr := writer.WriteByte('\n'); writeErr != nil {
			tb.Fatalf("write seed newline: %v", writeErr)
		}
	}
	if err := writer.Flush(); err != nil {
		tb.Fatalf("flush seed records: %v", err)
	}
	if err := file.Close(); err != nil {
		tb.Fatalf("close seed shard: %v", err)
	}
}

// 真实追加顺序（最新行在文件末尾）超过扫描预算时，List 与 Distinct 都必须保留最近的记录。
// 旧实现从头正向读，预算先被旧行耗尽，最新行永远读不到。
func TestScanCapKeepsNewestForListAndDistinct(t *testing.T) {
	store, base := newRealOrderStore(t)
	seedRealAppendOrder(t, store, base, maxScanRecords+1)

	t.Run("list", func(t *testing.T) {
		result := listAll(t, store, Query{Range: "30d", PageSize: 5})
		if result.Total != maxScanRecords {
			t.Fatalf("expected %d rows under scan cap, got %d", maxScanRecords, result.Total)
		}
		if len(result.Items) == 0 {
			t.Fatal("expected newest page to be non-empty")
		}
		if got := result.Items[0].ModelCallID; got != "cap-"+strconv.Itoa(maxScanRecords) {
			t.Fatalf("newest row = %q, want cap-%d (the last appended record)", got, maxScanRecords)
		}
		// 预算裁掉的是最旧的一条：末页仍以 cap-1 收尾。
		lastPage := listAll(t, store, Query{Range: "30d", Page: maxScanRecords / 5, PageSize: 5})
		if len(lastPage.Items) != 5 {
			t.Fatalf("expected 5 rows on last page, got %d", len(lastPage.Items))
		}
		if got := lastPage.Items[4].ModelCallID; got != "cap-1" {
			t.Fatalf("oldest kept row = %q, want cap-1 (cap-0 must be trimmed by the cap)", got)
		}
	})

	t.Run("distinct", func(t *testing.T) {
		providers, models, err := store.Distinct("30d")
		if err != nil {
			t.Fatalf("distinct: %v", err)
		}
		if !containsString(providers, "newest-provider") {
			t.Fatalf("providers = %v, want newest-provider from the last appended record", providers)
		}
		for _, want := range []string{"newest-model", "newest-request-model"} {
			if !containsString(models, want) {
				t.Fatalf("models = %v, want %q from the last appended record", models, want)
			}
		}
	})
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// 基准夹具与红测试使用同一个样本：同一个本地日分片内的 200001 条真实顺序记录。
func benchmarkRealOrderStore(b *testing.B) *Store {
	b.Helper()
	store := NewStore(b.TempDir(), 30*24*time.Hour)
	base := time.Date(2026, 11, 17, 12, 0, 0, 0, time.Local).UTC()
	store.now = func() time.Time { return base }
	seedRealAppendOrder(b, store, base, maxScanRecords+1)
	return store
}

func BenchmarkListNewestWindow(b *testing.B) {
	store := benchmarkRealOrderStore(b)
	b.ResetTimer()
	b.ReportAllocs()
	for index := 0; index < b.N; index++ {
		if _, err := store.List(Query{Range: "30d", PageSize: 50}); err != nil {
			b.Fatalf("list: %v", err)
		}
	}
}

func BenchmarkDistinctNewestWindow(b *testing.B) {
	store := benchmarkRealOrderStore(b)
	b.ResetTimer()
	b.ReportAllocs()
	for index := 0; index < b.N; index++ {
		if _, _, err := store.Distinct("30d"); err != nil {
			b.Fatalf("distinct: %v", err)
		}
	}
}
