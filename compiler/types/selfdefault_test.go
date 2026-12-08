package types

import "testing"

// Checks that an interface default whose body uses `Self` gets a copy per
// implementing type, which calls on values of that type run directly.
func TestSelfInDefault(t *testing.T) {
	src := `
interface View {
    fn same(old: View) -> bool => if let o = old as? Self { o === self } else { false }
}
struct A: View {}
struct B: View {}
struct C: View {
    fn same(old: View) -> bool => true
}
fn main() {
    let x = A().same(B())
}
`
	info, errs := check(t, src)
	if errs != nil {
		t.Fatal(errs)
	}
	var def *Func
	for _, f := range info.Funcs {
		if f.Name == "same" && f.Iface != nil {
			def = f
		}
	}
	if def == nil || !def.PerType {
		t.Fatalf("the default isn't per-type: %v", def)
	}
	var owners []string
	for _, cp := range def.Copies {
		owners = append(owners, cp.Owner.Name)
	}
	if len(owners) != 2 || owners[0] != "A" || owners[1] != "B" {
		t.Errorf("copies for %v, want [A B]", owners)
	}
	calls := 0
	for _, c := range info.Calls {
		if c.Func != nil && c.Func.Name == "same" {
			calls++
			if c.Func != def.Copies[0] {
				t.Errorf("A().same runs %s, want A's copy", qualifiedName(c.Func))
			}
		}
	}
	if calls != 1 {
		t.Errorf("found %d calls of same, want 1", calls)
	}
}
