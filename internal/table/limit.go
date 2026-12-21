package table

import "fmt"

// RowLimitKind selects which end of a table a row limit keeps.
type RowLimitKind int

const (
	RowLimitNone RowLimitKind = iota
	RowLimitHead
	RowLimitTail
)

// RowLimit restricts the data rows exposed by a Store. A zero RowLimit keeps
// all rows. N counts data rows only and must be non-negative.
type RowLimit struct {
	Kind RowLimitKind
	N    int
}

func (l RowLimit) validate() error {
	switch l.Kind {
	case RowLimitNone:
		return nil
	case RowLimitHead, RowLimitTail:
		if l.N < 0 {
			return fmt.Errorf("row limit must be >= 0, got %d", l.N)
		}
		return nil
	default:
		return fmt.Errorf("invalid row limit kind %d", l.Kind)
	}
}

// resolveRowLimit returns the zero-based start row and visible row count for a
// table with total data rows.
func resolveRowLimit(total int, lim RowLimit) (start, count int) {
	switch lim.Kind {
	case RowLimitHead:
		return 0, min(lim.N, total)
	case RowLimitTail:
		count = min(lim.N, total)
		return total - count, count
	default:
		return 0, total
	}
}
