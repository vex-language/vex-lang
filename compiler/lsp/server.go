// Package lsp is the Vex language server: it speaks the Language Server
// Protocol over a stream, so editors can show errors as you type, types
// and docs on hover, and jump between names.
package lsp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"

	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/panics"
)

// Choices for a [Server].
type Options struct {
	// The folder the standard library's sources are written to, so an
	// editor can open the declaration of a name like `math.sqrt`. Empty
	// means a folder in the user's cache.
	StdDir string

	// The version shown to the editor.
	Version string
}

// A language server for one editor connection.
type server struct {
	in   *reader
	out  *writer
	opts Options

	docs  map[string]*document
	progs map[string]*program

	initialized bool
	shutdown    bool
}

// An open document.
type document struct {
	uri     string
	path    string
	text    string
	version int
	prog    *program
}

// A program the server checks: a project folder, or a single file.
type program struct {
	target string
	dirty  bool
	a      *analysis

	// The documents that got diagnostics last time, by URI.
	published map[string]bool
}

// Serves the protocol on [in] and [out] until the editor sends `exit` or
// closes [in]. It returns nil after a `shutdown` request and an error
// otherwise, as the protocol's exit code wants.
func Serve(in io.Reader, out io.Writer, opts Options) error {
	s := &server{
		in:    &reader{r: bufio.NewReader(in)},
		out:   &writer{w: out},
		opts:  opts,
		docs:  map[string]*document{},
		progs: map[string]*program{},
	}
	return s.run()
}

func (s *server) run() error {
	msgs := make(chan *message, 64)
	errc := make(chan error, 1)
	panics.Go(func(w *panics.Worker) {
		msg := w.Report(s.opts.Version)
		for _, method := range []string{"window/showMessage", "window/logMessage"} {
			s.out.notify(method, map[string]any{"type": 1, "message": msg})
		}
		errc <- errors.New(msg)
		close(msgs)
	}, func() {
		for {
			panics.Plant("lsp-reader")
			m, err := s.in.read()
			if err != nil {
				if _, ok := err.(*rpcError); ok {
					msgs <- m
					continue
				}
				errc <- err
				close(msgs)
				return
			}
			msgs <- m
		}
	})
	for m := range msgs {
		if m.Method == "exit" {
			if s.shutdown {
				return nil
			}
			return fmt.Errorf("exit without shutdown")
		}
		s.handle(m)
		if len(msgs) == 0 {
			s.refreshSafely()
		}
		if err := s.out.failed(); err != nil {
			return fmt.Errorf("writing to the editor: %w", err)
		}
	}
	if err := <-errc; err != io.EOF {
		return err
	}
	if s.shutdown {
		return nil
	}
	return fmt.Errorf("the editor closed the connection without shutdown")
}

// Checks the open documents again, as [server.refreshAll] does; a panic
// while checking them is logged to the editor instead of stopping the
// server.
func (s *server) refreshSafely() {
	defer func() {
		if r := recover(); r != nil {
			s.out.notify("window/logMessage", map[string]any{"type": 1, "message": fmt.Sprintf("internal error: %v\n%s", r, debug.Stack())})
		}
	}()
	s.refreshAll()
}

// Handles one message, answering it when it is a request. A panic while
// handling it fails the request instead of stopping the server.
func (s *server) handle(m *message) {
	defer func() {
		if r := recover(); r != nil {
			msg := fmt.Sprintf("internal error: %v\n%s", r, debug.Stack())
			if m.ID != nil {
				s.out.respond(m.ID, nil, &rpcError{Code: codeInternalError, Message: msg})
			} else {
				s.out.notify("window/logMessage", map[string]any{"type": 1, "message": msg})
			}
		}
	}()
	if m.Method == "" {
		if m.ID != nil {
			s.out.respond(m.ID, nil, &rpcError{Code: codeInvalidRequest, Message: "invalid request"})
		}
		return
	}
	result, err := s.dispatch(m)
	if m.ID != nil {
		s.out.respond(m.ID, result, err)
	}
}

