// Package parser builds the syntax tree of a Vex source file.
package parser

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/lexer"
	"github.com/vex-language/vex-lang/compiler/panics"
)

// The maximum number of errors reported before parsing stops.
const maxErrors = 20

// The deepest nesting of expressions, statements, types and patterns the
// parser accepts, well below what would overflow the stack.
const maxDepth = 1000

// Unwinds the current statement or declaration after a syntax error.
type bailout struct{}

// Stops parsing once [maxErrors] is reached.
type tooMany struct{}

type parser struct {
	file    *diag.File
	toks    []lexer.Token
	p       int
	lastEnd int
	errs    diag.List
	warns   diag.List

	// The lines that start with an attribute, which may stand between a
	// doc comment and its declaration.
	attrLines map[int]bool

	// Set while parsing an `if`, `while` or `for` header, where `{` starts
	// the body instead of a trailing block.
	noTrailing bool

	// Set while parsing the header of an `if` or `for` element in a list
	// or map literal, where a `(`, `[` or `-` after a space starts the
	// element: in `if wide [1, 2]`, the list is the element.
	elemHead bool

	// Set inside an interface, where methods may leave out their body.
	inInterface bool
	inExtern    bool

	// Set while parsing a field's default value, where a block that starts
	// with `didSet` belongs to the field.
	inDefault bool

	// The current nesting, counted by [parser.enter].
	depth int
	// The index of the first token of the code a [parser.guard] runs,
	// set before its sync function is called.
	guarded int
	// The lowest precedence of the operators the expression being parsed
	// may still take, which bounds how far a `try` reaches.
	tryMin int
}

// Turns each `internal` that starts a declaration or member into a [lexer.Pub]
// token, keeping its text, since it is a keyword only there: before a
// keyword that starts one, `pub(init)` or a name, on the same line.
func markInternal(toks []lexer.Token) {
	for i := 0; i+1 < len(toks); i++ {
		t, next := toks[i], toks[i+1]
		if t.Kind != lexer.Ident || t.Text != "internal" || next.Pos.Line != t.Pos.Line {
			continue
		}
		switch next.Kind {
		case lexer.Fn, lexer.Async, lexer.Struct, lexer.Enum, lexer.Interface, lexer.Extern, lexer.Const, lexer.Typedef, lexer.Static, lexer.Let, lexer.Var, lexer.Ident:
			toks[i].Kind = lexer.Pub
		case lexer.Pub:
			if i+2 < len(toks) && toks[i+2].Kind == lexer.LParen {
				toks[i].Kind = lexer.Pub
			}
		}
	}
}

// Parses [f] into a syntax tree.
//
// On syntax errors the returned error is a [diag.List] and the tree may be
// incomplete. Lexical errors are returned without parsing.
func Parse(f *diag.File) (*ast.File, error) {
	panics.Plant("parse")
	toks, docs, err := lexer.Scan(f)
	if err != nil {
		return nil, err
	}
	markInternal(toks)
	p := &parser{file: f, toks: toks, attrLines: map[int]bool{}}
	file := p.parseFile()
	file.Warnings = p.warns
	attachDocs(file, docs, toks[0].Pos.Line, p.attrLines)
	if len(p.errs) > 0 {
		return file, p.errs
	}
	return file, nil
}

// Sets the Doc of each declaration and member in [file] that starts on
// the line after a doc comment in [docs], or after attributes on the
// [attrLines] that follow it, and the file's own Doc from a comment
// before [firstLine], the line of the first token, that no declaration
// takes.
func attachDocs(file *ast.File, docs []lexer.Doc, firstLine int, attrLines map[int]bool) {
	if len(docs) == 0 {
		return
	}
	byLine := map[int]string{}
	for _, d := range docs {
		byLine[d.EndLine+1] = d.Text
	}
	take := func(n ast.Node, doc *string) {
		line := n.Pos().Line
		if dep := ast.DeprecationOf(n); dep != nil {
			line = dep.Pos().Line
		}
		for _, ok := byLine[line]; !ok && attrLines[line-1]; _, ok = byLine[line] {
			line--
		}
		if text, ok := byLine[line]; ok {
			*doc = text
			delete(byLine, line)
		}
	}
	funcs := func(fns []*ast.FuncDecl) {
		for _, f := range fns {
			if f.Accessor != ast.Observer {
				take(f, &f.Doc)
			}
		}
	}
	consts := func(ks []*ast.ConstDecl) {
		for _, k := range ks {
			take(k, &k.Doc)
		}
	}
	for _, d := range file.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			take(d, &d.Doc)
		case *ast.StructDecl:
			take(d, &d.Doc)
			for _, f := range d.Fields {
				take(f, &f.Doc)
			}
			funcs(d.Methods)
			consts(d.Consts)
		case *ast.EnumDecl:
			take(d, &d.Doc)
			for _, c := range d.Cases {
				take(c, &c.Doc)
			}
			funcs(d.Methods)
			consts(d.Consts)
		case *ast.InterfaceDecl:
			take(d, &d.Doc)
			funcs(d.Methods)
		case *ast.ExtensionDecl:
			take(d, &d.Doc)
			funcs(d.Methods)
			consts(d.Consts)
		case *ast.ConstDecl:
			take(d, &d.Doc)
		case *ast.TypeAliasDecl:
			take(d, &d.Doc)
		case *ast.ExternTypeDecl:
			take(d, &d.Doc)
		}
	}
	if first := docs[0]; first.EndLine < firstLine {
		if _, ok := byLine[first.EndLine+1]; ok {
			file.Doc = first.Text
		}
	}
}

// --- Token helpers ---

func (p *parser) tok() lexer.Token { return p.toks[p.p] }

func (p *parser) peek(n int) lexer.Token {
	if p.p+n < len(p.toks) {
		return p.toks[p.p+n]
	}
	return p.toks[len(p.toks)-1]
}

func (p *parser) at(k lexer.Kind) bool { return p.toks[p.p].Kind == k }

func (p *parser) next() lexer.Token {
	t := p.toks[p.p]
	p.lastEnd = t.End
	if t.Kind != lexer.EOF {
		p.p++
	}
	return t
}

// Consumes a token of kind [k] or reports what was found instead.
func (p *parser) expect(k lexer.Kind) lexer.Token {
	if !p.at(k) {
		p.fail(p.tok(), "", "expected %s, found %s", k, describe(p.tok()))
	}
	return p.next()
}

// Skips line breaks where the grammar allows them, such as after an
// opening bracket, a `,` or an operator; elsewhere a line break inside
// brackets still ends the expression.
func (p *parser) skipNewlines() {
	for p.tok().IsAutoSemi() {
		p.next()
	}
}

func (p *parser) span(start diag.Pos) ast.Span { return ast.Span{Start: start, End: p.lastEnd} }

// Returns a readable description of a token for error messages.
func describe(t lexer.Token) string {
	switch t.Kind {
	case lexer.EOF:
		return "end of file"
	case lexer.Semi:
		if t.IsAutoSemi() {
			return "end of line"
		}
		return "';'"
	case lexer.Ident:
		return "'" + t.Text + "'"
	case lexer.Int, lexer.Float:
		return "number " + t.Text
	case lexer.String, lexer.StringHead, lexer.StringMid, lexer.StringTail:
		return "a string"
	}
	return t.Kind.String()
}

// --- Errors ---

// Records an error at token [t].
func (p *parser) errorAt(t lexer.Token, hint, format string, args ...any) {
	if n := len(p.errs); n > 0 && p.errs[n-1].Pos.Offset == t.Pos.Offset {
		return
	}
	p.errs = append(p.errs, diag.Diagnostic{
		Pos:     t.Pos,
		Len:     max(1, utf8.RuneCountInString(t.Text)),
		Message: fmt.Sprintf(format, args...),
		Hint:    hint,
	})
	if len(p.errs) >= maxErrors {
		panic(tooMany{})
	}
}

// Records an error of [length] characters at [pos].
func (p *parser) errorAtPos(pos diag.Pos, length int, hint, format string, args ...any) {
	p.errorAt(lexer.Token{Pos: pos, Text: strings.Repeat(" ", max(length, 1))}, hint, format, args...)
}

// Enters one level of nesting and returns the function that leaves it.
// Past [maxDepth] it reports the error once and stops parsing.
func (p *parser) enter() func() {
	p.depth++
	if p.depth > maxDepth {
		p.errorAt(p.tok(), "move inner parts into separate variables or functions", "nested too deeply")
		panic(tooMany{})
	}
	return func() { p.depth-- }
}

// Records an error at token [t] and abandons the current statement.
func (p *parser) fail(t lexer.Token, hint, format string, args ...any) {
	p.errorAt(t, hint, format, args...)
	panic(bailout{})
}

// Runs [f], recovering from a [bailout] by calling [sync].
func (p *parser) guard(f func(), sync func()) {
	start := p.p
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(bailout); !ok {
				panic(r)
			}
			p.guarded = start
			sync()
		}
	}()
	f()
}

// Skips to the end of the current statement, stepping over nested blocks,
// including those the statement opened before the error.
func (p *parser) syncStmt() {
	depth := 0
	for _, t := range p.toks[min(p.guarded, p.p):p.p] {
		switch t.Kind {
		case lexer.LBrace:
			depth++
		case lexer.RBrace:
			depth = max(depth-1, 0)
		}
	}
	for {
		switch p.tok().Kind {
		case lexer.EOF:
			return
		case lexer.LBrace:
			depth++
		case lexer.RBrace:
			if depth == 0 {
				return
			}
			depth--
		case lexer.Semi:
			if depth == 0 {
				p.next()
				return
			}
		}
		p.next()
	}
}

// Skips to the next top-level `fn` or `struct`.
func (p *parser) syncDecl() {
	depth := 0
	for !p.at(lexer.EOF) {
		switch p.tok().Kind {
		case lexer.LBrace:
			depth++
		case lexer.RBrace:
			depth--
		case lexer.Fn, lexer.Async, lexer.Struct, lexer.Enum, lexer.Interface, lexer.Extern, lexer.Const, lexer.Typedef, lexer.Pub:
			if depth <= 0 {
				return
			}
		case lexer.Ident:
			if (p.tok().Text == "export" && p.peek(1).Kind == lexer.Fn || p.tok().Text == "extension" || p.tok().Text == "sealed" && p.peek(1).Kind == lexer.Interface) && depth <= 0 {
				return
			}
		}
		p.next()
	}
}

// --- Declarations ---

func (p *parser) parseFile() (file *ast.File) {
	file = &ast.File{Span: ast.Span{Start: p.tok().Pos}}
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(tooMany); !ok {
				panic(r)
			}
		}
		file.End = p.lastEnd
	}()
	for p.at(lexer.Semi) || p.at(lexer.Import) || p.atExport() {
		switch {
		case p.at(lexer.Semi):
			p.next()
		case p.at(lexer.Import):
			p.guard(func() { file.Imports = append(file.Imports, p.importDecl()) }, p.syncDecl)
		default:
			p.guard(func() { file.Exports = append(file.Exports, p.reexportDecl()) }, p.syncDecl)
		}
	}
	for !p.at(lexer.EOF) {
		if p.at(lexer.Semi) {
			p.next()
			continue
		}
		p.guard(func() {
			if d := p.decl(); d != nil {
				file.Decls = append(file.Decls, d)
			}
		}, p.syncDecl)
	}
	return file
}

// Parses `test "name" { ... }`, optionally with `throws` before the body.
// Its `@expectFatal` and `@debugOnly` attributes are parsed by
// [parser.decl].
func (p *parser) testDecl() *ast.TestDecl {
	start := p.next().Pos
	t := p.next()
	if t.Value == "" {
		p.fail(t, `e.g. test "adds two numbers" { ... }`, "a test needs a name")
	}
	nameSpan := ast.Span{Start: t.Pos, End: t.End}
	fn := &ast.FuncDecl{Name: &ast.Ident{Span: nameSpan}, Test: t.Value}
	fn.Throws = p.throws()
	if p.at(lexer.Arrow) {
		p.fail(p.tok(), "a test returns nothing; check values with expect", "a test can't return a value")
	}
	fn.Body = p.block()
	d := &ast.TestDecl{Name: t.Value, NameSpan: nameSpan, Fn: fn}
	d.Span = p.span(start)
	fn.Span = d.Span
	return d
}

// Parses `import "path"` or `import "path" as name`, optionally
// followed by `show` or `hide` and a list of names.
func (p *parser) importDecl() *ast.Import {
	start := p.next().Pos
	t := p.tok()
	if t.Kind != lexer.String {
		p.fail(t, `e.g. import "vex:math" or import "models"`, "expected the path of a module in quotes, found %s", describe(t))
	}
	p.next()
	im := &ast.Import{Path: t.Value, PathSpan: ast.Span{Start: t.Pos, End: t.End}}
	if im.Path == "" {
		p.fail(t, `e.g. import "vex:math" or import "models"`, "empty import path")
	}
	if p.at(lexer.As) {
		p.next()
		im.As = p.ident("a name for the module after 'as'")
	}
	p.nameList(im, "an import")
	im.Span = p.span(start)
	p.endStmt()
	return im
}

// Reports whether the next tokens start `export "path"`; `export` is a
// keyword only there.
func (p *parser) atExport() bool {
	return p.at(lexer.Ident) && p.tok().Text == "export" && p.peek(1).Kind == lexer.String
}

// Parses `export "path"`, optionally followed by `show` or `hide` and a
// list of names.
func (p *parser) reexportDecl() *ast.Import {
	start := p.next().Pos
	t := p.next()
	ex := &ast.Import{Path: t.Value, PathSpan: ast.Span{Start: t.Pos, End: t.End}}
	if ex.Path == "" {
		p.fail(t, `e.g. export "src/core"`, "empty export path")
	}
	if p.at(lexer.As) {
		p.fail(p.tok(), "an export adds the names to this module, so it has no name of its own", "an export can't be renamed")
	}
	p.nameList(ex, "an export")
	ex.Span = p.span(start)
	p.endStmt()
	return ex
}

// Parses an optional `show` or `hide` list of names after the path of
// an import or export, [what].
func (p *parser) nameList(im *ast.Import, what string) {
	kw := p.tok()
	if kw.Kind != lexer.Ident || kw.Text != "show" && kw.Text != "hide" {
		return
	}
	p.next()
	var names []*ast.Ident
	for {
		names = append(names, p.ident("a name to "+kw.Text))
		if !p.at(lexer.Comma) {
			break
		}
		p.next()
	}
	if kw.Text == "show" {
		im.Show = names
	} else {
		im.Hide = names
	}
	if next := p.tok(); next.Kind == lexer.Ident && (next.Text == "show" || next.Text == "hide") {
		p.fail(next, "use either show or hide", "%s takes one list of names", what)
	}
}

func (p *parser) decl() ast.Decl {
	if p.at(lexer.At) {
		a := p.attributes()
		at := p.tok()
		d := p.decl()
		if a.dep != nil && !deprecate(d, a.dep) && d != nil {
			p.errorAt(at, "put it before a function, type, constant or member", "@deprecated can't be used here")
		}
		if a.nonExhaustive != nil {
			if e, ok := d.(*ast.EnumDecl); ok {
				e.NonExhaustive = true
			} else if d != nil {
				p.errorAt(*a.nonExhaustive, "put it before an enum: @nonExhaustive pub enum Name { ... }", "@nonExhaustive can't be used here")
			}
		}
		if a.fatal != nil {
			if t, ok := d.(*ast.TestDecl); ok {
				t.Fn.ExpectFatal = a.fatal
			} else if d != nil {
				p.errorAt(at, `put it before a test: @expectFatal("message") test "name" { ... }`, "@expectFatal can't be used here")
			}
		}
		if a.debugOnly != nil {
			if t, ok := d.(*ast.TestDecl); ok {
				t.Fn.DebugOnly = true
			} else if d != nil {
				p.errorAt(*a.debugOnly, debugOnlyHint, "@debugOnly can't be used here")
			}
		}
		if a.threadStack != nil {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Extern {
				fn.ThreadStack = true
			} else if d != nil {
				p.errorAt(*a.threadStack, "put it before an extern fn", "@threadStack can't be used here")
			}
		}
		if a.valueStruct != nil {
			if s, ok := d.(*ast.StructDecl); ok {
				s.ValueStruct = true
			} else if d != nil {
				p.errorAt(*a.valueStruct, valueStructHint, "@valueStruct can't be used here")
			}
		}
		return d
	}
	t := p.tok()
	if t.Kind == lexer.Pub {
		internal := t.Text == "internal"
		p.next()
		if p.at(lexer.Pub) {
			p.fail(p.tok(), "one pub is enough", "unexpected 'pub'")
		}
		switch d := p.decl().(type) {
		case *ast.FuncDecl:
			d.Pub, d.Internal = true, internal
			return d
		case *ast.StructDecl:
			d.Pub, d.Internal = true, internal
			if d.Extension {
				for _, f := range d.Fields {
					f.Pub, f.Internal = true, internal
				}
			}
			return d
		case *ast.EnumDecl:
			d.Pub, d.Internal = true, internal
			return d
		case *ast.InterfaceDecl:
			d.Pub, d.Internal = true, internal
			return d
		case *ast.ExternTypeDecl:
			d.Pub, d.Internal = true, internal
			return d
		case *ast.ConstDecl:
			d.Pub, d.Internal = true, internal
			return d
		case *ast.TypeAliasDecl:
			d.Pub, d.Internal = true, internal
			return d
		case *ast.ExtensionDecl:
			d.Pub, d.Internal = true, internal
			for _, m := range d.Methods {
				m.Pub, m.Internal = true, internal
			}
			for _, k := range d.Consts {
				k.Pub, k.Internal = true, internal
			}
			return d
		}
		return nil
	}
	if p.atExport() {
		p.fail(t, "move it above the first declaration", "exports go at the top of the file")
	}
	switch t.Kind {
	case lexer.Import:
		p.fail(t, "move it above the first declaration", "imports go at the top of the file")
	case lexer.Fn, lexer.Async:
		return p.funcDecl(false)
	case lexer.Extern:
		if p.peek(1).Kind == lexer.Ident && p.peek(1).Text == "type" {
			return p.externType()
		}
		switch next := p.peek(1); {
		case next.Kind == lexer.Struct, next.Kind == lexer.Ident && next.Text == "union" && p.peek(2).Kind == lexer.Ident:
			return p.externStruct()
		case next.Kind == lexer.Enum:
			return p.externEnum()
		case next.Kind == lexer.Const:
			return p.externConst()
		}
		return p.externDecl()
	case lexer.Ident:
		if t.Text == "export" && (p.peek(1).Kind == lexer.Fn || p.peek(1).Kind == lexer.Async) {
			return p.exportDecl()
		}
		if t.Text == "extension" && p.peek(1).Kind == lexer.Ident && p.peek(1).Text == "type" && p.peek(2).Kind == lexer.Ident {
			return p.extensionType()
		}
		if t.Text == "extension" {
			return p.extensionDecl()
		}
		if t.Text == "sealed" {
			switch p.peek(1).Kind {
			case lexer.Interface:
				p.next()
				d := p.interfaceDecl()
				d.Sealed = true
				d.Start = t.Pos
				return d
			case lexer.Struct, lexer.Enum:
				p.fail(p.peek(1), "seal an interface and list it after ':' in each struct", "only interfaces can be sealed")
			}
		}
		if t.Text == "test" && p.peek(1).Kind == lexer.String {
			return p.testDecl()
		}
		if t.Text == "class" && p.peek(1).Kind == lexer.Ident {
			p.fail(t, fmt.Sprintf("write struct %s { ... }: structs hold fields and methods, and interfaces share behaviour", p.peek(1).Text), "Vex has no classes")
		}
	case lexer.Const:
		return p.constDecl()
	case lexer.Typedef:
		return p.typeAlias()
	case lexer.Struct:
		return p.structDecl()
	case lexer.Enum:
		return p.enumDecl()
	case lexer.Interface:
		return p.interfaceDecl()
	case lexer.Static:
		p.fail(t, "use static fn inside a struct", "'static' is only allowed inside a struct")
	case lexer.Let, lexer.Var:
		return p.constDecl()
	}
	p.fail(t, "code goes inside a function, e.g. fn main() { ... }", "expected 'fn', 'struct', 'enum' or 'interface', found %s", describe(t))
	return nil
}

