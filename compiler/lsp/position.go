package lsp

import (
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Returns the file path of a `file:` URI, or false for other schemes.
func uriToPath(uri string) (string, bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return "", false
	}
	p := u.Path
	if runtime.GOOS == "windows" {
		// file:///C:/dir/a.vx has the path /C:/dir/a.vx.
		p = strings.TrimPrefix(p, "/")
	}
	return filepath.Clean(filepath.FromSlash(p)), true
}

// Returns the `file:` URI of the file at [path].
func pathToURI(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// Returns the position of byte offset [off] in [src].
func offsetToPosition(src string, off int) Position {
	off = min(max(off, 0), len(src))
	line, start := 0, 0
	for i := 0; i < off; i++ {
		if src[i] == '\n' {
			line++
			start = i + 1
		}
	}
	return Position{Line: line, Character: utf16Len(src[start:off])}
}

// Returns the byte offset of [pos] in [src], clamped to the line's end.
func positionToOffset(src string, pos Position) int {
	off := 0
	for line := 0; line < pos.Line; line++ {
		i := strings.IndexByte(src[off:], '\n')
		if i < 0 {
			return len(src)
		}
		off += i + 1
	}
	for n := 0; n < pos.Character && off < len(src); {
		r, size := utf8.DecodeRuneInString(src[off:])
		if r == '\n' || r == '\r' && strings.HasPrefix(src[off:], "\r\n") {
			break
		}
		n += utf16.RuneLen(r)
		if utf16.RuneLen(r) < 0 {
			n++
		}
		off += size
	}
	return off
}

// Returns the length of [s] in UTF-16 code units.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if l := utf16.RuneLen(r); l > 0 {
			n += l
		} else {
			n++
		}
	}
	return n
}

// Returns the range from byte offset [start] to [end] in [src].
func rangeOf(src string, start, end int) Range {
	return Range{Start: offsetToPosition(src, start), End: offsetToPosition(src, end)}
}
