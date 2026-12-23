// Package format rewrites Vex source in the canonical style used by
// `vex fmt`.
//
// The formatter keeps the line breaks of the source: it re-indents each
// line by four spaces per open bracket, normalises the spaces between
// tokens, collapses runs of blank lines to one and drops the blank lines
// that open or close a block. Comments are kept where they are.
package format

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/lexer"
	"github.com/vex-language/vex-lang/compiler/parser"
)

// The text of one level of indentation.
const indentUnit = "    "

// Returns [src] in the canonical style.
//
// Source that doesn't parse is returned unchanged with the syntax errors,
// a [diag.List].
func Source(src []byte) ([]byte, error) {
	return File(diag.NewFile("", string(src)))
}

// Returns the source of [f] in the canonical style, like [Source]; errors
// carry positions in [f].
func File(f *diag.File) ([]byte, error) {
	if _, err := parser.Parse(f); err != nil {
		return []byte(f.Src), err
	}
	src := f.Src
	if strings.Contains(src, "\r\n") {
		src = strings.ReplaceAll(src, "\r\n", "\n")
	}
	if strings.Contains(src, commentMark) {
		return []byte(f.Src), errors.New("source with NUL bytes can't be formatted")
	}
	in := diag.NewFile(f.Name, src)
	toks, _, err := lexer.Scan(in)
	if err != nil {
		return []byte(f.Src), err
	}
	p := &printer{src: src}
	if err := p.collect(toks); err != nil {
		return []byte(f.Src), err
	}
	p.classify()
	out := p.print()
	if err := equivalent(in, diag.NewFile(f.Name, out)); err != nil {
		return []byte(f.Src), fmt.Errorf("formatting would change the program (%v); please report this", err)
	}
	return []byte(out), nil
}

// The kind of an [elem].
type elemKind uint8

const (
	token elemKind = iota
	lineComment
	blockComment
)

// The role a token plays, where its kind alone doesn't settle its spacing.
type role uint8

const (
	plain role = iota
	binary
	unary
	postfix
	typeOpen
	typeClose
	prefixColon

	// The `:` before the width of a bitfield, `flags: uint32 : 3`.
	bitsColon

	// The operator an `operator` declaration defines, and the `(` after it.
	opName
)

// A token or comment of the source, with the layout before it.
type elem struct {
	kind elemKind
	tok  lexer.Token

	// The source text, without trailing spaces for comments.
	text string

	// The line breaks between the previous element and this one.
	newlines int

	// The spaces and tabs just before the element on its line.
	gap string

	role role

	// For `{` and `}`: a record type's braces, written without inner
	// spaces, as in `({int min, int max})`.
	tight bool
}

func (e *elem) is(k lexer.Kind) bool { return e != nil && e.kind == token && e.tok.Kind == k }

func (e *elem) opener() bool {
	return e.is(lexer.LParen) || e.is(lexer.LBracket) || e.is(lexer.LBrace)
}

func (e *elem) closer() bool {
	return e.is(lexer.RParen) || e.is(lexer.RBracket) || e.is(lexer.RBrace)
}

// Lays out the elements of one source file.
type printer struct {
	src   string
	elems []*elem
}

// Splits the source into tokens and the comments between them.
func (p *printer) collect(toks []lexer.Token) error {
	prevEnd := 0
	for _, t := range toks {
		if t.IsAutoSemi() {
			continue
		}
		newlines, gap, err := p.scanGap(prevEnd, t.Pos.Offset)
		if err != nil || t.Kind == lexer.EOF {
			return err
		}
		p.elems = append(p.elems, &elem{kind: token, tok: t, text: t.Text, newlines: newlines, gap: gap})
		prevEnd = t.End
	}
	return nil
}

