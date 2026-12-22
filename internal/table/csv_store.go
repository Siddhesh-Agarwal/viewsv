package table

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/siddhesh-agarwal/viewsv/internal/text"
)

type csvStore struct {
	mu     sync.Mutex // guards closed, stickyErr, errSnapshot
	scanMu sync.Mutex // serializes scan state

	in          *input
	cr          *csv.Reader
	delim       rune
	baseOffset  int64
	totalBytes  int64
	displayName string
	isStdin     bool
	noHeader    bool
	rowLimit    RowLimit
	lim         Limits
	header      []string
	ix          *checkpointIndex

	// Scan state, guarded by scanMu.
	nextOffset    int64
	curBlockStart int64
	curRows       [][]string
	curBytes      int
	cols          int
	widths        []int
	publishedRows int
	tailStart     int

	provisionalReady  bool
	provisionalCols   int
	provisionalHeader []string
	provisionalWidths []int

	done        bool
	totalKnown  bool
	closed      bool
	stickyErr   error
	errSnapshot Snapshot
}

func openCSV(in *input, br *bufio.Reader, opts Options, displayName string, isStdin bool) (*csvStore, error) {
	sourceErr := func(err error) error {
		if isStdin {
			return fmt.Errorf("reading stdin: %w", err)
		}
		return fmt.Errorf("%s: %w", displayName, err)
	}

	// Peek for a UTF-8 BOM before constructing the CSV reader so offsets
	// recorded in the checkpoint index are absolute backing-file offsets.
	prefix, err := br.Peek(3)
	if err != nil && err != io.EOF {
		in.Close()
		return nil, sourceErr(err)
	}
	baseOffset := int64(0)
	if len(prefix) == 3 && bytes.Equal(prefix, []byte{0xef, 0xbb, 0xbf}) {
		if _, err := br.Discard(3); err != nil && err != io.EOF {
			in.Close()
			return nil, sourceErr(err)
		}
		baseOffset = 3
	}

	var delim rune
	if opts.Delimiter != 0 {
		delim = opts.Delimiter
	} else if d, ok := delimiterFromFilename(opts.File); ok {
		delim = d
	} else {
		// Peek one byte past the sniffing limit so sniffDelimiter can trim the
		// partial record at the boundary just like the eager resolver.
		sample, err := br.Peek(sniffSampleBytes + 1)
		if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
			in.Close()
			return nil, sourceErr(err)
		}
		delim = sniffDelimiter(sample)
	}

	cr := csv.NewReader(br)
	cr.Comma = delim
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true

	var header []string
	if !opts.NoHeader {
		rec, err := cr.Read()
		if err == io.EOF {
			header = []string{}
		} else if err != nil {
			in.Close()
			return nil, fmt.Errorf("%s: parse CSV: %w", displayName, err)
		} else {
			header = rec
		}
	}

	totalBytes := int64(-1)
	if size, ok := in.Size(); ok {
		totalBytes = size
	}

	s := &csvStore{
		in:            in,
		cr:            cr,
		delim:         delim,
		baseOffset:    baseOffset,
		totalBytes:    totalBytes,
		displayName:   displayName,
		isStdin:       isStdin,
		noHeader:      opts.NoHeader,
		rowLimit:      opts.RowLimit,
		lim:           opts.Limits,
		header:        header,
		ix:            newCheckpointIndex(opts.Limits.CheckpointMemBytes),
		widths:        make([]int, 0),
		curBlockStart: baseOffset,
	}
	s.nextOffset = baseOffset
	if !opts.NoHeader {
		s.nextOffset = baseOffset + cr.InputOffset()
		s.curBlockStart = s.nextOffset
		s.cols = len(header)
		s.widths = make([]int, s.cols)
		for i, cell := range header {
			s.widths[i] = cappedCellWidth(cell)
		}
	}
	if opts.RowLimit.Kind != RowLimitNone && opts.RowLimit.N == 0 {
		if opts.NoHeader {
			rec, err := cr.Read()
			if err != nil && err != io.EOF {
				in.Close()
				return nil, fmt.Errorf("%s: parse CSV: %w", displayName, err)
			}
			if err == nil {
				s.updateMetadata(rec)
			}
			s.nextOffset = baseOffset + cr.InputOffset()
			s.curBlockStart = s.nextOffset
		}
		s.done = true
	}
	return s, nil
}

