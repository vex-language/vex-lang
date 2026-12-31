package types

import (
	"fmt"
	"slices"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
)

// Returns the struct or enum `.name` belongs to where the generic
// interface [want] is expected: the type argument of [want] that implements
// it and has [name], as Color in `StateValue<Color>`. Reports an error, and
// returns nil, when another implementing type has [name] too, since the two
// can't be told apart, or when no type argument implements [want].
func (c *checker) implicitConformer(im *ast.ImplicitMember, want *Interface) Type {
	name := im.Name.Name
	var args, supply []Type
	for _, a := range want.Args {
		if o, ok := a.(*Optional); ok {
			a = o.Elem
		}
		switch t := a.(type) {
		case *Struct:
			if !c.structImplements(t, want) {
				continue
			}
		case *Enum:
			if !implements(t, want) {
				continue
			}
		default:
			continue
		}
		if !slices.Contains(args, a) {
			args = append(args, a)
			if slices.Contains(staticNames(a), name) {
				supply = append(supply, a)
			}
		}
	}
	others := c.otherConformers(want, args, name)
	switch all := append(slices.Clone(supply), others...); {
	case len(supply) > 0 && len(all) > 1:
		names := make([]string, len(all))
		for i, t := range all {
			names[i] = t.String()
		}
		c.errorAt(im, fmt.Sprintf("write the type name, e.g. %s.%s", names[0], name),
			"'.%s' is ambiguous here: %s implement %s and each has it", name, strings.Join(names, " and "), want)
	case len(supply) == 1:
		c.conformNow(supply[0])
		return supply[0]
	case len(others) > 0:
		c.errorAt(im, fmt.Sprintf("write the type name: %s.%s", others[0], name),
			"'.%s' isn't found through %s, which only looks in its type arguments", name, want)
	case len(args) == 1:
		// The caller reports that this type has no such member.
		return args[0]
	case len(args) == 0:
		c.errorAt(im, "", "'.%s' needs an enum or struct here, but %s is expected", name, want)
	default:
		c.errorAt(im, "write the type name before '."+name+"'", "can't tell which type '.%s' belongs to in %s", name, want)
	}
	return nil
}

// Returns the structs and enums usable here, besides [args], that implement
// [want] and have a case or static member called [name]. Generic types are
// left out: their instances depend on what the program has used so far.
func (c *checker) otherConformers(want *Interface, args []Type, name string) []Type {
	var out []Type
	usable := func(t Type, base string, m *Module) bool {
		return !slices.Contains(args, t) && c.nameable(t, base, m) && slices.Contains(staticNames(t), name)
	}
	for _, s := range c.info.Structs {
		if s.generic == nil && s.Decl != nil && usable(s, s.Name, s.Module) && c.structImplements(s, want) {
			out = append(out, s)
		}
	}
	for _, e := range c.info.Enums {
		if e.generic == nil && e.Decl != nil && usable(e, e.Name, e.Module) && implements(e, want) {
			out = append(out, e)
		}
	}
	return out
}

// Reports whether [s] implements [want]. A struct with fields declared
// without a type gets its interfaces only once those are worked out, so its
// declaration is read instead: working them out here could need the very
// value being checked.
func (c *checker) structImplements(s *Struct, want *Interface) bool {
	if !s.conformLater {
		return implements(s, want)
	}
	defer c.enter(s.Decl)()
	found := false
	c.withEnv(nil, func() {
		for _, te := range s.Decl.Interfaces {
			if isMarker(te) && c.interfaces[te.Name] == nil {
				continue
			}
			if i := c.ifaceRef(te, true, "an interface"); i != nil {
				c.ifaceMembers(i)
				found = found || i.Extends(want)
			}
		}
	})
	return found
}

// Gives [t], the type `.name` was found on, its interfaces, so its value
// converts to the one expected. A struct already being worked out is left
// alone, since its value depends on itself.
func (c *checker) conformNow(t Type) {
	if s, ok := t.(*Struct); ok && s.conformLater && s.inference != inferring {
		c.inferFields(s)
	}
}

// Reports whether [t], declared as [base] in module [m], can be named from
// the current file: declared here or in a module it imports, or exported by
// one of them.
func (c *checker) nameable(t Type, base string, m *Module) bool {
	if m == nil || m == c.mod || c.lookupName(base) == any(t) {
		return true
	}
	for _, imported := range c.imports {
		if x := imported.lookupName(base); x == any(t) && c.reachable(t, m) {
			return true
		}
	}
	return false
}

// Reports whether [t] of module [m] is visible outside it from here.
func (c *checker) reachable(t Type, m *Module) bool {
	var pub, internal bool
	switch t := t.(type) {
	case *Struct:
		pub, internal = t.Decl.Pub, t.Decl.Internal
	case *Enum:
		pub, internal = t.Decl.Pub, t.Decl.Internal
	}
	return pub && (!internal || samePackage(m, c.mod))
}
