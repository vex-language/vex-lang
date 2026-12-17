package types

import "testing"

// Checks the diagnostics for operator declarations and uses.
func TestDiagOps(t *testing.T) {
	wantDiags(t, `struct V {
    n: int
    operator +(other: V) -> V => V(n: n + other.n)
    operator -(other: V) -> V => V(n: n - other.n)
    operator ==(other: V) -> bool => n == other.n
    operator <(other: V) -> bool => n < other.n
    operator [](i: int) -> int => n
    operator []=(i: int, v: int) { n = v }
}
struct W {
    n: int
    operator ==(other: int) -> bool => true
    operator <(other: W) -> int => 0
    operator +(other: W = W(n: 0)) -> W => self
    operator *(other: W) {}
    operator []=(i: int, v: int) -> int => 0
    operator [](i: int) -> string => ""
    operator +(other: int) -> W => self
    operator -(other: W) -> int => 0
}
struct P { n: int }
enum E { a }
extension int {
    operator +(other: string) -> int => 0
}
extension E {
    operator []=(i: int, v: int) {}
}
fn main() {
    let a = P(n: 1) + P(n: 2)
    let b = P(n: 1) == P(n: 2)
    let c = P(n: 1) < P(n: 2)
    let d = -P(n: 1)
    let e = P(n: 1)[0]
    var f = P(n: 1)
    f += P(n: 1)
    f[0] = 1
    var g = W(n: 1)
    g[0] += 1
    g -= W(n: 2)
    let i = W(n: 1) + "s"
    let j = P(n: 1) &+ P(n: 2)
    var ok = V(n: 1)
    ok += V(n: 2)
    ok[0] += 3
    let k = ok - V(n: 1) < ok
    println(k, ok == ok, ok != V(n: 3), ok > ok, ok <= ok, ok[1])
}
`,
		"12:24: operator '==' compares two W values, so it takes a W",
		"13:29: operator '<' must return bool",
		"14:27: operator parameters can't have default values",
		"15:14: operator '*' must return a value",
		"16:37: operator '[]=' doesn't return a value",
		"18:14: operator '+' is already declared on line 14",
		"24:14: only extensions of structs and enums can add operators",
		"27:14: enum values never change, so an enum can't define operator []=",
		"30:13: '+' can't be used with P",
		"31:13: values of type P can't be compared with ==",
		"32:13: values of type P can't be ordered with <",
		"33:14: '-' can't be used with P",
		"34:13: can't index a value of type P",
		"36:5: += can't be used with P",
		"37:5: values of type P can't be changed through []",
		"39:5: += needs operator [] and operator []= of W to agree on types",
		"40:5: -= needs operator - to return W, but it returns int",
		"41:23: expected W, found string",
		"42:13: '&+' works only on int, found P",
	)
}

// Checks the diagnostics for misused reload snapshots.
func TestDiagReload(t *testing.T) {
	wantDiags(t, `import "vex:runtime/reload"
struct User { name: string }
fn main() {
    let u = User(name: "a")
    let s = reload.shapeOf()
    let b = reload.snapshot(u, u)
    let c = reload.snapshot<int>(u)
    let d = reload.restore(Bytes())
    let e = reload.restore<User>("text")
    let f = reload.restore<int?>(Bytes())
    let g = reload.copy(u)
    let ok = reload.snapshot(u)
    let back = reload.restore<User>(ok ?? Bytes())
    let sh = reload.shapeOf<User>()
}
`,
		"5:13: reload.shapeOf takes a type argument and no arguments",
		"6:13: reload.snapshot takes one value",
		"7:34: reload.snapshot needs int, found User",
		"8:13: reload.restore needs the type to restore",
		"9:34: reload.restore needs Bytes, found string",
		"10:28: reload.restore gives nil when the bytes don't fit, so the type can't be optional itself",
		"11:13: vex:runtime/reload has no 'copy'",
	)
}

