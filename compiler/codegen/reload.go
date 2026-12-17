package codegen

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Snapshots for hot reload (`vex:runtime/reload`). Each type gets a snp_
// function writing its values and a rst_ function reading them back, both
// generated on first use, so any type works without deriving anything.
// Every object is tagged with its type's shape: a fingerprint of the
// type's qualified name and, through every type it reaches, field names,
// order and types, enum cases and type arguments, worked out here at
// compile time so two builds of the same program agree.

// Generates `reload.shapeOf<T>()`, `reload.snapshot(x)` or
// `reload.restore<T>(bytes)`.
func (g *gen) reloadCall(e *ast.CallExpr, c *types.Call) string {
	t := c.TypeArg
	if !g.info.Debug {
		// A release build keeps no writers or readers: shapes are 0 and
		// snapshot and restore give nil, after evaluating their argument.
		switch c.Builtin {
		case "reload.shapeOf":
			return "((int64_t)0)"
		case "reload.snapshot":
			opt := &types.Optional{Elem: types.Bytes}
			return fmt.Sprintf("({ (void)(%s); (%s){0}; })", g.expr(c.Args[0]), ctype(opt))
		}
		opt := &types.Optional{Elem: t}
		return fmt.Sprintf("({ (void)(%s); (%s){0}; })", g.expr(c.Args[0]), ctype(opt))
	}
	shape := shapeConst(t)
	switch c.Builtin {
	case "reload.shapeOf":
		return "((int64_t)" + shape + ")"
	case "reload.snapshot":
		x := g.convert(t, g.info.Types[c.Args[0]], g.expr(c.Args[0]))
		v, s, b := g.temp(), g.temp(), g.temp()
		opt := &types.Optional{Elem: types.Bytes}
		return fmt.Sprintf("({ %s = %s; vx_snp %s = {0}; vx_snp_begin(&%s, %s); snp_%s(&%s, %s); vx_list *%s = vx_snp_done(&%s); %s ? %s : (%s){0}; })",
			decl(t, v), x, s, s, shape, g.snapshotter(t), s, v, b, s, b, wrapOpt(opt, b), ctype(opt))
	}
	opt := &types.Optional{Elem: t}
	b, r, res, v := g.temp(), g.temp(), g.temp(), g.temp()
	return fmt.Sprintf("({ vx_list *%s = %s; vx_rst %s = {0}; %s = {0}; if (vx_rst_begin(&%s, %s, %s)) { %s = rst_%s(&%s); if (vx_rst_done(&%s)) %s = %s; } else free(%s.shapes); %s; })",
		b, g.expr(c.Args[0]), r, decl(opt, res), r, b, shape, decl(t, v), g.snapshotter(t), r, r, res, wrapOpt(opt, v), r, res)
}

