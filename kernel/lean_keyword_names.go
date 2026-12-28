package kernel

import (
	"log"
	"regexp"
	"slices"
	"strings"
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

const (
	// leanKeywordRounds: how many times one file is escaped and checked again — Lean stops at the
	// first keyword in a declaration, so a second may be named only once the first is escaped
	leanKeywordRounds = 4
	// %[1]s repo, %[2]s the file, %[3]s the keywords, %[4]s what the check found
	leanKeywordTakenLogFmt = "dev_proof_preflight: %[1]s %[2]s: the kernel wrote %[3]s, keyword(s) Axle found where a name goes, as «name» — the same names to Lean; %[4]s"
	// %[1]s repo, %[2]s the file, %[3]s the keywords, %[4]s why
	leanKeywordNotTakenLogFmt = "dev_proof_preflight: %[1]s %[2]s: %[3]s written as «name» not taken: %[4]s"
)

// theoryLeanEscapeKeywords: each failing theory file whose Axle errors name a keyword where a
// name goes is written with that keyword escaped (leanEscapeKeyword) and checked again, before
// any repair round is spent on it — a repair may not change a statement, and the keyword in
// one is no proof's to fix: 12/25 02:13 and 02:53 neither repair of HttprrCore.lean wrote
// «matches», and commit 11 of gong-sisi2131/einsteinOS was blocked at 12/24 04:06, 05:28 and
// 12/25 02:54. The escaped text is the theory's when Axle answers on it, names none of the
// escaped keywords, and fails no declaration the file did not fail before. It gives the theory
// and the checks still failing.
func theoryLeanEscapeKeywords(repo, theory string, failed []theoryLeanCheck, tried map[string]bool) (string, []theoryLeanCheck) {
	secs := map[string]string{}
	for _, s := range theoryLeanSections(theory) {
		secs[s.path] = s.content
	}
	var out []theoryLeanCheck
	for _, c := range failed {
		was := secs[c.File]
		if was == "" || tried[c.SHA] || len(leanKeywordsAsNames(c.Errors)) == 0 {
			out = append(out, c)
			continue
		}
		tried[c.SHA] = true
		before := map[string]bool{}
		for _, n := range c.Failed {
			before[n] = true
		}
		now, chk := was, c
		var escaped []string
		for round := 0; round < leanKeywordRounds && !chk.OK; round++ {
			var fresh []string
			for _, k := range leanKeywordsAsNames(chk.Errors) {
				if !slices.Contains(escaped, k) {
					fresh = append(fresh, k)
				}
			}
			cand := now
			for _, k := range fresh {
				cand = leanEscapeKeyword(cand, k)
			}
			if len(fresh) == 0 || cand == now {
				break
			}
			names := append(append([]string{}, escaped...), fresh...)
			nc := checkTheoryLeanFile(c.File, cand)
			why := ""
			switch {
			case !nc.Usable:
				why = strings.Join(nc.Errors, "; ")
			case len(leanKeywordsAsNames(nc.Errors)) > 0 && slices.ContainsFunc(leanKeywordsAsNames(nc.Errors), func(k string) bool { return slices.Contains(names, k) }):
				why = "Axle still finds " + strings.Join(leanKeywordsAsNames(nc.Errors), ", ") + " where a name goes"
			default:
				for _, n := range nc.Failed {
					if !before[n] {
						why = "it fails " + n + ", which did not fail before"
						break
					}
				}
			}
			if why != "" {
				log.Printf(leanKeywordNotTakenLogFmt, repo, c.File, strings.Join(fresh, ", "), why)
				break
			}
			now, chk, escaped = cand, nc, names
		}
		if now == was {
			out = append(out, c)
			continue
		}
		if i := strings.LastIndex(theory, was); i >= 0 {
			theory = theory[:i] + now + theory[i+len(was):]
		}
		found := "it checks"
		if !chk.OK {
			found = "still failing: " + strings.Join(chk.Failed, ", ")
		}
		log.Printf(leanKeywordTakenLogFmt, repo, c.File, strings.Join(escaped, ", "), found)
		chk = theoryLeanRecordCheck(repo, now, chk)
		if !chk.OK {
			out = append(out, chk)
		}
	}
	return theory, out
}
