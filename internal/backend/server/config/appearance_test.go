package config

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/appearance"
)

func TestDefaultConfigUsesDefaultPalette(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Appearance.Palette != appearance.DefaultPalette {
		t.Fatalf("default palette = %q, want %q", cfg.Appearance.Palette, appearance.DefaultPalette)
	}
}

func TestNormalizeConfigNormalizesPalette(t *testing.T) {
	input := DefaultConfig()
	input.Appearance.Palette = "  NUANBAI "
	normalized, err := NormalizeConfig(input)
	if err != nil {
		t.Fatalf("NormalizeConfig() error = %v", err)
	}
	if normalized.Appearance.Palette != appearance.PaletteNuanbai {
		t.Fatalf("normalized palette = %q, want %q", normalized.Appearance.Palette, appearance.PaletteNuanbai)
	}

	input.Appearance.Palette = ""
	normalized, err = NormalizeConfig(input)
	if err != nil {
		t.Fatalf("NormalizeConfig() empty palette error = %v", err)
	}
	if normalized.Appearance.Palette != appearance.DefaultPalette {
		t.Fatalf("empty palette = %q, want %q", normalized.Appearance.Palette, appearance.DefaultPalette)
	}

	input.Appearance.Palette = "unsupported"
	normalized, err = NormalizeConfig(input)
	if err != nil {
		t.Fatalf("NormalizeConfig() invalid palette error = %v", err)
	}
	if normalized.Appearance.Palette != appearance.DefaultPalette {
		t.Fatalf("invalid palette = %q, want %q", normalized.Appearance.Palette, appearance.DefaultPalette)
	}
}

func TestStoreLoadMigratesMissingPalette(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.yaml")
	legacy := strings.Join([]string{
		"backendListenAddr: 127.0.0.1:18090",
		"proxyListenAddr: 127.0.0.1:18080",
		"modelAdapters: []",
		"appearance:",
		"  theme: dark",
		"",
	}, "\n")
	if err := os.WriteFile(configPath, []byte(legacy), 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}

	store := NewStore(configPath, filepath.Join(root, "logs"))
	cfg, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Appearance.Palette != appearance.DefaultPalette {
		t.Fatalf("missing palette = %q, want %q", cfg.Appearance.Palette, appearance.DefaultPalette)
	}

	cfg.Appearance.Palette = appearance.PaletteZhongxing
	if _, err := store.Save(context.Background(), cfg); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	reloaded, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("reload error = %v", err)
	}
	if reloaded.Appearance.Palette != appearance.PaletteZhongxing {
		t.Fatalf("reloaded palette = %q, want %q", reloaded.Appearance.Palette, appearance.PaletteZhongxing)
	}
}
