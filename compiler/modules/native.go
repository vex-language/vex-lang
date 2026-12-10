package modules

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/diag"
)

// The native code and libraries a package adds to the iOS and Android
// apps that use it, from its [native.ios] and [native.android] sections.
// vex checks them and passes them on to the app framework's tools.
type Native struct {
	IOS     *NativeIOS     `json:"ios,omitempty"`
	Android *NativeAndroid `json:"android,omitempty"`
}

// The [native.ios] section of a package.
type NativeIOS struct {
	// The Swift packages the native code uses, each at one exact version.
	SwiftPackages []SwiftPackage `json:"swift-packages,omitempty"`

	// Globs of Swift, Objective-C and header files, or folders holding
	// them, relative to the package.
	Sources []string `json:"sources,omitempty"`

	// The system frameworks to link, such as "CoreLocation".
	Frameworks []string `json:"frameworks,omitempty"`

	// Keys merged into the app's Info.plist, with their values as JSON.
	InfoPlist map[string]any `json:"info-plist,omitempty"`

	// The Objective-C or Swift function the app calls at launch.
	Register string `json:"register,omitempty"`

	// The placeholders the Info.plist values use, set as Android's are.
	Placeholders map[string]string `json:"placeholders,omitempty"`

	// The oldest iOS the native code runs on, such as "16.0".
	MinIOS string `json:"min-ios,omitempty"`

	// The notice files of the native code, relative to the package.
	Licenses []string `json:"licenses,omitempty"`

	// The environment variables that replace keys of the sections the
	// package owns, by variable name, such as
	// "GOOGLE_MAPS_IOS_KEY": "google_maps.ios-key".
	Env map[string]string `json:"env,omitempty"`
}

// A Swift package that native iOS code depends on.
type SwiftPackage struct {
	URL      string   `json:"url"`
	Version  string   `json:"version"`
	Products []string `json:"products"`
}

