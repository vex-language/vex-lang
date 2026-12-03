package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/vex-language/vex-lang/compiler/ast"
	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/codegen"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/lexer"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/packages"
	"github.com/vex-language/vex-lang/compiler/parser"
	"github.com/vex-language/vex-lang/compiler/types"
)

const replHelp = `Type a declaration, a statement or an expression and press Enter. An
expression shows its value; a line with an open bracket or string goes on
to the next line.

Commands:
  :help             show this help
  :type <expr>      show the type of an expression without running it
  :reset            forget everything typed so far
  :quit             leave the REPL (also :q, or end of input)

Each line is compiled to a native program with the earlier ones and run.
The earlier lines run again, with their output hidden, so their side
effects, such as writing files or reading the clock, happen again too.
Functions, types and imports are only checked. Programs read no input, and
a line that fails is forgotten. A later definition of a function or type
replaces the earlier one, also for the earlier lines that run again; a
variable can't be declared twice, so assign to it or start over with
:reset.

Imports work as in the main file of the project around the current folder,
the nearest folder above it with a package.toml, or else of the current
folder: standard library modules, folders, and the project's packages.
`

// Where the REPL reads its input, replaced in tests.
var replStdin io.Reader = os.Stdin

// The name of the program the REPL compiles, which runtime errors show.
const replFile = "repl.vx"

// Printed before the output of the newest line, so the output of the lines
// replayed before it can be hidden.
const replMark = "\x01vex-repl\x01"

// What a piece of input is.
type entryKind int

const (
	entryImport entryKind = iota
	entryDecl
	entryStmt
)

// One input the session has kept: a declaration, an import or a
// statement.
type replEntry struct {
	kind entryKind

	// The text as typed: imports and declarations go at the top of the
	// program, statements into main.
	text string

	// For an input that mixes imports and declarations, the declarations,
	// starting at line [declLine] of [text].
	decls    string
	declLine int

	// Statements written into main for the entry; for a statement, its
	// text, rewritten to show the value of an expression.
	body string

	// The line of [body] where [text] starts, so problems in it point
	// into what was typed.
	bodyLine int

	// The names the entry declares, and the variables among them.
	names []string
	vars  []string
}

// A REPL session: what has been typed so far.
type session struct {
	entries []*replEntry

	// Counts the names made up for values, so each is new, and the
	// programs run.
	values int
	runs   int

	// The path the program is loaded from: a file in the folder of the
	// project around the current folder, or in the current folder, so
	// imports resolve as they do for that folder's main file.
	file string

	// The packages the project's `package:` imports name.
	packages map[string]*modules.Package

	// Matches the place of a runtime error in the program.
	location *regexp.Regexp

	// The folder programs are built in.
	tmp string

	stdout, stderr io.Writer
	color          bool
}

func runRepl(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintln(stderr, "Usage: vex repl")
		return exitUsage
	}
	if _, err := cc.Command(); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	tmp, err := os.MkdirTemp("", "vex-repl-")
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	defer os.RemoveAll(tmp)
	root := replRoot(dir)
	pkgs, err := packages.Resolve(root, stderr)
	if err != nil {
		report(nil, err, stderr)
	}
	s := &session{file: filepath.Join(root, replFile), packages: pkgs, tmp: tmp, stdout: stdout, stderr: stderr, color: useColor(stderr)}
	fmt.Fprintf(stdout, "Vex %s. Type :help for help.\n", modules.Version())
	in := bufio.NewReader(replStdin)
	for {
		text, ok := readInput(in, stdout)
		if !ok {
			fmt.Fprintln(stdout)
			return exitOK
		}
		if !s.handle(text) {
			return exitOK
		}
	}
}

// Reads one input from [in], showing a prompt on [out]: a line, and more
// lines while brackets, strings or comments are open. Returns false at the
// end of the input.
func readInput(in *bufio.Reader, out io.Writer) (string, bool) {
	var b strings.Builder
	prompt := "> "
	for {
		fmt.Fprint(out, prompt)
		line, err := in.ReadString('\n')
		if err != nil && line == "" {
			return "", false
		}
		b.WriteString(strings.TrimRight(line, "\r\n"))
		if !needsMore(b.String()) || err != nil {
			return b.String(), true
		}
		b.WriteByte('\n')
		prompt = ". "
	}
}

