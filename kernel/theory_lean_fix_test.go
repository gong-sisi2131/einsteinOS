package kernel

import (
	"strings"
	"testing"
	"time"
)

// failsWhileHolding: Axle failing the file as long as it holds the 12/21 objA_plain proof
func failsWhileHolding(t *testing.T, mark string) func(string) string {
	bad := fakeAxleAt(t, mark, "`simp` failed: maximum number of steps exceeded")
	good := fakeAxleAt(t, "", "")
	return func(p string) string {
		if strings.Contains(p, mark) {
			return bad(p)
		}
		return good(p)
	}
}

const objAPlainSimp = "  · simp [propChecks, patChecks, depFold, h1, h2, h3, h4, h5, h6, h7, h8, h9, h10]"

func withFixRunner(t *testing.T, f func(prompt string) map[string]string) *[]string {
	old := theoryFileFixRunner
	var prompts []string
	theoryFileFixRunner = func(pid int64, repo, role string, attempt int, prompt string) map[string]string {
		prompts = append(prompts, prompt)
		return f(prompt)
	}
	t.Cleanup(func() { theoryFileFixRunner = old })
	return &prompts
}

// A theory file that fails is repaired before any unit runs, and the repair the kernel checked
// is the theory's. 12/21 objA_plain was repaired by unit u47cf55cfbe's reviews in the dev
// branch's theory.md, which made the unit's PASS a FAIL.
func TestAFailingTheoryFileIsRepairedBeforeAnyUnit(t *testing.T) {
	withLeanCheckDir(t)
	old := leanVerifyFn
	defer func() { leanVerifyFn = old }()
	leanVerifyFn = failsWhileHolding(t, "· simp [propChecks")
	SetAxleVerifier(func(string) string { return "" })
	defer SetAxleVerifier(nil)
	Proofs.Reset()
	fixed := strings.Replace(schemaValidationLean, objAPlainSimp,
		"  · simp (config := { maxSteps := 400000 }) [propChecks, patChecks, depFold, h1, h2, h3, h4, h5, h6, h7, h8, h9, h10]", 1)
	prompts := withFixRunner(t, func(string) map[string]string {
		return map[string]string{"SchemaValidation.lean": fixed}
	})
	theory := "intro\n\n" + schemaValidationSection + "\n## FILE: /mnt/user-data/outputs/Other.lean\n" + strings.Repeat("-- other\n", 10)
	got, err := dev_proof_preflight(1, "gong-sisi2131/einsteinOS", "b", theory)
	if err != nil {
		t.Fatalf("the repaired theory is blocked: %v", err)
	}
	if len(*prompts) != 1 || !strings.Contains((*prompts)[0], "failing: objA_plain") ||
		!strings.Contains((*prompts)[0], "maximum number of steps exceeded") || !strings.Contains((*prompts)[0], "/mnt/user-data/outputs/<name>") {
		t.Fatalf("the repair is not given the failing declaration, Axle's error and where its answer is read: %v", *prompts)
	}
	if !strings.Contains(got, "maxSteps := 400000") || strings.Contains(got, objAPlainSimp) || !strings.Contains(got, "-- other") {
		t.Fatalf("the theory does not hold the checked repair, and only it:\n%s", got)
	}
	if r, _ := Proofs.Get("objA_plain"); r.Status != ProofVerified {
		t.Errorf("objA_plain is %q after the repair", r.Status)
	}
}

