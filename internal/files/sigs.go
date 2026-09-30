package files

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
)

// The signature sidecar (task 11.4). sigs.idx beside log.idx says, for
// every entry of the index in order, which signature the entry belongs to
// — the analysis's shape of the line: its level, its tag and its message
// with ids, numbers and times taken out (analyze.Hash) — as the first
// eight bytes of that hash. The viewer hides "lines like this one" with
// it. The analysis pass writes it; the web builds it from the log for a
// report analysed before it existed.
//
//	header  16 B   magic "SIFTSIG\x00", version u16, reserved u16,
//	               entries u32
//	keys    u32 count, then count × u64 — the hash prefixes, big-endian so
//	               a key printed as hex is the hash's first 16 characters
//	ids     entries × u32 — each entry's index into keys
//
// Counts and ids are little-endian, as in log.idx.

// SigIndexName is the sidecar's file name in a submission's directory.
const SigIndexName = "sigs.idx"

var sigMagic = [8]byte{'S', 'I', 'F', 'T', 'S', 'I', 'G', 0}

const sigVersion = 1

// ErrBadSigIndex is a sigs.idx that is missing, cut short or not one.
var ErrBadSigIndex = errors.New("the signature index is missing or corrupt")

// SigIndex is a loaded sigs.idx.
type SigIndex struct {
	Keys []uint64 // distinct signature keys, in first-seen order
	IDs  []uint32 // per entry: its key's index in Keys
}

// Key is entry i's signature key; ok is false past the end.
func (s *SigIndex) Key(i int) (key uint64, ok bool) {
	if i < 0 || i >= len(s.IDs) {
		return 0, false
	}
	return s.Keys[s.IDs[i]], true
}

// Local maps keys to their indices in Keys, dropping those this log does
// not have — how a filter over sigs.idx is set up.
func (s *SigIndex) Local(keys map[uint64]bool) map[uint32]bool {
	out := map[uint32]bool{}
	for i, k := range s.Keys {
		if keys[k] {
			out[uint32(i)] = true
		}
	}
	return out
}

// WriteSigIndex writes keys and ids to path atomically (every write under
// DATA_DIR is).
func WriteSigIndex(path string, keys []uint64, ids []uint32) error {
	for i, id := range ids {
		if int(id) >= len(keys) {
			return fmt.Errorf("entry %d names key %d of %d", i, id, len(keys))
		}
	}
	var b bytes.Buffer
	b.Grow(16 + 4 + 8*len(keys) + 4*len(ids))
	b.Write(sigMagic[:])
	le := binary.LittleEndian
	var hdr [8]byte
	le.PutUint16(hdr[0:], sigVersion)
	le.PutUint32(hdr[4:], uint32(len(ids)))
	b.Write(hdr[:])
	var n [4]byte
	le.PutUint32(n[:], uint32(len(keys)))
	b.Write(n[:])
	var k [8]byte
	for _, key := range keys {
		binary.BigEndian.PutUint64(k[:], key)
		b.Write(k[:])
	}
	for _, id := range ids {
		le.PutUint32(n[:], id)
		b.Write(n[:])
	}
	_, err := WriteAtomic(path, &b)
	return err
}

// OpenSigIndex loads path. A file that is missing, cut short, of another
// version or naming a key it does not hold is ErrBadSigIndex, which the
// caller answers by building it again.
func OpenSigIndex(path string) (*SigIndex, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrBadSigIndex
	}
	if err != nil {
		return nil, err
	}
	le := binary.LittleEndian
	if len(b) < 20 || !bytes.Equal(b[:8], sigMagic[:]) || le.Uint16(b[8:]) != sigVersion {
		return nil, ErrBadSigIndex
	}
	entries := int(le.Uint32(b[12:]))
	nkeys := int(le.Uint32(b[16:]))
	if len(b) != 20+8*nkeys+4*entries {
		return nil, ErrBadSigIndex
	}
	s := &SigIndex{Keys: make([]uint64, nkeys), IDs: make([]uint32, entries)}
	off := 20
	for i := range s.Keys {
		s.Keys[i] = binary.BigEndian.Uint64(b[off:])
		off += 8
	}
	for i := range s.IDs {
		id := le.Uint32(b[off:])
		if int(id) >= nkeys {
			return nil, ErrBadSigIndex
		}
		s.IDs[i] = id
		off += 4
	}
	return s, nil
}
