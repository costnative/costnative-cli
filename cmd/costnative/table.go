package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/costnative/costnative-cli/internal/server"
)

const (
	widthUnknown  = 120 // the table's width where no terminal says its own
	widestText    = 40  // the most characters of a text a table shows
	narrowestText = 12  // the least of one it cuts to fit
	columnGap     = 2   // aligned's
	textCut       = "…"
)

// writeAnswer prints the answer of cmd's call with args in output's form, a list for a person as its table.
func (c *cli) writeAnswer(raw []byte, output outputFormat, cmd *command, args map[string]any) int {
	if output != outputTable || len(cmd.columns) == 0 {
		return c.writeResult(raw, output)
	}
	var err error
	if _, one := args[cmd.readsOne]; one {
		err = writeObject(c.stdout, raw)
	} else {
		err = writeList(c.stdout, raw, cmd, cmp.Or(c.width, widthUnknown))
	}
	if err != nil {
		return c.fail(exitFailed, err.Error())
	}
	return exitOK
}

// writeList prints a page of a list for a person: its rows as a table of cmd's columns that fit in width
// characters, and what stands beside them as writeTable does.
func writeList(w io.Writer, raw []byte, cmd *command, width int) error {
	_, err := io.WriteString(w, tableOfRows(raw, func(key string, rows []json.RawMessage) string {
		if key != server.RowsMember {
			return rowsTable(rows)
		}
		return fittedTable(rows, cmd.columns, width)
	}))
	return err
}

// writeObject prints the one object a list's call read by its ID: its fields as writeTable prints a
// result's, then what the answer holds beside it.
func writeObject(w io.Writer, raw []byte) error {
	fields, _ := fieldsOf(raw)
	i := slices.IndexFunc(fields, func(f field) bool { return f.key == server.RowsMember })
	if i < 0 {
		return writeTable(w, raw)
	}
	objects, _ := elementsOf(fields[i].value)
	text := ""
	for _, object := range objects {
		text += table(object)
	}
	if rest := slices.Delete(fields, i, i+1); len(rest) > 0 {
		text += "\n" + table(objectOf(rest))
	}
	_, err := io.WriteString(w, text)
	return err
}

// objectOf is the JSON object of fields.
func objectOf(fields []field) []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(f.key) // a string always encodes
		b.Write(key)
		b.WriteByte(':')
		b.Write(f.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}

// tableColumn is one column of a table, with a cell a row.
type tableColumn struct {
	name  string
	cells []string
}

// fittedTable prints rows as a table of the named columns, the first ones that fit in width characters. A
// column no row fills is left out. A long text is cut, and so is the last text that would pass the width.
// An ID, a link and a figure are whole or not there, because a part of one reads as another.
func fittedTable(rows []json.RawMessage, names []string, width int) string {
	columns := filledColumns(rows, names)
	room := width + columnGap
	// The next command takes the row's ID, so its room is held before a text's.
	held := slices.IndexFunc(columns, func(c tableColumn) bool { return isID(c.name) && c.natural() <= widestText })
	if held >= 0 {
		room -= columns[held].natural() + columnGap
	}
	var shown []tableColumn
	for i, c := range columns {
		if i == held {
			shown = append(shown, c)
			continue
		}
		wide := c.natural()
		if c.isText() {
			wide = min(wide, max(widestText, utf8.RuneCountInString(c.name)))
		}
		if wide+columnGap > room {
			if !c.isText() || room-columnGap < narrowestText || utf8.RuneCountInString(c.name) > room-columnGap {
				continue
			}
			wide = room - columnGap
		}
		room -= wide + columnGap
		shown = append(shown, c.cut(wide))
	}
	var b strings.Builder
	line := func(cellOf func(c tableColumn) string) {
		cells := make([]string, len(shown))
		for i, c := range shown {
			cells[i] = cellOf(c)
		}
		b.WriteString(strings.Join(cells, "\t") + "\n")
	}
	line(func(c tableColumn) string { return c.name })
	for i := range rows {
		line(func(c tableColumn) string { return c.cells[i] })
	}
	return aligned(b.String())
}

// filledColumns are the columns of names that a row fills, in the order of names. A nested object's
// members are columns of their own, named key.member.
func filledColumns(rows []json.RawMessage, names []string) []tableColumn {
	var keys []string
	cells := map[string][]string{}
	for i, row := range rows {
		for _, kv := range flatten("", row) {
			if kv[1] == "" {
				continue
			}
			if cells[kv[0]] == nil {
				keys = append(keys, kv[0])
				cells[kv[0]] = make([]string, len(rows))
			}
			cells[kv[0]][i] = kv[1]
		}
	}
	var columns []tableColumn
	for _, name := range names {
		for _, key := range keys {
			if key == name || strings.HasPrefix(key, name+".") {
				columns = append(columns, tableColumn{name: escape(key), cells: cells[key]})
			}
		}
	}
	return columns
}

// natural is how wide the column is with every cell whole.
func (c tableColumn) natural() int {
	wide := utf8.RuneCountInString(c.name)
	for _, cell := range c.cells {
		wide = max(wide, utf8.RuneCountInString(cell))
	}
	return wide
}

var figure = regexp.MustCompile(`^-?\d+(\.\d+)?$`)

// isText reports whether a cell of the column still says something when it is cut. A cloud's own ID can
// be longer than a line, so one past widestText is a text too.
func (c tableColumn) isText() bool {
	if isLink := strings.HasSuffix(strings.ToLower(c.name), "url"); isLink {
		return false
	}
	return c.natural() > widestText || !isID(c.name) && !slices.ContainsFunc(c.cells, figure.MatchString)
}

func isID(column string) bool {
	last := column[strings.LastIndex(column, ".")+1:]
	return last == "id" || strings.HasSuffix(last, "Id") || strings.HasSuffix(last, "Ids")
}

// cut is the column with each cell at most wide characters.
func (c tableColumn) cut(wide int) tableColumn {
	cells := make([]string, len(c.cells))
	for i, cell := range c.cells {
		cells[i] = cell
		if utf8.RuneCountInString(cell) > wide {
			cells[i] = string([]rune(cell)[:wide-1]) + textCut
		}
	}
	return tableColumn{name: c.name, cells: cells}
}