// Reports whether [src] ends inside a bracket, a multi-line string or a
// block comment, or after an operator, so the input goes on.
func needsMore(src string) bool {
	depth, comment := 0, 0
	inString, multi, raw := false, false, false
	// Reports whether a string opening at [i] is raw: r"..." or r"""...""".
	isRaw := func(i int) bool {
		return i > 0 && src[i-1] == 'r' && (i < 2 || !isIdentByte(src[i-2]))
	}
	for i := 0; i < len(src); i++ {
		c := src[i]
		rest := src[i:]
		switch {
		case comment > 0:
			if strings.HasPrefix(rest, "*/") {
				comment--
				i++
			} else if strings.HasPrefix(rest, "/*") {
				comment++
				i++
			}
		case multi:
			if c == '\\' && !raw {
				i++
			} else if strings.HasPrefix(rest, `"""`) {
				multi = false
				i += 2
			}
		case inString:
			switch {
			case c == '\\' && !raw:
				i++
			case c == '"' || c == '\n':
				inString = false
			}
		case strings.HasPrefix(rest, "//"):
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case strings.HasPrefix(rest, "/*"):
			comment++
			i++
		case strings.HasPrefix(rest, `"""`):
			multi, raw = true, isRaw(i)
			i += 2
		case c == '"':
			inString, raw = true, isRaw(i)
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			depth--
		}
	}
	if depth > 0 || comment > 0 || multi {
		return true
	}
	// A line ending with an operator or a comma goes on, as in a file.
	toks, err := lexer.Tokenize(diag.NewFile("repl", src))
	if err != nil || len(toks) < 2 {
		return false
	}
	last := toks[len(toks)-2]
	return !last.IsAutoSemi() && last.Kind != lexer.Semi
}

// Handles one input. Returns false to leave the REPL.
func (s *session) handle(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return true
	}
	if strings.HasPrefix(trimmed, ":") {
		return s.command(trimmed)
	}
	e, ok := s.classify(text)
	if !ok {
		return true
	}
	if e.kind != entryStmt {
		for _, v := range e.vars {
			if s.declares(v, true) {
				fmt.Fprintf(s.stderr, "error: '%s' is already declared; assign to it with %s = ..., or start over with :reset\n", v, v)
				return true
			}
		}
	}
	kept := s.withoutReplaced(e)
	if e.kind == entryStmt {
		s.prepareExpr(kept, e)
	}
	prog, info, lines, ok := s.check(kept, e)
	if !ok {
		return true
	}
	if e.body != "" && !s.execute(prog, info, lines) {
		return true
	}
	s.entries = append(kept, e)
	return true
}

// Runs a `:` command, returning false for :quit.
func (s *session) command(line string) bool {
	name, arg, _ := strings.Cut(line, " ")
	arg = strings.TrimSpace(arg)
	switch name {
	case ":quit", ":q", ":exit":
		return false
	case ":help", ":h":
		fmt.Fprint(s.stdout, replHelp)
	case ":reset":
		s.entries = nil
		fmt.Fprintln(s.stdout, "Cleared the session.")
	case ":type", ":t":
		if arg == "" {
			fmt.Fprintln(s.stderr, "Usage: :type <expression>")
			break
		}
		s.showType(arg)
	default:
		fmt.Fprintf(s.stderr, "unknown command %s; type :help for a list\n", name)
	}
	return true
}

// Reports whether an entry of the session declares [name], only a
// variable when [vars] is set.
func (s *session) declares(name string, vars bool) bool {
	for _, e := range s.entries {
		list := e.names
		if vars {
			list = e.vars
		}
		for _, n := range list {
			if n == name {
				return true
			}
		}
	}
	return false
}

