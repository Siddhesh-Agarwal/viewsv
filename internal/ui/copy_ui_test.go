package ui

import (
	"errors"
	"strings"
	"testing"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

func TestCopyCellAfterYTimeoutWritesRawValueAsync(t *testing.T) {
	m := newLoadedModel(t, "a,b\nAlice,\"line1\nline2\"\nBob,東京\n", ',', false, 60, 12, table.DefaultLimits())
	m.moveTo(0, 1)

	var got string
	m.writeClipboard = func(s string) error {
		got = s
		return nil
	}

	cmd := m.handleKey(keyMsg("y"))
	if cmd == nil {
		t.Fatal("y returned no timeout command")
	}
	if !m.yankPending {
		t.Fatal("y did not arm pending row copy")
	}
	if got != "" {
		t.Fatal("single y copied before the timeout")
	}

	_, copyCmd := m.Update(yankTimeoutMsg{seq: m.yankSeq})
	if copyCmd == nil {
		t.Fatal("y timeout returned no copy command")
	}
	if got != "" {
		t.Fatal("copy wrote synchronously on the UI goroutine")
	}
	m.Update(copyCmd())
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

func TestYYCopiesFormattedRow(t *testing.T) {
	m := newLoadedModel(t, "a,b,c\nx,\"two,three\",\"line1\nline2\"\ny,z,w\n", ',', false, 60, 12, table.DefaultLimits())
	m.moveTo(0, 0)

	var got string
	m.writeClipboard = func(s string) error {
		got = s
		return nil
	}

	if cmd := m.handleKey(keyMsg("y")); cmd == nil {
		t.Fatal("first y returned no command")
	}
	staleSeq := m.yankSeq
	cmd := m.handleKey(keyMsg("y"))
	if cmd == nil {
		t.Fatal("second y returned no row copy command")
	}
	if m.yankPending {
		t.Fatal("yy left yankPending set")
	}
	if got != "" {
		t.Fatal("yy copied synchronously on the UI goroutine")
	}
	msg := cmd()
	if _, ok := msg.(copiedMsg); !ok {
		t.Fatalf("yy returned %T, want copiedMsg", msg)
	}
	m.Update(msg)
	want := "x,\"two,three\",\"line1\nline2\"\n"
	if got != want {
		t.Errorf("yy copied %q, want %q", got, want)
	}
	if status := m.statusText(); !strings.Contains(status, "copied row") {
		t.Errorf("status = %q, want copied row confirmation", status)
	}

	// The timeout from the first y must not trigger a later cell copy.
	if _, staleCmd := m.Update(yankTimeoutMsg{seq: staleSeq}); staleCmd != nil {
		t.Error("stale y timeout returned a command after yy")
	}
	if got != want {
		t.Errorf("stale timeout overwrote clipboard with %q", got)
	}
}

func TestYYUsesFileDelimiterAndPadsRaggedRows(t *testing.T) {
	csv := "h1\th2\th3\nonly\nx\t\"a\tb\"\t\n"
	m := newLoadedModel(t, csv, '\t', false, 60, 12, table.DefaultLimits())

	copyRow := func(row int) string {
		t.Helper()
		m.moveTo(row, 0)
		var got string
		m.writeClipboard = func(s string) error {
			got = s
			return nil
		}
		if cmd := m.handleKey(keyMsg("y")); cmd == nil {
			t.Fatalf("row %d: first y returned no command", row)
		}
		cmd := m.handleKey(keyMsg("y"))
		if cmd == nil {
			t.Fatalf("row %d: second y returned no command", row)
		}
		m.Update(cmd())
		return got
	}

	if got, want := copyRow(0), "only\t\t\n"; got != want {
		t.Errorf("ragged row copy = %q, want %q", got, want)
	}
	if got, want := copyRow(1), "x\t\"a\tb\"\t\n"; got != want {
		t.Errorf("tab-delimited row copy = %q, want %q", got, want)
	}
}

func TestYankPendingCancelledByOtherKey(t *testing.T) {
	m := newLoadedModel(t, "a,b\nx,y\nz,w\n", ',', false, 60, 12, table.DefaultLimits())
	called := false
	m.writeClipboard = func(string) error {
		called = true
		return nil
	}
	m.moveTo(0, 0)

	if cmd := m.handleKey(keyMsg("y")); cmd == nil {
		t.Fatal("y returned no timeout command")
	}
	seq := m.yankSeq
	m.handleKey(keyMsg("down"))
	if m.yankPending {
		t.Fatal("other key did not cancel pending y")
	}
	if _, cmd := m.Update(yankTimeoutMsg{seq: seq}); cmd != nil {
		t.Error("stale timeout after cancellation returned a command")
	}
	if called {
		t.Error("cancelled y still copied")
	}
	if m.row != 1 {
		t.Errorf("row = %d, want 1", m.row)
	}
}

func TestCopyFailureIsShownSanitized(t *testing.T) {
	m := newLoadedModel(t, "a,b\nx,y\n", ',', false, 60, 12, table.DefaultLimits())
	m.moveTo(0, 1)
	m.writeClipboard = func(string) error {
		return errors.New("no clipboard \x1b[31mavailable")
	}

	if cmd := m.handleKey(keyMsg("y")); cmd == nil {
		t.Fatal("y returned no timeout command")
	}
	_, cmd := m.Update(yankTimeoutMsg{seq: m.yankSeq})
	if cmd == nil {
		t.Fatal("timeout returned no copy command")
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

	// A loaded empty cell still copies the empty string after the timeout.
	m.moveTo(0, 1)
	if cmd := m.handleKey(keyMsg("y")); cmd == nil {
		t.Fatal("y returned no command for a loaded empty cell")
	}
	_, cmd := m.Update(yankTimeoutMsg{seq: m.yankSeq})
	if cmd == nil {
		t.Fatal("timeout returned no command for a loaded empty cell")
	}
	m.Update(cmd())
	if !called {
		t.Error("clipboard writer not called for a loaded empty cell")
	}

	// An unloaded cell does not arm yank or invoke the clipboard.
	called = false
	m.cache.Clear()
	if cmd := m.handleKey(keyMsg("y")); cmd != nil {
		t.Error("y returned a command for an unloaded cell")
	}
	if m.yankPending {
		t.Error("unloaded cell armed pending y")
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
