package parser

import (
	"strings"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/ast"
)

// Parses [src] and reports whether its first error matches [msg] and [hint].
func wantError(t *testing.T, src, msg, hint string) {
	t.Helper()
	_, errs := parse(t, src)
	if len(errs) == 0 {
		t.Errorf("%q: expected an error", src)
		return
	}
	if e := errs[0]; e.Message != msg || e.Hint != hint {
		t.Errorf("%q:\n got: %s %q hint %q\nwant: %q hint %q", src, e.Pos, e.Message, e.Hint, msg, hint)
	}
}

func TestDeepNestingIsAnError(t *testing.T) {
	const n = 5000
	cases := []string{
		// Deep enough to overflow the stack without the limit.
		"fn main() {\n let x = " + strings.Repeat("(", 400_000) + "1" + strings.Repeat(")", 400_000) + "\n}",
		"fn main() {\n let x = " + strings.Repeat("- ", n) + "1\n}",
		"fn main() {\n let x: " + strings.Repeat("[", n) + "int" + strings.Repeat("]", n) + " = []\n}",
		"fn main() {\n" + strings.Repeat("if a {\n", n) + strings.Repeat("}\n", n) + "}",
	}
	for _, src := range cases {
		_, errs := parse(t, src)
		if len(errs) != 1 || errs[0].Message != "nested too deeply" {
			t.Errorf("%.30q...: got %v", src, errs)
		}
	}
	body(t, "let x = "+strings.Repeat("(", 400)+"1"+strings.Repeat(")", 400))
}

func TestTryCoversTheWholeExpression(t *testing.T) {
	cases := []struct{ src, want string }{
		{"f(try a() == a())", "(call f (try (== (call a) (call a))))"},
		{"f(try a() < 5 && a() > 0)", "(call f (try (&& (< (call a) 5) (> (call a) 0))))"},
		{"f(try 0..a())", "(call f (try (.. 0 (call a))))"},
		{"f(try? p(s) ?? 0)", "(call f (?? (try? (call p s)) 0))"},
		{"f(try a() == b ?? c)", "(call f (try (== (call a) (?? b c))))"},
		{"f(x && try a() || y)", "(call f (|| (&& x (try (call a))) y))"},
		{"f(try await a() == b())", "(call f (try (== (await (call a)) (call b))))"},
		{"f(-try a() + b())", "(call f (- (try (+ (call a) (call b)))))"},
	}
	for _, c := range cases {
		if got := body(t, c.src); got != "(block "+c.want+")" {
			t.Errorf("%s:\n got: %s\nwant: %s", c.src, got, c.want)
		}
	}
}

func TestAsyncFnInTypeArguments(t *testing.T) {
	src := "struct S {\n  cb: Box<async fn()>\n  k: int\n}\nfn main() {\n  let f = mk<async fn()>(async fn() {})\n}"
	if _, errs := parse(t, src); errs != nil {
		t.Errorf("unexpected errors: %v", errs)
	}
}

func TestSpaceBeforeTypeArguments(t *testing.T) {
	for _, src := range []string{
		"struct S {\n  a: Box <int>\n  b: int\n}",
		"fn f(a: Box <int>) {}",
		"fn f() -> Box <int> {\n}",
	} {
		_, errs := parse(t, src)
		if len(errs) != 1 || errs[0].Message != "type arguments go right after the type's name" {
			t.Errorf("%q: got %v", src, errs)
		}
	}
}

func TestSpacedPrefixStartsCollectionElement(t *testing.T) {
	cases := []struct{ src, want string }{
		{"f([if ok .red else .green])", "(call f (list (if ok (block .red) (block .green))))"},
		{"f([for x in ns .red])", "(call f (list (for x ns (block .red))))"},
		{"f([if ok !ok])", "(call f (list (if ok (block (! ok)))))"},
		{"f([if a.b?.c x])", "(call f (list (if (?. (. a b) c) (block x))))"},
	}
	for _, c := range cases {
		if got := body(t, c.src); got != "(block "+c.want+")" {
			t.Errorf("%s:\n got: %s\nwant: %s", c.src, got, c.want)
		}
	}
}

func TestPrefixIncrementIsAnError(t *testing.T) {
	wantError(t, "fn main() {\n let y = --x\n}", "Vex has no -- operator", "write x -= 1")
	wantError(t, "fn main() {\n let y = ++x\n}", "Vex has no ++ operator", "write x += 1")
	wantError(t, "fn main() {\n --x\n}", "Vex has no -- operator", "write x -= 1")
}

func TestQualifiedNamePatternIsOneError(t *testing.T) {
	src := "fn main() {\n match l {\n  Light.red => 1\n  models.Acct(:owner) => 2\n  _ => 3\n }\n}"
	_, errs := parse(t, src)
	if len(errs) != 2 || errs[0].Message != "patterns can't use qualified names such as Light.red" || errs[1].Message != "patterns can't use qualified names such as models.Acct" {
		t.Errorf("got %v", errs)
	}
}

func TestLowParserQuirks(t *testing.T) {
	wantError(t, "fn yield(x: int) {}", "expected a function name, found 'yield'", "yield is a keyword; choose another name")
	wantError(t, "const a = 1 const b = 3", "expected end of statement, found 'const'", "put each statement on its own line or separate them with ;")
	wantError(t, "var x = 0 fn main() {}", "expected end of statement, found 'fn'", "put each statement on its own line or separate them with ;")
	wantError(t, "struct S {\n  static let k = 1 n: int\n}", "expected end of statement, found 'n'", "put each statement on its own line or separate them with ;")
	cases := []struct{ src, want string }{
		{`f("v={a ?? return}")`, `(call f (interp "v=" (?? a return)))`},
		{`f([a ?? return: 1])`, `(call f (map (: (?? a return) 1)))`},
		{"let y = xs\n/* a /* b */ c */\n.len", "(let y (. xs len))"},
		{"let r = 0..\n5", "(let r (.. 0 5))"},
	}
	for _, c := range cases {
		if got := body(t, c.src); got != "(block "+c.want+")" {
			t.Errorf("%s:\n got: %s\nwant: %s", c.src, got, c.want)
		}
	}
	f, errs := parse(t, "struct S {\n  operator = \"+\"\n}")
	if errs != nil || len(f.Decls[0].(*ast.StructDecl).Fields) != 1 {
		t.Errorf("field named operator: %v", errs)
	}
}

func TestManyComparisonsParseInLinearTime(t *testing.T) {
	src := "let xs = [" + strings.Repeat("a<b, ", 40_000) + "a<b]"
	start := time.Now()
	body(t, src)
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("parsing 40,000 comparisons took %v", d)
	}
}