// Runs the method of [m] and returns its result or error.
func (s *server) dispatch(m *message) (any, *rpcError) {
	if !s.initialized && m.Method != "initialize" {
		if m.ID == nil {
			return nil, nil
		}
		return nil, &rpcError{Code: codeNotInitialized, Message: "the server isn't initialized"}
	}
	if s.shutdown && m.Method != "exit" && m.ID != nil {
		return nil, &rpcError{Code: codeInvalidRequest, Message: "the server is shutting down"}
	}
	decode := func(v any) *rpcError {
		if err := json.Unmarshal(m.Params, v); err != nil {
			return &rpcError{Code: codeInvalidParams, Message: err.Error()}
		}
		return nil
	}
	switch m.Method {
	case "initialize":
		var p initializeParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		s.initialized = true
		return s.capabilities(), nil
	case "initialized", "$/cancelRequest", "$/setTrace", "workspace/didChangeConfiguration":
		return nil, nil
	case "shutdown":
		s.shutdown = true
		return nil, nil
	case "textDocument/didOpen":
		var p didOpenParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		s.open(p.TextDocument)
		return nil, nil
	case "textDocument/didChange":
		var p didChangeParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		s.change(p)
		return nil, nil
	case "textDocument/didSave", "workspace/didChangeWatchedFiles":
		for _, p := range s.progs {
			p.dirty = true
		}
		return nil, nil
	case "textDocument/didClose":
		var p didCloseParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		s.close(p.TextDocument.URI)
		return nil, nil
	case "textDocument/hover":
		var p positionParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return s.hover(p), nil
	case "textDocument/definition":
		var p positionParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return s.definition(p), nil
	case "textDocument/references":
		var p referenceParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return s.references(p), nil
	case "textDocument/prepareRename":
		var p positionParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return s.prepareRename(p)
	case "textDocument/rename":
		var p renameParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return s.rename(p)
	case "textDocument/completion":
		var p positionParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return s.completion(p), nil
	case "textDocument/signatureHelp":
		var p positionParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return s.signatureHelp(p), nil
	case "textDocument/formatting":
		var p formattingParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return s.formatting(p), nil
	case "textDocument/codeAction":
		var p codeActionParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return s.codeActions(p), nil
	case "textDocument/documentSymbol":
		var p documentParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return s.documentSymbols(p), nil
	case "textDocument/documentHighlight":
		var p positionParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return s.documentHighlights(p), nil
	case "textDocument/semanticTokens/full":
		var p documentParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return s.semanticTokens(p), nil
	case "textDocument/inlayHint":
		var p inlayHintParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return s.inlayHints(p), nil
	case "workspace/symbol":
		var p workspaceSymbolParams
		if err := decode(&p); err != nil {
			return nil, err
		}
		return s.workspaceSymbols(p), nil
	}
	if m.ID == nil {
		return nil, nil
	}
	return nil, &rpcError{Code: codeMethodNotFound, Message: "method not supported: " + m.Method}
}

// Returns what the server can do, for the reply to `initialize`.
func (s *server) capabilities() any {
	return map[string]any{
		"capabilities": map[string]any{
			"textDocumentSync": map[string]any{
				"openClose": true,
				"change":    1,
				"save":      map[string]any{"includeText": false},
			},
			"hoverProvider":      true,
			"definitionProvider": true,
			"referencesProvider": true,
			"renameProvider":     map[string]any{"prepareProvider": true},
			"completionProvider": map[string]any{
				"triggerCharacters": []string{".", ":", "\""},
			},
			"signatureHelpProvider": map[string]any{
				"triggerCharacters":   []string{"(", ","},
				"retriggerCharacters": []string{","},
			},
			"documentFormattingProvider": true,
			"codeActionProvider": map[string]any{
				"codeActionKinds": []string{"quickfix"},
			},
			"documentSymbolProvider":    true,
			"documentHighlightProvider": true,
			"workspaceSymbolProvider":   true,
			"inlayHintProvider":         true,
			"semanticTokensProvider": map[string]any{
				"legend": map[string]any{"tokenTypes": tokenTypes, "tokenModifiers": tokenModifiers},
				"full":   true,
			},
		},
		"serverInfo": map[string]any{"name": "vex", "version": s.opts.Version},
	}
}

