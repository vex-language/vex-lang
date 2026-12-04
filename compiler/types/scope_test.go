package types

import "testing"

func TestLaunchFutureTypes(t *testing.T) {
	info, errs := checkMain(t, `
async fn load() -> int => 1
async fn fail() throws -> int {
    throw Error("no")
}
`, `
let scope = TaskScope()
let plain = scope.launch { await load() }
let typed = scope.launch { return await load() }
let empty = scope.launch {}
let throwing = scope.launch { try await fail() }
let caught = scope.launch { try await fail() catch { 0 } }
let optional = scope.launch { try? await fail() }
let inner = scope.launch {
    let f = fn() throws { throw Error("inner") }
}
let thrown = scope.launch { throw Error("thrown") }
let rethrown = scope.launch {
    try await fail() catch e { throw e }
}
let value = scope.launch(load)
let wanted: Future<int, Error> = scope.launch { return try await fail() }
let hinted: Future<[int]> = scope.launch { return [] }
`)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	want := map[string]string{
		"plain":    "Future<int>",
		"typed":    "Future<int>",
		"empty":    "Future<void>",
		"throwing": "Future<int, Error>",
		"caught":   "Future<int>",
		"optional": "Future<int?>",
		"inner":    "Future<void>",
		"thrown":   "Future<void, Error>",
		"rethrown": "Future<int, Error>",
		"value":    "Future<int>",
		"wanted":   "Future<int, Error>",
		"hinted":   "Future<[int]>",
	}
	got := varTypes(info)
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s: got %s, want %s", name, got[name], w)
		}
	}
}

func TestLaunchOnlyOnTaskScope(t *testing.T) {
	_, errs := checkMain(t, `
struct Rocket {
    fn launch(at: int) -> int => at
}
`, `
let r = Rocket()
let n: int = r.launch(at: 3)
`)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
}
