package lexer

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/vex-language/vex-lang/compiler/diag"
)

// The maximum number of errors reported before the lexer stops.
const maxErrors = 20

// An open `{` inside an interpolated string.
type interpolation struct {
	// Unclosed `{` seen inside the expression, so `}` of a nested block
	// is not taken as the end of the interpolation.
	depth int

	// Unclosed `(` and `[` seen inside the expression, so a `:` in them
	// doesn't start a format spec.
	nest int

	// The byte offset of the string's opening quote.
	start int

	// The multi-line string the interpolation is in, or nil.
	multi *multiline

	// The byte offset of the interpolation's `{`.
	open int
}

// Splits source text into tokens.
type lexer struct {
	file   *diag.File
	src    string
	pos    int
	toks   []Token
	errs   diag.List
	interp []interpolation
	docs   []Doc
}

// A block of `///` doc comments on consecutive lines, each alone on its
// line.
type Doc struct {
	// The lines of the first and last comment.
	Line, EndLine int

	// The comment text without the slashes and one following space, its
	// lines joined with `\n`.
	Text string
}

// Returns the tokens of [f], always ending with an [EOF] token.
//
// Lexing continues after an error so several problems can be reported at
// once; the returned error is a [diag.List].
func Tokenize(f *diag.File) ([]Token, error) {
	toks, _, err := Scan(f)
	return toks, err
}

// Returns the tokens of [f] like [Tokenize], and its doc comments in
// source order.
func Scan(f *diag.File) ([]Token, []Doc, error) {
	l := &lexer{file: f, src: f.Src}
	l.run()
	if len(l.errs) > 0 {
		return l.toks, l.docs, l.errs
	}
	return l.toks, l.docs, nil
}

func (l *lexer) run() {
	l.pos = len(diag.ByteOrderMark(l.src))
	if !utf8.ValidString(l.src) {
		l.invalidUTF8()
	}
	for l.pos < len(l.src) && len(l.errs) < maxErrors {
		start := l.pos
		c := l.src[l.pos]
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			l.pos++
		case c == '\n':
			if n := len(l.interp); n > 0 && l.interp[n-1].multi != nil {
				// The rest of the line is text of the multi-line string.
				top := l.interp[n-1]
				l.interp = l.interp[:n-1]
				l.errorAt(top.open, 1, "close it with } on the same line", "unterminated string interpolation")
				l.multilineBody(l.pos, false, top.multi, false)
				break
			}
			if len(l.interp) > 0 {
				l.unterminatedInterpolation()
			}
			// A CRLF line ends where its \r is, as an LF line ends at its \n.
			if start > 0 && l.src[start-1] == '\r' {
				start--
			}
			l.lineBreak(start)
			l.pos++
		case c == '/' && l.peek(1) == '/':
			l.skipLineComment()
		case c == '/' && l.peek(1) == '*':
			l.blockComment()
		case c == 'r' && l.peek(1) == '"':
			l.pos++
			if strings.HasPrefix(l.src[l.pos:], `"""`) {
				l.multilineString(start, true)
			} else {
				l.rawString(start)
			}
		case isLetter(c):
			l.identifier()
		case c == '#' && isLetter(l.peek(1)):
			// Compiler directives: `#callerLocation`.
			l.pos++
			for l.pos < len(l.src) && (isLetter(l.src[l.pos]) || isDigit(l.src[l.pos])) {
				l.pos++
			}
			l.emit(Directive, start, l.pos, l.src[start+1:l.pos])
		case c == '$' && isDigit(l.peek(1)):
			// The positional fields of records: `$1`, `$2`, ...
			l.pos++
			for l.pos < len(l.src) && isDigit(l.src[l.pos]) {
				l.pos++
			}
			l.emit(Ident, start, l.pos, "")
		case isDigit(c):
			l.number()
		case strings.HasPrefix(l.src[l.pos:], `"""`):
			l.multilineString(start, false)
		case c == '"':
			l.pos++
			l.stringBody(start, start, true)
		case c == '{' && len(l.interp) > 0:
			l.interp[len(l.interp)-1].depth++
			l.operator()
		case (c == '(' || c == '[') && len(l.interp) > 0:
			l.interp[len(l.interp)-1].nest++
			l.operator()
		case (c == ')' || c == ']') && len(l.interp) > 0:
			if top := &l.interp[len(l.interp)-1]; top.nest > 0 {
				top.nest--
			}
			l.operator()
		case c == ':' && len(l.interp) > 0 && l.interp[len(l.interp)-1].depth == 0 && l.interp[len(l.interp)-1].nest == 0:
			l.formatSpec()
		case c == '}' && len(l.interp) > 0:
			top := &l.interp[len(l.interp)-1]
			if top.depth > 0 {
				top.depth--
				l.operator()
				break
			}
			l.interp = l.interp[:len(l.interp)-1]
			l.pos++
			if top.multi != nil {
				l.multilineBody(start, false, top.multi, false)
			} else {
				l.stringBody(start, top.start, false)
			}
		case c >= utf8.RuneSelf:
			l.nonASCII()
		default:
			l.operator()
		}
	}
	if len(l.interp) > 0 {
		l.unterminatedInterpolation()
	}
	l.lineBreak(len(l.src))
	l.emit(EOF, len(l.src), len(l.src), "")
}

