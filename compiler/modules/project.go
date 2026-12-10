package modules

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/lexer"
)

// The contents of a project file.
type Project struct {
	Name string

	// The version as written, such as "1.2.0+7".
	Version string

	// The version without its build number, such as "1.2.0".
	VersionName string

	// The app's build number, the N of a version written `1.2.0+N`; 1
	// when the version has none.
	BuildNumber int

	// The toolchain versions the package works with, from the `vex` key;
	// nil when it sets none.
	Vex *VexConstraint

	// C code built into the program: source files relative to the project
	// folder, libraries to link, and extra flags for the C compiler.
	CSources []string
	CLibs    []string
	CFlags   []string

	// Apple frameworks to link, such as Foundation or UIKit.
	CFrameworks []string

	// C headers whose constants `extern const` reads, such as "stdio.h"
	// or "native/config.h".
	CHeaders []string

	// C and Objective-C sources that stay in the host app when a
	// reloadable library is replaced, from the `host` key.
	CHost []string

	// Symbols a shared or reloadable library keeps exported, from the
	// `exports` key.
	CExports []string

	// C headers whose declarations `vex bind c` writes to .vx files, from
	// the `bind` entries of [c].
	CBinds []CBind

	// Whether the extern functions of the package run on the thread's own
	// stack when called from a task, from the `thread-stack` key; nil
	// when it isn't set. [Project.CFor] gives it for its target, never nil.
	ThreadStack *bool

	// The C code for one system or target only, from sections such as
	// [c.macos] or [c.ios-sim-arm64], by the name of the system or target.
	CTargets map[string]*Project

	// Where `vex deploy` sends the program, from the [deploy] section.
	Deploy Deploy

	// The [app] and [app.<name>] tables, which belong to the app
	// framework, by section name such as "app" or "app.ios", each from
	// key to the value's text. Only their syntax is checked.
	App map[string]map[string]string

	// The oldest systems the package needs, from its [platforms] section.
	Platforms Platforms

	// The systems an app chooses for itself in its [app] table, which
	// override those its packages ask for.
	AppPlatforms Platforms

	// The sections the package owns in the project files of projects that
	// use it, from the `owns` key of [package], such as "assets".
	Owns []string

	// The sections vex doesn't define, such as [assets] and
	// [assets.icons], in the order they appear. Each must belong to a
	// package the project uses.
	Sections []*Section

	// The native code and libraries the package adds to apps, from its
	// [native.ios] and [native.android] sections, or nil.
	Native *Native

	// The lines of the native sections, read into [Project.Native] once
	// the whole file is read.
	native []nativeEntry

	// Where the `owns` value is written, for messages.
	ownsFile *diag.File
	ownsPos  diag.Pos
	ownsLen  int
}

// A section of the project file that belongs to a package, which reads
// it with its own tools. Only its syntax is checked.
type Section struct {
	// The section's name, such as "assets" or "assets.icons".
	Name string

	// The value text of each key, such as `["images"]`.
	Values map[string]string

	// Where the section's header is written.
	File *diag.File
	Pos  diag.Pos
	Len  int
}

// Returns the first part of the section's name, the name a package owns,
// such as "assets" for [assets.icons].
func (s *Section) Owner() string {
	name, _, _ := strings.Cut(s.Name, ".")
	return name
}

// The sections vex itself defines, which no package can own.
var BuiltinSections = []string{"package", "c", "deploy", "dependencies", "dev-dependencies", "platforms", "app", "native"}

// The system versions a package needs, or an app is built for. Zero
// values are unset.
type Platforms struct {
	// The oldest iOS version, such as "18.0".
	IOS string

	// Android's minimum, target and compile SDK levels.
	AndroidMin, AndroidTarget, AndroidCompile int
}

// The largest build number an app may have, the most both app stores
// accept.
const MaxBuildNumber = 2100000000

// Sets the platform [key] of [p] to the value text [val], or returns
// why it can't. [known] reports whether [key] is a platform key at all.
func (p *Platforms) set(key, val string) (msg string, known bool) {
	switch key {
	case "ios":
		s := ""
		if validTOMLString(val) {
			s = val[1 : len(val)-1]
		}
		if cc.ParseMinOS(s) != nil {
			return "the value of 'ios' must be a version in quotes, such as \"18.0\"", true
		}
		p.IOS = s
	case "android-min", "android-target", "android-compile":
		n, err := strconv.Atoi(val)
		if err != nil || n < 1 || n > 1000 {
			return fmt.Sprintf("the value of '%s' must be an SDK level such as 24, without quotes", key), true
		}
		switch key {
		case "android-min":
			p.AndroidMin = n
		case "android-target":
			p.AndroidTarget = n
		default:
			p.AndroidCompile = n
		}
	default:
		return "", false
	}
	return "", true
}