// Returns the entries of the session without those declaring a function
// or type that [e] declares again.
func (s *session) withoutReplaced(e *replEntry) []*replEntry {
	var out []*replEntry
outer:
	for _, old := range s.entries {
		for _, n := range old.names {
			for _, m := range e.names {
				if n == m {
					continue outer
				}
			}
		}
		out = append(out, old)
	}
	return out
}

// Words that start a declaration rather than a statement.
var declWords = map[string]bool{
	"import": true, "struct": true, "enum": true, "interface": true, "extension": true,
	"type": true, "const": true, "pub": true, "extern": true, "test": true, "export": true,
}

// Turns [text] into an entry, reporting syntax errors. Text that parses
// as declarations and imports is one; anything else is statements in main.
func (s *session) classify(text string) (*replEntry, bool) {
	f := diag.NewFile("repl", text)
	tree, err := parser.Parse(f)
	if err == nil && (len(tree.Imports) > 0 || len(tree.Decls) > 0) {
		e := &replEntry{kind: entryDecl, text: text}
		for _, d := range tree.Decls {
			name, isVar := declName(d)
			if name == "main" {
				fmt.Fprintln(s.stderr, "error: main can't be declared in the REPL; type its statements instead")
				return nil, false
			}
			if name != "" {
				e.names = append(e.names, name)
			}
			if isVar {
				e.vars = append(e.vars, name)
			}
		}
		if len(tree.Imports) > 0 {
			e.kind = entryImport
			if len(tree.Decls) > 0 {
				// The declarations go with the others, after every import.
				start := tree.Decls[0].Pos().Offset
				if nl := strings.LastIndexByte(text[:start], '\n'); nl >= 0 {
					e.declLine = strings.Count(text[:nl+1], "\n") + 1
					e.text, e.decls = text[:nl+1], text[nl+1:]
				}
			}
		}
		// Reading each variable in main sets it up in the order typed, so
		// its starting value runs, and shows its output, now.
		for _, v := range e.vars {
			s.values++
			e.body += fmt.Sprintf("let _v%d = %s\n", s.values, v)
		}
		return e, true
	}
	declErr := err
	wrapped := diag.NewFile("repl", "async fn main() throws {\n"+text+"\n}")
	_, err = parser.Parse(wrapped)
	if err != nil {
		if w := firstWord(text); declErr != nil && (declWords[w] || w == "fn" || w == "async") {
			s.report([]*diag.File{f}, declErr, func(d diag.Diagnostic) (diag.Diagnostic, bool) { return d, true })
		} else {
			s.report([]*diag.File{f}, err, func(d diag.Diagnostic) (diag.Diagnostic, bool) {
				d.Pos.Line--
				return d, d.Pos.Line >= 1 && d.Pos.Line <= strings.Count(text, "\n")+1
			})
		}
		return nil, false
	}
	return &replEntry{kind: entryStmt, text: text, body: text}, true
}

// Reports whether [c] can be part of a name.
func isIdentByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// Returns the first word of [text], skipping spaces.
func firstWord(text string) string {
	text = strings.TrimSpace(text)
	end := strings.IndexFunc(text, func(r rune) bool { return r >= 128 || !isIdentByte(byte(r)) })
	if end < 0 {
		return text
	}
	return text[:end]
}

// Returns the name [d] declares, if any, and whether it is a variable.
func declName(d ast.Decl) (string, bool) {
	switch d := d.(type) {
	case *ast.FuncDecl:
		return d.Name.Name, false
	case *ast.StructDecl:
		return d.Name.Name, false
	case *ast.EnumDecl:
		return d.Name.Name, false
	case *ast.InterfaceDecl:
		return d.Name.Name, false
	case *ast.ExternTypeDecl:
		return d.Name.Name, false
	case *ast.TypeAliasDecl:
		return d.Name.Name, false
	case *ast.ConstDecl:
		return d.Name.Name, d.Lazy
	}
	return "", false
}

