package bind

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// A node of the syntax tree clang prints with `-ast-dump=json`, with the
// fields the binder reads.
type node struct {
	ID    string   `json:"id"`
	Kind  string   `json:"kind"`
	Loc   *srcLoc  `json:"loc"`
	Range *srcSpan `json:"range"`
	Name  string   `json:"name"`

	TagUsed            string `json:"tagUsed"`
	CompleteDefinition bool   `json:"completeDefinition"`
	Type               *qual  `json:"type"`
	FixedUnderlying    *qual  `json:"fixedUnderlyingType"`
	OwnedTagDecl       *ref   `json:"ownedTagDecl"`
	Decl               *ref   `json:"decl"`

	Value        json.RawMessage `json:"value"`
	IsBitfield   bool            `json:"isBitfield"`
	IsInvalid    bool            `json:"isInvalid"`
	IsImplicit   bool            `json:"isImplicit"`
	StorageClass string          `json:"storageClass"`
	Inline       bool            `json:"inline"`
	Variadic     bool            `json:"variadic"`

	Inner []*node `json:"inner"`

	// The file the node was declared in, set by [trackFiles].
	file string
}

type qual struct {
	QualType string `json:"qualType"`
}

type ref struct {
	ID string `json:"id"`
}

type srcLoc struct {
	File         string  `json:"file"`
	SpellingLoc  *srcLoc `json:"spellingLoc"`
	ExpansionLoc *srcLoc `json:"expansionLoc"`
}

type srcSpan struct {
	Begin *srcLoc `json:"begin"`
	End   *srcLoc `json:"end"`
}

// Sets the file of [n] and the nodes inside it. Clang names a location's
// file only when it differs from the location printed before it, so the
// tree is walked in the order it was printed.
func trackFiles(n *node, cur *string) {
	visit := func(l *srcLoc) {
		if l == nil {
			return
		}
		for _, b := range []*srcLoc{l.SpellingLoc, l.ExpansionLoc} {
			if b != nil && b.File != "" {
				*cur = b.File
			}
		}
		if l.File != "" {
			*cur = l.File
		}
	}
	visit(n.Loc)
	n.file = *cur
	if n.Range != nil {
		visit(n.Range.Begin)
		visit(n.Range.End)
	}
	for _, c := range n.Inner {
		trackFiles(c, cur)
	}
}

// An object-like macro from the header, such as `#define MAX 64`.
type macro struct {
	name string
	body string
	file string

	// Set for a macro that takes arguments.
	function bool
}

// The C compiler's command, replaced in tests.
var findCompiler = func() ([]string, error) { return cc.Command() }

var (
	availableOnce sync.Once
	availableErr  error
)

// Reports, as an error, why the C compiler can't print syntax trees as
// JSON, which `vex bind c` needs; nil when it can.
func Available() error {
	availableOnce.Do(func() {
		dir, err := os.MkdirTemp("", "vex-bind-")
		if err != nil {
			availableErr = err
			return
		}
		defer os.RemoveAll(dir)
		src := filepath.Join(dir, "probe.c")
		if err := os.WriteFile(src, []byte("int probe(void);\n"), 0o644); err != nil {
			availableErr = err
			return
		}
		_, availableErr = astDump(src, nil)
	})
	return availableErr
}

// Runs the C compiler with [args] on [src], returning what it printed on
// standard output and standard error.
func runCompiler(src string, flags []string, args ...string) (stdout, stderr []byte, err error) {
	command, err := findCompiler()
	if err != nil {
		return nil, nil, err
	}
	all := append(append(command[1:len(command):len(command)], "-x", "c", "-std=gnu11"), flags...)
	all = append(all, args...)
	all = append(all, src)
	cmd := exec.Command(command[0], all...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	if err != nil && out.Len() == 0 {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return nil, nil, fmt.Errorf("running the C compiler (%s): %w", command[0], err)
		}
	}
	return out.Bytes(), errOut.Bytes(), err
}

