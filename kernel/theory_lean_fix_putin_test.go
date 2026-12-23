package kernel

import (
	"strings"
	"testing"
)

// 12/23 05:41 RtpsMessageTypesStandalone.lean as the theory held it: its match arms written
// without spaces, which lean-4.35.0 does not parse ("unexpected token '=>'").
const rtpsStandaloneLean = `inductive Kind | PAD | ACKNACK | HEARTBEAT | GAP | INFO_TS
deriving DecidableEq, Repr

def code : Kind → UInt8
|.PAD=>0x01|.ACKNACK=>0x06|.HEARTBEAT=>0x07|.GAP=>0x08|.INFO_TS=>0x09

def ofCode : UInt8 → Option Kind
|0x01=>some .PAD|0x06=>some .ACKNACK|0x07=>some .HEARTBEAT|0x08=>some .GAP|0x09=>some .INFO_TS|_=>none

theorem ofCode_code (k : Kind) : ofCode (code k) = some k := by
  cases k <;> rfl
`

// fc5d2897's answer: the same arms with spaces, the proof as it was
var rtpsStandaloneSpaced = strings.NewReplacer(
	"|.PAD=>0x01|.ACKNACK=>0x06|.HEARTBEAT=>0x07|.GAP=>0x08|.INFO_TS=>0x09",
	"  | .PAD => 0x01 | .ACKNACK => 0x06 | .HEARTBEAT => 0x07 | .GAP => 0x08 | .INFO_TS => 0x09",
	"|0x01=>some .PAD|0x06=>some .ACKNACK|0x07=>some .HEARTBEAT|0x08=>some .GAP|0x09=>some .INFO_TS|_=>none",
	"| 0x01 => some .PAD | 0x06 => some .ACKNACK | 0x07 => some .HEARTBEAT | 0x08 => some .GAP | 0x09 => some .INFO_TS | _ => none",
).Replace(rtpsStandaloneLean)

// A repair that only puts spaces between a line's tokens changes nothing Lean reads, and is taken.
func TestARepairThatOnlySpacesTheTokensIsTaken(t *testing.T) {
	if rtpsStandaloneSpaced == rtpsStandaloneLean {
		t.Fatal("the stand-in answer is the file")
	}
	if why := theoryFixOutside(rtpsStandaloneLean, rtpsStandaloneSpaced, []string{"ofCode_code"}); why != "" {
		t.Fatalf("the spaced arms are refused: %s", why)
	}
}

// Spaces that make two tokens of one, or one of two, are a change: "f x" is not "fx", and
// "x .f" is not "x.f".
func TestASpaceThatSplitsOrJoinsATokenIsAChange(t *testing.T) {
	was := "def g (x : Nat) : Nat := f x\n\ntheorem t : g 1 = 1 := by\n  rfl\n"
	for _, now := range []string{
		strings.Replace(was, "f x", "fx", 1),
		strings.Replace(was, "f x", "f.x", 1),
		strings.Replace(was, "(x : Nat)", "(x: Na t)", 1),
	} {
		if why := theoryFixOutside(was, now, []string{"t"}); !strings.Contains(why, "changed") {
			t.Errorf("%q taken for %q: %q", now, was, why)
		}
	}
	if why := theoryFixOutside(was, strings.Replace(was, "(x : Nat) : Nat", "( x:Nat ):Nat", 1), []string{"t"}); why != "" {
		t.Errorf("spaces beside the parentheses and colons are refused: %s", why)
	}
	if k1, k2 := leanLineKey("x .f"), leanLineKey("x.f"); k1 == k2 {
		t.Errorf("\"x .f\" and \"x.f\" read alike: %q", k1)
	}
}

// 12/23 05:14 CLIUtils.lean's statement names String.takeRight, which lean-4.35.0 does not have.
const cliUtilsLean = `/-!
# MODULE: cli_utils
-/
namespace CLIUtils

def resetCode : String := "\x1b[0m"

theorem reset_code : resetCode = "\x1b[0m" := rfl

theorem strip_correct_returns_base (p ext : String) (h : ext = p.takeRight ext.length) : True := by
  trivial

end CLIUtils
`

