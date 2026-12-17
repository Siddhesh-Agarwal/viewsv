package main

import (
	"bytes"
	"encoding/csv"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestIsCaseSensitiveQuery(t *testing.T) {
	tests := []struct {
		query string
		want  bool
	}{
		{"", false},
		{"foo", false},
		{"123 _-", false},
		{"Foo", true},
		{"FOO", true},
		{"fooBar", true},
		{"Ä", true},
		{"ä", false},
		{"café", false},
		{"Café", true},
		{"日本語", false},
	}
	for _, tt := range tests {
		if got := isCaseSensitiveQuery(tt.query); got != tt.want {
			t.Errorf("isCaseSensitiveQuery(%q) = %v, want %v", tt.query, got, tt.want)
		}
	}
}

func TestSearchGrid(t *testing.T) {
	standard := "Name,Note\nAlice,hello\nBob,HELLO world\nCarol,Hello\nDave,help\n"
	unicodeCSV := "word,other\ncafé,Äpfel\nCAFÉ,äpfel\n"
	tests := []struct {
		name  string
		csv   string
		query string
		want  []Pos
	}{
		{
			name:  "lowercase query is case insensitive",
			csv:   standard,
			query: "hello",
			want:  []Pos{{0, 1}, {1, 1}, {2, 1}},
		},
		{
			name:  "query with uppercase is case sensitive",
			csv:   standard,
			query: "Hello",
			want:  []Pos{{2, 1}},
		},
		{
			name:  "all caps query is case sensitive",
			csv:   standard,
			query: "HELLO",
			want:  []Pos{{1, 1}},
		},
		{
			name:  "matches substring in first column",
			csv:   standard,
			query: "ali",
			want:  []Pos{{0, 0}},
		},
		{
			name:  "case sensitive first column",
			csv:   standard,
			query: "Ali",
			want:  []Pos{{0, 0}},
		},
		{
			name:  "no matches",
			csv:   standard,
			query: "zzz",
			want:  nil,
		},
		{
			name:  "empty query",
			csv:   standard,
			query: "",
			want:  nil,
		},
		{
			name:  "header is not searched",
			csv:   standard,
			query: "Name",
			want:  nil,
		},
		{
			name:  "unicode case insensitive",
			csv:   unicodeCSV,
			query: "café",
			want:  []Pos{{0, 0}, {1, 0}},
		},
		{
			name:  "unicode uppercase query is sensitive",
			csv:   unicodeCSV,
			query: "Äpfel",
			want:  []Pos{{0, 1}},
		},
		{
			name:  "unicode lowercase query matches both cases",
			csv:   unicodeCSV,
			query: "äpfel",
			want:  []Pos{{0, 1}, {1, 1}},
		},
		{
			name:  "embedded newline is searchable",
			csv:   "a,b\n\"line1\nline2\",x\n",
			query: "line2",
			want:  []Pos{{0, 0}},
		},
		{
			name:  "empty grid",
			csv:   "",
			query: "x",
			want:  nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g, err := parseCSV([]byte(tt.csv), ',', false)
			if err != nil {
				t.Fatalf("parseCSV: %v", err)
			}
			got := searchGrid(g, tt.query)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("searchGrid(%q) = %#v, want %#v", tt.query, got, tt.want)
			}
		})
	}
}

func TestMatchNavigation(t *testing.T) {
	hits := []Pos{{0, 1}, {0, 3}, {2, 0}}
	tests := []struct {
		name     string
		fn       func([]Pos, int, int) (Pos, bool)
		row, col int
		want     Pos
		wantOK   bool
	}{
		{"next from before first", nextMatch, 0, 0, Pos{0, 1}, true},
		{"next from a match", nextMatch, 0, 1, Pos{0, 3}, true},
		{"next from between", nextMatch, 0, 2, Pos{0, 3}, true},
		{"next between rows", nextMatch, 0, 3, Pos{2, 0}, true},
		{"next wraps at end", nextMatch, 2, 0, Pos{0, 1}, true},
		{"next wraps from after last", nextMatch, 9, 0, Pos{0, 1}, true},
		{"prev from before first wraps", prevMatch, 0, 0, Pos{2, 0}, true},
		{"prev from match wraps back", prevMatch, 0, 1, Pos{2, 0}, true},
		{"prev from last", prevMatch, 0, 3, Pos{0, 1}, true},
		{"prev from last match", prevMatch, 2, 0, Pos{0, 3}, true},
		{"prev wraps from after last", prevMatch, 9, 0, Pos{2, 0}, true},
		{"first from start", firstMatchFrom, 0, 0, Pos{0, 1}, true},
		{"first includes current cell", firstMatchFrom, 0, 1, Pos{0, 1}, true},
		{"first after current", firstMatchFrom, 0, 2, Pos{0, 3}, true},
		{"first wraps after last", firstMatchFrom, 3, 0, Pos{0, 1}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := tt.fn(hits, tt.row, tt.col)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("(%d,%d) = (%v,%v), want (%v,%v)", tt.row, tt.col, got, ok, tt.want, tt.wantOK)
			}
		})
	}

	for _, fn := range []func([]Pos, int, int) (Pos, bool){nextMatch, prevMatch, firstMatchFrom} {
		if _, ok := fn(nil, 0, 0); ok {
			t.Errorf("empty hits should not yield a match")
		}
	}
}

