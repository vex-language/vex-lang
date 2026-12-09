// Package extensions reads the frameworks installed into the SDK as
// extension folders, `<sdk>/extensions/<name>/extension.toml`, which add
// commands, `vex new` templates, `vex doctor` checks and packages to
// `vex`.
package extensions

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

// The name of an extension's manifest, in its folder.
const ManifestFile = "extension.toml"

// The folder of the SDK that holds the extensions.
const Folder = "extensions"

// The built-in commands an extension may take over in the projects it
// claims.
var ClaimableCommands = []string{"run", "build", "test", "clean"}

// The table package.toml keeps for the app framework's settings. A
// project with it, or a table under it such as [app.ios], needs the
// extension that claims it.
const ClaimTable = "app"

// A framework installed into the SDK.
type Extension struct {
	Name        string
	Version     string
	Description string

	// The toolchain version the extension was built and released with.
	Vex string

	// The executable that runs every command, relative to [Dir].
	Exec string

	// The extension's folder.
	Dir string

	Commands  []Command
	Templates []*Template
	Checks    []Check

	// The projects the extension claims, or nil.
	Claim *Claim

	// The packages it provides, sorted by name.
	Packages []Package

	// The commands vex runs for it at points of its own commands, from its
	// [hooks] table.
	Hooks Hooks

	// Why the extension can't be used, such as a version mismatch, or nil.
	Err error
}

// A subcommand an extension adds to `vex`.
type Command struct {
	Name    string
	Summary string

	line int
}

// The projects an extension claims, from its `[project]` table: those
// whose project file has one of the [Tables], or a table under one. The
// built-in [Commands] hand such projects to the extension.
type Claim struct {
	Tables   []string
	Commands []string
}

// The points at which vex runs an extension's executable in the projects
// it claims.
type Hooks struct {
	// Whether `vex get` runs `<exec> prepare` once it has succeeded.
	AfterGet bool
}

// A project template for `vex new`.
type Template struct {
	Name    string
	Summary string

	// The template's folder, relative to the extension's folder.
	Path string

	// The `vex new` flag that chooses it, such as "app" for `--app`, or "".
	Flag string

	Params []Param

	line int
}

// A value a [Template] substitutes for `{{<name>}}`, set with
// `vex new --<name> <value>`.
type Param struct {
	Name string

	// The value when the flag isn't given, in which `{{name}}` and
	// `{{Name}}` are substituted; a param without one must be given.
	Default    string
	HasDefault bool

	Help string

	// A regular expression every value must match, such as one for a
	// reversed domain name, or "".
	Pattern string
	re      *regexp.Regexp

	line int
}

// Compiles [Param.Pattern], returning the error when it isn't valid.
func (p *Param) compile() error {
	re, err := regexp.Compile(p.Pattern)
	p.re = re
	return err
}

// A check an extension adds to `vex doctor`.
type Check struct {
	ID    string
	Title string

	line int
}

// A package an extension provides, imported as `package:<name>` by
// projects that depend on it with `{ sdk = "<name>" }`.
type Package struct {
	Name string

	// The package's folder, absolute.
	Dir string
}

// The names `vex` keeps for itself, which extensions can't take.
type Reserved struct {
	// The built-in commands.
	Commands []string

	// The flags of `vex new`, without dashes.
	NewFlags []string

	// The tables of package.toml that vex reads itself, which no
	// extension can claim.
	Tables []string
}

// The extensions installed into one SDK.
type Set struct {
	// The SDK folder.
	Root string

	// The extensions whose manifests could be read, sorted by name.
	List []*Extension

	// Problems with the manifests, and clashes between extensions. Any of
	// them stops every extension from being used.
	Errs []error
}

// Returns the problems with the set's manifests as one error, or nil.
func (s *Set) Err() error {
	if len(s.Errs) == 0 {
		return nil
	}
	return errors.Join(s.Errs...)
}

var (
	validName  = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	validTable = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
	validPkg   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// Reads the extensions installed into the SDK in folder [root], checked
// against the toolchain [version] and the names in [reserved]. A missing
// extensions folder is an empty set.
func Load(root, version string, reserved Reserved) *Set {
	s := &Set{Root: root}
	dir := filepath.Join(root, Folder)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			s.Errs = append(s.Errs, err)
		}
		return s
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		// Stat follows a symbolic link to an extension folder.
		if info, err := os.Stat(filepath.Join(dir, e.Name())); err != nil || !info.IsDir() {
			continue
		}
		file := filepath.Join(dir, e.Name(), ManifestFile)
		src, err := os.ReadFile(file)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			s.Errs = append(s.Errs, err)
			continue
		}
		ext, errs := Parse(file, string(src), reserved)
		s.Errs = append(s.Errs, errs...)
		if ext == nil {
			continue
		}
		if ext.Name != e.Name() {
			s.Errs = append(s.Errs, fmt.Errorf("%s: the extension is named '%s' but installed in the folder %s; the folder must have its name", file, ext.Name, e.Name()))
			continue
		}
		if !SameVersion(ext.Vex, version) {
			ext.Err = fmt.Errorf("the extension %s %s was released with vex %s, but this is vex %s; install the %s release made for vex %s, or the vex it was made with",
				ext.Name, ext.Version, ext.Vex, version, ext.Name, version)
		}
		s.List = append(s.List, ext)
	}
	sort.Slice(s.List, func(i, j int) bool { return s.List[i].Name < s.List[j].Name })
	s.checkClashes()
	return s
}

