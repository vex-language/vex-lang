package types

import (
	"fmt"
	"slices"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
)

// The built-in constraints a type parameter can require.
var constraintNames = []string{"Equatable", "Comparable", "Hashable", "Codable", "Identity"}

// How deeply generic code may instantiate more generic code, which stops
// functions like `fn f<T>(x: T) { f([x]) }` from creating types forever.
const maxInstanceDepth = 32

// The most types the arguments of one instance may be made of.
const maxInstanceSize = 1024

// A generic function: its declaration, type parameters and instances.
type genericFunc struct {
	decl   *ast.FuncDecl
	params []*TypeParam
	insts  map[string]*Func

	// The function as seen by generic code, with its own type parameters.
	tmpl *Func

	// Set when checking the generic body found errors, so instances
	// don't repeat them with concrete types.
	failed bool
}

// A generic struct: its declaration, type parameters and instances.
type genericStruct struct {
	decl   *ast.StructDecl
	params []*TypeParam
	insts  map[string]*Struct
	tmpl   *Struct
	failed bool

	// Set when the struct lists the built-in `Identity`.
	identity bool
}

// Returns the type parameters of a struct, enum, function or method
// declared by [tps], which may have defaults.
func (c *checker) defaultedTypeParams(tps []*ast.TypeParam) []*TypeParam {
	out := c.declareTypeParams(tps)
	defaulted := ""
	for n, tp := range tps {
		if tp.Default == nil {
			if defaulted != "" {
				c.errorAt(tp, fmt.Sprintf("give it a default, or move it before %s", defaulted), "type parameter '%s' needs a default, since '%s' before it has one", tp.Name.Name, defaulted)
			}
			continue
		}
		if defaulted == "" {
			defaulted = tp.Name.Name
		}
		c.typeDefault(out, n, tp)
	}
	return out
}

// Resolves the default of the type parameter [tp], the [n]th of [params],
// once every type is declared, and checks its constraints once every
// conformance is known.
func (c *checker) typeDefault(params []*TypeParam, n int, tp *ast.TypeParam) {
	p := params[n]
	later := map[string]bool{}
	for _, q := range params[n:] {
		later[q.Name] = true
	}
	ok := true
	ast.Inspect(tp.Default, func(x ast.Node) bool {
		if nt, isNamed := x.(*ast.NamedType); isNamed && nt.Module == "" && later[nt.Name] && ok {
			what := "type parameter '" + nt.Name + "', declared after it"
			if nt.Name == p.Name {
				what = "itself"
			}
			c.errorAt(nt, "use a type, or a type parameter declared before it", "the default of '%s' can't use %s", p.Name, what)
			ok = false
		}
		return ok
	})
	if !ok {
		return
	}
	env := map[string]Type{}
	for k, t := range c.env {
		env[k] = t
	}
	for _, q := range params[:n] {
		env[q.Name] = q
	}
	for _, q := range params[n:] {
		delete(env, q.Name)
	}
	u := c.unit
	resolve := func() {
		saved := c.unit
		c.setUnit(u)
		c.withEnv(env, func() { p.Default = c.resolveType(tp.Default) })
		c.setUnit(saved)
		if p.Default == Invalid {
			return
		}
		check := func() {
			if c.defaultsChecked[tp] {
				return
			}
			c.defaultsChecked[tp] = true
			saved := c.unit
			c.setUnit(u)
			c.meetsConstraints(p, p.Default, tp.Default, "the default", bindOf(params, paramTypes(params)))
			c.setUnit(saved)
		}
		if c.conformed {
			check()
		} else {
			c.defaultChecks = append(c.defaultChecks, check)
		}
	}
	if c.typesDeclared {
		resolve()
	} else {
		c.pendingDefaults = append(c.pendingDefaults, resolve)
	}
}

// Resolves the type parameter defaults declared so far, now that every
// type is declared.
func (c *checker) resolveDefaults() {
	c.typesDeclared = true
	for _, f := range c.pendingDefaults {
		f()
	}
	c.pendingDefaults = nil
}

// Returns how many of [params] must be written before the rest take
// their defaults.
func requiredParams(params []*TypeParam) int {
	n := 0
	for i, p := range params {
		if p.Default == nil {
			n = i + 1
		}
	}
	return n
}

// Describes how many type arguments [params] take, such as "2 type
// arguments" or "1 to 2 type arguments".
func typeArgCount(params []*TypeParam) string {
	need := requiredParams(params)
	if need == len(params) {
		return plural(need, "type argument")
	}
	return fmt.Sprintf("%d to %d type arguments", need, len(params))
}

// Returns [args], written for the first of [params], followed by the
// defaults of the rest. Reports at [at], and returns nil, when too few or
// too many are written for [callee].
func (c *checker) withDefaults(params []*TypeParam, args []Type, at ast.Node, callee string) []Type {
	if len(args) < requiredParams(params) || len(args) > len(params) {
		c.errorAt(at, c.typeArgsHint(at, callee, len(args)), "%s takes %s, found %d", callee, typeArgCount(params), len(args))
		return nil
	}
	out := slices.Clone(args)
	for _, p := range params[len(args):] {
		out = append(out, c.typeDefaultOf(p, bindOf(params, out)))
	}
	return out
}

// Reports whether the type arguments [args] of the type [te] meet the
// constraints of [params], reporting the first that doesn't at the
// argument written for it, or at [te] for a default.
func (c *checker) argsMeet(te *ast.NamedType, params []*TypeParam, args []Type) bool {
	for i, p := range params {
		if args[i] == Invalid {
			return false
		}
		var at ast.Node = te
		if i < len(te.Args) {
			at = te.Args[i]
		}
		if !c.meetsConstraints(p, args[i], at, te.Name, bindOf(params, args)) {
			return false
		}
	}
	return true
}

// Returns the default of [p] with the type parameters before it replaced
// by their arguments in [bound].
func (c *checker) typeDefaultOf(p *TypeParam, bound map[*TypeParam]Type) Type {
	if hasTypeParam(p.Default) {
		return c.substType(p.Default, bound)
	}
	return p.Default
}

// Returns the type parameters declared by [tps], which can't have
// defaults.
func (c *checker) typeParams(tps []*ast.TypeParam) []*TypeParam {
	for _, tp := range tps {
		if tp.Default != nil {
			c.errorAt(tp.Default, "remove the default", "only type parameters of structs, enums, functions and methods can have defaults")
			break
		}
	}
	return c.declareTypeParams(tps)
}

