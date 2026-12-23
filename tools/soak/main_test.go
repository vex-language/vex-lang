package main

import (
	"fmt"
	"strings"
	"testing"
)

func ev(action, pkg, test, output string) string {
	return fmt.Sprintf(`{"Action":%q,"Package":%q,"Test":%q,"Output":%q}`, action, pkg, test, output)
}

func TestNormalizeIgnoresWhatChanges(t *testing.T) {
	a := Normalize("golden: /tmp/vex-123/sqlite_turns still running after 3m0s, killed at 0x7ffee12 (pid 4411)")
	b := Normalize("golden: /var/folders/x1/T/vex-987/sqlite_turns still running after 3m0s, killed at 0x10ab (pid 77)")
	if a != b {
		t.Fatalf("lines differ:\n%s\n%s", a, b)
	}
	if !strings.Contains(a, "still running after <dur>") {
		t.Fatalf("duration kept: %s", a)
	}
	w := Normalize(`C:\Users\runner\AppData\Local\Temp\x\a.exe exited 3 after 12.5s`)
	if w != "<path> exited N after <dur>" {
		t.Fatalf("got %q", w)
	}
	if Normalize("want 3 items, got 4") == Normalize("index out of range") {
		t.Fatal("different failures normalized to one line")
	}
}

func TestSignatureNamesWorkloadTestAndLine(t *testing.T) {
	s := Signature("full", "TestExamples/sqlite", "x")
	if len(s) != 12 {
		t.Fatalf("signature %q", s)
	}
	if s != Signature("full", "TestExamples/sqlite", "x") {
		t.Fatal("not stable")
	}
	for _, other := range []string{
		Signature("gc-stress", "TestExamples/sqlite", "x"),
		Signature("full", "TestExamples/sqlite_turns", "x"),
		Signature("full", "TestExamples/sqlite", "y"),
	} {
		if other == s {
			t.Fatal("signature ignores a field")
		}
	}
}

