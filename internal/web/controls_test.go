package web

import (
	"os"
	"strings"
	"testing"
)

// TestFilterControlsAnswerInsideTheirBorder (task 12.3): every page loads
// controls.js through shell.js, the server sends it as JavaScript, and
// app.css carries the rules that stretch a pill's select over the whole
// pill, share a segmented control's padding among its buttons and widen a
// chip's ×. That a click anywhere inside a control lands on it is checked
// in a browser by e2e/hit_areas_test.go.
func TestFilterControlsAnswerInsideTheirBorder(t *testing.T) {
	shell, err := os.ReadFile("static/js/shell.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(shell), `import "./controls.js";`) {
		t.Error("shell.js does not load controls.js, so no page stretches its pills")
	}
	js, err := os.ReadFile("static/js/controls.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"--pill-lead"`, `"--pill-trail"`, `classList.add("fit")`, // the stretch, measured
		`new ResizeObserver(`, `"htmx:load"`, // pills shown later or swapped in
		`closest?.(".search")`, `field.focus()`, // a search box's magnifier and padding
		`toggle("is-set"`, // a pill set in place shows it
	} {
		if !strings.Contains(string(js), want) {
			t.Errorf("controls.js lacks %s", want)
		}
	}
	res := do(t, newTestServer(t), "GET", "/static/js/controls.js", opts{})
	if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Type"), "javascript") {
		t.Errorf("GET /static/js/controls.js = %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}

	app, err := os.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		".select.fit > select {",
		"margin: 0 calc(-1 * var(--pill-trail)) 0 calc(-1 * var(--pill-lead));",
		"padding: 0 var(--pill-trail) 0 var(--pill-lead);",
		".rule-editor .select.fit > select { width: calc(100% + var(--pill-lead) + var(--pill-trail));",
		".seg button::after, .range button::after { content: \"\"; position: absolute; inset: -3px -1px; }",
		".chip > button:last-child::after {",
		".search { cursor: text; }",
	} {
		if !strings.Contains(string(app), want) {
			t.Errorf("app.css lacks %q (run make css)", want)
		}
	}
}
