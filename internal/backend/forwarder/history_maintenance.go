package forwarder

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cursor/internal/logsink"
)

const historyMaintenanceLockStaleAfter = 30 * time.Minute
const historyMaintenanceTempStaleAfter = 5 * time.Minute
const historyMaintenanceLockRetryMin = 25 * time.Millisecond
const historyMaintenanceLockRetryMax = time.Second

func (service *Service) startHistoryMaintenance() {
	if service == nil || service.store == nil {
		return
	}
	service.startBackgroundWorker(func(ctx context.Context) {
		backoff := historyMaintenanceLockRetryMin
		for {
			if ctx.Err() != nil {
				return
			}
			ran, err := service.runHistoryMaintenanceAttempt(ctx)
			if err != nil {
				log.Printf("forwarder history maintenance failed: %v", err)
				return
			}
			if ran || ctx.Err() != nil {
				return
			}
			// 重建交接时旧 Service 的 worker 可能仍持有历史维护锁；
			// 旧 Service 随后被 Close 取消并释放锁，新 worker 需要重试接力，
			// 而不是把持锁当成“无需维护”后永久退出。
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			backoff *= 2
			if backoff > historyMaintenanceLockRetryMax {
				backoff = historyMaintenanceLockRetryMax
			}
		}
	})
}

func (service *Service) runHistoryMaintenance() error {
	return service.runHistoryMaintenanceContext(context.Background())
}

func (service *Service) runHistoryMaintenanceContext(ctx context.Context) error {
	_, err := service.runHistoryMaintenanceAttempt(ctx)
	return err
}

// runHistoryMaintenanceAttempt 返回 ran=false 表示锁被其他 worker 持有，未执行清理。
func (service *Service) runHistoryMaintenanceAttempt(ctx context.Context) (bool, error) {
	if service == nil || service.store == nil {
		return true, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return true, nil
	}
	historyRoot := strings.TrimSpace(service.store.HistoryDir())
	if historyRoot == "" {
		return true, nil
	}
	release, ok, err := acquireHistoryMaintenanceLock(historyRoot)
	if err != nil || !ok {
		return ok, err
	}
	defer release()

	entries, err := os.ReadDir(historyRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
		return true, err
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return true, nil
		}
		if !entry.IsDir() {
			cleanupRootLegacyHistoryArtifact(historyRoot, entry.Name())
			continue
		}
		path := filepath.Join(historyRoot, entry.Name())
		if entry.Name() == "_debug" {
			cleanupManagedDebugArtifacts(path)
			continue
		}
		service.cleanupConversationLegacyArtifacts(ctx, path)
	}
	return true, nil
}

func cleanupRootLegacyHistoryArtifact(historyRoot string, name string) {
	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" || trimmedName == ".history-maintenance.lock" {
		return
	}
	if !isRootLegacyHistoryArtifact(trimmedName) {
		return
	}
	path := filepath.Join(historyRoot, trimmedName)
	if strings.Contains(trimmedName, ".tmp-") {
		cleanupStaleHistoryTempArtifact(path)
		return
	}
	if err := os.RemoveAll(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("forwarder root legacy cleanup failed path=%s err=%v", path, err)
	}
}

func isRootLegacyHistoryArtifact(name string) bool {
	if strings.TrimSpace(name) == usageFileName || strings.TrimSpace(name) == usageFileName+".lock" {
		return false
	}
	if strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".jsonl") {
		return true
	}
	if strings.Contains(name, ".tmp-") {
		return true
	}
	if strings.HasSuffix(name, ".lock") {
		return true
	}
	return false
}

func (service *Service) cleanupConversationLegacyArtifacts(ctx context.Context, conversationDir string) {
	for _, name := range []string{
		"turns",
		"active",
		"latest.json",
		"summary.json",
		"replay.json",
		"runtime.json",
		"request.json",
		"recovery.json",
		"conversation.json",
		"entries.jsonl",
	} {
		if ctx.Err() != nil {
			return
		}
		path := filepath.Join(conversationDir, name)
		if err := os.RemoveAll(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("forwarder legacy cleanup failed path=%s err=%v", path, err)
		}
	}
	entries, err := os.ReadDir(conversationDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		if !entry.IsDir() {
			if strings.Contains(entry.Name(), ".tmp-") {
				cleanupStaleHistoryTempArtifact(filepath.Join(conversationDir, entry.Name()))
			}
			continue
		}
		if _, err := strconv.Atoi(strings.TrimSpace(entry.Name())); err != nil {
			continue
		}
		path := filepath.Join(conversationDir, entry.Name())
		if err := os.RemoveAll(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("forwarder numeric legacy cleanup failed path=%s err=%v", path, err)
		}
	}
	if ctx.Err() != nil {
		return
	}
	payloadDir := filepath.Join(conversationDir, "debug", "payloads")
	if stats, cleanupErr := logsink.CleanupPayloadDirectory(payloadDir, true); cleanupErr != nil {
		log.Printf("forwarder legacy payload cleanup failed path=%s err=%v", payloadDir, cleanupErr)
	} else if stats.Removed > 0 {
		log.Printf("forwarder legacy payload cleanup completed path=%s removed=%d kept=%d", payloadDir, stats.Removed, stats.Kept)
	}
	cleanupManagedDebugArtifacts(filepath.Join(conversationDir, "debug"))
}

func cleanupManagedDebugArtifacts(debugRoot string) {
	stats, err := logsink.CleanupDebugTree(debugRoot, logsink.DebugCleanupConfig{
		MaxAge: debugLogMaxAge,
	})
	if err != nil {
		log.Printf("forwarder expired debug cleanup failed path=%s err=%v", debugRoot, err)
		return
	}
	if stats.Removed > 0 {
		log.Printf("forwarder expired debug cleanup completed path=%s removed=%d kept=%d", debugRoot, stats.Removed, stats.Kept)
	}
}

func cleanupStaleHistoryTempArtifact(path string) {
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	if time.Since(info.ModTime()) < historyMaintenanceTempStaleAfter {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("forwarder temp cleanup failed path=%s err=%v", path, err)
	}
}

func acquireHistoryMaintenanceLock(historyRoot string) (func(), bool, error) {
	if err := os.MkdirAll(historyRoot, 0o755); err != nil {
		return nil, false, err
	}
	lockPath := filepath.Join(historyRoot, ".history-maintenance.lock")
	for attempt := 0; attempt < 2; attempt++ {
		file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = file.WriteString(time.Now().UTC().Format(time.RFC3339Nano))
			_ = file.Close()
			return func() {
				_ = os.Remove(lockPath)
			}, true, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, false, err
		}
		info, statErr := os.Stat(lockPath)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				continue
			}
			return nil, false, statErr
		}
		if time.Since(info.ModTime()) > historyMaintenanceLockStaleAfter {
			_ = os.Remove(lockPath)
			continue
		}
		return nil, false, nil
	}
	return nil, false, nil
}
