package kernel

// port_enumerators.go — an enumerator is a definition on the dev side.
//
// 12/15 moonds' unit u8109caaa85 ported einsteinOS's StreamingModeNone, StreamingModeSSE and
// StreamingModeBidi (a Go const group) to a C++ enum: compile and smoke passed, and the port gate
// failed them, "not defined in that file", for SymbolsOf records an enum's type and none of its
// enumerators — a Go const group's natural C++ counterpart could never pass. The dev side's
// definitions now hold a file's enumerators, "Enum::Name" (matched as Name, as every qualified
// name is). What a reference must have ported is measured as before: Fast-DDS's thousands of
// enumerators are not rows a unit has to write.

import (
	"path/filepath"
	"regexp"
	"strings"
)

var (
	cEnumHeadRe   = regexp.MustCompile(`^(?:typedef\s+)?enum(?:\s+class|\s+struct)?(?:\s+\[\[[^\]]*\]\])?\s*([A-Za-z_]\w*)?`)
	enumeratorRe  = regexp.MustCompile(`^\s*([A-Za-z_]\w*)`)
	cEnumFileExts = map[string]bool{".h": true, ".hh": true, ".hpp": true, ".hxx": true, ".c": true, ".cc": true, ".cpp": true, ".cxx": true, ".cu": true, ".cuh": true}
)

// cEnumeratorsOf: the enumerators of the top-level enums (namespaces see through) a C or C++
// file defines, each "Enum::Name" ("Name" for an enum without a name).
func cEnumeratorsOf(file, text string) []string {
	if !cEnumFileExts[strings.ToLower(filepath.Ext(file))] {
		return nil
	}
	var out []string
	for _, st := range topLevelStatements(dialectQualifierRe.ReplaceAllString(stripCComments(text), " ")) {
		m := cEnumHeadRe.FindStringSubmatch(st.head)
		if !st.body || m == nil {
			continue
		}
		depth, start := 0, 0
		items := []string{}
		for i, c := range st.inner + "," {
			switch c {
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				depth--
			case ',':
				if depth == 0 {
					items = append(items, st.inner[start:min(i, len(st.inner))])
					start = i + 1
				}
			}
		}
		for _, it := range items {
			if e := enumeratorRe.FindStringSubmatch(it); e != nil {
				if m[1] != "" {
					out = append(out, m[1]+"::"+e[1])
				} else {
					out = append(out, e[1])
				}
			}
		}
	}
	return out
}