func TestParseReportsLeafTests(t *testing.T) {
	pkg := "example.com/tests"
	in := strings.Join([]string{
		ev("run", pkg, "TestExamples", ""),
		ev("run", pkg, "TestExamples/sqlite_turns", ""),
		ev("output", pkg, "TestExamples/sqlite_turns", "=== RUN   TestExamples/sqlite_turns\n"),
		ev("output", pkg, "TestExamples/sqlite_turns", "    golden_test.go:412: output differs at line 3\n"),
		ev("output", pkg, "TestExamples/sqlite_turns", "    golden_test.go:413: want true\n"),
		ev("fail", pkg, "TestExamples/sqlite_turns", ""),
		ev("pass", pkg, "TestExamples/hello", ""),
		ev("fail", pkg, "TestExamples", ""),
		ev("fail", pkg, "", ""),
	}, "\n")
	got, err := ParseTestJSON(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Test != "TestExamples/sqlite_turns" || got[0].Line != "output differs at line 3" || got[0].Timeout {
		t.Fatalf("got %+v", got)
	}
}

func TestParseReportsAHang(t *testing.T) {
	pkg := "example.com/tests"
	in := strings.Join([]string{
		ev("output", pkg, "TestExamples/isolates_deep", "    golden_test.go:90: ../tests/isolates_deep still running after 3m0s, killed after asking for its task stacks\n"),
		ev("fail", pkg, "TestExamples/isolates_deep", ""),
		ev("fail", pkg, "", ""),
	}, "\n")
	got, _ := ParseTestJSON(strings.NewReader(in))
	if len(got) != 1 || !got[0].Timeout {
		t.Fatalf("got %+v", got)
	}
}

func TestParseReportsAPackageTimeout(t *testing.T) {
	pkg := "example.com/cmd"
	in := strings.Join([]string{
		ev("output", pkg, "", "panic: test timed out after 20m0s\n"),
		ev("output", pkg, "", "\trunning tests:\n"),
		ev("output", pkg, "", "\t\tTestXcodeApp (19m58s)\n"),
		ev("output", pkg, "", "\t\tTestDAP (2m1s)\n"),
		ev("output", pkg, "", "\n"),
		ev("output", pkg, "", "goroutine 1 [running]:\n"),
		ev("fail", pkg, "", ""),
	}, "\n")
	got, _ := ParseTestJSON(strings.NewReader(in))
	if len(got) != 2 || got[0].Test != "TestDAP" || got[1].Test != "TestXcodeApp" || !got[0].Timeout {
		t.Fatalf("got %+v", got)
	}
}

func TestParseReportsATimeoutInsideATest(t *testing.T) {
	// The form go test -json gives: the panic is the running test's
	// output, and the test never ends.
	pkg := "example.com/tests"
	in := strings.Join([]string{
		ev("run", pkg, "TestHang", ""),
		ev("output", pkg, "TestHang", "=== RUN   TestHang\n"),
		ev("output", pkg, "TestHang", "panic: test timed out after 2s\n"),
		ev("output", pkg, "TestHang", "\trunning tests:\n"),
		ev("output", pkg, "TestHang", "\t\tTestHang (2s)\n"),
		ev("output", pkg, "TestHang", "\n"),
		ev("output", pkg, "TestHang", "goroutine 2 [running]:\n"),
		ev("output", pkg, "", "FAIL\texample.com/tests\t2.168s\n"),
		ev("fail", pkg, "", ""),
	}, "\n")
	got, _ := ParseTestJSON(strings.NewReader(in))
	if len(got) != 1 || got[0].Test != "TestHang" || !got[0].Timeout {
		t.Fatalf("got %+v", got)
	}
}

func TestParseReportsATimeoutAfterAFailure(t *testing.T) {
	// A test failed, then another hung until the package timed out: both
	// are failures, and the hang is a timeout.
	pkg := "example.com/tests"
	in := strings.Join([]string{
		ev("run", pkg, "TestBad", ""),
		ev("output", pkg, "TestBad", "    p_test.go:8: planted crash\n"),
		ev("fail", pkg, "TestBad", ""),
		ev("run", pkg, "TestHang", ""),
		ev("output", pkg, "TestHang", "panic: test timed out after 3s\n"),
		ev("output", pkg, "TestHang", "\trunning tests:\n"),
		ev("output", pkg, "TestHang", "\t\tTestHang (3s)\n"),
		ev("fail", pkg, "", ""),
	}, "\n")
	got, _ := ParseTestJSON(strings.NewReader(in))
	if len(got) != 2 || got[0].Test != "TestBad" || got[1].Test != "TestHang" || !got[1].Timeout {
		t.Fatalf("got %+v", got)
	}
}

func TestParseReportsAPanic(t *testing.T) {
	pkg := "example.com/tests"
	in := strings.Join([]string{
		ev("run", pkg, "TestA", ""),
		ev("run", pkg, "TestA/sub", ""),
		ev("output", pkg, "TestA/sub", "panic: runtime error: index out of range [3] with length 3\n"),
		ev("fail", pkg, "", ""),
	}, "\n")
	got, _ := ParseTestJSON(strings.NewReader(in))
	if len(got) != 1 || got[0].Test != "TestA/sub" || got[0].Timeout || !strings.Contains(got[0].Line, "index out of range") {
		t.Fatalf("got %+v", got)
	}
}

func TestParseReportsABuildFailure(t *testing.T) {
	in := "# example.com/tests\ntests/x_test.go:3:1: syntax error\n" + ev("fail", "example.com/tests", "", "")
	got, _ := ParseTestJSON(strings.NewReader(in))
	if len(got) != 1 || !strings.Contains(got[0].Line, "syntax error") {
		t.Fatalf("got %+v", got)
	}
}

func TestParsePassingRunHasNoFailures(t *testing.T) {
	in := ev("pass", "p", "TestA", "") + "\n" + ev("pass", "p", "", "")
	got, _ := ParseTestJSON(strings.NewReader(in))
	if len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func samplesOf(values []float64, step int64) []Sample {
	var s []Sample
	for i, v := range values {
		s = append(s, Sample{At: int64(i) * step, Program: "net_load", Metric: "mem_kb", Value: v})
	}
	return s
}

func flat(n int, v float64) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = v
	}
	return out
}

func TestPlateauPassesAFlatProgram(t *testing.T) {
	// 5 hours of samples every 5 minutes.
	v := flat(61, 100_000)
	v[20] = 104_000
	res, err := CheckPlateau(samplesOf(v, 300), mustWindow(t, "1h:2h"), mustWindow(t, "4h:5h"), 5, 0)
	if err != nil || len(res) != 1 || res[0].Breach {
		t.Fatalf("res %+v err %v", res, err)
	}
}

func TestPlateauCatchesALeak(t *testing.T) {
	var v []float64
	for i := 0; i <= 60; i++ {
		v = append(v, 100_000*(1+0.02*float64(i)/12)) // 2% an hour
	}
	res, err := CheckPlateau(samplesOf(v, 300), mustWindow(t, "1h:2h"), mustWindow(t, "4h:5h"), 5, 0)
	if err != nil || len(res) != 1 || !res[0].Breach {
		t.Fatalf("res %+v err %v", res, err)
	}
}

func TestPlateauFromTheEnd(t *testing.T) {
	v := flat(12*48+1, 100_000) // 48 hours
	v[len(v)-1] = 106_000
	res, err := CheckPlateau(samplesOf(v, 300), mustWindow(t, "12h:24h"), mustWindow(t, "-24h:"), 5, 0)
	if err != nil || !res[0].Breach {
		t.Fatalf("res %+v err %v", res, err)
	}
}

