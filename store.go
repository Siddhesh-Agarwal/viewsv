package main

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"sync"
)

type limits struct {
	initialScanRows    int // 128; keep >= blockMaxRows so the first non-EOF scan publishes a block
	scanBatchRows      int // 512
	blockMaxRows       int // 128
	blockMaxBytes      int // 1 << 20
	cacheBytes         int // 16 << 20
	checkpointMemBytes int // 1 << 20
	hitMemBytes        int // 1 << 20
}

func defaultLimits() limits {
	return limits{
		initialScanRows:    128,
		scanBatchRows:      512,
		blockMaxRows:       128,
		blockMaxBytes:      1 << 20,
		cacheBytes:         16 << 20,
		checkpointMemBytes: 1 << 20,
		hitMemBytes:        1 << 20,
	}
}

type tableOptions struct {
	file      string // path; empty means stdin
	filename  string // display name for errors
	delimiter rune   // explicit override or 0
	noHeader  bool
	limits    limits
	stdin     io.Reader // nil means os.Stdin
}

type tableSnapshot struct {
	Header       []string // display header padded/generated for Cols
	Cols         int
	Widths       []int
	Rows         int // published known rows; exact when Indexing is false
	Indexing     bool
	IndexedBytes int64
	TotalBytes   int64 // -1 when unknown (stdin)
}

type dataBlock struct {
	Ref  blockRef
	Rows [][]string // raw records; missing fields read as empty
}

type scanResult struct {
	Blocks   []dataBlock // blocks completed during this scan call
	Snapshot tableSnapshot
	Done     bool
	Err      error
}

var errTableStoreClosed = errors.New("table store closed")

type tableStore struct {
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
	lim         limits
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

	provisionalReady  bool
	provisionalCols   int
	provisionalHeader []string
	provisionalWidths []int

	done        bool
	closed      bool
	stickyErr   error
	errSnapshot tableSnapshot
}

