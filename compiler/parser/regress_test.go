package parser

import (
	"strings"
	"testing"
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
