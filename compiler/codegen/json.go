package codegen

import (
	"fmt"
	"strings"

	"github.com/vex-language/vex-lang/compiler/types"
)

// Returns the `Json` and `JsonError` enums of the JSON module.
func (g *gen) jsonTypes() (*types.Enum, *types.Enum) {
	if g.json == nil {
		for _, e := range g.info.Enums {
			if e.Module != nil && e.Module.Path == "vex:json" {
				switch e.Name {
				case "Json":
					g.json = e
				case "JsonError":
					g.jsonErr = e
				}
			}
		}
	}
	return g.json, g.jsonErr
}

// Returns the C type of a `Json` value.
func (g *gen) jsonType() string {
	j, _ := g.jsonTypes()
	return enumName(j) + " *"
}

// Returns the tag of the `Json` case [name].
func (g *gen) jsonTag(name string) int {
	j, _ := g.jsonTypes()
	return j.Case(name).Index
}

// Returns C code making the `Json` case [name] from [args].
func (g *gen) jsonCase(name string, args ...string) string {
	j, _ := g.jsonTypes()
	return caseFunc(j.Case(name)) + "(" + strings.Join(args, ", ") + ")"
}

// Returns C code for the `Json` value of [x], a value of [t].
func (g *gen) toJSON(t types.Type, x string) string {
	if u := wrapped(t); u != nil && ownEncode(t) == nil {
		return g.toJSON(u, x)
	}
	switch t {
	case types.Int:
		return g.jsonCase("integer", x)
	case types.Float:
		return g.jsonCase("number", x)
	case types.Bool:
		return g.jsonCase("boolean", x)
	case types.String:
		return g.jsonCase("text", x)
	case types.Bytes:
		return g.jsonCase("text", "vx_bytes_base64("+x+")")
	}
	if j, _ := g.jsonTypes(); t == types.Type(j) {
		return x
	}
	return g.toJSONFunc(t) + "(" + x + ")"
}

// Returns C code adding [value], a `Json`, to the object map [m] under the
// key [key], a C string literal.
func objectSet(jt, m, key, value string) string {
	return fmt.Sprintf("{ %s x = %s; vx_str k = VX_LIT(%s); *(%s*)vx_map_set(%s, &k) = x; } ", jt, value, key, jt, m)
}

func newObject(jt string) string {
	return fmt.Sprintf("vx_map_new(VX_KEY_STR, sizeof(vx_str), VX_PM_STR, sizeof(%s), 1)", jt)
}

// Returns the name of the generated function giving a value of [t] as a
// `Json`.
func (g *gen) toJSONFunc(t types.Type) string {
	name := "tojson_" + mangle(t)
	if g.codecs[name] {
		return name
	}
	g.codecs[name] = true
	jt := g.jsonType()
	fmt.Fprintf(&g.codecDecls, "VX_FN %s%s(%s);\n", jt, name, decl(t, "v"))
	var b strings.Builder
	if m := ownEncode(t); m != nil {
		fmt.Fprintf(&g.jsonDefs, "VX_FN %s%s(%s) { return %s; }\n", jt, name, decl(t, "v"), g.memberCall(m, t, "v"))
		return name
	}
	switch t := t.(type) {
	case *types.Optional:
		fmt.Fprintf(&b, "if (!%s) return %s; return %s;", present(t, "v"), g.jsonCase("null"), g.toJSON(t.Elem, unwrap(t, "v")))
	case *types.List:
		fmt.Fprintf(&b, "vx_list *l = vx_list_new(sizeof(%s), 1, 0, NULL); for (int64_t i = 0; i < v->len; i++) { %s x = %s; vx_list_push(l, &x); } return %s;",
			jt, jt, g.toJSON(t.Elem, fmt.Sprintf("((%s*)v->data)[i]", ctype(t.Elem))), g.jsonCase("list", "l"))
	case *types.Set:
		fmt.Fprintf(&b, "vx_list *l = vx_list_new(sizeof(%s), 1, 0, NULL); vx_map_iter it = vx_map_iter_new(v); for (char *e; (e = vx_map_next(v, &it));) { %s x = %s; vx_list_push(l, &x); } return %s;",
			jt, jt, g.toJSON(t.Elem, fmt.Sprintf("*(%s*)(e + VX_MAP_KEY)", ctype(t.Elem))), g.jsonCase("list", "l"))
	case *types.Map:
		fmt.Fprintf(&b, "vx_map *m = %s; vx_map_iter it = vx_map_iter_new(v); for (char *e; (e = vx_map_next(v, &it));) { %s x = %s; *(%s*)vx_map_set(m, e + VX_MAP_KEY) = x; } return %s;",
			newObject(jt), jt, g.toJSON(t.Value, fmt.Sprintf("*(%s*)(e + v->voff)", ctype(t.Value))), jt, g.jsonCase("object", "m"))
	case *types.Struct:
		fmt.Fprintf(&b, "vx_map *m = %s; ", newObject(jt))
		for _, f := range t.Fields {
			b.WriteString(objectSet(jt, "m", cQuote(f.Name), g.toJSON(f.Type, fieldRef(t, "v", f.Name))))
		}
		fmt.Fprintf(&b, "return %s;", g.jsonCase("object", "m"))
	case *types.Enum:
		if t.Raw != nil {
			fmt.Fprintf(&b, "return %s;", g.toJSON(t.Raw, g.rawValueFunc(t)+"(v)"))
			break
		}
		b.WriteString("switch (v->tag) { ")
		for _, cs := range t.Cases {
			if len(cs.Fields) == 0 {
				fmt.Fprintf(&b, "case %d: return %s; ", cs.Index, g.jsonCase("text", "VX_LIT("+cQuote(cs.Name)+")"))
				continue
			}
			fmt.Fprintf(&b, "case %d: { vx_map *f = %s; ", cs.Index, newObject(jt))
			for _, f := range cs.Fields {
				b.WriteString(objectSet(jt, "f", cQuote(f.Name), g.toJSON(f.Type, fmt.Sprintf("v->u.c_%s.f_%s", cs.Name, f.Name))))
			}
			fmt.Fprintf(&b, "vx_map *m = %s; ", newObject(jt))
			b.WriteString(objectSet(jt, "m", cQuote(cs.Name), g.jsonCase("object", "f")))
			fmt.Fprintf(&b, "return %s; } ", g.jsonCase("object", "m"))
		}
		fmt.Fprintf(&b, "} return %s;", g.jsonCase("null"))
	default:
		panic("codegen: no JSON form for " + t.String())
	}
	fmt.Fprintf(&g.jsonDefs, "VX_FN %s%s(%s) { %s }\n", jt, name, decl(t, "v"), b.String())
	return name
}

