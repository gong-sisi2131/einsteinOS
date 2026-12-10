package kernel

// eval_integration.go — the integration unit's evaluation, run by the kernel inside its
// verification: the reference built and benchmarked here at the commit, the port's
// counterparts run in the unit's workspace, the record stored and compared with the
// integration before (eval_gate.go). What the port has to pass is the reference's tests
// (integration.go); what it has to match is the reference's own numbers, here.
//
// Verification sees the masked requirements; the reference itself is run unmasked by the
// kernel (it is never shown to a conversation), so dev_run registers the evaluation per unit.

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

var (
	integrationEvalMu    sync.Mutex
	integrationEvalHooks = map[string]func(ws string, shownBenches []EvalBench) (kind, text string){}

	// the reference's runs do not depend on the port: they are measured once per reference
	// commit and reused by every verification of it
	evalBaseMu    sync.Mutex
	evalBaseCache = map[string]evalBase{}
	// evalBaseInFlight: the measurements running now, closed when stored
	evalBaseInFlight = map[string]chan struct{}{}
)

type evalBase struct {
	reference EvalRun
	clues     []EvalClue
}

// RegisterIntegrationEval makes fn the evaluation of unitID's verification.
func RegisterIntegrationEval(unitID string, fn func(ws string, shownBenches []EvalBench) (string, string)) {
	integrationEvalMu.Lock()
	integrationEvalHooks[unitID] = fn
	integrationEvalMu.Unlock()
}

// UnregisterIntegrationEval removes unitID's evaluation.
func UnregisterIntegrationEval(unitID string) {
	integrationEvalMu.Lock()
	delete(integrationEvalHooks, unitID)
	integrationEvalMu.Unlock()
}

func integrationEval(unitID string) func(string, []EvalBench) (string, string) {
	integrationEvalMu.Lock()
	defer integrationEvalMu.Unlock()
	return integrationEvalHooks[unitID]
}

// %[1]s repo, %[2]s commit, %[3]d how many groups, %[4]s which
const evalLeftoversKilledFmt = "eval: %[1]s %[2]s: before the reference's benchmarks, %[3]d process group(s) commands left running here were killed: %[4]s"

// %[1]s repo, %[2]s commit, %[3]d build exit, %[4]d metrics
const evalReferenceReusedFmt = "eval: %[1]s %[2]s: the reference was built and run here by an earlier run (build exit %[3]d, %[4]d metric(s)) — read from the state branch, not built again"

// %[1]s repo, %[2]s commit, %[3]d reference build exit, %[4]d reference metrics, %[5]d port metrics, %[6]d compared, %[7]s previous, %[8]q gate
const evalIntegrationDoneFmt = "eval: %[1]s %[2]s: reference build=%[3]d %[4]d metric(s); port %[5]d metric(s); %[6]d compared; previous %[7]q; gate=%[8]q"

// %[1]s repo, %[2]s commit, %[3]s why the reference has no numbers here
const evalNoReferenceNumbersFmt = "eval: %[1]s %[2]s: the reference has no number to compare with here (%[3]s): the unit is judged by its tests alone"

