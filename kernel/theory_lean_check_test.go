package kernel

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

// 12/21 SchemaValidation.lean of einsteinOS' commit 8, as the theory held it: objA_plain's simp
// exceeds the steps simp is given.
const schemaValidationLean = `/-!
# MODULE: schema_validation
SOURCES: internal/jsonschema/validate.go
-/
namespace EinsteinOS.Validate

/-- Without array keywords, the array step succeeds. -/
theorem arrA_plain (rec : Sch → JVal → Option Ann) (s : Sch) (v : JVal) (a : Ann)
    (h : plainArr s) : arrA rec s v a = some a := by
  obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := h
  cases v <;> simp [arrA, containsStep, Ann.noteEnd, h1, h2, h3, h4, h5, h6, h7]

/-- Without object keywords, the object step succeeds. -/
theorem objA_plain (rec : Sch → JVal → Option Ann) (s : Sch) (v : JVal) (a : Ann)
    (h : plainObj s) : (objA rec s v a).isSome = true := by
  obtain ⟨h1, h2, h3, h4, h5, h6, h7, h8, h9, h10⟩ := h
  unfold objA
  split
  · rfl
  · simp [propChecks, patChecks, depFold, h1, h2, h3, h4, h5, h6, h7, h8, h9, h10]

theorem validate_zero (s : Sch) (v : JVal) : validate 0 s v = false := rfl

end EinsteinOS.Validate
`

const schemaValidationSection = "## FILE: /mnt/user-data/outputs/SchemaValidation.lean\n" + schemaValidationLean

// fakeAxleAt answers as Axle does: the content it elaborated with its header in front, and an
// error at the line of the sent content that holds mark (none when mark is "").
func fakeAxleAt(t *testing.T, mark, msg string) func(string) string {
	return func(payload string) string {
		var p struct {
			Content string `json:"content"`
		}
		json.Unmarshal([]byte(payload), &p)
		echoed := "import Mathlib\n\n" + p.Content
		ans := map[string]any{"content": echoed, "okay": true, "lean_messages": map[string]any{"errors": []any{}}}
		if mark != "" {
			for i, l := range strings.Split(echoed, "\n") {
				if strings.Contains(l, mark) {
					ans["okay"] = false
					ans["lean_messages"] = map[string]any{"errors": []any{
						"-:" + strconv.Itoa(i+1) + ":2-" + strconv.Itoa(i+1) + ":6: error: " + msg + "\n"}}
					break
				}
			}
		}
		b, _ := json.Marshal(ans)
		return string(b)
	}
}

func withLeanCheckDir(t *testing.T) {
	old := theoryLeanChecksDir
	dir := t.TempDir()
	theoryLeanChecksDir = func() string { return dir }
	t.Cleanup(func() { theoryLeanChecksDir = old })
}

// The theory's .lean files are checked by the kernel, and an error is put to the declaration
// whose lines hold it. 12/21 SchemaValidation.lean's objA_plain failed in Axle ("simp failed:
// maximum number of steps exceeded") at the reviews, two hours after unit u47cf55cfbe passed.
func TestTheTheorysLeanFilesAreCheckedByTheKernel(t *testing.T) {
	withLeanCheckDir(t)
	old := leanVerifyFn
	defer func() { leanVerifyFn = old }()
	calls := 0
	fail := fakeAxleAt(t, "· simp [propChecks", "`simp` failed: maximum number of steps exceeded")
	leanVerifyFn = func(p string) string { calls++; return fail(p) }
	Proofs.Reset()
	cs := checkTheoryLean("gong-sisi2131/einsteinOS", "intro\n\n"+schemaValidationSection)
	if len(cs) != 1 || cs[0].File != "SchemaValidation.lean" {
		t.Fatalf("checks %+v", cs)
	}
	c := cs[0]
	if !c.Usable || c.OK || strings.Join(c.Failed, ",") != "objA_plain" {
		t.Fatalf("the failing declaration is not named: %+v", c)
	}
	if !strings.Contains(strings.Join(c.Errors, "\n"), "maximum number of steps exceeded") {
		t.Errorf("Axle's error is not kept: %v", c.Errors)
	}
	if r, _ := Proofs.Get("objA_plain"); r.Status != ProofFailed {
		t.Errorf("objA_plain is %q in the ledger", r.Status)
	}
	if r, _ := Proofs.Get("arrA_plain"); r.Status != ProofUnverified {
		t.Errorf("arrA_plain, beside a failing declaration, is %q", r.Status)
	}
	if got := theoryLeanFailedNames(cs); strings.Join(got, ";") != "SchemaValidation.lean: objA_plain" {
		t.Errorf("failed names %v", got)
	}
	// the file fixed: it checks, every theorem is verified, and the passing text is kept
	leanVerifyFn = func(p string) string { calls++; return fakeAxleAt(t, "", "")(p) }
	fixed := strings.Replace(schemaValidationSection, "  · simp [propChecks", "  · simp (config := { maxSteps := 400000 }) [propChecks", 1)
	calls = 0
	if c := checkTheoryLean("r", fixed)[0]; !c.OK || calls != 1 {
		t.Fatalf("the fixed file: %+v (Axle asked %d)", c, calls)
	}
	for _, n := range []string{"arrA_plain", "objA_plain", "validate_zero"} {
		if r, _ := Proofs.Get(n); r.Status != ProofVerified {
			t.Errorf("%s is %q after the file checked", n, r.Status)
		}
	}
	if c := checkTheoryLean("r", fixed)[0]; !c.OK || !c.Stored || calls != 1 {
		t.Errorf("the same text is sent to Axle again: %+v (asked %d)", c, calls)
	}
}

