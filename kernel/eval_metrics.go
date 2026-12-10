package kernel

// eval_metrics.go — the kernel reads numbers out of what a benchmark printed; it does not
// decide them. A number counts only with a unit the table below knows, so its direction
// (higher or lower is better) comes from the unit, not from anyone's judgment.

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Metric is one number a benchmark printed.
type Metric struct {
	Label  string  `json:"label"` // what it measures, as printed (normalized)
	Value  float64 `json:"value"`
	Unit   string  `json:"unit"`
	Better string  `json:"better"` // higher | lower
}

// evalUnits: unit as printed → normalized unit and direction. The printed forms are what
// benchmarks print: a model's (tok/s, ppl), a kernel's (GB/s, GFLOPS), a network's — 12/09
// Fast-DDS's ThroughputTest printed "MBits/sec" and "Packs/sec", and its numbers were not
// read while the table knew only the first two kinds.
var evalUnits = map[string][2]string{
	"tok/s": {"tok/s", "higher"}, "tokens/s": {"tok/s", "higher"}, "t/s": {"tok/s", "higher"},
	"gb/s": {"GB/s", "higher"}, "gib/s": {"GiB/s", "higher"}, "mb/s": {"MB/s", "higher"}, "kb/s": {"KB/s", "higher"},
	"gbit/s": {"Gbit/s", "higher"}, "gbits/s": {"Gbit/s", "higher"}, "gbits/sec": {"Gbit/s", "higher"},
	"mbit/s": {"Mbit/s", "higher"}, "mbits/s": {"Mbit/s", "higher"}, "mbits/sec": {"Mbit/s", "higher"},
	"kbit/s": {"Kbit/s", "higher"}, "kbits/s": {"Kbit/s", "higher"}, "kbits/sec": {"Kbit/s", "higher"},
	"gflops": {"GFLOPS", "higher"}, "tflops": {"TFLOPS", "higher"},
	"it/s": {"it/s", "higher"}, "samples/s": {"samples/s", "higher"}, "samples/sec": {"samples/s", "higher"},
	"msg/s": {"msg/s", "higher"}, "msgs/s": {"msg/s", "higher"}, "packs/sec": {"packets/s", "higher"}, "packets/s": {"packets/s", "higher"},
	"ms": {"ms", "lower"}, "us": {"us", "lower"}, "µs": {"us", "lower"}, "ns": {"ns", "lower"}, "ppl": {"ppl", "lower"},
}

// evalUnitAlt: the printed units as one regexp alternation, longest first ("MBits/sec" before
// "ms"), for the patterns below to be formatted with.
var evalUnitAlt = func() string {
	us := make([]string, 0, len(evalUnits))
	for u := range evalUnits {
		if u != "ppl" { // read by evalPPLRe, which takes it before the number
			us = append(us, regexp.QuoteMeta(u))
		}
	}
	sort.Slice(us, func(i, j int) bool { return len(us[i]) > len(us[j]) || len(us[i]) == len(us[j]) && us[i] < us[j] })
	return strings.Join(us, "|")
}()

const (
	// %[1]s the units
	evalKVFmt = `(?i)([A-Za-z][\w .()/\-]{0,60}?)\s*[:=]\s*([0-9]+(?:\.[0-9]+)?)\s*(%[1]s)(?:\b|$|\s)`
	// "decode    256 tokens in 2706.4 ms  ->  94.59 tok/s": the label is the line's first words
	evalArrowFmt = `(?i)^\s*([A-Za-z][A-Za-z _-]*?)\s+.*->\s*([0-9]+(?:\.[0-9]+)?)\s*(%[1]s)(?:\b|$|\s)`
)

var (
	evalKVRe    = regexp.MustCompile(fmt.Sprintf(evalKVFmt, evalUnitAlt))
	evalArrowRe = regexp.MustCompile(fmt.Sprintf(evalArrowFmt, evalUnitAlt))
	evalPPLRe   = regexp.MustCompile(`(?i)\b(PPL|perplexity)\s*[:=]\s*([0-9]+(?:\.[0-9]+)?)`)
	evalNumRe   = regexp.MustCompile(`^\s*([0-9]+(?:\.[0-9]+)?)`)
	evalSpaceRe = regexp.MustCompile(`\s+`)
	// a heading that names the unit of the tables under it: "### Output (tok/s)"
	evalHeadingUnitRe = regexp.MustCompile(`^#+\s*(.*?)\s*\(([^()]+)\)\s*$`)
)

func evalLabel(s string) string {
	return strings.ToLower(strings.TrimSpace(evalSpaceRe.ReplaceAllString(s, " ")))
}

// metricsIn reads every metric of a benchmark's output: "label: value unit" lines, PPL lines,
// markdown tables whose header names a unit (llama-bench's "| … | test | t/s |") and
// comma-separated ones (csvTableMetrics).
func metricsText(ms []Metric) string {
	if len(ms) == 0 {
		return ""
	}
	parts := make([]string, 0, len(ms))
	for _, m := range ms {
		parts = append(parts, fmt.Sprintf("%s %s %s", m.Label, strconv.FormatFloat(m.Value, 'g', 6, 64), m.Unit))
	}
	return ": " + strings.Join(parts, "; ")
}

