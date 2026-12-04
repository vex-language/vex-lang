package codegen

import (
	"sort"
	"strings"

	"github.com/vex-language/vex-lang/compiler/types"
)

// A translation unit being written: the functions of one module, or code
// the modules share. Its text depends only on the code it holds, so an
// edit elsewhere leaves it the same.
type unit struct {
	name string

	// Part of the names of its closures and isolate entries, which keeps
	// them apart from other units' when the program is one unit.
	tag string

	// Where it goes among the units: its rank, then the index of its
	// module, then whether it holds instances of generic code.
	rank, index, generic int

	// The environments and prototypes of its closures, its functions, and
	// the bodies of its closures and isolate entries.
	decls, defs, lams strings.Builder

	// How many closures, isolate entries and loops it has so far.
	nlams, nisos, nloops int

	// Set when it includes C headers from outside the program.
	external bool
}

// Chooses the linkage of the program's functions and data, as the
// runtime's own block does for it: in a program split into units, the
// unit that defines VX_PROG_DEFINE holds the definitions of the functions
// and data the declarations define, and the others see inline definitions
// and extern declarations.
const programLinkage = `#ifdef VX_SPLIT
#undef VX_FN
#undef VX_DATA
#undef VX_INIT
#ifdef VX_PROG_DEFINE
#define VX_FN extern VX_HIDDEN
#define VX_DATA VX_HIDDEN
#define VX_INIT(...) = __VA_ARGS__
#else
#define VX_FN inline VX_HIDDEN
#define VX_DATA extern VX_HIDDEN
#define VX_INIT(...)
#endif
#endif

`

// Returns the unit named [name], creating it with [tag] and its place
// among the units.
func (g *gen) unit(name, tag string, rank, index int) *unit {
	if u := g.units[name]; u != nil {
		return u
	}
	u := &unit{name: name, tag: tag, rank: rank, index: index}
	g.units[name] = u
	return u
}

// Makes [u] the unit that the code generated next goes into.
func (g *gen) use(u *unit) {
	g.cur = u
	g.b, g.ind = &u.defs, 0
}

// Returns the unit of the function [f]: its module's, or for an instance
// of generic code or a [copy] of a per-type method, whose code depends on
// the types other modules use it with, the unit of its module's instances.
func (g *gen) funcUnit(f *types.Func, copy bool) *unit {
	m := funcModule(f)
	tag := strings.TrimSuffix(modTag(m), "_")
	index := 0
	if m != nil {
		index = m.Index
	}
	if tag == "" {
		tag = "0"
	}
	if copy || f.TypeArgs != nil || f.Owner != nil && f.Owner.Args != nil || f.Enum != nil && f.Enum.Args != nil {
		u := g.unit("mod"+tag+"_generic", tag+"g", 3, index)
		u.generic = 1
		return u
	}
	return g.unit("mod"+tag, tag, 3, index)
}

// Returns the module that declares [f].
func funcModule(f *types.Func) *types.Module {
	switch {
	case f.Ext != nil:
		return f.Ext
	case f.Module != nil:
		return f.Module
	case f.Owner != nil:
		return f.Owner.Module
	case f.Enum != nil:
		return f.Enum.Module
	case f.Iface != nil:
		return f.Iface.Module
	}
	return nil
}

// Returns the units in the order the program's C lists them.
func (g *gen) sortedUnits() []*unit {
	var out []*unit
	for _, u := range g.units {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		if a.index != b.index {
			return a.index < b.index
		}
		return a.generic < b.generic
	})
	return out
}
