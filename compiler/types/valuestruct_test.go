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
		"Changing": false, "Named": false, "Compared": false, "ComparedOptional": false, "HoldsCompared": false,
		"Keyed": true, "Coded": false, "Box<int>": false, "Chain": false, "Big": false, "Initialized": false, "Square": false,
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
