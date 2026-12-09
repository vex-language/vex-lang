package types

import (
	"strings"
	"testing"
)

func TestByValue(t *testing.T) {
	info, errs := checkMain(t, `
struct Size: Equatable {
    let width: float
    let height: float
}
struct Optionals {
    let width: float?
    let on: bool
}
struct Frame {
    let origin: Size
    let size: Size?
}
struct Changing {
    let x: int
    y: int
}
struct Named {
    let name: string
    let alias: string?
}
struct Label {
    let named: Named
    let size: float
    let text: string
}
struct Texts {
    let a: string
    let b: string
    let c: string
    let d: string
    let e: bool
}
struct Tags {
    let tags: [string]
}
struct Compared {
    let id: int
}
struct ComparedOptional {
    let id: int
}
struct HoldsCompared {
    let c: Compared
}
struct Keyed: Hashable {
    let id: int
}
struct Coded: Hashable, Codable {
    let id: int
}
struct Box<T> {
    let value: T
}
struct Chain {
    let value: int
    let next: Chain?
}
struct Big {
    let a: Size
    let b: Size
    let c: Size
    let d: Size
    let e: int
}
struct Initialized {
    let x: int
    init {}
}
interface Shape {}
struct Square: Shape {
    let side: float
}
enum Weight { regular, bold }
enum Fill {
    solid
    color(value: int)
}
struct Font: Hashable {
    let size: float
    let weight: Weight
    let fallback: Weight?
}
struct Filled {
    let fill: Fill
}
struct Lazy: Equatable {
    let side: float
    lazy let area: float = side * side
}
`, `
let c = Compared(id: 1)
let o: ComparedOptional? = nil
println(c === c, o !== nil, Box(value: 1).value)
`)
	if errs != nil {
		t.Fatal(errs)
	}
	want := map[string]bool{
		"Size": true, "Optionals": true, "Frame": true,
		"Changing": false, "Named": true, "Label": true, "Texts": false, "Tags": false, "Compared": false, "ComparedOptional": false, "HoldsCompared": false,
		"Keyed": true, "Coded": true, "Box<int>": false, "Chain": false, "Big": false, "Initialized": false, "Square": false,
		"Font": true, "Filled": false, "Lazy": false,
	}
	for _, s := range info.Structs {
		if w, ok := want[s.Name]; ok {
			if s.ByValue() != w {
				t.Errorf("%s: ByValue %v, want %v", s.Name, s.ByValue(), w)
			}
			delete(want, s.Name)
		}
	}
	for name := range want {
		t.Errorf("no struct %s", name)
	}
}

func TestValueStructAttr(t *testing.T) {
	info, errs := checkMain(t, `
@valueStruct
struct Full {
    let a: string
    let b: string
    let c: string
    let d: int
    let e: int
}
@valueStruct
struct Over {
    let a: string
    let b: string
    let c: string
    let d: int
    let e: int?
}
@valueStruct
struct Many {
    let x: int
    y: int
    let tags: [int]
    init {}
}
struct Inner {
    let x: int
    y: int
}
@valueStruct
struct Outer {
    let inner: Inner
}
`, ``)
	want := []struct{ msg, hint string }{
		{"Over can't be a value struct: it takes 72 bytes, over the 64-byte limit",
			"a 16 + b 16 + c 16 + d 8 + e 16 = 72 bytes; a string takes 16, an optional 8 more except an optional enum, other fields 8"},
		{"Many can't be a value struct: it has an init block; field 'y' isn't let; field 'tags' has type [int], which can't be stored inline", ""},
		{"Outer can't be a value struct: field 'inner' holds Inner, which isn't a value struct", "mark Inner @valueStruct to see why"},
	}
	if len(errs) != len(want) {
		t.Fatalf("got %d errors, want %d: %v", len(errs), len(want), errs)
	}
	for i, w := range want {
		if errs[i].Message != w.msg || errs[i].Hint != w.hint {
			t.Errorf("got %q (hint %q), want %q (hint %q)", errs[i].Message, errs[i].Hint, w.msg, w.hint)
		}
	}
	for _, s := range info.Structs {
		if s.Name == "Full" && !s.ByValue() {
			t.Error("Full, at exactly 64 bytes, isn't passed by value")
		}
	}
}

// Checks that a value struct error past the error limit ends the check
// with the errors so far rather than a crash.
func TestValueStructAttrAtErrorLimit(t *testing.T) {
	src := "@valueStruct\nstruct A {\n    x: [int]\n}\nfn main() {\n" + strings.Repeat("    let _: int = \"\"\n", maxErrors) + "}\n"
	_, errs := check(t, src)
	if len(errs) < maxErrors {
		t.Fatalf("got %d errors, want at least %d: %v", len(errs), maxErrors, errs)
	}
}
