package analyze

import (
	"io"
	"strconv"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// sigRecorder collects every entry's signature key in the order the
// parser streams the entries — the order of log.idx — for sigs.idx (task
// 11.4). The tail of a cut entry (9.2) carries its head's key, so hiding
// a shape hides the whole entry.
type sigRecorder struct {
	keys  []uint64
	local map[uint64]uint32
	ids   []uint32
}

func (s *sigRecorder) add(key uint64) {
	if s.local == nil {
		s.local = map[uint64]uint32{}
	}
	id, ok := s.local[key]
	if !ok {
		id = uint32(len(s.keys))
		s.keys = append(s.keys, key)
		s.local[key] = id
	}
	s.ids = append(s.ids, id)
}

func (s *sigRecorder) cont() {
	if len(s.ids) == 0 {
		s.add(0) // a tail with no head: a key of its own
		return
	}
	s.ids = append(s.ids, s.ids[len(s.ids)-1])
}

// KeyOf is a signature's key in sigs.idx: the first eight bytes of its
// hash (Hash), which the viewer passes around as 16 hex characters.
func KeyOf(hash string) uint64 {
	if len(hash) < 16 {
		return 0
	}
	k, _ := strconv.ParseUint(hash[:16], 16, 64)
	return k
}

// entryKey is what the analysis pass records for one entry.
func entryKey(e *parse.Entry) uint64 {
	norm, _ := Signature(e)
	return KeyOf(Hash(e.Level.String(), e.Tag, norm))
}

// BuildSigIndex replays a log through its parser and returns every
// entry's signature key as the analysis pass records them: sigs.idx for a
// report analysed before sidecars existed, built without a rescan (which
// would re-create its events).
func BuildSigIndex(p parse.Parser, r io.Reader) (keys []uint64, ids []uint32, err error) {
	var rec sigRecorder
	_, err = p.Parse(r, parse.EntryFunc(func(e *parse.Entry) error {
		if e.Continued {
			rec.cont()
			return nil
		}
		rec.add(entryKey(e))
		return nil
	}))
	return rec.keys, rec.ids, err
}