// Reports whether [name] can follow `c.` in a section of the project
// file: an operating system, or a target other than a board.
func validCTarget(name string) bool {
	if slices.Contains(Targets, name) {
		return true
	}
	t, err := cc.ParseTarget(name)
	return err == nil && !t.Freestanding()
}

// Returns the C code of [p] when building for [t]: the lists of its [c]
// section followed by those of its section for the system, such as
// [c.ios], then those of its section for the target, such as
// [c.ios-arm64], with the headers of its `bind` entries among the
// headers.
func (p *Project) CFor(t Target) *Project {
	c := &Project{
		CSources:    slices.Clip(p.CSources),
		CLibs:       slices.Clip(p.CLibs),
		CFlags:      slices.Clip(p.CFlags),
		CFrameworks: slices.Clip(p.CFrameworks),
		CHeaders:    slices.Clip(p.CHeaders),
		CHost:       slices.Clip(p.CHost),
		CExports:    slices.Clip(p.CExports),
		CBinds:      p.CBinds,
	}
	for _, b := range p.CBinds {
		// The bound header gives the values of its extern constants.
		if !slices.Contains(c.CHeaders, b.Header) {
			c.CHeaders = append(c.CHeaders, b.Header)
		}
	}
	// On Android, JNI calls fail on a task's stack, so the externs of a
	// package with C for Android run on the thread's stack unless it says
	// otherwise.
	on := t.OS == "android" && (p.CTargets["android"] != nil || p.CTargets[t.String()] != nil)
	if p.ThreadStack != nil {
		on = *p.ThreadStack
	}
	for _, name := range []string{t.OS, t.String()} {
		if s := p.CTargets[name]; s != nil && s.ThreadStack != nil {
			on = *s.ThreadStack
		}
	}
	c.ThreadStack = &on
	for _, name := range []string{t.OS, t.String()} {
		if s := p.CTargets[name]; s != nil {
			c.CHeaders = append(c.CHeaders, s.CHeaders...)
			c.CSources = append(c.CSources, s.CSources...)
			c.CLibs = append(c.CLibs, s.CLibs...)
			c.CFlags = append(c.CFlags, s.CFlags...)
			c.CFrameworks = append(c.CFrameworks, s.CFrameworks...)
			c.CHost = append(c.CHost, s.CHost...)
			c.CExports = append(c.CExports, s.CExports...)
		}
	}
	return c
}

// The [deploy] section of a project file, which `vex deploy` reads.
type Deploy struct {
	// The board to copy the program to, such as "pi@raspberrypi.local",
	// optionally followed by ":" and a folder.
	Host string

	// The system to build for, such as "linux-arm64".
	Target string

	// The folder on the board the program is copied into.
	Dir string
}

// A `bind` entry of the [c] section: a C header whose declarations are
// written to a .vx file, again whenever the header changes.
type CBind struct {
	// The header, by a path inside the project or a name the C compiler
	// finds, such as "sqlite3.h".
	Header string

	// The prefixes of the C names to bind; empty to bind what the header
	// itself declares.
	Prefixes []string

	// The .vx file to write, relative to the project.
	Out string

	// The release functions of extern types, by the C type's name, such
	// as "sqlite3_close" for "sqlite3".
	Release map[string]string

	// The callbacks C may call from its own threads, by C function name
	// or `function.param`.
	Async []string
}

