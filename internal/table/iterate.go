package table

import "fmt"

// IterateRows calls fn for each visible row index in [start, end), loading
// blocks on demand. Records may be shorter than the table's column count.
// Iteration stops at the first error from LoadBlock or fn.
func (s *Store) IterateRows(start, end int, fn func(row int, record []string) error) error {
	if start < 0 || end < start {
		return fmt.Errorf("rows %d-%d: invalid range", start, end)
	}
	for r := start; r < end; {
		b, err := s.LoadBlock(r)
		if err != nil {
			return err
		}
		blockStart := b.Ref.StartRow
		blockEnd := blockStart + b.Ref.Rows
		if b.Ref.Rows <= 0 || b.Ref.Rows > len(b.Rows) || r < blockStart || r >= blockEnd {
			return fmt.Errorf("load block at row %d: unexpected block bounds [%d,%d)", r, blockStart, blockEnd)
		}
		for i := r - blockStart; i < b.Ref.Rows && i < len(b.Rows); i++ {
			row := blockStart + i
			if row >= end {
				break
			}
			if err := fn(row, b.Rows[i]); err != nil {
				return err
			}
		}
		r = blockEnd
	}
	return nil
}
