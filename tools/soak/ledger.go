package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
)

// A Known is an approved known limit: a signature and its ledger row.
type Known struct {
	Signature, Row, Note string
}

// ReadKnown reads known.txt: one limit per line as a signature, the
// ledger row and a note; '#' starts a comment.
func ReadKnown(r io.Reader) (map[string]Known, error) {
	out := map[string]Known{}
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if i := strings.Index(line, "#"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 || len(f[0]) != 12 {
			return nil, fmt.Errorf("known.txt:%d: want <12-hex signature> <row> [note]", n)
		}
		out[f[0]] = Known{Signature: f[0], Row: f[1], Note: strings.Join(f[2:], " ")}
	}
	return out, sc.Err()
}

// An Issues is where the ledger keeps its issues.
type Issues interface {
	// Find returns the number of the issue for a signature and whether it
	// is open, or 0 if there is none.
	Find(sig string) (num int, open bool, err error)
	Create(title, body string) (int, error)
	Comment(num int, body string) error
	Reopen(num int) error
}

// A Group is the records of one signature in one run.
type Group struct {
	Signature string
	Records   []Record
}

// GroupRecords groups records by signature, in signature order.
func GroupRecords(recs []Record) []Group {
	by := map[string][]Record{}
	for _, r := range recs {
		by[r.Signature] = append(by[r.Signature], r)
	}
	var out []Group
	for sig, rs := range by {
		out = append(out, Group{sig, rs})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Signature < out[j].Signature })
	return out
}

// An Outcome says what the ledger did for one signature.
type Outcome struct {
	Signature string
	Issue     int
	Action    string // opened, commented, reopened
	Known     bool
	Red       bool
}

// Keep opens or comments on the issue of each group. Groups that match a
// known limit are recorded, marked as known, and aren't red.
func Keep(groups []Group, known map[string]Known, is Issues) ([]Outcome, error) {
	var out []Outcome
	for _, g := range groups {
		k, isKnown := known[g.Signature]
		num, open, err := is.Find(g.Signature)
		if err != nil {
			return out, err
		}
		o := Outcome{Signature: g.Signature, Known: isKnown, Red: !isKnown}
		if num == 0 {
			num, err = is.Create(issueTitle(g.Records[0]), issueBody(g, k, isKnown))
			if err != nil {
				return out, err
			}
			o.Action = "opened"
		} else {
			if !open {
				if err := is.Reopen(num); err != nil {
					return out, err
				}
				o.Action = "reopened, "
			}
			if err := is.Comment(num, commentBody(g, k, isKnown)); err != nil {
				return out, err
			}
			o.Action += "commented"
		}
		o.Issue = num
		out = append(out, o)
	}
	return out, nil
}

func issueTitle(r Record) string {
	t := "soak: " + r.Test + ": " + r.Line
	if len(t) > 120 {
		t = t[:117] + "..."
	}
	return t
}

