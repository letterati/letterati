package prompt

import (
	"slices"
	"strings"

	"golang.org/x/text/width"
)

// aligned lines up the tables in what a command prints. Lines with tabs in them are rows,
// and rows that follow each other are one table. A column that has nothing below its head
// is left out, and so are empty lines at the end.
func aligned(text string) string {
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		from := i
		for i < len(lines) && strings.Contains(lines[i], "\t") {
			i++
		}
		align(lines[from:i])
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

// align writes the rows of one table anew. The last cell of a row may be longer than its
// column, since nothing comes after it: such a one says why there is nothing more.
func align(rows []string) {
	cells, filled, wide := make([][]string, len(rows)), []bool{}, []int{}
	for i, row := range rows {
		cells[i] = strings.Split(strings.TrimRight(row, "\t "), "\t")
		for j, cell := range cells[i] {
			if cell = strings.TrimSpace(cell); j == len(filled) {
				filled, wide = append(filled, false), append(wide, 0)
			}
			cells[i][j] = cell
			filled[j] = filled[j] || i > 0 && cell != ""
			if j < len(cells[i])-1 {
				wide[j] = max(wide[j], columns(cell))
			}
		}
	}
	for i, row := range cells {
		var b strings.Builder
		for j, cell := range row {
			if !filled[j] {
				continue
			}
			room := strings.Repeat(" ", max(wide[j]-columns(cell), 0))
			if strings.HasSuffix(cell, "%") {
				cell, room = room+cell, ""
			}
			b.WriteString(cell + room + "  ")
		}
		rows[i] = strings.TrimRight(b.String(), " ")
	}
}

// columns is how wide something is on a terminal, where a Chinese character takes two.
func columns(s string) int {
	n := 0
	for _, r := range s {
		n++
		if slices.Contains([]width.Kind{width.EastAsianWide, width.EastAsianFullwidth}, width.LookupRune(r).Kind()) {
			n++
		}
	}
	return n
}
