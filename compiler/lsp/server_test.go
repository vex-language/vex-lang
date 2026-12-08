package lsp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// An editor talking to a server running in the same process.
type client struct {
	t      *testing.T
	w      *writer
	nextID int
	done   chan error

	// The messages from the server, read as they come so that the server
	// never waits on a write, such as diagnostics sent after the last
	// response a test reads.
	msgs chan *message

	// The latest diagnostics published for each URI.
	diags map[string][]Diagnostic
	notes []*message
}

// Starts a server and initializes it.
func start(t *testing.T) *client {
	t.Helper()
	toServer, fromClient := io.Pipe()
	toClient, fromServer := io.Pipe()
	c := &client{
		t:     t,
		w:     &writer{w: fromClient},
		done:  make(chan error, 1),
		msgs:  make(chan *message, 1024),
		diags: map[string][]Diagnostic{},
	}
	opts := Options{StdDir: t.TempDir(), Version: "test"}
	go func() {
		err := Serve(toServer, fromServer, opts)
		fromServer.Close()
		c.done <- err
	}()
	go func() {
		r := &reader{r: bufio.NewReader(toClient)}
		for {
			m, err := r.read()
			if err != nil {
				close(c.msgs)
				return
			}
			c.msgs <- m
		}
	}()
	t.Cleanup(func() {
		fromClient.Close()
		// Keep reading until the server stops, so it never blocks.
		go func() {
			for range c.msgs {
			}
		}()
		select {
		case <-c.done:
		case <-time.After(30 * time.Second):
			t.Error("the server didn't stop")
		}
	})
	c.request("initialize", map[string]any{"rootUri": nil, "capabilities": map[string]any{}})
	c.notify("initialized", map[string]any{})
	return c
}

func (c *client) notify(method string, params any) {
	c.t.Helper()
	if err := c.w.notify(method, params); err != nil {
		c.t.Fatal(err)
	}
}

// Sends a request and returns its result, failing the test on an error.
func (c *client) request(method string, params any) json.RawMessage {
	c.t.Helper()
	result, err := c.call(method, params)
	if err != nil {
		c.t.Fatalf("%s: %v", method, err)
	}
	return result
}

// Sends a request and returns its result or error.
func (c *client) call(method string, params any) (json.RawMessage, *rpcError) {
	c.t.Helper()
	c.nextID++
	id := json.RawMessage(fmt.Sprint(c.nextID))
	if err := c.w.write(map[string]any{"jsonrpc": "2.0", "id": &id, "method": method, "params": params}); err != nil {
		c.t.Fatal(err)
	}
	timeout := time.After(60 * time.Second)
	for {
		var m *message
		select {
		case got, ok := <-c.msgs:
			if !ok {
				c.t.Fatalf("%s: the server closed the connection", method)
			}
			m = got
		case <-timeout:
			c.t.Fatalf("%s: no response", method)
		}
		if m.ID == nil {
			c.notes = append(c.notes, m)
			if m.Method == "textDocument/publishDiagnostics" {
				var p publishDiagnosticsParams
				json.Unmarshal(m.Params, &p)
				c.diags[p.URI] = p.Diagnostics
			}
			continue
		}
		if string(*m.ID) != string(id) {
			c.t.Fatalf("response to %s has id %s", *m.ID, id)
		}
		return m.Result, m.Error
	}
}

// Decodes [raw] into [v].
func decodeInto(t *testing.T, raw json.RawMessage, v any) {
	t.Helper()
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("decoding %s: %v", raw, err)
	}
}

// Writes [files] into a new folder and returns its path.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// Opens the file at [path] with its text on disk, or [text] when given,
// and returns its URI.
func (c *client) open(path string, text ...string) string {
	c.t.Helper()
	src := ""
	if len(text) > 0 {
		src = text[0]
	} else {
		b, err := os.ReadFile(path)
		if err != nil {
			c.t.Fatal(err)
		}
		src = string(b)
	}
	uri := pathToURI(path)
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "vex", "version": 1, "text": src}})
	return uri
}

// Replaces the text of document [uri].
func (c *client) change(uri string, version int, text string) {
	c.t.Helper()
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": version},
		"contentChanges": []map[string]any{{"text": text}},
	})
}

// Waits until the server has handled every message so far, and returns
// the diagnostics last published for [uri].
func (c *client) diagnostics(uri string) []Diagnostic {
	c.t.Helper()
	c.request("textDocument/hover", positionParams{TextDocument: textDocumentIdentifier{URI: uri}})
	return c.diags[uri]
}

// Returns the position of the [n]th (from 0) occurrence of [marker] in
// [text], moved [shift] characters to the right.
func at(t *testing.T, text, marker string, n, shift int) Position {
	t.Helper()
	off := -1
	for i := 0; i <= n; i++ {
		j := strings.Index(text[off+1:], marker)
		if j < 0 {
			t.Fatalf("no occurrence %d of %q", n, marker)
		}
		off += 1 + j
	}
	return offsetToPosition(text, off+shift)
}

func params(uri string, pos Position) positionParams {
	return positionParams{TextDocument: textDocumentIdentifier{URI: uri}, Position: pos}
}

const shopMain = `import "vex:math"
import "models"

/// Adds up the prices of [items].
fn total(items: [models.Item]) -> int {
    var sum = 0
    for item in items {
        sum += item.price
    }
    return sum
}

fn main() {
    let items = [models.Item(name: "pen", price: 3), models.Item(name: "ink", price: 9)]
    let first = items[0]
    println(first.label())
    println(total(items))
    println(math.max(total(items), 2))
}
`

const shopModels = `/// Something the shop sells.
pub struct Item {
    pub name: string

    /// The price in cents.
    pub price: int

    /// Returns the name and the price.
    pub fn label() -> string => "{name}: {price}"
}
`

// Writes a project with a main module and a models module.
func shopProject(t *testing.T) (dir, main, models string) {
	dir = writeFiles(t, map[string]string{
		"package.toml":     "[package]\nname = \"shop\"\n",
		"main.vx":          shopMain,
		"models/models.vx": shopModels,
	})
	return dir, filepath.Join(dir, "main.vx"), filepath.Join(dir, "models", "models.vx")
}

