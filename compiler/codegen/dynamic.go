package codegen

import (
	"fmt"
	"strings"

	"github.com/vex-language/vex-lang/compiler/types"
)

// Dynamic types. A `Type` value points to a type's `vx_tyinfo`, which
// holds its name and an id hashed from its fully qualified name with type
// arguments, so the same type has the same id in every build, and a
// library loaded again keeps the ids of its types. Types compare and hash
// by id. Descriptors of interface values point to the tyinfo of their
// type, and so do those of AnyHashable boxes. The instances of a generic
// type share a family id, hashed from its qualified name, which `x is
// Name` without type arguments compares.
//
// An AnyHashable is a pointer to a box holding its value after a pointer
// to the value type's `vx_hdesc`, whose functions compare, hash and print
// the value through a pointer to it.

// The state of the type identities written so far.
type dynTypes struct {
	// The tyinfo of each type needed, by mangled name.
	infos map[string]types.Type

	// Whether the tyinfos have been written, after which none can be
	// added.
	written bool
}

// Writes the C type of type identities, which records and optionals
// holding a `Type` need before the other dynamic types.
func (g *gen) tyinfoType() {
	g.line("typedef struct { vx_str name; uint64_t id, family; } vx_tyinfo;")
}

// Writes the C types of descriptors and AnyHashable boxes, and the helpers
// that compare, hash and print them.
func (g *gen) dynamicTypes(n int) {
	g.line("typedef struct { void (*wr)(vx_buf *, void *); const vx_tyinfo *ty; void *const *itabs[%d]; } vx_desc;", n)
	g.line("typedef struct { const vx_tyinfo *ty; bool (*eq)(void *, void *); uint64_t (*hash)(void *); " +
		"void (*wr)(vx_buf *, void *); vx_str (*show)(void *); } vx_hdesc;")
	g.line("#define VX_AH_DESC(p) (*(const vx_hdesc *const *)(p))")
	g.line("#define VX_AH_VALUE(p) ((void *)((char *)(p) + sizeof(void *)))")
	g.line("static inline bool vx_ty_eq(const vx_tyinfo *a, const vx_tyinfo *b) { return a->id == b->id; }")
	g.line("static inline bool vx_ah_eq(void *a, void *b) { return a == b || (vx_ty_eq(VX_AH_DESC(a)->ty, VX_AH_DESC(b)->ty) && VX_AH_DESC(a)->eq(VX_AH_VALUE(a), VX_AH_VALUE(b))); }")
	g.line("static inline uint64_t vx_ah_hash(void *a) { return vx_hash_add(VX_AH_DESC(a)->ty->id, VX_AH_DESC(a)->hash(VX_AH_VALUE(a))); }")
	g.line("static inline void vx_ah_wr(vx_buf *b, void *a) { VX_AH_DESC(a)->wr(b, VX_AH_VALUE(a)); }")
	g.line("static inline vx_str vx_ah_repr(void *a) { vx_buf b = {0}; vx_ah_wr(&b, a); return vx_buf_done(&b); }")
	g.line("static inline vx_str vx_ah_show(void *a) { return VX_AH_DESC(a)->show(VX_AH_VALUE(a)); }")
	g.line("static inline bool vx_fn_same(vx_fn a, vx_fn b) { return a.fn == b.fn && a.env == b.env; }")
}

// Writes the tyinfos needed so far, together with those of every type
// that has a descriptor.
func (g *gen) writeTypeInfos() {
	for _, s := range g.info.Structs {
		if len(s.Interfaces) > 0 {
			g.tyinfo(s)
		}
	}
	for _, e := range g.info.Enums {
		if len(e.Interfaces) > 0 {
			g.tyinfo(e)
		}
	}
	g.dyn.written = true
	for _, m := range sortedKeys(g.dyn.infos) {
		t := g.dyn.infos[m]
		g.line("static const vx_tyinfo ty_%s = { VX_LIT(%s), %s, %s };", m, cQuote(typeName(t)), typeID(canonical(t)), typeID(familyName(t)))
	}
}

// Returns the C constant of the id hashed from [name], a type's canonical
// name, with FNV-1a; 0 for no name.
func typeID(name string) string {
	if name == "" {
		return "0"
	}
	h := uint64(0xcbf29ce484222325)
	for i := 0; i < len(name); i++ {
		h ^= uint64(name[i])
		h *= 0x100000001b3
	}
	if h == 0 {
		h = 1
	}
	return fmt.Sprintf("0x%016xULL", h)
}

// Returns the name of [m] in canonical names: its import path, or `main`
// for the root module.
func modulePath(m *types.Module) string {
	if m == nil || m.Path == "" {
		return "main"
	}
	return m.Path
}

