package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/doc"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/types"
)

// Returns the API description of the package at [dir], as
// `vex build --emit-api` writes it.
func apiJSON(t *testing.T, dir string) []byte {
	t.Helper()
	prog, err := modules.LoadWith(dir, modules.Options{Library: true})
	if err != nil {
		t.Fatal(err)
	}
	info, err := types.CheckProgram(prog)
	if err != nil {
		t.Fatal(err)
	}
	mods := doc.FromProgramWith(prog, info)
	var b bytes.Buffer
	if err := doc.WriteAPI(&b, doc.NewSet(mods, nil).API(mods[0].Name)); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Describes the API of doc/hostkit, which uses every construct the
// description covers, and compares it with doc/hostkit.api.json; checks
// that a second run gives the same bytes and that the output fits
// docs/design/api.schema.json.
func TestAPIGolden(t *testing.T) {
	dir := filepath.Join("doc", "hostkit")
	got := apiJSON(t, dir)
	golden(t, filepath.Join("doc", "hostkit.api.json"), got)
	if again := apiJSON(t, dir); !bytes.Equal(got, again) {
		t.Error("a second run gave different output")
	}
	if abs, _ := filepath.Abs(dir); bytes.Contains(got, []byte(filepath.ToSlash(abs))) || bytes.Contains(got, []byte(abs)) {
		t.Error("the output holds an absolute path")
	}
	validateAPI(t, got)
}

// Checks [data] against docs/design/api.schema.json.
func validateAPI(t *testing.T, data []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "docs", "design", "api.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema, value any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("schema: %v", err)
	}
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatalf("output: %v", err)
	}
	v := &validator{root: schema.(map[string]any)}
	v.check(schema, value, "$")
	for _, e := range v.errs {
		t.Error(e)
	}
}

func TestAPISchemaRejects(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "docs", "design", "api.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		`{"version": 2, "package": "a", "modules": []}`,
		`{"version": 1, "package": "a", "modules": [], "extra": 1}`,
		`{"version": 1, "package": "a", "modules": [{"name": "a", "path": "", "declarations": [{"kind": "struct"}]}]}`,
		`{"version": 1, "package": "a", "modules": [{"name": "a", "path": "", "declarations": [
			{"kind": "typedef", "name": "Q", "id": "Q", "visibility": "pub", "signature": "typedef Q = int",
			 "location": {"file": "a.vx", "line": 1, "column": 1}}]}]}`,
		`{"version": 1, "package": "a", "modules": [{"name": "a", "path": "", "declarations": [
			{"kind": "typedef", "name": "Q", "id": "Q", "visibility": "pub", "signature": "typedef Q = int",
			 "location": {"file": "a.vx", "line": 1, "column": 1}, "type": {"kind": "named", "name": "X"}}]}]}`,
	} {
		var value any
		if err := json.Unmarshal([]byte(bad), &value); err != nil {
			t.Fatal(err)
		}
		v := &validator{root: schema.(map[string]any)}
		v.check(schema, value, "$")
		if len(v.errs) == 0 {
			t.Errorf("the schema accepts %s", bad)
		}
	}
}

// Checks JSON values against the part of JSON Schema that
// api.schema.json uses, and fails on any other keyword.
type validator struct {
	root map[string]any
	errs []string
}

// The keywords that only describe and so need no check.
var annotations = []string{"$schema", "$id", "$defs", "title", "description"}

func (v *validator) fail(at, format string, args ...any) {
	v.errs = append(v.errs, at+": "+fmt.Sprintf(format, args...))
}

// Reports whether [value] fits [schema], without recording errors.
func (v *validator) fits(schema, value any, at string) bool {
	sub := &validator{root: v.root}
	sub.check(schema, value, at)
	return len(sub.errs) == 0
}

func (v *validator) check(schema, value any, at string) {
	s, ok := schema.(map[string]any)
	if !ok {
		v.fail(at, "schema is not an object")
		return
	}
	for key, rule := range s {
		switch key {
		case "$ref":
			ref := rule.(string)
			name, ok := strings.CutPrefix(ref, "#/$defs/")
			def := v.root["$defs"].(map[string]any)[name]
			if !ok || def == nil {
				v.fail(at, "unknown $ref %s", ref)
				continue
			}
			v.check(def, value, at)
		case "type":
			if !hasType(value, rule.(string)) {
				v.fail(at, "want %s, have %v", rule, value)
			}
		case "const":
			if !reflect.DeepEqual(rule, value) {
				v.fail(at, "want %v, have %v", rule, value)
			}
		case "enum":
			if !slices.ContainsFunc(rule.([]any), func(x any) bool { return reflect.DeepEqual(x, value) }) {
				v.fail(at, "%v is not one of %v", value, rule)
			}
		case "minimum":
			if n, ok := value.(float64); ok && n < rule.(float64) {
				v.fail(at, "%v is below %v", n, rule)
			}
		case "required":
			obj, ok := value.(map[string]any)
			for _, name := range rule.([]any) {
				if _, has := obj[name.(string)]; ok && !has {
					v.fail(at, "missing %s", name)
				}
			}
		case "properties":
			obj, _ := value.(map[string]any)
			props := rule.(map[string]any)
			for name, x := range obj {
				if p, ok := props[name]; ok {
					v.check(p, x, at+"."+name)
				}
			}
		case "additionalProperties":
			obj, _ := value.(map[string]any)
			props, _ := s["properties"].(map[string]any)
			for name := range obj {
				if _, ok := props[name]; !ok && rule == false {
					v.fail(at, "unexpected property %s", name)
				}
			}
		case "items":
			list, _ := value.([]any)
			for i, x := range list {
				v.check(rule, x, fmt.Sprintf("%s[%d]", at, i))
			}
		case "allOf":
			for _, sub := range rule.([]any) {
				v.check(sub, value, at)
			}
		case "if":
			if v.fits(rule, value, at) {
				if then, ok := s["then"]; ok {
					v.check(then, value, at)
				}
			}
		case "then":
		default:
			if !slices.Contains(annotations, key) {
				v.fail(at, "the validator doesn't know the keyword %s", key)
			}
		}
	}
}

func hasType(value any, name string) bool {
	switch name {
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "string":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "integer":
		n, ok := value.(float64)
		return ok && n == float64(int64(n))
	}
	return false
}
