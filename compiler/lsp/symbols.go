package lsp

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/types"
)

// The kinds of symbol the protocol names, as numbers.
const (
	skModule        = 2
	skNamespace     = 3
	skMethod        = 6
	skProperty      = 7
	skField         = 8
	skConstructor   = 9
	skEnum          = 10
	skInterface     = 11
	skFunction      = 12
	skVariable      = 13
	skConstant      = 14
	skEnumMember    = 22
	skStruct        = 23
	skEvent         = 24
	skOperator      = 25
	skTypeParameter = 26
)

// A declaration in a document, with the declarations inside it.
type documentSymbol struct {
	Name           string           `json:"name"`
	Detail         string           `json:"detail,omitempty"`
	Kind           int              `json:"kind"`
	Range          Range            `json:"range"`
	SelectionRange Range            `json:"selectionRange"`
	Children       []documentSymbol `json:"children,omitempty"`
}

type documentParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
}

// --- Outline ---

// Returns the declarations of the document as a tree: types with their
// members, functions, constants, variables and tests.
func (s *server) documentSymbols(p documentParams) any {
	out := []documentSymbol{}
	_, f := s.analysisOf(s.docs[p.TextDocument.URI])
	if f == nil || f.tree == nil {
		return out
	}
	b := &outliner{src: f.file.Src}
	for _, d := range f.tree.Decls {
		if sym, ok := b.decl(d); ok {
			out = append(out, sym)
		}
	}
	return out
}

// Builds the outline of one file.
type outliner struct {
	src string
}

// Returns a symbol covering [n] whose name is the text from [start] to
// [end], or false when the name isn't in the source as written.
func (b *outliner) make(name, detail string, kind int, n ast.Node, start, end int) (documentSymbol, bool) {
	from, to := n.Pos().Offset, n.EndOffset()
	if name == "" || from < 0 || to > len(b.src) || to < from {
		return documentSymbol{}, false
	}
	if start < from || end > to || end < start {
		start, end = from, from
	}
	return documentSymbol{
		Name:           name,
		Detail:         detail,
		Kind:           kind,
		Range:          rangeOf(b.src, from, to),
		SelectionRange: rangeOf(b.src, start, end),
	}, true
}

// Returns a symbol covering [n] named by the identifier [id].
func (b *outliner) named(id *ast.Ident, detail string, kind int, n ast.Node) (documentSymbol, bool) {
	if id == nil || !textIs(b.src, id.Pos().Offset, id.Name) {
		return documentSymbol{}, false
	}
	start := id.Pos().Offset
	return b.make(id.Name, detail, kind, n, start, start+len(id.Name))
}

func (b *outliner) decl(d ast.Decl) (documentSymbol, bool) {
	switch d := d.(type) {
	case *ast.FuncDecl:
		if d.Test != "" {
			return b.make(d.Test, "test", skEvent, d, d.Pos().Offset, d.Pos().Offset)
		}
		return b.fn(d, skFunction)
	case *ast.TestDecl:
		return b.make(d.Name, "test", skEvent, d, d.NameSpan.Pos().Offset, d.NameSpan.EndOffset())
	case *ast.StructDecl:
		detail := ""
		switch {
		case d.Extension:
			detail = "extension type"
		case d.Union:
			detail = "extern union"
		case d.Extern:
			detail = "extern struct"
		}
		sym, ok := b.named(d.Name, detail, skStruct, d)
		if !ok {
			return sym, false
		}
		for _, f := range d.Fields {
			detail := b.typeText(f.Type)
			if f.DebugOnly {
				detail = "@debugOnly " + detail
			}
			if c, ok := b.named(f.Name, detail, skField, f); ok {
				sym.Children = append(sym.Children, c)
			}
		}
		if d.Init != nil {
			if c, ok := b.make("init", "", skConstructor, d.Init, d.Init.Pos().Offset, d.Init.Pos().Offset+len("init")); ok {
				sym.Children = append(sym.Children, c)
			}
		}
		sym.Children = append(sym.Children, b.members(d, d.Methods, d.Consts)...)
		b.order(&sym)
		return sym, true
	case *ast.EnumDecl:
		detail := ""
		if d.Extern {
			detail = "extern enum"
		}
		sym, ok := b.named(d.Name, detail, skEnum, d)
		if !ok {
			return sym, false
		}
		for _, c := range d.Cases {
			if cs, ok := b.named(c.Name, "", skEnumMember, c); ok {
				sym.Children = append(sym.Children, cs)
			}
		}
		sym.Children = append(sym.Children, b.members(d, d.Methods, d.Consts)...)
		b.order(&sym)
		return sym, true
	case *ast.InterfaceDecl:
		detail := ""
		if d.Sealed {
			detail = "sealed"
		}
		sym, ok := b.named(d.Name, detail, skInterface, d)
		if !ok {
			return sym, false
		}
		sym.Children = b.members(d, d.Methods, nil)
		b.order(&sym)
		return sym, true
	case *ast.ExtensionDecl:
		name := b.typeText(d.Type)
		start, end := d.Pos().Offset, d.Pos().Offset
		if d.Type != nil {
			start, end = d.Type.Pos().Offset, d.Type.EndOffset()
		}
		sym, ok := b.make(name, "extension", skNamespace, d, start, end)
		if !ok {
			return sym, false
		}
		sym.Children = b.members(d, d.Methods, d.Consts)
		b.order(&sym)
		return sym, true
	case *ast.ConstDecl:
		return b.constant(d)
	case *ast.TypeAliasDecl:
		return b.named(d.Name, b.typeText(d.Type), skTypeParameter, d)
	case *ast.ExternTypeDecl:
		return b.named(d.Name, "extern type", skStruct, d)
	}
	return documentSymbol{}, false
}

