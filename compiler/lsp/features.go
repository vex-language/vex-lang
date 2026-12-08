package lsp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/lexer"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Returns the reference under [pos] in document [uri], with its file and
// analysis, or nil.
func (s *server) refAt(uri string, pos Position) (*analysis, *fileInfo, *ref) {
	d := s.docs[uri]
	a, f := s.analysisOf(d)
	if f == nil || a.index == nil {
		return nil, nil, nil
	}
	off := positionToOffset(f.file.Src, pos)
	return a, f, f.refAt(off)
}

// --- Hover ---

func (s *server) hover(p positionParams) any {
	_, f, r := s.refAt(p.TextDocument.URI, p.Position)
	if r == nil {
		return nil
	}
	text := describeSymbol(r.sym)
	if text == "" {
		return nil
	}
	rng := rangeOf(f.file.Src, r.start, r.end)
	return hover{Contents: markupContent{Kind: "markdown", Value: text}, Range: &rng}
}

// Returns the hover text of [s]: its declaration as code, then its doc
// comment.
func describeSymbol(s *symbol) string {
	sig := signature(s)
	if sig == "" {
		return ""
	}
	text := "```vex\n" + sig + "\n```"
	if doc := docOf(s.decl); doc != "" {
		text += "\n\n" + doc
	}
	return text
}

// Returns the `///` comment of declaration [n].
func docOf(n ast.Node) string {
	switch d := n.(type) {
	case *ast.FuncDecl:
		return d.Doc
	case *ast.StructDecl:
		return d.Doc
	case *ast.EnumDecl:
		return d.Doc
	case *ast.EnumCase:
		return d.Doc
	case *ast.InterfaceDecl:
		return d.Doc
	case *ast.Field:
		return d.Doc
	case *ast.ConstDecl:
		return d.Doc
	case *ast.TypeAliasDecl:
		return d.Doc
	case *ast.ExternTypeDecl:
		return d.Doc
	}
	return ""
}

// Returns a one-line declaration of [s], such as `let count: int` or
// `fn add(a: int, b: int) -> int`.
func signature(s *symbol) string {
	if d, ok := s.decl.(*ast.Import); ok {
		text := "import \"" + d.Path + "\""
		if d.As != nil {
			text += " as " + d.As.Name
		}
		return text
	}
	switch o := s.obj.(type) {
	case *types.Var:
		switch o.Kind {
		case types.ParamVar:
			return "(parameter) " + o.Name + ": " + o.Type.String()
		case types.FuncVar:
			return "fn " + o.Name + ": " + o.Type.String()
		}
		kw := "let"
		if o.Mutable {
			kw = "var"
		}
		return kw + " " + o.Name + ": " + o.Type.String()
	case *types.Func:
		src := ""
		if s.file != nil {
			src = s.file.file.Src
		}
		return funcSignature(o, src)
	case *types.Field:
		kw := "var"
		if o.Let {
			kw = "let"
		}
		owner := ""
		if o.Owner != nil {
			owner = o.Owner.Name + "."
		}
		if o.DebugOnly {
			kw = "@debugOnly " + kw
		}
		return kw + " " + owner + o.Name + ": " + o.Type.String()
	case *types.Const:
		kw := "const"
		if o.Lazy {
			kw = "let"
			if o.Mutable {
				kw = "var"
			}
		}
		text := kw + " " + o.String() + ": " + o.Type.String()
		if o.Value != nil && !o.Lazy {
			if str, ok := o.Value.(string); ok {
				text += fmt.Sprintf(" = %q", str)
			} else {
				text += fmt.Sprintf(" = %v", o.Value)
			}
		}
		return text
	case *types.Case:
		text := "case " + o.Enum.Name + "." + o.Name
		if len(o.Fields) > 0 {
			parts := make([]string, len(o.Fields))
			for i, f := range o.Fields {
				parts[i] = f.Name + ": " + f.Type.String()
			}
			text += "(" + strings.Join(parts, ", ") + ")"
		}
		return text
	case *types.Struct:
		return declHeader(s)
	case *types.Enum, *types.Interface, *types.Handle:
		return declHeader(s)
	}
	return declHeader(s)
}

