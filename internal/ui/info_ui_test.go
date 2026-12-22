package ui

import (
	"bytes"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/parquet-go/parquet-go"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

func TestInfoOverlayCSVFlow(t *testing.T) {
	m := newLoadedModel(t, "a,b\n1,2\n3,4\n", ',', false, 60, 16, table.DefaultLimits())

	cmd := m.handleKey(keyMsg("i"))
	if !m.showInfo || m.infoLoaded {
		t.Fatalf("after i: showInfo=%v infoLoaded=%v, want true/false", m.showInfo, m.infoLoaded)
	}
	if cmd == nil {
		t.Fatal("i returned no info command")
	}
	if plain := ansi.Strip(m.View()); !strings.Contains(plain, "Loading") {
		t.Errorf("view while loading info = %q, want Loading", plain)
	}
	msg := cmd()
	if _, ok := msg.(infoMsg); !ok {
		t.Fatalf("info command returned %T, want infoMsg", msg)
	}
	m.Update(msg)
	if !m.infoLoaded {
		t.Fatal("infoMsg did not mark info loaded")
	}
	plain := ansi.Strip(m.View())
	for _, want := range []string{"t.csv", "CSV", "Delimiter", "a", "b"} {
		if !strings.Contains(plain, want) {
			t.Errorf("info view missing %q:\n%s", want, plain)
		}
	}

	rowBefore := m.row
	m.handleKey(keyMsg("j"))
	if m.row != rowBefore {
		t.Errorf("j in info moved table cursor to %d", m.row)
	}
	m.handleKey(keyMsg("x"))
	if !m.showInfo || m.row != rowBefore {
		t.Error("unhandled key escaped info overlay or moved cursor")
	}
	if cmd := m.handleKey(keyMsg("q")); cmd == nil {
		t.Error("q in info did not return quit")
	} else if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Errorf("q in info returned %T, want tea.QuitMsg", cmd())
	}

	m.handleKey(keyMsg("esc"))
	if m.showInfo || m.infoScroll != 0 {
		t.Errorf("esc close: showInfo=%v scroll=%d, want false/0", m.showInfo, m.infoScroll)
	}
	if cmd := m.handleKey(keyMsg("i")); cmd == nil || !m.showInfo {
		t.Fatal("reopen with i failed")
	}
	m.handleKey(keyMsg("i"))
	if m.showInfo {
		t.Error("i did not close info overlay")
	}
	if cmd := m.handleKey(keyMsg("i")); cmd == nil || !m.showInfo {
		t.Fatal("second reopen with i failed")
	}
	m.handleKey(keyMsg("enter"))
	if m.showInfo {
		t.Error("enter did not close info overlay")
	}
}

func TestInfoOverlayScrolling(t *testing.T) {
	m := makeNavModel(t, 2, 2, 40, 8)
	m.showInfo = true
	m.infoLoaded = true
	m.info = table.Info{
		Name: "x.csv", Format: "CSV", Delimiter: ',', SizeBytes: 10,
		Rows: 1, TotalRows: 1, Cols: 2,
		Columns: []table.ColumnInfo{{Name: "a"}, {Name: "b"}},
	}
	if m.infoMaxScroll() == 0 {
		t.Fatal("expected synthetic info to be scrollable")
	}
	m.handleKey(keyMsg("j"))
	if m.infoScroll != 1 {
		t.Errorf("j infoScroll = %d, want 1", m.infoScroll)
	}
	m.handleKey(keyMsg("G"))
	if m.infoScroll != m.infoMaxScroll() {
		t.Errorf("G infoScroll = %d, want %d", m.infoScroll, m.infoMaxScroll())
	}
	m.handleKey(keyMsg("g"))
	if m.infoScroll != 0 {
		t.Errorf("g infoScroll = %d, want 0", m.infoScroll)
	}
	m.handleKey(keyMsg("pgdown"))
	if m.infoScroll == 0 {
		t.Error("pgdown did not scroll info")
	}
	m.handleKey(keyMsg("pgup"))
	m.handleKey(keyMsg("pgup"))
	if m.infoScroll != 0 {
		t.Errorf("pgup infoScroll = %d, want 0", m.infoScroll)
	}
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 40})
	if m.infoScroll != 0 {
		t.Errorf("resize did not clamp infoScroll: %d", m.infoScroll)
	}
}

func TestInfoOverlayParquet(t *testing.T) {
	data := parquetUIFixture(t, []parquetUIRow{
		{Name: "Al", Note: "short"},
		{Name: "Beatrice", Note: "longer"},
		{Name: "Cara", Note: "more"},
	}, parquet.MaxRowsPerRowGroup(2), parquet.Compression(&parquet.Snappy))
	lim := table.DefaultLimits()
	m := newModelWithLimits("", "people.parquet", 0, false, lim)
	m.stdin = bytes.NewReader(data)
	m.termW, m.termH = 70, 20
	t.Cleanup(m.Close)
	msg := m.Init()()
	opened, ok := msg.(openedMsg)
	if !ok || opened.err != nil {
		t.Fatalf("open parquet: %#v", msg)
	}
	_, next := m.Update(opened)
	drainCommands(t, m, next)

	cmd := m.handleKey(keyMsg("i"))
	if cmd == nil {
		t.Fatal("i returned no info command")
	}
	m.Update(cmd())
	plain := ansi.Strip(m.View())
	for _, want := range []string{"people.parquet", "Parquet", "BYTE_ARRAY", "required", "SNAPPY", "Row groups (2)", "name", "note"} {
		if !strings.Contains(plain, want) {
			t.Errorf("parquet info view missing %q:\n%s", want, plain)
		}
	}
}

