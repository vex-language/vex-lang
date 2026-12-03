package codegen

import (
	"fmt"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Headers with several conditions are generated as nested C ifs, one per
// condition, so each binding is in scope for the conditions after it.

// Writes nested checks of [conds] around [inner], which runs when all of
// them hold. A binding declares its name when [declared] is false;
// otherwise it assigns the name declared before.
func (g *gen) condChain(conds []*ast.Cond, declared bool, inner func()) {
	if len(conds) == 0 {
		inner()
		return
	}
	c := conds[0]
	if c.Case != nil {
		g.caseCond(c, declared, func() { g.condChain(conds[1:], declared, inner) })
		return
	}
	if c.Bind == nil {
		g.line("if (%s) {", cond(g.expr(c.Value)))
		g.ind++
		g.condChain(conds[1:], declared, inner)
		g.ind--
		g.line("}")
		return
	}
	tmp := g.temp()
	o := g.optOf(c.Value)
	g.line("{")
	g.ind++
	g.line("%s = %s;", decl(o, tmp), g.expr(c.Value))
	g.line("if (%s) {", present(o, tmp))
	g.ind++
	v := g.info.Defs[c.Bind]
	if declared {
		g.line("%s = %s;", g.varName(v), unwrap(o, tmp))
	} else {
		g.line("%s = %s;", decl(v.Type, g.declare(v)), unwrap(o, tmp))
	}
	g.condChain(conds[1:], declared, inner)
	g.ind--
	g.line("}")
	g.ind--
	g.line("}")
}

// Writes the check of [c], a `case` condition, around [inner], which runs
// when its pattern matches and its guard holds. Its names are declared
// when [declared] is false; otherwise they are assigned.
func (g *gen) caseCond(c *ast.Cond, declared bool, inner func()) {
	tmp := g.temp()
	g.line("{")
	g.ind++
	g.line("%s = %s;", decl(g.info.Types[c.Value], tmp), g.expr(c.Value))
	vars := g.info.PatternVars[c.Case]
	var names []string
	if declared {
		for _, v := range vars {
			names = append(names, g.varName(v))
		}
	}
	for _, d := range g.patTempDecls(vars) {
		g.line("%s", d)
	}
	g.line("if (%s) {", g.patCond(c.Case, tmp))
	g.ind++
	if declared {
		for i, v := range vars {
			g.line("%s = %s;", names[i], g.patTemps[v])
			g.vals[v] = names[i]
		}
	} else {
		for _, b := range g.patBinds(vars) {
			g.line("%s", b)
		}
	}
	if c.Guard != nil {
		g.line("if (%s) {", cond(g.expr(c.Guard)))
		g.ind++
		inner()
		g.ind--
		g.line("}")
	} else {
		inner()
	}
	g.ind--
	g.line("}")
	g.ind--
	g.line("}")
}

// Generates an `if` with several conditions. A flag records whether the
// then block ran, so the else branch is written once.
func (g *gen) ifConds(s *ast.IfStmt) {
	ok := g.temp()
	g.line("{")
	g.ind++
	g.line("bool %s = false;", ok)
	g.condChain(s.Conds(), false, func() {
		g.line("%s = true;", ok)
		g.stmtsIn(s.Then.Stmts, nil)
	})
	switch e := s.Else.(type) {
	case *ast.IfStmt:
		g.line("if (!%s) {", ok)
		g.ind++
		g.ifStmt(e)
		g.ind--
		g.line("}")
	case *ast.Block:
		g.block("if (!"+ok+")", e)
	}
	g.ind--
	g.line("}")
}

// Generates a `while` with several conditions: the loop ends at the first
// that fails.
func (g *gen) whileConds(s *ast.WhileStmt) {
	g.line("for (;;) {")
	g.ind++
	for _, c := range s.Conds() {
		if c.Case != nil {
			tmp := g.temp()
			g.line("%s = %s;", decl(g.info.Types[c.Value], tmp), g.expr(c.Value))
			vars := g.info.PatternVars[c.Case]
			for _, d := range g.patTempDecls(vars) {
				g.line("%s", d)
			}
			g.line("if (!(%s)) break;", g.patCond(c.Case, tmp))
			for _, b := range g.patBinds(vars) {
				g.line("%s", b)
			}
			if c.Guard != nil {
				g.line("if (!(%s)) break;", g.expr(c.Guard))
			}
			continue
		}
		if c.Bind == nil {
			g.line("if (!(%s)) break;", g.expr(c.Value))
			continue
		}
		tmp := g.temp()
		o := g.optOf(c.Value)
		g.line("%s = %s;", decl(o, tmp), g.expr(c.Value))
		g.line("if (!%s) break;", present(o, tmp))
		v := g.info.Defs[c.Bind]
		g.line("%s = %s;", decl(v.Type, g.declare(v)), unwrap(o, tmp))
	}
	g.ind--
	g.body(s.Body)
	g.line("}")
}

// Generates `guard`. Its names are declared first, since they stay in
// scope after it, and set as each condition holds.
func (g *gen) guardStmt(s *ast.GuardStmt) {
	if v, ok := g.info.Known[s.Value]; ok && s.Bind == nil && s.Case == nil && len(s.More) == 0 {
		// A known condition leaves the else block or nothing.
		if !v {
			g.block("", s.Else)
		}
		return
	}
	conds := s.Conds()
	for _, c := range conds {
		if c.Bind != nil {
			v := g.info.Defs[c.Bind]
			g.line("%s;", decl(v.Type, g.declare(v)))
		}
		if c.Case != nil {
			for _, v := range g.info.PatternVars[c.Case] {
				g.line("%s = {0};", decl(v.Type, g.declare(v)))
			}
		}
	}
	ok := g.temp()
	g.line("bool %s = false;", ok)
	g.condChain(conds, true, func() { g.line("%s = true;", ok) })
	g.block("if (!"+ok+")", s.Else)
}

// Returns C code for `x ?? return` and the like: the statement runs inside
// the expression, and a zero value of [t] stands for the value it never
// gives.
func (g *gen) jumpExpr(e *ast.JumpExpr, t types.Type) string {
	outer, ind := g.b, g.ind
	var b strings.Builder
	g.b, g.ind = &b, 0
	g.stmt(e.Stmt)
	g.b, g.ind = outer, ind
	return fmt.Sprintf("({ %s (%s){0}; })", strings.TrimSpace(b.String()), ctype(t))
}
