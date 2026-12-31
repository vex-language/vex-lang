package packages

import (
	"os/exec"
	"testing"

	"github.com/vex-language/vex-lang/compiler/panics"
)

// A panic on the goroutine that asks git for files reaches the goroutine
// that extracts them.
func TestExtractFilesPanic(t *testing.T) {
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Skipf("%v: %s", err, out)
	}
	defer panics.SetPlanted(func(name string) {
		if name == "cache-batch" {
			panic("planted")
		}
	})()
	defer func() {
		w, ok := recover().(*panics.Worker)
		if !ok || w.String() != "planted" {
			t.Fatalf("recovered %#v", w)
		}
	}()
	extractFiles(repo, t.TempDir(), []gitFile{{path: "a", oid: "0000000000000000000000000000000000000000"}})
	t.Error("no panic")
}
