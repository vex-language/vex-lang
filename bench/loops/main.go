// Loops over slices, maps, ranges and a custom iterator, and runs
// helpers with closures that capture locals, as a frame's diffing and
// layout code does.
package main

import (
	"fmt"
	"os"
	"strconv"
)

// Counts down from n to 1.
type countdown struct{ left int }

func (c *countdown) next() (int, bool) {
	if c.left == 0 {
		return 0, false
	}
	c.left--
	return c.left + 1, true
}

func anyOf(xs []int, f func(int) bool) bool {
	for _, x := range xs {
		if f(x) {
			return true
		}
	}
	return false
}

func allOf(xs []int, f func(int) bool) bool {
	for _, x := range xs {
		if !f(x) {
			return false
		}
	}
	return true
}

func reduce(xs []int, initial int, f func(int, int) int) int {
	acc := initial
	for _, x := range xs {
		acc = f(acc, x)
	}
	return acc
}

func find(xs []int, f func(int) bool) (int, bool) {
	for _, x := range xs {
		if f(x) {
			return x, true
		}
	}
	return 0, false
}

func main() {
	rounds := 3000
	if len(os.Args) > 1 {
		rounds, _ = strconv.Atoi(os.Args[1])
	}
	size := 100_000
	var xs []int
	m := map[int]int{}
	s := map[int]struct{}{}
	for i := 0; i < size; i++ {
		xs = append(xs, i%1000)
		if i%10 == 0 {
			m[i] = i % 7
			s[i] = struct{}{}
		}
	}
	total, found := 0, 0
	for r := 0; r < rounds; r++ {
		for _, x := range xs {
			total += x
		}
		for i, x := range xs {
			total += i ^ x
		}
		for k, v := range m {
			total += k * v
		}
		for x := range s {
			total += x
		}
		for i := 0; i < size; i += 3 {
			total += i
		}
		for i := size - 1; i >= 0; i-- {
			total += i & r
		}
		c := &countdown{left: size}
		for x, ok := c.next(); ok; x, ok = c.next() {
			total += x
		}
		limit := 990 + r%20
		if anyOf(xs, func(x int) bool { return x > limit }) {
			found++
		}
		if allOf(xs, func(x int) bool { return x < limit }) {
			found++
		}
		total += reduce(xs, 0, func(a, x int) int { return a + (x ^ r) })
		if at, ok := find(xs, func(x int) bool { return x == limit-1 }); ok {
			total += at
		}
	}
	fmt.Printf("loops(%d) = %d %d\n", rounds, total, found)
}
