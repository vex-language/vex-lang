package codegen

import (
	"fmt"

	"github.com/vex-language/vex-lang/compiler/types"
)

// Returns C code for `w.get()` of [w], a weak reference held in [x]: its
// value as an optional, nil once it is gone.
func (g *gen) weakGet(w *types.Weak, x string) string {
	o := &types.Optional{Elem: w.Elem}
	if nullable(o) {
		return fmt.Sprintf("((%s)vx_weak_get(%s))", ctype(o), x)
	}
	p := g.temp()
	return fmt.Sprintf("({ %s = vx_weak_get(%s); %s != NULL ? %s : (%s){0}; })", decl(w.Elem, p), x, p, wrapOpt(o, p), ctype(o))
}
