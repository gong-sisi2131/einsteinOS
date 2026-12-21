package kernel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What a review changes in the mirror turns its PASS into a FAIL that carries the change.
// 11/14 19:30 unit ub848524604's review fixed carve in MtpDraftChain.lean in the mirror and
// passed the unit; the branch kept "carve (base + bump n) ns".
func TestAReviewThatChangesTheUnitDoesNotPassIt(t *testing.T) {
	mirror := t.TempDir()
	merged := "def carve (base : Nat) : List Nat → List Nat\n  | [] => []\n  | n :: rest => base :: carve (base + bump n) ns\n"
	put := func(f, body string) {
		os.MkdirAll(filepath.Dir(filepath.Join(mirror, f)), 0o755)
		os.WriteFile(filepath.Join(mirror, f), []byte(body), 0o644)
	}
	put("lean/ub848/MtpDraftChain.lean", merged)
	put("src/core/session.cpp", "int x;\n")
	before, err := snapshotTree(mirror)
	if err != nil {
		t.Fatal(err)
	}
	shown := func(f string) string {
		if f == "lean/ub848/MtpDraftChain.lean" {
			return merged
		}
		return ""
	}
	if v := reviewEditVerdict("PASS", mirror, before, shown); v != "PASS" {
		t.Fatalf("nothing changed: %s", v)
	}
	// the review's sed at 19:30:44
	put("lean/ub848/MtpDraftChain.lean", strings.Replace(merged, "bump n) ns", "bump n) rest", 1))
	v := reviewEditVerdict("PASS", mirror, before, shown)
	if !strings.HasPrefix(v, "FAIL: the review changed the unit's files (lean/ub848/MtpDraftChain.lean)") ||
		!strings.Contains(v, "-  | n :: rest => base :: carve (base + bump n) ns") || !strings.Contains(v, "+  | n :: rest => base :: carve (base + bump n) rest") {
		t.Fatalf("a PASS after changing the unit: %s", v)
	}
	if v := reviewEditVerdict("FAIL: carve does not type-check", mirror, before, shown); !strings.HasPrefix(v, "FAIL: carve does not type-check\nthe review also changed") {
		t.Fatalf("a FAIL keeps its reason and carries the change: %s", v)
	}
}

// A review that gave no verdict leaves nothing for the next one to answer for. 12/21 unit
// u47cf55cfbe: review 5d5add1d changed objA_plain's proof in .einsteinOS/theory.md and gave no
// verdict; review 3d153ced changed nothing there, passed the unit, and its PASS was made a FAIL
// for the change of 5d5add1d.
func TestAReviewIsNotAnsweredForTheChangesOfAReviewThatGaveNoVerdict(t *testing.T) {
	mirror := t.TempDir()
	branch := map[string]string{
		".einsteinOS/theory.md":                            "  · simp [propChecks, patChecks, depFold, h1, h2, h3, h4, h5, h6, h7, h8, h9, h10]\n",
		"tests/jsonschema/schema_validation_props_test.cc": "int main() { return 0; }\n",
	}
	put := func(f, body string) {
		os.MkdirAll(filepath.Dir(filepath.Join(mirror, f)), 0o755)
		os.WriteFile(filepath.Join(mirror, f), []byte(body), 0o644)
	}
	for f, b := range branch {
		put(f, b)
	}
	shown := func(f string) string { return branch[f] }
	before, err := snapshotTree(mirror)
	if err != nil {
		t.Fatal(err)
	}
	// review 5d5add1d: the proof changed, a scratch file written, the test taken out
	put(".einsteinOS/theory.md", "  · simp (config := { maxSteps := 400000 }) [propChecks, patChecks, depFold, h1, h2, h3, h4, h5, h6, h7, h8, h9, h10]\n")
	put("SchemaValidation.lean", "theorem objA_plain : True := trivial\n")
	os.Remove(filepath.Join(mirror, "tests/jsonschema/schema_validation_props_test.cc"))
	if v := reviewEditVerdict("PASS", mirror, before, shown); !strings.HasPrefix(v, "FAIL: the review changed") {
		t.Fatalf("the left change is not measured at all: %s", v)
	}
	got, err := reviewPutBack(mirror, before, shown)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ", ") != ".einsteinOS/theory.md, SchemaValidation.lean (taken out), tests/jsonschema/schema_validation_props_test.cc" {
		t.Errorf("put back %v", got)
	}
	if changed, removed, _ := treeDelta(mirror, before); len(changed)+len(removed) != 0 {
		t.Fatalf("the mirror is not the verified tree again: changed %v removed %v", changed, removed)
	}
	// review 3d153ced changes nothing and passes
	if v := reviewEditVerdict("PASS", mirror, before, shown); v != "PASS" {
		t.Fatalf("the next review's PASS: %s", v)
	}
}
