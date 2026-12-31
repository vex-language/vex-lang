package tests

import (
	"fmt"
	"strings"
	"testing"
)

// The declarations behind the statements of [generator.store].
const storePrelude = `interface Tagged {
    get tag -> string
    set tag(value: string)
    get mark -> Point
    set mark(value: Point)
}

struct Plain: Tagged {
    tag: string
    mark: Point
}

// The observers keep the old value in another object, so that their own
// stores don't record the object whose field was set.
struct Watched: Tagged {
    tag: string {
        didSet {
            changes += 1
            log.tag = oldValue
        }
    }
    mark: Point {
        didSet {
            changes += 1
            log.mark = oldValue
        }
    }
    log: Plain
    changes: int = 0
}

var gText = "g"
var gPoint = Point(a: 0, s: "g")
var gTagged: [Tagged] = []
var gSetText: [fn(string)] = []
var gSetPoint: [fn(Point)] = []

`

// The start of main: objects that live to its end, so that they are old
// by the time they are stored into. Both closures and both structs are
// kept in globals, which puts them and the captured vars on the heap.
var storeSetup = []string{
	`let plain = Plain(tag: "p", mark: Point(a: 1, s: "p"))`,
	`let watched = Watched(tag: "w", mark: Point(a: 2, s: "w"), log: Plain(tag: "l", mark: Point(a: 3, s: "l")))`,
	`gTagged.push(plain)`,
	`gTagged.push(watched)`,
	`var boxText = "b"`,
	`var boxPoint = Point(a: 4, s: "b")`,
	`gSetText.push(fn(value: string) { boxText = value })`,
	`gSetPoint.push(fn(value: Point) { boxPoint = value })`,
}

// A Plain or a Watched as the generator evaluates it; log is nil for a
// Plain.
type tagged struct {
	tag     string
	mark    *point
	log     *tagged
	changes int64
}

// Gives [e] the values [storeSetup] declares.
func setupStores(e env) {
	e["plain"] = &tagged{tag: "p", mark: &point{1, "p"}}
	e["watched"] = &tagged{tag: "w", mark: &point{2, "w"}, log: &tagged{tag: "l", mark: &point{3, "l"}}}
	e["boxText"], e["boxPoint"] = "b", &point{4, "b"}
	e["gText"], e["gPoint"] = "g", &point{0, "g"}
}

func (t *tagged) setTag(v string) {
	old := t.tag
	t.tag = v
	if t.log != nil {
		t.changes++
		t.log.tag = old
	}
}

func (t *tagged) setMark(v *point) {
	old := t.mark
	t.mark = v
	if t.log != nil {
		t.changes++
		t.log.mark = old
	}
}

// Returns a string that is allocated where it is used, so a store of it
// puts a young object into an old one.
func (g *generator) freshStr() expr {
	s, n := g.expr(tStr), g.expr(tInt)
	return expr{`"{` + s.code + `}#{` + n.code + `}"`, func(e env) any {
		a := s.eval(e).(string)
		return capped(a + "#" + show(n.eval(e)))
	}}
}

// Returns a line printing everything the stores write, long after they
// wrote it.
func readStores() stmt {
	const line = `println("{plain.tag}|{plain.mark}|{watched.tag}|{watched.mark}|{watched.log.tag}|{watched.log.mark}|{gText}|{gPoint}|{boxText}|{boxPoint}")`
	return stmt{[]string{line}, func(e env, out *strings.Builder) {
		p, w := e["plain"].(*tagged), e["watched"].(*tagged)
		parts := []any{p.tag, p.mark, w.tag, w.mark, w.log.tag, w.log.mark, e["gText"], e["gPoint"], e["boxText"], e["boxPoint"]}
		for i, v := range parts {
			if i > 0 {
				out.WriteString("|")
			}
			out.WriteString(show(v))
		}
		out.WriteString("\n")
	}}
}

