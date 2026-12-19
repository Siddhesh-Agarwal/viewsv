package ui

import (
	"errors"
	"strings"
	"testing"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

func TestCopyCurrentCellWritesRawValueAsync(t *testing.T) {
	m := newLoadedModel(t, "a,b\nAlice,\"line1\nline2\"\nBob,東京\n", ',', false, 60, 12, table.DefaultLimits())
	m.moveTo(0, 1)

	var got string
	m.writeClipboard = func(s string) error {
		got = s
		return nil
	}

	cmd := m.handleKey(keyMsg("y"))
	if cmd == nil {
		t.Fatal("y returned no copy command")
	}
	if got != "" {
		t.Fatal("copy wrote synchronously on the UI goroutine")
	}

	// The value is captured when y is pressed, even if the cursor moves before
	// the clipboard command finishes.
	m.moveTo(1, 0)
	msg := cmd()
	if _, ok := msg.(copiedMsg); !ok {
		t.Fatalf("copy command returned %T, want copiedMsg", msg)
	}
	m.Update(msg)
	if got != "line1\nline2" {
		t.Errorf("copied %q, want raw value %q", got, "line1\nline2")
	}
	if !strings.Contains(m.statusText(), "copied") {
		t.Errorf("status = %q, want copy confirmation", m.statusText())
	}

	m.handleKey(keyMsg("down"))
	if strings.Contains(m.statusText(), "copied") {
		t.Errorf("status = %q, copy confirmation should clear on next key", m.statusText())
	}
}

func TestCopyFailureIsShownSanitized(t *testing.T) {
	m := newLoadedModel(t, "a,b\nx,y\n", ',', false, 60, 12, table.DefaultLimits())
	m.moveTo(0, 1)
	m.writeClipboard = func(string) error {
		return errors.New("no clipboard \x1b[31mavailable")
	}

	cmd := m.handleKey(keyMsg("y"))
	if cmd == nil {
		t.Fatal("y returned no copy command")
	}
	m.Update(cmd())

	status := m.statusText()
	if !strings.Contains(status, "copy failed") || !strings.Contains(status, "no clipboard") {
		t.Errorf("status = %q, want copy failure details", status)
	}
	if strings.Contains(status, "\x1b") {
		t.Errorf("status contains raw escape: %q", status)
	}
}

func TestCopySkipsUnloadedAndEmptyCells(t *testing.T) {
	m := newLoadedModel(t, "a,b\nx,\n", ',', false, 60, 12, table.DefaultLimits())
	called := false
	m.writeClipboard = func(string) error {
		called = true
		return nil
	}

	// A loaded empty cell still copies the empty string.
	m.moveTo(0, 1)
	cmd := m.handleKey(keyMsg("y"))
	if cmd == nil {
		t.Fatal("y returned no command for a loaded empty cell")
	}
	m.Update(cmd())
	if !called {
		t.Error("clipboard writer not called for a loaded empty cell")
	}

	// An unloaded cell does not invoke the clipboard.
	called = false
	m.cache.Clear()
	if cmd := m.handleKey(keyMsg("y")); cmd != nil {
		t.Error("y returned a command for an unloaded cell")
	}
	if called {
		t.Error("clipboard called for an unloaded cell")
	}

	empty := makeNavModel(t, 0, 0, 40, 10)
	empty.writeClipboard = func(string) error {
		called = true
		return nil
	}
	if cmd := empty.handleKey(keyMsg("y")); cmd != nil {
		t.Error("y returned a command on an empty grid")
	}
	if called {
		t.Error("clipboard called on an empty grid")
	}
}