var (
	cLib = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]*$`)
	// The forms each allowed C compiler flag may take. None can load code
	// into the compiler, pass options on to other tools, or write files.
	cFlagForms = []*regexp.Regexp{
		regexp.MustCompile(`^-D[A-Za-z_][A-Za-z0-9_]*(=.*)?$`),
		regexp.MustCompile(`^-U[A-Za-z_][A-Za-z0-9_]*$`),
		regexp.MustCompile(`^-O([0-3sz]|fast)$`),
		regexp.MustCompile(`^-f(no-)?[a-z0-9][a-z0-9-]*$`),
		regexp.MustCompile(`^-f(visibility=(default|hidden)|sanitize=[a-z,-]+|fp-contract=(on|off|fast))$`),
		regexp.MustCompile(`^-W(no-)?[a-z0-9][a-z0-9=+-]*$`),
		regexp.MustCompile(`^-m[a-z0-9][a-z0-9.=-]*$`),
		regexp.MustCompile(`^-std=[a-z0-9+]+$`),
	}

	// Flags of an allowed form that still load code or write files.
	cFlagsDenied = regexp.MustCompile(`^-f(no-)?(plugin|pass-plugin|load|crash|save|record|profile|coverage|dump|debug|modules-cache|diagnostics-|time-trace)`)
)

// Reports whether [flag] may be passed to the C compiler.
func cFlagAllowed(flag string) bool {
	if strings.HasPrefix(flag, "-I") || strings.HasPrefix(flag, "-L") {
		dir := flag[2:]
		return dir != "" && !path.IsAbs(dir) && !strings.Contains(dir, "\\") && !strings.HasPrefix(path.Clean(dir), "..")
	}
	if cFlagsDenied.MatchString(flag) {
		return false
	}
	for _, form := range cFlagForms {
		if form.MatchString(flag) {
			return true
		}
	}
	return false
}

// Parses a project file: `[section]` headers and `key = value` lines,
// where a value is a string in quotes or a list of them, with `#`
// comments. A section vex doesn't define is an error; see
// [Project.OwnedSections] for the sections packages own.
func ParseProject(f *diag.File) (*Project, diag.List) {
	proj, errs := parseProject(f)
	errs = append(errs, proj.checkSections(nil, nil)...)
	return proj, proj.needName(f, errs)
}

// Parses a project file as [ParseProject] does, but keeps the sections
// vex doesn't define in [Project.Sections] without checking that a
// package owns them, as reading dependencies needs before they are
// known.
func ParseProjectUnchecked(f *diag.File) (*Project, diag.List) {
	proj, errs := parseProject(f)
	return proj, proj.needName(f, errs)
}

// Returns [errs] with an error when the project file [f] of [p] sets no
// package name and has no other errors.
func (p *Project) needName(f *diag.File, errs diag.List) diag.List {
	if p.Name == "" && len(errs) == 0 {
		errs = append(errs, diag.Diagnostic{File: f, Pos: diag.Pos{Line: 1, Col: 1}, Len: 1,
			Message: "the project file needs a package name", Hint: "[package]\nname = \"myapp\""})
	}
	return errs
}

