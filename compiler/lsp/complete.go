package lsp

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/lexer"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Names of the built-in functions and types, offered everywhere.
var (
	builtinFuncs = []string{"print", "println", "eprint", "eprintln", "input", "panic", "assert", "str", "expect", "freeze"}
	builtinTypes = []string{"int", "float", "bool", "string", "Error"}

	// The interfaces the compiler gives a type that lists them.
	builtinInterfaces = []string{"Equatable", "Hashable", "Comparable", "Codable", "Identity"}

	// Words that start declarations without being keywords.
	softKeywords = []string{"extension", "export", "sealed", "test", "defer", "repeat", "yield", "init", "get", "set", "operator", "self"}
)

// Matches the start of an import path up to the cursor.
var importPrefix = regexp.MustCompile(`^\s*import\s+"([^"]*)$`)

// Collects completion items, each label once.
type completions struct {
	items []CompletionItem
	seen  map[string]bool
}

func (c *completions) add(item CompletionItem) {
	if c.seen == nil {
		c.seen = map[string]bool{}
	}
	if item.Label == "" || c.seen[item.Label] {
		return
	}
	c.seen[item.Label] = true
	c.items = append(c.items, item)
}

func (s *server) completion(p positionParams) any {
	d := s.docs[p.TextDocument.URI]
	if d == nil {
		return completionList{Items: []CompletionItem{}}
	}
	text := d.text
	off := positionToOffset(text, p.Position)
	lineStart := strings.LastIndexByte(text[:off], '\n') + 1
	c := &completions{items: []CompletionItem{}}
	if m := importPrefix.FindStringSubmatch(text[lineStart:off]); m != nil {
		s.importCompletions(c, d, text, off, len(m[1]))
		return completionList{Items: c.items}
	}
	wordStart := off
	for wordStart > 0 && isIdentByte(text[wordStart-1]) {
		wordStart--
	}
	if wordStart > 0 && text[wordStart-1] == '.' && (wordStart < 2 || text[wordStart-2] != '.') {
		s.memberCompletions(c, d, text, wordStart-1, off)
		return completionList{Items: c.items}
	}
	s.scopeCompletions(c, d, off)
	return completionList{Items: c.items}
}

// Offers the modules an import can name: the standard library's, and the
// folders next to the file.
func (s *server) importCompletions(c *completions, d *document, text string, off, typed int) {
	r := rangeOf(text, off-typed, off)
	for _, name := range modules.StdModules() {
		if name == modules.CoreName {
			continue
		}
		path := "vex:" + name
		c.add(CompletionItem{Label: path, Kind: kindModule, TextEdit: &TextEdit{Range: r, NewText: path}})
	}
	entries, _ := os.ReadDir(filepath.Dir(d.path))
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			c.add(CompletionItem{Label: e.Name(), Kind: kindModule, TextEdit: &TextEdit{Range: r, NewText: e.Name()}})
		}
	}
}

// Offers the members of the value, type or module before the dot at
// [dot].
func (s *server) memberCompletions(c *completions, d *document, text string, dot, off int) {
	a, f := s.analysisOf(d)
	// A module name, as in `math.`.
	nameStart := dot
	for nameStart > 0 && isIdentByte(text[nameStart-1]) {
		nameStart--
	}
	if f != nil && a.index != nil && nameStart < dot && (nameStart == 0 || text[nameStart-1] != '.') {
		if mod := a.imported(f, text[nameStart:dot]); mod >= 0 {
			moduleCompletions(c, a, mod)
			return
		}
	}
	target := dot
	if dot > 0 && text[dot-1] == '?' {
		target = dot - 1
	}
	candidates := []string{
		"",
		text[:target] + text[off:],
		text[:target] + closers(text[strings.LastIndexByte(text[:target], '\n')+1:target]) + text[lineEnd(text, off):],
	}
	for _, src := range candidates {
		pa, pf := a, f
		if src != "" {
			pa, pf = s.analyzeText(d, src)
		}
		if pf == nil || pa.index == nil {
			continue
		}
		if t, sym := receiverAt(pa, pf, target); t != nil || sym != nil {
			if sym != nil {
				staticCompletions(c, pa, sym)
			} else {
				valueCompletions(c, pa, t)
			}
			return
		}
	}
}

