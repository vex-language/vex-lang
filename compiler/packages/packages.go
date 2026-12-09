// Package packages downloads the packages a project depends on from their
// git repositories into a shared cache, records their exact versions and
// content hashes in [LockFile], and checks them before every build.
package packages

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/sumdb"
)

// Finds the package [name] that an extension installed into the SDK
// provides, for dependencies written `{ sdk = "<name>" }`, and returns its
// folder, the extension's name and version. Set by the vex command; nil
// means the SDK provides no packages.
var FromSDK func(name string) (dir, ext, version string, err error)

// Finds, downloads and checks versions of packages for one project.
type resolver struct {
	// The project folder.
	root  string
	cache string
	log   io.Writer

	// The lock file as it was, by source id; nil when there is none.
	lock map[string]*lockEntry

	versions map[string][]version
	fetched  map[string]*fetched

	// The checksum log, opened on first use.
	sums *sumdb.Client
}

// One version of a package, in the cache and checked.
type fetched struct {
	src      source
	version  version
	dir      string
	commit   string
	hash     string
	manifest *manifest
}

func newResolver(root string, log io.Writer) (*resolver, error) {
	cache, err := cacheDir()
	if err != nil {
		return nil, err
	}
	lock, err := readLock(root, root)
	if err != nil {
		return nil, err
	}
	return &resolver{root: root, cache: cache, log: log, lock: lock,
		versions: map[string][]version{}, fetched: map[string]*fetched{}}, nil
}

// Returns the tagged versions of [s], oldest first.
func (r *resolver) tags(s source) ([]version, error) {
	id := s.id(r.root)
	if vs, ok := r.versions[id]; ok {
		return vs, nil
	}
	vs, err := listVersions(s, r.root)
	if err != nil {
		return nil, err
	}
	if len(vs) == 0 {
		return nil, fmt.Errorf("%s has no version tags; tag a release with: git tag %s", s, s.tag(version{Major: 0, Minor: 1, Patch: 0, Parts: 3}))
	}
	r.versions[id] = vs
	return vs, nil
}

// Returns the oldest version of [s] that meets [min]. A requirement with
// all three numbers is taken as it is, without asking the repository.
func (r *resolver) lowest(s source, min version) (version, error) {
	if min.Parts == 3 {
		return min, nil
	}
	vs, err := r.tags(s)
	if err != nil {
		return version{}, err
	}
	for _, v := range vs {
		if v.Satisfies(min) {
			return v, nil
		}
	}
	return version{}, fmt.Errorf("%s has no version %s or newer before %d.0.0; its newest is %s", s, min, min.Major+1, vs[len(vs)-1])
}

// Returns version [v] of [s], downloading it into the cache when missing,
// and checks its files against the lock file. A version the lock file
// doesn't hold yet is checked against the checksum log instead.
func (r *resolver) fetch(s source, v version) (*fetched, error) {
	id := s.id(r.root)
	key := id + "@" + v.String()
	if f := r.fetched[key]; f != nil {
		return f, nil
	}
	dir, info, err := cached(r.cache, s, v, r.root, r.log)
	if err != nil {
		return nil, err
	}
	hash, err := hashDir(dir)
	if err != nil {
		return nil, err
	}
	commit := info.commit
	if e := r.lock[id]; e != nil && e.version == v {
		if e.hash != hash {
			return nil, fmt.Errorf("%s %s doesn't match %s:\n  locked hash: %s\n  found hash:  %s\n"+
				"Either the files in %s were changed, or tag %s now points to other code.\n"+
				"Run 'vex clean --packages' to download it again. If the tag really changed, check the new code, then remove its entry from %s and run 'vex get'.",
				s, v, LockFile, e.hash, hash, dir, s.tag(v), LockFile)
		}
		if commit == "" {
			commit = e.commit
		}
	} else {
		if hash != info.hash {
			return nil, fmt.Errorf("the files of %s %s in %s were changed after they were downloaded.\nRun 'vex clean --packages' to download them again.", s, v, dir)
		}
		if err := r.checkLog(s, v, dir, hash); err != nil {
			return nil, err
		}
	}
	m, err := readManifest(dir)
	if err != nil {
		return nil, err
	}
	for _, d := range m.deps {
		if d.src.local != "" {
			return nil, fmt.Errorf("%s %s depends on '%s' by path (%s), which only works on the machine it was written on.\n"+
				"A package used from git can't have path dependencies; its author must change '%s' to a git dependency.",
				s, v, d.key, d.src.path, d.key)
		}
	}
	f := &fetched{src: s, version: v, dir: dir, commit: commit, hash: hash, manifest: m}
	r.fetched[key] = f
	return f, nil
}