// Returns a store of a new string or Point through an interface's setter,
// into a field with didSet, into a global, or into a captured var, followed
// by a line that reads it back and allocates, so that a collection comes
// after the store. At times it returns [readStores] instead.
func (g *generator) store() stmt {
	if g.r.Intn(5) == 0 {
		return readStores()
	}
	point := g.r.Intn(2) == 0
	var x expr
	if point {
		x = g.expr(tPoint)
		if !strings.HasPrefix(x.code, "Point(") {
			a, s := g.expr(tInt), g.freshStr()
			x = expr{"Point(a: " + a.code + ", s: " + s.code + ")", pointOf(a, s)}
		}
	} else {
		x = g.freshStr()
	}
	switch g.r.Intn(4) {
	case 0:
		i := g.r.Intn(2)
		return g.fieldStore(fmt.Sprintf("gTagged[%d]", i), []string{"plain", "watched"}[i], x, point)
	case 1:
		name := []string{"plain", "watched", "watched"}[g.r.Intn(3)]
		return g.fieldStore(name, name, x, point)
	case 2:
		if point {
			return varStore("gPoint = "+x.code, "gPoint", x, false)
		}
		if g.r.Intn(3) == 0 {
			return varStore("gText += "+x.code, "gText", x, true)
		}
		return varStore("gText = "+x.code, "gText", x, false)
	}
	name, setter := "boxText", "gSetText"
	if point {
		name, setter = "boxPoint", "gSetPoint"
	}
	if g.r.Intn(2) == 0 {
		return varStore(setter+"[0]("+x.code+")", name, x, false)
	}
	return varStore(name+" = "+x.code, name, x, false)
}

func pointOf(a, s expr) func(env) any {
	return func(e env) any {
		av := a.eval(e).(int64)
		return &point{av, s.eval(e).(string)}
	}
}

// Returns a store of [x] into the tag or mark of the object [name], which
// the code reaches as [target].
func (g *generator) fieldStore(target, name string, x expr, isPoint bool) stmt {
	field, op := "tag", "="
	if isPoint {
		field = "mark"
	} else if g.r.Intn(4) == 0 {
		op = "+="
	}
	read := fmt.Sprintf("{%s.%s}", name, field)
	if name == "watched" {
		read += fmt.Sprintf("|{watched.log.%s}|{watched.changes}", field)
	}
	line := fmt.Sprintf("%s.%s %s %s", target, field, op, x.code)
	return stmt{[]string{line, `println("` + read + `")`}, func(e env, out *strings.Builder) {
		t := e[name].(*tagged)
		switch {
		case isPoint:
			t.setMark(x.eval(e).(*point))
			out.WriteString(repr(t.mark))
		case op == "+=":
			old := t.tag
			t.setTag(capped(old + x.eval(e).(string)))
			out.WriteString(t.tag)
		default:
			t.setTag(x.eval(e).(string))
			out.WriteString(t.tag)
		}
		if t.log != nil {
			if isPoint {
				out.WriteString("|" + repr(t.log.mark))
			} else {
				out.WriteString("|" + t.log.tag)
			}
			out.WriteString("|" + show(t.changes))
		}
		out.WriteString("\n")
	}}
}

// Returns the store [line] into the global or captured var [name], which
// appends to the var when [add] is set.
func varStore(line, name string, x expr, add bool) stmt {
	return stmt{[]string{line, `println("{` + name + `}")`}, func(e env, out *strings.Builder) {
		if add {
			old := e[name].(string)
			e[name] = capped(old + x.eval(e).(string))
		} else {
			e[name] = x.eval(e)
		}
		out.WriteString(show(e[name]) + "\n")
	}}
}

// The programs of a default run hold every kind of store.
func TestGeneratedStoreKinds(t *testing.T) {
	var all strings.Builder
	for seed := int64(1); seed <= 12; seed++ {
		src, _, _ := generateProgram(seed)
		all.WriteString(src)
	}
	src := all.String()
	for kind, code := range map[string]string{
		"interface setter":          "gTagged[0].tag = ",
		"interface setter, didSet":  "gTagged[1].mark = ",
		"didSet":                    "  watched.tag = ",
		"global":                    "  gText = ",
		"global, Point":             "  gPoint = ",
		"captured var":              "  boxText = ",
		"captured var in a closure": "gSetPoint[0](",
	} {
		if !strings.Contains(src, code) {
			t.Errorf("no %s store: no program has %q", kind, code)
		}
	}
}
