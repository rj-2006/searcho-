package tui

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"time"
)

// StartupVariant represents one of the 10 animation styles specified by the Codex CLI design system.
type StartupVariant int

const (
	VariantSearcho StartupVariant = iota
	VariantOpenAI
	VariantBlocks
	VariantDots
	VariantHash
	VariantShapes
	VariantLines
	VariantWave
	VariantSpiral
	VariantMatrix
	VariantCount = 10
)

var variantNames = [VariantCount]string{
	"searcho",
	"openai",
	"blocks",
	"dots",
	"hash",
	"shapes",
	"lines",
	"wave",
	"spiral",
	"matrix",
}

// RandomVariant picks a random startup animation variant for the session.
func RandomVariant() StartupVariant {
	r := rand.New(rand.NewSource(time.Now().UnixNano()))
	return StartupVariant(r.Intn(VariantCount))
}

func (v StartupVariant) Name() string {
	if int(v) >= 0 && int(v) < VariantCount {
		return variantNames[v]
	}
	return "searcho"
}

// Frame returns the rendered string for the given variant and frame index (0..35).
func (v StartupVariant) Frame(frame int) string {
	if frame < 0 {
		frame = 0
	}
	if frame > 35 {
		frame = 35
	}
	switch v {
	case VariantSearcho:
		return renderSearchoFrame(frame)
	case VariantOpenAI:
		return renderOpenAIFrame(frame)
	case VariantBlocks:
		return renderBlocksFrame(frame)
	case VariantDots:
		return renderDotsFrame(frame)
	case VariantHash:
		return renderHashFrame(frame)
	case VariantShapes:
		return renderShapesFrame(frame)
	case VariantLines:
		return renderLinesFrame(frame)
	case VariantWave:
		return renderWaveFrame(frame)
	case VariantSpiral:
		return renderSpiralFrame(frame)
	case VariantMatrix:
		return renderMatrixFrame(frame)
	default:
		return renderSearchoFrame(frame)
	}
}

// Block characters per Codex design spec: ▄ ▀ █ ▐ ▌ ▝ ▘ ▗ ▖
var blockRunes = []rune{'▄', '▀', '█', '▐', '▌', '▝', '▘', '▗', '▖'}

// 1. VariantSearcho: "searcho" wordmark assembling
var searchoTarget = [2]string{
	"▄▀▀ █▀▀ ▄▀█ █▀█ █▀▀ █ █ █▀█",
	"▄██ ██▄ █▀█ █▀▄ █▄▄ █▀█ █▄█",
}

func renderSearchoFrame(frame int) string {
	l1 := []rune(searchoTarget[0])
	l2 := []rune(searchoTarget[1])
	width := len(l1)

	out1 := make([]rune, width)
	out2 := make([]rune, width)

	// Threshold advances from left to right as frame goes 0..30
	resolveCol := int(float64(frame) / 28.0 * float64(width))

	r := rand.New(rand.NewSource(int64(frame * 997)))

	for col := 0; col < width; col++ {
		if col <= resolveCol && frame >= 6 {
			out1[col] = l1[col]
			out2[col] = l2[col]
		} else if frame < 6 {
			// Initial scatter
			if l1[col] != ' ' && r.Float64() < float64(frame+2)/8.0 {
				out1[col] = blockRunes[r.Intn(len(blockRunes))]
			} else {
				out1[col] = ' '
			}
			if l2[col] != ' ' && r.Float64() < float64(frame+2)/8.0 {
				out2[col] = blockRunes[r.Intn(len(blockRunes))]
			} else {
				out2[col] = ' '
			}
		} else {
			// Emerging column
			if l1[col] != ' ' {
				if col == resolveCol+1 || col == resolveCol+2 {
					out1[col] = blockRunes[r.Intn(len(blockRunes))]
				} else {
					out1[col] = ' '
				}
			} else {
				out1[col] = ' '
			}
			if l2[col] != ' ' {
				if col == resolveCol+1 || col == resolveCol+2 {
					out2[col] = blockRunes[r.Intn(len(blockRunes))]
				} else {
					out2[col] = ' '
				}
			} else {
				out2[col] = ' '
			}
		}
	}

	return fmt.Sprintf("  %s\n  %s", string(out1), string(out2))
}

// 2. VariantOpenAI: Rotating spiral symbol
func renderOpenAIFrame(frame int) string {
	symbols := []string{
		"  ▄▄▀▀▄▄    \n  ██  ██    \n  ▀▀▄▄▀▀    ",
		"   ▄▀▀▄     \n  ▐█  █▌    \n   ▀▄▄▀     ",
		"  ▄▄██▄▄    \n  ▀▀██▀▀    \n  ▄▄██▄▄    ",
		"   ▀▄▄▀     \n  ▐█  █▌    \n   ▄▀▀▄     ",
	}
	idx := (frame / 3) % len(symbols)
	shimmerTick := frame * 2
	return Shimmer(symbols[idx], shimmerTick)
}

