package types

import (
	"maps"

	"github.com/vex-language/vex-lang/compiler/ast"
)

// Keeps what the scratch check of a generic body learned about names
// and expressions in [Info.Templates].
func (c *checker) keepTemplate() {
	i := c.info
	t := i.Templates
	if t == nil {
		t = &Info{
			Types:          map[ast.Expr]Type{},
			Uses:           map[*ast.Ident]any{},
			Defs:           map[*ast.Ident]*Var{},
			Calls:          map[*ast.CallExpr]*Call{},
			Members:        map[*ast.MemberExpr]*Member{},
			CaseValues:     map[ast.Expr]*Case{},
			PatternCases:   map[ast.Pattern]*Case{},
			PatternStructs: map[*ast.CasePattern]*Struct{},
		}
		i.Templates = t
	}
	maps.Copy(t.Types, i.Types)
	maps.Copy(t.Uses, i.Uses)
	maps.Copy(t.Defs, i.Defs)
	maps.Copy(t.Calls, i.Calls)
	maps.Copy(t.Members, i.Members)
	maps.Copy(t.CaseValues, i.CaseValues)
	maps.Copy(t.PatternCases, i.PatternCases)
	maps.Copy(t.PatternStructs, i.PatternStructs)
}

// Returns the names of the built-in members of values of type [t], such
// as `len` and `push` for a list.
func BuiltinMembers(t Type) []string {
	if o, ok := t.(*Optional); ok {
		t = o.Elem
	}
	return builtinMemberNames(t)
}

// Returns the members that extensions add to [t], a built-in type, across
// the modules of the program.
func (info *Info) ExtensionMembers(t Type) []*ast.FuncDecl {
	var out []*ast.FuncDecl
	for _, m := range info.Modules {
		for _, rs := range m.recvs {
			for _, r := range rs {
				switch {
				case r.plain != nil:
					if r.plain.Recv != nil && Identical(r.plain.Recv, t) {
						out = append(out, r.decl)
					}
				case r.decl.Recv != nil && sameShapeKind(r.decl.Recv, t):
					out = append(out, r.decl)
				}
			}
		}
	}
	return out
}

// Reports whether the written type [te] is the same kind of type as [t],
// such as a list type for a list.
func sameShapeKind(te ast.TypeExpr, t Type) bool {
	switch te.(type) {
	case *ast.ListType:
		_, ok := t.(*List)
		return ok
	case *ast.MapType:
		_, ok := t.(*Map)
		return ok
	case *ast.OptionalType:
		_, ok := t.(*Optional)
		return ok
	}
	return false
}