// Returns the type parameters declared by [tps], reporting bad names and
// unknown constraints.
func (c *checker) declareTypeParams(tps []*ast.TypeParam) []*TypeParam {
	var out []*TypeParam
	seen := map[string]bool{}
	env := map[string]Type{}
	for n, t := range c.env {
		env[n] = t
	}
	for _, tp := range tps {
		p := &TypeParam{Name: tp.Name.Name}
		if !c.reserved(tp.Name, "a type parameter") && seen[p.Name] {
			c.errorAt(tp.Name, "", "type parameter '%s' is declared twice", p.Name)
		}
		seen[p.Name] = true
		env[p.Name] = p
		out = append(out, p)
	}
	saved := c.env
	c.env = env
	defer func() { c.env = saved }()
	defer func() {
		// Constraints an interface lists, such as Hashable, must be known
		// when the signature using the parameter is resolved.
		for _, p := range out {
			for _, i := range p.Ifaces {
				c.ifaceMembers(i)
			}
		}
	}()
	for n, tp := range tps {
		p := out[n]
		for _, id := range tp.Constraints {
			c.qualifyType(id)
			if len(id.Args) > 0 || c.genIfaces[id.Name] != nil || c.aliases[id.Name] != nil {
				switch t := c.resolveType(id).(type) {
				case *Interface:
					p.Ifaces = append(p.Ifaces, t)
				default:
					if t != Invalid && c.aliases[id.Name] != nil && len(id.Args) == 0 {
						c.errorAt(id, "use an interface", "'%s' names %s, not an interface", id.Name, t)
					} else if t != Invalid {
						c.errorAt(id, "use an interface", "'%s' is not an interface", t)
					}
				}
				continue
			}
			if id.Module != "" {
				if i := c.qualifiedIface(id, false); i != nil {
					p.Ifaces = append(p.Ifaces, i)
				}
				continue
			}
			if i := c.interfaces[id.Name]; i != nil {
				p.Ifaces = append(p.Ifaces, i)
				continue
			}
			known := false
			for _, n := range constraintNames {
				known = known || n == id.Name
			}
			if !known {
				names := append([]string(nil), constraintNames...)
				for n := range c.interfaces {
					names = append(names, n)
				}
				hint := didYouMean(id.Name, names)
				if hint == "" {
					hint = "use an interface, or Equatable (==), Comparable (< >), Hashable (map keys), Codable (JSON) or Identity (== as ===)"
				}
				if _, _, what := c.declared(id.Name); what != "" {
					c.errorAt(id, hint, "'%s' is %s, not an interface", id.Name, what)
					continue
				}
				c.errorAt(id, hint, "unknown constraint '%s'", id.Name)
				continue
			}
			p.Constraints = append(p.Constraints, id.Name)
		}
	}
	return out
}

// Returns the type parameters of [params] mapped to [args].
func envOf(params []*TypeParam, args []Type) map[string]Type {
	env := map[string]Type{}
	for i, p := range params {
		env[p.Name] = args[i]
	}
	return env
}

func paramTypes(params []*TypeParam) []Type {
	out := make([]Type, len(params))
	for i, p := range params {
		out[i] = p
	}
	return out
}

// Runs [f] with type names resolving through [env], and no other type
// parameters in scope.
func (c *checker) withEnv(env map[string]Type, f func()) {
	saved := c.env
	c.env = env
	defer func() { c.env = saved }()
	f()
}

// Runs [f] with fresh tables for what is learned about expressions, so
// checking generic code or trying out arguments leaves nothing behind for
// the code generator. Errors are kept only when [keepErrors] is set.
func (c *checker) scratch(keepErrors bool, f func()) {
	i := c.info
	saved := *i
	i.Types = map[ast.Expr]Type{}
	i.Uses = map[*ast.Ident]any{}
	i.Defs = map[*ast.Ident]*Var{}
	i.Calls = map[*ast.CallExpr]*Call{}
	i.Members = map[*ast.MemberExpr]*Member{}
	i.Selves = map[*ast.FuncDecl]*Var{}
	i.Captures = map[*ast.FuncLit][]*Var{}
	i.CaseValues = map[ast.Expr]*Case{}
	i.ImplicitConsts = map[*ast.ImplicitMember]*Const{}
	i.Wraps = map[ast.Expr]*Optional{}
	i.Converts = map[ast.Expr]Type{}
	i.ThrowingRefs = map[ast.Expr]bool{}
	i.Elements = map[*ast.ExprStmt]ast.Expr{}
	i.IfValues = map[*ast.ExprStmt]*ast.IfExpr{}
	i.Known = map[ast.Expr]bool{}
	i.TypeTests = map[*ast.TypeTest]Type{}
	i.PatternTests = map[ast.Pattern]Type{}
	i.Chains = map[ast.Expr]bool{}
	i.TearOffs = map[*ast.MemberExpr]ast.Expr{}
	i.Operators = map[ast.Node]*Func{}
	i.IndexSets = map[*ast.IndexExpr]*Func{}
	i.Matches = map[*ast.MatchExpr]*Match{}
	i.PatternTypes = map[ast.Pattern]Type{}
	i.PatternCases = map[ast.Pattern]*Case{}
	i.PatternStructs = map[*ast.CasePattern]*Struct{}
	i.PatternVars = map[ast.Pattern][]*Var{}
	i.Throwing = map[ast.Expr]Type{}
	i.Spawns = map[*ast.CallExpr]bool{}
	i.Iterables = map[*ast.ForStmt]*Interface{}
	i.Tries = map[*ast.TryExpr]*Try{}
	errs := c.errs
	if !keepErrors {
		c.errs = nil
	}
	locals := len(c.locals)
	c.scratching++
	defer func() {
		c.scratching--
		// Locals declared here are used only in the maps put back below.
		if keepErrors {
			c.warnUnused(locals)
		}
		c.locals = c.locals[:locals]
		if !keepErrors {
			i.Warnings = saved.Warnings
		} else {
			c.keepTemplate()
		}
		i.Types, i.Uses, i.Defs, i.Calls, i.Members = saved.Types, saved.Uses, saved.Defs, saved.Calls, saved.Members
		i.Selves, i.Captures, i.CaseValues, i.Wraps, i.Converts = saved.Selves, saved.Captures, saved.CaseValues, saved.Wraps, saved.Converts
		i.TypeTests, i.PatternTests = saved.TypeTests, saved.PatternTests
		i.Elements, i.IfValues, i.Spawns, i.ThrowingRefs, i.TearOffs = saved.Elements, saved.IfValues, saved.Spawns, saved.ThrowingRefs, saved.TearOffs
		i.Iterables = saved.Iterables
		i.Operators, i.IndexSets = saved.Operators, saved.IndexSets
		i.Chains, i.Matches, i.Throwing, i.Tries = saved.Chains, saved.Matches, saved.Throwing, saved.Tries
		i.Known, i.ImplicitConsts = saved.Known, saved.ImplicitConsts
		i.PatternTypes, i.PatternCases, i.PatternStructs, i.PatternVars = saved.PatternTypes, saved.PatternCases, saved.PatternStructs, saved.PatternVars
		if !keepErrors {
			c.errs = errs
			if r := recover(); r != nil {
				if _, ok := r.(tooMany); !ok {
					panic(r)
				}
			}
		}
	}()
	f()
}