// Adds the comments between offsets [from] and [to] as elements, and
// returns the line breaks and spaces left before [to].
func (p *printer) scanGap(from, to int) (int, string, error) {
	newlines, start := 0, from
	i := from
	for i < to {
		switch c := p.src[i]; {
		case c == '\n':
			newlines++
			i++
			start = i
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case strings.HasPrefix(p.src[i:to], "//"):
			end := strings.IndexByte(p.src[i:to], '\n')
			if end < 0 {
				end = to - i
			}
			text := strings.TrimRight(p.src[i:i+end], " \t\r")
			p.elems = append(p.elems, &elem{kind: lineComment, text: text, newlines: newlines, gap: p.src[start:i]})
			newlines = 0
			i += end
			start = i
		case strings.HasPrefix(p.src[i:to], "/*"):
			end := blockCommentEnd(p.src[:to], i)
			if end < 0 {
				return 0, "", fmt.Errorf("unterminated block comment")
			}
			p.elems = append(p.elems, &elem{kind: blockComment, text: p.src[i:end], newlines: newlines, gap: p.src[start:i]})
			newlines = 0
			i = end
			start = i
		default:
			return 0, "", fmt.Errorf("unexpected %q between tokens", c)
		}
	}
	return newlines, p.src[start:to], nil
}