// 3. VariantBlocks: Abstract equalizer/blocks morphing
func renderBlocksFrame(frame int) string {
	var l1, l2 strings.Builder
	l1.WriteString("  ")
	l2.WriteString("  ")
	for i := 0; i < 24; i++ {
		phase := float64(frame)*0.25 + float64(i)*0.3
		v1 := math.Sin(phase)
		v2 := math.Cos(phase * 0.8)
		if v1 > 0.4 {
			l1.WriteRune('█')
		} else if v1 > -0.2 {
			l1.WriteRune('▀')
		} else {
			l1.WriteRune(' ')
		}

		if v2 > 0.3 {
			l2.WriteRune('█')
		} else if v2 > -0.3 {
			l2.WriteRune('▄')
		} else {
			l2.WriteRune(' ')
		}
	}
	return l1.String() + "\n" + l2.String()
}

// 4. VariantDots: Dot matrix scan
func renderDotsFrame(frame int) string {
	chars := []rune{'·', '∘', '○', '⦿', '◉', '●'}
	var l1, l2 strings.Builder
	l1.WriteString("  ")
	l2.WriteString("  ")
	for i := 0; i < 22; i++ {
		idx1 := int(math.Abs(math.Sin(float64(frame)*0.2+float64(i)*0.25)) * float64(len(chars)-1))
		idx2 := int(math.Abs(math.Cos(float64(frame)*0.2+float64(i)*0.25)) * float64(len(chars)-1))
		l1.WriteRune(chars[idx1])
		l1.WriteRune(' ')
		l2.WriteRune(chars[idx2])
		l2.WriteRune(' ')
	}
	return l1.String() + "\n" + l2.String()
}

// 5. VariantHash: Hash/grid pattern
func renderHashFrame(frame int) string {
	glyphs := []rune{'░', '▒', '▓', '█', '#', '+', ':', '.'}
	var l1, l2 strings.Builder
	l1.WriteString("  ")
	l2.WriteString("  ")
	for i := 0; i < 26; i++ {
		g1 := glyphs[(i+frame)%len(glyphs)]
		g2 := glyphs[(i*2+frame*2)%len(glyphs)]
		l1.WriteRune(g1)
		l2.WriteRune(g2)
	}
	return l1.String() + "\n" + l2.String()
}

// 6. VariantShapes: Geometric shapes morphing
func renderShapesFrame(frame int) string {
	shapes := []rune{'▲', '▶', '▼', '◀', '◆', '◇', '◈', '⬡', '⬢', '■'}
	var l1, l2 strings.Builder
	l1.WriteString("  ")
	l2.WriteString("  ")
	offset := frame % len(shapes)
	for i := 0; i < 16; i++ {
		l1.WriteRune(shapes[(offset+i)%len(shapes)])
		l1.WriteRune(' ')
		l2.WriteRune(shapes[(offset+len(shapes)-i%len(shapes))%len(shapes)])
		l2.WriteRune(' ')
	}
	return l1.String() + "\n" + l2.String()
}

// 7. VariantLines: Line-based connecting architecture
func renderLinesFrame(frame int) string {
	sweep := frame % 20
	var l1, l2 strings.Builder
	l1.WriteString("  ")
	l2.WriteString("  ")
	for i := 0; i < 28; i++ {
		if i == sweep {
			l1.WriteString("┌─┐")
			l2.WriteString("└─┘")
			i += 2
		} else if i < sweep {
			l1.WriteRune('─')
			l2.WriteRune('─')
		} else {
			l1.WriteRune(' ')
			l2.WriteRune(' ')
		}
	}
	return l1.String() + "\n" + l2.String()
}

// 8. VariantWave: Rolling block height wave
func renderWaveFrame(frame int) string {
	heights := []rune{' ', '▂', '▃', '▄', '▅', '▆', '▇', '█'}
	var l1, l2 strings.Builder
	l1.WriteString("  ")
	l2.WriteString("  ")
	for i := 0; i < 30; i++ {
		val := (math.Sin(float64(i)*0.4-float64(frame)*0.3) + 1.0) / 2.0
		hIdx := int(val * float64(len(heights)-1))
		l1.WriteRune(heights[hIdx])
		hIdx2 := len(heights) - 1 - hIdx
		l2.WriteRune(heights[hIdx2])
	}
	return l1.String() + "\n" + l2.String()
}

// 9. VariantSpiral: Spiral block sweep
func renderSpiralFrame(frame int) string {
	chars := []rune{'▖', '▘', '▝', '▗', '▄', '▀', '▌', '▐'}
	idx := frame % len(chars)
	var l1, l2 strings.Builder
	l1.WriteString("  ")
	l2.WriteString("  ")
	for i := 0; i < 24; i++ {
		c := chars[(idx+i)%len(chars)]
		l1.WriteRune(c)
		l2.WriteRune(chars[(idx+len(chars)-1-i%len(chars))%len(chars)])
	}
	return l1.String() + "\n" + l2.String()
}

// 10. VariantMatrix: Matrix digital rain style
func renderMatrixFrame(frame int) string {
	chars := []rune{'1', '0', '█', '▌', '▀', '▄', ':', '.', '|'}
	r := rand.New(rand.NewSource(int64(frame * 433)))
	var l1, l2 strings.Builder
	l1.WriteString("  ")
	l2.WriteString("  ")
	for i := 0; i < 28; i++ {
		if r.Float64() < 0.6 {
			l1.WriteRune(chars[r.Intn(len(chars))])
		} else {
			l1.WriteRune(' ')
		}
		if r.Float64() < 0.6 {
			l2.WriteRune(chars[r.Intn(len(chars))])
		} else {
			l2.WriteRune(' ')
		}
	}
	return l1.String() + "\n" + l2.String()
}