func TestLifecycle(t *testing.T) {
	c := start(t)
	result, err := c.call("textDocument/unknownThing", map[string]any{})
	if err == nil || err.Code != codeMethodNotFound {
		t.Errorf("unknown method: got %s, %v", result, err)
	}
	if r := c.request("shutdown", nil); string(r) != "null" {
		t.Errorf("shutdown result %s", r)
	}
	c.notify("exit", nil)
	select {
	case err := <-c.done:
		if err != nil {
			t.Errorf("exit after shutdown: %v", err)
		}
		c.done <- nil
	case <-time.After(5 * time.Second):
		t.Fatal("the server didn't exit")
	}
}

func TestInitializeCapabilities(t *testing.T) {
	toServer, fromClient := io.Pipe()
	toClient, fromServer := io.Pipe()
	go Serve(toServer, fromServer, Options{StdDir: t.TempDir()})
	defer fromClient.Close()
	w := &writer{w: fromClient}
	r := &reader{r: bufio.NewReader(toClient)}
	id := json.RawMessage("1")
	w.write(map[string]any{"jsonrpc": "2.0", "id": &id, "method": "hover", "params": map[string]any{}})
	m, err := r.read()
	if err != nil || m.Error == nil || m.Error.Code != codeNotInitialized {
		t.Fatalf("request before initialize: %+v, %v", m, err)
	}
	id = json.RawMessage("2")
	w.write(map[string]any{"jsonrpc": "2.0", "id": &id, "method": "initialize", "params": map[string]any{}})
	m, err = r.read()
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Capabilities map[string]any `json:"capabilities"`
	}
	json.Unmarshal(m.Result, &res)
	for _, k := range []string{"hoverProvider", "definitionProvider", "referencesProvider", "renameProvider", "completionProvider", "signatureHelpProvider", "codeActionProvider", "textDocumentSync", "documentSymbolProvider", "documentHighlightProvider", "workspaceSymbolProvider", "inlayHintProvider", "semanticTokensProvider"} {
		if res.Capabilities[k] == nil {
			t.Errorf("missing capability %s", k)
		}
	}
	if res.Capabilities["documentFormattingProvider"] != true {
		t.Errorf("formatting isn't offered")
	}
}

func TestDiagnosticsAsYouType(t *testing.T) {
	dir := writeFiles(t, map[string]string{"main.vx": "fn main() {\n    println(1)\n}\n"})
	c := start(t)
	path := filepath.Join(dir, "main.vx")
	uri := c.open(path)
	if d := c.diagnostics(uri); len(d) != 0 {
		t.Fatalf("clean file: %+v", d)
	}

	// A type error, with the compiler's hint as related information.
	src := "fn main() {\n    let x: float = 1\n    let n: int = \"a\"\n    println(x, n)\n}\n"
	c.change(uri, 2, src)
	d := c.diagnostics(uri)
	if len(d) == 0 {
		t.Fatal("no diagnostics for a type error")
	}
	found := false
	for _, dg := range d {
		if strings.Contains(dg.Message, "expected int, found string") {
			found = true
			if dg.Range.Start != (Position{Line: 2, Character: 17}) {
				t.Errorf("range %+v", dg.Range)
			}
			if len(dg.RelatedInformation) != 1 || !strings.Contains(dg.RelatedInformation[0].Message, "int(...)") {
				t.Errorf("hint %+v", dg.RelatedInformation)
			}
			if dg.Severity != severityError {
				t.Errorf("severity %d", dg.Severity)
			}
		}
	}
	if !found {
		t.Errorf("diagnostics %+v", d)
	}

	// A syntax error, then broken text the lexer rejects: neither stops
	// the server.
	c.change(uri, 3, "fn main() {\n    let = 1\n}\n")
	if d := c.diagnostics(uri); len(d) == 0 || !strings.Contains(d[0].Message, "expected") {
		t.Errorf("syntax error: %+v", d)
	}
	c.change(uri, 4, "fn main() {\n    let s = \"abc\n}\n")
	if d := c.diagnostics(uri); len(d) == 0 {
		t.Errorf("no diagnostics for an unterminated string")
	}

	// A warning.
	c.change(uri, 5, "fn main() {\n    let unused = 1\n}\n")
	d = c.diagnostics(uri)
	if len(d) != 1 || d[0].Severity != severityWarning {
		t.Errorf("warning: %+v", d)
	}

	// Fixed again: the diagnostics clear.
	c.change(uri, 6, "fn main() {\n    println(1)\n}\n")
	if d := c.diagnostics(uri); len(d) != 0 {
		t.Errorf("after the fix: %+v", d)
	}
}

func TestDiagnosticsAcrossModules(t *testing.T) {
	_, main, models := shopProject(t)
	c := start(t)
	mainURI := c.open(main)
	if d := c.diagnostics(mainURI); len(d) != 0 {
		t.Fatalf("clean project: %+v", d)
	}
	// Breaking the models module, unsaved, shows errors where it is used.
	modelsURI := c.open(models)
	c.change(modelsURI, 2, strings.Replace(shopModels, "pub price: int", "price: int", 1))
	d := c.diagnostics(mainURI)
	if len(d) == 0 || !strings.Contains(d[0].Message, "private") {
		t.Errorf("main after models changed: %+v", d)
	}
}

