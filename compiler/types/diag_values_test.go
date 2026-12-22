package types

import "testing"

// Checks the diagnostics for sets.
func TestDiagSetsErr(t *testing.T) {
	wantDiags(t, `struct P {
    x: int
}
const small: Set<int> = [1, 2]
fn main() {
    let a: Set<float> = [1.5]
    let b: Set<P> = []
    let c: Set = [1]
    let d = Set<int, string>()
    let e = Set()
    var s = Set([1, 2])
    s.add(3)
    s.insert("x")
    println(s.union(["a"]), s.intersection(5), s.isSubset([1]), s.subtracting(other: [1]))
    println(s[0], s.size, s.len())
    for i, x in s { }
    small.insert(3)
    let g = Set(1, 2)
    let h = Set([1.5])
    let xs = [1]
    println(s == xs, s < s)
    let ok: Set<string> = ["a", "b"]
    let dup: Set<int> = [1, 2, 1]
}
`,
		"6:16: float can't be in a set",
		"7:16: P can't be in a set",
		"8:12: Set needs a type argument",
		"9:13: Set takes 1 type argument, found 2",
		"10:13: can't tell what the set holds",
		"12:7: Set<int> has no method 'add'",
		"13:14: argument 'value': expected int, found string",
		"14:22: list item 1: expected int, found string",
		"14:44: intersection needs a set or a list, found int",
		"14:59: isSubset needs the label 'of:'",
		"14:79: subtracting has no parameter 'other'",
		"15:13: can't index a value of type Set<int>",
		"15:21: Set<int> has no member 'size'",
		"15:29: len is a property, not a method",
		"16:9: a set has no index",
		"17:5: can't change a constant set: 'small' is constant",
		"18:13: Set takes one list without a label",
		"19:17: float can't be in a set",
		"21:13: can't compare Set<int> with [int]",
		"21:22: values of type Set<int> can't be ordered with <",
		"23:32: value 1 is already in this set on line 23",
	)
}

// Checks the diagnostics for streams and yield.
func TestDiagStreamsErr(t *testing.T) {
	wantDiags(t, `async fn nums() -> Stream<int> {
    yield "one"
    return 3
}
async fn bad() throws -> Stream<int> {
    yield 1
}
async fn short() -> Stream<int> => 1
fn plain() {
    yield 1
    for await x in nums() {
    }
}
fn kinds(a: Stream, b: Stream<void>, c: Stream<int, int>) {}
async fn main() {
    let n = await nums()
    for await x in [1, 2] {
    }
    let c = StreamController()
    let d = StreamController<int>()
    for await y in d {
    }
    for await i, z in nums() {
    }
    let f = async fn() {
        yield 2
    }
    let ch = Channel<Stream<int>>()
    d.add("x")
    d.stream.add(1)
    let h = async fn() -> Stream<int> { return d.stream }
}
`,
		"2:11: expected int, found string",
		"3:12: a stream function returns no value",
		"5:16: a stream function can't throw yet",
		"8:36: a stream function needs a block body",
		"10:5: yield is only allowed in a function that returns Iterable<T>, or an async fn that returns Stream<T>",
		"11:5: for await is only allowed in async functions",
		"14:13: Stream needs a type argument",
		"14:31: 'void' is not a type",
		"14:41: Stream takes 1 type argument, found 2",
		"16:13: await waits for one value, but a stream gives many",
		"17:20: for await needs a stream, found [int]",
		"19:13: can't tell what the stream carries",
		"21:20: for await needs a stream, found StreamController<int>",
		"23:15: a stream has no index",
		"26:9: yield can't be used inside a closure",
		"28:22: a channel can't carry Stream<int>: it can't be copied to another isolate",
		"29:11: argument 'value': expected int, found string",
		"30:14: Stream<int> has no method 'add'",
		"31:13: an async closure can't be a stream function",
	)
}

