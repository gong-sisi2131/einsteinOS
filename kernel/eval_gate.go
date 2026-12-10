package kernel

// eval_gate.go — the integration unit passes only when, on this machine, the port does at
// least what the reference itself does on its own benchmarks at the same commit, and at
// least what the port did at the commit integrated before. Both sides are the kernel's
// measurements of code from outside the pipeline; there is no threshold anyone picked, only
// "not worse" in the direction the unit gives.

import (
	"fmt"
	"log"
	"strings"
)

// %[1]s the previous integration's commit, %[2]s what differs
const evalNotComparableFmt = "eval: the integration of %[1]s was measured under other conditions (%[2]s): its numbers are not set against these"

const (
	gateEvalMissingFmt   = "integration_metric_missing: %[1]s printed %[2]q (%[3]s) and the port's run of the same benchmark did not"
	gateEvalBelowRefFmt  = "integration_below_reference: %[1]q: the port %[2]g %[3]s, the reference built and run on this machine %[4]g %[3]s (%[5]s is better)"
	gateEvalRegressedFmt = "integration_regressed: %[1]q: the port %[2]g %[3]s, at the integration of %[4]s it was %[5]g %[3]s (%[6]s is better)"
	evalSourceReference  = "the reference at this commit"
	evalSourcePrevFmt    = "the port at the integration of %[1]s"
	evalSourcePrevE2EFmt = "the port's end-to-end run at the integration of %[1]s"
)

func evalKey(label, unit string) string { return evalLabel(label) + "|" + unit }

func evalWorse(port, other float64, better string) bool {
	if better == "lower" {
		return port > other
	}
	return port < other
}

// evalGate judges rec against the reference's numbers in it and the previous record (nil for
// the first integrated commit). mask maps the reference's labels to the names the port uses.
func evalGate(rec EvalRecord, prev *EvalRecord, mask func(string) string) (kind, text string) {
	kind, text, _ = evalGateCompared(rec, prev, mask)
	return kind, text
}

// evalGateCompared is evalGate with the comparisons it made, each kept in the record: 11/09
// and 11/10 both records said "compared": null — what the verdict had been set against
// could not be read from the record at all.
func evalGateCompared(rec EvalRecord, prev *EvalRecord, mask func(string) string) (kind, text string, done []EvalComparison) {
	compared := func(source string, port, other Metric) {
		o := other
		done = append(done, EvalComparison{Source: source, Port: port, Other: &o, Worse: evalWorse(port.Value, other.Value, other.Better)})
	}
	dev := map[string]Metric{}
	for _, m := range rec.Dev.Metrics() {
		dev[evalKey(m.Label, m.Unit)] = m
	}
	var kinds, texts []string
	fail := func(k, t string) { kinds = append(kinds, k); texts = append(texts, t) }
	for _, r := range rec.Reference.Metrics() {
		label := mask(r.Label)
		d, ok := dev[evalKey(label, r.Unit)]
		if ok {
			compared(evalSourceReference, d, r)
		}
		switch {
		case !ok:
			fail("integration_metric_missing", fmt.Sprintf(gateEvalMissingFmt, evalSourceReference, label, r.Unit))
		case evalWorse(d.Value, r.Value, r.Better):
			fail("integration_below_reference", fmt.Sprintf(gateEvalBelowRefFmt, label, d.Value, r.Unit, r.Value, r.Better))
		}
	}
	// the integration before is set against only under the same conditions: 12/09 the same
	// benchmark of the same machine gave 6.50 Gbit/s on one NUMA node's CPUs and 5.43 across two
	same, why := true, ""
	if prev != nil {
		if same, why = sameConditions(rec.Conditions, prev.Conditions); !same {
			log.Printf(evalNotComparableFmt, shortSHA(prev.RefSHA), why)
		}
	}
	if prev != nil && same {
		for _, p := range prev.Dev.Metrics() {
			d, ok := dev[evalKey(p.Label, p.Unit)]
			if ok {
				compared(fmt.Sprintf(evalSourcePrevFmt, shortSHA(prev.RefSHA)), d, p)
			}
			switch {
			case !ok:
				fail("integration_metric_missing", fmt.Sprintf(gateEvalMissingFmt, fmt.Sprintf(evalSourcePrevFmt, shortSHA(prev.RefSHA)), p.Label, p.Unit))
			case evalWorse(d.Value, p.Value, p.Better):
				fail("integration_regressed", fmt.Sprintf(gateEvalRegressedFmt, p.Label, d.Value, p.Unit, shortSHA(prev.RefSHA), p.Value, p.Better))
			}
		}
	}
	if len(kinds) == 0 {
		return "", "", done
	}
	return kinds[0], strings.Join(texts, "\n"), done
}

// EvalComparison is one of the port's numbers set against another's (the reference's, or the
// previous integration's), and whether the port's is worse.
type EvalComparison struct {
	Clue   EvalClue `json:"clue"`
	Port   Metric   `json:"port"`
	Worse  bool     `json:"worse"`
	Source string   `json:"source,omitempty"`
	Other  *Metric  `json:"other,omitempty"`
}
