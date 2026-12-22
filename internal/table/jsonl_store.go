package table

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
)

type jsonlStore struct {
	mu     sync.Mutex
	scanMu sync.Mutex

	in          *input
	br          *bufio.Reader
	baseOffset  int64
	totalBytes  int64
	displayName string
	isStdin     bool
	rowLimit    RowLimit
	lim         Limits

	header   []string
	colIndex map[string]int
	cols     int
	widths   []int
	ix       *checkpointIndex

	// Scan state guarded by scanMu (schema fields shared with other
	// goroutines are guarded by mu).
	offset        int64
	lineNo        int
	pending       bool
	pendingLine   []byte
	pendingStart  int64
	curBlockStart int64
	curRows       [][]string
	curBytes      int
	publishedRows int
	tailStart     int
	totalKnown    bool

	done        bool
	closed      bool
	stickyErr   error
	errSnapshot Snapshot
}

func detectInputFormat(opts Options, br *bufio.Reader) (inputFormat, error) {
	extName := opts.File
	if extName == "" {
		extName = opts.Filename
	}
	switch strings.ToLower(filepath.Ext(extName)) {
	case ".parquet":
		return formatParquet, nil
	case ".jsonl", ".ndjson":
		return formatJSONL, nil
	case ".csv", ".tsv", ".tab":
		return formatCSV, nil
	}
	if opts.Delimiter != 0 {
		return formatCSV, nil
	}
	prefix, err := br.Peek(4)
	if err != nil && err != io.EOF {
		return formatCSV, err
	}
	if len(prefix) == 4 && (string(prefix) == "PAR1" || string(prefix) == "PARE") {
		return formatParquet, nil
	}
	ok, err := sniffJSONL(br)
	if err != nil {
		return formatCSV, err
	}
	if ok {
		return formatJSONL, nil
	}
	return formatCSV, nil
}

func sniffJSONL(br *bufio.Reader) (bool, error) {
	sample, err := br.Peek(sniffSampleBytes + 1)
	if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
		return false, err
	}
	sample = stripBOM(sample)
	i := 0
	for i < len(sample) && (sample[i] == ' ' || sample[i] == '\t' || sample[i] == '\r' || sample[i] == '\n') {
		i++
	}
	if i >= len(sample) || sample[i] != '{' {
		return false, nil
	}
	rest := sample[i:]
	if end := bytes.IndexByte(rest, '\n'); end >= 0 {
		rest = rest[:end]
	}
	rest = bytes.TrimSpace(rest)
	if len(rest) == 0 {
		return false, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(rest, &obj); err != nil || obj == nil {
		return false, nil
	}
	return true, nil
}

// parseJSONLObject parses one JSON object line into keys in first-seen order
// and rendered string values (last value wins for duplicate keys).
func parseJSONLObject(line []byte) ([]string, map[string]string, error) {
	dec := json.NewDecoder(bytes.NewReader(line))
	tok, err := dec.Token()
	if err != nil {
		return nil, nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, nil, fmt.Errorf("expected JSON object")
	}
	var keys []string
	values := make(map[string]string)
	for dec.More() {
		ktok, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		key, ok := ktok.(string)
		if !ok {
			return nil, nil, fmt.Errorf("expected object key")
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, nil, err
		}
		value, err := renderJSONValue(raw)
		if err != nil {
			return nil, nil, err
		}
		if _, exists := values[key]; !exists {
			keys = append(keys, key)
		}
		values[key] = value
	}
	tok, err = dec.Token()
	if err != nil {
		return nil, nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '}' {
		return nil, nil, fmt.Errorf("expected end of JSON object")
	}
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			err = fmt.Errorf("unexpected trailing data")
		}
		return nil, nil, err
	}
	return keys, values, nil
}

func renderJSONValue(raw []byte) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", fmt.Errorf("empty JSON value")
	}
	switch trimmed[0] {
	case '"':
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return "", err
		}
		return s, nil
	case '{', '[':
		var buf bytes.Buffer
		if err := json.Compact(&buf, trimmed); err != nil {
			return "", err
		}
		return buf.String(), nil
	}
	if string(trimmed) == "null" {
		return "", nil
	}
	return string(trimmed), nil
}

