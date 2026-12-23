// Package panics carries a panic from a worker goroutine to the goroutine
// that waits for it, so it ends as an internal error like one on that
// goroutine rather than as a Go stack dump.
package panics

import (
	"fmt"
	"runtime/debug"
)

// A panic recovered in a worker goroutine, with that goroutine's stack.
type Worker struct {
	Value any
	Stack []byte
}

// Returns the value the worker panicked with, as text.
func (w *Worker) String() string { return fmt.Sprint(w.Value) }

// Recovers a panic of the calling goroutine into [*w]. Call it deferred,
// first thing in the worker.
func Catch(w **Worker) {
	if r := recover(); r != nil {
		*w = &Worker{Value: r, Stack: debug.Stack()}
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