// Parses a name that may come from another module: `Shape` or
// `shapes.Shape`.
func (p *parser) qualName(what string) *ast.NamedType {
	id := p.ident(what)
	nt := &ast.NamedType{Name: id.Name}
	if p.at(lexer.Dot) {
		p.next()
		nt.Module, nt.Name = id.Name, p.ident(what).Name
	}
	nt.Span = p.span(id.Start)
	return nt
}

// Parses an interface name with any type arguments: `Store<int>`.
func (p *parser) ifaceRef(what string) *ast.NamedType {
	nt := p.qualName(what)
	if p.at(lexer.Lt) {
		nt.Args = p.typeArgs()
		nt.Span = p.span(nt.Start)
	}
	return nt
}

// Parses the interfaces after `:` in a declaration's header, if any.
func (p *parser) ifaceList() []*ast.NamedType {
	if !p.at(lexer.Colon) {
		return nil
	}
	p.next()
	list := []*ast.NamedType{p.ifaceRef("an interface name")}
	for p.at(lexer.Comma) {
		p.next()
		list = append(list, p.ifaceRef("an interface name"))
	}
	return list
}

// Parses an identifier, naming [what] in the error if it is missing.
func (p *parser) ident(what string) *ast.Ident {
	t := p.tok()
	if t.Kind != lexer.Ident {
		hint := ""
		if t.Kind.IsKeyword() {
			hint = t.Text + " is a keyword; choose another name"
		}
		p.fail(t, hint, "expected %s, found %s", what, describe(t))
	}
	p.next()
	return &ast.Ident{Span: ast.Span{Start: t.Pos, End: t.End}, Name: t.Text}
}

func (p *parser) funcDecl(static bool) *ast.FuncDecl {
	start := p.tok().Pos
	async := false
	if p.at(lexer.Async) {
		p.next()
		async = true
		if !p.at(lexer.Fn) {
			p.fail(p.tok(), "write async fn name(...)", "expected 'fn' after 'async', found %s", describe(p.tok()))
		}
	}
	p.expect(lexer.Fn)
	if t := p.tok(); t.Text == "yield" {
		// A call of it would read as a yield statement.
		p.fail(t, "yield is a keyword; choose another name", "expected a function name, found 'yield'")
	}
	fn := &ast.FuncDecl{Name: p.ident("a function name"), Static: static, Async: async}
	fn.TypeParams = p.typeParams()
	if !p.at(lexer.LParen) {
		p.fail(p.tok(), "", "expected '(' to start the parameters of %s, found %s", fn.Name.Name, describe(p.tok()))
	}
	open := p.next()
	p.list(open, lexer.RParen, func() {
		if fn.Variadic {
			p.fail(p.tok(), "move '...' to the end", "'...' must be the last parameter")
		}
		if t := p.tok(); t.Kind == lexer.Ellipsis {
			p.next()
			if !p.inExtern {
				p.errorAt(t, "take a list instead, e.g. values: [int]", "only extern functions can take '...'")
				return
			}
			fn.Variadic = true
			return
		}
		fn.Params = append(fn.Params, p.param())
	})
	fn.Throws = p.throws()
	if p.at(lexer.Arrow) {
		p.next()
		fn.Result = p.typeExpr()
	}
	if p.at(lexer.Throws) {
		p.fail(p.tok(), fmt.Sprintf("write fn %s(...) throws -> ...", fn.Name.Name), "throws comes before ->")
	}
	switch {
	case p.at(lexer.FatArrow):
		p.next()
		fn.ExprBody = p.expr()
	case p.at(lexer.LBrace):
		fn.Body = p.block()
	case p.at(lexer.Colon):
		p.fail(p.tok(), "write the return type as -> int", "expected '->' before the return type, found ':'")
	case p.inInterface && (p.at(lexer.Semi) || p.at(lexer.RBrace)):
	case p.inExtern && (p.at(lexer.Semi) || p.at(lexer.As) || p.at(lexer.EOF)):
	default:
		p.fail(p.tok(), "", "expected '{' or '=>' to start the body of %s, found %s", fn.Name.Name, describe(p.tok()))
	}
	fn.Span = p.span(start)
	return fn
}

// Parses `extern fn name(params) -> T`, optionally followed by
// `as "c_name"`.
func (p *parser) externDecl() *ast.FuncDecl {
	start := p.next().Pos
	if !p.at(lexer.Fn) {
		p.fail(p.tok(), "write extern fn name(...)", "expected 'fn' after 'extern', found %s", describe(p.tok()))
	}
	p.inExtern = true
	fn := func() *ast.FuncDecl {
		defer func() { p.inExtern = false }()
		return p.funcDecl(false)
	}()
	fn.Extern = true
	if len(fn.TypeParams) > 0 {
		p.errorAt(lexer.Token{Pos: fn.TypeParams[0].Start, Text: fn.TypeParams[0].Name.Name}, "C has no generics; declare one extern fn per type", "extern functions can't be generic")
		fn.TypeParams = nil
	}
	if fn.Throws != nil {
		p.errorAt(lexer.Token{Pos: fn.Throws.Start, Text: "throws"}, "C functions report failure through their result; check it in a Vex wrapper that throws", "extern functions can't throw")
		fn.Throws = nil
	}
	if fn.Body != nil || fn.ExprBody != nil {
		p.errorAt(lexer.Token{Pos: fn.Name.Start, Text: fn.Name.Name}, "remove the body; the function is written in C", "extern functions have no body")
	}
	fn.CName = p.cName()
	fn.Span = p.span(start)
	return fn
}

// Parses `extern type Name`, optionally followed by `as "c_name"` and
// `release "c_function"`.
func (p *parser) externType() *ast.ExternTypeDecl {
	start := p.next().Pos
	p.next()
	d := &ast.ExternTypeDecl{Name: p.ident("a type name")}
	if p.at(lexer.Lt) {
		p.fail(p.tok(), "declare one extern type per C type", "extern types can't be generic")
	}
	if p.at(lexer.LBrace) {
		p.fail(p.tok(), "C structs are reached through extern fn calls on the handle", "extern types have no body")
	}
	d.CName = p.cName()
	if t := p.tok(); t.Kind == lexer.Ident && t.Text == "release" {
		p.next()
		d.Release = p.cString(`e.g. release "sqlite3_close"`, "the name of the C release function")
	}
	d.Span = p.span(start)
	return d
}

// Parses `extern struct Name { fields }`, a struct laid out as in C, or
// `extern union Name { fields }`, whose fields share their storage.
func (p *parser) externStruct() *ast.StructDecl {
	start := p.next().Pos
	kind := "struct"
	var s *ast.StructDecl
	if p.at(lexer.Struct) {
		s = p.structDecl()
	} else {
		kind = "union"
		s = p.structRest(p.next().Pos, "a union name")
		s.Union = true
	}
	s.Extern = true
	s.Span = p.span(start)
	if len(s.TypeParams) > 0 {
		p.errorAt(lexer.Token{Pos: s.TypeParams[0].Start, Text: s.TypeParams[0].Name.Name}, fmt.Sprintf("C has no generics; declare one extern %s per type", kind), "extern %ss can't be generic", kind)
		s.TypeParams = nil
	}
	if s.Union && s.Init != nil {
		p.errorAt(lexer.Token{Pos: s.Init.Start, Text: "init"}, "set a field after creating the union", "extern unions have no init block")
	}
	if p.at(lexer.As) {
		p.fail(p.tok(), "remove it: only the order and types of the fields must match C", "extern %ss have no C name", kind)
	}
	return s
}

// Parses `extern enum Name: int32 { cases }`, whose cases are C int
// constants.
func (p *parser) externEnum() *ast.EnumDecl {
	start := p.next().Pos
	e := p.enumDecl()
	e.Extern = true
	e.Span = p.span(start)
	if len(e.TypeParams) > 0 {
		p.errorAt(lexer.Token{Pos: e.TypeParams[0].Start, Text: e.TypeParams[0].Name.Name}, "C has no generics; declare one extern enum per type", "extern enums can't be generic")
		e.TypeParams = nil
	}
	return e
}

// Parses `extern const NAME: T`, optionally followed by `as "C_NAME"`: a
// constant whose value C gives when the program is built.
func (p *parser) externConst() *ast.ConstDecl {
	start := p.next().Pos
	p.next()
	k := &ast.ConstDecl{Name: p.ident("a constant name"), Extern: true}
	if !p.at(lexer.Colon) {
		p.fail(p.tok(), fmt.Sprintf("write its type: extern const %s: int", k.Name.Name), "extern constants need a type")
	}
	p.next()
	k.Type = p.typeExpr()
	if p.at(lexer.Assign) {
		p.fail(p.tok(), "remove the value, or declare it with const", "extern constants take their value from C")
	}
	k.CName = p.cName()
	k.Span = p.span(start)
	return k
}

// Parses `export fn name(params) -> T { ... }`, a function C can call.
func (p *parser) exportDecl() *ast.FuncDecl {
	start := p.next().Pos
	if p.at(lexer.Async) {
		p.fail(p.tok(), "export a plain fn that starts the async work", "export functions can't be async")
	}
	fn := p.funcDecl(false)
	fn.Export = true
	if len(fn.TypeParams) > 0 {
		p.errorAt(lexer.Token{Pos: fn.TypeParams[0].Start, Text: fn.TypeParams[0].Name.Name}, "C has no generics; export one fn per type", "export functions can't be generic")
		fn.TypeParams = nil
	}
	if fn.Throws != nil {
		p.errorAt(lexer.Token{Pos: fn.Throws.Start, Text: "throws"}, "catch errors inside and return a status instead", "export functions can't throw")
		fn.Throws = nil
	}
	fn.Span = p.span(start)
	return fn
}

// Parses an optional `as "c_name"`, returning the name or "".
func (p *parser) cName() string {
	if !p.at(lexer.As) {
		return ""
	}
	p.next()
	return p.cString(`e.g. as "c_name"`, "the C name")
}

// Parses a C identifier in quotes, described as [what] when it is missing.
func (p *parser) cString(hint, what string) string {
	t := p.tok()
	if t.Kind != lexer.String {
		p.fail(t, hint, "expected %s in quotes, found %s", what, describe(t))
	}
	p.next()
	if !cIdent.MatchString(t.Value) {
		p.fail(t, "use letters, digits and _, not starting with a digit", "'%s' isn't a valid C name", t.Value)
	}
	return t.Value
}

var cIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (p *parser) param() *ast.Param {
	start, internal := p.tok().Pos, false
	if t := p.tok(); t.Kind == lexer.Pub && t.Text == "internal" {
		p.next()
		internal = true
	}
	name := p.ident("a parameter name")
	if !p.at(lexer.Colon) {
		p.fail(p.tok(), fmt.Sprintf("write it as %s: int", name.Name), "parameter '%s' needs a type", name.Name)
	}
	p.next()
	param := &ast.Param{Internal: internal, Name: name, Type: p.typeExpr()}
	if p.at(lexer.Assign) {
		p.next()
		param.Default = p.expr()
	}
	param.Span = p.span(start)
	return param
}

// Parses `interface Name { fn method() -> T ... }`.
func (p *parser) interfaceDecl() *ast.InterfaceDecl {
	start := p.tok().Pos
	p.expect(lexer.Interface)
	d := &ast.InterfaceDecl{Name: p.ident("an interface name")}
	d.TypeParams = p.typeParams()
	d.Supers = p.ifaceList()
	open := p.expect(lexer.LBrace)
	p.inInterface = true
	defer func() { p.inInterface = false }()
	for {
		for p.at(lexer.Semi) || p.at(lexer.Comma) {
			p.next()
		}
		if p.at(lexer.RBrace) {
			break
		}
		if p.at(lexer.EOF) {
			p.fail(open, "add a matching }", "unclosed interface body")
		}
		p.guard(func() { p.attributed(members{fns: &d.Methods}, func() { p.interfaceMember(d) }) }, p.syncStmt)
	}
	p.next()
	d.Span = p.span(start)
	return d
}

// Parses one requirement inside the body of interface [d].
func (p *parser) interfaceMember(d *ast.InterfaceDecl) {
	switch t := p.tok(); t.Kind {
	case lexer.Fn:
		d.Methods = append(d.Methods, p.funcDecl(false))
	case lexer.Async:
		d.Methods = append(d.Methods, p.funcDecl(false))
	case lexer.Static:
		p.next()
		if !p.at(lexer.Fn) {
			p.fail(p.tok(), "write static fn name(...)", "expected 'fn' after 'static' in an interface, found %s", describe(p.tok()))
		}
		d.Methods = append(d.Methods, p.funcDecl(true))
	case lexer.Pub:
		p.fail(t, "remove pub: interface methods are public whenever the interface is", "interface methods can't be marked pub")
	case lexer.Ident, lexer.Let, lexer.Var:
		if (t.Text == "get" || t.Text == "set") && p.peek(1).Kind == lexer.Ident {
			d.Methods = append(d.Methods, p.accessor())
			return
		}
		if isOperatorDecl(t, p.peek(1)) {
			p.fail(t, "require a method instead, and define the operator in each struct", "interfaces can't declare operators")
		}
		p.fail(t, "require a getter instead, e.g. get name -> string", "interfaces can't have fields")
	default:
		p.fail(t, "", "expected a method, found %s", describe(t))
	}
}

func (p *parser) structDecl() *ast.StructDecl {
	start := p.tok().Pos
	p.expect(lexer.Struct)
	return p.structRest(start, "a struct name")
}

// Parses a struct after its keyword, which starts at [start].
func (p *parser) structRest(start diag.Pos, what string) *ast.StructDecl {
	s := &ast.StructDecl{Name: p.ident(what)}
	s.TypeParams = p.typeParams()
	s.Interfaces = p.ifaceList()
	if !p.at(lexer.LBrace) {
		p.fail(p.tok(), "", "expected '{' to start the body of %s, found %s", s.Name.Name, describe(p.tok()))
	}
	open := p.next()
	for {
		for p.at(lexer.Semi) || p.at(lexer.Comma) {
			p.next()
		}
		if p.at(lexer.RBrace) {
			break
		}
		if p.at(lexer.EOF) {
			p.fail(open, "add a matching }", "unclosed struct body")
		}
		p.guard(func() { p.attributed(members{&s.Methods, &s.Fields, &s.Consts, nil}, func() { p.member(s) }) }, p.syncStmt)
	}
	p.next()
	s.Span = p.span(start)
	return s
}

