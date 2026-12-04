package types

import (
	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/modules"
)

// Reports whether [s] is the core module's struct called [name], such as
// `TaskScope`.
func coreStruct(s *Struct, name string) bool {
	return s.Name == name && s.Module != nil && s.Module.Path == "vex:"+modules.CoreName
}

// Checks `scope.launch(body)` on a `TaskScope`: [body] is a function
// without parameters, started as a task of the scope, and the call gives
// its future. A trailing block is async, and throws when an error can
// leave it.
func (c *checker) launchCall(e *ast.CallExpr, m *ast.MemberExpr, want Type) Type {
	call := &Call{Kind: BuiltinCall, Builtin: "TaskScope.launch", Recv: m.X}
	c.info.Calls[e] = call
	const example = "scope.launch { await work() }"
	var arg ast.Expr
	switch {
	case len(e.Args) == 1 && e.Args[0].Name == nil && e.Trailing == nil:
		arg = e.Args[0].Value
	case len(e.Args) == 0 && e.Trailing != nil && len(e.BlockParams) == 0:
		arg = trailingLit(e, &FuncType{})
	default:
		c.checkArgs(e)
		c.errorAt(m.Name, "write "+example, "launch takes one async function without parameters")
		return Invalid
	}
	call.Args = []ast.Expr{arg}
	hint := &FuncType{Async: true}
	// [call] passes the value type of an expected future as [want].
	if want != nil && want != Invalid {
		hint.Result = want
	}
	if lit, ok := arg.(*ast.FuncLit); ok && lit.Block && blockThrows(lit.Body) {
		hint.Throws = c.info.Error
	}
	t := c.expr(arg, hint)
	ft, ok := t.(*FuncType)
	switch {
	case t == Invalid:
		return Invalid
	case !ok || len(ft.Params) > 0:
		c.errorAt(arg, "write "+example, "launch needs a function that takes no parameters, found %s", t)
		return Invalid
	case ft.Streams():
		c.errorAt(arg, "read the stream inside the task: scope.launch { for await x in s { ... } }", "launch can't start a stream function")
		return Invalid
	}
	return &Future{Elem: ft.Result, Throws: ft.Throws}
}

// Reports whether an error can leave [body] through a `throw` or a `try`
// without catch, outside the closures inside it.
func blockThrows(body *ast.Block) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ThrowStmt:
			found = true
		case *ast.TryExpr:
			if !n.Optional && n.Catch == nil {
				found = true
			} else if n.Catch != nil {
				found = found || blockThrows(n.Catch.Body)
				return false
			} else {
				return false
			}
		case *ast.FuncLit, *ast.FuncDecl:
			return false
		}
		return !found
	})
	return found
}
