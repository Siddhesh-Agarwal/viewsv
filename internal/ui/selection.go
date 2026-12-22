package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

// selectionRect returns the clamped rectangle between the selection anchor and
// the cursor. ok is false when no selection is active or the table is empty.
func (m *Model) selectionRect() (r0, r1, c0, c1 int, ok bool) {
	if !m.selecting || m.meta.Rows == 0 || m.meta.Cols == 0 {
		return 0, 0, 0, 0, false
	}
	ar := clamp(m.selRow, 0, m.meta.Rows-1)
	ac := clamp(m.selCol, 0, m.meta.Cols-1)
	cr := clamp(m.row, 0, m.meta.Rows-1)
	cc := clamp(m.col, 0, m.meta.Cols-1)
	r0, r1 = min(ar, cr), max(ar, cr)
	c0, c1 = min(ac, cc), max(ac, cc)
	return r0, r1, c0, c1, true
}

func (m *Model) clearSelection() {
	m.selecting = false
}

func (m *Model) startSelection() {
	if m.meta.Rows == 0 || m.meta.Cols == 0 {
		return
	}
	m.selecting = true
	m.selRow = m.row
	m.selCol = m.col
}

func (m *Model) clampSelection() {
	if !m.selecting {
		return
	}
	if m.meta.Rows == 0 || m.meta.Cols == 0 {
		m.clearSelection()
		return
	}
	m.selRow = clamp(m.selRow, 0, m.meta.Rows-1)
	m.selCol = clamp(m.selCol, 0, m.meta.Cols-1)
}

func copyFuncCmd(build func() (string, error), success string, write func(string) error) tea.Cmd {
	return func() tea.Msg {
		value, err := build()
		if err != nil {
			return copiedMsg{success: success, err: err}
		}
		return copiedMsg{success: success, err: write(value)}
	}
}

func (m *Model) copySelectionCmd() tea.Cmd {
	if m.store == nil || m.writeClipboard == nil {
		return nil
	}
	r0, r1, c0, c1, ok := m.selectionRect()
	if !ok {
		return nil
	}
	cols := make([]int, c1-c0+1)
	for i := range cols {
		cols[i] = c0 + i
	}
	store := m.store
	write := m.writeClipboard
	success := fmt.Sprintf("copied %d×%d", r1-r0+1, c1-c0+1)
	m.clearSelection()
	return copyFuncCmd(func() (string, error) {
		var b strings.Builder
		if _, err := store.WriteExport(&b, table.ExportTSV, r0, r1+1, cols, nil); err != nil {
			return "", err
		}
		return b.String(), nil
	}, success, write)
}

func (m *Model) copyColumnCmd() tea.Cmd {
	if m.meta.Indexing {
		m.notice = "still indexing…"
		return nil
	}
	if m.meta.Rows == 0 || m.meta.Cols == 0 || m.store == nil || m.writeClipboard == nil {
		return nil
	}
	col := m.col
	label := ""
	if col >= 0 && col < len(m.meta.Header) {
		label = m.meta.Header[col]
	}
	store := m.store
	write := m.writeClipboard
	rows := m.meta.Rows
	return copyFuncCmd(func() (string, error) {
		var b strings.Builder
		if _, err := store.WriteExport(&b, table.ExportTSV, 0, rows, []int{col}, []string{label}); err != nil {
			return "", err
		}
		return b.String(), nil
	}, "copied column", write)
}