func TestInfoBodyLines(t *testing.T) {
	join := func(info table.Info) string {
		m := &Model{showInfo: true, infoLoaded: true, info: info}
		return strings.Join(m.infoBodyLines(80), "\n")
	}

	unknown := join(table.Info{
		Name: "x.csv", Format: "CSV", Delimiter: ',', SizeBytes: -1,
		Rows: 10, TotalRows: -1, Cols: 1,
		Columns: []table.ColumnInfo{{Name: "a"}},
	})
	if !strings.Contains(unknown, "stdin") {
		t.Errorf("unknown size not shown as stdin:\n%s", unknown)
	}
	if !strings.Contains(unknown, "total unknown") {
		t.Errorf("unknown total not labelled:\n%s", unknown)
	}
	if !strings.Contains(unknown, "10") {
		t.Errorf("visible row count missing:\n%s", unknown)
	}

	limited := join(table.Info{
		Name: "x.csv", Format: "CSV", Rows: 5, TotalRows: 100, Cols: 1,
		Indexing: true,
		Columns:  []table.ColumnInfo{{Name: "a"}},
	})
	if !strings.Contains(limited, "5 of 100") {
		t.Errorf("limited rows not shown as 5 of 100:\n%s", limited)
	}
	if !strings.Contains(limited, "indexing") {
		t.Errorf("indexing state missing:\n%s", limited)
	}

	parquet := join(table.Info{
		Name: "p.parquet", Format: "Parquet", SizeBytes: 4096, Rows: 7, TotalRows: 7, Cols: 1,
		Columns: []table.ColumnInfo{{
			Name: "amount", PhysicalType: "INT64", LogicalType: "DECIMAL(10,2)",
			Optional: true, Compression: "SNAPPY",
		}},
		RowGroups: []table.RowGroupInfo{{Rows: 7, CompressedBytes: 100, UncompressedBytes: 200}},
		CreatedBy: "testapp 1.0",
		Metadata:  []table.KeyValue{{Key: "owner", Value: "data"}},
	})
	for _, want := range []string{"p.parquet", "Parquet", "4.0 KB", "7", "amount", "INT64", "DECIMAL(10,2)", "optional", "SNAPPY", "Row groups (1)", "compressed", "Created by: testapp 1.0", "owner = data"} {
		if !strings.Contains(parquet, want) {
			t.Errorf("parquet info missing %q:\n%s", want, parquet)
		}
	}

	plain := join(table.Info{Name: "x.csv", Format: "CSV", Rows: 1, TotalRows: 1, Cols: 1, Columns: []table.ColumnInfo{{Name: "a"}}})
	if strings.Contains(plain, "Created by") || strings.Contains(plain, "Metadata") || strings.Contains(plain, "Row groups") {
		t.Errorf("empty sections rendered:\n%s", plain)
	}
}

func TestInfoOpensFromMainModeOnly(t *testing.T) {
	m := makeNavModel(t, 4, 3, 60, 12)
	m.moveTo(0, 0)
	m.handleKey(keyMsg("v"))
	m.handleKey(keyMsg("i"))
	if !m.showInfo {
		t.Fatal("i did not open info from main mode")
	}
	if m.selecting {
		t.Error("opening info did not clear selection")
	}
	m.handleKey(keyMsg("esc"))

	m.handleKey(keyMsg("/"))
	m.handleKey(keyMsg("i"))
	if m.showInfo {
		t.Error("i opened info while typing search")
	}
	if m.input.Value() != "i" {
		t.Errorf("search input = %q, want i", m.input.Value())
	}
	m.handleKey(keyMsg("esc"))

	m.handleKey(keyMsg(":"))
	m.handleKey(keyMsg("i"))
	if m.showInfo {
		t.Error("i opened info while typing command")
	}
	m.handleKey(keyMsg("esc"))

	m.moveTo(0, 0)
	m.handleKey(keyMsg("enter"))
	if !m.showCell {
		t.Fatal("cell popup did not open")
	}
	m.handleKey(keyMsg("i"))
	if m.showInfo {
		t.Error("i opened info over cell popup")
	}
	m.handleKey(keyMsg("esc"))

	m.handleKey(keyMsg("?"))
	if !m.showHelp {
		t.Fatal("help did not open")
	}
	m.handleKey(keyMsg("i"))
	if m.showInfo {
		t.Error("i opened info over help")
	}
}

func TestInfoBodyLinesSanitizesControlChars(t *testing.T) {
	info := table.Info{
		Name:   "evil\x1b[31m.csv",
		Format: "CSV",
		Rows:   1, TotalRows: 1, Cols: 1,
		Columns:   []table.ColumnInfo{{Name: "col\x1b[32m\nnext"}},
		CreatedBy: "bad\x1b[0m",
		Metadata:  []table.KeyValue{{Key: "k\x1b[31m", Value: "v\x1b[0m"}},
	}
	m := &Model{showInfo: true, infoLoaded: true, info: info}
	body := strings.Join(m.infoBodyLines(80), "\n")
	if strings.Contains(body, "\x1b") {
		t.Errorf("info body contains raw escape:\n%q", body)
	}
	if !strings.Contains(body, "evil^[[31m.csv") {
		t.Errorf("name escape not rendered visibly:\n%s", body)
	}
	if !strings.Contains(body, "col^[[32m\\nnext") {
		t.Errorf("column newline/escape not sanitized:\n%s", body)
	}
}
