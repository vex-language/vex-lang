package extensions

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The suffix a template's files carry so that its own package.toml and
// `.vx` files aren't read as a project; it is dropped when copied.
const TemplateSuffix = ".tmpl"

// Returns the package name [name] in title case with spaces, such as
// "My Notes" for my_notes, for `{{Name}}`.
func TitleName(name string) string {
	var words []string
	for _, w := range strings.Split(name, "_") {
		if w == "" {
			continue
		}
		r, size := utf8.DecodeRuneInString(w)
		words = append(words, string(unicode.ToUpper(r))+w[size:])
	}
	return strings.Join(words, " ")
}

// Returns the values a project made from [t] substitutes: `name` and
// `Name` for the package [name], and each param from [given] or its
// default. Fails naming a param that has no default and isn't given, or a
// given one the template doesn't declare.
func (t *Template) Values(name string, given map[string]string) (map[string]string, error) {
	vals := map[string]string{"name": name, "Name": TitleName(name)}
	for key := range given {
		if !t.hasParam(key) {
			return nil, fmt.Errorf("the template '%s' has no --%s", t.Name, key)
		}
	}
	for i := range t.Params {
		p := &t.Params[i]
		v, ok := given[p.Name]
		switch {
		case ok:
		case p.HasDefault:
			v = Substitute(p.Default, vals)
		default:
			return nil, fmt.Errorf("the template '%s' needs --%s <value>: %s", t.Name, p.Name, p.Help)
		}
		if why := badValue(v); why != "" {
			return nil, fmt.Errorf("--%s %q can't be used: %s", p.Name, v, why)
		}
		if p.Pattern != "" {
			if p.re == nil && p.compile() != nil {
				return nil, fmt.Errorf("the pattern of the param '%s' isn't a regular expression", p.Name)
			}
			if !p.re.MatchString(v) {
				return nil, fmt.Errorf("--%s %q doesn't have the form the template '%s' needs: %s", p.Name, v, t.Name, p.Help)
			}
		}
		vals[p.Name] = v
	}
	return vals, nil
}

// Returns why [v] can't be a param value, or "": it goes into file names
// and into source files of several languages, so it can't hold folder
// separators, `..`, quotes, characters that start interpolation or markup,
// `{{`, or control characters.
func badValue(v string) string {
	switch {
	case v == "":
		return "it is empty"
	case strings.ContainsAny(v, `/\`):
		return "it holds a folder separator"
	case strings.Contains(v, ".."):
		return "it holds .."
	case strings.Contains(v, "{{"):
		return "it holds {{"
	case strings.ContainsAny(v, "\"'`$<>&"):
		return "it holds a quote or one of $ < > &"
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return "it holds a control character"
		}
	}
	return ""
}

func (t *Template) hasParam(name string) bool {
	for _, p := range t.Params {
		if p.Name == name {
			return true
		}
	}
	return false
}

// Returns [s] with each `{{key}}` whose key is in [vals] replaced by its
// value. Other braces are left as they are.
func Substitute(s string, vals map[string]string) string {
	if !strings.Contains(s, "{{") {
		return s
	}
	var b strings.Builder
	for {
		i := strings.Index(s, "{{")
		if i < 0 {
			break
		}
		j := strings.Index(s[i+2:], "}}")
		if j < 0 {
			break
		}
		key := s[i+2 : i+2+j]
		v, ok := vals[key]
		if !ok {
			b.WriteString(s[:i+2])
			s = s[i+2:]
			continue
		}
		b.WriteString(s[:i])
		b.WriteString(v)
		s = s[i+2+j+2:]
	}
	b.WriteString(s)
	return b.String()
}

// Copies the folder of template [t] of extension [e] into the folder
// [dst], which must exist. Names and text files get [vals] substituted,
// and files lose the [TemplateSuffix]; other files are copied as they
// are, keeping their permissions.
func (e *Extension) Copy(t *Template, dst string, vals map[string]string) error {
	src := filepath.Join(e.Dir, filepath.FromSlash(t.Path))
	// The folder may be a symbolic link, which WalkDir wouldn't enter.
	if real, err := filepath.EvalSymlinks(src); err == nil {
		src = real
	}
	if info, err := os.Stat(src); err != nil || !info.IsDir() {
		return fmt.Errorf("the template '%s' of the extension %s has no folder %s", t.Name, e.Name, src)
	}
	files := 0
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if rel == "." {
			return nil
		}
		out := filepath.Join(dst, Substitute(strings.TrimSuffix(rel, TemplateSuffix), vals))
		if r, err := filepath.Rel(dst, out); err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || r == "." {
			return fmt.Errorf("the template '%s' would write %s, outside the new project", t.Name, out)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(out, 0o755)
		case !info.Mode().IsRegular():
			return fmt.Errorf("the template '%s' of the extension %s holds %s, which isn't a file or folder", t.Name, e.Name, p)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if utf8.Valid(data) && !bytes.ContainsRune(data, 0) {
			data = []byte(Substitute(string(data), vals))
		}
		if _, err := os.Stat(out); err == nil {
			return fmt.Errorf("the template '%s' writes %s twice; rename one of its files", t.Name, out)
		}
		files++
		return os.WriteFile(out, data, info.Mode().Perm()|0o200)
	})
	if err == nil && files == 0 {
		err = fmt.Errorf("the template '%s' of the extension %s has no files in %s", t.Name, e.Name, src)
	}
	return err
}