// Declares the helpers that make a `JsonError.mismatch` at a path, with a
// reason, or saying what was expected and what [j] holds instead.
func (g *gen) jsonFailHelpers() {
	if g.codecs["vx_jfail"] {
		return
	}
	g.codecs["vx_jfail"] = true
	_, je := g.jsonTypes()
	fmt.Fprintf(&g.codecDecls, "VX_FN void *vx_jfail(const vx_jpath *p, vx_str reason) { return %s(vx_json_path(p), reason); }\n", caseFunc(je.Case("mismatch")))
	fmt.Fprintf(&g.codecDecls, "VX_FN void *vx_jwant(const vx_jpath *p, const char *want, %sj) { return vx_jfail(p, vx_json_want(want, j->tag)); }\n", g.jsonType())
	mm := je.Case("mismatch")
	fmt.Fprintf(&g.codecDecls, "VX_FN void *vx_jwithin(const vx_jpath *p, void *err) { %s *e = err; "+
		"if (!p || e->tag != %d) return err; return %s(vx_json_join(vx_json_path(p), e->u.c_mismatch.f_path), e->u.c_mismatch.f_reason); }\n",
		enumName(je), mm.Index, caseFunc(mm))
}

// Returns the `encode` that [t] writes for itself, or nil.
func ownEncode(t types.Type) *types.Func {
	switch t := t.(type) {
	case *types.Struct:
		return t.EncodeMethod()
	case *types.Enum:
		return t.EncodeMethod()
	}
	return nil
}

// Returns the `decode` that [t] writes for itself, or nil.
func ownDecode(t types.Type) *types.Func {
	switch t := t.(type) {
	case *types.Struct:
		return t.DecodeMethod()
	case *types.Enum:
		return t.DecodeMethod()
	}
	return nil
}

