package table

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ExportFormat selects the output encoding for WriteExport and ExportFile.
type ExportFormat int

const (
	ExportCSV ExportFormat = iota
	ExportTSV
	ExportJSON
	ExportJSONL
)

// ExportFormatForPath picks an export format from the path extension,
// case-insensitively.
func ExportFormatForPath(path string) (ExportFormat, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".csv":
		return ExportCSV, true
	case ".tsv", ".tab":
		return ExportTSV, true
	case ".json":
		return ExportJSON, true
	case ".jsonl", ".ndjson":
		return ExportJSONL, true
	}
	return 0, false
}

func exportCells(record []string, cols []int) []string {
	cells := make([]string, len(cols))
	for i, c := range cols {
		if c >= 0 && c < len(record) {
			cells[i] = record[c]
		}
	}
	return cells
}

func exportJSONKeys(header []string, cols []int) []string {
	keys := make([]string, len(cols))
	used := make(map[string]bool, len(cols))
	for i, c := range cols {
		base := ""
		if i < len(header) {
			base = header[i]
		}
		if base == "" {
			base = fmt.Sprintf("column_%d", c+1)
		}
		key := base
		for n := 2; used[key]; n++ {
			key = fmt.Sprintf("%s_%d", base, n)
		}
		used[key] = true
		keys[i] = key
	}
	return keys
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func writeJSONLObject(w io.Writer, keys, cells []string) error {
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(jsonString(k))
		b.WriteByte(':')
		b.WriteString(jsonString(cells[i]))
	}
	b.WriteString("}\n")
	_, err := io.WriteString(w, b.String())
	return err
}

func writeJSONPrettyObject(w io.Writer, keys, cells []string) error {
	if len(keys) == 0 {
		_, err := io.WriteString(w, "  {}")
		return err
	}
	var b strings.Builder
	b.WriteString("  {\n")
	for i, k := range keys {
		b.WriteString("    ")
		b.WriteString(jsonString(k))
		b.WriteString(": ")
		b.WriteString(jsonString(cells[i]))
		if i < len(keys)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("  }")
	_, err := io.WriteString(w, b.String())
	return err
}

// WriteExport writes visible rows [startRow,endRow) restricted to cols, in
// format. For CSV/TSV a non-nil header writes a header record first. For
// JSON/JSONL header supplies object keys (empty labels become column_N and
// duplicates get _2, _3, ... suffixes). It returns the number of data rows
// written.
func (s *Store) WriteExport(w io.Writer, format ExportFormat, startRow, endRow int, cols []int, header []string) (int, error) {
	switch format {
	case ExportCSV, ExportTSV:
		cw := csv.NewWriter(w)
		if format == ExportTSV {
			cw.Comma = '\t'
		}
		if header != nil {
			rec := make([]string, len(cols))
			copy(rec, header)
			if err := cw.Write(rec); err != nil {
				return 0, err
			}
		}
		n := 0
		err := s.IterateRows(startRow, endRow, func(_ int, record []string) error {
			if err := cw.Write(exportCells(record, cols)); err != nil {
				return err
			}
			n++
			return nil
		})
		if err != nil {
			return n, err
		}
		cw.Flush()
		if err := cw.Error(); err != nil {
			return n, err
		}
		return n, nil

	case ExportJSON:
		keys := exportJSONKeys(header, cols)
		n := 0
		err := s.IterateRows(startRow, endRow, func(_ int, record []string) error {
			if n == 0 {
				if _, err := io.WriteString(w, "[\n"); err != nil {
					return err
				}
			} else {
				if _, err := io.WriteString(w, ",\n"); err != nil {
					return err
				}
			}
			if err := writeJSONPrettyObject(w, keys, exportCells(record, cols)); err != nil {
				return err
			}
			n++
			return nil
		})
		if err != nil {
			return n, err
		}
		if n == 0 {
			_, err := io.WriteString(w, "[]\n")
			return 0, err
		}
		_, err = io.WriteString(w, "\n]\n")
		return n, err

	case ExportJSONL:
		keys := exportJSONKeys(header, cols)
		n := 0
		err := s.IterateRows(startRow, endRow, func(_ int, record []string) error {
			if err := writeJSONLObject(w, keys, exportCells(record, cols)); err != nil {
				return err
			}
			n++
			return nil
		})
		return n, err

	default:
		return 0, fmt.Errorf("unknown export format %d", format)
	}
}

// ExportFile writes an export to path atomically through a temporary file in
// the destination directory, renaming it over path on success.
func (s *Store) ExportFile(path string, format ExportFormat, startRow, endRow int, cols []int, header []string) (int, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".viewsv-export-*")
	if err != nil {
		return 0, err
	}
	tmpName := tmp.Name()
	fail := func(n int, err error) (int, error) {
		tmp.Close()
		os.Remove(tmpName)
		return n, err
	}
	bw := bufio.NewWriter(tmp)
	n, err := s.WriteExport(bw, format, startRow, endRow, cols, header)
	if err != nil {
		return fail(n, err)
	}
	if err := bw.Flush(); err != nil {
		return fail(n, err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return n, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return n, err
	}
	return n, nil
}