// Reports whether [t] mentions a type parameter.
func hasTypeParam(t Type) bool {
	switch t := t.(type) {
	case *TypeParam:
		return true
	case *List:
		return hasTypeParam(t.Elem)
	case *Map:
		return hasTypeParam(t.Key) || hasTypeParam(t.Value)
	case *Set:
		return hasTypeParam(t.Elem)
	case *Optional:
		return hasTypeParam(t.Elem)
	case *Future:
		return hasTypeParam(t.Elem) || hasTypeParam(t.Throws)
	case *Channel:
		return hasTypeParam(t.Elem)
	case *Stream:
		return hasTypeParam(t.Elem)
	case *Record:
		for _, f := range t.FieldTypes() {
			if hasTypeParam(f) {
				return true
			}
		}
		return false
	case *FuncType:
		for _, p := range t.Params {
			if hasTypeParam(p) {
				return true
			}
		}
		return hasTypeParam(t.Result) || hasTypeParam(t.Throws)
	case *Struct:
		return t.abstract
	case *Enum:
		return t.abstract
	case *Interface:
		return t.abstract
	}
	return false
}

// Returns a key that identifies [ts] exactly. Unlike their names, it tells
// apart type parameters that share a name, such as the T of two structs.
func typeKey(ts []Type) string {
	parts := make([]string, len(ts))
	for i, t := range ts {
		parts[i] = keyOf(t)
	}
	return strings.Join(parts, ", ")
}

func keyOf(t Type) string {
	switch t := t.(type) {
	case *TypeParam:
		return fmt.Sprintf("%s#%p", t.Name, t)
	case *List:
		return "[" + keyOf(t.Elem) + "]"
	case *Map:
		return "[" + keyOf(t.Key) + ": " + keyOf(t.Value) + "]"
	case *Set:
		return "Set<" + keyOf(t.Elem) + ">"
	case *Optional:
		return keyOf(t.Elem) + "?"
	case *Channel:
		return "Channel<" + keyOf(t.Elem) + ">"
	case *Stream:
		if t.Controller {
			return "StreamController<" + keyOf(t.Elem) + ">"
		}
		return "Stream<" + keyOf(t.Elem) + ">"
	case *Record:
		var b strings.Builder
		b.WriteString("(")
		for i, n := range t.FieldNames() {
			b.WriteString(n + ":" + keyOf(t.FieldTypes()[i]) + ",")
		}
		return b.String() + ")"
	case *Future:
		if t.Throws != nil {
			return "Future<" + keyOf(t.Elem) + ", " + keyOf(t.Throws) + ">"
		}
		return "Future<" + keyOf(t.Elem) + ">"
	case *FuncType:
		parts := make([]string, len(t.Params))
		for i, p := range t.Params {
			parts[i] = keyOf(p)
		}
		s := "fn(" + strings.Join(parts, ", ") + ")" + throwsString(t.Throws)
		if t.Result != nil && t.Result != Void {
			s += " -> " + keyOf(t.Result)
		}
		return s
	case *Struct:
		if t.generic != nil {
			return t.Base + "<" + typeKey(t.Args) + ">"
		}
		return plainName(t.Module, t.Name)
	case *Enum:
		if t.generic != nil {
			return t.Base + "<" + typeKey(t.Args) + ">"
		}
		return plainName(t.Module, t.Name)
	case *Interface:
		if t.generic != nil {
			return t.Base + "<" + typeKey(t.Args) + ">"
		}
		return plainName(t.Module, t.Name)
	case *Handle:
		return plainName(t.Module, t.Name)
	}
	return t.String()
}

// Returns the type arguments [ts] as an instance's name holds them, the
// same from every module.
func (c *checker) instanceArgs(ts []Type) string {
	return c.view.plain(func() string { return typeList(ts) })
}

func typeList(ts []Type) string {
	parts := make([]string, len(ts))
	for i, t := range ts {
		parts[i] = t.String()
	}
	return strings.Join(parts, ", ")
}

// --- Declarations ---

func (c *checker) declareGenericFunc(fd *ast.FuncDecl) {
	name := fd.Name.Name
	if c.reserved(fd.Name, "a function") || c.taken(fd.Name, "a function") {
		return
	}
	g := &genericFunc{decl: fd, insts: map[string]*Func{}}
	g.params = c.defaultedTypeParams(fd.TypeParams)
	c.genFuncs[name] = g
}

func (c *checker) declareGenericStruct(sd *ast.StructDecl) {
	name := sd.Name.Name
	if c.reserved(sd.Name, "a struct") || c.taken(sd.Name, "a struct") {
		return
	}
	g := &genericStruct{decl: sd, insts: map[string]*Struct{}, identity: c.listsIdentity(sd.Interfaces)}
	g.params = c.defaultedTypeParams(sd.TypeParams)
	c.genStructs[name] = g
}

// Reports, and returns true, if a top-level name is already declared.
// [kind] names what [id] declares, such as "an enum".
func (c *checker) taken(id *ast.Ident, kind string) bool {
	d, prev, what := c.declared(id.Name)
	if d == nil {
		return false
	}
	c.nameClash(id, kind, d, prev, what)
	return true
}

// Reports that [id], which declares [kind], reuses the name of [prev],
// the name of [d], which declares [what]. The error goes on whichever
// comes later in the file.
func (c *checker) nameClash(id *ast.Ident, kind string, d ast.Node, prev *ast.Ident, what string) {
	if c.units[d] == c.unit && prev.Pos().Offset > id.Pos().Offset {
		c.errorAt(prev, "", "'%s' is already declared as %s on line %d", id.Name, kind, id.Pos().Line)
		return
	}
	c.errorAt(id, "", "'%s' is already declared as %s on line %d", id.Name, what, prev.Pos().Line)
}