// What the repair changes outside the failing proofs — a statement, a definition, another
// proof — is not taken, nor a file that still fails; the budget spent, the pipeline stops
// naming the declaration.
func TestARepairThatChangesMoreThanTheFailingProofIsNotTaken(t *testing.T) {
	withLeanCheckDir(t)
	old := leanVerifyFn
	defer func() { leanVerifyFn = old }()
	leanVerifyFn = failsWhileHolding(t, "· simp [propChecks")
	SetAxleVerifier(func(string) string { return "" })
	defer SetAxleVerifier(nil)
	Proofs.Reset()
	answers := []string{
		// the statement made trivial
		strings.Replace(strings.Replace(schemaValidationLean, "(objA rec s v a).isSome = true := by", "True := by", 1), objAPlainSimp, "  · trivial", 1),
		// an axiom put in beside the repaired proof
		strings.Replace(strings.Replace(schemaValidationLean, objAPlainSimp, "  · simp_all", 1), "theorem validate_zero", "axiom cheat : False\n\ntheorem validate_zero", 1),
		// the failing proof alone changed, and it still fails
		strings.Replace(schemaValidationLean, objAPlainSimp, objAPlainSimp+"\n  · rfl", 1),
	}
	n := 0
	withFixRunner(t, func(string) map[string]string {
		a := answers[n%len(answers)]
		n++
		return map[string]string{"SchemaValidation.lean": a}
	})
	var got string
	var err error
	for _, rounds := range []int{2, 1} { // the three answers, each in a round
		got, err = theoryLeanPreflight(1, "r", "b", schemaValidationSection, rounds)
	}
	if n != 3 {
		t.Fatalf("%d repair round(s), want 3", n)
	}
	if err == nil || !strings.Contains(err.Error(), "BLOCKED") || !strings.Contains(err.Error(), "SchemaValidation.lean: objA_plain") {
		t.Fatalf("not blocked, or the declaration not named: %v", err)
	}
	if !strings.Contains(got, objAPlainSimp) {
		t.Fatalf("a repair that changed more than the proof was taken:\n%s", got)
	}
	if strings.Contains(got, objAPlainSimp+"\n  · rfl") {
		t.Fatalf("a repair that still fails in Axle was taken:\n%s", got)
	}
	if why := theoryFixOutside(schemaValidationLean, answers[0], []string{"objA_plain"}); !strings.Contains(why, "isSome") {
		t.Errorf("the changed statement is not what is named: %q", why)
	}
	if why := theoryFixOutside(schemaValidationLean, answers[1], TheoremNames(schemaValidationLean)); !strings.Contains(why, "axiom cheat") {
		t.Errorf("the axiom is not what is named: %q", why)
	}
	if why := theoryFixOutside(schemaValidationLean, answers[0], TheoremNames(schemaValidationLean)); !strings.Contains(why, "isSome") {
		t.Errorf("the changed statement is not what is named over every theorem: %q", why)
	}
	// the proof alone changed passes the comparison
	if why := theoryFixOutside(schemaValidationLean, strings.Replace(schemaValidationLean, objAPlainSimp, "  · simp_all\n  · rfl", 1), []string{"objA_plain"}); why != "" {
		t.Errorf("a change of the failing proof alone is refused: %s", why)
	}
}

// A file Axle gives no answer on does not stop the pipeline (an outage is not a wrong proof).
func TestNoAnswerFromAxleDoesNotBlockTheTheory(t *testing.T) {
	withLeanCheckDir(t)
	old := leanVerifyFn
	defer func() { leanVerifyFn = old }()
	leanVerifyFn = func(string) string { return "" }
	SetAxleVerifier(func(string) string { return "" })
	defer SetAxleVerifier(nil)
	Proofs.Reset()
	prompts := withFixRunner(t, func(string) map[string]string { return nil })
	if _, err := dev_proof_preflight(1, "r", "b", schemaValidationSection); err != nil || len(*prompts) != 0 {
		t.Fatalf("no answer blocked the theory or started a repair: %v, %d repair(s)", err, len(*prompts))
	}
}

// Any theorem's proof may change in a repair, not only the ones the error positions were put
// to: a position read against the wrong lines names a neighbour, and a right repair refused
// twice stops the pipeline.
func TestARepairOfAProofTheErrorWasNotPutToIsTaken(t *testing.T) {
	withLeanCheckDir(t)
	old := leanVerifyFn
	defer func() { leanVerifyFn = old }()
	leanVerifyFn = failsWhileHolding(t, "· simp [propChecks")
	SetAxleVerifier(func(string) string { return "" })
	defer SetAxleVerifier(nil)
	Proofs.Reset()
	// the repair rewrites objA_plain's proof and, with it, validate_zero's
	fixed := strings.Replace(strings.Replace(schemaValidationLean, objAPlainSimp, "  · simp_all", 1), ":= rfl", ":= by rfl", 1)
	withFixRunner(t, func(string) map[string]string { return map[string]string{"SchemaValidation.lean": fixed} })
	got, err := theoryLeanPreflight(1, "r", "b", schemaValidationSection, 2)
	if err != nil || !strings.Contains(got, "validate 0 s v = false := by rfl") {
		t.Fatalf("a repair touching another theorem's proof is refused: %v", err)
	}
}

