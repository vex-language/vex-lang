package types

import "testing"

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
		"Keyed": true, "Coded": false, "Box<int>": false, "Chain": false, "Big": false, "Initialized": false, "Square": false,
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
