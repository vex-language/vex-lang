// Package panics keeps a panic on any goroutine from ending as a Go stack
// dump. A worker's panic is carried to the goroutine that waits for it or
// reported where it happened, with the stack saved in a crash report.
package panics

import (
	"fmt"
	"os"
	"runtime/debug"
	"sync/atomic"
)

// Where to report a bug in vex.
const IssuesURL = "https://github.com/vex-language/vex-lang/issues"

// What [Plant] calls; nil outside tests.
var planted atomic.Pointer[func(name string)]

// Calls [f] with the name of each goroutine started with [Go] that runs
// [Plant], so that a test can panic there. It returns what undoes that.
func SetPlanted(f func(name string)) (undo func()) {
	planted.Store(&f)
	return func() { planted.Store(nil) }
}

// Panics in the goroutine [name] when a test planted a panic there.
func Plant(name string) {
	if f := planted.Load(); f != nil {
		(*f)(name)
	}
}

// Runs [f] on a new goroutine. A panic in it is recovered and handed to
// [report] on that goroutine, which has to release whoever waits for [f].
func Go(report func(*Worker), f func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				report(From(r))
			}
		}()
		f()
	}()
}

// A panic recovered in a worker goroutine, with that goroutine's stack.
type Worker struct {
	Value any
	Stack []byte
}

// Returns the panic [r], just recovered, with the calling goroutine's stack,
// or with the worker's when [r] was carried from one by [Rethrow].
func From(r any) *Worker {
	if w, ok := r.(*Worker); ok {
		return w
	}
	return &Worker{Value: r, Stack: debug.Stack()}
}

// Returns the value the worker panicked with, as text.
func (w *Worker) String() string { return fmt.Sprint(w.Value) }

// Writes the crash report of vex [version] to a file in the temporary
// folder and returns its path, or "" when it can't be written.
func (w *Worker) Save(version string) string {
	f, err := os.CreateTemp("", "vex-crash-*.txt")
	if err != nil {
		return ""
	}
	defer f.Close()
	fmt.Fprintf(f, "vex %s\nargs: %q\npanic: %v\n\n%s", version, os.Args, w.Value, w.Stack)
	return f.Name()
}

// Saves the crash report and returns the message to show for it: the
// panic, where to report it and the report's file, without the stack.
func (w *Worker) Report(version string) string {
	msg := fmt.Sprintf("internal error: %v; this is a bug in vex %s, please report it at %s", w.Value, version, IssuesURL)
	if path := w.Save(version); path != "" {
		msg += " with the file " + path
	}
	return msg
}

// Recovers a panic of the calling goroutine into [*w]. Call it deferred,
// first thing in the worker.
func Catch(w **Worker) {
	if r := recover(); r != nil {
		*w = From(r)
	}
}

// Panics with the first of [ws] that isn't nil, on the goroutine that
// waited for the workers.
func Rethrow(ws []*Worker) {
	for _, w := range ws {
		if w != nil {
			panic(w)
		}
	}
}
