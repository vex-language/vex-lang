package codegen

import "testing"

// Builds and runs programs that each use one area of the language and checks what they print.
func TestFeaturePrograms(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"json values", `import "vex:json"

enum Role: Codable {
    admin
    guest
}

enum Shape: Codable {
    circle(radius: float)
    rect(w: int, h: int)
    dot
}

enum Level: int, Codable {
    low = 1
    high = 5
}

struct User: Codable {
    name: string
    age: int
    tags: [string] = []
    email: string? = nil
    role = Role.guest
    scores: [string: float] = [:]
    shape = Shape.dot
    level = Level.low
    ok: bool = true
}

struct Day: Codable {
    year: int
    month: int

    fn encode() -> json.Json => json.Json.text(value: "{year}-{month}")

    static fn decode(value: json.Json) throws(json.JsonError) -> Day {
        guard let s = value.asString else {
            throw json.JsonError.mismatch(path: "", reason: "expected a date")
        }
        let parts = s.split("-")
        return Day(year: int(parts[0]), month: int(parts[1]))
    }
}

struct Trip: Codable {
    name: string
    days: [Day]
    tags: Set<string> = []
}

struct Box<T: Codable>: Codable {
    item: T
    count: int = 1
}

fn main() throws {
    let u = User(name: "Ann", age: 30, tags: ["a", "b"], email: "a@x.io", role: Role.admin, scores: ["m": 1.5], shape: Shape.rect(w: 2, h: 3), level: Level.high)
    let text = json.encode(u)
    println(text)
    println(json.encode(u, indent: 2))
    let back: User = try json.decode(text)
    println(back.name, back.tags, back.shape, back.level, back.email)
    let list = try json.decode<[User]>("[\{\"name\": \"Bo\", \"age\": 4, \"shape\": \{\"circle\": \{\"radius\": 2\}\}\}]")
    println(list[0].name, list[0].shape, list[0].role)
    let bad = try? json.decode<[User]>("[\{\"name\": \"Bo\", \"age\": \"x\"\}]")
    println(bad == nil)
    try json.decode<User>("\{\"age\": 3\}") catch e { println(e) }
    try json.decode<User>("\{\"name\": 1,") catch e { println("syntax") }
    try json.decode<Role>("\"boss\"") catch e { println(e) }
    try json.decode<Level>("7") catch e { println(e) }
    let trip = Trip(name: "x", days: [Day(year: 2024, month: 5)], tags: ["t"])
    let t = json.encode(trip)
    println(t)
    let t2: Trip = try json.decode(t)
    println(t2.days[0].month, t2.tags.len)
    try json.decode<Trip>("\{\"name\": \"y\", \"days\": [3]\}") catch e { println(e) }
    let b = Box(item: [1, 2], count: 3)
    println(json.encode(b))
    let b2 = try json.decode<Box<string>>("\{\"item\": \"s\"\}")
    println(b2.item, b2.count)
    let j = try json.parse("\{\"a\": [1, 2.5, true, null, \"s\\n\\u00e9\"], \"b\": \{\}\}")
    println(j.get("a")?.at(4)?.asString, j.get("a")?.at(1)?.asFloat, j.get("zz") == nil)
    println(json.write(j))
    let m: [string: [int]] = try json.decode("\{\"k\": [1, 2]\}")
    println(m, json.encode(m))
}
`, "{\"name\":\"Ann\",\"age\":30,\"tags\":[\"a\",\"b\"],\"email\":\"a@x.io\",\"role\":\"admin\",\"scores\":{\"m\":1.5},\"shape\":{\"rect\":{\"w\":2,\"h\":3}},\"level\":5,\"ok\":true}\n{\n  \"name\": \"Ann\",\n  \"age\": 30,\n  \"tags\": [\n    \"a\",\n    \"b\"\n  ],\n  \"email\": \"a@x.io\",\n  \"role\": \"admin\",\n  \"scores\": {\n    \"m\": 1.5\n  },\n  \"shape\": {\n    \"rect\": {\n      \"w\": 2,\n      \"h\": 3\n    }\n  },\n  \"level\": 5,\n  \"ok\": true\n}\nAnn [\"a\", \"b\"] Shape.rect(w: 2, h: 3) Level.high a@x.io\nBo Shape.circle(radius: 2.0) Role.guest\ntrue\nname: missing\nsyntax\nunknown case 'boss' of Role\nno case of Level has raw value 7\n{\"name\":\"x\",\"days\":[\"2024-5\"],\"tags\":[\"t\"]}\n5 1\ndays[0]: expected a date\n{\"item\":[1,2],\"count\":3}\ns 1\ns\né 2.5 true\n{\"a\":[1,2.5,true,null,\"s\\né\"],\"b\":{}}\n[\"k\": [1, 2]] {\"k\":[1,2]}\n"},
		{"isolates", `import "vex:isolate"

struct Point {
    x: int
    y: int
}

enum Shape {
    circle(center: Point, r: int)
    poly(points: [Point])
    empty
}

struct Wrapper {
    name: string
    maybe: int?
    pair: (int, string)
    table: [string: [int]]
    unique: Set<int> = []
}

fn crunch(n: int) -> int {
    var s = 0
    for i in 0..n {
        s = s &+ i * i
    }
    return s
}

fn fails() throws -> int {
    throw Error("bad input")
}

fn worker(jobs: Channel<int>, out: Channel<string>) {
    while let n = jobs.receiveSync() {
        out.send("done {n}")
    }
    out.close()
}

async fn main() throws {
    let n = 1000
    println(await isolate.run(fn() -> int { return crunch(n) }))
    println(await isolate.run(fn() -> int { return crunch(10) }))
    let p = Point(x: 1, y: 2)
    let shapes = [Shape.circle(center: p, r: 3), Shape.poly(points: [p, p]), Shape.empty]
    let echoed = await isolate.run(fn() -> [Shape] { return shapes })
    match echoed[1] {
        poly(pts) => println("points:", pts)
        circle(c, r) => println(c, r)
        empty => println("empty")
    }
    let w = Wrapper(name: "w", maybe: 3, pair: (1, "a"), table: ["k": [1, 2]], unique: [4, 5])
    let w2 = await isolate.run(fn() -> Wrapper { return w })
    println(w2.name, w2.maybe, w2.pair, w2.table, w2.unique.len)
    let r = try? await isolate.run(fails)
    println(r)
    let msg = try await isolate.run(fn() throws -> string { return "ok" })
    println(msg)
    let parts = await all([isolate.run(fn() -> int { return crunch(10) }), isolate.run(fn() -> int { return crunch(20) })])
    println(parts)
    let jobs = Channel<int>()
    let out = Channel<string>()
    isolate.spawn(fn() { worker(jobs, out) })
    for i in 0..3 {
        jobs.send(i)
    }
    jobs.close()
    while let m = await out.receive() {
        println(m)
    }
    let box = Channel<Point>()
    isolate.spawn(fn() { box.send(Point(x: 7, y: 8)) })
    println(await box.receive())
    println(isolate.cores() > 0)
}
`, "332833500\n285\npoints: [Point(x: 1, y: 2), Point(x: 1, y: 2)]\nw 3 (1, \"a\") [\"k\": [1, 2]] 2\nnil\nok\n[285, 2470]\ndone 0\ndone 1\ndone 2\nPoint(x: 7, y: 8)\ntrue\n"},
		{"reload", `import "vex:runtime/reload"

struct Size {
    let w: float
    let h: float
}

struct Node {
    name: string
    next: Node?
    kids: [Node]
}

enum Shape {
    circle(r: float)
    rect(size: Size)
    none
}

struct Box<T> {
    value: T
    tags: Set<string>
}

interface Animal {
    fn sound() -> string
}

struct Dog: Animal {
    name: string
    fn sound() -> string => "woof {name}"
}

struct Cat: Animal {
    lives: int
    fn sound() -> string => "meow {lives}"
}

struct State {
    count: int
    title: string
    shapes: [Shape]
    scores: [string: [int]]
    size: Size
    pair: (int, {string label})
    maybe: int?
    box: Box<[int]>
    pets: [Animal]
    data: Bytes
    span: Range
    flag: bool
    ratio: float
}

struct Holder {
    onTap: (fn() -> int)?
}

struct Pipe {
    channel: Channel<int>
}

fn roundTrip<T>(x: T) -> T? {
    guard let bytes = reload.snapshot(x) else {
        return nil
    }
    return reload.restore<T>(bytes)
}

fn main() {
    let s = State(
        count: 3,
        title: "héllo",
        shapes: [Shape.circle(r: 1.5), Shape.rect(size: Size(w: 2.0, h: 3.0)), Shape.none],
        scores: ["a": [1], "b": []],
        size: Size(w: 4.0, h: 5.0),
        pair: (7, label: "x"),
        maybe: nil,
        box: Box(value: [1, 2, 3], tags: Set(["p"])),
        pets: [Dog(name: "rex"), Cat(lives: 9)],
        data: Bytes([1, 2, 255]),
        span: 2..10,
        flag: true,
        ratio: 0.5,
    )
    guard let bytes = reload.snapshot(s) else {
        return
    }
    let back: State? = reload.restore(bytes)
    guard let r = back else {
        return
    }
    println(r.count, r.title, r.shapes, r.scores, r.size, r.pair, r.maybe, r.flag, r.ratio)
    println(r.box.value, r.box.tags, r.data, r.span, r === s)
    for p in r.pets {
        println(p.sound())
    }
    let a = Node(name: "a", next: nil, kids: [])
    let b = Node(name: "b", next: a, kids: [a, a])
    a.next = b
    if let nb = roundTrip(b), let na = nb.next {
        println(nb.name, na.name, na.next === nb, nb.kids[0] === nb.kids[1], nb.kids[0] === na)
    }
    let list = [1, 2]
    if let pair = roundTrip((list, list)) {
        println(pair.$1 === pair.$2)
    }
    println(roundTrip(Box(value: "x", tags: Set<string>()))?.value ?? "", roundTrip(3.5) ?? 0.0)
    println(reload.snapshot(Holder(onTap: fn() -> int { return 1 })) == nil, reload.snapshot(Holder(onTap: nil)) != nil)
    println(reload.snapshot(Pipe(channel: Channel<int>())) == nil)
    println(reload.restore<Node>(bytes) == nil, reload.restore<State>(Bytes([1, 2, 3])) == nil)
    let longer = bytes.copy()
    longer.push(0)
    println(reload.restore<State>(bytes[0..bytes.len - 1]) == nil, reload.restore<State>(longer) == nil)
    println(reload.shapeOf<State>() == reload.shapeOf<State>(), reload.shapeOf<Box<int>>() != reload.shapeOf<Box<string>>())
}
`, "3 héllo [Shape.circle(r: 1.5), Shape.rect(size: Size(w: 2.0, h: 3.0)), Shape.none] [\"a\": [1], \"b\": []] Size(w: 4.0, h: 5.0) (7, label: \"x\") nil true 0.5\n[1, 2, 3] [\"p\"] Bytes(3 bytes: 01 02 ff) 2..10 false\nwoof rex\nmeow 9\nb a true true true\ntrue\nx 3.5\ntrue true\ntrue\ntrue true\ntrue true\ntrue true\n"},
		{"enums equality", `enum Color: int {
    red = 1
    green
    blue = 10
    black

    fn isDark() -> bool => self == .black
    fn code() -> string => "#{rawValue}"
}

enum Level: string {
    low = "L"
    high = "H"
    unknown
}

enum Money {
    cents(n: int)
    none

    operator +(other: Money) -> Money => .cents(n: value() + other.value())
    operator -() -> Money => .cents(n: -value())
    operator *(k: int) -> Money => .cents(n: value() * k)
    operator <(other: Money) -> bool => value() < other.value()
    operator ==(other: Money) -> bool => value() == other.value()
    operator [](part: int) -> int => value() / part

    fn value() -> int => match self {
        cents(n) => n
        none => 0
    }
}

enum Dir { north, south }

extension Dir {
    operator -() -> Dir => match self {
        north => .south
        south => .north
    }
}

struct Point: Hashable {
    x: int
    y: int
}

struct Email: Hashable {
    address: string
    operator ==(other: Email) -> bool => address.lower() == other.address.lower()
    fn hash() -> int => hash(address.lower())
}

struct Node: Equatable {
    value: int
    next: Node?
}

enum Key: Hashable {
    id(n: int)
    name(s: string)
    none
}

struct Box<T: Equatable>: Equatable {
    item: T
}

struct Grid {
    cells: [int] = [0, 0, 0]
    operator [](i: int) -> int => cells[i]
    operator []=(i: int, v: int) { cells[i] = v }
}

struct Vec {
    x: int
    y: int
    operator +(o: Vec) -> Vec => Vec(x: x + o.x, y: y + o.y)
    operator -(o: Vec) -> Vec => Vec(x: x - o.x, y: y - o.y)
    operator ==(o: Vec) -> bool => x == o.x && y == o.y
    operator <(o: Vec) -> bool => x < o.x
}

fn main() {
    println(Color.green.rawValue, Color.black.rawValue, Color.red.name, Color.blue.code(), Color.black.isDark())
    println(Color(rawValue: 10) ?? Color.red, Color(rawValue: 3) == nil, Color.allCases)
    println(Level.unknown.rawValue, Level(rawValue: "H") ?? Level.low, Level.allCases.len)
    let m = Money.cents(n: 5) + Money.cents(n: 7)
    println(m, -m, m * 3, m < Money.cents(n: 20), m == Money.cents(n: 12), m[4], m != Money.none)
    println(-Dir.north, -(-Dir.north))
    let a = Point(x: 1, y: 2)
    let b = Point(x: 1, y: 2)
    println(a == b, a != b, a === b, a === a, a == Point(x: 2, y: 1))
    var seen: [Point: string] = [a: "first"]
    seen[b] = "second"
    seen[Point(x: 0, y: 0)] = "origin"
    println(seen.len, seen[Point(x: 1, y: 2)] ?? "?")
    let mails = [Email(address: "Ann@x.io"): 1]
    println(mails[Email(address: "ann@X.IO")] ?? 0, Email(address: "A") == Email(address: "a"))
    let n1 = Node(value: 1, next: Node(value: 2, next: nil))
    let n2 = Node(value: 1, next: Node(value: 2, next: nil))
    println(n1 == n2, n1 == Node(value: 1, next: nil), n1 !== n2)
    let keys: [Key: int] = [Key.id(n: 1): 10, Key.name(s: "x"): 20, Key.none: 30]
    println(keys[Key.id(n: 1)] ?? 0, keys[Key.name(s: "x")] ?? 0, keys[Key.none] ?? 0, keys[Key.id(n: 2)] ?? -1)
    println(Key.id(n: 1) == Key.id(n: 1), Key.id(n: 1) == Key.id(n: 2), Key.id(n: 1) == Key.none)
    println([1, 2, 3] == [1, 2, 3], [1, 2] == [1, 2, 3], [[a], [b]] == [[b], [a]], ["a": [1]] == ["a": [1]], ["a": 1] == ["a": 2])
    let r: [(int, string): bool] = [(1, "a"): true]
    println(r[(1, "a")] ?? false, r[(2, "a")] ?? false, (1, "a") == (1, "a"))
    println(Box(item: [1]) == Box(item: [1]), Box(item: "x") == Box(item: "y"))
    println(hash(a) == hash(b), hash("x") == hash("x"), hash(1) == hash(2))
    var g = Grid()
    g[1] = 5
    g[2] += 3
    println(g[0], g[1], g[2])
    var v = Vec(x: 1, y: 2)
    v += Vec(x: 1, y: 1)
    v -= Vec(x: 0, y: 1)
    println(v, v == Vec(x: 2, y: 2), v < Vec(x: 3, y: 0), v > Vec(x: 3, y: 0), v >= v)
    let k: AnyHashable = 7
    let o: AnyHashable? = 7
    let nothing: AnyHashable? = nil
    println(7 == k, k == 7, 8 != k, "7" == k, 7 == o, 7 == nothing)
    let anys: [AnyHashable: int] = [1: 1, "s": 2, a: 3]
    println(anys[1] ?? 0, anys["s"] ?? 0, anys[a] ?? 0, anys[99] ?? -1)
}
`, "2 11 red #10 true\nColor.blue true [Color.red, Color.green, Color.blue, Color.black]\nunknown Level.high 3\nMoney.cents(n: 12) Money.cents(n: -12) Money.cents(n: 36) true true 3 true\nDir.south Dir.north\ntrue false false true false\n2 second\n1 true\ntrue false true\n10 20 30 -1\ntrue false false\ntrue false true true false\ntrue false true\ntrue false\ntrue true false\n0 5 3\nVec(x: 2, y: 2) true true false true\ntrue true true false true false\n1 2 3 -1\n"},
		{"collections", `struct Point: Hashable {
    x: int
    y: int
}

enum Color { red, green, blue }

struct Version {
    major: int
    minor: int
    operator <(other: Version) -> bool => major < other.major || (major == other.major && minor < other.minor)
}

fn unique<T: Hashable>(items: [T]) -> Set<T> => Set(items)

fn evens(n: int) -> Set<int> => [for i in 0..n if i % 2 == 0 i]

const vowels: Set<string> = ["a", "e", "i", "o", "u"]

fn main() {
    let primes: Set<int> = [2, 3, 5, 7]
    var seen = Set<string>()
    println(seen.insert("a"), seen.insert("a"), seen.len)
    println(seen.remove("a"), seen.remove("a"), seen.isEmpty)
    let s = Set([1, 2, 2, 1])
    println(s, s.len, s.contains(2), s.contains(3))
    println(primes.intersection([3, 4, 5]), primes.union(s), primes.subtracting([2, 7, 9]))
    println(Set([2]).isSubset(of: primes), primes.isSubset(of: [2]))
    println(primes == [7, 5, 3, 2], primes == s, primes != s, primes.toList().len)
    println(unique([Point(x: 1, y: 1), Point(x: 1, y: 1)]).len, evens(7), vowels.contains("e"))
    var ordered: Set<string> = ["b", "a", "c"]
    ordered.insert("a")
    ordered.remove("b")
    for x in ordered {
        print(x, "")
    }
    println()
    let nums = [3, 1, 2]
    println(nums.sorted(), nums.sorted(by: fn(a, b) => a > b), nums.reversed())
    println(nums.flatMap(fn(x) => [x, -x]), nums.reduce(0, fn(n, x) => n + x), nums.max(), nums.min())
    println(["b", "a"].min(), [0.5, 0.25].sum(), [1, 2, 3].sum())
    println([Version(major: 2, minor: 0), Version(major: 1, minor: 5)].sorted().map(fn(v) => "{v.major}.{v.minor}"))
    println([Color.blue, Color.red].sorted(), [2.5, -1.0, 0.5].max())
    println(nums.enumerated(), zip(nums, ["a", "b"]), nums.indices, nums[1..3])
    for (i, x) in nums.enumerated() {
        if i == 0 { continue }
        print("{i}={x}", "")
    }
    println()
    for (x, y) in zip(nums, ["a", "b", "c", "d"]) { print("{x}{y}", "") }
    println()
    for (y, x) in zip(["p", "q"], nums) { print("{y}{x}", "") }
    println()
    for i in nums.indices { print(i, "") }
    println()
    for c in "héllo".chars() { print(c, "") }
    println()
    for i in (0..10).step(3) { print(i, "") }
    println()
    for i in 5..=7 { print(i, "") }
    println()
    var grow = [1, 2]
    for (i, x) in grow.enumerated() { grow.push(x + i + 10) }
    println(grow)
    var ages = ["ann": 31, "bob": 25, "cat": 40]
    println(ages.getOrPut("ann") { 0 }, ages.getOrPut("dan") { 19 }, ages.len)
    println(ages.update("bob") { it + 1 }, ages.update("zoe") { old in old + 1 })
    println(ages.filter { name, age in age >= 30 }.len, ages.mapValues { v in v * 2 }["bob"] ?? 0)
    println(ages.keys.sorted(), ages.values.sorted(), ages.isEmpty)
    ages.remove("ann")
    println(ages.len, ages["ann"] ?? -1, ages.contains("bob"))
    var groups: [string: [string]] = [:]
    for word in ["apple", "avocado", "banana"] {
        groups.getOrPut(word.substring(0, 1)) { [] }.push(word)
    }
    println(groups)
    for k, v in groups { println(k, v.len) }
    var counts: [string: int] = [:]
    for w in "a b a c b a".split(" ") {
        let n = counts.update(w) { it + 1 }
        if n == nil { counts[w] = 1 }
    }
    println(counts)
    ages.clear()
    println(ages.isEmpty)
    var list = [5, 3, 8]
    list.sort()
    list.insert(4, at: 1)
    list.remove(at: 0)
    println(list, list.pop(), list.first, list.last, list.contains(8), list.indexOf(8))
    list.push(1)
    list.push(2)
    println(list, list.len, list.slice(1, 3))
    let doubles = list.map { it * 2 }.filter { it > 4 }
    println(doubles, list.any { it > 7 }, list.all { it > 0 })
    let matrix = [[1, 2], [3, 4]]
    println(matrix.map { row in row.sum() }, matrix.flatMap { it }, [for r in matrix for c in r if c > 1 c * 10])
    let strs = ["x", "y"]
    println(strs.join("-"), "a,b,,c".split(","), "  pad ".trim(), "abc".upper(), "héllo".len)
    println("abc".contains("b"), "abc".startsWith("a"), "abc".replace("b", "B"), "abc".indexOf("c") ?? -1)
}
`, "true false 1\ntrue false true\n[1, 2] 2 true false\n[3, 5] [2, 3, 5, 7, 1] [3, 5]\ntrue false\ntrue false true 4\n1 [0, 2, 4, 6] true\na c \n[1, 2, 3] [3, 2, 1] [2, 1, 3]\n[3, -3, 1, -1, 2, -2] 6 3 1\na 0.75 6\n[\"1.5\", \"2.0\"]\n[Color.red, Color.blue] 2.5\n[(0, 3), (1, 1), (2, 2)] [(3, \"a\"), (1, \"b\")] 0..3 [1, 2]\n1=1 2=2 \n3a 1b 2c \np3 q1 \n0 1 2 \nh é l l o \n0 3 6 9 \n5 6 7 \n[1, 2, 11, 13]\n31 19 4\n26 nil\n2 52\n[\"ann\", \"bob\", \"cat\", \"dan\"] [19, 26, 31, 40] false\n3 -1 true\n[\"a\": [\"apple\", \"avocado\"], \"b\": [\"banana\"]]\na 2\nb 1\n[\"a\": 3, \"b\": 2, \"c\": 1]\ntrue\n[4, 5] 8 4 5 false nil\n[4, 5, 1, 2] 4 [5, 1]\n[8, 10] false true\n[3, 7] [1, 2, 3, 4] [20, 30, 40]\nx-y [\"a\", \"b\", \"\", \"c\"] pad ABC 5\ntrue true aBc 2\n"},
		{"patterns", `interface View {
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

struct Image: View {
    width: int
    fn describe() -> string => "image {width}"
}

enum Spacer: View {
    small
    sized(n: int)
    fn describe() -> string => "spacer"
}

struct Point {
    x: int
    y: int
}

enum Shape {
    circle(radius: int)
    rect(width: int, height: int)
    dot
}

fn render(view: View) -> string {
    if view is Text {
        return "T:" + view.content
    }
    if view is Image && view.width > 10 {
        return "wide image {view.width}"
    }
    return match view {
        Button(:label) => "B:" + label
        s: Spacer => "S:" + s.describe()
        i: Image when i.width == 0 => "empty image"
        _ => "other " + view.describe()
    }
}

fn firstTappable(views: [View]) -> string {
    for v in views {
        if v is Tappable {
            return v.tap()
        }
    }
    return "none"
}

fn asText(v: View) -> string? {
    if let t = v as? Text {
        return t.content
    }
    guard let b = v as? Button else { return nil }
    return b.label
}

fn classify(n: int) -> string => match n {
    0 => "zero"
    1..=9 => "digit"
    10..100 => "tens"
    _ => "big"
}

fn describe(s: Shape) -> string => match s {
    circle(r) when r > 5 => "big circle"
    circle(r) => "circle {r}"
    rect(w, h) => "rect {w}x{h}"
    dot => "dot"
}

fn region(p: Point) -> string => match p {
    Point(x: 0, y: 0) => "origin"
    Point(x: 0, :y) => "y-axis {y}"
    Point(:x, y: 0) => "x-axis {x}"
    _ => "plane"
}

fn lists(xs: [int]) -> string => match xs {
    [] => "empty"
    [x] => "one {x}"
    [x, ...rest] => "first {x}, {rest.len} more"
}

fn pairs(t: (int, bool)) -> string => match t {
    (0, _) => "zero"
    (n, true) => "yes {n}"
    (n, false) => "no {n}"
}

fn strings(s: string) -> int => match s {
    "a" => 1
    "b" => 2
    _ => 0
}

fn maybe(o: int?) -> string {
    if let n = o {
        return "got {n}"
    }
    return "nothing"
}

fn main() {
    let views: [View] = [Text(content: "hi"), Image(width: 20), Image(width: 0), Spacer.sized(n: 2), Button(label: "ok"), Image(width: 5)]
    for v in views { println(render(v)) }
    println(firstTappable(views), firstTappable([Text(content: "x")]))
    println(asText(views[0]), asText(views[4]), asText(views[1]))
    for n in [0, 5, 50, 500] { print(classify(n), "") }
    println()
    println(describe(Shape.circle(radius: 9)), describe(Shape.circle(radius: 2)), describe(Shape.rect(width: 1, height: 2)), describe(Shape.dot))
    println(region(Point(x: 0, y: 0)), region(Point(x: 0, y: 3)), region(Point(x: 4, y: 0)), region(Point(x: 1, y: 1)))
    println(lists([]), lists([1]), lists([1, 2, 3]))
    println(pairs((0, true)), pairs((4, true)), pairs((5, false)))
    println(strings("a"), strings("b"), strings("z"), maybe(nil), maybe(4))
    let s = Shape.rect(width: 3, height: 4)
    if s case rect(w, h) when w < h { println("tall", w, h) }
    if s case circle(r) { println(r) } else { println("not a circle") }
    var i = 0
    while i < 5 {
        i += 1
        if i == 2 { continue }
        if i == 4 { break }
        print(i, "")
    }
    println()
    var opt: int? = 3
    while let n = opt {
        print(n, "")
        opt = if n > 1 { n - 1 } else { nil }
    }
    println()
    let (a, b) = (1, "two")
    let (:x, :y) = (x: 5, y: 6)
    println(a, b, x, y)
    let anyList: [AnyHashable] = [1, "s", Point2(v: 3)]
    println(anyList.len)
}

struct Point2: Hashable {
    v: int
}
`, "T:hi\nwide image 20\nempty image\nS:spacer\nB:ok\nother image 5\ntapped ok none\nhi ok nil\nzero digit tens big \nbig circle circle 2 rect 1x2 dot\norigin y-axis 3 x-axis 4 plane\nempty one 1 first 1, 2 more\nzero yes 4 no 5\n1 2 0 nothing got 4\ntall 3 4\nnot a circle\n1 3 \n3 2 1 \n1 two 5 6\n3\n"},
		{"async flow", `import "vex:time"

enum Shape {
    circle
    square
}

struct Point {
    x: int
    y: int
}

fn pick(s: Shape) -> int {
    match s {
        circle => {
            defer { println("arm cleanup") }
            return 1
        }
        square => return 2
    }
}

fn loopMatch() {
    outer: for i in 0..5 {
        match i {
            1 => continue outer
            3 => break outer
            _ => {
                defer { println("arm {i} left") }
                if i == 2 {
                    continue
                }
                println("arm {i}")
            }
        }
    }
}

fn closures() {
    let f = fn(n: int) -> int {
        defer { println("closure cleanup {n}") }
        if n > 1 {
            return n
        }
        return 0
    }
    println(f(5), f(0))
}

fn risky(n: int) throws -> int {
    defer { println("risky {n} done") }
    if n < 0 {
        throw Error("negative")
    }
    return n
}

async fn ticks(n: int) -> Stream<int> {
    for i in 0..n {
        await time.sleep(1)
        yield i
    }
}

async fn squares(source: Stream<int>) -> Stream<int> {
    for await x in source {
        yield x * x
    }
}

async fn forever() -> Stream<int> {
    var i = 0
    while true {
        yield i
        i += 1
    }
}

async fn collect<T>(s: Stream<T>) -> [T] {
    var out: [T] = []
    for await x in s {
        out.push(x)
    }
    return out
}

async fn fetch(name: string, ms: int) -> string {
    await time.sleep(ms)
    return name
}

async fn slowCount() -> int {
    await time.sleep(5000)
    return 1
}

async fn failing() throws -> int {
    throw Error("nope")
}

async fn main() throws {
    println(pick(Shape.circle), pick(Shape.square))
    loopMatch()
    closures()
    println(try risky(2), try? risky(-1), try risky(-2) catch e { -9 })
    println(await collect(squares(ticks(4))))
    for await i in forever() {
        if i == 2 { break }
        println("got", i)
    }
    let points = StreamController<Point>()
    let reader = async fn() {
        for await p in points.stream {
            println("point", p.x, p.y)
        }
        println("points done")
    }
    let done = reader()
    points.add(Point(x: 1, y: 2))
    points.add(Point(x: 3, y: 4))
    points.close()
    await done
    println(await time.timeout(fetch("fast", 1), 2000) ?? "late")
    println(await time.timeout(fetch("slow", 5000), 10) ?? "late")
    println(await time.timeout(time.sleep(1), 2000), await time.timeout(time.sleep(5000), 5))
    let r = try? await time.timeout(failing(), 2000)
    println(r)
    let f = slowCount()
    f.cancel()
    println(f.isCancelled)
    let both = await all([fetch("a", 2), fetch("b", 1)])
    println(both)
    println("{3.14159:.2} {42:05} {255:x} {1234567:,} {"ab":>4} {7:+}")
    let big = 1_000
    println(big, 0xff, 0b101, 1e3, 7 / 2, 7 % 3, -7 / 2, 7.0 / 2.0, 1 << 4, 0xf0 >> 4, 6 & 3, 6 | 3, 6 ^ 3, ~5)
    println(str(3) + "x")
}
`, "arm cleanup\n1 2\narm 0\narm 0 left\narm 2 left\nclosure cleanup 5\nclosure cleanup 0\n5 0\nrisky 2 done\nrisky -1 done\nrisky -2 done\n2 nil -9\n[0, 1, 4, 9]\ngot 0\ngot 1\npoint 1 2\npoint 3 4\npoints done\nfast\nlate\ntrue false\nnil\ntrue\n[\"a\", \"b\"]\n3.14 00042 ff 1,234,567   ab +7\n1000 255 5 1000.0 3 1 -3 3.5 16 15 2 7 5 -6\n3x\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := runProject(t, map[string]string{"main.vx": tc.src}); got != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}