// Parses `extension type Name(value: T): Equatable { ... }`, whose body
// is optional.
func (p *parser) extensionType() *ast.StructDecl {
	start := p.next().Pos
	p.next()
	s := &ast.StructDecl{Name: p.ident("a name for the extension type"), Extension: true}
	s.TypeParams = p.typeParams()
	example := fmt.Sprintf("e.g. extension type %s(value: int)", s.Name.Name)
	if !p.at(lexer.LParen) {
		p.fail(p.tok(), example, "expected '(' and the value %s wraps, found %s", s.Name.Name, describe(p.tok()))
	}
	open := p.next()
	p.list(open, lexer.RParen, func() {
		if len(s.Fields) == 1 {
			p.fail(p.tok(), "use a struct to hold more than one value", "an extension type wraps exactly one value")
		}
		fstart := p.tok().Pos
		f := &ast.Field{Name: p.ident("a name for the wrapped value"), Let: true}
		if !p.at(lexer.Colon) {
			p.fail(p.tok(), fmt.Sprintf("write its type: %s: int", f.Name.Name), "the wrapped value '%s' needs a type", f.Name.Name)
		}
		p.next()
		f.Type = p.typeExpr()
		f.Span = p.span(fstart)
		if p.at(lexer.Assign) {
			p.fail(p.tok(), "remove the default: the value is given when one is created", "the wrapped value can't have a default")
		}
		s.Fields = append(s.Fields, f)
	})
	if len(s.Fields) == 0 {
		p.fail(open, example, "an extension type wraps exactly one value")
	}
	s.Interfaces = p.ifaceList()
	if !p.at(lexer.LBrace) {
		s.Span = p.span(start)
		p.endStmt()
		return s
	}
	body := p.next()
	for {
		for p.at(lexer.Semi) || p.at(lexer.Comma) {
			p.next()
		}
		if p.at(lexer.RBrace) {
			break
		}
		if p.at(lexer.EOF) {
			p.fail(body, "add a matching }", "unclosed extension type body")
		}
		p.guard(func() {
			i := 0
			if p.at(lexer.Pub) {
				i = 1
			}
			t, next := p.peek(i), p.peek(i+1)
			switch {
			case t.Kind == lexer.Let || t.Kind == lexer.Var || t.Kind == lexer.Ident && (next.Kind == lexer.Colon || next.Kind == lexer.Assign || t.Text == "private" && next.Kind == lexer.LParen):
				name := t.Text
				if t.Kind != lexer.Ident || name == "private" {
					name = "name"
				}
				p.fail(t, fmt.Sprintf("compute it instead: get %s -> T { ... }", name), "an extension type holds only the value in its parentheses")
			case t.Kind == lexer.Ident && t.Text == "init" && next.Kind == lexer.LBrace:
				p.fail(t, "check the value in a static fn that creates it", "extension types have no init block")
			case t.Kind == lexer.Ident && t.Text == "lazy" && next.Kind == lexer.Let:
				p.fail(t, "compute it each time instead: get name -> T { ... }", "an extension type holds only the value in its parentheses, so it can't have lazy fields")
			case t.Kind == lexer.Ident && t.Text == "set" && next.Kind == lexer.Ident:
				p.fail(t, "use a method that returns a new value", "extension types never change, so they can't have setters")
			}
			p.member(s)
		}, p.syncStmt)
	}
	p.next()
	s.Span = p.span(start)
	return s
}

func (p *parser) enumDecl() *ast.EnumDecl {
	start := p.tok().Pos
	p.expect(lexer.Enum)
	e := &ast.EnumDecl{Name: p.ident("an enum name")}
	e.TypeParams = p.typeParams()
	e.Interfaces = p.ifaceList()
	if len(e.Interfaces) > 0 && rawTypeName(e.Interfaces[0]) {
		e.RawType, e.Interfaces = e.Interfaces[0], e.Interfaces[1:]
	}
	for _, i := range e.Interfaces {
		if rawTypeName(i) {
			p.errorAt(lexer.Token{Pos: i.Start, Text: i.Name}, fmt.Sprintf("write the raw type first: enum %s: %s, ...", e.Name.Name, i.Name), "the raw type must come before the interfaces")
		}
	}
	open := p.expect(lexer.LBrace)
	for {
		for p.at(lexer.Semi) || p.at(lexer.Comma) {
			p.next()
		}
		if p.at(lexer.RBrace) {
			break
		}
		if p.at(lexer.EOF) {
			p.fail(open, "add a matching }", "unclosed enum body")
		}
		p.guard(func() { p.attributed(members{&e.Methods, nil, &e.Consts, &e.Cases}, func() { p.enumMember(e) }) }, p.syncStmt)
	}
	p.next()
	e.Span = p.span(start)
	return e
}

// Reports whether [t] names a built-in value type, which after an enum's
// name gives the type of its raw values rather than an interface.
func rawTypeName(t *ast.NamedType) bool {
	if t.Module != "" || len(t.Args) > 0 {
		return false
	}
	switch t.Name {
	case "int", "float", "bool", "string", "int8", "int16", "int32", "int64",
		"uint8", "uint16", "uint32", "uint64", "float32", "float64":
		return true
	}
	return false
}

// Parses one case or method inside an enum body.
func (p *parser) enumMember(e *ast.EnumDecl) {
	pub, internal := false, false
	if p.at(lexer.Pub) {
		internal = p.next().Text == "internal"
		pub = true
	}
	t := p.tok()
	if t.Kind == lexer.Ident && t.Text == "lazy" && p.peek(1).Kind == lexer.Let {
		p.fail(t, "compute it each time instead: get name -> T { ... }", "enums can't have lazy fields: their cases have nowhere to keep the value")
	}
	switch t.Kind {
	case lexer.Fn, lexer.Async:
		m := p.funcDecl(false)
		m.Pub = pub
		m.Internal = internal
		e.Methods = append(e.Methods, m)
		return
	case lexer.Static:
		p.next()
		if p.at(lexer.Const) || p.at(lexer.Let) || p.at(lexer.Var) {
			k := p.constDecl()
			k.Pub = pub
			k.Internal = internal
			e.Consts = append(e.Consts, k)
			return
		}
		if !p.at(lexer.Fn) && !p.at(lexer.Async) {
			p.fail(p.tok(), "", "expected 'fn', 'const', 'let' or 'var' after 'static', found %s", describe(p.tok()))
		}
		m := p.funcDecl(true)
		m.Pub = pub
		m.Internal = internal
		e.Methods = append(e.Methods, m)
		return
	case lexer.Const:
		p.fail(t, "write static const inside an enum", "a const inside an enum must be static")
	case lexer.Ident:
		if t.Text == "set" && p.peek(1).Kind == lexer.Ident {
			p.fail(t, "use a method that returns a new value", "enums can't have setters, since their values never change")
		}
		if isOperatorDecl(t, p.peek(1)) {
			m := p.operatorDecl()
			m.Pub = pub
			m.Internal = internal
			e.Methods = append(e.Methods, m)
			return
		}
		if t.Text == "get" && p.peek(1).Kind == lexer.Ident {
			m := p.accessor()
			m.Pub = pub
			m.Internal = internal
			e.Methods = append(e.Methods, m)
			return
		}
		if pub {
			p.fail(t, "remove pub: cases are public whenever their enum is", "cases can't be marked pub")
		}
	default:
		p.fail(t, "", "expected a case or method, found %s", describe(t))
	}
	c := &ast.EnumCase{Name: p.ident("a case name")}
	if p.at(lexer.Colon) {
		p.fail(p.tok(), fmt.Sprintf("enum cases carry values in parentheses: %s(value: int)", c.Name.Name), "enum cases don't have a type")
	}
	if p.at(lexer.LParen) {
		open := p.next()
		p.list(open, lexer.RParen, func() {
			name := p.ident("a value name")
			if !p.at(lexer.Colon) {
				p.fail(p.tok(), fmt.Sprintf("write it as %s: int", name.Name), "case value '%s' needs a type", name.Name)
			}
			p.next()
			f := &ast.Field{Name: name, Type: p.typeExpr()}
			if p.at(lexer.Assign) {
				p.fail(p.tok(), "", "case values can't have default values")
			}
			f.Span = p.span(name.Start)
			c.Fields = append(c.Fields, f)
		})
	}
	if p.at(lexer.Assign) {
		p.next()
		c.Value = p.expr()
	}
	c.Span = p.span(t.Pos)
	if !p.at(lexer.Semi) && !p.at(lexer.Comma) && !p.at(lexer.RBrace) {
		p.fail(p.tok(), "put each case on its own line", "expected end of case, found %s", describe(p.tok()))
	}
	e.Cases = append(e.Cases, c)
}

// Parses `match subject { pattern => body ... }`.
func (p *parser) matchExpr() ast.Expr {
	start := p.next().Pos
	m := &ast.MatchExpr{}
	saved, savedHead := p.noTrailing, p.elemHead
	p.noTrailing = true
	m.Subject = p.expr()
	p.noTrailing, p.elemHead = false, false
	defer func() { p.noTrailing, p.elemHead = saved, savedHead }()
	if !p.at(lexer.LBrace) {
		hint := ""
		if p.tok().IsAutoSemi() {
			hint = "put { on the same line as match"
		}
		if !p.newlinesThen(lexer.LBrace) {
			p.fail(p.tok(), hint, "expected '{' after the match subject, found %s", describe(p.tok()))
		}
		// Read on as if the { were on the same line.
		p.errorAt(p.tok(), hint, "expected '{' after the match subject, found %s", describe(p.tok()))
		p.skipNewlines()
	}
	open := p.next()
	for {
		for p.at(lexer.Semi) || p.at(lexer.Comma) {
			p.next()
		}
		if p.at(lexer.RBrace) {
			break
		}
		if p.at(lexer.EOF) {
			p.fail(open, "add a matching }", "unclosed match")
		}
		arm := &ast.MatchArm{Pattern: p.pattern()}
		if p.at(lexer.Ident) && p.tok().Text == "when" {
			p.next()
			p.noTrailing = true
			arm.Guard = p.expr()
			p.noTrailing = false
		}
		if !p.at(lexer.FatArrow) {
			p.fail(p.tok(), "write pattern => result", "expected '=>' after the pattern, found %s", describe(p.tok()))
		}
		p.next()
		next := p.peek(1)
		yield := p.at(lexer.Ident) && p.tok().Text == "yield" && !next.IsAutoSemi() && startsYield(next.Kind)
		switch k := p.tok().Kind; {
		case k == lexer.LBrace:
			arm.Block = p.block()
		case k == lexer.Return, k == lexer.Break, k == lexer.Continue, k == lexer.Throw, yield:
			st := p.stmt()
			arm.Block = &ast.Block{Span: ast.Span{Start: st.Pos(), End: st.EndOffset()}, Stmts: []ast.Stmt{st}}
		default:
			st := p.simpleStmt()
			if es, ok := st.(*ast.ExprStmt); ok {
				arm.Expr = es.X
			} else {
				arm.Block = &ast.Block{Span: ast.Span{Start: st.Pos(), End: st.EndOffset()}, Stmts: []ast.Stmt{st}}
			}
		}
		arm.Span = p.span(arm.Pattern.Pos())
		if !p.at(lexer.Semi) && !p.at(lexer.Comma) && !p.at(lexer.RBrace) {
			p.fail(p.tok(), "put each arm on its own line", "expected end of match arm, found %s", describe(p.tok()))
		}
		m.Arms = append(m.Arms, arm)
	}
	p.next()
	m.Span = p.span(start)
	return m
}

// Parses a pattern, with `||` between alternatives.
func (p *parser) pattern() ast.Pattern {
	defer p.enter()()
	first := p.primaryPattern()
	if !p.at(lexer.OrOr) {
		return first
	}
	or := &ast.OrPattern{Alts: []ast.Pattern{first}}
	for p.at(lexer.OrOr) {
		p.next()
		or.Alts = append(or.Alts, p.primaryPattern())
	}
	or.Span = p.span(first.Pos())
	return or
}

// Parses a pattern without alternatives.
func (p *parser) primaryPattern() ast.Pattern {
	t := p.tok()
	switch t.Kind {
	case lexer.Ident:
		p.next()
		if t.Text == "_" {
			return &ast.WildcardPattern{Span: p.span(t.Pos)}
		}
		name := &ast.Ident{Span: ast.Span{Start: t.Pos, End: t.End}, Name: t.Text}
		if p.at(lexer.Dot) && p.peek(1).Kind == lexer.Ident {
			// Reported once; the last name stands in so parsing goes on.
			p.errorAt(t, "write a case without its type, as in red, or compare with when, as in x when x == C.pi", "patterns can't use qualified names such as %s.%s", t.Text, p.peek(1).Text)
			for p.at(lexer.Dot) && p.peek(1).Kind == lexer.Ident {
				p.next()
				last := p.next()
				name = &ast.Ident{Span: ast.Span{Start: last.Pos, End: last.End}, Name: last.Text}
			}
		}
		if p.at(lexer.Colon) {
			p.next()
			return &ast.TypedPattern{Name: name, Type: p.typeExpr(), Span: p.span(t.Pos)}
		}
		if !p.at(lexer.LParen) {
			return &ast.NamePattern{Span: name.Span, Name: name}
		}
		open := p.next()
		cp := &ast.CasePattern{Name: name, Args: []*ast.PatternField{}}
		p.list(open, lexer.RParen, func() { cp.Args = append(cp.Args, p.patternField()) })
		cp.Span = p.span(t.Pos)
		return cp
	case lexer.LParen:
		open := p.next()
		rp := &ast.RecordPattern{}
		comma := false
		p.skipNewlines()
		for !p.at(lexer.RParen) {
			rp.Fields = append(rp.Fields, p.patternField())
			p.skipNewlines()
			if !p.at(lexer.Comma) {
				break
			}
			p.next()
			p.skipNewlines()
			comma = true
		}
		if len(rp.Fields) == 0 {
			p.fail(open, "write the fields, e.g. (a, b)", "a record pattern needs at least one field")
		}
		p.expect(lexer.RParen)
		if len(rp.Fields) == 1 && rp.Fields[0].Name == nil && !comma {
			return rp.Fields[0].Pattern
		}
		rp.Span = p.span(open.Pos)
		return rp
	case lexer.LBracket:
		open := p.next()
		lp := &ast.ListPattern{Elems: []ast.Pattern{}}
		p.list(open, lexer.RBracket, func() {
			if p.at(lexer.Ellipsis) {
				dots := p.next()
				rest := &ast.RestPattern{}
				if p.at(lexer.Ident) {
					rest.Bind = p.ident("a name for the rest of the list")
					if rest.Bind.Name == "_" {
						rest.Bind = nil
					}
				}
				rest.Span = p.span(dots.Pos)
				lp.Elems = append(lp.Elems, rest)
				return
			}
			lp.Elems = append(lp.Elems, p.pattern())
		})
		lp.Span = p.span(open.Pos)
		return lp
	case lexer.Lt, lexer.LtEq, lexer.Gt, lexer.GtEq:
		p.next()
		v := p.literalPattern()
		return &ast.RelationalPattern{Span: p.span(t.Pos), Op: t.Kind, Value: v}
	case lexer.Int, lexer.Float, lexer.String, lexer.True, lexer.False, lexer.Minus:
		v := p.literalPattern()
		if p.at(lexer.DotDot) || p.at(lexer.DotDotEq) {
			inclusive := p.next().Kind == lexer.DotDotEq
			hi := p.literalPattern()
			return &ast.RangePattern{Span: p.span(t.Pos), Lo: v, Hi: hi, Inclusive: inclusive}
		}
		return &ast.LiteralPattern{Span: ast.Span{Start: t.Pos, End: v.EndOffset()}, Value: v}
	case lexer.Dot:
		p.fail(t, "write the case name without the dot", "patterns don't start with '.'")
	}
	p.fail(t, "for example circle(r), (a, b), [first, ...rest], 0, \"yes\" or _", "expected a pattern, found %s", describe(t))
	return nil
}

// Parses a field inside a case, struct or record pattern: `p`, `name: p`
// or `:name`.
func (p *parser) patternField() *ast.PatternField {
	f := &ast.PatternField{}
	switch {
	case p.at(lexer.Colon):
		p.next()
		f.Name = p.ident("a field name after ':'")
		f.Pattern = &ast.NamePattern{Span: f.Name.Span, Name: &ast.Ident{Span: f.Name.Span, Name: f.Name.Name}}
	case p.at(lexer.Ident) && p.peek(1).Kind == lexer.Colon:
		f.Name = p.ident("a field name")
		p.next()
		f.Pattern = p.pattern()
	default:
		f.Pattern = p.pattern()
	}
	return f
}

// Parses the value of a literal pattern.
func (p *parser) literalPattern() ast.Expr {
	t := p.tok()
	switch t.Kind {
	case lexer.Minus:
		p.next()
		if k := p.tok().Kind; k != lexer.Int && k != lexer.Float {
			p.fail(p.tok(), "", "expected a number after '-' in a pattern, found %s", describe(p.tok()))
		}
		x := p.primary()
		return &ast.UnaryExpr{Span: ast.Span{Start: t.Pos, End: x.EndOffset()}, Op: lexer.Minus, X: x}
	case lexer.Int, lexer.Float, lexer.String, lexer.True, lexer.False:
		return p.primary()
	}
	p.fail(t, "patterns compare with literals such as 0, 1.5 or \"yes\"", "expected a literal, found %s", describe(t))
	return nil
}

