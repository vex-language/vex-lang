package extensions

import (
	"encoding/json"
	"fmt"
	"strings"
)

// The outcome of one of an extension's `vex doctor` checks.
type Result struct {
	ID string `json:"id"`

	// One of "ok", "warning", "error" and "skipped".
	Status  string `json:"status"`
	Summary string `json:"summary"`
	Details string `json:"details"`
	Fix     string `json:"fix"`
}

// The statuses a [Result] may have.
var statuses = []string{"ok", "warning", "error", "skipped"}

// Returns the arguments that run the extension's checks: `doctor --json`
// and the id of each.
func (e *Extension) DoctorArgs() []string {
	args := []string{"doctor", "--json"}
	for _, c := range e.Checks {
		args = append(args, c.ID)
	}
	return args
}

// Reads the output of `<exec> doctor --json <id>...`, one JSON object per
// line, and returns a result for each of the extension's checks, in
// order. A check whose line is malformed, or that has no line, gets an
// "error" result saying so; the others keep theirs.
func (e *Extension) ParseDoctor(out string) []Result {
	got := map[string]Result{}
	var stray []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var r Result
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			// The id may still be readable when another field is wrong.
			var id struct {
				ID string `json:"id"`
			}
			if json.Unmarshal([]byte(line), &id) == nil && e.hasCheck(id.ID) {
				got[id.ID] = malformed(id.ID, line, err.Error())
			} else {
				stray = append(stray, line)
			}
			continue
		}
		if !e.hasCheck(r.ID) {
			stray = append(stray, line)
			continue
		}
		if _, dup := got[r.ID]; dup {
			got[r.ID] = malformed(r.ID, line, "a second result for the check")
			continue
		}
		known := false
		for _, s := range statuses {
			known = known || r.Status == s
		}
		if !known {
			got[r.ID] = malformed(r.ID, line, fmt.Sprintf("status %q isn't one of %s", r.Status, strings.Join(statuses, ", ")))
			continue
		}
		got[r.ID] = r
	}
	results := make([]Result, 0, len(e.Checks))
	for _, c := range e.Checks {
		r, ok := got[c.ID]
		if !ok {
			r = Result{ID: c.ID, Status: "error", Summary: "the extension printed no result for this check"}
			if len(stray) > 0 {
				r.Details = "It printed:\n" + strings.Join(stray, "\n")
			}
		}
		results = append(results, r)
	}
	return results
}

// Reports whether the extension has a doctor check with id [id].
func (e *Extension) hasCheck(id string) bool {
	for _, c := range e.Checks {
		if c.ID == id {
			return true
		}
	}
	return false
}

// Returns the error result of check [id] whose output [line] couldn't be
// read, for the reason [why].
func malformed(id, line, why string) Result {
	return Result{ID: id, Status: "error", Summary: "the extension's result can't be read: " + why, Details: line}
}
