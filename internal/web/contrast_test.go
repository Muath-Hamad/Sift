package web

import (
	"math"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// TestTokensMeetContrast is 7.4's contrast check against the design
// tokens (design spec §11), in each of the three themes of the redesign
// (task 11.1): every text colour reaches WCAG AA 4.5:1 on the surfaces it
// is read against, and the focus ring 3:1 as a graphic. The tokens are
// read from design/tokens.css, the source the stylesheet is built from:
// light on :root, dark and high contrast on :root[data-theme], each
// starting from the light base, so a colour change fails here before it
// ships.
func TestTokensMeetContrast(t *testing.T) {
	css, err := os.ReadFile("../../design/tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	token := regexp.MustCompile(`(--[a-z0-9-]+):\s*(#[0-9a-fA-F]{6})`)
	themes := map[string]map[string]string{}
	for _, b := range regexp.MustCompile(`(?s):root(?:\[data-theme="(\w+)"\])?\s*\{(.*?)\n\}`).FindAllStringSubmatch(string(css), -1) {
		name := b[1]
		if name == "" {
			name = "light"
		}
		tokens := map[string]string{}
		for k, v := range themes["light"] {
			tokens[k] = v
		}
		for _, m := range token.FindAllStringSubmatch(b[2], -1) {
			tokens[m[1]] = m[2]
		}
		themes[name] = tokens
	}
	pairs := []struct {
		fg, bg string
		min    float64
	}{
		// page, cards, sunken and pressed surfaces
		{"--fg-0", "--bg-0", 4.5}, {"--fg-1", "--bg-0", 4.5}, {"--fg-2", "--bg-0", 4.5},
		{"--fg-0", "--bg-1", 4.5}, {"--fg-1", "--bg-1", 4.5}, {"--fg-2", "--bg-1", 4.5},
		{"--fg-0", "--bg-2", 4.5}, {"--fg-1", "--bg-2", 4.5}, {"--fg-2", "--bg-2", 4.5},
		{"--fg-0", "--bg-3", 4.5}, {"--fg-2", "--bg-3", 4.5},
		{"--fg-0", "--input-bg", 4.5}, {"--fg-2", "--input-bg", 4.5},
		// the log: levels on the viewer, on a hovered row and the gutter, on a selected row
		{"--lvl-v", "--bg-1", 4.5}, {"--lvl-d", "--bg-1", 4.5}, {"--lvl-i", "--bg-1", 4.5}, {"--lvl-w", "--bg-1", 4.5}, {"--lvl-e", "--bg-1", 4.5},
		{"--lvl-v", "--bg-2", 4.5}, {"--lvl-d", "--bg-2", 4.5}, {"--lvl-i", "--bg-2", 4.5}, {"--lvl-w", "--bg-2", 4.5}, {"--lvl-e", "--bg-2", 4.5},
		{"--lvl-v", "--selection", 4.5}, {"--lvl-d", "--selection", 4.5}, {"--lvl-i", "--selection", 4.5}, {"--lvl-w", "--selection", 4.5}, {"--lvl-e", "--selection", 4.5},
		{"--fg-0", "--selection", 4.5}, {"--fg-1", "--selection", 4.5}, {"--fg-2", "--selection", 4.5},
		{"--fg-0", "--match", 4.5}, {"--on-match-current", "--match-current", 4.5},
		// severity badges on their soft fill, and the same colours as text
		{"--sev-critical", "--sev-critical-soft", 4.5}, {"--sev-high", "--sev-high-soft", 4.5}, {"--sev-medium", "--sev-medium-soft", 4.5},
		{"--sev-low", "--sev-low-soft", 4.5}, {"--sev-clean", "--sev-clean-soft", 4.5},
		{"--sev-critical", "--bg-1", 4.5}, {"--sev-high", "--bg-1", 4.5}, {"--sev-medium", "--bg-1", 4.5}, {"--sev-low", "--bg-1", 4.5}, {"--sev-clean", "--bg-1", 4.5},
		{"--danger", "--bg-1", 4.5}, {"--danger", "--danger-soft", 4.5}, {"--ok", "--bg-1", 4.5},
		// a reviewed report's pill and tag (11.5)
		{"--ok", "--ok-soft", 4.5},
		// the accent: links, the current nav item and chips, the primary button
		{"--accent-fg", "--bg-1", 4.5}, {"--accent-fg", "--accent-soft", 4.5}, {"--on-accent", "--accent", 4.5},
		{"--focus", "--bg-0", 3}, {"--focus", "--bg-1", 3},
	}
	for _, name := range []string{"light", "dark", "contrast"} {
		tokens := themes[name]
		if tokens == nil {
			t.Fatalf("tokens.css has no %s theme", name)
		}
		for _, p := range pairs {
			fg, bg := tokens[p.fg], tokens[p.bg]
			if fg == "" || bg == "" {
				t.Errorf("%s: %s or %s is not in tokens.css", name, p.fg, p.bg)
				continue
			}
			ratio := contrastRatio(fg, bg)
			if ratio < p.min {
				t.Errorf("%s: %s (%s) on %s (%s) is %.2f:1, under %.1f:1", name, p.fg, fg, p.bg, bg, ratio, p.min)
			}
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