// Parses the project file [f], keeping the sections vex doesn't define.
func parseProject(f *diag.File) (*Project, diag.List) {
	proj := &Project{BuildNumber: 1}
	var errs diag.List
	start := 0
	fail := func(col int, length int, hint, format string, args ...any) {
		errs = append(errs, diag.Diagnostic{
			File:    f,
			Pos:     f.PosOf(start + col - 1),
			Len:     length,
			Message: fmt.Sprintf(format, args...),
			Hint:    hint,
		})
	}
	section := ""
	seen := map[string]int{}
	// The tables whose keys and values are kept as written: [app], and
	// the sections packages own.
	tables := map[string]map[string]string{}
	lines := strings.Split(f.Src, "\n")
	next := 0
	for i := 0; i < len(lines); i++ {
		start = next
		next += len(lines[i]) + 1
		n := i + 1
		raw := strings.TrimSuffix(lines[i], "\r")
		line := strings.TrimSpace(stripComment(raw))
		col := strings.Index(raw, line) + 1
		switch {
		case line == "":
			continue
		case strings.HasPrefix(line, "["):
			if !strings.HasSuffix(line, "]") {
				fail(col, len(line), "close it with ]", "unterminated section header")
				continue
			}
			section = strings.TrimSpace(line[1 : len(line)-1])
			switch {
			case section == "package", section == "c", section == "deploy", section == "dependencies", section == "dev-dependencies", section == "platforms":
			case section == "app", strings.HasPrefix(section, "app."):
				if !tomlKey.MatchString(section) {
					fail(col, len(line), "name it like [app.ios]", "invalid section name [%s]", section)
					continue
				}
				if proj.App == nil {
					proj.App = map[string]map[string]string{}
				}
				if proj.App[section] == nil {
					proj.App[section] = map[string]string{}
				}
				tables[section] = proj.App[section]
			case section == "native", strings.HasPrefix(section, "native."):
				if !nativeSections[section] {
					fail(col, len(line), "use [native.ios] or [native.android]", "unknown section [%s]", section)
					continue
				}
				proj.native = append(proj.native, nativeEntry{section: section, keyAt: start + col - 1})
			case strings.HasPrefix(section, "c."):
				if !validCTarget(section[2:]) {
					fail(col, len(line), "use [c."+strings.Join(Targets, "], [c.")+"], or a target such as [c.ios-arm64]", "unknown target '%s'", section[2:])
				}
			default:
				if !tomlKey.MatchString(section) {
					fail(col, len(line), "name it like [assets] or [assets.icons]", "invalid section name [%s]", section)
					continue
				}
				if tables[section] == nil {
					s := &Section{Name: section, Values: map[string]string{}, File: f, Pos: f.PosOf(start + col - 1), Len: len(line)}
					proj.Sections = append(proj.Sections, s)
					tables[section] = s.Values
				}
			}
			continue
		}
		eq := strings.Index(line, "=")
		if eq < 0 {
			fail(col, len(line), `write key = "value"`, "expected a key and a value")
			continue
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])
		vcol := col + strings.Index(line, val)
		if strings.HasPrefix(val, "[") {
			// A list may continue over the following lines.
			for depth(stripQuoted(val)) > 0 && i+1 < len(lines) {
				i++
				next += len(lines[i]) + 1
				val += " " + strings.TrimSpace(stripComment(strings.TrimSuffix(lines[i], "\r")))
			}
		}
		if nativeSections[section] {
			if !tomlKey.MatchString(key) && !validTOMLString(key) {
				fail(col, len(key), "use letters, digits, _ and -, or a key in quotes", "invalid key '%s'", key)
				continue
			}
			if prev, ok := seen[section+"."+key]; ok {
				fail(col, len(key), "", "'%s' is already set on line %d", key, prev)
				continue
			}
			seen[section+"."+key] = n
			if !validTOMLValue(val) {
				fail(vcol, len(strings.SplitN(val, " ", 2)[0]), `use a string in quotes, a number, true or false, a list or a table`, "invalid value for '%s'", key)
				continue
			}
			proj.native = append(proj.native, nativeEntry{section: section, key: TOMLKey(key), val: val,
				keyAt: start + col - 1, valAt: start + vcol - 1, end: next})
			continue
		}
		if table := tables[section]; table != nil {
			if !tomlKey.MatchString(key) && !validTOMLString(key) {
				fail(col, len(key), "use letters, digits, _ and -, or a key in quotes", "invalid key '%s'", key)
				continue
			}
			if prev, ok := seen[section+"."+key]; ok {
				fail(col, len(key), "", "'%s' is already set on line %d", key, prev)
				continue
			}
			seen[section+"."+key] = n
			if !validTOMLValue(val) {
				fail(vcol, len(strings.SplitN(val, " ", 2)[0]), `use a string in quotes, a number, true or false, a list or a table`, "invalid value for '%s'", key)
				continue
			}
			if section == "app" {
				if msg, _ := proj.AppPlatforms.set(key, val); msg != "" {
					fail(vcol, len(val), "", "%s", msg)
					continue
				}
			}
			table[key] = val
			continue
		}
		if section == "platforms" {
			if prev, ok := seen[section+"."+key]; ok {
				fail(col, len(key), "", "'%s' is already set on line %d", key, prev)
				continue
			}
			seen[section+"."+key] = n
			if msg, known := proj.Platforms.set(key, val); !known {
				fail(col, len(key), "known keys are ios, android-min, android-target and android-compile", "unknown key '%s' in [platforms]", key)
			} else if msg != "" {
				fail(vcol, len(val), "", "%s", msg)
			}
			continue
		}
		cSection := section == "c" || strings.HasPrefix(section, "c.")
		if section != "package" && section != "deploy" && !cSection {
			// Dependencies are read by vex get.
			continue
		}
		if section == "package" && key == "owns" {
			if prev, ok := seen["package.owns"]; ok {
				fail(col, len(key), "", "'%s' is already set on line %d", key, prev)
				continue
			}
			seen["package.owns"] = n
			list, ok := parseList(val)
			if !ok {
				fail(vcol, len(strings.SplitN(val, " ", 2)[0]), `owns = ["assets"]`, "the value of 'owns' must be a list of strings")
				continue
			}
			proj.ownsFile, proj.ownsPos, proj.ownsLen = f, f.PosOf(start+vcol-1), len(val)
			for _, name := range list {
				switch {
				case !sectionName.MatchString(name):
					fail(vcol, len(val), "name a section such as \"assets\"", "'%s' isn't a section name", name)
				case slices.Contains(BuiltinSections, name):
					fail(vcol, len(val), "vex reads that section itself; choose another name", "a package can't own [%s]", name)
				case slices.Contains(proj.Owns, name):
					fail(vcol, len(val), "", "'%s' is listed twice", name)
				default:
					proj.Owns = append(proj.Owns, name)
				}
			}
			continue
		}
		id := section + "." + key
		if prev, ok := seen[id]; ok {
			fail(col, len(key), "", "'%s' is already set on line %d", key, prev)
			continue
		}
		seen[id] = n
		if cSection {
			dst := proj
			if section != "c" {
				if proj.CTargets == nil {
					proj.CTargets = map[string]*Project{}
				}
				if proj.CTargets[section[2:]] == nil {
					proj.CTargets[section[2:]] = &Project{}
				}
				dst = proj.CTargets[section[2:]]
			}
			if key == "thread-stack" {
				if val != "true" && val != "false" {
					fail(vcol, len(val), "thread-stack = true", "the value of 'thread-stack' must be true or false")
					continue
				}
				on := val == "true"
				dst.ThreadStack = &on
				continue
			}
			if key == "bind" {
				if section != "c" {
					fail(col, len(key), "move it to [c]", "'bind' goes in [c], not [%s]", section)
					continue
				}
				binds, msg := parseBinds(val)
				if msg != "" {
					fail(vcol, 1, `bind = [{ header = "native/lib.h", prefix = "lib_", out = "lib.vx" }]`, "%s", msg)
					continue
				}
				proj.CBinds = binds
				continue
			}
			list, ok := parseList(val)
			if !ok {
				fail(vcol, len(strings.SplitN(val, " ", 2)[0]), fmt.Sprintf(`%s = ["..."]`, key), "the value of '%s' must be a list of strings", key)
				continue
			}
			for _, item := range list {
				switch key {
				case "host":
					if item == "" || path.IsAbs(item) || strings.Contains(item, "\\") || strings.HasPrefix(path.Clean(item), "..") {
						fail(vcol, 1, "list files inside the project, relative to it, with /", "'%s' is outside the project", item)
					} else if ext := path.Ext(item); ext != ".c" && ext != ".m" {
						fail(vcol, 1, "list .c and Objective-C .m files", "'%s' isn't a C source file", item)
					}
				case "exports":
					if !cIdent.MatchString(item) {
						fail(vcol, 1, `name a C function or variable, e.g. "app_bridge_init"`, "'%s' isn't a C symbol name", item)
					}
				case "sources":
					if item == "" || path.IsAbs(item) || strings.Contains(item, "\\") || strings.HasPrefix(path.Clean(item), "..") {
						fail(vcol, 1, "list files inside the project, relative to it, with /", "'%s' is outside the project", item)
					} else if ext := path.Ext(item); ext != ".c" && ext != ".m" && ext != ".o" && ext != ".a" {
						fail(vcol, 1, "list .c and Objective-C .m files, or built .o and .a files", "'%s' isn't a C source file", item)
					}
				case "headers":
					if !strings.HasSuffix(item, ".h") || strings.Contains(item, "\\") || strings.ContainsAny(item, "\"<>") {
						fail(vcol, 1, `name a header such as "stdio.h" or "native/config.h"`, "'%s' isn't a C header", item)
					}
				case "frameworks":
					if !cLib.MatchString(item) {
						fail(vcol, 1, `name the framework without -framework, e.g. "Foundation"`, "'%s' isn't a framework name", item)
					}
				case "libs":
					if !cLib.MatchString(item) {
						fail(vcol, 1, `name the library without -l, e.g. "z" for libz`, "'%s' isn't a library name", item)
					}
				case "flags":
					if !cFlagAllowed(item) {
						fail(vcol, 1, "allowed are -D, -U, -O, -std=, warning -W flags, -f and -m options, and -I or -L folders inside the project", "flag '%s' isn't allowed", item)
					}
				}
			}
			switch key {
			case "sources":
				dst.CSources = list
			case "libs":
				dst.CLibs = list
			case "flags":
				dst.CFlags = list
			case "frameworks":
				dst.CFrameworks = list
			case "headers":
				dst.CHeaders = list
			case "host":
				dst.CHost = list
			case "exports":
				dst.CExports = list
			default:
				fail(col, len(key), "known keys are sources, host, libs, frameworks, flags, headers, exports, bind and thread-stack", "unknown key '%s' in [%s]", key, section)
			}
			continue
		}
		if len(val) < 2 || val[0] != '"' || val[len(val)-1] != '"' {
			fail(vcol, len(val), fmt.Sprintf("%s = \"...\"", key), "the value of '%s' must be a string in quotes", key)
			continue
		}
		s := val[1 : len(val)-1]
		if section == "deploy" {
			switch key {
			case "host":
				proj.Deploy.Host = s
			case "target":
				proj.Deploy.Target = s
			case "dir":
				proj.Deploy.Dir = s
			default:
				fail(col, len(key), "known keys are host, target and dir", "unknown key '%s' in [deploy]", key)
			}
			continue
		}
		switch key {
		case "name":
			if !ValidPackageName(s) {
				fail(vcol, len(val), "use letters, digits and _, not starting with a digit or being a keyword", "'%s' isn't a valid package name", s)
				continue
			}
			proj.Name = s
		case "version":
			name, build, hasBuild := strings.Cut(s, "+")
			n, err := strconv.Atoi(build)
			if hasBuild && (err != nil || n < 1 || n > MaxBuildNumber || build[0] == '+' || build[0] == '-') {
				fail(vcol, len(val), `write the app's build number after +, such as "1.2.0+7"`, "the build number in '%s' must be a whole number from 1 to %d", s, MaxBuildNumber)
				continue
			}
			if !hasBuild {
				n = 1
			}
			proj.Version, proj.VersionName, proj.BuildNumber = s, name, n
		case "vex":
			c, msg := parseVexConstraint(s)
			if msg != "" {
				fail(vcol, len(val), `write vex = ">=0.2.0", or a range such as ">=0.2.0 <0.4.0"`, "%s", msg)
				continue
			}
			c.File, c.Pos = f, f.PosOf(start+vcol-1)
			proj.Vex = c
		case "description", "repository", "license", "homepage":
		default:
			fail(col, len(key), "known keys are name, version, vex, owns, description, repository, license, homepage", "unknown key '%s' in [package]", key)
		}
	}
	errs = append(errs, proj.parseNative(f)...)
	return proj, errs
}

