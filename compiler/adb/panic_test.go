package adb_test

import (
	"os"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/adb"
	"github.com/vex-language/vex-lang/compiler/adb/adbtest"
	"github.com/vex-language/vex-lang/compiler/panics"
)

// A panic on a goroutine of a run reaches the goroutine that runs it.
// That leaves the program on the device running, so it is a short one,
// waited out before the fake device's folder is removed.
func TestRunGoroutinePanics(t *testing.T) {
	for _, name := range []string{"adb-wait", "adb-kill"} {
		t.Run(name, func(t *testing.T) {
			f := adbtest.Install(t, adbtest.Config{})
			s := open(t, f)
			t.Cleanup(func() { time.Sleep(2 * time.Second) })
			script(t, s, "p", "exec sleep 1")
			defer panics.SetPlanted(func(n string) {
				if n == name {
					panic("planted")
				}
			})()
			defer func() {
				w, ok := recover().(*panics.Worker)
				if !ok || w.String() != "planted" {
					t.Fatalf("recovered %#v", w)
				}
			}()
			stop := make(chan os.Signal, 1)
			stop <- os.Interrupt
			s.Run(adb.Cmd{Exe: "p", Stop: stop})
			t.Error("no panic")
		})
	}
}
