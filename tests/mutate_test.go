package tests

import (
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/diag"
)

// How long compiling one mutant may take.
const mutantLimit = 30 * time.Second

var tokenPattern = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*|[0-9][0-9._]*|"(?:[^"\\\n]|\\.)*"|\s+|.`)

var operatorSwaps = map[string][]string{
	"+": {"-", "*", "/"}, "-": {"+", "*"}, "*": {"+", "/", "%"}, "/": {"*", "%"}, "%": {"/"},
	"<": {">", "<=", "=="}, ">": {"<", ">=", "!="}, "==": {"!=", "<"}, "!=": {"=="},
	"&&": {"||"}, "||": {"&&"}, "let": {"var"}, "var": {"let"}, "true": {"false"}, "false": {"true"},
}

// Returns [src] after one small random edit: a line or token deleted,
// duplicated or swapped, or a literal or operator replaced.
func mutateOnce(r *rand.Rand, src string) string {
	if r.Intn(3) == 0 {
		lines := strings.Split(src, "\n")
		if len(lines) < 2 {
			return src
		}
		i := r.Intn(len(lines))
		switch r.Intn(3) {
		case 0:
			lines = append(lines[:i], lines[i+1:]...)
		case 1:
			lines = append(lines[:i+1], lines[i:]...)
		default:
			j := r.Intn(len(lines))
			lines[i], lines[j] = lines[j], lines[i]
		}
		return strings.Join(lines, "\n")
	}
	toks := tokenPattern.FindAllString(src, -1)
	var idx []int
	for i, tk := range toks {
		if strings.TrimSpace(tk) != "" {
			idx = append(idx, i)
		}
	}
	if len(idx) < 2 {
		return src
	}
	i := idx[r.Intn(len(idx))]
	switch r.Intn(5) {
	case 0:
		toks = append(toks[:i], toks[i+1:]...)
	case 1:
		toks = append(toks[:i+1], toks[i:]...)
	case 2:
		j := idx[r.Intn(len(idx))]
		toks[i], toks[j] = toks[j], toks[i]
	case 3:
		if tk := toks[i]; tk[0] >= '0' && tk[0] <= '9' {
			vals := []string{"0", "1", "-1", "255", "9223372036854775807", "99999999999999999999", "0.5", "1e400"}
			toks[i] = vals[r.Intn(len(vals))]
		} else if tk[0] == '"' {
			toks[i] = `""`
		}
	default:
		if alt := operatorSwaps[toks[i]]; alt != nil {
			toks[i] = alt[r.Intn(len(alt))]
		}
	}
	return strings.Join(toks, "")
}

// Returns the failure from compiling [src] as a project file, or "" if
// it compiles or reports diagnostics. Failures are a panic, a hang, or
// an error that isn't a readable diagnostic.
func mutantFailure(dir, src string) string {
	path := filepath.Join(dir, "main.vx")
	os.WriteFile(path, []byte(src), 0o644)
	done := make(chan string, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- fmt.Sprintf("panic: %v\n%s", r, debug.Stack())
			}
		}()
		_, err := compile(path)
		done <- checkMutantError(src, err)
	}()
	select {
	case msg := <-done:
		return msg
	case <-time.After(mutantLimit):
		return fmt.Sprintf("no result within %v", mutantLimit)
	}
}

// Returns a complaint if [err] isn't an error a user can read.
func checkMutantError(src string, err error) string {
	if err == nil {
		return ""
	}
	if err.Error() == "" {
		return "empty error"
	}
	var list diag.List
	if errors.As(err, &list) {
		file := diag.NewFile("main.vx", src)
		for _, d := range list {
			if d.Message == "" {
				return fmt.Sprintf("diagnostic without a message: %+v", d)
			}
			diag.Format(file, d, false)
		}
	}
	return ""
}

// Shrinks [src] by dropping lines while it still fails.
func minimizeMutant(dir, src string) string {
	lines := strings.Split(src, "\n")
	deadline := time.Now().Add(time.Minute)
	for changed := true; changed && time.Now().Before(deadline); {
		changed = false
		for i := 0; i < len(lines) && time.Now().Before(deadline); i++ {
			try := append(append([]string{}, lines[:i]...), lines[i+1:]...)
			if mutantFailure(dir, strings.Join(try, "\n")) != "" {
				lines, changed = try, true
				i--
			}
		}
	}
	return strings.Join(lines, "\n")
}

// Compiles small random edits of every tests/run program. A mutant may
// compile or be rejected with diagnostics, but must never panic, hang
// or fail with an unreadable error. A failing mutant is minimised and
// saved under tests/testdata/mutants.
//
// VEX_MUTANTS sets the mutants per program (default 1), VEX_DIFF_SEED
// the base seed and VEX_DIFF_SHARD="i/n" splits the programs across jobs.
func TestMutatedPrograms(t *testing.T) {
	per := 1
	if v := os.Getenv("VEX_MUTANTS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			t.Fatalf("bad VEX_MUTANTS %q", v)
		}
		per = n
	}
	var base int64
	if v := os.Getenv("VEX_DIFF_SEED"); v != "" {
		base, _ = strconv.ParseInt(v, 10, 64)
	}
	shard, shards := shardSpec(t)
	paths, _ := filepath.Glob("run/*.vx")
	for n, path := range paths {
		if n%shards != shard {
			continue
		}
		orig, err := os.ReadFile(path)
		if err != nil || len(orig) > 64<<10 {
			continue
		}
		name := strings.TrimSuffix(filepath.Base(path), ".vx")
		t.Run(name, func(t *testing.T) {
			h := fnv.New64a()
			h.Write([]byte(name))
			dir := t.TempDir()
			for m := 0; m < per; m++ {
				r := rand.New(rand.NewSource(int64(h.Sum64()) + base + int64(m)))
				src := string(orig)
				for k := 1 + r.Intn(3); k > 0; k-- {
					src = mutateOnce(r, src)
				}
				msg := mutantFailure(dir, src)
				if msg == "" {
					continue
				}
				small := minimizeMutant(dir, src)
				out := filepath.Join("testdata", "mutants", fmt.Sprintf("%s_%d.vx", name, m))
				os.MkdirAll(filepath.Dir(out), 0o755)
				os.WriteFile(out, []byte(small), 0o644)
				t.Errorf("mutant %d of %s (seed offset %d): %s\nsaved %s", m, name, base, msg, out)
			}
		})
	}
}
