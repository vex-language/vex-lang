package modules

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Adds what `vex:storage` needs to [opts]: the name of the app, whose
// folder holds its stores, as the C macro VX_APP_NAME.
func (p *Program) addStorage(opts *cc.Options) {
	opts.Flags = append(opts.Flags, fmt.Sprintf("-DVX_APP_NAME=\"%s\"", p.AppName()))
}

var unsafeAppChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// Returns the name of the app, which names its folder of data: the
// package name of a project, or the name of a single file without `.vx`.
// Characters other than letters, digits, `.`, `_` and `-` become `_`.
func (p *Program) AppName() string {
	name := p.Name
	if name == "" && p.Root != nil && len(p.Root.Files) > 0 {
		name = strings.TrimSuffix(filepath.Base(p.Root.Files[0].Name), ".vx")
	}
	name = unsafeAppChars.ReplaceAllString(name, "_")
	if name == "" || strings.Trim(name, ".") == "" {
		name = "app"
	}
	return name
}
