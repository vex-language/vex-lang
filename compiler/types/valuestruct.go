package types

import (
	"fmt"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
)

// The most 8-byte words a struct passed by value may take, so copying it
// costs no more than a few register moves.
const maxValueWords = 8

// Reports whether the struct is passed and stored by value rather than as
// a reference to a heap object. Only a struct whose copies can't be told
// apart from the original qualifies; see [markValueStructs].
func (s *Struct) ByValue() bool { return s.byValue }

// Decides which structs are passed by value: plain, non-generic structs
// whose fields are all `let` and hold an int, float, bool or string, an
// enum whose cases carry no values, another struct passed by value, or an
// optional one, that implement no interfaces and derive nothing but
// `Equatable`, `Hashable` and `Codable`, and that no `===` or `!==`
// compares. An [AnyHashable] holding one boxes a copy. Nothing can then
// change one or tell two copies apart, so a copy behaves as the shared
// object would. The text of a string field is shared by every copy, and
// the layouts of whatever holds the struct mark its pointer words for the
// collector.
func (c *checker) markValueStructs() {
	words := map[*Struct]int{}
	for _, s := range c.info.Structs {
		if len(c.notValueReasons(s, false)) == 0 {
			s.byValue = true
		}
	}
	// A struct holding one that isn't passed by value isn't either; repeat
	// until nothing changes, so the rule reaches through nested structs.
	for changed := true; changed; {
		changed = false
		clear(words)
		for _, s := range c.info.Structs {
			if s.byValue && valueWords(s, words, map[*Struct]bool{}) > maxValueWords {
				s.byValue = false
				changed = true
			}
		}
	}
	c.checkValueStructAttrs()
	c.valueDebugFields()
}

// Returns why [s] can't be passed by value, or nil when it can be, given
// that the structs its fields hold are. With [nested] it also names each
// field whose struct isn't passed by value.
func (c *checker) notValueReasons(s *Struct, nested bool) []string {
	d := s.Decl
	if d == nil || s.abstract {
		return []string{"it has no declaration"}
	}
	var why []string
	switch {
	case d.Union:
		why = append(why, "it is an extern union")
	case d.Extern:
		why = append(why, "it is an extern struct")
	case d.Extension:
		why = append(why, "it is an extension type")
	}
	if s.Args != nil {
		why = append(why, "it is generic")
	}
	if s == c.info.Error {
		why = append(why, "it is Error")
	}
	// Each call site's location is one static object, and stays `===`.
	if core := c.rootUnit.imports[coreKey]; core != nil && s == core.structs["SourceLocation"] {
		why = append(why, "each call site's location is one shared object")
	}
	if s.Init != nil {
		why = append(why, "it has an init block")
	}
	listed := false
	for _, te := range d.Interfaces {
		if te.Module == "" && len(te.Args) == 0 && te.Name == "Identity" && s.identity {
			why = append(why, "it lists Identity, which compares by identity, and a value struct has none")
			listed = true
			continue
		}
		if te.Module != "" || len(te.Args) > 0 || te.Name != "Equatable" && te.Name != "Hashable" && te.Name != "Codable" {
			why = append(why, "it lists "+ast.TypeString(te)+", and only Equatable, Hashable and Codable keep it inline")
			listed = true
		}
	}
	if len(s.Interfaces) > 0 && !listed {
		why = append(why, "it implements "+s.Interfaces[0].String())
	}
	if c.identical[s] {
		why = append(why, "its values are compared with === or !==")
	}
	if c.weakHeld[s] {
		why = append(why, "a Weak holds its values")
	}
	if len(s.Fields) == 0 && !d.Union && !d.Extension {
		why = append(why, "it has no fields")
	}
	for _, f := range s.Fields {
		switch {
		case !f.Let:
			why = append(why, "field '"+f.Name+"' isn't let")
		case f.ByInit && s.Init == nil:
			why = append(why, "field '"+f.Name+"' is set by init")
		case f.DidSet != nil:
			why = append(why, "field '"+f.Name+"' has a didSet block")
		}
		t := unwrapOpt(f.Type)
		if e, ok := t.(*Enum); ok {
			if e.Args != nil || e.abstract {
				why = append(why, "field '"+f.Name+"' holds "+e.String()+", a generic enum")
			} else if !plainEnum(e) {
				why = append(why, "field '"+f.Name+"' holds "+e.String()+", whose cases carry values")
			}
		} else if inner, ok := t.(*Struct); ok && nested && !inner.byValue {
			if inner == s {
				why = append(why, "field '"+f.Name+"' holds "+s.Name+" itself")
			} else {
				why = append(why, "field '"+f.Name+"' holds "+inner.String()+", which isn't a value struct")
			}
		} else if t == nil {
			why = append(why, "field '"+f.Name+"' has no type")
		} else if _, ok := t.(*Struct); !ok && t != Int && t != Float && t != Bool && t != String {
			why = append(why, "field '"+f.Name+"' has type "+f.Type.String()+", which can't be stored inline")
		}
	}
	for _, m := range s.Methods {
		// A lazy field keeps its value in the object.
		if m.Decl.Lazy {
			why = append(why, "'"+m.Name+"' is a lazy let")
		}
	}
	return why
}

