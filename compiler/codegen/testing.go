package codegen

import (
	"fmt"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/lexer"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Writes a wrapper for each test of a program built to run its tests,
// which reports an error passed up out of it.
func (g *gen) testWrappers() {
	for i, d := range g.info.Tests {
		f := g.info.FuncOf[d]
		if f.Throws != nil {
			g.line("static void tw_%d(void) { void *err = NULL; %s(&err); if (err) vx_test_error(%s); }", i+1, funcName(f), errorMessage(g.info, f.Throws, "err"))
		} else {
			g.line("static void tw_%d(void) { %s(); }", i+1, funcName(f))
		}
	}
	g.line("")
}

// Writes vex_test_main, which a test library has in place of a C main:
// it prepares the runtime, runs the tests with the host's arguments and
// returns the exit status. [vars] and [consts] tell whether the program
// has variables outside functions and constants built at startup.
func (g *gen) testLibraryMain(vars, consts bool) {
	g.line("int vex_test_main(int argc, char **argv) {")
	g.line("    vx_argc = argc;")
	g.line("    vx_argv = argv;")
	g.line("    vx_lib_init();")
	g.line("    vx_catch_stack_overflow();")
	g.line("    vx_files = vx_srcs;")
	if vars {
		g.line("    vx_vars_parts = vx_v_parts;")
		g.line("    vx_vars_len = vx_v_len;")
	}
	if consts {
		g.line("    vx_consts_init();")
	}
	g.testRun("vx_test_main_run")
	g.line("}")
}

// Writes the end of main for a program built to run its tests.
func (g *gen) testMain() { g.testRun("vx_test_run") }

// Writes the call of the runtime's function [run] that runs the tests,
// returning its exit status.
func (g *gen) testRun(run string) {
	if len(g.info.Tests) == 0 {
		g.line("    return %s(0, NULL, NULL, NULL, NULL, NULL);", run)
		return
	}
	names := make([]string, len(g.info.Tests))
	files := make([]string, len(g.info.Tests))
	fns := make([]string, len(g.info.Tests))
	fatals := make([]string, len(g.info.Tests))
	skips := make([]string, len(g.info.Tests))
	anyFatal, anySkip := false, false
	for i, d := range g.info.Tests {
		names[i] = cQuote(d.Test)
		files[i] = cQuote(g.testFile(i, d))
		fns[i] = fmt.Sprintf("tw_%d", i+1)
		fatals[i], skips[i] = "NULL", "NULL"
		if d.ExpectFatal != nil {
			fatals[i] = cQuote(d.ExpectFatal.Message)
			anyFatal = true
		}
		if d.DebugOnly && !g.info.Debug {
			skips[i] = cQuote("debug only")
			anySkip = true
		}
	}
	g.line("    static const char *const names[] = {%s};", strings.Join(names, ", "))
	g.line("    static const char *const files[] = {%s};", strings.Join(files, ", "))
	g.line("    static void (*const fns[])(void) = {%s};", strings.Join(fns, ", "))
	fatalArg, skipArg := "NULL", "NULL"
	if anyFatal {
		g.line("    static const char *const fatals[] = {%s};", strings.Join(fatals, ", "))
		fatalArg = "fatals"
	}
	if anySkip {
		g.line("    static const char *const skips[] = {%s};", strings.Join(skips, ", "))
		skipArg = "skips"
	}
	g.line("    return %s(%d, names, files, fns, %s, %s);", run, len(g.info.Tests), fatalArg, skipArg)
}

// The C header of a test library, written by `vex test --archive`.
const TestHeader = `// The C interface of a Vex test library, written by vex test --archive.
#ifndef VEX_TEST_MAIN_H
#define VEX_TEST_MAIN_H

#ifdef __cplusplus
extern "C" {
#endif

// Starts the Vex runtime, runs the tests as vex test does, reading its
// flags (-filter text, -timeout seconds, --update-snapshots) from [argv],
// and returns the exit status vex test would: 0 when every test passed,
// 1 when one failed and 2 for bad arguments. The tests run one after
// another in this process, on the calling thread; a runtime error in one
// ends the process, so tests that expect one are skipped. Call it once, as main's whole body:
// return vex_test_main(argc, argv);
int vex_test_main(int argc, char **argv);

#ifdef __cplusplus
}
#endif

#endif
`

// Returns the path of the file declaring test [i], [d], for
// `testing.testFile`: its absolute path when the loader knows it, or the
// name shown in messages.
func (g *gen) testFile(i int, d *ast.FuncDecl) string {
	if i < len(g.info.TestFiles) && g.info.TestFiles[i] != "" {
		return g.info.TestFiles[i]
	}
	if f, ok := g.info.FileOf[d]; ok && f < len(g.info.Files) {
		return g.info.Files[f].Name
	}
	return ""
}

// Returns `expect(cond)`. When the condition compares two values that can
// be shown, each side is evaluated once into a temporary, so a failure
// shows both.
func (g *gen) expect(e *ast.CallExpr, c *types.Call) string {
	line := g.lineOf(e)
	msg := `VX_LIT("")`
	if len(c.Args) > 1 && c.Args[1] != nil {
		msg = g.expr(c.Args[1])
	}
	text := cQuote(c.Text)
	if b, ok := sides(c.Args[0]); ok {
		lt, rt := g.sideType(b.X), g.sideType(b.Y)
		if lt != types.Void && rt != types.Void {
			l, r := g.temp(), g.temp()
			pre := fmt.Sprintf("%s = %s; %s = %s;", decl(lt, l), g.expr(b.X), decl(rt, r), g.expr(b.Y))
			g.recvs[b.X], g.recvs[b.Y] = l, r
			test := g.expr(b)
			delete(g.recvs, b.X)
			delete(g.recvs, b.Y)
			return fmt.Sprintf("({ %s if (!(%s)) vx_expect_fail(%d, %s, %s, true, %s, %s); })",
				pre, test, line, text, msg, repr(lt, l), repr(rt, r))
		}
	}
	return fmt.Sprintf("({ if (!(%s)) vx_expect_fail(%d, %s, %s, false, (vx_str){0}, (vx_str){0}); })",
		g.expr(c.Args[0]), line, text, msg)
}

// Returns [e] as a comparison whose two sides a failed expect can show.
func sides(e ast.Expr) (*ast.BinaryExpr, bool) {
	b, ok := e.(*ast.BinaryExpr)
	if !ok {
		return nil, false
	}
	switch b.Op {
	case lexer.Eq, lexer.NotEq, lexer.Lt, lexer.LtEq, lexer.Gt, lexer.GtEq:
	default:
		return nil, false
	}
	_, xNil := b.X.(*ast.NilLit)
	_, yNil := b.Y.(*ast.NilLit)
	return b, !xNil && !yNil
}

// Returns the type of the C value of [e], after the conversion or the
// optional it is wrapped into, if any.
func (g *gen) sideType(e ast.Expr) types.Type {
	if o := g.info.Wraps[e]; o != nil {
		return o
	}
	if t := g.info.Converts[e]; t != nil {
		return t
	}
	return g.info.Types[e]
}