// Checks what may cross an isolate boundary.
func TestDiagIso(t *testing.T) {
	wantDiags(t, `import "vex:isolate"
import "vex:time"
interface Shape { fn area() -> int }
struct Job { done: fn() -> int }
fn work() -> int => 1
fn add(a: int) -> int => a
fn main() {
    let cb = fn() -> int { return 1 }
    let f = isolate.run(fn() -> int { return cb() })
    let job = Job(done: work)
    let g = isolate.run(fn() -> int { return job.done() })
    let h = isolate.run(add)
    let k = isolate.run(cb)
    let c1 = Channel<fn()>()
    let c2: Channel<Future<int>> = Channel()
    let c3 = Channel()
    let c4 = Channel<int>(5)
    let r = isolate.run(fn() -> Future<void> { return time.sleep(1) })
    isolate.spawn(fn() throws { throw Error("x") })
    let s: Shape? = nil
    let t = isolate.run(fn() -> int { return s?.area() ?? 0 })
    let ch = Channel<int>()
    ch.send("x")
    let v: string? = ch.receiveSync()
    let ok = isolate.run(fn() -> int { return 4 })
    let ch2 = Channel<string>()
    ch2.send("a")
}
`,
		"9:25: the closure uses 'cb', a fn() -> int: it can't be copied to another isolate",
		"11:25: the closure uses 'job', a Job: it holds fn() -> int, which can't be copied to another isolate",
		"12:25: isolate.run needs a function that takes no parameters, found fn(int) -> int",
		"13:25: isolate.run needs a closure or the name of a function, since it copies what the function uses",
		"14:22: a channel can't carry fn(): it can't be copied to another isolate",
		"15:21: a channel can't carry Future<int>: it can't be copied to another isolate",
		"16:14: can't tell what the channel carries",
		"17:14: Channel<T>() takes no arguments",
		"18:25: isolate.run can't give back Future<void>: it can't be copied to another isolate",
		"19:19: the function given to isolate.spawn can't throw, since nothing receives its error",
		"21:25: the closure uses 's', a Shape?: it holds Shape, which can't be copied to another isolate",
		"23:13: argument 'value': expected int, found string",
		"24:22: expected string?, found int?",
	)
}

// Checks the diagnostics for C pointers and Bytes at the C boundary.
func TestDiagCmem(t *testing.T) {
	wantDiags(t, `extern fn takes(p: Pointer<string>)
extern fn gives() -> Bytes
extern fn callback(cb: fn(Bytes))
export fn exported(b: Bytes) {}
fn main() {
    let a: Pointer = Pointer<int32>(count: 1)
    let b = Pointer(count: 2)
    let c = Pointer<int32>(4)
    let d = Pointer<int32, int8>(count: 1)
    let e = Pointer<int32>(count: 1)
    println(e.copyString())
    println(e.nope())
    let s: string = e[0]
    let ok = Pointer<uint8>(count: 8)
    ok[0] = 3
    let n: int = Int(ok[0])
}
`,
		"1:28: a Pointer can't hold string",
		"2:22: Bytes can't be returned from C",
		"4:23: Bytes can't be taken from C",
		"6:12: Pointer needs a type argument",
		"7:13: can't tell what the pointer holds",
		"8:13: Pointer<T>(...) takes one argument, count",
		"9:13: Pointer takes 1 type argument, found 2",
		"11:15: 'copyString' needs a pointer to bytes",
		"12:15: Pointer<int32> has no method 'nope'",
		"13:21: expected string, found int",
		"16:18: unknown function 'Int'",
	)
}

// Checks the diagnostics for extern structs.
func TestDiagCstructs(t *testing.T) {
	wantDiags(t, `extern type Db
struct Plain { x: int }
extern struct Bad {
    name: string
    p: Plain
    db: Db
    q: Bad2?
    n = 1
    xs: [int32]
}
extern struct Bad2 { x: int8 }
extern struct Loop { next: [2 of Loop] }
extern fn f(b: Bad2?)
extern fn g(cb: fn(Bad2))
fn h(a: [4 of int]) {}
fn main() {
    let d = Bad2(x: 1)
    let e: Bad2 = Bad2()
    println(d == e, Bad2(x: 1.5))
    printf("%d", d)
}
extern fn printf(format: string, ...) -> int32
`,
		"4:11: string can't be a field of extern struct Bad",
		"5:8: Plain isn't an extern struct, so C doesn't know its layout",
		"7:8: Bad2? can't be nil, since a C struct is always there",
		"8:5: fields of an extern struct need a type, since C lays them out by type",
		"9:9: lists can't be fields of an extern struct, since C structs have a fixed size",
		"12:15: extern struct 'Loop' contains itself, so C could never lay it out",
		"13:16: Bad2? can't be passed to C",
		"15:9: fixed-size arrays can only be fields of an extern struct",
		"19:29: argument 'x': expected int, found float",
		"20:18: Bad2 is an extern struct, so it can't be passed through '...'",
	)
}

