package main

import (
	"testing"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
)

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

func TestParseArgsRowLimit(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    table.RowLimit
		wantErr bool
	}{
		{name: "head", args: []string{"--head", "5", "data.csv"}, want: table.RowLimit{Kind: table.RowLimitHead, N: 5}},
		{name: "head equals zero", args: []string{"--head=0", "data.csv"}, want: table.RowLimit{Kind: table.RowLimitHead, N: 0}},
		{name: "tail stdin", args: []string{"--tail", "3"}, want: table.RowLimit{Kind: table.RowLimitTail, N: 3}},
		{name: "tail equals zero", args: []string{"--tail=0", "data.csv"}, want: table.RowLimit{Kind: table.RowLimitTail, N: 0}},
		{name: "negative head", args: []string{"--head", "-1", "data.csv"}, wantErr: true},
		{name: "negative tail", args: []string{"--tail=-1", "data.csv"}, wantErr: true},
		{name: "non-integer head", args: []string{"--head", "abc", "data.csv"}, wantErr: true},
		{name: "missing head value", args: []string{"--head"}, wantErr: true},
		{name: "missing tail value", args: []string{"--tail"}, wantErr: true},
		{name: "both head and tail", args: []string{"--head", "2", "--tail", "1", "data.csv"}, wantErr: true},
		{name: "both zero", args: []string{"--head=0", "--tail=0", "data.csv"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts, err := parseArgs(tt.args)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseArgs(%v) expected error, got %+v", tt.args, opts)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseArgs(%v) unexpected error: %v", tt.args, err)
			}
			if opts.rowLimit != tt.want {
				t.Errorf("parseArgs(%v) rowLimit = %+v, want %+v", tt.args, opts.rowLimit, tt.want)
			}
		})
	}
}