// Returns the fully qualified name of [t], with the canonical names of
// its type arguments, such as `ui.ForEach<main.Item, int>`.
func canonical(t types.Type) string {
	inst := func(m *types.Module, base string, args []types.Type) string {
		s := modulePath(m) + "." + base
		if args == nil {
			return s
		}
		var parts []string
		for _, a := range args {
			parts = append(parts, canonical(a))
		}
		return s + "<" + strings.Join(parts, ", ") + ">"
	}
	switch t := t.(type) {
	case *types.Struct:
		if t.Args != nil {
			return inst(t.Module, t.Base, t.Args)
		}
		return inst(t.Module, t.Name, nil)
	case *types.Enum:
		if t.Args != nil {
			return inst(t.Module, t.Base, t.Args)
		}
		return inst(t.Module, t.Name, nil)
	case *types.Interface:
		if t.Args != nil {
			return inst(t.Module, t.Base, t.Args)
		}
		return inst(t.Module, t.Name, nil)
	case *types.List:
		return "[" + canonical(t.Elem) + "]"
	case *types.Set:
		return "Set<" + canonical(t.Elem) + ">"
	case *types.Map:
		return "[" + canonical(t.Key) + ": " + canonical(t.Value) + "]"
	case *types.Optional:
		return canonical(t.Elem) + "?"
	}
	return t.String()
}

// Returns the qualified name of the generic type [t] is an instance of,
// or "" if it isn't one.
func familyName(t types.Type) string {
	switch t := t.(type) {
	case *types.Struct:
		if t.Args != nil {
			return modulePath(t.Module) + "." + t.Base
		}
	case *types.Enum:
		if t.Args != nil {
			return modulePath(t.Module) + "." + t.Base
		}
	}
	return ""
}

// Returns the name a `Type` value of [t] prints: the type as written, with
// its type arguments.
func typeName(t types.Type) string {
	args := func(base string, ts []types.Type) string {
		var parts []string
		for _, a := range ts {
			parts = append(parts, typeName(a))
		}
		return base + "<" + strings.Join(parts, ", ") + ">"
	}
	switch t := t.(type) {
	case *types.Struct:
		if t.Args != nil {
			return args(t.Base, t.Args)
		}
		return t.Name
	case *types.Enum:
		if t.Args != nil {
			return args(t.Base, t.Args)
		}
		return t.Name
	}
	return t.String()
}

// Returns C code for the address of [t]'s tyinfo, and makes sure it is
// written.
func (g *gen) tyinfo(t types.Type) string {
	m := mangle(t)
	if g.dyn.infos == nil {
		g.dyn.infos = map[string]types.Type{}
	}
	if _, ok := g.dyn.infos[m]; !ok {
		if g.dyn.written {
			panic("codegen: tyinfo of " + t.String() + " needed after they were written")
		}
		g.dyn.infos[m] = t
	}
	return "&ty_" + m
}

// Returns C code for the `Type` of [x], a value of static type [t]:
// interface values and AnyHashables carry it, and any other value's is
// its static type.
func (g *gen) runtimeType(t types.Type, x string) string {
	switch {
	case t == types.AnyHashable:
		return fmt.Sprintf("(VX_AH_DESC(%s)->ty)", x)
	case isIface(t):
		return fmt.Sprintf("((*(const vx_desc *const *)(%s))->ty)", x)
	}
	return fmt.Sprintf("({ (void)(%s); %s; })", x, g.tyinfo(t))
}

func isIface(t types.Type) bool {
	_, ok := t.(*types.Interface)
	return ok
}

// Returns the name of the `vx_hdesc` of values of [t] in AnyHashable
// boxes, writing it, its box type and its functions the first time.
func (g *gen) hdesc(t types.Type) string {
	m := mangle(t)
	name := "hd_" + m
	if g.codecs[name] {
		return name
	}
	g.codecs[name] = true
	ty := g.tyinfo(t)
	ct := ctype(t)
	val := fmt.Sprintf("(*(%s *)v)", ct)
	b := &g.codecDefs
	fmt.Fprintf(b, "typedef struct { const vx_hdesc *d; %s; } ah_%s;\n", decl(t, "v"), m)
	fmt.Fprintf(b, "#define VXPM_ah_%s %s\n", m, structLayout("ah_"+m, cFields([]string{"const vx_hdesc *d;", decl(t, "v") + ";"})))
	fmt.Fprintf(b, "static bool ahe_%s(void *a, void *b) { return %s; }\n", m, g.eq(t, fmt.Sprintf("(*(%s *)a)", ct), fmt.Sprintf("(*(%s *)b)", ct)))
	fmt.Fprintf(b, "static uint64_t ahh_%s(void *v) { return %s; }\n", m, g.hashOf(t, val))
	fmt.Fprintf(b, "static void ahw_%s(vx_buf *b, void *v) { %s }\n", m, write(t, "b", val))
	fmt.Fprintf(b, "static vx_str ahs_%s(void *v) { return %s; }\n", m, show(t, val))
	fmt.Fprintf(b, "static const vx_hdesc %s = { %s, ahe_%s, ahh_%s, ahw_%s, ahs_%s };\n", name, ty, m, m, m, m)
	return name
}

// Returns C code boxing [x], a hashable value of [t], as an AnyHashable.
func (g *gen) toAnyHashable(t types.Type, x string) string {
	d := g.hdesc(t)
	m := mangle(t)
	v, o := g.temp(), g.temp()
	return fmt.Sprintf("({ %s = %s; ah_%s *%s = vx_alloc_obj(sizeof(ah_%s), VXPM_ah_%s); %s->d = &%s; %s->v = %s; (void *)%s; })",
		decl(t, v), x, m, o, m, m, o, d, o, v, o)
}

// Returns the C constant of the family id of the generic type [a].
func family(a *types.AnyInstance) string { return typeID(familyName(a.Template())) }