// Parses one field or method inside a struct body.
func (p *parser) member(s *ast.StructDecl) {
	pub, internal := false, false
	if p.at(lexer.Pub) && p.peek(1).Kind != lexer.LParen {
		internal = p.next().Text == "internal"
		pub = true
	}
	if p.at(lexer.Pub) && p.peek(1).Kind == lexer.LParen {
		p.pubInit(s, pub, internal)
		return
	}
	t := p.tok()
	switch t.Kind {
	case lexer.Fn, lexer.Async:
		m := p.funcDecl(false)
		m.Pub = pub
		m.Internal = internal
		s.Methods = append(s.Methods, m)
		return
	case lexer.Static:
		p.next()
		if p.at(lexer.Const) || p.at(lexer.Let) || p.at(lexer.Var) {
			k := p.constDecl()
			k.Pub = pub
			k.Internal = internal
			s.Consts = append(s.Consts, k)
			return
		}
		if p.tok().Kind == lexer.Ident && p.tok().Text == "operator" {
			p.fail(p.tok(), "remove static: self is the left operand", "operators can't be static")
		}
		if !p.at(lexer.Fn) && !p.at(lexer.Async) {
			p.fail(p.tok(), "", "expected 'fn', 'const', 'let' or 'var' after 'static', found %s", describe(p.tok()))
		}
		m := p.funcDecl(true)
		m.Pub = pub
		m.Internal = internal
		s.Methods = append(s.Methods, m)
		return
	case lexer.Const:
		p.fail(t, "write static const inside a struct", "a const inside a struct must be static")
	case lexer.Pub:
		p.fail(t, "one pub is enough", "unexpected 'pub'")
	case lexer.Var:
		p.fail(t, "fields change unless declared with let: write name: type", "fields don't use 'var'")
	case lexer.Let:
		p.next()
		p.field(s, pub, internal, "", true, t.Pos)
		return
	case lexer.Ident:
		if t.Text == "init" && p.peek(1).Kind == lexer.LBrace {
			p.initBlock(s, pub)
			return
		}
		if t.Text == "lazy" && (p.peek(1).Kind == lexer.Let || p.peek(1).Kind == lexer.Var) {
			m := p.lazyField()
			m.Pub = pub
			m.Internal = internal
			s.Methods = append(s.Methods, m)
			return
		}
		if t.Text == "init" && p.peek(1).Kind == lexer.LParen {
			p.fail(p.peek(1), "write init { ... }: the fields are its parameters, already set when it runs", "init takes no parameters")
		}
		if (t.Text == "private" || t.Text == "internal") && p.peek(1).Kind == lexer.LParen {
			p.privateSet()
			if p.at(lexer.Let) {
				p.fail(p.tok(), fmt.Sprintf("remove %s(set): a let field can't be set at all after creation", t.Text), "a let field can't be %s(set)", t.Text)
			}
			p.field(s, pub, internal, t.Text, false, t.Pos)
			return
		}
		if (t.Text == "get" || t.Text == "set") && p.peek(1).Kind == lexer.Ident {
			m := p.accessor()
			m.Pub = pub
			m.Internal = internal
			s.Methods = append(s.Methods, m)
			return
		}
		if t.Text == "operator" && p.peek(1).Kind != lexer.Colon && p.peek(1).Kind != lexer.Assign {
			m := p.operatorDecl()
			m.Pub = pub
			m.Internal = internal
			s.Methods = append(s.Methods, m)
			return
		}
	default:
		p.fail(t, "", "expected a field or method, found %s", describe(t))
	}
	p.field(s, pub, internal, "", false, t.Pos)
}

// Parses a field that starts with `pub(init)`, after any `pub` or
// `internal`.
func (p *parser) pubInit(s *ast.StructDecl, pub, internal bool) {
	kw := p.next()
	p.next()
	if t := p.tok(); t.Kind != lexer.Ident || t.Text != "init" {
		p.fail(t, "write pub(init) before a private field the constructor takes everywhere", "expected 'init' after 'pub(', found %s", describe(t))
	}
	p.next()
	p.expect(lexer.RParen)
	if pub && !internal {
		p.fail(kw, "remove pub(init)", "a pub field is already a parameter of the constructor everywhere")
	}
	t := p.tok()
	set := t.Kind == lexer.Ident && (t.Text == "private" || t.Text == "internal") && p.peek(1).Kind == lexer.LParen
	if after := p.peek(1).Kind; t.Kind != lexer.Let && !set && (t.Kind != lexer.Ident || after != lexer.Colon && after != lexer.Assign) {
		p.fail(t, "write it as pub(init) name: T", "expected a field after 'pub(init)', found %s", describe(t))
	}
	n := len(s.Fields)
	p.member(s)
	if len(s.Fields) > n {
		f := s.Fields[n]
		f.Pub, f.Internal, f.PubInit = pub, internal, true
		f.Start = kw.Pos
	}
}

// Parses a field: `name: T`, `name: T = value` or `name = value`, after
// any `let`, or `private(set)` or `internal(set)` as [set] names, that
// starts at [start].
func (p *parser) field(s *ast.StructDecl, pub, internal bool, set string, let bool, start diag.Pos) {
	name := p.ident("a field name")
	f := &ast.Field{Pub: pub, Internal: internal, Name: name, Let: let, PrivateSet: set == "private", InternalSet: set == "internal"}
	switch {
	case p.at(lexer.Colon):
		p.next()
		f.Type = p.typeExpr()
		if p.at(lexer.Colon) {
			p.next()
			if !p.at(lexer.Int) {
				p.fail(p.tok(), fmt.Sprintf("write the width in bits, e.g. %s: uint32 : 3", name.Name), "expected the bitfield's width, found %s", describe(p.tok()))
			}
			w := p.next()
			bits, err := strconv.ParseInt(w.Value, 0, 32)
			if err != nil || bits <= 0 {
				p.fail(w, "write a width of at least 1", "'%s' isn't a valid bitfield width", w.Text)
			}
			f.Bits = int(bits)
		}
	case !p.at(lexer.Assign):
		p.fail(p.tok(), fmt.Sprintf("write it as %s: int, or give it a value: %s = 0", name.Name, name.Name), "field '%s' needs a type", name.Name)
	}
	if p.at(lexer.Assign) {
		p.next()
		saved := p.inDefault
		p.inDefault = true
		f.Default = p.expr()
		p.inDefault = saved
	}
	f.Span = p.span(start)
	if p.at(lexer.LBrace) {
		if let {
			p.fail(p.tok(), "remove let to let it change, or remove the didSet block", "a let field never changes, so it can't have didSet")
		}
		s.Methods = append(s.Methods, p.observer(f))
	}
	if !p.at(lexer.Semi) && !p.at(lexer.Comma) && !p.at(lexer.RBrace) {
		p.fail(p.tok(), "put each field on its own line", "expected end of field, found %s", describe(p.tok()))
	}
	s.Fields = append(s.Fields, f)
}

// Parses `private(set)` or `internal(set)`.
func (p *parser) privateSet() {
	kw := p.next()
	p.next()
	if t := p.tok(); t.Kind != lexer.Ident || t.Text != "set" {
		if kw.Text == "internal" {
			p.fail(t, "write internal(set) before a field that only its package changes", "expected 'set' after 'internal(', found %s", describe(t))
		}
		p.fail(t, "write private(set) before a field that only the struct changes", "expected 'set' after 'private(', found %s", describe(t))
	}
	p.next()
	p.expect(lexer.RParen)
}

// Parses `init { ... }`, which runs when the struct is created.
func (p *parser) initBlock(s *ast.StructDecl, pub bool) {
	t := p.next()
	if pub {
		p.fail(t, "remove pub: init runs whenever the struct is created", "init can't be marked pub")
	}
	if s.Init != nil {
		p.fail(t, "join them into one init block", "a struct has only one init block; the first is on line %d", s.Init.Pos().Line)
	}
	fn := &ast.FuncDecl{Name: &ast.Ident{Span: ast.Span{Start: t.Pos, End: t.End}, Name: "init"}}
	fn.Body = p.block()
	fn.Span = p.span(t.Pos)
	s.Init = fn
}

// Parses `lazy let name: T = value`, a getter that computes [value] on
// the first read and keeps it.
func (p *parser) lazyField() *ast.FuncDecl {
	start := p.next().Pos
	if kw := p.next(); kw.Kind == lexer.Var {
		p.fail(kw, "write lazy let: the value is computed once and never assigned", "a lazy field is 'lazy let', not 'lazy var'")
	}
	fn := &ast.FuncDecl{Name: p.ident("a field name"), Accessor: ast.Getter, Lazy: true}
	name := fn.Name.Name
	if !p.at(lexer.Colon) {
		p.fail(p.tok(), fmt.Sprintf("write lazy let %s: T = ...", name), "lazy field '%s' needs a type", name)
	}
	p.next()
	fn.Result = p.typeExpr()
	if !p.at(lexer.Assign) {
		p.fail(p.tok(), fmt.Sprintf("write lazy let %s: T = ..., the value worked out on the first read", name), "lazy field '%s' needs a value", name)
	}
	p.next()
	fn.ExprBody = p.expr()
	fn.Span = p.span(start)
	if p.at(lexer.LBrace) {
		p.fail(p.tok(), "remove the didSet block", "a lazy field never changes, so it can't have didSet")
	}
	if !p.at(lexer.Semi) && !p.at(lexer.Comma) && !p.at(lexer.RBrace) {
		p.fail(p.tok(), "put each field on its own line", "expected end of field, found %s", describe(p.tok()))
	}
	return fn
}

// Parses `get name -> T` or `set name(value: T)` with its body.
func (p *parser) accessor() *ast.FuncDecl {
	start := p.tok().Pos
	kind := p.next().Text
	fn := &ast.FuncDecl{Name: p.ident("a property name"), Accessor: ast.Getter}
	name := fn.Name.Name
	if kind == "get" {
		if p.at(lexer.LParen) {
			p.fail(p.tok(), fmt.Sprintf("write get %s -> T, or make it a method: fn %s(...)", name, name), "getters take no parameters")
		}
		if !p.at(lexer.Arrow) {
			p.fail(p.tok(), fmt.Sprintf("write get %s -> int => ...", name), "getter '%s' needs a result type", name)
		}
		p.next()
		fn.Result = p.typeExpr()
	} else {
		fn.Accessor = ast.Setter
		if !p.at(lexer.LParen) {
			p.fail(p.tok(), fmt.Sprintf("write set %s(value: int) { ... }", name), "expected '(' after 'set %s', found %s", name, describe(p.tok()))
		}
		open := p.next()
		p.list(open, lexer.RParen, func() { fn.Params = append(fn.Params, p.param()) })
		if len(fn.Params) != 1 {
			p.fail(open, fmt.Sprintf("write set %s(value: int) { ... }", name), "setter '%s' takes exactly one parameter, the new value", name)
		}
		if p.at(lexer.Arrow) {
			p.fail(p.tok(), "remove the result type", "setters don't return a value")
		}
	}
	if p.at(lexer.Throws) {
		p.fail(p.tok(), "make it a method that throws: fn ...", "%sters can't throw", kind)
	}
	switch {
	case p.at(lexer.FatArrow):
		p.next()
		fn.ExprBody = p.expr()
	case p.at(lexer.LBrace):
		fn.Body = p.block()
	case p.inInterface && (p.at(lexer.Semi) || p.at(lexer.RBrace)):
	default:
		p.fail(p.tok(), "", "expected '{' or '=>' to start the body of %s, found %s", name, describe(p.tok()))
	}
	fn.Span = p.span(start)
	return fn
}

// Reports whether [t], followed by [next], starts an operator declaration
// rather than a field named `operator`.
func isOperatorDecl(t, next lexer.Token) bool {
	if t.Kind != lexer.Ident || t.Text != "operator" {
		return false
	}
	switch next.Kind {
	case lexer.Plus, lexer.Minus, lexer.Star, lexer.Slash, lexer.Percent, lexer.Eq, lexer.Lt, lexer.LBracket,
		lexer.NotEq, lexer.Gt, lexer.LtEq, lexer.GtEq:
		return true
	}
	return false
}

// Parses `operator +(other: T) -> T { ... }` and the other operators a
// struct can define.
func (p *parser) operatorDecl() *ast.FuncDecl {
	start := p.next().Pos
	t := p.next()
	name := strings.Trim(t.Kind.String(), "'")
	switch t.Kind {
	case lexer.Plus, lexer.Minus, lexer.Star, lexer.Slash, lexer.Percent, lexer.Eq, lexer.Lt:
	case lexer.LBracket:
		p.expect(lexer.RBracket)
		name = "[]"
		if p.at(lexer.Assign) {
			p.next()
			name = "[]="
		}
	case lexer.NotEq:
		p.fail(t, "define == instead: != is its opposite", "'!=' can't be defined")
	case lexer.Gt, lexer.LtEq, lexer.GtEq:
		p.fail(t, fmt.Sprintf("define < instead: %s follows from it", name), "'%s' can't be defined", name)
	default:
		p.fail(t, "operators are + - * / % == < [] and []=", "expected an operator after 'operator', found %s", describe(t))
	}
	fn := &ast.FuncDecl{Name: &ast.Ident{Span: ast.Span{Start: t.Pos, End: p.lastEnd}, Name: name}, Accessor: ast.Operator}
	if p.at(lexer.Lt) {
		p.fail(p.tok(), "", "operators can't take type parameters")
	}
	open := p.expect(lexer.LParen)
	p.list(open, lexer.RParen, func() { fn.Params = append(fn.Params, p.param()) })
	want, example := 1, "operator "+name+"(other: T) -> T"
	switch {
	case name == "-" && len(fn.Params) == 0:
		fn.Name.Name, want = "unary -", 0
	case name == "-":
		example = "operator -(other: T) -> T, or operator -() -> T for -x"
	case name == "==" || name == "<":
		example = "operator " + name + "(other: T) -> bool"
	case name == "[]":
		example = "operator [](index: int) -> T"
	case name == "[]=":
		want, example = 2, "operator []=(index: int, value: T)"
	}
	if len(fn.Params) != want {
		params := "1 parameter"
		if want != 1 {
			params = fmt.Sprintf("%d parameters", want)
		}
		p.fail(open, "write "+example, "operator '%s' takes %s, found %d", name, params, len(fn.Params))
	}
	if p.at(lexer.Throws) {
		p.fail(p.tok(), "make it a method that throws instead", "operators can't throw")
	}
	if p.at(lexer.Arrow) {
		p.next()
		fn.Result = p.typeExpr()
	}
	switch {
	case p.at(lexer.FatArrow):
		p.next()
		fn.ExprBody = p.expr()
	case p.at(lexer.LBrace):
		fn.Body = p.block()
	default:
		p.fail(p.tok(), "", "expected '{' or '=>' to start the body of operator %s, found %s", name, describe(p.tok()))
	}
	fn.Span = p.span(start)
	return fn
}

// Reports whether the `{` at the current token may start a trailing
// block. In a field's default value, a block starting with `didSet`
// belongs to the field.
func (p *parser) trailingAllowed() bool {
	return p.trailingAllowedAt(0)
}

// Reports whether the `{` [k] tokens ahead may start a trailing block.
func (p *parser) trailingAllowedAt(k int) bool {
	return !p.noTrailing && !(p.inDefault && p.observerAt(k))
}

// Reports whether the `{` [k] tokens ahead opens a field's observer
// block: `{ didSet { ... } }`.
func (p *parser) observerAt(k int) bool {
	i := k + 1
	for p.peek(i).Kind == lexer.Semi {
		i++
	}
	t := p.peek(i)
	return t.Kind == lexer.Ident && (t.Text == "didSet" || t.Text == "willSet")
}

// Parses the `{ didSet { ... } }` block after field [f].
func (p *parser) observer(f *ast.Field) *ast.FuncDecl {
	p.next()
	p.skipNewlines()
	t := p.tok()
	if t.Kind != lexer.Ident || t.Text != "didSet" {
		hint := "write { didSet { ... } } after the field"
		if t.Text == "willSet" {
			hint = "use didSet, which has the old value in oldValue"
		}
		p.fail(t, hint, "expected 'didSet' in the block of field '%s', found %s", f.Name.Name, describe(t))
	}
	p.next()
	fn := &ast.FuncDecl{
		Name:     &ast.Ident{Span: f.Name.Span, Name: f.Name.Name},
		Params:   []*ast.Param{{Span: ast.Span{Start: t.Pos, End: t.End}, Name: &ast.Ident{Span: ast.Span{Start: t.Pos, End: t.End}, Name: "oldValue"}, Type: f.Type}},
		Accessor: ast.Observer,
		Body:     p.block(),
	}
	fn.Span = p.span(t.Pos)
	p.skipNewlines()
	if !p.at(lexer.RBrace) {
		p.fail(p.tok(), "a field has one didSet block", "expected '}' after didSet, found %s", describe(p.tok()))
	}
	p.next()
	return fn
}

func (p *parser) typeExpr() ast.TypeExpr {
	defer p.enter()()
	start := p.tok().Pos
	te := p.baseType()
	// After a space, ?? is the operator, as in `v as? Text ?? fallback`.
	for p.at(lexer.Question) || p.at(lexer.QuestionQuestion) && p.tok().Pos.Offset == p.lastEnd {
		q := p.next()
		if q.Kind == lexer.QuestionQuestion {
			inner := p.span(start)
			inner.End--
			te = &ast.OptionalType{Span: inner, Elem: te}
			p.endLineAfter(q)
		}
		te = &ast.OptionalType{Span: p.span(start), Elem: te}
	}
	return te
}

// Ends the statement when the line ends after [q], a `??` that closed a
// type. The lexer doesn't, since a line ending in the operator continues.
func (p *parser) endLineAfter(q lexer.Token) {
	next := p.tok()
	switch next.Kind {
	case lexer.Semi, lexer.Dot, lexer.QuestionQuestion:
		return
	}
	if next.Pos.Line > q.Pos.Line {
		semi := lexer.Token{Kind: lexer.Semi, Text: "\n", Pos: q.Pos, End: q.End}
		p.toks = slices.Insert(p.toks, p.p, semi)
	}
}