// Returns the symbols of the methods and constants written inside the
// type [owner]. The checker also lists a type's extension methods with
// its own; those belong to the extension.
func (b *outliner) members(owner ast.Node, methods []*ast.FuncDecl, consts []*ast.ConstDecl) []documentSymbol {
	inside := func(n ast.Node) bool {
		return n.Pos().Offset >= owner.Pos().Offset && n.EndOffset() <= owner.EndOffset()
	}
	var out []documentSymbol
	for _, m := range methods {
		if !inside(m) {
			continue
		}
		if c, ok := b.fn(m, skMethod); ok {
			out = append(out, c)
		}
	}
	for _, k := range consts {
		if !inside(k) {
			continue
		}
		if c, ok := b.constant(k); ok {
			out = append(out, c)
		}
	}
	return out
}

// Puts the members of [sym] in the order they are written.
func (b *outliner) order(sym *documentSymbol) {
	sort.SliceStable(sym.Children, func(i, j int) bool {
		x, y := sym.Children[i].Range.Start, sym.Children[j].Range.Start
		return x.Line < y.Line || x.Line == y.Line && x.Character < y.Character
	})
}

func (b *outliner) fn(d *ast.FuncDecl, kind int) (documentSymbol, bool) {
	var words []string
	if d.Static {
		words = append(words, "static")
	}
	if d.Extern {
		words = append(words, "extern")
	}
	if d.Export {
		words = append(words, "export")
	}
	if d.Async {
		words = append(words, "async")
	}
	detail := strings.Join(words, " ")
	if d.Name == nil {
		return documentSymbol{}, false
	}
	switch d.Accessor {
	case ast.Observer:
		return documentSymbol{}, false
	case ast.Operator:
		return b.make("operator "+d.Name.Name, detail, skOperator, d, d.Pos().Offset, d.Pos().Offset)
	case ast.Getter:
		return b.named(d.Name, strings.TrimSpace(detail+" get"), skProperty, d)
	case ast.Setter:
		return b.named(d.Name, strings.TrimSpace(detail+" set"), skProperty, d)
	}
	return b.named(d.Name, detail, kind, d)
}

func (b *outliner) constant(d *ast.ConstDecl) (documentSymbol, bool) {
	kind, detail := skConstant, b.typeText(d.Type)
	if d.Lazy {
		kind = skVariable
	}
	if d.Extern {
		detail = strings.TrimSpace("extern " + detail)
	}
	return b.named(d.Name, detail, kind, d)
}

// Returns the source text of the type [t], on one line.
func (b *outliner) typeText(t ast.TypeExpr) string {
	if t == nil {
		return ""
	}
	from, to := t.Pos().Offset, t.EndOffset()
	if from < 0 || to > len(b.src) || to <= from {
		return ""
	}
	return strings.Join(strings.Fields(b.src[from:to]), " ")
}

// --- Symbols of the workspace ---

type workspaceSymbolParams struct {
	Query string `json:"query"`
}

type symbolInformation struct {
	Name          string   `json:"name"`
	Kind          int      `json:"kind"`
	Location      Location `json:"location"`
	ContainerName string   `json:"containerName,omitempty"`
}