// Returns the name of the generated function reading a value of [t] from
// a `Json`. It takes the path to the value for errors, and stores a
// `JsonError` in its last argument when the value doesn't fit.
func (g *gen) fromJSONFunc(t types.Type) string {
	if u := wrapped(t); u != nil && ownDecode(t) == nil {
		return g.fromJSONFunc(u)
	}
	name := "fromjson_" + mangle(t)
	if g.codecs[name] {
		return name
	}
	g.codecs[name] = true
	g.jsonFailHelpers()
	jt := g.jsonType()
	sig := fmt.Sprintf("VX_FN %s(%sj, const vx_jpath *p, void **vx_err)", decl(t, name), jt)
	fmt.Fprintf(&g.codecDecls, "%s;\n", sig)
	if j, _ := g.jsonTypes(); t == types.Type(j) {
		fmt.Fprintf(&g.jsonDefs, "%s { (void)p; (void)vx_err; return j; }\n", sig)
		return name
	}

	savedB, savedInd, savedTries, savedFrames, savedFrame := g.b, g.ind, g.tries, g.frames, g.frameName
	var b strings.Builder
	g.b, g.ind, g.tries, g.frames, g.frameName = &b, 0, nil, nil, ""
	defer func() {
		g.b, g.ind, g.tries, g.frames, g.frameName = savedB, savedInd, savedTries, savedFrames, savedFrame
	}()

	zero := "(" + ctype(t) + "){0}"
	want := func(desc string) {
		g.line("*vx_err = vx_jwant(p, %s, j);", cQuote(desc))
		g.line("return %s;", zero)
	}
	is := func(c string) string { return fmt.Sprintf("j->tag == %d", g.jsonTag(c)) }
	g.line("%s {", sig)
	g.ind++
	if m := ownDecode(t); m != nil {
		g.line("if (vx_json_dry) {")
		g.line("    %sbad = vx_json_dry->bad;", g.jsonType())
		jv, _ := g.jsonTypes()
		g.line("    if (bad && %s) *vx_err = vx_jwithin(p, vx_json_dry->bad_err);", g.eq(jv, "j", "bad"))
		g.line("    return %s;", zero)
		g.line("}")
		g.line("%s = %s(j, vx_err);", decl(t, "r"), funcName(m))
		g.line("if (*vx_err) *vx_err = vx_jwithin(p, *vx_err);")
		g.line("return r;")
		g.ind--
		g.line("}")
		g.jsonDefs.WriteString(b.String())
		return name
	}
	switch t := t.(type) {
	case *types.Optional:
		g.line("if (%s) return %s;", is("null"), zero)
		g.line("%s = %s(j, p, vx_err);", decl(t.Elem, "x"), g.fromJSONFunc(t.Elem))
		g.line("if (*vx_err) return %s;", zero)
		g.line("return %s;", wrapOpt(t, "x"))
	case *types.List:
		g.line("if (!(%s)) {", is("list"))
		g.ind++
		want("a list")
		g.ind--
		g.line("}")
		g.line("vx_list *src = j->u.c_list.f_items;")
		g.line("vx_list *l = vx_list_new(sizeof(%s), %s, 0, NULL);", ctype(t.Elem), layoutOf(t.Elem))
		g.line("for (int64_t i = 0; i < src->len; i++) {")
		g.line("    vx_jpath q = {p, {NULL, 0}, i};")
		g.line("    %s = %s(((%s*)src->data)[i], &q, vx_err);", decl(t.Elem, "x"), g.fromJSONFunc(t.Elem), jt)
		g.line("    if (*vx_err) return NULL;")
		g.line("    vx_list_push(l, &x);")
		g.line("}")
		g.line("return l;")
	case *types.Set:
		g.line("if (!(%s)) {", is("list"))
		g.ind++
		want("a list")
		g.ind--
		g.line("}")
		g.line("vx_list *src = j->u.c_list.f_items;")
		g.line("vx_map *s = %s;", g.newSet(t))
		g.line("for (int64_t i = 0; i < src->len; i++) {")
		g.line("    vx_jpath q = {p, {NULL, 0}, i};")
		g.line("    %s = %s(((%s*)src->data)[i], &q, vx_err);", decl(t.Elem, "x"), g.fromJSONFunc(t.Elem), jt)
		g.line("    if (*vx_err) return NULL;")
		g.line("    if (!vx_json_dry) vx_map_set(s, &x);")
		g.line("}")
		g.line("return s;")
	case *types.Map:
		g.line("if (!(%s)) {", is("object"))
		g.ind++
		want("an object")
		g.ind--
		g.line("}")
		g.line("vx_map *src = j->u.c_object.f_fields;")
		g.line("vx_map *m = vx_map_new(VX_KEY_STR, sizeof(vx_str), VX_PM_STR, sizeof(%s), %s);", ctype(t.Value), layoutOf(t.Value))
		g.line("vx_map_iter it = vx_map_iter_new(src);")
		g.line("for (char *e; (e = vx_map_next(src, &it));) {")
		g.line("    vx_jpath q = {p, *(vx_str *)(e + VX_MAP_KEY), -1};")
		g.line("    %s = %s(*(%s*)(e + src->voff), &q, vx_err);", decl(t.Value, "x"), g.fromJSONFunc(t.Value), jt)
		g.line("    if (*vx_err) return NULL;")
		g.line("    *(%s*)vx_map_set(m, e + VX_MAP_KEY) = x;", ctype(t.Value))
		g.line("}")
		g.line("return m;")
	case *types.Struct:
		g.line("if (!(%s)) {", is("object"))
		g.ind++
		want("an object")
		g.ind--
		g.line("}")
		g.line("vx_map *src = j->u.c_object.f_fields;")
		// The values are read before the struct is created, so that it is
		// written only while new, without a write barrier.
		var fields []*types.Field
		var args []string
		for _, f := range t.Fields {
			if !f.ByInit {
				fields = append(fields, f)
				args = append(args, "c.f_"+f.Name)
			}
		}
		if len(fields) > 0 {
			g.line("struct { %s } c;", fieldLocals(fields))
		} else {
			g.line("(void)src;")
		}
		g.jsonFields(fields, "src", "c.f_", zero)
		g.line("if (vx_json_dry) return %s;", zero)
		g.line("return new_%s(%s);", structName(t), strings.Join(append(args, g.debugDefaults(t)...), ", "))
	case *types.Enum:
		g.jsonEnum(t)
	default:
		switch t {
		case types.Int:
			g.line("if (%s) return j->u.c_integer.f_value;", is("integer"))
			g.line("if (%s && j->u.c_number.f_value == 0 && signbit(j->u.c_number.f_value)) return 0;", is("number"))
			g.line("if (%s && fabs(j->u.c_number.f_value) >= 9223372036854775808.0 && j->u.c_number.f_value == floor(j->u.c_number.f_value)) {", is("number"))
			g.line("    *vx_err = vx_jfail(p, VX_LIT(\"number is out of range for int\"));")
			g.line("    return 0;")
			g.line("}")
			want("an int")
		case types.Float:
			g.line("if (%s) {", is("number"))
			g.line("    if (isfinite(j->u.c_number.f_value)) return j->u.c_number.f_value;")
			g.line("    *vx_err = vx_jfail(p, VX_LIT(\"number is out of range for float\"));")
			g.line("    return 0;")
			g.line("}")
			g.line("if (%s) return (double)j->u.c_integer.f_value;", is("integer"))
			want("a number")
		case types.Bool:
			g.line("if (%s) return j->u.c_boolean.f_value;", is("boolean"))
			want("a bool")
		case types.String:
			g.line("if (%s) return j->u.c_text.f_value;", is("text"))
			want("a string")
		case types.Bytes:
			g.line("if (%s) {", is("text"))
			g.line("    vx_list *b = vx_bytes_from_base64(j->u.c_text.f_value);")
			g.line("    if (b) return b;")
			g.line("    *vx_err = vx_jfail(p, VX_LIT(\"expected base64 text\"));")
			g.line("    return NULL;")
			g.line("}")
			want("a base64 string")
		default:
			if jt, _ := g.jsonTypes(); t == types.Type(jt) {
				g.line("(void)p; (void)vx_err;")
				g.line("return j;")
				break
			}
			panic("codegen: no JSON form for " + t.String())
		}
	}
	g.ind--
	g.line("}")
	g.jsonDefs.WriteString(b.String())
	return name
}

// Writes the reading of [fields] from the object map [src] into
// [dst]+name, returning [zero] when one doesn't fit. A missing field takes
// its default, or nil when optional.
func (g *gen) jsonFields(fields []*types.Field, src, dst, zero string) {
	jt := g.jsonType()
	for _, f := range fields {
		g.line("{")
		g.ind++
		g.line("vx_str k = VX_LIT(%s);", cQuote(f.Name))
		g.line("vx_jpath q = {p, k, -1};")
		g.line("%s*w = vx_map_find(%s, &k);", jt, src)
		g.line("if (w) {")
		g.line("    %s%s = %s(*w, &q, vx_err);", dst, f.Name, g.fromJSONFunc(f.Type))
		g.line("    if (*vx_err) return %s;", zero)
		g.line("} else {")
		g.ind++
		_, opt := f.Type.(*types.Optional)
		switch {
		case f.Default != nil:
			g.line("if (vx_json_dry) %s%s = (%s){0};", dst, f.Name, ctype(f.Type))
			g.line("else %s%s = %s;", dst, f.Name, g.expr(f.Default))
		case opt:
			g.line("%s%s = (%s){0};", dst, f.Name, ctype(f.Type))
		default:
			g.line("*vx_err = vx_jfail(&q, VX_LIT(\"missing\"));")
			g.line("return %s;", zero)
		}
		g.ind--
		g.line("}")
		g.ind--
		g.line("}")
	}
}

