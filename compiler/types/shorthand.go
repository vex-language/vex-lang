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
		if s, ok := a.(*Struct); ok && s.conformLater {
			c.inferFields(s)
		}
		switch a.(type) {
		case *Struct, *Enum:
			if implements(a, want) && !slices.Contains(args, a) {
				args = append(args, a)
				if slices.Contains(staticNames(a), name) {
					supply = append(supply, a)
				}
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
	add := func(t Type, m *Module, pub, internal bool) {
		if !slices.Contains(args, t) && c.visible(m, pub, internal) && slices.Contains(staticNames(t), name) {
			out = append(out, t)
		}
	}
	for _, s := range c.info.Structs {
		if s.conformLater {
			c.inferFields(s)
		}
		if s.generic == nil && s.Decl != nil && implements(s, want) {
			add(s, s.Module, s.Decl.Pub, s.Decl.Internal)
		}
	}
	for _, e := range c.info.Enums {
		if e.generic == nil && e.Decl != nil && implements(e, want) {
			add(e, e.Module, e.Decl.Pub, e.Decl.Internal)
		}
	}
	return out
}

// Reports whether a type of module [m] can be named from the current file.
func (c *checker) visible(m *Module, pub, internal bool) bool {
	if m == nil || m == c.mod {
		return true
	}
	if !pub || internal && !samePackage(m, c.mod) {
		return false
	}
	for _, imported := range c.imports {
		if imported == m {
			return true
		}
	}
	return false
}
