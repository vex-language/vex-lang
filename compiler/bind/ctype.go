package bind

import (
	"strconv"
	"strings"
)

// The kinds of [ctype].
type ckind int

const (
	cBuiltin ckind = iota
	cName
	cTag
	cPointer
	cArray
	cFunc
	cUnknown
)

// A C type, parsed from the way clang prints it, such as
// `const char *` or `int (*)(void *, long long)`.
type ctype struct {
	kind ckind

	// The builtin type in a canonical spelling, such as "unsigned int";
	// the typedef name; or the tag name, which is "" for an unnamed
	// struct, union or enum.
	name string

	// "struct", "union" or "enum" for a tag type.
	tag string

	// The id of the declaration of a tag type, when it is known from the
	// syntax tree rather than by name.
	id string

	// Set when the type itself is const, as the char of `const char *`.
	isConst bool

	// The element of a pointer or array, or the result of a function.
	elem *ctype

	// The length of an array, or -1 when it has none.
	n int

	params   []*ctype
	variadic bool

	// The text that couldn't be parsed, for a [cUnknown] type.
	text string
}

// Returns a C spelling of [t], for messages.
func (t *ctype) String() string {
	switch t.kind {
	case cBuiltin, cName:
		return constPrefix(t) + t.name
	case cTag:
		if t.name == "" {
			return t.tag + " (unnamed)"
		}
		return constPrefix(t) + t.tag + " " + t.name
	case cPointer:
		if t.elem.kind == cFunc {
			return t.elem.funcString("(*)")
		}
		if t.elem.kind == cPointer {
			return t.elem.String() + "*"
		}
		return t.elem.String() + " *"
	case cArray:
		dims := ""
		e := t
		for ; e.kind == cArray; e = e.elem {
			if e.n < 0 {
				dims += "[]"
			} else {
				dims += "[" + strconv.Itoa(e.n) + "]"
			}
		}
		return e.String() + dims
	case cFunc:
		return t.funcString("")
	}
	return t.text
}

func constPrefix(t *ctype) string {
	if t.isConst {
		return "const "
	}
	return ""
}

// Returns the function type [t] with [mid] between its result and
// parameters.
func (t *ctype) funcString(mid string) string {
	var ps []string
	for _, p := range t.params {
		ps = append(ps, p.String())
	}
	if t.variadic {
		ps = append(ps, "...")
	}
	if len(ps) == 0 {
		ps = []string{"void"}
	}
	return t.elem.String() + " " + mid + "(" + strings.Join(ps, ", ") + ")"
}

// The words that make up C's builtin types.
var builtinWords = map[string]bool{
	"void": true, "char": true, "short": true, "int": true, "long": true, "signed": true, "unsigned": true,
	"float": true, "double": true, "_Bool": true, "bool": true, "__int128": true, "_Complex": true,
	"_Float16": true, "__fp16": true, "__bf16": true,
}

// Qualifiers and annotations that don't change how a type is passed.
var ignoredWords = map[string]bool{
	"volatile": true, "restrict": true, "__restrict": true, "__restrict__": true,
	"_Nonnull": true, "_Nullable": true, "_Null_unspecified": true, "_Nullable_result": true,
	"__unsafe_unretained": true, "__strong": true, "__weak": true, "__autoreleasing": true,
}

// A tokenizer and parser for C type names as clang prints them.
type typeParser struct {
	toks []string
	pos  int
	bad  bool
}

// Parses the C type [s].
func parseCType(s string) *ctype {
	p := &typeParser{toks: tokenizeType(s)}
	t := p.typeName()
	if p.bad || p.pos != len(p.toks) {
		return &ctype{kind: cUnknown, text: s}
	}
	return t
}

// Splits [s] into identifiers, numbers and punctuation. The text clang
// gives unnamed types, such as `(unnamed struct at a.h:3:9)`, becomes one
// token.
func tokenizeType(s string) []string {
	var toks []string
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t':
			i++
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9':
			j := i
			for j < len(s) && (s[j] == '_' || s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z' || s[j] >= '0' && s[j] <= '9') {
				j++
			}
			toks = append(toks, s[i:j])
			i = j
		case c == '(' && (strings.HasPrefix(s[i:], "(unnamed") || strings.HasPrefix(s[i:], "(anonymous")):
			depth, j := 0, i
			for ; j < len(s); j++ {
				if s[j] == '(' {
					depth++
				} else if s[j] == ')' {
					depth--
					if depth == 0 {
						break
					}
				}
			}
			toks = append(toks, s[i:min(j+1, len(s))])
			i = j + 1
		case strings.HasPrefix(s[i:], "..."):
			toks = append(toks, "...")
			i += 3
		case c == ':' && strings.HasPrefix(s[i:], "::"):
			toks = append(toks, "::")
			i += 2
		default:
			toks = append(toks, string(c))
			i++
		}
	}
	return toks
}

func (p *typeParser) peek() string {
	if p.pos < len(p.toks) {
		return p.toks[p.pos]
	}
	return ""
}

func (p *typeParser) next() string {
	t := p.peek()
	p.pos++
	return t
}

