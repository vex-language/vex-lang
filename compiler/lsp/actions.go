package lsp

import (
	"regexp"
	"strings"

	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/lexer"
)

// Hints whose advice is an edit the server can make.
var (
	didYouMean = regexp.MustCompile(`did you mean '([^']+)'\?`)
	convertTo  = regexp.MustCompile(`^(?:convert|parse) it with (\w+)\(\.\.\.\)`)
	renameTo   = regexp.MustCompile(`or name it (_\w+)$`)
	noParens   = regexp.MustCompile(`^write (if|while) .* \{$`)
	addPrefix  = regexp.MustCompile(`^write ((\w+)\.(\w+)): names of a renamed import`)
)

func (s *server) codeActions(p codeActionParams) any {
	out := []codeAction{}
	d := s.docs[p.TextDocument.URI]
	a, f := s.analysisOf(d)
	if f == nil {
		return out
	}
	src := f.file.Src
	from := positionToOffset(src, p.Range.Start)
	to := positionToOffset(src, p.Range.End)
	for _, dg := range a.diags {
		if dg.File != f.file || dg.Hint == "" || dg.Pos.Line == 0 {
			continue
		}
		start := min(dg.Pos.Offset, len(src))
		end := advanceRunes(src, start, max(dg.Len, 1))
		if end < from || start > to {
			continue
		}
		title, edits := quickFix(src, dg, start, end)
		if len(edits) == 0 {
			continue
		}
		out = append(out, codeAction{
			Title:       title,
			Kind:        "quickfix",
			Diagnostics: []Diagnostic{s.toDiagnostic(p.TextDocument.URI, f.file, dg)},
			IsPreferred: true,
			Edit:        &WorkspaceEdit{Changes: map[string][]TextEdit{p.TextDocument.URI: edits}},
		})
	}
	return out
}

// Returns the edit that carries out the hint of [d], which underlines
// [start, end) of [src], with a title for it; no edits when the hint
// isn't one the server can apply.
func quickFix(src string, d diag.Diagnostic, start, end int) (string, []TextEdit) {
	hint := d.Hint
	edit := func(from, to int, text string) []TextEdit {
		return []TextEdit{{Range: rangeOf(src, from, to), NewText: text}}
	}
	text := src[start:end]
	switch {
	case didYouMean.MatchString(hint):
		name := didYouMean.FindStringSubmatch(hint)[1]
		// Replace the last name underlined, keeping a module name before
		// it, as in `math.sqr`.
		i := len(text)
		for i > 0 && isIdentByte(text[i-1]) {
			i--
		}
		if i == len(text) {
			return "", nil
		}
		return "Change to '" + name + "'", edit(start+i, end, name)
	case hint == "remove this import" || hint == "leave out the import":
		lineStart := strings.LastIndexByte(src[:start], '\n') + 1
		next := lineEnd(src, end)
		if next < len(src) {
			next++
		}
		return "Remove the import", edit(lineStart, next, "")
	case hint == "remove it" && text == ";":
		return "Remove the ;", edit(start, end, "")
	case convertTo.MatchString(hint):
		fn := convertTo.FindStringSubmatch(hint)[1]
		return "Wrap in " + fn + "(...)", edit(start, end, fn+"("+text+")")
	case hint == "use . instead":
		if start >= 2 && src[start-2:start] == "?." {
			return "Change ?. to .", edit(start-2, start, ".")
		}
	case renameTo.MatchString(hint):
		name := renameTo.FindStringSubmatch(hint)[1]
		if strings.TrimPrefix(name, "_") == text {
			return "Rename to " + name, edit(start, end, name)
		}
	case addPrefix.MatchString(hint):
		m := addPrefix.FindStringSubmatch(hint)
		if text == m[3] {
			return "Change to '" + m[1] + "'", edit(start, end, m[1])
		}
	case strings.Contains(hint, "_ => ...") && text == "match":
		if at, indent := lastArmSpot(src, start); at >= 0 {
			return "Add a _ arm", edit(at, at, indent+`_ => panic("unhandled case")`+"\n")
		}
	case noParens.MatchString(hint) && text == "(":
		if close := matchingParen(src, start); close > 0 {
			return "Remove the parentheses", []TextEdit{
				{Range: rangeOf(src, start, start+1), NewText: ""},
				{Range: rangeOf(src, close, close+1), NewText: ""},
			}
		}
	}
	return "", nil
}

// Returns the offset of the `)` that closes the `(` at [open] in [src],
// or -1.
func matchingParen(src string, open int) int {
	depth := 0
	inString := false
	for i := open; i < len(src); i++ {
		ch := src[i]
		switch {
		case inString:
			if ch == '\\' {
				i++
			} else if ch == '"' {
				inString = false
			}
		case ch == '"':
			inString = true
		case ch == '(':
			depth++
		case ch == ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// Returns where an arm goes after the last one of the match whose
// keyword is at [match] in [src], the start of the line of its closing
// brace, with the indentation of its arms; -1 when the brace doesn't
// stand on its own line.
func lastArmSpot(src string, match int) (int, string) {
	toks, _ := lexer.Tokenize(diag.NewFile("", src))
	depth := 0
	open := false
	for _, t := range toks {
		if t.Pos.Offset <= match {
			continue
		}
		switch t.Kind {
		case lexer.LParen, lexer.LBracket:
			if !open {
				depth++
				continue
			}
		case lexer.RParen, lexer.RBracket:
			if !open {
				depth--
				continue
			}
		}
		switch {
		case t.Kind == lexer.LBrace && !open && depth == 0:
			open, depth = true, 1
		case t.Kind == lexer.LBrace && open:
			depth++
		case t.Kind == lexer.RBrace && open:
			depth--
			if depth > 0 {
				continue
			}
			lineStart := strings.LastIndexByte(src[:t.Pos.Offset], '\n') + 1
			indent := src[lineStart:t.Pos.Offset]
			if strings.TrimLeft(indent, " \t") != "" {
				return -1, ""
			}
			return lineStart, indent + "    "
		case t.Kind == lexer.EOF:
			return -1, ""
		}
	}
	return -1, ""
}
