package codegen

import (
	"fmt"

	"github.com/vex-language/vex-lang/compiler/types"
)

// Returns C code for `freeze(x)` at [line], giving [x], a value of [t],
// after freezing the list, map or set it is or holds as an optional.
func (g *gen) freeze(t types.Type, x string, line int) string {
	switch t := t.(type) {
	case *types.List:
		return fmt.Sprintf("vx_list_freeze_at(%s, %d)", x, line)
	case *types.Map, *types.Set:
		return "vx_map_freeze(" + x + ")"
	case *types.Optional:
		if !freezes(t.Elem) {
			return x
		}
		o := g.temp()
		return fmt.Sprintf("({ %s = %s; if (%s) (void)%s; %s; })", decl(t, o), x, present(t, o), g.freeze(t.Elem, unwrap(t, o), line), o)
	}
	return x
}

// Reports whether freezing a value of [t] can do anything.
func freezes(t types.Type) bool {
	switch t := t.(type) {
	case *types.List, *types.Map, *types.Set:
		return true
	case *types.Optional:
		return freezes(t.Elem)
	}
	return false
}