// A theory file that holds sorry fails without asking Axle; no answer from Axle leaves it
// unchecked and the ledger as it was.
func TestATheoryFileWithSorryFailsAndNoAnswerChecksNothing(t *testing.T) {
	withLeanCheckDir(t)
	old := leanVerifyFn
	defer func() { leanVerifyFn = old }()
	asked := false
	leanVerifyFn = func(string) string { asked = true; return "" }
	Proofs.Reset()
	sorried := strings.Replace(schemaValidationSection, "validate 0 s v = false := rfl", "validate 0 s v = false := by sorry", 1)
	c := checkTheoryLean("r", sorried)[0]
	if asked || c.OK || strings.Join(c.Failed, ",") != "validate_zero" {
		t.Fatalf("sorry: %+v (asked %v)", c, asked)
	}
	if r, _ := Proofs.Get("validate_zero"); r.Status != ProofFailed {
		t.Fatalf("validate_zero, which holds sorry, is %q", r.Status)
	}
	c = checkTheoryLean("r", schemaValidationSection)[0]
	if c.Usable || c.OK {
		t.Fatalf("no answer: %+v", c)
	}
	if r, _ := Proofs.Get("validate_zero"); r.Status != ProofFailed {
		t.Errorf("no answer changed the ledger: validate_zero is %q", r.Status)
	}
}

// dev_proof_preflight checks a theory of bare .lean files instead of saying there is nothing
// to check.
func TestThePreflightChecksABareLeanTheory(t *testing.T) {
	withLeanCheckDir(t)
	old := leanVerifyFn
	defer func() { leanVerifyFn = old }()
	asked := 0
	leanVerifyFn = func(p string) string { asked++; return fakeAxleAt(t, "", "")(p) }
	SetAxleVerifier(func(string) string { return "" })
	defer SetAxleVerifier(nil)
	Proofs.Reset()
	if _, err := dev_proof_preflight(1, "r", "b", schemaValidationSection); err != nil {
		t.Fatal(err)
	}
	if asked != 1 {
		t.Fatalf("the theory's .lean file was sent to Axle %d time(s)", asked)
	}
	if r, _ := Proofs.Get("validate_zero"); r.Status != ProofVerified {
		t.Errorf("validate_zero is %q", r.Status)
	}
}

// What is sent to Axle is the file's text, not the theory's "## FILE:" line in front of it.
func TestATheoryFileIsSentWithoutItsSectionLine(t *testing.T) {
	withLeanCheckDir(t)
	old := leanVerifyFn
	defer func() { leanVerifyFn = old }()
	var sent string
	leanVerifyFn = func(p string) string { sent = p; return fakeAxleAt(t, "", "")(p) }
	checkTheoryLean("r", "intro\n\n"+schemaValidationSection)
	if strings.Contains(sent, "## FILE") || !strings.Contains(sent, "namespace EinsteinOS.Validate") {
		t.Fatalf("sent %.200s", sent)
	}
	checkTheoryLean("r", "## MODULE: Alpha.lean\ntheorem Alpha_ok : True := trivial\n"+strings.Repeat("-- spec\n", 10))
	if strings.Contains(sent, "## MODULE") || !strings.Contains(sent, "Alpha_ok") {
		t.Fatalf("sent %.200s", sent)
	}
}

func withTheoryLeanChecks(t *testing.T, cs ...theoryLeanCheck) {
	theoryLeanChecks.Lock()
	old := theoryLeanChecks.m
	theoryLeanChecks.m = map[string]theoryLeanCheck{}
	for _, c := range cs {
		theoryLeanChecks.m[c.File] = c
	}
	theoryLeanChecks.Unlock()
	t.Cleanup(func() {
		theoryLeanChecks.Lock()
		theoryLeanChecks.m = old
		theoryLeanChecks.Unlock()
	})
}