func TestPlateauIgnoresSmallGrowth(t *testing.T) {
	// 10 KB growing 30%: noise in a small live set, under the floor.
	v := flat(61, 10_000)
	v[55] = 13_000
	s := samplesOf(v, 300)
	for i := range s {
		s[i].Metric = "live_bytes"
	}
	res, err := CheckPlateau(s, mustWindow(t, "1h:2h"), mustWindow(t, "4h:5h"), 5, 1<<20)
	if err != nil || res[0].Breach {
		t.Fatalf("res %+v err %v", res, err)
	}
	// The same percentage on 100 MB is over the floor.
	for i := range s {
		s[i].Value *= 10_000
	}
	res, _ = CheckPlateau(s, mustWindow(t, "1h:2h"), mustWindow(t, "4h:5h"), 5, 1<<20)
	if !res[0].Breach {
		t.Fatal("a 30% growth of 100 MB passed")
	}
}

func TestPlateauRefusesTooFewSamples(t *testing.T) {
	_, err := CheckPlateau(samplesOf(flat(20, 1), 300), mustWindow(t, "1h:2h"), mustWindow(t, "4h:5h"), 5, 0)
	if err == nil {
		t.Fatal("a run too short to check passed")
	}
}

func mustWindow(t *testing.T, s string) Window {
	t.Helper()
	w, err := ParseWindow(s)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

type fakeIssue struct {
	title, body string
	open        bool
	comments    []string
}

type fakeIssues struct{ list []*fakeIssue }

func (f *fakeIssues) Find(sig string) (int, bool, error) {
	for i, is := range f.list {
		if strings.Contains(is.body, "Signature: `"+sig+"`") {
			return i + 1, is.open, nil
		}
	}
	return 0, false, nil
}
func (f *fakeIssues) Create(title, body string) (int, error) {
	f.list = append(f.list, &fakeIssue{title: title, body: body, open: true})
	return len(f.list), nil
}
func (f *fakeIssues) Comment(n int, body string) error {
	f.list[n-1].comments = append(f.list[n-1].comments, body)
	return nil
}
func (f *fakeIssues) Reopen(n int) error { f.list[n-1].open = true; return nil }

func rec(workload, lane, test, line string) Record {
	c := &context{workload: workload, lane: lane, platform: lane, round: 1}
	return c.record(test, line, "log", false)
}

func TestLedgerOpensOnceThenComments(t *testing.T) {
	is := &fakeIssues{}
	crash := func(lane string) Record { return rec("full", lane, "TestExamples/planted", "planted crash at 0x1234") }
	// Two rounds of one run on two platforms make one issue.
	out, err := Keep(GroupRecords([]Record{crash("linux-x64"), crash("windows-x64")}), nil, is)
	if err != nil || len(is.list) != 1 || out[0].Action != "opened" || !out[0].Red {
		t.Fatalf("out %+v, %d issues, err %v", out, len(is.list), err)
	}
	if !strings.Contains(is.list[0].body, "linux-x64") || !strings.Contains(is.list[0].body, "windows-x64") {
		t.Fatalf("body misses a platform:\n%s", is.list[0].body)
	}
	// A later run comments, and reopens a closed issue.
	is.list[0].open = false
	out, _ = Keep(GroupRecords([]Record{crash("macos-arm64")}), nil, is)
	if len(is.list) != 1 || out[0].Action != "reopened, commented" || !is.list[0].open || len(is.list[0].comments) != 1 {
		t.Fatalf("out %+v issues %+v", out, is.list)
	}
}

func TestLedgerMarksKnownLimits(t *testing.T) {
	r := rec("gc-stress", "macos-x64", "TestExamples/isolates_deep", "still running after 3m0s")
	known, err := ReadKnown(strings.NewReader("# limits\n" + r.Signature + " 61 Intel GC stress timeouts\n"))
	if err != nil {
		t.Fatal(err)
	}
	is := &fakeIssues{}
	out, _ := Keep(GroupRecords([]Record{r}), known, is)
	if out[0].Red || !out[0].Known || !strings.Contains(is.list[0].body, "row 61") {
		t.Fatalf("out %+v body %s", out, is.list[0].body)
	}
	other := rec("gc-stress", "macos-x64", "TestExamples/isolates_move", "still running after 3m0s")
	out, _ = Keep(GroupRecords([]Record{other}), known, is)
	if !out[0].Red {
		t.Fatal("a timeout not in known.txt wasn't red")
	}
}

func TestReadKnownRejectsBadLines(t *testing.T) {
	if _, err := ReadKnown(strings.NewReader("abc 61\n")); err == nil {
		t.Fatal("short signature accepted")
	}
}
