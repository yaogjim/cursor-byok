package appearance

import "strings"

const (
	PaletteXuanshi   = "xuanshi"
	PaletteNuanbai   = "nuanbai"
	PaletteLengbai   = "lengbai"
	PaletteZhongxing = "zhongxing"
	DefaultPalette   = PaletteNuanbai
)

func NormalizePalette(value string) string {
	switch value = strings.ToLower(strings.TrimSpace(value)); value {
	case PaletteXuanshi, PaletteNuanbai, PaletteLengbai, PaletteZhongxing:
		return value
	default:
		return DefaultPalette
	}
}
