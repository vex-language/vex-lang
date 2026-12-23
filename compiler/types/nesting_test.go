package types

import "testing"

// The hints for code that meets a T?? where one optional is expected.
func TestNestedOptionalHints(t *testing.T) {
	decls := "fn pick<T>(xs: [T]) -> T? => xs.first\n"
	for _, tt := range []struct{ name, body, msg, hint string }{
		{"inferred", "let xs: [int?] = []\nlet x: int? = pick(xs)", "expected int?, found int??",
			`int?? can be nil for "no value" or hold a nil; write ` + "`pick(xs) ?? nil` to treat both as nil, or `if let` to tell them apart (T = int? here)"},
		{"built in", "let xs: [int?] = []\nlet x: int? = xs.first", "expected int?, found int??",
			`int?? can be nil for "no value" or hold a nil; write ` + "`xs.first ?? nil` to treat both as nil, or `if let` to tell them apart"},
		{"default", "let xs: [int?] = []\nlet d: int = xs.first ?? 5", "expected int, found int?",
			"?? opens one level of int??; write `xs.first ?? nil ?? 5` to give a default for both"},
		{"member", "let xs: [string?] = []\nprintln(xs.first?.len)", "string? has no member 'len'",
			"?. opens one level; use if let, or (xs.first ?? nil)?.len"},
		{"method", "let xs: [string?] = []\nprintln(xs.first?.upper())", "string? has no method 'upper'",
			"?. opens one level; use if let, or (xs.first ?? nil)?.upper"},
		{"index", "let xs: [[int]?] = []\nprintln(xs.first?[0])", "can't index a [int]?: it may be nil",
			"?[ ] opens one level; use if let, or (xs.first ?? nil)?[...]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, errs := checkMain(t, decls, tt.body)
			if len(errs) != 1 || errs[0].Message != tt.msg || errs[0].Hint != tt.hint {
				t.Fatalf("got %v", errs)
			}
		})
	}
}

// The warnings say which struct chose the optional, and give the default
// that covers both levels.
func TestNestedOptionalWarningHints(t *testing.T) {
	decls := "struct Box<T> { v: T? }\nfn wrap<T>(x: T) -> T? => x\n"
	info, errs := checkMain(t, decls, "let m: int? = nil\nlet r = wrap(m)\nprintln(r == nil)\nlet xs: [int?] = []\nlet b = Box(v: xs.first)\nprintln(b.v == nil)\nprintln(wrap(m) ?? 5)")
	want := []string{
		"write `r ?? nil == nil` to test both levels, or `r: int??` where it is declared to show the nesting is meant",
		"Box's T is int? here, so b.v is int??; write `b.v ?? nil == nil` to test both levels, or `let r: int?? = b.v` first to show the nesting is meant",
		"write `wrap(m) ?? nil ?? 5` to get 5 for both levels",
	}
	if len(errs) != 0 || len(info.Warnings) != len(want) {
		t.Fatalf("got %v and %v", errs, info.Warnings)
	}
	for i, w := range info.Warnings {
		if w.Hint != want[i] {
			t.Errorf("hint %q, want %q", w.Hint, want[i])
		}
	}
}
