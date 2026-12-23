package main

import (
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A Sample is one memory reading of a long-running program.
type Sample struct {
	At      int64 // Unix seconds
	Program string
	Metric  string // mem_kb (RSS, or private bytes on Windows), heap_bytes, live_bytes
	Value   float64
}

// A Window is a span of a run, in offsets from its first sample; a
// negative offset counts from its last sample, and Open means the end.
type Window struct {
	From, To time.Duration
	Open     bool
}

// ParseWindow reads "A:B" (such as "1h:2h", "12h:24h" or "-24h:"), where
// a negative offset counts back from the last sample and an empty B means
// the last sample.
func ParseWindow(s string) (Window, error) {
	a, b, ok := strings.Cut(s, ":")
	if !ok {
		return Window{}, fmt.Errorf("window %q: want A:B", s)
	}
	var w Window
	var err error
	if w.From, err = time.ParseDuration(a); err != nil {
		return w, fmt.Errorf("window %q: %v", s, err)
	}
	if b == "" {
		w.Open = true
	} else if w.To, err = time.ParseDuration(b); err != nil {
		return w, fmt.Errorf("window %q: %v", s, err)
	}
	return w, nil
}

func (w Window) bounds(first, last int64) (int64, int64) {
	at := func(d time.Duration) int64 {
		if d < 0 {
			return last + int64(d/time.Second)
		}
		return first + int64(d/time.Second)
	}
	from := at(w.From)
	to := last
	if !w.Open {
		to = at(w.To)
	}
	return from, to
}

// A PlateauResult is the check of one program's counter, such as its
// resident memory or one of its GC heap counters.
type PlateauResult struct {
	Program, Metric string

	// Stat names what the plateau compares: "p25 quiet", the 25th
	// percentile of the samples taken between rounds after a collection,
	// or "median", for a program without them.
	Stat                      string
	EarlyPlateau, LatePlateau float64
	Growth                    float64 // percent
	PlateauBreach             bool

	// The 95th percentile of the samples taken under load, for footprint
	// growth.
	EarlyP95, LateP95 float64
	FootprintBreach   bool

	EarlyCount, LateCount int
}

// minSamples is the fewest samples a window may hold: a window with fewer
// can't be checked, and that is an error, never a pass.
const minSamples = 6

// footprintRatio is how much the late window's 95th percentile may exceed
// the early one's before footprint growth is reported.
const footprintRatio = 1.25

// Growth of a counter, in bytes, at or under which no percentage is a
// breach: resident memory moves by whole runs of pages between windows
// with nothing leaking (net_load's floor drifted 460 KB in run
// 51305312004), while the GC heap counters of these programs are small
// (a live heap of about 130 KB) and steady between rounds, so a floor the
// size of resident memory's would hide a heap that tripled.
const (
	memFloor  = 1 << 20
	heapFloor = 64 << 10
)

// floorOf returns the floor of [metric].
func floorOf(metric string) float64 {
	if strings.HasSuffix(strings.TrimSuffix(metric, quietSuffix), "_kb") {
		return memFloor
	}
	return heapFloor
}

// bytesOf returns a metric's value in bytes.
func bytesOf(metric string, v float64) float64 {
	if strings.HasSuffix(strings.TrimSuffix(metric, quietSuffix), "_kb") {
		return v * 1024
	}
	return v
}

// quietSuffix marks a metric sampled between rounds after a collection.
const quietSuffix = ".quiet"

// percentile returns the [q]th percentile of [v], by nearest rank.
func percentile(v []float64, q float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	k := int(q/100*float64(len(s))+0.999999) - 1
	return s[max(0, min(k, len(s)-1))]
}

// CheckPlateau compares, for each program and counter, a late window of
// samples with an early one of the same length, in two ways (the soak's
// rule 5):
//
//   - plateau: the 25th percentile of the quiet samples may grow by at
//     most [bound] percent, and a growth within the counter's floor
//     ([floorOf]) is never a breach. Resident memory without quiet samples falls back to the
//     median; a GC heap counter without them is refused, since its samples
//     under load move with a round's garbage;
//   - footprint: the 95th percentile of the samples under load may grow by
//     at most 25%, beyond the same floor.
//
// Percentiles rather than peaks, since a peak depends on which of a
// round's passing highs a sample happened to land on.
func CheckPlateau(samples []Sample, early, late Window, bound float64) ([]PlateauResult, error) {
	if len(samples) == 0 {
		return nil, errors.New("no samples")
	}
	first, last := samples[0].At, samples[0].At
	for _, s := range samples {
		first, last = min(first, s.At), max(last, s.At)
	}
	ef, et := early.bounds(first, last)
	lf, lt := late.bounds(first, last)
	if et-ef != lt-lf {
		return nil, fmt.Errorf("the windows differ in length: early %ds, late %ds", et-ef, lt-lf)
	}
	type key struct{ p, m string }
	type series struct{ early, late []float64 }
	all := map[key]*series{}
	for _, s := range samples {
		k := key{s.Program, s.Metric}
		sr := all[k]
		if sr == nil {
			sr = &series{}
			all[k] = sr
		}
		if s.At >= ef && s.At <= et {
			sr.early = append(sr.early, s.Value)
		}
		if s.At >= lf && s.At <= lt {
			sr.late = append(sr.late, s.Value)
		}
	}
	var out []PlateauResult
	var short, noQuiet []string
	for k, busy := range all {
		if strings.HasSuffix(k.m, quietSuffix) {
			continue
		}
		r := PlateauResult{Program: k.p, Metric: k.m, Stat: "median"}
		plateau, q := busy, 50.0
		if quiet := all[key{k.p, k.m + quietSuffix}]; quiet != nil {
			plateau, q, r.Stat = quiet, 25, "p25 quiet"
		} else if !strings.HasSuffix(k.m, "_kb") {
			noQuiet = append(noQuiet, k.m+" of "+k.p)
			continue
		}
		r.EarlyCount, r.LateCount = min(len(busy.early), len(plateau.early)), min(len(busy.late), len(plateau.late))
		if r.EarlyCount < minSamples || r.LateCount < minSamples {
			short = append(short, fmt.Sprintf("%s %s (%d early, %d late)", k.p, k.m, r.EarlyCount, r.LateCount))
			continue
		}
		r.EarlyPlateau, r.LatePlateau = percentile(plateau.early, q), percentile(plateau.late, q)
		if r.EarlyPlateau > 0 {
			r.Growth = (r.LatePlateau - r.EarlyPlateau) / r.EarlyPlateau * 100
		}
		floor := floorOf(k.m)
		r.PlateauBreach = r.Growth > bound && bytesOf(k.m, r.LatePlateau-r.EarlyPlateau) > floor
		r.EarlyP95, r.LateP95 = percentile(busy.early, 95), percentile(busy.late, 95)
		r.FootprintBreach = r.LateP95 > r.EarlyP95*footprintRatio && bytesOf(k.m, r.LateP95-r.EarlyP95) > floor
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Program != out[j].Program {
			return out[i].Program < out[j].Program
		}
		return out[i].Metric < out[j].Metric
	})
	var problems []string
	if len(noQuiet) > 0 {
		sort.Strings(noQuiet)
		problems = append(problems, "can't be checked: no quiet samples for "+strings.Join(noQuiet, ", ")+" (only resident memory may fall back to the median)")
	}
	if len(short) > 0 {
		sort.Strings(short)
		problems = append(problems, fmt.Sprintf("too few samples (want %d per window): %s", minSamples, strings.Join(short, "; ")))
	}
	if len(problems) > 0 {
		return out, errors.New(strings.Join(problems, "; "))
	}
	return out, nil
}

