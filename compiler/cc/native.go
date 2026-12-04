package cc

import (
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"errors"
	"slices"
	"strings"
)

// The C code one module of the program brings along, such as the C files
// of a standard library module or the [c] section of a package. A build
// leaves it out when the program's compiled code, from which the C
// compiler drops the functions nothing calls, names none of its
// [Symbols], so a module used only in a branch that is never taken, such
// as one under `if os.isDebug` in a release build, adds nothing to it.
type Native struct {
	// The module, such as `vex:crypto` or `package:ui`.
	Name string

	// The C functions the program's code reaches the module's C through.
	// A name ending in `*` stands for every name starting with the text
	// before it.
	Symbols []string

	Files      []File
	Libraries  []Library
	Packages   []Package
	Libs       []string
	Frameworks []string
	LinkArgs   []string

	// Set by a build that left the module's C out.
	Dropped bool
}

// Reports whether one of the symbols in [used] is one of [n]'s
// [Native.Symbols].
func (n *Native) usedBy(used map[string]bool) bool {
	for _, s := range n.Symbols {
		if prefix, ok := strings.CutSuffix(s, "*"); ok {
			for u := range used {
				if strings.HasPrefix(u, prefix) {
					return true
				}
			}
		} else if used[s] {
			return true
		}
	}
	return false
}

// Returns [o] with the C code of each of its [Options.Natives] that the
// build didn't leave out among its other C code.
func (o Options) Merged() Options {
	for _, n := range o.Natives {
		if n.Dropped {
			continue
		}
		o.Files = slices.Concat(o.Files, n.Files)
		o.Libraries = slices.Concat(o.Libraries, n.Libraries)
		o.Packages = slices.Concat(o.Packages, n.Packages)
		o.LinkArgs = slices.Concat(o.LinkArgs, n.LinkArgs)
		for _, l := range n.Libs {
			if !slices.Contains(o.Libs, l) {
				o.Libs = append(slices.Clip(o.Libs), l)
			}
		}
		for _, f := range n.Frameworks {
			if !slices.Contains(o.Frameworks, f) {
				o.Frameworks = append(slices.Clip(o.Frameworks), f)
			}
		}
	}
	o.Natives = nil
	return o
}

// Returns the C files of [o] and of all its [Options.Natives], which are
// all written next to the generated C, since it may include their
// headers.
func (o Options) allFiles() []File {
	files := o.Files
	for _, n := range o.Natives {
		files = slices.Concat(files, n.Files)
	}
	return files
}

// Marks the [Options.Natives] of [o] whose symbols none of the objects
// [objs] of the program's code calls as dropped, and returns [o] with
// the others merged in. When an object can't be read, all are kept.
func (o Options) chooseNatives(target Target, objs []string) Options {
	if len(o.Natives) == 0 {
		return o
	}
	used := map[string]bool{}
	for _, obj := range objs {
		syms, err := undefinedSymbols(target, obj)
		if err != nil {
			used = nil
			break
		}
		for _, s := range syms {
			used[s] = true
		}
	}
	for _, n := range o.Natives {
		n.Dropped = used != nil && !n.usedBy(used)
	}
	return o.Merged()
}

// Returns the names of the symbols the object file at [path], built for
// [target], uses but doesn't define, as C names them: without the
// underscore Apple systems put first, or the prefix of a function
// imported from a Windows DLL.
func undefinedSymbols(target Target, path string) ([]string, error) {
	var out []string
	switch {
	case target.Apple():
		f, err := macho.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if f.Symtab == nil {
			return nil, nil
		}
		for _, s := range f.Symtab.Syms {
			// External, undefined and not debug information.
			if s.Type&0xe0 == 0 && s.Type&0x0e == 0 && s.Type&0x01 != 0 {
				out = append(out, strings.TrimPrefix(s.Name, "_"))
			}
		}
		return out, nil
	case target.OS != "windows":
		f, err := elf.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		syms, err := f.Symbols()
		if err != nil && !errors.Is(err, elf.ErrNoSymbols) {
			return nil, err
		}
		for _, s := range syms {
			if s.Section == elf.SHN_UNDEF && s.Name != "" {
				out = append(out, s.Name)
			}
		}
		return out, nil
	}
	f, err := pe.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	switch f.Machine {
	case pe.IMAGE_FILE_MACHINE_AMD64, pe.IMAGE_FILE_MACHINE_ARM64, pe.IMAGE_FILE_MACHINE_I386:
	default:
		return nil, errors.New("not a COFF object")
	}
	for _, s := range f.Symbols {
		if s.SectionNumber == 0 && s.StorageClass == 2 {
			out = append(out, strings.TrimPrefix(s.Name, "__imp_"))
		}
	}
	return out, nil
}