// Returns the mangled name of [t], making sure its snp_ and rst_
// functions are generated.
func (g *gen) snapshotter(t types.Type) string {
	m := mangle(t)
	key := "snp_" + m
	if g.codecs[key] {
		return m
	}
	g.codecs[key] = true
	ct := ctype(t)
	fmt.Fprintf(&g.codecDecls, "VX_FN void snp_%s(vx_snp *s, %s);\n", m, decl(t, "v"))
	fmt.Fprintf(&g.codecDecls, "VX_FN %s rst_%s(vx_rst *r);\n", ct, m)
	var snp, rst strings.Builder
	shape := shapeConst(t)
	refuse := func() {
		snp.WriteString("(void)v; s->fail = true;")
		fmt.Fprintf(&rst, "r->fail = true; return (%s){0};", ct)
	}
	snp.WriteString("if (s->fail) return; ")
	switch t := t.(type) {
	case *types.Optional:
		e := g.snapshotter(t.Elem)
		fmt.Fprintf(&snp, "bool has = %s; vx_snp_u8(s, has); if (has) snp_%s(s, %s);", present(t, "v"), e, unwrap(t, "v"))
		fmt.Fprintf(&rst, "%s o = {0}; if (vx_rst_bool(r)) { %s = rst_%s(r); if (!r->fail) o = %s; } return o;", ct, decl(t.Elem, "x"), e, wrapOpt(t, "x"))
	case *types.List:
		e := g.snapshotter(t.Elem)
		fmt.Fprintf(&snp, "if (vx_snp_ref(s, v, %s)) return; vx_snp_u64(s, (uint64_t)v->len); "+
			"for (int64_t i = 0; i < v->len && !s->fail; i++) snp_%s(s, ((%s *)v->data)[i]);", shape, e, ctype(t.Elem))
		fmt.Fprintf(&rst, "bool fresh; vx_list *o = vx_rst_ref(r, %s, &fresh); if (!fresh) return o; int64_t n = vx_rst_count(r, %d); "+
			"o = %s; vx_rst_obj(r, o, %s); "+
			"for (int64_t i = 0; i < n && !r->fail; i++) { %s = rst_%s(r); %s; } return o;",
			shape, minSize(t.Elem), newList(t.Elem, "0", "n", "NULL"), shape, decl(t.Elem, "x"), e, push(t.Elem, "o", "x"))
	case *types.Set:
		e := g.snapshotter(t.Elem)
		fmt.Fprintf(&snp, "if (vx_snp_ref(s, v, %s)) return; vx_snp_u64(s, (uint64_t)v->len); vx_map_iter it = vx_map_iter_new(v); "+
			"for (char *en; !s->fail && (en = vx_map_next(v, &it));) snp_%s(s, *(%s *)(en + VX_MAP_KEY));", shape, e, ctype(t.Elem))
		fmt.Fprintf(&rst, "bool fresh; vx_map *o = vx_rst_ref(r, %s, &fresh); if (!fresh) return o; int64_t n = vx_rst_count(r, %d); "+
			"o = %s; vx_rst_obj(r, o, %s); "+
			"for (int64_t i = 0; i < n && !r->fail; i++) { %s = rst_%s(r); if (!r->fail) vx_map_set(o, &k); } return o;",
			shape, minSize(t.Elem), g.newSet(t), shape, decl(t.Elem, "k"), e)
	case *types.Map:
		k, x := g.snapshotter(t.Key), g.snapshotter(t.Value)
		fmt.Fprintf(&snp, "if (vx_snp_ref(s, v, %s)) return; vx_snp_u64(s, (uint64_t)v->len); vx_map_iter it = vx_map_iter_new(v); "+
			"for (char *en; !s->fail && (en = vx_map_next(v, &it));) { snp_%s(s, *(%s *)(en + VX_MAP_KEY)); snp_%s(s, *(%s *)(en + v->voff)); }",
			shape, k, ctype(t.Key), x, ctype(t.Value))
		fmt.Fprintf(&rst, "bool fresh; vx_map *o = vx_rst_ref(r, %s, &fresh); if (!fresh) return o; int64_t n = vx_rst_count(r, %d); "+
			"o = %s; vx_rst_obj(r, o, %s); "+
			"for (int64_t i = 0; i < n && !r->fail; i++) { %s = rst_%s(r); %s = rst_%s(r); if (!r->fail) *(%s *)vx_map_set(o, &k) = x; } return o;",
			shape, minSize(t.Key)+minSize(t.Value), g.newMap(t), shape, decl(t.Key, "k"), k, decl(t.Value, "x"), x, ctype(t.Value))
	case *types.Record:
		fmt.Fprintf(&rst, "%s o = {0};", ct)
		for i, ft := range t.FieldTypes() {
			c, f := g.snapshotter(ft), recordFields(t)[i]
			fmt.Fprintf(&snp, " snp_%s(s, v.%s);", c, f)
			fmt.Fprintf(&rst, " o.%s = rst_%s(r);", f, c)
		}
		rst.WriteString(" return o;")
	case *types.Struct:
		if u := t.Underlying(); u != nil {
			c := g.snapshotter(u)
			fmt.Fprintf(&snp, "snp_%s(s, v);", c)
			fmt.Fprintf(&rst, "return rst_%s(r);", c)
			break
		}
		if types.IsExternStruct(t) || types.IsExternUnion(t) {
			refuse()
			break
		}
		name := structName(t)
		if t.ByValue() {
			fmt.Fprintf(&rst, "%s o = {0};", name)
			for _, f := range t.Fields {
				c := g.snapshotter(f.Type)
				fmt.Fprintf(&snp, " snp_%s(s, v.f_%s);", c, f.Name)
				fmt.Fprintf(&rst, " o.f_%s = rst_%s(r);", f.Name, c)
			}
			// Debug-only fields aren't in snapshots or shapes; a restored
			// value gets their defaults.
			for i, v := range g.debugDefaults(t) {
				fmt.Fprintf(&rst, " o.f_%s = %s;", t.DebugFields[i].Name, v)
			}
			rst.WriteString(" return o;")
			break
		}
		fmt.Fprintf(&snp, "if (vx_snp_ref(s, v, %s)) return;", shape)
		fmt.Fprintf(&rst, "bool fresh; %s *o = vx_rst_ref(r, %s, &fresh); if (!fresh) return o; o = vx_alloc_obj(sizeof(%s), VXPM_%s); ", name, shape, name, name)
		if len(t.Interfaces) > 0 {
			fmt.Fprintf(&rst, "o->vx_t = &desc_%s; ", structIdent(t))
		}
		fmt.Fprintf(&rst, "vx_rst_obj(r, o, %s);", shape)
		for _, f := range t.Fields {
			c := g.snapshotter(f.Type)
			fmt.Fprintf(&snp, " snp_%s(s, v->f_%s);", c, f.Name)
			fmt.Fprintf(&rst, " %s", heapStore("o", "o->f_"+f.Name, "rst_"+c+"(r)", false))
		}
		for i, v := range g.debugDefaults(t) {
			fmt.Fprintf(&rst, " %s", heapStore("o", "o->f_"+t.DebugFields[i].Name, v, false))
		}
		rst.WriteString(" return o;")
	case *types.Enum:
		if types.IsExternEnum(t) {
			refuse()
			break
		}
		name := enumName(t)
		fmt.Fprintf(&snp, "if (vx_snp_ref(s, v, %s)) return; vx_snp_u64(s, (uint64_t)v->tag); switch (v->tag) {", shape)
		// A case without values reads back as its static object.
		fmt.Fprintf(&rst, "bool fresh; %s *o = vx_rst_ref(r, %s, &fresh); if (!fresh) return o; uint64_t tag = vx_rst_u64(r); if (r->fail || tag >= %d) { r->fail = true; return NULL; } switch (tag) {", name, shape, len(t.Cases))
		for _, cs := range t.Cases {
			if len(cs.Fields) == 0 {
				fmt.Fprintf(&rst, " case %d: o = %s(); vx_rst_obj(r, o, %s); return o;", cs.Index, caseFunc(cs), shape)
			}
		}
		fmt.Fprintf(&rst, " } o = vx_alloc_obj(sizeof(%s), VXPM_%s); ", name, name)
		if len(t.Interfaces) > 0 {
			fmt.Fprintf(&rst, "o->vx_t = &desc_%s; ", name)
		}
		fmt.Fprintf(&rst, "vx_rst_obj(r, o, %s); o->tag = (int32_t)tag; switch (o->tag) {", shape)
		for _, cs := range t.Cases {
			if len(cs.Fields) == 0 {
				continue
			}
			fmt.Fprintf(&snp, " case %d:", cs.Index)
			fmt.Fprintf(&rst, " case %d:", cs.Index)
			for _, f := range cs.Fields {
				c := g.snapshotter(f.Type)
				fmt.Fprintf(&snp, " snp_%s(s, v->u.c_%s.f_%s);", c, cs.Name, f.Name)
				fmt.Fprintf(&rst, " %s", heapStore("o", "o->u.c_"+cs.Name+".f_"+f.Name, "rst_"+c+"(r)", false))
			}
			snp.WriteString(" break;")
			rst.WriteString(" break;")
		}
		snp.WriteString(" }")
		rst.WriteString(" } return o;")
	case *types.Interface:
		// The value's own type comes first, as its shape, since only the
		// running program knows it.
		snp.WriteString("const vx_desc *d = *(const vx_desc *const *)v;")
		rst.WriteString("uint64_t k = vx_rst_u64(r); if (r->fail) return NULL;")
		for _, im := range g.implementers(t) {
			c, k := g.snapshotter(im.t), shapeConst(im.t)
			fmt.Fprintf(&snp, " if (d == &desc_%s) { vx_snp_u64(s, %s); snp_%s(s, (%s)v); return; }", im.desc, k, c, ctype(im.t))
			fmt.Fprintf(&rst, " if (k == %s) return rst_%s(r);", k, c)
		}
		snp.WriteString(" s->fail = true;")
		rst.WriteString(" r->fail = true; return NULL;")
	default:
		switch t {
		case types.Int:
			snp.WriteString("vx_snp_u64(s, (uint64_t)v);")
			rst.WriteString("return (int64_t)vx_rst_u64(r);")
		case types.Float:
			snp.WriteString("vx_snp_f64(s, v);")
			rst.WriteString("return vx_rst_f64(r);")
		case types.Bool:
			snp.WriteString("vx_snp_u8(s, v);")
			rst.WriteString("return vx_rst_bool(r);")
		case types.String:
			snp.WriteString("vx_snp_str(s, v);")
			rst.WriteString("return vx_rst_str(r);")
		case types.Range:
			snp.WriteString("vx_snp_u64(s, (uint64_t)v.first); vx_snp_u64(s, (uint64_t)v.step); vx_snp_u64(s, (uint64_t)v.start); " +
				"vx_snp_u64(s, (uint64_t)v.end); vx_snp_u64(s, v.n); vx_snp_u8(s, v.incl); vx_snp_u8(s, v.whole);")
			rst.WriteString("vx_range o; o.first = (int64_t)vx_rst_u64(r); o.step = (int64_t)vx_rst_u64(r); o.start = (int64_t)vx_rst_u64(r); " +
				"o.end = (int64_t)vx_rst_u64(r); o.n = vx_rst_u64(r); o.incl = vx_rst_bool(r); o.whole = vx_rst_bool(r); return o;")
		case types.Bytes:
			fmt.Fprintf(&snp, "if (vx_snp_ref(s, v, %s)) return; vx_snp_u64(s, (uint64_t)v->len); vx_enc_put(&s->e, v->data, (size_t)v->len);", shape)
			fmt.Fprintf(&rst, "bool fresh; vx_list *o = vx_rst_ref(r, %s, &fresh); if (!fresh) return o; int64_t n = vx_rst_count(r, 1); "+
				"o = vx_bytes_new(n, n > 0 ? r->p : NULL); r->p += n; vx_rst_obj(r, o, %s); return o;", shape, shape)
		default:
			// Functions, futures, tasks, channels, streams, C handles and
			// pointers, type identities and AnyHashable boxes stay in the
			// runtime that made them.
			refuse()
		}
	}
	fmt.Fprintf(&g.codecDefs, "VX_FN void snp_%s(vx_snp *s, %s) { %s }\n", m, decl(t, "v"), snp.String())
	fmt.Fprintf(&g.codecDefs, "VX_FN %s rst_%s(vx_rst *r) { %s }\n", ct, m, rst.String())
	return m
}

