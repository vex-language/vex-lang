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

1. Substituting a type argument into `T?`: `substType` (interfaces.go) and `binding.subst` (generics.go). So `fn wrap<T>(x: T) -> T?` with `T = int?` returns `int?`, not `int??`.
2. A written `T?` whose `T` is a typedef of an optional: `typedef M = int?` then `M?` is `int?`.
3. The `?v` element of a collection literal (`elemValue`, builder.go).

**Rejected outright.**

- Writing `int??` is a parse error: "a type can only be optional once" (parser.go, `typeExpr`). So the `int??` that `xs.first` gives can't be written in an annotation today.
- `Iterable<T?>` and `Iterator<T?>` are errors (`coreArgsOK`, core.go): "can't hold optionals, since nil from next marks the end". `next()` returns `T?`, so with an optional `T` a nil element couldn't be told from the end.
- Map values can't be optional (V-106): `m[k]` already uses nil for a missing key.

The issue and the rc.1 notes name a list's `removeLast`, but lists have no `removeLast` (they have `pop`). That wording is fixed in section 6.

## 2. Proposal

**An optional of an optional is `T??`, everywhere.**

1. **Substitution keeps both levels.** `T?` with `T = int?` is `int??`. `optionalOf` stops collapsing at call sites 1 and 2.
2. **`T??` can be written.** The parser accepts `int??` and `int???`. A third level is legal but warned against: "an optional of an optional of an optional; use an enum to name the cases".
3. **Inference stays as it is.** `unify` already strips one level when a `T?` parameter meets an optional argument, so `wrap(maybeInt)` binds `T = int` and returns `int?`, as today. Only an argument that is itself `T??`, or a written `T = int?`, makes `T` optional. The special case in `inferBound` (a bare `T` result expected as an optional takes the whole optional, so `let a: int? = decode()` decodes an `int?`) is unchanged.
4. **One level on purpose: `?v` in a literal.** `[?a, ?b]` adds each value only when it is present. For a `[int?]` list, `?v` with `v: int?` keeps meaning "skip it when nil", not "always add, maybe as nil". `elemValue` keeps one level of `want`, explicitly rather than through `optionalOf`, so this is the only remaining collapse and it is documented.
5. **Map values stay non-optional.** V-106 is unchanged. `m[k]` stays `V?`, and storing an optional is still an error with its current hint.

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
| `fn wrap<T>(x: T) -> T?`, `wrap<int?>(nil)` | `int?` | `int??` |
| `random.pick(xs)` with `xs: [int?]` | `int?` | `int??` (empty list vs nil element) |
| `db.fetchOne<int?>(sql)` | `int?` | `int??` (no row vs NULL) |
| `storage.getValue<int?>(key)` | `int?` | `int??` (missing key vs stored null) |
| A generic `struct Box<T> { v: T? }` with `T = int?` | field `int?` | field `int??` |
| `let x: int?? = xs.first` | parse error | accepted |
| `Iterable<int?>` | error | accepted |
| `xs.first`, `xs.last`, `xs.find` on `[int?]` | `int??` | `int??` (unchanged) |

Code that breaks is code that put a `T?` built from an optional `T` where a single optional was expected: `let x: int? = wrap(m)` with `T` written or inferred as `int?`. Nothing that type-checks today changes meaning silently. Either it still type-checks with the same value (the single-optional cases), or it stops compiling with the error below. Section 7 is the check that proves this on the repository's own code.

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

## 6. Documentation

- SYNTAX.md: a "Nested optionals" paragraph after the optionals section, with the table in section 4. Remove "Iterable and Iterator can't hold optionals" (line 621) and the "can't hold optionals" hints. Line 3533 gains `int??`.
- The rc.1 notes' "Before 1.0" entry is corrected: `first`, `last` and `find` already give `T??`. What changes is generic substitution and the std functions in section 4, and lists have no `removeLast`.
- Release notes for 1.0 list the change under "Breaking" with the migration hint.

## 7. Tests and evidence

- Goldens: `optional_nesting.vx` covers substitution, written `T??`, `if let`/`guard let`/`??`/`==` one level at a time, present-nil versus nil through a generic struct field, and the std functions in section 4. `iterable_optional.vx` covers lists, `map`, generators that yield nil, `toList()` and early `break`. Both are run under `VEX_GC_STRESS` and `--debug` as the golden runner does.
- Error tests: the migration hint, `x?.m` on `T??`, the `x ?? nil ?? d` hint, the triple-optional warning, map values, and `?v` keeping one level.
- Negative control for each: the goldens fail on main (they don't type-check), and the `?v` test fails if `elemValue` is moved onto the nesting rule.
- The additive check from #460, widened: `vex check` on every `tests/run`, `tests/errors`, `examples` and std module with main's compiler and the branch's. Every difference must be one of section 4's rows, with each listed in the PR. Any other difference is a bug in the change.
- The differential generator (`tests/generate_test.go`) gains optional-of-optional values in its model where it produces optionals today, so the random programs cover nesting.

## 8. Cost and risk

- **Code size.** Each nested type gets its own C optional struct (`opt_` of `opt_...`), as `receiveSync` instances already do. Only programs that use nesting pay for it.
- **Risk: generic code that silently relied on collapsing**, such as a `fn get<T>() -> T?` inside the std library used with an optional `T`. Section 7's whole-repository check catches every such site that type-checks differently. A site whose types happen to line up but whose meaning changes, from "missing or nil" to "missing", is only possible through a written `T = X?`, and the check lists every written type argument that is an optional for review.
- **Risk: `?v` and `elemValue`.** Kept on one level deliberately, with a negative control (section 7).

## 9. Rejected

- **Keep collapsing (Kotlin, Dart).** Simpler to write, but "missing" and "present nil" can't be told apart, and `Iterable<T?>` stays impossible. The built-in members already nest, so collapsing elsewhere is the inconsistent half.
- **Collapse only in written types.** Two rules for one type. Generic code would mean something different from the same code written out.
- **Swift's `x??.m` and `case .some(nil)`.** Extra syntax for rare cases. `?? nil` and `if let` cover them.
- **An `Option` enum in the core module instead.** Breaks every optional operator's typing for nested values, with no gain over nesting.

## 10. Plan

1. This note: audit, then the owner's approval of the user-visible rules (sections 2 and 4), which come under "each new piece of syntax is approved before it is built".
2. Checker: `optionalOf` call sites 1 and 2, the parser rule, the explicit one-level `elemValue`, and the migration hint. Goldens and error tests.
3. Lift the `Iterable`/`Iterator` restriction (section 3). This removes #460's guard and #462's check, with their tests turned into run tests.
4. Std library and docs (sections 4 and 6), and the whole-repository check (section 7).

Each step is its own PR, "Part of #440", audited before merge.
