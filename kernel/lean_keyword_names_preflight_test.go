package kernel

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

// httprrCoreLean: 12/25 HttprrCore.lean's statement with the keyword matches as a parameter, and
// a theorem after it whose proof Axle may fail
const httprrCoreLean = "def route (flag : String) (rec : Bool) : String := if rec then \"create\" else flag\n\n" +
	"theorem open_routes_to_create_iff (flag : String) (matches : Bool) :\n" +
	"    route flag matches = \"create\" ↔ matches = true ∨ flag = \"create\" := by\n" +
	"  cases matches <;> simp [route]\n\n" +
	"theorem body_eof_iff (n : Nat) : n + 0 = n := by\n" +
	"  decide\n"

// fakeAxleLines answers as Axle does, an error at each line of the content holding a mark of
// errs (mark → message)
func fakeAxleLines(errs map[string]string) func(string) string {
	return func(payload string) string {
		var p struct {
			Content string `json:"content"`
		}
		json.Unmarshal([]byte(payload), &p)
		echoed := "import Mathlib\n\n" + p.Content
		var es []any
		for i, l := range strings.Split(echoed, "\n") {
			for mark, msg := range errs {
				if strings.Contains(l, mark) {
					es = append(es, "-:"+strconv.Itoa(i+1)+":2-"+strconv.Itoa(i+1)+":6: error: "+msg+"\n")
				}
			}
		}
		b, _ := json.Marshal(map[string]any{"content": echoed, "okay": len(es) == 0, "lean_messages": map[string]any{"errors": es}})
		return string(b)
	}
}

func withFakeAxle(t *testing.T, f func(string) string) {
	withLeanCheckDir(t)
	old := leanVerifyFn
	t.Cleanup(func() { leanVerifyFn = old })
	leanVerifyFn = f
	SetAxleVerifier(func(string) string { return "" })
	t.Cleanup(func() { SetAxleVerifier(nil) })
	Proofs.Reset()
}

const keywordAsName = "unexpected token 'matches'; expected '_' or identifier"

// A theory file failing only for a keyword written as a name is escaped by the kernel and passes
// with no repair round. 12/24 04:06, 05:28 and 12/25 02:54 commit 11 of gong-sisi2131/einsteinOS
// was blocked by HttprrCore.lean's "(matches : Bool)", which neither repair wrote as «matches».
func TestAKeywordWrittenAsANameIsEscapedByTheKernel(t *testing.T) {
	withFakeAxle(t, fakeAxleLines(map[string]string{"(matches : Bool)": keywordAsName}))
	prompts := withFixRunner(t, func(string) map[string]string { return nil })
	theory := "intro\n\n## FILE: /mnt/user-data/outputs/HttprrCore.lean\n" + httprrCoreLean
	got, err := dev_proof_preflight(1, "gong-sisi2131/einsteinOS", "b", theory)
	if err != nil {
		t.Fatalf("blocked: %v", err)
	}
	if len(*prompts) != 0 {
		t.Fatalf("a repair round was spent on a keyword: %v", *prompts)
	}
	if !strings.Contains(got, "(«matches» : Bool)") || !strings.Contains(got, "cases «matches»") ||
		leanUnescapeIdents(got) != leanUnescapeIdents(theory) {
		t.Fatalf("the theory does not hold the escaped names, and only them:\n%s", got)
	}
	theoryLeanChecks.Lock()
	c := theoryLeanChecks.m["HttprrCore.lean"]
	theoryLeanChecks.Unlock()
	if !c.OK {
		t.Fatalf("the kernel's latest check of the file is not the escaped text's: %+v", c)
	}
}

// What still fails once the keyword is escaped goes to the repair, which is given the escaped
// text. 12/25 HttprrCore.lean failed "Tactic `decide` failed to reduce" too.
func TestWhatStillFailsAfterTheEscapeIsRepaired(t *testing.T) {
	withFakeAxle(t, fakeAxleLines(map[string]string{
		"(matches : Bool)": keywordAsName,
		"  decide":         "Tactic `decide` failed to reduce",
	}))
	prompts := withFixRunner(t, func(p string) map[string]string {
		i := strings.Index(p, "```lean\n")
		j := strings.Index(p[i+8:], "\n```")
		return map[string]string{"HttprrCore.lean": strings.Replace(p[i+8:i+8+j], "  decide", "  simp", 1)}
	})
	theory := "intro\n\n## FILE: /mnt/user-data/outputs/HttprrCore.lean\n" + httprrCoreLean
	got, err := dev_proof_preflight(1, "gong-sisi2131/einsteinOS", "b", theory)
	if err != nil {
		t.Fatalf("blocked: %v", err)
	}
	if len(*prompts) != 1 || !strings.Contains((*prompts)[0], "(«matches» : Bool)") ||
		!strings.Contains((*prompts)[0], "failing: body_eof_iff") || strings.Contains((*prompts)[0], "failing: open_routes") {
		t.Fatalf("the repair is not given the escaped text and only the proof still failing: %v", *prompts)
	}
	if !strings.Contains(got, "(«matches» : Bool)") || !strings.Contains(got, "  simp\n") {
		t.Fatalf("the theory does not hold the escape and the repair:\n%s", got)
	}
}

// An escape that makes a declaration fail that did not fail before is not the theory's: the
// keyword was used as a keyword too.
func TestAnEscapeThatFailsAnotherDeclarationIsNotTaken(t *testing.T) {
	withFakeAxle(t, fakeAxleLines(map[string]string{
		"(matches : Bool)":        keywordAsName,
		"«matches» = true ∨ flag": "unknown identifier '«matches»'",
	}))
	prompts := withFixRunner(t, func(string) map[string]string { return nil })
	src := strings.Replace(httprrCoreLean, "theorem body_eof_iff (n : Nat) : n + 0 = n := by\n  decide\n",
		"theorem uses_it (flag : String) : (matches = true ∨ flag = \"\") ∨ True := by\n  simp\n", 1)
	theory := "intro\n\n## FILE: /mnt/user-data/outputs/HttprrCore.lean\n" + src
	got, err := dev_proof_preflight(1, "gong-sisi2131/einsteinOS", "b", theory)
	if err == nil || !strings.Contains(err.Error(), "open_routes_to_create_iff") {
		t.Fatalf("the file is not blocked on its keyword: %v", err)
	}
	if strings.Contains(got, "«matches»") {
		t.Fatalf("an escape failing another declaration is in the theory:\n%s", got)
	}
	if len(*prompts) != 2 {
		t.Fatalf("the repair rounds are not spent as before: %d", len(*prompts))
	}
}