// Returns the end of the line holding byte offset [off].
func lineEnd(text string, off int) int {
	if i := strings.IndexByte(text[off:], '\n'); i >= 0 {
		return off + i
	}
	return len(text)
}

// Returns the brackets that close those [line] leaves open, so that a
// line cut short still parses.
func closers(line string) string {
	var stack []byte
	inString := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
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
			stack = append(stack, ')')
		case ch == '[':
			stack = append(stack, ']')
		case ch == ')' || ch == ']':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	out := make([]byte, len(stack))
	for i := range stack {
		out[i] = stack[len(stack)-1-i]
	}
	return string(out)
}

// Checks the program of [d] with [text] in place of the document's text.
func (s *server) analyzeText(d *document, text string) (*analysis, *fileInfo) {
	if d.prog == nil {
		return nil, nil
	}
	files := s.overlay()
	files[d.path] = text
	a := analyze(d.prog.target, files)
	return a, a.file(d.path)
}

// Returns the type of the expression that ends at byte offset [end] of
// [f], or, when it names a struct or enum, the symbol of that type.
func receiverAt(a *analysis, f *fileInfo, end int) (types.Type, *symbol) {
	var best ast.Expr
	var bestType types.Type
	var name *ast.Ident
	inspect(f.tree, func(n ast.Node) bool {
		if n.Pos().Offset > end || n.EndOffset() < end {
			return false
		}
		e, ok := n.(ast.Expr)
		if !ok || n.EndOffset() != end {
			return true
		}
		// The checker fills in the module of an imported name written
		// alone, so the source tells whether the prefix is there.
		if id, ok := e.(*ast.Ident); ok && (id.Module == "" || textIs(f.file.Src, id.Pos().Offset, id.Name)) {
			name = id
		}
		if t := a.info.Types[e]; t != nil && t != types.Invalid && (best == nil || e.Pos().Offset >= best.Pos().Offset) {
			best, bestType = e, t
		}
		return true
	})
	if name != nil && (best == nil || best.Pos().Offset < name.Pos().Offset) {
		if s := a.visible(f, name.Name); s != nil && (s.kind == symStruct || s.kind == symEnum) {
			if _, isVar := a.info.Uses[name].(*types.Var); !isVar {
				return nil, s
			}
		}
	}
	if bestType != nil {
		return bestType, nil
	}
	return nil, nil
}

// Offers the public names of module [mod].
func moduleCompletions(c *completions, a *analysis, mod int) {
	pub := a.pubNames(mod)
	names := make([]string, 0, len(pub))
	for n := range pub {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		c.add(symbolItem(a, pub[n], "1"))
	}
}

// Offers the static members of the struct or enum [sym]: its cases,
// static methods and constants.
func staticCompletions(c *completions, a *analysis, sym *symbol) {
	var methods []*ast.FuncDecl
	var consts []*ast.ConstDecl
	switch d := sym.decl.(type) {
	case *ast.StructDecl:
		methods, consts = d.Methods, d.Consts
	case *ast.EnumDecl:
		for _, cs := range d.Cases {
			c.add(CompletionItem{Label: cs.Name.Name, Kind: kindEnumCase, Detail: caseDetail(cs), Documentation: docMarkup(cs.Doc), SortText: "1"})
		}
		methods, consts = d.Methods, d.Consts
	}
	for _, m := range methods {
		if m.Static {
			c.add(funcItem(a, m))
		}
	}
	for _, k := range consts {
		c.add(CompletionItem{Label: k.Name.Name, Kind: kindConstant, Documentation: docMarkup(k.Doc), SortText: "1"})
	}
}