// Returns the top-level declaration of [name] in this module, its name
// and what it declares, such as "a struct", or nil when there is none.
func (c *checker) declared(name string) (d ast.Node, prev *ast.Ident, what string) {
	switch {
	case c.funcs[name] != nil:
		d, prev, what = c.funcs[name].Decl, c.funcs[name].Decl.Name, "a function"
	case c.genFuncs[name] != nil:
		d, prev, what = c.genFuncs[name].decl, c.genFuncs[name].decl.Name, "a function"
	case c.structs[name] != nil:
		d, prev, what = c.structs[name].Decl, c.structs[name].Decl.Name, "a struct"
	case c.genStructs[name] != nil:
		d, prev, what = c.genStructs[name].decl, c.genStructs[name].decl.Name, "a struct"
	case c.genEnums[name] != nil:
		d, prev, what = c.genEnums[name].decl, c.genEnums[name].decl.Name, "an enum"
	case c.enums[name] != nil:
		d, prev, what = c.enums[name].Decl, c.enums[name].Decl.Name, "an enum"
	case c.interfaces[name] != nil:
		d, prev, what = c.interfaces[name].Decl, c.interfaces[name].Decl.Name, "an interface"
	case c.genIfaces[name] != nil:
		d, prev, what = c.genIfaces[name].decl, c.genIfaces[name].decl.Name, "an interface"
	case c.handles[name] != nil:
		d, prev, what = c.handles[name].Decl, c.handles[name].Decl.Name, "an extern type"
	case c.aliases[name] != nil:
		d, prev, what = c.aliases[name].decl, c.aliases[name].decl.Name, "a typedef"
	}
	return
}

// Queues checks of every generic body with its type parameters left
// open, so mistakes are reported once, in terms of T.
func (c *checker) queueGenericBodies() {
	for _, d := range c.decls {
		back := c.enter(d)
		c.queueGenericBody(d)
		back()
	}
}

func (c *checker) queueGenericBody(d ast.Decl) {
	{
		switch d := d.(type) {
		case *ast.FuncDecl:
			g := c.genFuncs[d.Name.Name]
			if g == nil || g.decl != d {
				return
			}
			f := c.funcTemplate(g)
			c.jobs = append(c.jobs, func() {
				n := len(c.errs)
				c.scratch(true, func() {
					c.withEnv(envOf(g.params, paramTypes(g.params)), func() {
						c.paramDefaults(f)
						c.funcBody(f)
					})
				})
				g.failed = len(c.errs) > n
			})
		case *ast.EnumDecl:
			g := c.genEnums[d.Name.Name]
			if g == nil || g.decl != d {
				return
			}
			c.jobs = append(c.jobs, func() {
				n := len(c.errs)
				e := c.enumTemplate(g)
				c.scratch(true, func() {
					c.withEnv(envOf(g.params, paramTypes(g.params)), func() {
						c.enumBodies(e)
					})
				})
				g.failed = len(c.errs) > n
			})
		case *ast.StructDecl:
			g := c.genStructs[d.Name.Name]
			if g == nil || g.decl != d {
				return
			}
			c.jobs = append(c.jobs, func() {
				n := len(c.errs)
				s := c.structTemplate(g)
				c.scratch(true, func() {
					c.withEnv(envOf(g.params, paramTypes(g.params)), func() {
						c.structBodies(s)
					})
				})
				g.failed = len(c.errs) > n
			})
		case *ast.InterfaceDecl:
			g := c.genIfaces[d.Name.Name]
			if g == nil || g.decl != d {
				return
			}
			c.jobs = append(c.jobs, func() {
				n := len(c.errs)
				i := c.ifaceTemplate(g)
				c.scratch(true, func() {
					c.withEnv(envOf(g.params, i.Args), func() { c.ifaceBodies(i) })
				})
				g.failed = len(c.errs) > n
			})
		}
	}
}

// Returns [g] as seen by generic code, with its own type parameters.
func (c *checker) funcTemplate(g *genericFunc) *Func {
	if g.tmpl == nil {
		defer c.enter(g.decl)()
		g.tmpl = &Func{Name: g.decl.Name.Name, Module: c.mod, Decl: g.decl, TypeArgs: paramTypes(g.params)}
		c.once(func() {
			c.withEnv(envOf(g.params, paramTypes(g.params)), func() { c.signature(g.tmpl) })
		})
	}
	return g.tmpl
}

func (c *checker) structTemplate(g *genericStruct) *Struct {
	if g.tmpl == nil {
		c.once(func() { g.tmpl = c.instStruct(g, paramTypes(g.params), nil) })
	}
	return g.tmpl
}

// Returns the structs and enums with the templates of every module's
// generic ones, which are checked in place of their instances.
func (c *checker) withTemplates() ([]*Struct, []*Enum) {
	structs := slices.Clip(c.info.Structs)
	enums := slices.Clip(c.info.Enums)
	for _, d := range c.decls {
		back := c.enter(d)
		switch d := d.(type) {
		case *ast.StructDecl:
			if g := c.genStructs[d.Name.Name]; g != nil && g.decl == d {
				if t := c.structTemplate(g); t != nil {
					structs = append(structs, t)
				}
			}
		case *ast.EnumDecl:
			if g := c.genEnums[d.Name.Name]; g != nil && g.decl == d {
				if t := c.enumTemplate(g); t != nil {
					enums = append(enums, t)
				}
			}
		}
		back()
	}
	return structs, enums
}

// Runs [f], which builds something that is kept and never built again,
// keeping the errors it reports even inside a speculative check.
func (c *checker) once(f func()) {
	n := len(c.errs)
	f()
	if c.scratching > 0 && len(c.errs) > n {
		c.lasting = append(c.lasting, c.errs[n:]...)
	}
}

// Checks the field defaults and method bodies of [s].
func (c *checker) structBodies(s *Struct) {
	defer c.enter(s.Decl)()
	c.scope = &scope{vars: map[string]*Var{}}
	for _, f := range s.Fields {
		if f.Default != nil {
			c.assignable(f.Type, c.expr(f.Default, f.Type), f.Default, "default of '"+f.Name+"'")
		}
	}
	c.debugDefaults(s)
	c.scope = nil
	for _, m := range plainMethods(s.Methods) {
		c.paramDefaults(m)
		c.funcBody(m)
	}
	if s.Init != nil {
		c.funcBody(s.Init)
	}
}

// Checks the parameter defaults of [f].
func (c *checker) paramDefaults(f *Func) {
	defer c.enter(f.Decl)()
	c.scope = &scope{vars: map[string]*Var{}}
	for _, p := range f.Params {
		if p.Default != nil {
			c.assignable(p.Type, c.expr(p.Default, p.Type), p.Default, "default of '"+p.Name+"'")
		}
	}
	c.scope = nil
}

// Reports whether [f] belongs to an instance of a generic, whose body is
// checked by its own job.
func instanced(f *Func) bool {
	return f.copied || f.PerType || f.TypeArgs != nil || f.Owner != nil && f.Owner.generic != nil || f.Enum != nil && f.Enum.generic != nil || f.Iface != nil && f.Iface.generic != nil
}

// --- Instances ---

