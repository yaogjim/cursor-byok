//go:build !windows

package appdata

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// setTempHome points HOME/USERPROFILE at a disposable directory so no real user
// data can be touched by the migration tests.
func setTempHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func mustWrite(t *testing.T, path string, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(got)
}

func mustExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("expected %s to survive: %v", path, err)
	}
}

func mustNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be gone, err=%v", path, err)
	}
}

func openTestRoot(t *testing.T, path string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(path)
	if err != nil {
		t.Fatalf("open root %s: %v", path, err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func captureLegacyDiagnostics(t *testing.T) *[]legacyMigrationEvent {
	t.Helper()
	events := &[]legacyMigrationEvent{}
	previous := legacyMigrationSink
	legacyMigrationSink = func(event legacyMigrationEvent) {
		*events = append(*events, event)
	}
	t.Cleanup(func() { legacyMigrationSink = previous })
	return events
}

func TestMigrateLegacyFileEntryRejectsSymlinkTarget(t *testing.T) {
	root := t.TempDir()
	legacyPath := filepath.Join(root, "legacy")
	targetPath := filepath.Join(root, "target")
	mustWrite(t, filepath.Join(legacyPath, "config.yaml"), "cfg", 0o600)
	if err := os.MkdirAll(targetPath, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside")
	mustWrite(t, outside, "unchanged", 0o600)
	if err := os.Symlink(outside, filepath.Join(targetPath, "config.yaml")); err != nil {
		t.Fatal(err)
	}
	file, complete := migrateLegacyFileEntry(openTestRoot(t, legacyPath), "config.yaml", openTestRoot(t, targetPath), "config.yaml", maxLegacyConfigBytes)
	if file != nil || complete {
		t.Fatalf("symlink target accepted: file=%v complete=%v", file, complete)
	}
	if got := readFile(t, outside); got != "unchanged" {
		t.Fatalf("outside file changed: %q", got)
	}
	mustExist(t, filepath.Join(legacyPath, "config.yaml"))
	assertNoMigrateTemp(t, targetPath)
}

func TestEnsurePrivateDirRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "private")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := EnsurePrivateDir(link); err == nil {
		t.Fatal("private directory symlink was accepted")
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("symlink target mode changed to %o", info.Mode().Perm())
	}
}

func TestMigrateLegacyFileEntryLeavesOversizedSource(t *testing.T) {
	root := t.TempDir()
	legacyPath := filepath.Join(root, "legacy")
	targetPath := filepath.Join(root, "target")
	mustWrite(t, filepath.Join(legacyPath, "big.md"), strings.Repeat("x", int(maxLegacyRuleBytes)+1), 0o600)
	if err := os.MkdirAll(targetPath, 0o700); err != nil {
		t.Fatal(err)
	}
	file, complete := migrateLegacyFileEntry(openTestRoot(t, legacyPath), "big.md", openTestRoot(t, targetPath), "big.md", maxLegacyRuleBytes)
	if file != nil || complete {
		t.Fatalf("oversized source accepted: file=%v complete=%v", file, complete)
	}
	mustExist(t, filepath.Join(legacyPath, "big.md"))
	mustNotExist(t, filepath.Join(targetPath, "big.md"))
}

func TestMigrateLegacyFileEntryKeepsConflictingTarget(t *testing.T) {
	root := t.TempDir()
	legacyPath := filepath.Join(root, "legacy")
	targetPath := filepath.Join(root, "target")
	mustWrite(t, filepath.Join(legacyPath, "config.yaml"), "legacy", 0o600)
	mustWrite(t, filepath.Join(targetPath, "config.yaml"), "current", 0o644)
	file, complete := migrateLegacyFileEntry(openTestRoot(t, legacyPath), "config.yaml", openTestRoot(t, targetPath), "config.yaml", maxLegacyConfigBytes)
	if file != nil || complete {
		t.Fatalf("conflicting target treated as confirmed: file=%v complete=%v", file, complete)
	}
	if got := readFile(t, filepath.Join(targetPath, "config.yaml")); got != "current" {
		t.Fatalf("existing target overwritten: %q", got)
	}
	mustExist(t, filepath.Join(legacyPath, "config.yaml"))
	assertNoMigrateTemp(t, targetPath)
}

func TestMigrateLegacyFileEntryConfirmsIdenticalTarget(t *testing.T) {
	root := t.TempDir()
	legacyPath := filepath.Join(root, "legacy")
	targetPath := filepath.Join(root, "target")
	mustWrite(t, filepath.Join(legacyPath, "config.yaml"), "same", 0o600)
	mustWrite(t, filepath.Join(targetPath, "config.yaml"), "same", 0o644)
	file, complete := migrateLegacyFileEntry(openTestRoot(t, legacyPath), "config.yaml", openTestRoot(t, targetPath), "config.yaml", maxLegacyConfigBytes)
	if file == nil || !complete {
		t.Fatalf("identical target not confirmed: file=%v complete=%v", file, complete)
	}
	if got := readFile(t, filepath.Join(targetPath, "config.yaml")); got != "same" {
		t.Fatalf("target content = %q", got)
	}
}

func TestMigrateLegacyFileEntryCopiesWithPrivateMode(t *testing.T) {
	root := t.TempDir()
	legacyPath := filepath.Join(root, "legacy")
	targetPath := filepath.Join(root, "target")
	mustWrite(t, filepath.Join(legacyPath, "rule.md"), "rule", 0o644)
	if err := os.MkdirAll(targetPath, 0o700); err != nil {
		t.Fatal(err)
	}
	file, complete := migrateLegacyFileEntry(openTestRoot(t, legacyPath), "rule.md", openTestRoot(t, targetPath), "rule.md", maxLegacyRuleBytes)
	if file == nil || !complete {
		t.Fatalf("copy not confirmed: file=%v complete=%v", file, complete)
	}
	info, err := os.Lstat(filepath.Join(targetPath, "rule.md"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %o, want 600", info.Mode().Perm())
	}
	assertNoMigrateTemp(t, targetPath)
}

func TestFinalizeLegacyFileRequiresUnchangedSource(t *testing.T) {
	root := t.TempDir()
	legacyPath := filepath.Join(root, "legacy")
	targetPath := filepath.Join(root, "target")
	mustWrite(t, filepath.Join(legacyPath, "config.yaml"), "old", 0o600)
	if err := os.MkdirAll(targetPath, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyRoot := openTestRoot(t, legacyPath)
	targetRoot := openTestRoot(t, targetPath)
	file, complete := migrateLegacyFileEntry(legacyRoot, "config.yaml", targetRoot, "config.yaml", maxLegacyConfigBytes)
	if file == nil || !complete {
		t.Fatalf("entry not confirmed: file=%v complete=%v", file, complete)
	}
	mustWrite(t, filepath.Join(legacyPath, "config.yaml"), "changed-content", 0o600)
	if err := finalizeLegacyFile(legacyRoot, targetRoot, *file); !errors.Is(err, errLegacySourceChanged) {
		t.Fatalf("changed source finalize err = %v, want errLegacySourceChanged", err)
	}
	mustExist(t, filepath.Join(legacyPath, "config.yaml"))
	if got := readFile(t, filepath.Join(targetPath, "config.yaml")); got != "old" {
		t.Fatalf("target content = %q", got)
	}
}

func TestFinalizeLegacyFileRequiresSameIdentity(t *testing.T) {
	root := t.TempDir()
	legacyPath := filepath.Join(root, "legacy")
	targetPath := filepath.Join(root, "target")
	mustWrite(t, filepath.Join(legacyPath, "config.yaml"), "same", 0o600)
	if err := os.MkdirAll(targetPath, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyRoot := openTestRoot(t, legacyPath)
	targetRoot := openTestRoot(t, targetPath)
	file, complete := migrateLegacyFileEntry(legacyRoot, "config.yaml", targetRoot, "config.yaml", maxLegacyConfigBytes)
	if file == nil || !complete {
		t.Fatalf("entry not confirmed: file=%v complete=%v", file, complete)
	}
	if err := os.Remove(filepath.Join(legacyPath, "config.yaml")); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(legacyPath, "config.yaml"), "same", 0o600)
	if err := finalizeLegacyFile(legacyRoot, targetRoot, *file); !errors.Is(err, errLegacySourceChanged) {
		t.Fatalf("replaced source finalize err = %v, want errLegacySourceChanged", err)
	}
	mustExist(t, filepath.Join(legacyPath, "config.yaml"))
}

func TestFinalizeLegacyFileRequiresUnchangedTarget(t *testing.T) {
	root := t.TempDir()
	legacyPath := filepath.Join(root, "legacy")
	targetPath := filepath.Join(root, "target")
	mustWrite(t, filepath.Join(legacyPath, "config.yaml"), "old", 0o600)
	if err := os.MkdirAll(targetPath, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyRoot := openTestRoot(t, legacyPath)
	targetRoot := openTestRoot(t, targetPath)
	file, complete := migrateLegacyFileEntry(legacyRoot, "config.yaml", targetRoot, "config.yaml", maxLegacyConfigBytes)
	if file == nil || !complete {
		t.Fatalf("entry not confirmed: file=%v complete=%v", file, complete)
	}
	mustWrite(t, filepath.Join(targetPath, "config.yaml"), "edited-target", 0o600)
	if err := finalizeLegacyFile(legacyRoot, targetRoot, *file); !errors.Is(err, errLegacyTargetChanged) {
		t.Fatalf("changed target finalize err = %v, want errLegacyTargetChanged", err)
	}
	mustExist(t, filepath.Join(legacyPath, "config.yaml"))
}

func TestFinalizeLegacyFileRemovesConfirmedSource(t *testing.T) {
	root := t.TempDir()
	legacyPath := filepath.Join(root, "legacy")
	targetPath := filepath.Join(root, "target")
	mustWrite(t, filepath.Join(legacyPath, "config.yaml"), "old", 0o600)
	if err := os.MkdirAll(targetPath, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyRoot := openTestRoot(t, legacyPath)
	targetRoot := openTestRoot(t, targetPath)
	file, complete := migrateLegacyFileEntry(legacyRoot, "config.yaml", targetRoot, "config.yaml", maxLegacyConfigBytes)
	if file == nil || !complete {
		t.Fatalf("entry not confirmed: file=%v complete=%v", file, complete)
	}
	if err := finalizeLegacyFile(legacyRoot, targetRoot, *file); err != nil {
		t.Fatalf("finalize confirmed source: %v", err)
	}
	mustNotExist(t, filepath.Join(legacyPath, "config.yaml"))
	if got := readFile(t, filepath.Join(targetPath, "config.yaml")); got != "old" {
		t.Fatalf("target content = %q", got)
	}
}

func TestMigrateLegacyPreservesUnknownEntriesAndFinalizesConfirmed(t *testing.T) {
	home := setTempHome(t)
	legacyRoot := filepath.Join(home, ".cursor-local-assistant")
	mustWrite(t, filepath.Join(legacyRoot, "config.yaml"), "cfg", 0o600)
	mustWrite(t, filepath.Join(legacyRoot, "rules", "a.md"), "rule", 0o600)
	mustWrite(t, filepath.Join(legacyRoot, "notes.txt"), "SECRET-CONTENT-9f3a", 0o600)
	mustWrite(t, filepath.Join(legacyRoot, "history", "conv", "turns.json"), "SECRET-CONTENT-9f3a", 0o600)

	events := captureLegacyDiagnostics(t)
	migrateLegacyAssistantHome()

	newRoot := filepath.Join(home, ".cursor-local-assistant-v2")
	if got := readFile(t, filepath.Join(newRoot, "config.yaml")); got != "cfg" {
		t.Fatalf("migrated config = %q", got)
	}
	if got := readFile(t, filepath.Join(newRoot, "rules", "a.md")); got != "rule" {
		t.Fatalf("migrated rule = %q", got)
	}
	mustNotExist(t, filepath.Join(legacyRoot, "config.yaml"))
	mustNotExist(t, filepath.Join(legacyRoot, "rules"))
	if got := readFile(t, filepath.Join(legacyRoot, "notes.txt")); got != "SECRET-CONTENT-9f3a" {
		t.Fatalf("unknown legacy file changed: %q", got)
	}
	if got := readFile(t, filepath.Join(legacyRoot, "history", "conv", "turns.json")); got != "SECRET-CONTENT-9f3a" {
		t.Fatalf("legacy history changed: %q", got)
	}
	mustExist(t, legacyRoot)

	for _, event := range *events {
		rendered := fmt.Sprintf("%+v", event)
		if strings.Contains(rendered, "SECRET-CONTENT-9f3a") {
			t.Fatalf("diagnostic leaked file content: %s", rendered)
		}
	}
}

func TestMigrateLegacyLeavesUnknownOnlyRootUntouched(t *testing.T) {
	home := setTempHome(t)
	legacyRoot := filepath.Join(home, ".cursor-local-assistant")
	mustWrite(t, filepath.Join(legacyRoot, "notes.txt"), "unknown", 0o600)

	migrateLegacyAssistantHome()

	mustNotExist(t, filepath.Join(home, ".cursor-local-assistant-v2"))
	mustExist(t, legacyRoot)
	if got := readFile(t, filepath.Join(legacyRoot, "notes.txt")); got != "unknown" {
		t.Fatalf("unknown legacy file changed: %q", got)
	}
}

func TestMigrateLegacyKeepsUnsupportedRulesChildAndFinalizesSibling(t *testing.T) {
	home := setTempHome(t)
	legacyRoot := filepath.Join(home, ".cursor-local-assistant")
	mustWrite(t, filepath.Join(legacyRoot, "rules", "a.md"), "rule", 0o600)
	mustWrite(t, filepath.Join(legacyRoot, "rules", "nested", "inner.md"), "inner", 0o600)
	mustWrite(t, filepath.Join(legacyRoot, "scripts", "hook.sh"), "hook", 0o700)

	migrateLegacyAssistantHome()

	newRoot := filepath.Join(home, ".cursor-local-assistant-v2")
	if got := readFile(t, filepath.Join(newRoot, "rules", "a.md")); got != "rule" {
		t.Fatalf("supported sibling not migrated: %q", got)
	}
	mustNotExist(t, filepath.Join(legacyRoot, "rules", "a.md"))
	if got := readFile(t, filepath.Join(legacyRoot, "rules", "nested", "inner.md")); got != "inner" {
		t.Fatalf("nested legacy file changed: %q", got)
	}
	mustNotExist(t, filepath.Join(newRoot, "rules", "nested"))
	if got := readFile(t, filepath.Join(legacyRoot, "scripts", "hook.sh")); got != "hook" {
		t.Fatalf("unknown sibling dir changed: %q", got)
	}
	mustExist(t, filepath.Join(legacyRoot, "rules"))
	mustExist(t, legacyRoot)
}

func TestMigrateLegacyRejectsNamedPipeChildAndFinalizesSibling(t *testing.T) {
	home := setTempHome(t)
	legacyRoot := filepath.Join(home, ".cursor-local-assistant")
	mustWrite(t, filepath.Join(legacyRoot, "rules", "ok.md"), "ok", 0o600)
	if err := syscall.Mkfifo(filepath.Join(legacyRoot, "rules", "pipe.md"), 0o600); err != nil {
		t.Fatal(err)
	}

	migrateLegacyAssistantHome()

	newRoot := filepath.Join(home, ".cursor-local-assistant-v2")
	if got := readFile(t, filepath.Join(newRoot, "rules", "ok.md")); got != "ok" {
		t.Fatalf("regular sibling not copied: %q", got)
	}
	mustNotExist(t, filepath.Join(legacyRoot, "rules", "ok.md"))
	mustExist(t, filepath.Join(legacyRoot, "rules", "pipe.md"))
	mustNotExist(t, filepath.Join(newRoot, "rules", "pipe.md"))
	mustExist(t, legacyRoot)
}

func TestMigrateLegacyDeletesRootOnlyWhenComplete(t *testing.T) {
	home := setTempHome(t)
	legacyRoot := filepath.Join(home, ".cursor-local-assistant")
	mustWrite(t, filepath.Join(legacyRoot, "config.yaml"), "cfg", 0o600)
	mustWrite(t, filepath.Join(legacyRoot, "rules", "a.md"), "rule", 0o600)

	migrateLegacyAssistantHome()

	mustNotExist(t, legacyRoot)
	newRoot := filepath.Join(home, ".cursor-local-assistant-v2")
	if got := readFile(t, filepath.Join(newRoot, "config.yaml")); got != "cfg" {
		t.Fatalf("migrated config = %q", got)
	}
	if got := readFile(t, filepath.Join(newRoot, "rules", "a.md")); got != "rule" {
		t.Fatalf("migrated rule = %q", got)
	}

	mustWrite(t, filepath.Join(newRoot, "config.yaml"), "edited", 0o600)
	migrateLegacyAssistantHome()
	if got := readFile(t, filepath.Join(newRoot, "config.yaml")); got != "edited" {
		t.Fatalf("post-success repeat overwrote config: %q", got)
	}
}

func TestMigrateLegacyRejectsSymlinkRoot(t *testing.T) {
	home := setTempHome(t)
	realRoot := filepath.Join(home, "real-legacy")
	mustWrite(t, filepath.Join(realRoot, "config.yaml"), "cfg", 0o600)
	mustWrite(t, filepath.Join(realRoot, "rules", "a.md"), "rule", 0o600)
	if err := os.Symlink(realRoot, filepath.Join(home, ".cursor-local-assistant")); err != nil {
		t.Fatal(err)
	}

	migrateLegacyAssistantHome()

	newRoot := filepath.Join(home, ".cursor-local-assistant-v2")
	mustNotExist(t, filepath.Join(newRoot, "config.yaml"))
	mustNotExist(t, filepath.Join(newRoot, "rules"))
	if got := readFile(t, filepath.Join(realRoot, "config.yaml")); got != "cfg" {
		t.Fatalf("symlink root target changed: %q", got)
	}
	if got := readFile(t, filepath.Join(realRoot, "rules", "a.md")); got != "rule" {
		t.Fatalf("symlink root rules changed: %q", got)
	}
	mustExist(t, filepath.Join(home, ".cursor-local-assistant"))
}

func TestMigrateLegacyKeepsConflictingSource(t *testing.T) {
	home := setTempHome(t)
	legacyRoot := filepath.Join(home, ".cursor-local-assistant")
	mustWrite(t, filepath.Join(legacyRoot, "config.yaml"), "old", 0o600)
	mustWrite(t, filepath.Join(legacyRoot, "rules", "a.md"), "legacy-rule", 0o600)
	newRoot := filepath.Join(home, ".cursor-local-assistant-v2")
	mustWrite(t, filepath.Join(newRoot, "config.yaml"), "new", 0o600)
	mustWrite(t, filepath.Join(newRoot, "rules", "a.md"), "new-rule", 0o600)

	migrateLegacyAssistantHome()

	if got := readFile(t, filepath.Join(newRoot, "config.yaml")); got != "new" {
		t.Fatalf("conflicting config overwritten: %q", got)
	}
	if got := readFile(t, filepath.Join(newRoot, "rules", "a.md")); got != "new-rule" {
		t.Fatalf("conflicting rule overwritten: %q", got)
	}
	if got := readFile(t, filepath.Join(legacyRoot, "config.yaml")); got != "old" {
		t.Fatalf("conflicting legacy config removed: %q", got)
	}
	if got := readFile(t, filepath.Join(legacyRoot, "rules", "a.md")); got != "legacy-rule" {
		t.Fatalf("conflicting legacy rule removed: %q", got)
	}
	mustExist(t, legacyRoot)
}

func TestMigrateLegacyKeepsSourceWhenTargetIsSymlink(t *testing.T) {
	home := setTempHome(t)
	legacyRoot := filepath.Join(home, ".cursor-local-assistant")
	mustWrite(t, filepath.Join(legacyRoot, "config.yaml"), "cfg", 0o600)
	newRoot := filepath.Join(home, ".cursor-local-assistant-v2")
	outside := filepath.Join(home, "outside.yaml")
	mustWrite(t, outside, "untouched", 0o600)
	if err := os.MkdirAll(newRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(newRoot, "config.yaml")); err != nil {
		t.Fatal(err)
	}

	migrateLegacyAssistantHome()

	if got := readFile(t, outside); got != "untouched" {
		t.Fatalf("symlink target written through: %q", got)
	}
	if got := readFile(t, filepath.Join(legacyRoot, "config.yaml")); got != "cfg" {
		t.Fatalf("legacy source removed despite symlink target: %q", got)
	}
	mustExist(t, legacyRoot)
}

func TestMigrateLegacyRetriesAfterBlockedRulesTarget(t *testing.T) {
	home := setTempHome(t)
	legacyRoot := filepath.Join(home, ".cursor-local-assistant")
	mustWrite(t, filepath.Join(legacyRoot, "config.yaml"), "cfg", 0o600)
	mustWrite(t, filepath.Join(legacyRoot, "rules", "a.md"), "rule", 0o600)
	newRoot := filepath.Join(home, ".cursor-local-assistant-v2")
	blocker := filepath.Join(newRoot, "rules")
	mustWrite(t, blocker, "blocker", 0o600)

	migrateLegacyAssistantHome()

	if got := readFile(t, filepath.Join(newRoot, "config.yaml")); got != "cfg" {
		t.Fatalf("config not migrated on first run: %q", got)
	}
	mustNotExist(t, filepath.Join(legacyRoot, "config.yaml"))
	if got := readFile(t, filepath.Join(legacyRoot, "rules", "a.md")); got != "rule" {
		t.Fatalf("rules source lost on first run: %q", got)
	}
	if got := readFile(t, blocker); got != "blocker" {
		t.Fatalf("blocking file changed: %q", got)
	}

	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	migrateLegacyAssistantHome()

	if got := readFile(t, filepath.Join(newRoot, "rules", "a.md")); got != "rule" {
		t.Fatalf("rules not migrated on retry: %q", got)
	}
	mustNotExist(t, legacyRoot)
	if got := readFile(t, filepath.Join(newRoot, "config.yaml")); got != "cfg" {
		t.Fatalf("config changed on retry: %q", got)
	}
}

func TestMigrateLegacyConfirmsIdenticalExistingTargets(t *testing.T) {
	home := setTempHome(t)
	legacyRoot := filepath.Join(home, ".cursor-local-assistant")
	mustWrite(t, filepath.Join(legacyRoot, "config.yaml"), "cfg", 0o600)
	mustWrite(t, filepath.Join(legacyRoot, "rules", "a.md"), "rule", 0o600)
	newRoot := filepath.Join(home, ".cursor-local-assistant-v2")
	mustWrite(t, filepath.Join(newRoot, "config.yaml"), "cfg", 0o600)
	mustWrite(t, filepath.Join(newRoot, "rules", "a.md"), "rule", 0o600)

	migrateLegacyAssistantHome()

	mustNotExist(t, legacyRoot)
	if got := readFile(t, filepath.Join(newRoot, "config.yaml")); got != "cfg" {
		t.Fatalf("config = %q", got)
	}
	if got := readFile(t, filepath.Join(newRoot, "rules", "a.md")); got != "rule" {
		t.Fatalf("rule = %q", got)
	}
}

func TestMigrateLegacyHardlinkedSourceKeepsOutsideContent(t *testing.T) {
	home := setTempHome(t)
	legacyRoot := filepath.Join(home, ".cursor-local-assistant")
	outside := filepath.Join(home, "outside.yaml")
	mustWrite(t, outside, "shared", 0o600)
	if err := os.MkdirAll(legacyRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(legacyRoot, "config.yaml")); err != nil {
		t.Fatalf("hardlink: %v", err)
	}

	migrateLegacyAssistantHome()

	newRoot := filepath.Join(home, ".cursor-local-assistant-v2")
	if got := readFile(t, filepath.Join(newRoot, "config.yaml")); got != "shared" {
		t.Fatalf("config migrated = %q", got)
	}
	if got := readFile(t, outside); got != "shared" {
		t.Fatalf("outside hardlink content changed: %q", got)
	}
	mustNotExist(t, legacyRoot)
}

func TestMigrateLegacyConfirmsSourceHardlinkedToTarget(t *testing.T) {
	home := setTempHome(t)
	legacyRoot := filepath.Join(home, ".cursor-local-assistant")
	mustWrite(t, filepath.Join(legacyRoot, "config.yaml"), "cfg", 0o600)
	newRoot := filepath.Join(home, ".cursor-local-assistant-v2")
	if err := os.MkdirAll(newRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(legacyRoot, "config.yaml"), filepath.Join(newRoot, "config.yaml")); err != nil {
		t.Fatalf("hardlink: %v", err)
	}

	migrateLegacyAssistantHome()

	mustNotExist(t, legacyRoot)
	if got := readFile(t, filepath.Join(newRoot, "config.yaml")); got != "cfg" {
		t.Fatalf("target content = %q", got)
	}
}

func TestEnsureAssistantHomeUsesTempHomeAndKeepsLegacyUnknowns(t *testing.T) {
	home := setTempHome(t)
	legacyRoot := filepath.Join(home, ".cursor-local-assistant")
	mustWrite(t, filepath.Join(legacyRoot, "config.yaml"), "cfg", 0o644)
	mustWrite(t, filepath.Join(legacyRoot, "rules", "a.md"), "rule", 0o644)
	mustWrite(t, filepath.Join(legacyRoot, "history", "conv", "turns.json"), "history", 0o600)

	if err := EnsureAssistantHome(); err != nil {
		t.Fatalf("EnsureAssistantHome: %v", err)
	}

	for _, dir := range PrivateDirPaths() {
		info, err := os.Lstat(dir)
		if err != nil {
			t.Fatalf("private dir %s: %v", dir, err)
		}
		if !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Fatalf("private dir %s mode = %v", dir, info.Mode())
		}
	}
	root := filepath.Join(home, ".cursor-local-assistant-v2")
	config := filepath.Join(root, "config.yaml")
	if got := readFile(t, config); got != "cfg" {
		t.Fatalf("config = %q", got)
	}
	configInfo, err := os.Lstat(config)
	if err != nil {
		t.Fatalf("config stat: %v", err)
	}
	if configInfo.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %o, want 600", configInfo.Mode().Perm())
	}
	rule := filepath.Join(root, "rules", "a.md")
	if got := readFile(t, rule); got != "rule" {
		t.Fatalf("rule = %q", got)
	}
	ruleInfo, err := os.Lstat(rule)
	if err != nil {
		t.Fatalf("rule stat: %v", err)
	}
	if ruleInfo.Mode().Perm() != 0o600 {
		t.Fatalf("rule mode = %o, want 600", ruleInfo.Mode().Perm())
	}
	mustNotExist(t, filepath.Join(legacyRoot, "config.yaml"))
	if got := readFile(t, filepath.Join(legacyRoot, "history", "conv", "turns.json")); got != "history" {
		t.Fatalf("legacy history changed: %q", got)
	}
	mustExist(t, legacyRoot)
	assertNoMigrateTemp(t, filepath.Join(root, "rules"))
	assertNoMigrateTemp(t, root)
}

func TestCopyLegacyFileDoesNotReplaceConcurrentTarget(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source.bin")
	targetDir := filepath.Join(root, "target")
	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("a"), 64<<20)
	if err := os.WriteFile(source, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(targetDir, "config.yaml")
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			entries, err := os.ReadDir(targetDir)
			if err != nil {
				return
			}
			for _, entry := range entries {
				name := entry.Name()
				if strings.HasPrefix(name, ".migrate-") && strings.HasSuffix(name, ".tmp") {
					_ = os.WriteFile(target, []byte("concurrent-writer"), 0o600)
					return
				}
			}
			time.Sleep(200 * time.Microsecond)
		}
	}()

	placed := copyLegacyFile(source, target, int64(len(payload)))
	close(stop)
	<-done

	if placed {
		t.Fatal("copy reported success while a concurrent target existed")
	}
	if got := readFile(t, target); got != "concurrent-writer" {
		t.Fatalf("concurrent target overwritten or missing: %q", got)
	}
	assertNoMigrateTemp(t, targetDir)
}

func assertNoMigrateTemp(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".migrate-") && strings.HasSuffix(name, ".tmp") {
			t.Fatalf("leftover migrate temp %q", name)
		}
	}
}

// TestMain silences the default content-free migration log so test output stays
// readable; individual tests capture events through captureLegacyDiagnostics.
func TestMain(m *testing.M) {
	legacyMigrationSink = func(legacyMigrationEvent) {}
	os.Exit(m.Run())
}