// Rewrites a statement entry [e] that is a single expression with a value
// to store and show that value.
func (s *session) prepareExpr(kept []*replEntry, e *replEntry) {
	t, ok := s.exprType(kept, e)
	if !ok || t == types.Void {
		return
	}
	s.values++
	name := fmt.Sprintf("_v%d", s.values)
	e.body = fmt.Sprintf("let %s =\n%s", name, e.text)
	if t != nil && t != types.Invalid {
		e.body += fmt.Sprintf("\nprintln(%s)", name)
	}
	// An expression with an error is stored too, so checking it reports
	// the error without also saying its value isn't used.
	e.bodyLine = 1
}

// Returns the type of the expression [e] stands for, or false when [e]
// isn't a single expression.
func (s *session) exprType(kept []*replEntry, e *replEntry) (types.Type, bool) {
	src, _ := s.source(kept, e)
	prog, err := s.load(src)
	if prog == nil || err != nil && !isDiags(err) {
		return nil, false
	}
	stmt := lastStmt(prog)
	expr, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return nil, false
	}
	info, _ := types.CheckProgram(prog)
	if info == nil {
		return nil, false
	}
	return info.Types[expr.X], true
}

// Reports whether [err] is a list of problems in source code.
func isDiags(err error) bool {
	var list diag.List
	return errors.As(err, &list)
}

// Returns the last statement of main in [prog], or nil.
func lastStmt(prog *modules.Program) ast.Stmt {
	if prog.Root == nil || len(prog.Root.Trees) == 0 {
		return nil
	}
	for _, d := range prog.Root.Trees[0].Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name.Name == "main" && fd.Body != nil {
			if n := len(fd.Body.Stmts); n > 0 {
				return fd.Body.Stmts[n-1]
			}
		}
	}
	return nil
}

// Shows the static type of [text], an expression.
func (s *session) showType(text string) {
	e := &replEntry{kind: entryStmt, text: text, body: text}
	src, lines := s.source(s.entries, e)
	prog, err := s.load(src)
	if err != nil && !isDiags(err) {
		fmt.Fprintf(s.stderr, "vex: %v\n", err)
		return
	}
	var stmt ast.Stmt
	if prog != nil {
		stmt = lastStmt(prog)
	}
	if err == nil {
		var info *types.Info
		info, err = types.CheckProgram(prog)
		if x, ok := stmt.(*ast.ExprStmt); ok && info != nil {
			if t := info.Types[x.X]; t != nil && t != types.Invalid {
				fmt.Fprintln(s.stdout, t)
				return
			}
		}
	}
	if err == nil {
		fmt.Fprintln(s.stderr, "error: :type needs an expression")
		return
	}
	s.reportProgram(err, lines)
}

// Where each line of a generated program came from.
type lineMap struct {
	// The entry each line belongs to, nil for lines the REPL wrote, and
	// its line in the entry's text.
	entries []*replEntry
	lines   []int

	// The entry being tried.
	next *replEntry
}

// Returns the entry and the line of its text that line [n] (1-based) of
// the program came from, or nil.
func (m *lineMap) at(n int) (*replEntry, int) {
	if n < 1 || n > len(m.entries) {
		return nil, 0
	}
	return m.entries[n-1], m.lines[n-1]
}