// --- Documents ---

func (s *server) open(item textDocumentItem) {
	d := &document{uri: item.URI, text: item.Text, version: item.Version}
	if p, ok := uriToPath(item.URI); ok {
		d.path = p
	} else {
		d.path = filepath.Join(os.TempDir(), "vex-lsp-untitled", safeFileName(item.URI))
	}
	s.docs[item.URI] = d
	if s.isStdFile(d.path) {
		return
	}
	s.assign(d)
}

// Returns a file name made from [uri], ending in `.vx`.
func safeFileName(uri string) string {
	name := regexp.MustCompile(`[^A-Za-z0-9_.-]`).ReplaceAllString(uri, "_")
	if !strings.HasSuffix(name, ".vx") {
		name += ".vx"
	}
	return name
}

// Puts [d] in the program that holds it: its project, or a program of its
// own.
func (s *server) assign(d *document) {
	target := d.path
	if dir := projectDir(d.path); dir != "" {
		target = dir
	}
	p := s.progs[target]
	if p == nil {
		p = &program{target: target, published: map[string]bool{}}
		s.progs[target] = p
	}
	p.dirty = true
	d.prog = p
	for _, other := range s.progs {
		other.dirty = other.dirty || other.a != nil && other.a.file(d.path) != nil
	}
}

func (s *server) change(p didChangeParams) {
	d := s.docs[p.TextDocument.URI]
	if d == nil {
		return
	}
	for _, c := range p.ContentChanges {
		if c.Range == nil {
			d.text = c.Text
			continue
		}
		start := positionToOffset(d.text, c.Range.Start)
		end := positionToOffset(d.text, c.Range.End)
		if end < start {
			start, end = end, start
		}
		d.text = d.text[:start] + c.Text + d.text[end:]
	}
	d.version = p.TextDocument.Version
	s.markDirty(d)
}

// Marks every program that includes [d] as needing a new check.
func (s *server) markDirty(d *document) {
	if d.prog != nil {
		d.prog.dirty = true
	}
	for _, p := range s.progs {
		if p.a != nil && p.a.file(d.path) != nil {
			p.dirty = true
		}
	}
}

func (s *server) close(uri string) {
	d := s.docs[uri]
	if d == nil {
		return
	}
	delete(s.docs, uri)
	s.markDirty(d)
	p := d.prog
	if p == nil {
		return
	}
	for _, other := range s.docs {
		if other.prog == p {
			return
		}
	}
	// The last open document of the program is gone: forget it, and
	// clear the problems it showed.
	for u := range p.published {
		s.out.notify("textDocument/publishDiagnostics", publishDiagnosticsParams{URI: u, Diagnostics: []Diagnostic{}})
	}
	delete(s.progs, p.target)
}

// Returns the text of open documents by path, to check in place of the
// files on disk.
func (s *server) overlay() map[string]string {
	files := map[string]string{}
	for _, d := range s.docs {
		files[d.path] = d.text
	}
	return files
}

// Checks every program that changed and publishes its problems.
func (s *server) refreshAll() {
	targets := make([]string, 0, len(s.progs))
	for t, p := range s.progs {
		if p.dirty {
			targets = append(targets, t)
		}
	}
	sort.Strings(targets)
	for _, t := range targets {
		if p := s.progs[t]; p != nil && p.dirty {
			s.refresh(p)
		}
	}
}