// Parses a list of strings such as `["a", "b"]`, allowing a trailing comma.
func parseList(val string) ([]string, bool) {
	if len(val) < 2 || val[0] != '[' || val[len(val)-1] != ']' {
		return nil, false
	}
	out := []string{}
	rest := strings.TrimSpace(val[1 : len(val)-1])
	for rest != "" {
		if rest[0] != '"' {
			return nil, false
		}
		var b strings.Builder
		i := 1
		for ; i < len(rest) && rest[i] != '"'; i++ {
			if rest[i] == '\\' && i+1 < len(rest) {
				i++
			}
			b.WriteByte(rest[i])
		}
		if i >= len(rest) {
			return nil, false
		}
		out = append(out, b.String())
		rest = strings.TrimSpace(rest[i+1:])
		if rest == "" {
			break
		}
		if rest[0] != ',' {
			return nil, false
		}
		rest = strings.TrimSpace(rest[1:])
	}
	return out, true
}

// Returns how many more `[` and `{` than `]` and `}` [s] has.
func depth(s string) int {
	n := 0
	for _, r := range s {
		switch r {
		case '[', '{':
			n++
		case ']', '}':
			n--
		}
	}
	return n
}

// Parses the `bind` entries of [c], a list of inline tables such as
// `[{ header = "lib.h", prefix = "lib_", out = "lib.vx" }]`, where prefix
// may also be a list. Returns a message saying what is wrong, or "".
func parseBinds(val string) ([]CBind, string) {
	const form = "the value of 'bind' must be a list of tables such as { header = \"lib.h\", out = \"lib.vx\" }"
	if len(val) < 2 || val[0] != '[' || val[len(val)-1] != ']' {
		return nil, form
	}
	var out []CBind
	rest := strings.TrimSpace(val[1 : len(val)-1])
	for rest != "" {
		if rest[0] != '{' {
			return nil, form
		}
		end := closing(rest)
		if end < 0 {
			return nil, form
		}
		b, msg := parseBind(strings.TrimSpace(rest[1:end]))
		if msg != "" {
			return nil, msg
		}
		out = append(out, b)
		rest = strings.TrimSpace(rest[end+1:])
		if rest == "" {
			break
		}
		if rest[0] != ',' {
			return nil, form
		}
		rest = strings.TrimSpace(rest[1:])
	}
	return out, ""
}

