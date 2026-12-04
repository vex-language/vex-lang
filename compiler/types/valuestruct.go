package types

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
		if c.valueCandidate(s) {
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
}

// Reports whether [s] could be passed by value, given that the structs its
// fields hold are.
func (c *checker) valueCandidate(s *Struct) bool {
	d := s.Decl
	if d == nil || d.Extern || d.Union || d.Extension || s.Args != nil || s.abstract || s.Underlying() != nil ||
		s.Init != nil || len(s.Interfaces) > 0 || len(s.Members) > 0 || s == c.info.Error || c.identical[s] || len(s.Fields) == 0 {
		return false
	}
	// Each call site's location is one static object, and stays `===`.
	if core := c.rootUnit.imports[coreKey]; core != nil && s == core.structs["SourceLocation"] {
		return false
	}
	for _, te := range d.Interfaces {
		if te.Module != "" || len(te.Args) > 0 || te.Name != "Equatable" && te.Name != "Hashable" && te.Name != "Codable" {
			return false
		}
	}
	for _, m := range s.Methods {
		// A lazy field keeps its value in the object.
		if m.Decl.Lazy {
			return false
		}
	}
	for _, f := range s.Fields {
		if !f.Let || f.ByInit || f.DidSet != nil {
			return false
		}
		t := unwrapOpt(f.Type)
		if e, ok := t.(*Enum); ok {
			if !plainEnum(e) {
				return false
			}
		} else if _, ok := t.(*Struct); !ok && t != Int && t != Float && t != Bool && t != String {
			return false
		}
	}
	return true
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
	}
	delete(visiting, s)
	memo[s] = n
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
