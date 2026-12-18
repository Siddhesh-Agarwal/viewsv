package table

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// BlockRef points at a sparse checkpoint block: Rows records starting at
// StartRow, whose first record lives at Offset in the backing file.
type BlockRef struct {
	StartRow int
	Rows     int
	Offset   int64 // absolute byte offset in backing file at block's first record
}

const blockRefRecordSize = 24 // little-endian int64 startRow, rows, offset

var errCheckpointIndexClosed = errors.New("checkpoint index closed")

// checkpointIndex keeps blockRefs in memory up to memLimit bytes of records,
// then spills them to an unlinked temp file and binary-searches it with ReadAt.
type checkpointIndex struct {
	mu       sync.Mutex
	memLimit int
	entries  []BlockRef
	spill    *tempFile
	countN   int
	closed   bool
}

func newCheckpointIndex(memLimit int) *checkpointIndex {
	return &checkpointIndex{memLimit: memLimit}
}

func encodeBlockRef(dst []byte, ref BlockRef) {
	binary.LittleEndian.PutUint64(dst[0:8], uint64(int64(ref.StartRow)))
	binary.LittleEndian.PutUint64(dst[8:16], uint64(int64(ref.Rows)))
	binary.LittleEndian.PutUint64(dst[16:24], uint64(ref.Offset))
}

func decodeBlockRef(src []byte) BlockRef {
	return BlockRef{
		StartRow: int(int64(binary.LittleEndian.Uint64(src[0:8]))),
		Rows:     int(int64(binary.LittleEndian.Uint64(src[8:16]))),
		Offset:   int64(binary.LittleEndian.Uint64(src[16:24])),
	}
}

func (ix *checkpointIndex) writeRecord(f *tempFile, idx int, ref BlockRef) error {
	var buf [blockRefRecordSize]byte
	encodeBlockRef(buf[:], ref)
	if _, err := f.WriteAt(buf[:], int64(idx)*blockRefRecordSize); err != nil {
		return fmt.Errorf("write checkpoint index record %d: %w", idx, err)
	}
	return nil
}

func (ix *checkpointIndex) readRecord(idx int) (BlockRef, error) {
	var buf [blockRefRecordSize]byte
	if _, err := ix.spill.ReadAt(buf[:], int64(idx)*blockRefRecordSize); err != nil {
		return BlockRef{}, fmt.Errorf("read checkpoint index record %d: %w", idx, err)
	}
	return decodeBlockRef(buf[:]), nil
}

func (ix *checkpointIndex) Append(ref BlockRef) error {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ix.closed {
		return errCheckpointIndexClosed
	}
	if ix.spill == nil && (len(ix.entries)+1)*blockRefRecordSize <= ix.memLimit {
		ix.entries = append(ix.entries, ref)
		ix.countN++
		return nil
	}
	if ix.spill == nil {
		tf, err := newTempFile("viewsv-index-*")
		if err != nil {
			return err
		}
		for i, old := range ix.entries {
			if err := ix.writeRecord(tf, i, old); err != nil {
				tf.Close()
				return err
			}
		}
		ix.spill = tf
		ix.entries = nil
	}
	if err := ix.writeRecord(ix.spill, ix.countN, ref); err != nil {
		return err
	}
	ix.countN++
	return nil
}

func (ix *checkpointIndex) Lookup(row int) (BlockRef, bool, error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ix.closed {
		return BlockRef{}, false, errCheckpointIndexClosed
	}
	if ix.countN == 0 {
		return BlockRef{}, false, nil
	}
	if ix.spill == nil {
		i := sort.Search(len(ix.entries), func(i int) bool {
			return ix.entries[i].StartRow > row
		}) - 1
		if i < 0 {
			return BlockRef{}, false, nil
		}
		ref := ix.entries[i]
		if row >= ref.StartRow+ref.Rows {
			return BlockRef{}, false, nil
		}
		return ref, true, nil
	}
	lo, hi := 0, ix.countN
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		ref, err := ix.readRecord(mid)
		if err != nil {
			return BlockRef{}, false, err
		}
		if ref.StartRow <= row {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	idx := lo - 1
	if idx < 0 {
		return BlockRef{}, false, nil
	}
	ref, err := ix.readRecord(idx)
	if err != nil {
		return BlockRef{}, false, err
	}
	if row >= ref.StartRow+ref.Rows {
		return BlockRef{}, false, nil
	}
	return ref, true, nil
}

func (ix *checkpointIndex) Count() int {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.countN
}

func (ix *checkpointIndex) Close() error {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ix.closed {
		return nil
	}
	ix.closed = true
	if ix.spill != nil {
		return ix.spill.Close()
	}
	return nil
}