// Returns the program made of the entries [kept] followed by [next], and
// where its lines came from. The output of [next] follows [replMark].
func (s *session) source(kept []*replEntry, next *replEntry) (string, *lineMap) {
	var b strings.Builder
	m := &lineMap{next: next}
	// Adds [text] for entry [e], whose first line is line [first] of its
	// text, or not from the entry when [first] is 0.
	add := func(e *replEntry, text string, first int) {
		text = strings.TrimRight(text, "\n")
		for i, line := range strings.Split(text, "\n") {
			b.WriteString(line)
			b.WriteByte('\n')
			if first > 0 {
				m.entries = append(m.entries, e)
				m.lines = append(m.lines, first+i)
			} else {
				m.entries = append(m.entries, nil)
				m.lines = append(m.lines, 0)
			}
		}
	}
	all := append(append([]*replEntry{}, kept...), next)
	for _, e := range all {
		if e.kind == entryImport {
			add(e, e.text, 1)
		}
	}
	for _, e := range all {
		switch {
		case e.kind == entryDecl:
			add(e, e.text, 1)
		case e.kind == entryImport && e.decls != "":
			add(e, e.decls, e.declLine)
		}
	}
	add(nil, "async fn main() throws {", 0)
	body := func(e *replEntry) {
		if e.body == "" {
			return
		}
		if e.kind != entryStmt {
			add(e, e.body, 0)
			return
		}
		lines := strings.Split(strings.TrimRight(e.body, "\n"), "\n")
		textLines := strings.Count(strings.TrimRight(e.text, "\n"), "\n") + 1
		for i, line := range lines {
			if i >= e.bodyLine && i < e.bodyLine+textLines {
				add(e, line, i-e.bodyLine+1)
			} else {
				add(e, line, 0)
			}
		}
	}
	for _, e := range kept {
		body(e)
	}
	add(nil, `print("\u{1}vex-repl\u{1}")`+"\n"+`eprint("\u{1}vex-repl\u{1}")`, 0)
	body(next)
	add(nil, "}", 0)
	return b.String(), m
}

// Returns the folder of the project holding [dir], the nearest folder
// with a project file, or [dir] itself when there is none.
func replRoot(dir string) string {
	for d := dir; ; {
		if info, err := os.Stat(filepath.Join(d, modules.ProjectFile)); err == nil && !info.IsDir() {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return dir
		}
		d = parent
	}
}

// Loads the program [src] without checking it.
func (s *session) load(src string) (*modules.Program, error) {
	return modules.LoadWith(s.file, modules.Options{Packages: s.packages, Overlay: map[string]string{s.file: src}})
}

// Builds and checks the program of [kept] and [next], reporting problems.
func (s *session) check(kept []*replEntry, next *replEntry) (*modules.Program, *types.Info, *lineMap, bool) {
	src, lines := s.source(kept, next)
	prog, err := s.load(src)
	if err == nil {
		var info *types.Info
		info, err = types.CheckProgram(prog)
		if err == nil {
			s.warnings(append(prog.Warnings(), info.Warnings...), lines)
			return prog, info, lines, true
		}
	}
	s.reportProgram(err, lines)
	return nil, nil, nil, false
}

// Shows the warnings about the newest input, except about names and
// imports not yet used, which later lines may use.
func (s *session) warnings(list diag.List, lines *lineMap) {
	list.Sort()
	for _, d := range list {
		if strings.Contains(d.Message, "never used") {
			continue
		}
		if d, ok := s.relocate(d, lines); ok && d.File.Name == "repl" {
			fmt.Fprint(s.stderr, diag.Format(nil, d, s.color))
		}
	}
}

// Moves [d] from the generated program to the input it came from.
// Returns false for a problem in a line the REPL wrote.
func (s *session) relocate(d diag.Diagnostic, lines *lineMap) (diag.Diagnostic, bool) {
	if d.File != nil && d.File.Name != s.file {
		return d, true
	}
	e, line := lines.at(d.Pos.Line)
	if e == nil {
		d.File = nil
		return d, false
	}
	name := "earlier input"
	if e == lines.next {
		name = "repl"
	}
	d.File = diag.NewFile(name, e.text)
	d.Pos.Line = line
	return d, true
}

// Reports the problems [err] found in a generated program.
func (s *session) reportProgram(err error, lines *lineMap) {
	s.report(nil, err, func(d diag.Diagnostic) (diag.Diagnostic, bool) {
		d, _ = s.relocate(d, lines)
		return d, true
	})
}

