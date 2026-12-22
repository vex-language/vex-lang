package main

import (
	"path/filepath"
	"testing"
)

// The C of [TestShadowFaultInPoolThread]: a thread pool thread, which the
// address sanitizer never set up, reads the shadow of memory no check has
// touched, so the sanitizer's handler has to commit the page.
const poolShadowC = `#include <stddef.h>
#include <stdint.h>
#include <windows.h>

void __asan_get_shadow_mapping(size_t *scale, size_t *offset);

static volatile int64_t pool_result = -1;

__attribute__((no_sanitize("address")))
static VOID CALLBACK pool_read(PTP_CALLBACK_INSTANCE instance, PVOID done) {
    (void)instance;
    size_t scale, offset;
    __asan_get_shadow_mapping(&scale, &offset);
    char *fresh = VirtualAlloc(NULL, (size_t)64 << 20, MEM_RESERVE, PAGE_NOACCESS);
    pool_result = fresh ? *(volatile char *)((((uintptr_t)fresh + ((size_t)32 << 20)) >> scale) + offset) : -2;
    SetEvent(done);
}

__attribute__((no_sanitize("address")))
int64_t pool_shadow_read(void) {
    HANDLE done = CreateEventW(NULL, TRUE, FALSE, NULL);
    if (!done || !TrySubmitThreadpoolCallback(pool_read, done, NULL)) return -3;
    WaitForSingleObject(done, INFINITE);
    return pool_result;
}
`

// On 64-bit Windows the address sanitizer commits its shadow memory when
// a read of it faults, from a vectored exception handler. The runtime's
// handler for stack overflows must come after it: ahead of it, the
// runtime's instrumented handler faulted on the shadow of its own frame
// in a thread whose stack no checked code had touched, again and again,
// until the program died with an access violation and no output.
func TestShadowFaultInPoolThread(t *testing.T) {
	needCC(t)
	base := t.TempDir()
	writeProject(t, base, map[string]string{
		"app/package.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[c]\nsources = [\"pool.c\"]\n",
		"app/pool.c":       poolShadowC,
		"app/main.vx":      "extern fn pool_shadow_read() -> int\n\nfn main() {\n    println(\"read {pool_shadow_read()}\")\n}\n",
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
