package codegen

import (
	"fmt"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Returns the call of extern function [f], which takes `...`, with the
// C code [cs] of the values of [args]: its parameters, then the arguments
// passed through `...`. A C function with `...` can't be wrapped, so each
// call converts its arguments in place.
func (g *gen) variadicCall(f *types.Func, args []ast.Expr, cs []string) string {
	callee := g.variadicDecl(f)
	var b strings.Builder
	b.WriteString("({ ")
	var cargs []string
	for i, x := range cs {
		t := g.info.Types[args[i]]
		if i < len(f.Params) {
			t = f.Params[i].Type
		}
		name := g.temp()
		fmt.Fprintf(&b, "%s = %s; ", decl(t, name), x)
		if i >= len(f.Params) {
			cargs = append(cargs, promoted(t, name))
			continue
		}
		if ft, ok := t.(*types.FuncType); ok {
			cargs = append(cargs, g.variadicTrampoline(f, i, ft), "vx_keep_fn("+name+")")
			continue
		}
		if bytes := bytesArgs(t, name); bytes != nil {
			cargs = append(cargs, bytes...)
			continue
		}
		arg := toC(t, name)
		if f.CParams[i] != "" {
			arg = "(" + f.CParams[i] + ")" + arg
		}
		cargs = append(cargs, arg)
	}
	call := callee + "(" + strings.Join(cargs, ", ") + ")"
	if f.Result == types.Void {
		b.WriteString(call + "; })")
	} else {
		b.WriteString(fromC(f.Result, call) + "; })")
	}
	return b.String()
}

// Returns C code giving the value [x] of type [t] as C's default argument
// promotions pass it through `...`: whole numbers as `long long`, so that
// `%lld` reads them on every system, and bools as `int`.
func promoted(t types.Type, x string) string {
	switch t {
	case types.Int:
		return "(long long)" + x
	case types.Bool:
		return "(int)" + x
	}
	return toC(t, x)
}

// Declares the C function behind extern function [f], which takes `...`,
// once, and returns the name the program calls it by.
func (g *gen) variadicDecl(f *types.Func) string {
	callee := "vx_c_" + funcName(f)
	if g.codecs[callee] {
		return callee
	}
	g.codecs[callee] = true
	cname := f.Decl.CName
	if cname == "" {
		cname = f.Name
	}
	var cparams []string
	for i, p := range f.Params {
		if ft, ok := p.Type.(*types.FuncType); ok {
			cparams = append(cparams, callbackPtr(ft), "void *")
			continue
		}
		if bytesArgs(p.Type, "") != nil {
			cparams = append(cparams, "uint8_t *", "int64_t")
			continue
		}
		cparams = append(cparams, externType(p.Type, f.CParams[i]))
	}
	fmt.Fprintf(&g.codecDecls, "extern %s %s(%s, ...) __asm__(VX_SYM(%s));\n", externType(f.Result, f.CResult), callee, strings.Join(cparams, ", "), cQuote(cname))
	return callee
}

// Writes, once, the function C calls for callback parameter [i] of extern
// function [f], which takes `...`, and returns its name.
func (g *gen) variadicTrampoline(f *types.Func, i int, ft *types.FuncType) string {
	name := fmt.Sprintf("vx_cb_%s_%d", funcName(f), i)
	if g.codecs[name] {
		return name
	}
	g.codecs[name] = true
	saved, ind := g.b, g.ind
	var b strings.Builder
	g.b, g.ind = &b, 0
	g.trampoline(f, i, ft)
	g.b, g.ind = saved, ind
	g.codecDecls.WriteString(b.String())
	return name
}