// The repaired theory is stored as the commit's theory: a later commit carries its modules
// from the store (theory_carry.go). 12/21 the fix of objA_plain reached only the dev branch's
// .einsteinOS/theory.md, and commit 9's carry of commit 8's stored theory would hold the failing
// proof again.
func TestTheRepairedTheoryIsStoredForTheCommit(t *testing.T) {
	withLeanCheckDir(t)
	old := leanVerifyFn
	defer func() { leanVerifyFn = old }()
	leanVerifyFn = failsWhileHolding(t, "· simp [propChecks")
	SetAxleVerifier(func(string) string { return "" })
	defer SetAxleVerifier(nil)
	Proofs.Reset()
	oldS := storeComposedTheoryFn
	var shas, theories []string
	storeComposedTheoryFn = func(owner, name, sha, prevSHA, theory string) {
		shas = append(shas, owner+"/"+name+"@"+sha)
		theories = append(theories, theory)
	}
	defer func() { storeComposedTheoryFn = oldS }()
	theorem_store("gong-sisi2131/einsteinOS", carryNext, schemaValidationSection, 0)
	fixed := strings.Replace(schemaValidationLean, objAPlainSimp, "  · simp_all", 1)
	withFixRunner(t, func(string) map[string]string { return map[string]string{"SchemaValidation.lean": fixed} })
	if _, err := theoryLeanPreflight(1, "gong-sisi2131/einsteinOS", "b", schemaValidationSection, 2); err != nil {
		t.Fatal(err)
	}
	if len(shas) != 1 || shas[0] != "gong-sisi2131/einsteinOS@"+carryNext || !strings.Contains(theories[0], "· simp_all") {
		t.Fatalf("stored %v", shas)
	}
}

// The repair conversation's files are read by the id it has once it ended. 12/21 the id was
// read right after the fork, before the conversation had one, and no file of the four repair
// conversations was looked for.
func TestTheRepairsFilesAreReadByTheIdItHasWhenItEnds(t *testing.T) {
	oldF, oldW, oldI, oldD := theoryFixForkFn, theoryFixWaitFn, theoryFixConvIDFn, theoryFixFilesFn
	defer func() { theoryFixForkFn, theoryFixWaitFn, theoryFixConvIDFn, theoryFixFilesFn = oldF, oldW, oldI, oldD }()
	ended := false
	theoryFixForkFn = func(prompt, role string) (int64, error) { return 77, nil }
	theoryFixWaitFn = func(pid int64) (int64, int, error) { ended = true; return 0, 0, nil }
	theoryFixConvIDFn = func(pid int64) string {
		if !ended {
			return ""
		}
		return "74305e2c-2c5a-41b7-88d4-a1825b875727"
	}
	theoryFixFilesFn = func(convID string) []chunkFile {
		if convID != "74305e2c-2c5a-41b7-88d4-a1825b875727" {
			return nil
		}
		return []chunkFile{{Name: "SchemaValidation.lean", Content: []byte(schemaValidationLean)}}
	}
	got := theoryFileFixRunner(1, "gong-sisi2131/einsteinOS", "proof_fix_1", 1, "p")
	if got["SchemaValidation.lean"] != schemaValidationLean {
		t.Fatalf("files %v", got)
	}
}

// A repair that escapes a name a definition uses, «to» for to, changes no definition. 12/21
// AgentInvocationContext.lean's "| transfer (to : String)" did not parse in Axle, and both
// repairs escaped the name.
func TestARepairThatEscapesANameChangesNoDefinition(t *testing.T) {
	was := "inductive StepEnd where\n  | final\n  | transfer (to : String)\n\ntheorem transfer_stops (a : String) : (StepEnd.transfer a).stops = true := rfl\n"
	now := strings.Replace(was, "(to : String)", "(«to» : String)", 1)
	if why := theoryFixOutside(was, now, TheoremNames(was)); why != "" {
		t.Fatalf("the escaped name is a changed definition: %s", why)
	}
	other := strings.Replace(was, "(to : String)", "(target : String)", 1)
	if why := theoryFixOutside(was, other, TheoremNames(was)); why == "" {
		t.Fatal("a renamed parameter is taken as no change")
	}
	if !strings.Contains(theoryFixAnswerFact, "«name» is that name") {
		t.Fatal("the repair is not told an escaped name is the name")
	}
}

