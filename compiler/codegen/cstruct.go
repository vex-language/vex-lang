package codegen

import (
	"fmt"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Returns the C name of the C layout of extern struct [s].
func cStructName(s *types.Struct) string { return "C_" + structIdent(s) }

// Returns the extern structs of the program, each after those it holds.
func externStructs(info *types.Info) []*types.Struct {
	var out []*types.Struct
	done := map[*types.Struct]bool{}
	var visit func(s *types.Struct)
	visit = func(s *types.Struct) {
		if done[s] {
			return
		}
		done[s] = true
		for _, f := range externFields(s) {
			if inner := heldStruct(f); inner != nil {
				visit(inner)
			}
		}
		out = append(out, s)
	}
	for _, s := range info.Structs {
		if types.IsExternStruct(s) {
			visit(s)
		}
	}
	return out
}

// Returns the fields of extern struct or union [s] that C lays out.
func externFields(s *types.Struct) []*types.Field {
	if s.Decl.Union {
		return s.Members
	}
	return s.Fields
}

// Returns the extern struct that field [f] of an extern struct holds,
// directly or in a fixed-size array, or nil.
func heldStruct(f *types.Field) *types.Struct {
	t := f.Type
	for l, ok := t.(*types.List); ok; l, ok = t.(*types.List) {
		t = l.Elem
	}
	if s, ok := t.(*types.Struct); ok && types.IsExternStruct(s) {
		return s
	}
	return nil
}

// Returns the C type of a field of type [t] with layout [l], or of its
// array elements.
func cFieldType(t types.Type, l *types.CLayout) string {
	for l.Len > 0 {
		t, l = t.(*types.List).Elem, l.Elem
	}
	switch {
	case l.Number != "":
		return l.Number
	case types.IsExternStruct(t):
		return cStructName(t.(*types.Struct))
	}
	return externType(t, "")
}

// Writes the C layouts of the extern structs and unions, and declares the
// functions converting them, and extern enums, to and from Vex values.
func (g *gen) externLayouts(info *types.Info) {
	for _, s := range externStructs(info) {
		kind := "struct"
		if s.Decl.Union {
			kind = "union"
		}
		g.line("typedef %s {", kind)
		for _, f := range externFields(s) {
			if f.C != nil {
				g.line("    %s f_%s%s;", cFieldType(f.Type, f.C), f.Name, f.C.Suffix())
			}
		}
		g.line("} %s;", cStructName(s))
		g.line("static inline %s vx_to_c_%s(%s *v);", cStructName(s), structIdent(s), structName(s))
		g.line("static inline %s *vx_from_c_%s(%s c);", structName(s), structIdent(s), cStructName(s))
	}
	for _, e := range info.Enums {
		if types.IsExternEnum(e) {
			g.line("static inline %s vx_to_c_%s(%s *v);", e.CRaw, enumIdent(e), enumName(e))
			g.line("static inline %s *vx_from_c_%s(int64_t v, bool nil);", enumName(e), enumIdent(e))
		}
	}
}

// Writes the functions converting extern enum [e] to and from its C
// value. A value that is no case gives NULL when [nil] is set, and
// otherwise stops the program.
func (g *gen) externEnumConverters(e *types.Enum) {
	id, en := enumIdent(e), enumName(e)
	g.line("")
	g.line("static inline %s vx_to_c_%s(%s *v) {", e.CRaw, id, en)
	g.line("    switch (v->tag) {")
	for _, cs := range e.Cases {
		g.line("    case %d: return (%s)%s;", cs.Index, e.CRaw, rawLit(cs.Raw))
	}
	g.line("    }")
	g.line("    return 0;")
	g.line("}")
	g.line("")
	g.line("static inline %s *vx_from_c_%s(int64_t v, bool nil) {", en, id)
	g.line("    switch (v) {")
	for _, cs := range e.Cases {
		g.line("    case %s: return %s();", rawLit(cs.Raw), caseFunc(cs))
	}
	g.line("    }")
	g.line("    if (!nil) vx_fail(vx_top ? vx_top->line : 0, \"C gave %%lld, which is no case of %s\", (long long)v);", e.Name)
	g.line("    return NULL;")
	g.line("}")
}

// Writes the getter or setter [f] of a field of an extern union, which
// reads or writes the C union the Vex struct holds.
func (g *gen) unionAccessor(f *types.Func) {
	m := f.Member
	dst := "self->u.f_" + m.Name
	g.line("")
	g.line("static %s {", g.signature(f, false))
	if f.Decl.Accessor == ast.Getter {
		g.line("    return %s;", fromCField(dst, m.Type, m.C, 0))
	} else {
		if m.C.Len > 0 {
			g.line("    memset(&%s, 0, sizeof %s);", dst, dst)
		}
		g.toCField("    ", dst, "v_value", m.Type, m.C, 0)
	}
	g.line("}")
}

// Writes the functions converting extern struct [s] to and from its C
// layout. Values cross by copy, as C passes structs.
func (g *gen) externConverters(s *types.Struct) {
	id, cs, vs := structIdent(s), cStructName(s), structName(s)
	if s.Decl.Union {
		g.line("")
		g.line("static inline %s vx_to_c_%s(%s *v) { return v->u; }", cs, id, vs)
		g.line("")
		g.line("static inline %s *vx_from_c_%s(%s c) {", vs, id, cs)
		g.line("    %s *o = vx_alloc_obj(sizeof(%s), VXPM_%s);", vs, vs, vs)
		if len(s.Interfaces) > 0 {
			g.line("    o->vx_t = &desc_%s;", id)
		}
		g.line("    o->u = c;")
		g.line("    return o;")
		g.line("}")
		return
	}
	g.line("")
	g.line("static inline %s vx_to_c_%s(%s *v) {", cs, id, vs)
	g.line("    %s c;", cs)
	g.line("    memset(&c, 0, sizeof c);")
	for _, f := range s.Fields {
		if f.C != nil {
			g.toCField("    ", "c.f_"+f.Name, "v->f_"+f.Name, f.Type, f.C, 0)
		}
	}
	g.line("    return c;")
	g.line("}")
	g.line("")
	g.line("static inline %s *vx_from_c_%s(%s c) {", vs, id, cs)
	// The fields are made before the struct, so storing them needs no
	// write barrier.
	for _, f := range s.Fields {
		if f.C != nil {
			g.line("    %s = %s;", decl(f.Type, "f_"+f.Name), fromCField("c.f_"+f.Name, f.Type, f.C, 0))
		}
	}
	g.line("    %s *o = vx_alloc_obj(sizeof(%s), VXPM_%s);", vs, vs, vs)
	if len(s.Interfaces) > 0 {
		g.line("    o->vx_t = &desc_%s;", id)
	}
	for _, f := range s.Fields {
		if f.C != nil {
			g.line("    o->f_%s = f_%s;", f.Name, f.Name)
		}
	}
	g.line("    return o;")
	g.line("}")
}

// Writes statements storing the Vex value [src] of type [t] in the C
// field [dst] with layout [l]. A list fills an array as a C initializer
// does: items past its length are left out, and missing ones stay zero.
func (g *gen) toCField(ind, dst, src string, t types.Type, l *types.CLayout, depth int) {
	if l.Len > 0 {
		elem := t.(*types.List).Elem
		ls, n, i := fmt.Sprintf("l%d", depth), fmt.Sprintf("n%d", depth), fmt.Sprintf("i%d", depth)
		g.line("%s{", ind)
		g.line("%s    vx_list *%s = %s;", ind, ls, src)
		g.line("%s    int64_t %s = %s->len < %d ? %s->len : %d;", ind, n, ls, l.Len, ls, l.Len)
		g.line("%s    for (int64_t %s = 0; %s < %s; %s++) {", ind, i, i, n, i)
		g.toCField(ind+"        ", dst+"["+i+"]", fmt.Sprintf("((%s *)%s->data)[%s]", ctype(elem), ls, i), elem, l.Elem, depth+1)
		g.line("%s    }", ind)
		g.line("%s}", ind)
		return
	}
	switch {
	case types.IsExternStruct(t):
		src = fmt.Sprintf("vx_to_c_%s(%s)", structIdent(t.(*types.Struct)), src)
	case l.Number != "":
		src = "(" + l.Number + ")" + src
	default:
		src = toC(t, src)
	}
	g.line("%s%s = %s;", ind, dst, src)
}

// Returns C code giving the C field [src] with layout [l] as a Vex value
// of type [t]. An array becomes a new list.
func fromCField(src string, t types.Type, l *types.CLayout, depth int) string {
	if l.Len > 0 {
		elem := t.(*types.List).Elem
		tmp, i := fmt.Sprintf("t%d", depth), fmt.Sprintf("i%d", depth)
		item := fromCField(src+"["+i+"]", elem, l.Elem, depth+1)
		return fmt.Sprintf("({ %s; for (int64_t %s = 0; %s < %d; %s++) %s[%s] = %s; %s; })",
			decl(elem, fmt.Sprintf("%s[%d]", tmp, l.Len)), i, i, l.Len, i, tmp, i, item, newList(elem, fmt.Sprint(l.Len), "0", tmp))
	}
	if types.IsExternStruct(t) {
		return fmt.Sprintf("vx_from_c_%s(%s)", structIdent(t.(*types.Struct)), src)
	}
	return fromC(t, src)
}
