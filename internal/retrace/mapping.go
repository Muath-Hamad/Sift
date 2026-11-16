// Package retrace turns the obfuscated names an Android release build
// writes into its log back into the names in its source, from the build's
// R8 or ProGuard mapping.txt (task 13.1). It is pure in the way parse is:
// text in, text out, no I/O of its own beyond an io.Reader, and nothing
// else under internal/ imported. A mapping of a large app runs to tens of
// megabytes, so it is never held whole: Read streams it once and keeps
// only the classes a log names.
package retrace

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// MaxLine is the longest mapping line Read accepts. R8 writes a member per
// line; even a Kotlin signature with every parameter spelled out is a few
// hundred bytes.
const MaxLine = 1 << 20

// Want names what one log needs from a mapping: the dotted class names its
// text mentions (an obfuscated "x3.g7", or a kept "org.signal.Foo" that
// maps to itself) and the bare names its tags carry ("g7"). A class is kept
// when either names it.
type Want struct {
	Classes map[string]bool // full obfuscated names
	Simple  map[string]bool // obfuscated simple names, a tag's letters
}

// Mapping is the part of a mapping file a log needs.
type Mapping struct {
	classes  map[string]*Class   // obfuscated full name → class
	bySimple map[string][]*Class // obfuscated simple name → classes, for Want.Simple names only
}

// Class is one class line of the mapping and the methods under it.
type Class struct {
	Orig, Obf string
	// File is the source file R8 recorded for the class
	// ({"id":"sourceFile",…}); empty when it recorded none.
	File    string
	Methods []Method
}

// Method is one method line of a class. An inlined call is several lines
// with the same obfuscated name and range: the first is the innermost
// method, each next one the method it was inlined into.
type Method struct {
	Obf string
	// Name is the original method name, qualified with its class when R8
	// inlined a method of another class here ("org.signal.Util.check").
	Name string
	// ObfStart..ObfEnd is the obfuscated line range; 0, 0 when the line
	// gives none.
	ObfStart, ObfEnd int
	// OrigStart..OrigEnd is the original range; OrigEnd 0 means every
	// obfuscated line maps to OrigStart, and OrigStart 0 that the line
	// gives no original range, so the obfuscated line stands.
	OrigStart, OrigEnd int
}

// Info is what a whole mapping file says about itself, read while it is
// streamed: its size in classes, and the compiler line R8 writes first.
type Info struct {
	Classes  int
	Compiler string // "R8 8.5.35", "ProGuard", or "" when the file names none
}

// ErrNotMapping is what Read returns for a file with no class line in the
// shape "original -> obfuscated:".
var ErrNotMapping = errors.New("This file is not an R8 or ProGuard mapping: it has no line in the shape \"com.example.Foo -> a.b:\".")

// Read streams a mapping file and keeps the classes want names. A nil want
// keeps nothing and only counts, which is how an upload is checked.
func Read(r io.Reader, want *Want) (*Mapping, Info, error) {
	m := &Mapping{classes: map[string]*Class{}, bySimple: map[string][]*Class{}}
	var info Info
	var compiler, compilerVersion string
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), MaxLine)
	var cur *Class // the class being read, nil when it is not wanted
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSuffix(sc.Text(), "\r")
		if line == "" {
			continue
		}
		if line[0] == '#' {
			body := strings.TrimSpace(line[1:])
			switch {
			case info.Classes == 0 && strings.HasPrefix(body, "compiler:"):
				compiler = strings.TrimSpace(strings.TrimPrefix(body, "compiler:"))
			case info.Classes == 0 && strings.HasPrefix(body, "compiler_version:"):
				compilerVersion = strings.TrimSpace(strings.TrimPrefix(body, "compiler_version:"))
			case cur != nil && strings.Contains(body, `"sourceFile"`):
				cur.File = jsonString(body, "fileName")
			}
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if cur == nil {
				continue // a member of a class nobody asked for, or of none
			}
			if meth, ok := parseMethod(strings.TrimSpace(line)); ok {
				cur.Methods = append(cur.Methods, meth)
			}
			continue
		}
		orig, obf, ok := parseClass(line)
		if !ok {
			return nil, info, fmt.Errorf("line %d is neither a class nor a member: %.80q", n, line)
		}
		info.Classes++
		cur = nil
		if want == nil {
			continue
		}
		simple := simpleName(obf)
		if want.Classes[obf] || want.Simple[simple] {
			cur = &Class{Orig: orig, Obf: obf}
			m.classes[obf] = cur
			if want.Simple[simple] {
				m.bySimple[simple] = append(m.bySimple[simple], cur)
			}
		}
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return nil, info, fmt.Errorf("line %d is longer than %d bytes", n+1, MaxLine)
		}
		return nil, info, err
	}
	if info.Classes == 0 {
		return nil, info, ErrNotMapping
	}
	switch {
	case compiler != "" && compilerVersion != "":
		info.Compiler = compiler + " " + compilerVersion
	case compiler != "":
		info.Compiler = compiler
	}
	return m, info, nil
}