// Returns the index of the `}` closing the table [s] starts, or -1.
func closing(s string) int {
	in := false
	depth := 0
	for i := 0; i < len(s); i++ {
		switch {
		case in && s[i] == '\\':
			i++
		case s[i] == '"':
			in = !in
		case !in && s[i] == '{':
			depth++
		case !in && s[i] == '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

var cIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Parses the `release` table of a bind entry, such as
// `{ sqlite3 = "sqlite3_close" }`, whose keys and values are C names.
func parseRelease(s string) (map[string]string, string) {
	const msg = "release must be a table of C type names and their release functions, such as { sqlite3 = \"sqlite3_close\" }"
	out := map[string]string{}
	s = strings.TrimSpace(s)
	for s != "" {
		key, rest, ok := strings.Cut(s, "=")
		key = strings.Trim(strings.TrimSpace(key), `"`)
		rest = strings.TrimSpace(rest)
		val := firstString(rest)
		if !ok || !cIdent.MatchString(key) || len(val) < 2 || val[0] != '"' || val[len(val)-1] != '"' || !cIdent.MatchString(val[1:len(val)-1]) {
			return nil, msg
		}
		out[key] = val[1 : len(val)-1]
		rest = strings.TrimSpace(rest[len(val):])
		if rest != "" {
			if rest[0] != ',' {
				return nil, msg
			}
			rest = strings.TrimSpace(rest[1:])
		}
		s = rest
	}
	return out, ""
}

// Parses the inside of one `bind` table.
func parseBind(s string) (CBind, string) {
	var b CBind
	for s != "" {
		key, rest, ok := strings.Cut(s, "=")
		if !ok {
			return b, "expected key = value in a bind entry"
		}
		key, rest = strings.TrimSpace(key), strings.TrimSpace(rest)
		var vals []string
		if strings.HasPrefix(rest, "{") {
			end := closing(rest)
			if key != "release" || end < 0 {
				return b, fmt.Sprintf("the value of '%s' must be a string or a list of strings", key)
			}
			rel, msg := parseRelease(rest[1:end])
			if msg != "" {
				return b, msg
			}
			b.Release = rel
			rest = strings.TrimSpace(rest[end+1:])
			if rest != "" {
				if rest[0] != ',' {
					return b, "separate the keys of a bind entry with commas"
				}
				rest = strings.TrimSpace(rest[1:])
			}
			s = rest
			continue
		}
		if strings.HasPrefix(rest, "[") {
			end := strings.Index(stripQuotedKeep(rest), "]")
			if end < 0 {
				return b, "unterminated list in a bind entry"
			}
			list, ok := parseList(rest[:end+1])
			if !ok {
				return b, fmt.Sprintf("the value of '%s' must be a string or a list of strings", key)
			}
			vals, rest = list, rest[end+1:]
		} else {
			list, ok := parseList("[" + firstString(rest) + "]")
			if !ok || len(list) != 1 {
				return b, fmt.Sprintf("the value of '%s' must be a string in quotes", key)
			}
			vals, rest = list, rest[len(firstString(rest)):]
		}
		switch key {
		case "header":
			if len(vals) != 1 || !strings.HasSuffix(vals[0], ".h") || strings.Contains(vals[0], "\\") || strings.ContainsAny(vals[0], "\"<>") {
				return b, "the header of a bind entry must name a header such as \"native/lib.h\""
			}
			b.Header = vals[0]
		case "release":
			return b, "release must be a table of C type names and their release functions, such as { sqlite3 = \"sqlite3_close\" }"
		case "prefix":
			// "a_,B_" names two prefixes, as --prefix does.
			for _, v := range vals {
				for _, p := range strings.Split(v, ",") {
					if p = strings.TrimSpace(p); p != "" {
						b.Prefixes = append(b.Prefixes, p)
					}
				}
			}
		case "async":
			for _, v := range vals {
				fn, param, _ := strings.Cut(v, ".")
				if !cIdent.MatchString(fn) || param != "" && !cIdent.MatchString(param) {
					return b, "async must list C functions or function.param names, such as [\"download\", \"watch.onChange\"]"
				}
				b.Async = append(b.Async, v)
			}
		case "out":
			o := ""
			if len(vals) == 1 {
				o = vals[0]
			}
			if path.Ext(o) != ".vx" || path.IsAbs(o) || strings.Contains(o, "\\") || strings.HasPrefix(path.Clean(o), "..") {
				return b, "the out of a bind entry must be a .vx file inside the project, such as \"lib.vx\""
			}
			b.Out = o
		default:
			return b, fmt.Sprintf("unknown key '%s' in a bind entry; use header, prefix, out, release and async", key)
		}
		rest = strings.TrimSpace(rest)
		if rest != "" {
			if rest[0] != ',' {
				return b, "separate the keys of a bind entry with commas"
			}
			rest = strings.TrimSpace(rest[1:])
		}
		s = rest
	}
	if b.Header == "" || b.Out == "" {
		return b, "a bind entry needs a header and an out file"
	}
	return b, ""
}

// Returns the quoted string [s] starts with, quotes included, or [s]
// when it doesn't start with one.
func firstString(s string) string {
	if s == "" || s[0] != '"' {
		return s
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return s[:i+1]
		}
	}
	return s
}

var (
	tomlKey     = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*$`)
	sectionName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	tomlNumber  = regexp.MustCompile(`^[+-]?(0|[1-9](_?[0-9])*)(\.[0-9](_?[0-9])*)?([eE][+-]?[0-9](_?[0-9])*)?$`)
)

// Reports whether [s] is exactly one string in double quotes.
func validTOMLString(s string) bool {
	if len(s) < 2 || s[0] != '"' {
		return false
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return i == len(s)-1
		}
	}
	return false
}

// Reports whether [s] is a TOML value: a string in quotes, a number,
// true or false, a list of values, or an inline table of keys and
// values.
func validTOMLValue(s string) bool {
	s = strings.TrimSpace(s)
	switch {
	case s == "true", s == "false", tomlNumber.MatchString(s), validTOMLString(s):
		return true
	case len(s) < 2:
		return false
	case s[0] == '[' && s[len(s)-1] == ']':
		items, ok := splitTopLevel(s[1 : len(s)-1])
		if ok && items[len(items)-1] == "" {
			// A list may be empty or end with a comma.
			items = items[:len(items)-1]
		}
		for _, item := range items {
			if !validTOMLValue(item) {
				return false
			}
		}
		return ok
	case s[0] == '{' && s[len(s)-1] == '}':
		items, ok := splitTopLevel(s[1 : len(s)-1])
		if ok && len(items) == 1 && items[0] == "" {
			items = nil
		}
		for _, item := range items {
			key, val, found := strings.Cut(item, "=")
			key = strings.TrimSpace(key)
			if !found || !tomlKey.MatchString(key) && !validTOMLString(key) || !validTOMLValue(val) {
				return false
			}
		}
		return ok
	}
	return false
}

// Splits [s] at the commas outside quotes, lists and tables, trimming
// each part. Reports false when its quotes or brackets don't match.
func splitTopLevel(s string) ([]string, bool) {
	var parts []string
	var stack []byte
	in := false
	last := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case in && c == '\\':
			i++
		case c == '"':
			in = !in
		case in:
		case c == '[' || c == '{':
			stack = append(stack, c)
		case c == ']' || c == '}':
			open := byte('[')
			if c == '}' {
				open = '{'
			}
			if len(stack) == 0 || stack[len(stack)-1] != open {
				return nil, false
			}
			stack = stack[:len(stack)-1]
		case c == ',' && len(stack) == 0:
			parts = append(parts, strings.TrimSpace(s[last:i]))
			last = i + 1
		}
	}
	if in || len(stack) > 0 {
		return nil, false
	}
	return append(parts, strings.TrimSpace(s[last:])), true
}

// Returns [s] with the text inside quotes replaced by spaces, so indexes
// still match.
func stripQuotedKeep(s string) string {
	b := []byte(s)
	in := false
	for i := 0; i < len(b); i++ {
		switch {
		case in && b[i] == '\\':
			b[i] = ' '
			if i+1 < len(b) {
				i++
				b[i] = ' '
			}
		case b[i] == '"':
			in = !in
		case in:
			b[i] = ' '
		}
	}
	return string(b)
}

// Returns [s] without the text inside quotes.
func stripQuoted(s string) string {
	var b strings.Builder
	in := false
	for i := 0; i < len(s); i++ {
		switch {
		case in && s[i] == '\\':
			i++
		case s[i] == '"':
			in = !in
		case !in:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// Returns [line] without a trailing `#` comment outside quotes.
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

// Reports whether [s] can be a package name: letters, digits and _, not
// starting with a digit or being a keyword.
func ValidPackageName(s string) bool {
	return validName.MatchString(s) && !lexer.IsKeyword(s)
}
