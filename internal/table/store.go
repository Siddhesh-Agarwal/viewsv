package table

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/siddhesh-agarwal/viewsv/internal/text"
)

const maxColWidth = 40

type Limits struct {
	InitialScanRows    int // 128; keep >= BlockMaxRows so the first non-EOF scan publishes a block
	ScanBatchRows      int // 512
	BlockMaxRows       int // 128
	BlockMaxBytes      int // 1 << 20
	CacheBytes         int // 16 << 20
	CheckpointMemBytes int // 1 << 20
	HitMemBytes        int // 1 << 20
}

func DefaultLimits() Limits {
	return Limits{
		InitialScanRows:    128,
		ScanBatchRows:      512,
		BlockMaxRows:       128,
		BlockMaxBytes:      1 << 20,
		CacheBytes:         16 << 20,
		CheckpointMemBytes: 1 << 20,
		HitMemBytes:        1 << 20,
	}
}

type Options struct {
	File      string // path; empty means stdin
	Filename  string // display name for errors
	Delimiter rune   // explicit override or 0
	NoHeader  bool
	Limits    Limits
	Stdin     io.Reader // nil means os.Stdin
}

type Snapshot struct {
	Header       []string // display header padded/generated for Cols
	Cols         int
	Widths       []int
	Rows         int // published known rows; exact when Indexing is false
	Indexing     bool
	IndexedBytes int64
	TotalBytes   int64 // -1 when unknown (stdin)
}

type DataBlock struct {
	Ref  BlockRef
	Rows [][]string // raw records; missing fields read as empty
}

type ScanResult struct {
	Blocks   []DataBlock // blocks completed during this scan call
	Snapshot Snapshot
	Done     bool
	Err      error
}

var ErrTableStoreClosed = errors.New("table store closed")

type Store struct {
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

	provisionalReady  bool
	provisionalCols   int
	provisionalHeader []string
	provisionalWidths []int

	done        bool
	closed      bool
	stickyErr   error
	errSnapshot Snapshot
}

func Open(opts Options) (*Store, error) {
	displayName := opts.Filename
	if displayName == "" {
		if opts.File != "" {
			displayName = opts.File
		} else {
			displayName = "<stdin>"
		}
	}
	isStdin := opts.File == ""

	var in *input
	var err error
	if isStdin {
		in, err = newStdinInput(opts.Stdin)
	} else {
		in, err = openFileInput(opts.File)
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

	s := &Store{
		in:            in,
		cr:            cr,
		delim:         delim,
		baseOffset:    baseOffset,
		totalBytes:    totalBytes,
		displayName:   displayName,
		isStdin:       isStdin,
		noHeader:      opts.NoHeader,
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

func (s *Store) updateMetadata(rec []string) {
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

func (s *Store) setProvisionalLocked(rows [][]string) {
	cols := s.cols
	header := storeDisplayHeader(s.header, cols, s.noHeader)
	s.provisionalCols = cols
	s.provisionalHeader = header
	s.provisionalWidths = text.WidthsFor(header, rows, cols, maxColWidth)
	s.provisionalReady = true
}

func (s *Store) indexBytesLocked() int64 {
	off := s.baseOffset + s.cr.InputOffset()
	if size, ok := s.in.Size(); ok && off > size {
		off = size
	}
	if off < 0 {
		off = 0
	}
	return off
}

func (s *Store) snapshotFinalLocked() Snapshot {
	snap := Snapshot{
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

func (s *Store) snapshotProvisionalLocked() Snapshot {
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

func (s *Store) wrapScanError(err error) error {
	var pe *csv.ParseError
	if errors.As(err, &pe) {
		return fmt.Errorf("%s: parse CSV: %w", s.displayName, err)
	}
	if s.isStdin {
		return fmt.Errorf("reading stdin: %w", err)
	}
	return fmt.Errorf("%s: %w", s.displayName, err)
}

func (s *Store) Scan(maxRows int) ScanResult {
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
		return ScanResult{Blocks: blocks, Err: ErrTableStoreClosed}
	}

	if readErr != nil {
		if !s.provisionalReady {
			s.setProvisionalLocked(callRows)
		}
		snap := s.snapshotProvisionalLocked()
		snap.Indexing = false
		s.stickyErr = readErr
		s.errSnapshot = snap
		return ScanResult{Blocks: blocks, Snapshot: snap, Err: readErr}
	}

	if reachedEOF {
		s.done = true
		return ScanResult{Blocks: blocks, Snapshot: s.snapshotFinalLocked(), Done: true}
	}

	if !s.provisionalReady {
		s.setProvisionalLocked(callRows)
	}
	return ScanResult{Blocks: blocks, Snapshot: s.snapshotProvisionalLocked(), Done: false}
}

func (s *Store) Delimiter() rune {
	return s.delim
}

func (s *Store) LoadBlock(row int) (DataBlock, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return DataBlock{}, ErrTableStoreClosed
	}
	s.mu.Unlock()

	ref, ok, err := s.ix.Lookup(row)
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

	rows := make([][]string, 0, ref.Rows)
	for i := 0; i < ref.Rows; i++ {
		rec, err := r.Read()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return DataBlock{}, fmt.Errorf("load block at row %d: %w", ref.StartRow, err)
		}
		rows = append(rows, rec)
	}
	return DataBlock{Ref: ref, Rows: rows}, nil
}

func (s *Store) Close() error {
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