// A unit's conversation and its review are told what the kernel measured of the unit's theory
// files. 12/21 unit u47cf55cfbe's reviews were told nothing of SchemaValidation.lean's proofs
// and spent two hours checking them through Axle.
func TestAUnitAndItsReviewAreToldTheKernelsCheckOfItsTheoryFiles(t *testing.T) {
	withTheoryLeanChecks(t, theoryLeanCheck{File: "Alpha.lean", Usable: true, OK: true, Theorems: 1})
	if got := unitLeanFiles([]string{"SchemaValidation.lean#items: objA_plain", "SchemaValidation.lean", "Alpha.lean"}); strings.Join(got, ",") != "SchemaValidation.lean,Alpha.lean" {
		t.Fatalf("files %v", got)
	}
	env := newDevEnv(t, theory2("Alpha"))
	env.model.unitWork = func(prompt, unit string, n int) {
		mustWrite(env.mirror, "src/impl.cu", "// implementation\n")
		env.model.writeScripts(unit, 0, 0, "built")
	}
	if _, err := dev_from_theorems(9201, &Step{Owner: "ref", Repo: "proj"}); err != nil {
		t.Fatalf("dev_from_theorems: %v", err)
	}
	var dev, review bool
	for _, p := range env.model.prompts {
		told := strings.Contains(p, "[PROOF STATUS] the unit's theory files") && strings.Contains(p, "Alpha.lean CHECKED: every declaration elaborates (1 theorem(s))")
		if strings.Contains(p, "[THEORY — unit ") {
			dev = dev || told
		}
		if strings.Contains(p, "[VERDICT] the kernel reads the last line") {
			review = review || told
		}
	}
	if !dev || !review {
		t.Fatalf("told the unit %v, the review %v", dev, review)
	}
}

// A review's PASS is a FAIL when the kernel's own check of the unit's theory files fails: what
// the review wrote about Lean is not an input (51945f22).
func TestAReviewsPassIsNotTakenOverTheKernelsFailedCheck(t *testing.T) {
	withTheoryLeanChecks(t, theoryLeanCheck{File: "Alpha.lean", Usable: true, Failed: []string{"Alpha_ok"},
		Errors: []string{"-:2:0: error: `simp` failed: maximum number of steps exceeded"}, Theorems: 1})
	env := newDevEnv(t, theory2("Alpha"))
	env.model.unitWork = func(prompt, unit string, n int) {
		mustWrite(env.mirror, "src/impl.cu", "// implementation\n")
		env.model.writeScripts(unit, 0, 0, "built")
	}
	dev_from_theorems(9202, &Step{Owner: "ref", Repo: "proj"})
	branch := devBranchFor("ref/proj", "refsha1", 9202)
	if plan := bareShow(env.bare, devStateBranch+":"+devStatePlanPath(branch)); strings.Contains(plan, `"pass": true`) {
		t.Fatalf("the unit passed on a review over a failing theory file:\n%s", plan)
	}
	told := false
	for _, p := range env.model.prompts {
		if strings.Contains(p, "Alpha.lean FAILED: Alpha_ok") {
			told = true
		}
	}
	if !told {
		t.Fatal("the failing check is not told")
	}
	if v := theoryLeanReviewVerdict([]string{"Alpha.lean#items: Alpha_ok"}); !strings.HasPrefix(v, "FAIL: proof_failed: ") || !strings.Contains(v, "Alpha.lean: Alpha_ok") {
		t.Fatalf("verdict %q", v)
	}
}

// The theory's last file is what is sent to Axle, not the listing of light files after it.
// 12/21 the last file of both theories failed on the listing's first line ("unexpected token '['").
func TestTheLastTheoryFileIsSentWithoutTheLightFilesListing(t *testing.T) {
	withLeanCheckDir(t)
	old := leanVerifyFn
	defer func() { leanVerifyFn = old }()
	var sent string
	leanVerifyFn = func(p string) string { sent = p; return fakeAxleAt(t, "", "")(p) }
	theory := schemaValidationSection + "\n\n" + theoryLightFilesHeader + "\n  go.mod (12 lines)\n  internal/gen.go (40 lines)\n"
	c := checkTheoryLean("r", theory)[0]
	if strings.Contains(sent, "LIGHT FILES") || strings.Contains(sent, "go.mod (12 lines)") || !strings.Contains(sent, "end EinsteinOS.Validate") || !c.OK {
		t.Fatalf("sent %.300s", sent[strings.Index(sent, "end EinsteinOS"):])
	}
}