func newLoadedModel(t *testing.T, csv string, delim rune, noHeader bool, w, h int, lim limits) *Model {
	t.Helper()
	st, err := openTable(tableOptions{
		filename: "t.csv", delimiter: delim, noHeader: noHeader, limits: lim,
		stdin: strings.NewReader(csv),
	})
	if err != nil {
		t.Fatal(err)
	}
	var blocks []dataBlock
	var final tableSnapshot
	for {
		res := st.scan(lim.scanBatchRows)
		if res.Err != nil {
			t.Fatal(res.Err)
		}
		blocks = append(blocks, res.Blocks...)
		final = res.Snapshot
		if res.Done {
			break
		}
	}
	m := newModelWithLimits("", "t.csv", delim, noHeader, lim)
	m.store, m.loaded, m.meta = st, true, final
	for _, b := range blocks {
		m.cache.add(b)
	}
	m.termW, m.termH = w, h
	m.syncViewport()
	t.Cleanup(m.close)
	return m
}

func makeSearchModel(t *testing.T, g *Grid, w, h int) *Model {
	t.Helper()
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	if g.HasHeader && g.Cols > 0 {
		header := make([]string, g.Cols)
		copy(header, g.Header)
		if err := cw.Write(header); err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range g.Rows {
		rec := make([]string, g.Cols)
		copy(rec, row)
		if err := cw.Write(rec); err != nil {
			t.Fatal(err)
		}
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		t.Fatal(err)
	}
	return newLoadedModel(t, buf.String(), ',', !g.HasHeader, w, h, defaultLimits())
}

func runSearch(t *testing.T, m *Model, query string) tea.Cmd {
	t.Helper()
	m.handleKey(keyMsg("/"))
	if !m.searching {
		t.Fatal("expected search input mode after /")
	}
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(query)})
	if got := m.input.Value(); got != query {
		t.Fatalf("input value = %q, want %q", got, query)
	}
	cmd := m.handleKey(keyMsg("enter"))
	if m.searching {
		t.Fatal("search input still active after enter")
	}
	return cmd
}

