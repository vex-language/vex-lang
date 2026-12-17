package types

import "testing"

// Checks the types of collection operations, sets and maps.
func TestTypesCollections(t *testing.T) {
	info := mustCheck(t, `struct Point: Hashable {
    x: int
    y: int
}
enum Color { red, green, blue }
struct Version {
    major: int
    operator <(other: Version) -> bool => major < other.major
}
fn unique<T: Hashable>(items: [T]) -> Set<T> => Set(items)
fn evens(n: int) -> Set<int> => [for i in 0..n if i % 2 == 0 i]
const vowels: Set<string> = ["a", "e"]
fn main() {
    let primes: Set<int> = [2, 3, 5, 7]
    var seen = Set<string>()
    let inserted = seen.insert("a")
    let removed = seen.remove("a")
    let s = Set([1, 2, 2, 1])
    let both = primes.intersection([3, 4, 5])
    let all = primes.union(s)
    let less = primes.subtracting([2])
    let sub = s.isSubset(of: primes)
    let same = primes == s
    let asList = primes.toList()
    let u = unique([Point(x: 1, y: 2)])
    let ev = evens(6)
    let has = s.contains(2)
    let nums = [3, 1, 2]
    let sorted = nums.sorted()
    let rev = nums.sorted(by: fn(a, b) => a > b)
    let flat = nums.flatMap(fn(x) => [x, -x])
    let total = nums.reduce(0, fn(n, x) => n + x)
    let joined = nums.reduce("", fn(s, x) => s + str(x))
    let mx = nums.max()
    let mn = ["b", "a"].min()
    let sm = [0.5, 0.25].sum()
    let vs = [Version(major: 2), Version(major: 1)].sorted()
    let cs = [Color.blue, Color.red].sorted()
    let enumerated = nums.enumerated()
    let zipped = zip(nums, ["a", "b", "c"])
    let idx = nums.indices
    for (i, x) in nums.enumerated() { println(i, x) }
    for (x, y) in zip(nums, ["a"]) { println(x, y) }
    var ages = ["ann": 31, "bob": 25]
    let got = ages.getOrPut("cat") { 40 }
    let upd = ages.update("bob") { it + 1 }
    let adults = ages.filter { name, age in age >= 30 }
    let vals = ages.mapValues { v in v * 2 }
    let keys = ages.keys
    let entry = ages["ann"]
    let w = ages.values
    let counts: [string: int] = [:]
    let mapped = nums.map { str(it) }
    let filtered = nums.filter { it > 1 }
    let fst = nums.first
    let any = nums.contains(3)
    let sl = nums[0..2]
    let e = str(3)
}
`)
	wantLocalTypes(t, info, map[string]string{
		"adults":     "[string: int]",
		"ages":       "[string: int]",
		"all":        "Set<int>",
		"any":        "bool",
		"asList":     "[int]",
		"both":       "Set<int>",
		"counts":     "[string: int]",
		"cs":         "[Color]",
		"e":          "string",
		"entry":      "int?",
		"enumerated": "[(int, int)]",
		"ev":         "Set<int>",
		"filtered":   "[int]",
		"flat":       "[int]",
		"fst":        "int?",
		"got":        "int",
		"has":        "bool",
		"idx":        "Range",
		"inserted":   "bool",
		"joined":     "string",
		"keys":       "[string]",
		"less":       "Set<int>",
		"mapped":     "[string]",
		"mn":         "string?",
		"mx":         "int?",
		"nums":       "[int]",
		"primes":     "Set<int>",
		"removed":    "bool",
		"rev":        "[int]",
		"s":          "Set<int>",
		"same":       "bool",
		"seen":       "Set<string>",
		"sl":         "[int]",
		"sm":         "float",
		"sorted":     "[int]",
		"sub":        "bool",
		"total":      "int",
		"u":          "Set<Point>",
		"upd":        "int?",
		"vals":       "[string: int]",
		"vs":         "[Version]",
		"w":          "[int]",
		"zipped":     "[(int, string)]",
	})
}