// Returns the kind the protocol gives a symbol of kind [k].
func protocolKind(k symKind) int {
	switch k {
	case symFunc:
		return skFunction
	case symMethod:
		return skMethod
	case symStruct, symHandle:
		return skStruct
	case symEnum:
		return skEnum
	case symCase:
		return skEnumMember
	case symField:
		return skField
	case symConst:
		return skConstant
	case symInterface:
		return skInterface
	case symAlias, symTypeParam:
		return skTypeParameter
	case symModule:
		return skModule
	}
	return skVariable
}

// Returns the declarations of every open program whose names contain the
// letters of the query in order, the standard library left out.
func (s *server) workspaceSymbols(p workspaceSymbolParams) any {
	out := []symbolInformation{}
	seen := map[*analysis]bool{}
	for _, d := range s.docs {
		a, _ := s.analysisOf(d)
		if a == nil || a.index == nil || seen[a] {
			continue
		}
		seen[a] = true
		for _, f := range sortedFiles(a) {
			if f.std() {
				continue
			}
			for _, r := range f.refs {
				if !r.decl || r.sym.kind == symVar || r.sym.kind == symParam || r.sym.kind == symTypeParam || r.sym.kind == symModule {
					continue
				}
				if !fuzzy(p.Query, r.sym.name) {
					continue
				}
				loc := s.location(f, r.start, r.end)
				if loc == nil {
					continue
				}
				out = append(out, symbolInformation{Name: r.sym.name, Kind: protocolKind(r.sym.kind), Location: *loc, ContainerName: f.mod.Name})
				if len(out) >= 500 {
					return out
				}
			}
		}
	}
	return out
}

// Reports whether the letters of [query] appear in [name] in order,
// whatever their case.
func fuzzy(query, name string) bool {
	name = strings.ToLower(name)
	for _, q := range strings.ToLower(query) {
		i := strings.IndexRune(name, q)
		if i < 0 {
			return false
		}
		name = name[i+utf8.RuneLen(q):]
	}
	return true
}

// --- Highlights ---

type documentHighlight struct {
	Range Range `json:"range"`
	Kind  int   `json:"kind"`
}

// Returns every place in the document that names the symbol under the
// cursor.
func (s *server) documentHighlights(p positionParams) any {
	out := []documentHighlight{}
	_, f, r := s.refAt(p.TextDocument.URI, p.Position)
	if r == nil {
		return out
	}
	for _, o := range f.refs {
		if o.sym != r.sym {
			continue
		}
		// 2 marks a read and 3 a write, which the declaration counts as.
		kind := 2
		if o.decl {
			kind = 3
		}
		out = append(out, documentHighlight{Range: rangeOf(f.file.Src, o.start, o.end), Kind: kind})
	}
	return out
}

// --- Semantic tokens ---

// The token types and modifiers the server uses, in the order their
// numbers refer to.
var (
	tokenTypes     = []string{"namespace", "type", "struct", "enum", "interface", "typeParameter", "parameter", "variable", "property", "enumMember", "function", "method"}
	tokenModifiers = []string{"declaration", "readonly", "static", "defaultLibrary"}
)

const (
	tokNamespace = iota
	tokType
	tokStruct
	tokEnum
	tokInterface
	tokTypeParameter
	tokParameter
	tokVariable
	tokProperty
	tokEnumMember
	tokFunction
	tokMethod
)

const (
	modDeclaration = 1 << iota
	modReadonly
	modStatic
	modDefaultLibrary
)

// Returns the token type and modifiers of a use of [sym].
func tokenOf(sym *symbol) (int, int) {
	mods := 0
	if sym.file != nil && sym.file.std() {
		mods |= modDefaultLibrary
	}
	switch sym.kind {
	case symParam:
		return tokParameter, mods | modReadonly
	case symFunc:
		return tokFunction, mods
	case symMethod:
		if d, ok := sym.decl.(*ast.FuncDecl); ok {
			if d.Static {
				mods |= modStatic
			}
			if d.Accessor == ast.Getter || d.Accessor == ast.Setter {
				return tokProperty, mods
			}
		}
		return tokMethod, mods
	case symStruct:
		return tokStruct, mods
	case symEnum:
		return tokEnum, mods
	case symCase:
		return tokEnumMember, mods | modReadonly
	case symField:
		if d, ok := sym.decl.(*ast.Field); ok && d.Let {
			mods |= modReadonly
		}
		return tokProperty, mods
	case symConst:
		if d, ok := sym.decl.(*ast.ConstDecl); !ok || !d.Mutable {
			mods |= modReadonly
		}
		return tokVariable, mods
	case symInterface:
		return tokInterface, mods
	case symAlias, symHandle:
		return tokType, mods
	case symTypeParam:
		return tokTypeParameter, mods
	case symModule:
		return tokNamespace, mods
	}
	if v, ok := sym.obj.(*types.Var); ok && !v.Mutable {
		mods |= modReadonly
	}
	return tokVariable, mods
}

