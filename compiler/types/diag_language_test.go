package types

import "testing"

// Checks the diagnostics for closures and function values.
func TestDiagClos(t *testing.T) {
	wantDiags(t, `fn apply(f: fn(int) -> int, x: int) -> int => f(x)
fn onTap(handler: fn()) {
    handler()
}
fn main() {
    let unknown = fn(x) => x
    apply(fn(a, b) => a, 1)
    apply(fn(x) => "text", 1)
    let f = fn(x: int) => x
    f()
    f(x: 1)
    onTap(fn() {}) {}
    let n = 1
    n()
    for i in 0..3 {
        let g = fn() { break }
    }
    let h: fn(int, int) -> int = fn(a: int) -> int => a
    let k = fn(x: int, x: int) => x
    let r = fn() -> int { }
}
`,
		"6:22: can't tell the type of parameter 'x'",
		"7:11: expected a function with 1 parameter, found one with 2",
		"8:20: closure result: expected int, found string",
		"10:5: expected 1 argument for fn(int) -> int, found 0",
		"11:7: function values don't have parameter names",
		"12:20: argument 'handler' of onTap is given twice: in the call and as a trailing block",
		"14:5: 'n' is an int, not a function",
		"16:24: break can only be used inside a loop",
		"18:34: expected a function with 2 parameters, found one with 1",
		"19:24: 'x' is already declared on line 19",
		"20:27: missing return: the closure must return int",
	)
}

// Checks the diagnostics for Equatable, Hashable and ===.
func TestDiagEq(t *testing.T) {
	wantDiags(t, `interface Shape {
    fn area() -> float
}
struct Holder: Equatable {
    shape: Shape
}
struct Cell: Hashable {
    ratio: float
    action: fn()
}
struct Loose: Hashable {
    name: string
    operator ==(other: Loose) -> bool => name == other.name
}
struct BadHash: Hashable {
    id: int
    fn hash(seed: int) -> int => seed
}
struct Box<T>: Equatable {
    item: T
}
struct Plain {
    v: int
}
enum Tree: Equatable {
    leaf
    node(children: [Holder])
}
fn main() {
    let a = Plain(v: 1)
    let same = a == Plain(v: 1)
    let n = 1
    let ref = n === 1
    let mixed = a === [1]
    var m: [Plain: int] = [:]
    let h = hash(a)
    let fs = [fn() {}]
    let eq = fs == fs
    let s: Set<Plain> = []
    let boxed = Box(item: fn() {}) == Box(item: fn() {})
    println(same, ref, mixed, h, eq, boxed, m, s)
}
`,
		"5:12: field 'shape' is Shape, which has no ==, so Holder can't be Equatable",
		"9:13: field 'action' is fn(), which can't be hashed, so Cell can't be Hashable",
		"11:8: Loose writes its own ==, so it needs a matching fn hash() -> int to be Hashable",
		"17:8: hash must take no parameters and return int, so maps can use it",
		"20:11: field 'item' is T, which has no ==, so Box can't be Equatable",
		"31:16: values of type Plain can't be compared with ==",
		"33:15: '===' compares references, but an int is a value",
		"34:17: can't compare Plain and [int] with '==='",
		"35:13: Plain can't be a map key",
		"36:18: Plain can't be hashed",
		"38:14: values of type [fn()] can't be compared with ==",
		"39:16: Plain can't be in a set",
	)
}

