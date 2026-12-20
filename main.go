package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/term"

	"github.com/siddhesh-agarwal/viewsv/internal/table"
	"github.com/siddhesh-agarwal/viewsv/internal/text"
	"github.com/siddhesh-agarwal/viewsv/internal/ui"
)

// version is overridden at release build time via -ldflags.
var version = "0.1.0"

const usageText = `viewsv — read-only interactive CSV/TSV/Parquet viewer

Usage:
  viewsv [flags] <file>
  cat data.csv | viewsv [flags]

Flags:
  -d, --delimiter <char>   CSV/TSV field delimiter: one character, \t, or "tab"
                           (default: from extension, else sniffed)
      --no-header          treat the first CSV/TSV row as data
      --version            print version and exit
  -h, --help               show this help and exit

Keys:
  arrows / hjkl            move cursor
  PgUp / PgDn              page up / down
  g / G                    first / last row
  0 / $                    first / last column
  Enter                    show full cell value
  /                        search (n / N for next / previous match)
  Esc                      clear search / close overlay
  ?                        help
  q                        quit
`

type options struct {
	delimiter rune // 0 means not set
	noHeader  bool
	version   bool
	help      bool
	file      string
}

type delimiterFlag struct {
	value rune
	set   bool
}

func (d *delimiterFlag) String() string {
	if !d.set {
		return ""
	}
	return string(d.value)
}

func (d *delimiterFlag) Set(s string) error {
	r, err := table.ParseDelimiterFlag(s)
	if err != nil {
		return err
	}
	d.value = r
	d.set = true
	return nil
}

func parseArgs(args []string) (options, error) {
	var opts options
	fs := flag.NewFlagSet("viewsv", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var delim delimiterFlag
	fs.Var(&delim, "d", "field delimiter")
	fs.Var(&delim, "delimiter", "field delimiter")
	fs.BoolVar(&opts.noHeader, "no-header", false, "treat the first row as data")
	fs.BoolVar(&opts.version, "version", false, "print version and exit")
	helpLong := fs.Bool("help", false, "show help")
	helpShort := fs.Bool("h", false, "show help")

	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	opts.help = *helpLong || *helpShort
	opts.delimiter = delim.value

	rest := fs.Args()
	if len(rest) > 1 {
		return opts, fmt.Errorf("expected at most one file argument, got %d", len(rest))
	}
	if len(rest) == 1 {
		if rest[0] == "" {
			return opts, fmt.Errorf("file path is empty")
		}
		opts.file = rest[0]
	}
	return opts, nil
}

func main() {
	opts, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "viewsv: %v\nTry 'viewsv --help' for usage.\n", err)
		os.Exit(2)
	}
	if opts.help {
		fmt.Print(usageText)
		return
	}
	if opts.version {
		fmt.Printf("viewsv %s\n", version)
		return
	}

	stdinIsTTY := term.IsTerminal(os.Stdin.Fd())
	if opts.file == "" && stdinIsTTY {
		fmt.Fprintln(os.Stderr, "viewsv: no input: provide a file or pipe data on stdin")
		fmt.Fprintln(os.Stderr, "Try 'viewsv --help' for usage.")
		os.Exit(2)
	}

	name := "<stdin>"
	if opts.file != "" {
		name = text.Sanitize(filepath.Base(opts.file))
	}

	progOpts := []tea.ProgramOption{tea.WithAltScreen()}
	if !stdinIsTTY {
		// Stdin carries data (or is not a terminal), so keyboard input must
		// come from the controlling terminal.
		tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if err != nil {
			fmt.Fprintf(os.Stderr, "viewsv: cannot open terminal for keyboard input: %v\n", err)
			os.Exit(1)
		}
		defer tty.Close()
		progOpts = append(progOpts, tea.WithInput(tty))
	}

	m := ui.NewModel(opts.file, name, opts.delimiter, opts.noHeader)
	p := tea.NewProgram(m, progOpts...)
	final, err := p.Run()
	if code := ui.FinishModel(m, final, err, os.Stderr); code != 0 {
		os.Exit(code)
	}
}
