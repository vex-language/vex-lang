# Nested optionals

Status: proposal for review, 2026-12-23. Issue #440; part of the 1.0 work due 2027-01-09. Nothing here is built yet. Every "today" statement was checked against main at 7793542a with `vex check` and `vex run` on macOS arm64 (programs in plan/evidence-p440/).

`T?` where `T` is itself an optional collapses to one level in some places and not in others. This note proposes that it never collapses: an optional of an optional is `T??`, as in Swift, so "no value" and "a value that is nil" stay apart everywhere. It lists what changes for users, the migration error, the one place that keeps a single level on purpose, and how `Iterable<T?>` becomes legal with it.

## 1. Today

Optionals already nest in some places and collapse in others. Where they collapse depends on whether the type comes from a built-in member or from substituting a type parameter.

**Already nested.** These built-in members wrap their element type as written, so on a list of optionals they give `T??` today:

| Member | On `[int?]` / `Channel<int?>` |
|---|---|
| `xs.first`, `xs.last` | `int??` |
| `xs.find(f)` | `int??` |
| `ch.receiveSync()` | `int??` |
| `await ch.receive()` | `int??` |

`let x: int = xs.first` reports "expected int, found int??". Code generation handles these nested optionals, for value and pointer elements: `Channel<string?>` round-trips `nil`, `"a"` and the end correctly (checked with `vex run`). `x ?? nil` on a `T??` was fixed by #371 (goldens `double_optional`, `double_optional_generic`).

**Collapsed.** `optionalOf` in `compiler/types/optional.go` returns `t` itself when `t` is already optional. It is called in four places:

1. `substType` (interfaces.go), substituting a type argument into `T?`.
2. `binding.subst` (generics.go), the same during inference. With 1, `fn wrap<T>(x: T) -> T?` with `T = int?` returns `int?`, not `int??`.
3. `resolveType` for a written `T?` (check.go, the `*ast.OptionalType` case): a typedef of an optional, `typedef M = int?`, then `M?` is `int?`.
4. `elemValue` (builder.go) for the `?v` element of a collection literal.

**Rejected outright.**

- Writing `int??` is a parse error: "a type can only be optional once" (parser.go, `typeExpr`). So the `int??` that `xs.first` gives can't be written in an annotation today.
- `Iterable<T?>` and `Iterator<T?>` are errors (`coreArgsOK`, core.go): "can't hold optionals, since nil from next marks the end". `next()` returns `T?`, so with an optional `T` a nil element couldn't be told from the end.
- Map values can't be optional (V-106): `m[k]` already uses nil for a missing key.

The issue and the rc.1 notes name a list's `removeLast`, but lists have no `removeLast` (they have `pop`). That wording is fixed in section 6.

## 2. Proposal

**An optional of an optional is `T??`, everywhere.**

1. **Substitution keeps both levels.** `T?` with `T = int?` is `int??`. `optionalOf` stops collapsing at call sites 1 to 3.
2. **`T??` can be written.** The parser accepts `int??` and `int???`. A third level is legal but warned against: "an optional of an optional of an optional; use an enum to name the cases".
3. **Inference rules stay as they are, but their results can now nest.** `unify` strips one level only when a `T?` parameter meets an optional argument: `fn f<T>(x: T?)` with an `int?` binds `T = int`. A **bare `T` parameter binds `T` to the whole optional**: `fn wrap<T>(x: T) -> T? => x` with `m: int?` binds `T = int?`. Today `wrap(m)` is then `int?`, and with this proposal it is `int??`. That is a silent change (section 4): when `m` is nil, `wrap(m) == nil` is true today and false under this proposal, because the result is a present `int??` holding nil and `== nil` tests only the outer level. `if let` changes the same way. Section 5 adds a warning for exactly these sites. The special case in `inferBound` (a bare `T` result expected as an optional takes the whole optional, so `let a: int? = decode()` decodes an `int?`) is unchanged.
4. **One level on purpose: `?v` in a literal.** `[?a, ?b]` adds each value only when it is present. For a `[int?]` list, `?v` with `v: int?` keeps meaning "skip it when nil", not "always add, maybe as nil". `elemValue` keeps one level of `want`, explicitly rather than through `optionalOf`, so this is the only remaining collapse and it is documented.
5. **Map values stay non-optional.** V-106 is unchanged. `m[k]` stays `V?`, and storing an optional is still an error with its current hint.

### Choices made while building

