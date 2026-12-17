package main

import "testing"

func TestParseArgs(t *testing.T) {
	tests := []struct {
		name         string
		args         []string
		wantFile     string
		wantDelim    rune
		wantNoHeader bool
		wantVersion  bool
		wantHelp     bool
		wantError    bool
	}{
		{name: "file only", args: []string{"data.csv"}, wantFile: "data.csv"},
		{name: "no args"},
		{name: "short delimiter", args: []string{"-d", ";", "data.csv"}, wantFile: "data.csv", wantDelim: ';'},
		{name: "long delimiter", args: []string{"--delimiter", `\t`, "data.tsv"}, wantFile: "data.tsv", wantDelim: '\t'},
		{name: "delimiter equals", args: []string{"--delimiter=tab", "data"}, wantFile: "data", wantDelim: '\t'},
		{name: "no header", args: []string{"--no-header", "data.csv"}, wantFile: "data.csv", wantNoHeader: true},
		{name: "version", args: []string{"--version"}, wantVersion: true},
		{name: "long help", args: []string{"--help"}, wantHelp: true},
		{name: "short help", args: []string{"-h"}, wantHelp: true},
		{name: "invalid delimiter", args: []string{"-d", "ab", "data.csv"}, wantError: true},
		{name: "too many files", args: []string{"a.csv", "b.csv"}, wantError: true},
		{name: "unknown flag", args: []string{"--bogus"}, wantError: true},
		{name: "missing delimiter value", args: []string{"-d"}, wantError: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts, err := parseArgs(tt.args)
			if tt.wantError {
				if err == nil {
					t.Fatalf("parseArgs(%v) expected error, got %+v", tt.args, opts)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseArgs(%v) unexpected error: %v", tt.args, err)
			}
			if opts.file != tt.wantFile || opts.delimiter != tt.wantDelim || opts.noHeader != tt.wantNoHeader || opts.version != tt.wantVersion || opts.help != tt.wantHelp {
				t.Errorf("parseArgs(%v) = %+v, want file=%q delim=%q noHeader=%v version=%v help=%v",
					tt.args, opts, tt.wantFile, tt.wantDelim, tt.wantNoHeader, tt.wantVersion, tt.wantHelp)
			}
		})
	}
}
