package tests

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/codegen"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/format"
	"github.com/vex-language/vex-lang/compiler/lexer"
	"github.com/vex-language/vex-lang/compiler/parser"
	"github.com/vex-language/vex-lang/compiler/types"
)

// How long one fuzz input may spend in a single compiler phase. The fuzz
// engine kills a worker after 10s on one input without saying where it
// was, so two phases must fit well inside that. Seeds take milliseconds.
const phaseLimit = 4 * time.Second

// How long a phase may take when the seeds run as plain tests. They share
// the runner with every other test in the package, so a wall-clock limit
// as tight as [phaseLimit] fails on a busy machine; this one still names
// the phase of a real hang before the package timeout.
const seedPhaseLimit = time.Minute

// Returns the phase limit for this run: [phaseLimit] under -fuzz,
// otherwise [seedPhaseLimit].
func currentPhaseLimit() time.Duration {
	if f := flag.Lookup("test.fuzz"); f != nil && f.Value.String() != "" {
		return phaseLimit
	}
	return seedPhaseLimit
}

// Adds every program under tests/run and tests/errors to [f].
func addSeeds(f *testing.F) {
	for _, pattern := range []string{"run/*.vx", "errors/*.vx", "../examples/*.vx", "../compiler/parser/testdata/*.vx"} {
		paths, _ := filepath.Glob(pattern)
		for _, path := range paths {
			if src, err := os.ReadFile(path); err == nil && len(src) < 64<<10 {
				f.Add(string(src))
			}
		}
	}
}

// Fails if [fn] takes longer than [currentPhaseLimit].
func withinLimit(t *testing.T, what string, fn func()) {
	t.Helper()
	limit := currentPhaseLimit()
	done := make(chan any, 1)
	go func() {
		// A panic on this goroutine would kill the fuzz worker without
		// saying where, so it is passed back to the test goroutine.
		defer func() {
			if r := recover(); r != nil {
				done <- fmt.Sprintf("%v\n%s", r, debug.Stack())
			}
			close(done)
		}()
		fn()
	}()
	select {
	case r := <-done:
		if r != nil {
			t.Fatalf("%s panicked: %v", what, r)
		}
	case <-time.After(limit):
		t.Fatalf("%s did not finish within %v", what, limit)
	}
}

// The lexer and parser return a tree or positioned errors, and `vex fmt`
// is idempotent and keeps the tree's shape.
//
// Run with: go test ./tests -run '^$' -fuzz FuzzParseFormat -fuzztime 10m
func FuzzParseFormat(f *testing.F) {
	addSeeds(f)
	f.Fuzz(func(t *testing.T, src string) {
		file := diag.NewFile("main.vx", src)
		lexer.Tokenize(file)
		var tree *ast.File
		var err error
		withinLimit(t, "parse", func() { tree, err = parser.Parse(file) })
		if err != nil {
			checkErrors(t, file, err)
			if _, ferr := format.File(file); ferr == nil {
				t.Fatal("formatter accepted source the parser rejects")
			}
			return
		}
		if tree == nil {
			t.Fatal("parser returned neither a tree nor errors")
		}
		out, err := format.File(file)
		if err != nil {
			// Sources the formatter declines (NUL bytes) are not a failure.
			return
		}
		again := diag.NewFile("main.vx", string(out))
		tree2, err := parser.Parse(again)
		if err != nil {
			t.Fatalf("formatted source doesn't parse: %v\n%s", err, out)
		}
		if a, b := ast.Sexpr(tree), ast.Sexpr(tree2); a != b {
			t.Fatalf("formatting changed the tree\nbefore: %s\nafter:  %s", a, b)
		}
		out2, err := format.File(again)
		if err != nil || string(out2) != string(out) {
			t.Fatalf("formatting is not idempotent\nfirst:\n%s\nsecond:\n%s\nerr: %v", out, out2, err)
		}
	})
}

// The type checker never panics or hangs on parsed input, and either
// returns info or positioned errors.
//
// Run with: go test ./tests -run '^$' -fuzz FuzzTypeCheck -fuzztime 10m
func FuzzTypeCheck(f *testing.F) {
	addSeeds(f)
	f.Fuzz(func(t *testing.T, src string) {
		file := diag.NewFile("main.vx", src)
		tree, err := parser.Parse(file)
		if err != nil {
			return
		}
		var info *types.Info
		withinLimit(t, "type check", func() { info, err = types.Check(file, tree) })
		if err != nil {
			checkErrors(t, file, err)
			return
		}
		if info == nil {
			t.Fatal("checker returned neither info nor errors")
		}
	})
}

// Code generation never panics for programs that type-check.
//
// Run with: go test ./tests -run '^$' -fuzz FuzzCodegen -fuzztime 10m
func FuzzCodegen(f *testing.F) {
	addSeeds(f)
	f.Fuzz(func(t *testing.T, src string) {
		file := diag.NewFile("main.vx", src)
		tree, err := parser.Parse(file)
		if err != nil {
			return
		}
		var info *types.Info
		withinLimit(t, "type check", func() { info, err = types.Check(file, tree) })
		if err != nil {
			return
		}
		withinLimit(t, "codegen", func() { codegen.Generate(info, "main.vx") })
	})
}

// The seed corpus runs as plain tests under the looser limit, so a busy
// runner can't fail a seed that takes milliseconds alone.
func TestSeedsUseLooseLimit(t *testing.T) {
	if f := flag.Lookup("test.fuzz"); f != nil && f.Value.String() != "" {
		t.Skip("fuzzing")
	}
	if got := currentPhaseLimit(); got != seedPhaseLimit {
		t.Fatalf("phase limit %v, want %v", got, seedPhaseLimit)
	}
}
