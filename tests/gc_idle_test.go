package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Checks that an idle collection reads the heap's counters without
// wrapping around when the heap is below the size the last collection
// left, or that size is past the next trigger: the first has nothing new
// to collect, and the second is due.
func TestCollectIdleCounters(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "idle.vx")
	src := `extern fn idleBelowBase() -> int as "vx_test_idle_below"
extern fn idlePastNext() -> int as "vx_test_idle_past"

fn main() {
    var keep: [[int]] = []
    for i in 0..1000 { keep.push([i]) }
    println(idleBelowBase(), idlePastNext(), keep.len)
}
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := compile(path)
	if err != nil {
		t.Fatal(err)
	}
	c += `
static int64_t vx_test_idle(size_t base, size_t next) {
    size_t saved_base = vx_h.gc_base, saved_next = vx_h.gc_next, count = vx_gc_count;
    vx_h.gc_base = base;
    vx_h.gc_next = next;
    bool collected = vx_collect_idle(vx_time_ns() + 60000000000LL);
    if (!collected) {
        vx_h.gc_base = saved_base;
        vx_h.gc_next = saved_next;
    }
    return collected && vx_gc_count == count + 1 ? 1 : collected ? 2 : 0;
}

int64_t vx_test_idle_below(void) {
    return vx_test_idle(vx_heap_bytes + 4096, vx_heap_bytes + (64 << 20));
}

int64_t vx_test_idle_past(void) {
    return vx_test_idle(vx_heap_bytes, vx_heap_bytes - 4096);
}
`
	exe := filepath.Join(dir, "idle")
	if err := cc.CompileWith(c, exe, cc.Options{}); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(exe).Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != "0 1 1000" {
		t.Errorf("got %q, want %q", got, "0 1 1000")
	}
}
