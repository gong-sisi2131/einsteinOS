package kernel

// ported_changed.go — a unit may change a file of the units before it; a definition another
// unit's port map ports there is that unit's, verified with the definition the branch holds.
//
// 11/26 the integration conversation rewrote rms_norm_weighted_kernel of src/kernels/gpu/ew_ops.cu,
// pcd027bc02f's port, to sum in double; from 20:42:55 to 00:17:44 eight verifications failed
// test.sh on bf16_gemv_parity, "FAIL: rms_norm_weighted (0 vs 2.47799772)", and nothing said that
// a definition another unit had ported differed from what that unit verified. What was said then
// of the kernels another unit ports is said of every definition one ports: a function of a C++
// file is as much another unit's verified work as a kernel of a .cu.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// %[1]d definitions, %[2]s them
const portedChangedFmt = "\n[DEFINITIONS OTHER UNITS PORTED THAT DIFFER FROM THE BRANCH THE UNIT STARTED FROM — measured from the mirror]\n%[1]d definition(s) another unit's port map writes are defined otherwise than on that branch: %[2]s\n"

// definitionText: the text of name's definition in src, from its name to the brace closing its
// body ("" when src defines no body of that name).
func definitionText(src, name string) string {
	re, err := regexp.Compile(`\b` + regexp.QuoteMeta(name) + `\s*\([^;{}]*\)\s*(?:const\s*)?(?:noexcept\s*)?(?:override\s*)?\{`)
	if err != nil {
		return ""
	}
	loc := re.FindStringIndex(src)
	if loc == nil {
		return ""
	}
	depth := 0
	for i := loc[1] - 1; i < len(src); i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return strings.TrimSpace(src[loc[0] : i+1])
			}
		}
	}
	return ""
}

// otherUnitsPorted: per file of ws, the definitions the port maps of the units other than unitID
// write there.
func otherUnitsPorted(ws, unitID string) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	maps, _ := filepath.Glob(filepath.Join(ws, ".einsteinOS", "port", "*.tsv"))
	for _, m := range maps {
		u := strings.TrimSuffix(filepath.Base(m), ".tsv")
		if u == unitID {
			continue
		}
		for _, e := range readPortMap(ws, u) {
			if e.file == "" || e.name == "" {
				continue
			}
			if out[e.file] == nil {
				out[e.file] = map[string]bool{}
			}
			out[e.file][symbolBase(e.name)] = true
		}
	}
	return out
}

// portedDefinitionsChanged: the definitions other units' maps port whose text in the mirror
// differs from the one on the branch the unit started from, as "<file> <name>"; branch reads the
// branch's file (ok false when the branch lacks it).
func portedDefinitionsChanged(mirror, unitID string, branch func(f string) ([]byte, bool)) []string {
	var out []string
	for f, names := range otherUnitsPorted(mirror, unitID) {
		was, ok := branch(f)
		if !ok {
			continue
		}
		now, err := os.ReadFile(filepath.Join(mirror, filepath.FromSlash(f)))
		if err != nil {
			continue
		}
		for n := range names {
			a := definitionText(string(was), n)
			if a != "" && a != definitionText(string(now), n) {
				out = append(out, f+" "+n)
			}
		}
	}
	sort.Strings(out)
	return out
}

// portedChangedText: what the report says of them ("" for none).
func portedChangedText(changed []string) string {
	if len(changed) == 0 {
		return ""
	}
	return fmt.Sprintf(portedChangedFmt, len(changed), strings.Join(changed, "; "))
}
