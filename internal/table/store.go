package table

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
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
	RowLimit  RowLimit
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
	Ref    BlockRef
	Rows   [][]string // raw records; missing fields read as empty
	Widths []int      // optional column-width updates discovered while loading
}

type ScanResult struct {
	Blocks   []DataBlock // blocks completed during this scan call
	Snapshot Snapshot
	Done     bool
	Err      error
}

var ErrTableStoreClosed = errors.New("table store closed")

type tableBackend interface {
	Scan(maxRows int) ScanResult
	LoadBlock(row int) (DataBlock, error)
	search(ctx context.Context, query string, col int, regex bool, memLimit int) (*HitList, error)
	FormatRow(record []string, cols int) (string, error)
	Info() Info
	Close() error
}

type Store struct {
	backend tableBackend
}

type inputFormat int

const (
	formatCSV inputFormat = iota
	formatParquet
	formatJSONL
)

func Open(opts Options) (*Store, error) {
	if err := opts.RowLimit.validate(); err != nil {
		return nil, err
	}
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

	br := bufio.NewReaderSize(in.stream, sniffSampleBytes+1)
	format, err := detectInputFormat(opts, br)
	if err != nil {
		in.Close()
		return nil, sourceErr(err)
	}

	if format == formatParquet {
		if opts.Delimiter != 0 {
			in.Close()
			return nil, fmt.Errorf("%s: --delimiter is not supported for Parquet files", displayName)
		}
		if opts.NoHeader {
			in.Close()
			return nil, fmt.Errorf("%s: --no-header is not supported for Parquet files", displayName)
		}
		if _, ok := in.Size(); !ok {
			if _, err := io.Copy(io.Discard, br); err != nil {
				in.Close()
				return nil, sourceErr(err)
			}
			info, err := in.file.Stat()
			if err != nil {
				in.Close()
				return nil, sourceErr(err)
			}
			in.size = info.Size()
		}
		backend, err := openParquet(in, displayName, opts.Limits, opts.RowLimit)
		if err != nil {
			in.Close()
			return nil, err
		}
		return &Store{backend: backend}, nil
	}

	if format == formatJSONL {
		if opts.Delimiter != 0 {
			in.Close()
			return nil, fmt.Errorf("%s: --delimiter is not supported for JSONL files", displayName)
		}
		if opts.NoHeader {
			in.Close()
			return nil, fmt.Errorf("%s: --no-header is not supported for JSONL files", displayName)
		}
		backend, err := openJSONL(in, br, opts, displayName, isStdin)
		if err != nil {
			in.Close()
			return nil, err
		}
		return &Store{backend: backend}, nil
	}

	backend, err := openCSV(in, br, opts, displayName, isStdin)
	if err != nil {
		in.Close()
		return nil, err
	}
	return &Store{backend: backend}, nil
}

func (s *Store) Scan(maxRows int) ScanResult {
	return s.backend.Scan(maxRows)
}

func (s *Store) LoadBlock(row int) (DataBlock, error) {
	return s.backend.LoadBlock(row)
}

func (s *Store) Search(ctx context.Context, query string, memLimit int) (*HitList, error) {
	return s.backend.search(ctx, query, -1, false, memLimit)
}

func (s *Store) SearchRegex(ctx context.Context, query string, memLimit int) (*HitList, error) {
	return s.backend.search(ctx, query, -1, true, memLimit)
}

func (s *Store) SearchColumn(ctx context.Context, query string, col, memLimit int) (*HitList, error) {
	return s.backend.search(ctx, query, col, false, memLimit)
}

func (s *Store) SearchColumnRegex(ctx context.Context, query string, col, memLimit int) (*HitList, error) {
	return s.backend.search(ctx, query, col, true, memLimit)
}

func (s *Store) FormatRow(record []string, cols int) (string, error) {
	return s.backend.FormatRow(record, cols)
}

// Info returns the table's format and metadata as of the current scan state.
func (s *Store) Info() Info {
	return s.backend.Info()
}

func (s *Store) Close() error {
	return s.backend.Close()
}

func (s *Store) Delimiter() rune {
	type delimiterBackend interface {
		Delimiter() rune
	}
	if b, ok := s.backend.(delimiterBackend); ok {
		return b.Delimiter()
	}
	return ','
}
