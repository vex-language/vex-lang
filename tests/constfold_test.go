package tests

import (
	"math"
	"math/big"
	"slices"
	"testing"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/lexer"
	"github.com/vex-language/vex-lang/compiler/parser"
)

var (
	bigMin = big.NewInt(math.MinInt64)
	bigMax = big.NewInt(math.MaxInt64)
	two64  = new(big.Int).Lsh(big.NewInt(1), 64)
)

func fitsInt64(v *big.Int) bool { return v.Cmp(bigMin) >= 0 && v.Cmp(bigMax) <= 0 }

// Wraps [v] to the signed 64-bit value with the same low bits.
func wrapInt64(v *big.Int) *big.Int {
	r := new(big.Int).Mod(v, two64)
	if r.Cmp(bigMax) > 0 {
		r.Sub(r, two64)
	}
	return r
}

// Returns the exact value of the constant integer expression [e], which
// is made of literals, `-`, `~` and integer operators, and whether it is
// one. Checked arithmetic that leaves the int64 range ends the fold and
// adds the position of the operation to [bad], as the checker reports
// it; shifts and the `&` forms wrap.
func foldBig(e ast.Expr, bad map[diag.Pos]bool) (*big.Int, bool) {
	switch e := e.(type) {
	case *ast.IntLit:
		v, ok := new(big.Int).SetString(e.Value, 0)
		return v, ok && fitsInt64(v)
	case *ast.UnaryExpr:
		x, ok := foldBig(e.X, bad)
		if !ok {
			return nil, false
		}
		switch e.Op {
		case lexer.Minus:
			r := new(big.Int).Neg(x)
			if !fitsInt64(r) {
				bad[e.Pos()] = true
				return nil, false
			}
			return r, true
		case lexer.Tilde:
			return new(big.Int).Not(x), true
		}
	case *ast.BinaryExpr:
		x, ok1 := foldBig(e.X, bad)
		y, ok2 := foldBig(e.Y, bad)
		if !ok1 || !ok2 {
			return nil, false
		}
		r := new(big.Int)
		switch e.Op {
		case lexer.Plus, lexer.Minus, lexer.Star:
			switch e.Op {
			case lexer.Plus:
				r.Add(x, y)
			case lexer.Minus:
				r.Sub(x, y)
			default:
				r.Mul(x, y)
			}
			if !fitsInt64(r) {
				bad[e.Pos()] = true
				return nil, false
			}
			return r, true
		case lexer.AmpPlus:
			return wrapInt64(r.Add(x, y)), true
		case lexer.AmpMinus:
			return wrapInt64(r.Sub(x, y)), true
		case lexer.AmpStar:
			return wrapInt64(r.Mul(x, y)), true
		case lexer.Amp:
			return r.And(x, y), true
		case lexer.Pipe:
			return r.Or(x, y), true
		case lexer.Caret:
			return r.Xor(x, y), true
		case lexer.Shl, lexer.Shr:
			if !y.IsInt64() || y.Int64() < 0 || y.Int64() > 63 {
				return nil, false
			}
			if e.Op == lexer.Shl {
				return wrapInt64(r.Lsh(x, uint(y.Int64()))), true
			}
			return r.Rsh(x, uint(y.Int64())), true
		}
	}
	return nil, false
}

// Returns the positions where the checker must report an overflowing
// constant in [tree], found with exact arithmetic. The checker folds
// only conditions of `if` and `while`, constant declarations, raw enum
// values and patterns; the same expression anywhere else compiles and
// traps at run time, which the generator's own model covers.
func constOverflows(tree *ast.File) []diag.Pos {
	bad := map[diag.Pos]bool{}
	fold := func(root ast.Expr) {
		if root == nil {
			return
		}
		ast.Inspect(root, func(n ast.Node) bool {
			if e, ok := n.(ast.Expr); ok {
				foldBig(e, bad)
			}
			return true
		})
	}
	ast.Inspect(tree, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.IfStmt:
			fold(n.Cond)
		case *ast.WhileStmt:
			fold(n.Cond)
		case *ast.ConstDecl:
			fold(n.Value)
		case *ast.EnumCase:
			fold(n.Value)
		case *ast.LiteralPattern:
			fold(n.Value)
		case *ast.RangePattern:
			fold(n.Lo)
			fold(n.Hi)
		case *ast.RelationalPattern:
			fold(n.Value)
		}
		return true
	})
	var out []diag.Pos
	for p := range bad {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b diag.Pos) int { return a.Offset - b.Offset })
	return out
}

// Returns the positions of the overflowing-constant diagnostics in
// [list], and whether it holds nothing else.
func overflowDiagnostics(list diag.List) (pos []diag.Pos, only bool) {
	only = true
	for _, d := range list {
		if d.Message == "this constant overflows int" {
			if !slices.Contains(pos, d.Pos) {
				pos = append(pos, d.Pos)
			}
		} else {
			only = false
		}
	}
	slices.SortFunc(pos, func(a, b diag.Pos) int { return a.Offset - b.Offset })
	return pos, only
}

func TestConstOverflowModel(t *testing.T) {
	for _, c := range []struct {
		src  string
		want int
	}{
		{"if ((-468) << 57) * 553 == 0 { }", 1},
		{"if 9223372036854775807 + 1 == 0 { }", 1},
		{"while -9223372036854775807 - 2 == 0 { }", 1},
		{"if 9223372036854775806 + 1 == 0 { }", 0},
		{"if 3037000499 * 3037000499 == 0 { }", 0},
		{"if 3037000500 * 3037000500 == 0 { }", 1},
		{"if 9223372036854775807 &+ 1 == 0 { }", 0},
		{"let a = 9223372036854775807 + 1", 0},
		{"println(((-468) << 57) * 553)", 0},
	} {
		file := diag.NewFile("main.vx", "fn main() {\n"+c.src+"\n}\n")
		tree, err := parser.Parse(file)
		if err != nil {
			t.Fatalf("%q: %v", c.src, err)
		}
		if got := len(constOverflows(tree)); got != c.want {
			t.Errorf("%q: model found %d overflows, want %d", c.src, got, c.want)
		}
	}
}
