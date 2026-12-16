package kernel

// ref_typedef_body.go — a C typedef written with its body defines the names after the body.
//
// 12/16 13:56-14:44 moonds' unit uf2f42f4db3 (Fast-DDS's commit 2, cd99adeb2963) had its theory
// module RtpsMessageStructures voted to include/eprosimartps/rtps_messages.h (11.00 of the top
// score), yet the kernel measured 0 definitions in that file: its four types are all written
// C's way — typedef struct Header_t{…}Header_t; typedef enum{…}SubmessageKind;
// typedef struct{…}SubmessageHeader_t; typedef struct{…}DataSubM_t; — and topLevelStatements
// gives each as two statements, "typedef struct [tag]" with the body (symTypeRe wants struct
// first, the typedef case wants no body) and then "DataSubM_t" alone (no "=", no "(", no const).
// The unit's reference files were CDRMessageCreator.h and .cpp, 14 definitions. The review read
// the theory and failed the unit for R10, DataSubM_t, not ported ("port TSV omits
// rtps_messages.h so gates did not catch it"); the conversation then listed rtps_messages.h in
// its port map and wrote check_port.sh to count it itself, and the gate sent it back six times
// for port_ref_file_unknown ("not one of the unit's reference files") and
// port_count_in_script. The review and the gate could not both be satisfied.
//
// The names a typedef with a body defines are its declarators, read from the statement that
// follows the body: each comma-separated name, without "*" or "&" or an array's bound, and
// without __attribute__((…)). A declarator of a function pointer ("(*fn)(int)") is not a type
// written here. The struct's tag is not one of them: "typedef struct _X {…} X;" defines X for
// the code that uses it.

import (
	"regexp"
	"strings"
)

var (
	typedefBodyHeadRe = regexp.MustCompile(`^typedef\s+(?:struct|union|enum(?:\s+class|\s+struct)?)\b`)
	cAttributeRe      = regexp.MustCompile(`__attribute__\s*\(\(.*?\)\)|\b__declspec\s*\([^)]*\)`)
	typedefNameRe     = regexp.MustCompile(`^([A-Za-z_]\w*)\s*(?:\[[^\]]*\])?$`)
)

// typedefWithBody: a statement opening the body of a typedef of a struct, union or enum.
func typedefWithBody(st cStatement) bool {
	return st.body && typedefBodyHeadRe.MatchString(st.head)
}

// typedefBodyNames: the type names the declarator statement after a typedef's body defines.
func typedefBodyNames(declarators string) []string {
	var out []string
	for _, d := range strings.Split(cAttributeRe.ReplaceAllString(declarators, " "), ",") {
		d = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(d), "*& \t"))
		if m := typedefNameRe.FindStringSubmatch(d); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}