func (p *typeParser) expect(s string) {
	if p.next() != s {
		p.bad = true
	}
}

// Parses specifiers then an abstract declarator.
func (p *typeParser) typeName() *ctype {
	base := p.specifiers()
	if base == nil {
		p.bad = true
		return &ctype{kind: cUnknown}
	}
	return p.declarator()(base)
}

// Parses the specifiers of a type, such as `const unsigned long`,
// `struct point` or `size_t`.
func (p *typeParser) specifiers() *ctype {
	var words []string
	var t *ctype
	isConst := false
	for {
		tok := p.peek()
		switch {
		case tok == "const":
			isConst = true
			p.next()
		case ignoredWords[tok]:
			p.next()
		case tok == "_Atomic" || tok == "__attribute__" || tok == "typeof" || tok == "__typeof__":
			p.bad = true
			return nil
		case builtinWords[tok]:
			words = append(words, p.next())
		case (tok == "struct" || tok == "union" || tok == "enum") && t == nil && len(words) == 0:
			p.next()
			t = &ctype{kind: cTag, tag: tok}
			name := p.peek()
			if strings.HasPrefix(name, "(") && len(name) > 1 {
				p.next()
			} else if isIdent(name) {
				t.name = p.next()
			} else {
				p.bad = true
				return nil
			}
		case isIdent(tok) && t == nil && len(words) == 0:
			t = &ctype{kind: cName, name: p.next()}
		default:
			if t == nil && len(words) > 0 {
				t = &ctype{kind: cBuiltin, name: canonicalBuiltin(words)}
			}
			if t != nil {
				t.isConst = isConst
			}
			return t
		}
	}
}

// Reports whether [s] is a C identifier.
func isIdent(s string) bool {
	if s == "" || s[0] >= '0' && s[0] <= '9' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// Returns the canonical spelling of the builtin type made of [words].
func canonicalBuiltin(words []string) string {
	count := map[string]int{}
	for _, w := range words {
		count[w]++
	}
	sign := ""
	if count["unsigned"] > 0 {
		sign = "unsigned "
	}
	switch {
	case count["void"] > 0:
		return "void"
	case count["_Bool"] > 0 || count["bool"] > 0:
		return "_Bool"
	case count["_Complex"] > 0 || count["__int128"] > 0 || count["_Float16"] > 0 || count["__fp16"] > 0 || count["__bf16"] > 0:
		return strings.Join(words, " ")
	case count["float"] > 0:
		return "float"
	case count["double"] > 0 && count["long"] > 0:
		return "long double"
	case count["double"] > 0:
		return "double"
	case count["char"] > 0:
		if count["signed"] > 0 {
			return "signed char"
		}
		return sign + "char"
	case count["short"] > 0:
		return sign + "short"
	case count["long"] > 1:
		return sign + "long long"
	case count["long"] == 1:
		return sign + "long"
	}
	return sign + "int"
}

// Parses an abstract declarator and returns the function that builds the
// declared type from its base type.
func (p *typeParser) declarator() func(*ctype) *ctype {
	if p.peek() == "*" {
		p.next()
		isConst := false
		for p.peek() == "const" || ignoredWords[p.peek()] {
			isConst = isConst || p.next() == "const"
		}
		inner := p.declarator()
		return func(b *ctype) *ctype { return inner(&ctype{kind: cPointer, elem: b, isConst: isConst}) }
	}
	if p.peek() == "^" {
		p.bad = true
		p.next()
	}
	inner := func(b *ctype) *ctype { return b }
	if p.peek() == "(" && p.pos+1 < len(p.toks) && (p.toks[p.pos+1] == "*" || p.toks[p.pos+1] == "(" || p.toks[p.pos+1] == "^") {
		p.next()
		inner = p.declarator()
		p.expect(")")
	}
	var suffixes []func(*ctype) *ctype
	for !p.bad {
		switch p.peek() {
		case "[":
			p.next()
			n := -1
			if tok := p.peek(); tok != "]" {
				v, err := strconv.Atoi(tok)
				if err != nil {
					p.bad = true
					return inner
				}
				n = v
				p.next()
			}
			p.expect("]")
			suffixes = append(suffixes, func(b *ctype) *ctype { return &ctype{kind: cArray, elem: b, n: n} })
			continue
		case "(":
			p.next()
			f := &ctype{kind: cFunc}
			for p.peek() != ")" && !p.bad && p.pos < len(p.toks) {
				if p.peek() == "..." {
					p.next()
					f.variadic = true
					continue
				}
				f.params = append(f.params, p.typeName())
				if p.peek() == "," {
					p.next()
				}
			}
			p.expect(")")
			if len(f.params) == 1 && f.params[0].kind == cBuiltin && f.params[0].name == "void" {
				f.params = nil
			}
			suffixes = append(suffixes, func(b *ctype) *ctype {
				g := *f
				g.elem = b
				return &g
			})
			continue
		}
		break
	}
	return func(b *ctype) *ctype {
		for i := len(suffixes) - 1; i >= 0; i-- {
			b = suffixes[i](b)
		}
		return inner(b)
	}
}
