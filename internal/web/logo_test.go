package web

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestTheLogo is task 11.16: every page and the sign-in page name the logo
// as the browser tab's icon; /static/logo.svg is the whole logo, served as
// SVG; the bar's symbol draws the same mark, its head line in
// --logo-found, which every theme defines; the README shows the file.
func TestTheLogo(t *testing.T) {
	s := newTestServer(t)
	c := login(t, s)
	const icon = `<link rel="icon" href="/static/logo.svg" type="image/svg+xml">`
	for path, o := range map[string]opts{"/": {cookie: c}, "/login": {}} {
		if page := readBody(do(t, s, "GET", path, o)); !strings.Contains(page, icon) {
			t.Errorf("%s does not name the logo as its icon", path)
		}
	}

	res := do(t, s, "GET", "/static/logo.svg", opts{})
	logo := readBody(res)
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "image/svg+xml") {
		t.Fatalf("GET /static/logo.svg = %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if !strings.Contains(logo, "<title>Sift</title>") || !strings.Contains(logo, `stroke="#fbbf24" d="M10.6 6.8h2.8"`) || strings.Contains(logo, "<style") {
		t.Error("logo.svg is not the titled mark with its amber head line, in attributes alone (no <style> for an image)")
	}

	// the bar's symbol and the file draw the same mark
	icons, err := os.ReadFile("templates/icons.html")
	if err != nil {
		t.Fatal(err)
	}
	symbol := regexp.MustCompile(`<symbol id="i-logo" viewBox="0 0 24 24">.*?</symbol>`).Find(icons)
	if symbol == nil {
		t.Fatal("icons.html has no 24-unit #i-logo")
	}
	ds := regexp.MustCompile(`\sd="([^"]+)"`)
	var marks []string
	for _, m := range ds.FindAllSubmatch(symbol, -1) {
		marks = append(marks, string(m[1]))
	}
	if len(marks) != 3 {
		t.Fatalf("#i-logo has %d paths, want legs, rows and head", len(marks))
	}
	for _, d := range marks {
		if !strings.Contains(logo, `d="`+d+`"`) {
			t.Errorf("logo.svg does not draw #i-logo's path %q", d)
		}
	}
	if !strings.Contains(string(symbol), `class="logo-found"`) || strings.Contains(string(symbol), "style=") {
		t.Error("#i-logo's head line is not coloured through .logo-found (an inline style would break the CSP)")
	}

	// the head line's colour in every theme
	css, err := os.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(css), ".logo-found { stroke: var(--logo-found); }") {
		t.Error("app.css does not colour the head line (run make css)")
	}
	if got := regexp.MustCompile(`--logo-found: ([^;]+);`).FindAllStringSubmatch(string(css), -1); len(got) != 3 || got[0][1] != "#fbbf24" || got[1][1] != "#fbbf24" || got[2][1] != "currentColor" {
		t.Errorf("--logo-found per theme = %v, want amber, amber and the tile's ink", got)
	}

	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(readme), `<p align="center"><img src="internal/web/static/logo.svg"`) {
		t.Error("the README does not open with the logo")
	}
}
