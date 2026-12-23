package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/siddhesh-agarwal/viewsv/internal/text"
)

const (
	maxPopupWidth = 80
	maxHelpWidth  = 64
)

type helpEntry struct {
	keys string
	desc string
}

var helpEntries = []helpEntry{
	{"↑/k ↓/j", "move up / down"},
	{"←/h →/l", "move left / right"},
	{"PgUp PgDn", "page up / down"},
	{"g / G", "first / last row"},
	{":N / :N$M", "go to row N / row N col M"},
	{"0 / $M", "first col / goto col M (empty=last)"},
	{":export <path>", "export selection or all rows"},
	{"Enter", "full cell value"},
	{"p", "toggle pretty/raw JSON in cell popup"},
	{"y / yy", "copy cell / row"},
	{"v", "select cells (y copies as TSV)"},
	{"Y", "copy column"},
	{"/ / $/", "search all cells / column"},
	{"Ctrl+R", "toggle regex search"},
	{"n / N", "next / previous match"},
	{"Esc", "clear search / close overlay"},
	{"i", "file info and schema"},
	{"?", "help"},
	{"q / Ctrl+C", "quit"},
}

// popupLayout returns the popup's inner content width, how many value lines
// fit, and whether the title and footer lines are shown. The box adds a border
// (2 columns, 2 rows) and padding (4 columns, 2 rows).
func (m *Model) popupLayout(w, h int) (innerW, visible int, showTitle, showFooter bool) {
	innerW = min(max(1, w-6), maxPopupWidth)
	avail := max(1, h-4)
	switch {
	case avail == 1:
		return innerW, 1, false, false
	case avail == 2:
		return innerW, 1, true, false
	default:
		return innerW, avail - 2, true, true
	}
}

// popupValueLines returns the full cell value, escaped and wrapped to innerW.
// Valid JSON object/array cells are pretty-printed unless raw mode is on.
func (m *Model) popupValueLines(innerW int) []string {
	value := m.cellValue
	if m.cellIsJSON && !m.cellRaw {
		if pretty, ok := prettyJSON(value); ok {
			lines := strings.Split(pretty, "\n")
			for i := range lines {
				lines[i] = text.Sanitize(lines[i])
			}
			return text.WrapText(strings.Join(lines, "\n"), innerW)
		}
	}
	return text.WrapText(text.Sanitize(value), innerW)
}

func (m *Model) popupMaxScroll() int {
	w, h := m.size()
	innerW, visible, _, _ := m.popupLayout(w, h)
	lines := m.popupValueLines(innerW)
	return max(0, len(lines)-visible)
}

func (m *Model) clampCellScroll() {
	m.cellScroll = clamp(m.cellScroll, 0, m.popupMaxScroll())
}

func (m *Model) openCellPopup() {
	if m.meta.Cols == 0 || m.meta.Rows == 0 || m.row < 0 || m.row >= m.meta.Rows || m.col < 0 || m.col >= m.meta.Cols {
		return
	}
	value, loaded := m.cellAt(m.row, m.col)
	if !loaded {
		return
	}
	m.cellValue = value
	m.showCell = true
	m.showHelp = false
	m.cellScroll = 0
	m.cellRaw = false
	_, m.cellIsJSON = prettyJSON(value)
}

func (m *Model) cellView(w, h int) string {
	innerW, visible, showTitle, showFooter := m.popupLayout(w, h)
	lines := m.popupValueLines(innerW)
	maxScroll := max(0, len(lines)-visible)
	start := clamp(m.cellScroll, 0, maxScroll)
	end := min(len(lines), start+visible)

	content := make([]string, 0, visible+2)
	if showTitle {
		title := fmt.Sprintf("Row %d, Col %d", m.row+1, m.col+1)
		if m.col >= 0 && m.col < len(m.meta.Header) {
			if label := text.Sanitize(m.meta.Header[m.col]); label != "" {
				title += " · " + label
			}
		}
		content = append(content, padLineToWidth(styleTitle.Render(text.Truncate(title, innerW)), innerW))
	}
	for i := start; i < end; i++ {
		content = append(content, padRight(lines[i], innerW))
	}
	if showFooter {
		content = append(content, padLineToWidth(styleDim.Render(popupFooter(start, end, len(lines), visible, innerW, m.cellIsJSON)), innerW))
	}
	box := styleBox.Render(strings.Join(content, "\n"))
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, box)
}