func TestHover(t *testing.T) {
	_, main, _ := shopProject(t)
	c := start(t)
	uri := c.open(main)
	tests := []struct {
		pos  Position
		want []string
	}{
		{at(t, shopMain, "total(items)", 0, 1), []string{"fn total(items: [models.Item]) -> int", "Adds up the prices"}},
		{at(t, shopMain, "label()", 0, 2), []string{"fn Item.label() -> string", "Returns the name and the price."}},
		{at(t, shopMain, "item.price", 0, 6), []string{"price: int", "The price in cents."}},
		{at(t, shopMain, "sum +=", 0, 1), []string{"var sum: int"}},
		{at(t, shopMain, "first.label", 0, 1), []string{"let first: models.Item"}},
		{at(t, shopMain, "models.Item(", 0, 8), []string{"struct Item", "Something the shop sells."}},
		{at(t, shopMain, "math.max", 0, 6), []string{"fn max("}},
	}
	for _, tt := range tests {
		var h hover
		decodeInto(t, c.request("textDocument/hover", params(uri, tt.pos)), &h)
		for _, w := range tt.want {
			if !strings.Contains(h.Contents.Value, w) {
				t.Errorf("hover at %+v: want %q in %q", tt.pos, w, h.Contents.Value)
			}
		}
	}
	if r := c.request("textDocument/hover", params(uri, Position{Line: 3, Character: 0})); string(r) != "null" {
		t.Errorf("hover on a comment: %s", r)
	}
}

func TestHoverTypeParamDefault(t *testing.T) {
	src := "enum NoRoute: Hashable {\n    none\n}\n\nstruct Stack<R: Hashable = NoRoute> {\n    path: [R] = []\n}\n\nfn main() {\n    let s = Stack()\n    println(s.path.len)\n}\n"
	dir := writeFiles(t, map[string]string{"package.toml": "[package]\nname = \"nav\"\n", "main.vx": src})
	c := start(t)
	uri := c.open(filepath.Join(dir, "main.vx"))
	for _, tt := range []struct {
		marker string
		shift  int
		want   string
	}{
		{"R: Hashable", 0, "(type parameter) R: Hashable = NoRoute"},
		{"Stack()", 1, "struct Stack<R = NoRoute>"},
	} {
		var h hover
		decodeInto(t, c.request("textDocument/hover", params(uri, at(t, src, tt.marker, 0, tt.shift))), &h)
		if !strings.Contains(h.Contents.Value, tt.want) {
			t.Errorf("hover on %q: want %q in %q", tt.marker, tt.want, h.Contents.Value)
		}
	}
}

func TestDefinition(t *testing.T) {
	_, main, models := shopProject(t)
	c := start(t)
	uri := c.open(main)

	var loc Location
	decodeInto(t, c.request("textDocument/definition", params(uri, at(t, shopMain, "first.label", 0, 7))), &loc)
	if loc.URI != pathToURI(models) || loc.Range.Start != at(t, shopModels, "label", 0, 0) {
		t.Errorf("method: %+v", loc)
	}
	decodeInto(t, c.request("textDocument/definition", params(uri, at(t, shopMain, "total(items))", 0, 0))), &loc)
	if loc.URI != uri || loc.Range.Start != at(t, shopMain, "total", 0, 0) {
		t.Errorf("function: %+v", loc)
	}
	decodeInto(t, c.request("textDocument/definition", params(uri, at(t, shopMain, "price: 3", 0, 0))), &loc)
	if loc.URI != pathToURI(models) || loc.Range.Start != at(t, shopModels, "price: int", 0, 0) {
		t.Errorf("named argument: %+v", loc)
	}
	decodeInto(t, c.request("textDocument/definition", params(uri, at(t, shopMain, "[models.Item]", 0, 9))), &loc)
	if loc.URI != pathToURI(models) || loc.Range.Start != at(t, shopModels, "Item", 0, 0) {
		t.Errorf("type: %+v", loc)
	}

	// A name of the standard library opens its source.
	decodeInto(t, c.request("textDocument/definition", params(uri, at(t, shopMain, "math.max", 0, 6))), &loc)
	path, ok := uriToPath(loc.URI)
	if !ok {
		t.Fatalf("std definition: %+v", loc)
	}
	src, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(src), "fn max") {
		t.Errorf("std file %s: %v", path, err)
	}
}

func TestReferences(t *testing.T) {
	_, main, models := shopProject(t)
	c := start(t)
	uri := c.open(main)
	var locs []Location
	p := referenceParams{positionParams: params(uri, at(t, shopMain, "models.Item(", 0, 8))}
	p.Context.IncludeDeclaration = true
	decodeInto(t, c.request("textDocument/references", p), &locs)
	got := map[string]int{}
	for _, l := range locs {
		got[l.URI]++
	}
	// The declaration, and three uses in main: the parameter type and two
	// constructor calls.
	if got[pathToURI(models)] != 1 || got[uri] != 3 {
		t.Errorf("references to Item: %+v", locs)
	}

	p = referenceParams{positionParams: params(uri, at(t, shopMain, "sum = 0", 0, 0))}
	decodeInto(t, c.request("textDocument/references", p), &locs)
	if len(locs) != 2 {
		t.Errorf("references to sum without the declaration: %+v", locs)
	}
}

func TestRename(t *testing.T) {
	_, main, models := shopProject(t)
	c := start(t)
	uri := c.open(main)

	var prep struct {
		Range       Range  `json:"range"`
		Placeholder string `json:"placeholder"`
	}
	decodeInto(t, c.request("textDocument/prepareRename", params(uri, at(t, shopMain, "item.price", 0, 7))), &prep)
	if prep.Placeholder != "price" {
		t.Errorf("prepareRename: %+v", prep)
	}

	var edit WorkspaceEdit
	decodeInto(t, c.request("textDocument/rename", renameParams{positionParams: params(uri, at(t, shopMain, "item.price", 0, 7)), NewName: "cost"}), &edit)
	mainEdits, modelEdits := edit.Changes[uri], edit.Changes[pathToURI(models)]
	// In main: item.price and the two named arguments; in models: the
	// field and its use in label.
	if len(mainEdits) != 3 || len(modelEdits) != 2 {
		t.Fatalf("rename edits: %+v", edit)
	}
	if got := applyEdits(shopModels, modelEdits); !strings.Contains(got, "pub cost: int") || !strings.Contains(got, "{cost}") {
		t.Errorf("models after rename:\n%s", got)
	}

	if _, err := c.call("textDocument/rename", renameParams{positionParams: params(uri, at(t, shopMain, "item.price", 0, 7)), NewName: "for"}); err == nil {
		t.Errorf("renaming to a keyword should fail")
	}
	if _, err := c.call("textDocument/rename", renameParams{positionParams: params(uri, at(t, shopMain, "math.max", 0, 6)), NewName: "biggest"}); err == nil {
		t.Errorf("renaming a standard library name should fail")
	}
}