// Reports whether the toolchain versions [a] and [b] are the same,
// ignoring build metadata after `+`, such as the commit of a dev build.
func SameVersion(a, b string) bool {
	a, _, _ = strings.Cut(a, "+")
	b, _, _ = strings.Cut(b, "+")
	return a == b
}

// Adds an error for each name two extensions both take.
func (s *Set) checkClashes() {
	type owner struct{ ext, what string }
	taken := map[string]owner{}
	take := func(key, what string, e *Extension) {
		if prev, ok := taken[key]; ok {
			s.Errs = append(s.Errs, fmt.Errorf("the extensions %s and %s both add %s; remove one of them from %s",
				prev.ext, e.Name, what, filepath.Join(s.Root, Folder)))
			return
		}
		taken[key] = owner{e.Name, what}
	}
	for _, e := range s.List {
		for _, c := range e.Commands {
			take("command "+c.Name, "the command '"+c.Name+"'", e)
		}
		for _, t := range e.Templates {
			take("template "+t.Name, "the template '"+t.Name+"'", e)
			if t.Flag != "" {
				take("flag "+t.Flag, "the vex new flag --"+t.Flag, e)
			}
		}
		for _, p := range e.Packages {
			take("package "+p.Name, "package:"+p.Name, e)
		}
		if e.Claim != nil {
			for _, t := range e.Claim.Tables {
				take("claim "+t, "the projects with ["+t+"] in package.toml", e)
			}
		}
	}
	// A template flag is also taken by every template's params.
	for _, e := range s.List {
		for _, t := range e.Templates {
			for _, p := range t.Params {
				if prev, ok := taken["flag "+p.Name]; ok {
					s.Errs = append(s.Errs, fmt.Errorf("the template '%s' of the extension %s has the param '%s', but the extension %s uses --%s to choose a template",
						t.Name, e.Name, p.Name, prev.ext, p.Name))
				}
			}
		}
	}
}

// Returns the extension that adds command [name], or nil.
func (s *Set) Command(name string) (*Extension, *Command) {
	for _, e := range s.List {
		for i := range e.Commands {
			if e.Commands[i].Name == name {
				return e, &e.Commands[i]
			}
		}
	}
	return nil, nil
}

// Returns the template named [name], or chosen by the flag [name] when
// [flag] is set, with its extension, or nil.
func (s *Set) Template(name string, flag bool) (*Extension, *Template) {
	for _, e := range s.List {
		for _, t := range e.Templates {
			if !flag && t.Name == name || flag && t.Flag == name {
				return e, t
			}
		}
	}
	return nil, nil
}

// Returns the extension that provides package [name] and the package's
// folder, or nil.
func (s *Set) Package(name string) (*Extension, string) {
	for _, e := range s.List {
		for _, p := range e.Packages {
			if p.Name == name {
				return e, p.Dir
			}
		}
	}
	return nil, ""
}

// Returns the extension that claims a project whose project file has the
// tables [tables], or nil.
func (s *Set) Claimer(tables []string) *Extension {
	for _, e := range s.List {
		if e.Claim == nil {
			continue
		}
		for _, t := range e.Claim.Tables {
			if Claimed(tables, t) {
				return e
			}
		}
	}
	return nil
}

// Reports whether a project file with the tables [tables] has [table] or a
// table under it.
func Claimed(tables []string, table string) bool {
	for _, t := range tables {
		if t == table || strings.HasPrefix(t, table+".") {
			return true
		}
	}
	return false
}

// Returns the path of the extension's executable. On Windows `.exe` is
// added when the name lacks it and only that file exists.
func (e *Extension) Executable() string {
	p := filepath.Join(e.Dir, filepath.FromSlash(e.Exec))
	if runtime.GOOS == "windows" && filepath.Ext(p) == "" {
		if _, err := os.Stat(p); err != nil {
			return p + ".exe"
		}
	}
	return p
}

// Returns the environment for a process the extension runs: [env] with
// `VEX` set to [vex], `VEX_SDK` to the SDK folder [root] and
// `VEX_EXTENSION` to the extension's name.
func (e *Extension) Environ(env []string, vex, root string) []string {
	return SetEnv(env, "VEX="+vex, "VEX_SDK="+root, "VEX_EXTENSION="+e.Name)
}

// Returns [env] with the variables [vars], each `KEY=value`, put in
// place of any it already sets.
func SetEnv(env []string, vars ...string) []string {
	out := make([]string, 0, len(env)+len(vars))
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		replaced := false
		for _, v := range vars {
			k, _, _ := strings.Cut(v, "=")
			if strings.EqualFold(k, key) && (runtime.GOOS == "windows" || k == key) {
				replaced = true
				break
			}
		}
		if !replaced {
			out = append(out, kv)
		}
	}
	return append(out, vars...)
}

// Returns the names of the tables in the project file text [src], such as
// "package" and "app.ios", for finding the extension that claims it.
func Tables(src string) []string {
	var out []string
	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(stripComment(strings.TrimSuffix(raw, "\r")))
		if strings.HasPrefix(line, "[") && !strings.HasPrefix(line, "[[") && strings.HasSuffix(line, "]") {
			out = append(out, strings.TrimSpace(line[1:len(line)-1]))
		}
	}
	return out
}

// Returns [line] without a `#` comment outside quotes.
func stripComment(line string) string {
	in := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\\':
			if in {
				i++
			}
		case '"':
			in = !in
		case '#':
			if !in {
				return line[:i]
			}
		}
	}
	return line
}
