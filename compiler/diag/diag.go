// Package diag reports problems found in Vex source code.
package diag

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// A location in a source file.
//
// [Line] and [Col] are 1-based; [Col] counts characters, not bytes.
type Pos struct {
	Offset int
	Line   int
	Col    int
}

// Returns the position as `line:col`.
func (p Pos) String() string { return fmt.Sprintf("%d:%d", p.Line, p.Col) }

// A single problem in a source file, such as a syntax or type error.
type Diagnostic struct {
	Pos Pos

	// The file the problem is in, when a program has several; nil means
	// the file being reported on.
	File *File

	// The number of characters to underline, starting at [Pos].
	Len int

	Message string

	// An optional suggestion shown next to the underline.
	Hint string

	// Set for a warning, which doesn't stop the program from building.
	Warning bool
}

// Returns the diagnostic as `line:col: message`.
func (d Diagnostic) Error() string { return d.Pos.String() + ": " + d.Message }

// A list of diagnostics that can be returned as a single error.
type List []Diagnostic

// Returns the first diagnostic and how many more follow.
func (l List) Error() string {
	switch len(l) {
	case 0:
		return "no errors"
	case 1:
		return l[0].Error()
	}
	return fmt.Sprintf("%s (and %d more errors)", l[0].Error(), len(l)-1)
}

// Sorts the list by module, the root module first, then by file and by
// position in the file.
func (l List) Sort() {
	sort.SliceStable(l, func(i, j int) bool {
		if a, b := l[i].File, l[j].File; a != b && a != nil && b != nil {
			if a.Module != b.Module {
				return a.Module < b.Module
			}
			return a.Name < b.Name
		}
		return l[i].Pos.Offset < l[j].Pos.Offset
	})
}

// A named source file with fast access to its lines.
type File struct {
	Name string
	Src  string

	// The place of the file's module in its program, 0 for the root
	// module, so problems are listed module by module.
	Module int

	lineStarts []int

	// The last position [PosOf] returned, so positions read in order
	// along a long line don't recount the line from its start.
	mu   sync.Mutex
	last Pos

	// Bytes scanned by [PosOf] so far.
	work int
}

// Creates a [File] from its name and contents.
func NewFile(name, src string) *File {
	starts := []int{0}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	return &File{Name: name, Src: src, lineStarts: starts}
}

// Returns the text of line [n] (1-based) without its line ending.
func (f *File) Line(n int) string {
	if n < 1 || n > len(f.lineStarts) {
		return ""
	}
	start := f.lineStarts[n-1]
	end := len(f.Src)
	if n < len(f.lineStarts) {
		end = f.lineStarts[n] - 1
	}
	if start == 0 {
		start = len(ByteOrderMark(f.Src))
	}
	return strings.TrimSuffix(f.Src[start:end], "\r")
}

// Returns the UTF-8 byte-order mark that starts [src], or "" when there is
// none. It is skipped like white space and not counted in columns.
func ByteOrderMark(src string) string {
	if strings.HasPrefix(src, "\uFEFF") {
		return "\uFEFF"
	}
	return ""
}

// Returns the number of bytes [PosOf] has scanned to compute columns. Tests
// use it to check that position lookups stay linear.
func (f *File) PosWork() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.work
}

// Returns the [Pos] for a byte offset in the file.
func (f *File) PosOf(offset int) Pos {
	line := sort.Search(len(f.lineStarts), func(i int) bool { return f.lineStarts[i] > offset })
	start := f.lineStarts[line-1]
	f.mu.Lock()
	defer f.mu.Unlock()
	from, col := start, 1
	if start == 0 {
		from = min(len(ByteOrderMark(f.Src)), offset)
	}
	if f.last.Line == line && f.last.Offset >= start && f.last.Offset <= offset {
		from, col = f.last.Offset, f.last.Col
	}
	f.work += offset - from
	p := Pos{Offset: offset, Line: line, Col: col + utf8.RuneCountInString(f.Src[from:offset])}
	f.last = p
	return p
}