func cappedCellWidth(cell string) int {
	w := text.DisplayWidth(text.Sanitize(cell))
	if w > maxColWidth {
		w = maxColWidth
	}
	if w < 1 {
		w = 1
	}
	return w
}

func copyStrings(in []string) []string {
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func copyInts(in []int) []int {
	out := make([]int, len(in))
	copy(out, in)
	return out
}

func storeDisplayHeader(header []string, cols int, noHeader bool) []string {
	if cols <= 0 {
		return []string{}
	}
	if noHeader {
		return columnLabels(cols)
	}
	out := make([]string, cols)
	copy(out, header)
	return out
}

func (s *csvStore) updateMetadata(rec []string) {
	if len(rec) > s.cols {
		for c := s.cols; c < len(rec); c++ {
			hw := ""
			if s.noHeader {
				hw = columnLabel(c)
			} else if c < len(s.header) {
				hw = s.header[c]
			}
			s.widths = append(s.widths, cappedCellWidth(hw))
		}
		s.cols = len(rec)
	}
	for j, cell := range rec {
		if w := cappedCellWidth(cell); w > s.widths[j] {
			s.widths[j] = w
		}
	}
}

func (s *csvStore) setProvisionalLocked(rows [][]string) {
	cols := s.cols
	header := storeDisplayHeader(s.header, cols, s.noHeader)
	s.provisionalCols = cols
	s.provisionalHeader = header
	s.provisionalWidths = text.WidthsFor(header, rows, cols, maxColWidth)
	s.provisionalReady = true
}

func (s *csvStore) indexBytesLocked() int64 {
	off := s.baseOffset + s.cr.InputOffset()
	if size, ok := s.in.Size(); ok && off > size {
		off = size
	}
	if off < 0 {
		off = 0
	}
	return off
}

func (s *csvStore) visibleWindowLocked() (start, count int) {
	if s.rowLimit.Kind == RowLimitTail {
		if !s.done {
			return 0, 0
		}
		return s.tailStart, s.publishedRows - s.tailStart
	}
	return 0, s.publishedRows
}

func (s *csvStore) snapshotFinalLocked() Snapshot {
	_, rows := s.visibleWindowLocked()
	return Snapshot{
		Header:       storeDisplayHeader(s.header, s.cols, s.noHeader),
		Cols:         s.cols,
		Widths:       copyInts(s.widths),
		Rows:         rows,
		Indexing:     false,
		IndexedBytes: s.indexBytesLocked(),
		TotalBytes:   s.totalBytes,
	}
}

func (s *csvStore) snapshotTailProgressLocked() Snapshot {
	return Snapshot{
		Header:       storeDisplayHeader(s.header, s.cols, s.noHeader),
		Cols:         s.cols,
		Widths:       copyInts(s.widths),
		Rows:         0,
		Indexing:     true,
		IndexedBytes: s.indexBytesLocked(),
		TotalBytes:   s.totalBytes,
	}
}

func (s *csvStore) snapshotProvisionalLocked() Snapshot {
	return Snapshot{
		Header:       copyStrings(s.provisionalHeader),
		Cols:         s.provisionalCols,
		Widths:       copyInts(s.provisionalWidths),
		Rows:         s.publishedRows,
		Indexing:     true,
		IndexedBytes: s.indexBytesLocked(),
		TotalBytes:   s.totalBytes,
	}
}

func (s *csvStore) wrapScanError(err error) error {
	var pe *csv.ParseError
	if errors.As(err, &pe) {
		return fmt.Errorf("%s: parse CSV: %w", s.displayName, err)
	}
	if s.isStdin {
		return fmt.Errorf("reading stdin: %w", err)
	}
	return fmt.Errorf("%s: %w", s.displayName, err)
}

func (s *csvStore) Scan(maxRows int) ScanResult {
	if maxRows <= 0 {
		return ScanResult{Err: fmt.Errorf("scan: max rows must be positive, got %d", maxRows)}
	}
	s.scanMu.Lock()
	defer s.scanMu.Unlock()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ScanResult{Err: ErrTableStoreClosed}
	}
	if s.stickyErr != nil {
		err := s.stickyErr
		snap := s.errSnapshot
		snap.Header = copyStrings(snap.Header)
		snap.Widths = copyInts(snap.Widths)
		s.mu.Unlock()
		return ScanResult{Snapshot: snap, Err: err}
	}
	if s.done {
		snap := s.snapshotFinalLocked()
		s.mu.Unlock()
		return ScanResult{Snapshot: snap, Done: true}
	}
	s.mu.Unlock()

	var blocks []DataBlock
	var callRows [][]string
	var readErr error
	reachedEOF := false
	rowsRead := 0

	closeBlock := func() error {
		if len(s.curRows) == 0 {
			return nil
		}
		ref := BlockRef{StartRow: s.publishedRows, Rows: len(s.curRows), Offset: s.curBlockStart}
		if err := s.ix.Append(ref); err != nil {
			return err
		}
		blocks = append(blocks, DataBlock{Ref: ref, Rows: s.curRows})
		s.mu.Lock()
		s.publishedRows += ref.Rows
		s.mu.Unlock()
		s.curRows = nil
		s.curBytes = 0
		return nil
	}

	tailMode := s.rowLimit.Kind == RowLimitTail
	headLimit := s.rowLimit.Kind == RowLimitHead
	for rowsRead < maxRows {
		if headLimit && s.publishedRows+len(s.curRows) >= s.rowLimit.N {
			break
		}
		rowStart := s.nextOffset
		rec, err := s.cr.Read()
		if err == io.EOF {
			reachedEOF = true
			break
		}
		end := s.baseOffset + s.cr.InputOffset()
		if err != nil {
			readErr = s.wrapScanError(err)
			break
		}
		delta := int(end - rowStart)
		if delta < 0 {
			delta = 0
		}
		s.nextOffset = end

		if len(s.curRows) > 0 && (len(s.curRows) >= s.lim.BlockMaxRows || s.curBytes+delta > s.lim.BlockMaxBytes) {
			if err := closeBlock(); err != nil {
				readErr = err
				break
			}
		}
		if len(s.curRows) == 0 {
			s.curBlockStart = rowStart
		}

		s.updateMetadata(rec)
		s.curRows = append(s.curRows, rec)
		s.curBytes += delta
		rowsRead++
		if !s.provisionalReady {
			callRows = append(callRows, rec)
		}
		if len(s.curRows) >= s.lim.BlockMaxRows {
			if err := closeBlock(); err != nil {
				readErr = err
				break
			}
		}
	}

	reachedLimit := headLimit && s.publishedRows+len(s.curRows) >= s.rowLimit.N
	if readErr == nil && (reachedEOF || reachedLimit) {
		if err := closeBlock(); err != nil {
			readErr = err
		}
	} else if readErr != nil {
		// Publish rows parsed before the failure.
		if err := closeBlock(); err != nil {
			readErr = fmt.Errorf("%w (closing partial block: %v)", readErr, err)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ScanResult{Blocks: blocks, Err: ErrTableStoreClosed}
	}
	if reachedEOF {
		s.totalKnown = true
	}

	if readErr != nil {
		if !s.provisionalReady {
			s.setProvisionalLocked(callRows)
		}
		snap := s.snapshotProvisionalLocked()
		if tailMode {
			snap.Rows = 0
		}
		snap.Indexing = false
		s.stickyErr = readErr
		s.errSnapshot = snap
		return ScanResult{Blocks: blocks, Snapshot: snap, Err: readErr}
	}

	if reachedEOF || reachedLimit {
		s.done = true
		if tailMode {
			s.tailStart = s.publishedRows - min(s.rowLimit.N, s.publishedRows)
			return ScanResult{Snapshot: s.snapshotFinalLocked(), Done: true}
		}
		return ScanResult{Blocks: blocks, Snapshot: s.snapshotFinalLocked(), Done: true}
	}

	if !s.provisionalReady {
		s.setProvisionalLocked(callRows)
	}
	if tailMode {
		return ScanResult{Snapshot: s.snapshotTailProgressLocked(), Done: false}
	}
	return ScanResult{Blocks: blocks, Snapshot: s.snapshotProvisionalLocked(), Done: false}
}

func (s *csvStore) Delimiter() rune {
	return s.delim
}

func (s *csvStore) Info() Info {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	_, visible := s.visibleWindowLocked()
	total := -1
	if s.totalKnown {
		total = s.publishedRows
	}
	header := storeDisplayHeader(s.header, s.cols, s.noHeader)
	cols := make([]ColumnInfo, len(header))
	for i, name := range header {
		cols[i] = ColumnInfo{Name: name}
	}
	return Info{
		Name:      s.displayName,
		Format:    "CSV",
		Delimiter: s.delim,
		SizeBytes: s.totalBytes,
		Rows:      visible,
		TotalRows: total,
		Cols:      s.cols,
		Indexing:  !s.done,
		Columns:   cols,
	}
}

func (s *csvStore) FormatRow(record []string, cols int) (string, error) {
	cells := make([]string, max(len(record), cols))
	copy(cells, record)
	var b strings.Builder
	w := csv.NewWriter(&b)
	w.Comma = s.delim
	if err := w.Write(cells); err != nil {
		return "", err
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return "", err
	}
	return b.String(), nil
}

func (s *csvStore) LoadBlock(row int) (DataBlock, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return DataBlock{}, ErrTableStoreClosed
	}
	start, count := s.visibleWindowLocked()
	if row < 0 || row >= count {
		s.mu.Unlock()
		return DataBlock{}, fmt.Errorf("row %d: no block", row)
	}
	rawRow := start + row
	s.mu.Unlock()

	ref, ok, err := s.ix.Lookup(rawRow)
	if err != nil {
		return DataBlock{}, err
	}
	if !ok {
		return DataBlock{}, fmt.Errorf("row %d: no block", row)
	}

	const maxSectionBytes = int64(1) << 62
	length := maxSectionBytes
	if size, ok := s.in.Size(); ok && size >= ref.Offset && size-ref.Offset < length {
		length = size - ref.Offset
	}
	sr := io.NewSectionReader(s.in.file, ref.Offset, length)
	r := csv.NewReader(sr)
	r.Comma = s.delim
	r.FieldsPerRecord = -1
	r.LazyQuotes = true

	skip := 0
	if start > ref.StartRow {
		skip = start - ref.StartRow
	}
	rows := make([][]string, 0, ref.Rows-skip)
	sliceOffset := ref.Offset
	for i := 0; i < ref.Rows; i++ {
		if i == skip {
			sliceOffset = ref.Offset + int64(r.InputOffset())
		}
		rec, err := r.Read()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return DataBlock{}, fmt.Errorf("load block at row %d: %w", ref.StartRow, err)
		}
		if i < skip {
			continue
		}
		rows = append(rows, rec)
	}
	displayStart := ref.StartRow + skip - start
	return DataBlock{
		Ref:  BlockRef{StartRow: displayStart, Rows: len(rows), Offset: sliceOffset},
		Rows: rows,
	}, nil
}

func (s *csvStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	ixErr := s.ix.Close()
	inErr := s.in.Close()
	if inErr != nil {
		return inErr
	}
	return ixErr
}