// Returns the instance of [g] for [args], creating it on first use. [at]
// is where the instance is needed, for errors; it is nil for templates.
func (c *checker) instStruct(g *genericStruct, args []Type, at ast.Node) *Struct {
	key := typeKey(args)
	if s := g.insts[key]; s != nil {
		return s
	}
	abstract := false
	for _, a := range args {
		abstract = abstract || hasTypeParam(a)
	}
	if !c.deepEnough(at, g.decl.Name.Name, args, abstract) {
		return nil
	}
	defer c.enter(g.decl)()
	s := &Struct{Name: g.decl.Name.Name + "<" + c.instanceArgs(args) + ">", Module: c.mod, Base: g.decl.Name.Name, Args: args, Decl: g.decl, generic: g, abstract: abstract, identity: g.identity}
	if !abstract {
		s.Decl = ast.Clone(g.decl)
		c.callerDefaults(s.Decl)
		c.registerClone(s.Decl, g.decl)
		c.info.Structs = append(c.info.Structs, s)
	}
	g.insts[key] = s
	env := envOf(g.params, args)
	c.withEnv(env, func() { c.structMembers(s) })
	if !abstract {
		depth := c.depth + 1
		c.jobs = append(c.jobs, func() {
			c.runInstance(depth, g.failed, func() {
				c.withEnv(env, func() { c.structBodies(s) })
			})
		})
	}
	return s
}

func (c *checker) instFunc(g *genericFunc, args []Type, at ast.Node) *Func {
	key := typeKey(args)
	if f := g.insts[key]; f != nil {
		return f
	}
	abstract := false
	for _, a := range args {
		abstract = abstract || hasTypeParam(a)
	}
	if !c.deepEnough(at, g.decl.Name.Name, args, abstract) {
		return nil
	}
	defer c.enter(g.decl)()
	f := &Func{Name: g.decl.Name.Name, Module: c.mod, Decl: g.decl, TypeArgs: args}
	if !abstract {
		f.Decl = ast.Clone(g.decl)
		c.callerDefaults(f.Decl)
		c.register(f.Decl, c.units[g.decl])
		c.info.FuncOf[f.Decl] = f
		c.info.Funcs = append(c.info.Funcs, f)
	}
	g.insts[key] = f
	env := envOf(g.params, args)
	c.withEnv(env, func() { c.signature(f) })
	if !abstract {
		depth := c.depth + 1
		c.jobs = append(c.jobs, func() {
			c.runInstance(depth, g.failed, func() {
				c.withEnv(env, func() {
					c.paramDefaults(f)
					c.funcBody(f)
				})
			})
		})
	}
	return f
}

// Reports whether an instance of [name] with type arguments [args] may be
// created, reporting an error at [at] when not. Instances may not nest too
// deeply, and their arguments may not grow without end, as in
// `struct Node<T> { kids: [Node<[T]>] }`.
func (c *checker) deepEnough(at ast.Node, name string, args []Type, abstract bool) bool {
	deep, size := 0, 0
	for _, a := range args {
		d, n := nesting(a)
		deep, size = max(deep, d), size+n
	}
	if deep <= maxInstanceDepth && size <= maxInstanceSize && (abstract || c.depth < maxInstanceDepth) {
		return true
	}
	if at != nil && !c.tooDeep[name] {
		if c.tooDeep == nil {
			c.tooDeep = map[string]bool{}
		}
		c.tooDeep[name] = true
		c.errorAt(at, "make sure generic code doesn't call itself with ever larger types, such as [T], then [[T]]",
			"generic '%s' is used with types nested too deeply", name)
	}
	return false
}

// Runs the checks of an instance at [depth]. When its generic body already
// had errors, the instance's errors are dropped, since they would repeat
// them with concrete types.
func (c *checker) runInstance(depth int, failed bool, f func()) {
	saved := c.depth
	c.depth = depth
	defer func() { c.depth = saved }()
	if failed {
		c.scratch(false, f)
		return
	}
	f()
}

// --- Calls ---

func (c *checker) genericFuncCall(e *ast.CallExpr, g *genericFunc, want Type) Type {
	tmpl := c.funcTemplate(g)
	name := g.decl.Name.Name
	args := c.inferTypeArgs(e, g.params, c.paramSlots(tmpl), tmpl.Result, want, name)
	if args == nil {
		return Invalid
	}
	f := c.instFunc(g, args, e)
	if f == nil {
		c.checkArgs(e)
		return Invalid
	}
	c.info.Calls[e] = &Call{Kind: FuncCall, Func: f, Args: c.bind(e, c.paramSlots(f), name)}
	return f.Result
}

func (c *checker) genericStructCall(e *ast.CallExpr, g *genericStruct, want Type) Type {
	tmpl := c.structTemplate(g)
	name := g.decl.Name.Name
	args := c.inferTypeArgs(e, g.params, c.ctorSlots(tmpl), tmpl, want, name)
	if args == nil {
		return Invalid
	}
	s := c.instStruct(g, args, e)
	if s == nil {
		c.checkArgs(e)
		return Invalid
	}
	c.info.Calls[e] = c.construction(e, s, name)
	return s
}

func fieldSlots(s *Struct) []slot {
	var slots []slot
	for _, f := range s.Fields {
		if !f.ByInit {
			slots = append(slots, slot{name: f.Name, typ: f.Type, def: f.Default})
		}
	}
	return slots
}

// Works out the type arguments of a call of a generic [callee], from the
// type arguments written at the call or else from its arguments and the
// type the context expects. Returns nil after reporting an error.
func (c *checker) inferTypeArgs(e *ast.CallExpr, params []*TypeParam, slots []slot, result, want Type, callee string) []Type {
	return c.inferBound(e, &binding{params: params, types: map[*TypeParam]Type{}}, slots, result, want, callee)
}