// Returns a case's fields as written, such as `circle(radius: float)`.
func caseDetail(cs *ast.EnumCase) string {
	if len(cs.Fields) == 0 {
		return cs.Name.Name
	}
	parts := make([]string, len(cs.Fields))
	for i, f := range cs.Fields {
		parts[i] = f.Name.Name
		if f.Type != nil {
			parts[i] += ": " + ast.TypeString(f.Type)
		}
	}
	return cs.Name.Name + "(" + strings.Join(parts, ", ") + ")"
}

// Returns [doc] as markdown, or nil when empty.
func docMarkup(doc string) *markupContent {
	if doc == "" {
		return nil
	}
	return &markupContent{Kind: "markdown", Value: doc}
}

// Returns the completion item of function declaration [fd].
func funcItem(a *analysis, fd *ast.FuncDecl) CompletionItem {
	item := CompletionItem{Label: fd.Name.Name, Kind: kindMethod, Documentation: docMarkup(fd.Doc), SortText: "1"}
	if fd.Accessor == ast.Getter || fd.Accessor == ast.Setter {
		item.Kind = kindProperty
	}
	if f := a.info.FuncOf[fd]; f != nil {
		item.Detail = funcSignature(f, "")
	}
	return item
}

// Offers the members of a value of type [t].
func valueCompletions(c *completions, a *analysis, t types.Type) {
	if o, ok := t.(*types.Optional); ok {
		t = o.Elem
	}
	methods := func(ms []*types.Func) {
		for _, m := range ms {
			if m.Static || m.Decl == nil || m.Decl.Accessor == ast.Operator || m.Decl.Accessor == ast.Observer {
				continue
			}
			c.add(funcItem(a, m.Decl))
		}
	}
	switch t := t.(type) {
	case *types.Struct:
		for _, f := range t.Fields {
			c.add(CompletionItem{Label: f.Name, Kind: kindField, Detail: f.Type.String(), Documentation: fieldDoc(f), SortText: "1"})
		}
		for _, f := range t.DebugFields {
			c.add(CompletionItem{Label: f.Name, Kind: kindField, Detail: "@debugOnly " + f.Type.String(), Documentation: fieldDoc(f), SortText: "1"})
		}
		methods(t.Methods)
		for _, i := range t.Interfaces {
			for _, j := range i.All() {
				methods(j.Methods)
				methods(j.Exts)
			}
		}
	case *types.Enum:
		methods(t.Methods)
		if t.Raw != nil {
			c.add(CompletionItem{Label: "rawValue", Kind: kindProperty, Detail: t.Raw.String(), SortText: "1"})
		}
		for _, i := range t.Interfaces {
			methods(i.Methods)
			methods(i.Exts)
		}
	case *types.Interface:
		for _, j := range t.All() {
			methods(j.Methods)
			methods(j.Exts)
		}
	case *types.Record:
		for i, p := range t.Positional {
			c.add(CompletionItem{Label: fmt.Sprintf("$%d", i+1), Kind: kindField, Detail: p.String(), SortText: "1"})
		}
		for _, f := range t.Named {
			c.add(CompletionItem{Label: f.Name, Kind: kindField, Detail: f.Type.String(), SortText: "1"})
		}
	}
	for _, name := range types.BuiltinMembers(t) {
		c.add(CompletionItem{Label: name, Kind: kindMethod, SortText: "1"})
	}
	for _, fd := range a.info.ExtensionMembers(t) {
		c.add(funcItem(a, fd))
	}
	if t == types.String {
		c.add(CompletionItem{Label: "len", Kind: kindProperty, Detail: "int", SortText: "1"})
	}
}

func fieldDoc(f *types.Field) *markupContent {
	if f.Decl == nil {
		return nil
	}
	return docMarkup(f.Decl.Doc)
}

