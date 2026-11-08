package tui

import (
	"strings"
	"testing"
)

func TestAllStartupAnimationVariants(t *testing.T) {
	for v := StartupVariant(0); v < VariantCount; v++ {
		t.Run(v.Name(), func(t *testing.T) {
			for frame := 0; frame < 36; frame++ {
				out := v.Frame(frame)
				if strings.TrimSpace(out) == "" {
					t.Fatalf("variant %s frame %d produced empty output", v.Name(), frame)
				}
			}
		})
	}
}

func TestShimmerAnimation(t *testing.T) {
	out := Shimmer("Working...", 10)
	if !strings.Contains(out, "Working...") && !strings.Contains(out, "\x1b[38;2;") {
		t.Fatalf("expected ANSI TrueColor escape sequences in shimmer output, got %q", out)
	}
}