// Returns the byte [n] positions ahead, or 0 past the end.
func (l *lexer) peek(n int) byte {
	if l.pos+n < len(l.src) {
		return l.src[l.pos+n]
	}
	return 0
}

func (l *lexer) emit(k Kind, start, end int, value string) {
	l.toks = append(l.toks, Token{Kind: k, Text: l.src[start:end], Value: value, Pos: l.file.PosOf(start), End: end})
}

// Records an error at byte offset [start] that underlines [length] characters.
func (l *lexer) errorAt(start, length int, hint, format string, args ...any) {
	l.errs = append(l.errs, diag.Diagnostic{
		Pos:     l.file.PosOf(start),
		Len:     length,
		Message: fmt.Sprintf(format, args...),
		Hint:    hint,
	})
}

// Inserts a statement end at a line break when the previous token can end
// a statement, unless the next line continues it with `.member`, `?.` or
// `??`.
func (l *lexer) lineBreak(at int) {
	if len(l.toks) == 0 {
		return
	}
	switch l.toks[len(l.toks)-1].Kind {
	case Ident, Int, Float, String, StringTail, True, False, Nil, Question, Return, Break, Continue, RParen, RBracket, RBrace, Throws, Directive:
	case Gt:
		if !l.closesTypeArgs() {
			return
		}
	default:
		return
	}
	if l.nextLineStartsWithDot(at) {
		return
	}
	l.toks = append(l.toks, Token{Kind: Semi, Text: "\n", Pos: l.file.PosOf(at), End: at})
}

// Reports whether the last token, a `>`, closes type arguments that touch
// the name before them, as in `first<int>`, or that follow a type's name
// after `:` or `->`.
func (l *lexer) closesTypeArgs() bool {
	depth := 0
	for i := len(l.toks) - 1; i > 0; i-- {
		switch t := l.toks[i]; t.Kind {
		case Gt:
			depth++
		case Lt:
			depth--
			if depth == 0 {
				prev := l.toks[i-1]
				if prev.Kind != Ident {
					return false
				}
				// A type after `:` or `->` may have a space before `<`,
				// which the parser reports.
				return prev.End == t.Pos.Offset || i > 1 && (l.toks[i-2].Kind == Colon || l.toks[i-2].Kind == Arrow)
			}
		case Ident, LBracket, RBracket, Colon, Comma, Question, QuestionQuestion, Fn, Async, LParen, RParen, Arrow, Dot, Throws, LBrace, RBrace:
		default:
			return false
		}
	}
	return false
}

