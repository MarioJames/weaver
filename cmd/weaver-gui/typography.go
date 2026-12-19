package main

import (
	"math"

	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// Text roles use standard desktop sizes at 1.0x zoom; the window zooms smoothly
// upward only on large/QHD/4K displays so small and standard windows stay crisp.
const (
	desktopZoom          = 1.0
	wideDesktopZoom      = 1.28
	bodyFontSize         = 14
	detailFontSize       = 12
	labelFontSize        = 13
	sectionTitleFontSize = 15
	pageTitleFontSize    = 22
	compactTitleFontSize = 19
)

// wideDesktopProgress maps window dimensions smoothly onto [0, 1] starting above
// a standard 1440x900 window up to 2560x1360 fullscreen. Rounding to 0.05 steps
// keeps recovering the window size from zoomed DIPs stable during layout.
func wideDesktopProgress(width, height float32) float32 {
	horizontal := (width - 1440) / (2560 - 1440)
	vertical := (height - 900) / (1360 - 900)
	t := min(max(0, min(horizontal, vertical)), 1)
	smooth := t * t * (3 - 2*t)
	return float32(math.Round(float64(smooth)*20)) / 20
}

func desktopZoomFor(width, height float32) float32 {
	return desktopZoom + (wideDesktopZoom-desktopZoom)*wideDesktopProgress(width, height)
}

var desktopTheme = func() *theme.Config {
	light, dark := theme.Default().Tokens(false), theme.Default().Tokens(true)
	for _, tokens := range []*theme.Tokens{light, dark} {
		tokens.FontSize = bodyFontSize
		tokens.FontSizeSM = detailFontSize
	}
	return theme.NewConfig(*light, *dark)
}()