func openTable(opts tableOptions) (*tableStore, error) {
	displayName := opts.filename
	if displayName == "" {
		if opts.file != "" {
			displayName = opts.file
		} else {
			displayName = "<stdin>"
		}
	}
	isStdin := opts.file == ""

	var in *input
	var err error
	if isStdin {
		in, err = newStdinInput(opts.stdin)
	} else {
		in, err = openFileInput(opts.file)
	}
	if err != nil {
		return nil, err
	}

	sourceErr := func(err error) error {
		if isStdin {
			return fmt.Errorf("reading stdin: %w", err)
		}
		return fmt.Errorf("%s: %w", displayName, err)
	}

	// Peek for a UTF-8 BOM before constructing the CSV reader so offsets
	// recorded in the checkpoint index are absolute backing-file offsets.
	br := bufio.NewReaderSize(in.stream, sniffSampleBytes+1)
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
	if opts.delimiter != 0 {
		delim = opts.delimiter
	} else if d, ok := delimiterFromFilename(opts.file); ok {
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
	if !opts.noHeader {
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

	s := &tableStore{
		in:            in,
		cr:            cr,
		delim:         delim,
		baseOffset:    baseOffset,
		totalBytes:    totalBytes,
		displayName:   displayName,
		isStdin:       isStdin,
		noHeader:      opts.noHeader,
		lim:           opts.limits,
		header:        header,
		ix:            newCheckpointIndex(opts.limits.checkpointMemBytes),
		widths:        make([]int, 0),
		curBlockStart: baseOffset,
	}
	s.nextOffset = baseOffset
	if !opts.noHeader {
		s.nextOffset = baseOffset + cr.InputOffset()
		s.curBlockStart = s.nextOffset
		s.cols = len(header)
		s.widths = make([]int, s.cols)
		for i, cell := range header {
			s.widths[i] = cappedCellWidth(cell)
		}
	}
	return s, nil
}

func cappedCellWidth(cell string) int {
	w := displayWidth(sanitize(cell))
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

func (s *tableStore) updateMetadata(rec []string) {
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

func (s *tableStore) setProvisionalLocked(rows [][]string) {
	cols := s.cols
	header := storeDisplayHeader(s.header, cols, s.noHeader)
	s.provisionalCols = cols
	s.provisionalHeader = header
	s.provisionalWidths = widthsFor(header, rows, cols, maxColWidth)
	s.provisionalReady = true
}

func (s *tableStore) indexBytesLocked() int64 {
	off := s.baseOffset + s.cr.InputOffset()
	if size, ok := s.in.Size(); ok && off > size {
		off = size
	}
	if off < 0 {
		off = 0
	}
	return off
}

func (s *tableStore) snapshotFinalLocked() tableSnapshot {
	snap := tableSnapshot{
		Header:       storeDisplayHeader(s.header, s.cols, s.noHeader),
		Cols:         s.cols,
		Widths:       copyInts(s.widths),
		Rows:         s.publishedRows,
		Indexing:     false,
		IndexedBytes: s.indexBytesLocked(),
		TotalBytes:   s.totalBytes,
	}
	return snap
}

func (s *tableStore) snapshotProvisionalLocked() tableSnapshot {
	return tableSnapshot{
		Header:       copyStrings(s.provisionalHeader),
		Cols:         s.provisionalCols,
		Widths:       copyInts(s.provisionalWidths),
		Rows:         s.publishedRows,
		Indexing:     true,
		IndexedBytes: s.indexBytesLocked(),
		TotalBytes:   s.totalBytes,
	}
}

func (s *tableStore) wrapScanError(err error) error {
	var pe *csv.ParseError
	if errors.As(err, &pe) {
		return fmt.Errorf("%s: parse CSV: %w", s.displayName, err)
	}
	if s.isStdin {
		return fmt.Errorf("reading stdin: %w", err)
	}
	return fmt.Errorf("%s: %w", s.displayName, err)
}

func (s *tableStore) scan(maxRows int) scanResult {
	if maxRows <= 0 {
		return scanResult{Err: fmt.Errorf("scan: max rows must be positive, got %d", maxRows)}
	}
	s.scanMu.Lock()
	defer s.scanMu.Unlock()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return scanResult{Err: errTableStoreClosed}
	}
	if s.stickyErr != nil {
		err := s.stickyErr
		snap := s.errSnapshot
		snap.Header = copyStrings(snap.Header)
		snap.Widths = copyInts(snap.Widths)
		s.mu.Unlock()
		return scanResult{Snapshot: snap, Err: err}
	}
	if s.done {
		snap := s.snapshotFinalLocked()
		s.mu.Unlock()
		return scanResult{Snapshot: snap, Done: true}
	}
	s.mu.Unlock()

	var blocks []dataBlock
	var callRows [][]string
	var readErr error
	reachedEOF := false
	rowsRead := 0

	closeBlock := func() error {
		if len(s.curRows) == 0 {
			return nil
		}
		ref := blockRef{StartRow: s.publishedRows, Rows: len(s.curRows), Offset: s.curBlockStart}
		if err := s.ix.append(ref); err != nil {
			return err
		}
		blocks = append(blocks, dataBlock{Ref: ref, Rows: s.curRows})
		s.publishedRows += ref.Rows
		s.curRows = nil
		s.curBytes = 0
		return nil
	}

	for rowsRead < maxRows {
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

		if len(s.curRows) > 0 && (len(s.curRows) >= s.lim.blockMaxRows || s.curBytes+delta > s.lim.blockMaxBytes) {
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
		if len(s.curRows) >= s.lim.blockMaxRows {
			if err := closeBlock(); err != nil {
				readErr = err
				break
			}
		}
	}

	if readErr == nil && reachedEOF {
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
		return scanResult{Blocks: blocks, Err: errTableStoreClosed}
	}

	if readErr != nil {
		if !s.provisionalReady {
			s.setProvisionalLocked(callRows)
		}
		snap := s.snapshotProvisionalLocked()
		snap.Indexing = false
		s.stickyErr = readErr
		s.errSnapshot = snap
		return scanResult{Blocks: blocks, Snapshot: snap, Err: readErr}
	}

	if reachedEOF {
		s.done = true
		return scanResult{Blocks: blocks, Snapshot: s.snapshotFinalLocked(), Done: true}
	}

	if !s.provisionalReady {
		s.setProvisionalLocked(callRows)
	}
	return scanResult{Blocks: blocks, Snapshot: s.snapshotProvisionalLocked(), Done: false}
}

func (s *tableStore) loadBlock(row int) (dataBlock, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return dataBlock{}, errTableStoreClosed
	}
	s.mu.Unlock()

	ref, ok, err := s.ix.lookup(row)
	if err != nil {
		return dataBlock{}, err
	}
	if !ok {
		return dataBlock{}, fmt.Errorf("row %d: no block", row)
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

	rows := make([][]string, 0, ref.Rows)
	for i := 0; i < ref.Rows; i++ {
		rec, err := r.Read()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return dataBlock{}, fmt.Errorf("load block at row %d: %w", ref.StartRow, err)
		}
		rows = append(rows, rec)
	}
	return dataBlock{Ref: ref, Rows: rows}, nil
}

func (s *tableStore) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	ixErr := s.ix.close()
	inErr := s.in.Close()
	if inErr != nil {
		return inErr
	}
	return ixErr
}