// Returns the number of terminal columns [r] takes: 2 for wide East Asian
// characters and emoji, 0 for combining marks, and 1 otherwise.
func width(r rune) int {
	switch {
	case unicode.Is(unicode.Mn, r), r == 0x200B, r == 0x200D, r >= 0xFE00 && r <= 0xFE0F:
		return 0
	case r >= 0x1100 && r <= 0x115F, r >= 0x2E80 && r <= 0x303E, r >= 0x3041 && r <= 0x33FF,
		r >= 0x3400 && r <= 0x4DBF, r >= 0x4E00 && r <= 0x9FFF, r >= 0xA000 && r <= 0xA4CF,
		r >= 0xAC00 && r <= 0xD7A3, r >= 0xF900 && r <= 0xFAFF, r >= 0xFE30 && r <= 0xFE4F,
		r >= 0xFF00 && r <= 0xFF60, r >= 0xFFE0 && r <= 0xFFE6, r >= 0x1F300 && r <= 0x1F64F,
		r >= 0x1F680 && r <= 0x1F6FF, r >= 0x1F900 && r <= 0x1F9FF, r >= 0x1FA70 && r <= 0x1FAFF,
		r >= 0x20000 && r <= 0x3FFFD:
		return 2
	}
	return 1
}

// Terminal colours used by [Format].
type style struct{ err, warn, accent, hint, reset string }

var (
	plain   = style{}
	colored = style{err: "\x1b[1;31m", warn: "\x1b[1;33m", accent: "\x1b[1;34m", hint: "\x1b[36m", reset: "\x1b[0m"}
)

// Formats [d] with the offending source line and an underline:
//
//	error: unterminated string
//	  --> main.vx:3:13
//	   |
//	 3 |     let s = "abc
//	   |             ^^^^ add a closing "
func Format(f *File, d Diagnostic, color bool) string {
	s := plain
	if color {
		s = colored
	}
	if d.File != nil {
		f = d.File
	}
	if f == nil {
		return fmt.Sprintf("%serror%s: %s\n", s.err, s.reset, d.Message)
	}
	var b strings.Builder
	if d.Warning {
		fmt.Fprintf(&b, "%swarning%s: %s\n", s.warn, s.reset, d.Message)
	} else {
		fmt.Fprintf(&b, "%serror%s: %s\n", s.err, s.reset, d.Message)
	}

	num := fmt.Sprint(d.Pos.Line)
	pad := strings.Repeat(" ", len(num))
	fmt.Fprintf(&b, "%s%s-->%s %s:%s\n", pad, s.accent, s.reset, f.Name, d.Pos)

	line := f.Line(d.Pos.Line)
	if line == "" && d.Pos.Line > len(f.lineStarts) {
		return b.String()
	}
	fmt.Fprintf(&b, "%s %s|%s\n", pad, s.accent, s.reset)
	fmt.Fprintf(&b, "%s%s |%s %s\n", s.accent, num, s.reset, line)

	// Mirror tabs and wide characters from the source line so the
	// underline stays aligned.
	var lead strings.Builder
	col, n, chars := 1, 0, 0
	for _, r := range line {
		switch {
		case col < d.Pos.Col && r == '\t':
			lead.WriteByte('\t')
		case col < d.Pos.Col:
			lead.WriteString(strings.Repeat(" ", width(r)))
		case chars < d.Len:
			n += width(r)
			chars++
		}
		col++
	}
	if n < 1 {
		n = 1
	}
	fmt.Fprintf(&b, "%s %s|%s %s%s%s%s", pad, s.accent, s.reset, lead.String(), s.err, strings.Repeat("^", n), s.reset)
	if d.Hint != "" {
		fmt.Fprintf(&b, " %s%s%s", s.hint, d.Hint, s.reset)
	}
	b.WriteByte('\n')
	return b.String()
}
