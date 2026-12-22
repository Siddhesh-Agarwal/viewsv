package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
	"github.com/siddhesh-agarwal/viewsv/internal/text"
)

const (
	minTermW = 20
	minTermH = 5
)

type colSpan struct {
	col   int
	width int // content width in terminal cells, not including padding
}

// padRight truncates s if needed and pads it with spaces to width cells.
func padRight(s string, width int) string {
	s = text.Truncate(s, width)
	if w := text.DisplayWidth(s); w < width {
		return s + strings.Repeat(" ", width-w)
	}
	return s
}

func padLineToWidth(line string, w int) string {
	if width := lipgloss.Width(line); width < w {
		return line + strings.Repeat(" ", w-width)
	}
	return line
}

func (m *Model) size() (int, int) {
	w, h := m.termW, m.termH
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 24
	}
	return w, h
}

func (m *Model) View() string {
	w, h := m.size()
	if w < minTermW || h < minTermH {
		return text.Truncate("Terminal too small", w)
	}
	if !m.loaded {
		return m.loadingView(w, h)
	}
	if m.loadErr != nil {
		return m.errorView(w, h)
	}
	if m.showHelp {
		return m.helpView(w, h)
	}
	if m.showCell {
		return m.cellView(w, h)
	}
	if m.showInfo {
		return m.infoView(w, h)
	}
	return m.tableView(w, h)
}

func (m *Model) loadingView(w, h int) string {
	label := text.Truncate("Loading "+m.filename+"…", max(1, w-2))
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, styleDim.Render(label))
}

func (m *Model) errorView(w, h int) string {
	msg := text.Sanitize(m.loadErr.Error())
	textW := w - 4
	if textW > 76 {
		textW = 76
	}
	if textW < 1 {
		textW = 1
	}
	lines := text.WrapWords(msg, textW)
	maxLines := h - 4
	if maxLines < 1 {
		maxLines = 1
	}
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		lines[len(lines)-1] = text.Truncate(lines[len(lines)-1]+"…", textW)
	}
	var b strings.Builder
	b.WriteString(styleError.Render("Error"))
	b.WriteString("\n\n")
	b.WriteString(strings.Join(lines, "\n"))
	b.WriteString("\n\n")
	b.WriteString(styleDim.Render("Press q to quit"))
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, b.String())
}

func (m *Model) gutterWidth() int {
	n := 1
	if m.meta.Rows > n {
		n = m.meta.Rows
	}
	return len(strconv.Itoa(n))
}

// visibleColumns returns the columns from leftCol that fit in width w.
func (m *Model) visibleColumns(gutterW, w int) []colSpan {
	if m.meta.Cols == 0 {
		return nil
	}
	remaining := w - (gutterW + 3) // gutter block + first separator
	if remaining < 1 {
		return nil
	}
	var spans []colSpan
	for c := m.leftCol; c < m.meta.Cols; c++ {
		if c < 0 || c >= len(m.meta.Widths) {
			break
		}
		cw := m.meta.Widths[c]
		cost := cw + 2
		if len(spans) > 0 {
			cost++ // separator between columns
		}
		if cost <= remaining {
			spans = append(spans, colSpan{col: c, width: cw})
			remaining -= cost
			continue
		}
		if len(spans) == 0 {
			// Always show at least part of the first visible column.
			if clip := remaining - 2; clip >= 1 {
				spans = append(spans, colSpan{col: c, width: clip})
			}
		}
		break
	}
	return spans
}

func (m *Model) headerLine(gutterW int, spans []colSpan) string {
	var b strings.Builder
	b.WriteString(strings.Repeat(" ", gutterW+2))
	if len(spans) == 0 {
		return b.String()
	}
	b.WriteString(styleSep.Render("│"))
	for i, sp := range spans {
		if i > 0 {
			b.WriteString(styleSep.Render("│"))
		}
		label := ""
		if sp.col >= 0 && sp.col < len(m.meta.Header) {
			label = m.meta.Header[sp.col]
		}
		label = padRight(text.Sanitize(label), sp.width)
		b.WriteString(styleHeader.Render(" " + label + " "))
	}
	return b.String()
}

