package lsp

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"testing"
)

// Every list the server sends is a JSON array, never null, also when it is
// empty: some clients, such as LSP4IJ in JetBrains IDEs, fail on a null
// list. Each request runs on documents that give nothing back: one never
// opened, an empty one, one with only a comment and one whose code has
// nothing at the position. A null result is kept only where the protocol
// means "nothing" by it, as for hover.
func TestListsAreNeverNull(t *testing.T) {
	c := start(t)
	for _, p := range nulls(t, c.request("initialize", map[string]any{"rootUri": nil, "capabilities": map[string]any{}})) {
		t.Errorf("initialize: %s is null", p)
	}
	dir := t.TempDir()
	docs := map[string]string{
		"never opened": pathToURI(filepath.Join(dir, "missing.vx")),
		"empty":        c.open(filepath.Join(dir, "empty.vx"), ""),
		"comment":      c.open(filepath.Join(dir, "comment.vx"), "// nothing here\n"),
		"code":         c.open(filepath.Join(dir, "code.vx"), "fn main() {\n    let x = 1\n    println(x)\n}\n\n"),
		// Line 4 ends in a member of a name that doesn't exist, after a
		// number, and in an import that matches nothing.
		"unknown member": c.open(filepath.Join(dir, "member.vx"), "fn main() {\n    let x = 1\n    println(x)\n}\nnothing."),
		"number member":  c.open(filepath.Join(dir, "number.vx"), "fn main() {\n    let x = 1\n    println(x)\n}\n1."),
		"import":         c.open(filepath.Join(dir, "import.vx"), "fn main() {\n    let x = 1\n    println(x)\n}\nimport \"zzz"),
	}
	// The methods whose result is a list, or null only by mistake.
	lists := map[string]bool{
		"textDocument/references":          true,
		"textDocument/formatting":          true,
		"textDocument/codeAction":          true,
		"textDocument/documentSymbol":      true,
		"textDocument/documentHighlight":   true,
		"textDocument/inlayHint":           true,
		"textDocument/completion":          true,
		"textDocument/semanticTokens/full": true,
		"workspace/symbol":                 true,
	}
	var names []string
	for name := range docs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		uri := docs[name]
		doc := map[string]any{"uri": uri}
		for _, pos := range []Position{{Line: 0, Character: 0}, {Line: 4, Character: 0}, {Line: 4, Character: 8}, {Line: 4, Character: 11}} {
			at := map[string]any{"textDocument": doc, "position": pos}
			span := map[string]any{"start": Position{}, "end": pos}
			for _, r := range []struct {
				method string
				params any
			}{
				{"textDocument/completion", at},
				{"textDocument/signatureHelp", at},
				{"textDocument/hover", at},
				{"textDocument/definition", at},
				{"textDocument/references", map[string]any{"textDocument": doc, "position": pos, "context": map[string]any{"includeDeclaration": true}}},
				{"textDocument/prepareRename", at},
				{"textDocument/rename", map[string]any{"textDocument": doc, "position": pos, "newName": "y"}},
				{"textDocument/formatting", map[string]any{"textDocument": doc, "options": map[string]any{"tabSize": 4, "insertSpaces": true}}},
				{"textDocument/codeAction", map[string]any{"textDocument": doc, "range": span, "context": map[string]any{"diagnostics": []any{}}}},
				{"textDocument/documentSymbol", map[string]any{"textDocument": doc}},
				{"textDocument/documentHighlight", at},
				{"textDocument/semanticTokens/full", map[string]any{"textDocument": doc}},
				{"textDocument/inlayHint", map[string]any{"textDocument": doc, "range": span}},
				{"workspace/symbol", map[string]any{"query": "nothingCalledThis"}},
			} {
				raw, rerr := c.call(r.method, r.params)
				if rerr != nil {
					continue
				}
				where := fmt.Sprintf("%s on %s at %d:%d", r.method, name, pos.Line, pos.Character)
				if string(raw) == "null" || len(raw) == 0 {
					if lists[r.method] {
						t.Errorf("%s: the result is null, not a list", where)
					}
					continue
				}
				for _, p := range nulls(t, raw) {
					t.Errorf("%s: %s is null in %s", where, p, raw)
				}
			}
		}
	}
	c.diagnostics(docs["code"])
	for _, m := range c.notes {
		for _, p := range nulls(t, m.Params) {
			t.Errorf("%s: %s is null in %s", m.Method, p, m.Params)
		}
	}
}

// Returns the paths of the null values inside the JSON value [raw].
func nulls(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("decoding %s: %v", raw, err)
	}
	var out []string
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, x := range v {
				if x == nil {
					out = append(out, path+"."+k)
				}
				walk(path+"."+k, x)
			}
		case []any:
			for i, x := range v {
				if x == nil {
					out = append(out, fmt.Sprintf("%s[%d]", path, i))
				}
				walk(fmt.Sprintf("%s[%d]", path, i), x)
			}
		}
	}
	walk("result", v)
	return out
}