// Returns the signature of [f] as declared, such as
// `fn User.greet(name: string = "you") -> string`.
func funcSignature(f *types.Func, src string) string {
	var b strings.Builder
	if f.Async {
		b.WriteString("async ")
	}
	if f.Static {
		b.WriteString("static ")
	}
	kind := "fn "
	if f.Decl != nil {
		switch {
		case f.Decl.Lazy:
			kind = "lazy let "
		case f.Decl.Accessor == ast.Getter:
			kind = "get "
		case f.Decl.Accessor == ast.Setter:
			kind = "set "
		}
	}
	b.WriteString(kind)
	switch {
	case f.Owner != nil:
		b.WriteString(f.Owner.Name + ".")
	case f.Enum != nil:
		b.WriteString(f.Enum.Name + ".")
	case f.Iface != nil:
		b.WriteString(f.Iface.Name + ".")
	case f.Recv != nil:
		b.WriteString(f.Recv.String() + ".")
	}
	b.WriteString(f.Name)
	if kind == "lazy let " {
		return b.String() + ": " + f.Result.String()
	}
	if kind == "get " {
		b.WriteString(" -> " + f.Result.String())
		return b.String()
	}
	b.WriteString("(" + strings.Join(paramLabels(f, src), ", ") + ")")
	if f.Throws != nil {
		if e, ok := f.Throws.(*types.Enum); ok {
			b.WriteString(" throws(" + e.Name + ")")
		} else {
			b.WriteString(" throws")
		}
	}
	if f.Result != nil && f.Result != types.Void {
		b.WriteString(" -> " + f.Result.String())
	}
	return b.String()
}

// Returns the parameters of [f] as written, such as `name: string = "you"`,
// with the source of defaults taken from [src], the declaring file.
func paramLabels(f *types.Func, src string) []string {
	out := make([]string, len(f.Params))
	for i, p := range f.Params {
		out[i] = p.Name + ": " + p.Type.String()
		if p.Default != nil {
			out[i] += " = " + defaultText(p.Default, src)
		}
	}
	return out
}

// Returns the source of default value [d] in [src] when it is short.
func defaultText(d ast.Expr, src string) string {
	start, end := d.Pos().Offset, d.EndOffset()
	if start < 0 || end > len(src) || end <= start || end-start > 30 || strings.Contains(src[start:end], "\n") {
		return "..."
	}
	return src[start:end]
}

// Returns the first line of a declaration that has no checked object,
// such as a struct, from its syntax.
func declHeader(s *symbol) string {
	switch d := s.decl.(type) {
	case *ast.StructDecl:
		kw := "struct"
		if d.Extension {
			kw = "extension type"
		}
		if d.ValueStruct {
			kw = "@valueStruct " + kw
		}
		return kw + " " + d.Name.Name + typeParamList(d.TypeParams) + supers(d.Interfaces)
	case *ast.EnumDecl:
		list := d.Interfaces
		if d.RawType != nil {
			list = append([]*ast.NamedType{d.RawType}, list...)
		}
		kw := "enum "
		if d.NonExhaustive {
			kw = "@nonExhaustive enum "
		}
		return kw + d.Name.Name + typeParamList(d.TypeParams) + supers(list)
	case *ast.InterfaceDecl:
		kw := "interface"
		if d.Sealed {
			kw = "sealed interface"
		}
		return kw + " " + d.Name.Name + typeParamList(d.TypeParams) + supers(d.Supers)
	case *ast.TypeAliasDecl:
		return "typedef " + d.Name.Name + typeParamList(d.TypeParams) + " = " + ast.TypeString(d.Type)
	case *ast.ExternTypeDecl:
		if d.Release != "" {
			return "extern type " + d.Name.Name + " release \"" + d.Release + "\""
		}
		return "extern type " + d.Name.Name
	case *ast.TypeParam:
		text := d.Name.Name
		if len(d.Constraints) > 0 {
			parts := make([]string, len(d.Constraints))
			for i, c := range d.Constraints {
				parts[i] = ast.TypeString(c)
			}
			text += ": " + strings.Join(parts, " & ")
		}
		if d.Default != nil {
			text += " = " + ast.TypeString(d.Default)
		}
		return "(type parameter) " + text
	case *ast.FuncDecl:
		return "fn " + d.Name.Name
	case *ast.Field:
		if d.Type != nil {
			return d.Name.Name + ": " + ast.TypeString(d.Type)
		}
		return d.Name.Name
	case *ast.EnumCase:
		return "case " + d.Name.Name
	case *ast.ConstDecl:
		return "const " + d.Name.Name
	}
	return ""
}

func typeParamList(tps []*ast.TypeParam) string {
	if len(tps) == 0 {
		return ""
	}
	names := make([]string, len(tps))
	for i, tp := range tps {
		names[i] = tp.Name.Name
		if tp.Default != nil {
			names[i] += " = " + ast.TypeString(tp.Default)
		}
	}
	return "<" + strings.Join(names, ", ") + ">"
}

