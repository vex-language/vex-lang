package main

import (
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/vex-language/vex-lang/compiler/bind"
	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/modules"
)

const bindHelp = `Writes Vex declarations for a C header, read from the syntax tree clang
prints, so a C library can be called without writing its externs by hand.

Flags:
  --prefix p        bind the C names starting with p; repeat it or separate
                    prefixes with commas (default: what the header itself
                    declares, not the headers it includes)
  --release t=fn    the C function that frees the extern type t, such as
                    --release sqlite3=sqlite3_close; repeat it for more types.
                    --release char=fn frees the strings C hands over
                    through char ** out-parameters, such as sqlite3_free
  --async name      bind the callbacks of C function name, or only its
                    parameter name.param, as async fn, for C that calls them
                    from its own threads; repeat it or separate with commas
  -o file           where to write the declarations (default: print them)
  -I dir, -D name   C compiler flags for reading the header

C becomes:
  functions                      extern fn, with ... for variadic ones
  structs only declared or only  extern type
  reached through pointers
  structs and unions passed by   extern struct and extern union, with
  value                          [N of T] arrays and bitfields
  enums                          extern enum, cases in lowerCamelCase
                                 without their shared prefix
  #define numbers and strings,   extern const
  enum constants without a type
  const char * parameters        string
  other char * and void *        Pointer<uint8>
  T * of a C number              Pointer<T>
  T ** of an extern type T       Pointer<T>, for out-parameters
  other pointers to pointers     Pointer<Pointer<uint8>> and the like
  char ** arrays: char *const *, [string]; a count beside it, such as
  or beside a count, or named    argc, is passed by a wrapper
  like a list (argv, names)
  other char ** parameters       string out-parameters, returned by a
                                 wrapper as string?, in a record beside
                                 the C result: (int, {string? errmsg})
  a function pointer followed    a fn(...) callback, or async fn(...)
  by its void * context          with --async; const void * and size_t
                                 in one are Bytes

Functions, constants and fields keep their C names; types are named in
UpperCamelCase, with as "c_name" when the C name differs. A wrapper keeps
the C function's name and calls a private extern fn named c_<name>. What can't be
bound is listed in a comment at the end, one line per name and why.

A bind entry in the [c] section of package.toml writes the file again on
build whenever the header, or a header it includes from the project,
changes:

  [c]
  sources = ["native/geom.c"]
  bind = [{ header = "native/geom.h", prefix = "geom_", out = "geom.vx",
            release = { geom_shape = "geom_free", char = "geom_str_free" },
            async = ["geom_watch"] }]

prefix may be a list, or one string with commas, as on the command line.

The header is also included for the values of extern constants. The C
compiler must be clang (CC, or the clang of the Vex SDK).
`

// Flags that may be given more than once.
type repeated []string

func (r *repeated) String() string { return strings.Join(*r, ",") }

func (r *repeated) Set(v string) error {
	*r = append(*r, v)
	return nil
}

