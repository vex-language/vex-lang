package codegen

import (
	"fmt"
	"sort"
	"strings"

	"github.com/vex-language/vex-lang/compiler/types"
)

// What a debugger needs to show the functions and values of a program in
// Vex terms, filled in by [GenerateWith] when [Options.Debug] is set.
type DebugInfo struct {
	// The functions of the program by C name, such as `m4Cart_add`.
	Funcs map[string]*DebugFunc
}

// A function or closure of the program.
type DebugFunc struct {
	// The name stack traces show, such as `Cart.add` or `closure in main`.
	Name string

	// The parameters and local variables, in no particular order.
	Vars []DebugVar
}

// A variable of a [DebugFunc].
type DebugVar struct {
	// The name in the Vex source.
	Name string
	Type types.Type

	// C code reading the variable, such as `v_total` or `(*v_count)`.
	Expr string

	// The C variable [Expr] starts from, whose scope is the variable's.
	Root string

	// The line of the declaration; a local holds its value only after it.
	Line int

	// Whether the variable holds its value from the start of the function:
	// a parameter, `self` or a captured variable.
	Param bool
}

// A value inside another one, such as a field of a struct.
type DebugMember struct {
	Name string
	Expr string
	Type types.Type
}

// Returns C code that gives [x], a value of type [t], as Vex shows it in
// a list: a `vx_str`, with strings quoted. A type whose values all show
// the same, such as a function type, gives that text as [fixed] instead.
func DebugRepr(t types.Type, x string) (expr, fixed string) {
	switch t.(type) {
	case *types.FuncType, *types.Future, *types.Channel, *types.Weak, *types.Stream:
		return "", "<" + t.String() + ">"
	}
	return repr(t, x), ""
}

// Returns the fields of [x], a value of type [t], or nil when it has none
// a debugger can show apart.
func DebugFields(t types.Type, x string) []DebugMember {
	switch t := t.(type) {
	case *types.Struct:
		if t.Underlying() != nil {
			return nil
		}
		var out []DebugMember
		for _, f := range t.Fields {
			out = append(out, DebugMember{f.Name, fieldRef(t, "("+x+")", f.Name), f.Type})
		}
		return out
	case *types.Optional:
		return DebugFields(t.Elem, unwrap(t, x))
	}
	return nil
}

// Returns [x] read as a list, when it is one of type [t] or an optional
// one that holds a value, along with the type of its elements.
func DebugList(t types.Type, x string) (list string, elem types.Type, ok bool) {
	if o, isOpt := t.(*types.Optional); isOpt {
		return DebugList(o.Elem, unwrap(o, x))
	}
	l, isList := t.(*types.List)
	if !isList {
		return "", nil, false
	}
	return x, l.Elem, true
}

// Returns C code giving the length of [list], a list as [DebugList]
// returns it.
func DebugLen(list string) string { return "(" + list + ")->len" }

// Returns C code giving element [i] of [list], a list with elements of
// type [elem].
func DebugElem(elem types.Type, list string, i int) string {
	return fmt.Sprintf("((%s*)(%s)->data)[%d]", ctype(elem), list, i)
}

// Records the variables of the function or closure just generated, named
// [cname] in C and [name] in stack traces.
func (g *gen) recordDebug(cname, name string) {
	if g.debug == nil {
		return
	}
	fn := &DebugFunc{Name: name}
	for v, expr := range g.vals {
		root := rootIdent(expr)
		if root == "" || v.Name == "" || v.Name == "_" || v.Kind == types.FuncVar {
			continue
		}
		line := 0
		if v.Decl != nil {
			line = v.Decl.Pos().Line
		}
		param := v.Kind == types.ParamVar || v.Kind == types.SelfVar || root == "_env"
		fn.Vars = append(fn.Vars, DebugVar{Name: v.Name, Type: v.Type, Expr: expr, Root: root, Line: line, Param: param})
	}
	sort.Slice(fn.Vars, func(i, j int) bool { return fn.Vars[i].Expr < fn.Vars[j].Expr })
	g.debug.Funcs[cname] = fn
}

// Returns the C variable [expr] reads from, as in `v_x` for `(*v_x)` or
// `_env` for `(*_env->c0)`, or "" when it reads more than a variable.
func rootIdent(expr string) string {
	s := strings.TrimPrefix(strings.TrimPrefix(expr, "("), "*")
	end := 0
	for end < len(s) && (s[end] == '_' || s[end] >= 'a' && s[end] <= 'z' || s[end] >= 'A' && s[end] <= 'Z' || end > 0 && s[end] >= '0' && s[end] <= '9') {
		end++
	}
	if end == 0 {
		return ""
	}
	rest := s[end:]
	if strings.HasPrefix(expr, "(*") {
		if !strings.HasSuffix(rest, ")") {
			return ""
		}
		rest = rest[:len(rest)-1]
	}
	switch {
	case rest == "":
	case strings.HasPrefix(rest, "->c") && strings.TrimLeft(rest[3:], "0123456789") == "":
	default:
		return ""
	}
	return s[:end]
}

// Writes a table of the functions that show values, so the C compiler
// keeps them for a debugger to call even when the program doesn't.
func (g *gen) keepReprs() {
	if g.debug == nil {
		return
	}
	fns := []string{"vx_int_str", "vx_float_str", "vx_bool_str", "vx_str_quote", "vx_range_str", "vx_bytes_str", "vx_handle_str"}
	for _, name := range g.reprNames() {
		fns = append(fns, "repr_"+name)
	}
	g.line("")
	g.line("__attribute__((used)) static void *const vx_debug_keep[] = {")
	for _, f := range fns {
		g.line("    (void *)%s,", f)
	}
	g.line("};")
}
