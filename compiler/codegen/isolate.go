package codegen

import (
	"fmt"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Values sent between isolates are encoded by a snd_ function for their
// type and decoded by a rcv_ function, both generated on first use.

// Returns the mangled name of [t], making sure its encoder and decoder
// are generated.
func (g *gen) codec(t types.Type) string {
	if u := wrapped(t); u != nil {
		return g.codec(u)
	}
	m := mangle(t)
	if g.codecs[m] {
		return m
	}
	g.codecs[m] = true
	ct := ctype(t)
	fmt.Fprintf(&g.codecDecls, "VX_FN void snd_%s(vx_enc *e, %s);\n", m, decl(t, "v"))
	fmt.Fprintf(&g.codecDecls, "VX_FN %s rcv_%s(vx_dec *d);\n", ct, m)
	var snd, rcv strings.Builder
	// The contents of an object that holds other objects are put off with
	// vx_enc_defer and vx_dec_defer and written by sndb_ and read by rcvb_,
	// so a long chain of objects doesn't nest calls.
	var sndb, rcvb strings.Builder
	deferred := false
	later := func(sndHead, rcvHead string) {
		deferred = true
		fmt.Fprintf(&snd, "%s vx_enc_defer(e, (void *)v, sndb_%s);", sndHead, m)
		fmt.Fprintf(&rcv, "%s vx_dec_defer(d, rcvb_%s); return o;", rcvHead, m)
	}
	switch t := t.(type) {
	case *types.Optional:
		e := g.codec(t.Elem)
		fmt.Fprintf(&snd, "bool has = %s; vx_enc_put(e, &has, 1); if (has) snd_%s(e, %s);", present(t, "v"), e, unwrap(t, "v"))
		fmt.Fprintf(&rcv, "%s r = {0}; bool has = false; vx_dec_get(d, &has, 1); if (has) r = %s; return r;", ct, wrapOpt(t, "rcv_"+e+"(d)"))
	case *types.List:
		e := g.codec(t.Elem)
		items := fmt.Sprintf("for (int64_t i = 0; i < v->len; i++) snd_%s(e, ((%s *)v->data)[i]);", e, ctype(t.Elem))
		fill := fmt.Sprintf("for (int64_t i = 0; i < n; i++) { %s = rcv_%s(d); vx_list_push(o, &x); }", decl(t.Elem, "x"), e)
		head := fmt.Sprintf("vx_list *o = vx_dec_ref(d); if (o) return o; int64_t n = vx_dec_i64(d); o = %s; vx_dec_obj(d, o);", newList(t.Elem, "0", "n", "NULL"))
		if !needsWalk(t.Elem) {
			fmt.Fprintf(&snd, "if (vx_enc_ref(e, v)) return; vx_enc_i64(e, v->len); %s", items)
			fmt.Fprintf(&rcv, "%s %s return o;", head, fill)
			break
		}
		// The count is written again with the items, which are read after
		// the list is made with room for them.
		later("if (vx_enc_ref(e, v)) return; vx_enc_i64(e, v->len);", head)
		fmt.Fprintf(&sndb, "vx_list *v = p; vx_enc_i64(e, v->len); %s", items)
		fmt.Fprintf(&rcvb, "vx_list *o = p; int64_t n = vx_dec_i64(d); %s", fill)
	case *types.Set:
		x := g.codec(t.Elem)
		items := fmt.Sprintf("vx_enc_i64(e, v->len); vx_map_iter it = vx_map_iter_new(v); "+
			"for (char *en; (en = vx_map_next(v, &it));) snd_%s(e, *(%s *)(en + VX_MAP_KEY));", x, ctype(t.Elem))
		add := "vx_map_set(o, &k);"
		if needsWalk(t.Elem) {
			add = g.pendEntry(t.Elem, nil, m)
		}
		fill := fmt.Sprintf("int64_t n = vx_dec_i64(d); for (int64_t i = 0; i < n; i++) { %s = rcv_%s(d); %s }", decl(t.Elem, "k"), x, add)
		head := fmt.Sprintf("vx_map *o = vx_dec_ref(d); if (o) return o; o = %s; vx_dec_obj(d, o);", g.newSet(t))
		if !needsWalk(t.Elem) {
			fmt.Fprintf(&snd, "if (vx_enc_ref(e, v)) return; %s", items)
			fmt.Fprintf(&rcv, "%s %s return o;", head, fill)
			break
		}
		later("if (vx_enc_ref(e, v)) return;", head)
		fmt.Fprintf(&sndb, "vx_map *v = p; %s", items)
		fmt.Fprintf(&rcvb, "vx_map *o = p; %s", fill)
	case *types.Map:
		k, v := g.codec(t.Key), g.codec(t.Value)
		items := fmt.Sprintf("vx_enc_i64(e, v->len); vx_map_iter it = vx_map_iter_new(v); "+
			"for (char *en; (en = vx_map_next(v, &it));) { snd_%s(e, *(%s *)(en + VX_MAP_KEY)); snd_%s(e, *(%s *)(en + v->voff)); }",
			k, ctype(t.Key), v, ctype(t.Value))
		add := fmt.Sprintf("*(%s *)vx_map_set(o, &k) = x;", ctype(t.Value))
		if needsWalk(t.Key) {
			add = g.pendEntry(t.Key, t.Value, m)
		}
		fill := fmt.Sprintf("int64_t n = vx_dec_i64(d); for (int64_t i = 0; i < n; i++) { %s = rcv_%s(d); %s = rcv_%s(d); %s }",
			decl(t.Key, "k"), k, decl(t.Value, "x"), v, add)
		head := fmt.Sprintf("vx_map *o = vx_dec_ref(d); if (o) return o; o = %s; vx_dec_obj(d, o);", g.newMap(t))
		if !needsWalk(t.Key) && !needsWalk(t.Value) {
			fmt.Fprintf(&snd, "if (vx_enc_ref(e, v)) return; %s", items)
			fmt.Fprintf(&rcv, "%s %s return o;", head, fill)
			break
		}
		later("if (vx_enc_ref(e, v)) return;", head)
		fmt.Fprintf(&sndb, "vx_map *v = p; %s", items)
		fmt.Fprintf(&rcvb, "vx_map *o = p; %s", fill)
	case *types.Record:
		fmt.Fprintf(&rcv, "%s r;", ct)
		for i, ft := range t.FieldTypes() {
			c, f := g.codec(ft), recordFields(t)[i]
			fmt.Fprintf(&snd, " snd_%s(e, v.%s);", c, f)
			fmt.Fprintf(&rcv, " r.%s = rcv_%s(d);", f, c)
		}
		rcv.WriteString(" return r;")
	case *types.Struct:
		name := structName(t)
		if t.ByValue() {
			fmt.Fprintf(&rcv, "%s o;", name)
			for _, f := range g.storedFields(t) {
				c := g.codec(f.Type)
				fmt.Fprintf(&snd, " snd_%s(e, v.f_%s);", c, f.Name)
				fmt.Fprintf(&rcv, " o.f_%s = rcv_%s(d);", f.Name, c)
			}
			rcv.WriteString(" return o;")
			break
		}
		head := fmt.Sprintf("%s *o = vx_dec_ref(d); if (o) return o; o = vx_alloc_obj(sizeof(%s), VXPM_%s); ", name, name, name)
		if len(t.Interfaces) > 0 {
			head += fmt.Sprintf("o->vx_t = &desc_%s; ", structIdent(t))
		}
		head += "vx_dec_obj(d, o);"
		var sb, rb strings.Builder
		if types.IsExternUnion(t) {
			sb.WriteString(" vx_enc_put(e, &v->u, sizeof v->u);")
			rb.WriteString(" vx_dec_get(d, &o->u, sizeof o->u);")
		}
		walk := false
		for _, f := range g.storedFields(t) {
			c := g.codec(f.Type)
			walk = walk || needsWalk(f.Type)
			fmt.Fprintf(&sb, " snd_%s(e, v->f_%s);", c, f.Name)
			fmt.Fprintf(&rb, " %s", heapStore("o", "o->f_"+f.Name, "rcv_"+c+"(d)", false))
		}
		if !walk {
			fmt.Fprintf(&snd, "if (vx_enc_ref(e, v)) return;%s", sb.String())
			fmt.Fprintf(&rcv, "%s%s return o;", head, rb.String())
			break
		}
		later("if (vx_enc_ref(e, v)) return;", head)
		fmt.Fprintf(&sndb, "%s *v = p;%s", name, sb.String())
		fmt.Fprintf(&rcvb, "%s *o = p;%s", name, rb.String())
	case *types.Enum:
		name := enumName(t)
		snd.WriteString("if (vx_enc_ref(e, v)) return; vx_enc_put(e, &v->tag, 4);")
		// A case without values decodes to its static object.
		fmt.Fprintf(&rcv, "%s *o = vx_dec_ref(d); if (o) return o; int32_t tag; vx_dec_get(d, &tag, 4); switch (tag) {", name)
		for _, cs := range t.Cases {
			if len(cs.Fields) == 0 {
				fmt.Fprintf(&rcv, " case %d: o = %s(); vx_dec_obj(d, o); return o;", cs.Index, caseFunc(cs))
			}
		}
		fmt.Fprintf(&rcv, " } o = vx_alloc_obj(sizeof(%s), VXPM_%s); ", name, name)
		if len(t.Interfaces) > 0 {
			fmt.Fprintf(&rcv, "o->vx_t = &desc_%s; ", name)
		}
		rcv.WriteString("vx_dec_obj(d, o); o->tag = tag;")
		var sb, rb strings.Builder
		sb.WriteString(" switch (v->tag) {")
		rb.WriteString(" switch (o->tag) {")
		walk := false
		for _, cs := range t.Cases {
			if len(cs.Fields) == 0 {
				continue
			}
			fmt.Fprintf(&sb, " case %d:", cs.Index)
			fmt.Fprintf(&rb, " case %d:", cs.Index)
			for _, f := range cs.Fields {
				c := g.codec(f.Type)
				walk = walk || needsWalk(f.Type)
				fmt.Fprintf(&sb, " snd_%s(e, v->u.c_%s.f_%s);", c, cs.Name, f.Name)
				fmt.Fprintf(&rb, " %s", heapStore("o", "o->u.c_"+cs.Name+".f_"+f.Name, "rcv_"+c+"(d)", false))
			}
			sb.WriteString(" break;")
			rb.WriteString(" break;")
		}
		sb.WriteString(" }")
		rb.WriteString(" }")
		if !walk {
			snd.WriteString(sb.String())
			fmt.Fprintf(&rcv, "%s return o;", rb.String())
			break
		}
		// A case without values writes nothing later, as it reads nothing.
		deferred = true
		fmt.Fprintf(&snd, " vx_enc_defer(e, (void *)v, sndb_%s);", m)
		fmt.Fprintf(&rcv, " vx_dec_defer(d, rcvb_%s); return o;", m)
		fmt.Fprintf(&sndb, "%s *v = p;%s", name, sb.String())
		fmt.Fprintf(&rcvb, "%s *o = p;%s", name, rb.String())
	default:
		if t == types.String {
			snd.WriteString("vx_enc_str(e, v);")
			rcv.WriteString("return vx_dec_str(d);")
		} else if t == types.Bytes {
			snd.WriteString("if (vx_enc_ref(e, v)) return; vx_enc_i64(e, v->len); vx_enc_put(e, v->data, (size_t)v->len);")
			rcv.WriteString("vx_list *o = vx_dec_ref(d); if (o) return o; int64_t n = vx_dec_i64(d); " +
				"o = vx_bytes_count(n, 0); vx_dec_obj(d, o); vx_dec_get(d, o->data, (size_t)n); return o;")
		} else if _, ok := t.(*types.Channel); ok {
			snd.WriteString("vx_enc_chan(e, v);")
			rcv.WriteString("return vx_dec_chan(d);")
		} else {
			// Numbers and bools are copied as they are.
			snd.WriteString("vx_enc_put(e, &v, sizeof v);")
			fmt.Fprintf(&rcv, "%s v; vx_dec_get(d, &v, sizeof v); return v;", ct)
		}
	}
	if deferred {
		fmt.Fprintf(&g.codecDecls, "VX_FN void sndb_%s(vx_enc *e, void *p);\nVX_FN void rcvb_%s(vx_dec *d, void *p);\n", m, m)
		fmt.Fprintf(&g.codecDefs, "VX_FN void sndb_%s(vx_enc *e, void *p) { %s }\n", m, sndb.String())
		fmt.Fprintf(&g.codecDefs, "VX_FN void rcvb_%s(vx_dec *d, void *p) { %s }\n", m, rcvb.String())
	}
	fmt.Fprintf(&g.codecDefs, "VX_FN void snd_%s(vx_enc *e, %s) { %s }\n", m, decl(t, "v"), snd.String())
	fmt.Fprintf(&g.codecDefs, "VX_FN %s rcv_%s(vx_dec *d) { %s }\n", ct, m, rcv.String())
	return m
}

// Returns C code that puts off adding the entry with key k, and value x
// when [value] isn't nil, to o, a map or set of mangled name [m] whose key
// type [key] holds objects whose contents may still be unread.
func (g *gen) pendEntry(key, value types.Type, m string) string {
	cell := decl(key, "k") + ";"
	set := "vx_map_set(m, &c->k);"
	if value != nil {
		cell += " " + decl(value, "x") + ";"
		set = fmt.Sprintf("*(%s *)vx_map_set(m, &c->k) = c->x;", ctype(value))
	}
	fmt.Fprintf(&g.codecDecls, "typedef struct { %s } pnd_%s;\n", cell, m)
	fmt.Fprintf(&g.codecDefs, "VX_FN void add_%s(void *m, void *p) { pnd_%s *c = p; %s }\n", m, m, set)
	put := "c->k = k;"
	if value != nil {
		put += " c->x = x;"
	}
	// The cell is new while it is filled, so it needs no barrier.
	return fmt.Sprintf("pnd_%s *c = vx_alloc(sizeof(pnd_%s)); %s vx_dec_pend(d, o, c, add_%s);", m, m, put, m)
}

// Returns the name of the function that decodes a message holding a
// value of [t] into a future's value; as an optional of [t] when [opt].
func (g *gen) filler(t types.Type, opt bool) string {
	m := g.codec(t)
	name := "fil_" + m
	if opt {
		name = "filo_" + m
	}
	if g.codecs[name] {
		return name
	}
	g.codecs[name] = true
	if opt {
		fmt.Fprintf(&g.codecDefs, "VX_FN void %s(const char *buf, void *out) { vx_dec d = {.p = buf}; %s = rcv_%s(&d); "+
			"%s }\n", name, decl(t, "v"), m, heapStore("out", "*("+ctype(&types.Optional{Elem: t})+" *)out", wrapOpt(&types.Optional{Elem: t}, "v"), false))
	} else {
		fmt.Fprintf(&g.codecDefs, "VX_FN void %s(const char *buf, void *out) { vx_dec d = {.p = buf}; %s }\n",
			name, heapStore("out", "*("+ctype(t)+" *)out", "rcv_"+m+"(&d)", false))
	}
	return name
}

// Reports whether a value of [t] in a result that moves to another
// isolate has to be walked: whether it may hold lists, maps, sets, heap
// objects or channels.
func needsWalk(t types.Type) bool {
	if u := wrapped(t); u != nil {
		return needsWalk(u)
	}
	switch t := t.(type) {
	case *types.Optional:
		return needsWalk(t.Elem)
	case *types.List, *types.Map, *types.Set, *types.Channel:
		return true
	case *types.Record:
		for _, f := range t.FieldTypes() {
			if needsWalk(f) {
				return true
			}
		}
		return false
	case *types.Struct:
		if !t.ByValue() {
			return true
		}
		for _, f := range t.Fields {
			if needsWalk(f.Type) {
				return true
			}
		}
		return false
	case *types.Enum:
		for _, cs := range t.Cases {
			if len(cs.Fields) > 0 {
				return true
			}
		}
		return false
	}
	return t == types.Bytes
}

// Reports whether a value of [t] may hold a channel.
func holdsChannel(t types.Type, seen map[types.Type]bool) bool {
	if u := wrapped(t); u != nil {
		t = u
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	switch t := t.(type) {
	case *types.Channel:
		return true
	case *types.Optional:
		return holdsChannel(t.Elem, seen)
	case *types.List:
		return holdsChannel(t.Elem, seen)
	case *types.Set:
		return holdsChannel(t.Elem, seen)
	case *types.Map:
		return holdsChannel(t.Key, seen) || holdsChannel(t.Value, seen)
	case *types.Record:
		for _, f := range t.FieldTypes() {
			if holdsChannel(f, seen) {
				return true
			}
		}
	case *types.Struct:
		for _, f := range append(t.Fields[:len(t.Fields):len(t.Fields)], t.DebugFields...) {
			if holdsChannel(f.Type, seen) {
				return true
			}
		}
	case *types.Enum:
		for _, cs := range t.Cases {
			for _, f := range cs.Fields {
				if holdsChannel(f.Type, seen) {
					return true
				}
			}
		}
	}
	return false
}

// Returns the name of the function that walks a value of [t], given its
// address, in a result about to move to another isolate, generating it on
// first use; "NULL" when nothing in it needs walking. The walk thaws
// frozen lists, maps and sets and clears lazy fields, as a copy would,
// notes the channels for the receiver, and gives up, so the result is
// copied, on an object outside the worker's heap or a key that holds a
// channel, whose hash would change.
func (g *gen) mover(t types.Type) string {
	if u := wrapped(t); u != nil {
		return g.mover(u)
	}
	if !needsWalk(t) {
		return "NULL"
	}
	name := "mov_" + mangle(t)
	if g.codecs[name] {
		return name
	}
	g.codecs[name] = true
	fmt.Fprintf(&g.codecDecls, "VX_FN void %s(vx_mover *w, void *p);\n", name)
	// The contents of an object are walked by a movb_ function put off
	// with vx_mov_defer, so a long chain of objects doesn't nest calls.
	var b, body strings.Builder
	fmt.Fprintf(&b, "%s *v = p;", ctype(t))
	walk := func(to *strings.Builder, ft types.Type, addr string) {
		if m := g.mover(ft); m != "NULL" {
			fmt.Fprintf(to, " %s(w, %s);", m, addr)
		}
	}
	entries := func(key, value types.Type) {
		if holdsChannel(key, map[types.Type]bool{}) {
			b.WriteString(" w->fail = true; return;")
			return
		}
		b.WriteString(" vx_map *m = *v; if (!vx_mov_map(w, m)) return;")
		var inner strings.Builder
		if k := g.mover(key); k != "NULL" {
			fmt.Fprintf(&inner, " %s(w, e + VX_MAP_KEY);", k)
		}
		if value != nil {
			if x := g.mover(value); x != "NULL" {
				fmt.Fprintf(&inner, " %s(w, e + m->voff);", x)
			}
		}
		if inner.Len() > 0 {
			fmt.Fprintf(&body, " vx_map *m = p; for (int64_t i = 0; i < m->used && !w->fail; i++) { char *e = VX_MAP_ENTRY(m, i); if (VX_MAP_SEQ(e) == 0) continue;%s }", inner.String())
		}
	}
	switch t := t.(type) {
	case *types.Optional:
		if nullable(t) {
			b.WriteString(" if (*v)")
			walk(&b, t.Elem, "v")
		} else {
			b.WriteString(" if (v->has)")
			walk(&b, t.Elem, "&v->v")
		}
	case *types.List:
		b.WriteString(" vx_list *l = *v; if (!vx_mov_list(w, l)) return;")
		if m := g.mover(t.Elem); m != "NULL" {
			fmt.Fprintf(&body, " vx_list *l = p; for (int64_t i = 0; i < l->len && !w->fail; i++) %s(w, (%s *)l->data + i);", m, ctype(t.Elem))
		}
	case *types.Set:
		entries(t.Elem, nil)
	case *types.Map:
		entries(t.Key, t.Value)
	case *types.Channel:
		b.WriteString(" vx_mov_chan(w, v);")
	case *types.Record:
		for i, ft := range t.FieldTypes() {
			walk(&b, ft, "&v->"+recordFields(t)[i])
		}
	case *types.Struct:
		if t.ByValue() {
			for _, f := range g.storedFields(t) {
				walk(&b, f.Type, "&v->f_"+f.Name)
			}
			break
		}
		fmt.Fprintf(&b, " %s *o = *v; if (!vx_mov_obj(w, o)) return;", structName(t))
		for _, m := range t.Methods {
			if m.Decl != nil && m.Decl.Lazy {
				fmt.Fprintf(&b, " o->lz_%s = 0; memset(&o->lzv_%s, 0, sizeof o->lzv_%s);", m.Name, m.Name, m.Name)
			}
		}
		var inner strings.Builder
		for _, f := range g.storedFields(t) {
			walk(&inner, f.Type, "&o->f_"+f.Name)
		}
		if inner.Len() > 0 {
			fmt.Fprintf(&body, " %s *o = p;%s", structName(t), inner.String())
		}
	case *types.Enum:
		// A case without values is a static object that never moves.
		fmt.Fprintf(&b, " %s *o = *v; switch (o->tag) {", enumName(t))
		var inner strings.Builder
		for _, cs := range t.Cases {
			if len(cs.Fields) == 0 {
				continue
			}
			fmt.Fprintf(&b, " case %d:", cs.Index)
			var fields strings.Builder
			for _, f := range cs.Fields {
				walk(&fields, f.Type, fmt.Sprintf("&o->u.c_%s.f_%s", cs.Name, f.Name))
			}
			if fields.Len() > 0 {
				fmt.Fprintf(&inner, " case %d:%s break;", cs.Index, fields.String())
			}
		}
		b.WriteString(" if (!vx_mov_obj(w, o)) return; break; default: return; }")
		if inner.Len() > 0 {
			fmt.Fprintf(&body, " %s *o = p; switch (o->tag) {%s default: break; }", enumName(t), inner.String())
		}
	default:
		// Bytes
		b.WriteString(" vx_mov_list(w, *v);")
	}
	if body.Len() > 0 {
		fmt.Fprintf(&g.codecDecls, "VX_FN void movb_%s(vx_mover *w, void *p);\n", mangle(t))
		fmt.Fprintf(&g.codecDefs, "VX_FN void movb_%s(vx_mover *w, void *p) {%s }\n", mangle(t), body.String())
		fmt.Fprintf(&b, " vx_mov_defer(w, *v, movb_%s);", mangle(t))
	}
	fmt.Fprintf(&g.codecDefs, "VX_FN void %s(vx_mover *w, void *p) {%s }\n", name, b.String())
	return name
}

// Returns C code that moves [v], a value of [t] that isolate.run's worker
// gives back, or throws when [failed], to the waiting isolate and returns
// from the entry; it falls through when the value has to be copied. A
// value without pointers is always copied, which costs no more.
func (g *gen) moveResult(t types.Type, v string, failed bool) string {
	if layoutOf(t) == "0" {
		return ""
	}
	return fmt.Sprintf(" if (vx_move_result(parent, f, &%s, sizeof %s, %t, %s)) return;", v, v, failed, g.mover(t))
}

// Generates `isolate.run(f)` or `isolate.spawn(f)`. The values the
// closure captured are encoded here; a generated entry function decodes
// them on the new isolate into a fresh environment and calls the closure.
func (g *gen) isolateCall(e *ast.CallExpr, c *types.Call) string {
	arg := c.Args[0]
	ft := g.info.Types[arg].(*types.FuncType)
	g.cur.nisos++
	entry := fmt.Sprintf("iso%s_%d", g.cur.tag, g.cur.nisos)
	enc := g.temp()
	var pre strings.Builder
	var body strings.Builder
	fmt.Fprintf(&g.cur.decls, "static void %s(vx_dec *d, vx_inbox *parent, vx_future *f);\n", entry)
	fmt.Fprintf(&body, "static void %s(vx_dec *d, vx_inbox *parent, vx_future *f) {", entry)
	var callee string
	args := []string{}
	if lit, ok := arg.(*ast.FuncLit); ok {
		code := g.expr(arg)
		lam, caps := g.litNames[lit], g.info.Captures[lit]
		fv := g.temp()
		fmt.Fprintf(&pre, "vx_fn %s = %s; vx_enc %s = {0}; ", fv, code, enc)
		if len(caps) > 0 {
			fmt.Fprintf(&body, " struct env_%s *env = vx_alloc_obj(sizeof(struct env_%s), VXPM_env_%s);", lam, lam, lam)
			for i, v := range caps {
				m := g.codec(v.Type)
				field := fmt.Sprintf("((struct env_%s *)%s.env)->c%d", lam, fv, i)
				if v.Boxed() {
					fmt.Fprintf(&pre, "snd_%s(&%s, *%s); ", m, enc, field)
					box := fmt.Sprintf("env->c%d", i)
					fmt.Fprintf(&body, " %s %s", heapStore("env", box, boxAlloc(v.Type), false), heapStore(box, "*"+box, "rcv_"+m+"(d)", false))
				} else {
					fmt.Fprintf(&pre, "snd_%s(&%s, %s); ", m, enc, field)
					fmt.Fprintf(&body, " %s", heapStore("env", fmt.Sprintf("env->c%d", i), "rcv_"+m+"(d)", false))
				}
			}
			args = append(args, "env")
		} else {
			args = append(args, "NULL")
		}
		callee = lam
	} else {
		fmt.Fprintf(&pre, "vx_enc %s = {0}; ", enc)
		callee = funcName(g.info.Uses[arg.(*ast.Ident)].(*types.Func))
	}
	run := c.Builtin == "isolate.run"
	if ft.Async {
		// An async function runs as a task of the isolate's own loop, which
		// the isolate drives until the task is done.
		start := "sp_" + callee + "()"
		if _, ok := arg.(*ast.FuncLit); ok {
			start = fmt.Sprintf("%s((vx_fn){(void *)%s, %s})", g.valueSpawner(ft), callee, args[0])
		}
		fmt.Fprintf(&body, " vx_future *fut = %s;", start)
		if ft.Throws != nil {
			fmt.Fprintf(&body, " void *err = vx_run(fut, %d);", g.lineOf(e))
		} else {
			fmt.Fprintf(&body, " vx_run(fut, %d);", g.lineOf(e))
		}
		if run && ft.Result != types.Void {
			fmt.Fprintf(&body, " %s = *(%s *)fut->value;", decl(ft.Result, "r"), ctype(ft.Result))
		}
	} else {
		if ft.Throws != nil {
			body.WriteString(" void *err = NULL;")
			args = append(args, "&err")
		}
		call := callee + "(" + strings.Join(args, ", ") + ")"
		if run && ft.Result != types.Void {
			fmt.Fprintf(&body, " %s = %s;", decl(ft.Result, "r"), call)
		} else {
			fmt.Fprintf(&body, " %s;", call)
		}
	}
	if run {
		body.WriteString(" vx_enc e = {0};")
		if ft.Throws != nil {
			m := g.codec(ft.Throws)
			fmt.Fprintf(&body, " if (err) {%s snd_%s(&e, (%s)err); vx_post(parent, f, vx_enc_done(&e), %s, true); return; }",
				g.moveResult(ft.Throws, "err", true), m, ctype(ft.Throws), g.filler(ft.Throws, false))
		}
		fill := "NULL"
		if ft.Result != types.Void {
			body.WriteString(g.moveResult(ft.Result, "r", false))
			fmt.Fprintf(&body, " snd_%s(&e, r);", g.codec(ft.Result))
			fill = g.filler(ft.Result, false)
		}
		fmt.Fprintf(&body, " vx_post(parent, f, vx_enc_done(&e), %s, false);", fill)
	} else {
		body.WriteString(" (void)parent; (void)f;")
	}
	body.WriteString(" }\n")
	g.cur.lams.WriteString(body.String())
	if run {
		return fmt.Sprintf("({ %svx_isolate_run(%s, &%s, %s, %s); })", pre.String(), entry, enc, valueSize(ft.Result), layoutOf(ft.Result))
	}
	return fmt.Sprintf("({ %svx_isolate_start(%s, &%s, NULL); })", pre.String(), entry, enc)
}

// Generates a call of a channel's method.
func (g *gen) channelCall(e *ast.CallExpr, c *types.Call, ch *types.Channel, cs []string, line int) string {
	switch c.Builtin {
	case "send":
		x, en := g.temp(), g.temp()
		return fmt.Sprintf("({ vx_chan *%s_c = %s; %s = %s; vx_enc %s = {0}; snd_%s(&%s, %s); vx_chan_send(%s_c, &%s, %d); })",
			x, cs[0], decl(ch.Elem, x), cs[1], en, g.codec(ch.Elem), en, x, x, en, line)
	case "receive":
		opt := &types.Optional{Elem: ch.Elem}
		return fmt.Sprintf("vx_chan_receive(%s, %s, sizeof(%s), %s)", cs[0], g.filler(ch.Elem, true), ctype(opt), layoutOf(opt))
	case "receiveSync":
		b, r := g.temp(), g.temp()
		return fmt.Sprintf("({ char *%s = vx_chan_receive_sync(%s); %s %s = {0}; if (%s) { %s(%s, &%s); vx_msg_free(%s); } %s; })",
			b, cs[0], ctype(&types.Optional{Elem: ch.Elem}), r, b, g.filler(ch.Elem, true), b, r, b, r)
	}
	return fmt.Sprintf("vx_chan_close(%s)", cs[0])
}