func (p *parser) baseType() ast.TypeExpr {
	t := p.tok()
	switch t.Kind {
	case lexer.LParen:
		return p.recordType()
	case lexer.LBracket:
		p.next()
		if p.at(lexer.Int) && p.peek(1).Kind == lexer.Ident && p.peek(1).Text == "of" {
			return p.arrayType(t)
		}
		elem := p.typeExpr()
		if p.at(lexer.Colon) {
			p.next()
			value := p.typeExpr()
			p.expect(lexer.RBracket)
			return &ast.MapType{Span: p.span(t.Pos), Key: elem, Value: value}
		}
		p.expect(lexer.RBracket)
		return &ast.ListType{Span: p.span(t.Pos), Elem: elem}
	case lexer.Ident:
		p.next()
		nt := &ast.NamedType{Name: t.Text}
		if p.at(lexer.Dot) && p.peek(1).Kind == lexer.Ident {
			p.next()
			nt.Module, nt.Name = t.Text, p.next().Text
		}
		if p.at(lexer.Lt) {
			if p.tok().Pos.Offset != p.lastEnd {
				p.errorAt(p.tok(), "write "+nt.Name+"<...> without a space", "type arguments go right after the type's name")
			}
			nt.Args = p.typeArgs()
		}
		nt.Span = p.span(t.Pos)
		return nt
	case lexer.Async, lexer.Fn:
		ft := &ast.FuncType{}
		if t.Kind == lexer.Async {
			p.next()
			ft.Async = true
			if !p.at(lexer.Fn) {
				p.fail(p.tok(), "write async fn(...) -> T", "expected 'fn' after 'async', found %s", describe(p.tok()))
			}
		}
		p.next()
		open := p.expect(lexer.LParen)
		p.list(open, lexer.RParen, func() { ft.Params = append(ft.Params, p.typeExpr()) })
		ft.Throws = p.throws()
		if p.at(lexer.Arrow) {
			p.next()
			ft.Result = p.typeExpr()
		}
		ft.Span = p.span(t.Pos)
		return ft
	}
	p.fail(t, "for example int, string, [int] or fn(int) -> bool", "expected a type, found %s", describe(t))
	return nil
}

// Parses the rest of `[4 of int32]`, after its opening bracket [open].
func (p *parser) arrayType(open lexer.Token) ast.TypeExpr {
	n := p.next()
	p.next()
	size, err := strconv.ParseInt(n.Value, 0, 32)
	if err != nil || size <= 0 {
		p.fail(n, "write a whole number of at least 1, e.g. [4 of int32]", "'%s' isn't a valid array length", n.Text)
	}
	elem := p.typeExpr()
	p.expect(lexer.RBracket)
	return &ast.ArrayType{Span: p.span(open.Pos), Len: int(size), Elem: elem}
}

// Parses comma-separated items up to [end], allowing line breaks and a
// trailing comma. [open] is the opening bracket, used when it is never closed.
func (p *parser) list(open lexer.Token, end lexer.Kind, item func()) {
	saved, savedHead := p.noTrailing, p.elemHead
	p.noTrailing, p.elemHead = false, false
	defer func() { p.noTrailing, p.elemHead = saved, savedHead }()
	p.skipNewlines()
	for !p.at(end) {
		item()
		p.skipNewlines()
		if p.at(lexer.Comma) {
			p.next()
			p.skipNewlines()
			continue
		}
		if (p.at(lexer.RBrace) && end != lexer.RBrace) || p.at(lexer.EOF) {
			p.fail(open, "add a matching "+closing[open.Kind], "unclosed %s", open.Kind)
		}
		if !p.at(end) {
			hint := ""
			if startsExpr(p.tok().Kind) {
				hint = "add a , between items"
			}
			p.fail(p.tok(), hint, "expected ',' or %s, found %s", end, describe(p.tok()))
		}
	}
	p.next()
}

// The closing bracket for each opening bracket.
var closing = map[lexer.Kind]string{lexer.LParen: ")", lexer.LBracket: "]", lexer.LBrace: "}", lexer.Lt: ">"}

// Parses the type parameters of a declaration, if any: `<T, U: Comparable>`.
func (p *parser) typeParams() []*ast.TypeParam {
	if !p.at(lexer.Lt) {
		return nil
	}
	open := p.next()
	params := []*ast.TypeParam{}
	p.list(open, lexer.Gt, func() {
		tp := &ast.TypeParam{Name: p.ident("a type parameter name")}
		if p.at(lexer.Colon) {
			p.next()
			tp.Constraints = append(tp.Constraints, p.ifaceRef("a constraint such as Comparable"))
			for p.at(lexer.Amp) {
				p.next()
				tp.Constraints = append(tp.Constraints, p.ifaceRef("a constraint after '&'"))
			}
		}
		if p.at(lexer.Assign) {
			p.next()
			tp.Default = p.typeExpr()
			p.splitGtEq()
		}
		tp.Span = p.span(tp.Name.Start)
		params = append(params, tp)
	})
	if len(params) == 0 {
		p.fail(open, "remove the <>, or name a type parameter: <T>", "empty type parameter list")
	}
	return params
}

// Parses type arguments: `<int, string>`.
func (p *parser) typeArgs() []ast.TypeExpr {
	open := p.next()
	var args []ast.TypeExpr
	p.list(open, lexer.Gt, func() {
		args = append(args, p.typeExpr())
		p.splitGtEq()
	})
	if len(args) == 0 {
		p.fail(open, "name the types, e.g. <int>", "empty type argument list")
	}
	return args
}

// Reports whether the `<` at the current token starts type arguments
// followed by a call, as in `first<int>(xs)`, rather than a comparison.
// Type arguments touch the name before them and the `(` after them, so
// spaced comparisons like `a < b, c > (d)` are never mistaken for them.
// Reports whether [x] can take type arguments: a name, or a name from a
// module as in `models.Box`.
func qualifiable(x ast.Expr) bool {
	switch x := x.(type) {
	case *ast.Ident:
		return true
	case *ast.MemberExpr:
		_, ok := x.X.(*ast.Ident)
		return ok
	}
	return false
}

// Reports whether [x] can take a trailing block without parentheses: a
// name, as in `Column { ... }`, or a member, as in `xs.map { ... }`.
func blockTaker(x ast.Expr) bool {
	switch x.(type) {
	case *ast.Ident, *ast.MemberExpr:
		return true
	}
	return false
}

// Splits a `>=` that closes type arguments, as in `let b: Box<int>= x`,
// into `>` and `=`.
func (p *parser) splitGtEq() {
	t := p.tok()
	if t.Kind != lexer.GtEq {
		return
	}
	gt := lexer.Token{Kind: lexer.Gt, Text: ">", Pos: t.Pos, End: t.End - 1}
	eqPos := t.Pos
	eqPos.Offset++
	eqPos.Col++
	eq := lexer.Token{Kind: lexer.Assign, Text: "=", Pos: eqPos, End: t.End}
	p.toks = append(p.toks[:p.p], append([]lexer.Token{gt, eq}, p.toks[p.p+1:]...)...)
}

// The most tokens [parser.typeArgsAhead] looks through.
const maxTypeArgsTokens = 256

func (p *parser) typeArgsAhead() bool {
	if p.tok().Pos.Offset != p.lastEnd {
		return false
	}
	depth, braces := 0, 0
	// Real type arguments are far shorter; the limit keeps long runs of
	// comparisons such as `[a<b, c<d, ...]` linear.
	for i := 0; i < maxTypeArgsTokens; i++ {
		t := p.peek(i)
		switch t.Kind {
		// Braces only open a record type's named fields, as in
		// `(int, {string name})`.
		case lexer.LBrace:
			if prev := p.peek(i - 1).Kind; prev != lexer.LParen && prev != lexer.Comma {
				return false
			}
			braces++
		case lexer.RBrace:
			if braces == 0 {
				return false
			}
			braces--
		case lexer.Lt:
			depth++
		case lexer.Gt:
			depth--
			if depth == 0 {
				// A call, `Result<int>.ok`, a value such as `first<int>`, or
				// a trailing block, as in `Keyed<int, string> { ... }`.
				switch next := p.peek(i + 1); next.Kind {
				case lexer.LParen, lexer.Dot:
					return next.Pos.Offset == t.End
				case lexer.LBrace:
					return p.trailingAllowedAt(i + 1)
				case lexer.Semi, lexer.Comma, lexer.RParen, lexer.RBracket, lexer.RBrace, lexer.EOF:
					return true
				}
				return false
			}
		case lexer.Ident, lexer.LBracket, lexer.RBracket, lexer.Colon, lexer.Comma, lexer.Question, lexer.QuestionQuestion,
			lexer.Fn, lexer.Async, lexer.LParen, lexer.RParen, lexer.Arrow, lexer.Throws, lexer.Dot:
		default:
			return false
		}
	}
	return false
}

// --- Statements ---

func (p *parser) block() *ast.Block {
	return p.blockWith(nil)
}

// Parses the trailing block of [call], with the parameters it names.
func (p *parser) trailingBlock(call *ast.CallExpr) {
	call.Trailing = p.blockWith(&call.BlockParams)
}

// Reports whether the `{` at the current token starts a block that names
// parameters: `{ a, b in`.
func (p *parser) blockParamsAhead() bool {
	i := 1
	for {
		if p.peek(i).Kind != lexer.Ident {
			return false
		}
		switch p.peek(i + 1).Kind {
		case lexer.In:
			return true
		case lexer.Comma:
			i += 2
		default:
			return false
		}
	}
}

// Parses a block. When [params] is set, the block may start by naming
// parameters, which are stored there.
func (p *parser) blockWith(params *[]*ast.Ident) *ast.Block {
	saved, savedHead := p.noTrailing, p.elemHead
	p.noTrailing, p.elemHead = false, false
	defer func() { p.noTrailing, p.elemHead = saved, savedHead }()

	named := params != nil && p.at(lexer.LBrace) && p.blockParamsAhead()
	open := p.expect(lexer.LBrace)
	if named {
		for !p.at(lexer.In) {
			*params = append(*params, p.ident("a parameter name"))
			if p.at(lexer.Comma) {
				p.next()
			}
		}
		p.next()
	}
	b := &ast.Block{}
	for {
		for p.at(lexer.Semi) {
			p.next()
		}
		if p.at(lexer.RBrace) {
			break
		}
		if p.at(lexer.EOF) {
			p.fail(open, "add a matching }", "unclosed block")
		}
		p.guard(func() {
			s := p.stmt()
			b.Stmts = append(b.Stmts, s)
			p.endStmt()
		}, p.syncStmt)
	}
	p.next()
	b.Span = p.span(open.Pos)
	return b
}

// Parses a function declared inside another: `fn name(...) { ... }`.
func (p *parser) localFunc() *ast.LocalFuncStmt {
	start := p.tok().Pos
	fn := p.funcDecl(false)
	fn.Span = p.span(start)
	lit := &ast.FuncLit{Span: fn.Span, Async: fn.Async, Params: fn.Params, Result: fn.Result, Throws: fn.Throws, Body: fn.Body, ExprBody: fn.ExprBody}
	return &ast.LocalFuncStmt{Span: fn.Span, Decl: fn, Lit: lit}
}

// Checks that a statement is followed by a line break, `;` or `}`.
func (p *parser) endStmt() {
	switch t := p.tok(); t.Kind {
	case lexer.Semi:
		if t.Text == ";" {
			if next := p.peek(1); next.Pos.Line > t.Pos.Line || next.Kind == lexer.RBrace || next.Kind == lexer.EOF {
				p.warn(t, "remove it", "a ; isn't needed at the end of a line")
			}
		}
	case lexer.RBrace:
	case lexer.Else:
		p.fail(t, "", "'else' must follow the closing } of an if block")
	default:
		p.fail(t, "put each statement on its own line or separate them with ;", "expected end of statement, found %s", describe(t))
	}
}

func (p *parser) stmt() ast.Stmt {
	defer p.enter()()
	t := p.tok()
	switch t.Kind {
	case lexer.Let, lexer.Var:
		return p.letStmt()
	case lexer.If:
		return p.ifStmt()
	case lexer.While:
		p.next()
		w := &ast.WhileStmt{}
		if p.at(lexer.Let) || p.at(lexer.Var) {
			w.Bind, w.Cond = p.binding("while")
		} else {
			w.Cond, w.Case, w.Guard = p.caseHeader("while")
		}
		w.More = p.conds("while")
		p.bodyStart("while")
		w.Body = p.block()
		w.Span = p.span(t.Pos)
		return w
	case lexer.For:
		return p.forStmt()
	case lexer.Guard:
		return p.guardStmt()
	case lexer.Return:
		p.next()
		r := &ast.ReturnStmt{}
		switch p.tok().Kind {
		case lexer.Semi, lexer.RBrace, lexer.Comma, lexer.RParen, lexer.RBracket, lexer.Colon, lexer.StringMid, lexer.StringTail, lexer.FormatSpec:
		default:
			r.Value = p.expr()
		}
		r.Span = p.span(t.Pos)
		return r
	case lexer.Throw:
		p.next()
		if p.at(lexer.Semi) || p.at(lexer.RBrace) {
			p.fail(t, `e.g. throw Error("file not found")`, "throw needs an error to throw")
		}
		value := p.expr()
		return &ast.ThrowStmt{Value: value, Span: p.span(t.Pos)}
	case lexer.Break:
		p.next()
		return &ast.BreakStmt{Label: p.jumpLabel(), Span: p.span(t.Pos)}
	case lexer.Ellipsis:
		return &ast.ExprStmt{X: p.spread()}
	case lexer.Continue:
		p.next()
		return &ast.ContinueStmt{Label: p.jumpLabel(), Span: p.span(t.Pos)}
	case lexer.LBrace:
		return p.block()
	case lexer.Fn:
		if p.peek(1).Kind == lexer.Ident {
			return p.localFunc()
		}
	case lexer.Async:
		if p.peek(1).Kind == lexer.Fn && p.peek(2).Kind == lexer.Ident {
			return p.localFunc()
		}
	case lexer.Struct:
		p.fail(t, "declare it at the top level of the file", "structs can't be declared inside functions")
	case lexer.Enum:
		p.fail(t, "declare it at the top level of the file", "enums can't be declared inside functions")
	case lexer.Typedef:
		p.fail(t, "declare it at the top level of the file", "typedefs can't be declared inside functions")
	case lexer.Else:
		p.fail(t, "", "'else' without a matching 'if'")
	case lexer.Ident:
		next := p.peek(1)
		if next.Kind == lexer.Colon && p.loopAhead(2) {
			p.next()
			p.next()
			label := &ast.Ident{Span: ast.Span{Start: t.Pos, End: t.End}, Name: t.Text}
			loop := p.stmt()
			return &ast.LabeledStmt{Span: p.span(t.Pos), Label: label, Loop: loop}
		}
		if next.Kind == lexer.Colon {
			p.fail(t, fmt.Sprintf("write let %s = ... or var %s = ...", t.Text, t.Text), "missing 'let' or 'var' before '%s'", t.Text)
		}
		onLine := !next.IsAutoSemi() && next.Kind != lexer.Semi && next.Kind != lexer.Assign && next.Kind != lexer.Dot
		switch {
		case t.Text == "yield" && onLine && startsYield(next.Kind):
			p.next()
			value := p.expr()
			return &ast.YieldStmt{Value: value, Span: p.span(t.Pos)}
		case t.Text == "defer" && next.Kind == lexer.LBrace:
			p.next()
			return &ast.DeferStmt{Body: p.block(), Span: p.span(t.Pos)}
		case t.Text == "defer" && onLine:
			p.fail(next, "write defer { cleanup() }", "defer takes a block")
		case t.Text == "repeat" && next.Kind == lexer.LBrace:
			return p.repeatStmt()
		case t.Text == "do" && next.Kind == lexer.LBrace:
			p.fail(t, "write repeat { ... } while cond", "Vex has no do-while loop")
		case t.Text == "switch" && onLine && startsExpr(next.Kind):
			p.fail(t, "write match x { 1 => a  _ => b }", "Vex uses match, not switch")
		}
	}
	return p.simpleStmt()
}

// Parses the loop name after `break` or `continue`, if any.
func (p *parser) jumpLabel() *ast.Ident {
	if t := p.tok(); t.Kind == lexer.Ident {
		p.next()
		return &ast.Ident{Span: ast.Span{Start: t.Pos, End: t.End}, Name: t.Text}
	}
	return nil
}

// Reports whether the token [i] ahead starts a loop: `for`, `while` or
// `repeat {`.
func (p *parser) loopAhead(i int) bool {
	t := p.peek(i)
	return t.Kind == lexer.For || t.Kind == lexer.While || t.Kind == lexer.Ident && t.Text == "repeat" && p.peek(i+1).Kind == lexer.LBrace
}

// Reports whether a `{` comes before the end of the line, from the token
// [i] ahead.
func (p *parser) braceOnLine(i int) bool {
	for ; ; i++ {
		switch t := p.peek(i); {
		case t.Kind == lexer.LBrace:
			return true
		case t.Kind == lexer.EOF || t.IsAutoSemi():
			return false
		}
	}
}

// Parses `repeat { ... } while cond`. Without the `while`, it is a call of
// a function named repeat with a trailing block.
func (p *parser) repeatStmt() ast.Stmt {
	t := p.next()
	body := p.block()
	if p.tok().IsAutoSemi() && p.peek(1).Kind == lexer.While && !p.braceOnLine(2) {
		p.errorAt(p.peek(1), "write } while cond on one line", "while must follow the repeat block on the same line")
		// Read on as if the while were on the same line.
		p.next()
	}
	if !p.at(lexer.While) {
		fn := &ast.Ident{Span: ast.Span{Start: t.Pos, End: t.End}, Name: t.Text}
		call := &ast.CallExpr{Fn: fn, Trailing: body, Span: p.span(t.Pos)}
		return &ast.ExprStmt{X: call, Span: call.Span}
	}
	p.next()
	cond := p.condExpr()
	return &ast.RepeatStmt{Span: p.span(t.Pos), Body: body, Cond: cond}
}