func openJSONL(in *input, br *bufio.Reader, opts Options, displayName string, isStdin bool) (*jsonlStore, error) {
	sourceErr := func(err error) error {
		if isStdin {
			return fmt.Errorf("reading stdin: %w", err)
		}
		return fmt.Errorf("%s: %w", displayName, err)
	}
	s := &jsonlStore{
		in:          in,
		br:          br,
		totalBytes:  -1,
		displayName: displayName,
		isStdin:     isStdin,
		rowLimit:    opts.RowLimit,
		lim:         opts.Limits,
		header:      []string{},
		colIndex:    make(map[string]int),
		ix:          newCheckpointIndex(opts.Limits.CheckpointMemBytes),
	}
	if size, ok := in.Size(); ok {
		s.totalBytes = size
	}

	prefix, err := br.Peek(3)
	if err != nil && err != io.EOF {
		in.Close()
		return nil, sourceErr(err)
	}
	if len(prefix) == 3 && bytes.Equal(prefix, []byte{0xef, 0xbb, 0xbf}) {
		if _, err := br.Discard(3); err != nil && err != io.EOF {
			in.Close()
			return nil, sourceErr(err)
		}
		s.baseOffset = 3
	}
	s.offset = s.baseOffset
	s.curBlockStart = s.baseOffset

	for {
		line, err := br.ReadBytes('\n')
		eof := err == io.EOF
		if err != nil && !eof {
			in.Close()
			return nil, sourceErr(err)
		}
		if len(line) > 0 {
			lineStart := s.offset
			s.offset += int64(len(line))
			s.lineNo++
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				keys, values, perr := parseJSONLObject(trimmed)
				if perr != nil {
					in.Close()
					return nil, s.parseErr(s.lineNo, perr)
				}
				s.mu.Lock()
				s.buildRecordLocked(keys, values)
				s.mu.Unlock()
				s.pending = true
				s.pendingLine = line
				s.pendingStart = lineStart
				break
			}
		}
		if eof {
			break
		}
	}
	if opts.RowLimit.Kind == RowLimitHead && opts.RowLimit.N == 0 {
		s.done = true
		s.pending = false
	}
	return s, nil
}

func (s *jsonlStore) parseErr(lineNo int, err error) error {
	return fmt.Errorf("%s: parse JSONL line %d: %w", s.displayName, lineNo, err)
}

func (s *jsonlStore) ioErr(err error) error {
	if s.isStdin {
		return fmt.Errorf("reading stdin: %w", err)
	}
	return fmt.Errorf("%s: %w", s.displayName, err)
}

func (s *jsonlStore) buildRecordLocked(keys []string, values map[string]string) []string {
	for _, k := range keys {
		if _, ok := s.colIndex[k]; !ok {
			s.colIndex[k] = len(s.header)
			s.header = append(s.header, k)
			s.widths = append(s.widths, cappedCellWidth(k))
		}
	}
	s.cols = len(s.header)
	rec := make([]string, s.cols)
	for _, k := range keys {
		c := s.colIndex[k]
		v := values[k]
		rec[c] = v
		if w := cappedCellWidth(v); w > s.widths[c] {
			s.widths[c] = w
		}
	}
	return rec
}

func jsonlRecord(mapping map[string]int, cols int, keys []string, values map[string]string) []string {
	rec := make([]string, cols)
	for _, k := range keys {
		if c, ok := mapping[k]; ok && c >= 0 && c < cols {
			rec[c] = values[k]
		}
	}
	return rec
}

func (s *jsonlStore) indexBytesLocked() int64 {
	off := s.offset
	if size, ok := s.in.Size(); ok && off > size {
		off = size
	}
	if off < 0 {
		off = 0
	}
	return off
}

func (s *jsonlStore) visibleWindowLocked() (start, count int) {
	if s.rowLimit.Kind == RowLimitTail {
		if !s.done {
			return 0, 0
		}
		return s.tailStart, s.publishedRows - s.tailStart
	}
	return 0, s.publishedRows
}

func (s *jsonlStore) snapshotFinalLocked() Snapshot {
	_, rows := s.visibleWindowLocked()
	return Snapshot{
		Header:       copyStrings(s.header),
		Cols:         s.cols,
		Widths:       copyInts(s.widths),
		Rows:         rows,
		Indexing:     false,
		IndexedBytes: s.indexBytesLocked(),
		TotalBytes:   s.totalBytes,
	}
}

func (s *jsonlStore) snapshotTailProgressLocked() Snapshot {
	return Snapshot{
		Header:       copyStrings(s.header),
		Cols:         s.cols,
		Widths:       copyInts(s.widths),
		Rows:         0,
		Indexing:     true,
		IndexedBytes: s.indexBytesLocked(),
		TotalBytes:   s.totalBytes,
	}
}

