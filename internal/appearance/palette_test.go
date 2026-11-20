package appearance

import "testing"

func TestNormalizePalette(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{name: "missing", input: "", want: PaletteXuanshi},
		{name: "xuanshi", input: "xuanshi", want: PaletteXuanshi},
		{name: "nuanbai", input: "nuanbai", want: PaletteNuanbai},
		{name: "lengbai", input: "lengbai", want: PaletteLengbai},
		{name: "zhongxing", input: "zhongxing", want: PaletteZhongxing},
		{name: "case and space", input: "  NUANBAI ", want: PaletteNuanbai},
		{name: "invalid", input: "warm", want: DefaultPalette},
		{name: "invalid dark", input: "dark", want: DefaultPalette},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizePalette(tc.input); got != tc.want {
				t.Fatalf("NormalizePalette(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestPaletteConstants(t *testing.T) {
	if DefaultPalette != PaletteXuanshi {
		t.Fatalf("DefaultPalette = %q, want %q", DefaultPalette, PaletteXuanshi)
	}
}
