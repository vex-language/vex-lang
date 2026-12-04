package cc

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Returns the linker arguments that keep only [exports] exported from a
// shared library for [target], writing the list they name into [dir].
// Windows libraries export every global symbol, as MinGW does.
func exportArgs(target Target, exports []string, dir string) ([]string, error) {
	if len(exports) == 0 {
		return nil, nil
	}
	var b strings.Builder
	var arg string
	switch {
	case target.Apple():
		for _, e := range exports {
			fmt.Fprintf(&b, "_%s\n", e)
		}
		arg = "-Wl,-exported_symbols_list,"
	case target.OS == "linux" || target.OS == "android":
		b.WriteString("{\n  global:\n")
		for _, e := range exports {
			fmt.Fprintf(&b, "    %s;\n", e)
		}
		b.WriteString("  local: *;\n};\n")
		arg = "-Wl,--version-script="
	default:
		return nil, nil
	}
	path := filepath.Join(dir, "exports.txt")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return nil, err
	}
	return []string{arg + path}, nil
}

// Compiles the project's host sources of [opts] with [command] for
// [target], together with the objects [pkgObjs] of its packages' host
// sources, into the static library [Options.HostArchive], using [dir]
// for temporary files. Returns the linker arguments that let the library
// leave the symbols the host library defines undefined, to be found in
// the app that loads it.
func buildHostArchive(command []string, target Target, cross crossArgs, opts Options, pkgObjs []string, dir string) ([]string, error) {
	if opts.HostArchive == "" {
		return nil, fmt.Errorf("a reloadable library needs a file for its host library")
	}
	stem := strings.TrimSuffix(filepath.Base(opts.HostArchive), filepath.Ext(opts.HostArchive))
	obj := filepath.Join(dir, stem+".o")
	args := slices.Concat(command[1:], flags, compileOnly(cross.front), linkerChoice(cross.front), opts.modeFlags())
	args = append(args, strings.Fields(os.Getenv("VEX_CFLAGS"))...)
	args = append(args, opts.Flags...)
	args = append(args, "-r", "-o", obj)
	inputs := len(opts.HostSources) + len(pkgObjs)
	for _, s := range opts.HostSources {
		if filepath.Ext(s) == ".m" {
			args = append(args, "-x", "objective-c", "-fobjc-arc", s, "-x", "none")
			continue
		}
		args = append(args, s)
	}
	args = append(args, pkgObjs...)
	if inputs == 0 {
		// The library is written even when empty, so the app's link line
		// stays the same as host sources come and go.
		empty := filepath.Join(dir, stem+".c")
		if err := os.WriteFile(empty, []byte("typedef int vx_host_unit;\n"), 0o644); err != nil {
			return nil, err
		}
		args = append(args, empty)
	}
	cmd := exec.Command(command[0], args...)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("the C compiler (%s) failed on the host sources; check the C code and the [c] section of package.toml\n%s", command[0], strings.TrimSpace(output.String()))
	}
	if err := archive(command[0], target, obj, opts.HostArchive); err != nil {
		return nil, err
	}
	if inputs == 0 {
		return nil, nil
	}
	symbols, err := definedSymbols(command[0], obj)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range symbols {
		out = append(out, "-Wl,-U,"+s)
	}
	return out, nil
}

// Returns the global symbols the object [obj] defines, as the linker
// names them, read with the nm beside the C compiler [compiler] or on
// PATH.
func definedSymbols(compiler, obj string) ([]string, error) {
	nm := filepath.Join(filepath.Dir(compiler), "nm")
	if _, err := os.Stat(nm); err != nil || !filepath.IsAbs(compiler) {
		path, err := exec.LookPath("nm")
		if err != nil {
			return nil, fmt.Errorf("building a reloadable library needs nm; install the Xcode Command Line Tools with xcode-select --install")
		}
		nm = path
	}
	out, err := exec.Command(nm, "-gUj", obj).Output()
	if err != nil {
		return nil, fmt.Errorf("%s failed reading %s: %v", filepath.Base(nm), filepath.Base(obj), err)
	}
	return strings.Fields(string(out)), nil
}