// popupFooter picks the most detailed footer that fits in width cells.
func popupFooter(start, end, total, visible, width int, canPretty bool) string {
	if total <= visible {
		if canPretty {
			if c := "p raw/pretty · Enter/Esc close"; text.DisplayWidth(c) <= width {
				return c
			}
		}
		return text.Truncate("Enter/Esc close", width)
	}
	var candidates []string
	if canPretty {
		candidates = []string{
			fmt.Sprintf("lines %d-%d of %d · ↑/↓ PgUp/PgDn scroll · p raw/pretty · Enter/Esc close", start+1, end, total),
			fmt.Sprintf("lines %d-%d of %d · ↑/↓ scroll · p raw/pretty · Enter/Esc close", start+1, end, total),
			fmt.Sprintf("%d-%d/%d · p raw/pretty · Enter/Esc close", start+1, end, total),
			fmt.Sprintf("%d-%d/%d · p raw/pretty · Esc", start+1, end, total),
			fmt.Sprintf("%d-%d/%d · Esc", start+1, end, total),
		}
	} else {
		candidates = []string{
			fmt.Sprintf("lines %d-%d of %d · ↑/↓ PgUp/PgDn scroll · Enter/Esc close", start+1, end, total),
			fmt.Sprintf("lines %d-%d of %d · ↑/↓ scroll · Enter/Esc close", start+1, end, total),
			fmt.Sprintf("%d-%d/%d · Enter/Esc close", start+1, end, total),
			fmt.Sprintf("%d-%d/%d · Esc close", start+1, end, total),
		}
	}
	for _, c := range candidates {
		if text.DisplayWidth(c) <= width {
			return c
		}
	}
	return text.Truncate(candidates[len(candidates)-1], width)
}

func helpBodyLines(innerW int) []string {
	keyW := 0
	for _, entry := range helpEntries {
		if w := text.DisplayWidth(entry.keys); w > keyW {
			keyW = w
		}
	}
	const gap = 2
	descW := innerW - keyW - gap
	var body []string
	for _, entry := range helpEntries {
		if descW < 8 {
			body = append(body, text.WrapText(entry.keys, innerW)...)
			body = append(body, text.WrapWords(entry.desc, innerW)...)
			continue
		}
		wrapped := text.WrapWords(entry.desc, descW)
		indent := keyW + gap
		for i, line := range wrapped {
			if i == 0 {
				body = append(body, padRight(entry.keys, keyW)+strings.Repeat(" ", gap)+line)
			} else {
				body = append(body, strings.Repeat(" ", indent)+line)
			}
		}
	}
	return body
}

// helpLayout returns the help box's inner width, visible body lines, and
// whether title/footer lines are shown.
func (m *Model) helpLayout(w, h int) (innerW, visible int, showTitle, showFooter bool) {
	innerW = min(max(1, w-6), maxHelpWidth)
	avail := max(1, h-4)
	switch {
	case avail >= 4:
		return innerW, avail - 2, true, true
	case avail >= 2:
		return innerW, avail - 1, true, false
	default:
		return innerW, 1, false, false
	}
}

func (m *Model) helpMaxScroll() int {
	w, h := m.size()
	innerW, visible, _, _ := m.helpLayout(w, h)
	return max(0, len(helpBodyLines(innerW))-visible)
}

func (m *Model) clampHelpScroll() {
	m.helpScroll = clamp(m.helpScroll, 0, m.helpMaxScroll())
}

func helpFooter(start, end, total, visible, width int) string {
	if total <= visible {
		return text.Truncate("? or Esc to close", width)
	}
	candidates := []string{
		"↑/↓ PgUp/PgDn scroll · ? or Esc close",
		"↑/↓ scroll · ? or Esc close",
		"↑/↓ · Esc close",
	}
	for _, c := range candidates {
		if text.DisplayWidth(c) <= width {
			return c
		}
	}
	return text.Truncate(candidates[len(candidates)-1], width)
}

func (m *Model) helpView(w, h int) string {
	innerW, visible, showTitle, showFooter := m.helpLayout(w, h)
	body := helpBodyLines(innerW)
	maxScroll := max(0, len(body)-visible)
	start := clamp(m.helpScroll, 0, maxScroll)
	end := min(len(body), start+visible)

	content := make([]string, 0, visible+2)
	if showTitle {
		title := "viewsv — keys"
		if len(body) > visible {
			title = fmt.Sprintf("viewsv — keys (%d-%d/%d)", start+1, end, len(body))
		}
		content = append(content, padLineToWidth(styleTitle.Render(text.Truncate(title, innerW)), innerW))
	}
	for i := start; i < end; i++ {
		content = append(content, padRight(body[i], innerW))
	}
	if showFooter {
		content = append(content, padLineToWidth(styleDim.Render(helpFooter(start, end, len(body), visible, innerW)), innerW))
	}
	box := styleBox.Render(strings.Join(content, "\n"))
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, box)
}
