# Vex Syntax

Vex aims to be readable at first sight for anyone who knows Dart, Swift, Kotlin, Go or TypeScript.

Principles:
- **Familiar:** `let` / `var`, `fn`, `name: Type`, and `if` / `for` without parentheses.
- **Low noise:** no semicolons, no `self.` inside methods.
- **One way to create things:** `User(name: "Ann")` and `Text("Hi")` look the same.
- **Readable calls:** named and default arguments.
- **Interpolation:** `"Hi {name}"` instead of `"Hi " + name`.
- **Helpful errors** that point at the problem and suggest a fix.

## Basics

```swift
// `let` can't change, `var` can.
let name = "Vex"            // inferred: string
var count = 0               // inferred: int
let price: float = 9.99     // explicit type

println("Hello, {name}! Count is {count + 1}")
```

A new line ends a statement. A line ending with an operator, `,` or an opening bracket continues on the next line, and so does a line that starts with `.member`, which keeps chains readable:

```swift
Text("Count: {count}")
    .size(24)
    .color(blue)
```

## Literals and comments

```swift
let count = 1_000_000        // `_` separates digits
let mask = 0xFF              // also 0b1010 and 0o17
let ratio = 2.5e-3
let text = "Tab\tquote\" brace\{ smile \u{1F600}"

/// Doc comment for the next declaration.
/* Block comments /* can nest */ too. */
```

`vex doc` turns `///` comments into API documentation; see [Documentation](#documentation).

Escapes: `\n` `\t` `\r` `\\` `\"` `\{` `\}` and `\u{...}`. A `"..."` string stays on one line.

An interpolated value can take a format spec after a `:`, as in Python and Rust:

```swift
println("{price:.2}")        // 9.99: two digits after the point
println("{n:04} {n:6}")      // 0042 and "    42": zeros, or spaces, to a width
println("{name:<10}|")       // left-aligned in 10 characters; also > and ^
println("{name:*^9}")        // ***Ann***: a fill character before the alignment
println("{n:x} {n:#X}")      // 2a 0x2A; also b for binary and o for octal
println("{n:+} {big:,}")     // +42 1,234,567
println("{x:+08.3}")         // +003.142
```

- The parts, each optional, go in this order: fill and alignment (`<` `>` `^`), `+` to always show the sign, `#` for a `0x`, `0b` or `0o` prefix, `0` to pad with zeros after the sign, the width, `,` for thousands separators, `.` and the digits after the point, and the base `x`, `X`, `b` or `o`.
- Any value can be padded and aligned; the width counts characters. Numbers are right-aligned by default and other values left-aligned.
- A sign, zeros, separators and a precision need an `int` or `float`, and a base needs an `int`. An `int` with a precision prints like a float: `{3:.1}` is `3.0`. Rounding is as in `toFixed`, halves away from zero.
- The spec is plain text, checked when compiling. A `:` inside brackets, a call or a nested string isn't a spec: `{m["a"] ?? 0:03}`.

A multi-line string starts with `"""` at the end of a line and ends with `"""` on its own line, as in Swift. The indentation of the closing `"""` is removed from every line, so the string can be indented with the code around it:

```swift
fn help() -> string {
    return """
        Usage: vex <command>
          run    build and run "{name}"
        """
}
// "Usage: vex <command>\n  run    build and run \"app\""
```

- The text starts on the line after the opening `"""`, and the line break before the closing `"""` isn't part of the string.
- Every line must be indented at least as much as the closing `"""`; blank lines may be shorter.
- `"` and `""` need no escape inside; write `\"""` for three quotes.
- A `\` at the end of a line joins it to the next line.
- Escapes and `{interpolation}` work as in other strings. Windows line endings become `\n`.

A raw string, written `r"..."` or `r"""..."""` as in Dart, keeps `\` and `{` as plain text, for patterns, paths and JSON:

```swift
let number = r"\d+\.\d+"
let folder = r"C:\Users\ann"
let body = r"""
    {"name": "{not interpolated}"}
    """
```

A raw `r"..."` string can't contain `"`; use `r"""..."""` for that.

## Constants

`const` declares a value fixed when the program is compiled. The type is inferred, or written after the name.

```swift
const maxUsers = 100
const timeout: float = 2.5
pub const appName = "vex"                  // usable from other modules
const greeting = "hello from {appName}"
const limit = maxUsers * 2 + 1
const origin = (x: 0, y: 0)
const defaultLight = Light.red
const primes = [2, 3, 5, 7]
const codes = ["ok": 200, "missing": 404]

struct Circle {
    static const pi = 3.14159              // Circle.pi, or pi inside its methods
    radius: float
    fn area() -> float => pi * radius * radius
}

match code {
    okCode => "ok"                         // a constant as a pattern
    _ => "other"
}

var mine = primes.copy()                   // a changeable copy
mine.push(11)
```

- A constant's value is made of literals, other constants, operators, string interpolation, records, enum cases, and lists and maps of those. It can't call functions or use `if`, `for` or `...` inside a list.
- `int`, `bool` and `string` constants are worked out by the compiler and written into the code where they are used. Overflow and division by zero are compile errors.
- Lists, maps and other values are built once when the program starts, before `main`, and shared by every isolate.
- Constant lists and maps can't change: `primes.push(11)` is a compile error, and changing one through another name fails when the program runs, as for a list frozen with `freeze()`. Use `.copy()` for a changeable copy.
- Constants can be declared in any order; one that depends on itself is an error.
- In a pattern, a name that refers to a constant matches values equal to it, unless a local variable has the same name.
- Generic structs and enums can't have constants.

## Top-level and static variables

`let` and `var` outside functions declare variables the whole program shares, and `static let` and `static var` declare them on a struct or enum. Unlike constants, their starting value can be anything, function calls included.

```swift
var visits = 0
let config = loadConfig()                  // runs the first time config is used
pub var theme = Theme(name: "light")       // other modules can read and change it

struct Router {
    static var stack: [Page] = []
    static fn push(p: Page) { stack.push(p) }   // Router.stack outside the struct
}

fn visit() -> int {
    visits += 1
    return visits
}
```

- Each variable is set up the first time it is used, not before `main`, so unused ones cost nothing and the order of declarations doesn't matter. That holds across modules and packages too: there is no module start-up order, and a starting value that uses another module's variable sets that one up first. A starting value that ends up using its own variable stops the program with an error.
- Each isolate has its own copy, set up on its first use there. Changes in one isolate are never seen by another, so no locks are needed.
- `let` variables can't be assigned again, but a list or map they hold can still change, as with a local `let`.
- A starting value can't use `await` or pass errors up with `try`; use `try?` or `try ... catch`.
- Names in patterns bind new variables even when a top-level variable has the same name; only constants are compared.
- Generic structs and enums can't have static variables, and neither can extensions of built-in types.

## Functions

```swift
fn add(a: int, b: int) -> int {
    return a + b
}

/// One-line function.
fn square(x: int) -> int => x * x

/// Default and named parameters.
fn greet(name: string, greeting: string = "Hi") {
    println("{greeting}, {name}!")
}

greet("Sam")                       // Hi, Sam!
greet("Sam", greeting: "Welcome")  // Welcome, Sam!
```

A default value is worked out at each call that leaves the argument out.

**Caller location.** A parameter that defaults to `#callerLocation` gets the place of each call that leaves it out, as a `SourceLocation`, as Swift's `#fileID` and `#line` defaults do. Logging, assertion and test helpers use it to report the line that called them:

```swift
fn check(ok: bool, at: SourceLocation = #callerLocation) {
    if !ok {
        println("check failed at {at}")   // check failed at lib/cart.vx:12:5
    }
}

check(total > 0)                           // at gets this line
```

- `SourceLocation` is a built-in struct with `file`, `line` and `column`, which prints as `file:line:column`. It is `Hashable` and `Codable`, and can be created like any struct: `SourceLocation(file: "a.vx", line: 1, column: 1)`.
- `file` is relative to the project folder, with forward slashes on every system: `main.vx`, `lib/cart.vx`, `test/cart_test.vx`. A program of one file gives its file name. A package's files start with `package:` and the package's name, as in `package:charts/lib/line.vx`.
- `line` and `column` are where the call starts, counted from 1; for `cart.add(item)` that is the `c` of `cart`.
- Each call site's `SourceLocation` is made once, when compiling: a read-only object outside the heap that the collector never scans or frees, so a call or struct creation that fills it in allocates nothing, in every build. The same call site always gives the same object, so two of its locations are `===` as well as `==`.
- It works for functions, methods, static methods, extension methods, interface methods, generic functions and closures' calls of them. A function only sees its own caller: to report its caller's caller, take a `SourceLocation` parameter of its own and pass it on, as in `log(msg, at: at)`.
- A struct field defaulting to `#callerLocation` gets the place where the struct is created, since fields are the parameters of its constructor: `Event(name: "start")` records that line in `struct Event { name: string; origin: SourceLocation = #callerLocation }`. JSON decoding that leaves the field out gives the location of the `#callerLocation` in the struct.
- `#callerLocation` must be the whole default value: `= #callerLocation` and nothing else. Anywhere else, such as `let here = #callerLocation`, is an error, `#callerLocation can only be the default value of a parameter or field`.

## Control flow

```swift
if count > 10 {
    println("big")
} else if count > 5 {
    println("medium")
} else {
    println("small")
}

for i in 0..5 { println(i) }               // 0 to 4
for i in 1..=5 { println(i) }              // 1 to 5
for fruit in fruits { println(fruit) }
for i, fruit in fruits { println("{i}: {fruit}") }
for c in "héllo" { println(c) }           // each character, as a string
for i, c in "héllo" { println("{i}: {c}") }   // with its index, counted in characters

while running { tick() }

repeat {
    line = readLine()
} while line != "quit"                    // runs at least once
```

`else` must be on the same line as the closing `}`, and so must the `while` of `repeat { } while`.

**Named loops.** A name before a loop lets `break` and `continue` leave an outer loop from inside an inner one.

```swift
outer: for row in grid {
    for cell in row {
        if cell < 0 { continue outer }   // next row
        if cell == target { break outer } // stop both loops
    }
}
```

A name can't repeat the name of a loop around it, and closures start without any loop names.

**`defer`.** A `defer` block runs when the block it is in ends, however it ends: at its last line, or through `return`, `throw`, `break`, `continue` or an error passed up by `try`. Several deferred blocks run last first.

```swift
fn copy(from: string, to: string) throws {
    let src = try open(from)
    defer { src.close() }
    let dst = try open(to)
    defer { dst.close() }                // closes before src
    try dst.write(src.read())
}

for job in jobs {
    defer { println("{job} done") }      // after every pass, even one cut short by continue
    if job.skip { continue }
    job.run()
}
```

- A deferred block runs only if the `defer` line was reached.
- It sees the variables declared before it, with the values they have when it runs.
- It can't `return` or `throw`, pass up an error with `try`, or `break` or `continue` a loop outside it. Errors inside it are handled with `try?` or `try ... catch`.

**`if` as a value.** An `if` with an `else` gives a value, so it works anywhere an expression does. Vex has no `? :` operator.

```swift
let color = if selected { blue } else { gray }
let size = if n > 100 { "large" } else if n > 10 { "medium" } else { "small" }
let label = if let name = user.name { "Hi {name}" } else { "Welcome" }
println("{count} {if count == 1 { "item" } else { "items" }}")
return if s case circle(r) { 3.14 * r * r } else { 0.0 }
```

- Every branch holds a single expression of the same type, and `else` is required. A branch holding only another `if` gives that `if`'s value.
- A branch may be `panic(...)` instead of a value.
- With a declared type, branches convert to it: `let n: int? = if ok { 5 } else { nil }`. Without one, `if ok { 5 } else { nil }` is an error, since `nil` doesn't fit the `int` the first branch gives.
- Only the branch taken runs.
- The `if` ends at its last `}`, so in `1 + if ok { 2 } else { 3 } * 4` the `* 4` applies to the value of the whole `if`.

A loop over a list visits the items it had when the loop started, as in Go: items pushed, inserted or removed inside the loop don't change what it visits. A value assigned in place with `xs[i] = v` is seen when the loop reaches it, unless the loop has already changed the list's length or order.

Conditions don't need parentheses, and lines don't need a `;` at the end. The compiler warns about both, as it does about other habits from C-style languages, but still builds the program.

## Lists

```swift
var nums = [1, 2, 3]
nums.push(4)
println(nums.len)        // 4
println(nums[0])         // 1
println(nums)            // [1, 2, 3, 4]
let snapshot = nums.copy()   // a separate list with the same elements

let empty: [string] = []
```

**Working with lists.**

```swift
if tasks.isEmpty { return }
let next = tasks.first ?? defaultTask      // first and last are optionals
tasks.sort(by: fn(a, b) => a.priority < b.priority)
let names = users.map(fn(u) => u.name).sorted().join(", ")
let total = prices.sum()
let adults = people.filter(fn(p) => p.age >= 18)
let firstAdmin = users.find(fn(u) => u.admin)        // User?
let words = lines.flatMap(fn(l) => l.split(" "))
let letters = words.reduce(0, fn(n, w) => n + w.len)
```

| Member | Result |
|---|---|
| `.len`, `.isEmpty`, `.first`, `.last` | Properties; `first` and `last` are `nil` for an empty list |
| `.indices` | The positions `0..xs.len` as a `Range`: `for i in xs.indices` |
| `.enumerated()` | The list of `(position, element)` pairs: `for (i, x) in xs.enumerated()` |
| `.push(x)`, `.pop()`, `.insert(x, at: i)`, `.remove(at: i)`, `.removeWhere(f)`, `.clear()` | Change the list in place; `remove` and `pop` give the element removed |
| `.sort()`, `.sort(by: f)` | Sort in place. `sort()` needs elements that `<` orders: numbers, strings, enums whose cases carry no values, and structs and enums that define `operator <`. `by:` takes whether `a` goes before `b`. Sorting is stable: equal elements keep their order |
| `.freeze()`, `.isFrozen` | Makes the list unchangeable and returns it, and whether it is; see [Freezing](#lists) below |
| `.sorted()`, `.sorted(by: f)`, `.reversed()`, `.slice(from, to)`, `.copy()`, `.cast<T>()` | New lists; the original is unchanged. `slice` takes the elements from `from` up to `to`, as `xs[from..to]` does (see [Slicing](#ranges)); `cast` converts each element to `T` (see below) |
| `.contains(x)`, `.indexOf(x)` | Whether `x` is in the list, and the index of the first match as an `int?`; elements need `==` |
| `.find(f)`, `.any(f)`, `.all(f)` | The first element `f` accepts, as an optional; whether any or every element passes |
| `.filter(f)`, `.map(f)`, `.flatMap(f)` | New lists: the elements `f` accepts; what `f` returns for each; the lists `f` returns, joined |
| `.reduce(initial, f)` | Combines the elements, starting from `initial`: `xs.reduce(0, fn(sum, x) => sum + x)` |
| `.min()`, `.max()`, `.sum()` | The smallest and largest element as optionals; the total of an `[int]` or `[float]`, which stops the program if an int total overflows |
| `.join(separator)` | The elements as text, as `str` shows them, with the separator between; it may be left out |

- `zip(xs, ys)` is the list of `(x, y)` pairs of two lists, as long as the shorter: `for (name, age) in zip(names, ages)`. A function of your own named `zip` takes precedence. In a `for` loop, `enumerated()` and `zip` build no list of pairs.
- An index out of range stops the program, for `insert`, `remove` and `slice` as for `xs[i]`.
- `sort()`, `sorted()`, `min()` and `max()` put a float NaN after every number, so the result doesn't depend on where the NaN starts.
- Changing the list from inside the function passed to `sort(by:)` or `removeWhere`, even setting one element, stops the program; the function sees the list as it was before the call. `filter`, `map`, `find` and the others visit the elements there were at the start, as a `for` loop does.

**Freezing.** `freeze()` makes a list unchangeable from then on, through every name for it, and returns the list itself; `isFrozen` tells whether it is. It takes the same time for any length, since it marks the list rather than copying or visiting it. Maps and sets have both too.

```swift
let items = loadItems().freeze()     // [Item], and frozen
items.push(extra)                    // stops the program: can't change a frozen list
var mine = items.copy()              // a changeable copy
println(items.isFrozen, mine.isFrozen)   // true false
```

- A frozen list fails at the line that changes it, as a constant list does: `push`, `pop`, `insert`, `remove`, `removeWhere`, `clear`, `sort` and setting an element. Reading, `==`, `copy()`, `sorted()` and the other methods that make new lists work as before.
- Freezing is for good: nothing unfreezes a list. `copy()` gives one that can change. The elements themselves aren't frozen: a frozen `[[int]]` still lets its inner lists change unless they are frozen too.
- Constant lists, maps and sets are frozen, so `primes.isFrozen` is `true`.
- A list can be frozen inside a loop over it, and stays frozen when the loop ends; freezing it from the function passed to `sort(by:)` or `removeWhere` stops the program, as changing it does.
- A copy sent to another isolate, or brought back by `reload.restore`, is a new list and isn't frozen.
- `freeze(x)` does the same for a value of any type, for generic code that doesn't know whether its `T` is a collection, as JavaScript's `Object.freeze` takes any value. It freezes a list, map or set, or the one an optional holds, and gives `x` back with its own type. Any other value, such as an `int`, a struct, an enum, an extension type or `nil`, is left alone, and so are the collections inside it:

  ```swift
  struct Cell<T: Equatable> {
      private(set) value: T

      fn set(next: T) {
          if os.isDebug { freeze(next) }   // catches changes made behind the cell's back
          value = next
      }
  }
  ```

  The compiler knows each `T`, so there is no test when the program runs, and `freeze(5)` costs nothing. A function, local or member of your own named `freeze`, or an imported one, takes precedence.

**Converting lists.** A list can be used where a list of another element type is expected when every element converts on its own: a `[Circle]` as a `[Shape]` when `Circle` implements `Shape`, or an `[int]` as an `[int?]`. The list is copied with each element converted, so the copy and the original change separately; otherwise a `Square` pushed onto the `[Shape]` would land in the `[Circle]`. `cast<T>()` makes the same copy where no type is written:

```swift
fn total(shapes: [Shape]) -> float { ... }

let circles = [Circle(radius: 1), Circle(radius: 2)]
println(total(circles))              // a [Shape] copy of circles
var shapes = circles.cast<Shape>()   // [Shape]
shapes.push(Square(side: 2))         // circles still has 2 elements
let maybe: [int?] = counts           // counts is an [int]
```

- Nested lists convert the same way, as `[[Circle]]` to `[[Shape]]`, and so do the values of maps: a `[string: Circle]` is copied as a `[string: Shape]`. Keys must have the same type.
- `cast<T>()` only goes where the elements convert on their own. A `[Shape]` can't become a `[Circle]`, since it may hold other shapes: test each element with `as?` (see [Type tests](#interfaces)).

**Collection `if`, `for` and spread.** Inside a list or map literal, `if` and `for` produce elements and `...` adds every element of another collection, as in Dart:

```swift
let items = [
    header,
    if loggedIn profile else loginButton,
    for u in users u.name,
    for x in nums if x > 0 x * 2,
    ...extras,
    ...?maybeMore,                 // nothing when maybeMore is nil
]
let scores = ["ann": 3, if bonus "bob": 5, ...others]
```

- The element follows the condition or loop directly, without braces. `if` and `for` nest, and `else if` chains work.
- A `(`, `[`, `-`, `.`, `?.` or `!` after a space starts the element: in `[if wide [1, 2]]` the list is the element, in `[if neg -1]` the element is `-1`, and in `[if ok .red else .green]` it is a case. Without the space, `xs[0]`, `f(x)` and `a.b` stay part of the condition.
- `if let n = maybe n` works too.
- Spreading a map into a map sets its entries in order, so a later key replaces an earlier one.

**Null-aware elements.** `?x` adds an optional `x` only when it isn't nil, as in Dart. In a map, `?` before the key skips the entry when the key is nil, and before the value when the value is nil:

```swift
let tags = [primary, ?secondary, ?user?.nickname]   // [string]: nil values are left out
let query = ["q": text, ?langKey: lang, "page": ?page]
let ids = [for u in users ?u.id]
```

- The element type is the type inside the optional, so `[a, ?b]` with `b: int?` is an `[int]`. In an `[int?]`, `?b` still leaves out nil.
- `?x` on a value that can't be nil is an error: drop the `?`.
- When the key of `?k: v` is nil, `v` isn't evaluated.

## Maps

```swift
var ages = ["ann": 31, "bob": 25]
ages["cat"] = 40               // add or replace
let a = ages["ann"]            // int?, nil when the key is missing
let z = ages["zoe"] ?? 0
if let b = ages["bob"] { println(b) }
ages.remove("bob")             // returns the removed value, an int?
ages.clear()                   // removes every entry
let backup = ages.copy()       // a separate map with the same entries
println(ages.len, ages.contains("cat"), ages.keys, ages.values)

for name, age in ages { println(name, age) }
for name in ages { println(name) }

let empty: [string: int] = [:]
```

- Loops visit entries in the order their keys were first added. A loop sees the entries that existed when it started; entries removed during the loop are skipped.
- Keys can be `int`, `string`, `bool`, `Bytes`, an enum whose cases carry no values, a record of key types, or a struct or enum that lists `Hashable` (see [Equality and hashing](#equality-and-hashing)). Values can be any type except an optional, since a missing key already reads as `nil`.
- Maps are shared references, like lists and structs.
- `m[k] += 1` is an error, since the key may be missing. Write `m[k] = (m[k] ?? 0) + 1`, or `m.update(k) { it + 1 }` when the key is known to be there.
- `?k: v` and `k: ?v` leave the entry out when the key or the value is nil (see [Null-aware elements](#lists)).

**Helpers.** These read or change entries without spelling out the missing-key case:

```swift
var groups: [string: [string]] = [:]
for w in words {
    groups.getOrPut(w.substring(0, 1)) { [] }.push(w)
}

var stock = ["apple": 3, "pear": 0]
stock.update("apple") { it - 1 }          // 2, the new value
stock.update("plum") { it - 1 }           // nil: plum is missing, nothing changes

let inStock = stock.filter { name, n in n > 0 }    // ["apple": 2]
let labels = stock.mapValues { "{it} left" }      // [string: string]
for e in stock.entries { println(e.key, e.value) }
```

| Member | What it does |
|---|---|
| `.isEmpty` | Whether the map has no entries |
| `.getOrPut(key) { value }` | The value of `key`; when it is missing, runs the block, stores its result under `key` and returns it |
| `.update(key) { old in new }` | Replaces the value of `key` with what the block returns and gives the new value, an optional. A missing key is left missing, the block doesn't run, and the result is `nil`; so is a key the block removes |
| `.filter { k, v in ... }` | A new map of the entries the function accepts |
| `.mapValues { v in ... }` | A new map with the same keys, in the same order, and what the function returns as values. The function can't return an optional |
| `.entries` | The entries as a list of `({K key, V value})` records, in order |
| `.freeze()`, `.isFrozen` | Makes the map unchangeable and returns it, and whether it is; see [Freezing](#lists) |

- `getOrPut`, `update`, `remove` and `clear` change the map, so they can't be used on a constant map, and fail on a frozen one, as setting a key does. `filter`, `mapValues` and `entries` leave it as it is.
- `filter` and `mapValues` visit the entries there were at the start, as a `for` loop does.
- `update` never adds a key. To count with it, add the key when the result is `nil`: `if m.update(k, fn(n) => n + 1) == nil { m[k] = 1 }`. In an `if` condition the function goes in the parentheses, since a `{` there starts the body.

## Sets

A `Set<T>` holds values without repeats, as in Swift. A list literal makes a set wherever a set is expected:

```swift
let primes: Set<int> = [2, 3, 5, 7]
var seen = Set<string>()             // empty
let ids = Set([3, 1, 3])             // from a list: [3, 1]
if seen.insert("ann") { println("first visit") }   // false when it was already there
seen.remove("ann")                   // false when it wasn't there
println(primes.len, primes.isEmpty, primes.contains(4))

let both = primes.intersection([3, 4, 5])          // [3, 5]
let merged = primes.union(ids)                     // [2, 3, 5, 7, 1]
let rest = primes.subtracting([2])                 // [3, 5, 7]
println(ids.isSubset(of: primes), primes == [7, 5, 3, 2])  // false true

for p in primes { println(p) }
let list = primes.toList()
```

| Member | Result |
|---|---|
| `.len`, `.isEmpty` | Properties |
| `.contains(x)` | Whether `x` is in the set |
| `.insert(x)`, `.remove(x)` | Change the set in place; they give whether it changed |
| `.clear()` | Removes every item |
| `.union(other)`, `.intersection(other)`, `.subtracting(other)` | New sets; `other` is a set or a list of the same items |
| `.isSubset(of: other)` | Whether every item is in `other`, a set or a list |
| `.toList()`, `.copy()` | A new list or set with the same items |
| `.freeze()`, `.isFrozen` | Makes the set unchangeable and returns it, and whether it is; see [Freezing](#lists) |

- Sets keep the order items were first added, for loops, `toList()` and printing, which shows a set like a list: `[2, 3, 5, 7]`. Removing an item and inserting it again moves it to the end. A loop sees the items that were there when it started.
- Items can be any map key type: `int`, `string`, `bool`, an enum whose cases carry no values, a record of key types, or a struct or enum that lists `Hashable` (see [Equality and hashing](#equality-and-hashing)).
- Two sets are `==` when they hold the same items, whatever their order. `union`, `intersection` and `subtracting` keep the order of the set they are called on, with `union` adding the new items after.
- Sets are shared references, like lists and maps. A constant or frozen set can't change; `copy()` gives one that can.
- A set is Codable when its items are, and is written as a JSON list.
- A struct, enum or interface called `Set` hides the built-in one in its module, with a warning; see [Built-in names](#built-in-names).

## Ranges

`a..b` counts from `a` up to, not including, `b`, and `a..=b` includes `b`. Besides driving `for` loops, a range is a value of type `Range`, as in Kotlin:

```swift
let hours = 0..24                          // hours: Range
println(hours.len, hours.start, hours.end) // 24 0 24
if hours.contains(now) { open() }

for i in (0..10).step(2) {}                // 0 2 4 6 8
for i in (1..=5).reversed() {}             // 5 4 3 2 1
for i in (0..=10).reversed().step(3) {}    // 10 7 4 1
let evens = (0..10).step(2).toList()       // [0, 2, 4, 6, 8]
```

- Ranges hold ints. A range whose end comes before its start is empty: `5..2` gives nothing.
- `step(n)` keeps the first value and takes every `n`th one; `n` must be more than 0. Steps chain: `(0..10).step(2).step(3)` takes every third of 0, 2, 4, 6, 8, giving `[0, 6]`. `reversed()` gives the same values backwards.
- `len`, `isEmpty`, `start`, `end`, `contains(x)` and `toList()` read a range. `start` and `end` are the bounds as written. Two ranges are `==` when they give the same values, so `0..3 == 0..=2`.
- `..` binds looser than arithmetic and tighter than comparisons: `0..n + 1` is `0..(n + 1)`. Ranges can be constants, fields and parameters, and can be sent to other isolates.

**Slicing.** A range inside `[ ]` copies part of a list, or the characters of a string, as in Swift. Either end may be left out inside `[ ]`, meaning the start or the end:

```swift
let xs = [10, 20, 30, 40, 50]
xs[1..3]                // [20, 30]
xs[1..=3]               // [20, 30, 40]
xs[2..]                 // [30, 40, 50]
xs[..2]                 // [10, 20]
xs[(0..5).step(2)]      // [10, 30, 50]
"héllo"[1..3]           // "él"
```

- A slice is a new list or string; changing it doesn't change the original, and it can't be assigned to.
- A range that reaches outside the list or string stops the program, as an index does.
- A string can't be indexed by an `int`. `s[i..=i]` gives the character at `i` as a string.

## Bytes

`Bytes` holds binary data, such as file contents or network packets, one byte per element, like Swift's `Data` or Dart's `Uint8List`. Each byte reads as an `int` from 0 to 255:

```swift
var header = Bytes()                       // empty
let zeros = Bytes(count: 16)               // 16 zero bytes
let magic = Bytes([0x89, 0x50, 0x4e, 0x47])
let text = "Hello".toBytes()               // the UTF-8 bytes of a string
let key = Bytes.fromHex("48690aff")        // Bytes?, nil unless pairs of hex digits

header.push(0x01)
header.append(magic)
header[0] = 0x02
println(header.len, header[1], header[1..3])
for byte in text { total += byte }

println(text.toHex())                      // 48656c6c6f
println(text.decodeUtf8() ?? "binary")     // Hello
println(text)                              // Bytes(5 bytes: 48 65 6c 6c 6f)
```

| Member | Result |
|---|---|
| `.len`, `.isEmpty` | Properties |
| `b[i]`, `b[i] = x` | Read or change one byte |
| `b[a..b]` and the other [slices](#ranges) | New `Bytes` with a copy of those bytes |
| `.push(x)`, `.append(other)` | Add a byte, or every byte of other `Bytes`, to the end |
| `.copy()`, `.toList()` | A separate `Bytes` with the same bytes; the bytes as an `[int]` |
| `.toHex()` | Two lowercase hex digits a byte |
| `.decodeUtf8()` | The bytes as a `string?`, `nil` when they aren't valid UTF-8 |

- `Bytes` are shared references, like lists: `let` stops the name being reassigned, not the bytes being changed.
- Storing a value outside 0 to 255, with `push`, `b[i] = x` or `Bytes([...])`, stops the program, as does an index out of range.
- Two `Bytes` are `==` when they hold the same bytes, and they can be map keys; don't change `Bytes` while they are a key. Printing shows the first 32 bytes in hex.
- `Bytes` can be sent to other isolates, which get a copy, and are Codable: JSON holds them as a base64 string.
- `vex:fs` reads and writes them with `fs.readBytes(path)`, `fs.writeBytes(path, data)` and `fs.appendBytes(path, data)`.
- A struct, enum or interface called `Bytes` hides the built-in one in its module, with a warning; see [Built-in names](#built-in-names).

## Iterables and generators

Any type can be looped over with `for in` by implementing `Iterable<T>`, as in Swift, Kotlin and Dart. Its `iterator()` returns an `Iterator<T>`, whose `next()` gives each value and then `nil`:

```swift
struct Countdown: Iterable<int> {
    from: int

    fn iterator() -> Iterator<int> => CountdownIterator(n: from)
}

struct CountdownIterator: Iterator<int> {
    n: int

    fn next() -> int? {
        if n == 0 { return nil }
        n -= 1
        return n + 1
    }
}

for x in Countdown(from: 3) {}      // 3 2 1
```

`Iterator<T>` also has `close()`, which does nothing unless an iterator writes its own. A `for` loop calls it when it leaves the iterator early, by `break`, `return` or an error, and after it ends, so an iterator that holds something, such as a file, can let go of it, as `IDisposable` does in C#. An iterator that wraps another, like the ones `map`, `filter`, `take`, `skip` and `enumerated` give, must pass `close()` on to it; the standard ones do, so leaving a loop over `nat().map(f)` ends `nat`'s generator and runs its deferred blocks. An iterator the program keeps and reads with `next()` itself is never closed.

**Generators.** A function that returns `Iterable<T>` and uses `yield` is a generator, as in Python and C#. Its body runs lazily, a step for each value read, and pauses at each `yield`:

```swift
fn evens(limit: int) -> Iterable<int> {
    var n = 0
    while n < limit {
        yield n
        n += 2
    }
}

for x in evens(limit: 10) {}        // 0 2 4 6 8
```

- Calling a generator gives its Iterable at once; nothing runs until it is read. Each loop over it, or each `iterator()`, runs the body again from the start, so a generator can be looped many times.
- A generator ends by finishing its body or with a bare `return`. It can't `throw` yet. Generators can be methods and generic, and can loop forever: the reader decides how many values to take.
- A generator that a `for` loop leaves before its end, by `break`, `return` or an error, ends at the `yield` it is paused at, running its deferred blocks, as C# and Python do. An iterator kept and dropped part way is freed without running them.
- Closures and local functions can't be generators yet.
- `yield` can't name a function, since `yield(x)` would read as a yield.

**Helpers.** Every Iterable has lazy `map`, `filter`, `take`, `skip` and `enumerated`, which give new Iterables and do no work until read, so they work on endless generators. `toList()` collects the values:

```swift
fn naturals() -> Iterable<int> {
    var n = 0
    while true {
        yield n
        n += 1
    }
}

let firstSquares = naturals()
    .filter { it % 2 == 0 }
    .map { it * it }
    .take(3)
    .toList()                       // [0, 4, 16]

for (i, x) in evens(limit: 6).enumerated() {}    // (0, 0) (1, 2) (2, 4)
```

- `for i, x in items` gives the position as well, as for lists.
- A list is used as an `Iterable<T>` where one is expected: `total([1, 2, 3])` for `fn total(xs: Iterable<int>)`, a result, a field or a declared variable. It reads the list itself, not a copy, so items pushed later are seen. The list's own `map` and `filter` stay eager and give lists; through the Iterable they are lazy. For `fn first<T: Iterable<U>, U>(xs: T)`, a list argument makes `T` the `Iterable<U>` and `U` its element type; a written `first<[int], int>(...)` is an error, so write `Iterable<int>` for `T`. A list of optionals isn't an Iterable. Maps and ranges aren't `Iterable` values.
- A type argument that appears only in another's constraint is worked out from the argument: `first(words)` for a `Words: Iterable<string>` makes `U` a `string`.
- An extension of `Iterable` adds methods to every Iterable, user types and generators included; its members use the interface's own `T`:

  ```swift
  extension Iterable {
      fn count() -> int {
          var n = 0
          for _ in self { n += 1 }
          return n
      }
  }

  println(evens(limit: 10).count())   // 5
  ```

## Structs

```swift
struct User {
    name: string
    age: int = 18

    fn greet() {
        println("Hi, I'm {name}")
    }

    fn isAdult() -> bool => age >= 18

    static fn guest() -> User {
        return User(name: "Guest")
    }
}

let u = User(name: "Ann", age: 30)
u.greet()
println(u.isAdult())          // true
println(User.guest())         // User(name: "Guest", age: 18)
```

Fields and methods are reachable inside methods without `self.`; `self` is available when needed. They come before the [built-in functions](#built-in-names), as in Swift and Kotlin: in a struct with a method `print(s: string)`, a bare `print("hi")` calls the method.

A struct value is shared, not copied: `let b = a` makes `b` another name for the same struct, so changing `b.age` changes `a.age` too.

**Fields that don't change.** A `let` field is set when the struct is created and never changes afterwards. A field with a default can leave out its type, which comes from the default.

```swift
struct User {
    let id: int                  // set at creation, never changed
    name: string                 // can change
    age = 18                     // an int, from its default
    tags = ["new"]               // a [string]
}

let u = User(id: 1, name: "Ann")
u.name = "Ann Lee"               // ok
u.id = 2                         // error: id is a let field
u.tags.push("admin")             // ok: the list itself can still change
```

- `let` stops the field from being assigned, not the value inside it from changing: a `let` list can still be pushed to.
- A default that is `nil` or an empty `[]` or `[:]` needs a type: `parent: Node? = nil`.
- Fields of generic structs always need a type.
- A small struct whose fields are all `let` and hold only `int`, `float`, `bool`, `string`, an enum whose cases carry no values, optionals of those, or other such structs (at most 64 bytes in all, where a `string` takes 16 bytes, an optional 8 more except an optional enum, and the other types 8), that lists no interfaces besides `Equatable`, `Hashable` and `Codable` and has no `init` or `lazy let` field, and that no code compares with `===` or `!==`, is stored inline and passed by value instead of being allocated: `struct Size: Equatable { let width: float; let height: float }` costs no more than two floats, in a list, a field or a return value. Nothing can change such a struct or tell two copies apart, so this is invisible apart from the speed; it is how small geometry types such as sizes, points and rectangles, and styles such as `struct Font: Hashable { let size: float; let weight: FontWeight }`, avoid the collector. An enum field holds the case's single static object; an enum with a case that carries values keeps the struct on the heap. A string field shares its text with every copy, as strings always do.
- A `Hashable` one, such as `struct Font: Hashable { let size: float = 16 }`, still hashes and compares by its fields. Sets and maps keep it inline in their entries; turning it into an `AnyHashable` allocates a box holding a copy, as for an `int`.
- A `Codable` one, such as `struct Point: Equatable, Codable { let x: float; let y: float }`, encodes and decodes as any Codable struct does, its own `encode` and `decode` included, and stays inline: `json.decode<[Point]>(text)` fills the list with the values themselves.
- `@valueStruct` before a struct makes sure it stays inline: the struct compiles exactly as without it, and when it doesn't qualify the compiler stops with an error that lists every reason, such as the size against the 64-byte limit (with each field's size in the hint), a field that isn't `let`, a `lazy let`, an `init`, an interface it lists, a field type that can't be inline, a field holding a struct that isn't a value struct (mark that one too to see why), or `===` on it. Generic structs and extension types are never value structs. It takes no arguments, and `vex doc` and the editor show it in the struct's signature.

```swift
@valueStruct
pub struct Font: Hashable {
    let family: string
    let size: float
    let weight: FontWeight
}

@valueStruct
struct Style {
    let font: Font
    color: int                   // error: Style can't be a value struct: field 'color' isn't let
}
```

**Debug-only fields.** `@debugOnly` before a field keeps it only in debug builds, where [`os.isDebug`](#platform-conditionals) is `true`; a release build doesn't store it, so it costs nothing there. Frameworks use it to record where a value was made and report that in debug-build errors:

```swift
pub struct Cell<T: Equatable>: Identity {
    held: T
    frozen: bool = false
    @debugOnly internal origin: SourceLocation = #callerLocation

    fn set(value: T) {
        if os.isDebug && frozen {
            panic("cell created at {origin.file}:{origin.line} changed while frozen")
        }
        held = value
    }
}

let c = Cell(held: 0)            // in a debug build, c.origin is this line
```

- Code reads and writes the field only where it runs in debug builds alone: inside `if os.isDebug { ... }` or `if os.isDebug && more { ... }`, after `guard os.isDebug else { ... }` in the same block, on the right of `&&` in such a condition, as in `if os.isDebug && origin.line > 0` or `guard os.isDebug && ok(origin) else { ... }`, in a [`@debugOnly` test](#tests), and in the defaults of debug-only fields. Closures written there count too. Elsewhere it is an error, `'origin' is a debug-only field of Cell, so it can only be used where os.isDebug is true`, with the hint to wrap the use in `if os.isDebug { ... }`. The condition must start with `os.isDebug` and have no other clause: `if x && os.isDebug`, `os.isDebug || ...`, `let ok = os.isDebug && ...` outside an `if`, `if !os.isDebug { return }`, `if os.isDebug, let y = ...` and the `else` of `if !os.isDebug` don't count. The same programs compile in both builds, and a release build leaves out the branches that use the field.
- The field needs a type and a default. It is never a parameter of the initializer, where naming it is an error, `'origin' is a debug-only field of Cell, so it isn't a parameter of the initializer`, nor of `copy`, whose result keeps the original's value; it can't be `pub(init)` and can't have a `didSet` block. Each value made by the initializer starts with the default, worked out where the value is made: `= #callerLocation` gives the line that called the initializer, as for any field defaulting to it, also from another package.
- So that both builds mean the same, it is left out of everything else a struct's fields take part in: derived `==` and hashing, printing, JSON encoding and decoding (a decoded value gets the default, with `#callerLocation` giving the field's own line), `fields()` and `fieldNames()` of `Fields<T>`, struct patterns, and the shape and contents of [reload snapshots](#c-functions) (a restored value gets the default). It doesn't stand in for an interface's property. Values sent to an [isolate](#isolates) carry it in debug builds, so its type must be sendable when the struct is sent.
- A value struct stays a value struct: debug-only fields don't count toward the rules or the 64-byte limit, so the release layout is unchanged. In a debug build the field is stored inline with the others, so it must be `let` and hold what a value struct can (`int`, `float`, `bool`, `string`, a plain enum, a value struct, an optional of those) or a `SourceLocation`; otherwise it is an error such as `debug-only field 'hits' of value struct Point must be let, as its other fields are`.
- An extern struct's fields can't be debug-only, since C shares its layout. Nothing else the two builds share holds a struct's layout: library headers from `vex build --archive` and `--shared` declare only extern structs, and reload snapshots are made only in debug builds.
- `@debugOnly` goes only before tests and struct fields; before a method, a constant or a top-level declaration it is an error, `@debugOnly can't be used here`. A method that only debug builds need checks `os.isDebug` in its body. The editor and `vex doc` show the attribute in the field's signature.

**Fields only the struct changes.** `private(set)` lets a field be read wherever it is visible but only assigned inside the struct's own methods, as in Swift:

```swift
pub struct Counter {
    pub private(set) count = 0
    pub fn tap() { count += 1 }
}

c.tap()
println(c.count)                 // ok anywhere
c.count = 5                      // error: count can only be set inside Counter
```

Creating the struct or a copy of it can still give the field a value, wherever the field can be read: `private(set)` and `internal(set)` limit assignment only, not the constructor's parameters. Extensions of the struct in its own module count as inside it.

**Private fields the constructor sets.** In other modules a private field isn't a parameter of the constructor (see [Modules](#modules)). `pub(init)` makes it one everywhere, and changes nothing else: the field stays private, so other modules can give its first value but never read or set it. It is Kotlin's `class Cell<T>(private var held: T)`, written like `private(set)`:

```swift
pub struct Cell<T: Equatable> {
    pub(init) held: T

    pub get value -> T => held
    pub fn set(next: T) { if next != held { held = next } }
}

// In another module or package:
let c = Cell(0)                  // or Cell(held: 0)
c.set(1)
println(c.value)                 // 1
println(c.held)                  // error: field 'held' of ui.Cell<int> is private to ui
```

- It is an ordinary parameter, named after the field and in the field's place: it can be positional, have a default, take a trailing block and give a type argument.
- It goes before `let`, `private(set)` and `internal(set)`, and after `internal`: `internal pub(init) origin: SourceLocation` is read only in its package and given by anyone who creates the struct. A `pub` field is a parameter everywhere already, so `pub pub(init)` is an error, and so is `pub(init)` on a `let` field that `init` sets.
- `copy` follows the field's own visibility: in other modules it keeps the value and can't be given a new one.
- The field's type must be visible to those who create the struct, as for a `pub` field. `vex doc` lists the field as `pub(init) held: T`.

**`init`.** An `init` block runs each time the struct is created, after its fields are set, as in Kotlin. It can check them, adjust them, and set `let` fields that have no default.

```swift
struct Range {
    let low: int
    let high: int
    let size: int

    init {
        assert(low <= high, "low must not exceed high")
        size = high - low
    }
}

let r = Range(low: 2, high: 9)   // r.size is 7
```

- A `let` field without a default that `init` sets in one of its own top-level statements isn't a parameter of the constructor. Until `init` has set all of these, it can't read them, use `self`, call methods or `return`.
- `init` sets `let` fields of the struct being created only, not those of another instance.
- `init` takes no parameters, can't be called, and can't throw. For creation that can fail, write a `static fn` that throws.

**Copies.** Every struct has `copy`, which makes a new struct with some fields changed, as in Kotlin. The others are copied as they are, and `init` runs on the copy.

```swift
let ann = User(id: 1, name: "Ann", age: 30)
let older = ann.copy(age: 31)    // ann is unchanged
let next = r.copy(high: 20)      // size is worked out again: 18
```

The copy is shallow: a list field is shared by both. Inside the struct's methods, `copy(...)` works without `self.`, as other members do. A struct that declares its own `copy` method uses that instead. From another module, `copy` can only change `pub` fields.

**Getters and setters.** A getter is read like a field and a setter runs when the property is assigned, as in Dart:

```swift
struct Slider {
    _value: float = 0

    get value -> float => _value
    set value(v: float) {
        _value = math.clamp(v, 0.0, 1.0)
        redraw()
    }
    get percent -> int {
        return int(_value * 100.0)
    }
}

slider.value = 2.0           // runs the setter: stored as 1.0
slider.value += 0.1          // reads with the getter, then sets
println(slider.percent)      // no ()
```

- A getter has a result type and no parameters; a setter takes exactly one parameter, the new value, of the getter's type.
- A property with only a getter is read-only; one with only a setter can't be read.
- `pub` makes each one visible to other modules on its own. `get` and `set` are names only where they start a getter or setter, so fields and methods may still be called `get`.
- Interfaces can require getters and setters (see [Interfaces](#interfaces)); enums can have getters but not setters, since their values never change.

**Lazy fields.** `lazy let` declares a field worked out on its first read and kept, as Swift's `lazy var` and Kotlin's `by lazy`. Its value may use `self`, other fields, methods and other lazy fields:

```swift
struct Order {
    let items: [Item]
    let tax: float = 0.2
    lazy let total: float = items.map { it.price }.sum() * (1 + tax)
    lazy let summary: string = "{items.len} items, {total}"
}

let o = Order(items: cart)       // nothing worked out yet
println(o.total)                 // works it out
println(o.total)                 // reads the kept value
```

- It needs a type and a value, and is read like a field; nothing can assign it, and it isn't a parameter of the constructor or of `copy`. A value of `nil` is kept like any other.
- It is worked out once per struct: `copy(...)` makes a new struct, which works it out again from its own fields, so a copy with a different `tax` gets its own `total`. Use it for values that depend only on `let` fields, or on what the code reading it expects to see at the first read.
- Reading it while it is being worked out, as `lazy let x: int = x + 1` would, stops the program at the field.
- It isn't one of the struct's fields: printing, derived `==` and hashing, JSON, `fields()` and `fieldNames()` of `Fields<T>` leave it out, since it follows from the fields and computing it to list it would defeat the point. A framework carrying state over on rebuild carries the fields, and the lazy value is worked out again.
- A copy sent to another isolate and a value brought back by `reload.restore` start without the kept value and work it out on their first read, with the new build's code after a reload.
- A struct with a lazy field is always kept on the heap, even when it is small and all `let`, since the kept value is written into the object.
- It can meet an interface's getter, and can be `pub` or `internal`. Extensions, extension types, enums and extern structs have nowhere to keep it and can't declare one.

**didSet.** A block after a field runs after each assignment to it, with the previous value in `oldValue`, as in Swift:

```swift
struct Counter {
    count: int = 0 {
        didSet {
            if count != oldValue {
                redraw()
            }
        }
    }
}

counter.count += 1           // runs didSet
```

- It runs for every assignment, `x.count = ...` and `count = ...` in methods alike, but not when the struct is created: assignments in `init` to the struct's own fields don't run it.
- Assigning the field inside its own `didSet` doesn't run it again. Assigning the same field of another instance does, as does a closure made in `didSet` that runs later.
- Changing what a field refers to, such as pushing to a list field, isn't an assignment and doesn't run it.

**Printing.** A struct or enum shows as its name and fields, such as `User(name: "Ann", age: 30)`. A `toString()` method replaces that, as in Dart and Kotlin, wherever the value is shown: `println`, `str`, interpolation, and inside lists, maps, optionals and other structs. Strings inside these show in quotes, written with the escapes of a string literal: a list holding a tab and a NUL character prints as `["\t", "\u{0}"]`.

```swift
struct Money {
    cents: int

    fn toString() -> string => "${cents / 100}.{cents % 100}"
}

let m = Money(cents: 1250)
println(m)                   // $12.50
println("cost: {m}")         // cost: $12.50
println([m, m])              // [$12.50, $12.50]
```

- `toString` must be written `fn toString() -> string`: no parameters, not static, async or throwing. An extension of a struct or enum can add it too. `int`, `string` and the other built-in types always print in their own form, so an extension can't give them a `toString`.
- Showing `self` inside `toString` calls it again without end; show the fields instead.

**Operators.** A struct or enum defines an operator like a method, as in Dart: `self` is the left operand and the parameter the right one.

```swift
struct Vec {
    x: float
    y: float

    operator +(other: Vec) -> Vec => Vec(x: x + other.x, y: y + other.y)
    operator -() -> Vec => Vec(x: -x, y: -y)
    operator *(k: float) -> Vec => Vec(x: x * k, y: y * k)
    operator ==(other: Vec) -> bool => x == other.x && y == other.y
}

struct Version {
    major: int
    minor: int

    operator ==(other: Version) -> bool => major == other.major && minor == other.minor
    operator <(other: Version) -> bool =>
        major < other.major || (major == other.major && minor < other.minor)
}

struct Grid {
    cells: [int]
    width: int

    operator [](at: (int, int)) -> int => cells[at.$2 * width + at.$1]
    operator []=(at: (int, int), value: int) {
        cells[at.$2 * width + at.$1] = value
    }
}

let v = a + b * 2.0
v += a                        // v = v + a
println(v1 >= v2)             // from <
grid[(1, 0)] = 5
grid[(1, 0)] += 1             // reads with [], then sets with []=
```

- The operators are `+ - * / %`, unary `-` (no parameter), `==`, `<`, `[]` and `[]=`. The right operand of the arithmetic ones and the index can have any type.
- `!=` is the opposite of `==`, and `>`, `<=` and `>=` come from `<`, so they can't be defined themselves.
- `==` and `<` take the struct or enum itself and return `bool`. A struct with `==` is `Equatable`, so it works with `contains` and in records compared with `==`; one with `<` and `==` is also `Comparable`. To compare all fields without writing `==`, list `Equatable` instead.
- A compound assignment such as `+=` uses the operator, which must return the struct or enum. Operands run left to right, as for other operators.
- Operators can't be static, generic, async or throwing, and their parameters have no defaults. `pub` makes one visible to other modules, and extensions of structs and enums can add them. Enums can't define `[]=`, and interfaces and built-in types can't define operators yet.

## Equality and hashing

Structs are compared by reference until they ask for more. Listing `Equatable` gives a struct or enum an `==` that compares every field; `Hashable` adds a hash, so its values can be map keys.

```swift
struct Point: Hashable {
    x: int
    y: int
}

let a = Point(x: 1, y: 2)
let b = Point(x: 1, y: 2)
println(a == b)                    // true: same fields
println(a === b)                   // false: two separate structs
var names = [a: "home"]
println(names[b] ?? "?")           // home

enum Key: Hashable {
    id(n: int)
    name(s: string)
}

struct Email: Hashable {
    address: string
    operator ==(other: Email) -> bool => address.lower() == other.address.lower()
    fn hash() -> int => hash(address.lower())
}

println([1, 2] == [1, 2], ["a": [1]] == ["a": [1]])   // true true
let grid: [(int, int): string] = [(0, 0): "origin"]
```

- `Equatable` needs every field to have `==`, and `Hashable` needs every field to be hashable, or a `float`. A generic struct lists the constraint on its parameter: `struct Box<T: Equatable>: Equatable`.
- A struct that writes its own `operator ==` and lists `Hashable` must also write `fn hash() -> int`, so that equal values hash the same. `hash` takes no parameters.
- `hash(a, b, ...)` combines the hashes of its arguments into an `int`. Inside a type whose `hash` method takes parameters, `hash(x)` calls that method.
- Lists compare element by element, maps entry by entry and sets item by item whatever their order, optionals by their value or both `nil`, and records field by field. Each works when its elements have `==`.
- `==` on a list, map, set, `Bytes`, enum with values or struct with a derived `==` first checks whether both sides are the same object, and if so is `true` without visiting an element or field. This is guaranteed, not an optimization that may come and go: comparing an unchanged state with itself costs the same for a million elements as for one, so a framework can compare old and new state on every rebuild. It reaches inside too: two different lists holding the same inner lists compare those in constant time. It follows that a list holding a float NaN is `==` to itself, as in Swift, though `[float.nan] == [float.nan]` is `false`. A struct that writes its own `operator ==` decides for itself.
- `===` and `!==` tell whether two references are the same object: structs, lists, maps, sets, `Bytes`, interface values, C handles, enums whose cases carry values (a case of such an enum that carries none is one object, identical wherever it is used), and functions. They don't apply to ints, strings and other values.
- They work on optionals of these too, as in Swift: two `nil`s are identical and `nil` is never identical to an object, so `old === new` with `old: Element?` and `new: Element` tells whether `old` holds that same element, and `child === nil` whether there is none.
- Function values are identical when they are copies of one value: `let g = f` gives `f === g`. Two closures made separately are different, even from the same code, since each has its own captured variables; closures that capture nothing and tear-offs of the same function are one value wherever they are made.
- A field holding a function, or an optional one, compares by identity in a derived `==`, so `struct Button: Equatable { label: string; action: fn() }` works. A closure made anew each time makes the struct unequal to the old one, which errs on the side of "changed". Such a struct can't be `Hashable`.
- Records of key types are hashable, so they can be map keys without declaring anything.
- Optionals of hashable types are hashable: `[int?: string]` and a `Hashable` struct with a `width: float?` field work, and `nil` hashes apart from every value. `hash(x)` takes them too.

**Identity.** Listing `Identity` makes a struct's `==` and hash those of `===`: two values are equal when they are the same object, whatever their fields hold. It suits objects shared by reference, such as a piece of state, a store or a controller, so that a struct holding them can derive its own `==` and compare them cheaply:

```swift
struct State<T>: Identity {
    value: T
}

struct Counter: Equatable {
    title: string
    count: State<int>                    // compared with ===
}

let s = State(value: 0)
println(s == State(value: 0))           // false: another object
println(Counter(title: "a", count: s) == Counter(title: "a", count: s))   // true
var names = [s: "count"]                 // hashes by identity
```

- `T` needs no constraint, since the fields aren't compared. `Identity` gives `Equatable` and `Hashable`, so the struct works as a map key, in a `Set`, in `AnyHashable`, with `contains` and wherever `<T: Equatable>` or `<T: Hashable>` is asked for. `<T: Identity>` asks for it.
- An interface can extend `Identity`: `interface AnyState: Identity { ... }`. Every struct that implements it, or an interface extending it, compares by identity, and values of the interface itself can be compared with `==`, with each other or with a struct that implements it, and used as map keys.
- A struct that compares by identity can't write its own `operator ==` or `fn hash()`, which would contradict it. Enums, extension types and `@valueStruct` structs have no identity, so they can't list `Identity`; list `Equatable` instead.
- A copy is a new object: a value decoded from JSON, restored from a hot reload snapshot or sent to another isolate is not `==` to the original. A snapshot keeps the sharing inside it, so a map keyed by its states still finds them. `freeze(x)` leaves such a struct alone.
- An interface of your own named `Identity` hides the built-in one in its module, with a warning; see [Built-in names](#built-in-names).

## Field listings

`Fields<T>` lists a struct's fields of type `T`, in the order they are declared. As with `Equatable` and `Hashable`, the compiler writes it: a struct that lists `Fields<Disposable>` gets `fn fields() -> [Disposable]`. An interface that extends `Fields<T>` gives the listing to every struct that implements it, without opting in:

```swift
interface AnyState { fn adopt(from: AnyState) }
struct State<T>: AnyState { ... }

interface View: Fields<AnyState> {
    fn body() -> View
}

struct Counter: View {
    title: string
    count = State.of(0)
    fn body() -> View => Text("{title}: {count.value}")
}

let views: [View] = [Counter(title: "a")]
println(views[0].fields().len)               // 1: count, read through View

struct Session: Fields<Disposable> {
    log: File
    id: int
    cache: File
}
for d in session.fields() { d.dispose() }    // log, then cache
println(session.fieldNames())                // ["log", "cache"]
```

- A field is listed when its declared type is a `T`: `T` itself, a struct or enum that implements it, or an interface that extends it. Fields of other types are left out.
- A field that holds a `T` inside an optional, list, set or map, such as `State<int>?` or `[File]`, is an error, since leaving it out would go unnoticed and would shift the positions of the fields after it. Keep each in a field of its own, or write `fields()` yourself.
- A type's own `fn fields()` replaces the generated one, as a hand-written `hash()` does. Enums list no fields.
- `fieldNames()` gives the names of the fields `fields()` lists, at the same positions, so a tool can label each value: `count` for a `Counter`'s state. It is generated with `fields()`, in every build, and names private and internal fields too, as `fields()` lists them. A hand-written `fields()` gets an empty `fieldNames()`, since names written for it could pair with the wrong values; write `fn fieldNames() -> [string]` beside it to name them.
- A type has one `fields()`, so it can't get two `Fields<...>` with different element types; give both kinds of field one interface to implement.
- Structs are shared references, so the list holds the field values themselves. Two instances of the same struct list their fields at the same positions, which lets a framework pair the old and new values of each field, for example to make the new `State` share the old one's storage ([design](design/derived-fields.md)).

## Generics

Functions, structs, enums and methods can take type parameters in `< >`. The types are usually worked out from the arguments, or from the type the result is stored in; they can also be written at the call.

```swift
fn first<T>(xs: [T]) -> T? {
    if xs.len == 0 { return nil }
    return xs[0]
}

struct Box<T> {
    value: T
    fn get() -> T => value
    static fn of(x: T) -> Box<T> => Box(value: x)
}

let n = first([3, 1, 2])          // T is int
let b = Box(value: "hi")          // Box<string>
let c = Box.of(2)                 // static method: Box<int>, or Box<int>.of(2)
let s = Stack<string>()           // written out: nothing to infer from
let e: [int] = empty()            // T from the type it is stored in
let x = first<int>([])
```

A type parameter can require what the generic code needs from it: an [interface](#interfaces), or one of the built-in constraints below, with `&` between several:

| Constraint | Allows | Met by |
|---|---|---|
| `Equatable` | `==`, `!=`, `list.contains` | int, float, bool, string, enums whose cases carry no values, structs and enums that define `operator ==`, structs and enums that list `Equatable` or `Hashable`, and lists, maps, optionals and records of these |
| `Comparable` | `<`, `<=`, `>`, `>=`, and `==` | int, float, string, enums whose cases carry no values, structs that define `operator <` and `operator ==`, and enums that define `operator <` and have `==` |
| `Hashable` | map keys, and `==` | int, bool, string, enums whose cases carry no values, records of these, and structs and enums that list `Hashable` |
| `Identity` | `==` and map keys, by identity | structs that list `Identity` or implement an interface that extends it, and those interfaces |
| an interface, such as `Shape` | its methods | structs that implement it, and the interface itself |

```swift
fn largest<T: Comparable>(xs: [T]) -> T? { ... }
fn count<T: Hashable>(xs: [T]) -> [T: int] { ... }
struct Index<K: Hashable & Comparable, V> { ... }
```

**Types from the context.** The type the context expects (an annotation, a parameter, a return type, a field's default, a list or map element, the target of an assignment) gives the type arguments first, and the arguments then convert to them as they would against written ones: a value wraps in an optional, a struct becomes an interface, a list of structs a list of interfaces. When the arguments don't fit those types, or the expected type says nothing about them (an interface the generic type implements), the arguments decide:

```swift
let s: State<float?> = State(12.0)           // State<float?>, the same as State<float?>(12.0)
let xs: [int?] = listOf(1, 2)                // fn listOf<T>(a: T, b: T) -> [T]: T is int?
let b: Box<Shape> = Box(value: Circle())     // Box<Shape>
take(State(7))                               // fn take(s: State<int?>): State<int?>
let bad: State<float?> = State("x")          // error: expected State<float?>, found State<string>
```

**Default type arguments.** A type parameter of a struct, enum, function or method can name a default after `=`, as in TypeScript and Rust. It is taken when nothing else tells the type: written type arguments come first, then the expected type and the arguments, and only then the default, so a call never fails with "can't tell the type" for a defaulted parameter:

```swift
/// The route of a stack that never pushes one.
pub enum NoRoute: Hashable {}

pub struct NavigationStack<R: Hashable = NoRoute>: View {
    pub path: [R] = []
    pub destination: (fn(R) -> View)? = nil
    pub content: fn() -> View
}

let one = NavigationStack { Home() }                    // NavigationStack<NoRoute>
let routes = NavigationStack(path: ["a"]) { Home() }    // NavigationStack<string>, from the argument
let typed: NavigationStack<int> = NavigationStack { Home() }   // from the expected type
let held: NavigationStack = one                         // a type without arguments takes the defaults

struct Pair<A, B = A> { ... }                           // a default can name earlier parameters
let p = Pair<int>(a: 1)                                 // Pair<int, int>: written arguments, then defaults
fn make<T = int>() -> [T] => []                         // make() gives [int]
```

- Parameters with defaults come after those without, as in Swift's and Kotlin's default arguments: `struct A<T = int, U>` is an error.
- A default must meet the parameter's constraints, checked at the declaration: `<T: Hashable = [int]>` is an error there, not at a use.
- A default can name the parameters before it, `<A, B = [A]>`, but not itself or those after it.
- Written type arguments fill the parameters in order and the rest take their defaults, so `Pair<int>` and `Pair<int, string>` are both fine; more than all of them, or fewer than those without defaults, is an error (`E takes 1 to 2 type arguments, found 3`).
- In a type, a generic type whose parameters all have defaults can be written without `< >`: `let s: NavigationStack = ...`.
- A default of a `pub` declaration can't name a private type, as its constraints can't.
- Interfaces, type aliases and extensions can't give defaults.
- Vex has no built-in `Never` type, so a parameter that a use never needs, such as the route of a stack with one screen, defaults to an empty enum declared next to it, such as `pub enum NoRoute: Hashable {}`.

- Generic code is checked once, with `T` standing for any type that meets its constraints, so `a > b` on a plain `T` is an error that names the missing constraint.
- Each use with new types compiles to its own copy, specialised for those types. Generic code runs as fast as code written for one type.
- Type arguments touch the name, in types too: `Box<int>`, and in a call they touch the `(` as well: `first<int>(xs)`. In an expression, `<` and `>` with spaces are comparisons.

**Generic enums.** The type arguments come from the case's values or from the expected type; write them out only when neither says, as in `Option<int>.none`:

```swift
enum Result<T> {
    ok(value: T)
    err(message: string)
}

fn parse(s: string) -> Result<int> {
    if s == "" { return .err("empty") }     // T from the result type
    return .ok(int(s))
}

let r = Result.ok(5)                         // Result<int>
let e = Result<string>.err("bad")
```

**Generic methods.** A method can declare its own type parameters after its name, worked out at each call like a generic function's:

```swift
struct Box<T> {
    item: T
    fn map<U>(f: fn(T) -> U) -> Box<U> => Box(item: f(item))
}

let b = Box(item: 2).map(fn(x) => "#{x}")    // Box<string>
let c = Box(item: 2).map<float>(fn(x) => float(x))
```

**Generic functions as values.** A generic function can be stored or passed once its types are known: from the expected function type, or written out.

```swift
let f: fn([int]) -> int? = first             // T from the type
let g = first<string>
let heads = groups.map(first<string>)        // groups: [[string]]
```

- Not yet: generic methods in interfaces.

## Interfaces

An interface lists methods and properties. A struct or enum names the interfaces it implements after a `:`, and the compiler checks there that it has every member with the right types.

```swift
interface Shape {
    fn area() -> float
    fn name() -> string => "shape"             // a default
    fn summary() -> string => "{name()}: {area()}"
}

struct Circle: Shape, Resizable {
    radius: float
    fn area() -> float => 3.14 * radius * radius
    fn name() -> string => "circle"            // replaces the default
    fn resize(by: float) { radius = radius * by }
}

let shapes: [Shape] = [Circle(radius: 1), Rect(width: 2, height: 3)]
for s in shapes { println(s.summary()) }

fn largest<T: Shape>(items: [T]) -> T? { ... }
```

- A struct can be used wherever an interface it implements is expected: in a `[Shape]`, a `Shape` parameter or a `Shape?`. Without a written type, values must have the same type, so write `let shapes: [Shape] = [...]` for a mixed list.
- Methods with a body are defaults. A struct that leaves one out gets it, and a default calls the struct's own versions of the other methods.
- A method that doesn't throw can meet a requirement that does, as in Swift: `fn load() -> int` implements `fn load() throws -> int`. Callers through the interface still write `try`.
- Calls on an interface value go through a table of the struct's methods, which is as fast as Go's interfaces. In generic code like `largest<T: Shape>`, each type gets its own copy and calls go straight to its methods.
- Interface values print as the value inside them. They can't be compared with `==`, but `===` tells whether two hold the same object.

**Extending.** An interface can extend others after a `:`. It requires their members too, and its values can be used as any of them.

```swift
interface Drawable { fn draw() -> string }
interface Shape: Drawable {
    fn area() -> float
    fn describe() -> string => "{area()}: {draw()}"
}

struct Square: Shape { ... }                 // needs draw() and area()
let d: Drawable = Square(side: 2)            // a Shape is a Drawable
```

An interface can give a default for a member an interface it extends requires, as Swift protocol extensions and Kotlin interfaces do. A type that implements it gets that default unless it writes its own, and calls through either interface reach the same method:

```swift
interface View { fn body() -> View }
interface Leaf: View { fn body() -> View => self }

struct Text: Leaf { content: string }        // body() comes from Leaf
let v: View = Text(content: "hi")
v.body()                                     // Leaf's default
```

- The default's signature must match the requirement. Static, generic and `Self` requirements can't get one, as in their own interface.
- A default's body can use `Self` for the type of the value it is called on, as in a method an extension adds (see below), while its signature can't. Each implementing type gets its own copy, where `Self` is that type, and a call on an interface value runs the copy for the value's type. A type can still write its own, and such a default can't be `async`:

```swift
interface Pure: View, Equatable {
    fn unchanged(old: View) -> bool => if let o = old as? Self { o == self } else { false }
}
```

- The most specific default wins: one from `Leaf` replaces one from `View`. A type that gets defaults from two interfaces where neither extends the other must write its own.

An interface can also list `Equatable` or `Hashable` among those it extends. Each type that implements it gets `==`, and hashing for `Hashable`, as if it listed them itself, and a type parameter it constrains can be compared or used as a map key: `fn tally<K: Key>(keys: [K]) -> [K: int]` with `interface Key: Hashable { ... }`. Values of the interface itself still can't be compared with `==`; compare them through `Self` in an extension, as below. An interface that extends [`Identity`](#equality-and-hashing) is the exception: its values compare and hash by identity.

**Properties.** `get name -> T` requires a getter and `set name(value: T)` a setter. A struct can provide either with a getter or setter, or with a stored field of that type.

```swift
interface Sized {
    get size -> int
}

struct Text: Sized {
    value: string
    get size -> int => value.len             // a getter
}

struct Block: Sized {
    size: int                                // a field also counts
}

fn total(xs: [Sized]) -> int { ... x.size ... }
```

**Enums** implement interfaces the same way, usually with a `match` on `self`. Enums can have getters, but not setters, since their values never change.

```swift
enum Suit: Drawable {
    hearts
    spades
    fn draw() -> string => match self {
        hearts => "♥"
        spades => "♠"
    }
}

let items: [Drawable] = [Suit.hearts, Square(side: 2)]
```

**Generic interfaces** take type parameters like structs. A type parameter's constraint can name itself, as in `T: Ordered<T>`:

```swift
interface Store<T> {
    fn get(key: string) -> T?
    fn put(key: string, value: T)
    fn getOr(key: string, fallback: T) -> T => get(key) ?? fallback
}

interface Ordered<T> { fn compare(other: T) -> int }

struct Cache: Store<int> { ... }
struct MapStore<T>: Store<T> { ... }
struct Money: Ordered<Money> { ... }

fn largest<T: Ordered<T>>(xs: [T]) -> T? { ... }
```

**Static requirements and `Self`.** An interface can require a `static fn`, and `Self` in a requirement stands for the type that implements it, as in Swift. Generic code calls a static requirement through its type parameter:

```swift
interface Parse {
    static fn parse(text: string) -> Self?
}

interface Same {
    fn same(other: Self) -> bool
}

struct Point: Parse, Same {
    x: int
    y: int
    static fn parse(text: string) -> Point? { ... }
    fn same(other: Point) -> bool => x == other.x && y == other.y
}

fn read<T: Parse>(texts: [string]) -> [T] {
    var out: [T] = []
    for t in texts {
        if let v = T.parse(text: t) { out.push(v) }
    }
    return out
}

let points: [Point] = read(texts: ["1,2", "3,4"])
```

Requirements can also have their own type parameters: `fn apply<U>(f: fn(int) -> U) -> [U]`.

- An interface with a static requirement, a generic method, or a requirement that uses `Self` can only be a constraint, as in `<T: Parse>`. It can't be the type of a variable, parameter or list, since an interface value has no way to reach those members.
- Those requirements can't have defaults, and the interface's defaults can't call them, except a default whose body uses `Self`, which runs as each type's own method. Its other members work as usual.
- Methods of structs and enums can also write `Self` for their own type: `static fn zero() -> Self`.

**Extending interfaces.** `extension Shape { ... }` adds methods to every type that implements `Shape`, as in Swift. They work on interface values, in generic code and on the types themselves:

```swift
extension Shape {
    fn isBig() -> bool => area() > 100.0
}

let s: Shape = Circle(radius: 9)
println(s.isBig())                           // true
println(Circle(radius: 1).isBig())           // false
fn bigOnes<T: Shape>(xs: [T]) -> [T] => xs.filter { it.isBig() }
```

- Unlike a default, an added method can't be replaced: a type that implements the interface can't have a method of the same name.
- An extension can add methods, not getters, setters or static members.
- An added method's body can use `Self` for the type of the value it is called on, as in Swift. Each implementing type gets its own copy, where `Self` is that type, and a call on an interface value runs the copy for the value's type. `Self` can't appear in the method's signature, so it stays callable on interface values, and such a method can't be generic or `async`:

```swift
interface Pure: View, Equatable {}

extension Pure {
    fn same(other: View) -> bool => if let o = other as? Self { o == self } else { false }
}

let old: View = Text("a")
if let p = new as? Pure { p.same(old) }      // true when new is an equal Text
```

- An added method can have its own type parameters and constraints, like a generic function, worked out at each call on an interface value, a type that implements the interface, or a type parameter. Each set of type arguments gets its own copy. Used as a value, the expected function type gives the type arguments:

```swift
extension View {
    fn onChange<T: Equatable>(of: T, action: fn(T)) -> View {
        action(of)
        return self
    }
}

Text("x").padding(8).onChange(of: count) { println("now {it}") }
let f: fn(int, fn(int)) -> View = text.onChange
```

- A generic interface is extended without type arguments, `extension Iterable { ... }`, and its methods use the interface's own parameters. They may also have their own, as `map<U>` does. A type's own method of the same name is used before the added one.
- In other modules, an added method needs `pub` (or `pub extension`), and the file needs to import the extension's module.

**Type tests.** `is` asks whether an interface value holds a given struct, enum or interface, and `as?` gives it as that type, or `nil`:

```swift
fn render(view: View) -> string {
    if view is Text {
        return view.content                 // view is a Text here
    }
    if view is Image && view.width > 0 { ... }
    if let b = view as? Button { b.press() }
    let width = (view as? Image)?.width ?? 0
    return match view {
        Button(:label) => "button {label}"  // a struct pattern tests the type too
        t: Text => t.content                // binds the whole value as a Text
        _ => "other"
    }
}
```

- After `x is T`, `x` has type `T` in the `if` block, the rest of an `&&` chain, an `if` value's branch and a `while` body. This needs a name that can't change: a `let`, a parameter, a loop variable or a pattern name. A `var` keeps its type; bind it with `if let t = x as? T`.
- The value tested must be an interface, and the type must be able to hold it: a struct or enum that implements the interface, or another interface.
- An optional interface value is unwrapped, as in Swift: with `view: View?`, `view as? Text` is `nil` when `view` is, `view is Text` is false for `nil`, and after `if view is Text` it is a `Text`. The same goes for `AnyHashable?`.
- Interfaces are open, so a `match` on one needs a `_` arm, unless it is sealed.
- Vex has no `as` without `?`, as it has no force unwrap.
- A test is one comparison: each struct and enum value carries a pointer to its type's method tables.
- A generic struct or enum without type arguments tests for any of its instances: `view is ForEach` holds for a `ForEach<int, int>` and a `ForEach<string, User>`. Only `is` takes one, since `as?` needs a type to give and a typed pattern a type to bind, so `as? ForEach` is an error; write `as? ForEach<int, int>`. It doesn't narrow `view`.

**Dynamic types.** `x.runtimeType` gives the type of the value an interface value holds, as a `Type`, as in Dart. Types compare with `==`, hash, and can be map keys, so a view tree can tell whether two views are the same struct without printing them:

```swift
let a: View = Text("hi")
let b: View = Button("ok")
println(a.runtimeType == b.runtimeType)    // false
println(a.runtimeType, a.runtimeType.name) // Text Text
var counts: [Type: int] = [:]
counts[a.runtimeType] = (counts[a.runtimeType] ?? 0) + 1
let f: View = ForEach([1, 2], id: fn(x) => x)
println(f.runtimeType)                     // ForEach<int, int>
```

- Instances of a generic type are different types: `ForEach<int, int>` and `ForEach<string, int>` aren't equal.
- `.name` is the type as written, with its type arguments; printing a `Type` prints its name. A `toString` on the value doesn't change it.
- On a value whose type is known, such as an `int` or a `Text`, `runtimeType` is that type. A member of the type's own called `runtimeType` takes precedence.
- A type's identity is a hash of its fully qualified name with its type arguments, such as `ui.ForEach<main.Item, int>`, not an address, so it is the same in every build of the program and when a library is loaded again.
- `.declaredAt` is where a struct or enum of the program or its packages is declared, as a `SourceLocation?` pointing at its name, so a tool can open a view's source: `v.runtimeType.declaredAt` gives `main.vx:12:8` for `struct Counter` on line 12. An instance of a generic type gives the generic declaration. It is `nil` for built-in and standard library types, such as `int`, `[int]` and `SourceLocation`, and for every type in release builds, which hold no source paths. Each location is a read-only object made when compiling, as with `#callerLocation`, and only debug builds of programs that read `declaredAt` contain them.

**AnyHashable.** `AnyHashable` holds any hashable value with its type erased, as Swift's does: a non-generic tree can keep keys of any type `K: Hashable`. Values convert to it where it is expected, or with `AnyHashable(x)`, and `as?` gives them back:

```swift
fn keyOf<T, K: Hashable>(x: T, id: fn(T) -> K) -> AnyHashable => id(x)

var seen: [AnyHashable: string] = [1: "int", "one": "string"]
seen[Point(x: 1, y: 2)] = "point"
let k: AnyHashable = 1
println(k == 1, k == AnyHashable("1"))   // true false
if let n = k as? int { println(n + 1) }  // 2
println(k, k.runtimeType)                // 1 int
```

- Two AnyHashables are equal when they hold the same type and equal values: `AnyHashable(1)` isn't `AnyHashable("1")`. They hash as their values do.
- `==` with another value converts that value: `k == 1`.
- `is`, `as?` and typed patterns test the type held, which must be hashable: `k is int`, `case p: Point`.
- Printing shows the value held. An AnyHashable is a small heap box, so it can't be sent to an isolate.

**Sealed interfaces.** `sealed interface` closes an interface: only structs and enums of the same package or project can implement it, in any of its modules, so the compiler knows every type a value can be, as with Kotlin's and Dart's sealed types. A `match` on it needs no `_` once every type has an arm:

```swift
sealed interface Result {}
struct Ok: Result { value: int }
struct Failed: Result { message: string }
struct Loading: Result {}

fn show(r: Result) -> string => match r {
    Ok(:value) => "got {value}"
    f: Failed => f.message
    Loading() => "..."
}   // leaving out Loading is an error: match doesn't handle 'Loading'
```

- A type is covered by a typed pattern `f: Failed`, a struct pattern that only binds fields, such as `Loading()` or `Ok(:value)`, or `_`. Struct patterns that test values, such as `Ok(value: 0)`, and arms with `when` cover only some values, as for enums.
- A sealed interface can have members and defaults, and extend other interfaces. The types of an interface that extends it are among its own, and a typed pattern for that interface covers them all:

  ```swift
  sealed interface Shape { fn area() -> float }
  sealed interface Round: Shape { fn radius() -> float }
  struct Circle: Round { ... }
  struct Square: Shape { ... }

  match shape {
      r: Round => "round, radius {r.radius()}"
      Square(:side) => "square {side}"
  }
  ```

- Types declared in test code (`_test.vx` files and modules under `test/`) may implement a sealed interface of their package, as fakes, but matches don't count them: the package's own `match` stays complete without an arm for them, and the same `_` arm would be unreachable in every build. A value of such a type that reaches a match with no arm for it stops the test with `match has no arm for TestBox, a type declared in tests`. Types declared in a package's bench programs follow the same rule (see Tests).
- In other packages, a struct, enum or interface can't list a sealed interface, or one that extends it, after `:`. A match there must still name each type; one that is private to its module needs a `_` arm.
- A generic sealed interface works the same for types that name an instance, `struct Word: Token<string>`. When a generic struct or enum implements a sealed interface, a match on it needs `_`, since it can't list every instance.
- `sealed` is only a keyword before `interface`, so it can still name a variable.

## Extensions

`extension` adds methods, getters and static members to a type that already exists, as in Swift, including built-in types and types from other modules:

```swift
extension string {
    fn shout() -> string => upper() + "!"
    get isBlank -> bool => trim().len == 0
}

extension Point {
    fn distance(to: Point) -> float { ... }
    static fn origin() -> Point => Point(x: 0, y: 0)
    static const dimensions = 2
}

println("hi".shout())          // HI!
println(Point.origin())
```

Inside an extension, the value is `self`, and its members can be used without `self.`, as in a struct: `upper()` means `self.upper()`.

- Structs and enums, generic ones included, get methods, getters, setters, static methods and constants. An extension of a generic type names it without type arguments, and its members use the type's own parameters: `extension Box { fn get() -> T => value }`.
- `int`, `float`, `bool`, `string`, lists and maps get methods and getters. Lists and maps are extended for one element type, `extension [int]`, or for all, with type parameters and constraints:

  ```swift
  extension<T: Comparable> [T] {
      fn largest() -> T? { ... }
  }
  extension<K: Hashable, V> [K: V] {
      get size -> int => len
  }
  ```

- An extension for one type, such as `[int]`, is chosen before one for all lists. Generic code is checked once, so inside `fn f<T>(xs: [T])` a call `xs.m()` uses the extension for all lists, even when `T` is `int`.
- Extensions can't add fields, and can't change what a type already has: a member with the same name as an existing one is an error. A method an extension adds can meet an interface the struct already lists after `:`.
- An extension works in its own module. In other modules, its `pub` members work in files that import the extension's module; `pub extension` makes every member public.
- Interfaces are extended with methods only. A generic interface is named without type arguments, and its members use its own parameters, as for `extension Iterable` in [Iterables](#iterables-and-generators).
- Optionals, records and function types can't be extended yet.

### Extension types

`extension type` makes a new type from an existing one, as in Dart 3. It wraps exactly one value, named in parentheses, and costs nothing at run time: a `UserId` is compiled as a plain `int`, creating one and reading `.value` do no work, and its methods take the `int` itself.

```swift
extension type UserId(value: int) {
    fn isAdmin() -> bool => value < 100
}
extension type Email(value: string)      // the body is optional

let id = UserId(value: 42)
let n: int = id.value
fn load(id: UserId) { ... }
load(42)        // error: expected UserId, found int (wrap it: UserId(value: 42))
```

- It is a distinct type: an `int` isn't a `UserId` and a `UserId` isn't an `int`, in either direction. Wrap a value with `UserId(value: ...)` and unwrap it with `.value`.
- Only the members in its body and in extensions of it are available: `id.abs()` is an error, even though `int` has `abs`. Write `id.value.abs()`.
- The body holds methods, getters, operators, static methods and constants, used without `self.` as in a struct. It has no other fields, no `init` block and no setters: the value never changes. `id.copy(value: 7)` makes a new one.
- `: Equatable`, `Hashable`, `Comparable` and `Codable` give it `==`, hashing (so it can be a map key), `<` and JSON from the value it wraps, which must have them. A `Codable` one is written to JSON as the plain value: `"ann@example.com"`, not an object.
- It prints like a struct, `UserId(value: 42)`, unless it has a `fn toString() -> string`.
- It works in lists, maps, optionals and records, can be generic (`extension type Box<T>(value: T)`), matches patterns such as `UserId(value: 42)` and `UserId(:value)`, and can be a constant: `static const root = UserId(value: 0)`.
- `pub extension type` makes the type and its value usable from other modules; its methods need their own `pub`.
- It can't list other interfaces, so it is never an interface value, and `is`/`as?` tests on interface values never name one: having no wrapper, its values don't carry a type tag. Use a struct to implement an interface.

## Modules

A folder is a module: its `.vx` files share their names and use each other without imports. A project is a folder with a `package.toml`, and its top folder is the root module, which holds `main`.

```
store/
  package.toml
  main.vx            // fn main() and the rest of the root module
  totals.vx
  models/
    item.vx          // module "models"
    cart.vx
  format/
    receipt.vx       // module "format"
```

```toml
[package]
name = "store"
version = "0.1.0"
```

`package.toml` holds `[package]`, the project's [C code](#c-functions) in `[c]` and `[c.<target>]`, `[deploy]` for [`vex deploy`](#platform-conditionals), and `[dependencies]` for [packages](#packages). An app built with an app framework keeps the framework's settings in `[app]` and any `[app.<name>]` table:

```toml
[app]
title = "Store"

[app.ios]
bundle-id = "com.example.store"
capabilities = ["push"]
```

These tables belong to the framework. vex checks only their TOML syntax (keys, and values that are strings in quotes, numbers, `true` or `false`, lists or inline tables) and passes them on to the framework's commands, so the keys and what they mean are documented by the framework. The exceptions are the platform keys below, which vex reads from `[app]`.

**Sections packages own.** A package can own sections of the project files of the apps that use it, such as a UI framework's `[assets]`, by listing them in the `owns` key of its own `[package]`:

```toml
[package]                # in the framework's package.toml
name = "ui"
owns = ["assets"]
```

```toml
[assets]                 # in an app that depends on ui
images = ["images", "icons/app.png"]

[assets.fonts]
"Inter Bold" = { file = "fonts/inter.ttf", weight = 700 }
```

- A project may use a section, and any `[name.sub]` table under it, when a package it depends on, directly or through other packages, owns it, and so may the package itself, for its own use. vex checks only the TOML syntax, as for `[app]`; the package documents the keys.
- Anywhere else it stays an error, `unknown section [assets]`. When another package of the build owns the name, as for a package that writes `[assets]` without depending on `ui`, the hint says so: `[assets] is owned by package:ui; add it as a dependency`.
- A package can't own a section vex reads itself (`package`, `c`, `deploy`, `dependencies`, `dev-dependencies`, `platforms`, `app` or `native`), and a name with a dot is an error. Two packages of one build owning the same name is an error naming both.
- The package's tools read the tables with `vex build --print-app-info --json` (see below), which adds a `sections` object keyed by section name, each with the owning package and its values as JSON: `"sections":{"assets":{"package":"ui","values":{"images":["images","icons/app.png"]}},"assets.fonts":{...}}`. The language server shows no diagnostic for them.

**Versions and platforms.** An app's `version` can end in its build number, `version = "1.2.0+7"`, as in Flutter's `pubspec.yaml`: `1.2.0` is the version name people see and `7` the build number the stores compare (1 when left out; a whole number from 1 to 2100000000). Package versions are compared without it, as semantic versions ignore build metadata, so `1.2.0+7` meets `version = "1.2"`.

A package declares the oldest systems it supports in `[platforms]`, and an app gets the highest each of its packages asks for, directly or through other packages, unless its `[app]` table sets the key itself:

```toml
[platforms]              # in a package
ios = "17.0"             # the oldest iOS version
android-min = 24         # Android SDK levels
android-target = 34
android-compile = 35
```

```toml
[app]                    # in the app: overrides what its packages ask for
ios = "18.0"
android-min = 26
```

- Other keys in `[platforms]` are errors. When packages ask for different values, the highest wins and `vex check` prints a note naming each, such as `note: ios: using 18.0 from pay over 17.0 by maps`.
- `vex build --xcode` writes the version and the iOS version into Xcode's settings (see [Targets](#platform-conditionals)), and `vex build --print-app-info --json [project]` prints them for other tools, building nothing: `{"versionName":"1.2.0","buildNumber":7,"ios":"18.0","androidMin":26,"androidTarget":34,"androidCompile":35}`, leaving out keys nothing sets, with the [sections packages own](#modules) under `sections` and every package of the build under `packages`: its name, version, absolute folder, source (`path`, `git` or `sdk`), owned sections, `[native.*]` sections and the other sections its own project file writes. `--build-name 1.3.0` and `--build-number 12` replace the version name and build number in both, as for a CI build.

**Native code of packages.** A package that wraps a native SDK declares its Swift packages, Maven libraries, sources, manifest and `Info.plist` entries and launch registration in `[native.ios]` and `[native.android]`, with exact versions. vex checks them and hands them to the app framework; see [native dependencies](design/packages.md#native-dependencies-p319c).

```toml
[native.ios]
swift-packages = [{ url = "https://github.com/googlemaps/ios-maps-sdk", version = "10.4.0", products = ["GoogleMaps"] }]
sources = ["platform/ios"]
register = "VXGoogleMapsRegister"

[native.android]
dependencies = [{ coordinate = "com.google.android.gms:play-services-maps", version = "19.2.0" }]
sources = ["platform/android/kotlin"]
register = "org.vexlang.google_maps.Registrant"
```

**Toolchain version.** A package says which versions of vex it works with in the `vex` key of `[package]`, as Dart's `environment: sdk:` does:

```toml
[package]
name = "ui"
version = "0.3.0"
vex = ">=0.2.0"          # or ">=0.2.0 <0.4.0", or "0.2"
```

- A constraint is one or more terms separated by spaces, all of which must hold: `>=`, `>`, `<=` or `<` followed by a version, or a plain version, which works as a dependency's `version` does (the same major version, and not older), so `"0.2"` accepts `0.2.0` up to, not including, `1.0.0`. Anything else, such as `"^0.2.0"`, `"=>0.2"` or `">=0.2.0, <0.4.0"`, is an error at the value.
- `vex check`, `vex build` (with `--xcode` and `--print-app-info` too), `vex run` and `vex test` check the constraint of the project and of every package it uses, directly or not, against the running toolchain (the version `vex version` prints) before anything is type checked. One it doesn't meet stops the command, with an error at the constraint naming the package, the toolchain and the folder it is installed in:

```text
error: package:ui 0.3.0 needs vex >=0.2.0, but this is vex 0.1.0 (/opt/vex-0.1.0); install a matching toolchain
 --> ../ui/package.toml:3:7
```

- Under `vex build --xcode` the error adds a note naming the `VEX_ROOT` that `Generated.xcconfig` pins, since that is the vex Xcode runs; running `vex build --xcode` once with the newer toolchain writes the file again. The language server shows the error in `package.toml`.
- A dev build, `0.2.0-dev+<commit>`, counts as its release `0.2.0`. When only that makes a constraint pass, as for `>=0.2.0`, it prints a one-line note to stderr, `note: package:ui 0.3.0 needs vex >=0.2.0; vex 0.2.0-dev+d7be702 is a dev build, so it counts as 0.2.0`.
- Dev builds made by `build.sh` or the SDK build are numbered by their commit count, `0.2.0-dev.1431+<commit>`, so a package that needs an unreleased feature can name the first build that has it: `vex = ">=0.2.0-dev.1431"`. Numbered builds are ordered by their number, a release is newer than all of its dev builds, and a build without a number, such as one made by `go build`, meets no such constraint; a constraint that names a number gets no note.
- `vex new` writes `vex = ">=<version>"` with the toolchain's version when it is a release, and no `vex` key from a dev build.

Imports go at the top of a file and belong to that file:

```swift
import "vex:math"             // the standard library
import "models"               // a folder of this project, relative to this file
import "util" as u            // renamed with as

fn main() {
    let cart = Cart(owner: "Ana")
    println(max(3, 9), sqrt(2.0), u.twice(4))
}
```

An import makes the `pub` names of the module usable in the file without a prefix, as in Dart and Swift: `Cart`, `max`, `Kind.tool`, `Box<int>`, in types, calls, patterns, `is` tests and constraints alike. The same rule holds for every import: a folder of the project, a `package:` and a `vex:` module. The module's name, the last part of the path, also stays usable as a prefix, so `models.Cart` and `math.max` mean the same names:

- `import "util" as u` gives the names only through the prefix, as in Dart: `u.twice(4)`, and `twice` alone is unknown, with the hint `write u.twice` (the language server offers it as a quick fix).
- An import whose path ends in a part that can't be a name, such as `import ".."`, `import "../.."` or `import "my-lib"`, needs no `as` and gives its names only without a prefix: `lib/testing/check.vx` can write `import ".."` and use the package root's `Point` and `origin()`. Writing the last part as a prefix, as in `my-lib.parse()`, is an error, `'my-lib' can't be used as a name in code`; give it one with `as` to write the names that way.
- `show` keeps only the names listed and `hide` leaves the listed ones out, as for [exports](#package-layout-and-exports): `import "package:ui" show Text, Column`, `import "vex:math" as m hide pi`. The list narrows both ways of writing the names, so after `hide pi` neither `pi` nor `math.pi` works; each name in it must be a `pub` name of the module.
- A name means, in order: a local variable or parameter, a member of the enclosing type, a declaration of this module (in any of its files, or exported by it), then a name an import gives. So a declaration of your own hides an imported one of the same name. When both are types, such as a `struct Box` beside a package's `Box<T>` or a `struct Request` beside `vex:http`, the compiler warns at the declaration, `warning: struct Box hides Box from box in this module`, with the hint to rename it or write `box.Box`. An error that the imported type would have avoided, such as `'Box' is not generic` for `Box<int>` or a field or case only the imported one has, carries the hint `struct Box in this module hides Box from box; write box.Box for the imported one`, since a build that fails shows no warnings. A function or constant hides one without a word. The built-in names, such as `print`, `str`, `Set`, `Future`, `Channel`, `Stream`, `Bytes`, `run` and `all`, and those of the core module, such as `Iterable`, always mean the built-in over an imported name: write `ui.Set` for a package's own `Set`. A module's own declaration of a built-in type's name wins in that module, with a warning, and a local or a member may hide a built-in function; see [Built-in names](#built-in-names).
- Two imports giving different declarations of one name is an error where the name is used alone, never at the imports, so unused clashes are fine. The same declaration reached through two imports, such as one exported by a package and imported from it as well, isn't a clash.

```text
error: 'Text' is ambiguous: it comes from package:ui and package:widgets
 --> main.vx:5:13
  |
5 |     println(Text(text: "a").text)
  |             ^^^^ write ui.Text or widgets.Text, or hide Text in one of the imports
```

A name is only visible outside its module when it is marked `pub`:

```swift
// models/cart.vx
pub struct Cart {
    pub owner: string
    items: [Item] = []                   // only models can read it

    pub fn add(item: Item) { items.push(item) }
    pub static fn empty() -> Cart => Cart(owner: "nobody")
    fn audit() {}                       // private
}

pub enum Kind { tool, paper }          // cases are public with the enum
pub interface Shape { fn area() -> int }
fn helper() {}                          // private to models
```

- `pub` goes on functions, structs, enums, interfaces, fields and methods. Enum cases and interface methods are public whenever their enum or interface is, and so is a method a struct writes for one of its interfaces.
- A private field isn't a parameter of the constructor in other modules, unless it is marked [`pub(init)`](#structs): it always takes its default there, and giving it is an error, `field 'y' of lib.Point is private to lib`. So another module can only create a struct whose private fields all have defaults. Otherwise mark them `pub(init)`, or give the struct a `pub static fn` that creates it.
- A `pub` declaration can't name a private type of its own module, since other modules could reach it but never write the type: `pub fn make() -> Secret` with a private `struct Secret` is an error, and so are a `pub` field, method, enum case payload, interface method, `pub typedef` or constraint that names one. Mark the type `pub`, or drop `pub` from the declaration.
- `internal` in place of `pub`, as in Kotlin, makes a declaration, field, method, getter or setter visible to every module of the same package or project and to no other, so a package can share code between its modules without making it part of its API: `internal fn layout()`, `internal tag: int`. `export` never passes internal names on, and `vex doc` leaves them out. `internal` is a keyword only before a declaration or member on the same line, so it can still name a variable.
- In the same way, an internal field isn't a parameter of the constructor outside its package, as in Swift, where a memberwise initializer is no more visible than its fields. It takes its default there, so `pub struct ForEach { pub items: [int]; internal origin: SourceLocation = #callerLocation }` is created as `ui.ForEach(items: xs)` in an app, and `ui.ForEach(items: xs, origin: here)` is an error, `field 'origin' of ui.ForEach is internal to its package, so it isn't a parameter of the initializer here`. A struct with an internal field that has no default can't be created outside its package: `ui.Key can't be created outside its package because field 'id' is internal and has no default`. Inside the package, internal fields are parameters as usual.
- A parameter with a default can be `internal` too, so a library can take a value from its own code that apps can't pass: with `pub fn id(key: string, internal at: SourceLocation = #callerLocation) -> View`, an app calls `ui.id("row")` and `at` records the app's line, while `ui.id("row", at: here)` is an error, `parameter 'at' of ui.id is internal to its package, so it isn't an argument here`. Inside the package it is an ordinary parameter. This works for functions, methods, static and extension methods and generic functions; outside the package a trailing block skips the parameter, so `pub fn each(times: int, body: fn(), internal at: SourceLocation = #callerLocation)` is called as `ui.each(3) { ... }`. `internal` on a parameter without a default is an error, `internal parameter 'at' needs a default value, since calls from other packages always leave it out`, and so is `internal` on a parameter of an interface method or of an extern, export or local function. Outside its package, a function with an internal parameter can only be called, not used as a value (`let g = ui.id` is an error); wrap it in a closure instead. `vex doc` leaves internal parameters out of the package's signatures.
- `internal(set)` next to `pub` works like `private(set)`: `pub internal(set) count: int` is read wherever the struct is, and set only by code of its own package.
- An import that the file never uses is a warning; remove the line. Using one of its names alone, or the module only for the extension methods it adds, counts as using it.

**Deprecation.** `@deprecated("message")` on the line before a declaration marks it as on its way out, with a message that names what to use instead, as Dart's `@Deprecated` and Kotlin's `@Deprecated` do:

```swift
@deprecated("use render() instead")
pub fn draw() -> string => render()

pub struct Label {
    @deprecated("use text")
    pub value: string = ""
    pub text: string = ""
}

pub enum Color {
    @deprecated("use primary")
    blue
    primary
}
```

```text
warning: 'draw' is deprecated: use render() instead
 --> main.vx:4:13
```

- It goes on functions, structs, enums, interfaces, type aliases, extern types, constants, fields, methods, getters, setters, enum cases and interface requirements. On an extension it marks every member the extension adds. The message is optional: `@deprecated` alone warns without one.
- Each use from another module is a warning at the use, in `vex build`, `vex run`, `vex check` and the editor. Uses inside the declaring module don't warn, as in Dart, so a library can keep calling its own deprecated code. A type that implements a deprecated interface requirement doesn't warn; calls through the interface do.
- `vex doc` shows the message above the declaration's doc comment.
- The other attributes are [`@expectFatal`](#tests), which goes before a test, [`@debugOnly`](#tests), which goes before a test or a [struct field](#structs), `@nonExhaustive`, for enums that may gain cases (see [Enums and match](#enums-and-match)), [`@valueStruct`](#structs), which checks that a struct is stored inline, and [`@threadStack`](#c-functions), which goes before an extern function.
- `vex:` modules come with the compiler:
  - `vex:math`: `abs`, `min`, `max`, `clamp`, `pow` and `gcd` for integers and comparable values; `sqrt`, `cbrt`, `powf`, `exp`, `log`, `log2`, `log10`, `sin`, `cos`, `tan`, `asin`, `acos`, `atan`, `atan2`, `hypot`, `floor`, `ceil`, `round`, `trunc`, `absf` and `pi()` for floats
  - `vex:strings`: `repeat`, `join`, `padLeft`, `padRight`, which are also the methods `s.repeat(n)`, `parts.join(sep)`, `s.padStart(width, with: fill)` and `s.padEnd(width, with: fill)`; and `percentEncode(s, component: true, form: false)` and `percentDecode(s, form: false) throws` for RFC 3986 percent-encoding. Component mode, the default, escapes every byte but letters, digits and `-._~`, for a value in a path segment or query; `component: false` keeps the delimiters `:/?#[]@!$&'()*+,;=` too, for a whole URL. `%` is always escaped. `+` is not a space: decoding keeps it, unless `form: true`, which reads `+` as a space and, when encoding, writes a space as `+`, as HTML forms do. `percentDecode` throws for a `%` without two hex digits after it and for bytes that aren't UTF-8
  - `vex:time`: `nanos()` for measuring, `unix()` for the date, `sleep(ms)`, a future that completes after `ms` milliseconds, and `timeout(future, ms)` (see [Cancellation](#cancellation-and-timeouts)), and `testClock()` for [tests](#tests)
  - `vex:datetime`: `now()`, `DateTime` and `Duration`, calendar fields in UTC and local time, and ISO 8601 with `toIso()` and `parse` (see [Dates and times](#dates-and-times))
  - `vex:fs`: `read`, `write`, `append`, `exists`, `isDir`, `size`, `remove`, `makeDir`, `list`; files are text, or [`Bytes`](#bytes) with `readBytes`, `writeBytes` and `appendBytes`, and failures throw an `Error` naming the path and the reason
  - `vex:json`: `encode`, `decode`, `parse` and `write`, and the `Json` and `JsonError` enums (see [JSON](#json))
  - `vex:isolate`: `run` and `spawn`, which start work on other cores (see Isolates), and `cores()`
  - `vex:runtime`: the toolchain's version and the collector's counters, for tests and benchmarks. `runtime.version` is a string constant naming the toolchain that built the program, as `vex version` prints it: a release such as `1.2.0`, or `0.1.0-dev+d7be702` for a build from unreleased sources (`-dirty` when the checkout had changes, plain `0.1.0-dev` when the commit isn't known); being a constant, it works in other constants, as in `const banner = "built with vex {runtime.version}"`. `runtime.stats()` gives a `GcStats` with `allocations` and `allocatedBytes` (objects and bytes allocated), `collections` (minor and major) and `majorCollections`, counted from the start of the isolate, `liveBytes`, the objects still live after the last collection, and `heapBytes`, the memory the heap holds from the system, `idleCollections` (run by `collectIdle`) and `triggeredCollections` (started by an allocation once the heap reached its trigger), and the collector's pauses in nanoseconds: `lastPauseNs`, `maxPauseNs` and `p99PauseNs`, the pause no more than 1 in 100 collections exceeded, read from a histogram with four buckets an octave, so within a fifth. `maxMinorPauseNs` and `maxMajorPauseNs` give the longest pause of each kind; `lastClearNs`, `lastMarkNs`, `lastSweepNs` and `lastReleaseNs` time the phases of the last collection (clearing marks, reading the objects written since the one before and scanning the stack, marking from the other roots, sweeping, returning memory to the system), and `maxClearNs` to `maxReleaseNs` the longest of each; `scannedBytes` counts the bytes of objects marking scanned and `maxScannedBytes` the most in one collection. `after.since(before)` gives the counts between two snapshots, keeping the later one's live and heap bytes and pauses, and a snapshot doesn't count its own allocation, so `runtime.stats().since(before).allocations` is exactly the objects allocated since `before`. `runtime.collect()` runs a major collection now. `runtime.collectIdle(deadlineNs)` collects only when the heap is at least halfway to its next collection and the pause is predicted to end before `deadlineNs`, a time on the clock of `time.nanos()`, and returns whether it did: an app calls it when a frame finishes early, with the time the next one starts, so the pause falls between frames instead of inside one. The prediction is the collector's recent pause per heap byte, kept apart for minor and major collections, times the heap, times 1.5, plus 0.1 ms; before any collection has been timed it assumes 1 ns a byte. A collection sets the next trigger from the heap it leaves, so an idle one puts off the collection an allocation would start; a deadline already past never collects. A library's host calls `vex_collect_idle` instead (see [Libraries for a host app](#c-functions)). Each isolate has its own heap, so these cover the calling isolate (see [Memory management](design/memory.md))
  - `vex:runtime/reload`: `snapshot`, `restore` and `shapeOf`, which carry values from one build of a program to the next during hot reload; in a release build they do nothing (see [C functions](#c-functions))
  - `vex:regex`: `compile(pattern)`, which throws for a pattern that isn't valid, giving a `Regex` with `matches`, `hasMatch`, `find`, `findAll`, `replace`, `replaceFirst` and `split`, and `escape(text)` (see [Regular expressions](#regular-expressions))
  - `vex:random`: `nextInt(range)` (`random.nextInt(1..=6)` rolls a die; stepped and reversed ranges work), `nextFloat()` from 0.0 up to 1.0, `nextBool()`, `pick(items)`, a `T?` that is `nil` for an empty list, and `shuffle(items)` in place and `shuffled(items)`, also written `xs.shuffle()` and `xs.shuffled()`. These use a generator seeded by the system (on a microcontroller, by the board), one per isolate. `random.Random(seed: 42)` has the same methods and gives the same values on every run, for tests. Neither is for passwords or keys; use `vex:crypto`
  - `vex:compress`: gzip, zlib and raw deflate, with `encode` and `decode` for whole buffers and an `Encoder` and `Decoder` for data in pieces, and the `CompressError` enum (see [Compression](#compression))
  - `vex:crypto`: hashes, HMAC, key derivation, secure random bytes and UUIDs, encryption with `seal` and `open`, and Ed25519, X25519 and P-256 keys (see [Cryptography](#cryptography))
  - `vex:gpio`: digital pins, edge events as a stream and PWM on Linux boards such as the Raspberry Pi (see [Devices](#devices))
  - `vex:i2c`, `vex:spi` and `vex:serial`: I²C buses and SPI devices on Linux, and serial ports on Linux and macOS (see [Devices](#devices))
  - `vex:mmio` and `vex:rp2040`: memory-mapped registers and awaited interrupts, and the RP2040's pins, edge interrupts, timer alarms, ADC, PWM and console input, in microcontroller builds only (see [Microcontrollers](#microcontrollers-experimental))
  - `vex:net`: TCP connections and listeners, UDP sockets, and TLS clients and servers on the event loop, and the `NetError` enum (see [Networking](#networking))
  - `vex:http`: an HTTP/1.1 client with `get`, `post` and a `Client` that keeps connections open, follows redirects and streams large bodies, and the `HttpError` enum (see [HTTP](#http))
  - `vex:mqtt`: an MQTT 3.1.1 client over TCP or TLS, with messages as a stream, and the `MqttError` enum (see [MQTT](#mqtt))
  - `vex:process`: `start` and `output`, which run other programs from a list of arguments, without a shell, with their streams piped, inherited or discarded, waited for on the event loop, and the `ProcessError` enum (see [Running programs](#running-programs))
  - `vex:storage`: a `Storage` of strings, numbers, bools, `Bytes` and Codable values by key in the app's data folder, and the `StorageError` enum (see [Key-value storage](#key-value-storage))
  - `vex:sqlite`: SQLite built in, with `Database`, prepared `Statement`s, `Row`s with typed columns and Codable decoding, transactions, and the `SqliteError` enum (see [SQLite](#sqlite))
  - `vex:testing`: `updateSnapshots`, `testFile` and `testName`, what the running test knows about itself, for snapshot tests; only code that `vex test` builds can import it (see [Snapshot tests](#tests))
  - `vex:os`: `args()`, `env`, `setEnv`, `exit`, `cwd`, `run` (a shell command, printing to the terminal; returns its exit status) and `output` (returns what it printed; throws on a non-zero status), `stdout` and `stderr`, writers with `write(text)`, `writeln(text)` and `flush()`, `onFatalError`, a hook for runtime errors that stop the program (see [Runtime errors](#runtime-errors)), `onSignal` and `signals`, which catch Ctrl-C and other signals (see [Running programs](#running-programs)), and `target` and `arch`, the system the program is built for (see [Platform conditionals](#platform-conditionals))

On Windows, `os.run` and `os.output` run the command with `cmd` instead of `sh`, and `os.output` gives its lines ending in `\n`. The command inherits only the standard streams, as a program `vex:process` starts does, so it never holds a pipe of a program started on another isolate. Arguments, environment variables, file names and console output are UTF-8 there too, and files are read and written byte for byte. Setting an environment variable to `""` with `os.setEnv` keeps it, empty, for the program and the commands it runs.

On iOS `os.run` and `os.output` always throw: by platform design an app can't start other programs.

A path, command or environment variable name holding a NUL character (`\u{0}`) never reaches the system, which would read it only up to the NUL: the `vex:fs` functions and `os.run` and `os.output` throw, `fs.exists` and `fs.isDir` give `false`, `os.env` gives `nil`, and `os.setEnv` stops the program.

```swift
import "vex:fs"
import "vex:os"

fn main() throws {
    let path = os.args()[0]
    let text = try fs.read(path)
    try fs.write(path + ".bak", text)
    println(try fs.list("."))
}
```

`vex run app.vx a b` passes `a` and `b` to the program; write `vex run -- a b` to run the project in the current folder with arguments.
- Modules may import each other. A name that is already an import, such as a variable called `math`, is an error, so `math.max` always means the module. A variable may share a name the import gives, such as `let max = 3`, which then hides it in its scope.
- Errors in a program of several modules are listed with the root module's first, then module by module in the order they are imported, and by position within each file.
- `vex run` with no file runs the project in the current folder, and `vex run store` runs the one in `store/`. A single file can import too: `vex run hello.vx`. Outside a project, any file runs, with or without `.vx`: `vex run script`.
- `vex check` checks a project or file for errors without building it. A package needn't have `main`; only `vex run` and `vex build` ask for it.
- `vex new myapp` creates a project in `myapp/`: `package.toml`, a `main.vx` with `main`, a test in `main_test.vx`, a README and a `.gitignore` for what `vex build` writes. `vex new --lib mylib` creates a [package](#packages) instead: `mylib.vx` with a `pub` function and `mylib_test.vx` with its test. Either refuses a folder that already holds files. The new folder is made a git repository with nothing committed, as `cargo new` does, unless git isn't installed, the folder is already inside a git repository, or `--no-git` is given; a template from an extension command ([design](design/sdk.md#frameworks-and-extension-commands)) keeps its own `.gitignore`, and one without gets a program's.

### Packages

A package is a git repository with version tags such as `v0.3.1`. `vex get` adds one to the project:

```sh
vex get https://github.com/ann/charts           # the newest tag
vex get https://github.com/ann/charts@0.3.1     # that version
vex get https://github.com/ann/charts@0.3       # the newest 0.3.x
vex get --path camera https://github.com/vex-lang/packages   # a folder of a repository, tagged camera/v0.2.0
vex get                                         # download what package.toml lists and lock it again
```

It adds a line to `package.toml` under the name the package gives itself, and writes the exact version, commit and content hash of every package, including those the packages use, to `package.lock`:

```toml
[dependencies]
charts = { git = "https://github.com/ann/charts", version = "0.3.1" }
camera = { git = "https://github.com/vex-lang/packages", path = "camera", version = "0.2" }
```

```swift
import "package:charts"          // the package's top folder
import "package:charts/line"     // a folder inside it

fn main() {
    println(charts.title("Sales"), line.draw([1, 4, 2]))
}
```

- The key in `[dependencies]` is the name used after `package:`. Change it to use two packages with the same name. `version` is the oldest version accepted; a different major version isn't.
- When packages ask for different versions of the same package, the build uses the oldest one that meets every request, so nothing changes until someone runs `vex get`. A build holds one version of each package: needing `1.x` and `2.x` of one package together is an error.
- Commit `package.lock`. `vex run`, `vex build`, `vex test` and `vex check` use exactly the versions it lists, download any missing from the cache, and stop when a package's files don't match its hash, whether the cached copy was edited or the tag was moved to other code. A dependency in `package.toml` that the lock file lacks asks for `vex get`.
- Downloads are kept once per version in `vex/pkg/<repository>@<version>` in the system's cache folder (`~/Library/Caches` on macOS, `~/.cache` on Linux, `%LocalAppData%` on Windows), shared by all projects; set `VEX_CACHE` to use another folder. Cached packages are read-only, builds running at once share them safely, and a project whose packages are cached builds offline. `vex clean --packages` removes them.
- `vex get` checks every version new to `package.lock` against the checksum log named by `VEX_SUMDB`, a public record of the hash each version had when it was first fetched, and stops if the download differs. There is no public log yet, so the check is off until one is set. `VEX_PRIVATE=github.com/acme,*.corp.example` keeps private repositories away from it, `VEX_NOSUMCHECK` skips it for some repositories, and `VEX_SUMDB=off` for all. Builds never ask it. See [the checksum log](design/checksum-log.md).
- Inside a package, `package:` imports name the packages in its own `package.toml`, and folder imports stay within the package. A package's tests and its own `package.lock` aren't used.
- `git` can be a URL, an address such as `git@github.com:ann/charts`, or a local repository (a `file://` URL or a path relative to the project). `vex get` runs the system `git`.

**Path dependencies.** A package being worked on next to the project is used straight from its folder, with `path` and no `git`:

```toml
[dependencies]
ui = { path = "../.." }          # the folder holding ui's package.toml
```

- The path is relative to the `package.toml` that lists it; absolute paths work too. `import "package:ui"` and `import "package:ui/state"` name that folder and the folders inside it, as for any package.
- There is no git, tag, version or hash: `vex run`, `vex build`, `vex test` and `vex check` read the folder on every build, so edits to it show up at once, and nothing is copied to the cache. A path package can list path dependencies of its own, relative to its own `package.toml`, and git dependencies, which the project's `package.lock` holds.
- A project whose only dependencies are path dependencies needs no `package.lock`. `vex get` still records each with a `path` line, relative to the project, in place of a version and hash.
- One package can't come both from a folder and from git in one build, such as `ui` by path and a git package that uses `ui` from its repository; that is an error naming both.
- A package used from git can't have path dependencies, since its folders only exist on its author's machine; using one is an error. Path dependencies are for projects, examples inside a package's repository, and packages being developed together.

**Packages of the SDK.** A framework installed into the SDK as an extension, such as the UI framework, can provide packages. A project uses one with `sdk`:

```toml
[dependencies]
ui = { sdk = "ui", version = "0.3" }   # package:ui from the installed ui extension
```

- `version` is optional: the oldest release of the extension the project accepts. An older one stops the build, naming both versions; a newer one builds it.
- Like the standard library, the package comes with the SDK: it is read from the extension's folder on every build, with no download, hash or checksum log, and `package.lock` records only its name. Packages from git may depend on it too. A missing extension is an error naming the package.

### Package layout and exports

A package or app can keep its code in a `lib/` folder, as in Dart and Flutter, leaving the top folder for `package.toml`, docs, examples and tests:

```
ui/
  package.toml
  README.md
  lib/
    ui.vx              // package:ui, the root module
    testing/
      fake.vx          // package:ui/testing
    src/
      core/
        view.vx        // only modules of ui can import it
      layout/
        column.vx
  examples/
    counter/           // an app using ui by path
```

- When the top folder holds no `.vx` files (other than `_test.vx` ones) and has a `lib/` folder, `lib/*.vx` is the root module, `package:ui`, and `lib/<folder>/` is `package:ui/<folder>`. Otherwise the top folder is the root module, as before, and a `lib/` folder beside `.vx` files is an ordinary module.
- Apps work the same way: `lib/main.vx` with `fn main()` is the root module, as in Flutter, or the files stay in the top folder.
- Folder imports inside `lib/` stay inside it, relative to the importing file as always: `import "src/core"` from `lib/ui.vx`, `import "../core"` from `lib/src/layout`, and `import ".."` for the root module, whose names then come in without a prefix (`import ".." as ui` to write `ui.Column`).
- Modules under `lib/src/`, at any depth, are private to their package: any module of the package can import them, and a `pub` name in them is visible to the whole package. Importing one from another package is an error. Names without `pub` stay private to their module, as everywhere.

```text
error: module 'src/core' is private to package 'ui'
 --> main.vx:2:8
  |
2 | import "package:ui/src/core"
  |        ^^^^^^^^^^^^^^^^^^^^^ import "package:ui" and use what it exports
```

**Exports.** `export` at the top of a file, among the imports, makes every `pub` name of another module a name of this one, as Dart's `export` does. The package's root module usually exports the modules under `lib/src`:

```swift
// lib/ui.vx
export "src/core"                        // View, State, ...
export "src/layout" show Column, Row     // only these names
export "src/debug" hide Inspector        // all but this one

pub fn version() -> string => "1.0"
```

```swift
// an app
import "package:ui"

struct Label: View {
    fn build() -> string => "label"
}

fn main() {
    let state = State()
    println(Column(children: [Label()]).build(), ui.version())
}
```

- An exported name is the same declaration, not a copy: `ui.State` and the `State` of `src/core` are one type, so values pass between them and compare equal. Error messages name it as the code they point at writes it: `ui.State` in another package, since the root module exports it, and `core.State`, its declaring module, inside `ui`. A name the root module doesn't export, or one in a module outside `lib/src`, keeps its declaring module.
- Exports pass through: a module can export a module that exports others. Every module that imports the exporting one sees the names; the exporting module itself can use them without a module name, as if it declared them.
- `show` keeps only the names listed, `hide` leaves the listed ones out; an export has at most one list, and each name in it must be a `pub` name of that module. Extensions come with their module either way: importing `package:ui` makes the extension methods of every module it exports usable.
- Two exports giving one name, or an export giving a name the module declares itself, is an error at the `export` line; `hide` one of them.
- An export can name any module the file could import: a folder, `package:` or `vex:`. It doesn't import the module: to write `core.View` in the same file, import it too. `export` is a keyword only at the top of a file, before a quoted path.
- Sealed interfaces are sealed to the package that declares them: an app sees `ui.Shape` and can `match` over it, but only modules of `ui`, its tests included, can implement it.
- `vex doc` lists the exported declarations on the exporting module's page and leaves out the modules under `lib/src`.

## JSON

A struct or enum that lists `Codable` can be written as JSON and read back, as in Swift. The compiler writes the conversion from the fields, with no generated files to keep up to date:

```swift
import "vex:json"

enum Role: Codable { admin, guest }

struct User: Codable {
    name: string
    age: int
    tags: [string] = []
    email: string? = nil
    role = Role.guest
}

fn main() throws {
    let ann = User(name: "Ann", age: 30, role: Role.admin)
    let text = json.encode(ann)                 // {"name":"Ann","age":30,"tags":[],"email":null,"role":"admin"}
    let pretty = json.encode(ann, indent: 2)    // spread over lines
    let back: User = try json.decode(text)
    let team = try json.decode<[User]>(r"""
        [{"name": "Bo", "age": 4}]
        """)
}
```

- Codable types are `int`, `float`, `bool`, `string`, `Bytes` (as a base64 string), lists, sets, maps with `string` keys and optionals of those, and structs and enums that list `Codable`. Every field of a Codable type must be Codable; a generic one asks for it with `<T: Codable>`.
- A struct is an object with a key for each field, in the order they are declared. A missing key takes the field's default, or `nil` for an optional; without either it is an error.
- An enum case without values is its name as a string, `"admin"`, or its raw value when the enum has them. A case with values is an object with one key, the case's name: `{"circle": {"radius": 2.0}}`.
- An `int` reads only whole numbers, and a number past the range of an `int` is a `mismatch` (`number is out of range for int`). `-0` reads as `-0.0` into a `float`, keeping its sign as Swift does, and as `0` into an `int`; `json.parse` gives it as `number(-0.0)`. A `float` reads any number, but one too large for a float, such as `1e400`, is a `mismatch` too (`number is out of range for float`), as in Swift's `JSONDecoder`; one too small reads as `0.0`. JSON has no spelling for infinity or NaN, so `encode` and `write` stop the program with an error when they meet one, instead of writing text that doesn't read back; check `isFinite` first when a value might not be.
- A `\u` escape naming half of a UTF-16 surrogate pair without its other half, such as `"\ud83d"`, reads as U+FFFD (`�`), as in Go and in `r.text()` of HTTP bodies, so a string is always valid UTF-8.
- JSON text is UTF-8: bytes in a string that aren't valid UTF-8, such as `ff` or an encoded surrogate, are a `syntax` error (`invalid UTF-8 in a string`). A string that holds such bytes, as text from the system, such as `os.env`, can, is written by `encode` and `write` with U+FFFD in place of each, so the JSON they give always reads back.
- `decode` throws a `JsonError`. `syntax(reason, line, column)` means the text isn't JSON; `mismatch(path, reason)` means it doesn't fit the type, and shows as `users[2].age: expected an int, found a string`.
- `decode` reads the text straight into the type, building no `Json` value on the way, and `encode` writes into one buffer, so both allocate little more than their result. Keys may come in any order; keys the type doesn't have are skipped, and a repeated key keeps its last value. For speed, prefer `decode<T>(text)` to `fromJson<T>(parse(text))`, which builds the whole `Json` value first.
- A type can write its own conversion, for dates and other values JSON has no form for. It writes both `fn encode() -> json.Json` and `static fn decode(value: json.Json) throws(json.JsonError) -> Self`, naming its own type for `Self`; its fields then don't have to be Codable. An error `decode` throws gets the path to the value in front of its own. Reading a value runs its `decode`, and each field default it needs, once, even when the text then turns out not to fit.

**JSON of any shape.** `json.parse(text)` gives a `Json` value, an enum with the cases `null`, `boolean(value)`, `integer(value)`, `number(value)`, `text(value)`, `list(items)` and `object(fields)`. Objects keep their keys in order. `json.write(value, indent:)` turns one back into text, as does printing it:

```swift
let doc = try json.parse(r"""
    {"user": {"name": "Ann", "langs": ["vex", "go"]}}
    """)
let name = doc.get("user")?.get("name")?.asString ?? "?"
let first = doc.get("user")?.get("langs")?.at(0)?.asString
println(name, first, doc)                   // Ann vex {"user":{"name":"Ann","langs":["vex","go"]}}
```

- `get(key)` and `at(index)` look inside objects and lists, giving `nil` when the value isn't one or has no such entry. `asBool`, `asInt`, `asFloat`, `asString`, `asList` and `asObject` give the value as that type, or `nil`; `isNull` tells whether it is `null`. `asFloat` reads whole numbers too.
- `json.toJson(value)` and `try json.fromJson<T>(json)` convert between Codable values and `Json`, for JSON that is partly known.
- `parse` accepts a number too large for a float and keeps it as `number(inf)`, so a value the program skips doesn't fail; reading that number as a `float` is the error above, and writing it stops the program.
- `Json` is Codable and Equatable, so it can be a field of a Codable struct, holding whatever the JSON has there.

## Dates and times

`vex:datetime` has `DateTime`, a moment to the microsecond, and `Duration`, a length of time. A `DateTime` is shown either in UTC or in the local time zone; its fields and `toIso()` follow the way it is shown.

```swift
import "vex:datetime"

fn main() throws {
    let start = datetime.now()                              // local time
    let launch = datetime.utc(2024, 3, 15, hour: 9, minute: 30)
    println(launch)                                         // 2024-03-15T09:30:00Z
    println(launch.year, launch.month, launch.day, launch.weekday)   // 2024 3 15 5
    println(launch.toLocal())                               // 2024-03-15T15:00:00+05:30 in India

    let meeting = launch + 1.hours + 30.minutes             // a DateTime
    let gap = meeting - launch                              // a Duration: 1h30m0s
    println(gap.inMinutes, meeting > launch)                // 90 true

    let parsed = try datetime.parse("2024-03-15T09:30:05.25+05:30")
    println(parsed, parsed.toIso() == "2024-03-15T04:00:05.250Z")
    println(datetime.now() - start < datetime.Duration.seconds(1))
}
```

- `datetime.utc(year, month, day, hour:, minute:, second:, millisecond:)` and `datetime.local(...)` make a moment from calendar fields; the time ones default to 0. Fields past their range roll over, as in Dart: month 13 is January of the next year, and day 0 the last day of the month before. A local time the clocks skip moves on by the jump; one they show twice gives the first.
- `fromUnix(seconds, utc:)` and `fromUnixMicros(micros, utc:)` make one from a count since 1970-01-01 UTC, shown in local time unless `utc: true`. `unix`, `unixMillis` and `unixMicros` read it back.
- The fields are `year`, `month` (1 to 12), `day`, `hour`, `minute`, `second`, `millisecond`, `microsecond` and `weekday` (1 for Monday to 7 for Sunday, as in ISO 8601), with `isUtc` and `offset`, the time zone's offset from UTC as a `Duration`. `toUtc()` and `toLocal()` show the same moment the other way.
- `+` and `add(d)` move a moment later by a `Duration`, and `subtract(d)` moves it earlier. `a - b` of two moments gives the `Duration` between them. Moments compare with `==`, `<` and the rest by the instant, whichever way they are shown, and can be map keys.
- `toIso()`, which printing uses, writes `2024-03-15T09:30:00Z` in UTC and `2024-03-15T15:00:00+05:30` in local time, with milliseconds or microseconds when there are any, and seconds in the offset when it has them, as old local mean times do: `-04:56:02`. Years outside 0 to 9999 get a sign and six digits, `+012345`.
- `datetime.parse(text)` reads `YYYY-MM-DD`, optionally followed by `T` or a space and `HH:MM`, `HH:MM:SS` or `HH:MM:SS.fraction`, then optionally `Z` or an offset such as `+05:30`, `+0530`, `+05` or `-04:56:02`. With `Z` or an offset it gives the moment shown in UTC; without one the time is local, and a date alone is local midnight. Text that isn't a valid date throws an `Error` saying what is wrong: `'2023-02-29' isn't an ISO 8601 date: the day must be from 1 to 28, found 29`. Leap seconds aren't read.
- A `Duration` is made with `Duration.days(n)`, `hours`, `minutes`, `seconds`, `millis` and `micros`, or, in a file that imports `vex:datetime`, as `n.days`, `n.hours`, `n.minutes`, `n.seconds`, `n.millis` and `n.micros`. `inDays`, `inHours`, `inMinutes`, `inSeconds`, `inMillis` and `inMicros` give it back in whole units, rounded toward zero. It has `+`, `-`, unary `-`, `* n` and `/ n`, comparisons, `abs()` and `isNegative`, and prints as Go writes durations: `1h30m0s`, `2.5s`, `750ms`.
- The local time zone comes from the system, or from the `TZ` environment variable, which is read again each time it is needed.
- `vex:time` stays the module for measuring and waiting: `time.nanos()` for how long code takes and `time.sleep(ms)`, which takes `d.inMillis` for a `Duration`.

## Regular expressions

`vex:regex` finds, replaces and splits text by pattern. Patterns are best written as raw strings, so `\` and `{` reach the pattern as written:

```swift
import "vex:regex"

fn main() throws {
    let date = try regex.compile(r"(?<year>\d{4})-(?<month>\d\d)-(\d\d)")
    println(date.matches("2024-03-15"), date.hasMatch("on 2024-03-15"))   // true true

    if let m = date.find("due 2024-03-15, paid 2024-04-01") {
        println(m.text, m.start, m.end)              // 2024-03-15 4 14
        println(m.groups, m.group("year"))           // ["2024", "03", "15"] 2024
    }
    println(date.findAll("2024-03-15 and 2024-04-01").map(fn(m) => m.text))
    println(date.replace("on 2024-03-15", with: "$3/$<month>/$1"))   // on 15/03/2024

    let comma = try regex.compile(r",\s*")
    println(comma.split("a, b,c"))                   // ["a", "b", "c"]
    println(try regex.compile("(a").pattern catch e { e.message })
    // can't compile the pattern '(a': missing ) to close the group at character 0
}
```

- `compile(pattern)` checks the pattern and throws an `Error` saying what is wrong and where. A `Regex` can be kept and used from many places; `pattern` and `groupCount` read it back.
- `matches(text)` asks whether the whole text matches, and `hasMatch(text)` whether some part does.
- `find(text)` gives the first `Match`, or `nil`. A `Match` has `text`, `start` and `end`, counted in characters as string indexes are, so `s[m.range]` is `m.text`. `groups` holds each group in parentheses from the first, `nil` for one that took no part, and `group(name)` reads a named group.
- `findAll(text)` gives every match, each starting where the one before ended; after an empty match the search moves on one character.
- `replace(text, with:)` replaces every match and `replaceFirst` the first. In the replacement, `$0` is the whole match, `$1` to `$9` and `$<12>` are groups by number, `$<name>` is a named group and `$$` is a `$`. A group that took no part gives an empty string, and a reference to a group that doesn't exist stays as written.
- `split(text)` gives the pieces between matches. An empty match at either end, or right after the previous piece, doesn't split, so `compile("")` splits text into its characters.
- `regex.escape(text)` puts a `\` before each character with a meaning in patterns, to match text as written.

The pattern syntax:

| Pattern | Matches |
|---|---|
| `a`, `é`, `\.`, `\\` | That character. A `\` before any ASCII punctuation makes it plain |
| `\n`, `\t`, `\r`, `\f`, `\v`, `\0` | A line feed, tab, carriage return, form feed, vertical tab, NUL |
| `.` | Any character except a line feed |
| `[abc]`, `[a-z]`, `[^abc]` | One character in the set, or with `^` not in it. `]` first and `-` first or last are plain; `\` escapes work inside |
| `\d`, `\w`, `\s` | An ASCII digit, an ASCII letter, digit or `_`, and a space, tab, line break, carriage return, form feed or vertical tab; `\D`, `\W`, `\S` are the opposites. They work inside `[...]` too |
| `^`, `$` | The start and the end of the text |
| `\b`, `\B` | A boundary between a `\w` character and another, or not one |
| `x*`, `x+`, `x?` | 0 or more, 1 or more, 0 or 1 of `x`, as many as can be |
| `x{n}`, `x{n,}`, `x{n,m}` | Exactly `n`, at least `n`, from `n` to `m`; counts are at most 1000 |
| `x*?`, `x+?`, `x??`, `x{n,m}?` | The same, as few as can be |
| `a\|b` | `a`, or else `b`: the first alternative that leads to a match wins |
| `(x)` | A group that captures, numbered from 1 by its `(` |
| `(?<name>x)` | A group that captures, with a name |
| `(?:x)` | A group that doesn't capture |
| `(?i)` at the start | Ignores the case of ASCII letters |

- Patterns work on characters, not bytes, so `.` matches `é` and `[à-ï]` is a range of code points. The classes `\d`, `\w`, `\s` and `\b` and ignoring case cover ASCII only.
- `^` and `$` match only at the ends of the whole text, not at each line. Backreferences, lookaround and possessive repeats aren't supported, and a plain `{` must be written `\{`.
- Matching remembers what it has tried, so its time grows with the pattern's size times the text's length: patterns such as `(a*)*b` that take exponential time in some engines finish at once.

## Compression

`vex:compress` compresses and decompresses DEFLATE data in its three containers: gzip (RFC 1952), as `.gz` files and HTTP bodies hold it; zlib (RFC 1950), as PNG images hold it; and raw deflate (RFC 1951), as zip files hold it. The codec is [zlib](https://zlib.net) 1.3.2, built into the program, so it works the same on every system with nothing to install, and its license asks nothing of the programs that contain it. It is the codec [`vex:http`](#http) decodes gzip bodies with.

```swift
import "vex:compress"

fn main() throws {
    let text = "hello hello hello hello".toBytes()
    let packed = compress.encode(text)                          // gzip, level 6
    println(packed.len, try compress.decode(packed) == text)    // 28 true
    let z = compress.encode(text, format: .zlib, level: 9)
    println(z.toHex())                                          // 78dacb48...

    // Data in pieces, as it comes from a file or a socket.
    let d = compress.Decoder(format: .gzip)
    for piece in [packed[0..12], packed[12..]] {
        println(try d.add(piece).len)                           // 1, then 22
    }
    try d.finish()                                              // throws when the data stopped early
}
```

| Declaration | What it is for |
|---|---|
| `compress.encode(data, format: .gzip, level: 6)` | `data` compressed; `level` goes from 0 (stored, no compression) through 1 (fastest) to 9 (smallest) |
| `compress.decode(data, format: .gzip, maxBytes: nil)` | The data `data` holds, throwing a `CompressError`; with `maxBytes`, `tooLarge` once it would decode to more |
| `compress.Format` | `.gzip`, `.zlib` or `.deflate` |
| `compress.Encoder(format: .gzip, level: 6)` | `e.add(data)` gives the compressed bytes ready so far, often none; `e.finish()` gives the rest |
| `compress.Decoder(format: .gzip, maxBytes: nil)` | `d.add(data)` gives the data decoded so far, throwing `tooLarge` once the whole stream passes `maxBytes`; `d.finish()` throws `truncated` unless the stream ended; `d.isDone` |

`CompressError` has the cases `corrupt(reason:)`, for data that isn't in the format, a checksum or size that doesn't match, an invalid code or bytes after the end, `truncated`, for data that stops before the end of the stream, and `tooLarge(limit:)`, for data that decodes to more than `maxBytes`.

- Gzip output has no file name or time and marks its system as unknown, so the same input gives the same bytes everywhere. Gzip members joined one after another decode as one stream, as `gunzip` reads them; anything else after the end of a stream, in every format, is `corrupt`. The header checksum of a gzip member is checked when it has one, and so are the CRC-32, the size and zlib's Adler-32.
- Raw deflate has no checksum, so damage to it is found only when it breaks the code.
- A `Decoder` that threw throws the same error again; using an `Encoder` or `Decoder` after `finish()` stops the program, and so does a level outside 0 to 9 or a negative `maxBytes`.
- By default, as in Go and Dart, decoding has no size limit: something small that expands hugely takes the memory it expands to. For untrusted data, pass `maxBytes`: decoding stops within 64 KiB past the limit and throws `tooLarge`, which a `Decoder` then throws again, so a few kilobytes that would inflate to gigabytes never take more memory than the limit.
- CI tests round trips in every format and level, data in pieces down to single bytes, streams written by Python's `gzip` and `zlib` with every optional header field, damaged and cut-off data, and the size limit.

## Cryptography

`vex:crypto` hashes, authenticates, encrypts and signs [`Bytes`](#bytes). It never implements a primitive of its own: ChaCha20-Poly1305, BLAKE2b, SHA-512, Argon2id, X25519 and Ed25519 come from [Monocypher](https://monocypher.org) 4.0.3, built into the program, and SHA-256, HKDF with SHA-256, AES-GCM, PBKDF2, P-256, MD5 and SHA-1 from the system: CommonCrypto, CryptoKit and the Security framework on Apple systems, CNG on Windows, and OpenSSL 3's libcrypto on Linux. Text becomes bytes with `s.toBytes()`.

```swift
import "vex:crypto"

fn main() throws {
    println(crypto.sha256("abc".toBytes()).toHex())    // ba7816bf...
    let token = crypto.randomBytes(32)
    println(token.len, crypto.uuid())                   // 32 3b241101-e2bb-4255-8caf-4136c566a962

    // Encrypting: any change to the box makes open throw.
    let key = crypto.SecretKey.generate()
    let box = crypto.seal("attack at dawn".toBytes(), key)
    let text = try crypto.open(box, key)
    println(text.decodeUtf8() ?? "")                    // attack at dawn

    // Passwords: store the salt and the hash, then compare with equal.
    let salt = crypto.randomBytes(16)
    let hash = crypto.argon2id("hunter2".toBytes(), salt: salt)
    println(crypto.equal(hash, crypto.argon2id("hunter2".toBytes(), salt: salt)))   // true

    // Signatures.
    let signer = crypto.SigningKey.generate()
    let sig = signer.sign("release 1.0".toBytes())
    println(signer.verifyKey.verify("release 1.0".toBytes(), signature: sig))      // true
}
```

| Function | What it is for |
|---|---|
| `sha256(data)`, `sha512(data)` | Hashes of 32 and 64 bytes, for fingerprints and integrity |
| `blake2b(data, size: 32, key: Bytes())` | A fast hash of 1 to 64 bytes; with a key of up to 64 bytes, a message authentication code |
| `hmacSha256(key, data)`, `hmacSha512(key, data)` | Message authentication codes: proof that data came from someone holding the key |
| `hkdf(secret, salt:, info:, size: 32)`, `hkdfSha512(...)` | Keys derived from a secret that is already random, such as a shared secret (RFC 5869). Different `info` gives independent keys |
| `argon2id(password, salt:, size: 32, memoryKiB: 65536, iterations: 3, lanes: 4)` | Keys and password hashes from passwords, slow on purpose (RFC 9106). The defaults are the RFC's second recommendation, 64 MiB; the salt needs 8 bytes or more, and 16 random bytes are best |
| `pbkdf2Sha256(password, salt:, iterations: 600000, size: 32)` | Password hashes for systems that need PBKDF2; prefer `argon2id` |
| `randomBytes(n)` | Bytes from the system's secure random source, for keys, salts and tokens |
| `uuid()` | A random version 4 UUID as text |
| `equal(a, b)` | Compares bytes in a time that doesn't depend on where they differ, for tags, hashes and tokens. `==` would tell an attacker how many leading bytes matched |
| `seal(data, key, associatedData:)` | Encrypts and authenticates with XChaCha20-Poly1305: a random 24-byte nonce, the ciphertext, and a 16-byte tag. Associated data is authenticated but not encrypted |
| `open(box, key, associatedData:)` | The data back; throws when the box was changed, cut short, or sealed with another key or associated data |
| `aesGcmSeal`, `aesGcmOpen` | The same with AES-256-GCM and a random 12-byte nonce, for systems that need it |
| `verifyP256(message, signature:, publicKey:)` | Checks a DER-encoded ECDSA P-256 signature with SHA-256 (ES256), by a 65-byte public key `04‖X‖Y`; `isP256PublicKey(key)` checks a key |
| `legacy.md5(data)`, `legacy.sha1(data)` | Broken hashes for old formats only, never for security |

Keys have their own [extension types](#extension-types), so a key can't be passed where data is expected or the wrong kind of key used, and printing one never shows a secret:

| Type | Made with | Members |
|---|---|---|
| `SecretKey` | `generate()`, `fromBytes(b)` (32 bytes, throws otherwise) | `bytes`; used by `seal`, `open`, `aesGcmSeal`, `aesGcmOpen` |
| `SigningKey` (Ed25519, RFC 8032) | `generate()`, `fromSeed(seed)` (32 bytes) | `sign(message)`, a 64-byte signature; `verifyKey`; `seed`, to store it |
| `VerifyKey` | `signingKey.verifyKey`, `fromBytes(b)` (32 bytes) | `verify(message, signature:)`, `bytes` |
| `ExchangeKey` (X25519, RFC 7748) | `generate()`, `fromBytes(b)` (32 bytes) | `publicKey`; `sharedSecret(peer)`, which throws for a weak public key |
| `ExchangePublicKey` | `exchangeKey.publicKey`, `fromBytes(b)` (32 bytes) | `bytes` |
| `P256SigningKey` (ECDSA, SHA-256) | `generate()`, `fromBytes(b)` (97 bytes: `04‖X‖Y‖d`) | `sign(message)`, a DER signature; `publicKey`, 65 bytes |

- A shared secret from `sharedSecret` isn't a key yet: pass it through `hkdf`, with both public keys in `info`, and make a `SecretKey` from the result.
- Wrong sizes and arguments, such as `blake2b(data, size: 100)` or a salt of 4 bytes, stop the program, as an index out of range does. Data from outside that may be wrong, such as a box or a stored key, gives an error to catch.
- Wrapping bytes directly, as in `SecretKey(bytes: b)`, skips the size check, which then happens when the key is used. Prefer `fromBytes`.
- `seal` is the one to choose: its 24-byte random nonces never repeat in practice. A random 12-byte nonce, as `aesGcmSeal` uses, is safe for a few billion messages under one key.
- Ed25519 signatures are checked strictly as RFC 8032 says, and P-256 signatures must be strict DER, so a signature has one accepted form.
- Signatures and boxes are tested in CI against the RFC and NIST test vectors of every primitive and against Google's Wycheproof vectors.

**Limits.** Keys live in `Bytes`, which the garbage collector manages: copies made when bytes are sliced, copied or grown, and the memory of keys no longer used, are not wiped, and may stay in memory until it is reused. Temporary buffers inside the runtime are wiped. For high-value keys, keep them in the platform's keychain or keystore, which a later version will reach. On Apple systems, AES-GCM and HKDF come from CryptoKit through a small Swift file, so building a program that imports `vex:crypto` needs `swiftc` from the Xcode Command Line Tools (`xcode-select --install`). On Linux, building a program that imports `vex:crypto` needs OpenSSL 3's development files (`apt install libssl-dev` or `dnf install openssl-devel`). On Windows they come from CNG (`bcrypt.dll`), so nothing needs installing.

## Devices

`vex:gpio` reaches the pins of Linux boards such as the Raspberry Pi through the kernel's GPIO character device, `/dev/gpiochipN`, so it needs no library and no root once the user is in the `gpio` group. A pin is a line of a chip, requested as an input or an output; inputs report their changes as a [stream](#async), so a program waits for a button without polling and while its other tasks run.

```swift
import "vex:gpio"
import "vex:time"

async fn main() throws {
    let led = try gpio.outputPin(17)                       // line 17 of /dev/gpiochip0
    let button = try gpio.inputPin(27, bias: .pullUp, activeLow: true)

    for await press in try button.edges(.rising, debounceMs: 10) {
        try led.toggle()
        println("pressed at {press.timestamp} ns")
    }
}
```

| Declaration | What it is for |
|---|---|
| `Chip.open(number: 0)`, `Chip.openPath(path)` | Opens `/dev/gpiochipN` or another chip; `path`, `name`, `label` and `lineCount` describe it |
| `chip.lineName(line)`, `chip.find(name)` | The board's name for a line, such as `GPIO17`, and the line of a name, `nil` when none has it |
| `chip.inputPin(line, bias: .asIs, activeLow: false, consumer: "vex")` | Requests a line as an input. `Bias` is `asIs`, `disabled`, `pullUp` or `pullDown` |
| `chip.outputPin(line, initial: false, drive: .pushPull, activeLow: false, consumer: "vex")` | Requests a line as an output starting at `initial`. `Drive` is `pushPull`, `openDrain` or `openSource` |
| `gpio.inputPin(line, ..., chip: 0)`, `gpio.outputPin(line, ..., chip: 0)` | The same, opening and closing the chip around the request |
| `pin.read()`, `pin.write(value)`, `pin.toggle()` | The pin's value as a `bool`; setting and flipping an output |
| `pin.edges(edge: .both, debounceMs: 0)` | A `Stream<EdgeEvent>` of the input's changes: `Edge` is `rising`, `falling` or `both`, and each event has its `edge`, `line`, `timestamp` (nanoseconds of the monotonic clock) and `sequence` |
| `pin.close()`, `chip.close()` | Give the line or chip back; closing a pin ends its stream of edges |
| `Pwm.open(chip: 0, channel: 0)` | A hardware PWM channel of `/sys/class/pwm/pwmchipN`, exported when needed |
| `pwm.setFrequency(hz)`, `pwm.setPeriod(ns)`, `pwm.setDuty(fraction)`, `pwm.setDutyCycle(ns)` | The wave's period and the part of it at the active level; `period()` and `dutyCycle()` read them back |
| `pwm.setPolarity(.inversed)`, `pwm.enable()`, `pwm.disable()`, `pwm.isEnabled()`, `pwm.close()` | Polarity is `normal` or `inversed`; closing unexports the channel |

- Every call that touches the device throws an `Error` naming the line or channel and the reason, with a hint for the usual ones: `Permission denied (add the user to the gpio group, or run as root)` and `Device or resource busy (another program or driver holds the line)`.
- With `activeLow`, `true` means a low level, both for reading and writing, which suits buttons wired to ground and LEDs wired to the supply.
- `debounceMs` asks the kernel to drop changes shorter than that, in the chip's hardware when it can and otherwise in the kernel. Changes that came while the program was busy are kept by the kernel, 16 at a time per read; a gap in `sequence` shows that some were lost.
- Leaving a `for await` loop over `edges` stops watching; calling `edges` again sets the line up anew, possibly for other edges.
- `inputPin` and `outputPin` are named so because `input` is the built-in that reads a line of text.
- On macOS and Windows programs that import `vex:gpio` build and run, and each open throws `GPIO needs Linux` (`PWM needs Linux`), so code for a board can be checked and tested on a laptop. Test whether the board is there with `os.target == .linux`. Android runs Linux, so there opening tries the device; a phone without root gives programs no access, and the open throws `no access on this Android device: it's missing, or needs root`.
- The kernel's `gpio-sim` module makes simulated chips for tests: `tools/devsim.sh` in the repository sets one up, as CI does.

### I²C, SPI and serial ports

`vex:i2c` talks to chips on an I²C bus (`/dev/i2c-N`), `vex:spi` to chips on an SPI bus (`/dev/spidevB.C`), both on Linux, and `vex:serial` to serial ports on Linux and macOS. Each is its own module, as each kind of device is its own library in Python, Rust and Dart.

```swift
import "vex:i2c"
import "vex:serial"
import "vex:spi"

async fn main() throws {
    let bus = try i2c.Bus.open(1)                  // /dev/i2c-1
    let sensor = try bus.device(0x76)
    let id = try sensor.readRegister(0xd0)
    let raw = try sensor.writeRead(Bytes([0xf7]), 6)   // register, repeated start, 6 bytes

    let adc = try spi.Device.open(bus: 0, chipSelect: 0, mode: 0, speedHz: 1350000)
    let reply = try adc.transfer(Bytes([0x01, 0x80, 0x00]))

    let gps = try serial.Port.open("/dev/ttyUSB0", baud: 9600)
    while let line = try await gps.readLine() {
        println(line)
    }
}
```

| Declaration | What it is for |
|---|---|
| `i2c.Bus.open(number: 1)`, `i2c.Bus.openPath(path)` | Opens an I²C bus; `bus.scan()` lists the addresses that answer, as `i2cdetect` does; `bus.close()` |
| `bus.device(address)` | The chip at a 7-bit address, 0x03 to 0x77; nothing is sent until it is used |
| `device.write(data)`, `device.read(count)`, `device.writeRead(data, count)` | Plain I²C transfers (the kernel's `I2C_RDWR`); `writeRead` sends, then reads after a repeated start, as reading most chips' registers needs |
| `device.readRegister(r)`, `writeRegister(r, value)`, `readRegister16(r)`, `writeRegister16(r, value)`, `readRegisters(r, count)`, `writeRegisters(r, data)` | SMBus transfers of a byte, a 16-bit word (low byte first) or up to 32 bytes at a register; every adapter does these, including those that can't do plain transfers |
| `spi.Device.open(bus: 0, chipSelect: 0, mode: 0, speedHz: 1000000, bitsPerWord: 8, lsbFirst: false)`, `spi.Device.openPath(path, ...)` | Opens an SPI device in mode 0 to 3 |
| `device.transfer(data)`, `device.write(data)`, `device.read(count)` | A full-duplex transfer that returns as many bytes as it sends; a write that drops what comes back; a read that sends zeros |
| `serial.Port.open(path, baud: 9600, dataBits: 8, parity: .none, stopBits: 1, flowControl: .none)` | Opens a port in raw mode, such as `/dev/ttyUSB0`, `/dev/ttyACM0` or on macOS `/dev/cu.usbserial-1410`. `Parity` is `none`, `even` or `odd`; `FlowControl` is `none`, `hardware` (RTS/CTS) or `software` (XON/XOFF) |
| `await port.read(max: 4096)`, `await port.readLine()` | The bytes that have arrived, waiting for at least one; the next line without its `\n` or `\r\n`, `nil` once the other end has gone |
| `port.incoming()` | A `Stream<Bytes>` of what arrives, ending when the port closes or the other end goes |
| `await port.write(data)`, `await port.writeString(text)`, `port.drain()` | Writing, which waits while the port's buffer is full; `drain` blocks until the bytes have left |
| `serial.ports()`, `serial.openPseudoTerminal()` | The paths of the ports the system shows; a pseudo-terminal whose `port` this program uses and whose `path` another opens as a serial port, for tests and emulators |

- Reading and writing a serial port wait without blocking: other tasks and timers run until bytes arrive or the port takes more.
- Errors name the device and the reason, with hints such as `No such device (no device answered at this address)` or `Permission denied (add the user to the dialout group, or run as root)`. Argument mistakes, such as a register above 255 or a mode of 4, throw before anything is sent.
- Linux takes the standard speeds from 50 to 4000000 baud; macOS takes any speed the adapter supports.
- On macOS and Windows, `vex:i2c` and `vex:spi` build and throw `I2C needs Linux` and `SPI needs Linux` when opened. `vex:serial` works on macOS and throws `serial ports need Linux or macOS` on Windows, which has no termios. On Android all three try the device, and a phone without root throws the same no-access error as `vex:gpio`.
- CI tests I²C against the kernel's `i2c-stub` module (`tools/devsim.sh`) and serial ports through pseudo-terminals; SPI has encoding tests only.

### Microcontrollers (experimental)

`vex build --target rp2040` builds a program for the RP2040 of a Raspberry Pi Pico, with no operating system, as an ELF file (`app.elf`). This is an experiment: the target, the modules below and what runs there may change. `vex flash` copies the program to a board and `vex monitor` shows its console, as the last points below describe. The [design note](design/microcontrollers.md) has the measurements and what comes next.

`vex:rp2040` drives the chip's pins, timer alarms, ADC and PWM and reads its console, and `vex:mmio`, which it is written on, reads and writes any memory-mapped register and waits for any interrupt. Waiting for a button is an `await`, as with `vex:gpio` on a Raspberry Pi: the interrupt only records the edge and wakes the event loop, and the waiting task runs as usual, so it can allocate, print and await again.

```swift
import "vex:mmio"
import "vex:rp2040"

async fn main() {
    let led = rp2040.outputPin(25)                         // the Pico's LED
    let button = rp2040.inputPin(15, pull: .up)            // a button to ground
    for await _ in button.edges(.falling, debounceMs: 20) {
        led.toggle()
        println("pressed")                                 // to UART0, GP0 at 115200 baud
    }
}

async fn dimmer() {
    let lamp = rp2040.pwmPin(16, frequency: 1000.0)        // PWM slice 0, channel A
    let knob = rp2040.analogPin(26)                        // ADC channel 0
    let console = rp2040.Uart(number: 0)
    println("{rp2040.temperature():.1} C; type on, off or knob")
    for await line in console.lines() {                    // typed into `vex monitor`
        match line {
            "on" => lamp.setDuty(1.0)
            "off" => lamp.setDuty(0.0)
            _ => lamp.setDuty(knob.voltage() / 3.3)        // as the knob on GP26 is set
        }
    }
}

// Registers by address and interrupts by number, as the RP2040 datasheet
// lists them: alarm 2 of the timer, which rp2040.Alarm also drives.
async fn alarm(micros: int) {
    let timer = mmio.Register(address: 0x4005_4000)
    timer.offset(0x38).atomicSetBits(1 << 2)               // INTE: alarm 2
    let now = timer.offset(0x28).read()                    // TIMERAWL
    timer.offset(0x18).write(now + micros)                 // ALARM2, low 32 bits
    await mmio.Interrupt(number: 2).wait()                 // TIMER_IRQ_2
}
```

| Declaration | What it is for |
|---|---|
| `mmio.Register(address:)` | A 32-bit register at a fixed address, costing nothing over the `int` it wraps; `offset(bytes)` is the register that many bytes further |
| `reg.read()`, `reg.write(value)` | One volatile 32-bit load or store; values are 0 to `0xffff_ffff`, and a write keeps the low 32 bits, so `write(~0)` sets all |
| `reg.setBits(mask)`, `clearBits(mask)`, `toggleBits(mask)`, `hasBits(mask)` | Read, change and write back the bits of `mask`; whether all of them are set |
| `reg.readField(shift:, width:)`, `reg.writeField(value, shift:, width:)` | A field of `width` bits from bit `shift` |
| `reg.atomicSetBits(mask)`, `atomicClearBits(mask)`, `atomicToggleBits(mask)` | From `vex:rp2040`: one store to the RP2040's set, clear or xor alias of a peripheral register, as the Pico SDK's `hw_set_bits` |
| `mmio.Interrupt(number:)` | Peripheral interrupt `number` of the processor's NVIC: `enable()`, `disable()`, `isEnabled`, `clear()` |
| `await irq.wait()` | Enables the interrupt and waits until it fires, returning at once when it fired since the last wait; every waiting task wakes |
| `rp2040.outputPin(n)`, `rp2040.inputPin(n, pull: .none)` | GPIO `n`, 0 to 29, through SIO; `Pull` is `none`, `up` or `down` |
| `pin.read()`, `pin.write(high)`, `pin.toggle()` | The pin's level, and driving an output |
| `await pin.waitForEdge(.both, debounceMs: 0)`, `pin.edges(...)` | The next `Edge` (`rising` or `falling`), or a `Stream<Edge>` of them, from the pin's interrupt; with `debounceMs` the new level must last that long |
| `rp2040.Alarm(number:)`, `await alarm.sleep(micros:)` | Timer alarms 1 to 3, which wake a task after a number of microseconds; `rp2040.micros()` reads the timer |
| `rp2040.analogPin(n)`, `rp2040.AnalogPin(channel:)` | ADC input of pin `n`, 26 to 29 (channels 0 to 3); channel 4 is the temperature sensor |
| `adc.read()`, `adc.voltage()`, `rp2040.temperature()` | One conversion, 0 to 4095 for 0 to 3.3 V, taking 2 µs; the same in volts; the chip's temperature in degrees Celsius |
| `adc.samples(perSecond:)` | A `Stream<int>` of conversions at 733 to 500,000 a second, paced by the ADC and woken by its FIFO interrupt |
| `rp2040.pwmPin(n, frequency: 1000.0, duty: 0.0)` | Pin `n` driven by PWM slice `n / 2 % 8`, channel A or B (`slice()`, `channel()`), started at once |
| `pwm.setFrequency(hz)`, `pwm.setDuty(fraction)`, `frequency()`, `duty()`, `enable()`, `disable()`, `isEnabled()` | From about 7.5 Hz to 62.5 MHz, shared by both pins of a slice; the part of each cycle the pin is high, 0.0 to 1.0 |
| `rp2040.Uart(number: 0)` | UART0, the console that `println` writes to and `vex monitor` shows |
| `await uart.readByte()`, `await uart.read(max: 256)`, `await uart.readLine(echo: true)`, `uart.lines(echo: true)` | The next byte; the bytes that have arrived, at least one; the next line without its `\n`, `\r` or `\r\n`; a `Stream<string>` of lines |

- An interrupt handler is never Vex code: the collector isn't reentrant, so the handler, in C, acknowledges the interrupt, records it and returns. The RP2040's pin and alarm interrupts are acknowledged by the board, which keeps each pin's edges until code takes them. Any other interrupt is masked when it fires and unmasked by the next `wait`, so clear its cause, such as a timer's flag, before waiting again.
- `wait` remembers one firing: an interrupt that fires twice before the task runs is reported once.
- Interrupt 0 of the RP2040, TIMER_IRQ_0, belongs to the event loop, and alarm 0 with it; a number the board can't use stops the program with an error, and so does a register address that isn't a multiple of 4.
- `vex:mmio` and `vex:rp2040` build only for microcontrollers: another target stops with `vex:mmio can only be used on a microcontroller`, and `vex:rp2040` only for `--target rp2040`. `vex check` and the editor work on them anywhere.
- `read()` on an ADC input doesn't wait, since a conversion takes 2 µs; `samples` suits steady rates, and slower ones are a `read()` after each `await time.sleep`. Reading another input stops a stream of samples, and a reader that falls more than 4 samples behind loses some.
- The two pins of a PWM slice, such as GP24 and GP25 (slice 4), share its frequency, so setting it on one changes the other, keeping both duties. The slice counts up to the largest wrap that fits, so duties have up to 65,535 steps at low frequencies and fewer at high ones: at 5 MHz there are 25.
- UART0's interrupt keeps up to 256 received bytes until a task reads them. `readLine` writes back what is typed and handles backspace, since `vex monitor` doesn't show what you type itself; `echo: false` reads quietly, as for a machine at the other end. Only UART0 can be read so far.
- The heap is fixed when the program is built: `--heap 32k` (default 64k) of the RP2040's 264 KB of RAM, shared by the collector and the C library, with an 8 KB stack for `main` and 4 KB for each task taken from the heap. `vex build` prints the flash and RAM the program takes, and a heap that doesn't fit is a build error.
- Async functions, `await time.sleep`, generators, channels between tasks, closures, structs, enums, errors, maps, sets, `vex:json` and `vex:regex` work as elsewhere. Waiting tasks sleep the core until the timer's next alarm or an interrupt.
- There are no files, standard input (`input()`; read the console with `rp2040.Uart` instead), environment variables, other programs, threads or isolates, local time zones (`datetime.now()`), sockets or device modules. A program that uses one fails to build with a message naming the feature, such as `rp2040 has no operating system, so the program can't use files`.
- `vex:random` seeds from the RP2040's ring oscillator, which runs apart from the system clock, mixed with the timer; on `mps2-an385` from the host's clock.
- `println` and runtime errors go to UART0. A runtime error or a stack overflow prints its message and halts the core, since there is nothing to return to.
- Math functions such as `math.sin` and `math.sqrt` may differ from other systems in the last digit.
- `--target mps2-an385` builds the same runtime for the Cortex-M board QEMU emulates (`qemu-system-arm -M mps2-an385 -semihosting -kernel app.elf`), which tests use; it has `vex:mmio`, so tests drive its CMSDK timer and wait for its interrupt, its pins 0 and 1 are the board's LEDs (through `extern fn pinWrite(pin: int, on: bool) as "vx_board_gpio_write"` and its `_output` and `_read`), and it has no temperature sensor.
- The build needs clang, lld and compiler-rt's builtins for ARMv6-M, which few clang installations include: `tools/mcu-sysroot.sh <dir>` in the repository builds them, and `--sysroot <dir>` or `VEX_SYSROOT_ARMV6M` names the folder.
- `vex build --target rp2040 -o app.uf2` writes a UF2 file instead of an ELF file, the format the RP2040's boot loader takes over USB. `vex flash app.vx` builds one and copies it to a Pico in BOOTSEL mode (hold BOOTSEL while plugging it in; it shows up as a drive named `RPI-RP2`), which then restarts and runs the program; it also takes a `.uf2` or `.elf` file built before.
- `vex monitor` is a serial console for UART0, which a USB-to-serial adapter or a Raspberry Pi Debug Probe wired to GP0, GP1 and ground brings to the computer: it shows what the program prints and sends what you type, with Enter as a newline, until Ctrl-C or Ctrl-]. It finds the adapter when only one is plugged in, or takes `--port` and `--baud` (default 115200). `vex flash --monitor` opens the port before copying the program, so nothing printed at start is lost.

## Networking

`vex:net` opens TCP connections and listeners, UDP sockets, and TLS connections as a client or a server. Every call that waits is async: other tasks and timers keep running until the socket is ready, so one program can serve many clients without threads. Errors are a `net.NetError` enum.

```swift
import "vex:net"

async fn main() throws {
    let listener = try await net.listen("127.0.0.1", 8080)      // port 0 lets the system choose
    serve(listener)

    let s = try await net.connect("127.0.0.1", 8080, timeoutMs: 5000)
    try await s.writeString("hello\n")
    println(try await s.readLine() ?? "closed")                 // hello
    s.close()

    let tls = try await net.connectTls("example.com", 443)       // certificate and name checked
    try await tls.writeString("HEAD / HTTP/1.0\r\nHost: example.com\r\n\r\n")
    for await chunk in tls.incoming() {
        print(chunk.decodeUtf8() ?? "")
    }
}

async fn serve(listener: net.Listener) {
    for await client in listener.connections() {
        echo(client)                                             // each client in a task of its own
    }
}

async fn echo(client: net.Socket) {
    for await data in client.incoming() {
        try await client.write(data) catch {
            break
        }
    }
    client.close()
}
```

| Declaration | What it is for |
|---|---|
| `await net.connect(host, port, timeoutMs: 30000)` | A `Socket` connected to `host`, trying each of its addresses, IPv6 and IPv4, in the order the system prefers. `timeoutMs` covers resolving, connecting and the TLS handshake; 0 waits as long as the system does |
| `await net.connectTls(host, port, timeoutMs: 30000, serverName: nil, caFile: nil, verifyCertificate: true)` | The same over TLS 1.2 or later, checking that the certificate chains to a trusted root and is for `serverName`, which defaults to `host` |
| `await s.read(max: 65536)` | The bytes that have arrived, waiting for at least one; empty bytes once the other end has closed |
| `await s.readExactly(count)`, `await s.readLine()` | Exactly `count` bytes, throwing `endOfStream` when the connection ends first; the next line without its `\n` or `\r\n`, `nil` at the end |
| `s.incoming()` | A `Stream<Bytes>` of what arrives, ending when either end closes |
| `s.hasUnread()` | Whether a read has something to take now: bytes on the connection, bytes the socket or its TLS session already holds (such as those left after a `read(max:)` shorter than what came), or the end of the connection or its failure. `false` once the socket is closed. It reads nothing and doesn't wait, so a deadline on an answer can tell a silent peer from a task that hasn't read yet; part of a TLS record may count before a read can give any of it |
| `await s.write(data)`, `await s.writeString(text)` | Sends everything, waiting while the connection can't take more, so a slow reader slows the writer instead of filling memory |
| `s.localAddress`, `s.remoteAddress`, `s.isOpen`, `s.close()` | The two ends as `net.Address`; closing, which sends a TLS close notice first |
| `await net.listen(host, port, backlog: 128)` | A `Listener` on `host`: `"127.0.0.1"` or `"localhost"` for this machine, `""` for every interface, IPv6 and IPv4 |
| `await net.listenTls(host, port, certificateFile:, keyFile: nil, backlog: 128)` | A `Listener` whose connections are TLS, serving the PEM certificate chain in `certificateFile`, leaf first, with the private key in `keyFile`; one file can hold both |
| `await l.accept()`, `l.connections()`, `l.address`, `l.close()` | The next connection; a `Stream<Socket>` of them for `for await`; the address, with the port chosen for port 0 |
| `await net.bind(host, port)` | A `UdpSocket` bound like a listener |
| `await u.send(data, to: address)`, `await u.receive(max: 65536)` | Sends one datagram; the next one as a `Datagram` with `data` and `from`, cut to `max` bytes |
| `await net.lookup(host)` | The numeric IPv4 and IPv6 addresses of a name |
| `net.Address(host:, port:)` | A host and port; prints as `127.0.0.1:80` or `[::1]:80` |

`NetError` has the cases `refused(address:)`, `timeout`, `dnsFailed(host:, reason:)`, `unreachable(address:, reason:)`, `reset`, `addressInUse(address:)`, `closed` (the socket was closed by this program), `endOfStream`, `tls(reason:)`, `certificate(reason:)` and `other(reason:)`; it prints as a sentence, such as `connection refused by 127.0.0.1:8080`.

- A read with its own deadline uses [`time.timeout`](#cancellation-and-timeouts): `try await time.timeout(s.read(), 1000)` is `nil` when nothing came in time, and the connection stays usable. Cancelling a task stops its pending reads and writes; nothing read is lost.
- Names that aren't numeric addresses resolve with the system's resolver on a thread of its own, so a slow DNS server doesn't stall the program. A connection is set to send small writes at once (`TCP_NODELAY`).
- A TLS listener's sockets run their handshake on their first read or write, in the task that serves them, so a client that connects and stays silent holds up only its own task, and a failed handshake throws `tls` there. A key may be PKCS #8 (`BEGIN PRIVATE KEY`), EC (`BEGIN EC PRIVATE KEY`) or RSA (`BEGIN RSA PRIVATE KEY`), unencrypted; files that can't be read, or hold no key, throw `tls` from `listenTls`.

```swift
let secure = try await net.listenTls("", 8443, certificateFile: "cert.pem", keyFile: "key.pem")
for await client in secure.connections() {
    echo(client)                                                 // the same code as for plain TCP
}
```

- `caFile` names a PEM file of certificates to trust besides the system's, such as a private CA's or a test's self-signed certificate. `verifyCertificate: false` accepts any certificate and any name, which suits tests only: anyone on the path can then read and change the traffic.
- TLS uses each system's own stack and trust store: OpenSSL 3's libssl on Linux (with the distribution's CA bundle, or `SSL_CERT_FILE`), Secure Transport on Apple systems and SChannel on Windows. Building a program that imports `vex:net` on Linux needs OpenSSL's development files (`apt install libssl-dev` or `dnf install openssl-devel`); the Linux SDKs bundle them.
- Closing a socket wakes every task waiting to read, write or accept on it, which then throws `closed`, even when the system hands the same descriptor to the next socket opened.
- **Limits.** Apple's Secure Transport and SChannel as used here negotiate TLS 1.2, OpenSSL up to TLS 1.3. Client certificates, on either side, and certificate pinning aren't offered yet, and a certificate for an IP address is checked on Linux and macOS but may be refused on Windows. A server's key isn't checked against its certificate until a handshake on macOS and Windows, where a wrong key makes every handshake fail; OpenSSL checks it in `listenTls`. On Windows SChannel can only use a key that the system stores, so `listenTls` imports the key into a key container of the user's, named `vex-net-...`, and deletes it once the listener and the connections it accepted are closed or collected; a program killed before then leaves it behind in the user's key store. A socket belongs to the isolate that opened it.
- On Linux a write to a connection the other end closed throws `reset` instead of ending the program with `SIGPIPE`: `vex:net` ignores that signal unless the program set its own handler.
- CI tests echo servers and clients, many clients at once, a transfer larger than the socket buffers, timeouts, UDP, closing a socket that another task waits on, TLS against a local server with a certificate made by the test, and a Vex TLS server, with EC and RSA keys, against Vex and Go clients, on Linux, macOS and Windows and under the GC stress mode and ThreadSanitizer.

### HTTP

`vex:http` is an HTTP/1.1 client on top of `vex:net`, for calling web APIs and downloading files. Responses come back whatever their status, as in Dart's `http` package and Go's `net/http`; only failing to get one throws an `http.HttpError`.

```swift
import "vex:fs"
import "vex:http"
import "vex:os"

struct Todo: Codable {
    id: int
    title: string
}

async fn main() throws {
    let r = try await http.get("https://api.example.com/todos/1")
    println(r.status, r.headers["content-type"], r.text())      // 200 application/json {...}
    let todo: Todo = try r.decode()
    println(todo.title)

    try await http.post("https://api.example.com/todos", body: r"""
        {"title": "write docs"}
        """, headers: ["Content-Type": "application/json"])

    let api = http.Client(timeoutMs: 10000, headers: ["Authorization": "Bearer {os.env("TOKEN") ?? ""}"])
    defer { api.close() }
    for id in 1..=3 {
        let t = try await api.get("https://api.example.com/todos/{id}")   // one connection, kept open
        println(try t.json().get("title")?.asString ?? "?")
    }

    let download = try await api.stream(http.Request(url: "https://example.com/big.iso"))
    for await piece in download.body {                         // Stream<Bytes>, as it arrives
        try fs.appendBytes("big.iso", piece)
    }
    if let e = download.error {
        println("download failed: {e}")
    }
}
```

| Declaration | What it is for |
|---|---|
| `await http.get(url, headers: [:])`, `http.head`, `http.delete` | Sends one request with a new client and gives the `Response` with its whole body |
| `await http.post(url, body: nil, bytes: nil, headers: [:])`, `http.put`, `http.patch` | The same with a body: text in `body`, sent as UTF-8 with `Content-Type: text/plain; charset=utf-8` unless `headers` sets one, or binary in `bytes` |
| `http.Client(timeoutMs: 30000, followRedirects: true, maxRedirects: 5, headers: [:], caFile: nil, verifyCertificate: true, decompress: true, maxDecompressedBytes: nil)` | A client that keeps connections open between requests. `headers` go with every request; `caFile` and `verifyCertificate` are passed to [`net.connectTls`](#networking); `decompress: false` turns off gzip; `maxDecompressedBytes` limits what a gzip body may decode to |
| `await c.send(request)`, `c.get(...)`, `c.post(...)` and the rest | Sends a request and gives the `Response` with its whole body, following redirects |
| `await c.stream(request)` | Gives a `StreamedResponse` once the header has come, with the body still to read |
| `c.close()`, `c.idleConnections` | Closes the idle connections, and later requests open new ones; how many are open now |
| `http.Request(method: "GET", url:, headers: [:], body: Bytes())` | A request for `send` and `stream` |
| `r.status`, `r.reason`, `r.headers`, `r.body`, `r.url`, `r.isSuccess`, `r.decompressed` | The status code and phrase, the header fields, the body as `Bytes`, the URL after redirects, whether the status is 2xx, and whether the body came gzipped and was decoded |
| `r.text()`, `r.json()`, `r.decode<T>()` | The body as UTF-8 text, bytes that aren't UTF-8 shown as U+FFFD; as a [`json.Json`](#json); as a Codable type, throwing `JsonError` |
| `h[name]`, `h.all(name)`, `h.contains(name)`, `h.entries`, `h.len` | Header fields, with names matched ignoring case: the value, repeated fields joined with `, `, or `nil`; each value apart, as for `Set-Cookie`; the fields as `(name, value)` in the order they came |
| `s.body`, `await s.read()`, `await s.toResponse()`, `s.close()`, `s.error` | A streamed body as a `Stream<Bytes>` for `for await`; the next piece, `nil` at the end; the rest as a `Response`; stopping early; why `body` ended early |
| `http.Url.parse(text)`, `u.resolve(reference)` | A URL's `scheme`, `host`, `port`, `path`, `query` and `fragment`, with `authority`, `target` and `queryParameters`; the URL a relative reference names, as a redirect's `Location` |
| `http.encodeComponent(s)`, `http.decodeComponent(s)`, `http.encodeQuery(map)` | Percent-encoding for a value in a path or query, leaving escapes already in it as they are; `decodeComponent` is `strings.percentDecode` giving `nil` when an escape is broken; a map as `a=1&b=two%20words`. `queryParameters` decodes as form data, with `+` as a space |

`HttpError` has the cases `invalidUrl(url:, reason:)`, `invalidRequest(reason:)` for a header with a line break or a method that isn't a token, `network(error:)` with the [`NetError`](#networking), `timeout`, `protocol(reason:)` for a malformed response, `tooManyRedirects(url:, limit:)`, and `decompression(error:)` with the [`CompressError`](#compression) of a gzip body that can't be decoded.

- **URLs.** Only `http` and `https`. Host names are lower-cased and IPv6 addresses go in brackets, `http://[::1]:8080/`. Spaces and other characters a URL can't hold are percent-encoded, escapes already there are kept, and `.` and `..` segments are applied. A user name or password in the URL throws `invalidUrl`; send an `Authorization` header instead. Names outside ASCII need their punycode form.
- **Connections.** A client keeps up to 4 idle connections for each scheme, host and port until `close`, and doesn't reuse one idle for more than a minute. Requests sent at once from several tasks each get a connection of their own. A kept connection is checked before it is used, and a GET, HEAD, PUT, DELETE or OPTIONS request is sent again on a new connection when the server closed the kept one first; a POST isn't, since the server might have acted on it. Responses that say `Connection: close`, HTTP/1.0 responses and bodies that end when the connection does aren't kept. The client sends `Host`, `User-Agent: vex-http/1` and `Content-Length`; a request's own `Host` and `User-Agent` replace those, and setting `Transfer-Encoding` throws `invalidRequest`.
- **Bodies.** A response body ends by its `Content-Length`, by chunked transfer encoding, whose trailer fields are read and dropped, or when the server closes the connection. HEAD requests and 204 and 304 responses have none, and interim 1xx responses are skipped. Request bodies are sent whole with a `Content-Length`.
- **Compression.** As Go's and Dart's clients do, a client sends `Accept-Encoding: gzip` and decodes a body that comes with `Content-Encoding: gzip`, using [`vex:compress`](#compression), whole or as it streams. The decoded response leaves `Content-Encoding` and `Content-Length` out of its headers, since they describe the bytes that came, and has `decompressed` set. A request that sets its own `Accept-Encoding` or a `Range`, a HEAD request, and every request of a client made with `decompress: false` ask for nothing, and get the body as the server sent it. A gzip body that is damaged or stops early throws `decompression(error:)`, or ends a stream with it in `s.error`. A gzip body has no size limit by default, as in Go and Dart; a client made with `maxDecompressedBytes:` throws `decompression(error: .tooLarge(limit:))` once a body would decode to more, so a small response can't inflate past it. Only gzip is asked for: `deflate` is ambiguous in practice, and Brotli and Zstandard would add a codec to every program that sends a request.
- **Redirects.** 301, 302, 303, 307 and 308 are followed up to `maxRedirects` times, as browsers follow them: 303 turns any method but HEAD into GET, and 301 and 302 turn POST into GET, each dropping the body; 307 and 308 send the same method and body again. `Authorization` and `Cookie` aren't sent to another scheme, host or port. A redirect without a `Location` is returned as it is, and so is every redirect with `followRedirects: false`.
- **Timeouts.** For `send` and the functions built on it, `timeoutMs` covers the whole request: connecting, TLS, redirects and reading the body. For `stream` it covers the time until the header has come, then each wait for more of the body. 0 waits as long as the system does. [`time.timeout`](#cancellation-and-timeouts) around a request works too, and closes its connection when the time runs out.
- **Streaming.** Reading a streamed body to its end gives the connection back to the client. Leaving the `for await` loop early, or `s.close()`, closes it instead. A stream function can't throw yet, so a body that fails partway ends `s.body` early and leaves the error in `s.error`; `s.read()` throws it.
- **Limits.** HTTP/2 and HTTP/3 aren't offered: the client speaks HTTP/1.1, which every server still accepts. Cookies aren't kept between requests, proxies aren't used, request bodies can't be streamed, and status lines and header fields are limited to 1 MB a response.
- CI tests the client against a server written in Vex in the test program (every method, bodies, Content-Length and chunked responses, interim responses, keep-alive, connections the server drops, redirects of each kind, streaming a 4 MB body, gzip in chunks and members, timeouts and malformed responses) and against Go's `net/http`, with gzip bodies whole, chunked, streamed, damaged and cut short, over HTTP, HTTPS with a certificate made for the test, and IPv6, on Linux, macOS and Windows and under GC stress and ThreadSanitizer.

### MQTT

`vex:mqtt` is an MQTT 3.1.1 client on top of `vex:net`, for boards that publish readings and take commands through a broker such as Mosquitto. It keeps the connection alive with pings and, when it is lost, opens it again, subscribes again and resends what the broker hadn't acknowledged.

```swift
import "vex:mqtt"
import "vex:os"

async fn main() throws {
    let client = mqtt.Client(
        host: "broker.local",
        tls: true,                               // port 8883 unless port: is given
        clientId: "kitchen-sensor",
        username: "sensor",
        password: os.env("MQTT_PASSWORD"),
        keepAlive: 30,
        cleanSession: false,
        will: mqtt.Message(topic: "kitchen/online", payload: "false".toBytes(), qos: 1, retain: true),
    )
    try await client.connect()
    try await client.subscribe("kitchen/commands/#", qos: 1)
    try await client.publish("kitchen/online", "true".toBytes(), qos: 1, retain: true)

    for await m in client.messages {             // Stream<mqtt.Message>
        println("{m.topic}: {m.payload.decodeUtf8() ?? ""}")
        if m.topic == "kitchen/commands/stop" {
            break
        }
    }
    await client.disconnect()
}
```

| Declaration | What it is for |
|---|---|
| `mqtt.Client(host:, port: nil, tls: false, clientId: "", username: nil, password: nil, keepAlive: 60, cleanSession: true, will: nil, caFile: nil, verifyCertificate: true, timeoutMs: 30000, reconnect: true)` | A client; nothing is sent until `connect`. `port` nil is 1883, or 8883 with `tls`; `caFile` and `verifyCertificate` are passed to [`net.connectTls`](#networking) |
| `await c.connect()` | Opens the connection and waits for the broker to accept it, within `timeoutMs`; `c.sessionPresent` tells whether the broker kept an earlier session |
| `await c.publish(topic, payload, qos: 0, retain: false)` | QoS 0 returns once the message is written; QoS 1 and 2 return when the broker has acknowledged it (PUBACK, or PUBREC, PUBREL and PUBCOMP) |
| `await c.subscribe(filter, qos: 0)`, `await c.unsubscribe(filter)` | Subscribes to a filter with the wildcards `+` (one level) and `#` (the rest), giving the QoS the broker granted; throws `rejected` when it refuses |
| `c.messages` | A `Stream<Message>` of what arrives, ending at `disconnect` or when the connection is lost for good |
| `c.status`, `c.isConnected` | A `Stream<Status>` of `connected`, `reconnecting(attempt:, error:)` and `disconnected`, ending at `disconnect`; changes before the first read of `status` aren't kept. `isConnected` tells whether the client is connected now |
| `await c.disconnect()` | Sends DISCONNECT, so the broker drops the will, and closes the connection |
| `mqtt.Message(topic:, payload:, qos: 0, retain: false)` | A message; received ones also have `duplicate`, set when the broker sent it before |
| `mqtt.topicMatches(filter, topic)` | Whether a filter matches a topic, as the broker decides it |
| `mqtt.Packet`, `p.encode()`, `mqtt.Packet.decode(bytes)` | The packets themselves, for bridges and test brokers: `decode` gives the packet and its length, `nil` while the bytes hold only part of it, and throws `protocol` for a malformed one |

`MqttError` has the cases `refused(code:)` (the CONNACK return code: 4 for a bad user name or password, 5 when not authorized), `rejected(filter:)`, `protocol(message:)` for a malformed packet or one the broker shouldn't send, `invalid(reason:)` for arguments that can't be sent, such as a topic with a wildcard or a QoS of 3, `network(error:)` with the [`NetError`](#networking), `timeout`, `connectionLost(reason:)` and `closed`, for a client that isn't connected.

- **Keep-alive.** When nothing was sent for `keepAlive` seconds the client sends PINGREQ, and counts the connection as lost when no PINGRESP comes within half that time. That time starts when the ping is written and stops while the system is suspended, and an answer that has arrived but isn't read yet, as after the program's thread stalled, counts: while bytes wait unread, the client gives it up to another half of the keep-alive to be read. 0 turns pings off.
- **Reconnects.** A lost connection is opened again after a delay that starts near 1 second and doubles up to 60, with jitter, until it works or `disconnect` is called; `status` shows each attempt. When the broker kept no session, the client subscribes again to every filter it holds. QoS 1 and 2 publishes the broker hadn't acknowledged are sent again, marked as duplicates, and `publish` and `subscribe` called during an outage wait for the connection. With `reconnect: false` a lost connection ends `messages`, and what waits throws `connectionLost`. The first `connect` doesn't retry: it throws.
- **Acknowledgements.** A received QoS 1 or 2 message is acknowledged once the reader takes it from `messages`, so a program that stops before gets it again from a broker that keeps its session. QoS 2 messages are given once, even when the broker sends them again. A QoS 0 message being written when the connection drops is lost, as QoS 0 allows.
- Waiting for an acknowledgement has no limit of its own; use [`time.timeout`](#cancellation-and-timeouts) around `publish` for one.
- Packet ids are chosen by the client, skipping those still in flight. Packets from the broker are checked as the specification asks, and a malformed one closes the connection, which then reconnects, rather than stopping the program.
- **Limits.** MQTT 5 (properties, reason codes, shared subscriptions), client certificates and WebSockets aren't built in yet. Messages are kept in memory only, so a program that restarts doesn't resend what it published before.
- CI tests the client against a small broker written in Vex in the test program (credentials, QoS 0, 1 and 2 both ways, retained messages, wills, keep-alive, reconnects, resends and malformed packets), the packet codec against the specification's layouts, TLS against a test broker with a certificate made for the test, and against Mosquitto where it is installed, as on Linux in CI. These run on Linux, macOS and Windows and under GC stress and ThreadSanitizer.

## Running programs

`vex:process` starts other programs from a list of arguments, never through a shell, so nothing needs quoting and nothing in an argument is run as a command. Reading what a program prints, writing to its input and waiting for it to exit are async: other tasks keep running meanwhile. Failures are a `process.ProcessError` enum.

```swift
import "vex:process"
import "vex:time"

async fn main() throws {
    let r = try await process.output(["git", "status", "--short"])
    print(r.stdout)                                           // the output as text
    println(r.status, r.success)                              // exit code 0 true

    let sort = try process.start(["sort"], stdin: .pipe, stdout: .pipe)
    try await sort.stdin.writeString("pear\napple\n")
    sort.stdin.close()                                        // sort answers once its input ends
    for await line in sort.stdout.lines() {
        println(line)                                         // apple, pear
    }
    let status = await sort.wait()

    let server = try process.start(["./server", "--port", "8080"], dir: "build", env: ["LOG": "debug"])
    if await time.timeout(server.wait(), 5000) == nil {
        server.kill()                                         // SIGTERM; server.kill(.kill) can't be caught
    }
}
```

| Declaration | What it is for |
|---|---|
| `process.start(args, dir: nil, env: [:], clearEnv: false, stdin: .inherit, stdout: .inherit, stderr: .inherit, pty: false)` | A running `Process`. `args[0]` is the program, looked up in the PATH folders unless it holds a `/`; `env` adds variables to this program's environment, or is the whole of it with `clearEnv: true`; `dir` is the folder it runs in; `pty: true` runs it on a pseudo-terminal (below) |
| `process.Stdio` | Where a stream goes: `.inherit` (shared with this program), `.pipe` (read or written through the `Process`) or `.discard` (`/dev/null`, `NUL` on Windows) |
| `await process.output(args, dir:, env:, clearEnv:, stdin: nil, timeoutMs: 0)` | Runs a program to its end with stdout and stderr piped and read at once, and gives an `Output`: `stdout` and `stderr` as text, `stdoutBytes` and `stderrBytes`, `status` and `success`. `stdin` is `Bytes` to write to its input; without it the program reads nothing. A program still running after `timeoutMs` is killed and `timeout` thrown |
| `p.pid`, `p.hasExited` | The process ID; whether it has exited |
| `await p.wait()` | How it ended, an `ExitStatus`, waiting for it to exit |
| `p.kill(signal: .term)` | Sends a `process.Signal`: `term`, `kill`, `interrupt`, `hangup`, `quit`, `user1` or `user2`. Does nothing once it has exited |
| `await p.stdout.read(max: 65536)`, `readLine()`, `readAll()`, `readText()` | What it printed, as for a [socket](#networking): empty bytes and `nil` at the end; everything up to the end |
| `p.stdout.incoming()`, `p.stdout.lines()` | A `Stream<Bytes>` of the output as it comes, and a `Stream<string>` of its lines; `p.stderr` has the same |
| `await p.stdin.write(data)`, `writeString(text)`, `close()` | Writes to its input, waiting while the pipe is full; closing gives it the end of its input |
| `ExitStatus` | `code`, the exit code, or 128 plus the signal's number for a program a signal stopped, as shells show it; `signal`, that number or `nil`; `success`; it prints as `exit code 1` or `killed by signal 9` |

`ProcessError` has the cases `notFound(program:)`, `permissionDenied(program:)`, `notPiped(stream:)` for a stream started without `.pipe`, `closed(stream:)` for a stream this program closed or a program that stopped reading its input, `timeout` and `other(reason:)`. A missing program or folder throws from `start`, not later.

- Every stream is `.inherit` by default for `start`, so a program prints where this one does. A piped output must be read, or the program stops once the pipe is full: `output` reads both at once for that reason, and code that pipes both streams itself reads them in tasks of their own, such as `let out = p.stdout.readAll()` before `await p.wait()`. Starting a program never waits for another isolate blocked in `input()`. A program that inherits stdin then reads the same input as that isolate, and each line goes to whichever reads first, so pipe or discard the child's stdin when another isolate reads input.
- A timeout around `wait`, or a read, uses [`time.timeout`](#cancellation-and-timeouts) and leaves the program running: kill it if it must stop. Cancelling a task stops its waits, not the program.
- When `env` sets `PATH`, the program is looked up in that one. A program still running when this one ends keeps running.
- Each child is waited for by a small thread of its own that reaps only that child, so `os.run`, other children and other isolates aren't disturbed. Children start with the default action for `SIGPIPE`, which `vex:net` and `vex:process` ignore in this program, so a write to a closed pipe throws `closed` here instead of stopping it.
- **Pseudo-terminals.** `process.start(args, pty: true)` gives the program a pseudo-terminal as its stdin, stdout and stderr, as `script` does, in place of the three `Stdio` settings. It sees a terminal (`isatty` is true, and it is the controlling terminal of a session of its own), so the C library and most tools flush each line instead of holding output back as they do for a pipe, and programs that ask for a terminal run. `p.stdout` reads what it prints to either stream, as it comes, and `p.stderr` throws `notPiped`; `p.stdin` writes its input, which it gets a line at a time. Echo is off, so input doesn't come back as output, and lines end in `\n` as printed rather than the terminal's `\r\n`; the program may change both, and the size is 80 by 24. `p.stdin.close()` sends the end-of-file character (Ctrl-D, twice after a line without a newline), so `cat` and `sed` finish; closing `stdout` drops the rest of the output, so `wait()` still returns, and closing both `stdin` and `stdout` hangs up the terminal, which stops a program that ignores its input with `SIGHUP`. Otherwise the terminal stays open until the program has exited, so one that closes its streams before it exits, as GNU `cat` does, isn't hung up on the way out. Output is read for the program at once and held until read, also after it exits, as a pipe holds it.
- **Windows.** Programs start with `CreateProcessW` and inherit only the three streams they are given. A name without `/` or `\` is looked up in the PATH folders, with `.exe` added when it has no extension; batch files (`.bat`, `.cmd`) throw `other`, since `cmd.exe` would read their arguments as commands, so start `cmd.exe` with `/c` for them. Arguments are quoted so the program's own parsing (`CommandLineToArgvW` and the C library's) gives them back as they are, spaces, quotes and backslashes included. Variable names in `env` match without case, as Windows compares them, so of two that differ only in case the program gets one, and `clearEnv: true` keeps `SystemRoot`, without which system libraries such as Winsock fail to load. Windows has no signals, so `kill` stops the program at once with every `Signal`, giving it no chance to clean up; its status reads as stopped by that signal, `code` 128 plus the signal's Linux number and `signal` that number, as on Linux. A program that crashes reads the same way, as stopped by the signal of its fault: an access violation or stack overflow as 11 (`SIGSEGV`), a failed read of a mapped file as 7 (`SIGBUS`), an illegal instruction as 4 (`SIGILL`), a division by zero or other arithmetic fault as 8 (`SIGFPE`), a fail-fast exit as 6 (`SIGABRT`), which is how `abort()` in Vex's toolchain (UCRT) reports, a breakpoint as 5 (`SIGTRAP`) and Ctrl-C as 2 (`SIGINT`). Each piped stream has a small thread that copies between the child's pipe and a loopback socket the event loop waits on.
- **Limits.** `pty: true` throws `other` on Windows, and `start` throws `other` on iOS, where apps can't start programs. Process groups and stdin from a file aren't offered yet.

**Signals.** `vex:os` lets a program catch the signals that ask it to stop, to save its work or close connections first. `os.onSignal(signal, handler)` runs `handler` each time the signal comes, in place of the default, which ends the program; `os.signals(signal)` gives them as a `Stream<os.Signal>` for `for await`:

```swift
import "vex:os"
import "vex:time"

async fn main() {
    os.onSignal(.interrupt) {               // Ctrl-C
        println("saving")
        save()
        os.exit(0)
    }
    await time.sleep(60_000)
}

async fn serve() {
    for await _ in os.signals(.terminate) { // kill, systemd, Docker
        server.close()
        break
    }
}
```

- `os.Signal` is `interrupt` (SIGINT, Ctrl-C), `terminate` (SIGTERM, which `kill`, service managers and container runtimes send) or `hangup` (SIGHUP, the terminal closing).
- Handlers run as tasks on the main isolate's event loop, never inside the system's signal handler, so they can print, write files and start async work like any other code. They run when the loop does: while the program awaits, or as soon as the code running now gives way, so a program busy in a loop that never awaits sees the signal once it awaits.
- With several handlers for one signal, every one runs, the newest first, each in its own task.
- Once a handler is registered for a signal, or `signals` is called for it, the signal no longer ends the program, which keeps running until it ends itself: by `os.exit`, or by `main` and its tasks finishing. A handler doesn't keep the program running; a task reading `signals` does. Signals without a handler keep their default.
- `signals` catches from the call on, and keeps catching after the loop is left; signals that come while nothing reads wait for the next read.
- Only the main isolate catches signals: calling either in another isolate stops the program with an error saying so, and so does calling them in a library, whose host app owns the process's signals. Programs for microcontrollers fail to build, as they have no signals.
- On Windows `interrupt` is Ctrl-C or Ctrl-Break in the console and `terminate` is closing the console window; Windows ends the program a few seconds after a close whatever the handler does, so it should be quick. `hangup` never comes on Windows.
- Children started with `vex:process` begin with the default for every signal; `p.kill(signal:)` sends one to a child.

## Local storage

Two standard modules keep data on the device: `vex:storage` for settings and small values by key, and `vex:sqlite` for structured data in an SQLite database. Both work in any program today, and apps will use them for their data.

### Key-value storage

`vex:storage` keeps strings, numbers, bools, `Bytes` and Codable values by key, as `UserDefaults` does in Swift, `DataStore` in Kotlin and `shared_preferences` in Dart. A store is a file in the app's data folder, and each write is on disk, whole, before it returns.

```swift
import "vex:storage"

struct Profile: Codable {
    name: string
    langs: [string]
}

fn main() throws {
    let prefs = try storage.Storage.open("settings")     // <app data>/settings.db
    defer { prefs.close() }

    try prefs.setString("name", "Ann")
    try prefs.setInt("launches", (try prefs.getInt("launches") ?? 0) + 1)
    try prefs.setBool("darkMode", true)
    try prefs.setValue("profile", Profile(name: "Ann", langs: ["vex"]))

    let name = try prefs.getString("name") ?? "guest"
    let profile: Profile? = try prefs.getValue("profile")
    println(name, profile, try prefs.keys())

    try prefs.transaction {                              // both or neither
        try prefs.remove("token")
        try prefs.setBool("signedIn", false)
    }
}
```

| Declaration | What it is for |
|---|---|
| `storage.Storage.open(name, directory: nil)` | Opens the store `<name>.db` in `directory`, or in `storage.dataDirectory()`, creating both when missing. A name is letters, digits, `.`, `_` and `-` |
| `s.getString(key)`, `getInt`, `getFloat`, `getBool`, `getBytes` | The value kept for `key`, or `nil` when there is none or it is another type; `getFloat` also reads ints |
| `s.setString(key, value)`, `setInt`, `setFloat`, `setBool`, `setBytes` | Keeps `value` for `key`, replacing what was there, whatever its type |
| `s.getValue<T>(key)`, `s.setValue(key, value)` | Any Codable value, kept as JSON. Strings, numbers and bools are kept as the typed setters keep them, so `getValue<int>` reads what `setInt` wrote, and the reverse |
| `s.contains(key)`, `s.remove(key)`, `s.keys()`, `s.clear()` | Whether a key has a value; removing one; every key, sorted; removing them all |
| `s.transaction { ... }` | Keeps the block's writes only if it returns; when it throws, none are kept and the error goes on. Many writes in one transaction are much faster |
| `s.name`, `s.path`, `s.close()` | The store's name and file; closing it now rather than when it is collected |
| `storage.dataDirectory()`, `storage.appName()` | The folder stores go in, and the app name that names it |

`StorageError` has the cases `invalidName(name:)`, `database(error:)` with the [`SqliteError`](#sqlite) behind a failure, such as a full disk or a folder that can't be created, and `decoding(key:, error:)` with the `JsonError` of a value that doesn't fit the type asked for. Every call can throw, so reads are written `try prefs.getString("name") ?? "guest"`.

- **The data folder.** Stores go in the app's folder of the system's place for app data: `~/Library/Application Support/<app>` on macOS and iOS (in the app's container), `$XDG_DATA_HOME/<app>` (`~/.local/share/<app>` when it isn't set) on Linux, and `%APPDATA%\<app>` on Windows. `<app>` is the package name of a project, or the file's name without `.vx` for a single file. `VEX_DATA_DIR` names another folder for every store, which tests use to keep to a temporary folder. On Android, an app's host is expected to set `VEX_DATA_DIR` to the app's files folder (`Context.getFilesDir()`) before Vex starts; without it an app falls back to the shell folders below, which it can't write to. A program started from a shell, as through adb, uses `$TMPDIR/<app>`, or `/data/local/tmp/<app>` when `TMPDIR` isn't set.
- **Durability.** A store is an SQLite database with one table, in WAL mode with `synchronous = FULL`. Each write, or each transaction, is saved to disk before it returns, so a crash or a power cut keeps either the old value or the new one, never part of one.
- **Sharing.** A store belongs to the isolate that opened it. Other isolates and programs may open the same store: each write waits for the others in turn, for up to 5 seconds. Tasks of one isolate share a store freely, since a call never waits in the middle.
- Keys are any strings. Values are read from disk on each call, which takes microseconds, so there is no cache to keep in step with other isolates.

### SQLite

`vex:sqlite` is SQLite 3.54.1 built into the program, so it works the same on every system with nothing to install. It runs SQL with bound parameters, gives rows with typed columns and decodes them into Codable structs, much like GRDB in Swift and sqflite in Dart.

```swift
import "vex:sqlite"

struct Todo: Codable {
    id: int
    title: string
    done: bool
    tags: [string] = []
}

fn main() throws {
    let db = try sqlite.Database.open("todos.db")       // created when missing
    defer { db.close() }

    try db.execute("""
        CREATE TABLE IF NOT EXISTS todos (
            id INTEGER PRIMARY KEY,
            title TEXT NOT NULL,
            done BOOLEAN NOT NULL DEFAULT 0,
            tags JSON NOT NULL DEFAULT '[]'
        );
        """)
    try db.execute("INSERT INTO todos (title, tags) VALUES (?, ?)", [.text("write docs"), .text("[\"work\"]")])
    println(db.lastInsertId)

    let insert = try db.prepare("INSERT INTO todos (title) VALUES (?)")
    defer { insert.close() }
    try db.transaction {
        for title in ["buy milk", "call Bo"] {
            try insert.run([.text(title)])
        }
    }

    for row in try db.query("SELECT id, title FROM todos WHERE done = ?", [sqlite.Value.boolean(false)]) {
        println(row.getInt("id"), row.getString("title"))
    }
    let todos: [Todo] = try db.fetchAll("SELECT * FROM todos ORDER BY id")
    let first: Todo? = try db.fetchOne("SELECT * FROM todos WHERE id = ?", [.integer(1)])
    println(todos.len, first?.tags)                     // 3 ["work"]
}
```

| Declaration | What it is for |
|---|---|
| `sqlite.Database.open(path, readOnly: false, busyTimeoutMs: 5000, maxWaitMs: nil)` | Opens a database file, creating it unless `readOnly`; a `file:` URI works too. `busyTimeoutMs` bounds how long a holder of the write turn among this program's own writers may make no progress (no statement run, SQLite not working for it, and its task neither running nor waiting for the CPU) before its waiters fail, which they notice within one to two timeouts. A holder that is only slow, as when the system lowers the app's priority, is waited for, so a long transaction shows up as latency for other writers rather than as errors. On Windows the runtime can't yet tell whether another thread's task is running, so a holder that computes between statements without running one counts as making no progress there, and its waiters fail after the busy timeout. A waiter also fails once its whole wait passes a cap, `maxWaitMs`, by default the larger of 4 times it and 30 seconds (0 or less is a misuse error); against another process it bounds the total wait, through SQLite's busy handler |
| `sqlite.Database.inMemory()` | A new, empty database in memory, gone when it closes |
| `db.execute(sql, params)` | Runs SQL and gives the rows it inserted, changed or deleted. Without parameters it may hold several statements separated by `;`, such as a schema |
| `db.query(sql, params)`, `db.queryOne(sql, params)` | Every row of a query, or the first, `nil` when there is none |
| `db.fetchAll<T>(sql, params)`, `db.fetchOne<T>(sql, params)` | The rows decoded into a Codable type, through `row.decode<T>()` |
| `db.prepare(sql)` | A `Statement` for one SQL statement, to run many times |
| `db.transaction { ... }` | Commits the block's changes when it returns and rolls them back when it throws, passing the error on. Inside another transaction it is a savepoint, so only its own changes roll back |
| `db.lastInsertId`, `db.changes`, `db.totalChanges`, `db.inTransaction`, `db.isOpen`, `db.path` | The rowid of the last insert; the rows the last statement changed, and all since opening; whether a transaction is open; whether the database is open; the path given to `open` |
| `db.close()` | Closes the connection now rather than when it is collected; its statements can't be used after it |
| `st.bind(params)`, `st.bindNamed(["name": value])` | Resets the statement and binds parameters, `?` in order or `:name`, `@name` and `$name` by name; those left out are `NULL` |
| `st.step()`, `st.run(params)`, `st.query(params)` | The next row, `nil` at the end; binding and running to the end, giving the rows changed; binding and giving every row |
| `st.reset()`, `st.close()`, `st.columns`, `st.parameterCount` | Resetting a statement read only partly, so it holds no lock; finalizing it now; the names of its columns; how many parameters it takes |
| `row["name"]`, `row.getInt(name)`, `getFloat`, `getBool`, `getString`, `getBytes` | A column as a `Value` (`.null` when there is no such column), or as a type, `nil` when it is `NULL`, missing or another type. `getFloat` reads integers, `getBool` is true for any integer but 0, and `getBytes` reads text as its UTF-8 |
| `row.columns`, `row.values`, `row.contains(name)` | The column names and values in the order of the query |
| `row.decode<T>()` | The row as a Codable type, each field from the column of its name |
| `sqlite.version()` | The version of SQLite built in |

Parameters and columns are a `Value`, SQLite's five storage classes: `.null`, `.integer(n)`, `.real(x)`, `.text(s)` and `.blob(bytes)`. SQLite keeps bools as 1 and 0, which `sqlite.Value.boolean(b)` gives. Text holding NUL characters and text that isn't UTF-8 come back whole, the latter as a `.blob`.

`SqliteError` has the cases `cantOpen(message:)`, `busy(message:)` when one writer of this program held the write turn without progress past the busy timeout, the whole wait passed the cap, or another process held the lock past the timeout, `constraint(message:)` for a failed `UNIQUE`, `NOT NULL`, `CHECK` or foreign key, `readOnly(message:)`, `misuse(message:)`, such as two statements given to `prepare`, `closed` for a database or statement used after `close()`, `decoding(error:)` with the `JsonError` of a row that doesn't fit its type, `aborted(reason:)`, which a transaction's block throws to roll back for a reason of its own, and `failed(code:, message:)` with SQLite's extended result code for the rest, such as a syntax error.

- **Decoding.** A row becomes a JSON object of its columns and decodes as [JSON](#json) does: missing columns take the field's default, and extra columns are ignored. An integer in a column declared `BOOLEAN` decodes as a bool, text in a column declared `JSON` as the JSON it holds, so it can fill a list or struct field, and a blob as `Bytes`.
- **Isolates and threads.** A `Database` belongs to the isolate that opened it and can't be sent to another, as for every C handle. Each isolate opens its own connection to the file, and SQLite locks the file between them and other programs; `PRAGMA journal_mode = WAL` lets readers go on while one connection writes. Calls run on the isolate's thread and return when SQLite is done; that suits the small queries apps make, while long ones belong on another isolate with `isolate.run`, which opens its own connection.
- **Tasks.** Tasks of one isolate can share a connection, since no call waits in the middle. A transaction's block can't `await`, so no other task runs inside it.
- **Releasing.** `close()` releases a database or statement at once; otherwise the collector does after it is unreachable. A database closed while its statements are still open stays open for them until they are released.
- **Built in.** SQLite's amalgamation is part of the standard library. The first build that imports `vex:sqlite` for a compiler and target compiles it, which takes a few seconds, and keeps the object in the build cache (`vex/build` in `~/Library/Caches` on macOS, `$XDG_CACHE_HOME` or `~/.cache` on Linux, and `%LocalAppData%` on Windows, or `VEX_BUILD_CACHE`); later builds link it at once. Objects no build has used for five days, such as those of an older compiler, go on their own, and `vex clean --build` empties the cache. Builds running at once, on the same project or different ones, share the cache safely: each object is compiled once and never changes once written, and the cache is only trimmed while no build is using it. It is built with FTS5 full-text search, the math functions and JSON, with foreign keys enforced by default and loadable extensions left out. Its functions stay private to the program's SQLite, so a project may link another SQLite of its own, as [examples/c/sqlite](../examples/c/sqlite) does to show C interop.
- CI tests both modules on Linux, macOS, Windows and 32-bit ARM, under GC stress, AddressSanitizer and ThreadSanitizer: every value type, decoding, statements, savepoints, errors, reopening files after closing them, and tasks and isolates writing to the same file at once.

## C functions

`extern fn` declares a function written in C. It has no body, and `as "name"` calls it under a different C name. It can be `pub`, so a module can wrap C code behind Vex names, the way `vex:math` does.

[Wrapping a C library](guides/c-interop.md) shows how these pieces fit together, step by step, in complete SQLite and libcurl wrappers.

```swift
extern fn strlen(s: string) -> int
extern fn getenv(name: string) -> string?
extern fn sqrt(x: float) -> float
extern fn next() -> int as "counter_next"

println(strlen("hello"), getenv("HOME") ?? "no home")
println(["a", "bb"].map(strlen))          // a C function is a value like any other
```

| Vex | C |
|---|---|
| `int` | `int64_t` (`long` on 64-bit systems, not `int`) |
| `float` | `double` |
| `bool` | `bool` |
| `string` | `const char *`, NUL-terminated and valid during the call: the string's own bytes when a NUL follows them, otherwise a copy. C must not change them |
| `string?` | `const char *` that may be `NULL` (`nil`) |
| `int8` ... `int64`, `uint8` ... `uint64` | `int8_t` ... `uint64_t`; `int` in Vex code |
| `float32`, `float64` | `float`, `double`; `float` in Vex code |
| an `extern type`, such as `Db` | a pointer; `Db?` may be `NULL` |
| `Pointer<int32>` and the like | `int32_t *`; `Pointer<int32>?` may be `NULL` (see C memory below) |
| `Pointer<Db>`, for an extern type `Db` | a pointer to a pointer, such as `sqlite3 **` |
| `Pointer<Pointer<uint8>>` and the like | a pointer to pointers, such as `char **` |
| `[string]`, as a parameter | `const char **`: an array of NUL-terminated strings followed by `NULL`, valid during the call. C must not change them |
| `Bytes`, `Bytes?` | a pointer to the bytes and their count, `uint8_t *` and `int64_t`: two C parameters, without a copy |
| an `extern struct` or `extern union`, such as `Point` | the C struct or union, by value |
| an `extern enum`, such as `Mode` | its raw value, an `int32_t` unless it names another C integer |
| `fn(...)` | a function pointer and its `void *` context: two C parameters |
| no result | `void` |

- A string result is copied into a Vex string, and `NULL` gives `nil` for `string?` (or `""` for `string`).
- No header is needed: the compiler writes the declaration from the Vex signature. It must match the C function, as in C itself. A C function that returns `int` must be declared without a result, or wrapped in C, since only the low 32 bits of the result are set.
- Well-known math functions such as `sqrt` and `sin` compile to the C compiler's built-ins, so they run as fast as in C.
- Extern functions can't be generic, throw, or be methods.
- Sized numbers convert at the call: an `int` passed as `int32` keeps its low 32 bits, as a C cast does. They can only be used in `extern fn` and `export fn` signatures and in fields of extern structs. Everywhere else, Vex has one `int` and one `float`.

**Variadic C functions.** A C function that takes `...`, such as `printf` or `open`, is declared with `...` after its last parameter, as in C. The arguments after the parameters may be `int`, `float`, `bool`, `string`, `string?`, extern types and pointers, and are passed with C's default argument promotions:

```swift
extern fn printf(format: string, ...) -> int32
extern fn open(path: string, flags: int32, ...) -> int32

printf("%s has %lld items, %.1f%% left\n", "cart", 3, 12.5)
let fd = open("log.txt", 0x41, 0o644)        // O_WRONLY | O_CREAT on Linux
```

| Vex | passed through `...` as |
|---|---|
| `int` | `long long`, so read it with `%lld` |
| `float` | `double` |
| `bool` | `int` |
| `string`, `string?` | `const char *`, as for parameters |
| an extern type, a `Pointer<T>` | a pointer |

- C can't check what it reads through `...`: the format or the count must match the arguments, as in C. A C function that reads an `int` gets the low 32 bits of an `int`, on every system Vex supports.
- A function with `...` needs at least one parameter before it, and can only be called, not used as a value.

**C pointer types.** `extern type` declares a type for pointers that C code owns, such as a `sqlite3 *` or a `UIView *`. Vex passes them around but never looks inside, so a `Db` can't be passed where a `View` is expected. `as "name"` gives the C name used when one is printed.

```swift
extern type Db as "sqlite3"
extern fn db_open(path: string) -> Db?       // NULL gives nil
extern fn db_close(db: Db)

if let db = db_open("app.db") {
    println(db)                              // <sqlite3 0x6000...>
    db_close(db)
}
```

Handles can be compared with `==` and kept in fields, lists and optionals. They can't be created in Vex.

**Releasing C resources.** `release "name"` after an extern type names the C function that frees one, such as `sqlite3_close`. Each value C gives Vex is then owned by Vex: the collector calls the function once the value is unreachable, and `close()` calls it at once, typically with `defer`:

```swift
extern type Db as "sqlite3" release "sqlite3_close"
extern fn sqlite3_open(path: string, db: Pointer<Db>) -> int32
extern fn sqlite3_changes(db: Db) -> int32

fn count(path: string) -> int {
    let out = Pointer<Db>(count: 1)         // C's sqlite3 **, for the out-parameter
    defer { out.free() }
    sqlite3_open(path, out)
    guard let db = out[0] else { return 0 }
    defer { db.close() }                    // released here, not at the next collection
    return sqlite3_changes(db)
}
```

- The release function is called exactly once for each pointer: by `close()`, or after the collection that finds the value unreachable, on the thread of the isolate that owns it. Closing a value again does nothing, and passing a closed value to C stops the program. A closed value prints as `<sqlite3 closed>`.
- When C gives back a pointer Vex already owns, as `sqlite3_db_handle(stmt)` does, it comes back as the same value, so it is never released twice.
- A released value stays alive during each C call it is passed to, even when nothing else refers to it.
- The release function takes the pointer and its result is ignored. It runs after a collection, so it must not call back into Vex.
- Values that may be released come from C only through `extern fn` results and `Pointer<Db>` out-parameters. They can't be fields of extern structs, callback parameters or results, or cross `export fn` signatures: declare a second extern type without `release` for pointers C keeps owning. Values left when the program ends aren't released, as in Go and Dart.

**C structs.** `extern struct` declares a struct laid out as in C, so its values can be passed to and returned from C functions. Only the order and types of the fields must match the C struct; the names are Vex's own.

```swift
// C: typedef struct { int32_t x, y; } Point;
//    typedef struct { Point origin, size; } Rect;
//    typedef struct { uint8_t rgba[4]; float weight; } Pixel;
extern struct Point {
    x: int32
    y: int32

    fn length2() -> int => x * x + y * y
}

extern struct Rect {
    origin: Point
    size: Point
}

extern struct Pixel {
    rgba: [4 of uint8]          // C's uint8_t rgba[4]
    weight: float32
}

extern fn rect_inset(r: Rect, by: int32) -> Rect

let r = Rect(size: Point(x: 10, y: 6))      // left-out fields are zero
let inner = rect_inset(r, 2)
println(inner)                  // Rect(origin: Point(x: 2, y: 2), size: Point(x: 6, y: 2))
println(inner.size == Point(x: 6, y: 2))    // true
let p = Pixel(rgba: [255, 128, 0, 255])
println(p.rgba[1])              // 128
```

- Fields can be `int`, `float`, `bool`, sized numbers such as `int32`, other extern structs, extern types (`Db` or `Db?`), pointers (`Pointer<int32>` or `Pointer<int32>?`) and fixed-size arrays, written `[4 of int32]` and nested as `[2 of [3 of int16]]`. They read as `int`, `float` and lists in Vex code, and sized numbers convert as in `extern fn` signatures.
- Every field starts at zero, `false`, `nil` or a zeroed struct when it is left out, as C zeroes a struct, except a field of an extern type or pointer that can't be `nil`.
- Values cross into C by copy, as C passes structs: changes C makes come back only in the struct it returns. In Vex code an extern struct is a struct like any other, shared rather than copied, with methods, `copy`, printing and its place in lists and optionals.
- Extern structs compare their fields with `==`. Listing `Hashable` makes them map keys.
- A list fills a fixed-size array the way a C initializer does: items past its length are left out, and missing ones are zero. An array read back from C is a new list.
- `export fn` and callbacks can take and return extern structs too. `Point?` can't cross into C, since a C struct has no `nil`.

**C enums, unions and bitfields.** `extern enum` declares a C enum: its cases are raw values that cross into C as integers, `int32` (C's `int`) unless the enum names another C integer type. `extern union` declares a C union, whose fields share their storage, and a field written `: 3` after its type is a C bitfield of that many bits.

```swift
// C: typedef enum { MODE_READ = 1, MODE_WRITE = 2, MODE_APPEND = 8 } Mode;
//    typedef union { int64_t i; double d; uint8_t bytes[8]; } Value;
//    typedef struct { Mode mode; Value value; uint32_t ready : 1, kind : 3; } Packet;
extern enum Mode {
    read = 1
    write = 2
    append = 8
}

extern union Value {
    i: int
    d: float
    bytes: [8 of uint8]
}

extern struct Packet {
    mode: Mode = .read
    value: Value
    ready: bool : 1
    kind: uint32 : 3
}

extern fn mode_next(m: Mode) -> Mode?      // nil when C gives no case's value

let v = Value()                 // a union starts at zero
v.i = 1
println(v.bytes[0])             // 1: the same bytes, read another way
let p = Packet(mode: .append, kind: 5)
p.value.d = 0.5
```

- An extern enum is an enum with `int` raw values, which count up from 0 as in C. Its cases can't carry values. A C value that is no case stops the program, unless the result is an optional such as `Mode?`, which gives `nil`.
- A union is created with all its fields zero, then one is set. Each field reads the shared bytes as its own type, and writing one changes the others. Unions take the same field types as extern structs, compare their bytes with `==` (and hash them when they list `Hashable`), and print every field. A field that is a struct or array reads as a copy, so assign the whole field to change it: `let q = v.p; q.x = 1; v.p = q`.
- A bitfield is a sized integer or `bool`, at most as wide as its type, and must have the type C declares, since Windows packs bitfields by type. Vex keeps the whole value; only its low bits reach C.

**C constants.** `extern const` declares a constant whose value comes from C when the program is built, such as a `#define`. `as "NAME"` reads it under another C name. It can be a number, sized number, `bool` or `string`, and is set when the program starts, so it can't appear in a pattern.

```swift
extern const EOF: int32                     // from <stdio.h>
extern const MAX_ITEMS: int                 // #define MAX_ITEMS 64 in native/config.h
extern const version: string as "SQLITE_VERSION"
```

The C standard headers are always included; others are listed in the project file's `[c]` section, by a path inside the project or a name the C compiler finds:

```toml
[c]
headers = ["native/config.h", "sqlite3.h"]
```

**C memory.** `Pointer<T>` points at memory C owns, such as a buffer a C library returns, holding numbers of one C type: `T` is a sized number such as `int32` or `uint8`, or `int` or `float`. Elements read and write as `int` or `float`, converting as a C cast does, and a NULL pointer comes back as `nil` for a `Pointer<T>?`. `T` can also be an extern type: a `Pointer<Db>` is C's `sqlite3 **`, whose elements read and write as `Db?`, for out-parameters. And `T` can be another pointer type: a `Pointer<Pointer<uint8>>` is C's `char **`, whose elements read and write as `Pointer<uint8>?`, for arrays of strings and string out-parameters.

```swift
extern fn squares(n: int32) -> Pointer<int32>      // C: int32_t *squares(int32_t n);
extern fn total(p: Pointer<int32>, n: int32) -> int
extern fn checksum(data: Bytes) -> int             // C: int64_t checksum(const uint8_t *data, int64_t len);

let p = squares(5)
p[2] = 40
println(p[4], p.offset(3)[0], total(p, 5))        // offset(n) moves n elements on

let out = Pointer<float32>(count: 3)               // zeroed C memory, freed by hand
out[0] = 1.5
out.free()

println(checksum(Bytes([1, 2, 3])))               // Bytes go as a pointer and a length

// C: int join(const char **items, const char *sep, char **out);
extern fn join(items: [string], sep: string, out: Pointer<Pointer<uint8>>) -> int32

let joined = Pointer<Pointer<uint8>>(count: 1)     // C's char *, for the out-parameter
join(["a", "b"], "+", joined)                      // [string] goes as a NULL-terminated array
if let p = joined[0] {
    println(p.copyString())                         // a+b
    p.free()
}
joined.free()
```

| Member | Gives |
|---|---|
| `p[i]`, `p[i] = x` | Element `i`, as `int` or `float` |
| `p.offset(n)` | A pointer `n` elements further on (or back, for a negative `n`) |
| `Pointer<T>(count: n)` | `n` zeroed elements from `calloc`, which `p.free()` gives back |
| `p.free()` | Gives the memory back with C's `free` |
| `p.copyString()` | For `Pointer<int8>` and `Pointer<uint8>`: a copy of the NUL-terminated C string there; NULL gives `""` |
| `p.borrowString()` | The same string read where it is, without a copy |
| `p.copyBytes(n)` | For `Pointer<int8>` and `Pointer<uint8>`: `Bytes` holding a copy of `n` bytes |

- Pointers are unsafe: Vex can't tell how far C memory reaches or how long it lives, so an index past the end or a pointer used after its memory is freed does what it does in C. Keep them inside small wrappers that know the sizes.
- `Bytes` passed to C are the bytes themselves, so C can fill them in place, as `read` does. The collector never moves objects and the call keeps them alive, so nothing is copied; C must not keep the pointer after the call returns, and the `Bytes` must not grow or shrink during it.
- A string passed to C points at the string's own bytes whenever a NUL follows them, as it does for literals in optimized builds and for most strings the program makes; otherwise it is copied. C must treat it as `const char *`.
- A string a C function returns as `string` is copied. To adopt a string C allocated with `malloc`, return a `Pointer<uint8>`, take `copyString()` and `free()` the pointer. A Vex string can't hold on to C memory, so even with a release function a C string is copied once. `borrowString()` makes no copy, so C must keep those bytes unchanged for as long as the string is used: use it for constant strings, such as a library's version.
- A `[string]` argument becomes an array of C strings made for the call, followed by `NULL`, so C functions that read until `NULL` (as `execv` does) and those that take a count beside it both work: pass `items.len` for the count. Each string is passed as a `string` parameter is, without a copy when it can be. C must not keep the array or the strings after the call returns.
- Pointers can be compared with `==`, kept in fields (of extern structs too), lists and optionals, and passed through `...`. They can't be sent to other isolates.

**Callbacks.** A `fn(...)` parameter passes a Vex closure to C as two C parameters: a function pointer that takes a `void *` context first, then the context. Callback parameters may be `int`, `float`, `bool`, `string`, `string?`, sized numbers such as `int32`, extern types, extern structs and enums, pointers and `Bytes`, using the C types in the table above; `Bytes` and `Bytes?` arrive as a pointer and a count and are copied, so the callback may keep them. The result may be `int`, `float`, `bool`, a sized number, an extern type, struct or enum, or a pointer. Sized numbers convert as in `extern fn` signatures, so the closure takes and returns `int` and `float`: a `fn(int32) -> int32` parameter takes `fn(n: int) -> int`.

```swift
// C: void on_tap(void *view, void (*cb)(void *ctx, int64_t count), void *ctx);
extern fn on_tap(view: View, handler: fn(int))
// C: void on_packet(void (*cb)(void *ctx, Header h, const uint8_t *data, int64_t len), void *ctx);
extern fn on_packet(handler: fn(Header, Bytes))
// C: int busy_handler(int (*cb)(void *ctx, int tries), void *ctx);
extern fn busy_handler(cb: fn(int32) -> int32) -> int32

var taps = 0
on_tap(button, fn(n: int) { taps = taps + n })
busy_handler(fn(tries: int) -> int { return if tries < 3 { 1 } else { 0 } })
```

The function C calls is declared with Vex's own copy of each extern struct, `void *` for extern types, the raw type of extern enums (`int32_t` unless declared otherwise) and `uint8_t` where C has `char`, as in `Pointer<Pointer<uint8>>` for `char **`, so clang's `-fsanitize=function` reports calls to callbacks that take them: build that C code without it, or mark the calling function `__attribute__((no_sanitize("function")))`.

C may keep the context and call it later. The closure stays alive until C passes the context to `vex_release`, which it declares as `void vex_release(void *ctx);`. A `fn(...)` callback must be called on the thread that runs the Vex isolate that passed it; a call from another thread stops the program with a message.

**Callbacks from other threads.** A parameter written `async fn(...)` takes a callback that C may call from any thread, such as a worker thread or a network library's own. Each call copies what C passed (strings and `Bytes` included) and is queued onto the event loop of the isolate that passed the closure, where it runs as a task, so the closure can `await` and use the isolate's variables as usual. C gets control back at once, so these callbacks return nothing.

```swift
// C: void download(const char *url, void (*progress)(void *ctx, int64_t done, const char *note), void *ctx);
extern fn download(url: string, progress: async fn(int, string))

fn main() {
    var last = 0
    download("https://example.com/big.zip", fn(done: int, note: string) {
        last = done
        println("{done}% {note}")
    })
}                                           // waits here until C releases the callback
```

- While C holds an `async fn` callback, the event loop keeps running and waiting for its calls, even after `main` returns. It stops waiting once C passes the context to `vex_release`, which it may call from any thread, after its last call.
- Calls run in the order they arrive. A call made while the isolate is busy, even inside the C function it was passed to, waits until the isolate returns to its event loop.
- Platform code with its own run loop picks the calls up through `vex_poll`, like timers.

**Thread-stack calls.** Each task runs on a stack of its own, which C code can't tell from the thread's. Most C doesn't care, but some checks the stack pointer against the thread's stack bounds: Android's runtime does on every JNI call into Java, and stops the app with a stack overflow when the call comes from a task. `@threadStack` before an `extern fn` makes calls from a task move to the thread's own stack for the duration of the call, as Go's runtime does for its system calls:

```swift
// C: void ui_set_text(void *view, const char *text);   calls Java through JNI
@threadStack
extern fn setText(view: View, text: string) as "ui_set_text"
```

- A call from the program's own stack, plain `main` and what it calls, is made directly, and so is one from code that is already on the thread's stack. From a task it costs about 4 ns more than a plain call on an Apple M3.
- The key `thread-stack = true` in a package's `[c]` section, or in a section for a system or target such as `[c.android]`, marks every extern function of the package's modules. On Android it defaults to on for a package or project with C code for Android, a `[c.android]` or `[c.android-<arch>]` section, since that is the C that calls JNI; `thread-stack = false` turns it off. Elsewhere it is off unless set. The most specific section wins, then `[c]`.
- Callbacks C makes during the call run on the thread's stack too, as do `export fn`s it calls. They can do anything a plain function does, call other C functions included, but can't wait: a callback that starts a task, awaits through `run`, or switches tasks in any other way stops the program with `error: a callback C called during a thread-stack call tried to await or start a task; such callbacks must finish without suspending`. An `async fn` callback is queued as usual, so it may.
- Extern functions that take `...` can't be `@threadStack`, and a package's `thread-stack` key leaves them out: call them from a C function with fixed parameters instead.
- The collector scans the task's stack and the thread's during the call, so values passed to C stay alive. On Windows, where switching to a task gives the thread the task's stack bounds, the call also gives the thread its own bounds back. Programs for microcontrollers make the calls directly.

**Exported functions.** `export fn` makes a top-level function callable from C under its own name, with the C types from the table above. C code declares it itself, e.g. `int64_t vex_frame(double t);`.

```swift
export fn vex_frame(t: float) -> int {
    render(t)
    return 0
}
```

Exported functions can't be generic or throw, and can't return strings yet. C can call them while the Vex program runs: from code that Vex called, or from a callback. In a library, the first call starts the program if the host hasn't (see below). A call from a thread that doesn't run Vex stops the program with a message.

**Libraries for a host app.** `vex build --archive` writes a static library (`libapp.a`) and `vex build --shared` a shared one (`libapp.dylib`, `libapp.so` or `app.dll`), each with a C header (`app.h`) declaring the runtime's entry points and the program's `export fn`s, so an iOS or Android app, or any C program, can embed Vex code. A library has no C `main`; its host calls:

```c
void vex_start(void);    // once, on the thread that runs Vex code from then on
int64_t vex_poll(void);  // from the host's run loop, as often as it asks
void vex_stop(void);     // optionally, to end the program before unloading or restarting it
bool vex_is_running(void);  // whether the program runs, from any thread

int64_t vex_poll_until(int64_t deadline_ns);  // vex_poll within a frame's time
int64_t vex_now_ns(void);                     // the clock that deadline is on
int vex_collect_idle(int64_t deadline_ns);    // collect between frames, if it fits
```

- `vex_start` prepares the runtime on the calling thread, runs the program's `main` and returns. Tasks, timers and callbacks that `main` left pending run in the host's later calls of `vex_poll`, which returns the milliseconds until the next timer, or -1 when nothing is pending.
- A host that never calls `vex_start` can leave it to the library: the first call of an `export fn` starts the runtime on its thread and runs `main`, exactly as `vex_start` would, then makes the call. So a native app that shows one Vex screen just calls into it, from the main thread, when the screen first appears. From then on everything is as after `vex_start`: that thread runs Vex, the host calls `vex_poll` there, and a call from another thread stops the program with the usual message. The check costs one test of a thread-local value per call, the one every call already made. A lazy start binds the runtime to the thread of that first call, so a host whose first call may come from a worker, render or audio thread calls `vex_start` on its main thread first. A thread whose first call comes while another thread's is still starting the program stops it with `error: <fn> was called while the program is starting on another thread`. `vex_poll` and the other entry points don't start the program, and calling `vex_start` once it runs, lazily or not, is an error, as calling it twice is. Only the first start of a loaded library is lazy: after `vex_stop`, calling an `export fn` stops the process with `error: <fn> was called after vex_stop ended the program`, as before, rather than running `main` again, so a stray callback into a build hot reload replaced can't restart it; the host calls `vex_start` to start it again. `vex_is_running()` tells whether it runs, from any thread.
- A process runs one Vex runtime. Each library exports `vex_is_running`, and `vex_start`, or the call that starts the program lazily, looks for it in the other libraries loaded in the process (`dyld` on macOS and iOS, `dl_iterate_phdr` on Linux and Android, the module list on Windows); if another Vex runtime runs, it stops with `error: the Vex library <this one> can't start, since the Vex library <the other> already runs in this process`, naming both files, rather than keeping a second heap, event loop and set of globals. One that was stopped with `vex_stop` doesn't count, so hot reload, which stops one build and loads the next from another file, works as before; so do several libraries that run one after another. Two static libraries can't be linked into one program at all: the linker stops with duplicate symbols such as `vex_start`, naming both archives. Build the Vex code an app uses into one library instead, with its packages as dependencies. A library linked into the app's executable is found only where the executable exports its symbols, as it does on Apple systems; on Linux and Windows a shared library that starts after it can't see it, while the executable still finds a shared library that started first. Known limits: two different libraries that start at the same instant, on two threads, can both pass the check, and on Android a library loaded into another linker namespace, such as one a separate class loader loads, is hidden from the search.
- An `async fn main()` runs as the first task until it first waits, and `vex_poll` runs the rest. An error it throws stops the program, from `vex_start` or from the `vex_poll` that finds it.
- The collector scans the whole stack of the thread that called `vex_start`, so `export fn`s and callbacks may be entered from any depth of the host's frames, deeper or shallower than the call of `vex_start`.
- `vex_poll_until(deadline_ns)` is `vex_poll` for a host that runs Vex once a frame, so a burst of ready tasks can't overrun the frame (4.2 ms at 120 Hz). It runs ready tasks, due timers, ready sockets and descriptors, and results from isolates and C threads until nothing more is ready or `vex_now_ns()` reaches the deadline, then returns 0 while work is left, so the host polls again next frame, and otherwise what `vex_poll` returns. The deadline is checked between tasks: a task can't be interrupted, so a call overruns by at most the rest of the task running then, up to its next `await`. At least one task runs per call, even with a deadline already past. Tasks left over keep their order, timers that came due queue their tasks behind them, and sockets are checked at the start of each call, so a long backlog delays neither. The collector isn't incremental: a collection runs within the task whose allocation starts it and counts towards that task's time, as with `vex_poll`.
- `vex_now_ns()` returns nanoseconds from a fixed point in the past on the clock deadlines use: `CLOCK_MONOTONIC` on macOS, iOS, Linux and Android, where it matches Java's `System.nanoTime()` and so Choreographer's frame times, and the performance counter on Windows. It may be called from any thread, before `vex_start` too. On iOS, a `CADisplayLink` callback passes `vex_now_ns() + (int64_t)((link.targetTimestamp - CACurrentMediaTime()) * 1e9)` less a margin for drawing, since Core Animation's clock stops while the device sleeps and this one doesn't. While work is left, `vex_wake_fd`'s descriptor stays readable, so a host that sleeps on it is called again too.
- `int vex_collect_idle(int64_t deadline_ns)` lets a host move the collector's pause out of its frames: called when a frame's work is done, with the time the next frame starts on `vex_now_ns()`'s clock, it collects only when enough was allocated since the last collection (half of what starts the next one) and the pause is predicted to end before the deadline, and returns 1 if it collected, else 0. It is `runtime.collectIdle` for C (see `vex:runtime` in [Modules](#modules)). A collection sets the next trigger from the heap it leaves, so collecting in idle time pushes the collection an allocation would start further out. Call it on the thread that called `vex_start`, as `vex_poll` is; from another thread, or before `vex_start`, it stops the program with a message.
- Calling `vex_poll` before `vex_start`, or an `export fn` or `vex_poll` from another thread, stops the program with a message that names the function. Other threads reach Vex through `async fn` callbacks, as above.
- A library leaves the host's signal handlers alone, so running out of stack is reported by the host's crash handling rather than by Vex.
- Instead of calling `vex_poll` on a timer, a host can sleep on `int vex_wake_fd(void)`, a descriptor that becomes readable whenever `vex_poll` has work that didn't come from the host's thread: a timer coming due, an isolate's result, a channel message, a call of an `async fn` callback from a C thread, or a socket or other descriptor a task waits for. iOS and macOS apps watch it with a `dispatch_source` read source on the main queue (`DISPATCH_SOURCE_TYPE_READ`; a `CFFileDescriptor` never fires for a kqueue), Android with `ALooper_addFd`, other hosts with `poll`; `vex_poll` drains it. Once a host has asked for it, `vex_poll` returns -1 rather than a short wait while only the descriptor can bring work. It is a kqueue on Apple systems and an epoll descriptor on Linux and Android; on Windows it is -1.
- `vex_stop` ends the program, so the host can unload a shared library with `dlclose` or call `vex_start` again, as hot reload does. It stops every isolate at its next wait (a blocking `receiveSync` returns nil) and joins its thread, drops pending tasks and timers, closes `vex_wake_fd`'s descriptor and frees the heap, channels and the runtime's own memory; a C pointer a value still owns is released, as when the value is collected. The next `vex_start` builds the variables and constants afresh and runs `main` again. Call it on the thread that called `vex_start`, outside any call into Vex: from an `export fn`, a callback or anything else Vex called, it stops the program with an error. An isolate busy in a loop that never waits holds `vex_stop` up until it does. C must no longer call callbacks it was given or post to `async fn` callbacks once `vex_stop` begins, and a library that started a DNS lookup or a child process, which wait on threads of their own, is unloaded only once those have finished.
- A static library holds one object with the runtime and the program's C sources; `vex build` prints the libraries and frameworks the host links with it, such as `-lm`. Shared libraries are built for this system, macOS for either processor, iOS, Android, or Windows with LLVM-MinGW; static libraries for any `--target` with an operating system.
- **Windows.** A static library is for a host linked with [LLVM-MinGW](https://github.com/mstorsjo/llvm-mingw)'s clang, not with MSVC: `vex build --archive` writes `libapp.a`, or the name `-o` gives, such as `app.lib`, and prints `-lm -lbcrypt` among what the host links. MinGW's linker can't join objects into one, so the library holds one for the program and one for each C file, with the same symbols. The linker takes only the objects the host refers to, directly or through another, so C that runs on its own, such as a constructor in a file nothing calls, needs the whole library: `clang host.c -Wl,--whole-archive libapp.a -Wl,--no-whole-archive -lm -lbcrypt`.
- **iOS.** On a Mac with Xcode, `vex build --target ios-arm64 --archive` builds the library for iPhones and iPads, and `ios-sim-arm64` or `ios-sim-x64` for the iOS Simulator on Apple silicon or Intel Macs, each with Xcode's SDK for it (found with `xcrun`) and its clang target, such as `arm64-apple-ios18.0-simulator`. Add the library, its header and the frameworks `vex build` prints to the Xcode project, call `vex_start` once the app has launched and register `vex_wake_fd` with the main run loop. `--min-os 17.0` sets the deployment target to match the app's; without it the library runs on iOS 18 and later, the current and the previous iOS major release. An iOS app is built and launched by Xcode, so `vex build --target ios-arm64` without `--archive` or `--shared` is an error, as is `vex run --target ios-arm64`.
- **XCFrameworks.** `vex build --archive --xcframework` (or `--shared --xcframework`) builds the library for every Apple slice and joins them with `xcodebuild -create-xcframework` into `<name>.xcframework`, which an app or a Swift package adds as one dependency: `ios-arm64` for devices, `ios-sim-arm64` and `ios-sim-x64` joined with `lipo` into the simulator slice, and `macos-arm64` and `macos-x64` into the Mac slice. `--target` narrows that to a comma-separated list of those targets, such as `--target ios-arm64,ios-sim-arm64` for an iOS-only app on Apple silicon Macs. `--min-os 17.0` sets the iOS slices' deployment target (18.0 without it), and `--min-os ios=17.0,macos=14.0` sets the Mac slices' too, which otherwise run on macOS 13 and later rather than only on the Mac that built them; a plain version with no iOS slice is an error that shows the `macos=` form. Each slice has `Headers/<module>/<name>.h` and a `module.modulemap` beside it, where `<module>` is the name with each character that can't be in an identifier replaced by `_` (`my_app` for `my-app`), so Swift says `import <module>` and C includes `<module>/<name>.h`; the folder of its own keeps the module maps of several xcframeworks in one app apart. Every slice's header is built and compared, and the build stops if they differ, since the xcframework has one. `-o` names the xcframework (`.xcframework` is added when missing, and a name ending in `/` is a folder to put `<name>.xcframework` in); an existing one is replaced. The slices compile in parallel. For a static library, `vex build` prints the link flags, as for `--archive`. It needs a Mac with Xcode. iOS apps can't start other programs: `os.run`, `os.output` and `process.start` throw there.
- **Android.** Android support is a [preview](design/android-preview.md): arm64 is device-tested, armv7 and x64 are build-tested. `vex build --target android-arm64 --shared` builds `lib<name>.so` for phones and tablets (the `arm64-v8a` ABI), `android-armv7` for older 32-bit ones (`armeabi-v7a`) and `android-x64` for the emulator on an Intel machine (`x86_64`); put each in the app's `jniLibs/<abi>` folder and load it with `System.loadLibrary("<name>")`. `--archive` builds `lib<name>.a` for an app whose own JNI library links it, and prints `-llog` among the libraries it needs. They are built by the clang of the Android NDK, found through `$ANDROID_NDK_HOME`, then `$ANDROID_NDK_ROOT`, then the newest stable version (a beta or release candidate only when there is no stable one) in the `ndk` folder of the SDK `$ANDROID_HOME` (or `$ANDROID_SDK_ROOT`) names, then of the one Android Studio installs (`~/Library/Android/sdk` on macOS, `~/Android/Sdk` on Linux, `%LOCALAPPDATA%\Android\Sdk` on Windows); without one the build says where it looked, and an NDK without clang is reported as incomplete. Setting `ANDROID_NDK_HOME` pins one version. `--min-os 24` sets the API level the code is built for, as the target triple `aarch64-linux-android24`, so it matches the app's `minSdk`; without it the level is the `android-min` of the app's `[platforms]` and its packages', else 26 (Android 8.0). Shared libraries use 16 KB pages, which Android 15 devices may have and Google Play requires, and keep the general TLS model a library loaded with `dlopen` needs. A debug build (`--debug`) keeps its symbols and debug information; other builds are stripped, as the app's packaging would strip them anyway. An app's standard output and error go nowhere, so a library sends them to logcat when `vex_start` runs, a line at a time, tagged with the package name, the `name` in package.toml, or without a project the output's file name without `lib` and the extension (`demo` for `libdemo.so`): standard output as info messages, standard error, where runtime errors go, as errors (`adb logcat -s <tag>` shows them). Extern functions of packages with C for Android run on the thread's stack when called from a task, which JNI calls need (see [thread-stack calls](#c-functions)). This applies to release builds too, except those of `vex build --gradle`. A program built without `--shared` or `--archive` runs from `adb shell` and keeps its output; `vex test --target android-arm64` does that for tests (see [Tests](#tests)). `os.target` is `.android`. The NDK has no TLS or cryptography library, so `vex:net` (and with it `vex:http`) and `vex:crypto` link OpenSSL's static libraries, which the SDK has for each Android target in `toolchain/sysroots/android-arm64` (`android-armv7`, `android-x64`); `--sysroot` or `VEX_SYSROOT_ANDROID_ARM64` names another folder, such as one `tools/android-openssl.sh android-arm64 <dir>` builds, and without one such a program doesn't build. TLS trusts the system's certificates, those of the Conscrypt module (`/apex/com.android.conscrypt/cacerts`) or else `/system/etc/security/cacerts`, read once per process, needs TLS 1.2 or later, sends the host name (SNI) and checks the certificate is for it. An `--archive` build prints the paths of both libraries among those the app's linker needs.
- **Gradle task.** `vex build --gradle [project folder] -o <jniLibs folder> --abis arm64-v8a,x86_64 --min-os <minSdk> --build-type <name>` is meant for a task of an Android app's Gradle build, once per variant. It builds `lib<name>.so` for each ABI (`arm64-v8a`, `armeabi-v7a` and `x86_64`, all three when `--abis` isn't given) into `<jniLibs folder>/<abi>`, for the API level `--min-os` gives, the variant's `minSdk` (default: the app's `android-min`, else 26). A build type whose name contains `debug` builds as `--debug` does; others are release builds. Release builds leave standard output and error alone, so a store build doesn't write to logcat, unless the app's `[app]` table has `release-logs = true`; debug builds always send them to logcat. `--lib-name` names the library in place of the package name, for a framework whose activity loads a fixed name. Libraries are rewritten only when they change, and those of ABIs no longer asked for are removed. The project is the folder named, else the nearest one with a `package.toml` at or above the current folder. Gradle runs it without `VEX_EXTENSION`, and it is never handed to an [extension](design/sdk.md#claimed-projects). The interface a framework's Gradle plugin uses is in [the SDK design](design/sdk.md#the-gradle-build).
- **Xcode build phase.** `vex build --xcode [project folder]` is meant for a Run Script build phase of an app's own Xcode project, so the phase is one line that never changes: `"$VEX_ROOT/bin/vex" build --xcode`. It reads what to build from Xcode's environment: `PLATFORM_NAME` (`iphoneos`, `iphonesimulator` or `macosx`), `ARCHS` (`arm64`, and `x86_64` for the simulator and the Mac), `CONFIGURATION`, the deployment target (`IPHONEOS_DEPLOYMENT_TARGET`, or `MACOSX_DEPLOYMENT_TARGET` for `macosx`) and `SRCROOT`. The project is the folder named, else the nearest folder with a `package.toml` at or above `SRCROOT`. It builds the library for each architecture, joins them with `lipo` into one `lib<name>.a`, and writes it with `<name>.h` and `Generated.xcconfig` into `Vex` in `SRCROOT` (normally `ios/Vex`; `<project>/ios/Vex` when `SRCROOT` isn't set or lies outside the project), with a `.gitignore` that keeps the folder out of git. `Generated.xcconfig` sets `VEX_ROOT` (the SDK folder holding `bin/vex`), `VEX_PROJECT`, `OTHER_LDFLAGS` (`$(inherited) -l<name>` and the libraries and frameworks the program needs), `LIBRARY_SEARCH_PATHS` and `HEADER_SEARCH_PATHS`, and the app's [version](#modules): `MARKETING_VERSION` (the version without its `+N`, or `--build-name`), `CURRENT_PROJECT_VERSION` (the build number, or `--build-number`) and `VEX_IOS_DEPLOYMENT_TARGET` (the iOS version the app and its packages resolve to, when any sets one). When Xcode's `IPHONEOS_DEPLOYMENT_TARGET` isn't set, that iOS version is also the library's deployment target, as `--min-os` would set it. Files are rewritten only when they change, so Xcode relinks only when the code did.
  - A configuration whose name contains `debug`, in any case, builds as `vex run` does: `os.isDebug` true, `VEX_DEBUG` defined and stack traces on, still optimized with `-O3`. Others build as `vex build` does. The `VEX_OPT` build setting, `0` to `3` (default `3`), sets the C optimization level of any configuration without changing what the configuration decides, such as `VEX_OPT = 0` in a Debug configuration for faster builds. `--traces` adds stack traces to a release build; `-o`, `--target`, `--archive`, `--debug`, `--opt` (use `VEX_OPT`) and the other build flags can't be combined with `--xcode`.
  - Errors are printed as Xcode reads them, so they show in the Issue navigator at their line: `/path/to/app/main.vx:3:5: error: unknown function 'foo'`, with hints as `note:` lines.
  - Xcode reads build settings before the phase runs. The project's base configuration should include the file with `#include? "Vex/Generated.xcconfig"` from a committed `.xcconfig` (or `#include? "Generated.xcconfig"` from one kept beside it in `Vex/`: the `.gitignore` vex writes there, only when the folder has none, lists just the files vex writes, so committed files in the folder stay tracked) (Xcode refuses a missing base configuration file). When the link flags change, as in the first build of a fresh checkout, the build stops with `Generated.xcconfig changed ... build again`, and the next build links with them. A new version or deployment target never stops the build: vex writes it to `Generated.xcconfig` so the next build's settings agree, and warns that a new deployment target applies from the next build.
  - A version bump reaches the app in the same build through a second Run Script phase, placed last, with `$(TARGET_BUILD_DIR)/$(INFOPLIST_PATH)` as its input file so it runs after Xcode writes the app's Info.plist and before code signing: `"$VEX_ROOT/bin/vex" build --xcode-info-plist`. It sets `CFBundleShortVersionString` and `CFBundleVersion` in the built Info.plist to the version (or `--build-name` and `--build-number`), only where they differ, keeping the file's binary or XML format. A key the source Info.plist (`$(SRCROOT)/$(INFOPLIST_FILE)`) sets to a literal value rather than `$(MARKETING_VERSION)` or `$(CURRENT_PROJECT_VERSION)` is left as the app wrote it; a generated Info.plist has no source, so both are set.
  - Outside Xcode, without `PLATFORM_NAME`, `vex build --xcode` is an error. Tools write `ios/Vex` before the first Xcode build by giving the settings as flags: `vex build --xcode --platform iphonesimulator --archs arm64 --configuration Debug [--min-os 17.0]`.
  - The target must set `ENABLE_USER_SCRIPT_SANDBOXING = NO`, since the phase reads the project's sources and writes `Vex`; vex says so when it is on. Mac Catalyst isn't supported.
  - The build setting `VEX_LINK` picks how the app links the Vex code. `static`, the default, links `lib<name>.a` through `-l<name>` in `OTHER_LDFLAGS`, which Xcode doesn't track as an input, so an app whose other files didn't change may keep the old code. `phase` writes the same library but leaves `-l<name>` out of `OTHER_LDFLAGS`, keeping the other flags, for a project that adds `Vex/lib<name>.a` to its Frameworks build phase, so Xcode relinks the app whenever it changes. `framework`, for iOS, writes `App.framework` in place of the static library: a dynamic framework (`Info.plist` with `CFBundleExecutable` `App`, `CFBundleIdentifier` the app's `PRODUCT_BUNDLE_IDENTIFIER` plus `.app`, or `org.vex.App`, `MinimumOSVersion` the deployment target and the app's version) holding the program, the runtime and the C of the project and its packages, installed as `@rpath/App.framework/App`, joined for every architecture, with `Headers/<name>.h`. Host files go into `lib<name>-host.a`, as for a reloadable library, and `Generated.xcconfig` links `-framework App` and the host library with `-force_load`, adds `Vex/Stubs` to `FRAMEWORK_SEARCH_PATHS` (the app links `Stubs/App.framework/App.tbd`, a stub listing the framework's symbols that changes only when they do) and `@executable_path/Frameworks` to `LD_RUNPATH_SEARCH_PATHS`. A Run Script phase after linking, `"$VEX_ROOT/bin/vex" build --xcode-embed`, copies the framework into the app's Frameworks folder when it changed and signs it with `EXPANDED_CODE_SIGN_IDENTITY` when Xcode signs; with other `VEX_LINK` values it does nothing, so the phase can stay in the project. A `.vx` change then replaces only the framework: the app isn't relinked and the build doesn't stop to ask for another. Debug and Release share one `Generated.xcconfig`, so when they use different `VEX_LINK` values, the first build after switching between them stops once to ask for another.
  - With the build setting `VEX_RELOADABLE = YES` (or `--reloadable`), the phase writes a reloadable library, `lib<name>.dylib`, and its host library, `lib<name>-host.a`, for every architecture, in place of `lib<name>.a`; `OTHER_LDFLAGS` links the host library with `-force_load` instead of `-l<name>`, and `VEX_RELOADABLE_LIBRARY` names the dylib, for the app or its tools to copy into the bundle and load.
- **Exported symbols.** A shared library exports the runtime's entry points, the program's `export fn`s and the symbols the `exports` keys of `[c]` sections name, the project's and its packages'; its other C symbols are hidden, so two libraries loaded into one app don't clash and the host sees only the interface. On Windows every global symbol is exported, as MinGW does.
- **Reloadable libraries.** `vex build --reloadable`, for `macos-*` and `ios-*` targets, builds a library a running app can replace to reload the code without restarting, as a UI framework's hot reload does: `lib<name>.dylib`, holding the program, the runtime and the C of the project and its packages, installed as `@rpath/lib<name>.dylib`, with its header `<name>.h`; and `lib<name>-host.a`, a static library holding only the C and Objective-C files that `[c]` sections list under `host`. Host files are what must stay in the app's process across reloads, such as the code that loads the library, owns native views or registers with the system, so they are left out of the library, and the library finds their symbols in the app that loads it. The app links the host library with `-force_load`, since nothing in the app itself may call its functions, and loads the library with `dlopen`; `vex build` prints the link flags. Each library loaded has its own runtime and heap. Host files call into the library only through function pointers it hands them or `dlsym`, never by name, since a new library replaces the old. Other builds compile host files as they do `sources`.
- **Keeping state across a reload.** Each reloaded library starts with an empty heap, so a framework moves the state it keeps, such as a view tree's `State` objects, from the old build to the new one as bytes with `vex:runtime/reload`, a module for debug builds: in a release build `shapeOf` gives 0 and `snapshot` and `restore` give `nil`, and no snapshot code is generated, so a framework may import it and call it under `if os.isDebug`. `reload.snapshot(value)` gives `Bytes?` holding every value reachable from `value`: structs, enums, lists, maps, sets, strings, numbers, bools, `Bytes`, ranges, optionals, records and interface values. An object reached twice is written once, so sharing and cycles come back as they were, and `===` holds where it held before. It gives `nil` when the values hold a function, a future, a task, a channel, a stream, a C handle or pointer, an extern struct, a `Type` or an `AnyHashable`, which can't leave the runtime that made them. `reload.restore<T>(bytes)` (or `let s: T? = reload.restore(bytes)`) rebuilds the values in the running build's heap, without running `init` blocks or `didSet`, and gives `nil` when the bytes are damaged or when any type in them changed shape. `reload.shapeOf<T>()` gives that shape as an `int`: a hash of the type's qualified name and, for every struct, enum and interface it reaches, field names, order and types, enum cases and their values, and type arguments. The same program gives the same shapes in every build, so a reload that changed only functions restores everything, while renaming, adding, removing, reordering or retyping a field anywhere in the graph rejects the whole snapshot; the framework then starts that state afresh. The three are called through the module's name, as in `reload.snapshot(x)`. The bytes start with `VXSN` and a format version, hold numbers little-endian and no pointers, and are meant only for the next build on the same machine, not for storage.

A project adds its own C code in `package.toml`:

```toml
[c]
sources = ["native/sqlite3.c", "native/glue.m"]   # .c and .m files, or built .o and .a
libs = ["z"]                                       # linked as -lz
frameworks = ["Foundation"]                        # linked as -framework Foundation
flags = ["-DSQLITE_OMIT_LOAD_EXTENSION", "-Inative"]
headers = ["native/sqlite3.h"]                     # for extern const
host = ["native/bridge.m"]                         # stays in the app across reloads
exports = ["bridge_install"]                       # kept exported from shared libraries
```

`.m` files are Objective-C, compiled with automatic reference counting (`-fobjc-arc`). Together with `frameworks`, this is how Vex code reaches Apple's APIs. Frameworks can only be linked on macOS and iOS. A program or shared library with Objective-C, its own or a package's, also links Foundation and the Objective-C runtime (`-framework Foundation -lobjc`), and a static library lists them among the flags `vex build` prints for the host.

Paths are relative to the project. Flags may start with `-D`, `-U`, `-I`, `-L`, `-O`, `-f`, `-W`, `-m` or `-std=`.

When `os.isDebug` is true (`vex run`, `vex test` without `--release`, and any build with `--debug`), the project's C and Objective-C sources, those of its packages and the generated C are compiled with `VEX_DEBUG` defined to `1`; a plain `vex build` and `vex test --release` leave it undefined. C code tests it with `#ifdef VEX_DEBUG`, as Vex code tests `os.isDebug`, rather than with `__OPTIMIZE__`, which follows the optimization level instead (tests are optimized in both modes).

A package's `[c]` section works the same way in every program that imports it, whether it comes from git or from a path, with paths relative to the package. Its sources are compiled with its own flags only, once for each build mode (`VEX_DEBUG` included) and target, and kept in the build cache until the source, the flags or a file the source includes changes, whatever its name: the C compiler lists the files each source included, and a build compares them with the ones the object was compiled from. Its `-I`, `-D`, `-U` and `-L` flags also apply to the program's own C, which includes the package's headers, and its libraries and frameworks are linked into the program.

A package's C, and the C and system libraries of a standard library module such as `vex:crypto`, `vex:net` or `vex:sqlite`, are built in only when code the program runs calls one of its extern functions. Code in a branch that is never taken, such as `if os.isDebug { ... }` in a release build, doesn't count, so a module used only there adds no C, frameworks or libraries to the program, and `--archive` doesn't print them for the host. A package stays in whenever this can't be told: when its `[c]` section lists `exports` or `host` sources, when the project has C sources of its own, which may call it, and when no extern function of it or of a package or project depending on it exists.

C code for one system goes in `[c.macos]`, `[c.linux]`, `[c.windows]`, `[c.ios]` or `[c.android]`, and code for one target in a section named after it, such as `[c.ios-sim-arm64]`, `[c.android-armv7]` or `[c.linux-arm64]`, with the same keys. `thread-stack = true` or `false` in any of them says whether the package's extern functions run on the thread's stack when called from a task (see thread-stack calls above). When building for a target, the lists of `[c]` come first, then those of its system's section, then those of its own:

```toml
[c]
sources = ["native/common.c"]

[c.macos]
sources = ["native/clipboard_mac.m"]
frameworks = ["AppKit"]

[c.linux]
sources = ["native/clipboard_x11.c"]
libs = ["X11"]
```

**Generating declarations.** `vex bind c` writes the declarations above from a C header, read through the syntax tree clang prints, so a large library is bound without writing its externs by hand. `--prefix` picks the C names to bind (repeat it or separate prefixes with commas); without one, everything the header itself declares is bound, but not what it includes. `--release type=function` gives an extern type its release function, as in `--release sqlite3=sqlite3_close`, and can be repeated; `--release char=function` names the function that frees the strings C hands over through `char **` out-parameters, such as `sqlite3_free`. `--async name` binds the callbacks of C function `name`, or only its parameter `name.param`, as `async fn`, for C that calls them from its own threads; a header can't say which those are. `-o` names the file to write, and `-I` and `-D` are passed to clang.

```sh
vex bind c sqlite3.h --prefix sqlite3_,SQLITE_ --release sqlite3=sqlite3_close -o sqlite.vx
```

```swift
// C: #define GEOM_MAX 16
//    typedef struct geom_shape geom_shape;
//    typedef struct { int32_t x, y; } geom_point;
//    typedef enum { GEOM_KIND_CIRCLE, GEOM_KIND_RECT } geom_kind;
//    geom_shape *geom_circle(double radius);
//    geom_kind geom_kind_of(const geom_shape *s);
//    bool geom_contains(const geom_shape *s, geom_point p);
//    void geom_visit(geom_shape *s, void (*cb)(void *ctx, int32_t i), void *ctx);
//    int64_t geom_chars(int32_t argc, const char **argv);
//    int32_t geom_describe(const geom_shape *s, char **out);
//    void geom_bounds(const geom_shape *s, geom_point *out);
pub extern const GEOM_MAX: int

pub extern type GeomShape as "geom_shape"

pub extern enum GeomKind {
    circle = 0
    rect = 1
}

pub extern struct GeomPoint {
    pub x: int32
    pub y: int32
}

pub extern fn geom_circle(radius: float) -> GeomShape?
pub extern fn geom_kind_of(s: GeomShape) -> GeomKind
pub extern fn geom_contains(s: GeomShape, p: GeomPoint) -> bool
pub extern fn geom_visit(s: GeomShape, cb: fn(int32))

extern fn c_geom_chars(argc: int32, argv: [string]) -> int as "geom_chars"
pub fn geom_chars(argv: [string]) -> int {
    return c_geom_chars(argv.len, argv)
}

extern fn c_geom_describe(s: GeomShape, out: Pointer<Pointer<uint8>>) -> int32 as "geom_describe"
pub fn geom_describe(s: GeomShape) -> (int, {string? out}) {
    let out = Pointer<Pointer<uint8>>(count: 1)
    defer { out.free() }
    let r = c_geom_describe(s, out)
    return (r, out: out[0]?.copyString())
}

// Not bound:
// geom_bounds: parameter 'out': it is a pointer to geom_point, which is bound as an extern struct; pointers to extern structs aren't supported yet
```

| C | Vex |
|---|---|
| a function | `extern fn`, with `...` for a variadic one; static and inline functions have no symbol, so they are left out |
| a struct C only declares, or reaches only through pointers | `extern type`, with `as "c_name"` |
| a struct or union passed by value, or not used by any function | `extern struct` or `extern union`, with `[N of T]` arrays, bitfields and nested structs; a struct without a name inside another is named after both, such as `GeomShapeSize` |
| an enum | `extern enum`, with its raw type when it isn't `int32`; cases lose the prefix they share and become lowerCamelCase, so `GEOM_KIND_CIRCLE` is `circle` |
| a `#define` of a number or string, a constant of an enum without a name, a `const` global number | `extern const` |
| `int32_t`, `unsigned`, `size_t` and the like | the sized number; `int64_t` and `double` are `int` and `float` |
| `const char *` as a parameter or result | `string`, copied from C in a result |
| any other `char *`, and `void *` | `Pointer<uint8>` |
| `T *` of a C number | `Pointer<T>`, such as `Pointer<int32>` |
| a pointer to a struct bound as an extern type | that type |
| a pointer to such a pointer, as a parameter, such as `sqlite3 **` | `Pointer<T>` of the extern type, for out-parameters |
| other pointers to pointers, such as `void **` and `char ***` | `Pointer<Pointer<uint8>>` and so on |
| `const char **` or `char **` parameter that is an array: `char *const *`, one beside a count such as `argc` or `n`, or one named like a list (`argv`, `names`, `azParam`) | `[string]`; a count beside it is passed for you by a wrapper, so `geom_chars(argv)` takes the list alone |
| any other `const char **` or `char **` parameter | a string out-parameter: a wrapper returns it as `string?`, beside the C result in a record such as `(int, {string? errmsg})` |
| a function pointer followed by a `void *` context, called with the context first | a `fn(...)` callback, or `async fn(...)` with `--async`; a `const void *` or `const uint8_t *` followed by a `size_t` is `Bytes` |

- Pointers in results and fields are optional, since C may give NULL; parameters aren't.
- Functions, constants, fields and parameters keep their C names, and types are named in UpperCamelCase (`geom_point` is `GeomPoint`). A function or constant whose name is a Vex keyword or built-in gets `_` added, a field or parameter only for a keyword or built-in type name such as `string_`, and `as "c_name"` keeps the C name.
- A field holding a pointer to an extern struct, to a pointer, or to an extern type with a release function is a `Pointer<uint8>?` with the C type in a comment beside it.
- A wrapper keeps the C function's name and is a plain `pub fn`, so sized numbers in it are `int` and `float`; the `extern fn` it calls is private, named with `c_` in front. A `char **` out-parameter is copied into the string it returns and, when `--release char=...` names a function, freed with it; `const char **` ones point at memory C keeps, so they are only copied. A function whose name says it frees (`sqlite3_free_table`) takes its `char **` as a `Pointer<Pointer<uint8>>` instead. A variadic function can't be wrapped, so one with string out-parameters is left out.
- Whatever can't be expressed, such as a pointer to an extern struct, a callback without a context or one passing a type with a release function, `long double` or a macro with parameters, is listed at the end of the file, one line per C name with the reason. Nothing is left out without a line.
- A release function makes Vex own every value of that type C gives it, through results and out-parameters, so name one only for a type whose functions hand over ownership; a C function that returns a pointer C keeps owning would then be released twice. Don't call the release function by hand: use `close()`.
- Everything is `pub`, so the file can be a module of its own. Integer types follow the 64-bit system that generates the file: `long` is `int32` on Windows, and `size_t` and `long` are 64 bits elsewhere, so a header for `linux-armv7` should use fixed-size types such as `int64_t`.
- A C enum takes the raw type its values need, as GCC and clang lay it out: `int32` while its values fit, then `uint32` if none is negative, then `int64`, and `uint64` when one is above the largest `int64`, a case `vex bind` writes as the `int64` with the same 64 bits and notes. MSVC keeps every enum without a declared type an `int`, so a header for Windows should declare the type (`enum e : uint64_t`).
- The C compiler must be clang: the one `CC` names or the SDK's.

A `bind` entry in the `[c]` section writes the file on build, again whenever the header or a header it includes from the project changes. It is checked by a hash in the file's second line, so a build whose headers are unchanged doesn't run clang. A package's `bind` entries are updated the same way before each build: in its folder for a path package, and for a package from git, which is read-only, in the build cache, read in place of a file the package lacks or has out of date. The bound header is also included for the values of the extern constants, and the flags of `[c]` and the target's section are passed to clang. `prefix` can be a list, or a string with commas as on the command line, `release` is a table of C type names (or `char`) and their release functions, and `async` lists the callbacks `--async` would name:

```toml
[c]
sources = ["native/geom.c"]
bind = [
    { header = "native/geom.h", prefix = "geom_", out = "geom.vx" },
    { header = "sqlite3.h", prefix = "sqlite3_,SQLITE_", out = "db/sqlite.vx", release = { sqlite3 = "sqlite3_close", char = "sqlite3_free" } },
    { header = "native/net.h", prefix = "net_", out = "net.vx", async = ["net_watch", "net_fetch.onDone"] },
]
libs = ["sqlite3"]
```

### Platform conditionals

`os.target` and `os.arch` are constants naming the system the program is built for, as the enums `os.Target` (`macos`, `linux`, `windows`, `ios`, `android`, and `none` for a [microcontroller](#microcontrollers-experimental)) and `os.Arch` (`arm64`, `x64`, `armv7`, `armv6m`). An `if` or `match` that tests them compiles only the branch for that system. Both are `@nonExhaustive`, since new systems will come, so a `match` on them ends with `_`. `os.isSimulator` is `true` in a build for the iOS Simulator and `false` in every other:

```swift
import "vex:os"

fn open(path: string) throws {
    if os.target == .macos {
        try os.run("open {path}")
    } else if os.target == .windows {
        try os.run("start {path}")
    } else {
        try os.run("xdg-open {path}")
    }
}

let separator = match os.target {
    windows => "\\"
    _ => "/"
}
```

- Every branch is still type-checked, so mistakes in code for other systems show up on yours. Only the C for the branch taken is generated, so a branch may call a C function that exists on one system only.
- This works for any condition made of constants: `const verbose = false` turns `if verbose { ... }` into nothing. A constant left side of `&&` or `||` that decides the result is enough, since the right side then never runs.
- `os.isDebug` is a `bool` constant, as Dart's `kDebugMode`: `true` in `vex run`, `vex test` and `vex build --debug`, `false` in other builds, `--traces` and `--sanitize` included, and in `vex test --release`. Code for development, such as extra checks and logging, goes in `if os.isDebug { ... }`, `if os.isDebug && verbose`, or `guard !os.isDebug else { ... }`, and a release build carries none of it, though it is still type-checked. Statements after `guard os.isDebug else { ... }` aren't compiled in a release build either, and both places may use [debug-only fields](#structs):

  ```swift
  if os.isDebug {
      println("loaded {items.len} items in {elapsed} ms")
  }
  ```
- The program is built for the system the compiler runs on, unless `vex build --target` names another: `linux-x64`, `linux-arm64`, `linux-armv7`, `macos-arm64`, `macos-x64`, `windows-x64`, or, as a [library](#c-functions), `ios-arm64`, `ios-sim-arm64` or `ios-sim-x64`, and `android-arm64`, `android-armv7` or `android-x64`, which also build programs for `adb shell`. The constants, the branches compiled and the `[c.<target>]` sections of `package.toml` all follow the target, so `vex build --target linux-arm64` on a Mac compiles the `.linux` branches and gives `os.arch == .arm64`.
- A Linux target other than the host is built as a static program with musl, by clang and lld, from a sysroot named by `--sysroot` or `VEX_SYSROOT_LINUX_ARM64` (`VEX_SYSROOT_LINUX_ARMV7`, `VEX_SYSROOT_LINUX_X64`), else the one the Linux SDK bundles for the other 64-bit Linux processor in `toolchain/sysroots/<target>`: a folder with musl's `usr/include` and `usr/lib` (`crt1.o`, `libc.a`), compiler-rt's builtins (`libclang_rt.builtins.a`, found in `usr/lib`, where Alpine's `compiler-rt` package puts it, or as GCC's `libgcc.a`) and, for `vex:crypto`, OpenSSL's headers and static `libcrypto.a`. Alpine's `musl-dev`, `compiler-rt`, `openssl-dev` and `openssl-libs-static` packages for the target unpacked into one folder make one; `tools/sysroot.sh` in the repository does that. On a Mac, Apple's clang compiles for Linux, and lld comes from `brew install lld`.
- A Mac builds for either Mac processor with the Command Line Tools alone; Mac programs can't be built on other systems. `--min-os 13.0` sets the oldest macOS a Mac program runs on, which is otherwise clang's default. A Windows program from another system needs `CC` set to the clang of LLVM-MinGW.
- `linux-armv7` is 32-bit ARM with hardware floating point (ARMv7-A with VFPv3, the hard-float ABI), such as a Raspberry Pi 2 or later running a 32-bit system. Programs behave as on 64-bit systems: `int` is still 64 bits, and async functions, generators, isolates and channels all work. What differs is cost and room. Arithmetic on `int` takes two registers, so it is slower, and division more so. A program has about 3 GB of addresses, so one string or list holds at most 2 GB and a larger one stops with out of memory, and each waiting task keeps 256 KB of them for its stack, which allows thousands of tasks at once rather than hundreds of thousands. The collector reads the stack 4 bytes at a time, so a number that happens to look like an address keeps an object alive more often than on 64-bit systems.
- `vex deploy app.vx pi@raspberrypi.local` builds for a board (`linux-arm64` unless `--target` names another), copies the program there with the system's `scp` and runs it with `ssh`, streaming its output and returning its exit status. A `[deploy]` section in `package.toml` sets `host`, `target` and `dir` (the folder on the board, default `/tmp`), so `vex deploy` alone deploys the project.

## Closures

A closure is a function without a name, written like a function declaration. Function types are written `fn(int) -> bool`, or `fn()` for a function that takes and returns nothing.

```swift
let double = fn(x: int) -> int => x * 2
let greet = fn(name: string) {
    println("Hi, {name}")
}

fn apply(f: fn(int) -> int, x: int) -> int => f(x)

apply(double, 5)               // named functions are values too
apply(fn(x) => x + 1, 5)       // parameter types come from fn(int) -> int
```

- Parameter types can be left out where the expected function type gives them; otherwise write them.
- The result type is taken from `-> T`, the expected type, the `=>` expression, or the first `return`.
- Closures capture variables by reference: changing a captured `var` inside the closure changes it outside too, and the variable lives as long as the closure.
- Each loop iteration has its own loop variable, so closures made in a loop each keep their own value.
- Call function values with unnamed arguments: `f(1, 2)`.

**Local functions.** A function can be declared inside another, as in Swift, Kotlin and Dart. It sees the variables around it, like a closure, and can call itself.

```swift
fn countFiles(root: Dir) -> int {
    var total = 0

    fn visit(dir: Dir) {
        total += dir.files.len
        for sub in dir.subdirs {
            visit(sub)              // recursive
        }
    }

    visit(root)
    return total
}
```

- A local function is declared before it is used, as in Kotlin; one declared further down can't be called yet.
- It is a value like a closure: pass it as `xs.map(double)`, and call it with unnamed arguments. Its parameters can't have default values, and it can't have type parameters yet.
- `async`, `throws` and `=>` bodies work as at the top level.

**Tear-offs.** A method named without a call is a function value, as in Dart. It keeps the value it was torn off, even if the variable changes later. Static methods, enum cases that carry values and constructors work the same way; a constructor is written `Type.new`.

```swift
let greetings = names.map(host.greet)    // fn(string) -> string, bound to host
let users = names.map(User.new)          // fn(string) -> User
let shapes = radii.map(Shape.circle)     // fn(float) -> Shape
let origin = Point.origin                // fn() -> Point
let shout = "hi".upper                   // fn() -> string
let add = items.push                     // fn(int)

let make: fn(int) -> Box<int> = Box.new  // generic types take their type arguments from the expected type
```

- Methods of structs, enums and interfaces, extension methods (those added to interfaces included) and built-in members such as `upper` and `push` can be torn off. Inside a struct or enum, a method named alone is torn off `self`, or the type when static: `names.map(greet)`.
- `x?.method` is nil when `x` is nil, and otherwise a function bound to the value inside.
- A tear-off has the method's parameters and result, and throws what the method throws. Default arguments don't carry over: the function takes every parameter.
- A method must be torn off a value: `User.greet` is an error. Generic methods, and `map` and `mapValues`, can't be torn off yet; call them in a closure.

**Trailing blocks.** A `{ ... }` block after a call is passed as its last function or list parameter that only parameters with defaults follow (see builder blocks below); usually that is the last parameter. A call with only a trailing block can leave out the `()`: `Column { ... }`, `xs.map { ... }`, and with type arguments `Keyed<int, string> { id in "x" }` or `Keyed<int, string>.of { ... }`.

```swift
fn repeat(times: int, action: fn()) {
    for i in 0..times { action() }
}

var count = 0
repeat(3) { count += 1 }       // count is 3

struct Button {
    title: string
    onTap: fn()
}
let add = Button(title: "Add") { count += 1 }
add.onTap()

let doubled = xs.map { x in x * 2 }         // parameters before in
scores.sort { a, b in a > b }
let adults = people.filter { it.age >= 18 } // one parameter can stay unnamed: it
let names = people.map { p in
    let first = p.name.split(" ")[0]
    first.upper()                            // the last expression is the value
}
```

- Parameters with defaults after the block's parameter are left to their defaults, or given inside the `( )`, as with Swift's trailing closures: with `fn repeat(times: int, action: fn(), at: SourceLocation = #callerLocation)` or `struct ForEach<T> { items: [T]; row: fn(T) -> View; origin: SourceLocation = #callerLocation }`, `repeat(3) { ... }` and `ForEach(items: xs) { item in ... }` fill `action` and `row`. When a parameter after the last function or list one has no default, the block can't be trailing: `a trailing block can't fill 'body' of f, because 'count' after it has no default`.
- The block fills the last such parameter, even when an earlier one takes a function too: with `fn pair(first: fn(), second: fn() = fn() {})`, `pair { ... }` fills `second`, so `first` must be given inside the `( )`.
- A block names its parameters before `in`, on the line of the `{`: `{ a, b in ... }`. Their types come from the function the call expects.
- A block for a function of one parameter can leave it unnamed and call it `it`, as in Kotlin. A variable named `it` that is already in scope wins; name the parameter then.
- When the function returns a value, the block's last expression is that value. `return` works too. An `if` with an `else`, or a `match`, that ends the block is the value too: `pick { w in if w > 600 { "wide" } else { "narrow" } }`. When the function's result type isn't fixed, as with a generic `T`, it comes from the branches.
- Only the last expression is the value; one before it that makes a value and drops it is an error, so `{ i in Row(i); Cell(i) }` can't silently lose the `Row`: the compiler says "the value of Row(...) is unused". This covers a struct made without an `init` block, an enum case, `copy(...)` and a lookup by raw value, as well as values with no effect at all (a literal, a name, an operator expression, a closure). Write `let _ = Row(i)` to drop one on purpose. A call of a function or method is never reported, even when it returns a value, because it may be there for its effects.
- In the head of `if`, `while`, `for` and `match`, a `{` starts the body, so a call there needs parentheses: `if xs.any(fn(x) => x > 1) { ... }`.

**Builder blocks.** When a trailing block fills a list parameter, it builds that list: each line is one element. `let`, `var`, `if`, `for` and `...` work inside, with braces as in ordinary code:

```swift
struct Column: View {
    spacing: int = 0
    children: [View]
}

Column(spacing: 12) {
    Text("Hello")
    let count = items.len
    if count > 0 {
        Text("{count} items")
    } else {
        Button("Add") { add() }
    }
    for item in items {
        Row(item.name)
    }
    ...footer
}
```

- Each line must give an element of the list type; a call without a value, such as `println(...)`, is an error inside the block. Other statements (`return`, assignments, `while`) belong outside it or in a closure.
- Builder blocks nest, and closures inside them, such as a button's `onTap`, are ordinary closures.

**Lists.** `filter` keeps the items a function accepts; `map` turns each item into a new value.

```swift
let evens = nums.filter { it % 2 == 0 }
let labels = nums.map { "#{it}" }      // [string]
```

## Records

A record groups a few values without declaring a struct, so a function can return several things. Types and values are written as in Dart 3: positional fields in parentheses, named fields in braces in the type.

```swift
fn divmod(a: int, b: int) -> (int, int) {
    return (a / b, a % b)
}

fn bounds(xs: [int]) -> ({int min, int max}) {
    return (min: xs[0], max: xs[xs.len - 1])
}

let r = divmod(17, 5)
println(r)                     // (3, 2)
println(r.$1, r.$2)            // positional fields count from $1

let b = bounds([1, 5, 9])
println(b.max)                 // 9

let (q, rem) = divmod(9, 4)    // take a record apart
let (:min, :max) = b           // a named field into a variable of the same name
var (min: lo, max: _) = b      // into another name; _ skips a field

for (name, score) in [("ann", 3), ("bob", 5)] {
    println(name, score)
}
```

- A record can mix both kinds: `(int, {string name})`, written `(3, name: "vex")`. A record with one positional field is written `(int,)` and `(1,)`; `(x)` is just `x` in parentheses.
- Records are values. Two records are equal with `==` when their fields are, and the order of named fields doesn't matter: `(a: 1, b: 2) == (b: 2, a: 1)`.
- The type is the shape: any `(int, string)` is the same type as any other, with no declaration.
- Fields can't be changed; make a new record instead.
- A pattern names every field of the record, using `_` for the ones it doesn't need. Patterns nest, and work in `match` and `if case` too (see [Patterns](#patterns)).
- Records print like their values, with named fields in alphabetical order: `(3, color: Color.green, name: "vex")`.
- Records work with generics (`fn swap<A, B>(p: (A, B)) -> (B, A)`), optionals, lists, `contains`, and isolates. They can be map keys and set elements, as in `[(int, int): string]`, when all their fields can.

## Optionals

A type ending in `?` holds either a value or `nil`. Values of every other type always exist, so there are no null crashes: Vex makes you check before using an optional.

```swift
struct User {
    name: string
    manager: User? = nil
}

fn findUser(id: int) -> User? {
    if id == 1 { return User(name: "Ann") }
    return nil
}

let user = findUser(1)                    // User?
let age: int? = 31                        // a plain value becomes an optional where one is expected
var picked: User? = nil                   // nil needs a known type
```

Ways to get the value out:

```swift
if let u = findUser(1) {                  // u is a User inside the block
    println(u.name)
} else {
    println("not found")
}

fn greet(id: int) {
    guard let u = findUser(id) else {     // the else block must return, break, continue or panic
        return
    }
    println("hi {u.name}")                // u is a User from here on
}

while let job = queue.next() {            // loops until the value is nil
    run(job)
}

let name = findUser(2)?.name ?? "guest"   // ?. gives nil if the left side is nil; ?? gives a default
let boss = user?.manager?.name            // string?: each step after an optional needs ?.
user?.greet()                             // runs only when user isn't nil
user?.age = 31                            // assigns only when user isn't nil
user?.manager?.age += 1                   // each ?. may stop the statement
let top = scores?[0]                      // ?[ ] indexes an optional list, map or string

if user == nil { ... }
if id == 3 { ... }                        // true only when id isn't nil and is 3
```

**Several conditions.** `if`, `while` and `guard` take conditions and bindings separated by commas, as in Swift. A condition is a `bool`, a `let` binding, or `value case pattern` (see [Patterns](#patterns)). They are checked left to right, each name is visible to the conditions after it, and the block runs only when all hold.

```swift
if let user, let email = user.email, email.contains("@") {
    send(email)                           // if let user is short for if let user = user
}

guard let id = int.parse(text), id > 0 else {
    return                                // id is an int from here on
}
guard ready else { return }               // guard works with a plain condition too

while let job = queue.next(), !stopped {
    run(job)
}

if let shape = find(id), shape case circle(radius: r), r > 1 {
    println("radius {r}")                 // r is bound by the case condition
}
guard event case tap(x, y) when x >= 0, inside(x, y) else {
    return                                // x and y are ints from here on
}
```

**Leaving early.** The right side of `??` can be `return`, `throw`, `break` or `continue`, which runs when the left side is nil, as Kotlin's `?: return`:

```swift
let text = fs.read(path) ?? throw Error("missing {path}")
let port = int.parse(text) ?? return 80

for line in lines {
    let n = int.parse(line) ?? continue
    total += n
}
```

- `x ?? fallback` only runs `fallback` when `x` is nil. Chains like `a ?? b ?? 0` try each in turn.
- A comma condition can follow a line break: `if let a = x,` with the next condition on the next line.
- A `case` condition can come first, last or in between, in `if`, `else if`, `while`, `guard`, an `if` used as a value and an `if` in a builder block. Its names are visible to the conditions after it and to the block (for `guard`, to the rest of the enclosing block), not to its `else`.
- `when` after a `case` condition is the same as a comma condition after it: `x case circle(r) when r > 1, ok` and `x case circle(r), r > 1, ok` mean the same thing. `when` keeps the guard beside its pattern; it may use only the names bound so far.
- A `case` condition doesn't have to cover every value, and leaves a later `match` on the same value checking every case as before.
- The names a `guard` binds can't be used in its `else` block, which must leave.
- `guard let name else { ... }` may reuse the name of an optional parameter or local in the same block, as in Swift: after it, `name` is the unwrapped value. Reusing a name whose type isn't optional is still an error.
- `user.name` on a `User?` is an error. Use `user?.name`, `if let` or `guard let`.
- `xs?[i]` is nil when `xs` is nil, and otherwise `xs[i]`: an index out of range still stops the program. On a map, `m?[k]` is nil when the map is nil or the key is missing.
- `a?.b = c`, `a?.b.c = c`, `a?[i] = c` and compound forms such as `a?.n += 1` assign only when `a` isn't nil. `a` is read once, and when it is nil nothing happens and the right side isn't worked out, as in Swift. It means `if let t = a { t.b = c }`, so the usual rules apply to the assignment itself: the value must fit the field, a `let` field can't be changed, and `a` must be optional (`?.` on a plain value is an error: write `.`). With several links, as in `a?.b?.c = 1`, a nil at any of them stops the statement. `self` is never optional, so there is no `self?.x = ...`; a closure that holds an optional value writes `box?.x = ...` the same way.
- There's no force unwrap: every optional is checked.
- `?` comes last in a type: `[int?]` is a list of optional ints, `[int]?` is an optional list, and `int??` is an optional of an `int?` (see Nested optionals below). Write `(fn() -> int)?` for an optional function that returns a value; `fn()?` needs no parentheses.
- Optionals print as their value or `nil`.

**Nested optionals.** An optional of an optional keeps both levels, as in Swift: `int??` is "no value", a value that is `nil`, or a value that is an int. It comes up when a type parameter is itself optional: `xs.first` on an `[int?]`, `random.pick(xs)`, `prefs.getValue<int?>(key)`, a generic struct's `T?` field, or `Iterable<int?>`, whose `next()` gives an `int??` so that only the outer `nil` ends a loop.

```swift
fn wrap<T>(x: T) -> T? => x

let xs: [int?] = [nil]
let first = xs.first                      // int??: present, holding nil
let none: int?? = nil                     // no value: the literal nil is the outer one

if let v = first {                        // v is an int?, here nil
    println(v ?? 0)
}
let n: int = first ?? nil ?? 0            // 0 for both levels
let flat: int? = first ?? nil             // one nil for both
```

- Each operator opens one level. `if let` and `guard let` give the `int?` inside, `== nil` is true only when there is no value, and `??` gives an `int?`: write `x ?? nil ?? d` to reach an `int`.
- `x?.name` needs `name` on the value one level down, so on a `T??` use `if let` or `(x ?? nil)?.name`.
- A value with fewer levels than wanted is present: an `int?` used as an `int??` holds it, even when it is `nil`.
- A bare `T` parameter takes the whole optional (`wrap(m)` with an `int?` is an `int??`), and a `T?` parameter takes one level off (`T` is `int`).
- `try?` and `?.` don't add a level to a value that is already optional. In generic code, a step on a `T` keeps its level whatever `T` is.
- `?v` in a list or map adds `v` only when it has a value: `[?v]` in an `[int?]` skips a `nil` rather than adding it.
- Map values still can't be optional, since `m[k]` uses `nil` for a missing key.
- A third level, `int???`, gives a warning; an enum names the cases better.

Where an inferred type argument makes the nesting, code can type-check and still mean something else than it seems to, so it gets a warning: a `nil` test or `if let` on such a value, and `??` with a default that isn't optional.

```swift
let m: int? = nil
if wrap(m) == nil {                       // warning: present, holding nil
    println("never")
}
println(wrap(m) ?? 5)                     // warning: prints nil, not 5
```

Test both levels with `wrap(m) ?? nil == nil`, or write the type (`let r: int?? = wrap(m)`) to show the nesting is meant.

## Enums and match

An enum is a value that is one of several cases. Cases are lowercase, and each may carry values, named like parameters. Enums can have methods, just like structs.

```swift
enum Shape {
    circle(radius: float)
    rect(width: float, height: float)
    empty

    fn area() -> float => match self {
        circle(r) => 3.14 * r * r
        rect(w, h) => w * h
        empty => 0.0
    }

    static fn square(side: float) -> Shape => .rect(width: side, height: side)
}

enum Light { red, yellow, green }

let a = Shape.circle(radius: 2)
let b: Shape = .rect(width: 2, height: 3)    // the enum name can be left out
let c = Shape.empty                          // cases without values aren't called
println(a.area(), b)                         // 12.56 Shape.rect(width: 2.0, height: 3.0)
```

- `.case` works wherever the enum is expected: a typed `let`, an argument, a `return`, a list of that enum, or a `==` comparison.

**Static members with `.name`.** As in Swift, `.name` and `.name(...)` where a struct or enum `T` (or `T?`) is expected look first for a case of `T`, then for a static method of `T` that returns a `T` (or `T?`), and for a static constant or variable of `T` that holds one. With default parameters, this is how presets read:

```swift
enum Curve {
    linear
    spring(response: float, damping: float)

    static fn gentle(response: float = 0.5) -> Curve => .spring(response: response, damping: 0.8)
    static let snappy = Curve.spring(response: 0.2, damping: 1)
}

struct Font {
    size: float
    static let title = Font(size: 28)
}

fn animate(curve: Curve = .gentle()) { ... }

animate(curve: .gentle(response: 0.3))     // Curve.gentle(response: 0.3)
animate(curve: .snappy)                    // Curve.snappy
let f: Font = .title                       // Font.title
```

- A static method is always called: `.gentle()`, not `.gentle`. Instance methods and static members of other types aren't found.
- Where a generic interface is expected, `.name` belongs to the interface's type argument that implements it, as below.
- Patterns still name only cases.
- The values a case carries are read with `match`, not with `.`.
- Enum values never change after they are created.
- Each case that carries no values is one read-only object made when compiling, outside the heap, so the collector never scans or frees it and `.fill`, `Size.fill`, `Size(rawValue:)`, `allCases`, JSON decoding and isolate messages give it without allocating. Every use of such a case is the same object: in an enum whose other cases carry values, `Size.fill === Size.fill` is `true`, while two `.fixed(value: 1)` made separately are `==` but not `===`.
- `==` and `!=` work on enums whose cases carry no values, like `Light`, and on enums that list `Equatable` or `Hashable`, which compare the case and then its values. As with structs, an enum whose cases carry values gets `==` only by listing `Equatable` or defining `operator ==`.
- `.name` is the name of a value's case as a string, on every enum: `a.name` is `"circle"`. An enum's own `name` member takes its place.

**`.name` through a generic interface.** Where `StateValue<Color>` is expected and `Color` implements it, `.name` is looked up on `Color`. A generic type that implements the interface learns its type arguments from what is expected, so the shorthand works inside it too:

```swift
interface StateValue<T> {
    fn resolve(pressed: bool) -> T
}

enum Color: StateValue<Color> {
    blue
    navy

    fn resolve(pressed: bool) -> Color => self
}

struct ByState<T>: StateValue<T> {
    normal: T
    pressed: T

    fn resolve(pressed: bool) -> T => if pressed { self.pressed } else { normal }
}

fn background(color: StateValue<Color>) { ... }

background(color: .blue)                          // Color.blue
background(color: ByState(.blue, pressed: .navy)) // ByState<Color>
```

- Only the interface's type arguments are looked in. A type that implements `StateValue<Color>` without being `Color` is written by name.
- It is an error when another type that implements the interface also has `name`: a second type argument, or a type that isn't generic and can be named in the file, including one an imported module exports again.
- Enums define operators the way [structs do](#structs), except `[]=`, since their values never change.

**Raw values.** An enum whose cases carry no values can give each case a fixed `int` or `string`, as in Swift. The raw type comes right after the name, before any interfaces:

```swift
enum Color: int {
    red = 1
    green                          // 2: an int counts up from the case before
    blue                           // 3
}

enum Level: string, Codable {
    low = "L"
    high = "H"
    unknown                        // "unknown": a string defaults to the case's name
}

let c = Color(rawValue: 2)         // Color?, nil when no case has that raw value
println(c?.name)                   // green
println(Color.blue.rawValue)       // 3
for color in Color.allCases {      // every case, in the order declared
    println(color.name, color.rawValue)
}
```

- Raw values are `int` or `string` literals, and no two cases can share one. The first `int` case without `= ...` is 0.
- Inside the enum's methods, `rawValue` alone is `self.rawValue`.
- A Codable enum with raw values is written to JSON as its raw value, `2` or `"H"`, rather than as its case's name.
- `Type.allCases` lists the cases of any enum whose cases carry no values, with or without raw values.
- An enum may have no cases, as Swift's `enum Never {}`: no value of it can exist, so `allCases` is `[]`, `match x {}` is exhaustive with no arms and ends the function that holds it, and a function returning it can't end without `panic(...)` or `throw`. It can be `Equatable`, `Hashable` and `Codable`; decoding it always fails with `unknown case 'x' of Name`.

**match** picks the first arm whose pattern fits and runs it. It works on any value: enums, numbers, `bool`, `string`, records, structs and lists.

```swift
match shape {
    circle(r) => println("circle of radius {r}")
    rect(w, _) => {                    // _ ignores a value
        println("rect {w} wide")
    }
    empty => return
}

let message = match code {             // a match can be a value
    200 => "ok"
    404 => "not found"
    _ => "error {code}"                // _ matches anything
}
```

- A match must handle every case, or end with `_`. On `int`, `float` and `string` it always needs `_`, and on an interface too unless it is [sealed](#interfaces).

**Non-exhaustive enums.** `@nonExhaustive` before an enum says it may gain cases in a later version, as Rust's `#[non_exhaustive]` and the enums of Swift's library modules do. A `match` on it in another package needs a `_` arm, so adding a case later doesn't break the packages that use it:

```swift
// In package ui:
@nonExhaustive
pub enum TitleDisplay {
    inline
    large
}

// In an app:
let height = match display {
    inline => 44
    large => 96
    _ => 44                        // without it: a match on ui.TitleDisplay needs a _ arm
}
```

- Inside the declaring package, every module included, matches stay exhaustive, so the package is told where to handle a case it adds. A `_` after every case is allowed there too, rather than reported as never reached.
- The rule holds for nested patterns: a match on `(TitleDisplay, bool)` or a `let` pattern that names one case needs `_` as well, and `if case` and `guard case` work as for any enum.
- The standard library's modules count as one package, so they match each other's enums exhaustively. Its enums that will grow are `@nonExhaustive`: `os.Target`, `os.Arch`, `os.Signal`, `process.Signal`, `process.Stdio`, `serial.Parity`, `compress.Format`, `mqtt.Status`, `mqtt.Packet` and the error enums `NetError`, `HttpError`, `MqttError`, `ProcessError`, `SqliteError`, `StorageError`, `CompressError` and `JsonError`. Enums whose cases are fixed by what they model, such as `json.Json`, `sqlite.Value` and the pin settings of `vex:gpio`, stay exhaustive.
- Decoding JSON whose case the enum doesn't have throws as for any enum; a program built against an older version never sees a case it doesn't know, since every package is compiled from source.
- `vex doc` and the editor show `@nonExhaustive enum` in the signature, and the editor's quick fix for a match missing `_` adds `_ => panic("unhandled case")` as the last arm.
- Bindings follow the order of the case's values, `rect(w, h)`, or name them: `rect(height: h)`.
- Used as a value, every arm needs an expression of the same type; an arm that calls `panic(...)` is allowed too.
- Used as a statement, an arm can be a block or a single statement like `return`, `break` or `count += 1`.

## Patterns

Patterns test a value's shape and take it apart in one step. They nest anywhere, and work in `match` arms, `if case`, `let`, `var` and `for`.

```swift
let grade = match score {
    90..=100 => "A"                    // ranges, like in for loops
    80..90 => "B"
    > 100 => "bonus"                   // comparisons
    _ => "C"
}

match code {
    200 || 201 || 204 => "ok"          // alternatives
    _ => "fail"
}

match p {
    Point(x: 0, y: 0) => "origin"      // struct patterns name their fields
    Point(x: 0, :y) => "on y at {y}"   // :y binds the field y
    Point(:x, :y) when x == y => "diagonal"
    _ => "elsewhere"
}

match xs {
    [] => "empty"
    [one] => "just {one}"
    [first, ...rest] => "{first} then {rest.len} more"
}

match shape {
    circle(Point(x: 0, y: 0), r) => "centred"
    circle(radius: r) when r > 10 => "big"   // when adds a condition
    _ => "other"
}

if shape case circle(r) when r > 1 {       // test one pattern
    println("radius {r}")
}
if let s = shape, s case rect(w, h), w == h {  // or as one of several conditions
    println("square {w}")
}

let ((a, b), Point(:x, :y)) = (pair, point)
for Point(:x, :y) in points {
    println(x + y)
}
```

| Pattern | Matches |
|---|---|
| `_` | anything |
| `name` | anything, bound to `name`; an enum case such as `empty` when the value is that enum |
| `0`, `-1.5`, `"yes"`, `true` | that value |
| `1..=9`, `0..10` | an `int` or `float` in the range |
| `> 100`, `<= 0` | an `int`, `float` or `string` that compares so |
| `circle(r)`, `rect(height: h)` | that enum case, its values matching the inner patterns |
| `Point(x: 0, :y)` | a struct whose named fields match; others are ignored. On an interface value, it also tests that the value is a `Point` |
| `t: Text` | an interface value that is a `Text`, bound to `t` as one |
| `(a, b)`, `(:min, max: _)` | a record, every field given |
| `[a, b]`, `[first, ...rest]`, `[..., last]` | a list of that length, or at least that long with `...` |
| `a \|\| b` | either pattern; each binds the same names |

- A match must cover every value, nested shapes included: the compiler names what's missing, such as `match doesn't handle '(_, false)'`. Arms with `when` don't count toward that.
- An arm that earlier arms already cover is an error.
- `let`, `var` and `for` patterns must match every value; use `match` or `if case` for ones that can fail.
- Names bound by `match` and `if case` can't be changed; `var` patterns make changeable variables.
- `...rest` copies the remaining elements into a new list.
- A pattern can't use a qualified name such as `Light.red` or `C.pi`: write the case alone, as in `red`, or compare in a `when`, as in `x when x == C.pi`.

## Errors

A function that can fail declares `throws` before its result type, and `throw` stops it with an error. Every call to it needs `try`, so each line that may fail is visible.

```swift
fn parsePort(s: string) throws -> int {
    if s == "" {
        throw Error("empty port")            // the built-in Error has a message
    }
    let n = int(s)
    if n < 1 || n > 65535 {
        throw Error("port {n} out of range")
    }
    return n
}

fn loadPort(path: string) throws -> int {
    let text = try readConfig(path)          // try passes the error up to the caller
    return try parsePort(text)
}
```

Three ways to handle an error:

```swift
let port = try parsePort(s)                  // pass it up: the enclosing function must throw

let port = try parsePort(s) catch e {        // handle it here; e is the error
    println("bad port: {e.message}")
    8080                                     // the last line gives the value
}

let port = try? parsePort(s) ?? 8080         // try? gives nil instead of the error
```

**Typed errors.** `throws(E)` names an enum, so callers can `match` every kind of failure:

```swift
enum LoadError {
    notFound(path: string)
    denied
}

fn open(path: string) throws(LoadError) -> File {
    throw .notFound(path: path)
}

let file = try open(path) catch e {
    match e {
        notFound(p) => File.empty(p)
        denied => File.empty("locked")
    }
}
```

- `try` covers every throwing call in the expression after it: `try save(load(path))`, `try a() == b() && ready`. A `??` right after the first operand is outside it, so `try? parse(s) ?? 0` gives `0` when parsing fails. Nothing after a failing call runs.
- A `catch` block that gives a value ends with an expression of the try's type, or leaves with `return`, `break`, `continue`, `throw` or `panic(...)`. Without a value it is a statement: `try save(x) catch e { println(e.message) }`.
- A typed error passed up through a plain `throws` function becomes an `Error` whose message describes it, such as `LoadError.notFound(path: "a.txt")`. The same happens when a function that throws an enum is passed where a plain `throws` function is expected: `run(open)` with `run(f: fn() throws -> int)`. Passing it up through a function that throws a different enum is an error: catch it there.
- A catch receives the enum when every call in the try throws the same enum, and `Error` otherwise.
- Closures and function types can throw too: `fn(int) throws -> int`. A closure passed where a throwing function is expected may throw. Async ones are written `async fn(int) throws -> int`.
- `fn main() throws` lets errors reach the top: the program prints `error: <message>` and exits with code 1.
- Errors are passed back like return values, not by unwinding the stack, so code that doesn't throw pays nothing and a `try` costs one check after each call.

## Async

An `async fn` can wait for other work with `await` without blocking the program: while it waits, other tasks and timers run. Its result type is the plain value, as in Dart.

```swift
import "vex:time"

async fn fetch(url: string) throws -> string {
    await time.sleep(100)                    // pauses this function only
    return "page of {url}"
}

async fn main() throws {
    let page = try await fetch("a.com")      // await gives the value; try handles the error
    println(page)
}
```

Calling an async function without `await` starts it right away and gives a `Future<T>`, so several can run at once:

```swift
let a = fetch("a.com")                       // Future<string, Error>; both are running now
let b = fetch("b.com")
let pages = try await all([a, b])            // [string], in the order given
let first = try await any([fetch("x.com"), fetch("y.com")])   // the first to finish
```

- `Future<T>` holds a value of `T` once it is done; `Future<T, E>` can also fail with `E`, which is `Error` or an enum. A future can be stored, passed and awaited any number of times.
- A started task runs until it waits on something that isn't ready, then its starter goes on. An `await` on something already done, such as a receive from a channel that holds a value or a read whose data has arrived, doesn't wait, on every system. Data that another socket just wrote may still be on its way, and when it arrives depends on the system: code that needs an order waits for it.
- `await` works on a call of an async function, which runs it here, or on any future. Code that can fail needs `try`, `try?` or `try ... catch` around the await, as with other calls.
- `all(futures)` gives a future of every value, failing at the first error; with `Future<void>` it gives `Future<void>`. `any(futures)` gives the first to finish.
- `async fn main()` runs as the first task. The program ends when main is done and nothing else is pending: tasks still running keep it alive, and so do the timers they wait for. A task waiting on a socket, a channel or another future counts as running, on every system. A plain `fn main()` can start tasks too, and they run after it returns.
- `run(future)` waits for a future from code that isn't async, running the other tasks meanwhile: `let page = try run(fetch("a.com"))`. Async functions use `await` instead.
- Methods, static methods and interface methods can be async; `extern fn` and `export fn` can't be. A struct method that implements an async interface method must be async too.
- Each task has its own stack, so an `await` deep inside nested calls costs no more than one at the top, and code that doesn't await pays nothing. A task's stack holds 4 MB (1 MB on Windows), less than the main thread's, so very deep recursion fits better in plain `main`.
- Apps with their own run loop, such as iOS and Android, call the C function `int64_t vex_poll(void)` from it. It runs everything that is ready and returns the milliseconds until the next timer, or -1 when nothing is pending; `vex_poll_until(deadline_ns)` stops between tasks once the deadline passes, to keep within a frame. Such apps build the program as a library (see Libraries for a host app). It must be called from the run loop, never from C that async code called: that stops the program with `vex_poll called from async code; call it from the platform's run loop`, since a task can't run the loop it is part of.
- `all`, `any` and `run` are ordinary names: a function of the program with the same name replaces them.

**Async closures and function values.** `async fn(T) -> R` is the type of an async function used as a value. Calling such a value works like calling an async function: `await` gives the result, and a call without `await` gives a future.

```swift
let load: async fn(string) throws -> string = fetch     // an async function as a value
let page = try await load("a.com")
let later = load("b.com")                                // Future<string, Error>

let save = async fn() {
    await api.post(form)
}

fn button(label: string, action: async fn()) { ... }
button("Save") {
    await save()                // the block is async, since button expects an async fn
}

interface Repo {
    async fn find(id: int) -> User?
}
let user = await repo.find(7)
let tear = repo.find            // async fn(int) -> User?
```

- A closure is async when written `async fn(...)`, or when it is passed or assigned where an async function is expected, such as a trailing block. Only async closures can `await`.
- A plain function can be used where an async one is expected; it simply never waits. An async function can't be used where a plain one is expected.
- Async methods can be torn off like other methods, and `isolate.run` and `isolate.spawn` take async closures and functions, running them on the isolate's own loop.

**Cancellation and timeouts.** `f.cancel()` stops the task behind a future. A timeout gives `nil` when the time runs out, and cancels the late task.

```swift
let req = fetch(url)
println(req.isDone)             // false: still running
req.cancel()                    // fetch stops at its next await
println(req.isCancelled)        // true
println(req.isDone)             // true

let page = await time.timeout(fetch(url), 5000) ?? "offline"

async fn loadScreen() {
    let a = fetch("a")          // started by loadScreen
    let b = fetch("b")
    show(await a, await b)
}
let screen = loadScreen()
screen.cancel()                 // cancels a and b too
```

- A cancelled task stops at its next `await` that waits for a future or a timer; the code after it never runs, but its deferred blocks do, as Swift and Kotlin run `defer` and `finally`. An `await` inside them returns at once: it gives the value of a future that has finished and of an async function that returns without waiting, also in the async functions the block calls, and a timer such as `time.sleep` ends at once. An `await` with no value to give, of a future still running or of an async function that had to stop, ends that deferred block, after the blocks deferred inside it, and the code goes on with the next one; an `await` of a `Future<void>` just returns. A `for await` loop inside them ends. Work that never awaits runs to its end.
- A task waiting for a cancelled future stops too, so cancellation reaches the code that needed the result. In code that isn't async, `run` of a cancelled future stops the program with an error; check `f.isCancelled` first.
- Cancelling a task also cancels every task it started that is still running, and theirs in turn.
- `time.timeout(f, ms)` is a future of the value as an optional: the value when `f` finishes in time, otherwise `nil`. Errors from `f` still need `try`. For a `Future<void>` it gives whether `f` finished. A future whose value is already optional can't be timed out, since `nil` would be ambiguous.
- `f.isDone` is `true` once the future has settled in any way: with its value, with an error or cancelled, as Kotlin's `isCompleted` and Java's `isDone`. Code that isn't async, such as a platform's run loop calling `vex_poll`, uses it to see whether a result is ready without waiting.
- Cancelling a future that is already done does nothing. A future from `isolate.run` can be cancelled, which drops its result, but the other isolate finishes its work.

**Task scopes.** A `TaskScope` owns tasks that outlive the code that started them, as Kotlin's `CoroutineScope` does. `launch` starts a task in the scope and gives its future; `cancel()` stops every task of the scope at once.

```swift
struct CartStore {
    let scope = TaskScope()

    fn save(cart: Cart) -> Future<void, Error> {
        return scope.launch { try await api.put(cart) }
    }

    fn close() {
        scope.cancel()              // stops the saves still running
    }
}

button("Save") {
    await store.save(cart)          // leaving the screen cancels this handler, not the save
}

test "saves" {
    let store = CartStore()
    store.save(Cart())
    run(store.scope.join())         // waits for every task of the scope
}
```

- `scope.launch { ... }` works from async code and plain code alike, and the task runs at once until it first waits, as a call of an async function without `await` does. The block is async; it throws, giving a `Future<T, Error>`, when a `try` or `throw` can leave it. `launch(f)` also takes an async function without parameters.
- A launched task isn't a child of the task that launched it: cancelling that task doesn't reach it, and the launcher may finish first. A task the launched one starts is its child, as usual; if it is still running when its parent ends, it joins the scope.
- `cancel()` cancels each live task, oldest first, which stops at its next `await` and runs its deferred blocks, as `f.cancel()` does. A `launch` on a cancelled scope gives a cancelled future and never runs its block. `isCancelled` tells whether `cancel()` was called.
- `await scope.join()` waits until the scope has no tasks left, including those launched while it waits; tests use `run(scope.join())`. A task of the scope, or a task one of them started, can't call it, since it would wait for itself: that stops the program with an error.
- An error a task doesn't catch stays in its future and doesn't cancel the others; awaiting the future gives it, as for any task.
- `taskCount` is the number of tasks of the scope that haven't finished. A task leaves the scope when it ends, and the scope allocates nothing for it. A scope belongs to its isolate, so isolates and channels can't carry one.

**Streams.** A `Stream<T>` gives values over time; it is the async counterpart of a [generator](#iterables-and-generators). An `async fn` that returns a stream gives each value with `yield`, and `for await` reads them.

```swift
async fn ticks(n: int) -> Stream<int> {
    for i in 0..n {
        await time.sleep(100)
        yield i
    }
}

for await t in ticks(3) {
    println(t)                  // 0, 1, 2
}

let taps = StreamController<Point>()
button.onTap { p in taps.add(p) }
for await p in taps.stream {    // ends after taps.close()
    draw(p)
}
```

- Calling a stream function gives its stream at once, without `await`. Its body starts when the stream is first read, and pauses at each `yield` until the reader takes the value.
- `for await` works only in async code. Leaving the loop early, with `break`, `return` or an error, stops the stream: a stream function stops at its next `yield` or `await`, and runs its deferred blocks before the code after the loop, as a generator does.
- A stream function ends its stream by finishing its body or with a bare `return`. It can't `throw` yet; catch errors inside it, or yield a result value.
- A `StreamController<T>` makes a stream that other code fills: `add(value)` queues a value, `close()` ends the stream once the queued values are read, and `isClosed` tells whether it was closed. Adding to a closed controller is a runtime error.
- A stream has one reader at a time. Streams belong to the isolate that made them, so channels can't carry them.

## Isolates

Isolates run code in parallel on other cores. Each has its own memory and its own event loop, so there are no locks and no data races: values pass between isolates as copies.

```swift
import "vex:isolate"

async fn main() {
    let photos = load()
    // runs on another core; photos is copied there
    let thumbs = await isolate.run(fn() -> [Image] {
        return photos.map(fn(p) => shrink(p))
    })
    println(thumbs.len)
}
```

`isolate.run(f)` gives a `Future<T>` of what `f` returns, or `Future<T, E>` when it throws. It takes a closure or the name of a top-level function with no parameters. What the closure uses is copied when it starts. Its result, or its error, comes back without a copy: the isolate ends with it, so the memory holding it is handed to the waiting isolate, which takes it in in time that doesn't grow with the result's size. The program sees what a copy would give, frozen lists, maps and sets included, which come back changeable. The result is copied instead when the isolate still has tasks pending or callbacks that C was given and hasn't released, or when it holds a constant, which belongs to the main isolate.

**Channels** carry messages between isolates that keep running. `isolate.spawn(f)` starts an isolate that runs until `f` and its tasks are done:

```swift
fn worker(jobs: Channel<int>, out: Channel<string>) {
    while let n = jobs.receiveSync() {      // waits; nil once jobs is closed and empty
        out.send("done {n}")
    }
    out.close()
}

async fn main() {
    let jobs = Channel<int>()
    let out = Channel<string>()
    isolate.spawn(fn() { worker(jobs, out) })
    jobs.send(1)
    jobs.send(2)
    jobs.close()
    while let msg = await out.receive() {   // string?: nil once out is closed and empty
        println(msg)
    }
}
```

- `send(x)` copies `x` into the channel and never waits. Sending on a closed channel stops the program.
- `await receive()` waits without blocking the isolate: its other tasks keep running. `receiveSync()` blocks the whole isolate, which suits workers that do nothing else.
- `close()` lets receivers finish: messages already sent are still delivered, then each receive gives nil.
- Cancelling a `receive()` future leaves its message in the channel for the next receive. A task's pending receives are cancelled with the task.
- A channel is shared, not copied: every isolate that has it sees the same messages. Several workers can receive from one channel, and each message goes to one of them.
- Ints, floats, bools, strings, lists, maps, optionals, structs and enums are copied, deeply. Objects shared or in cycles stay shared and cyclic in the copy. Functions, futures, C handles and interface values can't be copied, and using them in an isolate's closure, its result or a channel is a compile-time error.
- The program ends when `main` and its tasks are done, even if spawned isolates are still running. Keep `main` waiting on a channel when it needs their results.
- `isolate.cores()` gives the number of processor cores, for sizing a pool of workers.
- The memory an isolate used is freed when it ends, except what holds an `isolate.run` result, which joins the waiting isolate's heap. A channel is freed once no isolate can reach it any more, no receive waits on it and no message on its way holds it; a channel inside a message that is never received is kept until the program ends.

## Tests

A `test` block names a test and holds its code. `vex test` runs every test of the project, or of one file; other builds leave tests out.

```swift
// math_test.vx
test "adds two numbers" {
    expect(add(2, 3) == 5)
}

test "parses a list" throws {
    let xs = try parse("[1, 2]")
    expect(xs.len == 2, "two items")
}
```

```text
$ vex test
✓ adds two numbers
✗ parses a list
  math_test.vx:7: expect(xs.len == 2)
    two items
    left:  3
    right: 2

2 tests: 1 passed, 1 failed
```

- Tests go in any file, or in files ending in `_test.vx`, which only `vex test` reads. Both see the private declarations of their module.
- `vex test` runs the tests of every module of the project, each module on its own, so each sees its own private declarations: the root module, then each module folder with tests, with `=== folder` before each and an `ok` or `FAIL` line for each at the end. `vex test models` (or `vex test lib/src/state`) runs one module folder's tests. `vex test main_test.vx` for a file beside `package.toml` builds the whole project, so the file's tests see the rest of the root module, and runs only that file's tests. A project whose only tests are in the root module prints just those, as before.
- Tests can also go in a `test/` folder beside `package.toml` that mirrors the modules: `test/x_test.vx` tests the root module and `test/src/state/x_test.vx` tests `lib/src/state` (or `src/state` without the `lib/` layout). Such a file belongs to the module it mirrors, as if it were in its folder: it sees the module's private declarations, and its folder imports are relative to the module's folder. Only `_test.vx` files are read there.

```
ui/
  lib/
    ui.vx
    src/state/state.vx
  test/
    ui_test.vx               // tests package:ui
    src/state/state_test.vx  // tests lib/src/state, sees its private names
    support/fakes.vx         // helpers for any test: import "test/support"
```

- Tests, and modules under `test/`, can import their own package as its users do, `import "package:ui"` and `import "package:ui/testing"`, as in Dart; the package's other code imports its modules by path.
- Code that several tests share goes in a module under `test/`, such as `test/support`. A test file anywhere in the project imports it as `import "test/support"`, a path from the project's folder whatever the test's own place. It belongs to the package, so it sees `internal` names, and it imports the package's modules relative to its own folder (`import "../../lib/src/state"`). Only tests and bench programs can import it: `vex build`, `vex run` and the package's users never compile it, and importing it from other code is an error.
- Benchmark programs go in a `bench/` folder beside `lib/` and `test/`. Each `bench/<name>.vx` file, or `bench/<dir>/` folder of files with a `main`, is a program that belongs to the package as test code does: it sees `internal` names, can implement the package's sealed interfaces (its types, like test types, don't count toward the package's matches, and one that reaches a match with no arm for it stops the program), imports the package's modules by path (`import "../lib/src/state"`) or by name (`import "package:ui"`, `import "package:ui/testing"`), and can `import "test/support"`. `vex run bench/layout.vx` (or `vex run bench/layout` for a folder) builds it as `vex build` does, so `os.isDebug` is false and stack traces are left out; `vex run --debug bench/layout.vx` builds it for debugging, and `vex build bench/layout.vx -o layout` writes it. `vex check ui` checks the bench programs with the package; `vex test`, `vex build` of the package and the package's users never compile them, and only bench programs can import modules under `bench/`.

```
ui/
  lib/ui.vx
  test/support/fakes.vx
  bench/
    layout.vx                // vex run bench/layout.vx
    scroll/main.vx           // vex run bench/scroll
```

- Integration tests, which drive the whole app as a user would, go in an `integration_test/` folder beside `package.toml`, as in Flutter. Each folder in it is a test module of its own rather than a mirror: its files, `_test.vx` or not, hold `test` blocks, and like modules under `test/` they can import the project's own package (`import "package:app"`), `vex:testing`, `test/support`, and folders of `integration_test/` (`import "helpers"`). Only other modules of `integration_test/` can import them, so they are never part of the app: `vex build`, `vex run` and the package's users never compile them.
- A plain `vex test` and `vex test ./...` leave `integration_test/` out, since integration tests are meant to run on devices. For now, `vex test integration_test` runs that folder's tests on this computer, `vex test integration_test/flows` a folder inside it, `vex test integration_test/app_test.vx` one file's tests, and `vex test integration_test/...` every folder with tests. `vex check` checks them with the project.

```
app/
  main.vx
  test/main_test.vx
  integration_test/
    app_test.vx              // vex test integration_test
    flows/checkout_test.vx   // vex test integration_test/flows
    helpers/helpers.vx       // import "helpers"
```

- `expect(cond)` reports a failure and lets the test go on, so one run shows every problem. When `cond` compares two values (`==`, `!=`, `<`, `<=`, `>`, `>=`), the failure shows both; an optional second argument adds a message. `expect` only works in tests.
- A test with `throws` may use `try`; an error passed up out of it fails the test.
- `@expectFatal("text")` on the line before a test makes it pass only when it stops with a fatal runtime error whose message contains the text, as Rust's `#[should_panic(expected = ...)]` does: an index out of range, a `panic`, a failed `assert`, an integer overflow or division by zero, running out of memory, in the test's own code or in an isolate it started. `@expectFatal` alone accepts any fatal error. The test fails when it ends without one, when the message doesn't contain the text (the error is shown below what was expected), or when an `expect` failed before it. An error thrown out of a `throws` test isn't a fatal error, and a crash in C code or a stack overflow fails the test as before. The error's hooks (`os.onFatalError`) don't run.

```swift
@expectFatal("out of range")
test "rejects an index past the end" {
    let xs = [1, 2, 3]
    println(xs[5])
}
```

```text
✓ rejects an index past the end
✗ pops an empty stack
  expected a fatal error containing "empty stack", but the test ended without one
```
- `@debugOnly` on the line before a test runs it only where `os.isDebug` is `true`, as in a plain `vex test`. Under `vex test --release` it isn't run: it prints `- name (skipped: debug only)`, the summary counts it, as in `3 tests: 2 passed, 0 failed, 1 skipped`, and it doesn't change the exit status. Use it for tests of checks that only debug builds make, such as code under `if os.isDebug { ... }`. Its body may use [debug-only fields](#structs), and a release build compiles none of it. It takes no arguments, goes with `@expectFatal` in either order, and works with `-filter` and in test libraries built with `--archive`.

```swift
@debugOnly
@expectFatal("negative count")
test "checks the count in debug builds" {
    makeList(-1)
}
```

- Each test runs in its own process, so a runtime error or crash fails that test and the others still run (a test library run by a host app is the exception; see below). `vex test -filter parse` runs only the tests whose names contain `parse`. A test that runs longer than 30 seconds fails, and the others still run; `vex test -timeout 120` sets another limit. Before it is stopped, it prints the stack of every task to standard error, except on Windows and in a test library.
- A test can't await; use `run(future)` to wait for async work.
- The exit status is 1 when a test fails.
- `vex test --release` builds the tests as a plain `vex build` builds a program: `os.isDebug` is `false`, so `if os.isDebug { ... }` code is left out and tests marked `@debugOnly` are skipped, and stack traces are left out too (tests are optimized with `-O3` in both modes). It works with every target, a file, a module folder, a project and `./...`, and with `-filter`, `--update-snapshots` and `--sanitize`, which adds the flags the sanitizers need but keeps `os.isDebug` `false`; with `--debug` it is a usage error. A failing test is still reported by name, and a failing `expect` still shows its own file and line and both compared values, since those are built into the test rather than read from a stack trace. A runtime error in a test shows the line it happened on, without the `at` lines of the calls that led there, so an `expect` or error inside a helper names the helper's line, not the test's.
- `vex test ./...` runs the tests of every project folder under the current one, each with its own `package.toml`, such as a package and the examples inside it, and of every module with tests in each, one at a time, then lists each as `ok`, `FAIL`, or `-` when a project has no tests, with a count. With `-filter`, a module where no test matches is listed with `-` rather than failing. `vex test packages/...` starts from another folder. Folders starting with `.` or `_` and `testdata` folders are skipped, and the exit status is 1 when any folder fails.

**Tests on an Android device.** `vex test --target android-arm64` (or `android-armv7`, `android-x64`) builds the tests for Android and runs them on a phone or emulator through `adb`, found on the `PATH` or in the SDK's `platform-tools` (`$ANDROID_HOME`). It prints what `vex test` prints on this computer, with the same exit status.

```
$ vex test --target android-arm64 --serial R5CT123 calc_test.vx
Running the tests on R5CT123 (android-arm64)
✓ adds
✓ subtracts

2 tests: 2 passed, 0 failed
```

- With one device connected it is used; with several, `--serial <serial>` or `$ANDROID_SERIAL` names one and the error lists them. A device that is `unauthorized` (accept the USB debugging prompt) or `offline` (reconnect it) says so. After the choice every `adb` call carries `-s <serial>`, and vex never starts, stops or restarts the adb server: it stops with a message when none listens on `$ANDROID_ADB_SERVER_ADDRESS`:`$ANDROID_ADB_SERVER_PORT` (default `127.0.0.1:5037`; start one with `adb start-server` or open Android Studio) or when its version differs from the adb found, since adb would then replace it. `--min-os` is the API level the tests are built for, as for `vex build`; the device needs Android 7.0 (API 24) or later, whose `adb shell` reports exit codes.
- Runs take turns on a device, whichever tool starts them: while it copies and runs, vex holds an exclusive lock on `~/.vex/device-locks/<serial>.lock` (or the folder `$VEX_DEVICE_LOCK_DIR` names), writing `holder`, `pid`, `start` and `purpose` lines into it, and empties it when done. A run that finds the device held waits up to `$VEX_DEVICE_LOCK_WAIT` (a duration such as `30m`, or seconds; default 10 minutes), then fails with the holder's name and purpose. A process that ends releases the lock whatever the file still says.
- The device's ABI must match the target (`arm64-v8a`, `armeabi-v7a` or `x86_64`); a phone that only runs arm64 can't run `android-armv7`, and the error names both.
- Each run copies the test program, and for a project its files except hidden ones (up to 128 MiB), into a new folder under `/data/local/tmp`, runs the tests with the project's copy as the working directory, so `testdata/in.txt` is found where tests expect it, and removes that folder, and nothing else, when the run ends, fails, times out or gets `Ctrl+C`. `Ctrl+C` stops the tests on the device too. `-filter` and `-timeout` work as on this computer, and so do standard input, the `VEX_` variables (passed on) and the exit status. Standard output and error are kept apart and arrive byte for byte; arguments and variables are quoted for the device's shell. A test process that a signal ends reports it as on this computer (`the program crashed (segmentation fault); this is a bug in vex`), and a lost connection is an error, not a test result.
- `testing.testFile` is a path on this computer, which the device doesn't have, so snapshot helpers that open it fail there, and `--update-snapshots` is refused since the files would be written on the device. Run snapshot tests on this computer, or give them files under `testdata`. `-o` and `--serial` without a device, and `--serial` with `--archive`, are errors.
- `go test ./tests -target android-arm64` runs the examples and run tests on a device the same way, one folder per program, a few at a time, with `-serial <serial>` or `$ANDROID_SERIAL` to choose among several devices; `-runner` still overrides it.

**Tests in a host app.** On iOS, where vex can't start programs, tests run inside an app. `vex test --target ios-sim-arm64 --archive` builds them into a static library and a header, as `vex build --archive` builds a program, with `int vex_test_main(int argc, char **argv)` in place of `main`; `vex test --target ios-arm64` without `--archive` is an error suggesting it. Without `--target`, it builds a library for this system, and any `--target` with an operating system works as it does for `vex build`, with `--min-os`, `--release`, `--debug` and `-o`:

```text
$ vex test --target ios-sim-arm64 --archive calc_test.vx
Built libcalc_test.a and its header calc_test.h
Link it with: -lm
```

```c
#include "calc_test.h"

int main(int argc, char **argv) { return vex_test_main(argc, argv); }
```

- `vex_test_main` does everything itself: it starts the runtime, so the host calls neither `vex_start` nor `vex_poll`, runs the tests on the calling thread, prints what `vex test` prints, the summary included, and returns the exit status `vex test` would: 0 when every test passed, 1 when one failed, 2 for bad arguments. A host's `main` is that one line; call it once.
- It reads `vex test`'s flags from its arguments: `-filter text`, `-timeout seconds` and `--update-snapshots`, with one dash or two and the value after a space or `=`. `vex test --archive` itself takes none of them, since they choose how a run goes, not how the library is built.
- iOS can't fork, so the tests run one after another in the host's process, not each in its own. A failing `expect` or an error thrown out of a test fails that test and the run goes on, but a runtime error or crash ends the whole run: the failing test is named and the error printed, the tests after it don't run and no summary follows, and the exit status is 1. A test past its timeout ends the run the same way. Tests share the process, so variables outside functions keep what earlier tests set.
- For the same reason a test marked `@expectFatal` is skipped there, since the error it waits for would end the run: it prints `- name (skipped: it expects a fatal error, which would end this process)`, the summary counts it, as in `3 tests: 2 passed, 0 failed, 1 skipped`, and it doesn't change the exit status. Run it with `vex test` on the Mac. Tests run under the debugger, all in one process too, skip it the same way.
- The library's name comes from the file or project, `libcalc_test.a` for `calc_test.vx`, or from `-o`. A project with tests in several modules, or `./...`, builds a library for each module, each with its own `vex_test_main`, into the current folder or the folder `-o` names, such as `libui_test.a` and `libui_lib_src_state_test.a`; a host links one of them.
- `testing.testFile` is the path the test file had when the library was built. The iOS Simulator sees the Mac's files, so snapshot helpers compare and, with `--update-snapshots`, write there as on the Mac; on a device that path doesn't exist, and reading or writing it throws as for any missing file.

**Test clock.** Code that sleeps, sets timeouts or reads the time can be tested without waiting. `time.testClock()` gives the test a clock that moves only when told to; `advance(ms)` moves it forward:

```swift
import "vex:time"

test "retries after a second" {
    let clock = time.testClock()
    let job = fetchWithRetry()      // sleeps 1000 ms after a failure
    clock.advance(999)
    expect(attempts == 1)
    clock.advance(1)                // the sleep ends, and the retry runs
    expect(attempts == 2)
    expect(run(job) == "ok")
}
```

- From then on `time.nanos()`, `time.unix()`, `time.sleep`, `time.timeout` and `datetime.now()` read the test clock. It starts at 2000-01-01 00:00 UTC, so dates are the same on every run; `time.testClock(unix: 1700000000)` starts it elsewhere. The time zone stays the system's.
- `clock.advance(ms)` completes each timer due by then in order, and runs the tasks it wakes before moving on to the next, all without real waiting.
- When nothing can run and only timers are left, as in `run(future)` or at the end of the test, the clock jumps to the next timer, as Kotlin's `runTest` does. A test waiting for a file, the network or another isolate keeps its time until that comes.
- A test starts its clock once. Timers set before it keep the time left until they are due. Async code can't call `advance`, and other isolates keep the real clock.
- The clock only works in tests run by `vex test`; elsewhere `testClock()` stops the program. Other builds leave its code out, so it costs normal programs nothing.

**Snapshot tests.** `vex:testing` tells the running test about itself, so a helper can keep what code produces in a file beside the test and compare later runs with it, as Flutter's golden files and Jest's snapshots do. `vex test --update-snapshots` asks helpers to write their files instead of comparing:

```swift
// test/support/snapshots.vx
import "vex:fs"
import "vex:testing"

/// Compares [actual] with the running test's snapshot, or writes it.
pub fn matchSnapshot(actual: string) throws -> bool {
    let file = testing.testFile
    let cut = file.lastIndexOf("/") ?? file.lastIndexOf("\\") ?? 0
    let path = file[..cut] + "/{testing.testName}.snap"
    if testing.updateSnapshots {
        try fs.write(path, actual)
        return true
    }
    return try fs.read(path) == actual
}
```

```text
$ vex test --update-snapshots     # writes the snapshots
$ vex test                        # compares with them
```

- `testing.updateSnapshots` is `true` when the tests run with `--update-snapshots`, which works with every target: a file, a module folder, a project and `./...`, and with `-filter`.
- `testing.testFile` is the absolute path of the source file that declares the running test, whether it sits beside the module or under `test/`; in a test library, the path it had when the library was built. It has the system's own separators, `\` on Windows, so it can go straight to `vex:fs`.
- `testing.testName` is the running test's name, as written after `test`.
- Only code that `vex test` builds can import `vex:testing`: test files and modules under `test/` such as `test/support`. A public module of a package, such as `package:ui/testing`, may import it too, which makes that module test support: tests and the package's `bench/` programs can import it, `vex check` of the package accepts it, and importing it from other code is an error, `package:ui/testing uses vex:testing, so only tests can import it`. Bench programs may import `vex:testing` directly too; outside a test, `updateSnapshots` is false and `testFile` and `testName` are empty. Anywhere else, such as the root module or `lib/src`, importing it is an error, `vex:testing is only for tests`.

## Documentation

A `///` comment on the lines right above a declaration documents it: a type, case, field, method, property, function, constant, type alias or extension. A `///` comment at the top of a file, before the imports and set apart from the first declaration by a blank line, documents the module. Doc comments are Markdown, as in Dart: paragraphs, lists, `code`, fenced code blocks, **bold**, *italic*, [links](https://example.com), and references in square brackets, which become links.

````swift
/// Flat shapes and their areas.

/// A circle. Its [area] grows with the square of [radius].
///
/// ```
/// let c = Circle(radius: 2.0)
/// ```
pub struct Circle {
    /// The distance from the centre to the edge.
    pub radius: float

    /// Returns the area, in square units.
    pub fn area() -> float => 3.14159 * radius * radius
}
````

```text
$ vex doc                      # HTML pages in doc/, one per module, and an index
$ vex doc shapes -o site       # the project in shapes/, written to site/
$ vex doc --text               # an overview in the terminal
$ vex doc Circle               # one declaration, like go doc
$ vex doc Circle.area
$ vex doc vex:json Json        # the standard library too
```

- `vex doc` documents the `pub` declarations of the project's modules; the standard library is documented with `vex doc vex:name`. A root module without any `pub` declaration, such as a program of one file, has all its declarations documented.
- Signatures are shown without bodies, and constants with their values: `fn add(a: int, b: int = 1) -> int`, `const limit = 10`.
- `[Name]` refers to a declaration of the module, `[Type.member]` to a member, and `[module.Name]` to a declaration of another module of the project. Inside a type, `[member]` refers to its own members, and in a function `[param]` to a parameter. A reference that names nothing is shown as code, with a warning.
- The pages are plain HTML and CSS, without scripts or anything loaded from elsewhere, and follow the system's light or dark appearance. Links keep only relative, `http`, `https` and `mailto` addresses; any other, such as `javascript:`, leaves just the link's text.

**API description.** `vex build --emit-api api.json` writes the package's pub API as JSON, for tools that generate code from it, such as Swift and Kotlin wrappers for a library a host app embeds. It is built from what `vex doc` documents, so the two can't disagree, and its format is described by [docs/design/api.schema.json](design/api.schema.json).

```text
$ vex build --emit-api api.json              # the API alone; nothing is built
$ vex build --emit-api api.json --archive    # the API and the library
$ vex build --emit-api - ui                  # to standard output
$ vex doc --json ui                          # the same, beside the other forms of the docs
```

```json
{"kind": "function", "name": "open", "id": "open", "visibility": "pub",
 "signature": "fn open(name: string, retries: int = 3) throws(HostError) -> ScreenId",
 "location": {"file": "lib/hostkit.vx", "line": 12, "column": 5},
 "params": [{"name": "name", "type": {"kind": "builtin", "name": "string"}},
            {"name": "retries", "type": {"kind": "builtin", "name": "int"}, "default": "3"}],
 "result": {"kind": "named", "module": "", "name": "ScreenId"},
 "throws": {"kind": "named", "module": "", "name": "HostError"}}
```

- The output starts with `"version": 1`, which changes only when an older reader could misread it; new fields can appear without it. It is indented, sorted and the same on every run and every computer, with file paths relative to the project as `#callerLocation` gives them, so it can be committed and diffed.
- Modules come root first, then by path; declarations sorted by `id`, the fragment of their `vex doc` page. Fields and enum cases keep the order they are declared in, since that is the order of the memberwise constructor and of the JSON keys; methods, properties, operators and constants are sorted by `id`.
- Types are trees, not text: `builtin` (`int`, `string`, `Codable`, `int32`, ...), `named` with the `module` path that lists the declaration (`""` for the root module, `vex:core` for the core module), `typeParam`, `optional`, `list`, `array`, `map`, `record`, `function`, and `opaque` with text for a type none of these fit. Each of a declaration's `typeParams` has its `name`, its `constraints` and, when it has one, its `default` type. A field or constant declared without a type gets the one the checker inferred. A plain `throws` throws `{"kind": "builtin", "name": "Error"}`. The `signature` of each declaration is there for display.
- A parameter's `name` is its argument label; a `default` is the value in source form, or `…` when it is long. `internal` parameters are left out, as `vex doc` leaves them out.
- A re-exported declaration is listed in the module that exports it, with `reexportedFrom` naming the module that declares it, and types naming it point at the exporting module. Modules under `lib/src` aren't listed.
- `internal` and private declarations are left out. Fields say who can read them (`visibility`), who can change them (`setter`: `pub`, `internal`, `private`, or `none` for `let`) and whether code outside the package passes them to the constructor (`initParam`), so a `pub(init)` field is `"visibility": "private", "initParam": true`. A struct that derives `Codable` lists all its fields, private and internal ones included, since each is a key of its JSON; `"codable": "derived"` or `"custom"` says which, and an enum's `rawType` and each case's `rawValue` and `payload` give its JSON form.
- `conformances` lists the interfaces the declaration's header names, as `vex doc` shows them: `Identity` appears as itself, and gives `Equatable` and `Hashable` by identity rather than by fields. `@deprecated` gives `"deprecated": {"message": "..."}`, `@nonExhaustive` `"nonExhaustive": true`; the `doc` is the comment as written, without the deprecation note `vex doc` adds.
- An `export fn` is listed with `"export": true` and its C name in `cName`, `pub` or not, since C code calls it either way.
- `[links]` in doc comments are listed in `links` with what each names: a `declaration` with its `target` module and `id`, a `parameter`, a `builtin`, or `unresolved`.
- Unlike `vex doc`, it stops at a type error rather than describe a program whose types aren't known.

## Built-ins

| Name | Description |
|---|---|
| `print(a, b, ...)` / `println(...)` | Print values separated by spaces. Standard output passes each line on when it ends, to a terminal or a pipe alike, so `vex run app.vx \| tee log` shows progress as it happens; into a regular file (`> out.txt`) it is fully buffered, which is many times faster, and everything is written by the time the program exits. `os.stdout.flush()` writes out a line not yet ended. Standard error isn't buffered |
| `eprint(...)` / `eprintln(...)` | Print to standard error, for warnings and problems, in the same way |
| `input(prompt)` | Read a line from standard input; the prompt is optional |
| `int(x)`, `float(x)`, `str(x)` | Convert between types; `int` and `float` ignore spaces around the number, and stop the program if the text isn't one |
| `int.parse(s)`, `float.parse(s)` | Parse text that may not be a number, giving `int?` and `float?`: `int.parse(field.text) ?? 0`. `int.parse(s, radix: 16)` reads other bases from 2 to 36 |
| `str(n, radix: 16)` | An int in another base from 2 to 36, with lowercase letters: `str(255, radix: 16)` is `"ff"` |
| `int.max`, `int.min`, `float.infinity`, `float.nan` | Limits and special values; constants can use them |
| `x.isNaN`, `x.isFinite`, `x.toFixed(2)` | Float members. `toFixed` gives text with exactly that many digits after the point, from 0 to 20, rounding halves away from zero as in Dart: `2.5.toFixed(0)` is `"3"` |
| `panic(msg)`, `assert(cond, msg)` | Stop the program with a message; `assert`'s message is optional |
| `expect(cond, msg)` | In tests, report `cond` as failed without stopping the test; see [Tests](#tests) |
| `list.len`, `.push(x)`, `.sort()`, `.filter(f)`, `.map(f)`, `.join(sep)` and the rest | List members; see [Lists](#lists) |
| `map.len`, `.isEmpty`, `.keys`, `.values`, `.entries`, `.contains(k)`, `.remove(k)`, `.getOrPut`, `.update`, `.filter`, `.mapValues` | Map members; see [Maps](#maps) |
| `set.len`, `.contains(x)`, `.insert(x)`, `.remove(x)`, `.union(s)` and the rest | Set members; see [Sets](#sets) |
| `s.len`, `.isEmpty`, `.upper()`, `.lower()`, `.capitalize()`, `.contains(x)` | String members. `len` counts Unicode code points, so an emoji with a modifier counts as more than one. `upper` and `lower` follow the case mappings of Unicode 15.0 for every script, whatever the system's locale, including those that change the length: `"straße".upper()` is `"STRASSE"`. `capitalize` puts the first character in title case, which is upper case for most letters |
| `.graphemeCount`, `.graphemes()` | The characters a reader sees, as Swift counts them: Unicode's grapheme clusters, which keep an accent with its letter and an emoji sequence or flag whole. `"👍🏽".len` is 2 and `"👍🏽".graphemeCount` is 1; `"🇯🇵🇫🇷".graphemes()` is `["🇯🇵", "🇫🇷"]` |
| `.split(sep)`, `.split(sep, limit: n)` | The parts between each `sep`. With a `limit` above 0, as in Kotlin, at most that many parts, the last holding the rest: `"k=v=w".split("=", limit: 2)` is `["k", "v=w"]` |
| `.replace(old, with)`, `.trim()`, `.trimStart()`, `.trimEnd()` | New strings: every `old` replaced; spaces, tabs and line endings removed from the ends |
| `.startsWith(x)`, `.endsWith(x)`, `.indexOf(x)`, `.lastIndexOf(x)` | The index functions give an `int?`: the index of the first or last match, or `nil` |
| `.count(x)` | How many times `x` appears, without overlapping: `"aaaa".count("aa")` is 2. The length is `len`, not `count` |
| `.padStart(width)`, `.padEnd(width, with: ".")` | Copies of `with` (a space when left out) added at the start or end until the string is `width` characters long, the last copy cut short when needed: `"7".padStart(3, with: "0")` is `"007"`. A longer string stays as it is |
| `.repeat(n)`, `.reversed()` | The string `n` times (`""` when `n` is 0 or less); the grapheme clusters in reverse order, so `"noe\u{308}l".reversed()` is `"lëon"` |
| `.substring(from, to)`, `.chars()`, `.lines()` | The characters from `from` up to `to`, as `s[from..to]` gives them; each character; each line without its line ending. Indexes count characters, as `len` does, and an index out of range stops the program |
| `.toBytes()` | The string's UTF-8 bytes as [`Bytes`](#bytes) |

### Built-in names

The built-in types `int`, `float`, `bool`, `string`, `void` and `Error`, and `self`, can't name anything. The built-in functions `print`, `println`, `eprint`, `eprintln`, `input`, `assert`, `str` and `expect` can't name a function, struct, enum, interface, typedef or constant of a module, but members and locals may use them, as in Swift and Kotlin:

- Fields, methods, getters, enum cases, interface requirements, extension members and static constants: `struct TextField { input: string }`, `enum Stream { input, output }`. They are reached through a value or a type (`field.input`, `.input`), and a JSON key is the field's name, `{"input":"..."}`.
- Parameters, and so argument labels: `fn show(input: string, str: int)` is called `show(input: "a", str: 1)`.
- Local variables, loop variables, pattern names and local functions, which hide the built-in in their scope, as they hide any outer name.

Inside a method, a member comes before the built-in: in a struct with a method `print(s: string)`, a bare `print("hi")` calls the method, and `self.print` says the same. Calling a built-in that a local or field hides is an error that names what hides it:

```text
error: 'str' is a string here: a variable hides the built-in function 'str'
 --> app.vx:3:13
  |
3 |     println(str(5))
  |             ^^^ rename the variable to call the built-in function
```

`panic` stays reserved everywhere, since a bare `panic(...)` ends a branch, as `return` does, and the compiler knows that from the name.

A struct, enum, interface, typedef or extern type of your own named after a built-in type, such as `Set`, `Bytes`, `Channel`, `Future`, `Stream`, `StreamController`, `Pointer`, `Range`, `Type`, `AnyHashable` or `Identity`, or after a core one, such as `Iterable` or `TaskScope`, wins in its module, as your own `zip` and `freeze` functions do. The compiler warns at the declaration, since the module can no longer reach the built-in; other modules, including those that import it, still get the built-in when they write the name alone:

```text
warning: struct Set hides the built-in Set in this module
 --> app.vx:1:8
  |
1 | struct Set {
  |        ^^^ rename it to use the built-in Set, which this module can't reach while it is hidden
```

## Types

The types are `int` (64-bit), `float` (64-bit), `bool`, `string`, lists `[T]`, maps `[K: V]`, sets `Set<T>`, structs, enums, function types `fn(T) -> R` and `async fn(T) -> R`, optionals `T?`, records `(int, string)`, ranges `Range`, binary data `Bytes`, iterables `Iterable<T>`, futures `Future<T>`, type identities `Type` and type-erased keys `AnyHashable` (see [Dynamic types](#interfaces)).

- `let x = ...` takes its type from the value. An empty list or map needs the type written: `let xs: [int] = []`, `let m: [string: int] = [:]`.
- Whole-number literals adapt to `float` where one is expected: `let price: float = 10`, `price * 2`.
- Int arithmetic that overflows stops the program instead of giving a wrong number: `9223372036854775807 + 1` is an error. When wrap-around is wanted, as in hashes and random number generators, use `&+`, `&-` and `&*` (and `&+=`, `&-=`, `&*=`), which work only on `int`:

  ```swift
  var h = 5381
  for c in codes { h = h &* 33 &+ c }
  ```

  The checks are cheap. In a tight loop where they cost speed, the wrapping operators remove them.
- The bitwise operators `&` `|` `^` `~` `<<` `>>` (and `&=`, `|=`, `^=`, `<<=`, `>>=`) work only on `int`, for colors, option masks, flags and hashing:

  ```swift
  let red = (argb >> 16) & 0xFF
  flags |= HIDDEN
  if flags & SELECTED != 0 { ... }
  ```

  As in Swift, `<<` and `>>` bind tightest, `&` binds like `*` and `|` and `^` like `+`, all tighter than comparisons, so `flags & SELECTED != 0` reads as written. Bits shifted out of the top are lost, `>>` keeps the sign, and a shift by less than 0 or more than 63 stops the program.
- `int` and `float` never mix silently: `count * price` is an error until one side is converted with `float(count)` or `int(price)`.
- Strings join with `+` only to other strings. Use interpolation for anything else: `"{count} items"`.
- `==` and `!=` compare `int`, `float`, `bool`, `string`, enums whose cases carry no values, records, and structs and enums that define `operator ==`. `<`, `<=`, `>`, `>=` work on `int`, `float`, `string`, those enums, and structs and enums that define `operator <`. Enum cases are ordered as they are declared, so in `enum Level { low, high }`, `Level.low < Level.high`.
- Conditions must be `bool`: write `if xs.len > 0`, not `if xs`.
- Structs are shared references: after `let b = a`, changing `b.name` also changes `a.name`. `let` stops the name being reassigned, not the fields being changed.
- A name can be declared again in an inner block, which hides the outer one; declaring it twice in the same block is an error.

Run `vex check file.vx` to see type errors without building.

### Type aliases

`typedef` gives a long type a short name, as in Dart. The alias is the same type as the one it names, so values pass between them freely:

```swift
typedef Json = [string: string?]
typedef Handler = fn(Event) throws -> bool
pub typedef Point = ({float x, float y})

fn on(handler: Handler) { ... }
let p: Point = (x: 1.0, y: 2.0)
```

An alias can take type parameters, with constraints, like a struct:

```swift
typedef Pair<T> = (T, T)
typedef Cache<K: Hashable> = [K: Future<string>]

let p: Pair<int> = (1, 2)
var cache: Cache<string> = [:]
```

- An alias of a struct creates values and reaches static members: after `typedef Pt = Point`, `Pt(x: 1, y: 2)` and `Pt.origin()` work. An alias of an enum reaches its cases: `Lv.high`.
- An alias of an interface can be listed after `:` and used as a constraint: `struct Square: S`, `fn f<T: S>(x: T)`.
- `pub typedef` makes the alias usable from other modules as `shapes.Point`.
- Aliases are declared at the top level of a file, and can't refer to themselves; use a struct or enum for a type that contains itself.
- An alias doesn't make a new type: `typedef UserId = int` still accepts any `int`. For a distinct type, use an [extension type](#extension-types).

## Memory

Memory is managed automatically by a garbage collector: objects nobody can reach any more are freed, including ones that refer to each other in a cycle. There is nothing to free by hand and no `weak` keyword. See [design/memory.md](design/memory.md).

### Performance

Loops and the common list and map helpers allocate nothing per element, so code that runs every frame, such as diffing a list of rows, laying out children or handling input, puts no load on the collector. `runtime.stats().since(before).allocations` counts what a piece of code allocates; [tests/run/alloc_iteration.vx](../tests/run/alloc_iteration.vx) checks each case below.

| Allocates nothing | |
|---|---|
| `for` over a list, with or without an index | the elements are read in place |
| `for` over a map (keys, or keys and values) or a set | entries are read in place |
| `for` over a range, `a..=b`, `step`, `reversed` or a `Range` value | |
| `for` over `Bytes` | |
| `for` over `xs.indices`, `xs.enumerated()`, `zip(xs, ys)`, a string or `s.chars()` | no list of positions, pairs or characters is built |
| `for` over a struct that implements `Iterable<T>` | when its `iterator()` is written `=> S(...)` and `S.next()` only reads and changes fields of `self`, none of which has a `didSet`, the iterator lives on the stack and `next` is called directly; generic code over `<I: Iterable<T>>` gets this too |
| `contains`, `indexOf`, `find`, `any`, `all`, `reduce`, `sum`, `min`, `max` | |
| map lookups, `set.contains`, `==` and `hash` of strings, records, `Hashable` structs and value structs | |
| optionals, `if let`, `??`, and value-struct temporaries | |
| closures that capture nothing | made once |
| closures written as the argument of `sort(by:)`, `sorted(by:)`, `removeWhere`, `find`, `any`, `all`, `filter`, `map`, `flatMap`, `reduce` (its function, not its starting value), `getOrPut` and `update` (their functions, not their keys) and the map `filter` and `mapValues` | even when they capture locals: they never outlive the call, so their captured values, and `var`s only such closures capture, live on the stack |
| closures passed to your own functions and methods that only call them | when the function only calls the parameter, or passes it on to such a helper or to another such function; storing it, returning it, capturing it in a closure, using it in `defer`, recursion, async functions and generators, interface calls, function values and functions of other packages all keep it on the heap |
| closures kept in a `let` that is only called, or passed where a closure written in place would stay on the stack | not when the local is stored, returned, captured by another closure or used in `defer`, nor directly inside an async function or a generator |

- Helpers that make a new list, map or string allocate it once: `map`, `sorted`, `reversed`, slices, `copy`, `keys`, `values`, `entries`, `chars`, `toList` and `mapValues` size it up front. `filter` and `flatMap` grow theirs as they go, a few times for a long result.
- An interpolated string such as `"item {i}"` allocates only its result: ints and floats without a format spec are written straight into it. Other values, such as lists, and values with a spec, allocate a string each.
- Looping over an `Iterable<T>` value whose type is an interface, a generator, or the lazy `map`, `filter` and `enumerated` allocates the iterator once per loop, not per element.
- Other closures that capture something allocate their captured values each time they are made.

## Runtime errors

Mistakes that can only be found while the program runs stop it with a message and the source line, and exit code 1:

```
error: index 5 is out of range for a list of length 3
 --> main.vx:12
```

These cover list and `Bytes` indexes out of range, values outside 0 to 255 stored in `Bytes`, `pop()` on an empty list, a list changed while it is being sorted, division by zero, integer overflow, shifts by less than 0 or more than 63, a radix outside 2 to 36, `int(...)` or `float(...)` of text that isn't a number, `panic(...)` and failed `assert(...)`. When every operand of an int expression is a constant, the compiler finds overflow, a bad shift and division by zero first: `int.max + 1`, `1 << 64` and `10 / (5 - 5)` are compile errors wherever they appear, while `let n = 64; 1 << n` keeps the run-time check. Recursion that never stops ends with `error: stack overflow` instead of a crash. Printing a struct that refers back to itself shows the repeat as `Name(...)`.

With `vex run` and `vex test`, and in programs built with `vex build --traces` or `--debug`, a stack trace follows unless the error is in `main` itself: the calls that led to it, innermost first, each with the line it was at. A plain `vex build` leaves traces out, since recording each call slows down programs made of many small calls, and its errors show only the source line.

```
error: index 5 is out of range for a list of length 3
 --> app.vx:4
  at Store.get (app.vx:4)
  at closure in total (app.vx:9)
  at total (app.vx:11)
  at main (app.vx:15)
```

- Methods show as `Type.name`, closures as `closure in` the function around them, and test blocks as `test "name"`.
- Recursion shows a repeated call once, followed by `... repeated N more times`.
- Each async task has its own chain, which ends with the call that started it: `in a task started by main (app.vx:20)`. A generator's chain goes on with the code asking it for its next value.
- An error thrown with `throw` and passed up out of `main` shows where it was thrown and the calls that led there, the same way.

**Fatal error hook.** `os.onFatalError` adds a function the runtime calls once when a runtime error is about to stop the program, as Flutter's `FlutterError.onError` or a crash reporter's handler, to log the error or send it somewhere:

```swift
import "vex:os"

fn main() {
    os.onFatalError { e in
        log.write("{e.message} at {e.file}:{e.line}")
        for f in e.frames {
            log.write("  {f.function} ({f.file}:{f.line})")
        }
    }
    run()
}
```

- The hook gets an `os.FatalError` with `message` (the text after `error: `), `file` and `line` (where the error happened) and `frames`, the calls that led there, innermost first, each an `os.StackFrame` with `function` (named as in stack traces), `file` and `line`.
- It runs for every runtime error listed above, for an error thrown out of `main`, for running out of memory and out of stack, and for a crash in C code that the runtime catches (a segmentation fault or bus error, or an access violation on Windows). Vex has no force unwrap, so no other operation can fail.
- Each call adds a hook, so a library's hook, such as one a UI framework registers, and the app's both run. On a fatal error all of the isolate's hooks run, newest first, each once, all with the first error.
- They run on the failing thread, before the usual message, which follows once the last returns. The program then exits with the status it would have had without hooks (1, or the crash's signal or exception code), whatever the hooks do: calling `os.exit` in one ends that hook there, the hooks left still run, and the status stays the same.
- A runtime error or crash inside a hook cuts that hook short: the rest of it doesn't run, the hooks left still run, and the program ends with the first error's message and status. A hook never runs twice. The hooks after a failed one run deeper on the same stack, since the failed one never returns. After a crash or a stack overflow, the hooks run on a stack of their own of 256 KB, and the ones left after a hook that crashes or overflows it start again at its top, so that hook stops and the rest still run. On Windows, the hooks after a crash other than a stack overflow run on the stack that crashed; a hook that overflows it still stops, and the rest run on a stack of their own.
- Each isolate has its own hooks, since a closure belongs to the isolate that made it: an error in an isolate runs the hooks that isolate's own code registered, if any, and never main's. When two threads fail at once, the first one's hooks run and the other waits for the program to end.
- While the hooks run, the collector doesn't, so a hook should do little: write a log line, flush a file, or set a flag for the next start.
- It works in libraries too (see Libraries for a host app under [C functions](#c-functions)): an error in code that `vex_start`, `vex_poll` or an `export fn` runs calls the hook before the program stops.

What the hook gets depends on the build:

| Build | `file` and `line` | `frames` |
|---|---|---|
| `vex run`, `vex test`, `vex build --debug` or `--traces` | Where the error happened | The calls that led there |
| Plain `vex build` | Where the error happened, except for an error thrown out of `main` | Empty |
| Any, for a crash, running out of memory or stack | `""` and 0 | As above; the innermost frame shows the line of the last call it made |

## Debugging

A program built with `--debug` can be run under lldb or gdb with Vex source lines: breakpoints are set by `.vx` line, stepping goes from statement to statement, and backtraces show `file.vx:line`.

```sh
vex build --debug app.vx      # builds app, and keeps the generated C as app.c
lldb ./app
(lldb) breakpoint set --file app.vx --line 12
(lldb) run
```

- Each statement's C starts with a `#line` directive naming its `.vx` file and line; the rest of the generated C, such as the runtime, keeps its own lines in the kept `app.c`.
- A statement inside an expression, such as a branch of an `if` used as a value, shows as the line of the statement around it.
- Functions and variables keep their C names: `fn_main`, the method `Cart.add` as `m4Cart_add`, a local `total` as `v_total`.
- `--sanitize` adds the same line information, so sanitizer reports show `.vx` lines. `vex run --debug` and `vex test --debug` build the same way.
- A build without `--debug` or `--sanitize` carries no debug information or `#line` directives. Line information changes no code, and stack traces record their lines themselves.
- `--opt 0` to `--opt 3`, on `vex build`, `vex run` and `vex test`, sets the C optimization level of the generated C, the project's C and its packages' C apart from the build mode: `--debug --opt 2` keeps `os.isDebug`, stack traces and debug information but optimizes, as a debugger allows with some values shown as optimized out, and `--opt 0` compiles a release build fastest. Without it, builds use `-O3` and `--debug` builds `-O0`. Microcontroller builds use `-Os` (`-Og` with `--debug`) and take `--opt 1` to `3`.
- On macOS and iOS, builds at `-O0` or `-O1` (every `--debug` build without `--opt`, `--reloadable` and `--xcode` libraries included) compile each module's C, the shared helpers and the runtime as translation units of their own, in parallel, and keep their objects in the build cache, so a build after an edit compiles only the modules whose C changed. A unit's object is reused while its C, the flags, the compiler and the C files the build includes are unchanged; the cache keeps at most 256 MiB, dropping the objects used longest ago. The runtime's declarations are precompiled once per compiler and flags. Optimized builds stay one unit, so the C compiler can inline across modules. `VEX_INCREMENTAL=0` builds every program as one unit, and `VEX_INCREMENTAL=all` splits optimized builds too.

`vex dap` is a debug adapter for editors that speak the Debug Adapter Protocol, such as VS Code and Neovim's nvim-dap. It builds the program with `--debug`, runs it under lldb, and shows it in Vex terms: functions by their Vex names (`Cart.add`, `closure in main`), variables as `println` shows them inside a list (strings quoted), structs and lists expandable into their fields and elements, and only the locals whose declarations have run. Stepping in goes into Vex functions and closures, never into the runtime. A launch with `"test": "parse"` debugs the tests whose names contain `parse` instead of `main` (`"test": ""` debugs them all): they run one after another in the debugged process, without a time limit, so breakpoints inside them are hit. The program runs in the adapter's environment, as under `vex run`, with the launch's `env` on top. See `vex help dap` for the launch arguments and editor setup. When a session misbehaves, such as a program that runs past its breakpoints, `VEX_DAP_TRACE=<file>` (or `stderr`, or `vex dap --trace <file>`) logs every message between the editor, the adapter and lldb, one per line: the requests, responses and events, whether each breakpoint was verified, where and why the program stopped, and what lldb printed. The log holds the launch arguments, the `env` given in them and the program's output; the rest of the program's environment, inherited from the editor and the adapter (tokens and keys included), is never logged, only how many variables it has. lldb runs without `DEBUGINFOD_URLS`, which Ubuntu sets in every login shell, so it doesn't ask debuginfod servers about each library the program loads (seconds on every launch, and longer when a server is slow); the program still gets the variable, and `VEX_DAP_DEBUGINFOD=1` lets lldb use the servers. The trace says which applied.

## Planned

### Mobile UI (v0.3+)

The UI framework is a separate package built from general language features, with no UI keywords in the compiler. A sketch, not approved syntax (see [design/architecture.md](design/architecture.md)):

```swift
import "package:ui"

struct Counter: View {
    count: State<int> = State(0)

    fn body() -> View => Column(spacing: 12) {
        Text("Count: {count.value}").size(24)
        Button("Add") { count.value += 1 }
    }
}

fn main() {
    app(Counter())
}
```

## Error messages

```
error: can't add int and string
  --> main.vx:4:15
   |
 4 |     let x = count + "items"
   |                   ^ did you mean "{count} items"?
```

Warnings point out code that is probably a mistake but still builds:

```
warning: 'total' is never used
  --> main.vx:3:9
   |
 3 |     let total = sum(xs)
   |         ^^^^^ use it, remove it, or name it _total
```

- A local variable that is never used. Starting its name with `_` says it is meant to be unused; a `catch` can leave its name out.
- Code after a `return`, `throw`, `break`, `continue`, `panic` or endless loop, which can never run.
- An import that the file never uses (see [Modules](#modules)).
- A call of an async function that throws, used as a statement without `await`: its error would be lost.

Features from other languages that Vex lacks get an error that names them and shows what to write instead: `x!` (use `??`, `if let` or `guard let`), `x++` and `++x` (`x += 1`), `do`/`while` (`repeat { } while`), `switch` (`match`) and `class` (`struct`).