func supers(list []*ast.NamedType) string {
	if len(list) == 0 {
		return ""
	}
	parts := make([]string, len(list))
	for i, t := range list {
		parts[i] = ast.TypeString(t)
	}
	return ": " + strings.Join(parts, ", ")
}

// --- Definition and references ---

func (s *server) definition(p positionParams) any {
	a, _, r := s.refAt(p.TextDocument.URI, p.Position)
	if r == nil || r.sym.file == nil {
		return nil
	}
	if mod, ok := r.sym.obj.(int); ok && r.sym.kind == symModule {
		// The module itself: its first file.
		m := a.prog.Modules[mod]
		if len(m.Files) > 0 {
			return s.location(a.files[m.Files[0].Name], 0, 0)
		}
	}
	return s.location(r.sym.file, r.sym.start, r.sym.end)
}

// Returns the location of [start, end) in [f]. A file of the standard
// library is written out first, so the editor can open it.
func (s *server) location(f *fileInfo, start, end int) *Location {
	name := f.file.Name
	if f.std() {
		path := s.stdPath(name)
		if old, err := os.ReadFile(path); err != nil || string(old) != f.file.Src {
			os.MkdirAll(filepath.Dir(path), 0o755)
			if err := os.WriteFile(path, []byte(f.file.Src), 0o644); err != nil {
				return nil
			}
		}
	}
	return &Location{URI: s.uriOf(name), Range: rangeOf(f.file.Src, start, end)}
}

// Returns where the standard library file [name], such as
// `vex:math/math.vx`, is written for editors to open.
func (s *server) stdPath(name string) string {
	return filepath.Join(s.stdDir(), filepath.FromSlash(strings.TrimPrefix(name, "vex:")))
}

func (s *server) stdDir() string {
	if s.opts.StdDir != "" {
		return s.opts.StdDir
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "vex", "lsp", "std")
}

// Reports whether [path] is a standard library file written out by
// [server.location], which the server leaves alone.
func (s *server) isStdFile(path string) bool {
	rel, err := filepath.Rel(s.stdDir(), path)
	return err == nil && !strings.HasPrefix(rel, "..")
}

func (s *server) references(p referenceParams) any {
	a, _, r := s.refAt(p.TextDocument.URI, p.Position)
	if r == nil {
		return []Location{}
	}
	out := []Location{}
	for _, fr := range a.refsTo(r.sym) {
		if fr.r.decl && !p.Context.IncludeDeclaration {
			continue
		}
		out = append(out, Location{URI: s.uriOf(fr.f.file.Name), Range: rangeOf(fr.f.file.Src, fr.r.start, fr.r.end)})
	}
	return out
}

// --- Rename ---

// Returns why the symbol of [r] can't be renamed, or "".
func renameBlocked(r *ref) string {
	switch {
	case r == nil:
		return "there is no name here to rename"
	case r.sym.file == nil:
		return fmt.Sprintf("'%s' has no declaration in the source to rename", r.sym.name)
	case r.sym.file.std():
		return fmt.Sprintf("'%s' belongs to the standard library", r.sym.name)
	case r.sym.kind == symModule:
		return fmt.Sprintf("'%s' names a module; rename it with as in the import", r.sym.name)
	}
	return ""
}

func (s *server) prepareRename(p positionParams) (any, *rpcError) {
	_, f, r := s.refAt(p.TextDocument.URI, p.Position)
	if msg := renameBlocked(r); msg != "" {
		return nil, &rpcError{Code: codeRequestFailed, Message: msg}
	}
	return map[string]any{"range": rangeOf(f.file.Src, r.start, r.end), "placeholder": r.sym.name}, nil
}

func (s *server) rename(p renameParams) (any, *rpcError) {
	a, _, r := s.refAt(p.TextDocument.URI, p.Position)
	if msg := renameBlocked(r); msg != "" {
		return nil, &rpcError{Code: codeRequestFailed, Message: msg}
	}
	name := p.NewName
	if !validIdent(name) {
		return nil, &rpcError{Code: codeRequestFailed, Message: fmt.Sprintf("'%s' isn't a valid name", name)}
	}
	edit := WorkspaceEdit{Changes: map[string][]TextEdit{}}
	for _, fr := range a.refsTo(r.sym) {
		uri := s.uriOf(fr.f.file.Name)
		edit.Changes[uri] = append(edit.Changes[uri], TextEdit{Range: rangeOf(fr.f.file.Src, fr.r.start, fr.r.end), NewText: name})
	}
	return edit, nil
}

// Reports whether [name] can be used as a name in code.
func validIdent(name string) bool {
	if name == "" || lexer.IsKeyword(name) {
		return false
	}
	for i, r := range name {
		letter := r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 0x7f
		if !letter && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}