// Returns [src] with [edits] made.
func applyEdits(src string, edits []TextEdit) string {
	sort.Slice(edits, func(i, j int) bool {
		return positionToOffset(src, edits[i].Range.Start) > positionToOffset(src, edits[j].Range.Start)
	})
	for _, e := range edits {
		start, end := positionToOffset(src, e.Range.Start), positionToOffset(src, e.Range.End)
		src = src[:start] + e.NewText + src[end:]
	}
	return src
}

// Returns the labels of a completion result.
func labels(t *testing.T, raw json.RawMessage) map[string]CompletionItem {
	t.Helper()
	var list completionList
	decodeInto(t, raw, &list)
	out := map[string]CompletionItem{}
	for _, it := range list.Items {
		out[it.Label] = it
	}
	return out
}

func TestCompletion(t *testing.T) {
	_, main, _ := shopProject(t)
	c := start(t)
	uri := c.open(main)

	// Members of a value, with the statement still being typed.
	src := strings.Replace(shopMain, "    println(first.label())\n", "    println(first.)\n", 1)
	c.change(uri, 2, src)
	items := labels(t, c.request("textDocument/completion", params(uri, at(t, src, "first.)", 0, 6))))
	for _, w := range []string{"name", "price", "label"} {
		if _, ok := items[w]; !ok {
			t.Errorf("member completion lacks %s: %v", w, items)
		}
	}
	if _, ok := items["total"]; ok {
		t.Errorf("member completion offers top-level names")
	}

	// A statement cut short at the dot.
	src = strings.Replace(shopMain, "    println(first.label())\n", "    let n = first.pr\n", 1)
	c.change(uri, 3, src)
	items = labels(t, c.request("textDocument/completion", params(uri, at(t, src, "first.pr", 0, 8))))
	if it, ok := items["price"]; !ok || it.Detail != "int" {
		t.Errorf("completion after first.pr: %v", items)
	}

	// Members of built-in types.
	src = strings.Replace(shopMain, "    println(first.label())\n", "    items.\n", 1)
	c.change(uri, 4, src)
	items = labels(t, c.request("textDocument/completion", params(uri, at(t, src, "items.\n", 0, 6))))
	for _, w := range []string{"push", "len", "map"} {
		if _, ok := items[w]; !ok {
			t.Errorf("list completion lacks %s", w)
		}
	}

	// A module's public names.
	src = strings.Replace(shopMain, "    println(first.label())\n", "    let p = models.\n", 1)
	c.change(uri, 5, src)
	items = labels(t, c.request("textDocument/completion", params(uri, at(t, src, "models.\n", 0, 7))))
	if _, ok := items["Item"]; !ok {
		t.Errorf("module completion: %v", items)
	}
	src = strings.Replace(shopMain, "    println(first.label())\n", "    let p = math.\n", 1)
	c.change(uri, 6, src)
	items = labels(t, c.request("textDocument/completion", params(uri, at(t, src, "math.\n", 0, 5))))
	if _, ok := items["sqrt"]; !ok {
		t.Errorf("std module completion: %v", items)
	}

	// Names in scope: locals declared above, top-level names, imports,
	// keywords; not locals declared below or in other functions.
	c.change(uri, 7, shopMain)
	items = labels(t, c.request("textDocument/completion", params(uri, at(t, shopMain, "    println(total", 0, 4))))
	for _, w := range []string{"items", "first", "total", "main", "math", "models", "println", "let", "while", "int", "Identity"} {
		if _, ok := items[w]; !ok {
			t.Errorf("scope completion lacks %s", w)
		}
	}
	for _, w := range []string{"sum", "item"} {
		if _, ok := items[w]; ok {
			t.Errorf("scope completion offers %s from another function", w)
		}
	}
	items = labels(t, c.request("textDocument/completion", params(uri, at(t, shopMain, "    for item", 0, 4))))
	if _, ok := items["sum"]; !ok {
		t.Errorf("scope completion lacks sum")
	}
	if _, ok := items["item"]; ok {
		t.Errorf("scope completion offers the loop variable before the loop")
	}

	// Modules for an import.
	src = "import \"vex:\n" + shopMain
	c.change(uri, 8, src)
	items = labels(t, c.request("textDocument/completion", params(uri, Position{Line: 0, Character: 12})))
	if _, ok := items["vex:math"]; !ok {
		t.Errorf("import completion: %v", items)
	}
	if _, ok := items["models"]; !ok {
		t.Errorf("import completion lacks the project folder")
	}
}

func TestCompletionStatics(t *testing.T) {
	src := `enum Shape {
    circle(radius: float)
    square(side: float)

    static fn unit() -> Shape => .square(side: 1)
}

struct Counter {
    count: int = 0
    static const start = 10

    fn bump() {
        count += 1
    }
}

fn main() {
    let s = Shape.circle(radius: 2)
    let c = Counter()
    c.bump()
    println(s, c.count, Counter.start)
}
`
	dir := writeFiles(t, map[string]string{"main.vx": src})
	c := start(t)
	uri := c.open(filepath.Join(dir, "main.vx"))
	items := labels(t, c.request("textDocument/completion", params(uri, at(t, src, "Shape.circle(", 0, 6))))
	for _, w := range []string{"circle", "square", "unit"} {
		if _, ok := items[w]; !ok {
			t.Errorf("enum completion lacks %s: %v", w, items)
		}
	}
	items = labels(t, c.request("textDocument/completion", params(uri, at(t, src, "Counter.start", 0, 8))))
	if _, ok := items["start"]; !ok {
		t.Errorf("static completion: %v", items)
	}
	// Inside a method, the struct's own members.
	items = labels(t, c.request("textDocument/completion", params(uri, at(t, src, "count += 1", 0, 0))))
	for _, w := range []string{"count", "bump", "self"} {
		if _, ok := items[w]; !ok {
			t.Errorf("method scope lacks %s", w)
		}
	}
}

