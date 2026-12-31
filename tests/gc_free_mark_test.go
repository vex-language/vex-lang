package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// A free object that a stale stack word marks in a minor collection, on a
// page that waits in its kind's queue untouched, isn't handed out marked:
// marking touches the page, and the minor sweeps it again and rebuilds the
// queues. Allocated marked, the object would count as old, and the next
// minor would free the young objects it points to. Two controls: without
// the touch (VX_GC_PLANT_NO_MARK_TOUCH) the marked object stays on the
// free list, and without the rebuilt queues (VX_GC_PLANT_NO_QUEUE_RESET)
// the queues break: a page swept while still in one ends up there twice,
// or leaves a queue it is still linked into.
func TestMarkedFreeObjectLeavesFreeList(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "free_mark.vx")
	src := "extern fn freeMark() as \"vx_test_free_mark\"\n\nfn main() {\n    freeMark()\n}\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	prog, opts, err := compileTraces(path, cc.Target{}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ plant, want string }{
		{"", "ok"},
		{"VX_GC_PLANT_NO_MARK_TOUCH", "a marked object is on a free list"},
		{"VX_GC_PLANT_NO_QUEUE_RESET", "queue"},
	} {
		exe := filepath.Join(dir, "free-mark-"+or(c.plant, "plain"))
		o := opts
		o.Flags = append(append([]string{}, opts.Flags...), "-DVX_TEST_FREE_MARK")
		if c.plant != "" {
			o.Flags = append(o.Flags, "-D"+c.plant)
		}
		if err := cc.CompileWith(prog, exe, o); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe)
		cmd.Env = append(os.Environ(), "VEX_GC_STRESS=0", "VEX_GC_VERIFY=0")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s: %v\n%s", or(c.plant, "plain"), err, stderr.String())
		}
		got := strings.TrimSpace(stdout.String())
		if got != c.want && !(c.want == "queue" && strings.Contains(got, "queue")) {
			t.Errorf("%s: got %q, want %q", or(c.plant, "plain"), got, c.want)
		} else if c.plant != "" {
			stepSummary("TestMarkedFreeObjectLeavesFreeList control " + c.plant + ": " + got)
		}
	}
}
