package bridge

import (
	"testing"

	"cursor/internal/appearance"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestWindowBackgroundColourMatchesPaperTokens(t *testing.T) {
	cases := []struct {
		name    string
		theme   string
		palette string
		want    application.RGBA
	}{
		{"light/xuanshi", "light", appearance.PaletteXuanshi, application.RGBA{Red: 247, Green: 243, Blue: 234, Alpha: 255}},
		{"light/nuanbai", "light", appearance.PaletteNuanbai, application.RGBA{Red: 246, Green: 245, Blue: 241, Alpha: 255}},
		{"light/lengbai", "light", appearance.PaletteLengbai, application.RGBA{Red: 245, Green: 246, Blue: 243, Alpha: 255}},
		{"light/zhongxing", "light", appearance.PaletteZhongxing, application.RGBA{Red: 244, Green: 244, Blue: 241, Alpha: 255}},
		{"dark/xuanshi", "dark", appearance.PaletteXuanshi, application.RGBA{Red: 21, Green: 18, Blue: 14, Alpha: 255}},
		{"dark/nuanbai", "dark", appearance.PaletteNuanbai, application.RGBA{Red: 19, Green: 21, Blue: 17, Alpha: 255}},
		{"dark/lengbai", "dark", appearance.PaletteLengbai, application.RGBA{Red: 15, Green: 20, Blue: 19, Alpha: 255}},
		{"dark/zhongxing", "dark", appearance.PaletteZhongxing, application.RGBA{Red: 16, Green: 19, Blue: 21, Alpha: 255}},
		{"normalizes input", " DARK ", " NUANBAI ", application.RGBA{Red: 19, Green: 21, Blue: 17, Alpha: 255}},
		{"invalid palette falls back to nuanbai", "light", "warm", application.RGBA{Red: 246, Green: 245, Blue: 241, Alpha: 255}},
		{"empty palette falls back to nuanbai", "dark", "", application.RGBA{Red: 19, Green: 21, Blue: 17, Alpha: 255}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := WindowBackgroundColour(tc.theme, tc.palette); got != tc.want {
				t.Fatalf("WindowBackgroundColour(%q, %q) = %+v, want %+v", tc.theme, tc.palette, got, tc.want)
			}
		})
	}
}

func TestNewWindowServiceStartsWithDefaultPalette(t *testing.T) {
	service := NewWindowService()
	if service.appearancePalette != appearance.PaletteNuanbai {
		t.Fatalf("initial palette = %q, want %q", service.appearancePalette, appearance.PaletteNuanbai)
	}
}

func TestSetAppearanceThemeStoresResolvedThemeAndPalette(t *testing.T) {
	service := NewWindowService()
	service.SetAppearanceTheme(" DARK ", " NUANBAI ")
	if service.appearanceTheme != appearance.Dark {
		t.Fatalf("stored theme = %q, want %q", service.appearanceTheme, appearance.Dark)
	}
	if service.appearancePalette != appearance.PaletteNuanbai {
		t.Fatalf("stored palette = %q, want %q", service.appearancePalette, appearance.PaletteNuanbai)
	}

	service.SetAppearanceTheme("light", "unsupported")
	if service.appearancePalette != appearance.PaletteNuanbai {
		t.Fatalf("invalid palette stored as %q, want %q", service.appearancePalette, appearance.PaletteNuanbai)
	}
}