// Checks [p] again and publishes its problems.
func (s *server) refresh(p *program) {
	p.dirty = false
	p.a = analyze(p.target, s.overlay())
	// A file in a project folder that the project doesn't load, such as
	// one in a folder nothing imports, is checked on its own.
	for _, d := range s.docs {
		if d.prog == p && p.target != d.path && p.a.prog != nil && p.a.file(d.path) == nil && strings.HasSuffix(d.path, ".vx") {
			single := s.progs[d.path]
			if single == nil {
				single = &program{target: d.path, published: map[string]bool{}, dirty: true}
				s.progs[d.path] = single
			}
			d.prog = single
			if single.dirty {
				s.refresh(single)
			}
		}
	}
	s.publish(p)
}

// Returns the analysis of the program holding [d], checking it first if
// it changed, and [d]'s file in it.
func (s *server) analysisOf(d *document) (*analysis, *fileInfo) {
	if d == nil || d.prog == nil {
		return nil, nil
	}
	if d.prog.dirty || d.prog.a == nil {
		s.refresh(d.prog)
	}
	a := d.prog.a
	return a, a.file(d.path)
}

// Returns the URI of the file called [name].
func (s *server) uriOf(name string) string {
	for _, d := range s.docs {
		if d.path == name {
			return d.uri
		}
	}
	if strings.HasPrefix(name, "vex:") {
		return pathToURI(s.stdPath(name))
	}
	return pathToURI(name)
}

// --- Diagnostics ---

// Publishes the problems of [p]'s program for each of its files.
func (s *server) publish(p *program) {
	a := p.a
	byURI := map[string][]Diagnostic{}
	var loose []string
	if a.failure != nil {
		loose = append(loose, a.failure.Error())
	}
	for _, d := range a.diags {
		f := d.File
		if f == nil || strings.HasPrefix(f.Name, "vex:") {
			if f == nil {
				loose = append(loose, d.Message)
			}
			continue
		}
		uri := s.uriOf(f.Name)
		byURI[uri] = append(byURI[uri], s.toDiagnostic(uri, f, d))
	}
	if len(loose) > 0 {
		// Problems that name no file show at the top of each open file.
		for _, d := range s.docs {
			if d.prog == p {
				for _, msg := range loose {
					byURI[d.uri] = append(byURI[d.uri], Diagnostic{Severity: severityError, Source: "vex", Message: msg})
				}
			}
		}
	}
	for d := range p.published {
		if _, ok := byURI[d]; !ok {
			byURI[d] = []Diagnostic{}
		}
	}
	uris := make([]string, 0, len(byURI))
	for u := range byURI {
		uris = append(uris, u)
	}
	sort.Strings(uris)
	p.published = map[string]bool{}
	for _, u := range uris {
		list := byURI[u]
		if len(list) > 0 {
			p.published[u] = true
		}
		params := publishDiagnosticsParams{URI: u, Diagnostics: list}
		for _, d := range s.docs {
			if d.uri == u {
				v := d.version
				params.Version = &v
			}
		}
		s.out.notify("textDocument/publishDiagnostics", params)
	}
}

// Returns compiler diagnostic [d] of file [f] in the protocol's form.
func (s *server) toDiagnostic(uri string, f *diag.File, d diag.Diagnostic) Diagnostic {
	r := diagRange(f, d)
	out := Diagnostic{Range: r, Severity: severityError, Source: "vex", Message: d.Message}
	if d.Warning {
		out.Severity = severityWarning
	}
	if d.Hint != "" {
		out.RelatedInformation = []relatedInfo{{Location: Location{URI: uri, Range: r}, Message: d.Hint}}
	}
	return out
}

// Returns the range [d] underlines in [f].
func diagRange(f *diag.File, d diag.Diagnostic) Range {
	if d.Pos.Line == 0 {
		return Range{}
	}
	start := min(d.Pos.Offset, len(f.Src))
	end := advanceRunes(f.Src, start, max(d.Len, 1))
	return rangeOf(f.Src, start, end)
}
