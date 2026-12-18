package table

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestOpenFileInputReadsRangeAndStream(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.csv")
	if err := os.WriteFile(path, []byte("a,b\n1,2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	in, err := openFileInput(path)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if size, ok := in.Size(); !ok || size != 8 {
		t.Fatalf("size=(%d,%v), want (8,true)", size, ok)
	}
	buf := make([]byte, 3)
	if _, err := in.ReadAt(buf, 4); err != nil || string(buf) != "1,2" {
		t.Fatalf("ReadAt = %q, %v; want 1,2", buf, err)
	}
	all, err := io.ReadAll(in.stream)
	if err != nil || string(all) != "a,b\n1,2\n" {
		t.Fatalf("stream = %q, %v", all, err)
	}
}

func TestStdinInputSpoolsForRandomAccess(t *testing.T) {
	in, err := newStdinInput(strings.NewReader("a,b\n1,2\n"))
	if err != nil {
		t.Fatal(err)
	}
	if size, ok := in.Size(); ok {
		t.Fatalf("size=(%d,%v), want ok=false", size, ok)
	}
	all, err := io.ReadAll(in.stream)
	if err != nil || string(all) != "a,b\n1,2\n" {
		t.Fatalf("stream = %q, %v", all, err)
	}
	buf := make([]byte, 3)
	if _, err := in.ReadAt(buf, 4); err != nil || string(buf) != "1,2" {
		t.Fatalf("ReadAt = %q, %v; want 1,2", buf, err)
	}
	if err := in.Close(); err != nil {
		t.Fatalf("first Close = %v, want nil", err)
	}
	if err := in.Close(); err != nil {
		t.Fatalf("second Close = %v, want nil", err)
	}
}

func TestTempFileCloseRemovesFile(t *testing.T) {
	tf, err := newTempFile("viewsv-test-*")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tf.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := tf.Close(); err != nil {
		t.Fatalf("first Close = %v, want nil", err)
	}
	if err := tf.Close(); err != nil {
		t.Fatalf("second Close = %v, want nil", err)
	}
}

func TestOpenFileInputMissing(t *testing.T) {
	if _, err := openFileInput(filepath.Join(t.TempDir(), "missing.csv")); err == nil {
		t.Fatal("openFileInput missing path = nil error, want error")
	}
}

func TestOpenFileInputRejectsDirectory(t *testing.T) {
	in, err := openFileInput(t.TempDir())
	if err == nil {
		in.Close()
		t.Fatal("openFileInput directory = nil error, want error")
	}
}

func TestOpenFileInputFIFOStreamsAndSpools(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input.fifo")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	const content = "a,b\n1,2\n"
	writerDone := make(chan error, 1)
	go func() {
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			writerDone <- err
			return
		}
		_, err = io.WriteString(f, content)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		writerDone <- err
	}()

	in, err := openFileInput(path)
	if err != nil {
		t.Fatal(err)
	}
	if size, ok := in.Size(); ok {
		in.Close()
		t.Fatalf("FIFO size = (%d, true), want unknown size", size)
	}
	all, err := io.ReadAll(in.stream)
	if err != nil || string(all) != content {
		in.Close()
		t.Fatalf("FIFO stream = %q, %v; want %q", all, err, content)
	}
	if err := <-writerDone; err != nil {
		in.Close()
		t.Fatalf("FIFO writer: %v", err)
	}
	buf := make([]byte, 3)
	if _, err := in.ReadAt(buf, 4); err != nil || string(buf) != "1,2" {
		in.Close()
		t.Fatalf("FIFO ReadAt = %q, %v; want 1,2", buf, err)
	}
	if err := in.Close(); err != nil {
		t.Fatalf("FIFO input Close: %v", err)
	}
	if err := in.Close(); err != nil {
		t.Fatalf("second FIFO input Close: %v", err)
	}
	fd, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err == nil {
		syscall.Close(fd)
		t.Fatal("FIFO still has a reader after input Close")
	}
}
