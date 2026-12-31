package main

import (
	"fmt"
	"os"
	"path/filepath"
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

// check runs rule 5 on [s] for a 5-hour job: hour 2 against hour 5.
func check(t *testing.T, s []Sample) PlateauResult {
	t.Helper()
	res, err := CheckPlateau(s, mustWindow(t, "1h:2h"), mustWindow(t, "-1h:"), 5)
	if err != nil || len(res) != 1 {
		t.Fatalf("res %+v err %v", res, err)
	}
	return res[0]
}

// spiky is an 18.7 MB floor with a 20% spike on every fifth sample, as
// net_load's resident memory looks under its rounds.
func spiky(n int, growPerSample float64) []float64 {
	v := make([]float64, n)
	for i := range v {
		v[i] = 18_700 + growPerSample*float64(i)
		if i%5 == 2 {
			v[i] *= 1.2
		}
	}
	return v
}

func TestPlateauIgnoresSpikes(t *testing.T) {
	// Spikes land on different samples in each window; the floor is flat.
	v := spiky(61, 0)
	v[59] = 22_500
	if r := check(t, samplesOf(v, 300)); r.PlateauBreach || r.FootprintBreach {
		t.Fatalf("spikes alone breached: %+v", r)
	}
}

func TestPlateauCatchesASlowLeak(t *testing.T) {
	// 620 KB an hour on an 18.7 MB floor, twice what a 5-hour job can
	// tell: about 1.9 MB from hour 2 to hour 5.
	v := spiky(61, 620.0/12)
	if r := check(t, samplesOf(v, 300)); !r.PlateauBreach {
		t.Fatalf("a slow leak passed: %+v", r)
	}
}

func TestPlateauLeavesLeaksBelowTheThreshold(t *testing.T) {
	// 150 KB an hour is under a 5-hour job's threshold of about 310 KB an
	// hour on this floor; the week lane is there for such leaks.
	v := spiky(61, 150.0/12)
	if r := check(t, samplesOf(v, 300)); r.PlateauBreach {
		t.Fatalf("a leak under the threshold breached: %+v", r)
	}
}

func TestPlateauPrefersQuietSamples(t *testing.T) {
	// Busy samples grow (garbage of a heavier round), quiet ones don't.
	var s []Sample
	for i := 0; i <= 60; i++ {
		s = append(s, Sample{At: int64(i) * 300, Program: "p", Metric: "heap_bytes", Value: 10e6 * (1 + 0.004*float64(i))})
		s = append(s, Sample{At: int64(i)*300 + 1, Program: "p", Metric: "heap_bytes.quiet", Value: 5e6})
	}
	r := check(t, s)
	if r.Stat != "p25 quiet" || r.PlateauBreach {
		t.Fatalf("got %+v", r)
	}
}

func TestPlateauCatchesFootprintGrowth(t *testing.T) {
	// The floor stays; the highs under load grow by half.
	v := flat(61, 18_700)
	for i := 48; i <= 60; i += 4 {
		v[i] = 28_000
	}
	for i := 12; i <= 24; i += 4 {
		v[i] = 20_000
	}
	r := check(t, samplesOf(v, 300))
	if r.PlateauBreach || !r.FootprintBreach {
		t.Fatalf("got %+v", r)
	}
}

func TestPlateauRealNetLoadSeries(t *testing.T) {
	// net_load's resident memory on linux-x64 in run 51305312004, which
	// the peak rule flagged though nothing leaked; a 25-minute job, so
	// 5-minute windows. That run had no quiet samples, and the median of
	// its busy GC heap counters wanders with a round's garbage, so only
	// the resident memory is held to the rule here.
	f, err := os.Open("testdata/net_load_linux_51305312004.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s, err := ReadSamples(f)
	if err != nil {
		t.Fatal(err)
	}
	res, err := CheckPlateau(s, mustWindow(t, "5m:10m"), mustWindow(t, "-5m:"), 5)
	// Its GC heap counters have no quiet samples and are refused.
	if err == nil || !strings.Contains(err.Error(), "no quiet samples") {
		t.Fatalf("GC heap counters without quiet samples weren't refused: %v", err)
	}
	found := false
	for _, r := range res {
		if r.Metric != "mem_kb" {
			continue
		}
		found = true
		if r.PlateauBreach || r.FootprintBreach {
			t.Errorf("%s %s breached: %+v", r.Program, r.Metric, r)
		}
	}
	if !found {
		t.Fatal("no mem_kb series")
	}
}

func TestPlateauRefusesGCCountersWithoutQuiet(t *testing.T) {
	s := samplesOf(flat(61, 5e6), 300)
	for i := range s {
		s[i].Metric = "heap_bytes"
	}
	_, err := CheckPlateau(s, mustWindow(t, "1h:2h"), mustWindow(t, "-1h:"), 5)
	if err == nil || !strings.Contains(err.Error(), "can't be checked: no quiet samples for heap_bytes of net_load") {
		t.Fatalf("got %v", err)
	}
}

func TestPlateauCatchesASmallLiveHeapTripling(t *testing.T) {
	// A live heap of 130 KB growing to 400 KB is far under resident
	// memory's floor, but not under the GC counters' 64 KiB.
	var s []Sample
	for i := 0; i <= 60; i++ {
		v := 130e3 + 270e3*float64(i)/60
		s = append(s, Sample{At: int64(i) * 300, Program: "p", Metric: "live_bytes", Value: v * 1.5})
		s = append(s, Sample{At: int64(i)*300 + 1, Program: "p", Metric: "live_bytes.quiet", Value: v})
	}
	if r := check(t, s); !r.PlateauBreach {
		t.Fatalf("130 KB to 400 KB of live heap passed: %+v", r)
	}
}

func TestPlateauRefusesUnequalWindows(t *testing.T) {
	if _, err := CheckPlateau(samplesOf(flat(600, 1), 300), mustWindow(t, "12h:24h"), mustWindow(t, "-24h:"), 5); err == nil {
		t.Fatal("windows of 12 and 24 hours were compared")
	}
}

func TestPlateauRefusesTooFewSamples(t *testing.T) {
	_, err := CheckPlateau(samplesOf(flat(10, 1), 300), mustWindow(t, "1h:2h"), mustWindow(t, "-1h:"), 5)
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

// A run whose lanes were all skipped uploads nothing, so the folder of
// downloaded records is never made.
func TestLedgerAcceptsNoRecordsFolder(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "records")
	if err := ledgerCmd([]string{"-dry", "-records", missing, "-known", "known.txt"}); err != nil {
		t.Fatal(err)
	}
}

func TestLedgerMarksKnownLimits(t *testing.T) {
	// Row 61's GC stress timeouts are known on Intel macOS only.
	r := rec("gc-stress", "macos-x64", "TestExamples/isolates_deep", "still running after 3m0s")
	known, err := ReadKnown(strings.NewReader("# limits\n" + r.Signature + " 61 macos-x64 Intel GC stress timeouts\n"))
	if err != nil {
		t.Fatal(err)
	}
	is := &fakeIssues{}
	out, _ := Keep(GroupRecords([]Record{r}), known, is)
	if out[0].Red || !out[0].Known || !strings.Contains(is.list[0].body, "row 61 on macos-x64") {
		t.Fatalf("out %+v body %s", out, is.list[0].body)
	}
	other := rec("gc-stress", "macos-x64", "TestExamples/isolates_move", "still running after 3m0s")
	out, _ = Keep(GroupRecords([]Record{other}), known, is)
	if !out[0].Red {
		t.Fatal("a timeout not in known.txt wasn't red")
	}
}

func TestLedgerKeepsKnownLimitsToTheirPlatforms(t *testing.T) {
	// The same signature on a platform the limit doesn't cover is a red,
	// on the same issue, saying so.
	intel := rec("gc-stress", "macos-x64", "TestExamples/isolates_deep", "still running after 3m0s")
	known, err := ReadKnown(strings.NewReader(intel.Signature + " 61 macos-x64 Intel GC stress timeouts\n"))
	if err != nil {
		t.Fatal(err)
	}
	is := &fakeIssues{}
	Keep(GroupRecords([]Record{intel}), known, is)
	arm := rec("gc-stress", "linux-arm64", "TestExamples/isolates_deep", "still running after 3m0s")
	if arm.Signature != intel.Signature {
		t.Fatal("the signature depends on the platform")
	}
	out, _ := Keep(GroupRecords([]Record{arm}), known, is)
	if len(is.list) != 1 || !out[0].Red || out[0].Known {
		t.Fatalf("out %+v, %d issues", out, len(is.list))
	}
	if c := is.list[0].comments; len(c) != 1 || !strings.Contains(c[0], "outside the platforms it is known on (macos-x64)") {
		t.Fatalf("comments %q", c)
	}
	// One run seeing it on both: red, since one record is out of scope.
	out, _ = Keep(GroupRecords([]Record{intel, arm}), known, is)
	if !out[0].Red {
		t.Fatal("a group with a record outside the known platforms wasn't red")
	}
	// all covers every platform.
	known, _ = ReadKnown(strings.NewReader(intel.Signature + " 61 all\n"))
	out, _ = Keep(GroupRecords([]Record{arm}), known, is)
	if out[0].Red {
		t.Fatal("a limit known on all platforms was red")
	}
}

func TestReadKnownRejectsBadLines(t *testing.T) {
	if _, err := ReadKnown(strings.NewReader("abc 61 all\n")); err == nil {
		t.Fatal("short signature accepted")
	}
	if _, err := ReadKnown(strings.NewReader("ae694deca4c3 61\n")); err == nil {
		t.Fatal("a limit without platforms accepted")
	}
}