// Checks the diagnostics for tuples and records.
func TestDiagRecordsErr(t *testing.T) {
	wantDiags(t, `fn pair() -> (int, string) {
    return (1, "a")
}
fn bad() -> ({int x, int x}) {
    return (x: 1)
}
fn main() {
    let p = pair()
    println(p.$3, p.$0, p.name)
    p.$1 = 5
    let (a,) = p
    let (a1, b1, c1) = p
    let (x: q, y: w) = (x: 1, z: 2)
    let n = 5
    let (u, v) = n
    let r = (x: 1, x: 2)
    let s: (int, string) = (1, 2)
    let f = fn() {}
    println((1, f) == (1, f))
    let t = (1, println("x"))
    var m: [(int, float): string] = [:]
    let ok = (1, "a") == (1, "a")
    let (k, l) = pair()
}
`,
		"4:26: field 'x' is written twice",
		"9:15: (int, string) has no field '$3'",
		"9:21: (int, string) has no field '$0'",
		"9:27: (int, string) has no field 'name'",
		"10:7: record fields can't be changed",
		"11:9: the pattern must match every field of (int, string)",
		"12:9: the pattern must match every field of (int, string)",
		"13:9: the pattern must match every field of ({int x, int z})",
		"15:9: only records can be taken apart, found int",
		"16:20: field 'x' is given twice",
		"17:28: expected (int, string), found (int, int)",
		"19:13: values of type (int, fn()) can't be compared with ==",
		"20:17: this expression has no value to store in a record",
		"21:13: (int, float) can't be a map key",
	)
}

// Checks the diagnostics for optionals.
func TestDiagOptionalsErr(t *testing.T) {
	wantDiags(t, `struct User {
    name: string
}
fn find(id: int) -> User? => nil
fn main() {
    let a = nil
    let b: int = nil
    let u = find(1)
    println(u.name)
    let n = 5
    println("hi"?.len)
    let c = n ?? 0
    let d: int = find(2)
    if let x = n {
        println(x)
    }
    guard let y = find(3) else {
        println("none")
    }
    let e = u == find(2)
    let f = n == nil
    u?.name = "x"
    let g: string = u?.name
    let h = u?.name ?? 3
    u?.name += "y"
    let ok = u?.name ?? "none"
    if let z = u, z.name == "a" { println(z) }
}
`,
		"6:13: can't tell the type of nil",
		"7:18: nil can't be used as int, which always has a value",
		"9:15: can't read 'name' from a User?: it may be nil",
		"11:19: ?. is only for optional values, but this is string",
		"12:13: ?? needs an optional on the left, but this is int",
		"13:18: expected int, found User?",
		"14:16: if let needs an optional value, but this is int",
		"17:32: the else block of guard must leave, so 'y' always has a value after it",
		"20:13: values of type User? can't be compared with ==",
		"21:13: can't compare int with nil: only optional values can be nil",
		"23:21: expected string, found string?",
		"24:24: the default after ?? must be string, found int",
	)
}

// Checks the diagnostics for fields, init blocks and let fields.
func TestDiagFieldsErr(t *testing.T) {
	wantDiags(t, `interface Named {
    get name -> string
    set name(value: string)
}
struct User: Named {
    let name: string
    let id: int
    fn rename() {
        name = "x"
    }
}
struct Counter {
    private(set) count = 0
}
struct Early {
    let size: int
    let twice: int
    init {
        println(size)
        show()
        size = 1
        twice = size * 2
    }
    fn show() {}
}
struct Loop {
    other = Loop()
}
struct Empty {
    nothing = nil
}
struct Later {
    let at: int
    init {
        let f = fn() {
            at = 3
        }
        f()
    }
    fn init() {}
}
fn risky() throws -> int => 1
struct Strict {
    xs = []
    n = 0
    init {
        if n < 0 {
            throw Error("negative")
        }
        let k = try risky()
    }
}
fn main() {
    let u = User(name: "a", id: 1)
    u.id = 2
    let c = Counter()
    c.count = 3
    c.count += 1
    let e = Early()
    let missing = Early(size: 1)
    println(u, e, missing)
}
`,
		"6:9: field 'name' is a let field, so it can't provide the setter Named requires",
		"9:9: can't change 'name': it's a let field of User",
		"19:17: 'size' is read before init sets it",
		"20:9: init can't call method 'show' before it sets every let field",
		"27:5: the type of 'other' can't be worked out, since its value depends on Loop itself",
		"27:13: the default of 'other' creates another Loop that uses the same default, so it never ends",
		"30:15: can't tell the type of nil",
		"36:13: can't change 'at': it's a let field of Later",
		"40:8: 'init' is reserved for the struct's init block",
		"44:10: can't tell the type of an empty list",
		"48:13: init can't throw",
		"50:17: the error can't pass up: init can't throw",
		"55:7: can't change 'id': it's a let field of User",
		"57:7: can't set 'count' outside Counter: it's private(set)",
		"58:7: can't set 'count' outside Counter: it's private(set)",
		"60:25: Early has no parameter 'size'",
	)
}