// The repair is told its work goes where the kernel reads it. 12/21 74305e2c, told
// "推到chen-daqi312/moonds 的 einsteinOS/theory", spent six rounds on git push.
func TestARepairIsToldItsWorkGoesWhereTheKernelReadsIt(t *testing.T) {
	withLeanCheckDir(t)
	old := leanVerifyFn
	defer func() { leanVerifyFn = old }()
	leanVerifyFn = failsWhileHolding(t, "· simp [propChecks")
	SetAxleVerifier(func(string) string { return "" })
	defer SetAxleVerifier(nil)
	Proofs.Reset()
	RegisterDevRepo("chen-daqi312", "moonds", "")
	defer func() { dev_repos_mu.Lock(); delete(dev_repos, "chen-daqi312/moonds"); dev_repos_mu.Unlock() }()
	prompts := withFixRunner(t, func(string) map[string]string { return nil })
	theoryLeanPreflight(1, "r", "b", schemaValidationSection, 1)
	if len(*prompts) == 0 || !strings.Contains((*prompts)[0], "推到"+TheoryOutputsDir) || strings.Contains((*prompts)[0], "einsteinOS/theory,") {
		t.Fatalf("where the work goes: %q", (*prompts)[0][strings.LastIndex((*prompts)[0], "推到")-20:])
	}
}

// The repair is given the done line a theory conversation is given, so it can end when its
// files are in place. 12/21 74305e2c ran to max_rounds=15 with its files in place from round 1.
func TestARepairIsToldHowToEnd(t *testing.T) {
	withLeanCheckDir(t)
	old := leanVerifyFn
	defer func() { leanVerifyFn = old }()
	leanVerifyFn = failsWhileHolding(t, "· simp [propChecks")
	SetAxleVerifier(func(string) string { return "" })
	defer SetAxleVerifier(nil)
	Proofs.Reset()
	prompts := withFixRunner(t, func(string) map[string]string { return nil })
	theoryLeanPreflight(1, "r", "b", schemaValidationSection, 1)
	if len(*prompts) == 0 || !strings.Contains((*prompts)[0], DoneMarker) {
		t.Fatal("the repair is not told how to end")
	}
}

// 12/24 00:19–00:37 Axle answered nothing: the repairs of the four files that had failed at
// 23:30:01 could not be checked and were not taken, the files came back "could not be checked",
// and the pipeline planned its units from them as if they checked. A file Axle found failing stays
// failing on the same text; the kernel waits for Axle, and repairs it once Axle answers.
func TestAFileAxleFoundFailingIsNotPassedWhenAxleStopsAnswering(t *testing.T) {
	withLeanCheckDir(t)
	old := leanVerifyFn
	defer func() { leanVerifyFn = old }()
	failing := failsWhileHolding(t, "· simp [propChecks")
	down := false
	leanVerifyFn = func(p string) string {
		if down {
			return ""
		}
		return failing(p)
	}
	SetAxleVerifier(func(string) string { return "" })
	defer SetAxleVerifier(nil)
	oldW, oldS := theoryLeanAxleWait, theoryLeanSleep
	defer func() { theoryLeanAxleWait, theoryLeanSleep = oldW, oldS }()
	waited := 0
	theoryLeanSleep = func(time.Duration) {
		waited++
		if waited == 3 {
			down = false // Axle answers again
		}
	}
	Proofs.Reset()
	fixed := strings.Replace(schemaValidationLean, objAPlainSimp, "  · simp_all", 1)
	rounds := 0
	withFixRunner(t, func(string) map[string]string {
		rounds++
		if rounds == 1 {
			down = true // Axle stops answering while the first repair runs
		}
		return map[string]string{"SchemaValidation.lean": fixed}
	})
	got, err := theoryLeanPreflight(1, "r", "b", schemaValidationSection, 2)
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if waited != 3 {
		t.Errorf("waited %d time(s) for Axle, want 3", waited)
	}
	if rounds != 2 || !strings.Contains(got, "· simp_all") {
		t.Fatalf("%d round(s); the repair taken once Axle answered: %v", rounds, strings.Contains(got, "· simp_all"))
	}

	// Axle never answering again: the file is still failing when the waits are spent
	Proofs.Reset()
	withLeanCheckDir(t)
	down, waited, rounds = false, 0, 0
	theoryLeanSleep = func(time.Duration) { waited++ }
	withFixRunner(t, func(string) map[string]string {
		rounds++
		down = true
		return map[string]string{"SchemaValidation.lean": fixed}
	})
	_, err = theoryLeanPreflight(1, "r", "b", schemaValidationSection, 1)
	if err == nil || !strings.Contains(err.Error(), "BLOCKED") || !strings.Contains(err.Error(), "SchemaValidation.lean: objA_plain") {
		t.Fatalf("a failing file passed when Axle stopped answering: %v", err)
	}
	if waited != theoryLeanAxleWaits {
		t.Errorf("waited %d time(s), want %d", waited, theoryLeanAxleWaits)
	}
}