1. `try?` and `?.` flatten in ordinary code, so `try? f()` and `a?.b` of an already optional value stay one level, as in Swift. A step on a type parameter keeps its level in every instance of the generic, and so does a nil beside a `T` in a list literal; otherwise `get<T>(h) -> T? => h?.v` would give a present nil for a missing `h`. This isn't the "two rules for one type" that section 9 rejects: it is decided by each expression as written, not by the type, and every `T??` still means the same thing wherever it appears.
2. `?? return`, `?? throw`, `?? break` and `?? continue` on a marked value (section 5) warn like a non-optional default.
3. Record fields carry the mark one by one, so an annotated value beside an inferred one doesn't warn.
4. Warnings are also reported from checks of generic instances.
5. `first`, `last`, `find`, `pop` and `receive` on a list or channel whose elements have one optional don't warn: the second level is the read's own, as it was before nesting.

### What a `T??` value can do

The operators work one level at a time, as they do on `T?`:

- `if let v = x` and `guard let`: `v` is `T?`. Testing `v` again reaches the inner value.
- `x == nil` is true only for the outer nil, "no value".
- `x ?? d` unwraps one level and gives `T?`. A `d: T?` is used as it is: `x ?? nil` flattens both nils into one (#371 made this compile correctly). A plain `d: T` converts to `T?`, so `xs.first ?? 5` on an `[int?]` is an `int?` today, and stays one. To reach `T`, write `x ?? nil ?? d`. The mismatch hint for "expected T, found T?" after a `??` on a `T??` suggests that.
- `x?.m`: unwraps one level, so `m` must be a member of `T?`. There are none, and that is an error. The hint suggests `if let` or `(x ?? nil)?.m`. Swift's `x??.m` is not added; one spelling, `?? nil`, covers the cases.
- Present-nil values come from conversion: an `int?` value used where an `int??` is expected is wrapped as present, so `let y: int?? = maybe` holds `maybe` even when it is nil. The literal `nil` is always the outermost nil.
- Printing: the outer nil prints `nil`, and so does a present inner nil, as today for `receiveSync`. `debugPrint`-style output that tells them apart is out of scope.
- Equality: two `T??` values are equal when both are outer nil, or both are present and their `T?` values are equal. This is the rule optionals of Equatable types already follow, one level at a time.

## 3. `Iterable<T?>` becomes legal

With nesting, `Iterator<T>.next() -> T?` is `T??` for an optional `T`, and the outer nil alone ends the loop:

- `coreArgsOK`'s rule ("can't hold optionals") is removed, along with the `listIterable` guard for optional elements (#460) and `coreArgsBound` (#462). Their error tests become run tests.
- A `for x in it` over an `Iterable<int?>` gives `x: int?` and runs for every element, nils included. Codegen tests the outer optional from `next()`, which `present` on the `T??` type already does. The loop code is unchanged, since it already uses the result type's own `present` and `unwrap`.
- The core helpers need no source change: `Mapped`, `Filtered` and the others are written against `T?` from `next()`, which becomes `T??` by substitution. `guard let x = source.next() else { return nil }` then unwraps one level, as intended.
- New uses that now work: `["1", "x"].map(fn(s) => int.parse(s))` used as an `Iterable<int?>`, generators that `yield nil`, and a `[int?]` passed as an `Iterable<int?>`.
- `toList()` on an `Iterable<int?>` gives `[int?]`.

## 4. What changes for users

| Code | Today | 1.0 |
|---|---|---|
| `fn wrap<T>(x: T) -> T?`, `wrap<int?>(nil)` (written `T`) | `int?` | `int??` |
| `Bare(v: m).get()` with `m: int?`, `struct Bare<T> { v: T }` with `fn get() -> T? => v` (`T = int?` inferred) | `int?` | `int??`. **Silent** for nil tests. Warned (section 5) |
| `let b = Box(v: xs.first)`, `struct Box<T> { v: T? }`, `xs: [int?]` (`T = int?` inferred) | `b.v` is `int?` | `b.v` is `int??`. **Silent** for nil tests on `b.v`. Warned (section 5) |
| `print(wrap(m) ?? 5)`, `m: int?` nil | prints `5` | prints `nil`: `??` unwraps one level, the inner nil is present. **Silent** wherever the result goes to a sink that takes any type. Warned (section 5) |
| `wrap(m) == nil`, `m: int?`, also through `let r = wrap(m)` with no annotation | `int?`; nil when `m` is nil | `int??`; present, holding nil, when `m` is nil. **Silent**: `== nil` and `if let` give the other answer, with no type error. Warned (section 5) |
| `random.pick(xs)` with `xs: [int?]` | `int?` | `int??` (empty list vs nil element) |
| `db.fetchOne<User?>(sql)` | `User?` | `User??` (outer nil is no row; present is a decoded row). A type change, not silent: any use that expects `User?` is a compile error with the hint of section 5 |
| `storage.getValue<int?>(key)` | `int?` | `int??` (missing key vs stored null) |
| A generic `struct Box<T> { v: T? }` with `T = int?` | field `int?` | field `int??` |
| `let x: int?? = xs.first` | parse error | accepted |
| `Iterable<int?>` | error | accepted |
| `xs.first`, `xs.last`, `xs.find` on `[int?]` | `int??` | `int??` (unchanged) |

Most code that changes stops compiling: it put a `T?` built from an optional `T` where a single optional was expected, as in `let x: int? = wrap(m)`, and now gets the error in section 5. **One kind of code changes meaning without a type error**: a result of type `T?` whose `T` was inferred as an optional, tested with `== nil` or `if let` and never stored where a single optional is expected. `if wrap(m) == nil { ... }` type-checks both ways, and when `m` is nil it takes the other branch. Two safeguards cover it (section 5): a compiler warning at each such test, and the whole-repository check (section 7), which lists every such site for review. The 1.0 release notes list the change under "Breaking", with this case spelled out.

## 5. Migration error

Where a `T??` is used as a `T?`, the existing mismatch error gets a specific hint:

```
error: expected int?, found int??
  --> main.vx:7:18
   |
 7 |     let x: int? = pick(xs)
   |                   ^^^^^^^^ int?? can be nil for "no value" or hold a nil; write `pick(xs) ?? nil` to treat both as nil, or `if let` to tell them apart
```

When the `T??` comes from a generic call whose `T` was chosen as an optional, the hint also names it ("T = int? here"), reusing `instSite.chose`. The same hint applies to arguments, returns, fields and assignments, since they all go through `assignable`/`mismatch`.

**The warning for the silent case.** `== nil`, `!= nil`, `if let`, `guard let` and `while let` applied to a `T??` that is the result of a call whose `T` was *inferred* as an optional give a warning, kept at least through 1.0:

```
warning: this tests only the outer optional of int??; wrap(m) is present, holding nil, when m is nil
  --> main.vx:9:8
   |
 9 |     if wrap(m) == nil {
   |        ^^^^^^^^^^^^^^ write `wrap(m) ?? nil == nil` to test both levels, or `let r: int?? = wrap(m)` first to show the nesting is meant
```

A written type argument (`wrap<int?>(m)`) or a declared `T??` variable shows that nesting is meant, and gets no warning. The warning is an ordinary one, so `-Werror` builds fail on it.

The checker marks a value as an **inferred-optional result** when it is a `T??` that a call produced and whose outer level comes from a `T` inferred as an optional. The mark follows the value through un-annotated `let` and `var` bindings, through returns of un-annotated functions, and into the fields of a generic struct value made by an inferred call. It also follows a marked value into the elements of an un-annotated list or set literal (`let xs = [wrap(m)]` is `[int??]`) and into the fields of a record (`let r = (a: wrap(m))`). Element reads (`xs[i]`, `xs.first`, `xs.last`, `for x in xs`) and record field reads (`r.a`) carry the mark. Maps need nothing, since their values can't be optional (V-106). An annotation (`let r: int?? = ...`, a declared field or parameter type, a written type argument) clears it. Three uses of a marked value are warned:

1. **Nil tests and unwrapping**, as above (`== nil`, `!= nil`, `if`/`guard`/`while let`), also on a binding: `let r = wrap(m); if r == nil { ... }`.
2. **Member reads of a generic struct's `T?` field** whose `T` was inferred as an optional: `let b = Box(v: xs.first)` with `struct Box<T> { v: T? }` and `xs: [int?]`, then `b.v == nil` or `if let x = b.v`. The hint names the inferred argument: "Box's T is int? here, so b.v is int??".
3. **`??` with a non-optional default**: `wrap(m) ?? 5`. The default converts to `T?`, so the result is the inner value, which may be nil, and printing or any other sink that takes any type shows `nil` where it showed `5`. The hint is "write `wrap(m) ?? nil ?? 5` to get 5 for both levels".

## 6. Documentation

- SYNTAX.md: a "Nested optionals" paragraph after the optionals section, with the table in section 4. Remove "Iterable and Iterator can't hold optionals" (line 621) and the "can't hold optionals" hints. Line 3533 gains `int??`.
- The rc.1 notes' "Before 1.0" entry is corrected: `first`, `last` and `find` already give `T??`. What changes is generic substitution and the std functions in section 4, and lists have no `removeLast`.
- Release notes for 1.0 list the change under "Breaking", with the migration hint and the silent case of section 4 (a nil test on a result whose `T` was inferred as an optional) spelled out with an example.

## 7. Tests and evidence

- Goldens: `optional_nesting.vx` covers substitution, written `T??`, `if let`/`guard let`/`??`/`==` one level at a time, present-nil versus nil through a generic struct field, and the std functions in section 4. `iterable_optional.vx` covers lists, `map`, generators that yield nil, `toList()` and early `break`. Both are run under `VEX_GC_STRESS` and `--debug` as the golden runner does.
- Error tests: the migration hint, `x?.m` on `T??`, the `x ?? nil ?? d` hint, the triple-optional warning, map values, and `?v` keeping one level.
- Negative control for each: the goldens fail on main (they don't type-check), and the `?v` test fails if `elemValue` is moved onto the nesting rule.
- The additive check from #460, widened: `vex check` on every `tests/run`, `tests/errors`, `examples` and std module with main's compiler and the branch's. Every difference must be one of section 4's rows, with each listed in the PR. Any other difference is a bug in the change.
- Because the silent case doesn't show up as a type difference, the branch also lists, for those same files, every generic call that infers an optional type argument. With each one go the marked values it reaches (un-annotated bindings and returns, fields of generic struct values) and every nil test, `let` unwrap, member read of a `T?` field, element read of a list or set literal, record field read, and `??` with a non-optional default applied to them. The list goes into the PR for review, with each site marked as unchanged or adjusted.
- Error tests for the warning, one per form:
  - `== nil`, `!= nil` and each `let` form on an inferred-optional result, directly and through an un-annotated `let`/`var` and an un-annotated function's return;
  - a member read of `b.v` for `let b = Box(v: xs.first)`;
  - an element of an un-annotated list literal: `xs[0] == nil` and `if let x = xs.first` for `let xs = [wrap(m)]`, and `for x in xs { if x == nil ... }`, plus the same through a set literal;
  - a record field: `r.a == nil` for `let r = (a: wrap(m))`;
  - `wrap(m) ?? 5`.
  None fires for a written type argument, an annotated binding (`let r: int?? = wrap(m)`), a declared field type or `?? nil`. Negative control for each form: the test fails with that form's warning removed.
- The differential generator (`tests/generate_test.go`) gains optional-of-optional values in its model where it produces optionals today, so the random programs cover nesting.

## 8. Cost and risk

- **Code size.** Each nested type gets its own C optional struct (`opt_` of `opt_...`), as `receiveSync` instances already do. Only programs that use nesting pay for it.
- **Risk: generic code that silently relied on collapsing**, such as a `fn get<T>() -> T?` inside the std library used with an optional `T`. Section 7's whole-repository check catches every such site that type-checks differently. A site whose types line up but whose meaning changes, from "missing or nil" to "missing", comes from either a written `T = X?` or a `T` inferred as an optional from a bare `T` parameter (section 2.3). The check lists both kinds for review: every written optional type argument, every call that infers one, and every nil test on such a call's result. The warning in section 5 covers the inferred kind in users' code too.
- **Risk: `?v` and `elemValue`.** Kept on one level deliberately, with a negative control (section 7).

## 9. Rejected

- **Keep collapsing (Kotlin, Dart).** Simpler to write, but "missing" and "present nil" can't be told apart, and `Iterable<T?>` stays impossible. The built-in members already nest, so collapsing elsewhere is the inconsistent half.
- **Collapse only in written types.** Two rules for one type. Generic code would mean something different from the same code written out.
- **Swift's `x??.m` and `case .some(nil)`.** Extra syntax for rare cases. `?? nil` and `if let` cover them.
- **An `Option` enum in the core module instead.** Breaks every optional operator's typing for nested values, with no gain over nesting.

## 10. Plan

1. This note: audit, then the owner's approval of the user-visible rules (sections 2 and 4), which come under "each new piece of syntax is approved before it is built".
2. Checker: `optionalOf` call sites 1 to 3, the parser rule, the explicit one-level `elemValue`, the migration hint and the warning for nil tests on inferred-optional results. Goldens and error tests.
3. Lift the `Iterable`/`Iterator` restriction (section 3). This removes #460's guard and #462's check, with their tests turned into run tests.
4. Std library and docs (sections 4 and 6), and the whole-repository check (section 7).

Each step is its own PR, "Part of #440", audited before merge.
