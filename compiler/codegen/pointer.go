package codegen

import (
	"fmt"

	"github.com/vex-language/vex-lang/compiler/types"
)

// A `Pointer<T>` is a C pointer to its element type, such as `int32_t *`,
// so indexing and offsets compile to C's own pointer arithmetic.

// Returns C code calling the method of pointer [p] that [c] names, on the
// receiver and arguments [cs].
func pointerMember(c *types.Call, p *types.Pointer, cs []string, line int) string {
	switch c.Builtin {
	case "offset":
		return fmt.Sprintf("(%s + %s)", cs[0], cs[1])
	case "free":
		return "free(" + cs[0] + ")"
	case "copyString":
		return fmt.Sprintf("vx_str_from_c((const char *)%s)", cs[0])
	case "borrowString":
		return fmt.Sprintf("vx_str_borrow((const char *)%s)", cs[0])
	}
	return fmt.Sprintf("vx_ptr_bytes(%s, %s, %d)", cs[0], cs[1], line)
}

// Returns C code giving element [i] of pointer [p], whose C code is [x],
// as Vex reads it.
func pointerAt(p *types.Pointer, x, i string) string {
	if p.Handle != nil {
		return fromC(p.Elem, x+"["+i+"]")
	}
	return fmt.Sprintf("((%s)%s[%s])", ctype(p.Elem), x, i)
}