// Writes the body reading the enum [t]: a case without values is its name
// as a string, and a case with values an object with one key, the case's
// name, holding an object of its values.
func (g *gen) jsonEnum(t *types.Enum) {
	jt := g.jsonType()
	text, object := g.jsonTag("text"), g.jsonTag("object")
	unknown := func(s string) {
		g.line("*vx_err = vx_jfail(p, vx_json_unknown_case(%s, %s));", s, cQuote(t.Name))
		g.line("return NULL;")
	}
	if t.Raw != nil {
		g.jsonRawEnum(t)
		return
	}
	g.line("if (j->tag == %d) {", text)
	g.ind++
	g.line("vx_str s = j->u.c_text.f_value;")
	for _, cs := range t.Cases {
		if len(cs.Fields) == 0 {
			g.line("if (vx_str_eq(s, VX_LIT(%s))) return %s();", cQuote(cs.Name), caseFunc(cs))
		}
	}
	unknown("s")
	g.ind--
	g.line("}")
	g.line("if (j->tag == %d && j->u.c_object.f_fields->len == 1) {", object)
	g.ind++
	g.line("vx_map *one = j->u.c_object.f_fields;")
	g.line("vx_map_iter it = vx_map_iter_new(one);")
	g.line("char *e = vx_map_next(one, &it);")
	g.line("vx_str s = *(vx_str *)(e + VX_MAP_KEY);")
	g.line("%sinner = *(%s*)(e + one->voff);", jt, jt)
	g.line("(void)inner;")
	for _, cs := range t.Cases {
		g.line("if (vx_str_eq(s, VX_LIT(%s))) {", cQuote(cs.Name))
		g.ind++
		if len(cs.Fields) == 0 {
			g.line("return %s();", caseFunc(cs))
		} else {
			g.line("vx_jpath at = {p, s, -1};")
			g.line("if (inner->tag != %d) {", object)
			g.line("    *vx_err = vx_jwant(&at, \"an object\", inner);")
			g.line("    return NULL;")
			g.line("}")
			g.line("vx_map *src = inner->u.c_object.f_fields;")
			g.line("struct { %s } c;", fieldLocals(cs.Fields))
			g.line("{")
			g.ind++
			g.line("const vx_jpath *p = &at;")
			g.jsonFields(cs.Fields, "src", "c.f_", "NULL")
			g.ind--
			g.line("}")
			var args []string
			for _, f := range cs.Fields {
				args = append(args, "c.f_"+f.Name)
			}
			g.line("return %s(%s);", caseFunc(cs), strings.Join(args, ", "))
		}
		g.ind--
		g.line("}")
	}
	unknown("s")
	g.ind--
	g.line("}")
	g.line("*vx_err = vx_jwant(p, %s, j);", cQuote("a case of "+t.Name))
	g.line("return NULL;")
}

// Writes the body reading the enum [t] with raw values, each case written
// as its raw value.
func (g *gen) jsonRawEnum(t *types.Enum) {
	from := g.fromRawFunc(t)
	if t.Raw == types.Int {
		g.line("if (j->tag == %d && j->u.c_number.f_value == 0 && signbit(j->u.c_number.f_value)) {", g.jsonTag("number"))
		g.line("    %s *c = %s(0);", enumName(t), from)
		g.line("    if (c) return c;")
		g.line("}")
		g.line("if (j->tag == %d) {", g.jsonTag("integer"))
		g.ind++
		g.line("%s *c = %s(j->u.c_integer.f_value);", enumName(t), from)
		g.line("if (c) return c;")
		g.line("*vx_err = vx_jfail(p, vx_str_concat(VX_LIT(%s), vx_int_str(j->u.c_integer.f_value)));", cQuote("no case of "+t.Name+" has raw value "))
	} else {
		g.line("if (j->tag == %d) {", g.jsonTag("text"))
		g.ind++
		g.line("%s *c = %s(j->u.c_text.f_value);", enumName(t), from)
		g.line("if (c) return c;")
		g.line("*vx_err = vx_jfail(p, vx_str_concat(VX_LIT(%s), vx_str_quote(j->u.c_text.f_value)));", cQuote("no case of "+t.Name+" has raw value "))
	}
	g.line("return NULL;")
	g.ind--
	g.line("}")
	g.line("*vx_err = vx_jwant(p, %s, j);", cQuote("a raw value of "+t.Name))
	g.line("return NULL;")
}

// Returns the C declarations of [fields], as struct members.
func fieldLocals(fields []*types.Field) string {
	var parts []string
	for _, f := range fields {
		parts = append(parts, decl(f.Type, "f_"+f.Name)+";")
	}
	return strings.Join(parts, " ")
}

// Runs [body], which writes a generated function with [gen.line], and
// returns what it wrote, keeping the state of the function being
// generated.
func (g *gen) codecBody(body func()) string {
	savedB, savedInd, savedTries, savedFrames, savedFrame := g.b, g.ind, g.tries, g.frames, g.frameName
	var b strings.Builder
	g.b, g.ind, g.tries, g.frames, g.frameName = &b, 0, nil, nil, ""
	defer func() {
		g.b, g.ind, g.tries, g.frames, g.frameName = savedB, savedInd, savedTries, savedFrames, savedFrame
	}()
	body()
	return b.String()
}

// Returns the name of the generated function decoding the JSON [text]
// into a value of [t], for `jsonRead`. It reads the text directly and
// only when that fails goes through a `Json` value, for the error.
func (g *gen) jsonDecodeFunc(t types.Type) string {
	name := "jsondec_" + mangle(t)
	if g.codecs[name] {
		return name
	}
	g.codecs[name] = true
	read, from := g.readJSONFunc(t), g.fromJSONFunc(t)
	j, je := g.jsonTypes()
	jt := g.jsonType()
	sig := fmt.Sprintf("VX_FN %s(vx_str text, void **vx_err)", decl(t, name))
	fmt.Fprintf(&g.codecDecls, "%s;\n", sig)
	g.jsonDefs.WriteString(g.codecBody(func() {
		g.line("%s {", sig)
		g.ind++
		g.line("vx_jd d = {text.ptr, text.ptr + text.len, 0};")
		g.line("%s;", decl(t, "r"))
		g.line("if (%s(&d, &r) && vx_jd_done(&d)) return r;", read)
		g.line("vx_jd e = {text.ptr, text.ptr + text.len, 0};")
		g.line("%sj;", jt)
		g.line("if (vx_json_scan(text) == 0) {")
		g.ind++
		g.line("if (!%s(&e, &j)) vx_json_fail(text.ptr, e.p - text.ptr, \"unexpected character\");", g.readJSONFunc(j))
		g.line("else {")
		g.ind++
		// The reading above may have run the type's own code, a `decode`
		// or a field's default, so the error is found without running it
		// again.
		g.line("if (d.ran) {")
		g.line("    vx_json_dry = &d;")
		g.line("    (void)%s(j, NULL, vx_err);", from)
		g.line("    vx_json_dry = NULL;")
		g.line("    if (*vx_err) return (%s){0};", ctype(t))
		g.line("}")
		g.line("return %s(j, NULL, vx_err);", from)
		g.ind--
		g.line("}")
		g.ind--
		g.line("}")
		g.line("*vx_err = %s(vx_json_error(), vx_json_error_line(), vx_json_error_column());", caseFunc(je.Case("syntax")))
		g.line("return (%s){0};", ctype(t))
		g.ind--
		g.line("}")
	}))
	return name
}

