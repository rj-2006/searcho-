package tui

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// ——— Codex CLI Design System — Palette & Tokens —————————————————————————————

var (
	// Semantic monochrome colors
	ColorFg      = lipgloss.Color("#e0e0e0") // Primary / Foreground
	ColorSec     = lipgloss.Color("#808080") // Secondary / Dim continuation
	ColorMuted   = lipgloss.Color("#555555") // Gutter, dim elements, borders
	ColorSurface = lipgloss.Color("#1a1a1a") // Surface / background for blocks
	ColorBg      = lipgloss.Color("#000000") // Terminal default background

	// Strict semantic accents (exception, not the rule)
	ColorSuccess = lipgloss.Color("#22c55e") // Completion ✓, added lines
	ColorWarning = lipgloss.Color("#eab308") // Caution states
	ColorError   = lipgloss.Color("#ef4444") // Errors ✗, removed lines

	// Diff highlights (GitHub-Style)
	ColorDiffAdd = lipgloss.Color("#213a2b")
	ColorDiffDel = lipgloss.Color("#4a221d")

	// Standard Lipgloss styles
	StylePrimary = lipgloss.NewStyle().Foreground(ColorFg)
	StyleBold    = lipgloss.NewStyle().Bold(true).Foreground(ColorFg)
	StyleDim     = lipgloss.NewStyle().Foreground(ColorSec)
	StyleMuted   = lipgloss.NewStyle().Foreground(ColorMuted)
	StyleSuccess = lipgloss.NewStyle().Foreground(ColorSuccess)
	StyleError   = lipgloss.NewStyle().Foreground(ColorError)
	StyleWarning = lipgloss.NewStyle().Foreground(ColorWarning)
	StyleTag     = lipgloss.NewStyle().Foreground(ColorSec)
	StyleKey     = lipgloss.NewStyle().Bold(true).Foreground(ColorFg)

	// Gutter elements
	GutterActive = lipgloss.NewStyle().Bold(true).Foreground(ColorFg).Render("▌ ")
	GutterEmpty  = "  "
	GutterCont   = lipgloss.NewStyle().Foreground(ColorMuted).Render("│ ")
	GutterEnd    = lipgloss.NewStyle().Foreground(ColorMuted).Render("└ ")

	// Dialog border (Rounded borders for dialogs and onboarding)
	StyleDialog = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(ColorMuted).
			Padding(1, 2)
)

// Shimmer renders text with a moving cosine-wave spotlight sweep (Codex signature animation).
// Blends character-by-character from Muted (#555555) toward Foreground (#e0e0e0).
func Shimmer(text string, tick int) string {
	if text == "" {
		return ""
	}

	const (
		fgR, fgG, fgB = 224, 224, 224 // #e0e0e0
		bgR, bgG, bgB = 85, 85, 85    // #555555
	)

	phase := float64(tick) * 0.16
	spatialFreq := 0.32

	var b strings.Builder
	b.Grow(len(text) * 20)

	for i, r := range text {
		if r == ' ' {
			b.WriteRune(' ')
			continue
		}
		// Wave function: brightness = cos(position - time)
		val := math.Cos(float64(i)*spatialFreq - phase)
		norm := (val + 1.0) / 2.0
		amp := norm * norm // Raised cosine for crisp spotlight

		cr := int(float64(bgR) + amp*float64(fgR-bgR))
		cg := int(float64(bgG) + amp*float64(fgG-bgG))
		cb := int(float64(bgB) + amp*float64(fgB-bgB))

		fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%dm%c\x1b[0m", cr, cg, cb, r)
	}

	return b.String()
}

// ShimmerWorking returns "• Working..." with shimmer effect.
func ShimmerWorking(msg string, tick int) string {
	bullet := "• "
	return StyleBold.Render(bullet) + Shimmer(msg, tick)
}

// RenderDialog renders a rounded dialog box in the Codex style.
func RenderDialog(title string, body string, options []string, width int) string {
	var b strings.Builder
	if title != "" {
		b.WriteString(StyleBold.Render(title) + "\n\n")
	}
	b.WriteString(body)
	if len(options) > 0 {
		b.WriteString("\n\n")
		var optParts []string
		for _, opt := range options {
			optParts = append(optParts, StyleDim.Render(opt))
		}
		b.WriteString(strings.Join(optParts, "  "))
	}

	d := StyleDialog.Width(max(40, min(width-4, 76)))
	return d.Render(b.String())
}