// Checks type tests, smart casts and streams.
func TestTypesViewsStreams(t *testing.T) {
	info := mustCheck(t, `async fn sleep(ms: int) {}
interface View {
    fn describe() -> string
}
interface Tappable {
    fn tap() -> string
}
struct Text: View {
    content: string
    fn describe() -> string => "text {content}"
}
struct Button: View, Tappable {
    label: string
    fn describe() -> string => "button {label}"
    fn tap() -> string => "tapped {label}"
}
enum Spacer: View {
    small
    sized(n: int)
    fn describe() -> string => "spacer"
}
fn render(view: View) -> string {
    if view is Text {
        return "T:" + view.content
    }
    return match view {
        Button(:label) => "B:" + label
        s: Spacer => "S:" + s.describe()
        _ => "other"
    }
}
fn firstTappable(views: [View]) -> string {
    for v in views {
        if v is Tappable {
            return v.tap()
        }
    }
    return ""
}
fn asText(v: View) -> string? {
    if let t = v as? Text {
        return t.content
    }
    guard let b = v as? Button else { return nil }
    return b.label
}
async fn ticks(n: int) -> Stream<int> {
    for i in 0..n {
        await sleep(10)
        yield i
    }
}
async fn squares(source: Stream<int>) -> Stream<int> {
    for await x in source {
        yield x * x
    }
}
async fn firstOver(limit: int) -> int {
    for await x in squares(ticks(100)) {
        if x > limit {
            return x
        }
    }
    return -1
}
struct Bag {
    items: [string]
    async fn each() -> Stream<string> {
        for s in items {
            yield s
        }
    }
}
async fn collect<T>(s: Stream<T>) -> [T] {
    var out: [T] = []
    for await x in s {
        out.push(x)
    }
    return out
}
async fn work() throws -> int {
    let a = await firstOver(10)
    let ts = await collect(ticks(3))
    let bag = Bag(items: ["a"])
    let strs = await collect(bag.each())
    let pair = await all([firstOver(1), firstOver(2)])
    let f = firstOver(3)
    let done = f.isDone
    let c = f.isCancelled
    f.cancel()
    return a
}
fn main() {
    let v: View = Text(content: "x")
    let r = render(v)
    let t = asText(v)
}
`)
	wantLocalTypes(t, info, map[string]string{
		"a":    "int",
		"b":    "Button",
		"bag":  "Bag",
		"c":    "bool",
		"done": "bool",
		"f":    "Future<int>",
		"pair": "[int]",
		"r":    "string",
		"strs": "[string]",
		"ts":   "[int]",
		"v":    "View",
	})
}

