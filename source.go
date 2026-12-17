package main

import (
	"io"
	"os"
)

// tempFile is a temp file unlinked immediately after creation when possible,
// so it disappears when closed or if the process exits.
type tempFile struct {
	*os.File
	path   string // non-empty only if unlink-on-open failed
	closed bool
}

func newTempFile(pattern string) (*tempFile, error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return nil, err
	}
	t := &tempFile{File: f}
	if err := os.Remove(f.Name()); err != nil {
		t.path = f.Name()
	}
	return t, nil
}

// Close is idempotent: close, then remove path if set.
func (t *tempFile) Close() error {
	if t.closed {
		return nil
	}
	t.closed = true
	err := t.File.Close()
	if t.path != "" {
		if rmErr := os.Remove(t.path); err == nil {
			err = rmErr
		}
	}
	return err
}

// input is a random-access byte source backed by a file or spooled stdin.
type input struct {
	file   *os.File  // regular input file or temp backing file
	size   int64     // snapshot size; -1 when unknown (stdin)
	stream io.Reader // regular: SectionReader; stdin: TeeReader into backing file
	temp   *tempFile // non-nil only for stdin backing
	closed bool
}

func openFileInput(path string) (*input, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	size := info.Size()
	return &input{
		file:   f,
		size:   size,
		stream: io.NewSectionReader(f, 0, size),
	}, nil
}

// newStdinInput spools r into an unlinked temp file so the consumed stream can
// later be read at arbitrary offsets. A nil r means os.Stdin.
func newStdinInput(r io.Reader) (*input, error) {
	if r == nil {
		r = os.Stdin
	}
	t, err := newTempFile("viewsv-stdin-*")
	if err != nil {
		return nil, err
	}
	return &input{
		file:   t.File,
		size:   -1,
		stream: io.TeeReader(r, t.File),
		temp:   t,
	}, nil
}

func (in *input) ReadAt(p []byte, off int64) (int, error) {
	return in.file.ReadAt(p, off)
}

func (in *input) Size() (int64, bool) {
	if in.size < 0 {
		return in.size, false
	}
	return in.size, true
}

// Close is idempotent, closing the temp/backing file.
func (in *input) Close() error {
	if in.closed {
		return nil
	}
	in.closed = true
	if in.temp != nil {
		return in.temp.Close()
	}
	return in.file.Close()
}