func metricsIn(output string) []Metric {
	var out []Metric
	seen := map[string]bool{}
	add := func(label, value, unit string) {
		u, ok := evalUnits[strings.ToLower(unit)]
		v, err := strconv.ParseFloat(value, 64)
		label = evalLabel(label)
		if !ok || err != nil || label == "" || seen[label+"|"+u[0]] {
			return
		}
		seen[label+"|"+u[0]] = true
		out = append(out, Metric{Label: label, Value: v, Unit: u[0], Better: u[1]})
	}
	lines := strings.Split(output, "\n")
	csvTableMetrics(lines, add)
	var header []string
	headTitle, headUnit := "", "" // unit named by the last heading (tables without a unit column)
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "#") {
			headTitle, headUnit = "", ""
			if m := evalHeadingUnitRe.FindStringSubmatch(t); m != nil {
				if _, ok := evalUnits[strings.ToLower(m[2])]; ok {
					headTitle, headUnit = m[1], m[2]
				}
			}
			header = nil
			continue
		}
		if strings.HasPrefix(t, "|") && strings.HasSuffix(t, "|") {
			cells := strings.Split(strings.Trim(t, "|"), "|")
			for i := range cells {
				cells[i] = strings.TrimSpace(cells[i])
			}
			switch {
			case strings.Trim(strings.Join(cells, ""), "-: ") == "":
				continue // the |---| separator
			case header == nil:
				header = cells
				continue
			}
			if len(cells) != len(header) {
				continue
			}
			unitCol := false
			for _, h := range header {
				if _, ok := evalUnits[strings.ToLower(h)]; ok {
					unitCol = true
				}
			}
			if !unitCol && headUnit != "" {
				// the heading's unit: each numeric cell is a metric named by the heading, the
				// row's text cells and its column (Output · Q2_0 · 4K)
				var row []string
				for _, c := range cells {
					if !evalNumRe.MatchString(c) && strings.Trim(c, "-–— ") != "" { // "-": no value
						row = append(row, c)
					}
				}
				for i, c := range cells {
					if m := evalNumRe.FindStringSubmatch(c); m != nil {
						add(headTitle+" "+strings.Join(row, " ")+" "+header[i], m[1], headUnit)
					}
				}
				continue
			}
			var label []string
			for i, c := range cells {
				if _, isUnit := evalUnits[strings.ToLower(header[i])]; isUnit {
					continue
				}
				if evalNumRe.MatchString(c) { // a numeric setting keeps its column name: ngl=99
					c = header[i] + "=" + c
				}
				label = append(label, c)
			}
			for i, c := range cells {
				if _, isUnit := evalUnits[strings.ToLower(header[i])]; isUnit {
					if m := evalNumRe.FindStringSubmatch(c); m != nil {
						add(strings.Join(label, " "), m[1], header[i])
					}
				}
			}
			continue
		}
		header = nil
		for _, m := range evalKVRe.FindAllStringSubmatch(l, -1) {
			add(m[1], m[2], m[3])
		}
		if m := evalArrowRe.FindStringSubmatch(l); m != nil {
			add(m[1], m[2], m[3])
		}
		if m := evalPPLRe.FindStringSubmatch(l); m != nil {
			add("ppl", m[2], "ppl")
		}
	}
	return out
}

// csvTableMetrics reads the comma-separated tables of output whose header names a unit in some
// column: each numeric cell of a unit column is a metric. Its label is the column's group (the
// bracketed titles of the line above the header: "[ TEST ][ PUBLISHER ][ SUBSCRIBER ]") and the
// row's settings — the first group's cells when the header is bracketed into groups, else the
// cells before the first unit column — by name ("Bytes=4147200"), so that two runs of the same
// settings are set against each other and what each measured is not in its name. 12/09 Fast-DDS's
// ThroughputTest printed its results in such a table, Packs/sec and MBits/sec once for its
// publisher and once for its subscriber, and none of its numbers was read.
func csvTableMetrics(lines []string, add func(label, value, unit string)) {
	split := func(l string) (cells []string, groups []int) {
		t := strings.TrimSpace(l)
		parts := []string{t}
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			parts = strings.Split(strings.TrimSuffix(strings.TrimPrefix(t, "["), "]"), "][")
		}
		for g, p := range parts {
			for _, c := range strings.Split(p, ",") {
				cells = append(cells, strings.TrimSpace(c))
				groups = append(groups, g)
			}
		}
		return cells, groups
	}
	isUnit := func(c string) bool { _, ok := evalUnits[strings.ToLower(c)]; return ok }
	var header, titles []string
	var groups []int
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if !strings.Contains(t, ",") {
			header = nil
			continue
		}
		cells, gs := split(t)
		if strings.Trim(t, "-,[] ") == "" {
			continue // the ---- separator
		}
		numeric := true
		for _, c := range cells {
			if !evalNumRe.MatchString(c) {
				numeric = false
			}
		}
		if !numeric {
			header, groups, titles = nil, nil, nil
			for _, c := range cells {
				if isUnit(c) {
					header, groups = cells, gs
				}
			}
			if header != nil && i > 0 && groups[len(groups)-1] > 0 {
				// the group titles: the line above, bracketed into as many groups, no commas
				if p := strings.TrimSpace(lines[i-1]); strings.HasPrefix(p, "[") && !strings.Contains(p, ",") {
					ts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(p, "["), "]"), "][")
					if len(ts) == groups[len(groups)-1]+1 {
						for _, x := range ts {
							titles = append(titles, strings.TrimSpace(x))
						}
					}
				}
			}
			continue
		}
		if header == nil || len(cells) != len(header) {
			continue
		}
		grouped := groups[len(groups)-1] > 0
		var settings []string
		for j, c := range cells {
			if grouped && groups[j] != 0 || !grouped && isUnit(header[j]) {
				break
			}
			settings = append(settings, header[j]+"="+c)
		}
		for j, c := range cells {
			if !isUnit(header[j]) {
				continue
			}
			label := strings.Join(settings, " ")
			if titles != nil {
				label = titles[groups[j]] + " " + label
			}
			add(label, evalNumRe.FindStringSubmatch(c)[1], header[j])
		}
	}
}
