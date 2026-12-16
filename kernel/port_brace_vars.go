package kernel

// port_brace_vars.go — a variable defined with a brace initializer is a definition on the dev
// side.
//
// 12/16 07:10-08:28 moonds' unit u05cb99e983 (einsteinOS commit 3), told by its review that
// StreamingMode held a non-owning string_view, made it own a std::string — which cannot be
// constexpr in C++17 — and wrote the three constants as C++17 inline variables:
//
//	inline const StreamingMode StreamingModeNone{"none"};
//
// compile and smoke passed, and the port gate failed all three, "not defined in that file":
// topLevelStatements ends that statement's head at its "{", as it does a function's, and
// symbolsOfText finds in "inline const StreamingMode StreamingModeNone" neither the "=" of an
// initializer nor the "(" of a function, nor the "{" symConstRe looks for after the name. The
// same constant written "= StreamingMode(\"none\")" passes; written as list-initialization
// (C++11) it never could. As port_enumerators.go (4bea0115) for enumerators, the dev side's
// definitions now hold such variables; what a reference must have ported is measured as
// before.

import (
	"path/filepath"
	"regexp"
	"strings"
)

// braceVarHeadRe: the head of "<type …> name{…}" — a type (one or more words, ::, <…>, *, &)
// before one identifier that ends the head
var braceVarHeadRe = regexp.MustCompile(`^[A-Za-z_][\w:<>,*&\s]*[\w>*&]\s+[*&]*\s*([A-Za-z_]\w*)\s*(?:\[[^\]]*\])?$`)

// braceVarNotHeads: heads that end in "{" and are not a variable
var braceVarNotHeads = map[string]bool{"namespace": true, "extern": true, "struct": true, "class": true,
	"union": true, "enum": true, "typedef": true, "using": true, "template": true, "else": true, "do": true, "try": true}

// cBraceInitVarsOf: the variables a C or C++ file defines at top level (namespaces see
// through) with a brace initializer, "T name{…};".
func cBraceInitVarsOf(file, text string) []string {
	if !cEnumFileExts[strings.ToLower(filepath.Ext(file))] {
		return nil
	}
	var out []string
	for _, st := range topLevelStatements(dialectQualifierRe.ReplaceAllString(stripCComments(text), " ")) {
		h := strings.TrimSpace(st.head)
		if !st.body || h == "" || strings.ContainsAny(h, "(=") || symTypeRe.MatchString(h) {
			continue
		}
		if first := strings.Fields(h)[0]; braceVarNotHeads[first] {
			continue
		}
		if m := braceVarHeadRe.FindStringSubmatch(h); m != nil && !symKeywords[m[1]] {
			out = append(out, m[1])
		}
	}
	return out
}
