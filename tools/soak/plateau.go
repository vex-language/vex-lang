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

// A PlateauResult is the check of one program's metric.
type PlateauResult struct {
	Program, Metric       string
	EarlyPeak, LatePeak   float64
	EarlyCount, LateCount int
	Growth                float64 // percent
	Breach                bool
}

// minSamples is the fewest samples a window may hold: a window with fewer
// can't be checked, and that is an error, never a pass.
const minSamples = 6

// bytesOf returns a metric's value in bytes.
func bytesOf(metric string, v float64) float64 {
	if strings.HasSuffix(metric, "_kb") {
		return v * 1024
	}
	return v
}

// CheckPlateau compares, for each program and metric, the peak in the late
// window with the peak in the early one. Growth is a breach when it is over
// [bound] percent and also over [floor] bytes, so a small live set, where a
// few kilobytes are many percent, can't breach on noise.
func CheckPlateau(samples []Sample, early, late Window, bound, floor float64) ([]PlateauResult, error) {
	if len(samples) == 0 {
		return nil, errors.New("no samples")
	}
	first, last := samples[0].At, samples[0].At
	for _, s := range samples {
		first, last = min(first, s.At), max(last, s.At)
	}
	ef, et := early.bounds(first, last)
	lf, lt := late.bounds(first, last)
	type key struct{ p, m string }
	res := map[key]*PlateauResult{}
	for _, s := range samples {
		k := key{s.Program, s.Metric}
		r := res[k]
		if r == nil {
			r = &PlateauResult{Program: s.Program, Metric: s.Metric}
			res[k] = r
		}
		if s.At >= ef && s.At <= et {
			r.EarlyPeak = max(r.EarlyPeak, s.Value)
			r.EarlyCount++
		}
		if s.At >= lf && s.At <= lt {
			r.LatePeak = max(r.LatePeak, s.Value)
			r.LateCount++
		}
	}
	var out []PlateauResult
	var short []string
	for _, r := range res {
		if r.EarlyCount < minSamples || r.LateCount < minSamples {
			short = append(short, fmt.Sprintf("%s %s (%d early, %d late)", r.Program, r.Metric, r.EarlyCount, r.LateCount))
			continue
		}
		if r.EarlyPeak > 0 {
			r.Growth = (r.LatePeak - r.EarlyPeak) / r.EarlyPeak * 100
		}
		r.Breach = r.Growth > bound && bytesOf(r.Metric, r.LatePeak-r.EarlyPeak) > floor
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Program != out[j].Program {
			return out[i].Program < out[j].Program
		}
		return out[i].Metric < out[j].Metric
	})
	if len(short) > 0 {
		sort.Strings(short)
		return out, fmt.Errorf("too few samples (want %d per window): %s", minSamples, strings.Join(short, "; "))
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
	floor := fs.Float64("floor", 1<<20, "growth in bytes at or under which no percentage is a breach")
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
	results, checkErr := CheckPlateau(samples, early, late, *bound, *floor)
	if c.workload == "" {
		c.workload = "long-running"
	}
	var recs []Record
	for _, r := range results {
		mark := "ok"
		if r.Breach {
			mark = "BREACH"
			line := fmt.Sprintf("memory grew past the bound: %s %s", r.Program, r.Metric)
			ex := fmt.Sprintf("early %s peak %.0f (%d samples), late %s peak %.0f (%d samples), growth %.2f%%, bound %.2f%%\n",
				*earlyS, r.EarlyPeak, r.EarlyCount, *lateS, r.LatePeak, r.LateCount, r.Growth, *bound)
			recs = append(recs, c.record("plateau/"+r.Program, line, ex, false))
		}
		fmt.Printf("%-6s %s %s: early peak %.0f, late peak %.0f, growth %.2f%% (bound %.2f%%)\n",
			mark, r.Program, r.Metric, r.EarlyPeak, r.LatePeak, r.Growth, *bound)
	}
	if checkErr != nil {
		recs = append(recs, c.record("plateau", "memory samples can't be checked: too few samples", checkErr.Error(), false))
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
