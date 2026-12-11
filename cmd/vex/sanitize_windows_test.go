package main

import (
	"path/filepath"
	"testing"
)

// The C of [TestShadowFaultDeepInStack]: it reads the shadow of memory no
// check has touched, so the address sanitizer's handler commits the page,
// from a part of the stack whose own shadow isn't committed either.
const deepShadowC = `#include <stddef.h>
#include <stdint.h>
#include <windows.h>

void __asan_get_shadow_mapping(size_t *scale, size_t *offset);

__attribute__((no_sanitize("address"), noinline))
int64_t deep_shadow_read(int64_t depth) {
    volatile char pad[4096];
    pad[0] = (char)depth;
    if (depth > 0) return deep_shadow_read(depth - 1) + (pad[0] != (char)depth);
    size_t scale, offset;
    __asan_get_shadow_mapping(&scale, &offset);
    char *fresh = VirtualAlloc(NULL, (size_t)64 << 20, MEM_RESERVE, PAGE_NOACCESS);
    if (!fresh) return -1;
    return *(volatile char *)((((uintptr_t)fresh + ((size_t)32 << 20)) >> scale) + offset);
}
`

// On 64-bit Windows the address sanitizer commits its shadow memory when
// a read of it faults. The runtime's exception handler runs before the
// sanitizer's, so it must not read shadow memory itself: when the fault
// happens deep in the stack, as it can while the program exits, the
// exception's record lies where the shadow isn't committed yet, and an
// instrumented read of it faulted again and again until the program died
// with an access violation.
func TestShadowFaultDeepInStack(t *testing.T) {
	needCC(t)
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"app/package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[c]\nsources = [\"deep.c\"]\n",
		"app/deep.c":       deepShadowC,
		"app/main.vx":      "extern fn deep_shadow_read(depth: int) -> int\n\nfn main() {\n    println(\"read {deep_shadow_read(64)}\")\n}\n",
	})
	app := filepath.Join(base, "app")
	for _, args := range [][]string{
		{"--sanitize=address"},
		{"--debug", "--sanitize=address,undefined"},
	} {
		all := append(append([]string{"run"}, args...), app)
		if code, out, errOut := runCLI(all...); code != exitOK || out != "read 0\n" {
			t.Errorf("run %v: code %d, stdout %q, stderr %q", args, code, out, errOut)
		}
	}
}