func TestSearchInteraction(t *testing.T) {
	g, err := parseCSV([]byte("id,name\n1,alpha beta\n2,gamma\n3,beta alpha\n4,BETA\n"), ',', false)
	if err != nil {
		t.Fatal(err)
	}
	m := makeSearchModel(t, g, 60, 12)

	// Typing q inside search must enter text, not quit.
	m.handleKey(keyMsg("/"))
	m.handleKey(keyMsg("q"))
	if !m.searching || m.input.Value() != "q" {
		t.Fatalf("typing q in search: searching=%v value=%q", m.searching, m.input.Value())
	}
	// Esc cancels the input without starting a search.
	if cmd := m.handleKey(keyMsg("esc")); cmd != nil {
		t.Errorf("esc while typing should not return a command")
	}
	if m.searching || m.query != "" {
		t.Fatalf("after esc: searching=%v query=%q", m.searching, m.query)
	}

	cmd := runSearch(t, m, "beta")
	if !m.searchRunning || m.query != "beta" {
		t.Fatalf("after submit: running=%v query=%q", m.searchRunning, m.query)
	}
	if cmd == nil {
		t.Fatal("submit returned nil search command")
	}
	if !strings.Contains(m.statusText(), "searching") {
		t.Errorf("status while searching = %q, want searching indicator", m.statusText())
	}

	msg := cmd()
	m.Update(msg)
	if m.searchRunning {
		t.Error("search still marked running after result")
	}
	wantHits := []Pos{{0, 1}, {2, 1}, {3, 1}}
	if m.hits == nil || m.hits.count() != len(wantHits) {
		t.Fatalf("hits = %v, want count %d", m.hits, len(wantHits))
	}
	flags, err := m.hits.flagsForRows(0, m.meta.Rows+1)
	if err != nil {
		t.Fatalf("flagsForRows: %v", err)
	}
	if len(flags) != len(wantHits) {
		t.Fatalf("flags size = %d, want %d", len(flags), len(wantHits))
	}
	for _, p := range wantHits {
		if _, ok := flags[p]; !ok {
			t.Errorf("flags missing %v", p)
		}
		if !m.isMatch(p) {
			t.Errorf("isMatch(%v) = false", p)
		}
	}
	if m.row != 0 || m.col != 1 {
		t.Errorf("cursor after search = (%d,%d), want (0,1)", m.row, m.col)
	}
	if !strings.Contains(m.statusText(), "3 matches") {
		t.Errorf("status = %q, want 3 matches", m.statusText())
	}

	// n and N cycle through matches with wrapping.
	steps := []struct {
		key     string
		wantRow int
		wantCol int
	}{
		{"n", 2, 1},
		{"n", 3, 1},
		{"n", 0, 1},
		{"N", 3, 1},
		{"N", 2, 1},
		{"N", 0, 1},
		{"N", 3, 1},
	}
	for i, st := range steps {
		m.handleKey(keyMsg(st.key))
		if m.row != st.wantRow || m.col != st.wantCol {
			t.Fatalf("step %d key %q: cursor = (%d,%d), want (%d,%d)", i, st.key, m.row, m.col, st.wantRow, st.wantCol)
		}
	}

	// Starting another search and cancelling keeps the old matches.
	m.handleKey(keyMsg("/"))
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("zzz")})
	m.handleKey(keyMsg("esc"))
	if m.searching || m.query != "beta" || m.hits == nil || m.hits.count() != len(wantHits) {
		t.Errorf("esc during typing disturbed active search: searching=%v query=%q hits=%v", m.searching, m.query, m.hits)
	}

	// Esc in normal mode clears the search; hit-list cleanup runs off the UI
	// goroutine via the returned command.
	oldHits := m.hits
	cleanup := m.handleKey(keyMsg("esc"))
	if m.query != "" || m.hits != nil || m.hitCount != 0 || m.hitsSpilled || m.searchRunning {
		t.Errorf("after clear: query=%q hits=%v count=%d spilled=%v running=%v", m.query, m.hits, m.hitCount, m.hitsSpilled, m.searchRunning)
	}
	if m.isMatch(wantHits[0]) {
		t.Error("after clear: match highlight still active")
	}
	if cleanup == nil {
		t.Fatal("clearing an active search returned no cleanup command")
	}
	if _, err := oldHits.flagsForRows(0, m.meta.Rows+1); err != nil {
		t.Fatalf("old hits closed synchronously on UI goroutine: %v", err)
	}
	cleanup()
	if _, err := oldHits.flagsForRows(0, m.meta.Rows+1); err == nil {
		t.Fatal("cleanup command did not close old hits")
	}
	if strings.Contains(m.statusText(), "matches") {
		t.Errorf("status after clear = %q, should not mention matches", m.statusText())
	}
	// n/N with no search do nothing.
	m.moveTo(1, 0)
	m.handleKey(keyMsg("n"))
	if m.row != 1 || m.col != 0 {
		t.Errorf("n without search moved cursor to (%d,%d)", m.row, m.col)
	}
}

func TestCaseSensitiveSearchThroughUI(t *testing.T) {
	g, err := parseCSV([]byte("id,name\n1,alpha beta\n2,BETA\n3,Beta\n"), ',', false)
	if err != nil {
		t.Fatal(err)
	}
	m := makeSearchModel(t, g, 60, 12)
	cmd := runSearch(t, m, "BETA")
	if cmd == nil {
		t.Fatal("no search command")
	}
	m.Update(cmd())
	if m.hits == nil || m.hits.count() != 1 {
		t.Fatalf("hits = %v, want count 1", m.hits)
	}
	if !m.isMatch(Pos{Row: 1, Col: 1}) {
		t.Error("hit at (1,1) not highlighted")
	}
	if m.row != 1 || m.col != 1 {
		t.Errorf("cursor = (%d,%d), want (1,1)", m.row, m.col)
	}
}