// Reports each struct marked `@valueStruct` that isn't passed by value,
// naming every reason.
func (c *checker) checkValueStructAttrs() {
	saved := c.unit
	defer func() {
		if saved != nil {
			c.setUnit(saved)
		}
	}()
	var structs map[*ast.StructDecl]*Struct
	for _, d := range c.decls {
		sd, ok := d.(*ast.StructDecl)
		if !ok || !sd.ValueStruct || c.units[sd] == nil {
			continue
		}
		if structs == nil {
			structs = map[*ast.StructDecl]*Struct{}
			for _, s := range c.info.Structs {
				if s.Args == nil {
					structs[s.Decl] = s
				}
			}
		}
		c.setUnit(c.units[sd])
		if len(sd.TypeParams) > 0 {
			c.errorAt(sd.Name, "only a struct without type parameters is stored inline", "%s can't be a value struct: it is generic", sd.Name.Name)
			continue
		}
		s := structs[sd]
		if s == nil || s.byValue {
			continue
		}
		why, hint := c.whyNotValue(s)
		c.errorAt(sd.Name, hint, "%s can't be a value struct: %s", sd.Name.Name, strings.Join(why, "; "))
	}
}

// Returns why [s] isn't passed by value, and a hint: the size of each
// field when [s] is too large, or which struct to mark `@valueStruct` to
// learn why a field's struct isn't passed by value.
func (c *checker) whyNotValue(s *Struct) (why []string, hint string) {
	why = c.notValueReasons(s, true)
	sized := true
	for _, f := range s.Fields {
		inner, ok := unwrapOpt(f.Type).(*Struct)
		if !ok || inner.byValue {
			continue
		}
		sized = false
		if hint == "" && inner != s && inner.Decl != nil && !inner.Decl.ValueStruct && inner.Args == nil && samePackage(inner.Module, s.Module) {
			hint = "mark " + inner.String() + " @valueStruct to see why"
		}
	}
	if !sized || len(s.Fields) == 0 {
		return why, hint
	}
	n := 0
	parts := make([]string, len(s.Fields))
	memo := map[*Struct]int{}
	for i, f := range s.Fields {
		w := fieldWords(f, memo, map[*Struct]bool{s: true})
		n += w
		parts[i] = fmt.Sprintf("%s %d", f.Name, w*8)
	}
	if n > maxValueWords {
		why = append(why, fmt.Sprintf("it takes %d bytes, over the %d-byte limit", n*8, maxValueWords*8))
		hint = fmt.Sprintf("%s = %d bytes; a string takes 16, an optional 8 more except an optional enum, other fields 8", strings.Join(parts, " + "), n*8)
	}
	return why, hint
}

// Reports whether no case of [e] carries values. Each case is then a
// static object outside the heap, so a field holding one is a pointer the
// collector skips and copies of it can't be told apart.
func plainEnum(e *Enum) bool {
	if e.Args != nil || e.abstract {
		return false
	}
	for _, cs := range e.Cases {
		if len(cs.Fields) > 0 {
			return false
		}
	}
	return true
}

// Returns the 8-byte words a value of [s] takes, or more than
// [maxValueWords] when it holds a struct not passed by value or holds
// itself, whose size would be unbounded.
func valueWords(s *Struct, memo map[*Struct]int, visiting map[*Struct]bool) int {
	if n, ok := memo[s]; ok {
		return n
	}
	if !s.byValue || visiting[s] {
		return maxValueWords + 1
	}
	visiting[s] = true
	n := 0
	for _, f := range s.Fields {
		n += fieldWords(f, memo, visiting)
	}
	delete(visiting, s)
	memo[s] = n
	return n
}

// Returns the 8-byte words field [f] takes inside a value struct; see
// [valueWords].
func fieldWords(f *Field, memo map[*Struct]int, visiting map[*Struct]bool) int {
	n := 0
	t := f.Type
	if o, ok := t.(*Optional); ok {
		t = o.Elem
		// An optional enum is its pointer, NULL for nil.
		if _, ok := t.(*Enum); !ok {
			n++
		}
	}
	if inner, ok := t.(*Struct); ok {
		n += valueWords(inner, memo, visiting)
	} else if t == String {
		// A pointer to the text and a length.
		n += 2
	} else {
		n++
	}
	return n
}

// Notes that `===` or `!==` compares values of [t], so a struct among
// them keeps its identity.
func (c *checker) noteIdentity(t Type) {
	if s, ok := unwrapOpt(t).(*Struct); ok {
		if c.identical == nil {
			c.identical = map[*Struct]bool{}
		}
		c.identical[s] = true
	}
}