func (s *jsonlStore) snapshotProvisionalLocked() Snapshot {
	return Snapshot{
		Header:       copyStrings(s.header),
		Cols:         s.cols,
		Widths:       copyInts(s.widths),
		Rows:         s.publishedRows,
		Indexing:     true,
		IndexedBytes: s.indexBytesLocked(),
		TotalBytes:   s.totalBytes,
	}
}

func (s *jsonlStore) Scan(maxRows int) ScanResult {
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
	published := s.publishedRows
	s.mu.Unlock()

	var blocks []DataBlock
	var readErr error
	reachedEOF := false
	rowsRead := 0

	tailMode := s.rowLimit.Kind == RowLimitTail
	headLimit := s.rowLimit.Kind == RowLimitHead

	closeBlock := func() error {
		if len(s.curRows) == 0 {
			return nil
		}
		ref := BlockRef{StartRow: published, Rows: len(s.curRows), Offset: s.curBlockStart}
		if err := s.ix.Append(ref); err != nil {
			return err
		}
		blocks = append(blocks, DataBlock{Ref: ref, Rows: s.curRows})
		published += ref.Rows
		s.mu.Lock()
		s.publishedRows = published
		s.mu.Unlock()
		s.curRows = nil
		s.curBytes = 0
		return nil
	}

	processLine := func(line []byte, lineStart int64) error {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			return nil
		}
		keys, values, perr := parseJSONLObject(trimmed)
		if perr != nil {
			return s.parseErr(s.lineNo, perr)
		}
		delta := len(line)
		if len(s.curRows) > 0 && (len(s.curRows) >= s.lim.BlockMaxRows || s.curBytes+delta > s.lim.BlockMaxBytes) {
			if err := closeBlock(); err != nil {
				return err
			}
		}
		if len(s.curRows) == 0 {
			s.curBlockStart = lineStart
		}
		s.mu.Lock()
		rec := s.buildRecordLocked(keys, values)
		s.mu.Unlock()
		s.curRows = append(s.curRows, rec)
		s.curBytes += delta
		rowsRead++
		if len(s.curRows) >= s.lim.BlockMaxRows {
			if err := closeBlock(); err != nil {
				return err
			}
		}
		return nil
	}

	if s.pending {
		line := s.pendingLine
		start := s.pendingStart
		s.pending = false
		s.pendingLine = nil
		if err := processLine(line, start); err != nil {
			readErr = err
		}
	}

	if readErr == nil && !(headLimit && published+len(s.curRows) >= s.rowLimit.N) {
		for rowsRead < maxRows {
			if headLimit && published+len(s.curRows) >= s.rowLimit.N {
				break
			}
			line, err := s.br.ReadBytes('\n')
			if err != nil && err != io.EOF {
				readErr = s.ioErr(err)
				break
			}
			if len(line) == 0 && err == io.EOF {
				reachedEOF = true
				break
			}
			if len(line) > 0 {
				lineStart := s.offset
				s.offset += int64(len(line))
				s.lineNo++
				if perr := processLine(line, lineStart); perr != nil {
					readErr = perr
					break
				}
			}
			if err == io.EOF {
				reachedEOF = true
				break
			}
		}
	}

	reachedLimit := headLimit && published+len(s.curRows) >= s.rowLimit.N
	if readErr == nil && (reachedEOF || reachedLimit) {
		if err := closeBlock(); err != nil {
			readErr = err
		}
	} else if readErr != nil {
		if err := closeBlock(); err != nil {
			readErr = fmt.Errorf("%w (closing partial block: %v)", readErr, err)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ScanResult{Blocks: blocks, Err: ErrTableStoreClosed}
	}
	s.publishedRows = published
	if reachedEOF {
		s.totalKnown = true
	}
	if readErr != nil {
		snap := s.snapshotProvisionalLocked()
		if tailMode {
			snap.Rows = 0
		}
		snap.Indexing = false
		s.stickyErr = readErr
		s.errSnapshot = snap
		snap.Header = copyStrings(snap.Header)
		snap.Widths = copyInts(snap.Widths)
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
	if tailMode {
		return ScanResult{Snapshot: s.snapshotTailProgressLocked(), Done: false}
	}
	return ScanResult{Blocks: blocks, Snapshot: s.snapshotProvisionalLocked(), Done: false}
}

func (s *jsonlStore) LoadBlock(row int) (DataBlock, error) {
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
	mapping := make(map[string]int, len(s.colIndex))
	for k, v := range s.colIndex {
		mapping[k] = v
	}
	numCols := s.cols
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
	br := bufio.NewReaderSize(sr, 64*1024)

	skip := 0
	if start > ref.StartRow {
		skip = start - ref.StartRow
	}
	rows := make([][]string, 0, max(0, ref.Rows-skip))
	sliceOffset := ref.Offset
	lineStart := ref.Offset
	countRead := 0
	for countRead < ref.Rows {
		line, err := br.ReadBytes('\n')
		if len(line) == 0 && err != nil {
			return DataBlock{}, fmt.Errorf("load block at row %d: %w", ref.StartRow, io.ErrUnexpectedEOF)
		}
		if err != nil && err != io.EOF {
			return DataBlock{}, fmt.Errorf("load block at row %d: %w", ref.StartRow, err)
		}
		thisStart := lineStart
		lineStart += int64(len(line))
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			if countRead == skip {
				sliceOffset = thisStart
			}
			keys, values, perr := parseJSONLObject(trimmed)
			if perr != nil {
				return DataBlock{}, fmt.Errorf("load block at row %d: parse JSONL: %w", ref.StartRow, perr)
			}
			rec := jsonlRecord(mapping, numCols, keys, values)
			if countRead >= skip {
				rows = append(rows, rec)
			}
			countRead++
		}
		if err == io.EOF {
			if countRead < ref.Rows {
				return DataBlock{}, fmt.Errorf("load block at row %d: %w", ref.StartRow, io.ErrUnexpectedEOF)
			}
			break
		}
	}
	displayStart := ref.StartRow + skip - start
	return DataBlock{
		Ref:  BlockRef{StartRow: displayStart, Rows: len(rows), Offset: sliceOffset},
		Rows: rows,
	}, nil
}