// Returns the completion item of [sym], sorted by [rank].
func symbolItem(a *analysis, sym *symbol, rank string) CompletionItem {
	item := CompletionItem{Label: sym.name, SortText: rank, Documentation: docMarkup(docOf(sym.decl))}
	switch sym.kind {
	case symVar:
		item.Kind = kindVariable
	case symParam:
		item.Kind = kindVariable
	case symFunc, symMethod:
		item.Kind = kindFunction
	case symStruct, symAlias, symHandle:
		item.Kind = kindStruct
	case symEnum:
		item.Kind = kindEnum
	case symCase:
		item.Kind = kindEnumCase
	case symField:
		item.Kind = kindField
	case symConst:
		item.Kind = kindConstant
	case symInterface:
		item.Kind = kindInterface
	case symTypeParam:
		item.Kind = kindTypeParam
	}
	if fd, ok := sym.decl.(*ast.FuncDecl); ok {
		if f := a.info.FuncOf[fd]; f != nil {
			item.Detail = funcSignature(f, "")
		}
	} else if sym.obj != nil {
		item.Detail = signature(sym)
	} else {
		item.Detail = declHeader(sym)
	}
	return item
}

// Offers the names that can be used at [off]: locals, the members of the
// enclosing type, the module's names, imports, built-ins and keywords.
func (s *server) scopeCompletions(c *completions, d *document, off int) {
	a, f := s.analysisOf(d)
	if f != nil && a.index != nil {
		// The document may have changed since it was checked, when the
		// check is of an older text; offsets past its end clamp.
		off = min(off, len(f.file.Src))
		for _, v := range visibleLocals(a, f, off) {
			c.add(symbolItem(a, v, "0"))
		}
		ownMembers(c, a, f, off)
		mod := f.modIndex
		for _, m := range []int{mod, a.core} {
			if m < 0 {
				continue
			}
			names := make([]string, 0, len(a.top[m]))
			for n := range a.top[m] {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, n := range names {
				if sym := a.top[m][n]; m == mod || declPub(sym.decl) {
					c.add(symbolItem(a, sym, "2"))
				}
			}
		}
		imports := make([]string, 0)
		for name := range f.mod.Imports[f.file] {
			if !modules.Nameless(name) {
				imports = append(imports, name)
			}
		}
		sort.Strings(imports)
		for _, name := range imports {
			d := f.mod.Imports[f.file][name].Decl
			m := a.imported(f, name)
			if d == nil || d.As != nil || m < 0 {
				continue
			}
			pub := a.pubNames(m)
			names := make([]string, 0, len(pub))
			for n := range pub {
				if importGives(d, n) && !types.BuiltinName(n) {
					names = append(names, n)
				}
			}
			sort.Strings(names)
			for _, n := range names {
				c.add(symbolItem(a, pub[n], "2"))
			}
		}
		for _, name := range imports {
			c.add(CompletionItem{Label: name, Kind: kindModule, Detail: "import \"" + f.mod.Imports[f.file][name].Decl.Path + "\"", SortText: "3"})
		}
	}
	for _, n := range builtinFuncs {
		c.add(CompletionItem{Label: n, Kind: kindFunction, Detail: "built-in function", SortText: "4"})
	}
	for _, n := range builtinTypes {
		c.add(CompletionItem{Label: n, Kind: kindStruct, Detail: "built-in type", SortText: "4"})
	}
	for _, n := range builtinInterfaces {
		c.add(CompletionItem{Label: n, Kind: kindInterface, Detail: "built-in interface", SortText: "4"})
	}
	for _, k := range lexer.Keywords() {
		c.add(CompletionItem{Label: k, Kind: kindKeyword, SortText: "9"})
	}
	for _, k := range softKeywords {
		c.add(CompletionItem{Label: k, Kind: kindKeyword, SortText: "9"})
	}
}

// Returns the top-level declaration of [f] that holds byte offset [off],
// or nil.
func declAt(f *fileInfo, off int) ast.Decl {
	for _, d := range f.tree.Decls {
		if d.Pos().Offset <= off && off <= d.EndOffset() {
			return d
		}
	}
	return nil
}

// Returns the local variables and parameters in scope at [off]: those
// declared before it in a block, loop, closure or function that holds it.
func visibleLocals(a *analysis, f *fileInfo, off int) []*symbol {
	d := declAt(f, off)
	if d == nil {
		return nil
	}
	type scope struct {
		node ast.Node
		name *ast.Ident
	}
	var scopes []scope
	var defs []*ast.Ident
	inspect(d, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Block, *ast.FuncLit, *ast.ForStmt, *ast.IfStmt, *ast.WhileStmt, *ast.MatchArm, *ast.Catch, *ast.CallExpr:
			scopes = append(scopes, scope{node: n})
		case *ast.FuncDecl:
			scopes = append(scopes, scope{node: n, name: n.Name})
		case *ast.Ident:
			if a.vars[n] != nil {
				defs = append(defs, n)
			}
		}
		return true
	})
	var out []*symbol
	seen := map[string]bool{}
	// Later declarations shadow earlier ones, so walk them backwards.
	for i := len(defs) - 1; i >= 0; i-- {
		id := defs[i]
		start := id.Pos().Offset
		if start >= off || seen[id.Name] {
			continue
		}
		var inner ast.Node
		for _, sc := range scopes {
			n := sc.node
			if sc.name == id || n.Pos().Offset > start || n.EndOffset() < id.EndOffset() {
				continue
			}
			if inner == nil || n.EndOffset()-n.Pos().Offset < inner.EndOffset()-inner.Pos().Offset {
				inner = n
			}
		}
		if inner != nil && (off < inner.Pos().Offset || off > inner.EndOffset()) {
			continue
		}
		seen[id.Name] = true
		out = append(out, a.vars[id])
	}
	return out
}

