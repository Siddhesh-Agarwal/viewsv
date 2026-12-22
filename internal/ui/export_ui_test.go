package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

func submitPrompt(t *testing.T, m *Model, input string) tea.Cmd {
	t.Helper()
	m.handleKey(keyMsg(":"))
	if !m.gotoing || !m.input.Focused() {
		t.Fatal(": did not open command prompt")
	}
	if input != "" {
		m.handleKey(keyMsg(input))
	}
	return m.handleKey(keyMsg("enter"))
}

func TestExportPromptCommands(t *testing.T) {
	m := makeNavModel(t, 20, 8, 40, 12)
	m.moveTo(2, 2)
	submitPrompt(t, m, "15")
	if m.row != 14 || m.col != 2 {
		t.Errorf(":15 moved to (%d,%d), want (14,2)", m.row, m.col)
	}
	submitPrompt(t, m, "3$4")
	if m.row != 2 || m.col != 3 {
		t.Errorf(":3$4 moved to (%d,%d), want (2,3)", m.row, m.col)
	}

	m.handleKey(keyMsg("$"))
	m.handleKey(keyMsg("12x$3q$"))
	if got := m.input.Value(); got != "123" {
		t.Errorf("$ input value = %q, want %q", got, "123")
	}
	m.handleKey(keyMsg("esc"))

	if cmd := submitPrompt(t, m, "foo"); cmd != nil {
		t.Error(":foo returned a command")
	}
	if !strings.Contains(m.notice, "unknown command: foo") {
		t.Errorf("notice = %q, want unknown command: foo", m.notice)
	}
	if cmd := submitPrompt(t, m, "export"); cmd != nil {
		t.Error(":export without path returned a command")
	}
	if !strings.Contains(m.notice, "export: missing path") {
		t.Errorf("notice = %q, want export: missing path", m.notice)
	}

	dir := t.TempDir()
	if cmd := submitPrompt(t, m, "export "+filepath.Join(dir, "out.txt")); cmd != nil {
		t.Error("unsupported extension returned a command")
	}
	if !strings.Contains(m.notice, "unsupported extension") {
		t.Errorf("notice = %q, want unsupported extension", m.notice)
	}
	if _, err := os.Stat(filepath.Join(dir, "out.txt")); !os.IsNotExist(err) {
		t.Errorf("unsupported export created a file: %v", err)
	}

	// Paths with spaces work.
	out := filepath.Join(dir, "a b.csv")
	cmd := submitPrompt(t, m, "export "+out)
	if cmd == nil || !m.exporting {
		t.Fatalf("export with spaces: cmd=%v exporting=%v, want command and exporting", cmd, m.exporting)
	}
	m.Update(cmd())
	if _, err := os.Stat(out); err != nil {
		t.Errorf("export with spaces did not create %s: %v", out, err)
	}
}

func TestExportWholeTable(t *testing.T) {
	makeModel := func(t *testing.T) *Model {
		return newLoadedModel(t, "a,b\n1,x\n2,y\n", ',', false, 60, 12, table.DefaultLimits())
	}
	cases := []struct {
		ext   string
		check func(t *testing.T, got string)
	}{
		{".csv", func(t *testing.T, got string) {
			if want := "a,b\n1,x\n2,y\n"; got != want {
				t.Errorf("csv = %q, want %q", got, want)
			}
		}},
		{".tsv", func(t *testing.T, got string) {
			if want := "a\tb\n1\tx\n2\ty\n"; got != want {
				t.Errorf("tsv = %q, want %q", got, want)
			}
		}},
		{".json", func(t *testing.T, got string) {
			want := "[\n  {\n    \"a\": \"1\",\n    \"b\": \"x\"\n  },\n  {\n    \"a\": \"2\",\n    \"b\": \"y\"\n  }\n]\n"
			if got != want {
				t.Errorf("json = %q, want %q", got, want)
			}
		}},
		{".jsonl", func(t *testing.T, got string) {
			if want := "{\"a\":\"1\",\"b\":\"x\"}\n{\"a\":\"2\",\"b\":\"y\"}\n"; got != want {
				t.Errorf("jsonl = %q, want %q", got, want)
			}
		}},
	}
	for _, tt := range cases {
		t.Run(tt.ext, func(t *testing.T) {
			m := makeModel(t)
			out := filepath.Join(t.TempDir(), "out"+tt.ext)
			cmd := submitPrompt(t, m, "export "+out)
			if cmd == nil {
				t.Fatal(":export returned no command")
			}
			if !m.exporting {
				t.Error("exporting = false while export in flight")
			}
			if !strings.Contains(m.notice, "exporting") {
				t.Errorf("notice = %q, want exporting", m.notice)
			}
			m.Update(cmd())
			if m.exporting {
				t.Error("exporting still true after result")
			}
			if !strings.Contains(m.notice, "exported 2 rows") {
				t.Errorf("notice = %q, want exported 2 rows", m.notice)
			}
			got, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			tt.check(t, string(got))
		})
	}
}

