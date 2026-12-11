package main

import (
	"math"

	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// Text roles are fractions or multiples of the desktop's base type size.
const (
	desktopZoom          = 1.125
	wideDesktopZoom      = 1.4
	bodyFontSize         = 16
	detailFontSize       = bodyFontSize * 0.875
	labelFontSize        = bodyFontSize * 0.9375
	sectionTitleFontSize = bodyFontSize * 1.125
	pageTitleFontSize    = bodyFontSize * 1.625
	compactTitleFontSize = bodyFontSize * 1.375
)

// Grow the UI when the window has room in both directions. Round to steps
// so recovering the window size from zoomed DIPs is stable during layout.
func wideDesktopProgress(width, height float32) float32 {
	horizontal := (width - 1600) / (2480 - 1600)
	vertical := (height - 900) / (1320 - 900)
	progress := min(max(0, min(horizontal, vertical)), 1)
	return float32(math.Round(float64(progress)*20)) / 20
}

var desktopTheme = func() *theme.Config {
	light, dark := theme.Default().Tokens(false), theme.Default().Tokens(true)
	for _, tokens := range []*theme.Tokens{light, dark} {
		tokens.FontSize = bodyFontSize
		tokens.FontSizeSM = detailFontSize
	}
	return theme.NewConfig(*light, *dark)
}()
