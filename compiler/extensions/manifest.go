package extensions

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// Parses the manifest [src] read from [file], checking it against the
// names in [reserved]. Returns nil and the problems when it can't be used.
func Parse(file, src string, reserved Reserved) (*Extension, []error) {
	e := &Extension{Dir: filepath.Dir(file)}
	var errs []error
	fail := func(line int, format string, args ...any) {
		errs = append(errs, fmt.Errorf("%s:%d: %s", file, line, fmt.Sprintf(format, args...)))
	}
	// The table the next keys belong to, and the item of an array table.
	table := ""
	var command *Command
	var template *Template
	var param *Param
	var check *Check
	seenKeys := map[string]int{}
	seenTables := map[string]bool{}
	item := 0
	for i, raw := range strings.Split(src, "\n") {
		n := i + 1
		line := strings.TrimSpace(stripComment(strings.TrimSuffix(raw, "\r")))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[[") {
			if !strings.HasSuffix(line, "]]") {
				fail(n, "close the table header with ]]")
				continue
			}
			table = strings.TrimSpace(line[2 : len(line)-2])
			item++
			switch table {
			case "command":
				e.Commands = append(e.Commands, Command{})
				command = &e.Commands[len(e.Commands)-1]
				command.line = n
			case "template":
				template = &Template{line: n}
				e.Templates = append(e.Templates, template)
			case "template.param":
				if template == nil {
					fail(n, "[[template.param]] must follow the [[template]] it belongs to")
					table = ""
					continue
				}
				template.Params = append(template.Params, Param{})
				param = &template.Params[len(template.Params)-1]
				param.line = n
			case "doctor":
				e.Checks = append(e.Checks, Check{})
				check = &e.Checks[len(e.Checks)-1]
				check.line = n
			default:
				fail(n, "unknown table [[%s]]; an extension has [[command]], [[template]], [[template.param]] and [[doctor]]", table)
				table = ""
			}
			continue
		}
		if strings.HasPrefix(line, "[") {
			if !strings.HasSuffix(line, "]") {
				fail(n, "close the table header with ]")
				continue
			}
			table = strings.TrimSpace(line[1 : len(line)-1])
			switch table {
			case "extension", "project", "packages", "hooks":
				if seenTables[table] {
					fail(n, "[%s] is already given above", table)
				}
				seenTables[table] = true
				if table == "project" {
					e.Claim = &Claim{}
				}
			default:
				fail(n, "unknown table [%s]; an extension has [extension], [project], [packages] and [hooks]", table)
				table = ""
			}
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			fail(n, `expected key = "value"`)
			continue
		}
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		if table == "" {
			if len(errs) == 0 {
				fail(n, "'%s' must be inside a table, such as [extension]", key)
			}
			continue
		}
		where := table
		if table == "command" || table == "template" || table == "template.param" || table == "doctor" {
			where = fmt.Sprintf("%s#%d", table, item)
		}
		if prev, ok := seenKeys[where+"."+key]; ok {
			fail(n, "'%s' is already set on line %d", key, prev)
			continue
		}
		seenKeys[where+"."+key] = n
		if table == "project" && (key == "commands" || key == "tables") {
			list, ok := parseList(val)
			if !ok {
				example := `["run", "build"]`
				if key == "tables" {
					example = `["app", "module"]`
				}
				fail(n, "'%s' must be a list of strings, such as %s", key, example)
				continue
			}
			if key == "tables" {
				e.Claim.Tables = list
			} else {
				e.Claim.Commands = list
			}
			continue
		}
		if table == "hooks" {
			if key != "after-get" {
				fail(n, "unknown key '%s' in [hooks]; the hook is after-get", key)
				continue
			}
			if val != "true" && val != "false" {
				fail(n, "the value of '%s' must be true or false", key)
				continue
			}
			e.Hooks.AfterGet = val == "true"
			continue
		}
		if table == "project" && key == "table" {
			fail(n, `[project] names its tables in a list: tables = [%s]`, val)
			continue
		}
		s, ok := parseString(val)
		if !ok {
			fail(n, "the value of '%s' must be a string in double quotes", key)
			continue
		}
		var dst *string
		switch table {
		case "extension":
			dst = map[string]*string{"name": &e.Name, "version": &e.Version, "vex": &e.Vex, "description": &e.Description, "exec": &e.Exec}[key]
		case "command":
			dst = map[string]*string{"name": &command.Name, "summary": &command.Summary}[key]
		case "template":
			dst = map[string]*string{"name": &template.Name, "summary": &template.Summary, "path": &template.Path, "flag": &template.Flag}[key]
		case "template.param":
			if key == "default" {
				param.HasDefault = true
			}
			dst = map[string]*string{"name": &param.Name, "default": &param.Default, "help": &param.Help, "pattern": &param.Pattern}[key]
		case "doctor":
			dst = map[string]*string{"id": &check.ID, "title": &check.Title}[key]
		case "packages":
			if !validPkg.MatchString(key) {
				fail(n, "'%s' isn't a package name; use letters, digits and _", key)
				continue
			}
			if !validPath(s) {
				fail(n, "the folder of package '%s' must be a path inside the extension, written with /", key)
				continue
			}
			e.Packages = append(e.Packages, Package{Name: key, Dir: filepath.Join(e.Dir, filepath.FromSlash(s))})
			continue
		}
		if dst == nil {
			fail(n, "unknown key '%s' in [%s]", key, table)
			continue
		}
		*dst = s
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return e, e.check(file, reserved)
}

// Checks the values of a parsed manifest.
func (e *Extension) check(file string, reserved Reserved) []error {
	var errs []error
	fail := func(line int, format string, args ...any) {
		if line > 0 {
			errs = append(errs, fmt.Errorf("%s:%d: %s", file, line, fmt.Sprintf(format, args...)))
		} else {
			errs = append(errs, fmt.Errorf("%s: %s", file, fmt.Sprintf(format, args...)))
		}
	}
	for _, k := range []struct{ key, val string }{{"name", e.Name}, {"version", e.Version}, {"vex", e.Vex}, {"exec", e.Exec}} {
		if k.val == "" {
			fail(0, "[extension] needs '%s'", k.key)
		}
	}
	if e.Name != "" && !validName.MatchString(e.Name) {
		fail(0, "'%s' isn't a valid extension name; use lowercase letters, digits and -", e.Name)
	}
	if e.Exec != "" && !validPath(e.Exec) {
		fail(0, "exec must be a path inside the extension, written with /")
	}
	seen := map[string]int{}
	for i := range e.Commands {
		c := &e.Commands[i]
		line := c.line
		switch {
		case !validName.MatchString(c.Name):
			fail(line, "the command '%s' needs a name of lowercase letters, digits and -", c.Name)
		case slices.Contains(reserved.Commands, c.Name):
			fail(line, "the command '%s' is built into vex and can't be replaced", c.Name)
		case seen[c.Name] > 0:
			fail(line, "the command '%s' is already added on line %d", c.Name, seen[c.Name])
		default:
			seen[c.Name] = line
		}
	}
	if c := e.Claim; c != nil {
		if len(c.Tables) == 0 {
			fail(0, "[project] needs 'tables', the tables of package.toml that mark the projects it claims, such as [\"%s\"]", ClaimTable)
		}
		claimed := map[string]bool{}
		for _, t := range c.Tables {
			switch {
			case !validTable.MatchString(t):
				fail(0, "[project] can't claim the table '%s'; name a top-level table of lowercase letters, digits, _ and -, which claims its tables such as [%s.ios] too", t, t)
			case t != ClaimTable && slices.Contains(reserved.Tables, t):
				fail(0, "[project] can't claim the table [%s], which vex reads itself", t)
			case claimed[t]:
				fail(0, "[project] claims the table [%s] twice", t)
			}
			claimed[t] = true
		}
		if len(c.Commands) == 0 {
			fail(0, "[project] needs 'commands', the built-in commands it takes over, from %s", strings.Join(ClaimableCommands, ", "))
		}
		for _, cmd := range c.Commands {
			if !slices.Contains(ClaimableCommands, cmd) {
				fail(0, "[project] can't take over '%s'; it can take %s", cmd, strings.Join(ClaimableCommands, ", "))
			}
		}
	}
	templates := map[string]int{}
	for _, t := range e.Templates {
		line := t.line
		if !validName.MatchString(t.Name) {
			fail(line, "the template '%s' needs a name of lowercase letters, digits and -", t.Name)
		} else if templates[t.Name] > 0 {
			fail(line, "the template '%s' is already given on line %d", t.Name, templates[t.Name])
		}
		templates[t.Name] = line
		if !validPath(t.Path) {
			fail(line, "the template '%s' needs 'path', its folder inside the extension, written with /", t.Name)
		}
		if t.Flag != "" {
			if !validName.MatchString(t.Flag) {
				fail(line, "the flag '%s' needs lowercase letters, digits and -", t.Flag)
			} else if slices.Contains(reserved.NewFlags, t.Flag) {
				fail(line, "the flag --%s of the template '%s' is a built-in flag of vex new", t.Flag, t.Name)
			}
		}
		params := map[string]bool{}
		for i := range t.Params {
			p := &t.Params[i]
			pline := p.line
			switch {
			case p.Pattern != "" && p.compile() != nil:
				fail(pline, "the pattern of the param '%s' isn't a regular expression: %v", p.Name, p.compile())
			case !validName.MatchString(p.Name):
				fail(pline, "the param '%s' needs a name of lowercase letters, digits and -", p.Name)
			case p.Name == "name":
				fail(pline, "the param 'name' is the project's name, which vex new sets")
			case slices.Contains(reserved.NewFlags, p.Name):
				fail(pline, "the param '%s' of the template '%s' is a built-in flag of vex new", p.Name, t.Name)
			case params[p.Name]:
				fail(pline, "the param '%s' is already given", p.Name)
			}
			params[p.Name] = true
		}
	}
	for _, t := range e.Templates {
		for _, p := range t.Params {
			for _, o := range e.Templates {
				if o.Flag != "" && o.Flag == p.Name {
					fail(t.line, "the param '%s' of the template '%s' is the flag of the template '%s'", p.Name, t.Name, o.Name)
				}
			}
		}
	}
	checks := map[string]bool{}
	for i := range e.Checks {
		c := &e.Checks[i]
		if !validName.MatchString(c.ID) {
			fail(c.line, "the doctor check '%s' needs an id of lowercase letters, digits and -", c.ID)
		} else if checks[c.ID] {
			fail(c.line, "the doctor check '%s' is already given", c.ID)
		}
		checks[c.ID] = true
		if c.Title == "" {
			c.Title = c.ID
		}
	}
	sort.SliceStable(e.Packages, func(i, j int) bool { return e.Packages[i].Name < e.Packages[j].Name })
	for i := 1; i < len(e.Packages); i++ {
		if e.Packages[i].Name == e.Packages[i-1].Name {
			fail(0, "package '%s' is given twice", e.Packages[i].Name)
		}
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// Reports whether [p] is a relative path with / that stays inside its
// folder.
func validPath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || strings.Contains(p, ":") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// Parses a string in double quotes with backslash escapes.
func parseString(s string) (string, bool) {
	v, rest, ok := cutString(s)
	return v, ok && strings.TrimSpace(rest) == ""
}

// Splits the quoted string at the start of [s] from the text after it.
func cutString(s string) (val, rest string, ok bool) {
	if !strings.HasPrefix(s, `"`) {
		return "", "", false
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			if i+1 >= len(s) {
				return "", "", false
			}
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(s[i])
			}
		case '"':
			return b.String(), s[i+1:], true
		default:
			b.WriteByte(s[i])
		}
	}
	return "", "", false
}

// Parses a list of strings such as `["a", "b"]`.
func parseList(s string) ([]string, bool) {
	if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
		return nil, false
	}
	var out []string
	rest := strings.TrimSpace(s[1 : len(s)-1])
	for rest != "" {
		v, after, ok := cutString(rest)
		if !ok {
			return nil, false
		}
		out = append(out, v)
		rest = strings.TrimSpace(after)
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
