package codegen

import (
	"strings"
	"testing"
)

func TestScopeJoinFromItsOwnTask(t *testing.T) {
	src := `async fn main() {
    let s = TaskScope()
    let f = s.launch {
        // A child of the scope's task can't wait for the scope either.
        let g = async fn() { await s.join() }
        let child = g()
        await child
    }
    await f
}
`
	out, errOut, code := run(t, src, "")
	want := "error: TaskScope.join can't be called from a task of the same scope\n"
	if code != 1 || out != "" || !strings.HasPrefix(errOut, want) {
		t.Errorf("exit %d, output %q, stderr %q", code, out, errOut)
	}
}

func TestLaunchUsesTheScope(t *testing.T) {
	c := generate(t, `fn main() {
    let s = TaskScope()
    s.launch { println("hi") }
}
`)
	if !strings.Contains(c, "vx_scope_launch(") {
		t.Error("launch doesn't go through vx_scope_launch")
	}
}