// Checks the diagnostics for patterns and match.
func TestDiagPat(t *testing.T) {
	wantDiags(t, `struct Point {
    x: int
    y: int
}
enum Shape {
    circle(radius: int)
    rect(width: int, height: int)
    dot
}
interface Holder {}
struct Box<T>: Holder {
    v: T
}
fn unbox(x: Holder) -> int => match x {
    Box(:v) => 1
    _ => 0
}
fn main() {
    let p = Point(x: 1, y: 2)
    let s = Shape.circle(radius: 1)
    let a = match p {
        Point(x: 0, :y) => y
    }
    let b = match s {
        circle(r) when r > 1 => r
        rect(w, _) => w
    }
    let c = match (1, true) {
        (_, true) => 1
        (0, _) => 2
    }
    let d = match [1, 2] {
        [] => 0
        [x, ...] => x
        [x, y] => y
    }
    let e = match 5 {
        1..=9 => 1
        5 => 2
        _ => 3
    }
    let f = match p {
        Point(z: 1) => 1
        Point(1, 2) => 2
        _ => 3
    }
    let g = match (1, 2) {
        (x, 0) || (0, y) => 1
        _ => 2
    }
    let h = match s {
        circle(radius: r, radius: q) => r
        _ => 0
    }
    let [one, two] = [1, 2]
    let (n, n) = (1, 2)
    let i = match 5 {
        9..1 => 1
        _ => 2
    }
    let j = match "a" {
        "a"..="z" => 1
        _ => 2
    }
    if s case rect(w, h) when w {
        println(w)
    }
    let k = match s {
        circle(r) => r
        rect(w, _) => w
        circle(_) => 0
        dot => 1
    }
    let q = match (s, p) {
        (dot, Point(x: 0, y: _)) => 1
        (circle(_), _) => 2
    }
}
`,
		"15:5: a struct pattern can't name the generic struct Box when matching Holder",
		"21:13: match doesn't handle every Point value",
		"24:13: match doesn't handle 'circle' and 'dot'",
		"28:13: match doesn't handle '(_, false)'",
		"35:9: this arm is never reached: earlier arms match everything it does",
		"43:15: Point has no field 'z'",
		"44:15: a struct pattern names its fields",
		"48:19: this alternative doesn't bind 'x'",
		"48:23: 'y' isn't bound by the first alternative of ||",
		"52:27: field 'radius' is matched twice",
		"55:9: this pattern doesn't match every value: [] isn't handled",
		"56:13: 'n' is bound twice in this pattern",
		"58:9: the range 9..1 matches nothing",
		"62:9: a range matches int or float values, found string",
		"65:31: when condition must be bool, found int",
		"71:9: case 'circle' is already handled on line 69",
		"74:13: match doesn't handle '(rect(_, _), _)'",
	)
}

// Checks the diagnostics for interface members and their extensions.
func TestDiagIface(t *testing.T) {
	wantDiags(t, `interface Make {
    static fn make() -> Self
    static fn other() -> int => 1
}
interface Same {
    fn same(other: Self) -> bool
    fn differ(other: Self) -> bool => !same(other: other)
    fn check() -> bool => same(other: self)
}
interface Each {
    fn each<U>(f: fn(int) -> U) -> [U]
}
struct A: Make {
    fn make() -> A => A()
}
struct B: Make, Each {
    static fn make() -> int => 1
    fn each(f: fn(int) -> int) -> [int] => []
}
fn useMake<T: Make>() -> T {
    let x = T.missing()
    let y = T.make()
    return y
}
fn values(m: Make, xs: [Same]) {}
interface Shape {
    fn area() -> float
}
extension Shape {
    fn area() -> float => 1.0
    fn big() -> bool => area() > 9.0
    get size -> int => 1
    static fn unit() -> int => 1
}
extension Shape {
    fn big() -> bool => false
}
struct Sq: Shape {
    fn area() -> float => 4.0
    fn big() -> bool => true
}
fn top() -> Self {}
fn tear<T: Same>() {
    let a = T.same
    let b = T.nope
    println(a, b)
}
struct C: Shape, Shape {}
struct D: Missing {}
struct E: int {}
fn main() {}
`,
		"3:15: a static requirement can't have a default",
		"7:8: a requirement that uses Self can't have a default",
		"8:27: a default method can't call 'same', which only generic code can reach",
		"14:8: 'make' must be static, since it implements Make",
		"17:15: 'make' doesn't match Make: expected fn() -> B, found fn() -> int",
		"18:8: 'each' doesn't match Each: expected <U>fn(fn(int) -> U) -> [U], found fn(fn(int) -> int) -> [int]",
		"21:15: T has no static requirement 'missing'",
		"25:14: Make can only be a constraint, since it has a static requirement ('make')",
		"25:25: Same can only be a constraint, since it has a requirement that uses Self ('same')",
		"30:8: 'area' is already required by Shape",
		"32:9: an extension of an interface can only add methods",
		"33:15: an extension of an interface can't add static methods",
		"36:8: 'big' is already added to Shape on line 31",
		"40:8: 'big' is already added to every Shape by an extension",
		"42:13: Self can only be used in the requirements of an interface and in the methods of a struct or enum",
		"44:15: 'same' isn't a static requirement of Same",
		"45:15: T has no static requirement 'nope'",
		"48:8: C doesn't implement 'area' from Shape",
		"48:18: Shape is listed twice",
		"49:11: unknown interface 'Missing'",
		"50:11: unknown interface 'int'",
	)
}