func TestBuiltinFunctionNames(t *testing.T) {
	src := `struct TextField {
    input: string

    fn print(s: string) {
        println(s)
    }

    fn show() {
        print(input)
    }
}

fn main() {
    let str = "typed"
    let f = TextField(input: str)
    f.show()
}
`
	dir := writeFiles(t, map[string]string{"main.vx": src})
	c := start(t)
	uri := c.open(filepath.Join(dir, "main.vx"))
	if diags := c.diagnostics(uri); len(diags) > 0 {
		t.Fatalf("diagnostics: %v", diags)
	}
	items := labels(t, c.request("textDocument/completion", params(uri, at(t, src, "f.show", 0, 2))))
	if it, ok := items["input"]; !ok || it.Detail != "string" {
		t.Errorf("member completion of input: %v", items)
	}
	if _, ok := items["print"]; !ok {
		t.Errorf("member completion lacks print: %v", items)
	}
	items = labels(t, c.request("textDocument/completion", params(uri, at(t, src, "    f.show()", 0, 4))))
	if it := items["str"]; it.Detail == "built-in function" {
		t.Errorf("local str completes as the built-in: %v", it)
	}
	tests := []struct {
		pos  Position
		want string
	}{
		{at(t, src, "print(input)", 0, 1), "fn TextField.print(s: string)"},
		{at(t, src, "input)\n    }", 0, 1), "input: string"},
		{at(t, src, "str)", 0, 1), "let str: string"},
	}
	for _, tt := range tests {
		var h hover
		decodeInto(t, c.request("textDocument/hover", params(uri, tt.pos)), &h)
		if !strings.Contains(h.Contents.Value, tt.want) {
			t.Errorf("hover at %+v: want %q in %q", tt.pos, tt.want, h.Contents.Value)
		}
	}
}

func TestFreezeCompletion(t *testing.T) {
	for _, tt := range []struct {
		decl    string
		builtin bool
	}{{"", true}, {"fn freeze(x: int) -> int => x\n", false}} {
		src := tt.decl + "fn main() {\n    let n = freeze(1)\n    println(n)\n}\n"
		dir := writeFiles(t, map[string]string{"main.vx": src})
		c := start(t)
		uri := c.open(filepath.Join(dir, "main.vx"))
		if diags := c.diagnostics(uri); len(diags) > 0 {
			t.Fatalf("diagnostics: %v", diags)
		}
		items := labels(t, c.request("textDocument/completion", params(uri, at(t, src, "println", 0, 2))))
		if it, ok := items["freeze"]; !ok || (it.Detail == "built-in function") != tt.builtin {
			t.Errorf("completion of freeze after %q: %v", tt.decl, it)
		}
		var h hover
		decodeInto(t, c.request("textDocument/hover", params(uri, at(t, src, "n)", 0, 0))), &h)
		if !strings.Contains(h.Contents.Value, "let n: int") {
			t.Errorf("hover of the result after %q: %q", tt.decl, h.Contents.Value)
		}
	}
}

func TestSignatureHelp(t *testing.T) {
	src := `/// Greets [name] [times] times.
fn greet(name: string, times: int = 1) -> string {
    return name
}

struct Point {
    x: int
    y: int = 0
}

fn main() {
    println(greet("Ann", 2))
    let p = Point(x: 1, y: 2)
    println(p.x)
}
`
	dir := writeFiles(t, map[string]string{"main.vx": src})
	c := start(t)
	uri := c.open(filepath.Join(dir, "main.vx"))

	var sh signatureHelp
	decodeInto(t, c.request("textDocument/signatureHelp", params(uri, at(t, src, `"Ann", 2`, 0, 7))), &sh)
	if len(sh.Signatures) != 1 || sh.Signatures[0].Label != "greet(name: string, times: int = 1) -> string" || sh.ActiveParameter != 1 {
		t.Errorf("signature help: %+v", sh)
	}
	if doc := sh.Signatures[0].Documentation; doc == nil || !strings.Contains(doc.Value, "Greets") {
		t.Errorf("signature doc: %+v", doc)
	}
	label := sh.Signatures[0].Label
	if p := sh.Signatures[0].Parameters[1].Label; label[p[0]:p[1]] != "times: int = 1" {
		t.Errorf("parameter label %v", p)
	}

	decodeInto(t, c.request("textDocument/signatureHelp", params(uri, at(t, src, "y: 2", 0, 0))), &sh)
	if len(sh.Signatures) != 1 || sh.Signatures[0].Label != "Point(x: int, y: int = 0)" || sh.ActiveParameter != 1 {
		t.Errorf("constructor signature help: %+v", sh)
	}

	// A call still being typed.
	typing := strings.Replace(src, `    println(greet("Ann", 2))`, `    let g = greet("Bo", `, 1)
	c.change(uri, 2, typing)
	decodeInto(t, c.request("textDocument/signatureHelp", params(uri, at(t, typing, `"Bo", `, 0, 6))), &sh)
	if len(sh.Signatures) != 1 || sh.ActiveParameter != 1 || !strings.HasPrefix(sh.Signatures[0].Label, "greet(") {
		t.Errorf("signature help while typing: %+v", sh)
	}
	if r := c.request("textDocument/signatureHelp", params(uri, Position{Line: 0, Character: 3})); string(r) != "null" {
		t.Errorf("signature help outside a call: %s", r)
	}
}