func (m *Model) separatorLine(gutterW int, spans []colSpan) string {
	var b strings.Builder
	b.WriteString(strings.Repeat("─", gutterW+2))
	if len(spans) == 0 {
		return styleSep.Render(b.String())
	}
	b.WriteString("┼")
	for i, sp := range spans {
		if i > 0 {
			b.WriteString("┼")
		}
		b.WriteString(strings.Repeat("─", sp.width+2))
	}
	return styleSep.Render(b.String())
}

func (m *Model) dataLine(r, gutterW int, spans []colSpan) string {
	var b strings.Builder
	num := strconv.Itoa(r + 1)
	gutter := " " + strings.Repeat(" ", max(0, gutterW-len(num))) + num + " "
	if r == m.row {
		b.WriteString(styleGutterCur.Render(gutter))
	} else {
		b.WriteString(styleGutter.Render(gutter))
	}
	if len(spans) == 0 {
		return b.String()
	}
	b.WriteString(styleSep.Render("│"))
	var cb *table.CachedBlock
	if m.cache != nil {
		cb = m.cache.Lookup(r)
	}
	var record []string
	loaded := false
	if cb != nil {
		row := r - cb.Ref.StartRow
		if row >= 0 && row < len(cb.Rows) {
			record = cb.Rows[row]
			loaded = true
		}
	}
	sr0, sr1, sc0, sc1, hasSel := m.selectionRect()
	for i, sp := range spans {
		if i > 0 {
			b.WriteString(styleSep.Render("│"))
		}
		isCurrent := r == m.row && sp.col == m.col
		if !loaded {
			cell := " " + padRight("…", sp.width) + " "
			if isCurrent {
				b.WriteString(styleCurrent.Render(cell))
			} else {
				b.WriteString(styleDim.Render(cell))
			}
			continue
		}
		value := ""
		if sp.col >= 0 && sp.col < len(record) {
			value = record[sp.col]
		}
		cellText := padRight(text.Sanitize(value), sp.width)
		cell := " " + cellText + " "
		_, isMatch := cb.Flags[table.Pos{Row: r, Col: sp.col}]
		isMatch = isMatch && cb.FlagsSeq == m.searchSeq
		selected := hasSel && r >= sr0 && r <= sr1 && sp.col >= sc0 && sp.col <= sc1
		switch {
		case isCurrent && isMatch:
			b.WriteString(styleCurrentMatch.Render(cell))
		case isCurrent:
			b.WriteString(styleCurrent.Render(cell))
		case selected && isMatch:
			b.WriteString(styleSelectedMatch.Render(cell))
		case selected:
			b.WriteString(styleSelected.Render(cell))
		case isMatch:
			b.WriteString(styleMatch.Render(cell))
		default:
			b.WriteString(cell)
		}
	}
	return b.String()
}

func (m *Model) indexingProgress(snap table.Snapshot) string {
	if !snap.Indexing {
		return ""
	}
	if snap.TotalBytes > 0 {
		pct := int(snap.IndexedBytes * 100 / snap.TotalBytes)
		pct = clamp(pct, 0, 100)
		return fmt.Sprintf("indexing %d%%", pct)
	}
	if snap.IndexedBytes > 0 {
		return fmt.Sprintf("indexing %d KB", (snap.IndexedBytes+1023)/1024)
	}
	return "indexing…"
}