func (p *parser) letStmt() *ast.LetStmt {
	t := p.next()
	s := &ast.LetStmt{Mutable: t.Kind == lexer.Var}
	if p.patternAhead() {
		s.Pattern = p.pattern()
		if !p.at(lexer.Assign) {
			p.fail(p.tok(), fmt.Sprintf("write %s %s = value", t.Text, ast.PatternString(s.Pattern)), "expected '=' after the pattern, found %s", describe(p.tok()))
		}
		p.next()
		s.Value = p.expr()
		s.Span = p.span(t.Pos)
		return s
	}
	s.Name = p.ident("a variable name")
	if p.at(lexer.Colon) {
		p.next()
		s.Type = p.typeExpr()
	}
	if !p.at(lexer.Assign) {
		hint := fmt.Sprintf("write %s %s = ...", t.Text, s.Name.Name)
		if s.Type != nil {
			hint = fmt.Sprintf("give it a starting value, e.g. %s %s: %s = ...", t.Text, s.Name.Name, ast.TypeString(s.Type))
		}
		p.fail(p.tok(), hint, "'%s %s' needs a value", t.Text, s.Name.Name)
	}
	p.next()
	s.Value = p.expr()
	s.Span = p.span(t.Pos)
	return s
}

func (p *parser) ifStmt() *ast.IfStmt {
	start := p.expect(lexer.If).Pos
	s := &ast.IfStmt{}
	if p.at(lexer.Let) || p.at(lexer.Var) {
		s.Bind, s.Cond = p.binding("if")
	} else {
		s.Cond, s.Case, s.Guard = p.caseHeader("if")
	}
	s.More = p.conds("if")
	p.bodyStart("if")
	s.Then = p.block()
	if p.tok().IsAutoSemi() && p.peek(1).Kind == lexer.Else {
		p.errorAt(p.peek(1), "write } else {", "'else' must be on the same line as the closing }")
		p.next()
	}
	if p.at(lexer.Else) {
		p.next()
		switch {
		case p.at(lexer.If):
			s.Else = p.ifStmt()
		case p.at(lexer.LBrace):
			s.Else = p.block()
		default:
			p.fail(p.tok(), "", "expected '{' or 'if' after 'else', found %s", describe(p.tok()))
		}
	}
	s.Span = p.span(start)
	return s
}

// Returns [s] as an `if` used as a value, in which a branch holding only
// another `if` is a value too.
func ifValue(s *ast.IfStmt) *ast.IfExpr {
	nested := func(b *ast.Block) {
		if len(b.Stmts) == 1 {
			if in, ok := b.Stmts[0].(*ast.IfStmt); ok {
				b.Stmts[0] = &ast.ExprStmt{X: ifValue(in)}
			}
		}
	}
	for link := s; link != nil; {
		nested(link.Then)
		switch e := link.Else.(type) {
		case *ast.Block:
			nested(e)
			link = nil
		case *ast.IfStmt:
			link = e
		default:
			link = nil
		}
	}
	return &ast.IfExpr{Span: s.Span, If: s}
}

func (p *parser) forStmt() *ast.ForStmt {
	start := p.expect(lexer.For).Pos
	s := &ast.ForStmt{}
	if p.at(lexer.Await) {
		p.next()
		s.Await = true
	}
	p.loopVars(s)
	if !p.at(lexer.In) {
		p.fail(p.tok(), "write for x in items { ... }", "expected 'in', found %s", describe(p.tok()))
	}
	p.next()

	saved := p.noTrailing
	p.noTrailing = true
	iter := p.expr()
	p.noTrailing = saved
	s.Iter = iter
	p.bodyStart("for")
	s.Body = p.block()
	s.Span = p.span(start)
	return s
}

// Parses the loop variables of `for`: a name, `i, x`, or a pattern such as
// `(a, b)` that takes each element apart.
func (p *parser) loopVars(s *ast.ForStmt) {
	loopVar := func() {
		if p.patternAhead() {
			s.Pattern = p.primaryPattern()
			s.Elem = &ast.Ident{Span: ast.Span{Start: s.Pattern.Pos(), End: s.Pattern.EndOffset()}, Name: "$elem"}
		} else {
			s.Elem = p.ident("a loop variable")
		}
	}
	loopVar()
	if p.at(lexer.Comma) && s.Pattern == nil {
		p.next()
		s.Index = s.Elem
		loopVar()
	}
}

// Parses the condition of an `if` or `while` and checks that the body follows.
// Records a warning at token [t].
func (p *parser) warn(t lexer.Token, hint, format string, args ...any) {
	p.warns = append(p.warns, diag.Diagnostic{
		Pos:     t.Pos,
		Len:     max(1, utf8.RuneCountInString(p.file.Src[t.Pos.Offset:t.End])),
		Message: fmt.Sprintf(format, args...),
		Hint:    hint,
		Warning: true,
	})
}

// Warns when the condition of [keyword], tokens [first] to [last], is
// wrapped in one needless pair of parentheses. A block directly inside
// them, as in `if (xs.any { it > 2 })`, needs them: without, it would
// start the body.
func (p *parser) checkParens(keyword string, first, last int) {
	if last <= first || p.toks[first].Kind != lexer.LParen || p.toks[last].Kind != lexer.RParen {
		return
	}
	depth := 0
	for i := first; i <= last; i++ {
		switch p.toks[i].Kind {
		case lexer.LParen, lexer.LBracket:
			depth++
		case lexer.RParen, lexer.RBracket:
			depth--
			if depth == 0 && i != last {
				return
			}
		case lexer.LBrace:
			if depth == 1 {
				return
			}
		}
	}
	inner := strings.TrimSpace(p.file.Src[p.toks[first].End:p.toks[last].Pos.Offset])
	p.warn(p.toks[first], fmt.Sprintf("write %s %s {", keyword, inner), "the %s condition doesn't need parentheses", keyword)
}

// Parses the optional `throws` or `throws(E)` of a function.
func (p *parser) throws() *ast.Throws {
	if !p.at(lexer.Throws) {
		return nil
	}
	start := p.next().Pos
	th := &ast.Throws{}
	if p.at(lexer.LParen) {
		p.next()
		th.Type = p.typeExpr()
		p.expect(lexer.RParen)
	}
	th.Span = p.span(start)
	return th
}

// Parses `try x`, `try? x` or `try x catch e { ... }`.
func (p *parser) tryExpr() ast.Expr {
	outer := max(p.tryMin, 1)
	start := p.next().Pos
	e := &ast.TryExpr{}
	if p.at(lexer.Question) && p.tok().Pos.Offset == p.lastEnd {
		p.next()
		e.Optional = true
	}
	// It covers the rest of the expression, as far as the operators around
	// the try allow, but not a `??` right after the first operand, so
	// `try? parse(s) ?? 0` gives the default when parsing fails.
	if p.at(lexer.Await) {
		t := p.next()
		x := p.postfix(p.primary())
		e.X = p.binaryRest(&ast.AwaitExpr{Span: ast.Span{Start: t.Pos, End: x.EndOffset()}, X: x}, precedence(lexer.DotDot))
	} else {
		e.X = p.binary(precedence(lexer.DotDot))
	}
	if k, _ := p.operator(); precedence(k) >= outer && precedence(k) < precedence(lexer.QuestionQuestion) {
		e.X = p.binaryRest(e.X, outer)
	}
	if p.at(lexer.Catch) {
		ct := p.next()
		if e.Optional {
			p.fail(ct, "use try ... catch, or try? on its own", "try? gives nil on an error, so it can't have a catch")
		}
		c := &ast.Catch{}
		if p.at(lexer.Ident) {
			c.Name = p.ident("a name for the error")
		}
		if !p.at(lexer.LBrace) {
			p.fail(p.tok(), "e.g. catch e { println(e.message) }", "expected '{' after catch, found %s", describe(p.tok()))
		}
		saved := p.noTrailing
		p.noTrailing = false
		c.Body = p.block()
		p.noTrailing = saved
		c.Span = p.span(ct.Pos)
		e.Catch = c
	}
	e.Span = p.span(start)
	return e
}

// Parses `guard let name = value else { ... }`.
func (p *parser) guardStmt() *ast.GuardStmt {
	start := p.next().Pos
	g := &ast.GuardStmt{}
	if p.at(lexer.Let) || p.at(lexer.Var) {
		g.Bind, g.Value = p.binding("guard")
	} else {
		g.Value = p.condExpr()
		g.Case, g.Guard = p.caseRest()
	}
	g.More = p.conds("guard")
	if !p.at(lexer.Else) {
		p.fail(p.tok(), "add else { return } after the condition", "expected 'else' after the guard condition, found %s", describe(p.tok()))
	}
	p.next()
	if !p.at(lexer.LBrace) {
		p.fail(p.tok(), "", "expected '{' after 'else', found %s", describe(p.tok()))
	}
	g.Else = p.block()
	g.Span = p.span(start)
	return g
}

// Parses the first condition of the header of [keyword], an if or a
// while: a boolean, or `value case pattern` with an optional `when` guard.
func (p *parser) caseHeader(keyword string) (ast.Expr, ast.Pattern, ast.Expr) {
	saved := p.noTrailing
	p.noTrailing = true
	defer func() { p.noTrailing = saved }()
	first := p.p
	cond := p.expr()
	pat, guard := p.caseRest()
	if pat == nil {
		return p.headerRest(keyword, first, cond), nil, nil
	}
	if !p.at(lexer.Comma) {
		p.bodyStart(keyword)
	}
	return cond, pat, guard
}

// Parses ` case pattern when guard` after the value of a condition, if
// it follows; the pattern is nil otherwise.
func (p *parser) caseRest() (ast.Pattern, ast.Expr) {
	if !p.at(lexer.Ident) || p.tok().Text != "case" {
		return nil, nil
	}
	saved := p.noTrailing
	p.noTrailing = true
	defer func() { p.noTrailing = saved }()
	p.next()
	pat := p.pattern()
	var guard ast.Expr
	if p.at(lexer.Ident) && p.tok().Text == "when" {
		p.next()
		guard = p.expr()
	}
	return pat, guard
}

// Parses `let name = value`, or `let name`, short for `let name = name`,
// in the header of [keyword].
func (p *parser) binding(keyword string) (*ast.Ident, ast.Expr) {
	if p.at(lexer.Var) {
		p.errorAt(p.tok(), "write "+keyword+" let; copy it into a var inside the block", "'%s var' isn't supported", keyword)
	}
	p.next()
	name := p.ident("a name after '" + keyword + " let'")
	if !p.at(lexer.Assign) {
		return name, &ast.Ident{Span: name.Span, Name: name.Name}
	}
	p.next()
	return name, p.condExpr()
}

// Parses an expression in a header, where a `{` starts the body.
func (p *parser) condExpr() ast.Expr {
	saved := p.noTrailing
	p.noTrailing = true
	defer func() { p.noTrailing = saved }()
	return p.expr()
}

// Parses the conditions after the first in the header of [keyword], each
// after a comma.
func (p *parser) conds(keyword string) []*ast.Cond {
	var out []*ast.Cond
	for p.at(lexer.Comma) {
		p.next()
		p.skipNewlines()
		start := p.tok().Pos
		c := &ast.Cond{}
		if p.at(lexer.Let) || p.at(lexer.Var) {
			c.Bind, c.Value = p.binding(keyword)
		} else {
			c.Value = p.condExpr()
			c.Case, c.Guard = p.caseRest()
		}
		c.Span = p.span(start)
		out = append(out, c)
	}
	return out
}

// Finishes the header of [keyword] after its condition [cond], which
// started at token [first].
func (p *parser) headerRest(keyword string, first int, cond ast.Expr) ast.Expr {
	p.checkParens(keyword, first, p.p-1)
	if p.at(lexer.Assign) {
		// Report the mistake but read it as `==` so the rest of the
		// statement, including any `else`, still parses.
		p.errorAt(p.next(), "= assigns a value; == compares", "use == to compare in a condition")
		rhs := p.expr()
		cond = &ast.BinaryExpr{Span: ast.Span{Start: cond.Pos(), End: rhs.EndOffset()}, Op: lexer.Eq, X: cond, Y: rhs}
	}
	if !p.at(lexer.Comma) {
		p.bodyStart(keyword)
	}
	return cond
}

// Reports a missing `{` after the header of [keyword].
func (p *parser) bodyStart(keyword string) {
	if p.at(lexer.LBrace) {
		return
	}
	t := p.tok()
	hint := ""
	if t.IsAutoSemi() {
		hint = "put { on the same line as " + keyword
	}
	if !p.newlinesThen(lexer.LBrace) {
		p.fail(t, hint, "expected '{' after the %s condition, found %s", keyword, describe(t))
	}
	// Read on as if the { were on the same line.
	p.errorAt(t, hint, "expected '{' after the %s condition, found %s", keyword, describe(t))
	p.skipNewlines()
}

func (p *parser) simpleStmt() ast.Stmt {
	x := p.expr()
	switch k, n := p.operator(); k {
	case lexer.Assign, lexer.PlusAssign, lexer.MinusAssign, lexer.StarAssign, lexer.SlashAssign, lexer.PercentAssign,
		lexer.AmpPlusAssign, lexer.AmpMinusAssign, lexer.AmpStarAssign,
		lexer.AmpAssign, lexer.PipeAssign, lexer.CaretAssign, lexer.ShlAssign, lexer.ShrAssign:
		for range n {
			p.next()
		}
		switch x.(type) {
		case *ast.Ident, *ast.IndexExpr, *ast.MemberExpr:
		default:
			p.errs = append(p.errs, diag.Diagnostic{
				Pos:     x.Pos(),
				Len:     max(1, utf8.RuneCountInString(p.file.Src[x.Pos().Offset:x.EndOffset()])),
				Message: "can't assign to this expression",
				Hint:    "assign to a variable, list element or field",
			})
		}
		v := p.expr()
		return &ast.AssignStmt{Span: ast.Span{Start: x.Pos(), End: p.lastEnd}, Target: x, Op: k, Value: v}
	}
	return &ast.ExprStmt{Span: ast.Span{Start: x.Pos(), End: p.lastEnd}, X: x}
}

// --- Expressions ---

// Reports whether a token of kind [k] can begin an expression.
func startsExpr(k lexer.Kind) bool {
	switch k {
	case lexer.Ident, lexer.Int, lexer.Float, lexer.String, lexer.StringHead, lexer.True, lexer.False,
		lexer.LParen, lexer.LBracket, lexer.Minus, lexer.Not, lexer.Tilde, lexer.Fn, lexer.Match, lexer.Dot, lexer.Nil, lexer.Try, lexer.Await:
		return true
	}
	return false
}

// Reports whether a token of kind [k] can begin the value of a yield,
// which, as for return, may be an if expression or an async closure.
func startsYield(k lexer.Kind) bool {
	return startsExpr(k) || k == lexer.If || k == lexer.Async
}

// Binding power of binary operators; 0 means the token is not one.
// Higher than the precedence of every binary operator.
const maxPrec = 100

func precedence(k lexer.Kind) int {
	switch k {
	case lexer.OrOr:
		return 1
	case lexer.AndAnd:
		return 2
	case lexer.Eq, lexer.NotEq, lexer.EqEq, lexer.NotEqEq:
		return 3
	case lexer.Lt, lexer.LtEq, lexer.Gt, lexer.GtEq:
		return 4
	case lexer.QuestionQuestion:
		return 5
	case lexer.DotDot, lexer.DotDotEq:
		return 6
	case lexer.Is, lexer.As:
		return 7
	case lexer.Plus, lexer.Minus, lexer.AmpPlus, lexer.AmpMinus, lexer.Pipe, lexer.Caret:
		return 8
	case lexer.Star, lexer.Slash, lexer.Percent, lexer.AmpStar, lexer.Amp:
		return 9
	case lexer.Shl, lexer.Shr:
		return 10
	}
	return 0
}

// Returns the operator at the current token and how many tokens it spans:
// `>>` and `>>=` are written as `>` directly followed by `>` or `>=`.
func (p *parser) operator() (lexer.Kind, int) {
	t := p.tok()
	if t.Kind == lexer.Gt {
		if n := p.peek(1); n.Pos.Offset == t.End {
			switch n.Kind {
			case lexer.Gt:
				return lexer.Shr, 2
			case lexer.GtEq:
				return lexer.ShrAssign, 2
			}
		}
	}
	return t.Kind, 1
}

func (p *parser) expr() ast.Expr { return p.binary(1) }

func (p *parser) binary(min int) ast.Expr {
	defer p.enter()()
	p.tryMin = min
	return p.binaryRest(p.unary(), min)
}

// Parses the operators after the operand [x] that bind at least as
// tightly as [min].
func (p *parser) binaryRest(x ast.Expr, min int) ast.Expr {
	for {
		k, n := p.operator()
		prec := precedence(k)
		if prec == 0 || prec < min {
			return x
		}
		if k == lexer.Minus && p.spacedInHead() && p.peek(1).Pos.Offset == p.tok().End {
			return x
		}
		if k == lexer.Is || k == lexer.As {
			x = p.typeTest(x)
			continue
		}
		if k == lexer.DotDot || k == lexer.DotDotEq {
			x = p.rangeRest(x, prec)
			continue
		}
		for range n {
			p.next()
		}
		p.skipNewlines()
		next := prec + 1
		if k == lexer.QuestionQuestion {
			// a ?? b ?? c groups as a ?? (b ?? c).
			next = prec
		}
		y := p.binary(next)
		if k == lexer.QuestionQuestion {
			x, y = flattenFirst(x, y)
		}
		if next, _ := p.operator(); (prec == 3 || prec == 4) && precedence(next) == prec {
			p.fail(p.tok(), "use a < b && b < c", "comparisons can't be chained")
		}
		x = &ast.BinaryExpr{Span: ast.Span{Start: x.Pos(), End: y.EndOffset()}, Op: k, X: x, Y: y}
	}
}