// Works like [inferTypeArgs], for type parameters some of which [b]
// already binds; written type arguments are for the others.
func (c *checker) inferBound(e *ast.CallExpr, b *binding, slots []slot, result, want Type, callee string) []Type {
	params := b.params
	if len(e.TypeArgs) > 0 {
		var args []Type
		for _, te := range e.TypeArgs {
			args = append(args, c.resolveType(te))
		}
		var open []*TypeParam
		for _, p := range params {
			if b.types[p] == nil {
				open = append(open, p)
			}
		}
		if args = c.withDefaults(open, args, e.TypeArgs[0], callee); args == nil {
			c.checkArgs(e)
			return nil
		}
		for i, p := range open {
			if i < len(e.TypeArgs) {
				b.types[p] = args[i]
			} else {
				// Defaults may name the parameters bound before them.
				b.types[p] = c.typeDefaultOf(p, b.types)
			}
		}
	} else {
		c.inferSeeded(e, b, slots, result, want)
		c.inferFromConstraints(b)
		// A result that is only a type parameter the arguments leave open
		// takes the whole optional expected, so `let a: int? = decode()`
		// decodes an int?.
		if tp, ok := result.(*TypeParam); ok && b.types[tp] == nil && want != nil {
			if o := c.optWants[e]; o != nil && Identical(o.Elem, want) {
				b.types[tp] = o
			}
		}
		if want != nil {
			// The expected type wins where the arguments fit it, so
			// `let b: Box<Shape> = Box(v: Circle())` gives a Box<Shape>.
			w := &binding{params: params, types: map[*TypeParam]Type{}}
			w.unifyResult(result, want)
			for p, t := range w.types {
				if got := b.types[p]; got != nil && !Identical(got, t) && assignableType(t, got) {
					b.types[p] = t
				}
			}
			b.unifyResult(result, want)
		}
	}
	for _, p := range params {
		// Neither the arguments nor the expected type tell this one, so
		// it takes its default. A closure returning only nil binds it to
		// void, which tells nothing either.
		if (b.types[p] == nil || b.types[p] == Void) && p.Default != nil {
			b.types[p] = c.typeDefaultOf(p, b.types)
		}
	}
	args := make([]Type, len(params))
	for i, p := range params {
		t := b.types[p]
		switch {
		case t == nil || t == Void:
			c.checkArgs(e)
			c.errorAt(e.Fn, fmt.Sprintf("write it: %s<%s>(...)", callee, typeParamExample(params)), "can't tell the type of %s in this call to %s", p.Name, callee)
			return nil
		case t == Invalid:
			c.checkArgs(e)
			return nil
		}
		if !c.meetsConstraints(p, t, e.Fn, callee, b.types) {
			c.checkArgs(e)
			return nil
		}
		args[i] = t
	}
	c.noteInferred(e, params, args, result)
	return args
}

func typeParamExample(params []*TypeParam) string {
	parts := make([]string, max(requiredParams(params), 1))
	for i := range parts {
		parts[i] = "int"
	}
	return strings.Join(parts, ", ")
}

func constraintHint(cst string) string {
	switch cst {
	case "Comparable":
		return "Comparable types are int, float, string, enums whose cases carry no values and structs that define operator < and operator =="
	case "Hashable":
		return "Hashable types are int, string, bool, Bytes, enums whose cases carry no values, records of those, and structs and enums that list Hashable"
	case "Codable":
		return codableHint(Void)
	case "Identity":
		return "Identity types are structs that list Identity or implement an interface that extends it, and those interfaces"
	}
	return "Equatable types are int, float, bool, string, Bytes, enums whose cases carry no values, structs that define operator ==, structs and enums that list Equatable or Hashable, and lists, maps, optionals and records of those"
}

// Reports whether [t] meets the built-in [constraint].
func satisfies(t Type, constraint string) bool {
	switch constraint {
	case "Equatable":
		return comparable(t)
	case "Comparable":
		return ordered(t)
	case "Hashable":
		return mapKeyType(t)
	case "Codable":
		return codable(t)
	case "Identity":
		switch t := t.(type) {
		case *Struct:
			return t.IdentityEq()
		case *Interface:
			return identityIface(t)
		case *TypeParam:
			return t.Has("Identity")
		}
	}
	return false
}

// Learns the type parameters in [b] from the arguments of [e], first
// seeding them from the type [want] the context expects of [result], so
// `let s: State<float?> = State(12.0)` makes a State<float?> and the
// argument widens as it would against a written type argument. When the
// arguments don't check cleanly against the seeded types, or [want] tells
// nothing, the arguments alone decide.
func (c *checker) inferSeeded(e *ast.CallExpr, b *binding, slots []slot, result, want Type) {
	_, bare := result.(*TypeParam)
	// A result that is only a type parameter, expected as an optional, is
	// left to the arguments and then the whole optional, as below.
	if bare && c.optWants[e] != nil {
		want = nil
	}
	if want != nil && want != Invalid && want != Void {
		w := &binding{params: b.params, types: map[*TypeParam]Type{}}
		w.unifyResult(result, want)
		s := &binding{params: b.params, types: map[*TypeParam]Type{}}
		seeded := false
		for _, p := range b.params {
			if t := b.types[p]; t != nil {
				s.types[p] = t
			} else if t := w.types[p]; t != nil && t != Void && !hasInvalid(t) {
				s.types[p] = t
				seeded = true
			}
		}
		if seeded {
			fits := true
			c.scratch(false, func() {
				fits = c.inferFromArgs(e, slots, s)
				for _, p := range b.params {
					if b.types[p] == nil && s.types[p] != nil {
						fits = fits && c.meetsConstraints(p, s.types[p], e.Fn, "", s.types)
					}
				}
				fits = fits && len(c.errs) == 0
			})
			if fits {
				b.types = s.types
				return
			}
		}
	}
	c.scratch(false, func() { c.inferFromArgs(e, slots, b) })
}

// Reports whether [t] is or contains [Invalid].
func hasInvalid(t Type) bool {
	switch t := t.(type) {
	case *List:
		return hasInvalid(t.Elem)
	case *Map:
		return hasInvalid(t.Key) || hasInvalid(t.Value)
	case *Set:
		return hasInvalid(t.Elem)
	case *Optional:
		return hasInvalid(t.Elem)
	case *Struct:
		for _, a := range t.Args {
			if hasInvalid(a) {
				return true
			}
		}
	case *Enum:
		for _, a := range t.Args {
			if hasInvalid(a) {
				return true
			}
		}
	}
	return t == Invalid
}

// Checks the arguments of [e] against [slots] to learn the type
// parameters in [b]. Each argument is checked with as much of its
// expected type as is already known, so closures get parameter types.
// Returns false when an argument doesn't fit the type parameters known
// before it was checked.
func (c *checker) inferFromArgs(e *ast.CallExpr, slots []slot, b *binding) bool {
	fits := true
	check := func(a ast.Expr, typ Type) Type {
		known := b.subst(typ)
		t := c.expr(a, b.partial(typ))
		switch {
		case t == Invalid:
		case known != nil:
			fits = fits && assignableType(known, t)
		default:
			// A generic instance that doesn't exist yet can't be converted
			// to, so the argument must name the known types exactly.
			g := &binding{params: b.params, types: map[*TypeParam]Type{}}
			g.unify(typ, t)
			for p, got := range g.types {
				if k := b.types[p]; k != nil && !Identical(k, got) {
					fits = false
				}
			}
		}
		return t
	}
	next, set := 0, make([]bool, len(slots))
	for _, a := range e.Args {
		for next < len(slots) && slots[next].hidden() {
			next++
		}
		i := -1
		if a.Name == nil {
			i = next
			next++
		} else {
			for j, s := range slots {
				if s.name == a.Name.Name {
					i = j
				}
			}
		}
		if i < 0 || i >= len(slots) || slots[i].hidden() {
			continue
		}
		set[i] = true
		b.unify(slots[i].typ, check(a.Value, slots[i].typ))
	}
	if i, _ := trailingSlot(slots); e.Trailing != nil && i >= 0 && !set[i] {
		s := slots[i]
		b.unify(s.typ, check(trailingLit(e, s.typ), s.typ))
	}
	return fits
}