// 12/24 01:56 the run restarted after the five files of commit 11 had failed at 23:30:01, and at
// 02:18 Axle answered none of them: a failure kept by the earlier run keeps them failing.
func TestAFailureKeptByAnEarlierRunIsNotPassedWhenAxleGivesNoAnswer(t *testing.T) {
	withLeanCheckDir(t)
	old := leanVerifyFn
	defer func() { leanVerifyFn = old }()
	failing := failsWhileHolding(t, "· simp [propChecks")
	SetAxleVerifier(func(string) string { return "" })
	defer SetAxleVerifier(nil)
	oldS := theoryLeanSleep
	defer func() { theoryLeanSleep = oldS }()
	waited := 0
	theoryLeanSleep = func(time.Duration) { waited++ }
	Proofs.Reset()
	// the earlier run: Axle answers, the file fails, and that is kept
	leanVerifyFn = failing
	cs := checkTheoryLean("r", schemaValidationSection)
	if len(cs) != 1 {
		t.Fatalf("%d checks", len(cs))
	}
	c := cs[0]
	if !c.Usable || c.OK {
		t.Fatalf("the earlier check: %+v", c)
	}
	if k, ok := theoryLeanStoredFailed(c.SHA); !ok || strings.Join(k.Failed, ",") != strings.Join(c.Failed, ",") {
		t.Fatalf("not kept: %+v %v", k, ok)
	}
	// the restarted run: Axle answers nothing
	leanVerifyFn = func(string) string { return "" }
	withFixRunner(t, func(string) map[string]string { return nil })
	_, err := theoryLeanPreflight(1, "r", "b", schemaValidationSection, 1)
	if err == nil || !strings.Contains(err.Error(), "SchemaValidation.lean: objA_plain") {
		t.Fatalf("the kept failure passed: %v", err)
	}
	if waited == 0 {
		t.Error("the kernel did not wait for Axle")
	}
}

// 12/24 GenaiModel.lean's round 1 was refused for "decide failed to reduce … containsSubstr", and
// round 2, shown only the file and its first errors, made the same answer. The next round is told
// why the last round's answer of each file was not taken.
func TestTheNextRoundIsToldWhyTheLastAnswerWasNotTaken(t *testing.T) {
	withLeanCheckDir(t)
	old := leanVerifyFn
	defer func() { leanVerifyFn = old }()
	const second = "  · decide -- containsSubstr"
	failing := failsWhileHolding(t, "· simp [propChecks")
	decideFails := fakeAxleAt(t, second, "Tactic `decide` failed to reduce containsSubstr")
	leanVerifyFn = func(p string) string {
		if strings.Contains(p, second) {
			return decideFails(p)
		}
		return failing(p)
	}
	SetAxleVerifier(func(string) string { return "" })
	defer SetAxleVerifier(nil)
	Proofs.Reset()
	var prompts []string
	withFixRunner(t, func(p string) map[string]string {
		prompts = append(prompts, p)
		return map[string]string{"SchemaValidation.lean": strings.Replace(schemaValidationLean, objAPlainSimp, second, 1)}
	})
	_, err := theoryLeanPreflight(1, "r", "b", schemaValidationSection, 2)
	if err == nil || len(prompts) != 2 {
		t.Fatalf("%d round(s), err %v", len(prompts), err)
	}
	if strings.Contains(prompts[0], "was not taken") {
		t.Errorf("round 1 is told of a round before it:\n%s", prompts[0])
	}
	if !strings.Contains(prompts[1], "round 1's answer of SchemaValidation.lean was not taken") || !strings.Contains(prompts[1], "`decide` failed to reduce containsSubstr") {
		t.Errorf("round 2 is not told why round 1's answer was not taken")
	}
}
