package table

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/parquet-go/parquet-go"
	pqformat "github.com/parquet-go/parquet-go/format"
)

type parquetStore struct {
	mu sync.Mutex

	in          *input
	displayName string

	header      []string
	cols        int
	totalRows   int
	startRow    int
	visibleRows int
	widths      []int
	formatters  []func(parquet.Value) string
	rowGroups   []parquetRowGroup
	info        Info

	done   bool
	closed bool
}

type parquetRowGroup struct {
	startRow  int
	rows      int
	blockRows int
	group     parquet.RowGroup
}

func openParquet(in *input, displayName string, lim Limits, rowLimit RowLimit) (*parquetStore, error) {
	size, ok := in.Size()
	if !ok || size < 0 {
		return nil, fmt.Errorf("%s: cannot read Parquet input size", displayName)
	}
	f, err := parquet.OpenFile(in.file, size)
	if err != nil {
		return nil, fmt.Errorf("%s: open Parquet: %w", displayName, err)
	}

	root := f.Root()
	if root == nil {
		return nil, fmt.Errorf("%s: open Parquet: missing root schema", displayName)
	}
	columns := root.Columns()
	header := make([]string, 0, len(columns))
	formatters := make([]func(parquet.Value) string, 0, len(columns))
	for _, col := range columns {
		name := col.Name()
		if !col.Leaf() {
			return nil, fmt.Errorf("%s: unsupported Parquet schema: column %q is nested; viewsv supports flat scalar columns only", displayName, name)
		}
		if col.Repeated() || col.MaxRepetitionLevel() > 0 {
			return nil, fmt.Errorf("%s: unsupported Parquet schema: column %q is repeated; viewsv supports flat scalar columns only", displayName, name)
		}
		header = append(header, name)
		formatters = append(formatters, newParquetFormatter(col.Type()))
	}

	maxInt := int(^uint(0) >> 1)
	totalRows64 := f.NumRows()
	if totalRows64 < 0 || totalRows64 > int64(maxInt) {
		return nil, fmt.Errorf("%s: invalid Parquet row count %d", displayName, totalRows64)
	}
	totalRows := int(totalRows64)

	blockRows := lim.BlockMaxRows
	if blockRows <= 0 {
		blockRows = DefaultLimits().BlockMaxRows
	}
	groupRows := 0
	rowGroups := make([]parquetRowGroup, 0, len(f.RowGroups()))
	for _, rg := range f.RowGroups() {
		n64 := rg.NumRows()
		if n64 < 0 || n64 > int64(maxInt-groupRows) {
			return nil, fmt.Errorf("%s: invalid Parquet row group row count %d", displayName, n64)
		}
		n := int(n64)
		if n == 0 {
			continue
		}
		rowGroups = append(rowGroups, parquetRowGroup{
			startRow:  groupRows,
			rows:      n,
			blockRows: blockRows,
			group:     rg,
		})
		groupRows += n
	}
	if groupRows != totalRows {
		return nil, fmt.Errorf("%s: Parquet row groups contain %d rows, footer reports %d", displayName, groupRows, totalRows)
	}

	widths := make([]int, len(header))
	for i, name := range header {
		widths[i] = cappedCellWidth(name)
	}

	startRow, visibleRows := resolveRowLimit(totalRows, rowLimit)
	return &parquetStore{
		in:          in,
		displayName: displayName,
		header:      header,
		cols:        len(header),
		totalRows:   totalRows,
		startRow:    startRow,
		visibleRows: visibleRows,
		widths:      widths,
		formatters:  formatters,
		rowGroups:   rowGroups,
		info:        buildParquetInfo(displayName, size, totalRows, visibleRows, root.Columns(), f.Metadata()),
	}, nil
}

func (s *parquetStore) snapshot() Snapshot {
	totalBytes, _ := s.in.Size()
	return Snapshot{
		Header:       copyStrings(s.header),
		Cols:         s.cols,
		Widths:       copyInts(s.widths),
		Rows:         s.visibleRows,
		Indexing:     false,
		IndexedBytes: totalBytes,
		TotalBytes:   totalBytes,
	}
}