// Returns the name of the generated function writing a value of [t] as
// JSON text, for `jsonText`.
func (g *gen) jsonEncodeFunc(t types.Type) string {
	name := "jsonenc_" + mangle(t)
	if g.codecs[name] {
		return name
	}
	g.codecs[name] = true
	write := g.writeJSONFunc(t)
	sig := fmt.Sprintf("VX_FN vx_str %s(%s, int64_t indent)", name, decl(t, "v"))
	fmt.Fprintf(&g.codecDecls, "%s;\n", sig)
	fmt.Fprintf(&g.jsonDefs, "%s { vx_jw w = {NULL, 0, 0, indent}; %s(&w, v, 0); return vx_jw_finish(&w); }\n", sig, write)
	return name
}

// Returns the name of the generated function reading a value of [t] from
// a [vx_jd] cursor into its last argument. It returns false when the text
// isn't valid JSON or doesn't fit [t], without saying why.
func (g *gen) readJSONFunc(t types.Type) string {
	if u := wrapped(t); u != nil && ownDecode(t) == nil {
		return g.readJSONFunc(u)
	}
	name := "jsonrd_" + mangle(t)
	if g.codecs[name] {
		return name
	}
	g.codecs[name] = true
	sig := fmt.Sprintf("VX_FN bool %s(vx_jd *d, %s)", name, decl(t, "*out"))
	fmt.Fprintf(&g.codecDecls, "%s;\n", sig)
	body := g.codecBody(func() {
		g.line("%s {", sig)
		g.ind++
		g.readJSONBody(t)
		g.ind--
		g.line("}")
	})
	g.jsonDefs.WriteString(body)
	return name
}

// Writes the body of the function [readJSONFunc] names for [t].
func (g *gen) readJSONBody(t types.Type) {
	if m := ownDecode(t); m != nil {
		j, _ := g.jsonTypes()
		g.line("%sj;", g.jsonType())
		g.line("if (!%s(d, &j)) return false;", g.readJSONFunc(j))
		g.line("void *err = NULL;")
		g.line("d->ran = true;")
		g.line("%s = %s(j, &err);", decl(t, "r"), funcName(m))
		g.line("if (err) {")
		g.line("    if (!d->bad) d->bad = j, d->bad_err = err;")
		g.line("    return false;")
		g.line("}")
		g.line("*out = r;")
		g.line("return true;")
		return
	}
	if j, _ := g.jsonTypes(); t == types.Type(j) {
		g.readJSONValue()
		return
	}
	// Reads the items of a list or object up to [close], running [item]
	// for each.
	items := func(open, close string, item func()) {
		g.line("bool more;")
		g.line("if (!vx_jd_open(d, '%s', '%s', &more)) return false;", open, close)
		g.line("while (more) {")
		g.ind++
		item()
		g.line("int r = vx_jd_next(d, '%s');", close)
		g.line("if (r < 0) return false;")
		g.line("more = r;")
		g.ind--
		g.line("}")
	}
	switch t := t.(type) {
	case *types.Optional:
		g.line("if (vx_jd_null(d)) {")
		g.line("    *out = (%s){0};", ctype(t))
		g.line("    return true;")
		g.line("}")
		g.line("%s;", decl(t.Elem, "x"))
		g.line("if (!%s(d, &x)) return false;", g.readJSONFunc(t.Elem))
		g.line("*out = %s;", wrapOpt(t, "x"))
		g.line("return true;")
	case *types.List:
		g.line("vx_list *l = vx_list_new(sizeof(%s), %s, 0, NULL);", ctype(t.Elem), layoutOf(t.Elem))
		items("[", "]", func() {
			g.line("%s;", decl(t.Elem, "x"))
			g.line("if (!%s(d, &x)) return false;", g.readJSONFunc(t.Elem))
			g.line("vx_list_push(l, &x);")
		})
		g.line("*out = l;")
		g.line("return true;")
	case *types.Set:
		g.line("vx_map *s = %s;", g.newSet(t))
		items("[", "]", func() {
			g.line("%s;", decl(t.Elem, "x"))
			g.line("if (!%s(d, &x)) return false;", g.readJSONFunc(t.Elem))
			g.line("vx_map_set(s, &x);")
		})
		g.line("*out = s;")
		g.line("return true;")
	case *types.Map:
		g.line("vx_map *m = vx_map_new(VX_KEY_STR, sizeof(vx_str), VX_PM_STR, sizeof(%s), %s);", ctype(t.Value), layoutOf(t.Value))
		items("{", "}", func() {
			g.line("vx_str k;")
			g.line("if (!vx_jd_str(d, &k) || !vx_jd_take(d, ':')) return false;")
			g.line("%s;", decl(t.Value, "x"))
			g.line("if (!%s(d, &x)) return false;", g.readJSONFunc(t.Value))
			g.line("*(%s*)vx_map_set(m, &k) = x;", ctype(t.Value))
		})
		g.line("*out = m;")
		g.line("return true;")
	case *types.Struct:
		var fields []*types.Field
		var args []string
		for _, f := range t.Fields {
			if !f.ByInit {
				fields = append(fields, f)
				args = append(args, "c.f_"+f.Name)
			}
		}
		g.readJSONFields(fields)
		if t.Init != nil {
			g.line("d->ran = true;")
		}
		g.line("*out = new_%s(%s);", structName(t), strings.Join(append(args, g.debugDefaults(t)...), ", "))
		g.line("return true;")
	case *types.Enum:
		g.readJSONEnum(t)
	default:
		switch t {
		case types.Int:
			g.line("return vx_jd_int(d, out);")
		case types.Float:
			g.line("return vx_jd_float(d, out);")
		case types.Bool:
			g.line("return vx_jd_bool(d, out);")
		case types.String:
			g.line("return vx_jd_str(d, out);")
		case types.Bytes:
			g.line("vx_str s;")
			g.line("if (!vx_jd_view(d, &s)) return false;")
			g.line("*out = vx_bytes_from_base64(s);")
			g.line("return *out != NULL;")
		default:
			panic("codegen: no JSON form for " + t.String())
		}
	}
}

