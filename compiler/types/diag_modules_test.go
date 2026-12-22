package types

import "testing"

// Checks private names across modules.
func TestProjectProjAccess(t *testing.T) {
	wantProjectDiags(t, `=== main.vx
import "lib"
import "vex:strings" as text
fn main() {
    lib.hidden()
    let p = lib.Point(x: 1)
    println(p.y)
    lib.nothere()
    let lib = 3
    println(text)
    let s = math.abs(2)
    let q: lib.Secret = lib.make()
    lib.Point.origin()
    let r = lib.Point(x: 1, y: 2)
    let w = lib.Wall(h: 1)
    let n: text.Thing = 1
    let k = p.secret()
    println(p.hidden, p.shown)
    p.hidden = 1
}
fn aliases() {
    let h: lib.Hidden = 1
    let g = lib.Grid(v: 1)
    let v = lib.Pt
    lib.Pt.origin()
}
fn tearOffs(p: lib.Point) {
    let a = p.secret
    let b = lib.Point.origin
}
fn operators(c: lib.Cash) {
    let d = c - c
}
fn fields(a: lib.Account) {
    a.deposit(5)
    println(a.balance, a.owner)
    a.balance = 5
    a.owner = "me"
    let b = a.copy(secret: 2)
}
extension lib.Account {
    fn drain() { balance = 0 }
}
=== lib/lib.vx
fn hidden() {}
pub struct Point {
    pub x: int
    y: int = 0
    static fn origin() -> Point => Point(x: 0)
    fn secret() -> int => y
    get hidden -> int => y
    set hidden(v: int) { y = v }
    pub get shown -> int => y
}
struct Secret {
    v: int
}
pub struct Wall {
    pub h: int
    secret: int
}
pub fn make() -> int => 1
pub fn broken() -> int => "no"
typedef Hidden = int
pub typedef Grid<T> = [[T]]
pub typedef Pt = Point
pub struct Cash {
    pub cents: int
    operator -(other: Cash) -> Cash => other
}
pub struct Account {
    pub private(set) balance = 0
    pub let owner: string = "nobody"
    secret = 1
    pub fn deposit(n: int) { balance += n }
}
`,
		"app/main.vx:4:5: function 'hidden' is private to lib",
		"app/main.vx:6:15: field 'y' of lib.Point is private to lib",
		"app/main.vx:7:5: lib has no 'nothere'",
		"app/main.vx:8:9: 'lib' is an imported module and can't be used as a variable name",
		"app/main.vx:9:13: 'text' is a module, not a value",
		"app/main.vx:10:13: unknown name 'math'",
		"app/main.vx:11:12: 'Secret' is private to lib",
		"app/main.vx:12:15: method 'origin' of lib.Point is private to lib",
		"app/main.vx:13:29: field 'y' of lib.Point is private to lib",
		"app/main.vx:14:13: lib.Wall can't be created outside lib because field 'secret' is private",
		"app/main.vx:15:12: vex:strings has no 'Thing'",
		"app/main.vx:16:15: method 'secret' of lib.Point is private to lib",
		"app/main.vx:17:15: getter 'hidden' of lib.Point is private to lib",
		"app/main.vx:18:7: setter 'hidden' of lib.Point is private to lib",
		"app/main.vx:21:12: typedef 'Hidden' is private to lib",
		"app/main.vx:22:13: lib.Grid names [[T]], so it can't be called",
		"app/main.vx:23:13: 'lib.Pt' is a type, not a value",
		"app/main.vx:24:12: method 'origin' of lib.Point is private to lib",
		"app/main.vx:27:15: method 'secret' of lib.Point is private to lib",
		"app/main.vx:28:23: method 'origin' of lib.Point is private to lib",
		"app/main.vx:31:13: operator '-' of lib.Cash is private to lib",
		"app/main.vx:36:7: can't set 'balance' outside lib.Account: it's private(set)",
		"app/main.vx:37:7: can't change 'owner': it's a let field of lib.Account",
		"app/main.vx:38:20: field 'secret' of lib.Account is private to lib",
		"app/main.vx:41:18: can't set 'balance' outside lib.Account: it's private(set)",
		"app/lib/lib.vx:19:27: result of broken: expected int, found string",
	)
}

// Checks unqualified imports and their clashes.
func TestProjectProjUnqualified(t *testing.T) {
	wantProjectDiags(t, `=== main.vx
import "a"
import "b" as bee
import "b" show Mode, Nope
fn main() {
    println(only(), shared(), Text(text: "x").text, clash(), fine())
    println(bee.Text(label: "y").label, Mode.on == .on)
    println(secret())
    println(b.shared())
}
=== clash.vx
import "a"
import "b"
fn clash() -> int => shared()
fn fine() -> int => only() + b.shared()
fn label() -> string => Text(text: "t").text
fn take(t: Text) {}
fn kind(m: Mode) -> bool => m == Mode.off
=== a/a.vx
pub struct Text {
    pub text: string
}
pub fn shared() -> int => 1
pub fn only() -> int => 2
fn secret() -> int => 3
=== b/b.vx
pub struct Text {
    pub label: string
}
pub fn shared() -> int => 4
pub enum Mode { on, off }
`,
		"app/clash.vx:3:22: 'shared' is ambiguous: it comes from a and b",
		"app/clash.vx:5:25: 'Text' is ambiguous: it comes from a and b",
		"app/clash.vx:6:12: 'Text' is ambiguous: it comes from a and b",
		"app/main.vx:3:23: b has no public 'Nope'",
		"app/main.vx:7:13: unknown function 'secret'",
		"app/main.vx:8:13: the import of b leaves out 'shared'",
	)
}

// Checks that a sealed interface covers the whole package.
func TestProjectProjSealed(t *testing.T) {
	wantProjectDiags(t, `=== main.vx
import "lib"
struct Mine: lib.Result {}
interface More: lib.Result {}
struct Fine: lib.Plain {}
struct Sneaky: lib.Wider {}
fn show(r: lib.Result) -> string => match r {
    o: lib.Ok => "{o.value}"
}
fn main() {}
=== lib/lib.vx
pub sealed interface Result {}
pub struct Ok: Result {
    pub value: int
}
struct Hidden: Result {}
pub interface Plain {}
pub interface Wider: Result {}
`,
		"app/main.vx:6:37: match doesn't handle 'Mine', 'Sneaky' and 'lib.Hidden'",
	)
}

// Checks export lines.
func TestProjectProjExports(t *testing.T) {
	wantProjectDiags(t, `=== main.vx
import "kit"
fn main() {
    println(kit.onlyA())
    println(kit.secret())
    let s = kit.Thing()
    let b = kit.Box()
    println(kit.shared())
}
=== kit/kit.vx
export "../src/a"
export "../src/b" show Box, Missing
export "../src/b" hide Box
pub struct Thing {}
=== src/a/a.vx
pub struct Thing {}
pub fn shared() -> int => 1
pub fn onlyA() -> int => 2
fn secret() -> int => 3
=== src/b/b.vx
pub struct Box {}
pub fn shared() -> int => 4
`,
		"app/main.vx:4:13: kit has no 'secret'",
		"app/kit/kit.vx:1:1: 'Thing' from ../src/a clashes with the 'Thing' declared in this module",
		"app/kit/kit.vx:2:29: ../src/b has no public 'Missing'",
		"app/kit/kit.vx:3:1: 'shared' from ../src/b clashes with the 'shared' exported from ../src/a",
	)
}