func (m *Model) statusText() string {
	if m.store == nil {
		return " " + m.filename + " "
	}
	parts := []string{m.filename}
	if m.meta.Indexing {
		if prog := m.indexingProgress(m.meta); prog != "" {
			parts = append(parts, prog)
		}
	}
	nRows := m.meta.Rows
	if nRows == 0 {
		if !m.meta.Indexing {
			parts = append(parts, "0 rows")
		}
		parts = append(parts, fmt.Sprintf("%d cols", m.meta.Cols))
	} else {
		if m.meta.Indexing {
			parts = append(parts, fmt.Sprintf("row %d", m.row+1))
		} else {
			parts = append(parts, fmt.Sprintf("row %d/%d", m.row+1, nRows))
		}
		if m.meta.Cols > 0 {
			parts = append(parts, fmt.Sprintf("col %d/%d", m.col+1, m.meta.Cols))
		}
	}
	if m.selecting {
		if r0, r1, c0, c1, ok := m.selectionRect(); ok {
			parts = append(parts, fmt.Sprintf("sel %d×%d", r1-r0+1, c1-c0+1))
		}
	}
	if m.pendingLoadRow >= 0 {
		parts = append(parts, "loading…")
	}
	if m.query != "" {
		prefix := "/"
		if m.queryRegex {
			prefix = "re/"
		}
		label := prefix
		if m.queryCol >= 0 {
			label = fmt.Sprintf("search col %d: %s", m.queryCol+1, prefix)
		}
		switch {
		case m.searchErr != "":
			parts = append(parts, fmt.Sprintf("%s%s  search failed: %s", label, text.Sanitize(m.query), text.Sanitize(m.searchErr)))
		case m.searchRunning:
			parts = append(parts, label+text.Sanitize(m.query)+"  searching…")
		default:
			n := 0
			if m.hits != nil {
				n = m.hitCount
			}
			parts = append(parts, fmt.Sprintf("%s%s  %s", label, text.Sanitize(m.query), matchCountText(n)))
		}
	}
	if m.notice != "" {
		parts = append(parts, text.Sanitize(m.notice))
	}
	return " " + strings.Join(parts, "  ·  ") + " "
}

func matchCountText(n int) string {
	if n == 1 {
		return "1 match"
	}
	return fmt.Sprintf("%d matches", n)
}

func (m *Model) statusLine(w int) string {
	line := padRight(text.Truncate(m.statusText(), w), w)
	return styleStatus.Render(line)
}

// bottomLine renders the status bar, or the search/goto input while typing.
func (m *Model) bottomLine(w int) string {
	if m.searching || m.gotoing {
		return padLineToWidth(m.input.View(), w)
	}
	return m.statusLine(w)
}

func (m *Model) tableView(w, h int) string {
	if m.meta.Cols == 0 {
		areaRows := max(0, h-1)
		mid := areaRows / 2
		lines := make([]string, 0, h)
		for i := 0; i < areaRows; i++ {
			if i == mid {
				lines = append(lines, lipgloss.PlaceHorizontal(w, lipgloss.Center, styleDim.Render("(empty file)")))
			} else {
				lines = append(lines, strings.Repeat(" ", w))
			}
		}
		lines = append(lines, m.bottomLine(w))
		return strings.Join(lines, "\n")
	}

	gutterW := m.gutterWidth()
	spans := m.visibleColumns(gutterW, w)
	lines := make([]string, 0, h)
	lines = append(lines, padLineToWidth(m.headerLine(gutterW, spans), w))
	lines = append(lines, padLineToWidth(m.separatorLine(gutterW, spans), w))

	dataH := max(0, h-3)
	for i := 0; i < dataH; i++ {
		if m.meta.Rows == 0 {
			if i == 0 {
				label := "(no data rows)"
				if m.meta.Indexing {
					label = "(indexing…)"
				}
				lines = append(lines, padLineToWidth(" "+styleDim.Render(label), w))
			} else {
				lines = append(lines, strings.Repeat(" ", w))
			}
			continue
		}
		r := m.topRow + i
		if r >= m.meta.Rows {
			lines = append(lines, strings.Repeat(" ", w))
			continue
		}
		lines = append(lines, padLineToWidth(m.dataLine(r, gutterW, spans), w))
	}
	lines = append(lines, m.bottomLine(w))
	return strings.Join(lines[:h], "\n")
}