// ReadSamples reads CSV lines of unix seconds, program, metric and value.
func ReadSamples(r io.Reader) ([]Sample, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = 4
	var out []Sample
	for {
		row, err := cr.Read()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		at, err1 := strconv.ParseInt(row[0], 10, 64)
		v, err2 := strconv.ParseFloat(row[3], 64)
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("bad sample %q", strings.Join(row, ","))
		}
		out = append(out, Sample{At: at, Program: row[1], Metric: row[2], Value: v})
	}
}

func plateauCmd(args []string) error {
	fs := flag.NewFlagSet("plateau", flag.ExitOnError)
	c := contextFlags(fs)
	path := fs.String("samples", "", "CSV of memory samples")
	earlyS := fs.String("early", "1h:2h", "early window")
	lateS := fs.String("late", "4h:5h", "late window")
	bound := fs.Float64("bound", 5, "largest growth allowed, in percent")
	out := fs.String("out", "", "file to append breach records to")
	fs.Parse(args)
	if *path == "" {
		return errors.New("plateau needs -samples")
	}
	early, err := ParseWindow(*earlyS)
	if err != nil {
		return err
	}
	late, err := ParseWindow(*lateS)
	if err != nil {
		return err
	}
	f, err := os.Open(*path)
	if err != nil {
		return err
	}
	samples, err := ReadSamples(f)
	f.Close()
	if err != nil {
		return err
	}
	results, checkErr := CheckPlateau(samples, early, late, *bound)
	if c.workload == "" {
		c.workload = "long-running"
	}
	var recs []Record
	for _, r := range results {
		mark := "ok"
		if r.PlateauBreach {
			mark = "BREACH"
			line := fmt.Sprintf("memory grew past the bound: %s %s", r.Program, r.Metric)
			ex := fmt.Sprintf("plateau (%s): early %s %.0f, late %s %.0f, growth %.2f%%, bound %.2f%%, floor %.0f bytes (%d and %d samples)\n",
				r.Stat, *earlyS, r.EarlyPlateau, *lateS, r.LatePlateau, r.Growth, *bound, floorOf(r.Metric), r.EarlyCount, r.LateCount)
			recs = append(recs, c.record("plateau/"+r.Program, line, ex, false))
		}
		if r.FootprintBreach {
			mark = "BREACH"
			line := fmt.Sprintf("footprint grew past 1.25x: %s %s", r.Program, r.Metric)
			ex := fmt.Sprintf("footprint (p95 under load): early %s %.0f, late %s %.0f\n", *earlyS, r.EarlyP95, *lateS, r.LateP95)
			recs = append(recs, c.record("footprint/"+r.Program, line, ex, false))
		}
		fmt.Printf("%-6s %s %s: plateau %s %.0f -> %.0f (%.2f%%), footprint p95 %.0f -> %.0f\n",
			mark, r.Program, r.Metric, r.Stat, r.EarlyPlateau, r.LatePlateau, r.Growth, r.EarlyP95, r.LateP95)
	}
	if checkErr != nil {
		recs = append(recs, c.record("plateau", "memory samples can't be checked", checkErr.Error(), false))
	}
	if *out != "" {
		if err := appendRecords(*out, recs); err != nil {
			return err
		}
	}
	if len(recs) > 0 {
		if checkErr != nil {
			return breachError{checkErr.Error()}
		}
		return breachError{fmt.Sprintf("%d breach(es)", len(recs))}
	}
	return nil
}