// A struct or enum that implements an interface, with the suffix of its
// descriptor's name.
type snapImpl struct {
	t    types.Type
	desc string
}

// Returns the types whose values an interface value of [i] can hold.
func (g *gen) implementers(i *types.Interface) []snapImpl {
	var out []snapImpl
	for _, s := range g.info.Structs {
		if slices.Contains(s.Interfaces, i) {
			out = append(out, snapImpl{s, structIdent(s)})
		}
	}
	for _, e := range g.info.Enums {
		if slices.Contains(e.Interfaces, i) {
			out = append(out, snapImpl{e, enumName(e)})
		}
	}
	return out
}

// Returns the fewest bytes a snapshot of a value of [t] takes, which
// bounds the counts a restore believes.
func minSize(t types.Type) int {
	switch t := t.(type) {
	case *types.Optional:
		return 1
	case *types.Record:
		n := 0
		for _, f := range t.FieldTypes() {
			n += minSize(f)
		}
		return n
	case *types.Struct:
		if u := t.Underlying(); u != nil {
			return minSize(u)
		}
		if types.IsExternStruct(t) || types.IsExternUnion(t) {
			return 0
		}
		if t.ByValue() {
			n := 0
			for _, f := range t.Fields {
				n += minSize(f.Type)
			}
			return n
		}
		return 8
	case *types.List, *types.Map, *types.Set, *types.Interface:
		return 8
	case *types.Enum:
		if types.IsExternEnum(t) {
			return 0
		}
		return 8
	}
	switch t {
	case types.Int, types.Float, types.String, types.Bytes:
		return 8
	case types.Bool:
		return 1
	case types.Range:
		return 42
	}
	return 0
}