func readJSONLRecord(br *bufio.Reader, mapping map[string]int, cols int) ([]string, error) {
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				keys, values, perr := parseJSONLObject(trimmed)
				if perr != nil {
					return nil, fmt.Errorf("parse JSONL: %w", perr)
				}
				return jsonlRecord(mapping, cols, keys, values), nil
			}
		}
		if err != nil {
			return nil, err
		}
	}
}

func (s *jsonlStore) search(ctx context.Context, query string, col int, regex bool, memLimit int) (*HitList, error) {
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
	file := s.in.file
	baseOffset := s.baseOffset
	totalBytes := s.totalBytes
	start, expectedRows := s.visibleWindowLocked()
	mapping := make(map[string]int, len(s.colIndex))
	for k, v := range s.colIndex {
		mapping[k] = v
	}
	numCols := s.cols
	s.mu.Unlock()

	if expectedRows == 0 {
		return NewHitList(memLimit), nil
	}

	searchOffset := baseOffset
	skipRows := 0
	if start > 0 {
		ref, ok, err := s.ix.Lookup(start)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("search: row %d: no block", start)
		}
		searchOffset = ref.Offset
		skipRows = start - ref.StartRow
	}
	length := int64(1) << 62
	if totalBytes >= 0 {
		length = max(int64(0), totalBytes-searchOffset)
	}
	sr := io.NewSectionReader(file, searchOffset, length)
	br := bufio.NewReaderSize(sr, 64*1024)

	hits := NewHitList(memLimit)
	for i := 0; i < skipRows; i++ {
		if _, err := readJSONLRecord(br, mapping, numCols); err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			hits.Close()
			return nil, s.ioErr(err)
		}
	}
	for row := 0; row < expectedRows; row++ {
		if err := ctx.Err(); err != nil {
			hits.Close()
			return nil, err
		}
		rec, err := readJSONLRecord(br, mapping, numCols)
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			hits.Close()
			return nil, s.ioErr(err)
		}
		for c, value := range rec {
			if col >= 0 && c != col {
				continue
			}
			if match(value) {
				if err := hits.Append(Pos{Row: row, Col: c}); err != nil {
					hits.Close()
					return nil, err
				}
			}
		}
	}
	return hits, nil
}

func (s *jsonlStore) FormatRow(record []string, cols int) (string, error) {
	cells := make([]string, max(len(record), cols))
	copy(cells, record)
	return strings.Join(cells, "\t") + "\n", nil
}

func (s *jsonlStore) Info() Info {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	_, visible := s.visibleWindowLocked()
	total := -1
	if s.totalKnown {
		total = s.publishedRows
	}
	cols := make([]ColumnInfo, len(s.header))
	for i, name := range s.header {
		cols[i] = ColumnInfo{Name: name}
	}
	return Info{
		Name:      s.displayName,
		Format:    "JSONL",
		SizeBytes: s.totalBytes,
		Rows:      visible,
		TotalRows: total,
		Cols:      s.cols,
		Indexing:  !s.done,
		Columns:   cols,
	}
}

func (s *jsonlStore) Close() error {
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
