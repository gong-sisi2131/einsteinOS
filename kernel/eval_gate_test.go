package kernel

import (
	"encoding/json"
	"strings"
	"testing"
)

func evalRunOf(ms ...Metric) EvalRun { return EvalRun{Benches: []EvalBenchRun{{Metrics: ms}}} }

// Not worse than the reference on this machine, under the masked name the port uses; not
// worse than the port at the previous integration; a benchmark the port does not run fails;
// the first commit is judged against the reference alone.
func TestEvalGate(t *testing.T) {
	mask := func(s string) string { return strings.ReplaceAll(s, "strata", "ref") }
	ref := evalRunOf(Metric{"strata-bench decode", 80, "tok/s", "higher"}, Metric{"ppl", 6.10, "ppl", "lower"})
	rec := EvalRecord{RefSHA: "bbbbbbbbbbbb", Reference: ref,
		Dev: evalRunOf(Metric{"ref-bench decode", 85, "tok/s", "higher"}, Metric{"ppl", 6.10, "ppl", "lower"})}
	if k, txt := evalGate(rec, nil, mask); k != "" {
		t.Fatalf("first commit, not worse than the reference: %s %s", k, txt)
	}
	rec.Dev = evalRunOf(Metric{"ref-bench decode", 79.9, "tok/s", "higher"}, Metric{"ppl", 6.10, "ppl", "lower"})
	if k, _ := evalGate(rec, nil, mask); k != "integration_below_reference" {
		t.Fatalf("slower than the reference: %q", k)
	}
	rec.Dev = evalRunOf(Metric{"ref-bench decode", 85, "tok/s", "higher"})
	if k, txt := evalGate(rec, nil, mask); k != "integration_metric_missing" || !strings.Contains(txt, `"ppl"`) {
		t.Fatalf("no perplexity from the port: %q %s", k, txt)
	}
	prev := &EvalRecord{RefSHA: "aaaaaaaaaaaa", Dev: evalRunOf(Metric{"ref-bench decode", 90, "tok/s", "higher"}, Metric{"ppl", 6.05, "ppl", "lower"})}
	rec.Dev = evalRunOf(Metric{"ref-bench decode", 85, "tok/s", "higher"}, Metric{"ppl", 6.10, "ppl", "lower"})
	k, txt := evalGate(rec, prev, mask)
	if k != "integration_regressed" || !strings.Contains(txt, "aaaaaaaa") || strings.Count(txt, "integration_regressed") != 2 {
		t.Fatalf("worse than the previous integration on both: %q %s", k, txt)
	}
}

// Every comparison the verdict made is kept in the record. 11/09 and 11/10 both records said
// "compared": null, and what the verdict had been set against could not be read from them.
func TestTheRecordKeepsEveryComparison(t *testing.T) {
	id := func(s string) string { return s }
	// 12/09 Fast-DDS's ThroughputTest between two pods, 4147200-byte samples as fast as they go
	rec := EvalRecord{RefSHA: "e5509707730d31f9", Reference: evalRunOf(Metric{"throughput", 6497.5, "Mbit/s", "higher"}),
		Dev: evalRunOf(Metric{"throughput", 6500, "Mbit/s", "higher"})}
	prev := &EvalRecord{RefSHA: "6801c77ff6f7a1e0", Dev: evalRunOf(Metric{"throughput", 6509.5, "Mbit/s", "higher"})}
	k, _, done := evalGateCompared(rec, prev, id)
	if k != "integration_regressed" || len(done) != 2 {
		t.Fatalf("the reference's throughput and the previous integration's: %q %+v", k, done)
	}
	if done[0].Source != evalSourceReference || done[0].Other.Value != 6497.5 || done[0].Worse {
		t.Fatalf("against the reference: %+v", done[0])
	}
	if !strings.Contains(done[1].Source, "6801c77f") || done[1].Other.Value != 6509.5 || !done[1].Worse {
		t.Fatalf("against the previous run: %+v", done[1])
	}
	b, _ := json.Marshal(EvalRecord{Compared: done})
	if !strings.Contains(string(b), `"source":"the reference at this commit"`) || strings.Contains(string(b), `"compared":null`) {
		t.Fatalf("record: %s", b)
	}
}
