package types

import (
	"strconv"

	"github.com/vex-language/vex-lang/compiler/ast"
)

// Records the `#callerLocation` directives in [tree] that are the whole
// default value of a parameter or field, where they are allowed.
func (c *checker) callerDefaults(tree ast.Node) {
	ast.Inspect(tree, func(n ast.Node) bool {
		var def ast.Expr
		switch n := n.(type) {
		case *ast.Param:
			def = n.Default
		case *ast.Field:
			def = n.Default
		}
		if d, ok := def.(*ast.CallerLocation); ok {
			c.callerOK[d] = true
		}
		return true
	})
}

// Returns the core module's `SourceLocation` struct, or nil when the
// program has no core module.
func (c *checker) sourceLocation() *Struct {
	if core := c.imports[coreKey]; core != nil {
		return core.structs["SourceLocation"]
	}
	return nil
}

// Checks the directive [d], and records the `SourceLocation` it creates
// for the node [at] in the file being checked: [d] itself, or the call
// that left out an argument defaulting to it.
func (c *checker) callerLocation(d *ast.CallerLocation, at ast.Node) Type {
	s := c.sourceLocation()
	if s == nil {
		return Invalid
	}
	if !c.callerOK[d] {
		c.errorAt(d, "declare a parameter such as 'at: SourceLocation = #callerLocation' and use it here", "#callerLocation can only be the default value of a parameter or field")
		return s
	}
	c.info.CallerLocations[d] = c.locationCall(s, at)
	return s
}

// Returns a call creating the `SourceLocation` [s] of the node [at] in the
// file being checked, already checked.
func (c *checker) locationCall(s *Struct, at ast.Node) *ast.CallExpr {
	sp := ast.Span{Start: at.Pos(), End: at.EndOffset()}
	pos := at.Pos()
	file := &ast.StringLit{Span: sp, Value: c.sourcePaths[c.file]}
	line := &ast.IntLit{Span: sp, Value: strconv.Itoa(pos.Line)}
	col := &ast.IntLit{Span: sp, Value: strconv.Itoa(pos.Col)}
	c.info.Types[file], c.info.Types[line], c.info.Types[col] = String, Int, Int
	call := &ast.CallExpr{Span: sp, Fn: &ast.Ident{Span: sp, Name: s.Name}}
	c.info.Calls[call] = &Call{Kind: ConstructorCall, Struct: s, Args: []ast.Expr{file, line, col}}
	c.info.Types[call] = s
	return call
}

// Returns the argument for a parameter or field left out of the call [e]
// that defaults to [def]: a copy of a `#callerLocation` default standing
// for the location of [e], or [def] itself.
func (c *checker) defaultArg(e *ast.CallExpr, def ast.Expr) ast.Expr {
	d, ok := def.(*ast.CallerLocation)
	if !ok {
		return def
	}
	s := c.sourceLocation()
	if s == nil || !c.callerOK[d] {
		return def
	}
	at := &ast.CallerLocation{Span: e.Span}
	c.info.Types[at] = s
	c.info.CallerLocations[at] = c.locationCall(s, e)
	return at
}