// Returns the syntax tree clang prints for [src], and the lines of [src]
// with errors.
func astDump(src string, flags []string) (*node, error) {
	tree, _, err := astDumpLines(src, flags)
	return tree, err
}

var (
	anyError   = regexp.MustCompile(`(?m)^.*: (?:fatal )?error: .*$`)
	probeError = regexp.MustCompile(`vexbind\.c:(\d+):\d+: (?:fatal )?error: `)
)

// Like [astDump], also returning the lines of [src] after its first with
// errors: the macro probes that aren't values. Errors anywhere else fail.
func astDumpLines(src string, flags []string) (*node, map[int]bool, error) {
	out, errOut, err := runCompiler(src, flags, "-fsyntax-only", "-ferror-limit=0", "-w", "-Xclang", "-ast-dump=json")
	if len(bytes.TrimSpace(out)) == 0 {
		command, _ := findCompiler()
		name := "the C compiler"
		if len(command) > 0 {
			name = command[0]
		}
		msg := strings.TrimSpace(string(errOut))
		if err == nil {
			msg = "it printed nothing"
		}
		return nil, nil, fmt.Errorf("vex bind c needs clang, which prints C syntax trees as JSON; %s can't: %s", name, msg)
	}
	var tree node
	if jerr := json.Unmarshal(out, &tree); jerr != nil {
		return nil, nil, fmt.Errorf("reading the syntax tree clang printed: %w", jerr)
	}
	bad := map[int]bool{}
	for _, line := range anyError.FindAllString(string(errOut), -1) {
		m := probeError.FindStringSubmatch(line)
		n := 0
		if m != nil {
			n, _ = strconv.Atoi(m[1])
		}
		if n <= 1 {
			return nil, nil, fmt.Errorf("the C compiler failed on the header:\n%s", strings.TrimSpace(string(errOut)))
		}
		bad[n] = true
	}
	if err != nil && len(bad) == 0 {
		return nil, nil, fmt.Errorf("the C compiler failed on the header:\n%s", strings.TrimSpace(string(errOut)))
	}
	var cur string
	trackFiles(&tree, &cur)
	return &tree, bad, nil
}

// Returns the object-like and function-like macros defined after [src]
// starts, and the files it includes, from the preprocessor's output.
func macros(src string, flags []string) ([]macro, []string, error) {
	out, errOut, err := runCompiler(src, flags, "-E", "-dD")
	if err != nil {
		return nil, nil, fmt.Errorf("the C compiler failed on the header:\n%s", strings.TrimSpace(string(errOut)))
	}
	var list []macro
	index := map[string]int{}
	var files []string
	seen := map[string]bool{}
	file := ""
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "# "):
			// A line marker: # 12 "file.h" 1 3
			rest := strings.TrimSpace(line[2:])
			_, rest, _ = strings.Cut(rest, " ")
			if q, ok := quotedPrefix(rest); ok {
				file = q
				if !strings.HasPrefix(q, "<") && !seen[q] {
					seen[q] = true
					files = append(files, q)
				}
			}
		case strings.HasPrefix(line, "#define "):
			def := line[len("#define "):]
			end := strings.IndexAny(def, " (")
			m := macro{name: def, file: file}
			if end >= 0 {
				m.name = def[:end]
				m.function = def[end] == '('
				m.body = strings.TrimSpace(def[end:])
			}
			if i, ok := index[m.name]; ok {
				list[i] = m
				continue
			}
			index[m.name] = len(list)
			list = append(list, m)
		case strings.HasPrefix(line, "#undef "):
			name := strings.TrimSpace(line[len("#undef "):])
			if i, ok := index[name]; ok {
				list[i].name = ""
				delete(index, name)
			}
		}
	}
	return list, files, sc.Err()
}

// Returns the C string literal [s] starts with, unquoted.
func quotedPrefix(s string) (string, bool) {
	if !strings.HasPrefix(s, `"`) {
		return "", false
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			q, err := strconv.Unquote(s[:i+1])
			return q, err == nil
		}
	}
	return "", false
}