func seenLines(g Group) string {
	var b strings.Builder
	for _, r := range g.Records {
		fmt.Fprintf(&b, "- lane `%s`, platform `%s`, round %d", r.Lane, r.Platform, r.Round)
		if r.Seed != "" {
			fmt.Fprintf(&b, ", seed `%s`", r.Seed)
		}
		if r.Timeout {
			b.WriteString(", timeout")
		}
		if r.Commit != "" {
			fmt.Fprintf(&b, ", commit %s", r.Commit)
		}
		if r.RunURL != "" {
			fmt.Fprintf(&b, ", [run](%s)", r.RunURL)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func knownLine(k Known) string {
	return fmt.Sprintf("Matches the approved known limit of flake ledger row %s (tools/soak/known.txt): recorded, not a red.\n\n", k.Row)
}

func issueBody(g Group, k Known, isKnown bool) string {
	r := g.Records[0]
	var b strings.Builder
	fmt.Fprintf(&b, "Signature: `%s`\nWorkload: `%s`\nTest: `%s`\nLine: `%s`\n\n", g.Signature, r.Workload, r.Test, r.Line)
	if isKnown {
		b.WriteString(knownLine(k))
	}
	b.WriteString("Seen:\n")
	b.WriteString(seenLines(g))
	b.WriteString("\nThe harness doesn't classify or close soak issues. Part of #439.\n\n")
	fmt.Fprintf(&b, "<details><summary>Log excerpt</summary>\n\n```\n%s\n```\n</details>\n", strings.ReplaceAll(r.Excerpt, "```", "'''"))
	return b.String()
}

func commentBody(g Group, k Known, isKnown bool) string {
	var b strings.Builder
	b.WriteString("Seen again:\n")
	b.WriteString(seenLines(g))
	if isKnown {
		b.WriteString("\n")
		b.WriteString(knownLine(k))
	}
	return b.String()
}

// ghIssues keeps issues on GitHub through the gh command.
type ghIssues struct{ repo string }

func (g ghIssues) gh(args ...string) ([]byte, error) {
	if g.repo != "" {
		args = append(args, "--repo", g.repo)
	}
	cmd := exec.Command("gh", args...)
	cmd.Stderr = os.Stderr
	return cmd.Output()
}

func (g ghIssues) Find(sig string) (int, bool, error) {
	out, err := g.gh("issue", "list", "--label", "soak", "--state", "all", "--search", sig+" in:body", "--json", "number,state,body", "--limit", "20")
	if err != nil {
		return 0, false, err
	}
	var list []struct {
		Number int
		State  string
		Body   string
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return 0, false, err
	}
	for _, i := range list {
		if strings.Contains(i.Body, "Signature: `"+sig+"`") {
			return i.Number, i.State == "OPEN", nil
		}
	}
	return 0, false, nil
}

func (g ghIssues) Create(title, body string) (int, error) {
	out, err := g.gh("issue", "create", "--label", "soak", "--title", title, "--body", body)
	if err != nil {
		return 0, err
	}
	url := strings.TrimSpace(string(out))
	var n int
	if _, err := fmt.Sscanf(url[strings.LastIndex(url, "/")+1:], "%d", &n); err != nil {
		return 0, fmt.Errorf("issue create printed %q", url)
	}
	return n, nil
}

func (g ghIssues) Comment(num int, body string) error {
	_, err := g.gh("issue", "comment", fmt.Sprint(num), "--body", body)
	return err
}

func (g ghIssues) Reopen(num int) error {
	_, err := g.gh("issue", "reopen", fmt.Sprint(num))
	return err
}

// dryIssues prints what it would do.
type dryIssues struct{ next int }

func (d *dryIssues) Find(string) (int, bool, error) { return 0, false, nil }
func (d *dryIssues) Create(title, body string) (int, error) {
	d.next++
	fmt.Printf("would open issue %q\n%s\n", title, body)
	return d.next, nil
}
func (d *dryIssues) Comment(num int, body string) error {
	fmt.Printf("would comment on #%d\n%s\n", num, body)
	return nil
}
func (d *dryIssues) Reopen(num int) error { fmt.Printf("would reopen #%d\n", num); return nil }

func ledgerCmd(args []string) error {
	fs := flag.NewFlagSet("ledger", flag.ExitOnError)
	dir := fs.String("records", "", "folder holding *.jsonl records")
	knownPath := fs.String("known", "tools/soak/known.txt", "approved known limits")
	repo := fs.String("repo", os.Getenv("GITHUB_REPOSITORY"), "owner/name")
	dry := fs.Bool("dry", false, "print the issue changes instead of making them")
	fs.Parse(args)
	if *dir == "" {
		return errors.New("ledger needs -records")
	}
	f, err := os.Open(*knownPath)
	if err != nil {
		return err
	}
	known, err := ReadKnown(f)
	f.Close()
	if err != nil {
		return err
	}
	recs, err := readRecords(*dir)
	if err != nil {
		return err
	}
	var is Issues = ghIssues{*repo}
	if *dry {
		is = &dryIssues{}
	}
	outcomes, err := Keep(GroupRecords(recs), known, is)
	reds := 0
	for _, o := range outcomes {
		kind := "red"
		if o.Known {
			kind = "known"
		} else {
			reds++
		}
		fmt.Printf("%s %s: #%d %s\n", o.Signature, kind, o.Issue, o.Action)
	}
	if err != nil {
		return err
	}
	fmt.Printf("soak ledger: %d record(s), %d signature(s), %d red\n", len(recs), len(outcomes), reds)
	if reds > 0 {
		return breachError{fmt.Sprintf("%d red signature(s)", reds)}
	}
	return nil
}