// Checks the diagnostics for extensions.
func TestDiagExts(t *testing.T) {
	wantDiags(t, `interface Shape { fn area() -> float }
struct Point { x: int }
struct Box<T> { v: T }
extension Point {
    fn x() -> int => 1
}
extension<T> Point {
    fn f() {}
}
extension<T> Box<T> {
    fn g() {}
}
extension fn() {
    fn h() {}
}
extension string {
    fn upper() -> string => self
    static fn make() -> string => ""
    static const empty = ""
    set loud(v: string) {}
    fn shout() -> string => self
}
extension string {
    fn shout() -> string => self
}
extension<T> [T] {
    fn first2() -> T => self[0]
}
extension<U> [U] {
    fn first2() -> U => self[0]
}
extension Missing {
    fn m() {}
}
fn main() {
    println([1].first2())
    let p = Point(x: 1)
    println(p.nope())
    println("a".shout(), string.make(), string.empty)
}
`,
		"5:8: 'x' is already a field of Point",
		"7:11: an extension of a struct or enum takes no type parameters",
		"10:14: an extension of a generic struct or enum names it without type arguments",
		"13:11: fn() can't be extended",
		"17:8: string already has a member 'upper'",
		"18:15: only extensions of structs and enums can add static members",
		"19:18: only extensions of structs and enums can add constants",
		"20:9: only extensions of structs and enums can add setters",
		"24:8: 'shout' is already declared for string on line 21",
		"32:11: unknown type 'Missing'",
		"36:17: 'first2' of [int] is declared by more than one extension, on lines 27 and 30",
		"38:15: Point has no method 'nope'",
		"39:33: string has no static method 'make'",
		"39:48: string has no static member 'empty'",
	)
}

// Checks the diagnostics for calls and arguments.
func TestDiagCalls(t *testing.T) {
	wantDiags(t, `fn greet(name: string, greeting: string = "Hi") {
    println("{greeting}, {name}")
}
fn gen<T>(a: T, b: T) -> T => a
fn two<A, B>(a: A) -> B { return a }
struct S {
    v: int
    fn m(a: int) {}
    static fn st() {}
}
fn main() {
    greet()
    greet("Ann", "Hello", "!")
    greet("Ann", greting: "Yo")
    greet(greeting: "Yo", "Ann")
    greet(42)
    gen(1, "a")
    gen<int, int>(1, 2)
    let t = two(1)
    let s = S(v: 1, w: 2)
    let u = S("x")
    s.m()
    s.m(b: 1)
    S.m(1)
    s.st()
    S.st(1)
    let f = greet
    f(name: "x")
    let n = nope(1)
    let q = s.v()
    print(missing)
    "x"()
}
`,
		"5:34: expected B, found A",
		"12:5: missing argument 'name' in call to greet",
		"13:27: too many arguments: greet takes 2 arguments",
		"14:18: greet has no parameter 'greting'",
		"15:27: unnamed argument after a named one",
		"16:11: argument 'name': expected string, found int",
		"17:12: argument 'b': expected int, found string",
		"18:9: gen takes 1 type argument, found 2",
		"19:13: can't tell the type of B in this call to two",
		"20:21: S has no parameter 'w'",
		"21:15: argument 'v': expected int, found string",
		"22:5: missing argument 'a' in call to m",
		"23:9: m has no parameter 'b'",
		"24:7: 'm' needs a S value",
		"25:7: 'st' is a static method",
		"26:10: too many arguments: S.st takes 0 arguments",
		"28:7: function values don't have parameter names",
		"29:13: unknown function 'nope'",
		"30:15: 'v' is a field, not a method",
		"31:11: unknown name 'missing'",
		"32:5: a value of type string can't be called",
	)
}