// Len is how many classes the mapping kept.
func (m *Mapping) Len() int { return len(m.classes) }

// Class returns the kept class an obfuscated full name names.
func (m *Mapping) Class(obf string) (*Class, bool) {
	c, ok := m.classes[obf]
	return c, ok
}

// parseClass reads "com.example.Foo -> a.b:".
func parseClass(line string) (orig, obf string, ok bool) {
	if !strings.HasSuffix(line, ":") {
		return "", "", false
	}
	orig, obf, ok = strings.Cut(strings.TrimSuffix(line, ":"), " -> ")
	orig, obf = strings.TrimSpace(orig), strings.TrimSpace(obf)
	if !ok || orig == "" || obf == "" || strings.ContainsAny(orig+obf, " (") {
		return "", "", false
	}
	return orig, obf, true
}

// parseMethod reads a member line; a field ("int count -> a") is not a
// method and is skipped.
//
//	1:5:void run(int):20:24 -> a
//	6:6:void org.signal.Util.check():40 -> a
//	void close() -> b
func parseMethod(s string) (Method, bool) {
	lhs, obf, ok := strings.Cut(s, " -> ")
	if !ok || strings.ContainsAny(obf, " :") || obf == "" {
		return Method{}, false
	}
	var m Method
	m.Obf = obf
	// leading obfuscated range "a:b:"; a return type never starts with a digit
	if lhs != "" && lhs[0] >= '0' && lhs[0] <= '9' {
		a, rest, ok := cutInt(lhs)
		if !ok {
			return Method{}, false
		}
		b, rest2, ok := cutInt(rest)
		if !ok {
			return Method{}, false
		}
		m.ObfStart, m.ObfEnd, lhs = a, b, rest2
	}
	open := strings.IndexByte(lhs, '(')
	closeP := strings.LastIndexByte(lhs, ')')
	if open < 0 || closeP < open {
		return Method{}, false // a field
	}
	head := lhs[:open] // "void run"
	sp := strings.LastIndexByte(head, ' ')
	if sp < 0 {
		return Method{}, false
	}
	m.Name = head[sp+1:]
	// trailing original range ":20:24" or ":20"
	tail := lhs[closeP+1:]
	if tail != "" {
		parts := strings.Split(strings.TrimPrefix(tail, ":"), ":")
		if !strings.HasPrefix(tail, ":") || len(parts) > 2 {
			return Method{}, false
		}
		var err error
		if m.OrigStart, err = strconv.Atoi(parts[0]); err != nil {
			return Method{}, false
		}
		if len(parts) == 2 {
			if m.OrigEnd, err = strconv.Atoi(parts[1]); err != nil {
				return Method{}, false
			}
		}
	}
	return m, true
}

// cutInt reads "<digits>:" off the front of s.
func cutInt(s string) (int, string, bool) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i >= len(s) || s[i] != ':' {
		return 0, s, false
	}
	n, err := strconv.Atoi(s[:i])
	if err != nil {
		return 0, s, false
	}
	return n, s[i+1:], true
}

// jsonString pulls one string field out of R8's one-line JSON comment
// without a JSON decoder: the comments are machine-written and flat.
func jsonString(body, key string) string {
	k := `"` + key + `"`
	i := strings.Index(body, k)
	if i < 0 {
		return ""
	}
	rest := strings.TrimLeft(body[i+len(k):], " :")
	if !strings.HasPrefix(rest, `"`) {
		return ""
	}
	end := strings.IndexByte(rest[1:], '"')
	if end < 0 {
		return ""
	}
	return rest[1 : 1+end]
}

// simpleName is a class name without its package: "x3.g7" → "g7".
func simpleName(full string) string {
	return full[strings.LastIndexByte(full, '.')+1:]
}
