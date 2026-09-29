package web

import (
	"math"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// TestTokensMeetContrast is 7.4's contrast check against the design
// tokens (design spec §11): every text colour reaches WCAG AA 4.5:1 on the
// surface it is read against, and the focus ring reaches 3:1 as a
// graphic. The tokens are read from design/tokens.css, the source the
// stylesheet is built from, so a colour change fails here before it
// ships.
func TestTokensMeetContrast(t *testing.T) {
	css, err := os.ReadFile("../../design/tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{}
	for _, m := range regexp.MustCompile(`(--[a-z0-9-]+):\s*(#[0-9a-fA-F]{6})`).FindAllStringSubmatch(string(css), -1) {
		tokens[m[1]] = m[2]
	}
	pairs := []struct {
		fg, bg string
		min    float64
	}{
		{"--fg-0", "--bg-0", 4.5}, {"--fg-1", "--bg-0", 4.5}, {"--fg-2", "--bg-0", 4.5},
		{"--fg-0", "--bg-1", 4.5}, {"--fg-1", "--bg-1", 4.5}, {"--fg-2", "--bg-1", 4.5},
		{"--fg-0", "--bg-2", 4.5}, {"--fg-1", "--bg-2", 4.5}, {"--fg-2", "--bg-2", 4.5},
		{"--lvl-v", "--bg-0", 4.5}, {"--lvl-d", "--bg-0", 4.5}, {"--lvl-i", "--bg-0", 4.5}, {"--lvl-w", "--bg-0", 4.5}, {"--lvl-e", "--bg-0", 4.5},
		{"--lvl-v", "--bg-1", 4.5}, {"--lvl-w", "--bg-1", 4.5}, {"--lvl-e", "--bg-1", 4.5},
		{"--focus", "--bg-0", 3}, {"--focus", "--bg-2", 3},
		// severity badges and danger text sit on panels and table rows (8.22)
		{"--sev-critical", "--bg-0", 4.5}, {"--sev-critical", "--bg-1", 4.5}, {"--danger", "--bg-0", 4.5}, {"--danger", "--bg-1", 4.5},
		{"--sev-high", "--bg-1", 4.5}, {"--sev-medium", "--bg-1", 4.5}, {"--sev-low", "--bg-1", 4.5},
		// hover and selection backgrounds (9.7, round 1's F15): a hovered
		// row is --bg-2, a hovered panel --bg-3, a selected row --selection,
		// a search hit --match; the text on them keeps 4.5:1
		{"--sev-critical", "--bg-2", 4.5}, {"--danger", "--bg-2", 4.5}, {"--sev-low", "--bg-2", 4.5}, {"--fg-2", "--bg-3", 4.5},
		{"--lvl-v", "--selection", 4.5}, {"--lvl-d", "--selection", 4.5}, {"--lvl-i", "--selection", 4.5}, {"--lvl-w", "--selection", 4.5}, {"--lvl-e", "--selection", 4.5},
		{"--fg-0", "--selection", 4.5}, {"--fg-1", "--selection", 4.5}, {"--fg-2", "--selection", 4.5}, {"--fg-0", "--match", 4.5},
	}
	for _, p := range pairs {
		fg, bg := tokens[p.fg], tokens[p.bg]
		if fg == "" || bg == "" {
			t.Errorf("%s or %s is not in tokens.css", p.fg, p.bg)
			continue
		}
		ratio := contrastRatio(fg, bg)
		t.Logf("%-8s on %-6s %5.2f:1 (needs %.1f)", p.fg, p.bg, ratio, p.min)
		if ratio < p.min {
			t.Errorf("%s (%s) on %s (%s) is %.2f:1, under %.1f:1", p.fg, fg, p.bg, bg, ratio, p.min)
		}
	}
}

// contrastRatio is WCAG 2's (L1 + 0.05) / (L2 + 0.05) for two #rrggbb colours.
func contrastRatio(a, b string) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func relativeLuminance(hex string) float64 {
	channel := func(i int) float64 {
		v, _ := strconv.ParseUint(hex[i:i+2], 16, 8)
		c := float64(v) / 255
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(1) + 0.7152*channel(3) + 0.0722*channel(5)
}