// Reports whether the first code after offset [from] is `.` followed by
// something other than another `.`, or `?.` or `??`, skipping blank lines
// and comments.
func (l *lexer) nextLineStartsWithDot(from int) bool {
	i := from
	for i < len(l.src) {
		switch c := l.src[i]; {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case strings.HasPrefix(l.src[i:], "//"):
			for i < len(l.src) && l.src[i] != '\n' {
				i++
			}
		case strings.HasPrefix(l.src[i:], "/*"):
			i = blockCommentEnd(l.src, i)
			if i < 0 {
				return false
			}
		default:
			if strings.HasPrefix(l.src[i:], "?.") || strings.HasPrefix(l.src[i:], "??") {
				return true
			}
			return c == '.' && (i+1 >= len(l.src) || l.src[i+1] != '.')
		}
	}
	return false
}

// Returns the offset just after the `/* */` comment that starts at [i],
// which may nest, or -1 when it is never closed.
func blockCommentEnd(src string, i int) int {
	depth := 0
	for i < len(src) {
		switch {
		case strings.HasPrefix(src[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(src[i:], "*/"):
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

func (l *lexer) skipLineComment() {
	start := l.pos
	for l.pos < len(l.src) && l.src[l.pos] != '\n' {
		l.pos++
	}
	text := l.src[start:l.pos]
	if !strings.HasPrefix(text, "///") || strings.HasPrefix(text, "////") || !l.aloneOnLine(start) {
		return
	}
	text = strings.TrimSuffix(strings.TrimPrefix(text[3:], " "), "\r")
	line := l.file.PosOf(start).Line
	if n := len(l.docs); n > 0 && l.docs[n-1].EndLine == line-1 {
		l.docs[n-1].EndLine = line
		l.docs[n-1].Text += "\n" + text
		return
	}
	l.docs = append(l.docs, Doc{Line: line, EndLine: line, Text: text})
}

// Reports whether only spaces come before offset [at] on its line.
func (l *lexer) aloneOnLine(at int) bool {
	for i := at - 1; i >= len(diag.ByteOrderMark(l.src)) && l.src[i] != '\n'; i-- {
		if c := l.src[i]; c != ' ' && c != '\t' {
			return false
		}
	}
	return true
}

// Skips a `/* */` comment, which may nest. A comment spanning lines acts
// as a line break.
func (l *lexer) blockComment() {
	start := l.pos
	l.pos += 2
	depth, lines := 1, false
	for depth > 0 {
		if l.pos >= len(l.src) {
			l.errorAt(start, 2, "close it with */", "unterminated block comment")
			return
		}
		switch {
		case strings.HasPrefix(l.src[l.pos:], "/*"):
			depth++
			l.pos += 2
		case strings.HasPrefix(l.src[l.pos:], "*/"):
			depth--
			l.pos += 2
		default:
			if l.src[l.pos] == '\n' {
				lines = true
			}
			l.pos++
		}
	}
	if lines {
		l.lineBreak(start)
	}
}

func (l *lexer) identifier() {
	start := l.pos
	for l.pos < len(l.src) && (isLetter(l.src[l.pos]) || isDigit(l.src[l.pos])) {
		l.pos++
	}
	text := l.src[start:l.pos]
	if k, ok := keywords[text]; ok {
		l.emit(k, start, l.pos, "")
		return
	}
	l.emit(Ident, start, l.pos, "")
}

// Lexes an integer or float: `42`, `1_000`, `0xFF`, `0b1010`, `0o17`,
// `3.14`, `1e9`, `2.5e-3`.
func (l *lexer) number() {
	start := l.pos
	base := 10
	if l.src[l.pos] == '0' {
		switch l.peek(1) {
		case 'x', 'X':
			base = 16
		case 'b', 'B':
			base = 2
		case 'o', 'O':
			base = 8
		}
	}
	kind := Int
	if base != 10 {
		l.pos += 2
		digitsStart := l.pos
		l.digits(base)
		if l.pos == digitsStart {
			l.consumeAlnum()
			l.errorAt(start, utf8.RuneCountInString(l.src[start:l.pos]), "", "%s has no digits", l.src[start:start+2])
			l.emit(Int, start, l.pos, "0")
			return
		}
	} else {
		l.digits(10)
		leadingZero := l.src[start] == '0' && l.pos-start > 1
		if l.peek(0) == '.' && isDigit(l.peek(1)) {
			kind = Float
			l.pos++
			l.digits(10)
		}
		if e := l.peek(0); e == 'e' || e == 'E' {
			n := 1
			if s := l.peek(1); s == '+' || s == '-' {
				n = 2
			}
			if isDigit(l.peek(n)) {
				kind = Float
				l.pos += n
				l.digits(10)
			}
		}
		if leadingZero && kind == Int && !isLetter(l.peek(0)) {
			digits := strings.TrimLeft(strings.ReplaceAll(l.src[start:l.pos], "_", ""), "0")
			hint := "write " + digits
			switch {
			case digits == "":
				hint = "write 0"
			case !strings.ContainsAny(digits, "89"):
				hint += ", or 0o" + digits + " for octal"
			}
			l.errorAt(start, l.pos-start, hint, "numbers can't start with 0")
			l.emit(Int, start, l.pos, "0")
			return
		}
	}
	if c := l.peek(0); isLetter(c) || isDigit(c) {
		l.consumeAlnum()
		text := l.src[start:l.pos]
		l.errorAt(start, utf8.RuneCountInString(text), "", "invalid number %q", text)
		l.emit(kind, start, l.pos, "0")
		return
	}
	text := l.src[start:l.pos]
	if bad := misplacedSeparator(text, base); bad >= 0 {
		l.errorAt(start+bad, 1, "put _ only between digits", "misplaced digit separator in %s", text)
	}
	l.emit(kind, start, l.pos, strings.ReplaceAll(text, "_", ""))
}

func (l *lexer) digits(base int) {
	for l.pos < len(l.src) && (isDigitOf(l.src[l.pos], base) || l.src[l.pos] == '_') {
		l.pos++
	}
}

func (l *lexer) consumeAlnum() {
	for l.pos < len(l.src) && (isLetter(l.src[l.pos]) || isDigit(l.src[l.pos])) {
		l.pos++
	}
}

// Returns the index of the first `_` in [text] that is not between two
// digits of [base], or -1 if every separator is valid.
func misplacedSeparator(text string, base int) int {
	from := 0
	if base != 10 {
		from = 2
	}
	for i := from; i < len(text); i++ {
		if text[i] != '_' {
			continue
		}
		if i == from || i+1 >= len(text) || !isDigitOf(text[i-1], base) || !isDigitOf(text[i+1], base) {
			return i
		}
	}
	return -1
}

// Lexes string text up to the closing quote or the next `{`.
//
// [tokStart] is where this token begins (the quote or the `}`), and
// [strStart] is the opening quote of the whole string, used for errors.
func (l *lexer) stringBody(tokStart, strStart int, first bool) {
	var b strings.Builder
	for {
		if l.pos >= len(l.src) || l.src[l.pos] == '\n' {
			l.interp = l.interp[:0]
			end := l.pos
			for end > strStart && l.src[end-1] == '\r' {
				end--
			}
			l.errorAt(strStart, utf8.RuneCountInString(l.src[strStart:end]), `add a closing "`, "unterminated string")
			l.emit(tail(first), tokStart, l.pos, b.String())
			return
		}
		c := l.src[l.pos]
		switch c {
		case '"':
			l.pos++
			l.emit(tail(first), tokStart, l.pos, b.String())
			return
		case '{':
			l.pos++
			kind := StringMid
			if first {
				kind = StringHead
			}
			l.emit(kind, tokStart, l.pos, b.String())
			l.interp = append(l.interp, interpolation{start: strStart})
			return
		case '\\':
			l.escape(&b)
		default:
			b.WriteByte(c)
			l.pos++
		}
	}
}

// Lexes the format spec after a top-level `:` in an interpolation, up to
// the `}` that ends it. The spec is plain text: it can't hold a quote, a
// line break or a nested `{`.
func (l *lexer) formatSpec() {
	start := l.pos
	l.pos++
	reported := false
	for l.pos < len(l.src) {
		switch l.src[l.pos] {
		case '}':
			l.emit(FormatSpec, start, l.pos, l.src[start+1:l.pos])
			return
		case '\n', '"':
			l.emit(FormatSpec, start, l.pos, l.src[start+1:l.pos])
			l.errorAt(start, utf8.RuneCountInString(l.src[start:l.pos]), "end the spec with }, as in {price:.2}", "unterminated format spec")
			return
		case '{':
			if !reported {
				hint := "write the width and precision as numbers, as in {x:8.2}"
				if strings.ContainsAny(l.src[start:l.pos], " \t") {
					// More likely code, such as a type pattern, than a spec.
					hint = "put the expression in ( ) when its : doesn't start a format spec"
				}
				l.errorAt(l.pos, 1, hint, "a format spec can't contain an interpolation")
				reported = true
			}
			end := strings.IndexAny(l.src[l.pos:], "}\n\"")
			if end < 0 {
				l.pos = len(l.src)
				continue
			}
			l.pos += end
			if l.src[l.pos] == '}' {
				l.pos++
			}
			continue
		}
		l.pos++
	}
	l.emit(FormatSpec, start, l.pos, l.src[start+1:l.pos])
}

// Returns the kind for a string piece that ends at a closing quote.
func tail(first bool) Kind {
	if first {
		return String
	}
	return StringTail
}

// Decodes one escape sequence starting at the backslash.
func (l *lexer) escape(b *strings.Builder) {
	start := l.pos
	l.pos++
	// A backslash at the end of a line leaves the string unterminated,
	// which is reported once, whatever the line ending.
	if l.pos >= len(l.src) || l.src[l.pos] == '\n' || strings.HasPrefix(l.src[l.pos:], "\r\n") {
		return
	}
	c := l.src[l.pos]
	l.pos++
	switch c {
	case 'n':
		b.WriteByte('\n')
	case 't':
		b.WriteByte('\t')
	case 'r':
		b.WriteByte('\r')
	case '\\', '"', '{', '}':
		b.WriteByte(c)
	case 'u':
		l.unicodeEscape(b, start)
	default:
		r, size := utf8.DecodeRuneInString(l.src[l.pos-1:])
		l.pos += size - 1
		l.errorAt(start, 2, `write \\ for a backslash`, "unknown escape sequence \\%c", r)
	}
}

// Decodes `\u{1F600}` after the `u` has been read.
func (l *lexer) unicodeEscape(b *strings.Builder, start int) {
	const hint = `write it as \u{1F600}`
	if l.peek(0) != '{' {
		l.errorAt(start, 2, hint, "invalid unicode escape")
		return
	}
	l.pos++
	digitsStart := l.pos
	for l.pos < len(l.src) && isDigitOf(l.src[l.pos], 16) {
		l.pos++
	}
	hex := l.src[digitsStart:l.pos]
	if l.peek(0) != '}' || len(hex) == 0 || len(hex) > 6 {
		l.errorAt(start, l.pos-start, hint, "invalid unicode escape")
		return
	}
	l.pos++
	v, _ := strconv.ParseUint(hex, 16, 32)
	r := rune(v)
	if !utf8.ValidRune(r) {
		l.errorAt(start, l.pos-start, "", "invalid unicode code point U+%s", strings.ToUpper(hex))
		return
	}
	b.WriteRune(r)
}

// Reports an interpolation still open at the end of the input.
func (l *lexer) unterminatedInterpolation() {
	start := l.interp[0].start
	l.interp = l.interp[:0]
	l.errorAt(start, 1, `close it with } and "`, "unterminated string interpolation")
}

func (l *lexer) operator() {
	start := l.pos
	for _, op := range operators {
		if strings.HasPrefix(l.src[l.pos:], op.text) {
			l.pos += len(op.text)
			l.emit(op.kind, start, l.pos, "")
			return
		}
	}
	c := l.src[l.pos]
	if c == '\'' {
		l.singleQuoted()
		return
	}
	l.pos++
	hint := ""
	switch c {
	case '#':
		hint = "comments start with //"
	}
	l.errorAt(start, 1, hint, "unexpected character %q", c)
}

// Reports a single-quoted literal once and keeps it as a string so lexing
// can continue normally.
func (l *lexer) singleQuoted() {
	start := l.pos
	end := strings.IndexAny(l.src[start+1:], "'\n")
	if end < 0 || l.src[start+1+end] != '\'' {
		l.pos++
		l.errorAt(start, 1, `strings use double quotes: "text"`, "unexpected single quote")
		return
	}
	l.pos = start + end + 2
	text := l.src[start:l.pos]
	l.errorAt(start, utf8.RuneCountInString(text), `strings use double quotes: "text"`, "single quotes are not used for strings")
	l.emit(String, start, l.pos, text[1:len(text)-1])
}

// Reports a non-ASCII character outside a string or comment.
func (l *lexer) nonASCII() {
	start := l.pos
	r, size := utf8.DecodeRuneInString(l.src[l.pos:])
	l.pos += size
	hint := ""
	switch r {
	case '“', '”':
		hint = `use straight quotes: "text"`
	case '‘', '’':
		hint = `strings use straight double quotes: "text"`
	default:
		hint = "names may use only ASCII letters, digits and _"
	}
	if r == utf8.RuneError && size == 1 {
		// Already reported by [lexer.invalidUTF8].
		return
	}
	if la, ok := lookAlikes[r]; ok {
		l.errorAt(start, 1, la.hint, "unexpected %s (U+%04X)", la.name, r)
		return
	}
	l.errorAt(start, 1, hint, "unexpected character %q", r)
}

// A character that looks like ASCII or is invisible, named in errors.
type lookAlike struct{ name, hint string }

var lookAlikes = map[rune]lookAlike{
	0x00A0: {"non-breaking space", "use a plain space"},
	0x2007: {"figure space", "use a plain space"},
	0x202F: {"narrow non-breaking space", "use a plain space"},
	0x3000: {"ideographic space", "use a plain space"},
	0x200B: {"zero-width space", "remove it"},
	0x200C: {"zero-width non-joiner", "remove it"},
	0x200D: {"zero-width joiner", "remove it"},
	0x2060: {"word joiner", "remove it"},
	0xFEFF: {"zero-width no-break space", "remove it"},
	0x2212: {"minus sign '−'", "use the ASCII -"},
	0x2013: {"en dash '–'", "use the ASCII -"},
	0x2014: {"em dash '—'", "use the ASCII -"},
	0x00D7: {"multiplication sign '×'", "use * to multiply"},
	0x00F7: {"division sign '÷'", "use / to divide"},
	0xFF1B: {"fullwidth semicolon '；'", "use the ASCII ;"},
	0xFF08: {"fullwidth parenthesis '（'", "use the ASCII ("},
	0xFF09: {"fullwidth parenthesis '）'", "use the ASCII )"},
}

// Reports each byte of the source that isn't valid UTF-8, inside strings
// and comments too.
func (l *lexer) invalidUTF8() {
	for i := 0; i < len(l.src) && len(l.errs) < maxErrors; {
		r, size := utf8.DecodeRuneInString(l.src[i:])
		if r == utf8.RuneError && size == 1 {
			l.errorAt(i, 1, "save the file as UTF-8", "invalid UTF-8 in source")
		}
		i += size
	}
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' }

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isDigitOf(c byte, base int) bool {
	switch base {
	case 2:
		return c == '0' || c == '1'
	case 8:
		return c >= '0' && c <= '7'
	case 16:
		return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
	}
	return isDigit(c)
}
