package kernel

import (
	"reflect"
	"testing"
)

// The keyword Axle names where a name goes is read from its errors. 12/25 02:13 HttprrCore.lean
// failed at "(matches : Bool)" with this error, and at line 600 with one it caused.
func TestTheKeywordAxleNamesWhereANameGoesIsRead(t *testing.T) {
	errs := []string{
		"-:526:51-526:58: error: unexpected token 'matches'; expected '_' or identifier",
		"-:600:4-600:31: error: Function expected at\n  handlerByPass",
		"-:3:20-3:22: error: unexpected token 'to'; expected identifier",
		"-:9:1-9:2: error: unexpected token 'matches'; expected '_' or identifier",
	}
	if got := leanKeywordsAsNames(errs); !reflect.DeepEqual(got, []string{"matches", "to"}) {
		t.Fatalf("got %v", got)
	}
	// 12/25 GenaiModel.lean: a token that is not where a name goes, and one no name can be
	other := []string{
		"-:102:99-104:3: error: unexpected token '/--'; expected 'lemma'",
		"-:7:1-7:2: error: unexpected token ':='; expected identifier",
	}
	if got := leanKeywordsAsNames(other); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

// A keyword standing as a name is written «keyword» wherever it stands as one, and nowhere else:
// not in a comment, a string, a character, a dotted name's field or a longer name.
func TestAKeywordStandingAsANameIsEscaped(t *testing.T) {
	was := "/-- `Open` calls `create` iff `Recording(file)` returns true; matches it -/\n" +
		"theorem open_routes_to_create_iff (flag : String) (matches : Bool) :\n" +
		"    route flag matches = (if matches then \"create matches\" else \"open\") := by\n" +
		"  -- matches decides\n" +
		"  cases matches <;> simp [route, x.matches, matches_count, «matches»] /- matches /- matches -/ -/\n" +
		"def c : Char := 'm'\n"
	want := "/-- `Open` calls `create` iff `Recording(file)` returns true; matches it -/\n" +
		"theorem open_routes_to_create_iff (flag : String) («matches» : Bool) :\n" +
		"    route flag «matches» = (if «matches» then \"create matches\" else \"open\") := by\n" +
		"  -- matches decides\n" +
		"  cases «matches» <;> simp [route, x.matches, matches_count, «matches»] /- matches /- matches -/ -/\n" +
		"def c : Char := 'm'\n"
	got := leanEscapeKeyword(was, "matches")
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if leanUnescapeIdents(got) != leanUnescapeIdents(was) {
		t.Fatal("the escaped text does not read as the same names")
	}
	// 12/21 AgentInvocationContext.lean: the constructor's parameter, and h' beside it
	if got := leanEscapeKeyword("  | transfer (to : String) (h' : to ≠ \"\")\n", "to"); got != "  | transfer («to» : String) (h' : «to» ≠ \"\")\n" {
		t.Fatalf("got %q", got)
	}
}