// Writes the reading of an object holding [fields] into the struct `c`
// of their values. A field that comes twice takes the last value, as in a
// `Json` object; a missing one takes its default, or nil when optional.
func (g *gen) readJSONFields(fields []*types.Field) {
	if len(fields) == 0 {
		g.line("bool more;")
		g.line("if (!vx_jd_open(d, '{', '}', &more)) return false;")
		g.line("while (more) {")
		g.line("    vx_str k;")
		g.line("    if (!vx_jd_key(d, &k) || !vx_jd_skip(d)) return false;")
		g.line("    int r = vx_jd_next(d, '}');")
		g.line("    if (r < 0) return false;")
		g.line("    more = r;")
		g.line("}")
		return
	}
	g.line("struct { %s } c;", fieldLocals(fields))
	g.line("bool seen[%d] = {0};", len(fields))
	g.line("int expect = 0;")
	g.line("bool more;")
	g.line("if (!vx_jd_open(d, '{', '}', &more)) return false;")
	g.line("while (more) {")
	g.ind++
	// Fields usually come in the order they are declared, so the key
	// after field i is first compared with field i + 1's name in quotes.
	g.line("int f = -1;")
	g.line("vx_jd_space(d);")
	g.line("switch (expect) {")
	for i, fl := range fields {
		n := len(fl.Name) + 2
		g.line("case %d:", i)
		g.line("    if (d->end - d->p >= %d && memcmp(d->p, %s, %d) == 0) {", n, cQuote(`"`+fl.Name+`"`), n)
		g.line("        d->p += %d;", n)
		g.line("        f = %d;", i)
		g.line("    }")
		g.line("    break;")
	}
	g.line("}")
	g.line("if (f < 0) {")
	g.ind++
	g.line("vx_str k;")
	g.line("if (!vx_jd_view(d, &k)) return false;")
	// Finds the field by the key's length, then its bytes.
	byLen := map[int][]int{}
	var lens []int
	for i, f := range fields {
		n := len(f.Name)
		if byLen[n] == nil {
			lens = append(lens, n)
		}
		byLen[n] = append(byLen[n], i)
	}
	g.line("switch (k.len) {")
	for _, n := range lens {
		g.line("case %d:", n)
		g.ind++
		for j, i := range byLen[n] {
			cond := "if"
			if j > 0 {
				cond = "else if"
			}
			g.line("%s (memcmp(k.ptr, %s, %d) == 0) f = %d;", cond, cQuote(fields[i].Name), n, i)
		}
		g.line("break;")
		g.ind--
	}
	g.line("}")
	g.ind--
	g.line("}")
	g.line("if (!vx_jd_take(d, ':')) return false;")
	g.line("switch (f) {")
	for i, f := range fields {
		g.line("case %d:", i)
		g.line("    if (!%s(d, &c.f_%s)) return false;", g.readJSONFunc(f.Type), f.Name)
		g.line("    seen[%d] = true;", i)
		g.line("    expect = %d;", i+1)
		g.line("    break;")
	}
	g.line("default:")
	g.line("    if (!vx_jd_skip(d)) return false;")
	g.line("}")
	g.line("int r = vx_jd_next(d, '}');")
	g.line("if (r < 0) return false;")
	g.line("more = r;")
	g.ind--
	g.line("}")
	for i, f := range fields {
		_, opt := f.Type.(*types.Optional)
		switch {
		case f.Default != nil:
			g.line("if (!seen[%d]) {", i)
			g.line("    d->ran = true;")
			g.line("    c.f_%s = %s;", f.Name, g.expr(f.Default))
			g.line("}")
		case opt:
			g.line("if (!seen[%d]) c.f_%s = (%s){0};", i, f.Name, ctype(f.Type))
		default:
			g.line("if (!seen[%d]) return false;", i)
		}
	}
}

// Writes the body reading the enum [t] as [jsonEnum] does: a case without
// values is its name, and a case with values an object with one key, the
// case's name, holding an object of its values.
func (g *gen) readJSONEnum(t *types.Enum) {
	if t.Raw != nil {
		from := g.fromRawFunc(t)
		if t.Raw == types.Int {
			g.line("int64_t v;")
			g.line("if (!vx_jd_int(d, &v)) return false;")
		} else {
			g.line("vx_str v;")
			g.line("if (!vx_jd_view(d, &v)) return false;")
		}
		g.line("*out = %s(v);", from)
		g.line("return *out != NULL;")
		return
	}
	g.line("vx_str s;")
	g.line("vx_jd_space(d);")
	g.line("if (d->p < d->end && *d->p == '\"') {")
	g.ind++
	g.line("if (!vx_jd_view(d, &s)) return false;")
	for _, cs := range t.Cases {
		if len(cs.Fields) == 0 {
			g.line("if (vx_str_eq(s, VX_LIT(%s))) {", cQuote(cs.Name))
			g.line("    *out = %s();", caseFunc(cs))
			g.line("    return true;")
			g.line("}")
		}
	}
	g.line("return false;")
	g.ind--
	g.line("}")
	if len(t.Cases) == 0 {
		g.line("return false;")
		return
	}
	g.line("bool more;")
	g.line("if (!vx_jd_open(d, '{', '}', &more) || !more || !vx_jd_key(d, &s)) return false;")
	g.line("%s *v = NULL;", enumName(t))
	for i, cs := range t.Cases {
		cond := "if"
		if i > 0 {
			cond = "} else if"
		}
		g.line("%s (vx_str_eq(s, VX_LIT(%s))) {", cond, cQuote(cs.Name))
		g.ind++
		if len(cs.Fields) == 0 {
			g.line("if (!vx_jd_skip(d)) return false;")
			g.line("v = %s();", caseFunc(cs))
		} else {
			g.readJSONFields(cs.Fields)
			var args []string
			for _, f := range cs.Fields {
				args = append(args, "c.f_"+f.Name)
			}
			g.line("v = %s(%s);", caseFunc(cs), strings.Join(args, ", "))
		}
		g.ind--
	}
	g.line("} else {")
	g.line("    return false;")
	g.line("}")
	g.line("if (vx_jd_next(d, '}') != 0) return false;")
	g.line("*out = v;")
	g.line("return true;")
}