// Type arguments being worked out for a call.
type binding struct {
	params []*TypeParam
	types  map[*TypeParam]Type
}

func (b *binding) owns(p *TypeParam) bool {
	for _, q := range b.params {
		if q == p {
			return true
		}
	}
	return false
}

// Learns type parameters by matching the parameter type [p] with the
// argument type [a]. The first type found for a parameter wins.
func (b *binding) unify(p, a Type) {
	if a == nil || a == Invalid {
		return
	}
	switch p := p.(type) {
	case *TypeParam:
		if b.owns(p) && b.types[p] == nil {
			b.types[p] = a
		}
	case *List:
		if a, ok := a.(*List); ok {
			b.unify(p.Elem, a.Elem)
		}
	case *Map:
		if a, ok := a.(*Map); ok {
			b.unify(p.Key, a.Key)
			b.unify(p.Value, a.Value)
		}
	case *Set:
		if a, ok := a.(*Set); ok {
			b.unify(p.Elem, a.Elem)
		}
	case *Optional:
		if ao, ok := a.(*Optional); ok {
			b.unify(p.Elem, ao.Elem)
		} else {
			b.unify(p.Elem, a)
		}
	case *Future:
		if a, ok := a.(*Future); ok {
			b.unify(p.Elem, a.Elem)
		}
	case *Channel:
		if a, ok := a.(*Channel); ok {
			b.unify(p.Elem, a.Elem)
		}
	case *Stream:
		if a, ok := a.(*Stream); ok && a.Controller == p.Controller {
			b.unify(p.Elem, a.Elem)
		}
	case *Record:
		if a, ok := a.(*Record); ok && sameShape(p, a) {
			at := a.FieldTypes()
			for i, t := range p.FieldTypes() {
				b.unify(t, at[i])
			}
		}
	case *FuncType:
		if a, ok := a.(*FuncType); ok && len(a.Params) == len(p.Params) {
			for i := range p.Params {
				b.unify(p.Params[i], a.Params[i])
			}
			b.unify(p.Result, a.Result)
		}
	case *Struct:
		if a, ok := a.(*Struct); ok && p.generic != nil && p.generic == a.generic {
			for i := range p.Args {
				b.unify(p.Args[i], a.Args[i])
			}
		}
	case *Enum:
		if a, ok := a.(*Enum); ok && p.generic != nil && p.generic == a.generic {
			for i := range p.Args {
				b.unify(p.Args[i], a.Args[i])
			}
		}
	case *Interface:
		if p.generic == nil {
			return
		}
		// A struct or enum passed as a generic interface tells its
		// arguments through the instance it implements.
		var ifaces []*Interface
		switch a := a.(type) {
		case *Interface:
			ifaces = a.All()
		case *Struct:
			ifaces = a.Interfaces
		case *Enum:
			ifaces = a.Interfaces
		case *TypeParam:
			for _, i := range a.Ifaces {
				ifaces = append(ifaces, i.All()...)
			}
		}
		for _, i := range ifaces {
			if i.generic == p.generic {
				for n := range p.Args {
					b.unify(p.Args[n], i.Args[n])
				}
				return
			}
		}
	}
}

// Like [binding.unify], matching the [result] of a call with the type
// [want] expected of it. A struct or enum result expected as a generic
// interface it implements learns its type parameters from the interface's
// arguments, so `ByState(.blue)` expected as a StateValue<Color> makes a
// ByState<Color>.
func (b *binding) unifyResult(result, want Type) {
	b.unify(result, want)
	if o, ok := want.(*Optional); ok {
		want = o.Elem
	}
	i, ok := want.(*Interface)
	if !ok || i.generic == nil {
		return
	}
	if o, ok := result.(*Optional); ok {
		result = o.Elem
	}
	var ifaces []*Interface
	switch r := result.(type) {
	case *Struct:
		ifaces = r.Interfaces
	case *Enum:
		ifaces = r.Interfaces
	}
	for _, j := range ifaces {
		if j.generic == i.generic {
			for n := range j.Args {
				b.unify(j.Args[n], i.Args[n])
			}
			return
		}
	}
}

// Returns [t] with the known type parameters filled in, or nil if one is
// still unknown. A function type whose result alone is unknown is kept
// with a nil result, so a closure can still learn its parameter types.
func (b *binding) partial(t Type) Type {
	if ft, ok := t.(*FuncType); ok {
		out := &FuncType{Throws: ft.Throws}
		for _, p := range ft.Params {
			q := b.subst(p)
			if q == nil {
				return nil
			}
			out.Params = append(out.Params, q)
		}
		out.Result = b.subst(ft.Result)
		return out
	}
	return b.subst(t)
}