// Checks the diagnostics for Codable and the json calls.
func TestDiagJson(t *testing.T) {
	wantDiags(t, `import "vex:json"
struct Plain {
    x: int
}
struct Bad: Codable {
    f: fn(int) -> int
    ids: [int: string]
    p: Plain
    r: (int, int)
}
struct Odd: Codable {
    n: int
    fn encode() -> string => "x"
    static fn decode(value: json.Json) -> Odd => Odd(n: 1)
}
struct HalfOwn: Codable {
    when: Plain
    fn encode() -> json.Json => json.Json.null
}
enum Mode: Codable {
    a
    b(n: Plain)
}
fn generic<T>(x: T) -> string => json.encode(x)
fn good<T: Codable>(x: T) -> string => json.encode(x)
fn main() throws {
    println(json.encode(Plain(x: 1)))
    let a = try json.decode("1")
    let b: int = json.decode("1")
    println(jsonOf(1))
    let c: [string: int] = try json.decode("null")
    let d = try json.decode<[int]>("[]")
    let e = json.decode<int>(1)
    println(json.encode(1, 2), json.nope(1))
}
`,
		"6:8: field 'f' is fn(int) -> int, which isn't Codable, so Bad can't be Codable",
		"7:10: field 'ids' is [int: string], which isn't Codable, so Bad can't be Codable",
		"8:8: field 'p' is Plain, which isn't Codable, so Bad can't be Codable",
		"9:8: field 'r' is (int, int), which isn't Codable, so Bad can't be Codable",
		"13:8: encode must take no parameters and return json.Json, so JSON can use it",
		"14:15: decode must be static, take a json.Json and throw json.JsonError, so JSON can use it",
		"17:11: field 'when' is Plain, which isn't Codable, so HalfOwn can't be Codable",
		"22:10: field 'n' is Plain, which isn't Codable, so Mode can't be Codable",
		"24:34: encode needs T to be Codable, but T isn't",
		"27:13: encode needs T to be Codable, but Plain isn't",
		"28:17: can't tell the type of T in this call to decode",
		"29:18: decode can throw, so the call needs try",
		"30:13: unknown function 'jsonOf'",
		"33:13: decode can throw, so the call needs try",
		"33:30: argument 'text': expected string, found int",
		"34:32: vex:json has no 'nope'",
	)
}

