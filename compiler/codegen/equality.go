package codegen

import (
	"fmt"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Equality and hashing. Simple values compare inline; structs, enums with
// values, records, lists, maps and optionals call a function generated the
// first time it is needed, so recursive types work.

// Returns a C condition telling whether [a] and [b], two values of [t], are
// equal.
func (g *gen) eq(t types.Type, a, b string) string {
	if u := wrapped(t); u != nil && t.(*types.Struct).Operator("==") == nil {
		return g.eq(u, a, b)
	}
	switch t := t.(type) {
	case *types.Enum:
		if f := t.Operator("=="); f != nil {
			return fmt.Sprintf("%s(%s, %s)", funcName(f), a, b)
		}
		if t.Simple() {
			return fmt.Sprintf("((%s)->tag == (%s)->tag)", a, b)
		}
	case *types.Handle, *types.Pointer:
		return fmt.Sprintf("(%s == %s)", a, b)
	case *types.Interface:
		return fmt.Sprintf("((void *)(%s) == (void *)(%s))", a, b)
	case *types.FuncType:
		return fmt.Sprintf("vx_fn_same(%s, %s)", a, b)
	case *types.Struct:
		if f := t.Operator("=="); f != nil {
			return fmt.Sprintf("%s(%s, %s)", funcName(f), a, b)
		}
		if t.IdentityEq() {
			return fmt.Sprintf("((void *)(%s) == (void *)(%s))", a, b)
		}
	}
	switch t {
	case types.String:
		return fmt.Sprintf("vx_str_eq(%s, %s)", a, b)
	case types.Int, types.Float, types.Bool:
		return fmt.Sprintf("(%s == %s)", a, b)
	case types.Range:
		return fmt.Sprintf("vx_range_eq(%s, %s)", a, b)
	case types.Bytes:
		return fmt.Sprintf("vx_bytes_eq(%s, %s)", a, b)
	case types.TypeType:
		return fmt.Sprintf("vx_ty_eq(%s, %s)", a, b)
	case types.AnyHashable:
		return fmt.Sprintf("vx_ah_eq(%s, %s)", a, b)
	}
	return fmt.Sprintf("%s(%s, %s)", g.eqFunc(t), a, b)
}

// Reports whether == on values of [t] needs more than C's ==.
func needsEqFunc(t types.Type) bool {
	switch t := t.(type) {
	case *types.Struct, *types.Record, *types.List, *types.Map, *types.Set, *types.Optional:
		return true
	case *types.Enum:
		return !t.Simple()
	}
	return t == types.Range || t == types.Bytes || t == types.AnyHashable || t == types.TypeType
}

// Returns the name of the generated function comparing two values of [t].
func (g *gen) eqFunc(t types.Type) string {
	name := "eq_" + mangle(t)
	if g.codecs[name] {
		return name
	}
	g.codecs[name] = true
	ct := ctype(t)
	fmt.Fprintf(&g.codecDecls, "VX_FN bool %s(%s a, %s b);\n", name, ct, ct)
	var body string
	switch t := t.(type) {
	case *types.Struct:
		parts := []string{"a == b"}
		if t.ByValue() {
			parts = nil
		}
		if types.IsExternUnion(t) {
			parts = append(parts, "memcmp(&a->u, &b->u, sizeof a->u) == 0")
		}
		var fields []string
		for _, f := range t.Fields {
			fields = append(fields, g.eq(f.Type, fieldRef(t, "a", f.Name), fieldRef(t, "b", f.Name)))
		}
		switch {
		case len(fields) > 0:
			parts = append(parts, "("+strings.Join(fields, " && ")+")")
		case !types.IsExternUnion(t):
			parts = append(parts, "true")
		}
		body = "return " + strings.Join(parts, " || ") + ";"
	case *types.Enum:
		var cases strings.Builder
		for _, cs := range t.Cases {
			if len(cs.Fields) == 0 {
				continue
			}
			var fields []string
			for _, f := range cs.Fields {
				x := fmt.Sprintf("u.c_%s.f_%s", cs.Name, f.Name)
				fields = append(fields, g.eq(f.Type, "a->"+x, "b->"+x))
			}
			fmt.Fprintf(&cases, "case %d: return %s; ", cs.Index, strings.Join(fields, " && "))
		}
		body = fmt.Sprintf("if (a == b) return true; if (a->tag != b->tag) return false; switch (a->tag) { %s} return true;", cases.String())
	case *types.Record:
		var fields []string
		for i, f := range t.FieldTypes() {
			x := recordFields(t)[i]
			fields = append(fields, g.eq(f, "a."+x, "b."+x))
		}
		body = "return " + strings.Join(fields, " && ") + ";"
	case *types.List:
		e := ctype(t.Elem)
		body = fmt.Sprintf("if (a == b) return true; if (a->len != b->len) return false; "+
			"for (int64_t i = 0; i < a->len; i++) if (!%s) return false; return true;",
			g.eq(t.Elem, fmt.Sprintf("((%s*)a->data)[i]", e), fmt.Sprintf("((%s*)b->data)[i]", e)))
	case *types.Map:
		v := ctype(t.Value)
		body = fmt.Sprintf("if (a == b) return true; if (a->len != b->len) return false; vx_map_iter it = vx_map_iter_new(a); "+
			"for (char *e; (e = vx_map_next(a, &it));) { %s *w = vx_map_find(b, e + VX_MAP_KEY); if (!w || !%s) return false; } return true;",
			v, g.eq(t.Value, fmt.Sprintf("*(%s*)(e + a->voff)", v), "*w"))
	case *types.Set:
		body = "return vx_set_eq(a, b);"
	case *types.Optional:
		body = fmt.Sprintf("bool x = %s, y = %s; return x == y && (!x || %s);",
			present(t, "a"), present(t, "b"), g.eq(t.Elem, unwrap(t, "a"), unwrap(t, "b")))
	default:
		panic("no equality for " + t.String())
	}
	fmt.Fprintf(&g.codecDefs, "VX_FN bool %s(%s a, %s b) { %s }\n", name, ct, ct, body)
	return name
}

// Returns C code for the 64-bit hash of [x], a value of [t]. Values that
// [gen.eq] calls equal hash the same.
func (g *gen) hashOf(t types.Type, x string) string {
	switch t := t.(type) {
	case *types.Enum:
		if m := t.HashMethod(); m != nil {
			return fmt.Sprintf("vx_mix((uint64_t)%s)", g.memberCall(m, t, x))
		}
		if t.Simple() {
			return fmt.Sprintf("vx_mix((uint64_t)(%s)->tag)", x)
		}
	case *types.Struct:
		if m := t.HashMethod(); m != nil {
			return fmt.Sprintf("vx_mix((uint64_t)%s)", g.memberCall(m, t, x))
		}
		if u := t.Underlying(); u != nil {
			return g.hashOf(u, x)
		}
		if t.IdentityEq() {
			return fmt.Sprintf("vx_mix((uint64_t)(uintptr_t)(%s))", x)
		}
	case *types.Interface:
		// Objects never move, so an address hashes the same for life.
		return fmt.Sprintf("vx_mix((uint64_t)(uintptr_t)(%s))", x)
	}
	switch t {
	case types.Int, types.Bool:
		return fmt.Sprintf("vx_mix((uint64_t)(%s))", x)
	case types.Float:
		return fmt.Sprintf("vx_hash_float(%s)", x)
	case types.String:
		return fmt.Sprintf("({ vx_str hs = %s; vx_hash_bytes(hs.ptr, hs.len); })", x)
	case types.Bytes:
		return fmt.Sprintf("({ vx_list *hb = %s; vx_hash_bytes(hb->data, hb->len); })", x)
	case types.TypeType:
		return fmt.Sprintf("((%s)->id)", x)
	case types.AnyHashable:
		return fmt.Sprintf("vx_ah_hash(%s)", x)
	}
	return fmt.Sprintf("%s(%s)", g.hashFunc(t), x)
}

// Returns the name of the generated function hashing a struct, enum,
// record or optional of [t] from its parts.
func (g *gen) hashFunc(t types.Type) string {
	name := "hash_" + mangle(t)
	if g.codecs[name] {
		return name
	}
	g.codecs[name] = true
	ct := ctype(t)
	fmt.Fprintf(&g.codecDecls, "VX_FN uint64_t %s(%s v);\n", name, ct)
	var b strings.Builder
	add := func(ft types.Type, x string) { fmt.Fprintf(&b, "h = vx_hash_add(h, %s); ", g.hashOf(ft, x)) }
	switch t := t.(type) {
	case *types.Struct:
		if types.IsExternUnion(t) {
			b.WriteString("h = vx_hash_add(h, vx_hash_bytes((const char *)&v->u, sizeof v->u)); ")
		}
		for _, f := range t.Fields {
			add(f.Type, fieldRef(t, "v", f.Name))
		}
	case *types.Enum:
		b.WriteString("h = vx_hash_add(h, (uint64_t)v->tag); switch (v->tag) { ")
		for _, cs := range t.Cases {
			if len(cs.Fields) == 0 {
				continue
			}
			fmt.Fprintf(&b, "case %d: ", cs.Index)
			for _, f := range cs.Fields {
				add(f.Type, fmt.Sprintf("v->u.c_%s.f_%s", cs.Name, f.Name))
			}
			b.WriteString("break; ")
		}
		b.WriteString("} ")
	case *types.Record:
		for i, f := range t.FieldTypes() {
			add(f, "v."+recordFields(t)[i])
		}
	case *types.Optional:
		// nil hashes apart from every value, which mixes in a marker first.
		fmt.Fprintf(&g.codecDefs, "VX_FN uint64_t %s(%s v) { return %s ? vx_hash_add(0x9e3779b97f4a7c15ULL, %s) : 0x243f6a8885a308d3ULL; }\n",
			name, ct, present(t, "v"), g.hashOf(t.Elem, unwrap(t, "v")))
		return name
	default:
		panic("no hash for " + t.String())
	}
	fmt.Fprintf(&g.codecDefs, "VX_FN uint64_t %s(%s v) { uint64_t h = 0x243f6a8885a308d3ULL; %sreturn h; }\n", name, ct, b.String())
	return name
}

// Returns C code for a new, empty map of type [m]. Keys other than ints,
// bools, strings and simple enums hash and compare through generated
// functions.
func (g *gen) newMap(m *types.Map) string {
	return g.newTable(m.Key, "sizeof("+ctype(m.Value)+"), "+layoutOf(m.Value))
}

// Returns C code for a new, empty map with keys of type [key] and values
// [value], written as their size and layout.
func (g *gen) newTable(key types.Type, value string) string {
	if kind := keyKind(key); kind != "" {
		return fmt.Sprintf("vx_map_new(%s, sizeof(%s), %s, %s)", kind, ctype(key), layoutOf(key), value)
	}
	// The key's slot is read-only, not what a boxed key points to, so
	// const follows the C type.
	k := ctype(key)
	id := mangle(key)
	if !g.codecs["khash_"+id] {
		g.codecs["khash_"+id] = true
		fmt.Fprintf(&g.codecDefs, "VX_FN uint64_t khash_%s(const void *k) { return %s; }\n", id, g.hashOf(key, fmt.Sprintf("(*(%s const *)k)", k)))
		fmt.Fprintf(&g.codecDefs, "VX_FN bool keq_%s(const void *a, const void *b) { return %s; }\n", id,
			g.eq(key, fmt.Sprintf("(*(%s const *)a)", k), fmt.Sprintf("(*(%s const *)b)", k)))
	}
	return fmt.Sprintf("vx_map_new_custom(khash_%s, keq_%s, sizeof(%s), %s, %s)", id, id, k, layoutOf(key), value)
}

// Returns C code for `hash(a, b, ...)` over the arguments [cs] of types [ts].
func (g *gen) hashCall(ts []types.Type, cs []string) string {
	var b strings.Builder
	b.WriteString("({ uint64_t h = 0x243f6a8885a308d3ULL; ")
	for i, c := range cs {
		fmt.Fprintf(&b, "h = vx_hash_add(h, %s); ", g.hashOf(ts[i], c))
	}
	b.WriteString("(int64_t)h; })")
	return b.String()
}

// Returns C code for `===` (when [cmp] is "==") or `!==` of [x] and [y],
// the C values of the sides of [e]. Two nil optionals are identical.
func (g *gen) identity(e *ast.BinaryExpr, cmp, x, y string) string {
	xt, yt := g.sideType(e.X), g.sideType(e.Y)
	xo, xOpt := xt.(*types.Optional)
	yo, yOpt := yt.(*types.Optional)
	elem := xt
	if xOpt {
		elem = xo.Elem
	}
	same := func(a, b string) string {
		if _, ok := elem.(*types.FuncType); ok {
			return fmt.Sprintf("vx_fn_same(%s, %s)", a, b)
		}
		return fmt.Sprintf("((void *)(%s) == (void *)(%s))", a, b)
	}
	not := map[string]string{"!=": "!"}[cmp]
	if !xOpt && !yOpt {
		return "(" + not + same(x, y) + ")"
	}
	a, b := g.temp(), g.temp()
	has := func(o *types.Optional, opt bool, v string) (string, string) {
		if !opt {
			return "true", v
		}
		return present(o, v), unwrap(o, v)
	}
	ha, va := has(xo, xOpt, a)
	hb, vb := has(yo, yOpt, b)
	return fmt.Sprintf("({ %s = %s; %s = %s; %s(%s == %s && (!%s || %s)); })",
		decl(xt, a), x, decl(yt, b), y, not, ha, hb, ha, same(va, vb))
}
