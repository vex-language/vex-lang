package lsp

import (
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/format"
)

// Returns the edit that formats a document as `vex fmt` does: one edit
// replacing the whole text, or none when it is already formatted or
// doesn't parse.
func (s *server) formatting(p formattingParams) []TextEdit {
	d := s.docs[p.TextDocument.URI]
	if d == nil {
		return []TextEdit{}
	}
	out, err := format.File(diag.NewFile(d.path, d.text))
	if err != nil || string(out) == d.text {
		return []TextEdit{}
	}
	return []TextEdit{{Range: rangeOf(d.text, 0, len(d.text)), NewText: string(out)}}
}
