package types

import "testing"

// Checks where methods may be used as values.
func TestDiagTear(t *testing.T) {
	wantDiags(t, `struct User {
    name: string
    fn greet(other: string) -> string => "hi {other}"
    async fn load() -> int => 1
    fn pick<T>(x: T) -> T => x
    static fn make() -> fn(string) -> string => greet
}
struct Box<T> {
    value: T
    static fn empty() -> int => 0
    fn emptyFn() -> fn() -> int => empty
}
enum Shape {
    circle(radius: float)
    dot
}
extension<T> [T] {
    fn second() -> T => self[1]
}
fn main() {
    let u = User(name: "a")
    let a = User.greet
    let b = u.load
    let c = u.pick
    let d = Box.new
    let e: fn(int, int) -> Box<int> = Box.new
    let f: fn(int) -> string = u.greet
    let g: Shape = .circle
    let h = [1].map
    let i: fn() -> string = [1].second
    let j: fn(int) -> Box<string> = Box.new
    let ok: fn(string) -> string = u.greet
    let ok2: fn(int) -> Box<int> = Box.new
    let ok3 = User.make
}
`,
		"6:49: method 'greet' can't be used as a value here",
		"11:36: method 'empty' can't be used as a value here",
		"22:18: method 'greet' isn't static, so it needs a value of type User",
		"24:15: generic method 'pick' can't be used as a value",
		"25:17: can't tell the type arguments of Box.new",
		"26:43: can't tell the type arguments of Box.new",
		"27:32: expected fn(int) -> string, found fn(string) -> string",
		"28:21: case 'circle' carries values, so it must be called",
		"29:17: 'map' can't be used as a value",
		"30:29: expected fn() -> string, found fn() -> int",
		"31:37: expected fn(int) -> Box<string>, found fn(int) -> Box<int>",
	)
}