func TestExportSelectionOnly(t *testing.T) {
	m := newLoadedModel(t, "a,b,c\n1,2,3\n4,5,6\n7,8,9\n", ',', false, 60, 12, table.DefaultLimits())
	m.moveTo(0, 1)
	m.handleKey(keyMsg("v"))
	m.moveTo(1, 2)
	out := filepath.Join(t.TempDir(), "sel.csv")
	cmd := submitPrompt(t, m, "export "+out)
	if cmd == nil {
		t.Fatal("selection export returned no command")
	}
	m.Update(cmd())
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if want := "b,c\n2,3\n5,6\n"; string(got) != want {
		t.Errorf("selection export = %q, want %q", got, want)
	}
	if !strings.Contains(m.notice, "exported 2 rows") {
		t.Errorf("notice = %q, want exported 2 rows", m.notice)
	}
}

func TestExportRefusals(t *testing.T) {
	dir := t.TempDir()

	// Refuse to overwrite the currently viewed input file via a non-normalized path.
	inputPath := filepath.Join(dir, "data.csv")
	content := "a,b\n1,2\n"
	if err := os.WriteFile(inputPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newLoadedModel(t, content, ',', false, 60, 12, table.DefaultLimits())
	m.file = inputPath
	alias := filepath.Join(dir, "sub", "..", "data.csv")
	if cmd := submitPrompt(t, m, "export "+alias); cmd != nil {
		t.Error("export over input returned a command")
	}
	if !strings.Contains(m.notice, "refusing to overwrite input file") {
		t.Errorf("notice = %q, want refusing to overwrite input file", m.notice)
	}
	if got, err := os.ReadFile(inputPath); err != nil || string(got) != content {
		t.Errorf("input file changed: %q err=%v", got, err)
	}

	// Whole-table export refused while indexing; selection export allowed.
	idx := makeNavModel(t, 4, 3, 60, 12)
	idx.meta.Indexing = true
	if cmd := submitPrompt(t, idx, "export "+filepath.Join(dir, "idx.csv")); cmd != nil {
		t.Error("whole-table export during indexing returned a command")
	}
	if !strings.Contains(idx.notice, "still indexing") {
		t.Errorf("notice = %q, want still indexing", idx.notice)
	}
	idx2 := makeNavModel(t, 4, 3, 60, 12)
	idx2.moveTo(0, 0)
	idx2.handleKey(keyMsg("v"))
	idx2.moveTo(1, 1)
	idx2.meta.Indexing = true
	out := filepath.Join(dir, "sel-idx.csv")
	cmd := submitPrompt(t, idx2, "export "+out)
	if cmd == nil {
		t.Fatal("selection export during indexing returned no command")
	}
	idx2.Update(cmd())
	if _, err := os.Stat(out); err != nil {
		t.Errorf("selection export during indexing did not write file: %v", err)
	}

	// Only one export at a time.
	m2 := makeNavModel(t, 4, 3, 60, 12)
	m2.exporting = true
	if cmd := submitPrompt(t, m2, "export "+filepath.Join(dir, "busy.csv")); cmd != nil {
		t.Error("export while another running returned a command")
	}
	if !strings.Contains(m2.notice, "export already running") {
		t.Errorf("notice = %q, want export already running", m2.notice)
	}

	// Destination failure surfaces as an export failed notice.
	m3 := makeNavModel(t, 4, 3, 60, 12)
	cmd = submitPrompt(t, m3, "export "+filepath.Join(dir, "missing", "out.csv"))
	if cmd == nil {
		t.Fatal("export to missing directory returned no command")
	}
	m3.Update(cmd())
	if m3.exporting {
		t.Error("exporting still true after failure")
	}
	if !strings.HasPrefix(m3.notice, "export failed:") {
		t.Errorf("notice = %q, want export failed prefix", m3.notice)
	}
}

func TestExportUnpublishedRowsFailCleanly(t *testing.T) {
	dir := t.TempDir()
	m := newLoadedModel(t, "a,b\n1,2\n3,4\n", ',', false, 60, 12, table.DefaultLimits())
	m.meta.Rows = 100
	out := filepath.Join(dir, "out.csv")
	cmd := submitPrompt(t, m, "export "+out)
	if cmd == nil {
		t.Fatal("export returned no command")
	}
	m.Update(cmd())
	if m.exporting {
		t.Error("exporting still true after error")
	}
	if !strings.HasPrefix(m.notice, "export failed:") {
		t.Errorf("notice = %q, want export failed prefix", m.notice)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("failed export left output file: %v", err)
	}

	m2 := newLoadedModel(t, "a,b\n1,2\n3,4\n", ',', false, 60, 12, table.DefaultLimits())
	m2.meta.Rows = 100
	m2.moveTo(0, 0)
	m2.handleKey(keyMsg("v"))
	m2.moveTo(50, 0)
	var got string
	m2.writeClipboard = func(s string) error {
		got = s
		return nil
	}
	cmd = m2.handleKey(keyMsg("y"))
	if cmd == nil {
		t.Fatal("selection copy returned no command")
	}
	m2.Update(cmd())
	if !strings.HasPrefix(m2.notice, "copy failed:") {
		t.Errorf("notice = %q, want copy failed prefix", m2.notice)
	}
	if got != "" {
		t.Errorf("clipboard written %q despite failure", got)
	}
}