// Returns the package of path dependency [d], read from its folder on
// disk with no download and no hash, so edits there show up in the next
// build. [owner] is the package that lists it, or empty for the project.
func (r *resolver) local(d *dependency, owner string) (*fetched, error) {
	key := d.src.id(r.root)
	if f := r.fetched[key]; f != nil {
		return f, nil
	}
	if owner == "" {
		owner = modules.ProjectFile
	}
	if info, err := os.Stat(filepath.Join(d.src.local, modules.ProjectFile)); err != nil || info.IsDir() {
		return nil, fmt.Errorf("%s depends on '%s' at path %s, but %s has no %s", owner, d.key, d.src.path, d.src.local, modules.ProjectFile)
	}
	m, err := readManifest(d.src.local)
	if err != nil {
		return nil, err
	}
	f := &fetched{src: d.src, dir: d.src.local, manifest: m}
	r.fetched[key] = f
	return f, nil
}

// Returns the package of the SDK that dependency [d] names, read from the
// installed extension that provides it with no download and no hash: the
// SDK's own archive is checked when it is installed, and pins the
// extension's version. [owner] is the package that lists it, or empty for
// the project.
func (r *resolver) fromSDK(d *dependency, owner string) (*fetched, error) {
	key := d.src.id(r.root)
	if owner == "" {
		owner = modules.ProjectFile
	}
	if FromSDK == nil {
		return nil, fmt.Errorf("%s depends on '%s' from the SDK, but this vex has no extensions", owner, d.key)
	}
	// Every dependent's minimum is checked, also when the package is
	// already found.
	dir, ext, have, err := FromSDK(d.src.sdk)
	if err != nil {
		return nil, fmt.Errorf("%s depends on '%s' from the SDK: %v", owner, d.key, err)
	}
	if d.want != "" {
		if v, ok := parseVersion(have); ok && v.Less(d.min) {
			return nil, fmt.Errorf("%s needs %s %s or newer, but the installed extension %s is %s; install a newer release of it", owner, d.key, d.want, ext, have)
		}
	}
	if f := r.fetched[key]; f != nil {
		return f, nil
	}
	if info, err := os.Stat(filepath.Join(dir, modules.ProjectFile)); err != nil || info.IsDir() {
		return nil, fmt.Errorf("the package '%s' of the extension %s has no %s in %s", d.src.sdk, ext, modules.ProjectFile, dir)
	}
	m, err := readManifest(dir)
	if err != nil {
		return nil, err
	}
	f := &fetched{src: d.src, dir: dir, manifest: m}
	r.fetched[key] = f
	return f, nil
}

// Keeps the source of every package of a build by the name it gives
// itself, to stop one package coming both from a folder and from git.
type sources map[string]source

// Records that package [name] comes from [s], and fails when a path
// dependency and another source both provide it.
func (seen sources) add(name string, s source, root string) error {
	old, ok := seen[name]
	if !ok {
		seen[name] = s
		return nil
	}
	if old.id(root) == s.id(root) || old.local == "" && s.local == "" && old.sdk == "" && s.sdk == "" {
		return nil
	}
	describe := func(s source) string {
		switch {
		case s.local != "":
			return "the folder " + s.local
		case s.sdk != "":
			return "the SDK"
		}
		return "the git repository " + s.String()
	}
	return fmt.Errorf("package '%s' comes both from %s and from %s.\n"+
		"A build holds one copy of each package; make every dependency on '%s' use the same path or the same git repository.",
		name, describe(old), describe(s), name)
}

// A requirement on a package while choosing versions.
type requirement struct {
	src  source
	min  version
	want string

	// The name the first to ask for it gives it.
	key string

	// Who asks for it, for messages.
	from string
}

