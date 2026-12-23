package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
	"github.com/siddhesh-agarwal/viewsv/internal/text"
)

const maxInfoWidth = 80

type infoMsg struct {
	info table.Info
}

func infoCmd(store *table.Store) tea.Cmd {
	return func() tea.Msg {
		if store == nil {
			return infoMsg{}
		}
		return infoMsg{info: store.Info()}
	}
}

// infoLayout returns the info box's inner width, visible body lines, and
// whether title and footer lines are shown.
func (m *Model) infoLayout(w, h int) (innerW, visible int, showTitle, showFooter bool) {
	innerW = min(max(1, w-6), maxInfoWidth)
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

func (m *Model) infoMaxScroll() int {
	w, h := m.size()
	innerW, visible, _, _ := m.infoLayout(w, h)
	return max(0, len(m.infoBodyLines(innerW))-visible)
}

func (m *Model) clampInfoScroll() {
	m.infoScroll = clamp(m.infoScroll, 0, m.infoMaxScroll())
}

func formatInfoBytes(n int64) string {
	if n < 0 {
		return "stdin"
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for n/div >= unit && exp < 4 {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}

func (m *Model) infoBodyLines(innerW int) []string {
	var lines []string
	add := func(s string) {
		lines = append(lines, text.WrapText(text.Sanitize(s), innerW)...)
	}
	if !m.infoLoaded {
		add("Loading…")
		return lines
	}
	info := m.info
	add(info.Name)

	rows := fmt.Sprintf("Rows: %d", info.Rows)
	switch {
	case info.TotalRows >= 0 && info.TotalRows != info.Rows:
		rows = fmt.Sprintf("Rows: %d of %d", info.Rows, info.TotalRows)
	case info.TotalRows < 0:
		rows = fmt.Sprintf("Rows: %d (total unknown)", info.Rows)
	}
	if info.Indexing {
		rows += " · indexing"
	}
	add(fmt.Sprintf("Format: %s · Size: %s · %s · Columns: %d",
		info.Format, formatInfoBytes(info.SizeBytes), rows, info.Cols))
	if info.Format == "CSV" && info.Delimiter != 0 {
		add(fmt.Sprintf("Delimiter: %q", info.Delimiter))
	}

	if len(info.Columns) > 0 {
		add("")
		add("Columns")
		for i, col := range info.Columns {
			if col.PhysicalType != "" || col.LogicalType != "" || col.Compression != "" {
				parts := []string{fmt.Sprintf("%d", i+1), col.Name, col.PhysicalType}
				if col.LogicalType != "" {
					parts = append(parts, col.LogicalType)
				}
				if col.Optional {
					parts = append(parts, "optional")
				} else {
					parts = append(parts, "required")
				}
				if col.Compression != "" {
					parts = append(parts, col.Compression)
				}
				add("  " + strings.Join(parts, "  "))
			} else {
				add(fmt.Sprintf("  %d  %s", i+1, col.Name))
			}
		}
	}

	if len(info.RowGroups) > 0 {
		add("")
		add(fmt.Sprintf("Row groups (%d)", len(info.RowGroups)))
		for i, rg := range info.RowGroups {
			add(fmt.Sprintf("  %d  %d rows  compressed %s  uncompressed %s",
				i+1, rg.Rows, formatInfoBytes(rg.CompressedBytes), formatInfoBytes(rg.UncompressedBytes)))
		}
	}
	if info.CreatedBy != "" {
		add("Created by: " + info.CreatedBy)
	}
	if len(info.Metadata) > 0 {
		add("Metadata")
		for _, kv := range info.Metadata {
			add(fmt.Sprintf("  %s = %s", kv.Key, kv.Value))
		}
	}
	return lines
}

func infoFooter(start, end, total, visible, width int) string {
	if total <= visible {
		return text.Truncate("Esc close", width)
	}
	candidates := []string{
		fmt.Sprintf("lines %d-%d of %d · ↑/↓ PgUp/PgDn scroll · Esc close", start+1, end, total),
		fmt.Sprintf("lines %d-%d of %d · ↑/↓ scroll · Esc close", start+1, end, total),
		fmt.Sprintf("%d-%d/%d · Esc close", start+1, end, total),
		fmt.Sprintf("%d-%d/%d · Esc", start+1, end, total),
	}
	for _, c := range candidates {
		if text.DisplayWidth(c) <= width {
			return c
		}
	}
	return text.Truncate(candidates[len(candidates)-1], width)
}

func (m *Model) infoView(w, h int) string {
	innerW, visible, showTitle, showFooter := m.infoLayout(w, h)
	body := m.infoBodyLines(innerW)
	maxScroll := max(0, len(body)-visible)
	start := clamp(m.infoScroll, 0, maxScroll)
	end := min(len(body), start+visible)

	content := make([]string, 0, visible+2)
	if showTitle {
		title := "viewsv — info"
		if len(body) > visible {
			title = fmt.Sprintf("viewsv — info (%d-%d/%d)", start+1, end, len(body))
		}
		content = append(content, padLineToWidth(styleTitle.Render(text.Truncate(title, innerW)), innerW))
	}
	for i := start; i < end; i++ {
		content = append(content, padRight(body[i], innerW))
	}
	if showFooter {
		content = append(content, padLineToWidth(styleDim.Render(infoFooter(start, end, len(body), visible, innerW)), innerW))
	}
	box := styleBox.Render(strings.Join(content, "\n"))
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, box)
}