// Checks the diagnostics for enum cases, raw values and match.
func TestDiagEnums(t *testing.T) {
	wantDiags(t, `enum Shape {
    circle(radius: float)
    rect(width: float, height: float)
    empty
}
enum Dir { up, down }
enum Level: int { low = 1, mid, high = 10 }
enum Name: string { first = "a", second }
enum Dup { a, a }
enum Raw: float { x }
enum Mixed: int { a = 1, b(n: int) }
enum Clash: int { a = 1, b = 1 }
fn main() {
    let a = Shape.circel(radius: 1)
    let b: Shape = .circle
    let c = .empty
    let s = Shape.empty
    println(s.radius)
    match s {
        empty => println(0)
    }
    match s {
        rect(w) => println(w)
        _ => println(1)
        circle(r) => println(r)
    }
    let n = match 3 {
        1 => "one"
        _ => 2
    }
    match 1.5 {
        0.0..1.0 => println(0)
    }
    let same = s == Shape.empty
    let l = Level.mid.rawValue
    let m = Level(rawValue: 10)
    let o: string = Level.low.rawValue
    let p = Name(rawValue: 1)
    let all = Dir.allCases
    let q = Dir.up.name
    let r = Dir(rawValue: 0)
    println(Dir.up == Dir.down, Dir.up < Dir.down)
    let t: Dir = .sideways
    let u = Dir.up(1)
}
`,
		"9:15: case 'a' is already declared on line 9",
		"10:11: raw values must be int or string, found float",
		"11:26: case 'b' carries values, so Mixed can't have raw values",
		"12:30: raw value 1 is already used by case 'a'",
		"14:19: Shape has no case 'circel'",
		"15:21: case 'circle' carries values, so it must be called",
		"16:13: can't tell which type '.empty' belongs to",
		"18:15: Shape has no member 'radius'",
		"19:5: match doesn't handle 'circle' and 'rect'",
		"23:9: case 'rect' carries 2 values, found 1",
		"25:9: this arm is never reached: _ on line 24 matches everything",
		"29:14: match arms must have the same type: expected string, found int",
		"31:5: a match on float needs a _ arm for the other values",
		"34:16: values of type Shape can't be compared with ==",
		"37:21: expected string, found int",
		"38:28: argument 'rawValue': expected string, found int",
		"41:13: Dir has no raw values",
		"43:19: Dir has no case or static member 'sideways'",
		"44:17: case 'up' carries no values",
	)
}

// Checks the diagnostics for constant expressions.
func TestDiagConsts(t *testing.T) {
	wantDiags(t, `const big = 9223372036854775807 + 1
const zero = 10 / (5 - 5)
const loopA = loopB + 1
const loopB = loopA + 1
const called = helper()
const typed: string = 3
const nums = [1, 2]
const built = [...nums]
const fns = helper
fn helper() -> int => 1
struct Box {
    static const size = 3
    static const size = 4
    value: int
    static const value = 1
}
const shifted = 1 << 70
const modzero = 5 % 0
const neg = -9223372036854775807 - 2
const text = "a" + "b"
const flag = !true && (1 < 2)
const mixed = 1 + 2.5
const idx = nums[5]
const fl = 1.0 / 0.0
const cmp = "a" < "b"
const bits = 6 & 3 | 8 ^ 1
fn main() {
    nums.push(3)
    nums[0] = 9
    big = 1
    Box.size = 5
    let local = 1
    match 5 {
        fns => 1
        _ => 2
    }
    println(Box.missing, local, text, flag, mixed, idx, fl, cmp, bits)
}
`,
		"1:13: this constant overflows int",
		"2:14: this constant divides by zero",
		"3:7: constant 'loopA' depends on itself",
		"5:16: a constant must be known when compiling, but a call isn't",
		"6:23: constant 'typed': expected string, found int",
		"8:15: a constant must be known when compiling, but a list built with if, for or ... isn't",
		"9:13: a constant must be known when compiling, but 'helper' isn't",
		"13:18: constant 'size' is already declared on line 12",
		"15:18: 'value' is already a member of this type",
		"17:22: this constant shifts by 70, outside 0 to 63",
		"18:17: this constant divides by zero",
		"19:13: this constant overflows int",
		"23:13: a constant must be known when compiling, but this expression isn't",
		"28:5: can't change a constant list: 'nums' is constant",
		"29:5: can't change a constant list: 'nums' is constant",
		"30:5: can't change constant 'big'",
		"31:5: can't change constant 'Box.size'",
		"37:17: Box has no static method 'missing'",
	)
}
