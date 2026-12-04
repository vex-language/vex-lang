# Derived field listings

A framework sometimes needs a struct's fields of one kind, in a fixed order: a UI framework carrying `State` over from the old instance of a view to the new one on a rebuild, a resource owner closing every handle it holds, or a form validating every input field. A hand-written `fn states() -> [AnyState]` breaks without a sound when someone adds a field and forgets the list. Vex derives the list instead, as it derives `==` and hashing.

## Shape

The core module declares a generic interface that every file can use:

```swift
pub interface Fields<T> {
    fn fields() -> [T]
    fn fieldNames() -> [string]
}
```

When a struct implements `Fields<T>` and doesn't write `fields()` itself, the compiler generates it: a list literal of `self.f` for each stored field `f` whose declared type is assignable to `T`, in declaration order. It is an ordinary method, so it goes into the method tables of every interface that requires it.

A type implements `Fields<T>` either by listing it, `struct Pool: Fields<Disposable>`, or through an interface that extends it:

```swift
interface View: Fields<AnyState> {
    fn body() -> View
}

struct Counter: View {
    count = State.of(0)
    fn body() -> View => ...
}
```

Here every View gets the listing and `view.fields()` works on a `View` value, through View's own table. Nothing has to be written, so nothing can be forgotten.

## Alternatives

- **Explicit opt-in only** (`struct Counter: View, Fields<AnyState>`). The framework can't make a missing opt-in an error unless View requires it, which is the extension above, so opt-in alone fails the requirement that forgetting must not compile.
- **A special default in the interface** (`fn fields() -> [AnyState] = derived`). Needs new syntax for one feature; interface defaults are compiled once for every implementer, while a listing is different for each type. Extending `Fields<T>` says the same with an existing feature.
- **A generic method `fn fields<T>() -> [T]`.** A generic requirement makes an interface usable only as a constraint, so it couldn't be called on a `View` value.
- **Reflection over all fields.** Costs a runtime type description for every struct and gives up static types; the derived list is plain code.

## Which fields

- Listed: fields whose declared type is `T`, a struct or enum implementing `T`, or an interface extending `T`. For a generic struct the instance decides, so a field `s: State<T>` is listed in every instance.
- Error: a `T` inside an optional, list, set or map (`State<int>?`, `[State<int>]`). Listing a non-nil optional would shift positions between two instances, and skipping it would silently lose state, so the type must say what it means: a field of its own, or a hand-written `fields()`.
- Hand-written `fields()` replaces the derived one. Enums list nothing.
- `fieldNames()` is generated with `fields()`: string literals of the same fields' names, in the same order, so a tool such as DevTools can label each value. A hand-written `fields()` gets an empty list unless the type writes `fieldNames()` too, since derived names could pair with the wrong values.
- One `fields()` per type, so two `Fields<...>` with different element types is an error. Several concerns share one marker interface instead.

## State across rebuilds

Structs are shared references in Vex: copying a struct value copies a pointer. A `State<T>` struct therefore works as a handle:

```swift
struct StateBox<T> { value: T }

struct State<T>: AnyState {
    box: StateBox<T>
    fn adopt(from: AnyState) {
        if let old = from as? State<T> { box = old.box }
    }
}
```

On a rebuild the framework checks `old.runtimeType == new.runtimeType`, then calls `new.fields()[i].adopt(old.fields()[i])` for each position. The list holds the same `State` objects as the fields, so the new view's `count` now shares the old box: its value carries over, and changes through either are seen by both. Because the listing is generated, its positions match between two instances of the same type.