// Writes the body reading any JSON value as a `Json`.
func (g *gen) readJSONValue() {
	j, _ := g.jsonTypes()
	jt := g.jsonType()
	self := g.readJSONFunc(j)
	g.line("vx_jd_space(d);")
	g.line("if (d->p >= d->end) return false;")
	g.line("switch (*d->p) {")
	g.line("case '[': {")
	g.ind++
	g.line("bool more;")
	g.line("if (!vx_jd_open(d, '[', ']', &more)) return false;")
	g.line("vx_list *l = vx_list_new(sizeof(%s), 1, 0, NULL);", jt)
	g.line("while (more) {")
	g.line("    %sx;", jt)
	g.line("    if (!%s(d, &x)) return false;", self)
	g.line("    vx_list_push(l, &x);")
	g.line("    int r = vx_jd_next(d, ']');")
	g.line("    if (r < 0) return false;")
	g.line("    more = r;")
	g.line("}")
	g.line("*out = %s;", g.jsonCase("list", "l"))
	g.line("return true;")
	g.ind--
	g.line("}")
	g.line("case '{': {")
	g.ind++
	g.line("bool more;")
	g.line("if (!vx_jd_open(d, '{', '}', &more)) return false;")
	g.line("vx_map *m = %s;", newObject(jt))
	g.line("while (more) {")
	g.line("    vx_str k;")
	g.line("    if (!vx_jd_str(d, &k) || !vx_jd_take(d, ':')) return false;")
	g.line("    %sx;", jt)
	g.line("    if (!%s(d, &x)) return false;", self)
	g.line("    *(%s*)vx_map_set(m, &k) = x;", jt)
	g.line("    int r = vx_jd_next(d, '}');")
	g.line("    if (r < 0) return false;")
	g.line("    more = r;")
	g.line("}")
	g.line("*out = %s;", g.jsonCase("object", "m"))
	g.line("return true;")
	g.ind--
	g.line("}")
	g.line("case '\"': {")
	g.line("    vx_str s;")
	g.line("    if (!vx_jd_str(d, &s)) return false;")
	g.line("    *out = %s;", g.jsonCase("text", "s"))
	g.line("    return true;")
	g.line("}")
	g.line("case 't': case 'f': {")
	g.line("    bool b;")
	g.line("    if (!vx_jd_bool(d, &b)) return false;")
	g.line("    *out = %s;", g.jsonCase("boolean", "b"))
	g.line("    return true;")
	g.line("}")
	g.line("case 'n':")
	g.line("    if (!vx_jd_null(d)) return false;")
	g.line("    *out = %s;", g.jsonCase("null"))
	g.line("    return true;")
	g.line("}")
	g.line("int64_t i;")
	g.line("double f;")
	g.line("switch (vx_jd_num(d, &i, &f)) {")
	g.line("case 1:")
	g.line("    if (i == 0 && signbit(f)) *out = %s;", g.jsonCase("number", "f"))
	g.line("    else *out = %s;", g.jsonCase("integer", "i"))
	g.line("    return true;")
	g.line("case 2: *out = %s; return true;", g.jsonCase("number", "f"))
	g.line("}")
	g.line("return false;")
}

// Returns the name of the generated function writing a value of [t] to a
// [vx_jw] buffer at a nesting depth, as `write(jsonOf(v))` would.
func (g *gen) writeJSONFunc(t types.Type) string {
	if u := wrapped(t); u != nil && ownEncode(t) == nil {
		return g.writeJSONFunc(u)
	}
	name := "jsonwr_" + mangle(t)
	if g.codecs[name] {
		return name
	}
	g.codecs[name] = true
	sig := fmt.Sprintf("VX_FN void %s(vx_jw *w, %s, int64_t depth)", name, decl(t, "v"))
	fmt.Fprintf(&g.codecDecls, "%s;\n", sig)
	body := g.codecBody(func() {
		g.line("%s {", sig)
		g.ind++
		g.line("(void)depth;")
		g.writeJSONBody(t)
		g.ind--
		g.line("}")
	})
	g.jsonDefs.WriteString(body)
	return name
}