// The [native.android] section of a package.
type NativeAndroid struct {
	// The Maven libraries the native code uses, each at one exact version.
	Dependencies []MavenDependency `json:"dependencies,omitempty"`

	// Globs of Kotlin and Java files, or folders holding them, relative to
	// the package.
	Sources []string `json:"sources,omitempty"`

	// What the package adds to the app's AndroidManifest.xml.
	Manifest *AndroidManifest `json:"manifest,omitempty"`

	// The manifest placeholders the package's meta-data uses, each set from
	// a key of a section the package owns, as "section.key", or from an
	// environment variable, as "$NAME".
	Placeholders map[string]string `json:"placeholders,omitempty"`

	// The R8 keep rule files, relative to the package.
	Proguard []string `json:"proguard,omitempty"`

	// The Kotlin factory class the app calls at launch.
	Register string `json:"register,omitempty"`

	// The oldest Android SDK level the native code runs on.
	MinSDK int `json:"min-sdk,omitempty"`

	Licenses []string          `json:"licenses,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
}

// A Maven library that native Android code depends on.
type MavenDependency struct {
	// The library's "group:artifact", such as
	// "com.google.android.gms:play-services-maps".
	Coordinate string `json:"coordinate"`
	Version    string `json:"version"`
}

// The entries a package adds to the app's AndroidManifest.xml.
type AndroidManifest struct {
	Permissions []string          `json:"permissions,omitempty"`
	Features    []string          `json:"features,omitempty"`
	MetaData    map[string]string `json:"meta-data,omitempty"`
}

// The sections of a project file that hold native code, each with the
// keys whose values are tables and may be written as sections of their
// own.
var nativeSections = map[string]bool{
	"native.ios":                        true,
	"native.ios.info-plist":             true,
	"native.ios.env":                    true,
	"native.ios.placeholders":           true,
	"native.android":                    true,
	"native.android.manifest":           true,
	"native.android.manifest.meta-data": true,
	"native.android.placeholders":       true,
	"native.android.env":                true,
}

// A `key = value` line of a native section, kept until the whole file is
// read.
type nativeEntry struct {
	section, key, val string

	// The offsets of the key and the value in the file, and the end of
	// the value's last line. An entry with no key marks a section header.
	keyAt, valAt, end int
}

// A value of a native section and where it is written.
type nativeValue struct {
	text    string
	at, end int

	// Set for a table written as a section of its own, with its keys.
	sub    bool
	fields []nativeField
}

// A key of a native table and its value.
type nativeField struct {
	key string
	at  int
	val nativeValue
}

// Returns the field [key] of the table [v], or nil.
func (v *nativeValue) field(key string) *nativeField {
	for i := range v.fields {
		if v.fields[i].key == key {
			return &v.fields[i]
		}
	}
	return nil
}

// Checks the native sections of one project file.
type nativeChecker struct {
	f    *diag.File
	errs diag.List

	// The sections the package owns, which env and placeholders may name.
	owns []string

	// The placeholders the Info.plist values and the manifest's meta-data
	// use, with where.
	used []nativeUse
}

// A `${name}` placeholder in a value of [platform]'s section.
type nativeUse struct {
	platform, name string
	at             int
}

var (
	semverExact   = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)
	mavenExact    = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._-]*$`)
	mavenCoord    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*:[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
	dottedName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z0-9_]+)*$`)
	kotlinClass   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)
	envName       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	productName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	plistKey      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	placeholderIn = regexp.MustCompile(`\$\{([^}]*)\}`)
)

// Builds [Project.Native] from the native sections read from [f],
// returning the problems found.
func (p *Project) parseNative(f *diag.File) diag.List {
	if len(p.native) == 0 {
		return nil
	}
	c := &nativeChecker{f: f, owns: p.Owns}
	roots := map[string]*nativeValue{}
	for _, e := range p.native {
		parts := strings.Split(e.section, ".")[1:]
		root := roots[parts[0]]
		if root == nil {
			root = &nativeValue{sub: true, at: e.keyAt}
			roots[parts[0]] = root
		}
		node := root
		ok := true
		for _, name := range parts[1:] {
			fd := node.field(name)
			if fd == nil {
				node.fields = append(node.fields, nativeField{key: name, at: e.keyAt, val: nativeValue{sub: true, at: e.keyAt}})
				fd = &node.fields[len(node.fields)-1]
			} else if !fd.val.sub {
				c.fail(e.keyAt, len(e.section), "write the table either inline or as a section, not both", "'%s' is already set on line %d", name, f.PosOf(fd.at).Line)
				ok = false
				break
			}
			node = &fd.val
		}
		if !ok || e.key == "" {
			continue
		}
		if fd := node.field(e.key); fd != nil {
			c.fail(e.keyAt, len(e.key), "write the table either inline or as a section, not both", "'%s' is already set on line %d", e.key, f.PosOf(fd.at).Line)
			continue
		}
		node.fields = append(node.fields, nativeField{key: e.key, at: e.keyAt, val: nativeValue{text: e.val, at: e.valAt, end: e.end}})
	}
	p.Native = &Native{}
	placeholders := map[string]map[string]string{}
	if r := roots["ios"]; r != nil {
		p.Native.IOS = c.ios(r)
		placeholders["ios"] = p.Native.IOS.Placeholders
	}
	if r := roots["android"]; r != nil {
		p.Native.Android = c.android(r)
		placeholders["android"] = p.Native.Android.Placeholders
	}
	for _, u := range c.used {
		if _, ok := placeholders[u.platform][u.name]; !ok {
			c.fail(u.at, len(u.name)+3, fmt.Sprintf("declare it in [native.%s.placeholders], such as %s = \"section.key\"", u.platform, u.name), "the placeholder '%s' isn't declared", u.name)
		}
	}
	return c.errs
}

// Adds an error at offset [at] of the file.
func (c *nativeChecker) fail(at, length int, hint, format string, args ...any) {
	c.errs = append(c.errs, diag.Diagnostic{File: c.f, Pos: c.f.PosOf(at), Len: max(length, 1),
		Message: fmt.Sprintf(format, args...), Hint: hint})
}

// Adds the error for a key [fd] that table [table] doesn't have.
func (c *nativeChecker) unknown(fd nativeField, table string, known string) {
	c.fail(fd.at, len(fd.key), "known keys are "+known, "unknown key '%s' in [%s]", fd.key, table)
}

// Returns the offset of [needle] in the text of [v] at or after
// [*cursor], moving the cursor past it, or the value's start when it
// can't be found.
func (c *nativeChecker) locate(v nativeValue, cursor *int, needle string) int {
	end := min(v.end, len(c.f.Src))
	if *cursor < v.at {
		*cursor = v.at
	}
	if *cursor >= end {
		return v.at
	}
	i := strings.Index(c.f.Src[*cursor:end], needle)
	if i < 0 {
		return v.at
	}
	at := *cursor + i
	*cursor = at + len(needle)
	return at
}

// Returns the fields of the table [v], written inline or as a section.
func (c *nativeChecker) fields(v nativeValue, key, example string) ([]nativeField, bool) {
	if v.sub {
		return v.fields, true
	}
	s := strings.TrimSpace(v.text)
	if len(s) < 2 || s[0] != '{' || s[len(s)-1] != '}' {
		c.fail(v.at, len(firstWord(v.text)), example, "the value of '%s' must be a table", key)
		return nil, false
	}
	items, _ := splitTopLevel(s[1 : len(s)-1])
	var out []nativeField
	cursor := v.at + 1
	for _, item := range items {
		if item == "" {
			continue
		}
		k, val, _ := strings.Cut(item, "=")
		k, val = strings.TrimSpace(k), strings.TrimSpace(val)
		at := c.locate(v, &cursor, k)
		vat := c.locate(v, &cursor, val)
		name := TOMLKey(k)
		if slices.ContainsFunc(out, func(f nativeField) bool { return f.key == name }) {
			c.fail(at, len(k), "", "'%s' is given twice in '%s'", name, key)
			continue
		}
		out = append(out, nativeField{key: name, at: at, val: nativeValue{text: val, at: vat, end: vat + len(val)}})
	}
	return out, true
}

// Returns the items of the list [v].
func (c *nativeChecker) items(v nativeValue, key, example string) ([]nativeValue, bool) {
	s := strings.TrimSpace(v.text)
	if v.sub || len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		c.fail(v.at, len(firstWord(v.text)), example, "the value of '%s' must be a list", key)
		return nil, false
	}
	items, _ := splitTopLevel(s[1 : len(s)-1])
	var out []nativeValue
	cursor := v.at + 1
	for _, item := range items {
		if item == "" {
			continue
		}
		at := c.locate(v, &cursor, item)
		out = append(out, nativeValue{text: item, at: at, end: at + len(item)})
	}
	return out, true
}

// Returns the string [v], or reports that it isn't one.
func (c *nativeChecker) str(v nativeValue, key string) (string, bool) {
	if v.sub || !validTOMLString(v.text) {
		c.fail(v.at, len(firstWord(v.text)), fmt.Sprintf(`%s = "..."`, key), "the value of '%s' must be a string in quotes", key)
		return "", false
	}
	return tomlString(v.text), true
}

// Returns the list of strings [v], each checked by [check], which
// returns why an item is wrong or "".
func (c *nativeChecker) strs(v nativeValue, key string, check func(string) (msg, hint string)) []string {
	items, ok := c.items(v, key, fmt.Sprintf(`%s = ["..."]`, key))
	if !ok {
		return nil
	}
	var out []string
	for _, it := range items {
		if !validTOMLString(it.text) {
			c.fail(it.at, len(firstWord(it.text)), fmt.Sprintf(`%s = ["..."]`, key), "the items of '%s' must be strings in quotes", key)
			continue
		}
		s := tomlString(it.text)
		if msg, hint := check(s); msg != "" {
			c.fail(it.at, len(it.text), hint, "%s", msg)
			continue
		}
		if slices.Contains(out, s) {
			c.fail(it.at, len(it.text), "", "'%s' is listed twice in '%s'", s, key)
			continue
		}
		out = append(out, s)
	}
	return out
}

// Returns why the glob [g] of source files with one of the extensions
// [exts] is wrong, or "".
func checkGlob(exts ...string) func(string) (string, string) {
	return func(g string) (string, string) {
		if msg, hint := checkPackagePath(g); msg != "" {
			return msg, hint
		}
		if _, err := path.Match(g, ""); err != nil {
			return fmt.Sprintf("'%s' isn't a valid glob", g), "use *, ? and [...] in a path written with /, such as \"platform/ios/*.swift\""
		}
		ext := path.Ext(path.Base(g))
		if ext != "" && !strings.ContainsAny(ext, "*?[") && !slices.Contains(exts, ext) {
			return fmt.Sprintf("'%s' isn't a %s file", g, strings.Join(exts, ", ")), "name the source files, or a folder holding them"
		}
		return "", ""
	}
}

// Returns why [p] isn't a path inside the package, or "".
func checkPackagePath(p string) (string, string) {
	const hint = "write a path inside the package, relative to it, with /"
	if p == "" || path.IsAbs(p) || strings.Contains(p, "\\") || strings.Contains(p, ":") {
		return fmt.Sprintf("'%s' is outside the package", p), hint
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return fmt.Sprintf("'%s' is outside the package", p), hint
		}
	}
	return "", ""
}

// Returns why [p] isn't a file inside the package, or "".
func checkFile(p string) (string, string) {
	if msg, hint := checkPackagePath(p); msg != "" {
		return msg, hint
	}
	if strings.ContainsAny(p, "*?[") {
		return fmt.Sprintf("'%s' must name one file, not a glob", p), "list each file"
	}
	return "", ""
}

// Returns why [v] isn't one exact version, or "". Swift packages take
// semantic versions, Maven libraries any version without a range.
func exactVersion(v string, swift bool) string {
	switch {
	case v == "":
		return "the version is empty"
	case strings.HasPrefix(v, "^"), strings.HasPrefix(v, "~"):
		return fmt.Sprintf("'%s' is a range; native versions are exact, such as \"%s\"", v, strings.TrimLeft(v, "^~=> "))
	case strings.ContainsAny(v, "<>=*,[]() |"), strings.Contains(v, ".."), strings.HasSuffix(v, ".x"):
		return fmt.Sprintf("'%s' is a range; native versions are exact, such as \"1.2.0\"", v)
	case swift && !semverExact.MatchString(v):
		return fmt.Sprintf("'%s' isn't an exact version; Swift packages take major.minor.patch, such as \"10.4.0\"", v)
	case !swift && (strings.Contains(v, "+") || strings.HasPrefix(strings.ToLower(v), "latest") || v == "RELEASE"):
		return fmt.Sprintf("'%s' is a dynamic version; native versions are exact, such as \"19.2.0\"", v)
	case !swift && !mavenExact.MatchString(v):
		return fmt.Sprintf("'%s' isn't a version", v)
	}
	return ""
}

// Reports whether [s] is a URL a Swift package can be fetched from.
func validPackageURL(s string) bool {
	if strings.ContainsAny(s, " \t") {
		return false
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "https", "http", "ssh", "git":
		return u.Host != ""
	case "file":
		return u.Path != ""
	}
	return false
}

// Returns the first word of [s], for underlining.
func firstWord(s string) string {
	return strings.SplitN(strings.TrimSpace(s), " ", 2)[0]
}

func (c *nativeChecker) ios(v *nativeValue) *NativeIOS {
	const known = "swift-packages, sources, frameworks, info-plist, placeholders, register, min-ios, licenses and env"
	out := &NativeIOS{}
	for _, fd := range v.fields {
		switch fd.key {
		case "swift-packages":
			out.SwiftPackages = c.swiftPackages(fd.val)
		case "sources":
			out.Sources = c.strs(fd.val, fd.key, checkGlob(".swift", ".m", ".h"))
		case "frameworks":
			out.Frameworks = c.strs(fd.val, fd.key, func(s string) (string, string) {
				if !cLib.MatchString(s) {
					return fmt.Sprintf("'%s' isn't a framework name", s), `name the framework without -framework, e.g. "CoreLocation"`
				}
				return "", ""
			})
		case "info-plist":
			fields, ok := c.fields(fd.val, fd.key, `info-plist = { NSLocationWhenInUseUsageDescription = "Shows where you are" }`)
			if !ok {
				continue
			}
			out.InfoPlist = map[string]any{}
			for _, k := range fields {
				if !plistKey.MatchString(k.key) {
					c.fail(k.at, len(k.key), "use a key such as NSCameraUsageDescription", "'%s' isn't an Info.plist key", k.key)
					continue
				}
				if k.val.sub {
					c.fail(k.at, len(k.key), "", "the value of '%s' must be a string, number, boolean, list or inline table", k.key)
					continue
				}
				out.InfoPlist[k.key] = TOMLValue(k.val.text)
				c.usePlaceholders("ios", k.val, out.InfoPlist[k.key])
			}
		case "placeholders":
			out.Placeholders = c.placeholders(fd)
		case "register":
			if s, ok := c.str(fd.val, fd.key); ok {
				if !cIdent.MatchString(s) {
					c.fail(fd.val.at, len(fd.val.text), `name an Objective-C or @_cdecl Swift function, such as "VXMapsRegister"`, "'%s' isn't a function name", s)
				} else {
					out.Register = s
				}
			}
		case "min-ios":
			if s, ok := c.str(fd.val, fd.key); ok {
				if cc.ParseMinOS(s) != nil {
					c.fail(fd.val.at, len(fd.val.text), `min-ios = "16.0"`, "'%s' isn't an iOS version", s)
				} else {
					out.MinIOS = s
				}
			}
		case "licenses":
			out.Licenses = c.strs(fd.val, fd.key, checkFile)
		case "env":
			out.Env = c.env(fd)
		default:
			c.unknown(fd, "native.ios", known)
		}
	}
	return out
}

func (c *nativeChecker) swiftPackages(v nativeValue) []SwiftPackage {
	const example = `swift-packages = [{ url = "https://github.com/googlemaps/ios-maps-sdk", version = "10.4.0", products = ["GoogleMaps"] }]`
	items, ok := c.items(v, "swift-packages", example)
	if !ok {
		return nil
	}
	var out []SwiftPackage
	for _, it := range items {
		fields, ok := c.fields(it, "swift-packages", example)
		if !ok {
			continue
		}
		var sp SwiftPackage
		good := true
		for _, fd := range fields {
			switch fd.key {
			case "url":
				s, ok := c.str(fd.val, fd.key)
				if ok && !validPackageURL(s) {
					c.fail(fd.val.at, len(fd.val.text), "use the repository's https URL", "'%s' isn't a URL", s)
					ok = false
				}
				sp.URL, good = s, good && ok
			case "version":
				s, ok := c.str(fd.val, fd.key)
				if ok {
					if msg := exactVersion(s, true); msg != "" {
						c.fail(fd.val.at, len(fd.val.text), "", "%s", msg)
						ok = false
					}
				}
				sp.Version, good = s, good && ok
			case "products":
				sp.Products = c.strs(fd.val, fd.key, func(s string) (string, string) {
					if !productName.MatchString(s) {
						return fmt.Sprintf("'%s' isn't a product name", s), `name a library product of the package, such as "GoogleMaps"`
					}
					return "", ""
				})
			default:
				c.fail(fd.at, len(fd.key), "known keys are url, version and products", "unknown key '%s' in a Swift package", fd.key)
				good = false
			}
		}
		var missing []string
		for _, k := range []struct {
			key string
			set bool
		}{{"url", sp.URL != ""}, {"version", sp.Version != ""}, {"products", len(sp.Products) > 0}} {
			if !k.set && !slices.ContainsFunc(fields, func(f nativeField) bool { return f.key == k.key }) {
				missing = append(missing, k.key)
			}
		}
		if len(missing) > 0 {
			c.fail(it.at, 1, example, "a Swift package needs %s", strings.Join(missing, ", "))
			continue
		}
		if !good || len(sp.Products) == 0 {
			continue
		}
		if slices.ContainsFunc(out, func(o SwiftPackage) bool { return o.URL == sp.URL }) {
			c.fail(it.at, 1, "", "the Swift package %s is listed twice", sp.URL)
			continue
		}
		out = append(out, sp)
	}
	return out
}

func (c *nativeChecker) android(v *nativeValue) *NativeAndroid {
	const known = "dependencies, sources, manifest, placeholders, proguard, register, min-sdk, licenses and env"
	out := &NativeAndroid{}
	for _, fd := range v.fields {
		switch fd.key {
		case "dependencies":
			out.Dependencies = c.mavenDependencies(fd.val)
		case "sources":
			out.Sources = c.strs(fd.val, fd.key, checkGlob(".kt", ".java"))
		case "manifest":
			out.Manifest = c.manifest(fd)
		case "placeholders":
			out.Placeholders = c.placeholders(fd)
		case "proguard":
			out.Proguard = c.strs(fd.val, fd.key, checkFile)
		case "register":
			if s, ok := c.str(fd.val, fd.key); ok {
				if !kotlinClass.MatchString(s) {
					c.fail(fd.val.at, len(fd.val.text), `name the class with its package, such as "org.example.maps.Registrant"`, "'%s' isn't a Kotlin class name", s)
				} else {
					out.Register = s
				}
			}
		case "min-sdk":
			n, err := strconv.Atoi(fd.val.text)
			if fd.val.sub || err != nil || n < 1 || n > 1000 {
				c.fail(fd.val.at, len(firstWord(fd.val.text)), "min-sdk = 24", "the value of 'min-sdk' must be an SDK level such as 24, without quotes")
				continue
			}
			out.MinSDK = n
		case "licenses":
			out.Licenses = c.strs(fd.val, fd.key, checkFile)
		case "env":
			out.Env = c.env(fd)
		default:
			c.unknown(fd, "native.android", known)
		}
	}
	return out
}

func (c *nativeChecker) mavenDependencies(v nativeValue) []MavenDependency {
	const example = `dependencies = [{ coordinate = "com.google.android.gms:play-services-maps", version = "19.2.0" }]`
	items, ok := c.items(v, "dependencies", example)
	if !ok {
		return nil
	}
	var out []MavenDependency
	for _, it := range items {
		fields, ok := c.fields(it, "dependencies", example)
		if !ok {
			continue
		}
		var d MavenDependency
		good := true
		for _, fd := range fields {
			switch fd.key {
			case "coordinate":
				s, ok := c.str(fd.val, fd.key)
				if ok && !mavenCoord.MatchString(s) {
					hint := `write "group:artifact", such as "com.google.android.gms:play-services-maps"`
					if strings.Count(s, ":") == 2 {
						hint = "put the version in 'version'"
					}
					c.fail(fd.val.at, len(fd.val.text), hint, "'%s' isn't a Maven coordinate", s)
					ok = false
				}
				d.Coordinate, good = s, good && ok
			case "version":
				s, ok := c.str(fd.val, fd.key)
				if ok {
					if msg := exactVersion(s, false); msg != "" {
						c.fail(fd.val.at, len(fd.val.text), "", "%s", msg)
						ok = false
					}
				}
				d.Version, good = s, good && ok
			default:
				c.fail(fd.at, len(fd.key), "known keys are coordinate and version", "unknown key '%s' in a dependency", fd.key)
				good = false
			}
		}
		var missing []string
		for _, k := range []string{"coordinate", "version"} {
			if !slices.ContainsFunc(fields, func(f nativeField) bool { return f.key == k }) {
				missing = append(missing, k)
			}
		}
		if len(missing) > 0 {
			c.fail(it.at, 1, example, "a dependency needs %s", strings.Join(missing, " and "))
			continue
		}
		if !good {
			continue
		}
		if slices.ContainsFunc(out, func(o MavenDependency) bool { return o.Coordinate == d.Coordinate }) {
			c.fail(it.at, 1, "", "the dependency %s is listed twice", d.Coordinate)
			continue
		}
		out = append(out, d)
	}
	return out
}

func (c *nativeChecker) manifest(fd nativeField) *AndroidManifest {
	fields, ok := c.fields(fd.val, fd.key, `manifest = { permissions = ["android.permission.INTERNET"] }`)
	if !ok {
		return nil
	}
	dotted := func(what, example string) func(string) (string, string) {
		return func(s string) (string, string) {
			if !dottedName.MatchString(s) {
				return fmt.Sprintf("'%s' isn't a %s name", s, what), fmt.Sprintf("such as %q", example)
			}
			return "", ""
		}
	}
	out := &AndroidManifest{}
	for _, k := range fields {
		switch k.key {
		case "permissions":
			out.Permissions = c.strs(k.val, k.key, dotted("permission", "android.permission.ACCESS_FINE_LOCATION"))
		case "features":
			out.Features = c.strs(k.val, k.key, dotted("feature", "android.hardware.location.gps"))
		case "meta-data":
			entries, ok := c.fields(k.val, k.key, `meta-data = { "com.google.android.geo.API_KEY" = "${mapsKey}" }`)
			if !ok {
				continue
			}
			out.MetaData = map[string]string{}
			for _, e := range entries {
				if !dottedName.MatchString(e.key) {
					c.fail(e.at, len(e.key), `such as "com.google.android.geo.API_KEY"`, "'%s' isn't a meta-data name", e.key)
					continue
				}
				t := strings.TrimSpace(e.val.text)
				var s string
				switch {
				case validTOMLString(t):
					s = tomlString(t)
				case !e.val.sub && (t == "true" || t == "false" || tomlNumber.MatchString(t)):
					s = t
				default:
					c.fail(e.val.at, len(firstWord(t)), "", "the value of '%s' must be a string, number or boolean", e.key)
					continue
				}
				for _, m := range placeholderIn.FindAllStringSubmatchIndex(s, -1) {
					name := s[m[2]:m[3]]
					at := e.val.at
					if i := strings.Index(c.f.Src[e.val.at:min(e.val.end, len(c.f.Src))], "${"+name+"}"); i >= 0 {
						at += i
					}
					c.used = append(c.used, nativeUse{platform: "android", name: name, at: at})
				}
				out.MetaData[e.key] = s
			}
		default:
			c.unknown(k, "native.android.manifest", "permissions, features and meta-data")
		}
	}
	return out
}

// Returns the placeholders table [fd]: each name and the key of an owned
// section, "section.key", or the environment variable, "$NAME", it is
// set from.
func (c *nativeChecker) placeholders(fd nativeField) map[string]string {
	fields, ok := c.fields(fd.val, fd.key, `placeholders = { mapsKey = "google_maps.android-key" }`)
	if !ok {
		return nil
	}
	out := map[string]string{}
	for _, k := range fields {
		if !cIdent.MatchString(k.key) {
			c.fail(k.at, len(k.key), "use letters, digits and _", "'%s' isn't a placeholder name", k.key)
			continue
		}
		s, ok := c.str(k.val, k.key)
		if !ok {
			continue
		}
		if name, isEnv := strings.CutPrefix(s, "$"); isEnv {
			if !envName.MatchString(name) {
				c.fail(k.val.at, len(k.val.text), `name an environment variable, such as "$MAPS_KEY"`, "'%s' isn't an environment variable", s)
				continue
			}
		} else if !c.configKey(k.val, s) {
			continue
		}
		out[k.key] = s
	}
	return out
}

// Records the `${name}` placeholders in the strings of the value [x],
// read from [v], including those inside lists and tables, each at its
// first place in [v].
func (c *nativeChecker) usePlaceholders(platform string, v nativeValue, x any) {
	var walk func(any)
	walk = func(x any) {
		switch x := x.(type) {
		case string:
			for _, m := range placeholderIn.FindAllStringSubmatch(x, -1) {
				cursor := v.at
				c.used = append(c.used, nativeUse{platform: platform, name: m[1], at: c.locate(v, &cursor, m[0])})
			}
		case []any:
			for _, item := range x {
				walk(item)
			}
		case map[string]any:
			for _, item := range x {
				walk(item)
			}
		}
	}
	walk(x)
}

// Returns the env table [fd]: environment variables and the keys of
// owned sections they replace.
func (c *nativeChecker) env(fd nativeField) map[string]string {
	fields, ok := c.fields(fd.val, fd.key, `env = { MAPS_KEY = "google_maps.ios-key" }`)
	if !ok {
		return nil
	}
	out := map[string]string{}
	for _, k := range fields {
		if !envName.MatchString(k.key) {
			c.fail(k.at, len(k.key), "use letters, digits and _, such as MAPS_KEY", "'%s' isn't an environment variable name", k.key)
			continue
		}
		s, ok := c.str(k.val, k.key)
		if !ok || !c.configKey(k.val, s) {
			continue
		}
		out[k.key] = s
	}
	return out
}

// Reports whether [s] names a key of a section the package owns, as
// "section.key", adding an error at [v] when it doesn't.
func (c *nativeChecker) configKey(v nativeValue, s string) bool {
	section, key, ok := strings.Cut(s, ".")
	if !ok || !sectionName.MatchString(section) || !tomlKey.MatchString(key) {
		c.fail(v.at, len(v.text), `write the section and the key, such as "google_maps.ios-key"`, "'%s' isn't a key of a section", s)
		return false
	}
	if !slices.Contains(c.owns, section) {
		c.fail(v.at, len(v.text), fmt.Sprintf(`add it to the package's sections: owns = ["%s"]`, section), "the package doesn't own [%s]", section)
		return false
	}
	return true
}
