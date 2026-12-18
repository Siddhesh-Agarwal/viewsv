package table

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
)

const hitRecordSize = 16 // little-endian int64 row, col

var errHitListClosed = errors.New("hit list closed")

// HitList stores match positions in memory up to memLimit bytes of records,
// then spills them to an unlinked temp file and binary-searches it with ReadAt.
type HitList struct {
	mu       sync.Mutex
	memLimit int
	entries  []Pos
	spill    *tempFile
	countN   int
	closed   bool
}

func NewHitList(memLimit int) *HitList {
	return &HitList{memLimit: memLimit}
}

func encodeHit(dst []byte, pos Pos) {
	binary.LittleEndian.PutUint64(dst[0:8], uint64(int64(pos.Row)))
	binary.LittleEndian.PutUint64(dst[8:16], uint64(int64(pos.Col)))
}

func decodeHit(src []byte) Pos {
	return Pos{
		Row: int(int64(binary.LittleEndian.Uint64(src[0:8]))),
		Col: int(int64(binary.LittleEndian.Uint64(src[8:16]))),
	}
}

func (h *HitList) writeRecord(f *tempFile, idx int, pos Pos) error {
	var buf [hitRecordSize]byte
	encodeHit(buf[:], pos)
	if _, err := f.WriteAt(buf[:], int64(idx)*hitRecordSize); err != nil {
		return fmt.Errorf("write hit record %d: %w", idx, err)
	}
	return nil
}

// posAt returns the hit at index i. Callers must hold h.mu.
func (h *HitList) posAt(i int) (Pos, error) {
	if h.spill == nil {
		return h.entries[i], nil
	}
	var buf [hitRecordSize]byte
	if _, err := h.spill.ReadAt(buf[:], int64(i)*hitRecordSize); err != nil {
		return Pos{}, fmt.Errorf("read hit record %d: %w", i, err)
	}
	return decodeHit(buf[:]), nil
}

func (h *HitList) Append(pos Pos) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return errHitListClosed
	}
	if h.spill == nil && (len(h.entries)+1)*hitRecordSize <= h.memLimit {
		h.entries = append(h.entries, pos)
		h.countN++
		return nil
	}
	if h.spill == nil {
		tf, err := newTempFile("viewsv-hits-*")
		if err != nil {
			return err
		}
		for i, old := range h.entries {
			if err := h.writeRecord(tf, i, old); err != nil {
				tf.Close()
				return err
			}
		}
		h.spill = tf
		h.entries = nil
	}
	if err := h.writeRecord(h.spill, h.countN, pos); err != nil {
		return err
	}
	h.countN++
	return nil
}

func (h *HitList) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.countN
}

func (h *HitList) InMemory() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.spill == nil
}

func posLess(a, b Pos) bool {
	return a.Row < b.Row || (a.Row == b.Row && a.Col < b.Col)
}

// lowerBound returns the first index whose position is >= target.
// Callers must hold h.mu.
func (h *HitList) lowerBound(target Pos) (int, error) {
	lo, hi := 0, h.countN
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		p, err := h.posAt(mid)
		if err != nil {
			return 0, err
		}
		if posLess(p, target) {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo, nil
}

// upperBound returns the first index whose position is > target.
// Callers must hold h.mu.
func (h *HitList) upperBound(target Pos) (int, error) {
	lo, hi := 0, h.countN
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		p, err := h.posAt(mid)
		if err != nil {
			return 0, err
		}
		if posLess(target, p) {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return lo, nil
}

// lowerBoundRow returns the first index whose row is >= row.
// Callers must hold h.mu.
func (h *HitList) lowerBoundRow(row int) (int, error) {
	lo, hi := 0, h.countN
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		p, err := h.posAt(mid)
		if err != nil {
			return 0, err
		}
		if p.Row < row {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo, nil
}

// firstFrom returns the first hit at or after (row, col), wrapping to the first.
func (h *HitList) FirstFrom(row, col int) (Pos, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return Pos{}, false, errHitListClosed
	}
	if h.countN == 0 {
		return Pos{}, false, nil
	}
	idx, err := h.lowerBound(Pos{Row: row, Col: col})
	if err != nil {
		return Pos{}, false, err
	}
	if idx >= h.countN {
		idx = 0
	}
	p, err := h.posAt(idx)
	if err != nil {
		return Pos{}, false, err
	}
	return p, true, nil
}

// nextFrom returns the first hit strictly after (row, col), wrapping to the first.
func (h *HitList) NextFrom(row, col int) (Pos, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return Pos{}, false, errHitListClosed
	}
	if h.countN == 0 {
		return Pos{}, false, nil
	}
	idx, err := h.upperBound(Pos{Row: row, Col: col})
	if err != nil {
		return Pos{}, false, err
	}
	if idx >= h.countN {
		idx = 0
	}
	p, err := h.posAt(idx)
	if err != nil {
		return Pos{}, false, err
	}
	return p, true, nil
}

// prevFrom returns the last hit strictly before (row, col), wrapping to the last.
func (h *HitList) PrevFrom(row, col int) (Pos, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return Pos{}, false, errHitListClosed
	}
	if h.countN == 0 {
		return Pos{}, false, nil
	}
	idx, err := h.lowerBound(Pos{Row: row, Col: col})
	if err != nil {
		return Pos{}, false, err
	}
	idx--
	if idx < 0 {
		idx = h.countN - 1
	}
	p, err := h.posAt(idx)
	if err != nil {
		return Pos{}, false, err
	}
	return p, true, nil
}

// flagsForRows returns all hits with startRow <= Row < endRow.
func (h *HitList) FlagsForRows(startRow, endRow int) (map[Pos]struct{}, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, errHitListClosed
	}
	if startRow >= endRow || h.countN == 0 {
		return nil, nil
	}
	idx, err := h.lowerBoundRow(startRow)
	if err != nil {
		return nil, err
	}
	var out map[Pos]struct{}
	for i := idx; i < h.countN; i++ {
		p, err := h.posAt(i)
		if err != nil {
			return nil, err
		}
		if p.Row >= endRow {
			break
		}
		if out == nil {
			out = make(map[Pos]struct{})
		}
		out[p] = struct{}{}
	}
	return out, nil
}

func (h *HitList) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil
	}
	h.closed = true
	if h.spill != nil {
		return h.spill.Close()
	}
	return nil
}
