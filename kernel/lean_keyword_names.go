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

// leanEscapeKeyword: the text with every word kw that stands alone as a name written «kw» — Lean
// reads «kw» as the name kw (leanUnescapeIdents), so no declaration changes. A word in a comment
// ("--", "/- … -/" nested), a string or a character literal, one already between « and », and
// one after a dot (a field of a dotted name) is left as it is.
func leanEscapeKeyword(text, kw string) string {
	rs := []rune(text)
	var b []rune
	depth := 0 // block comments
	for i := 0; i < len(rs); {
		r := rs[i]
		next := func(k int) rune {
			if i+k < len(rs) {
				return rs[i+k]
			}
			return 0
		}
		switch {
		case depth > 0 && r == '-' && next(1) == '/':
			depth--
			b = append(b, rs[i:i+2]...)
			i += 2
		case r == '/' && next(1) == '-':
			depth++
			b = append(b, rs[i:i+2]...)
			i += 2
		case depth > 0:
			b = append(b, r)
			i++
		case r == '-' && next(1) == '-':
			j := i
			for j < len(rs) && rs[j] != '\n' {
				j++
			}
			b = append(b, rs[i:j]...)
			i = j
		case r == '"':
			j := i + 1
			for j < len(rs) && rs[j] != '"' {
				if rs[j] == '\\' {
					j++
				}
				j++
			}
			j = min(j+1, len(rs))
			b = append(b, rs[i:j]...)
			i = j
		case r == '«':
			j := i + 1
			for j < len(rs) && rs[j] != '»' && rs[j] != '\n' {
				j++
			}
			j = min(j+1, len(rs))
			b = append(b, rs[i:j]...)
			i = j
		case r == '\'' && (i == 0 || !leanNamePartRune(rs[i-1])) && leanCharLiteralEnd(rs, i) > 0:
			j := leanCharLiteralEnd(rs, i)
			b = append(b, rs[i:j]...)
			i = j
		case leanNamePartRune(r) && (i == 0 || !leanNamePartRune(rs[i-1])):
			j := i
			for j < len(rs) && leanNamePartRune(rs[j]) {
				j++
			}
			w := string(rs[i:j])
			if w == kw && (i == 0 || rs[i-1] != '.') {
				b = append(b, []rune("«"+w+"»")...)
			} else {
				b = append(b, rs[i:j]...)
			}
			i = j
		default:
			b = append(b, r)
			i++
		}
	}
	return string(b)
}

// leanCharLiteralEnd: where the character literal starting at i ends ('a', '\n', '\x41'), or 0
// when the ' does not start one
func leanCharLiteralEnd(rs []rune, i int) int {
	j := i + 1
	if j < len(rs) && rs[j] == '\\' {
		j++
		for j < len(rs) && j < i+8 && rs[j] != '\'' && rs[j] != '\n' {
			j++
		}
	} else {
		j++
	}
	if j < len(rs) && rs[j] == '\'' && j > i+1 {
		return j + 1
	}
	return 0
}