func TestPubInitFields(t *testing.T) {
	lib := `pub struct Cell<T> {
    reads: int = 0
    /// The value now.
    pub(init) held: T
    pub label: string = ""
    internal note: string = ""
    pub get value -> T => held
}

pub struct Size {
    uses: int = 0
    pub(init) w: int
    pub(init) h: int
}
`
	src := `import "lib"

fn main() {
    let c = lib.Cell(held: 1, label: "a")
    println(c.value)
}
`
	dir := writeFiles(t, map[string]string{"package.toml": "[package]\nname = \"app\"\n", "main.vx": src, "lib/lib.vx": lib})
	c := start(t)
	uri := c.open(filepath.Join(dir, "main.vx"))
	if diags := c.diagnostics(uri); len(diags) > 0 {
		t.Fatalf("diagnostics: %v", diags)
	}

	// Private fields that aren't pub(init) are no parameters here.
	want := `Cell<int>(held: int, label: string = "", note: string = "")`
	var sh signatureHelp
	decodeInto(t, c.request("textDocument/signatureHelp", params(uri, at(t, src, "1, label", 0, 0))), &sh)
	if len(sh.Signatures) != 1 || sh.Signatures[0].Label != want || sh.ActiveParameter != 0 {
		t.Errorf("signature help: %+v", sh)
	}
	typing := strings.Replace(src, `lib.Cell(held: 1, label: "a")`, `lib.Size(1, `, 1)
	c.change(uri, 2, typing)
	decodeInto(t, c.request("textDocument/signatureHelp", params(uri, at(t, typing, "1, ", 0, 3))), &sh)
	if len(sh.Signatures) != 1 || sh.Signatures[0].Label != "Size(w: int, h: int)" || sh.ActiveParameter != 1 {
		t.Errorf("signature help while typing: %+v", sh)
	}
	c.change(uri, 3, src)

	var h hover
	decodeInto(t, c.request("textDocument/hover", params(uri, at(t, src, "held", 0, 1))), &h)
	if !strings.Contains(h.Contents.Value, "held: ") || !strings.Contains(h.Contents.Value, "The value now.") {
		t.Errorf("hover of the argument: %q", h.Contents.Value)
	}
}

func TestQuickFixes(t *testing.T) {
	src := `import "vex:math"

fn main() {
    let count = 3
    let total: float = count
    println(cuont, total)
    let spare = 1
}
`
	dir := writeFiles(t, map[string]string{"main.vx": src})
	c := start(t)
	uri := c.open(filepath.Join(dir, "main.vx"))
	diags := c.diagnostics(uri)
	if len(diags) == 0 {
		t.Fatal("no diagnostics")
	}
	whole := codeActionParams{TextDocument: textDocumentIdentifier{URI: uri}, Range: Range{End: Position{Line: 9}}}
	var actions []codeAction
	decodeInto(t, c.request("textDocument/codeAction", whole), &actions)
	byTitle := map[string]codeAction{}
	for _, a := range actions {
		byTitle[a.Title] = a
	}
	want := map[string]string{
		"Change to 'count'":  "println(count, total)",
		"Wrap in float(...)": "let total: float = float(count)",
	}
	for title, text := range want {
		a, ok := byTitle[title]
		if !ok {
			t.Errorf("no action %q in %+v", title, actions)
			continue
		}
		if a.Kind != "quickfix" || len(a.Diagnostics) != 1 {
			t.Errorf("action %+v", a)
		}
		if got := applyEdits(src, a.Edit.Changes[uri]); !strings.Contains(got, text) {
			t.Errorf("after %q:\n%s", title, got)
		}
	}

	// The warnings have fixes too.
	fixed := strings.Replace(strings.Replace(src, "cuont", "count", 1), "= count\n", "= float(count)\n", 1)
	c.change(uri, 2, fixed)
	decodeInto(t, c.request("textDocument/codeAction", whole), &actions)
	byTitle = map[string]codeAction{}
	for _, a := range actions {
		byTitle[a.Title] = a
	}
	if a, ok := byTitle["Remove the import"]; !ok || strings.Contains(applyEdits(fixed, a.Edit.Changes[uri]), "import") {
		t.Errorf("remove import: %+v", actions)
	}
	if a, ok := byTitle["Rename to _spare"]; !ok || !strings.Contains(applyEdits(fixed, a.Edit.Changes[uri]), "let _spare = 1") {
		t.Errorf("rename unused: %+v", actions)
	}
}

func TestAddWildcardArm(t *testing.T) {
	src := `import "vex:os"

fn main() {
    let name = match os.target {
        macos => "mac"
        linux => "linux"
    }
    println(name)
}
`
	dir := writeFiles(t, map[string]string{"main.vx": src})
	c := start(t)
	uri := c.open(filepath.Join(dir, "main.vx"))
	if len(c.diagnostics(uri)) == 0 {
		t.Fatal("no diagnostics")
	}
	var actions []codeAction
	decodeInto(t, c.request("textDocument/codeAction", codeActionParams{TextDocument: textDocumentIdentifier{URI: uri}, Range: Range{End: Position{Line: 9}}}), &actions)
	for _, a := range actions {
		if a.Title == "Add a _ arm" {
			want := "        linux => \"linux\"\n        _ => panic(\"unhandled case\")\n    }\n"
			if got := applyEdits(src, a.Edit.Changes[uri]); !strings.Contains(got, want) {
				t.Errorf("after the fix:\n%s", got)
			}
			return
		}
	}
	t.Errorf("no action to add a _ arm in %+v", actions)
}

func TestSingleFileAndBrokenCode(t *testing.T) {
	// Requests on broken code answer without crashing.
	src := "struct A {\n    x: int\n\nfn main( {\n    let a = A(x: \n    a.\n}\n"
	dir := writeFiles(t, map[string]string{"main.vx": src})
	c := start(t)
	uri := c.open(filepath.Join(dir, "main.vx"))
	c.diagnostics(uri)
	lines := strings.Split(src, "\n")
	for line := range lines {
		for ch := 0; ch <= len(lines[line]); ch++ {
			pos := params(uri, Position{Line: line, Character: ch})
			for _, m := range []string{"textDocument/hover", "textDocument/definition", "textDocument/completion", "textDocument/signatureHelp"} {
				if _, err := c.call(m, pos); err != nil {
					t.Fatalf("%s at %d:%d: %v", m, line, ch, err)
				}
			}
			c.call("textDocument/references", referenceParams{positionParams: pos})
		}
	}

	// A document that isn't on disk.
	untitled := "untitled:Untitled-1"
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": untitled, "languageId": "vex", "version": 1, "text": "fn main() {\n    let x: int = true\n}\n"}})
	if d := c.diagnostics(untitled); len(d) == 0 {
		t.Errorf("untitled document: no diagnostics")
	}
	c.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": untitled}})
	if d := c.diagnostics(untitled); len(d) != 0 {
		t.Errorf("closed document keeps diagnostics: %+v", d)
	}
}