// Reports [err], each problem moved by [move] and shown in its file, or
// in [files] when it has none. Problems [move] rejects are left out.
func (s *session) report(files []*diag.File, err error, move func(diag.Diagnostic) (diag.Diagnostic, bool)) {
	var list diag.List
	if !errors.As(err, &list) {
		fmt.Fprintf(s.stderr, "vex: %v\n", err)
		return
	}
	list.Sort()
	var f *diag.File
	if len(files) > 0 {
		f = files[0]
	}
	shown := 0
	for _, d := range list {
		d, ok := move(d)
		if !ok || d.Warning {
			continue
		}
		if shown > 0 {
			fmt.Fprintln(s.stderr)
		}
		fmt.Fprint(s.stderr, diag.Format(f, d, s.color))
		shown++
	}
	if shown == 0 {
		fmt.Fprintf(s.stderr, "error: %s\n", list[0].Message)
	}
}

// Compiles and runs [prog], showing the output of the newest input.
// Returns false when it couldn't be built or failed.
func (s *session) execute(prog *modules.Program, info *types.Info, lines *lineMap) bool {
	src := codegen.GenerateWith(info, replFile, codegen.Options{})
	// A new name each time, since Windows may still hold the last program.
	s.runs++
	exe := cc.Executable(filepath.Join(s.tmp, fmt.Sprintf("repl%d", s.runs)))
	defer os.Remove(exe)
	opts := prog.CCOptions()
	// Compiling fast matters more than running fast here.
	opts.Flags = append(opts.Flags, "-O0")
	if err := cc.CompileWith(src, exe, opts); err != nil {
		fmt.Fprintf(s.stderr, "vex: %v\n", err)
		return false
	}
	out := &markWriter{w: s.stdout}
	errOut := &markWriter{w: s.stderr, lines: true, rewrite: func(line string) string { return s.rewriteLocation(line, lines) }}
	code := executeWith(exe, nil, nil, out, errOut)
	out.flush()
	errOut.flush()
	if code != exitOK && !errOut.seen {
		// An earlier line failed when it ran again.
		fmt.Fprint(s.stderr, errOut.held.String())
	}
	return code == exitOK
}

// Rewrites the places in [line] of a runtime error to the inputs they
// came from.
func (s *session) rewriteLocation(line string, lines *lineMap) string {
	if s.location == nil {
		// The program's path, longest form first, or its bare name.
		names := []string{regexp.QuoteMeta(s.file), regexp.QuoteMeta(filepath.ToSlash(s.file)), regexp.QuoteMeta(replFile)}
		s.location = regexp.MustCompile(`(?:` + strings.Join(names, "|") + `):(\d+)`)
	}
	return s.location.ReplaceAllStringFunc(line, func(m string) string {
		n, _ := strconv.Atoi(m[strings.LastIndexByte(m, ':')+1:])
		e, at := lines.at(n)
		switch {
		case e == nil:
			return "repl"
		case e == lines.next:
			return fmt.Sprintf("repl:%d", at)
		}
		return fmt.Sprintf("earlier input:%d", at)
	})
}

// Passes on to [w] what is written after [replMark], holding back what
// comes before it.
type markWriter struct {
	w    io.Writer
	seen bool
	held bytes.Buffer

	// Set to pass on whole lines, each changed by [rewrite].
	lines   bool
	rewrite func(string) string
	partial bytes.Buffer
}

func (m *markWriter) Write(p []byte) (int, error) {
	if m.seen {
		m.pass(p)
		return len(p), nil
	}
	m.held.Write(p)
	if i := bytes.Index(m.held.Bytes(), []byte(replMark)); i >= 0 {
		m.seen = true
		rest := append([]byte{}, m.held.Bytes()[i+len(replMark):]...)
		m.held.Truncate(i)
		m.pass(rest)
	}
	return len(p), nil
}

func (m *markWriter) pass(p []byte) {
	if !m.lines {
		m.w.Write(p)
		return
	}
	m.partial.Write(p)
	for {
		i := bytes.IndexByte(m.partial.Bytes(), '\n')
		if i < 0 {
			return
		}
		line := string(m.partial.Next(i + 1))
		io.WriteString(m.w, m.rewrite(line))
	}
}

// Passes on a last line that has no line break.
func (m *markWriter) flush() {
	if m.partial.Len() > 0 {
		io.WriteString(m.w, m.rewrite(m.partial.String()))
		m.partial.Reset()
	}
}
