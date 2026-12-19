# viewsv

An interactive CSV/TSV viewer for the terminal, written in Go with Bubble Tea, Bubbles and Lip Gloss.

## Installation

Requires Go 1.24.2 or newer.

```sh
go install github.com/siddhesh-agarwal/viewsv@latest
```

Or clone and build:

```sh
git clone https://github.com/siddhesh-agarwal/viewsv.git
cd viewsv
go build -o viewsv .
```

## Usage

```text
viewsv [flags] <file>
cat data.csv | viewsv [flags]
```

Flags:

- `-d, --delimiter <char>` — override the delimiter: a single character, `\t`, or `tab`
- `--no-header` — treat the first row as data
- `--version` — print version and exit
- `-h, --help` — print help and exit

Examples:

```sh
viewsv data.csv
viewsv -d ';' export.txt
viewsv -d '\t' --no-header data.txt
cat data.csv | viewsv
```

Press `?` inside the viewer for keybindings.

## Features

- **CSV and TSV support**
- **Large-file friendly** (built-in Lazy loading)
- **Substring + Regex Search**
- **Navigation**
- **Cell inspection and copy**
- **vim-inspired key-bindings**