// Edits the examples as if typing them, cut short at many places, and
// asks for completions and hovers at the cut: the server must answer
// every request.
func TestTypingNeverFails(t *testing.T) {
	paths, _ := filepath.Glob("../../examples/*.vx")
	if len(paths) == 0 {
		t.Skip("no examples")
	}
	dir := writeFiles(t, map[string]string{"main.vx": ""})
	c := start(t)
	uri := c.open(filepath.Join(dir, "main.vx"), "")
	version := 1
	for _, p := range paths {
		src, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for cut := 0; cut < len(src); cut += 211 {
			text := string(src[:cut])
			version++
			c.change(uri, version, text)
			pos := params(uri, offsetToPosition(text, len(text)))
			for _, m := range []string{"textDocument/completion", "textDocument/hover", "textDocument/signatureHelp", "textDocument/definition"} {
				if _, err := c.call(m, pos); err != nil {
					t.Fatalf("%s cut at %d: %s: %v", filepath.Base(p), cut, m, err)
				}
			}
		}
	}
}

func TestFormatting(t *testing.T) {
	messy := "fn main( ) {\n  let x=1\n\n\n      println( x )\n}\n"
	dir := writeFiles(t, map[string]string{"main.vx": messy})
	c := start(t)
	uri := c.open(filepath.Join(dir, "main.vx"))
	req := formattingParams{TextDocument: textDocumentIdentifier{URI: uri}}

	var edits []TextEdit
	decodeInto(t, c.request("textDocument/formatting", req), &edits)
	if len(edits) != 1 {
		t.Fatalf("edits: %+v", edits)
	}
	formatted := applyEdits(messy, edits)
	if want := "fn main() {\n    let x = 1\n\n    println(x)\n}\n"; formatted != want {
		t.Errorf("formatted:\n%s\nwant:\n%s", formatted, want)
	}

	// Already formatted: no edits.
	c.change(uri, 2, formatted)
	decodeInto(t, c.request("textDocument/formatting", req), &edits)
	if len(edits) != 0 {
		t.Errorf("edits for formatted text: %+v", edits)
	}

	// A syntax error: no edits, and no error.
	c.change(uri, 3, "fn main( {\n  let x=1\n}\n")
	decodeInto(t, c.request("textDocument/formatting", req), &edits)
	if len(edits) != 0 {
		t.Errorf("edits for broken text: %+v", edits)
	}
}

const outlineSrc = `const limit = 3
var visits = 0
typedef Names = [string]

pub struct User: Equatable {
    let id: int
    name: string
    static const root = 0

    init {
        visits += 1
    }

    fn greet() -> string => "hi {name}"
    get label -> string => name
    operator ==(other: User) -> bool => id == other.id
}

enum Shape {
    circle(radius: float)
    empty

    fn area() -> float => 0.0
}

interface Sized {
    fn size() -> int
}

extension User {
    fn shout() -> string => name
}

fn pair() -> (int, string) => (1, "a")

fn main() {
    let u = User(id: 1, name: "ann")
    let n = 5
    let text = u.greet()
    let p = pair()
    for x in [1, 2] {
        println(x + n)
    }
    println(text, p, limit, Shape.empty)
}

test "works" {
    expect(limit == 3)
}
`

// Returns the outline as indented lines of `kind name`.
func showSymbols(syms []documentSymbol, indent string) []string {
	var out []string
	for _, s := range syms {
		out = append(out, fmt.Sprintf("%s%d %s", indent, s.Kind, s.Name))
		out = append(out, showSymbols(s.Children, indent+"  ")...)
	}
	return out
}

func TestDocumentSymbols(t *testing.T) {
	dir := writeFiles(t, map[string]string{"main.vx": outlineSrc})
	c := start(t)
	uri := c.open(filepath.Join(dir, "main.vx"))
	var syms []documentSymbol
	decodeInto(t, c.request("textDocument/documentSymbol", documentParams{TextDocument: textDocumentIdentifier{URI: uri}}), &syms)
	want := []string{
		"14 limit", "13 visits", "26 Names",
		"23 User", "  8 id", "  8 name", "  14 root", "  9 init", "  6 greet", "  7 label", "  25 operator ==",
		"10 Shape", "  22 circle", "  22 empty", "  6 area",
		"11 Sized", "  6 size",
		"3 User", "  6 shout",
		"12 pair", "12 main", "24 works",
	}
	if got := showSymbols(syms, ""); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("outline:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(syms) > 3 {
		user := syms[3]
		if user.Range.Start.Line != 4 || user.Range.End.Line != 16 || user.SelectionRange.Start.Character != 11 {
			t.Errorf("User ranges: %+v, %+v", user.Range, user.SelectionRange)
		}
	}
	// A file that doesn't parse still answers.
	c.change(uri, 2, "fn main() {\n    let x = \n")
	if r := c.request("textDocument/documentSymbol", documentParams{TextDocument: textDocumentIdentifier{URI: uri}}); !strings.HasPrefix(string(r), "[") {
		t.Errorf("broken file: %s", r)
	}
}