// Returns [t] with the known type parameters filled in, or nil if one is
// still unknown. Generic struct types are only filled in when they need
// no new instance.
func (b *binding) subst(t Type) Type {
	switch t := t.(type) {
	case *TypeParam:
		if !b.owns(t) {
			return t
		}
		return b.types[t]
	case *List:
		if e := b.subst(t.Elem); e != nil {
			return &List{Elem: e}
		}
		return nil
	case *Map:
		k, v := b.subst(t.Key), b.subst(t.Value)
		if k == nil || v == nil {
			return nil
		}
		return &Map{Key: k, Value: v}
	case *Set:
		if e := b.subst(t.Elem); e != nil {
			return &Set{Elem: e}
		}
		return nil
	case *Optional:
		if e := b.subst(t.Elem); e != nil {
			return &Optional{Elem: e}
		}
		return nil
	case *Future:
		if e := b.subst(t.Elem); e != nil {
			return &Future{Elem: e, Throws: t.Throws}
		}
		return nil
	case *Channel:
		if e := b.subst(t.Elem); e != nil {
			return &Channel{Elem: e}
		}
		return nil
	case *Stream:
		if e := b.subst(t.Elem); e != nil {
			return &Stream{Elem: e, Controller: t.Controller}
		}
		return nil
	case *Record:
		var ts []Type
		for _, f := range t.FieldTypes() {
			s := b.subst(f)
			if s == nil {
				return nil
			}
			ts = append(ts, s)
		}
		return t.withTypes(ts)
	case *FuncType:
		out := &FuncType{Throws: t.Throws}
		for _, p := range t.Params {
			q := b.subst(p)
			if q == nil {
				return nil
			}
			out.Params = append(out.Params, q)
		}
		if out.Result = b.subst(t.Result); out.Result == nil {
			return nil
		}
		return out
	case *Struct:
		if t.generic == nil || !t.abstract {
			return t
		}
		args := make([]Type, len(t.Args))
		for i, a := range t.Args {
			if args[i] = b.subst(a); args[i] == nil {
				return nil
			}
		}
		if s := t.generic.insts[typeKey(args)]; s != nil {
			return s
		}
		return nil
	case *Enum:
		if t.generic == nil || !t.abstract {
			return t
		}
		args := make([]Type, len(t.Args))
		for i, a := range t.Args {
			if args[i] = b.subst(a); args[i] == nil {
				return nil
			}
		}
		if e := t.generic.insts[typeKey(args)]; e != nil {
			return e
		}
		return nil
	case *Interface:
		if t.generic == nil || !t.abstract {
			return t
		}
		args := make([]Type, len(t.Args))
		for i, a := range t.Args {
			if args[i] = b.subst(a); args[i] == nil {
				return nil
			}
		}
		if i := t.generic.insts[typeKey(args)]; i != nil {
			return i
		}
		return nil
	}
	return t
}

// --- Generic functions as values ---

// Returns the generic function [id] names when it is used as a value, or
// nil when the name means something else here.
func (c *checker) genFuncOf(id *ast.Ident) *genericFunc {
	if id.Module != "" {
		m := c.imported(id.Module)
		if m == nil {
			return nil
		}
		g := m.genFuncs[id.Name]
		if g != nil {
			c.private(id, m, c.reach(g.decl.Pub, g.decl.Internal, m), "function '"+id.Name+"'")
		}
		return g
	}
	if c.lookupVar(id.Name) != nil || id.Name == "self" {
		return nil
	}
	if owner := c.ownStruct(); owner != nil {
		if owner.Field(id.Name) != nil || owner.Property(id.Name) != nil || owner.Method(id.Name) != nil {
			return nil
		}
	}
	return c.genFuncs[id.Name]
}

// Checks the generic function [g] used as a value, taking its type
// arguments from the function type [want].
func (c *checker) genericFuncValue(id *ast.Ident, g *genericFunc, want Type) Type {
	tmpl := c.funcTemplate(g)
	b := &binding{params: g.params, types: map[*TypeParam]Type{}}
	if o, ok := want.(*Optional); ok {
		want = o.Elem
	}
	if ft, ok := want.(*FuncType); ok {
		b.unify(funcValue(tmpl), ft)
	}
	args := make([]Type, len(g.params))
	for i, p := range g.params {
		if b.types[p] == nil && p.Default != nil {
			b.types[p] = c.typeDefaultOf(p, b.types)
		}
		if args[i] = b.types[p]; args[i] == nil || args[i] == Invalid {
			c.errorAt(id, fmt.Sprintf("write its types: %s<%s>, or give the variable a function type", id.Name, typeParamExample(g.params)),
				"can't tell the type of %s for generic function '%s'", p.Name, id.Name)
			return Invalid
		}
		if !c.meetsConstraints(p, args[i], id, id.Name, bindOf(g.params, args)) {
			return Invalid
		}
	}
	return c.funcInstValue(id, g, args)
}

// Returns the instance of [g] for [args] used as a value named by [id].
func (c *checker) funcInstValue(id *ast.Ident, g *genericFunc, args []Type) Type {
	f := c.instFunc(g, args, id)
	if f == nil {
		return Invalid
	}
	c.info.Uses[id] = f
	if c.internalValue(id, f) {
		return Invalid
	}
	return funcValue(f)
}

// Checks `first<int>` used as a value.
func (c *checker) typeArgsValue(e *ast.TypeArgsExpr, want Type) Type {
	id, ok := e.X.(*ast.Ident)
	var g *genericFunc
	if ok {
		g = c.genFuncOf(id)
	}
	if g == nil {
		if eg := c.genEnumRef(e.X); eg != nil {
			hint := ""
			if len(eg.decl.Cases) > 0 {
				hint = fmt.Sprintf("use one of its cases, e.g. %s<...>.%s", eg.decl.Name.Name, eg.decl.Cases[0].Name.Name)
			}
			c.errorAt(e, hint, "'%s' is a type, not a value", eg.decl.Name.Name)
		} else if ok && id.Module == "" && c.genIfaces[id.Name] != nil && c.lookupVar(id.Name) == nil {
			c.errorAt(e, "", "'%s' is a type, not a value", id.Name)
		} else {
			c.expr(e.X, nil)
			c.errorAt(e, "", "only generic functions can be given type arguments here")
		}
		return Invalid
	}
	var args []Type
	for _, te := range e.Args {
		args = append(args, c.resolveType(te))
	}
	if args = c.withDefaults(g.params, args, e.Args[0], id.Name); args == nil {
		return Invalid
	}
	for i, p := range g.params {
		var at ast.Node = e
		if i < len(e.Args) {
			at = e.Args[i]
		}
		if args[i] == Invalid || !c.meetsConstraints(p, args[i], at, id.Name, bindOf(g.params, args)) {
			return Invalid
		}
	}
	t := c.funcInstValue(id, g, args)
	c.info.Types[id] = t
	return t
}

// Returns how deeply types are nested inside [t], 0 for a plain type, 1
// for `[int]`, and how many types it is made of in all.
func nesting(t Type) (depth, size int) {
	var parts []Type
	switch t := t.(type) {
	case *List:
		parts = []Type{t.Elem}
	case *Map:
		parts = []Type{t.Key, t.Value}
	case *Set:
		parts = []Type{t.Elem}
	case *Optional:
		parts = []Type{t.Elem}
	case *Future:
		parts = []Type{t.Elem}
	case *Channel:
		parts = []Type{t.Elem}
	case *Stream:
		parts = []Type{t.Elem}
	case *Record:
		parts = t.FieldTypes()
	case *FuncType:
		parts = append(append([]Type{}, t.Params...), t.Result)
	case *Struct:
		parts = t.Args
	case *Enum:
		parts = t.Args
	case *Interface:
		parts = t.Args
	}
	size = 1
	if len(parts) == 0 {
		return 0, size
	}
	for _, x := range parts {
		d, n := nesting(x)
		depth = max(depth, d)
		size += n
		if size > maxInstanceSize {
			break
		}
	}
	return depth + 1, size
}