// ab96ab04's answer: a definition of the missing name put in before its first use, nothing else
const cliUtilsShim = `/-- Compatibility shim: Lean 4.35 renamed ` + "`String.takeRight`" + ` to ` + "`String.takeEnd`" + `; the
statement below is read with this one (the end of the string, its last n characters). -/
def String.takeRight (s : String) (n : Nat) : String :=
  String.mk (s.toList.drop (s.length - n))

`

// A repair that puts in a definition the statement needs, and leaves every line as it was, is
// taken; one that rewrites the statement is not (05:36 31913687).
func TestARepairThatPutsInAMissingDefinitionIsTaken(t *testing.T) {
	failing := TheoremNames(cliUtilsLean)
	shimmed := strings.Replace(cliUtilsLean, "namespace CLIUtils\n", cliUtilsShim+"namespace CLIUtils\n", 1)
	if why := theoryFixOutside(cliUtilsLean, shimmed, failing); why != "" {
		t.Fatalf("the definition put in before the namespace is refused: %s", why)
	}
	// put in between two theorems, inside the namespace, with a theorem of its own
	inside := strings.Replace(cliUtilsLean, "\ntheorem strip_correct",
		"\ndef String.takeRight (s : String) (n : Nat) : String := String.mk (s.toList.drop (s.length - n))\n\ntheorem takeRight_zero (s : String) : s.takeRight 0 = \"\" := by\n  simp [String.takeRight]\n\ntheorem strip_correct", 1)
	if why := theoryFixOutside(cliUtilsLean, inside, failing); why != "" {
		t.Fatalf("a definition and a theorem put in between the theorems are refused: %s", why)
	}
	rewritten := strings.Replace(cliUtilsLean, "(h : ext = p.takeRight ext.length)",
		"(h : ext.toList = p.toList.drop (p.length - ext.length))", 1)
	if why := theoryFixOutside(cliUtilsLean, rewritten, failing); !strings.Contains(why, "takeRight") || !strings.Contains(why, "changed") {
		t.Fatalf("the rewritten statement is taken, or not what is named: %q", why)
	}
	// a line of the file left out is a change, though everything else is there
	dropped := strings.Replace(cliUtilsLean, "def resetCode : String := \"\\x1b[0m\"\n", "", 1)
	if why := theoryFixOutside(cliUtilsLean, dropped, failing); !strings.Contains(why, "resetCode") {
		t.Fatalf("a definition left out is not what is named: %q", why)
	}
}

// What is put in may not change how the lines already there read, nor leave a proof open; a
// comment that names such a thing is only a comment.
func TestWhatIsPutInMayNotChangeHowTheFileReads(t *testing.T) {
	failing := TheoremNames(cliUtilsLean)
	for _, putIn := range []string{
		"axiom takeRight_spec : ∀ s : String, s.takeRight 0 = \"\"\n",
		"theorem cheat : False := by\n  sorry\n",
		"def String.takeRight (s : String) (n : Nat) : String := by admit\n",
		"notation:50 a \" = \" b => True\n",
		"instance : OfNat String 0 := ⟨\"\"⟩\n",
		"@[simp] instance foo : Inhabited String := ⟨\"\"⟩\n",
		"attribute [simp] String.length\n",
		"set_option maxHeartbeats 0\n",
		"open Classical\n",
		"end CLIUtils\nnamespace Other\n",
		"local macro \"trivial\" : tactic => `(tactic| sorry)\n",
		"@[implemented_by foo] def String.takeRight (s : String) (n : Nat) : String := s\n",
	} {
		now := strings.Replace(cliUtilsLean, "\ntheorem strip_correct", "\n"+putIn+"\ntheorem strip_correct", 1)
		if why := theoryFixOutside(cliUtilsLean, now, failing); !strings.Contains(why, "put in") {
			t.Errorf("%q put in is taken: %q", putIn, why)
		}
	}
	comment := "/- no axiom, no sorry here;\nend of the note -/\n-- open Classical is not needed\n"
	now := strings.Replace(cliUtilsLean, "namespace CLIUtils\n", comment+cliUtilsShim+"namespace CLIUtils\n", 1)
	if why := theoryFixOutside(cliUtilsLean, now, failing); why != "" {
		t.Errorf("a comment naming them is refused: %s", why)
	}
}
