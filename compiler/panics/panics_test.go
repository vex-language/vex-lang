package panics

import (
	"strings"
	"sync"
	"testing"
)

// A worker's panic reaches the waiting goroutine with the worker's stack.
func TestRethrow(t *testing.T) {
	ws := make([]*Worker, 3)
	var wg sync.WaitGroup
	for i := range ws {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer Catch(&ws[i])
			if i == 1 {
				explode()
			}
		}()
	}
	wg.Wait()
	defer func() {
		w, ok := recover().(*Worker)
		if !ok || w.String() != "boom" || !strings.Contains(string(w.Stack), "panics.explode") {
			t.Fatalf("recovered %#v", w)
		}
	}()
	Rethrow(ws)
	t.Fatal("no panic")
}

func explode() { panic("boom") }
