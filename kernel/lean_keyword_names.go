package kernel

import (
	"regexp"
	"unicode"
)

// leanKeywordAsNameRe: Axle's error where a keyword stands in a place only a name can. 12/25
// 02:13 and 02:53 HttprrCore.lean, "-:526:51-526:58: error: unexpected token 'matches'; expected
// '_' or identifier": its statement "theorem open_routes_to_create_iff (flag : String) (matches :
// Bool)" names a parameter matches, a keyword of lean-4.35.0.
var leanKeywordAsNameRe = regexp.MustCompile(`unexpected token '([^'\s]+)'; expected [^|\n]*\bidentifier\b`)

// leanKeywordsAsNames: the keywords Axle's errors name where a name goes, each once, in the
// order the errors name them — only those written as a name could be (a letter or _ first, then
// letters, digits, _, ' , ! or ?), since only those can be escaped into a name.
func leanKeywordsAsNames(errs []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, e := range errs {
		for _, m := range leanKeywordAsNameRe.FindAllStringSubmatch(e, -1) {
			if k := m[1]; !seen[k] && leanNameShaped(k) {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

// leanNameShaped: the word is written as a Lean name could be
func leanNameShaped(w string) bool {
	for i, r := range w {
		if i == 0 && !(unicode.IsLetter(r) || r == '_') {
			return false
		}
		if !leanNamePartRune(r) {
			return false
		}
	}
	return w != ""
}

// leanNamePartRune: a character of one part of a Lean name (the parts of a dotted name are
// apart at the dot)
func leanNamePartRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' || r == '\'' || r == '!' || r == '?'
}