// Returns the offset just after the nested `/* */` comment starting at
// [i] in [s], or -1.
func blockCommentEnd(s string, i int) int {
	depth := 0
	for i < len(s) {
		switch {
		case strings.HasPrefix(s[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(s[i:], "*/"):
			depth--
			i += 2
			if depth == 0 {
				return i
			}
		default:
			i++
		}
	}
	return -1
}

// Returns the token before element [i], skipping comments, or nil.
func (p *printer) prevToken(i int) *elem {
	for j := i - 1; j >= 0; j-- {
		if p.elems[j].kind == token {
			return p.elems[j]
		}
	}
	return nil
}

// Reports whether the `:` at element [i] comes before the width of a
// bitfield: `name: type : 3`.
func (p *printer) bitfieldWidth(i int) bool {
	next := p.nextToken(i)
	if next == nil || !next.is(lexer.Int) {
		return false
	}
	var before []*elem
	for j := i - 1; j >= 0 && len(before) < 2; j-- {
		if p.elems[j].kind == token {
			before = append(before, p.elems[j])
		}
	}
	return len(before) == 2 && before[0].is(lexer.Ident) && before[1].is(lexer.Colon)
}

// Returns the token after element [i], skipping comments, or nil.
func (p *printer) nextToken(i int) *elem {
	for j := i + 1; j < len(p.elems); j++ {
		if p.elems[j].kind == token {
			return p.elems[j]
		}
	}
	return nil
}

// Reports whether element [i] is directly followed by a token.
func (p *printer) gluedToNext(i int) bool {
	return i+1 < len(p.elems) && p.elems[i+1].kind == token && glued(p.elems[i], p.elems[i+1])
}

// Reports whether [e] ends an operand, so an operator after it is binary.
func endsOperand(e *elem) bool {
	if e == nil || e.kind != token {
		return false
	}
	switch e.tok.Kind {
	case lexer.Ident, lexer.Int, lexer.Float, lexer.String, lexer.StringTail, lexer.True, lexer.False, lexer.Nil,
		lexer.RParen, lexer.RBracket, lexer.RBrace:
		return true
	case lexer.Question, lexer.QuestionQuestion:
		return e.role == postfix
	case lexer.Gt:
		return e.role == typeClose
	}
	return false
}

// Reports whether the source has nothing between [a] and [b].
func glued(a, b *elem) bool { return a != nil && b.newlines == 0 && b.gap == "" }

// Reports whether a `??` at element [i] could end a type: the line ends
// after it, or a token that can follow a type does.
func (p *printer) closesType(i int) bool {
	next := p.nextToken(i)
	if next == nil || next.newlines > 0 {
		return true
	}
	switch next.tok.Kind {
	case lexer.Assign, lexer.RParen, lexer.RBracket, lexer.RBrace, lexer.LBrace, lexer.Comma, lexer.Gt,
		lexer.Question, lexer.QuestionQuestion, lexer.Throws, lexer.Semi, lexer.Colon, lexer.FatArrow:
		return true
	}
	return false
}

// Sets the role of each token from the tokens around it.
func (p *printer) classify() {
	typeDepth := 0
	// Set inside the type parameters of a declaration, which can give
	// defaults: `struct Stack<R: Hashable = NoRoute>`.
	declParams := false
	var braces []*elem
	for i, e := range p.elems {
		if e.kind != token || e.role == opName {
			continue
		}
		prev := p.prevToken(i)
		adjacent := glued(prev, e) && p.elems[i-1] == prev
		if typeDepth > 0 && !inTypeArgs(e.tok.Kind) && !(declParams && e.tok.Kind == lexer.Assign) {
			typeDepth = 0
		}
		switch k := e.tok.Kind; k {
		case lexer.Lt:
			// Type arguments follow a name directly; the lexer and parser
			// rely on that too.
			decl := typeDepth == 0 && prev.is(lexer.Ident) && p.declName(i-1)
			if prev.is(lexer.Ident) && adjacent && p.closesTypeArgs(i, decl || declParams) {
				e.role = typeOpen
				if typeDepth == 0 {
					declParams = decl
				}
				typeDepth++
			} else {
				e.role = binary
			}
		case lexer.Gt, lexer.GtEq:
			// The parser splits `>=` after type arguments, as in
			// `let b: Box<int>= x`.
			if typeDepth > 0 {
				e.role = typeClose
				typeDepth--
				declParams = declParams && typeDepth > 0
			} else {
				e.role = binary
			}
		case lexer.QuestionQuestion:
			// Glued to a type, as in `int??`, it is part of the type.
			if adjacent && p.closesType(i) {
				e.role = postfix
			} else {
				e.role = binary
			}
		case lexer.Question:
			if adjacent && (endsOperand(prev) || prev.is(lexer.Try) || prev.is(lexer.As)) {
				e.role = postfix
			} else {
				e.role = unary
			}
		case lexer.Minus, lexer.Plus, lexer.Amp, lexer.Star, lexer.Dot:
			// In the head of a collection `if`, `n -1` ends the condition
			// before the element `-1`, so that spacing stays.
			if endsOperand(prev) && !(k == lexer.Minus && !adjacent && p.gluedToNext(i)) {
				if k != lexer.Dot {
					e.role = binary
				}
			} else {
				e.role = unary
			}
		case lexer.Not, lexer.Tilde, lexer.Ellipsis:
			e.role = unary
		case lexer.DotDot, lexer.DotDotEq:
			if !endsOperand(prev) {
				e.role = unary
			}
		case lexer.Colon:
			if prev.is(lexer.LParen) || prev.is(lexer.Comma) {
				e.role = prefixColon
			}
			if p.bitfieldWidth(i) {
				e.role = bitsColon
			}
		case lexer.LBrace:
			e.tight = prev.is(lexer.LParen) || prev.is(lexer.Comma)
			braces = append(braces, e)
		case lexer.RBrace:
			if n := len(braces); n > 0 {
				e.tight = braces[n-1].tight
				braces = braces[:n-1]
			}
		case lexer.Ident:
			if e.text == "operator" && (prev == nil || e.newlines > 0 || prev.is(lexer.Pub) || prev.is(lexer.Semi) || prev.is(lexer.LBrace)) {
				p.operatorName(i)
			}
		default:
			if isBinary(k) {
				e.role = binary
			}
		}
	}
}

// Marks the operator after `operator` at element [i], as in
// `operator []=(`, and the `(` after it.
func (p *printer) operatorName(i int) {
	var name []*elem
	for j := i + 1; j < len(p.elems) && p.elems[j].kind == token; j++ {
		e := p.elems[j]
		if e.is(lexer.LParen) {
			if len(name) == 0 {
				return
			}
			for _, n := range name {
				n.role = opName
			}
			e.role = opName
			return
		}
		switch e.tok.Kind {
		case lexer.Plus, lexer.Minus, lexer.Star, lexer.Slash, lexer.Percent, lexer.Eq, lexer.Lt, lexer.LBracket, lexer.RBracket, lexer.Assign:
			name = append(name, e)
		default:
			return
		}
	}
}

// Reports whether the name at element [i] is the one a declaration with
// type parameters declares.
func (p *printer) declName(i int) bool {
	k := p.prevToken(i)
	return k.is(lexer.Struct) || k.is(lexer.Enum) || k.is(lexer.Fn) || k.is(lexer.Interface) || k.is(lexer.Typedef)
}

// Reports whether the `<` at element [i] is closed by a `>` with only
// tokens that can be part of types in between, and `=` if [defaults].
func (p *printer) closesTypeArgs(i int, defaults bool) bool {
	depth := 0
	for _, e := range p.elems[i:] {
		if e.kind != token {
			continue
		}
		switch k := e.tok.Kind; {
		case k == lexer.Lt:
			depth++
		case k == lexer.Gt || k == lexer.GtEq:
			depth--
			if depth == 0 {
				return true
			}
		case k == lexer.Assign && defaults:
		case !inTypeArgs(k):
			return false
		}
	}
	return false
}

// Reports whether [k] can appear inside type arguments.
func inTypeArgs(k lexer.Kind) bool {
	switch k {
	case lexer.Ident, lexer.LBracket, lexer.RBracket, lexer.Colon, lexer.Comma, lexer.Question, lexer.QuestionQuestion, lexer.Fn,
		lexer.LParen, lexer.RParen, lexer.Arrow, lexer.Throws, lexer.Dot, lexer.LBrace, lexer.RBrace,
		lexer.Lt, lexer.Gt, lexer.GtEq:
		return true
	}
	return false
}

// Reports whether [k] is always a binary operator.
func isBinary(k lexer.Kind) bool {
	switch k {
	case lexer.Slash, lexer.Percent, lexer.AmpPlus, lexer.AmpMinus, lexer.AmpStar, lexer.AndAnd, lexer.OrOr,
		lexer.Pipe, lexer.Caret, lexer.Shl, lexer.Shr, lexer.Eq, lexer.NotEq, lexer.EqEq, lexer.NotEqEq,
		lexer.LtEq, lexer.GtEq, lexer.QuestionQuestion, lexer.Arrow, lexer.FatArrow,
		lexer.Assign, lexer.PlusAssign, lexer.MinusAssign, lexer.StarAssign, lexer.SlashAssign,
		lexer.PercentAssign, lexer.AmpPlusAssign, lexer.AmpMinusAssign, lexer.AmpStarAssign, lexer.AmpAssign,
		lexer.PipeAssign, lexer.CaretAssign, lexer.ShlAssign, lexer.ShrAssign:
		return true
	}
	return false
}

// Reports whether a space goes between the tokens [a] and [b] on a line.
func space(a, b *elem) bool {
	ak, bk := a.tok.Kind, b.tok.Kind
	switch {
	case ak == lexer.StringHead || ak == lexer.StringMid:
		return false
	case bk == lexer.StringMid || bk == lexer.StringTail || bk == lexer.FormatSpec:
		return false
	case bk == lexer.Comma || bk == lexer.Semi || bk == lexer.RParen || bk == lexer.RBracket:
		return false
	case ak == lexer.LParen || ak == lexer.LBracket:
		return false
	case ak == lexer.At:
		return false
	case a.role == opName:
		return false
	case b.role == opName:
		return true
	case b.role == prefixColon, b.role == bitsColon, a.role == bitsColon:
		return true

	// These depend on the spaces around them, so they keep the source's.
	case ak == lexer.Gt && (bk == lexer.Gt || bk == lexer.GtEq):
		return !glued(a, b)
	case bk == lexer.Question:
		return !glued(a, b)
	case a.role == typeClose && (bk == lexer.LParen || bk == lexer.Dot || bk == lexer.LBracket):
		return !glued(a, b)
	case ak == lexer.RBrace && (bk == lexer.LParen || bk == lexer.LBracket):
		return !glued(a, b)

	case b.role == typeOpen || b.role == typeClose || a.role == typeOpen:
		return false
	case bk == lexer.Dot || bk == lexer.QuestionDot:
		return b.role == unary
	case ak == lexer.Dot || ak == lexer.QuestionDot:
		return false
	case bk == lexer.Colon:
		return false
	case ak == lexer.Colon:
		return a.role != prefixColon
	case a.role == unary:
		return false
	case b.role == postfix:
		return false
	case bk == lexer.DotDot || bk == lexer.DotDotEq:
		return b.role == unary
	case ak == lexer.DotDot || ak == lexer.DotDotEq:
		return false
	case ak == lexer.LBrace:
		return !a.tight && bk != lexer.RBrace
	case bk == lexer.RBrace:
		return !b.tight
	// After an operand, a spaced bracket ends a collection `if` head, as in
	// `[if ok [1] else []]`, so those keep the source's spacing.
	case bk == lexer.LParen || bk == lexer.LBracket:
		if endsOperand(a) {
			return !glued(a, b)
		}
		return ak != lexer.Fn && ak != lexer.Throws && ak != lexer.Pub
	}
	return true
}

// Reports whether a line that starts with [first], after a line ending
// with [last], continues the statement of that line.
func continues(last, first *elem) bool {
	if last == nil || first == nil || last.opener() || last.is(lexer.Comma) || last.is(lexer.Semi) || first.closer() {
		return false
	}
	if last.role == binary {
		return true
	}
	switch first.tok.Kind {
	case lexer.QuestionDot, lexer.QuestionQuestion, lexer.AndAnd, lexer.OrOr:
		return true
	case lexer.Dot:
		return first.role != unary
	}
	return false
}

// An open bracket while laying out lines.
type open struct {
	// The indentation of the bracket's line, and of the lines inside it.
	line, inner int

	// The output line the bracket is on.
	at int
}

// Returns the formatted source.
func (p *printer) print() string {
	var b strings.Builder
	var stack []open
	var lastTok *elem // the last token of the previous line
	lineNo := 0
	lineStart := true
	lineIndent := 0
	// The indentation brackets opened next are relative to: the line's, or
	// that of the line where a bracket closed on this line was opened.
	base := 0
	for i, e := range p.elems {
		if i == 0 || e.newlines > 0 {
			if i > 0 {
				b.WriteByte('\n')
				if e.newlines > 1 && !lastTok.opener() && !(e.kind == token && e.closer()) {
					b.WriteByte('\n')
				}
				lineNo++
			}
			lineStart = true
			first := e
			if e.kind != token {
				first = p.nextToken(i)
			}
			inner := 0
			if n := len(stack); n > 0 {
				inner = stack[n-1].inner
			}
			switch {
			case e.kind == token && e.closer() && len(stack) > 0:
				lineIndent = stack[len(stack)-1].line
			case first != nil && first.closer():
				lineIndent = inner
			default:
				lineIndent = inner
				if continues(lastTok, first) {
					lineIndent++
				}
			}
			b.WriteString(strings.Repeat(indentUnit, lineIndent))
			base = lineIndent
		}

		prev := (*elem)(nil)
		if i > 0 && !lineStart {
			prev = p.elems[i-1]
		}
		switch {
		case prev == nil:
		case e.kind == lineComment:
			b.WriteString(commentMark)
		case e.kind == blockComment:
			if !prev.opener() {
				b.WriteByte(' ')
			}
		case prev.kind != token:
			if !e.closer() && !e.is(lexer.Comma) {
				b.WriteByte(' ')
			}
		case space(prev, e):
			b.WriteByte(' ')
		}
		lineStart = false

		if e.kind == token && e.is(lexer.Semi) && p.dropSemi(i) {
			continue
		}
		b.WriteString(e.text)
		if e.kind != token {
			continue
		}
		lastTok = e
		switch {
		case e.opener():
			inner := base + 1
			if n := len(stack); n > 0 && stack[n-1].at == lineNo {
				inner = stack[n-1].inner
			}
			stack = append(stack, open{line: base, inner: inner, at: lineNo})
		case e.closer() && len(stack) > 0:
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if top.at != lineNo {
				base = top.line
			}
		}
	}
	if len(p.elems) > 0 {
		b.WriteByte('\n')
	}
	return alignComments(b.String())
}

// Marks where a trailing comment starts in the output of [printer.print],
// until [alignComments] replaces it with spaces.
const commentMark = "\x00"

// Returns [out] with the trailing comments of consecutive lines lined up
// one space after the longest code among those lines.
func alignComments(out string) string {
	lines := strings.Split(out, "\n")
	for i := 0; i < len(lines); {
		if !strings.Contains(lines[i], commentMark) {
			i++
			continue
		}
		j, width := i, 0
		for ; j < len(lines) && strings.Contains(lines[j], commentMark); j++ {
			code, _, _ := strings.Cut(lines[j], commentMark)
			width = max(width, utf8.RuneCountInString(code))
		}
		for ; i < j; i++ {
			code, comment, _ := strings.Cut(lines[i], commentMark)
			lines[i] = code + strings.Repeat(" ", width-utf8.RuneCountInString(code)+1) + comment
		}
	}
	return strings.Join(lines, "\n")
}

// Reports whether the explicit `;` at element [i] ends its line, where
// the line break ends the statement just as well.
func (p *printer) dropSemi(i int) bool {
	if i+1 < len(p.elems) {
		if next := p.elems[i+1]; next.newlines == 0 && next.kind != lineComment {
			return false
		}
	}
	prev := p.prevToken(i)
	if prev == nil || prev != p.elems[i-1] {
		return false
	}
	switch prev.tok.Kind {
	case lexer.Ident, lexer.Int, lexer.Float, lexer.String, lexer.StringTail, lexer.True, lexer.False, lexer.Nil,
		lexer.Return, lexer.Break, lexer.Continue, lexer.RParen, lexer.RBracket, lexer.RBrace:
	default:
		return false
	}
	if next := p.nextToken(i); next != nil {
		switch next.tok.Kind {
		case lexer.Dot, lexer.QuestionDot, lexer.QuestionQuestion, lexer.Semi:
			return false
		}
	}
	return true
}

// Reports an error unless [a] and [b] hold the same program: the same
// tokens, statement ends, syntax tree and doc comments.
func equivalent(a, b *diag.File) error {
	ta, da, err := lexer.Scan(a)
	if err != nil {
		return err
	}
	tb, db, err := lexer.Scan(b)
	if err != nil {
		return err
	}
	if len(ta) != len(tb) {
		return errors.New("the tokens differ")
	}
	for i := range ta {
		x, y := ta[i], tb[i]
		if x.Kind != y.Kind || x.Kind != lexer.Semi && (x.Text != y.Text || x.Value != y.Value) {
			return fmt.Errorf("token %q at %s became %q", x.Text, x.Pos, y.Text)
		}
	}
	if len(da) != len(db) {
		return errors.New("the doc comments differ")
	}
	for i := range da {
		if trimLines(da[i].Text) != trimLines(db[i].Text) {
			return fmt.Errorf("the doc comment at line %d differs", da[i].Line)
		}
	}
	fa, err := parser.Parse(a)
	if err != nil {
		return err
	}
	fb, err := parser.Parse(b)
	if err != nil {
		return err
	}
	if ast.Sexpr(fa) != ast.Sexpr(fb) {
		return errors.New("the syntax trees differ")
	}
	return nil
}

func trimLines(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.Join(lines, "\n")
}