// Checks the diagnostics for extern enums, unions and bit fields.
func TestDiagCenums(t *testing.T) {
	wantDiags(t, `extern enum Bad: float { a }
extern enum Carry { a(n: int) }
extern enum Mode { read = 1, write }
struct Plain { x: int : 3 }
extern struct Bits {
    wide: uint8 : 9
    real: float32 : 2
    ok: uint16 : 4
}
extern union U {
    i: int32 = 5
    let j: int32
    s: string
}
extern const NAMES: [string]
extern fn f(m: Mode?)
extern const LIMIT: int32
fn main() {
    let u = U(i: 1)
    println(Mode.write.rawValue, LIMIT)
    let v = U(i: 1, j: 2)
    let b = Bits(ok: 3)
}
`,
		"1:18: the cases of an extern enum are C integers, not float",
		"2:21: cases of an extern enum can't carry values",
		"4:16: bitfields are only for fields of extern structs",
		"6:11: uint8 has only 8 bits, so it can't hold a 9-bit field",
		"7:11: a bitfield must be an integer or bool, not float32",
		"11:16: fields of an extern union start at zero",
		"12:9: fields of an extern union share their storage, so they can't be let or private(set)",
		"13:8: string can't be a field of extern union U",
		"15:21: an extern constant can't be [string]",
		"16:16: Mode? can't be passed to C",
		"19:15: U is a union, so it is created with all its fields zero",
		"21:15: U is a union, so it is created with all its fields zero",
		"22:13: missing arguments 'wide' and 'real' in call to Bits",
	)
}

// Checks the diagnostics for extern function signatures.
func TestDiagExt(t *testing.T) {
	wantDiags(t, `struct User {
    name: string
}
extern fn save(u: User) -> bool
extern fn all() -> [int]
extern fn find(x: int?) -> int
extern fn maybe() -> int?
extern fn ok(a: int, b: float, c: bool, d: string, e: string?) -> string?
extern fn main()
extern fn many(a: int8, b: uint64, c: float32, d: Bytes, cb: fn(int32) -> int32) -> uint8
extern fn dup()
extern fn dup()
`,
		"4:19: User can't be passed to C",
		"5:20: [int] can't be returned from C",
		"6:19: int? can't be passed to C",
		"7:22: int? can't be returned from C",
		"9:11: main can't be extern",
		"12:11: function 'dup' is already declared on line 11",
	)
}

// Checks where #callerLocation may be used.
func TestDiagLoc(t *testing.T) {
	wantDiags(t, `fn wrap(at: SourceLocation) -> SourceLocation => at
fn nested(at: SourceLocation = wrap(at: #callerLocation)) {}
fn wrongType(line: int = #callerLocation) {}
struct Tagged {
    tag: string = #callerLocation
    where: SourceLocation = #callerLocation
}
fn log(msg: string, at: SourceLocation = #callerLocation) {}
fn main() {
    let here = #callerLocation
    println(#callerLocation)
    log("x")
    let t = Tagged()
}
`,
		"2:41: #callerLocation can only be the default value of a parameter or field",
		"3:26: default of 'line': expected int, found SourceLocation",
		"5:19: default of 'tag': expected string, found SourceLocation",
		"10:16: #callerLocation can only be the default value of a parameter or field",
		"11:13: #callerLocation can only be the default value of a parameter or field",
	)
}

// Checks the diagnostics for async functions and futures.
func TestDiagAsy(t *testing.T) {
	wantDiags(t, `import "vex:time"
async fn a() -> int {
    return 1
}
fn notAsync() -> int {
    return await a()
}
async fn b() {
    let f = a
    let g = fn() -> int { return await a() }
    let x: Future = a()
    let y = await 5
    let z = all(5)
    let w: Future<int, int> = a()
    let v = run(a())
    let ok = await a()
    let both = await all([a(), a()])
}
async fn load() -> int? => nil
async fn c() {
    let q = await time.timeout(load(), 10)
    let r = await time.timeout(5, 10)
    let s = await time.timeout(a(), "soon")
    let u = await time.timeout(a())
    let fut = a()
    fut.cancel(1)
    let g = fut.isCancelled()
    let h = fut.done
    let i = fut.isDone()
}
fn main() {
    await a()
}
`,
		"6:12: await is only allowed in async functions",
		"10:34: await is only allowed in async closures",
		"11:12: Future needs a type argument",
		"12:19: await needs a future or a call of an async function, found int",
		"13:17: all needs a list of futures, found int",
		"14:24: a future fails with Error or an enum, found int",
		"15:13: run waits for the whole loop, so async functions can't use it",
		"21:32: time.timeout gives nil when the time runs out, so the future's value can't be optional itself",
		"22:32: time.timeout needs a future, found int",
		"23:37: the milliseconds must be int, found string",
		"24:19: time.timeout takes a future and the milliseconds to wait",
		"26:16: too many arguments: cancel takes 0 arguments",
		"27:17: isCancelled is a property, not a method",
		"28:17: Future<int> has no member 'done'",
		"29:17: isDone is a property, not a method",
		"32:5: await is only allowed in async functions",
	)
}