func (s *parquetStore) Scan(maxRows int) ScanResult {
	if maxRows <= 0 {
		return ScanResult{Err: fmt.Errorf("scan: max rows must be positive, got %d", maxRows)}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ScanResult{Err: ErrTableStoreClosed}
	}
	if s.done {
		return ScanResult{Snapshot: s.snapshot(), Done: true}
	}
	s.done = true
	return ScanResult{Snapshot: s.snapshot(), Done: true}
}

func (s *parquetStore) findRowGroup(row int) (int, bool) {
	lo, hi := 0, len(s.rowGroups)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		rg := s.rowGroups[mid]
		if rg.startRow+rg.rows <= row {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo >= len(s.rowGroups) {
		return 0, false
	}
	rg := s.rowGroups[lo]
	if row < rg.startRow {
		return 0, false
	}
	return lo, true
}

func (s *parquetStore) LoadBlock(row int) (DataBlock, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return DataBlock{}, ErrTableStoreClosed
	}
	startRow := s.startRow
	visibleRows := s.visibleRows
	totalRows := s.totalRows
	s.mu.Unlock()

	if row < 0 || row >= visibleRows {
		return DataBlock{}, fmt.Errorf("row %d: no block", row)
	}
	rawRow := startRow + row
	if rawRow < 0 || rawRow >= totalRows {
		return DataBlock{}, fmt.Errorf("row %d: no block", row)
	}
	idx, ok := s.findRowGroup(rawRow)
	if !ok {
		return DataBlock{}, fmt.Errorf("row %d: no block", row)
	}
	rg := s.rowGroups[idx]
	blockRows := rg.blockRows
	if blockRows <= 0 {
		blockRows = rg.rows
	}
	local := rawRow - rg.startRow
	blockStart := rg.startRow + (local/blockRows)*blockRows
	blockEnd := min(blockStart+blockRows, rg.startRow+rg.rows)
	rawFrom := max(blockStart, startRow)
	rawTo := min(blockEnd, startRow+visibleRows)
	if rawFrom >= rawTo {
		return DataBlock{}, fmt.Errorf("row %d: no block", row)
	}

	count := rawTo - rawFrom
	rows := make([][]string, 0, count)
	err := readParquetRows(rg.group, int64(rawFrom-rg.startRow), count, func(parquetRow parquet.Row) error {
		rows = append(rows, s.formatRow(parquetRow))
		return nil
	})
	if err != nil {
		return DataBlock{}, fmt.Errorf("%s: load block at row %d: %w", s.displayName, rawFrom, err)
	}
	widths := make([]int, s.cols)
	copy(widths, s.widths)
	for _, rec := range rows {
		for c, cell := range rec {
			if c < len(widths) {
				if w := cappedCellWidth(cell); w > widths[c] {
					widths[c] = w
				}
			}
		}
	}
	return DataBlock{
		Ref:    BlockRef{StartRow: rawFrom - startRow, Rows: len(rows)},
		Rows:   rows,
		Widths: widths,
	}, nil
}

func (s *parquetStore) Info() Info {
	return s.info
}

func (s *parquetStore) FormatRow(record []string, cols int) (string, error) {
	cells := make([]string, max(len(record), cols))
	copy(cells, record)
	return strings.Join(cells, "\t") + "\n", nil
}

