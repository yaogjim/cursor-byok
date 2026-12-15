package appdata

import (
	"os"
	"path/filepath"
	"testing"
)

func portableWrite(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func portableRead(t *testing.T, path string) string {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(got)
}

// TestEnsureAssistantHomePortableMigration 用公开入口在任意平台验证：
// 已确证文件被迁移并收尾，未知条目保留，旧根不被递归删除。
func TestEnsureAssistantHomePortableMigration(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	legacyRoot := filepath.Join(home, ".cursor-local-assistant")
	portableWrite(t, filepath.Join(legacyRoot, "config.yaml"), "cfg")
	portableWrite(t, filepath.Join(legacyRoot, "rules", "a.md"), "rule")
	portableWrite(t, filepath.Join(legacyRoot, "notes.txt"), "unknown")
	portableWrite(t, filepath.Join(legacyRoot, "history", "conv", "turns.json"), "history")

	if err := EnsureAssistantHome(); err != nil {
		t.Fatalf("EnsureAssistantHome: %v", err)
	}

	newRoot := filepath.Join(home, ".cursor-local-assistant-v2")
	if got := portableRead(t, filepath.Join(newRoot, "config.yaml")); got != "cfg" {
		t.Fatalf("config = %q", got)
	}
	if got := portableRead(t, filepath.Join(newRoot, "rules", "a.md")); got != "rule" {
		t.Fatalf("rule = %q", got)
	}
	if _, err := os.Lstat(filepath.Join(legacyRoot, "config.yaml")); !os.IsNotExist(err) {
		t.Fatalf("confirmed legacy config retained: %v", err)
	}
	if got := portableRead(t, filepath.Join(legacyRoot, "notes.txt")); got != "unknown" {
		t.Fatalf("unknown legacy file changed: %q", got)
	}
	if got := portableRead(t, filepath.Join(legacyRoot, "history", "conv", "turns.json")); got != "history" {
		t.Fatalf("legacy history changed: %q", got)
	}
	if _, err := os.Lstat(legacyRoot); err != nil {
		t.Fatalf("legacy root removed while unknown entries remain: %v", err)
	}
}

// TestEnsureAssistantHomePortableCompleteMigration also exercises removal of
// the empty legacy root while the migration still holds its os.Root handle.
func TestEnsureAssistantHomePortableCompleteMigration(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	legacyRoot := filepath.Join(home, ".cursor-local-assistant")
	newRoot := filepath.Join(home, ".cursor-local-assistant-v2")
	files := map[string]string{"config.yaml": "cfg", filepath.Join("rules", "a.md"): "rule"}
	for rel, content := range files {
		portableWrite(t, filepath.Join(legacyRoot, rel), content)
	}

	for i := 0; i < 2; i++ {
		if err := EnsureAssistantHome(); err != nil {
			t.Fatalf("EnsureAssistantHome attempt %d: %v", i+1, err)
		}
		for rel, want := range files {
			if got := portableRead(t, filepath.Join(newRoot, rel)); got != want {
				t.Fatalf("attempt %d: %s = %q, want %q", i+1, rel, got, want)
			}
		}
		if _, err := os.Lstat(legacyRoot); !os.IsNotExist(err) {
			t.Fatalf("attempt %d: empty legacy root was not removed: %v", i+1, err)
		}
	}
}
