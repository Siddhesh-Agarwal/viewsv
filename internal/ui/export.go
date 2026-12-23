package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

type exportedMsg struct {
	rows int
	path string
	err  error
}

// parsePromptCommand splits a : prompt command at the first space.
func parsePromptCommand(value string) (word, rest string) {
	if i := strings.IndexByte(value, ' '); i >= 0 {
		return value[:i], value[i+1:]
	}
	return value, ""
}

func sameInputFile(path, input string) bool {
	if input == "" {
		return false
	}
	ap, err1 := filepath.Abs(path)
	ai, err2 := filepath.Abs(input)
	if err1 == nil && err2 == nil && filepath.Clean(ap) == filepath.Clean(ai) {
		return true
	}
	sp, err := os.Stat(path)
	if err != nil {
		return false
	}
	si, err := os.Stat(input)
	if err != nil {
		return false
	}
	return os.SameFile(sp, si)
}

func (m *Model) startExport(path string) tea.Cmd {
	if path == "" {
		m.notice = "export: missing path"
		return nil
	}
	if m.exporting {
		m.notice = "export already running"
		return nil
	}
	if m.store == nil {
		return nil
	}
	format, ok := table.ExportFormatForPath(path)
	if !ok {
		m.notice = "export: unsupported extension (use .csv, .tsv, .json, or .jsonl)"
		return nil
	}

	var (
		start, end int
		cols       []int
		header     []string
	)
	if r0, r1, c0, c1, sel := m.selectionRect(); sel {
		start, end = r0, r1+1
		cols = make([]int, c1-c0+1)
		header = make([]string, len(cols))
		for i := range cols {
			cols[i] = c0 + i
			if cols[i] < len(m.meta.Header) {
				header[i] = m.meta.Header[cols[i]]
			}
		}
	} else {
		if m.meta.Indexing {
			m.notice = "still indexing…"
			return nil
		}
		if m.meta.Cols == 0 {
			m.notice = "export: nothing to export"
			return nil
		}
		start, end = 0, m.meta.Rows
		cols = make([]int, m.meta.Cols)
		header = make([]string, m.meta.Cols)
		for i := 0; i < m.meta.Cols; i++ {
			cols[i] = i
			if i < len(m.meta.Header) {
				header[i] = m.meta.Header[i]
			}
		}
	}

	if m.file != "" && sameInputFile(path, m.file) {
		m.notice = "export: refusing to overwrite input file"
		return nil
	}

	store := m.store
	m.exporting = true
	m.notice = "exporting…"
	return func() tea.Msg {
		rows, err := store.ExportFile(path, format, start, end, cols, header)
		return exportedMsg{rows: rows, path: path, err: err}
	}
}

func (m *Model) exportResultNotice(msg exportedMsg) {
	if msg.err != nil {
		m.notice = "export failed: " + msg.err.Error()
		return
	}
	m.notice = fmt.Sprintf("exported %d rows to %s", msg.rows, msg.path)
}