// Returns the names of the document with what each one is, as the
// protocol packs them: five numbers a token, each placed relative to the
// one before.
func (s *server) semanticTokens(p documentParams) any {
	data := []int{}
	_, f := s.analysisOf(s.docs[p.TextDocument.URI])
	if f == nil {
		return map[string]any{"data": data}
	}
	src := f.file.Src
	// The place of the offset reached so far, kept while walking forward.
	off, line, col := 0, 0, 0
	advance := func(to int) {
		for off < to && off < len(src) {
			r, size := utf8.DecodeRuneInString(src[off:])
			switch {
			case r == '\n':
				line++
				col = 0
			case r >= 0x10000:
				col += 2
			default:
				col++
			}
			off += size
		}
	}
	prevLine, prevCol, end := 0, 0, 0
	for _, r := range f.refs {
		if r.start < end || r.end <= r.start || r.end > len(src) || r.sym == nil {
			continue
		}
		if strings.ContainsRune(src[r.start:r.end], '\n') {
			continue
		}
		advance(r.start)
		kind, mods := tokenOf(r.sym)
		if r.decl {
			mods |= modDeclaration
		}
		deltaLine, deltaCol := line-prevLine, col
		if deltaLine == 0 {
			deltaCol = col - prevCol
		}
		data = append(data, deltaLine, deltaCol, utf16Len(src[r.start:r.end]), kind, mods)
		prevLine, prevCol, end = line, col, r.end
	}
	return map[string]any{"data": data}
}

// --- Inlay hints ---

type inlayHintParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
	Range        Range                  `json:"range"`
}

type inlayHint struct {
	Position    Position `json:"position"`
	Label       string   `json:"label"`
	Kind        int      `json:"kind"`
	PaddingLeft bool     `json:"paddingLeft,omitempty"`
}

// Returns the types of the variables declared without one in the range,
// to show after their names. A variable whose value says its type, such
// as a number, a string or `User(...)`, gets none.
func (s *server) inlayHints(p inlayHintParams) any {
	out := []inlayHint{}
	a, f := s.analysisOf(s.docs[p.TextDocument.URI])
	if f == nil || f.tree == nil || a.index == nil {
		return out
	}
	src := f.file.Src
	from, to := positionToOffset(src, p.Range.Start), positionToOffset(src, p.Range.End)
	hint := func(id *ast.Ident) {
		if id == nil {
			return
		}
		sym := a.vars[id]
		if sym == nil || sym.start < from || sym.end > to {
			return
		}
		v, ok := sym.obj.(*types.Var)
		if !ok || v.Type == nil {
			return
		}
		text := v.Type.String()
		if text == "" || text == "void" || strings.Contains(text, "invalid") {
			return
		}
		out = append(out, inlayHint{Position: offsetToPosition(src, sym.end), Label: ": " + text, Kind: 1})
	}
	inspect(f.tree, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.LetStmt:
			if n.Name != nil && n.Type == nil && n.Pattern == nil && !obvious(n.Value) {
				hint(n.Name)
			}
		case *ast.ForStmt:
			if n.Pattern == nil {
				hint(n.Elem)
			}
		}
		return true
	})
	sort.SliceStable(out, func(i, j int) bool {
		x, y := out[i].Position, out[j].Position
		return x.Line < y.Line || x.Line == y.Line && x.Character < y.Character
	})
	return out
}

// Reports whether the type of [e] can be read off the expression itself.
func obvious(e ast.Expr) bool {
	switch e := e.(type) {
	case nil, *ast.IntLit, *ast.FloatLit, *ast.BoolLit, *ast.StringLit, *ast.InterpolatedString, *ast.FuncLit:
		return true
	case *ast.CallExpr:
		// A call of a name starting with a capital creates a value of
		// that type.
		if id, ok := e.Fn.(*ast.Ident); ok && id.Name != "" {
			return id.Name[0] >= 'A' && id.Name[0] <= 'Z'
		}
	}
	return false
}
