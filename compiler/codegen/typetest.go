package codegen

import (
	"fmt"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Returns a C condition testing whether [x], read more than once, holds a
// [target]. [subject] is the static type of [x]: an interface value
// compares its descriptor or looks for an interface's method table, and an
// AnyHashable compares the descriptor of the value it holds. A generic
// type without arguments compares the family of the value's type.
func (g *gen) typeCheck(x string, subject, target types.Type) string {
	if subject == types.AnyHashable {
		if a, ok := target.(*types.AnyInstance); ok {
			return fmt.Sprintf("(VX_AH_DESC(%s)->ty->family == %s)", x, family(a))
		}
		g.hdesc(target) // the box type a cast reads
		return fmt.Sprintf("(VX_AH_DESC(%s)->ty->id == %s)", x, typeID(canonical(target)))
	}
	desc := fmt.Sprintf("(*(const vx_desc *const *)(%s))", x)
	switch t := target.(type) {
	case *types.Struct:
		return fmt.Sprintf("(%s == &desc_%s)", desc, structIdent(t))
	case *types.Enum:
		return fmt.Sprintf("(%s == &desc_%s)", desc, enumName(t))
	case *types.Interface:
		return fmt.Sprintf("(%s->itabs[%d] != NULL)", desc, t.Index)
	case *types.AnyInstance:
		return fmt.Sprintf("(%s->ty->family == %s)", desc, family(t))
	}
	panic("type test for " + target.String())
}

// Returns C code for [x], a value of [subject] that holds a [target],
// as a [target].
func castTo(x string, subject, target types.Type) string {
	if subject == types.AnyHashable {
		return fmt.Sprintf("(((ah_%s *)%s)->v)", mangle(target), x)
	}
	return fmt.Sprintf("((%s)%s)", ctype(target), x)
}

// Returns C code for `x is T` or `x as? T`.
func (g *gen) typeTest(e *ast.TypeTest) string {
	target := g.info.TypeTests[e]
	subject := g.info.Types[e.X]
	if o, ok := subject.(*types.Optional); ok {
		return g.optionalTypeTest(e, o, target)
	}
	v := g.temp()
	if !e.Cast {
		return fmt.Sprintf("({ void *%s = %s; %s; })", v, g.expr(e.X), g.typeCheck(v, subject, target))
	}
	o := g.optOf(e)
	return fmt.Sprintf("({ void *%s = %s; %s ? %s : (%s){0}; })",
		v, g.expr(e.X), g.typeCheck(v, subject, target), wrapOpt(o, castTo(v, subject, target)), ctype(o))
}

// Returns C code for a type test on an optional interface value or
// AnyHashable, which fails when the value is nil.
func (g *gen) optionalTypeTest(e *ast.TypeTest, o *types.Optional, target types.Type) string {
	x, v := g.temp(), g.temp()
	check := fmt.Sprintf("(%s && ({ void *%s = %s; %s; }))", present(o, x), v, unwrap(o, x), g.typeCheck(v, o.Elem, target))
	if !e.Cast {
		return fmt.Sprintf("({ %s %s = %s; %s; })", ctype(o), x, g.expr(e.X), check)
	}
	r := g.optOf(e)
	return fmt.Sprintf("({ %s %s = %s; %s ? %s : (%s){0}; })",
		ctype(o), x, g.expr(e.X), check, wrapOpt(r, castTo(unwrap(o, x), o.Elem, target)), ctype(r))
}
