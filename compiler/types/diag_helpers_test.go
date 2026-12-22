package types

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Returns the errors of [src] as "line:column: message", in source order.
// A source that imports packages is checked as a one-file project.
func diagLines(t *testing.T, src string) []string {
	t.Helper()
	if strings.HasPrefix(src, "import ") || strings.Contains(src, "\nimport ") {
		_, errs := checkProject(t, map[string]string{"main.vx": src})
		if errs == "" {
			return nil
		}
		lines := strings.Split(errs, "\n")
		for i, l := range lines {
			lines[i] = strings.TrimPrefix(l, "app/main.vx:")
		}
		return lines
	}
	_, list := check(t, src)
	list.Sort()
	var got []string
	for _, d := range list {
		got = append(got, fmt.Sprintf("%s: %s", d.Pos, d.Message))
	}
	return got
}

// Checks that [src] fails with exactly the errors in [want], each as
// "line:column: message", in source order.
func wantDiags(t *testing.T, src string, want ...string) {
	t.Helper()
	got := diagLines(t, src)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("errors differ\n--- got\n%s\n--- want\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Checks that [src] has no errors.
func mustCheck(t *testing.T, src string) *Info {
	t.Helper()
	info, list := check(t, src)
	if len(list) > 0 {
		t.Fatalf("unexpected errors:\n%v", list)
	}
	return info
}

// Returns the distinct types given to each local variable name.
func localTypes(info *Info) map[string][]string {
	sets := map[string]map[string]bool{}
	for id, v := range info.Defs {
		if v.Kind != LocalVar {
			continue
		}
		if sets[id.Name] == nil {
			sets[id.Name] = map[string]bool{}
		}
		sets[id.Name][v.Type.String()] = true
	}
	out := map[string][]string{}
	for name, set := range sets {
		for ty := range set {
			out[name] = append(out[name], ty)
		}
		slices.Sort(out[name])
	}
	return out
}

// Checks that each local variable in [want] has exactly the given type.
func wantLocalTypes(t *testing.T, info *Info, want map[string]string) {
	t.Helper()
	got := localTypes(info)
	for name, ty := range want {
		if g := got[name]; len(g) != 1 || g[0] != ty {
			t.Errorf("%s: got %v, want %s", name, g, ty)
		}
	}
}

// Splits [text] into files at lines of the form "=== path".
func splitFiles(text string) map[string]string {
	files := map[string]string{}
	var name string
	for _, line := range strings.SplitAfter(text, "\n") {
		if p, ok := strings.CutPrefix(line, "=== "); ok {
			name = strings.TrimSpace(p)
			continue
		}
		files[name] += line
	}
	return files
}

// Checks that the project in [text] (files split by "=== path" lines)
// fails with exactly the errors in [want], each as "file:line:col: message".
func wantProjectDiags(t *testing.T, text string, want ...string) {
	t.Helper()
	_, errs := checkProject(t, splitFiles(text))
	var got []string
	if errs != "" {
		got = strings.Split(errs, "\n")
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("errors differ\n--- got\n%s\n--- want\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