// Returns the C constant of the shape of [t].
func shapeConst(t types.Type) string { return fmt.Sprintf("0x%016xULL", Shape(t)) }

// Returns the shape of [t]: FNV-1a of [t] as written with qualified names,
// followed by the declaration of every struct, enum and interface it
// reaches, sorted by name. Reaching types by name keeps cycles finite,
// and listing what each declares makes any change to a field's name, type
// or place, or to an enum's cases, change the shape of every type that
// reaches it.
func Shape(t types.Type) uint64 {
	named := map[string]string{}
	var reach func(t types.Type)
	reach = func(t types.Type) {
		var b strings.Builder
		var parts []types.Type
		switch t := t.(type) {
		case *types.Optional:
			reach(t.Elem)
			return
		case *types.List:
			reach(t.Elem)
			return
		case *types.Set:
			reach(t.Elem)
			return
		case *types.Map:
			reach(t.Key)
			reach(t.Value)
			return
		case *types.Record:
			for _, f := range t.FieldTypes() {
				reach(f)
			}
			return
		case *types.Struct:
			name := canonical(t)
			if _, ok := named[name]; ok {
				return
			}
			named[name] = ""
			switch {
			case t.Underlying() != nil:
				fmt.Fprintf(&b, "extension type %s(%s)", name, shapeRef(t.Underlying()))
				parts = append(parts, t.Underlying())
			case types.IsExternStruct(t) || types.IsExternUnion(t):
				fmt.Fprintf(&b, "extern %s", name)
			default:
				fmt.Fprintf(&b, "struct %s {", name)
				for _, f := range t.Fields {
					fmt.Fprintf(&b, " %s: %s;", f.Name, shapeRef(f.Type))
					parts = append(parts, f.Type)
				}
				b.WriteString(" }")
			}
			named[name] = b.String()
		case *types.Enum:
			name := canonical(t)
			if _, ok := named[name]; ok {
				return
			}
			named[name] = ""
			fmt.Fprintf(&b, "enum %s {", name)
			if types.IsExternEnum(t) {
				b.WriteString(" extern")
			}
			for _, cs := range t.Cases {
				fmt.Fprintf(&b, " case %s(", cs.Name)
				for _, f := range cs.Fields {
					fmt.Fprintf(&b, "%s: %s, ", f.Name, shapeRef(f.Type))
					parts = append(parts, f.Type)
				}
				b.WriteString(");")
			}
			b.WriteString(" }")
			named[name] = b.String()
		case *types.Interface:
			named[canonical(t)] = "interface " + canonical(t)
		}
		for _, p := range parts {
			reach(p)
		}
	}
	reach(t)
	names := make([]string, 0, len(named))
	for n := range named {
		names = append(names, n)
	}
	sort.Strings(names)
	text := "shape " + shapeRef(t)
	for _, n := range names {
		text += "\n" + named[n]
	}
	h := uint64(0xcbf29ce484222325)
	for i := 0; i < len(text); i++ {
		h ^= uint64(text[i])
		h *= 0x100000001b3
	}
	return h
}

// Returns [t] as written in shapes: named types by their qualified names.
func shapeRef(t types.Type) string {
	switch t := t.(type) {
	case *types.Struct, *types.Enum, *types.Interface:
		return canonical(t)
	case *types.Optional:
		return shapeRef(t.Elem) + "?"
	case *types.List:
		return "[" + shapeRef(t.Elem) + "]"
	case *types.Set:
		return "Set<" + shapeRef(t.Elem) + ">"
	case *types.Map:
		return "[" + shapeRef(t.Key) + ": " + shapeRef(t.Value) + "]"
	case *types.Record:
		var parts []string
		for i, f := range t.FieldTypes() {
			parts = append(parts, t.FieldNames()[i]+": "+shapeRef(f))
		}
		return "(" + strings.Join(parts, ", ") + ")"
	}
	return t.String()
}
