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
		"fn main() {\n let x = " + strings.Repeat("-", n) + "1\n}",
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