// Regroups `x ?? nil ?? d` as `(x ?? nil) ?? d`, which gives a default
// to a T??. `nil ?? d` on its own means nothing.
func flattenFirst(x, y ast.Expr) (ast.Expr, ast.Expr) {
	for {
		b, ok := y.(*ast.BinaryExpr)
		if !ok || b.Op != lexer.QuestionQuestion {
			return x, y
		}
		if _, nilX := x.(*ast.NilLit); nilX {
			return x, y
		}
		if _, nilY := b.X.(*ast.NilLit); !nilY {
			return x, y
		}
		x = &ast.BinaryExpr{Span: ast.Span{Start: x.Pos(), End: b.X.EndOffset()}, Op: b.Op, X: x, Y: b.X}
		y = b.Y
	}
}

// Parses the rest of a range after its start [lo], which is nil for `..b`.
// The end may be left out only right before `]`, as in `xs[2..]`.
func (p *parser) rangeRest(lo ast.Expr, prec int) ast.Expr {
	t := p.next()
	r := &ast.RangeExpr{Lo: lo, Inclusive: t.Kind == lexer.DotDotEq}
	start := t.Pos
	if lo != nil {
		start = lo.Pos()
	}
	switch next := p.tok(); {
	case next.Kind == lexer.RBracket:
		if r.Inclusive {
			p.fail(t, "write xs[a..] to go to the end", "a range with ..= needs an end")
		}
	case next.Kind == lexer.RParen || next.Kind == lexer.Comma || next.Kind == lexer.RBrace || next.Kind == lexer.EOF:
		p.fail(t, "write both ends, e.g. 0..10; only xs[a..] leaves the end out", "a range needs an end")
	default:
		r.Hi = p.binary(prec + 1)
	}
	if p.at(lexer.DotDot) || p.at(lexer.DotDotEq) {
		p.fail(p.tok(), "use one range, e.g. a..c", "ranges can't be chained")
	}
	r.Span = ast.Span{Start: start, End: p.lastEnd}
	return r
}

// Parses `is T` or `as? T` after [x].
func (p *parser) typeTest(x ast.Expr) ast.Expr {
	t := p.next()
	e := &ast.TypeTest{X: x, Cast: t.Kind == lexer.As}
	if e.Cast {
		if !p.at(lexer.Question) || p.tok().Pos.Offset != t.End {
			p.fail(t, "write as? T, which gives nil when the value isn't a T", "Vex has only as?, not as")
		}
		p.next()
	}
	e.Type = p.typeExpr()
	e.Span = ast.Span{Start: x.Pos(), End: p.lastEnd}
	return e
}

func (p *parser) unary() ast.Expr {
	defer p.enter()()
	t := p.tok()
	if t.Kind == lexer.Try {
		return p.tryExpr()
	}
	if t.Kind == lexer.DotDot || t.Kind == lexer.DotDotEq {
		p.fail(t, "write both ends, e.g. 0..5; only xs[..b] leaves the start out", "a range needs a start")
	}
	if t.Kind == lexer.Await {
		p.next()
		p.tryMin = maxPrec
		x := p.unary()
		return &ast.AwaitExpr{Span: ast.Span{Start: t.Pos, End: x.EndOffset()}, X: x}
	}
	if next := p.peek(1); (t.Kind == lexer.Minus || t.Kind == lexer.Plus) && next.Kind == t.Kind && next.Pos.Offset == t.End {
		p.fail(t, fmt.Sprintf("write x %s= 1", t.Text), "Vex has no %s%s operator", t.Text, t.Text)
	}
	if t.Kind == lexer.Minus || t.Kind == lexer.Not || t.Kind == lexer.Tilde {
		p.next()
		p.tryMin = maxPrec
		x := p.unary()
		return &ast.UnaryExpr{Span: ast.Span{Start: t.Pos, End: x.EndOffset()}, Op: t.Kind, X: x}
	}
	return p.postfix(p.primary())
}

func (p *parser) postfix(x ast.Expr) ast.Expr {
	for {
		var typeArgs []ast.TypeExpr
		if _, member := x.(*ast.MemberExpr); (qualifiable(x) || member) && p.at(lexer.Lt) && p.typeArgsAhead() {
			typeArgs = p.typeArgs()
		}
		if typeArgs != nil && !p.at(lexer.LParen) && !(p.at(lexer.LBrace) && p.trailingAllowed()) {
			x = &ast.TypeArgsExpr{Span: p.span(x.Pos()), X: x, Args: typeArgs}
			typeArgs = nil
		}
		switch p.tok().Kind {
		case lexer.LParen:
			if p.spacedInHead() {
				return x
			}
			open := p.next()
			call := &ast.CallExpr{Fn: x, TypeArgs: typeArgs}
			p.list(open, lexer.RParen, func() { call.Args = append(call.Args, p.arg()) })
			if p.at(lexer.LBrace) && p.trailingAllowed() {
				p.trailingBlock(call)
			}
			call.Span = p.span(x.Pos())
			x = call
		case lexer.LBracket:
			if p.spacedInHead() {
				return x
			}
			idx := p.index()
			x = &ast.IndexExpr{Span: p.span(x.Pos()), X: x, Index: idx}
		case lexer.LBrace:
			// `Column { ... }` is a call with only a trailing block.
			if !p.trailingAllowed() || (!blockTaker(x) && typeArgs == nil) {
				return x
			}
			call := &ast.CallExpr{Fn: x, TypeArgs: typeArgs}
			p.trailingBlock(call)
			call.Span = p.span(x.Pos())
			x = call
		case lexer.Dot, lexer.QuestionDot:
			if p.spacedInHead() {
				return x
			}
			opt := p.next().Kind == lexer.QuestionDot
			name := p.ident("a member name")
			x = &ast.MemberExpr{Span: p.span(x.Pos()), X: x, Name: name, Optional: opt}
		case lexer.Not:
			if p.spacedInHead() {
				return x
			}
			p.fail(p.tok(), "use x ?? fallback, or open it with if let or guard let", "Vex has no ! to force an optional open")
		case lexer.Plus, lexer.Minus:
			op := p.tok()
			if next := p.peek(1); next.Kind == op.Kind && next.Pos.Offset == op.End {
				p.fail(op, fmt.Sprintf("write x %s= 1", op.Text), "Vex has no %s%s operator", op.Text, op.Text)
			}
			return x
		case lexer.Question:
			if p.spacedInHead() {
				return x
			}
			if next := p.peek(1); next.Kind == lexer.LBracket && next.Pos.Offset == p.tok().End && p.tok().Pos.Offset == p.lastEnd {
				p.next()
				idx := p.index()
				x = &ast.IndexExpr{Span: p.span(x.Pos()), X: x, Index: idx, Optional: true}
				continue
			} else if next.Kind == lexer.LBracket && p.tok().Pos.Offset == p.lastEnd {
				p.fail(p.tok(), "write ?[ without a space, e.g. xs?[0]", "unexpected '?'")
			}
			if next := p.peek(1); startsExpr(next.Kind) && !next.IsAutoSemi() {
				p.fail(p.tok(), "write if cond { a } else { b }", "Vex has no ? : operator")
			}
			p.fail(p.tok(), "use ?. to read a member, or ?? to give a default", "unexpected '?'")
		default:
			return x
		}
	}
}

// Parses `[index]`, an int or a range, from its opening bracket.
func (p *parser) index() ast.Expr {
	p.expect(lexer.LBracket)
	saved, savedHead := p.noTrailing, p.elemHead
	p.noTrailing, p.elemHead = false, false
	p.skipNewlines()
	var idx ast.Expr
	if p.at(lexer.DotDot) || p.at(lexer.DotDotEq) {
		idx = p.rangeRest(nil, precedence(lexer.DotDot))
	} else {
		idx = p.expr()
	}
	p.skipNewlines()
	p.noTrailing, p.elemHead = saved, savedHead
	p.expect(lexer.RBracket)
	return idx
}

func (p *parser) arg() *ast.Arg {
	start := p.tok().Pos
	a := &ast.Arg{}
	if p.at(lexer.Ident) && p.peek(1).Kind == lexer.Colon {
		a.Name = p.ident("an argument name")
		p.next()
	}
	a.Value = p.expr()
	a.Span = p.span(start)
	return a
}

func (p *parser) primary() ast.Expr {
	t := p.tok()
	sp := ast.Span{Start: t.Pos, End: t.End}
	switch t.Kind {
	case lexer.Return, lexer.Throw, lexer.Break, lexer.Continue:
		s := p.stmt()
		return &ast.JumpExpr{Span: p.span(t.Pos), Stmt: s}
	case lexer.Ident:
		p.next()
		return &ast.Ident{Span: sp, Name: t.Text}
	case lexer.Int:
		p.next()
		return &ast.IntLit{Span: sp, Value: t.Value}
	case lexer.Float:
		p.next()
		return &ast.FloatLit{Span: sp, Value: t.Value}
	case lexer.True, lexer.False:
		p.next()
		return &ast.BoolLit{Span: sp, Value: t.Kind == lexer.True}
	case lexer.Nil:
		p.next()
		return &ast.NilLit{Span: sp}
	case lexer.Directive:
		p.next()
		if t.Value != "callerLocation" {
			p.errorAt(t, "the only directive is #callerLocation", "unknown directive '#%s'", t.Value)
		}
		return &ast.CallerLocation{Span: sp}
	case lexer.String:
		p.next()
		return &ast.StringLit{Span: sp, Value: t.Value}
	case lexer.StringHead:
		return p.interpolated()
	case lexer.LParen:
		p.next()
		saved, savedHead := p.noTrailing, p.elemHead
		p.noTrailing, p.elemHead = false, false
		defer func() { p.noTrailing, p.elemHead = saved, savedHead }()
		p.skipNewlines()
		if p.at(lexer.RParen) {
			p.fail(p.tok(), "", "expected an expression inside ( )")
		}
		if p.at(lexer.Ident) && p.peek(1).Kind == lexer.Colon {
			return p.recordLit(t)
		}
		x := p.expr()
		p.skipNewlines()
		if p.at(lexer.Comma) {
			return p.recordLit(t, &ast.Arg{Span: ast.Span{Start: x.Pos(), End: x.EndOffset()}, Value: x})
		}
		p.expect(lexer.RParen)
		return x
	case lexer.Fn:
		return p.funcLit()
	case lexer.Async:
		if p.peek(1).Kind == lexer.Fn {
			start := p.next().Pos
			lit := p.funcLit().(*ast.FuncLit)
			lit.Async = true
			lit.Span = p.span(start)
			return lit
		}
	case lexer.Match:
		return p.matchExpr()
	case lexer.If:
		return ifValue(p.ifStmt())
	case lexer.Dot:
		p.next()
		name := p.ident("a case name after '.'")
		return &ast.ImplicitMember{Span: p.span(t.Pos), Name: name}
	case lexer.LBracket:
		return p.bracketLit()
	}
	if t.Kind == lexer.Ellipsis {
		p.fail(t, "use it inside a list or map literal, e.g. [...xs, 4]", "'...' can only be used in a list or map literal")
	}
	if t.Kind == lexer.Question {
		p.fail(t, "use ?x inside a list or map literal, e.g. [a, ?b], or write if let", "'?' before a value can only be used in a list or map literal")
	}
	p.fail(t, "", "expected an expression, found %s", describe(t))
	return nil
}

// Parses a list literal `[1, 2]`, or a map literal `["a": 1]` or `[:]`.
func (p *parser) bracketLit() ast.Expr {
	open := p.next()
	if p.at(lexer.Colon) && p.peek(1).Kind == lexer.RBracket {
		p.next()
		p.next()
		return &ast.MapLit{Span: p.span(open.Pos)}
	}
	var elems []ast.Stmt
	kind := &litKind{first: true}
	p.list(open, lexer.RBracket, func() { elems = append(elems, p.element(kind)) })
	sp := p.span(open.Pos)
	plain := true
	for _, s := range elems {
		if x, ok := s.(*ast.ExprStmt); !ok || !plainElem(x.X) {
			plain = false
		}
	}
	if !plain {
		body := &ast.Block{Span: sp, Stmts: elems}
		if kind.isMap {
			return &ast.MapLit{Span: sp, Body: body}
		}
		return &ast.ListLit{Span: sp, Body: body}
	}
	if kind.isMap {
		m := &ast.MapLit{Span: sp}
		for _, s := range elems {
			e := s.(*ast.ExprStmt).X.(*ast.MapEntry)
			m.Keys = append(m.Keys, e.Key)
			m.Values = append(m.Values, e.Value)
		}
		return m
	}
	list := &ast.ListLit{Span: sp}
	for _, s := range elems {
		list.Elems = append(list.Elems, s.(*ast.ExprStmt).X)
	}
	return list
}

// Reports whether [x] adds exactly one value or entry: it isn't a spread
// and has no `?x`.
func plainElem(x ast.Expr) bool {
	switch x := x.(type) {
	case *ast.SpreadExpr, *ast.OptionalElem:
		return false
	case *ast.MapEntry:
		return plainElem(x.Key) && plainElem(x.Value)
	}
	return true
}

// Whether a list or map literal is being parsed, decided by its first
// element that isn't `if`, `for` or `...`.
type litKind struct {
	first, isMap bool
}

// Parses one element of a list or map literal as a statement: a value or
// `key: value` entry, `...xs`, or an `if` or `for` that produces elements.
func (p *parser) element(kind *litKind) ast.Stmt {
	start := p.tok().Pos
	switch p.tok().Kind {
	case lexer.Ellipsis:
		return &ast.ExprStmt{X: p.spread()}
	case lexer.If:
		p.next()
		s := &ast.IfStmt{}
		if p.at(lexer.Let) {
			p.next()
			s.Bind = p.ident("a name after 'if let'")
			if !p.at(lexer.Assign) {
				p.fail(p.tok(), fmt.Sprintf("write if let %s = optionalValue %s", s.Bind.Name, s.Bind.Name), "expected '=' after 'if let %s', found %s", s.Bind.Name, describe(p.tok()))
			}
			p.next()
		}
		s.Cond = p.elemHeader(func() ast.Expr { return p.expr() })
		s.Then = p.elemBody(kind)
		if p.newlinesThen(lexer.Else) {
			p.skipNewlines()
		}
		if p.at(lexer.Else) {
			p.next()
			p.skipNewlines()
			if p.at(lexer.If) {
				s.Else = p.element(kind)
			} else {
				s.Else = p.elemBody(kind)
			}
		}
		s.Span = p.span(start)
		return s
	case lexer.For:
		p.next()
		s := &ast.ForStmt{}
		p.loopVars(s)
		if !p.at(lexer.In) {
			hint := "write for x in items x"
			if s.Pattern == nil {
				hint = fmt.Sprintf("write for %s in items %s", s.Elem.Name, s.Elem.Name)
			}
			p.fail(p.tok(), hint, "expected 'in', found %s", describe(p.tok()))
		}
		p.next()
		s.Iter = p.elemHeader(p.expr)
		s.Body = p.elemBody(kind)
		s.Span = p.span(start)
		return s
	}
	x := p.elemValue()
	if kind.first {
		kind.first, kind.isMap = false, p.at(lexer.Colon)
	}
	switch {
	case kind.isMap:
		if !p.at(lexer.Colon) {
			p.fail(p.tok(), "write key: value", "expected ':' after a map key, found %s", describe(p.tok()))
		}
		p.next()
		v := p.elemValue()
		return &ast.ExprStmt{X: &ast.MapEntry{Span: p.span(start), Key: x, Value: v}}
	case p.at(lexer.Colon):
		p.fail(p.tok(), "a list holds values, a map holds key: value pairs", "unexpected ':' in a list")
	}
	return &ast.ExprStmt{X: x}
}

// Parses a value of a list or map literal, or the key or value of a map
// entry: an expression, or `?x` to add it only when x isn't nil.
func (p *parser) elemValue() ast.Expr {
	if !p.at(lexer.Question) {
		return p.expr()
	}
	start := p.next().Pos
	x := p.expr()
	return &ast.OptionalElem{Span: p.span(start), X: x}
}

// Parses the condition of an `if` element or the sequence of a `for`
// element with [parse].
func (p *parser) elemHeader(parse func() ast.Expr) ast.Expr {
	saved, savedHead := p.noTrailing, p.elemHead
	p.noTrailing, p.elemHead = true, true
	x := parse()
	p.noTrailing, p.elemHead = saved, savedHead
	p.skipNewlines()
	if !startsExpr(p.tok().Kind) && !p.at(lexer.If) && !p.at(lexer.For) && !p.at(lexer.Ellipsis) && !p.at(lexer.Question) {
		p.fail(p.tok(), "e.g. [if ok 1 else 2] or [for x in xs x * 2]", "expected an element after the condition or loop, found %s", describe(p.tok()))
	}
	return x
}

// Parses the single element that an `if` or `for` element produces, as a
// block.
func (p *parser) elemBody(kind *litKind) *ast.Block {
	start := p.tok().Pos
	s := p.element(kind)
	return &ast.Block{Span: p.span(start), Stmts: []ast.Stmt{s}}
}

// Reports whether the next tokens are line breaks followed by [k].
func (p *parser) newlinesThen(k lexer.Kind) bool {
	i := 0
	for p.peek(i).IsAutoSemi() {
		i++
	}
	return i > 0 && p.peek(i).Kind == k
}

// Reports whether the current token is preceded by a space inside the
// header of an `if` or `for` element, so it starts the element.
func (p *parser) spacedInHead() bool {
	return p.elemHead && p.tok().Pos.Offset != p.lastEnd
}

// Parses `...xs` or `...?xs`.
func (p *parser) spread() *ast.SpreadExpr {
	t := p.expect(lexer.Ellipsis)
	s := &ast.SpreadExpr{}
	if p.at(lexer.Question) && p.tok().Pos.Offset == t.End {
		p.next()
		s.Optional = true
	}
	s.X = p.expr()
	s.Span = p.span(t.Pos)
	return s
}

