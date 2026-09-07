package ingest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"io"

	"github.com/Muath-Hamad/sift/internal/parse"
	"github.com/Muath-Hamad/sift/internal/store"
)

// concat streams an upload's members as one log.txt (§5.2). A lone log
// is copied byte for byte. The members of a report of several are each preceded by a
// parse.FileBanner line, and a member that does not end in a newline gets
// one, so the next banner starts a line of its own. Per member it records
// the hash, size and line range that submission_logs keeps (2i.7, 2.11).
type concat struct {
	members []Member
	name    string // stands in for a member without a name
	multi   bool
	next    int
	cur     io.ReadCloser
	stat    *store.NewLog
	h       hash.Hash
	nl      int  // newlines seen in the open member
	last    byte // last byte of the open member
	pending []byte
	line    int // lines written so far
	logs    []store.NewLog
}

// newConcat writes members; multi says the upload held several logs, so
// every written member gets its banner even when duplicates left one.
func newConcat(members []Member, name string, multi bool) *concat {
	return &concat{members: members, name: name, multi: multi}
}

func (c *concat) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		if len(c.pending) > 0 {
			n := copy(p, c.pending)
			c.pending = c.pending[n:]
			return n, nil
		}
		if c.cur == nil {
			if c.next >= len(c.members) {
				return 0, io.EOF
			}
			m := c.members[c.next]
			rc, err := m.Open()
			if err != nil {
				return 0, err
			}
			name := m.Name
			if name == "" {
				name = c.name
			}
			c.cur, c.h, c.nl, c.last = rc, sha256.New(), 0, '\n'
			c.logs = append(c.logs, store.NewLog{Name: name})
			c.stat = &c.logs[len(c.logs)-1]
			if c.multi {
				c.pending = []byte(parse.FileBanner(name) + "\n")
				c.line++
			}
			c.stat.LineStart = c.line + 1
			continue
		}
		n, err := c.cur.Read(p)
		if n > 0 {
			c.h.Write(p[:n])
			c.stat.SizeBytes += int64(n)
			c.nl += bytes.Count(p[:n], []byte{'\n'})
			c.last = p[n-1]
		}
		if err == io.EOF {
			c.cur.Close()
			c.cur = nil
			lines := c.nl
			if c.stat.SizeBytes > 0 && c.last != '\n' {
				lines++
				if c.multi {
					c.pending = []byte{'\n'}
				}
			}
			c.stat.LineCount = lines
			c.stat.SHA256 = hex.EncodeToString(c.h.Sum(nil))
			c.line += lines
			c.next++
			if n > 0 {
				return n, nil
			}
			continue
		}
		if err != nil {
			return n, err
		}
		if n > 0 {
			return n, nil
		}
	}
}

// Close releases an open member; the archive itself is the Result's.
func (c *concat) Close() error {
	if c.cur != nil {
		err := c.cur.Close()
		c.cur = nil
		return err
	}
	return nil
}

// Logs is what was written, per member, once Read has returned io.EOF.
func (c *concat) Logs() []store.NewLog { return c.logs }
