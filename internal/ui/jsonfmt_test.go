package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

func TestPrettyJSON(t *testing.T) {
	pretty, ok := prettyJSON(`{"b":1.50,"a":[1,2]}`)
	if !ok {
		t.Fatal("valid object not detected as JSON")
	}
	want := "{\n  \"b\": 1.50,\n  \"a\": [\n    1,\n    2\n  ]\n}"
	if pretty != want {
		t.Errorf("prettyJSON object = %q, want %q", pretty, want)
	}

	pretty, ok = prettyJSON("  [1, 2]  ")
	if !ok {
		t.Fatal("valid array not detected as JSON")
	}
	if wantArr := "[\n  1,\n  2\n]"; pretty != wantArr {
		t.Errorf("prettyJSON array = %q, want %q", pretty, wantArr)
	}

	for _, scalar := range []string{"123", `"x"`, "true", "null", "{", "[1,", "", "  "} {
		if _, ok := prettyJSON(scalar); ok {
			t.Errorf("prettyJSON(%q) = ok, want false", scalar)
		}
	}
}

func TestCellPopupJSONPrettyToggle(t *testing.T) {
	m := newLoadedModel(t, "a;b\nx;{\"b\":1,\"a\":[1,2]}\n", ';', false, 100, 14, table.DefaultLimits())
	m.moveTo(0, 1)
	m.handleKey(keyMsg("enter"))
	if !m.showCell || !m.cellIsJSON {
		t.Fatalf("popup: showCell=%v cellIsJSON=%v, want true/true", m.showCell, m.cellIsJSON)
	}
	if m.cellRaw {
		t.Fatal("popup opened in raw mode, want pretty by default")
	}
	plain := ansi.Strip(m.View())
	if !strings.Contains(plain, `"b": 1`) || !strings.Contains(plain, `"a": [`) {
		t.Errorf("popup does not show pretty JSON:\n%s", plain)
	}
	if !strings.Contains(plain, "p raw/pretty") {
		t.Errorf("popup footer missing p raw/pretty hint:\n%s", plain)
	}

	m.handleKey(keyMsg("G"))
	if m.cellScroll == 0 {
		// Fine if it all fits; toggle still must reset scroll.
		m.cellScroll = 0
	}
	scrollBefore := m.cellScroll
	m.cellScroll = max(1, scrollBefore)
	m.handleKey(keyMsg("p"))
	if !m.cellRaw {
		t.Fatal("p did not switch to raw")
	}
	if m.cellScroll != 0 {
		t.Errorf("p did not reset cellScroll: %d", m.cellScroll)
	}
	plain = ansi.Strip(m.View())
	if !strings.Contains(plain, `{"b":1,"a":[1,2]}`) {
		t.Errorf("raw view missing raw JSON:\n%s", plain)
	}
	if !strings.Contains(plain, "p raw/pretty") {
		t.Errorf("raw popup footer missing hint:\n%s", plain)
	}
	m.handleKey(keyMsg("p"))
	if m.cellRaw {
		t.Fatal("second p did not switch back to pretty")
	}
	plain = ansi.Strip(m.View())
	if !strings.Contains(plain, `"b": 1`) {
		t.Errorf("pretty view missing after toggle back:\n%s", plain)
	}

	m.handleKey(keyMsg("enter"))
	if m.showCell {
		t.Fatal("enter did not close popup")
	}

	// Copy still copies the raw value.
	var got string
	m.writeClipboard = func(s string) error {
		got = s
		return nil
	}
	cmd := m.copyCurrentCell()
	if cmd == nil {
		t.Fatal("copyCurrentCell returned nil")
	}
	m.Update(cmd())
	if wantRaw := `{"b":1,"a":[1,2]}`; got != wantRaw {
		t.Errorf("copied %q, want raw %q", got, wantRaw)
	}

	// Non-JSON cell: footer has no p hint and p is ignored.
	m2 := newLoadedModel(t, "a;b\nx;plain\n", ';', false, 100, 14, table.DefaultLimits())
	m2.moveTo(0, 1)
	m2.handleKey(keyMsg("enter"))
	if m2.cellIsJSON {
		t.Fatal("plain cell marked as JSON")
	}
	plain = ansi.Strip(m2.View())
	if strings.Contains(plain, "p raw/pretty") {
		t.Errorf("non-JSON popup shows p hint:\n%s", plain)
	}
	m2.handleKey(keyMsg("p"))
	if m2.cellRaw {
		t.Error("p toggled raw on non-JSON cell")
	}
}

func TestCellPopupInvalidJSONStaysRaw(t *testing.T) {
	m := newLoadedModel(t, "a;b\nx;{\"bad\":\n", ';', false, 100, 14, table.DefaultLimits())
	m.moveTo(0, 1)
	m.handleKey(keyMsg("enter"))
	if !m.showCell {
		t.Fatal("popup did not open")
	}
	if m.cellIsJSON {
		t.Fatal("invalid JSON marked as JSON")
	}
	plain := ansi.Strip(m.View())
	if !strings.Contains(plain, `{"bad":`) {
		t.Errorf("invalid JSON raw value missing:\n%s", plain)
	}
	if strings.Contains(plain, "p raw/pretty") {
		t.Errorf("invalid JSON popup shows p hint:\n%s", plain)
	}
}