func (s *parquetStore) search(ctx context.Context, query string, col int, regex bool, memLimit int) (*HitList, error) {
	if query == "" {
		return NewHitList(memLimit), nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	match, err := newCellMatcher(query, regex)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrTableStoreClosed
	}
	if !s.done {
		s.mu.Unlock()
		return nil, fmt.Errorf("search: table scan not complete")
	}
	rowGroups := append([]parquetRowGroup(nil), s.rowGroups...)
	winStart := s.startRow
	winEnd := s.startRow + s.visibleRows
	expectedRows := s.visibleRows
	s.mu.Unlock()

	if expectedRows == 0 {
		return NewHitList(memLimit), nil
	}

	hits := NewHitList(memLimit)
	seenRows := 0
	for _, rg := range rowGroups {
		from := max(rg.startRow, winStart)
		to := min(rg.startRow+rg.rows, winEnd)
		if from >= to {
			continue
		}
		if err := ctx.Err(); err != nil {
			hits.Close()
			return nil, err
		}
		row := from - winStart
		count := to - from
		readRows := 0
		err := readParquetRows(rg.group, int64(from-rg.startRow), count, func(parquetRow parquet.Row) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			cells := s.formatRow(parquetRow)
			for c, value := range cells {
				if col >= 0 && c != col {
					continue
				}
				if match(value) {
					if err := hits.Append(Pos{Row: row, Col: c}); err != nil {
						return err
					}
				}
			}
			row++
			readRows++
			return nil
		})
		if err != nil {
			hits.Close()
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			return nil, fmt.Errorf("%s: read Parquet: %w", s.displayName, err)
		}
		if readRows != count {
			hits.Close()
			return nil, fmt.Errorf("%s: read Parquet: %w", s.displayName, io.ErrUnexpectedEOF)
		}
		seenRows += readRows
	}
	if seenRows != expectedRows {
		hits.Close()
		return nil, fmt.Errorf("%s: read Parquet: %w", s.displayName, io.ErrUnexpectedEOF)
	}
	return hits, nil
}

func (s *parquetStore) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	return s.in.Close()
}

func (s *parquetStore) formatRow(row parquet.Row) []string {
	cells := make([]string, s.cols)
	for _, value := range row {
		c := value.Column()
		if c < 0 || c >= len(cells) {
			continue
		}
		if value.IsNull() {
			continue
		}
		cells[c] = s.formatters[c](value)
	}
	return cells
}

func readParquetRows(rg parquet.RowGroup, start int64, count int, fn func(parquet.Row) error) error {
	if count <= 0 {
		return nil
	}
	rows := rg.Rows()
	defer rows.Close()
	if start > 0 {
		if err := rows.SeekToRow(start); err != nil {
			return err
		}
	}
	const batchSize = 64
	buf := make([]parquet.Row, min(count, batchSize))
	read := 0
	for read < count {
		want := min(len(buf), count-read)
		n, err := rows.ReadRows(buf[:want])
		for i := 0; i < n; i++ {
			if cbErr := fn(buf[i]); cbErr != nil {
				return cbErr
			}
		}
		read += n
		if err != nil {
			if err == io.EOF {
				if read < count {
					return io.ErrUnexpectedEOF
				}
				return nil
			}
			return err
		}
		if n == 0 {
			return io.ErrNoProgress
		}
	}
	return nil
}

func newParquetFormatter(typ parquet.Type) func(parquet.Value) string {
	logical := typ.LogicalType()
	return func(value parquet.Value) string {
		if value.IsNull() {
			return ""
		}
		return formatParquetValue(value, logical)
	}
}

func formatParquetValue(value parquet.Value, logical *pqformat.LogicalType) string {
	if logical != nil {
		switch {
		case logical.Date != nil && value.Kind() == parquet.Int32:
			return formatParquetDate(value.Int32())
		case logical.Time != nil:
			return formatParquetTime(value, logical.Time.Unit)
		case logical.Timestamp != nil && value.Kind() == parquet.Int64:
			return formatParquetTimestamp(value.Int64(), logical.Timestamp)
		case logical.Decimal != nil:
			return formatParquetDecimal(value, logical.Decimal.Scale)
		case logical.UUID != nil && (value.Kind() == parquet.FixedLenByteArray || value.Kind() == parquet.ByteArray):
			return formatParquetUUID(value.ByteArray())
		case logical.Integer != nil:
			return formatParquetInteger(value, logical.Integer)
		case logical.Bson != nil:
			return formatParquetBytes(value.ByteArray(), false)
		}
	}

	switch value.Kind() {
	case parquet.Boolean:
		return strconv.FormatBool(value.Boolean())
	case parquet.Int32:
		return strconv.FormatInt(int64(value.Int32()), 10)
	case parquet.Int64:
		return strconv.FormatInt(value.Int64(), 10)
	case parquet.Float:
		return strconv.FormatFloat(float64(value.Float()), 'g', -1, 32)
	case parquet.Double:
		return strconv.FormatFloat(value.Double(), 'g', -1, 64)
	case parquet.ByteArray, parquet.FixedLenByteArray:
		return formatParquetBytes(value.ByteArray(), true)
	default:
		return value.String()
	}
}

