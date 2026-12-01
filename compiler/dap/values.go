package dap

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/vex-language/vex-lang/compiler/codegen"
	"github.com/vex-language/vex-lang/compiler/types"
)

// The most elements of a list shown as its children.
const maxElems = 100

// Something whose variables the editor can ask for: the locals of a frame,
// or the members of a value.
type varRef struct {
	frame frameRef
	scope bool

	// C code reading the value, and its type.
	expr string
	typ  types.Type
}

// A variable as the protocol shows it.
type variable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Type  string `json:"type,omitempty"`
	Ref   int    `json:"variablesReference"`
}

// Hands out a reference to [r] and returns it.
func (s *session) addRef(r varRef) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refs = append(s.refs, r)
	return len(s.refs)
}

// Returns the variables of [r].
func (s *session) children(r varRef) []variable {
	if r.scope {
		var out []variable
		for _, v := range s.visible(r.frame) {
			out = append(out, s.value(r.frame, v.Name, v.Expr, v.Type))
		}
		return out
	}
	if list, elem, ok := codegen.DebugList(r.typ, r.expr); ok {
		n, err := s.evalInt(r.frame, codegen.DebugLen(list))
		if err != nil {
			return nil
		}
		var out []variable
		for i := 0; i < int(min(n, maxElems)); i++ {
			out = append(out, s.value(r.frame, fmt.Sprintf("[%d]", i), codegen.DebugElem(elem, list, i), elem))
		}
		if n > maxElems {
			out = append(out, variable{Name: "...", Value: fmt.Sprintf("%d more", n-maxElems)})
		}
		return out
	}
	var out []variable
	for _, f := range codegen.DebugFields(r.typ, r.expr) {
		out = append(out, s.value(r.frame, f.Name, f.Expr, f.Type))
	}
	return out
}

// Returns the variables of the frame [f] that hold values at its line,
// parameters first, then locals in the order they are declared. Of
// variables that share a name, the innermost one shows.
func (s *session) visible(f frameRef) []codegen.DebugVar {
	if f.fn == nil {
		return nil
	}
	var names []string
	if err := s.db.call(map[string]any{"cmd": "locals", "thread": f.thread, "frame": f.index}, &names); err != nil {
		return nil
	}
	inScope := map[string]bool{}
	for _, n := range names {
		inScope[n] = true
	}
	best := map[string]codegen.DebugVar{}
	for _, v := range f.fn.Vars {
		if !inScope[v.Root] || !v.Param && v.Line >= f.line {
			continue
		}
		if old, ok := best[v.Name]; ok && old.Line >= v.Line {
			continue
		}
		best[v.Name] = v
	}
	out := make([]codegen.DebugVar, 0, len(best))
	for _, v := range best {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Param != b.Param {
			return a.Param
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Name < b.Name
	})
	return out
}

// Returns the variable [name] read by the C code [expr], of type [t], as
// Vex shows it.
func (s *session) value(f frameRef, name, expr string, t types.Type) variable {
	v := variable{Name: name, Type: t.String()}
	code, fixed := codegen.DebugRepr(t, expr)
	if fixed != "" {
		v.Value = fixed
		return v
	}
	text, err := s.evalStr(f, code)
	if err != nil {
		v.Value = "<unavailable>"
		return v
	}
	v.Value = text
	if text == "nil" {
		return v
	}
	if _, _, ok := codegen.DebugList(t, expr); ok || len(codegen.DebugFields(t, expr)) > 0 {
		v.Ref = s.addRef(varRef{frame: f, expr: expr, typ: t})
	}
	return v
}

// Evaluates the C code [expr], which gives a `vx_str`, in the frame [f]
// and returns the string.
func (s *session) evalStr(f frameRef, expr string) (string, error) {
	var out string
	err := s.db.call(map[string]any{"cmd": "eval", "thread": f.thread, "frame": f.index, "expr": expr, "kind": "str"}, &out)
	return out, err
}

// Evaluates the C code [expr], which gives an integer, in the frame [f].
func (s *session) evalInt(f frameRef, expr string) (int64, error) {
	var out int64
	err := s.db.call(map[string]any{"cmd": "eval", "thread": f.thread, "frame": f.index, "expr": expr, "kind": "int"}, &out)
	return out, err
}

// Evaluates [text] in the frame [f]: a variable name followed by any
// number of fields and list indexes, as in `cart.items[0].price`.
func (s *session) evaluate(f frameRef, text string) (variable, error) {
	name, rest := splitName(text)
	if name == "" {
		return variable{}, errors.New("only variables, their fields and list elements can be evaluated")
	}
	var root *codegen.DebugVar
	for _, v := range s.visible(f) {
		if v.Name == name {
			root = &v
			break
		}
	}
	if root == nil {
		return variable{}, fmt.Errorf("no variable %s here", name)
	}
	expr, t := root.Expr, root.Type
	for rest != "" {
		switch rest[0] {
		case '.':
			field, after := splitName(rest[1:])
			found := false
			for _, m := range codegen.DebugFields(t, expr) {
				if m.Name == field {
					expr, t, found = m.Expr, m.Type, true
					break
				}
			}
			if !found {
				return variable{}, fmt.Errorf("%s has no field %s", t, field)
			}
			rest = after
		case '[':
			end := strings.IndexByte(rest, ']')
			if end < 0 {
				return variable{}, errors.New("missing ]")
			}
			i, err := strconv.Atoi(strings.TrimSpace(rest[1:end]))
			if err != nil {
				return variable{}, errors.New("a list index must be a number")
			}
			list, elem, ok := codegen.DebugList(t, expr)
			if !ok {
				return variable{}, fmt.Errorf("%s isn't a list", t)
			}
			n, err := s.evalInt(f, codegen.DebugLen(list))
			if err != nil {
				return variable{}, err
			}
			if i < 0 || int64(i) >= n {
				return variable{}, fmt.Errorf("index %d is out of range for a list of %d", i, n)
			}
			expr, t = codegen.DebugElem(elem, list, i), elem
			rest = rest[end+1:]
		default:
			return variable{}, errors.New("only variables, their fields and list elements can be evaluated")
		}
	}
	v := s.value(f, text, expr, t)
	if v.Value == "<unavailable>" {
		return v, fmt.Errorf("can't read %s", text)
	}
	return v, nil
}

// Splits the name at the start of [s] from the rest.
func splitName(s string) (name, rest string) {
	end := 0
	for end < len(s) {
		c := s[end]
		if c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || end > 0 && c >= '0' && c <= '9' {
			end++
			continue
		}
		break
	}
	return s[:end], s[end:]
}