// evalBaseFor measures the reference at sha, once per sha.
//
// Verifications that ask at the same time wait for the one measuring: 11/10 between 16:46 and
// 22:45 the integration unit's verifications, running side by side, each found the cache
// empty and measured again — six measurements of the same commit.
func evalBaseFor(repo, sha string, benches []EvalBench, stored *EvalRun) evalBase {
	key := repo + "@" + sha
	for {
		evalBaseMu.Lock()
		b, ok := evalBaseCache[key]
		wait, measuring := evalBaseInFlight[key]
		if !ok && !measuring {
			evalBaseInFlight[key] = make(chan struct{})
		}
		evalBaseMu.Unlock()
		if ok {
			log.Printf("eval: %s %s: the reference was measured before — reused", repo, shortSHA(sha))
			return b
		}
		if !measuring {
			break
		}
		<-wait
	}
	var b evalBase
	defer func() {
		evalBaseMu.Lock()
		close(evalBaseInFlight[key])
		delete(evalBaseInFlight, key)
		evalBaseMu.Unlock()
	}()
	start := time.Now()
	if stored != nil {
		b.reference = *stored
		log.Printf(evalReferenceReusedFmt, repo, shortSHA(sha), b.reference.BuildExit, len(b.reference.Metrics()))
	} else {
		log.Printf("eval: %s %s: building the reference and running its %d benchmark(s) here", repo, shortSHA(sha), len(benches))
		b.reference = evalRunRepo(repo, refBareDir(repo), sha, benches)
		log.Printf("eval: %s %s: the reference built and run in %s (build exit %d, %d metric(s))", repo, shortSHA(sha), time.Since(start).Round(time.Second), b.reference.BuildExit, len(b.reference.Metrics()))
		if len(benches) == 0 && b.reference.Err == "" {
			b.reference.Err = evalNoBenchReason(refBareDir(repo), sha)
		}
	}
	b.clues = evalClues(repo, refBareDir(repo), sha)
	evalBaseMu.Lock()
	evalBaseCache[key] = b
	evalBaseMu.Unlock()
	return b
}

// evalIntegration is the evaluation dev_run registers for an integration unit.
func evalIntegration(pid int64, repo, sha, devRepo, unitID string, benches []EvalBench, mask func(string) string) func(string, []EvalBench) (string, string) {
	return func(ws string, shown []EvalBench) (string, string) {
		var prev *EvalRecord
		var stored *EvalRun
		if dir, err := evalStateDir(devRepo); err == nil {
			prev = prevEvalRecord(dir, sha)
			// the reference at sha measured by an earlier run is on the state branch: it is
			// not built again (11/21 06:04:48-06:26:42 a build of 21m54s for 0 benchmarks,
			// after a restart, of a commit whose reference an earlier run had built)
			stored = storedReference(dir, repo, sha, benches)
		} else {
			log.Printf("eval: %s: the state branch could not be read (%v) — judged against the reference only", repo, err)
		}
		rec := EvalRecord{Repo: repo, RefSHA: sha, When: time.Now().UTC(), Conditions: measureEvalConditions(repo, sha)}
		if prev != nil {
			rec.PrevSHA = prev.RefSHA
		}
		// the measurements are taken on a machine nothing else here holds: what a command
		// run for a conversation left running is killed first
		if killed := KillLeftoverProcessGroups(); len(killed) > 0 {
			log.Printf(evalLeftoversKilledFmt, repo, shortSHA(sha), len(killed), strings.Join(killed, "; "))
		}
		base := evalBaseFor(repo, sha, benches, stored)
		rec.Reference, rec.Clues = base.reference, base.clues
		rec.Dev = evalRunPort(ws, shown)
		rec.Gate, rec.GateText, rec.Compared = evalGateCompared(rec, prev, mask)
		if len(rec.Reference.Metrics()) == 0 {
			// 12/08 Fast-DDS 2.14.x: no target of its CMakeLists is a benchmark the kernel
			// can run (LatencyTest takes its sources from a variable); a unit asked to match
			// numbers no one has could never be done
			log.Printf(evalNoReferenceNumbersFmt, repo, shortSHA(sha), evalWhy(rec.Reference))
		}
		log.Printf(evalIntegrationDoneFmt, repo, shortSHA(sha), rec.Reference.BuildExit, len(rec.Reference.Metrics()), len(rec.Dev.Metrics()), len(rec.Compared), shortSHA(rec.PrevSHA), rec.Gate)
		if err := storeEvalRecord(devRepo, rec); err != nil {
			log.Printf("eval: %s %s: record NOT stored: %v", repo, shortSHA(sha), err)
		}
		return rec.Gate, rec.GateText
	}
}

// evalWhy: why a run has no numbers, in words.
func evalWhy(r EvalRun) string {
	if r.Err != "" {
		return tailText(r.Err, 300)
	}
	return fmt.Sprintf("build exit %d, %d benchmark(s)", r.BuildExit, len(r.Benches))
}