// Offers the fields and methods of the struct or enum whose method holds
// [off], which its body can use without `self.`.
func ownMembers(c *completions, a *analysis, f *fileInfo, off int) {
	var methods []*ast.FuncDecl
	switch d := declAt(f, off).(type) {
	case *ast.StructDecl:
		methods = d.Methods
	case *ast.EnumDecl:
		methods = d.Methods
	case *ast.ExtensionDecl:
		methods = d.Methods
	default:
		return
	}
	for _, m := range methods {
		if m.Pos().Offset > off || off > m.EndOffset() {
			continue
		}
		fn := a.info.FuncOf[m]
		if fn == nil {
			return
		}
		switch {
		case fn.Owner != nil:
			valueCompletions(c, a, fn.Owner)
			for _, k := range fn.Owner.Consts {
				c.add(CompletionItem{Label: k.Name, Kind: kindConstant, Detail: k.Type.String(), SortText: "1"})
			}
		case fn.Enum != nil:
			valueCompletions(c, a, fn.Enum)
		}
		c.add(CompletionItem{Label: "self", Kind: kindVariable, SortText: "0"})
		return
	}
}

// --- Signature help ---

func (s *server) signatureHelp(p positionParams) any {
	d := s.docs[p.TextDocument.URI]
	if d == nil {
		return nil
	}
	text := d.text
	off := positionToOffset(text, p.Position)
	paren, active, named := openCall(text, off)
	if paren < 0 {
		return nil
	}
	a, f := s.analysisOf(d)
	var sym *symbol
	if f != nil && a.index != nil && paren <= len(f.file.Src) && f.file.Src[:paren] == text[:paren] {
		if r := f.refAt(paren); r != nil && r.end == paren {
			sym = r.sym
		}
	}
	if sym == nil {
		prefix := text[strings.LastIndexByte(text[:paren], '\n')+1 : paren]
		pa, pf := s.analyzeText(d, text[:paren]+"()"+closers(prefix)+text[lineEnd(text, off):])
		if pf != nil && pa.index != nil {
			if r := pf.refAt(paren); r != nil && r.end == paren {
				sym, f = r.sym, pf
			}
		}
	}
	if sym == nil {
		return nil
	}
	label, params, doc := callSignature(sym, f)
	if label == "" {
		return nil
	}
	info := signatureInformation{Label: label, Documentation: docMarkup(doc)}
	for _, pr := range params {
		info.Parameters = append(info.Parameters, parameterInformation{Label: [2]int{utf16Len(label[:pr[0]]), utf16Len(label[:pr[1]])}})
	}
	if info.Parameters == nil {
		info.Parameters = []parameterInformation{}
	}
	if named != "" {
		for i, pr := range params {
			if strings.HasPrefix(label[pr[0]:pr[1]], named+":") {
				active = i
			}
		}
	}
	return signatureHelp{Signatures: []signatureInformation{info}, ActiveParameter: active}
}