// Writes the body of the function [writeJSONFunc] names for [t].
func (g *gen) writeJSONBody(t types.Type) {
	j, _ := g.jsonTypes()
	if m := ownEncode(t); m != nil {
		g.line("%s(w, %s, depth);", g.writeJSONFunc(j), g.memberCall(m, t, "v"))
		return
	}
	// Writes a list or object of [n] items, running [item] for item i.
	items := func(n, open, close, loop string, item func()) {
		g.line("if (%s == 0) {", n)
		g.line("    vx_jw_put(w, %s, 2);", cQuote(open+close))
		g.line("    return;")
		g.line("}")
		g.line("vx_jw_byte(w, '%s');", open)
		g.line("int64_t i = 0;")
		g.line("%s {", loop)
		g.ind++
		g.line("if (i++ > 0) vx_jw_byte(w, ',');")
		g.line("vx_jw_line(w, depth + 1);")
		item()
		g.ind--
		g.line("}")
		g.line("vx_jw_line(w, depth);")
		g.line("vx_jw_byte(w, '%s');", close)
	}
	mapLoop := "vx_map_iter it = vx_map_iter_new(v); for (char *e; (e = vx_map_next(v, &it));)"
	// Writes the object of [fields], read with [ref].
	object := func(fields []*types.Field, ref func(f *types.Field) string, depth string) {
		g.line("vx_jw_byte(w, '{');")
		for i, f := range fields {
			if i > 0 {
				g.line("vx_jw_byte(w, ',');")
			}
			g.line("vx_jw_line(w, %s + 1);", depth)
			key := cQuote(`"` + f.Name + `"`)
			g.line("vx_jw_put(w, %s, %d);", key, len(f.Name)+2)
			g.line("vx_jw_colon(w);")
			g.line("%s(w, %s, %s + 1);", g.writeJSONFunc(f.Type), ref(f), depth)
		}
		g.line("vx_jw_line(w, %s);", depth)
		g.line("vx_jw_byte(w, '}');")
	}
	if t == types.Type(j) {
		g.writeJSONValue()
		return
	}
	switch t := t.(type) {
	case *types.Optional:
		g.line("if (!%s) {", present(t, "v"))
		g.line("    vx_jw_put(w, \"null\", 4);")
		g.line("    return;")
		g.line("}")
		g.line("%s(w, %s, depth);", g.writeJSONFunc(t.Elem), unwrap(t, "v"))
	case *types.List:
		items("v->len", "[", "]", "for (int64_t k = 0; k < v->len; k++)", func() {
			g.line("%s(w, ((%s*)v->data)[k], depth + 1);", g.writeJSONFunc(t.Elem), ctype(t.Elem))
		})
	case *types.Set:
		items("v->len", "[", "]", mapLoop, func() {
			g.line("%s(w, *(%s*)(e + VX_MAP_KEY), depth + 1);", g.writeJSONFunc(t.Elem), ctype(t.Elem))
		})
	case *types.Map:
		items("v->len", "{", "}", mapLoop, func() {
			g.line("vx_jw_str(w, *(vx_str *)(e + VX_MAP_KEY));")
			g.line("vx_jw_colon(w);")
			g.line("%s(w, *(%s*)(e + v->voff), depth + 1);", g.writeJSONFunc(t.Value), ctype(t.Value))
		})
	case *types.Struct:
		if len(t.Fields) == 0 {
			g.line("(void)v;")
			g.line("vx_jw_put(w, \"{}\", 2);")
			return
		}
		object(t.Fields, func(f *types.Field) string { return fieldRef(t, "v", f.Name) }, "depth")
	case *types.Enum:
		if t.Raw != nil {
			g.line("%s(w, %s(v), depth);", g.writeJSONFunc(t.Raw), g.rawValueFunc(t))
			return
		}
		g.line("switch (v->tag) {")
		for _, cs := range t.Cases {
			g.line("case %d:", cs.Index)
			g.ind++
			if len(cs.Fields) == 0 {
				name := cQuote(`"` + cs.Name + `"`)
				g.line("vx_jw_put(w, %s, %d);", name, len(cs.Name)+2)
				g.line("return;")
				g.ind--
				continue
			}
			g.line("vx_jw_byte(w, '{');")
			g.line("vx_jw_line(w, depth + 1);")
			g.line("vx_jw_put(w, %s, %d);", cQuote(`"`+cs.Name+`"`), len(cs.Name)+2)
			g.line("vx_jw_colon(w);")
			object(cs.Fields, func(f *types.Field) string { return fmt.Sprintf("v->u.c_%s.f_%s", cs.Name, f.Name) }, "depth + 1")
			g.line("vx_jw_line(w, depth);")
			g.line("vx_jw_byte(w, '}');")
			g.line("return;")
			g.ind--
		}
		g.line("}")
		g.line("vx_jw_put(w, \"null\", 4);")
	default:
		switch t {
		case types.Int:
			g.line("vx_jw_int(w, v);")
		case types.Float:
			g.line("vx_jw_float(w, v);")
		case types.Bool:
			g.line("if (v) vx_jw_put(w, \"true\", 4);")
			g.line("else vx_jw_put(w, \"false\", 5);")
		case types.String:
			g.line("vx_jw_str(w, v);")
		case types.Bytes:
			g.line("vx_jw_str(w, vx_bytes_base64(v));")
		default:
			panic("codegen: no JSON form for " + t.String())
		}
	}
}

// Writes the body writing a `Json` value.
func (g *gen) writeJSONValue() {
	j, _ := g.jsonTypes()
	jt := g.jsonType()
	self := g.writeJSONFunc(j)
	is := func(c string) int { return g.jsonTag(c) }
	g.line("switch (v->tag) {")
	g.line("case %d: vx_jw_put(w, v->u.c_boolean.f_value ? \"true\" : \"false\", v->u.c_boolean.f_value ? 4 : 5); return;", is("boolean"))
	g.line("case %d: vx_jw_int(w, v->u.c_integer.f_value); return;", is("integer"))
	g.line("case %d: vx_jw_float(w, v->u.c_number.f_value); return;", is("number"))
	g.line("case %d: vx_jw_str(w, v->u.c_text.f_value); return;", is("text"))
	g.line("case %d: {", is("list"))
	g.ind++
	g.line("vx_list *l = v->u.c_list.f_items;")
	g.line("if (l->len == 0) {")
	g.line("    vx_jw_put(w, \"[]\", 2);")
	g.line("    return;")
	g.line("}")
	g.line("vx_jw_byte(w, '[');")
	g.line("for (int64_t k = 0; k < l->len; k++) {")
	g.line("    if (k > 0) vx_jw_byte(w, ',');")
	g.line("    vx_jw_line(w, depth + 1);")
	g.line("    %s(w, ((%s*)l->data)[k], depth + 1);", self, jt)
	g.line("}")
	g.line("vx_jw_line(w, depth);")
	g.line("vx_jw_byte(w, ']');")
	g.line("return;")
	g.ind--
	g.line("}")
	g.line("case %d: {", is("object"))
	g.ind++
	g.line("vx_map *m = v->u.c_object.f_fields;")
	g.line("if (m->len == 0) {")
	g.line("    vx_jw_put(w, \"{}\", 2);")
	g.line("    return;")
	g.line("}")
	g.line("vx_jw_byte(w, '{');")
	g.line("int64_t i = 0;")
	g.line("vx_map_iter it = vx_map_iter_new(m);")
	g.line("for (char *e; (e = vx_map_next(m, &it));) {")
	g.line("    if (i++ > 0) vx_jw_byte(w, ',');")
	g.line("    vx_jw_line(w, depth + 1);")
	g.line("    vx_jw_str(w, *(vx_str *)(e + VX_MAP_KEY));")
	g.line("    vx_jw_colon(w);")
	g.line("    %s(w, *(%s*)(e + m->voff), depth + 1);", self, jt)
	g.line("}")
	g.line("vx_jw_line(w, depth);")
	g.line("vx_jw_byte(w, '}');")
	g.line("return;")
	g.ind--
	g.line("}")
	g.line("}")
	g.line("vx_jw_put(w, \"null\", 4);")
}