func TestSemanticTokens(t *testing.T) {
	dir := writeFiles(t, map[string]string{"main.vx": outlineSrc})
	c := start(t)
	uri := c.open(filepath.Join(dir, "main.vx"))
	var res struct {
		Data []int `json:"data"`
	}
	decodeInto(t, c.request("textDocument/semanticTokens/full", documentParams{TextDocument: textDocumentIdentifier{URI: uri}}), &res)
	if len(res.Data) == 0 || len(res.Data)%5 != 0 {
		t.Fatalf("token data has %d numbers", len(res.Data))
	}
	lines := strings.Split(outlineSrc, "\n")
	got := map[string]bool{}
	line, col := 0, 0
	for i := 0; i < len(res.Data); i += 5 {
		if res.Data[i] > 0 {
			line += res.Data[i]
			col = 0
		}
		col += res.Data[i+1]
		if line >= len(lines) || col+res.Data[i+2] > len(lines[line]) {
			t.Fatalf("token %d is outside the text: line %d, column %d", i/5, line, col)
		}
		text := lines[line][col : col+res.Data[i+2]]
		kind := tokenTypes[res.Data[i+3]]
		var mods []string
		for m, name := range tokenModifiers {
			if res.Data[i+4]&(1<<m) != 0 {
				mods = append(mods, name)
			}
		}
		got[fmt.Sprintf("%d %s %s %s", line+1, text, kind, strings.Join(mods, ","))] = true
	}
	for _, w := range []string{
		"1 limit variable declaration,readonly",
		"2 visits variable declaration",
		"5 User struct declaration",
		"6 id property declaration,readonly",
		"7 name property declaration",
		"14 greet method declaration",
		"15 label property declaration",
		"19 Shape enum declaration",
		"20 circle enumMember declaration,readonly",
		"26 Sized interface declaration",
		"36 main function declaration",
		"37 u variable declaration,readonly",
		"37 User struct ",
		"39 greet method ",
		"42 x variable readonly",
		"44 limit variable readonly",
		"44 empty enumMember readonly",
	} {
		if !got[w] {
			t.Errorf("missing token %q", w)
		}
	}
	if t.Failed() {
		var all []string
		for k := range got {
			all = append(all, k)
		}
		sort.Strings(all)
		t.Logf("tokens:\n%s", strings.Join(all, "\n"))
	}
}

func TestInlayHints(t *testing.T) {
	dir := writeFiles(t, map[string]string{"main.vx": outlineSrc})
	c := start(t)
	uri := c.open(filepath.Join(dir, "main.vx"))
	var hints []inlayHint
	p := inlayHintParams{TextDocument: textDocumentIdentifier{URI: uri}, Range: Range{End: Position{Line: 100}}}
	decodeInto(t, c.request("textDocument/inlayHint", p), &hints)
	var got []string
	for _, h := range hints {
		got = append(got, fmt.Sprintf("%d:%d%s", h.Position.Line+1, h.Position.Character, h.Label))
	}
	// A number and a constructor say their type; the others get a hint.
	want := "39:12: string\n40:9: (int, string)\n41:9: int"
	if strings.Join(got, "\n") != want {
		t.Errorf("hints:\n%s\nwant:\n%s", strings.Join(got, "\n"), want)
	}
	p.Range = Range{Start: Position{Line: 39}, End: Position{Line: 40}}
	decodeInto(t, c.request("textDocument/inlayHint", p), &hints)
	if len(hints) != 1 || hints[0].Label != ": (int, string)" {
		t.Errorf("hints of one line: %+v", hints)
	}
}

func TestDocumentHighlight(t *testing.T) {
	dir := writeFiles(t, map[string]string{"main.vx": outlineSrc})
	c := start(t)
	uri := c.open(filepath.Join(dir, "main.vx"))
	var hs []documentHighlight
	decodeInto(t, c.request("textDocument/documentHighlight", params(uri, at(t, outlineSrc, "let n = 5", 0, 4))), &hs)
	if len(hs) != 2 || hs[0].Kind != 3 || hs[0].Range.Start.Line != 37 || hs[1].Kind != 2 || hs[1].Range.Start.Line != 41 {
		t.Errorf("highlights of n: %+v", hs)
	}
}

func TestWorkspaceSymbols(t *testing.T) {
	_, main, _ := shopProject(t)
	c := start(t)
	c.open(main)
	var syms []symbolInformation
	decodeInto(t, c.request("workspace/symbol", workspaceSymbolParams{Query: "lbl"}), &syms)
	if len(syms) != 1 || syms[0].Name != "label" || syms[0].Kind != skMethod || !strings.HasSuffix(syms[0].Location.URI, "models/models.vx") {
		t.Errorf("symbols matching lbl: %+v", syms)
	}
	decodeInto(t, c.request("workspace/symbol", workspaceSymbolParams{Query: ""}), &syms)
	var names []string
	for _, s := range syms {
		names = append(names, s.Name)
	}
	sort.Strings(names)
	if got := strings.Join(names, " "); got != "Item label main name price total" {
		t.Errorf("every symbol: %s", got)
	}
}

// Debug-only fields show their attribute in hovers and completions.
func TestDebugOnlyField(t *testing.T) {
	src := `import "vex:os"

struct Cell: Identity {
    held: int
    /// Where the cell was created.
    @debugOnly origin: SourceLocation = #callerLocation
}

fn main() {
    let c = Cell(held: 1)
    if os.isDebug {
        println(c.origin)
    }
}
`
	dir := writeFiles(t, map[string]string{"main.vx": src})
	c := start(t)
	uri := c.open(filepath.Join(dir, "main.vx"))
	var h hover
	decodeInto(t, c.request("textDocument/hover", params(uri, at(t, src, "c.origin", 0, 3))), &h)
	for _, w := range []string{"@debugOnly var Cell.origin: SourceLocation", "Where the cell was created."} {
		if !strings.Contains(h.Contents.Value, w) {
			t.Errorf("hover: want %q in %q", w, h.Contents.Value)
		}
	}
	items := labels(t, c.request("textDocument/completion", params(uri, at(t, src, "c.origin", 0, 2))))
	if it, ok := items["origin"]; !ok || it.Detail != "@debugOnly SourceLocation" {
		t.Errorf("completion: %v", items)
	}
}
