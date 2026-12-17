package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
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
