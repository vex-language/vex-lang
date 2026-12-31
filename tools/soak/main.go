// Command soak records the failures of soak runs and keeps their issues.
//
//	go run ./tools/soak record -workload W -lane L -log out.json -out records.jsonl
//	go run ./tools/soak plateau -samples mem.csv -early 1h-2h -late 4h-5h -bound 5 -out records.jsonl
//	go run ./tools/soak ledger -records dir -known tools/soak/known.txt [-dry]
//	go run ./tools/soak note -workload W -test T -line L [-excerpt file] -out records.jsonl
//
// record reads the output of `go test -json` and writes one record per
// failing test, with a signature that ignores addresses, numbers, paths
// and durations, so the same failure on another day or platform matches.
// plateau checks a program's memory samples against the soak's rule 5.
// note records a failure the harness found outside go test, such as a
// long-running program that stopped.
// ledger opens a `soak` issue for each new signature and comments on the
// issue of one seen before; it never closes or classifies an issue.
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// A Record is one failure seen in a soak round.
type Record struct {
	Workload  string `json:"workload"`
	Lane      string `json:"lane"`
	Platform  string `json:"platform"`
	Commit    string `json:"commit"`
	Round     int    `json:"round"`
	Seed      string `json:"seed,omitempty"`
	Test      string `json:"test"`
	Line      string `json:"line"`
	Signature string `json:"signature"`
	Timeout   bool   `json:"timeout,omitempty"`
	Excerpt   string `json:"excerpt"`
	RunURL    string `json:"run_url,omitempty"`
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: soak record|plateau|ledger|note [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "record":
		err = recordCmd(os.Args[2:])
	case "plateau":
		err = plateauCmd(os.Args[2:])
	case "ledger":
		err = ledgerCmd(os.Args[2:])
	case "note":
		err = noteCmd(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		var breach breachError
		if errors.As(err, &breach) {
			fmt.Fprintln(os.Stderr, "soak:", err)
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "soak:", err)
		os.Exit(2)
	}
}

// A breachError reports a check that found a red, as opposed to a usage
// or input error.
type breachError struct{ msg string }

func (e breachError) Error() string { return e.msg }

// context holds the fields every record of a round shares.
type context struct {
	workload, lane, platform, commit, seed, runURL string
	round                                          int
}

func contextFlags(fs *flag.FlagSet) *context {
	c := &context{}
	fs.StringVar(&c.workload, "workload", "", "workload name, part of the signature")
	fs.StringVar(&c.lane, "lane", "", "lane name")
	fs.StringVar(&c.platform, "platform", "", "platform name")
	fs.StringVar(&c.commit, "commit", os.Getenv("GITHUB_SHA"), "commit under test")
	fs.StringVar(&c.seed, "seed", "", "seed of the round, if any")
	fs.StringVar(&c.runURL, "run-url", runURL(), "link to the run")
	fs.IntVar(&c.round, "round", 0, "round number")
	return c
}

func runURL() string {
	server, repo, id := os.Getenv("GITHUB_SERVER_URL"), os.Getenv("GITHUB_REPOSITORY"), os.Getenv("GITHUB_RUN_ID")
	if server == "" || repo == "" || id == "" {
		return ""
	}
	return server + "/" + repo + "/actions/runs/" + id
}

func (c *context) record(test, line, excerpt string, timeout bool) Record {
	norm := Normalize(line)
	return Record{
		Workload: c.workload, Lane: c.lane, Platform: c.platform, Commit: c.commit,
		Round: c.round, Seed: c.seed, Test: test, Line: norm,
		Signature: Signature(c.workload, test, norm), Timeout: timeout,
		Excerpt: excerpt, RunURL: c.runURL,
	}
}

func recordCmd(args []string) error {
	fs := flag.NewFlagSet("record", flag.ExitOnError)
	c := contextFlags(fs)
	logPath := fs.String("log", "", "output of go test -json")
	out := fs.String("out", "", "file to append records to (JSON lines)")
	exit := fs.Int("exit", 0, "exit status of go test; a non-zero status with no failing test is recorded too")
	fs.Parse(args)
	if c.workload == "" || *logPath == "" || *out == "" {
		return errors.New("record needs -workload, -log and -out")
	}
	f, err := os.Open(*logPath)
	if err != nil {
		return err
	}
	defer f.Close()
	failures, err := ParseTestJSON(f)
	if err != nil {
		return err
	}
	var recs []Record
	for _, fl := range failures {
		recs = append(recs, c.record(fl.Test, fl.Line, fl.Excerpt, fl.Timeout))
	}
	if len(recs) == 0 && *exit != 0 {
		recs = append(recs, c.record("(no failing test)", fmt.Sprintf("go test exited %d", *exit), "", false))
	}
	if err := appendRecords(*out, recs); err != nil {
		return err
	}
	fmt.Printf("soak record: %d failure(s) in %s\n", len(recs), *logPath)
	if len(recs) > 0 {
		return breachError{fmt.Sprintf("%d failure(s)", len(recs))}
	}
	return nil
}

func noteCmd(args []string) error {
	fs := flag.NewFlagSet("note", flag.ExitOnError)
	c := contextFlags(fs)
	test := fs.String("test", "", "what failed")
	line := fs.String("line", "", "the failure, in one line")
	excerptPath := fs.String("excerpt", "", "file holding the details, if any")
	out := fs.String("out", "", "file to append the record to")
	fs.Parse(args)
	if c.workload == "" || *test == "" || *line == "" || *out == "" {
		return errors.New("note needs -workload, -test, -line and -out")
	}
	excerpt := ""
	if *excerptPath != "" {
		b, err := os.ReadFile(*excerptPath)
		if err != nil {
			return err
		}
		excerpt = string(b)
	}
	return appendRecords(*out, []Record{c.record(*test, *line, excerpt, false)})
}

func appendRecords(path string, recs []Record) error {
	if len(recs) == 0 {
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, r := range recs {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return nil
}

// A Failure is one failing test found in go test output.
type Failure struct {
	Test    string
	Line    string
	Excerpt string
	Timeout bool
}

type testEvent struct {
	Action  string
	Package string
	Test    string
	Output  string
}

var (
	fileLine     = regexp.MustCompile(`^\s*[\w.-]+\.go:\d+: (.*)$`)
	timedOut     = regexp.MustCompile(`^panic: test timed out after`)
	stillRunning = regexp.MustCompile(`still running after|timed out|deadline exceeded`)
	runningTest  = regexp.MustCompile(`^\s+(Test\S+|Fuzz\S+) \(`)
)

// ParseTestJSON returns the failing leaf tests in the output of
// `go test -json`. A test that fails only because a subtest failed isn't
// reported again. A package that timed out reports the tests still
// running, marked as timeouts. Lines that aren't JSON, such as build
// errors, are kept for a package that failed without a failing test.
func ParseTestJSON(r io.Reader) ([]Failure, error) {
	output := map[string][]string{} // package + "\x00" + test
	var failed []testEvent
	var started []testEvent
	finished := map[string]bool{}
	pkgOut := map[string][]string{}
	var loose []string
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		line := sc.Bytes()
		var ev testEvent
		if len(line) == 0 || line[0] != '{' || json.Unmarshal(line, &ev) != nil {
			loose = append(loose, string(line)+"\n")
			continue
		}
		key := ev.Package + "\x00" + ev.Test
		switch ev.Action {
		case "output":
			if ev.Test == "" {
				pkgOut[ev.Package] = append(pkgOut[ev.Package], ev.Output)
			} else {
				output[key] = append(output[key], ev.Output)
			}
		case "run":
			started = append(started, ev)
		case "fail":
			failed = append(failed, ev)
			finished[key] = true
		case "pass", "skip":
			finished[key] = true
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	failedTests := map[string]bool{}
	for _, ev := range failed {
		if ev.Test != "" {
			failedTests[ev.Package+"\x00"+ev.Test] = true
		}
	}
	var out []Failure
	pkgHasTest := map[string]bool{}
	for _, ev := range failed {
		if ev.Test == "" {
			continue
		}
		pkgHasTest[ev.Package] = true
		if hasFailedChild(failedTests, ev.Package, ev.Test) {
			continue
		}
		lines := output[ev.Package+"\x00"+ev.Test]
		first, timeout := firstError(lines)
		out = append(out, Failure{Test: ev.Test, Line: first, Excerpt: excerpt(lines), Timeout: timeout})
	}
	for _, ev := range failed {
		if ev.Test != "" {
			continue
		}
		// A timeout or a panic ends the package without ending its tests,
		// and their output holds the panic, also when other tests of the
		// package failed before it.
		lines := pkgOut[ev.Package]
		var unfinished []string
		for _, st := range started {
			k := st.Package + "\x00" + st.Test
			if st.Package == ev.Package && !finished[k] {
				unfinished = append(unfinished, st.Test)
				lines = append(lines, output[k]...)
			}
		}
		if t := timedOutTests(lines); len(t) > 0 {
			for _, name := range t {
				out = append(out, Failure{Test: name, Line: "test timed out", Excerpt: excerpt(lines), Timeout: true})
			}
			continue
		}
		if len(unfinished) == 0 && pkgHasTest[ev.Package] {
			continue
		}
		if len(unfinished) > 0 {
			first, timeout := firstError(lines)
			for _, name := range unfinished {
				if !hasUnfinishedChild(unfinished, name) {
					out = append(out, Failure{Test: name, Line: first, Excerpt: excerpt(lines), Timeout: timeout})
				}
			}
			continue
		}
		if len(lines) == 0 {
			lines = loose
		}
		first, timeout := firstError(lines)
		out = append(out, Failure{Test: "(package " + ev.Package + ")", Line: first, Excerpt: excerpt(lines), Timeout: timeout})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Test < out[j].Test })
	return out, nil
}

func hasFailedChild(failed map[string]bool, pkg, test string) bool {
	prefix := pkg + "\x00" + test + "/"
	for k := range failed {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

func hasUnfinishedChild(names []string, test string) bool {
	for _, n := range names {
		if strings.HasPrefix(n, test+"/") {
			return true
		}
	}
	return false
}

// firstError returns the first line that reports the failure: the first
// `file.go:N: message` line, else the first line that isn't a status line.
func firstError(lines []string) (string, bool) {
	for _, l := range lines {
		l = strings.TrimRight(l, "\n")
		if m := fileLine.FindStringSubmatch(l); m != nil {
			return m[1], stillRunning.MatchString(m[1])
		}
	}
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "# ") || strings.HasPrefix(t, "=== ") || strings.HasPrefix(t, "--- ") || t == "FAIL" || strings.HasPrefix(t, "FAIL\t") || strings.HasPrefix(t, "exit status") {
			continue
		}
		return t, stillRunning.MatchString(t) || timedOut.MatchString(t)
	}
	return "(no output)", false
}

func timedOutTests(lines []string) []string {
	var names []string
	in := false
	for _, l := range lines {
		if timedOut.MatchString(l) {
			in = true
			continue
		}
		if !in {
			continue
		}
		if m := runningTest.FindStringSubmatch(l); m != nil {
			names = append(names, m[1])
		} else if strings.TrimSpace(l) != "running tests:" && strings.TrimSpace(l) != "" {
			break
		}
	}
	return names
}

func excerpt(lines []string) string {
	const max = 60
	if len(lines) > max {
		lines = append(lines[:max/2:max/2], append([]string{"[...]\n"}, lines[len(lines)-max/2:]...)...)
	}
	s := strings.Join(lines, "")
	if len(s) > 6000 {
		s = s[:6000] + "\n[cut]\n"
	}
	return s
}

var normalizers = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`0x[0-9a-fA-F]+`), "0x?"},
	{regexp.MustCompile(`(?i)[a-z]:\\[^\s"']*`), "<path>"},
	{regexp.MustCompile(`(/[\w.@+-]+){2,}/?`), "<path>"},
	{regexp.MustCompile(`\b\d+(\.\d+)?(ns|µs|us|ms|s|m|h)\b`), "<dur>"},
	{regexp.MustCompile(`\b\d+(m\d+(\.\d+)?s)\b`), "<dur>"},
	{regexp.MustCompile(`\d+`), "N"},
	{regexp.MustCompile(`\s+`), " "},
}

// Normalize replaces the parts of a failure line that change from run to
// run (addresses, paths, durations and numbers) with placeholders.
func Normalize(line string) string {
	s := strings.TrimSpace(line)
	for _, n := range normalizers {
		s = n.re.ReplaceAllString(s, n.with)
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// Signature returns the identity of a failure: a hash of the workload, the
// test and the normalized line.
func Signature(workload, test, normLine string) string {
	sum := sha256.Sum256([]byte(workload + "\x00" + test + "\x00" + normLine))
	return hex.EncodeToString(sum[:])[:12]
}

// readRecords reads every *.jsonl file under dir, which is missing when no
// job uploaded records.
func readRecords(dir string) ([]Record, error) {
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var recs []Record
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		dec := json.NewDecoder(f)
		for {
			var r Record
			if err := dec.Decode(&r); err == io.EOF {
				break
			} else if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			recs = append(recs, r)
		}
		return nil
	})
	return recs, err
}