// Chooses one version of every package [m] depends on, directly or not:
// the oldest that meets every requirement on it (minimal version
// selection).
func (r *resolver) choose(m *manifest) ([]*fetched, error) {
	reqs := map[string]*requirement{}
	var order []string
	add := func(d *dependency, from string) error {
		id := d.src.id(r.root)
		cur := reqs[id]
		if cur == nil {
			reqs[id] = &requirement{src: d.src, min: d.min, want: d.want, key: d.key, from: from}
			order = append(order, id)
			return nil
		}
		if d.src.sdk != "" {
			_, err := r.fromSDK(d, from)
			return err
		}
		if d.src.local != "" {
			return nil
		}
		if cur.min.Major != d.min.Major {
			return fmt.Errorf("%s needs %s %s, but %s needs %s.\nA build holds one version of each package, so these can't be used together.",
				cur.from, d.src, cur.want, from, d.want)
		}
		if cur.min.Less(d.min) || cur.min == d.min && d.min.Parts == 3 {
			cur.min, cur.want, cur.from = d.min, d.want, from
		}
		return nil
	}
	for _, d := range m.deps {
		if err := add(d, modules.ProjectFile); err != nil {
			return nil, err
		}
	}
	chosen := map[string]*fetched{}
	for changed := true; changed; {
		changed = false
		for i := 0; i < len(order); i++ {
			req := reqs[order[i]]
			if req.src.local != "" || req.src.sdk != "" {
				if chosen[order[i]] != nil {
					continue
				}
				owner := req.from
				if owner == modules.ProjectFile {
					owner = ""
				}
				get := r.local
				if req.src.sdk != "" {
					get = r.fromSDK
				}
				f, err := get(&dependency{key: req.key, src: req.src, want: req.want, min: req.min}, owner)
				if err != nil {
					return nil, err
				}
				chosen[order[i]] = f
				changed = true
				for _, d := range f.manifest.deps {
					if err := add(d, f.manifest.name); err != nil {
						return nil, err
					}
				}
				continue
			}
			v, err := r.lowest(req.src, req.min)
			if err != nil {
				return nil, err
			}
			if f := chosen[order[i]]; f != nil && f.version == v {
				continue
			}
			f, err := r.fetch(req.src, v)
			if err != nil {
				return nil, err
			}
			chosen[order[i]] = f
			changed = true
			for _, d := range f.manifest.deps {
				if err := add(d, f.manifest.name+" "+v.String()); err != nil {
					return nil, err
				}
			}
		}
	}
	var out []*fetched
	seen := sources{}
	for _, id := range order {
		f := chosen[id]
		if err := seen.add(f.manifest.name, f.src, r.root); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

// Adds the packages in [args] to the project in folder [dir], then
// chooses the version of every dependency, downloads them, and writes
// [LockFile]. Each argument is a git repository with an optional
// `@version`; without one the newest tag is used. [path] is the folder
// inside those repositories, for repositories that hold several packages.
// Progress goes to [log].
func Get(dir string, args []string, path string, log io.Writer) error {
	// Local repositories are found relative to an absolute project folder.
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	m, err := readManifest(dir)
	if err != nil {
		return err
	}
	if path != "" && !validPath(path) {
		return fmt.Errorf("the path '%s' isn't a folder inside the repository", path)
	}
	r, err := newResolver(dir, log)
	if err != nil {
		return err
	}
	text := m.file.Src
	for _, arg := range args {
		repo, want := arg, ""
		if i := strings.LastIndex(arg, "@"); i > strings.LastIndexAny(arg, "/:") {
			repo, want = arg[:i], arg[i+1:]
		}
		if repo == "" || strings.HasPrefix(repo, "-") {
			return fmt.Errorf("'%s' isn't a git repository", repo)
		}
		src := source{git: repo, path: path}
		v, err := r.pick(src, want)
		if err != nil {
			return err
		}
		f, err := r.fetch(src, v)
		if err != nil {
			return err
		}
		d := &dependency{key: f.manifest.name, src: src, want: v.String(), min: v}
		replaced := false
		for i, old := range m.deps {
			switch {
			case old.src.id(r.root) == src.id(r.root):
				d.key = old.key
				m.deps[i] = d
				replaced = true
			case old.key == d.key:
				return fmt.Errorf("%s already has a dependency named '%s', from %s.\nTo use both, add this one to %s by hand under another name:\n  %s",
					modules.ProjectFile, d.key, old.src, modules.ProjectFile, (&dependency{key: d.key + "2", src: src, want: d.want}).line())
			}
		}
		if !replaced {
			m.deps = append(m.deps, d)
		}
		text = setDependency(text, d)
		fmt.Fprintf(log, "Added %s %s\n", d.key, v)
	}
	chosen, err := r.choose(m)
	if err != nil {
		return err
	}
	var entries []*lockEntry
	for _, f := range chosen {
		entries = append(entries, &lockEntry{name: f.manifest.name, src: f.src, version: f.version, commit: f.commit, hash: f.hash})
	}
	if text != m.file.Src {
		if err := writeFile(filepath.Join(dir, modules.ProjectFile), text); err != nil {
			return err
		}
	}
	if err := writeLock(dir, entries); err != nil {
		return err
	}
	noun := "packages"
	if len(entries) == 1 {
		noun = "package"
	}
	fmt.Fprintf(log, "Locked %d %s in %s\n", len(entries), noun, LockFile)
	return nil
}

// Returns the version of [s] that `vex get` adds for [want]: the newest
// tag starting with [want], or the newest of all when it is empty.
func (r *resolver) pick(s source, want string) (version, error) {
	var prefix version
	if want != "" {
		var ok bool
		if prefix, ok = parseVersion(want); !ok {
			return version{}, fmt.Errorf("'%s' isn't a version; write it like 1.2.0 or 1.2", want)
		}
		if prefix.Parts == 3 {
			return prefix, nil
		}
	}
	vs, err := r.tags(s)
	if err != nil {
		return version{}, err
	}
	for i := len(vs) - 1; i >= 0; i-- {
		if want == "" || vs[i].Matches(prefix) {
			return vs[i], nil
		}
	}
	return version{}, fmt.Errorf("%s has no version %s; its newest is %s", s, want, vs[len(vs)-1])
}

// Returns the packages the project in folder [dir] depends on, by their
// key in its project file, after checking each against [LockFile]. Those
// missing from the cache are downloaded, with progress going to [log].
// Returns nil for a single file or a project without dependencies.
func Resolve(dir string, log io.Writer) (map[string]*modules.Package, error) {
	if info, err := os.Stat(filepath.Join(dir, modules.ProjectFile)); err != nil || info.IsDir() {
		return nil, nil
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	m, err := readManifest(dir)
	if err != nil || len(m.deps) == 0 {
		return nil, err
	}
	r, err := newResolver(dir, log)
	if err != nil {
		return nil, err
	}
	pkgs := map[string]*modules.Package{}
	seen := sources{}
	var deps func(m *manifest, owner string) (map[string]*modules.Package, error)
	deps = func(m *manifest, owner string) (map[string]*modules.Package, error) {
		out := map[string]*modules.Package{}
		for _, d := range m.deps {
			id := d.src.id(r.root)
			if d.src.local != "" || d.src.sdk != "" {
				// Path dependencies and packages of the SDK need no lock
				// entry: they are read from disk on every build.
				if d.src.sdk != "" {
					if _, err := r.fromSDK(d, owner); err != nil {
						return nil, err
					}
				}
				if p := pkgs[id]; p != nil {
					out[d.key] = p
					continue
				}
				get := r.local
				if d.src.sdk != "" {
					get = r.fromSDK
				}
				f, err := get(d, owner)
				if err != nil {
					return nil, err
				}
				if err := seen.add(f.manifest.name, f.src, r.root); err != nil {
					return nil, err
				}
				p := &modules.Package{Name: f.manifest.name, Dir: f.dir, Local: d.src.local != "", Source: "path"}
				if d.src.sdk != "" {
					p.Source = "sdk"
				}
				pkgs[id] = p
				if p.Deps, err = deps(f.manifest, f.manifest.name); err != nil {
					return nil, err
				}
				out[d.key] = p
				continue
			}
			if r.lock == nil {
				return nil, fmt.Errorf("%s lists dependencies, but there is no %s yet; run 'vex get' to download them", modules.ProjectFile, LockFile)
			}
			e := r.lock[id]
			if e == nil {
				if owner == "" {
					return nil, fmt.Errorf("the dependency '%s' isn't in %s; run 'vex get' to add it", d.key, LockFile)
				}
				return nil, fmt.Errorf("'%s', which %s depends on, isn't in %s; run 'vex get' to add it", d.key, owner, LockFile)
			}
			if !e.version.Satisfies(d.min) {
				who := owner
				if who == "" {
					who = modules.ProjectFile
				}
				return nil, fmt.Errorf("%s asks for %s %s, but %s has %s; run 'vex get' to update it", who, d.key, d.want, LockFile, e.version)
			}
			if p := pkgs[id]; p != nil {
				out[d.key] = p
				continue
			}
			f, err := r.fetch(e.src, e.version)
			if err != nil {
				return nil, err
			}
			if err := seen.add(f.manifest.name, f.src, r.root); err != nil {
				return nil, err
			}
			p := &modules.Package{Name: f.manifest.name, Dir: f.dir, Source: "git", Version: e.version.String()}
			pkgs[id] = p
			if p.Deps, err = deps(f.manifest, f.manifest.name); err != nil {
				return nil, err
			}
			out[d.key] = p
		}
		return out, nil
	}
	return deps(m, "")
}