// Finds the call whose argument list holds byte offset [off]: returns the
// offset of its `(`, the index of the argument at [off], and the name of
// that argument when it is written `name: value`; -1 when there is none.
func openCall(text string, off int) (paren, arg int, named string) {
	depth := 0
	argStart := off
	for i := off - 1; i >= 0; i-- {
		switch text[i] {
		case ')', ']', '}':
			depth++
		case '[', '{':
			if depth == 0 {
				return -1, 0, ""
			}
			depth--
		case '(':
			if depth == 0 {
				if m := regexp.MustCompile(`^\s*([A-Za-z_][A-Za-z0-9_]*)\s*:`).FindStringSubmatch(text[argStart:off]); m != nil {
					named = m[1]
				}
				return i, arg, named
			}
			depth--
		case ',':
			if depth == 0 {
				if arg == 0 {
					argStart = i + 1
				}
				arg++
			}
		case '\n':
			if depth == 0 && i < off-1 && strings.TrimSpace(text[i:off]) == "" {
				continue
			}
		}
	}
	return -1, 0, ""
}

// Reports whether [fd], a field of a struct declared in [owner], is a
// parameter of its constructor in [from].
func ctorParam(fd *ast.Field, owner, from *fileInfo) bool {
	if fd == nil || owner == nil || owner.mod == from.mod || fd.PubInit {
		return true
	}
	return fd.Pub && (!fd.Internal || owner.mod.PackageID() == from.mod.PackageID())
}

// Returns the label of what [sym] calls in file [from], the byte ranges of
// its parameters in the label, and its doc comment.
func callSignature(sym *symbol, from *fileInfo) (string, [][2]int, string) {
	var b strings.Builder
	var params [][2]int
	add := func(text string) {
		if len(params) > 0 {
			b.WriteString(", ")
		}
		start := b.Len()
		b.WriteString(text)
		params = append(params, [2]int{start, b.Len()})
	}
	doc := docOf(sym.decl)
	src := ""
	if sym.file != nil {
		src = sym.file.file.Src
	}
	switch o := sym.obj.(type) {
	case *types.Func:
		b.WriteString(o.Name + "(")
		for _, p := range paramLabels(o, src) {
			add(p)
		}
		b.WriteString(")")
		if o.Result != nil && o.Result != types.Void {
			b.WriteString(" -> " + o.Result.String())
		}
	case *types.Struct:
		b.WriteString(o.Name + "(")
		for _, f := range o.Fields {
			if f.ByInit || !ctorParam(f.Decl, sym.file, from) {
				continue
			}
			text := f.Name + ": " + f.Type.String()
			if f.Default != nil {
				text += " = " + defaultText(f.Default, src)
			}
			add(text)
		}
		b.WriteString(")")
	case *types.Case:
		b.WriteString(o.Name + "(")
		for _, f := range o.Fields {
			add(f.Name + ": " + f.Type.String())
		}
		b.WriteString(")")
	case *types.Var:
		ft, ok := o.Type.(*types.FuncType)
		if !ok {
			return "", nil, ""
		}
		b.WriteString(o.Name + "(")
		for _, p := range ft.Params {
			add(p.String())
		}
		b.WriteString(")")
		if ft.Result != nil && ft.Result != types.Void {
			b.WriteString(" -> " + ft.Result.String())
		}
	default:
		return "", nil, ""
	}
	return b.String(), params, doc
}