func TestEmptyQueryClearsSearch(t *testing.T) {
	g, err := parseCSV([]byte("a,b\nx,y\n"), ',', false)
	if err != nil {
		t.Fatal(err)
	}
	m := makeSearchModel(t, g, 60, 12)
	cmd := runSearch(t, m, "x")
	m.Update(cmd())
	if m.hits == nil || m.hits.count() != 1 {
		t.Fatalf("setup hits = %v", m.hits)
	}
	oldHits := m.hits
	cmd = runSearch(t, m, "")
	if m.query != "" || m.hits != nil || m.hitCount != 0 || m.hitsSpilled || m.searchRunning {
		t.Errorf("empty query did not clear search: query=%q hits=%v running=%v", m.query, m.hits, m.searchRunning)
	}
	if cmd == nil {
		t.Fatal("empty query with active hits returned no cleanup command")
	}
	if _, err := oldHits.flagsForRows(0, m.meta.Rows+1); err != nil {
		t.Fatalf("old hits closed synchronously on UI goroutine: %v", err)
	}
	cmd()
	if _, err := oldHits.flagsForRows(0, m.meta.Rows+1); err == nil {
		t.Fatal("cleanup command did not close old hits")
	}
}

func TestStaleSearchResultsIgnored(t *testing.T) {
	g, err := parseCSV([]byte("a,b\nfoo,bar\n"), ',', false)
	if err != nil {
		t.Fatal(err)
	}
	m := makeSearchModel(t, g, 60, 12)

	cmd1 := runSearch(t, m, "foo")
	if cmd1 == nil {
		t.Fatal("expected first search to return a command")
	}
	msg1, ok := cmd1().(searchedMsg)
	if !ok || msg1.hits == nil {
		t.Fatalf("first search result = %#v, want searchedMsg with hits", msg1)
	}
	cmd2 := runSearch(t, m, "bar")
	if cmd2 == nil {
		t.Fatal("expected second search to return a command")
	}

	// First result arrives after the second search was started.
	_, cleanup := m.Update(msg1)
	if !m.searchRunning || m.query != "bar" || m.hits != nil {
		t.Fatalf("stale result was applied: running=%v query=%q hits=%v", m.searchRunning, m.query, m.hits)
	}
	if cleanup == nil {
		t.Fatal("stale searchedMsg returned no cleanup command")
	}
	if _, _, err := msg1.hits.firstFrom(0, 0); err != nil {
		t.Fatalf("stale hits closed synchronously on UI goroutine: %v", err)
	}
	cleanup()
	if _, _, err := msg1.hits.firstFrom(0, 0); err == nil {
		t.Fatal("cleanup command did not close stale hit list")
	}
	m.Update(cmd2())
	if m.searchRunning || m.hits == nil || m.hits.count() != 1 || m.hitCount != 1 || m.hitsSpilled {
		t.Fatalf("current result not applied: running=%v hits=%v count=%d spilled=%v", m.searchRunning, m.hits, m.hitCount, m.hitsSpilled)
	}
	if !m.isMatch(Pos{Row: 0, Col: 1}) {
		t.Fatal("current result highlight missing")
	}

	// Clear while a search is in flight: the late result must be ignored.
	cmd3 := runSearch(t, m, "foo")
	if clearCmd := m.handleKey(keyMsg("esc")); clearCmd != nil {
		clearCmd()
	}
	msg3 := cmd3()
	if sm, ok := msg3.(searchedMsg); ok && sm.hits != nil {
		m.Update(msg3)
		t.Fatal("expected canceled search to return no hits")
	}
	m.Update(msg3)
	if m.query != "" || m.hits != nil || m.searchRunning {
		t.Errorf("late result leaked after clear: query=%q hits=%v running=%v", m.query, m.hits, m.searchRunning)
	}
	if m.isMatch(Pos{Row: 0, Col: 1}) {
		t.Error("late result leaked highlight after clear")
	}
}

func TestSearchZeroMatches(t *testing.T) {
	g, err := parseCSV([]byte("a,b\nx,y\n"), ',', false)
	if err != nil {
		t.Fatal(err)
	}
	m := makeSearchModel(t, g, 60, 12)
	m.moveTo(0, 1)
	cmd := runSearch(t, m, "notfound")
	m.Update(cmd())
	if m.hits == nil || m.hits.count() != 0 || m.searchRunning {
		t.Fatalf("hits=%v running=%v, want empty non-nil list and not running", m.hits, m.searchRunning)
	}
	if m.row != 0 || m.col != 1 {
		t.Errorf("cursor moved on zero matches: (%d,%d)", m.row, m.col)
	}
	if !strings.Contains(m.statusText(), "0 matches") {
		t.Errorf("status = %q, want 0 matches", m.statusText())
	}
}