// Parses a closure: `fn(x: int) -> int => x * 2` or `fn() { ... }`.
func (p *parser) funcLit() ast.Expr {
	start := p.next().Pos
	lit := &ast.FuncLit{}
	if p.at(lexer.Ident) {
		p.fail(p.tok(), "closures have no name; store one with let name = fn(...) { ... }", "expected '(' after 'fn' in an expression")
	}
	open := p.expect(lexer.LParen)
	p.list(open, lexer.RParen, func() {
		name := p.ident("a parameter name")
		param := &ast.Param{Name: name}
		if p.at(lexer.Colon) {
			p.next()
			param.Type = p.typeExpr()
		}
		if p.at(lexer.Assign) {
			p.fail(p.tok(), "", "closure parameters can't have default values")
		}
		param.Span = p.span(name.Start)
		lit.Params = append(lit.Params, param)
	})
	lit.Throws = p.throws()
	if p.at(lexer.Arrow) {
		p.next()
		lit.Result = p.typeExpr()
	}
	switch {
	case p.at(lexer.FatArrow):
		p.next()
		lit.ExprBody = p.expr()
	case p.at(lexer.LBrace):
		lit.Body = p.block()
	default:
		p.fail(p.tok(), "", "expected '{' or '=>' to start the closure body, found %s", describe(p.tok()))
	}
	lit.Span = p.span(start)
	return lit
}

// Parses `"text {expr} text"` from its head token to its tail token.
func (p *parser) interpolated() ast.Expr {
	head := p.next()
	s := &ast.InterpolatedString{Texts: []string{head.Value}}
	saved, savedHead := p.noTrailing, p.elemHead
	p.noTrailing, p.elemHead = false, false
	defer func() { p.noTrailing, p.elemHead = saved, savedHead }()
	for {
		if k := p.tok().Kind; k == lexer.StringMid || k == lexer.StringTail {
			p.fail(p.tok(), `put a value inside, or write \{ for a literal brace`, "empty {} in string")
		}
		s.Exprs = append(s.Exprs, p.expr())
		t := p.tok()
		if t.Kind == lexer.FormatSpec {
			p.next()
			if spec := p.formatSpec(t); spec != nil {
				for len(s.Specs) < len(s.Exprs)-1 {
					s.Specs = append(s.Specs, nil)
				}
				s.Specs = append(s.Specs, spec)
			}
			t = p.tok()
		}
		switch t.Kind {
		case lexer.StringMid:
			p.next()
			s.Texts = append(s.Texts, t.Value)
			continue
		case lexer.StringTail:
			p.next()
			s.Texts = append(s.Texts, t.Value)
			s.Span = p.span(head.Pos)
			return s
		}
		p.fail(t, "", "expected } to end the interpolation, found %s", describe(t))
	}
}

// Returns the format spec of token [t], or nil after reporting a problem
// in it.
func (p *parser) formatSpec(t lexer.Token) *ast.FormatSpec {
	spec, err := ParseFormatSpec(t.Value)
	if err != nil {
		// The spec's text starts after the colon.
		at := t.Pos.Offset + 1 + err.Offset
		if t.Value == "" {
			at = t.Pos.Offset
		}
		p.errorAtPos(p.file.PosOf(at), err.Len, err.Hint, "%s", err.Message)
		return nil
	}
	spec.Span = ast.Span{Start: p.file.PosOf(t.Pos.Offset + 1), End: t.End}
	return spec
}

// Parses a record type, or a type in parentheses: `(int, string)`,
// `({int x, int y})`, `(int, {string name})`, `(int,)` or `(T)`.
func (p *parser) recordType() ast.TypeExpr {
	open := p.next()
	rt := &ast.RecordType{}
	comma := false
	p.skipNewlines()
	for !p.at(lexer.RParen) {
		if p.at(lexer.LBrace) {
			brace := p.next()
			p.list(brace, lexer.RBrace, func() {
				te := p.typeExpr()
				rt.Named = append(rt.Named, &ast.NamedField{Type: te, Name: p.ident("a field name after its type, as in {int x}")})
			})
			if len(rt.Named) == 0 {
				p.fail(brace, "write the named fields, e.g. ({int x, int y})", "the braces of a record type need at least one field")
			}
			p.skipNewlines()
			break
		}
		rt.Positional = append(rt.Positional, p.typeExpr())
		p.skipNewlines()
		if !p.at(lexer.Comma) {
			break
		}
		p.next()
		p.skipNewlines()
		comma = true
	}
	if len(rt.Positional) == 0 && len(rt.Named) == 0 {
		p.fail(p.tok(), "write the field types, e.g. (int, string)", "a record type needs at least one field")
	}
	p.expect(lexer.RParen)
	if len(rt.Positional) == 1 && len(rt.Named) == 0 && !comma {
		return rt.Positional[0]
	}
	rt.Span = p.span(open.Pos)
	return rt
}

// Parses the rest of a record value after `(`, given the fields already
// read.
func (p *parser) recordLit(open lexer.Token, fields ...*ast.Arg) ast.Expr {
	r := &ast.RecordLit{Fields: fields}
	if len(fields) > 0 {
		p.next()
	}
	for {
		p.skipNewlines()
		if p.at(lexer.RParen) {
			break
		}
		start := p.tok().Pos
		a := &ast.Arg{}
		if p.at(lexer.Ident) && p.peek(1).Kind == lexer.Colon {
			a.Name = p.ident("a field name")
			p.next()
		}
		a.Value = p.expr()
		a.Span = p.span(start)
		r.Fields = append(r.Fields, a)
		p.skipNewlines()
		if !p.at(lexer.Comma) {
			break
		}
		p.next()
	}
	p.expect(lexer.RParen)
	r.Span = p.span(open.Pos)
	return r
}

// Reports whether a pattern that takes a value apart comes next, after
// `let`, `var` or `for`: `(a, b)`, `[x, y]` or `Point(:x, :y)`.
func (p *parser) patternAhead() bool {
	switch p.tok().Kind {
	case lexer.LParen, lexer.LBracket:
		return true
	case lexer.Ident:
		next := p.peek(1)
		return next.Kind == lexer.LParen && next.Pos.Offset == p.tok().End
	}
	return false
}

// Parses `extension Type { ... }` or `extension<T> [T] { ... }`.
func (p *parser) extensionDecl() *ast.ExtensionDecl {
	start := p.next().Pos
	d := &ast.ExtensionDecl{TypeParams: p.typeParams()}
	d.Type = p.typeExpr()
	open := p.expect(lexer.LBrace)
	body := &ast.StructDecl{}
	for {
		for p.at(lexer.Semi) || p.at(lexer.Comma) {
			p.next()
		}
		if p.at(lexer.RBrace) {
			break
		}
		if p.at(lexer.EOF) {
			p.fail(open, "add a matching }", "unclosed extension body")
		}
		p.guard(func() {
			p.attributed(members{&body.Methods, nil, &body.Consts, nil}, func() {
				i := 0
				if p.at(lexer.Pub) {
					i = 1
				}
				for j := 0; j <= i; j++ {
					if p.peek(j).Kind == lexer.Pub && p.peek(j+1).Kind == lexer.LParen {
						p.fail(p.peek(j), "compute it instead: get name -> T { ... }", "extensions can't add fields")
					}
				}
				if name := p.peek(i); name.Kind == lexer.Ident && p.peek(i+1).Kind == lexer.Colon {
					p.fail(name, fmt.Sprintf("compute it instead: get %s -> T { ... }", name.Text), "extensions can't add fields")
				}
				if kw := p.peek(i); kw.Kind == lexer.Ident && kw.Text == "lazy" && p.peek(i+1).Kind == lexer.Let {
					p.fail(kw, "compute it each time instead: get name -> T { ... }", "extensions can't add lazy fields, which need storage")
				}
				p.member(body)
			})
		}, p.syncStmt)
	}
	p.next()
	for _, m := range body.Methods {
		m.Recv = d.Type
	}
	d.Methods, d.Consts = body.Methods, body.Consts
	d.Span = p.span(start)
	return d
}

// Parses `typedef Name<T> = Type`.
func (p *parser) typeAlias() *ast.TypeAliasDecl {
	start := p.next().Pos
	d := &ast.TypeAliasDecl{Name: p.ident("a name for the type")}
	d.TypeParams = p.typeParams()
	if !p.at(lexer.Assign) {
		p.fail(p.tok(), fmt.Sprintf("write typedef %s = the type it names, e.g. typedef %s = [string: int]", d.Name.Name, d.Name.Name), "expected '=' after the type's name, found %s", describe(p.tok()))
	}
	p.next()
	d.Type = p.typeExpr()
	d.Span = p.span(start)
	p.endStmt()
	return d
}

// Parses `const name: type = value`.
// Parses `const`, or `let` and `var` outside functions, which share the
// form `name: Type = value`.
func (p *parser) constDecl() *ast.ConstDecl {
	t := p.next()
	start := t.Pos
	k := &ast.ConstDecl{Lazy: t.Kind != lexer.Const, Mutable: t.Kind == lexer.Var}
	if k.Lazy {
		k.Name = p.ident("a variable name")
	} else {
		k.Name = p.ident("a name for the constant")
	}
	if p.at(lexer.Colon) {
		p.next()
		k.Type = p.typeExpr()
	}
	if !p.at(lexer.Assign) {
		if k.Lazy {
			hint := fmt.Sprintf("write %s %s = ...", t.Text, k.Name.Name)
			if k.Type != nil {
				hint = fmt.Sprintf("give it a starting value, e.g. %s %s: %s = ...", t.Text, k.Name.Name, ast.TypeString(k.Type))
			}
			p.fail(p.tok(), hint, "'%s %s' needs a value", t.Text, k.Name.Name)
		}
		p.fail(p.tok(), fmt.Sprintf("give it a value: const %s = ...", k.Name.Name), "expected '=' after the constant's name, found %s", describe(p.tok()))
	}
	p.next()
	k.Value = p.expr()
	k.Span = p.span(start)
	p.endStmt()
	return k
}

// The lists of a body that its members are parsed into; nil for those it
// doesn't have.
type members struct {
	fns    *[]*ast.FuncDecl
	fields *[]*ast.Field
	consts *[]*ast.ConstDecl
	cases  *[]*ast.EnumCase
}

// Parses the attributes before a member, then the member with [parse],
// and marks the members it adds to [m] as the attributes say.
func (p *parser) attributed(m members, parse func()) {
	if !p.at(lexer.At) {
		parse()
		return
	}
	at := p.tok()
	a := p.attributes()
	if a.fatal != nil {
		p.errorAt(at, `put it before a test: @expectFatal("message") test "name" { ... }`, "@expectFatal can't be used here")
	}
	if a.nonExhaustive != nil {
		p.errorAt(*a.nonExhaustive, "put it before an enum: @nonExhaustive pub enum Name { ... }", "@nonExhaustive can't be used here")
	}
	if a.threadStack != nil {
		p.errorAt(*a.threadStack, "put it before an extern fn", "@threadStack can't be used here")
	}
	if a.valueStruct != nil {
		p.errorAt(*a.valueStruct, valueStructHint, "@valueStruct can't be used here")
	}
	dep := a.dep
	at = p.tok()
	before := []int{lenOf(m.fns), lenOf(m.fields), lenOf(m.consts), lenOf(m.cases)}
	parse()
	if a.debugOnly != nil {
		if m.fields != nil && len(*m.fields) > before[1] {
			for _, f := range (*m.fields)[before[1]:] {
				f.DebugOnly = true
			}
		} else {
			p.errorAt(*a.debugOnly, debugOnlyHint, "@debugOnly can't be used here")
		}
	}
	if dep == nil {
		return
	}
	marked := false
	if m.fns != nil {
		for _, f := range (*m.fns)[before[0]:] {
			f.Deprecated, marked = dep, true
		}
	}
	if m.fields != nil {
		for _, f := range (*m.fields)[before[1]:] {
			f.Deprecated, marked = dep, true
		}
	}
	if m.consts != nil {
		for _, k := range (*m.consts)[before[2]:] {
			k.Deprecated, marked = dep, true
		}
	}
	if m.cases != nil {
		for _, c := range (*m.cases)[before[3]:] {
			c.Deprecated, marked = dep, true
		}
	}
	if !marked {
		p.errorAt(at, "put it before a method, field, case or constant", "@deprecated can't be used here")
	}
}

func lenOf[T any](s *[]T) int {
	if s == nil {
		return 0
	}
	return len(*s)
}

// The attributes written before a declaration or member.
type attrs struct {
	dep   *ast.Deprecation
	fatal *ast.ExpectFatal

	// The name of a `@nonExhaustive` attribute, or nil.
	nonExhaustive *lexer.Token

	// The name of a `@threadStack` attribute, or nil.
	threadStack *lexer.Token

	// The name of a `@debugOnly` attribute, or nil.
	debugOnly *lexer.Token

	// The name of a `@valueStruct` attribute, or nil.
	valueStruct *lexer.Token
}

// The hint for `@debugOnly` written elsewhere than before a test or a
// struct field.
const debugOnlyHint = `put it before a test or a struct field: @debugOnly test "name" { ... } or @debugOnly origin: SourceLocation = #callerLocation`

// The hint for `@valueStruct` written elsewhere than before a struct.
const valueStructHint = "put it before a struct: @valueStruct struct Name { let field: T }"

// Parses the attributes before a declaration, each followed by an
// optional newline. `@deprecated` goes before declarations and members,
// `@expectFatal` before tests, each with an optional message in
// parentheses, `@debugOnly` before tests and struct fields, `@nonExhaustive` before enums,
// `@valueStruct` before structs and `@threadStack` before extern
// functions.
func (p *parser) attributes() attrs {
	var a attrs
	for p.at(lexer.At) {
		start := p.next().Pos
		p.attrLines[start.Line] = true
		name := p.tok()
		if name.Kind == lexer.Ident && name.Pos.Offset != start.Offset+1 {
			p.fail(name, "write @"+name.Text, "an attribute's name follows '@' without a space")
		}
		if name.Kind != lexer.Ident {
			p.fail(name, `e.g. @deprecated("use other() instead")`, "expected an attribute name after '@', found %s", describe(name))
		}
		p.next()
		if name.Text == "threadStack" {
			if a.threadStack != nil {
				p.errorAt(name, "keep one", "@threadStack is written twice")
			}
			a.threadStack = &name
			for p.at(lexer.Semi) {
				p.next()
			}
			continue
		}
		example := `e.g. @deprecated("use other() instead")`
		switch name.Text {
		case "deprecated":
		case "expectFatal":
			example = `e.g. @expectFatal("index out of range")`
		case "nonExhaustive":
			if a.nonExhaustive != nil {
				p.errorAt(name, "keep one", "@nonExhaustive is written twice")
			}
			if p.at(lexer.LParen) && p.tok().Pos.Offset == name.End {
				p.errorAt(p.tok(), "write @nonExhaustive alone", "@nonExhaustive takes no arguments")
			}
			a.nonExhaustive = &name
			for p.at(lexer.Semi) {
				p.next()
			}
			continue
		case "debugOnly":
			if a.debugOnly != nil {
				p.errorAt(name, "keep one", "@debugOnly is written twice")
			}
			if p.at(lexer.LParen) && p.tok().Pos.Offset == name.End {
				p.errorAt(p.tok(), "write @debugOnly alone", "@debugOnly takes no arguments")
			}
			a.debugOnly = &name
			for p.at(lexer.Semi) {
				p.next()
			}
			continue
		case "valueStruct":
			if a.valueStruct != nil {
				p.errorAt(name, "keep one", "@valueStruct is written twice")
			}
			if p.at(lexer.LParen) && p.tok().Pos.Offset == name.End {
				p.errorAt(p.tok(), "write @valueStruct alone", "@valueStruct takes no arguments")
			}
			a.valueStruct = &name
			for p.at(lexer.Semi) {
				p.next()
			}
			continue
		default:
			p.errorAt(name, `the attributes are @deprecated("message"), @expectFatal("message"), @debugOnly, @nonExhaustive, @valueStruct and @threadStack`, "unknown attribute '@%s'", name.Text)
		}
		message := ""
		if p.at(lexer.LParen) && p.tok().Pos.Offset == name.End {
			p.next()
			msg := p.tok()
			if msg.Kind != lexer.String {
				p.fail(msg, example, "expected a message in quotes, found %s", describe(msg))
			}
			p.next()
			message = msg.Value
			p.expect(lexer.RParen)
		}
		span := p.span(start)
		switch name.Text {
		case "deprecated":
			if a.dep != nil {
				p.errorAt(name, "keep one", "@deprecated is written twice")
			}
			a.dep = &ast.Deprecation{Span: span, Message: message}
		case "expectFatal":
			if a.fatal != nil {
				p.errorAt(name, "keep one", "@expectFatal is written twice")
			}
			a.fatal = &ast.ExpectFatal{Span: span, Message: message}
		}
		for p.at(lexer.Semi) {
			p.next()
		}
	}
	return a
}

// Marks declaration [d] deprecated by [dep], and reports whether it can
// be. An extension passes it to all its members.
func deprecate(d ast.Decl, dep *ast.Deprecation) bool {
	switch d := d.(type) {
	case *ast.FuncDecl:
		d.Deprecated = dep
	case *ast.StructDecl:
		d.Deprecated = dep
	case *ast.EnumDecl:
		d.Deprecated = dep
	case *ast.InterfaceDecl:
		d.Deprecated = dep
	case *ast.ExternTypeDecl:
		d.Deprecated = dep
	case *ast.ConstDecl:
		d.Deprecated = dep
	case *ast.TypeAliasDecl:
		d.Deprecated = dep
	case *ast.ExtensionDecl:
		for _, m := range d.Methods {
			m.Deprecated = cmp.Or(m.Deprecated, dep)
		}
		for _, k := range d.Consts {
			k.Deprecated = cmp.Or(k.Deprecated, dep)
		}
	default:
		return false
	}
	return true
}