// Checks generic types, records, initializers and labelled loops.
func TestTypesGenericsRecords(t *testing.T) {
	info := mustCheck(t, `enum Result<T> {
    ok(value: T)
    err(message: string)
    fn valueOr(fallback: T) -> T => match self {
        ok(v) => v
        err(_) => fallback
    }
    fn map<U>(f: fn(T) -> U) -> Result<U> => match self {
        ok(v) => .ok(f(v))
        err(m) => .err(m)
    }
}
enum Tree<T: Comparable> {
    leaf
    node(left: Tree<T>, value: T, right: Tree<T>)
    fn insert(x: T) -> Tree<T> => match self {
        leaf => Tree.node(left: .leaf, value: x, right: .leaf)
        node(l, v, r) => match x < v {
            true => Tree.node(left: l.insert(x), value: v, right: r)
            false => Tree.node(left: l, value: v, right: r.insert(x))
        }
    }
    fn items() -> [T] => match self {
        leaf => []
        node(l, v, r) => [...l.items(), v, ...r.items()]
    }
}
struct Box<T> {
    item: T
    fn map<U>(f: fn(T) -> U) -> Box<U> => Box(item: f(item))
    fn apply<U>(f: fn(T) -> U) -> U => f(item)
    static fn of(x: T) -> Box<T> => Box(item: x)
    static fn none() -> [T] => []
}
extension Box {
    static fn pair(a: T, b: T) -> [Box<T>] => [Box(item: a), Box(item: b)]
}
struct Pair<A, B = A> {
    a: A
    b: B? = nil
    fn none<U = string>() -> [U] => []
}
fn make<T = int>() -> [T] => []
fn swap<A, B>(p: (A, B)) -> (B, A) => (p.$2, p.$1)
fn divmod(a: int, b: int) -> (int, int) => (a / b, a % b)
fn bounds(xs: [int]) -> ({int min, int max}) {
    return (max: xs[0], min: xs[0])
}
fn find(name: string) -> (int, {string name, bool ok})? {
    if name == "" {
        return nil
    }
    return (name.len, name: name, ok: true)
}
struct Range {
    let low: int
    let high: int
    let size: int
    init {
        assert(low <= high, "low must not exceed high")
        size = high - low
    }
}
struct Counter {
    private(set) count = 0
    step = 1
    fn tap() { count += step }
}
fn flow(grid: [[int]]) -> int {
    defer { println("done") }
    var total = 0
    outer: for row in grid {
        for x in row {
            if x < 0 { continue outer }
            if x > 100 { break outer }
            total += x
        }
    }
    var i = 0
    while i < 3 { i += 1 }
    loop2: while true {
        break loop2
    }
    return total
}
fn main() {
    let r = Result.ok(value: 3)
    let r2 = r.map(fn(x) => str(x))
    let v = r2.valueOr("none")
    let empty: Tree<int> = .leaf
    let tree = empty.insert(3).insert(1)
    let items = tree.items()
    let b = Box.of("s")
    let b2 = b.map(fn(s) => s.len)
    let n = Box<int>.of
    let none: [string] = Box.none()
    let pr = Box.pair(a: 1, b: 2)
    let p = Pair(a: 1)
    let pe = p.none()
    let mk = make()
    let mk2 = make<string>()
    let sw = swap((1, "a"))
    let (q, rem) = divmod(9, 4)
    let bd = bounds([1, 2])
    let (:min, :max) = bd
    let f = find("x")
    let fv = f?.$1
    let rng = Range(low: 1, high: 4)
    var c = Counter()
    c.tap()
    let cnt = c.count
    let total = flow([[1, 2], [3]])
    let opt: int? = nil
    let dflt = opt ?? 5
    let chain = f?.name
    if let x = opt { println(x) }
    let tern = if total > 1 { "big" } else { "small" }
    let lam = fn(a: int, b: int) -> int { return a + b }
    fn local(x: int) -> int => x * 2
    let lv = local(2)
    let interp = "a{lv}b{dflt:04}"
}
`)
	wantLocalTypes(t, info, map[string]string{
		"b":      "Box<string>",
		"b2":     "Box<int>",
		"bd":     "({int max, int min})",
		"c":      "Counter",
		"chain":  "string?",
		"cnt":    "int",
		"dflt":   "int",
		"empty":  "Tree<int>",
		"f":      "(int, {string name, bool ok})?",
		"fv":     "int?",
		"i":      "int",
		"interp": "string",
		"items":  "[int]",
		"lam":    "fn(int, int) -> int",
		"lv":     "int",
		"max":    "int",
		"min":    "int",
		"mk":     "[int]",
		"mk2":    "[string]",
		"n":      "fn(int) -> Box<int>",
		"none":   "[string]",
		"opt":    "int?",
		"p":      "Pair<int, int>",
		"pe":     "[string]",
		"pr":     "[Box<int>]",
		"q":      "int",
		"r":      "Result<int>",
		"r2":     "Result<string>",
		"rem":    "int",
		"rng":    "Range",
		"sw":     "(string, int)",
		"tern":   "string",
		"total":  "int",
		"tree":   "Tree<int>",
		"v":      "string",
		"x":      "int",
	})
}