func formatParquetDate(days int32) string {
	return time.Unix(int64(days)*86400, 0).UTC().Format("2006-01-02")
}

func formatParquetTime(value parquet.Value, unit pqformat.TimeUnit) string {
	var nanos int64
	switch {
	case unit.Millis != nil:
		nanos = int64(value.Int32()) * int64(time.Millisecond)
	case unit.Micros != nil:
		nanos = value.Int64() * int64(time.Microsecond)
	case unit.Nanos != nil:
		nanos = value.Int64()
	default:
		nanos = value.Int64()
	}
	return time.Unix(0, nanos).UTC().Format("15:04:05.999999999")
}

func formatParquetTimestamp(value int64, ts *pqformat.TimestampType) string {
	var t time.Time
	switch {
	case ts.Unit.Millis != nil:
		t = time.Unix(value/1e3, (value%1e3)*int64(time.Millisecond)).UTC()
	case ts.Unit.Micros != nil:
		t = time.Unix(value/1e6, (value%1e6)*int64(time.Microsecond)).UTC()
	case ts.Unit.Nanos != nil:
		t = time.Unix(value/1e9, value%1e9).UTC()
	default:
		t = time.Unix(value/1e3, (value%1e3)*int64(time.Millisecond)).UTC()
	}
	if ts.IsAdjustedToUTC {
		return t.Format("2006-01-02T15:04:05.999999999Z07:00")
	}
	return t.Format("2006-01-02T15:04:05.999999999")
}

func formatParquetDecimal(value parquet.Value, scale int32) string {
	var unscaled *big.Int
	switch value.Kind() {
	case parquet.Int32:
		unscaled = big.NewInt(int64(value.Int32()))
	case parquet.Int64:
		unscaled = big.NewInt(value.Int64())
	case parquet.ByteArray, parquet.FixedLenByteArray:
		unscaled = twosComplementBigInt(value.ByteArray())
	default:
		return value.String()
	}
	negative := unscaled.Sign() < 0
	if negative {
		unscaled = new(big.Int).Neg(unscaled)
	}
	digits := unscaled.String()
	var out string
	switch {
	case scale < 0:
		out = digits + strings.Repeat("0", int(-scale))
	case scale == 0:
		out = digits
	case len(digits) <= int(scale):
		out = "0." + strings.Repeat("0", int(scale)-len(digits)) + digits
	default:
		cut := len(digits) - int(scale)
		out = digits[:cut] + "." + digits[cut:]
	}
	if negative {
		return "-" + out
	}
	return out
}

func twosComplementBigInt(b []byte) *big.Int {
	if len(b) == 0 {
		return big.NewInt(0)
	}
	if b[0]&0x80 == 0 {
		return new(big.Int).SetBytes(b)
	}
	inv := make([]byte, len(b))
	for i := range b {
		inv[i] = ^b[i]
	}
	v := new(big.Int).SetBytes(inv)
	v.Add(v, big.NewInt(1))
	return v.Neg(v)
}

func formatParquetInteger(value parquet.Value, typ *pqformat.IntType) string {
	if typ.IsSigned {
		if value.Kind() == parquet.Int32 {
			return strconv.FormatInt(int64(value.Int32()), 10)
		}
		return strconv.FormatInt(value.Int64(), 10)
	}
	var raw uint64
	if value.Kind() == parquet.Int32 {
		raw = uint64(uint32(value.Int32()))
	} else {
		raw = uint64(value.Int64())
	}
	if typ.BitWidth > 0 && typ.BitWidth < 64 {
		raw &= (uint64(1) << uint(typ.BitWidth)) - 1
	}
	return strconv.FormatUint(raw, 10)
}

func formatParquetUUID(b []byte) string {
	if len(b) != 16 {
		return formatParquetBytes(b, false)
	}
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func formatParquetBytes(b []byte, allowText bool) string {
	if allowText && utf8.Valid(b) {
		return string(b)
	}
	if len(b) == 0 {
		return ""
	}
	return "0x" + hex.EncodeToString(b)
}
