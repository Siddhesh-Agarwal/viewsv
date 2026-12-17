package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

const (
	maxColWidth = 40
	minTermW    = 20
	minTermH    = 5
)

type colSpan struct {
	col   int
	width int // content width in terminal cells, not including padding
}

// columnWidths measures every column, capped at maxWidth cells.
func columnWidths(g *Grid, maxWidth int) []int {
	widths := make([]int, g.Cols)
	for c := 0; c < g.Cols; c++ {
		w := displayWidth(sanitize(g.Header[c]))
		for r := range g.Rows {
			if c < len(g.Rows[r]) {
				if cw := displayWidth(sanitize(g.Rows[r][c])); cw > w {
					w = cw
				}
			}
		}
		if w > maxWidth {
			w = maxWidth
		}
		if w < 1 {
			w = 1
		}
		widths[c] = w
	}
	return widths
}

// padRight truncates s if needed and pads it with spaces to width cells.
func padRight(s string, width int) string {
	s = truncate(s, width)
	if w := displayWidth(s); w < width {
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
		return truncate("Terminal too small", w)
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
	return m.tableView(w, h)
}

func (m *Model) loadingView(w, h int) string {
	text := truncate("Loading "+m.filename+"…", max(1, w-2))
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, styleDim.Render(text))
}

func (m *Model) errorView(w, h int) string {
	msg := sanitize(m.loadErr.Error())
	textW := w - 4
	if textW > 76 {
		textW = 76
	}
	if textW < 1 {
		textW = 1
	}
	lines := wrapWords(msg, textW)
	maxLines := h - 4
	if maxLines < 1 {
		maxLines = 1
	}
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		lines[len(lines)-1] = truncate(lines[len(lines)-1]+"…", textW)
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
	if m.grid != nil && len(m.grid.Rows) > n {
		n = len(m.grid.Rows)
	}
	return len(strconv.Itoa(n))
}

// visibleColumns returns the columns from leftCol that fit in width w.
func (m *Model) visibleColumns(gutterW, w int) []colSpan {
	g := m.grid
	if g == nil || g.Cols == 0 {
		return nil
	}
	remaining := w - (gutterW + 3) // gutter block + first separator
	if remaining < 1 {
		return nil
	}
	var spans []colSpan
	for c := m.leftCol; c < g.Cols; c++ {
		if c < 0 || c >= len(m.widths) {
			break
		}
		cw := m.widths[c]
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
		text := padRight(sanitize(m.grid.Header[sp.col]), sp.width)
		b.WriteString(styleHeader.Render(" " + text + " "))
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
	for i, sp := range spans {
		if i > 0 {
			b.WriteString(styleSep.Render("│"))
		}
		text := padRight(sanitize(m.grid.Rows[r][sp.col]), sp.width)
		cell := " " + text + " "
		_, isMatch := m.matchSet[Pos{Row: r, Col: sp.col}]
		isCurrent := r == m.row && sp.col == m.col
		switch {
		case isCurrent && isMatch:
			b.WriteString(styleCurrentMatch.Render(cell))
		case isCurrent:
			b.WriteString(styleCurrent.Render(cell))
		case isMatch:
			b.WriteString(styleMatch.Render(cell))
		default:
			b.WriteString(cell)
		}
	}
	return b.String()
}

func (m *Model) statusText() string {
	if m.grid == nil {
		return " " + m.filename + " "
	}
	parts := []string{m.filename}
	nRows := len(m.grid.Rows)
	if nRows == 0 {
		parts = append(parts, "0 rows", fmt.Sprintf("%d cols", m.grid.Cols))
	} else {
		parts = append(parts, fmt.Sprintf("row %d/%d", m.row+1, nRows))
		if m.grid.Cols > 0 {
			parts = append(parts, fmt.Sprintf("col %d/%d", m.col+1, m.grid.Cols))
		}
	}
	if m.query != "" {
		if m.searchRunning {
			parts = append(parts, "/"+sanitize(m.query)+"  searching…")
		} else {
			parts = append(parts, fmt.Sprintf("/%s  %s", sanitize(m.query), matchCountText(len(m.matches))))
		}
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
	text := padRight(truncate(m.statusText(), w), w)
	return styleStatus.Render(text)
}

// bottomLine renders the status bar, or the search input while typing.
func (m *Model) bottomLine(w int) string {
	if m.searching {
		return padLineToWidth(m.input.View(), w)
	}
	return m.statusLine(w)
}

func (m *Model) tableView(w, h int) string {
	g := m.grid
	if g == nil || g.Cols == 0 {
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
		if len(g.Rows) == 0 {
			if i == 0 {
				lines = append(lines, padLineToWidth(" "+styleDim.Render("(no data rows)"), w))
			} else {
				lines = append(lines, strings.Repeat(" ", w))
			}
			continue
		}
		r := m.topRow + i
		if r >= len(g.Rows) {
			lines = append(lines, strings.Repeat(" ", w))
			continue
		}
		lines = append(lines, padLineToWidth(m.dataLine(r, gutterW, spans), w))
	}
	lines = append(lines, m.bottomLine(w))
	return strings.Join(lines[:h], "\n")
}