func runBind(args []string, stdout, stderr io.Writer) int {
	const usage = "Usage: vex bind c <header> [--prefix p] [--release type=fn] [--async fn] [-o out] [-I dir] [-D name[=value]]"
	if len(args) == 0 || args[0] != "c" {
		fmt.Fprintln(stderr, usage)
		return exitUsage
	}
	fs := flag.NewFlagSet("bind", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var prefixes, includes, defines, releases, asyncs repeated
	fs.Var(&prefixes, "prefix", "")
	fs.Var(&asyncs, "async", "")
	fs.Var(&releases, "release", "")
	fs.Var(&includes, "I", "")
	fs.Var(&defines, "D", "")
	out := fs.String("o", "", "")
	// Flags may come before or after the header.
	var header string
	rest := args[1:]
	for {
		if err := fs.Parse(rest); err != nil {
			return exitUsage
		}
		if fs.NArg() == 0 {
			break
		}
		if header != "" {
			fmt.Fprintln(stderr, usage)
			return exitUsage
		}
		header, rest = fs.Arg(0), fs.Args()[1:]
	}
	if header == "" {
		fmt.Fprintln(stderr, usage)
		return exitUsage
	}
	opts := bind.Options{Header: header, Dir: "."}
	for _, p := range prefixes {
		for _, s := range strings.Split(p, ",") {
			if s = strings.TrimSpace(s); s != "" {
				opts.Prefixes = append(opts.Prefixes, s)
			}
		}
	}
	for _, r := range releases {
		name, fn, ok := strings.Cut(r, "=")
		if !ok || name == "" || fn == "" {
			fmt.Fprintf(stderr, "vex bind: --release takes type=function, such as sqlite3=sqlite3_close, not %q\n", r)
			return exitUsage
		}
		if opts.Release == nil {
			opts.Release = map[string]string{}
		}
		opts.Release[name] = fn
	}
	for _, a := range asyncs {
		for _, s := range strings.Split(a, ",") {
			if s = strings.TrimSpace(s); s != "" {
				opts.Async = append(opts.Async, s)
			}
		}
	}
	for _, d := range includes {
		opts.Flags = append(opts.Flags, "-I"+d)
	}
	for _, d := range defines {
		opts.Flags = append(opts.Flags, "-D"+d)
	}
	res, err := bind.Generate(opts)
	if err != nil {
		fmt.Fprintf(stderr, "vex bind: %v\n", err)
		return exitError
	}
	for _, n := range res.Notes {
		fmt.Fprintf(stderr, "vex bind: note: %s\n", n)
	}
	if *out == "" {
		stdout.Write(res.Source)
		return exitOK
	}
	if err := os.WriteFile(*out, res.Source, 0o644); err != nil {
		fmt.Fprintf(stderr, "vex bind: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stderr, "wrote %s: %d declarations, %d C names not bound\n", *out, res.Bound, res.Skipped)
	return exitOK
}

// Writes again the files of the `bind` entries of the packages [pkgs]
// and those they depend on whose headers changed, before the project is
// loaded. A path package's files are written into its folder. A package
// from the cache is read-only, so the files it lacks or has out of date
// are kept in the build cache instead, and returned by the path each
// stands for, for the loader to read in their place.
func updatePackageBindings(pkgs map[string]*modules.Package, stderr io.Writer) (map[string]string, error) {
	var all []*modules.Package
	seen := map[*modules.Package]bool{}
	var walk func(map[string]*modules.Package)
	walk = func(m map[string]*modules.Package) {
		for _, p := range m {
			if !seen[p] {
				seen[p] = true
				all = append(all, p)
				walk(p.Deps)
			}
		}
	}
	walk(pkgs)
	sort.Slice(all, func(i, j int) bool { return all[i].Dir < all[j].Dir })
	out := map[string]string{}
	for _, p := range all {
		proj := bindProject(p.Dir)
		if proj == nil {
			continue
		}
		flags := proj.CFlags
		if t := proj.CTargets[modules.Host().OS]; t != nil {
			flags = append(flags[:len(flags):len(flags)], t.CFlags...)
		}
		if p.Local {
			wrote, err := bind.Update(p.Dir, proj, flags)
			for _, w := range wrote {
				fmt.Fprintf(stderr, "vex: wrote %s from its C header\n", filepath.Join(p.Dir, filepath.FromSlash(w)))
			}
			if err != nil {
				return nil, err
			}
			continue
		}
		cache, err := cc.BuildCacheDir()
		if err != nil {
			return nil, err
		}
		files, err := bind.UpdateCached(p.Dir, proj, flags, cache)
		if err != nil {
			return nil, fmt.Errorf("package '%s': %w", p.Name, err)
		}
		maps.Copy(out, files)
	}
	return out, nil
}

// Returns the project file in the folder [dir] when it has `bind`
// entries, or nil. Problems in the file are reported when it is loaded.
func bindProject(dir string) *modules.Project {
	path := filepath.Join(dir, modules.ProjectFile)
	src, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	proj, errs := modules.ParseProjectUnchecked(diag.NewFile(path, string(src)))
	if len(errs) > 0 || len(proj.CBinds) == 0 {
		return nil
	}
	return proj
}

// Writes again the files of the `bind` entries of the project at
// [target] whose headers changed, before the project is loaded.
func updateBindings(target string, stderr io.Writer) error {
	dir := target
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return nil
	}
	proj := bindProject(dir)
	if proj == nil {
		return nil
	}
	flags := proj.CFlags
	if t := proj.CTargets[modules.Host().OS]; t != nil {
		flags = append(flags[:len(flags):len(flags)], t.CFlags...)
	}
	wrote, err := bind.Update(dir, proj, flags)
	for _, w := range wrote {
		fmt.Fprintf(stderr, "vex: wrote %s from its C header\n", w)
	}
	return err
}
