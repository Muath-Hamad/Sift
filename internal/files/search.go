package files

import (
	"bufio"
	"bytes"
	"fmt"
	"io"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// Match is one search hit: a file line and the entry it belongs to.
type Match struct {
	N int
	E int
}

// Scan reads log once, sequentially, and calls match on every body line of
// section in file order — never a ReadAt per line. It stops after limit
// matches and reports that as truncated. log must be positioned at 0.
func (ix *Index) Scan(log io.ReadSeeker, section parse.Section, limit int, match func(line []byte) bool) (matches []Match, truncated bool, err error) {
	return ix.ScanLines(log, section, 0, 0, limit, func(_ int, line []byte) bool { return match(line) })
}

// ScanLines is Scan over the entries that start on file lines from to to,
// both included: one log of a report that joined several (13.2). A to of
// 0 scans every line, as Scan does. match gets each line's 1-based file
// number too, for a caller that reads some lines from elsewhere: the
// retrace sidecar (task 13.1).
func (ix *Index) ScanLines(log io.ReadSeeker, section parse.Section, from, to, limit int, match func(n int, line []byte) bool) (matches []Match, truncated bool, err error) {
	scope := Filter{FromLine: from, ToLine: to}
	br := bufio.NewReaderSize(log, 256<<10)
	var cur int64
	buf := make([]byte, 0, 4096)
	for i, e := range ix.entries {
		if parse.Section(e.Section) != section || !scope.InScope(e) {
			continue
		}
		for k := 0; k < int(e.LineCount); k++ {
			rec, ok := ix.LineRec(int(e.LineRec) + k)
			if !ok {
				break
			}
			off := int64(rec.Offset)
			if off < cur {
				// entries are in file order, so this only happens with a
				// hand-made index; recover with a seek rather than fail
				if _, err := log.Seek(off, io.SeekStart); err != nil {
					return nil, false, err
				}
				br.Reset(log)
				cur = off
			}
			if off > cur {
				n, err := br.Discard(int(off - cur))
				cur += int64(n)
				if err != nil {
					return nil, false, fmt.Errorf("scan: skip to %d: %w", off, err)
				}
			}
			if cap(buf) < int(rec.Length) {
				buf = make([]byte, rec.Length)
			}
			buf = buf[:rec.Length]
			if _, err := io.ReadFull(br, buf); err != nil {
				return nil, false, fmt.Errorf("scan: read line at %d: %w", off, err)
			}
			cur += int64(rec.Length)
			if match(int(e.LineStart)+k, bytes.TrimSuffix(buf, []byte("\r"))) {
				matches = append(matches, Match{N: int(e.LineStart) + k, E: i})
				if len(matches) >= limit {
					return matches, true, nil
				}
			}
		}
	}
	return matches, false, nil
}

// ContainsFold is an allocation-free ASCII case-insensitive substring
// test; needle must already be lower-case ASCII.
func ContainsFold(hay, needle []byte) bool {
	n := len(needle)
	if n == 0 {
		return true
	}
	first := needle[0]
	for i := 0; i+n <= len(hay); i++ {
		c := hay[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		j := 1
		for ; j < n; j++ {
			d := hay[i+j]
			if d >= 'A' && d <= 'Z' {
				d += 'a' - 'A'
			}
			if d != needle[j] {
				break
			}
		}
		if j == n {
			return true
		}
	}
	return false
}
