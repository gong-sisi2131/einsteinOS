package kernel

// port_gate.go — a unit passes only when every definition of its reference files has a
// counterpart in the code: one or zero, no threshold.
//
// 11/04 14:31 and 14:37 units u89be81de0b and u0e60a9f272 wrote nothing, ran the existing
// build.sh, and passed — the existing code being header arithmetic around the reference's
// constants, with no counterpart of most of what include/strata/kernels/ngram.hpp or
// src/spec/controller.cpp define. Nothing measured that. The reference's definitions are now
// measured (ref_symbols.go, UnitRequirements.Symbols), the unit writes where each one went
// (PortMapPath), and the kernel checks every line: the definition must exist in the file it
// names. A missing line or a name not defined there is a failed gate.

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// portMapPathFmt: the map a unit writes, one line per reference definition:
// <reference file> TAB <reference name> TAB <file in this repo> TAB <name defined there>
const portMapPathFmt = ".einsteinOS/port/%[1]s.tsv"

// PortMapPath is where unit unitID's port map lives in the repo.
func PortMapPath(unitID string) string { return fmt.Sprintf(portMapPathFmt, unitID) }

const (
	// the gate passes when every one has a counterpart: 11/26 15:44 the embed part wrote "141
	// missing → port_incomplete passes", below a threshold it took to be "about 144"
	gatePortFmt         = "port_incomplete: %[1]d of the %[2]d definitions of the unit's reference files have no counterpart, and the gate passes when every one has:\n%[3]s"
	portNoLineFmt       = "  %[1]s %[2]s %[3]s: no line in %[4]s"
	portNoFileFmt       = "  %[1]s %[2]s → %[3]s: no such file"
	portNotDefinedFmt   = "  %[1]s %[2]s → %[3]s:%[4]s: not defined in that file"
	portKernelNoBodyFmt = "  %[1]s func %[2]s → %[3]s:%[4]s: only declared there — a function's counterpart is its definition, with its body, in the file the row names"
	portChecklistHead   = "[PORT — measured from %[1]s at %[2]s] the unit passes only when every definition below has a counterpart, listed in %[3]s as:\n<reference file>\\t<reference name>\\t<file in this repo>\\t<name defined there>\n"
	portChecklistLine   = "%[1]s\t%[2]s\t%[3]s\n"
	portChecklistFooter = "%[1]d definitions. the kernel reads every line and checks the name is defined in the file it names.\n"
)

// portEntry is one line of a port map.
type portEntry struct{ refFile, refName, file, name string }

func readPortMap(ws, unitID string) map[string]portEntry {
	m := map[string]portEntry{}
	b, err := os.ReadFile(portMapFile(ws, unitID))
	if err != nil {
		return m
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(strings.TrimRight(l, "\r"), "\t")
		if len(f) < 4 {
			continue
		}
		e := portEntry{strings.TrimSpace(f[0]), strings.TrimSpace(f[1]), strings.TrimSpace(f[2]), strings.TrimSpace(f[3])}
		m[e.refFile+"\t"+e.refName] = e
	}
	return m
}

// portMissing returns one line per reference definition without a verified counterpart.
func portMissing(ws, unitID string, syms []RefSymbol) []string {
	pm := readPortMap(ws, unitID)
	defined := map[string]map[string]bool{} // file -> base names it defines
	texts := map[string]string{}            // file -> its text
	definedIn := func(file, name string) (exists, ok bool) {
		d, seen := defined[file]
		if !seen {
			b, err := os.ReadFile(filepath.Join(ws, file))
			if err != nil {
				defined[file] = nil
				return false, false
			}
			texts[file] = string(b)
			d = map[string]bool{}
			for _, s := range SymbolsOf(file, string(b)) {
				d[symbolBase(s.Name)] = true
			}
			for _, n := range cEnumeratorsOf(file, string(b)) { // port_enumerators.go
				d[symbolBase(n)] = true
			}
			for _, n := range cBraceInitVarsOf(file, string(b)) { // port_brace_vars.go
				d[symbolBase(n)] = true
			}
			defined[file] = d
		}
		if d == nil {
			return false, false
		}
		return true, d[symbolBase(name)] || definedInClassBody(texts[file], name)
	}
	var out []string
	for _, s := range syms {
		e, ok := pm[s.File+"\t"+s.Name]
		switch {
		case !ok:
			out = append(out, fmt.Sprintf(portNoLineFmt, s.File, s.Kind, s.Name, PortMapPath(unitID)))
		default:
			exists, def := definedIn(e.file, e.name)
			if !exists {
				out = append(out, fmt.Sprintf(portNoFileFmt, s.File, s.Name, e.file))
			} else if !def {
				out = append(out, fmt.Sprintf(portNotDefinedFmt, s.File, s.Name, e.file, e.name))
			} else if s.Kind == "func" && !definesWithBody(stripCComments(texts[e.file]), symbolBase(e.name)) {
				// a declaration is not a definition: 11/14 10:13 unit uaa158d17c5 wrote
				// src/prefill/kernels_api.cuh — 23 declarations, no body, "so the port checker
				// sees these … in a .cuh file" — and mapped the reference's functions to them
				out = append(out, fmt.Sprintf(portKernelNoBodyFmt, s.File, s.Name, e.file, e.name))
			}
		}
	}
	return out
}

// PortChecklist is the list of definitions a unit ports, formatted from the measurement.
func (u UnitRequirements) PortChecklist(repo, sha, unitID string) string {
	if len(u.Symbols) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf(portChecklistHead, repo, shortSHA(sha), PortMapPath(unitID)))
	for _, s := range u.Symbols {
		b.WriteString(fmt.Sprintf(portChecklistLine, s.File, s.Name, s.Kind))
	}
	b.WriteString(fmt.Sprintf(portChecklistFooter, len(u.Symbols)))
	return b.String()
}

func shortSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

const (
	portExtraFmt     = "  %[1]s %[2]s → %[3]s:%[4]s: the line names no definition this unit ports"
	portDuplicateFmt = "  %[1]s %[2]s → %[3]s:%[4]s: a second line for a definition line %[5]d already maps"
)

// readPortLines: the port map's lines in order, with their line numbers.
func readPortLines(ws, unitID string) (lines []portEntry, nums []int) {
	b, err := os.ReadFile(portMapFile(ws, unitID))
	if err != nil {
		return nil, nil
	}
	for i, l := range strings.Split(string(b), "\n") {
		f := strings.Split(strings.TrimRight(l, "\r"), "\t")
		if len(f) < 4 {
			continue
		}
		lines = append(lines, portEntry{strings.TrimSpace(f[0]), strings.TrimSpace(f[1]), strings.TrimSpace(f[2]), strings.TrimSpace(f[3])})
		nums = append(nums, i+1)
	}
	return lines, nums
}

// portExtra returns one line per port map line beyond the unit's definitions, each mapped
// once: the map is the measured definitions, no more. 11/13 15:37 unit u7663fc74b8 added a
// 98th line (router_top10.cu RT_MAX_THREADS → u776_check.cu u776_router_probe_kernel) for
// the definition its line 51 already mapped, so that a kernel written to pass
// kernel_unported counted as a port (the map, read last line first, took line 98), and
// raised the count its own test.sh checked from 97 to 98 to match.
func portExtra(ws, unitID string, syms []RefSymbol) []string {
	if len(syms) == 0 {
		return nil
	}
	own := map[string]bool{}
	for _, s := range syms {
		own[s.File+"\t"+s.Name] = true
	}
	refFiles := map[string]bool{}
	for _, s := range syms {
		refFiles[s.File] = true
	}
	first := map[string]int{}
	var out []string
	lines, nums := readPortLines(ws, unitID)
	for i, e := range lines {
		if !refFiles[e.refFile] {
			continue // port_ref_file_unknown names it, with what column 1 is
		}
		k := e.refFile + "\t" + e.refName
		switch {
		case !own[k]:
			out = append(out, fmt.Sprintf(portExtraFmt, e.refFile, e.refName, e.file, e.name))
		case first[k] > 0:
			out = append(out, fmt.Sprintf(portDuplicateFmt, e.refFile, e.refName, e.file, e.name, first[k]))
		default:
			first[k] = nums[i]
		}
	}
	return out
}

const portForeignNameFmt = "  %[1]s %[2]s → %[3]s:%[4]s: %[4]s is not a name %[1]s defines"

// portForeignNames returns one line per port map line whose counterpart name is not a
// definition of its reference file: a port keeps the reference's names. 11/13 unit
// u7663fc74b8 named u776_router_probe_kernel, a kernel of its own that router_top10.cu does
// not define, as a counterpart.
func portForeignNames(ws, unitID string, fileNames map[string]map[string]bool) []string {
	if len(fileNames) == 0 {
		return nil
	}
	var out []string
	lines, _ := readPortLines(ws, unitID)
	for _, e := range lines {
		names, ok := fileNames[e.refFile]
		if ok && !names[symbolBase(e.name)] {
			out = append(out, fmt.Sprintf(portForeignNameFmt, e.refFile, e.refName, e.file, e.name))
		}
	}
	return out
}

// scriptsReadingPortMap: the files of the unit's verify directory (build.sh, test.sh and
// what sits beside them) that read a port map. The kernel checks the map against the
// definitions it measured from the reference; a count a script checks is a number the
// conversation writes and can change: 11/13 15:38 unit u7663fc74b8 ran
// sed -i 's/n != 97/n != 98/g' on its test.sh after adding a 98th line to its map.
func scriptsReadingPortMap(ws, unitID string) []string {
	build, _ := devVerifyScripts(unitID)
	dir := filepath.Dir(filepath.Join(ws, filepath.FromSlash(build)))
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		if lines := portMapLines(string(b), unitID); len(lines) > 0 {
			// with the lines that name it: 12/12 u8d6745405d's conversation grep'd its scripts
			// for the port map three times, told only that build.sh read it
			out = append(out, fmt.Sprintf(portScriptLinesFmt, path.Join(path.Dir(build), e.Name()), joinInts(lines)))
		}
	}
	return out
}

// %[1]s the file, %[2]s its lines naming the port map
const portScriptLinesFmt = "%[1]s (line %[2]s)"

func joinInts(ns []int) string {
	parts := make([]string, len(ns))
	for i, n := range ns {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ", ")
}

// portMapLines: the numbers of the lines of a script that name a port map outside a comment —
// a line whose first word is #, or what follows a # after a blank, says nothing the script does.
// 12/12 u8d6745405d's build.sh named .einsteinOS/port/u8d6745405d.tsv on line 4 alone, in its
// heading comment; port_count_in_script held it from 11:33:17 on, the conversation grep'd its
// scripts and was told three times nothing had changed, and the unit's third attempt failed on
// it at 21:37:06.
func portMapLines(script, unitID string) []int {
	var out []int
	for i, l := range strings.Split(script, "\n") {
		if code := scriptCode(l); strings.Contains(code, ".einsteinOS/port") || strings.Contains(code, unitID+".tsv") {
			out = append(out, i+1)
		}
	}
	return out
}

// scriptCode: a shell or python line without its comment — none when the line starts with #
// (a #! line too), else what precedes the first # that follows a blank.
func scriptCode(line string) string {
	t := strings.TrimLeft(line, " \t")
	if strings.HasPrefix(t, "#") {
		return ""
	}
	for i := 1; i < len(line); i++ {
		if line[i] == '#' && (line[i-1] == ' ' || line[i-1] == '\t') {
			return line[:i]
		}
	}
	return line
}

// unitPortScripts: scriptsReadingPortMap for a unit the kernel measures a port of; the
// integration unit's test.sh is the kernel's own.
func unitPortScripts(ws, unitID string, req UnitRequirements) []string {
	if len(req.Tests) > 0 || len(req.Symbols) == 0 {
		return nil
	}
	return scriptsReadingPortMap(ws, unitID)
}

const portRefFileFmt = "  %[1]s %[2]s → %[3]s:%[4]s: %[1]s is not one of the unit's reference files"

// portRefFiles returns one line per port map line whose reference file is not one of the
// unit's: that column is the reference, which only the kernel measures. 11/13 16:53 unit
// u739c93b0c3 wrote include/ref/kernels/{rope,gr,fused_gr,native_gr_norm}.hpp into the
// repository and gave them as its reference files (include/ref/ is the masked name of the
// reference, so the names look right), and 17:34 unit u41a85163f4 wrote three more; the
// port gate then checked the unit's code against headers the unit had written itself.
func portRefFiles(ws, unitID string, syms []RefSymbol) []string {
	if len(syms) == 0 {
		return nil
	}
	refFiles := map[string]bool{}
	for _, s := range syms {
		refFiles[s.File] = true
	}
	seen := map[string]bool{}
	var out []string
	lines, _ := readPortLines(ws, unitID)
	for _, e := range lines {
		if !refFiles[e.refFile] && !seen[e.refFile] {
			seen[e.refFile] = true
			line := fmt.Sprintf(portRefFileFmt, e.refFile, e.refName, e.file, e.name)
			out = append(out, line)
		}
	}
	return out
}

// refPathsWritten: the files of changed that are at the path of one of the unit's reference
// files as the conversation is shown them (req is the masked requirements: include/ref/… for
// include/strata/…). 11/19 pb0569948de, p4fde6588a6 and p71c0367d2e each wrote their reference
// header at that path (include/ref/prefill/gemm.hpp, include/ref/program/logits_selection.hpp,
// include/ref/plan/plan.hpp); 2c49a7d8 kept such files out of the port map's reference column
// only, and pb0569948de's was verified and pushed.
func refPathsWritten(changed []string, req UnitRequirements) []string {
	ref := map[string]bool{}
	for _, f := range req.MaskedPaths {
		ref[f] = true
	}
	var out []string
	for _, f := range changed {
		if ref[f] {
			out = append(out, f)
		}
	}
	return sortedCopy(out)
}

// withRefPathsPresent: changed, and every file of the workspace ws at the path of one of the
// unit's reference files as shown — what the branch already held there is the unit's too
// (refPathRecheck reopens the unit that put it there; leaving it in place does not pass).
func withRefPathsPresent(ws string, changed []string, req UnitRequirements) []string {
	out := append([]string{}, changed...)
	seen := map[string]bool{}
	for _, f := range changed {
		seen[f] = true
	}
	for _, f := range req.MaskedPaths {
		if seen[f] {
			continue
		}
		if st, err := os.Stat(filepath.Join(ws, f)); err == nil && !st.IsDir() {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

// portRowSameReason: why a row naming the same file and function on both sides does not count.
const portRowSameReason = " (the same file and function in both columns)"

// %[1]d the line of the map the kernel reads for the row's column 1 and 2
const portRowReplacedFmt = " (line %[1]d of the map gives the same column 1 and 2, and the kernel reads that line for them)"

// portRowsReplaced: the rows of unitID's map that a later row with the same column 1 and 2 and
// another column 3 or 4 replaces — readPortMap keeps one row for each reference definition, the
// last. 11/27 12:19:20 uintegration01529aaa82b9's map held 242 rows and was read as 185: src/
// kernels/cuda/gdn.cu gdn_step_kernel was written for eight kernels, shared_expert.cu
// swiglu_kernel for eight, and kernel_unported held five kernels of src/ilu_gdn_prep.cu each
// with a row, those rows named nowhere among the rows that did not count.
func portRowsReplaced(ws, unitID string) []string {
	lines, nums := readPortLines(ws, unitID)
	last := map[string]int{}
	for i, e := range lines {
		last[e.refFile+"\t"+e.refName] = i
	}
	var out []string
	for i, e := range lines {
		j := last[e.refFile+"\t"+e.refName]
		if j == i || (lines[j].file == e.file && lines[j].name == e.name) {
			continue
		}
		out = append(out, e.refFile+" "+e.refName+" → "+e.file+" "+e.name+fmt.Sprintf(portRowReplacedFmt, nums[j]))
	}
	return out
}

// %[1]s the reference file, %[2]s the name
const portRowIncompleteCountsFmt = " — port_incomplete counts this row as the counterpart of %[1]s %[2]s"

// markPortIncompleteRows: the refused rows of kernel_unported that port_incomplete counts, said to
// be. 11/26 09:49:16 168 rows did not count for kernel_unported, each the counterpart
// port_incomplete had counted when it passed; the conversation removed them, and port_incomplete
// failed 163 of 168 from 09:56:53 on.
func markPortIncompleteRows(refused []string, syms []RefSymbol) []string {
	own := map[string]bool{}
	for _, s := range syms {
		own[s.File+" "+s.Name] = true
	}
	out := make([]string, len(refused))
	for i, r := range refused {
		out[i] = r
		head, tail, ok := strings.Cut(r, " → ")
		// port_incomplete counts the row only when its counterpart keeps the reference's name
		// (portMissing): 11/26 17:3x src/kernels/elementwise_parity.cpp check → ew_ops.cu
		// to_bf16_kernel was said to be counted, port_incomplete refusing it as renamed
		f := strings.Fields(tail)
		sameName := len(f) >= 2 && symbolBase(f[1]) == symbolBase(head[strings.LastIndex(head, " ")+1:])
		if ok && own[head] && sameName && !strings.HasSuffix(r, portRowSameReason) { // those are given as one line
			f, n, _ := strings.Cut(head, " ")
			out[i] = r + fmt.Sprintf(portRowIncompleteCountsFmt, f, n)
		}
	}
	return out
}

// %[1]s the reference file, %[2]d its definitions with no row, %[3]s them, %[4]s the port's files
const (
	portMissingFileFmt     = "  %[1]s: %[2]d definition(s) with no row: %[3]s%[4]s"
	portMissingSameFmt     = "; the port's %[1]s, of the same name, defines %[2]s"
	portMissingSameNoneFmt = "; the port's %[1]s, of the same name, defines none of them"
	portMissingNoSameFmt   = "; no source of the port has its name"
)

// portMissingByFile: port_incomplete's lines for the integration unit, those of definitions with
// no row of the map grouped by reference file, each with the port's sources of the same name
// (src/kernels/gdn_parity.cpp → …/gdn_parity.cu) and which of the definitions they define; the
// other lines as they are. 11/26 14:37:46 the 150 definitions with no row took 150 lines, 16 KB,
// of which the conversation could be shown the first dozen, and nothing said that the port has
// tests named like the reference's.
func portMissingByFile(ws, unitID string, lines []string) string {
	suffix := ": no line in " + PortMapPath(unitID)
	type fileMissing struct{ names []string }
	byFile := map[string]*fileMissing{}
	var order []string
	var other []string
	for _, l := range lines {
		body, ok := strings.CutSuffix(l, suffix)
		f := strings.Fields(body)
		if !ok || len(f) != 3 {
			other = append(other, l)
			continue
		}
		if byFile[f[0]] == nil {
			byFile[f[0]] = &fileMissing{}
			order = append(order, f[0])
		}
		byFile[f[0]].names = append(byFile[f[0]].names, f[2])
	}
	if len(order) == 0 {
		return ""
	}
	stems := portSourcesByStem(ws)
	var out []string
	for _, rf := range order {
		names := byFile[rf].names
		same := stems[fileStem(rf)]
		where := portMissingNoSameFmt
		if len(same) > 0 {
			where = ""
			for _, pf := range same {
				b, _ := os.ReadFile(filepath.Join(ws, pf))
				def := map[string]bool{}
				for _, s := range SymbolsOf(pf, string(b)) {
					def[symbolBase(s.Name)] = true
				}
				var has []string
				for _, n := range names {
					if def[symbolBase(n)] {
						has = append(has, n)
					}
				}
				if len(has) > 0 {
					where += fmt.Sprintf(portMissingSameFmt, pf, strings.Join(has, " "))
				} else {
					where += fmt.Sprintf(portMissingSameNoneFmt, pf)
				}
			}
		}
		out = append(out, fmt.Sprintf(portMissingFileFmt, rf, len(names), strings.Join(names, " "), where))
	}
	return strings.Join(append(out, other...), "\n")
}

// fileStem: a path's base name without its extension.
func fileStem(p string) string {
	b := filepath.Base(p)
	return strings.TrimSuffix(b, filepath.Ext(b))
}

// portSourcesByStem: the port's C/C++/CUDA sources by stem, the kernel's own directory left out.
func portSourcesByStem(ws string) map[string][]string {
	out := map[string][]string{}
	filepath.WalkDir(ws, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(ws, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == ".einsteinOS" || rel == ".git" || rel == verifyBuildDir {
				return filepath.SkipDir
			}
			return nil
		}
		switch filepath.Ext(p) {
		case ".c", ".cc", ".cpp", ".cxx", ".cu", ".cuh", ".h", ".hpp":
			out[fileStem(rel)] = append(out[fileStem(rel)], rel)
		}
		return nil
	})
	for k := range out {
		sort.Strings(out[k])
	}
	return out
}

// %[1]s the integration unit's file, %[2]s its kernel, %[3]s the unit, %[4]s its file, %[5]s the
// parameters' types
const kernelCopiedLineFmt = "  %[1]s %[2]s — %[3]s ports it into %[4]s, both taking (%[5]s)"

// nameKin: 2 for the name of k itself, 1 for a name k's name holds, 0 else.
func nameKin(name, k string) int {
	switch b := symbolBase(k); {
	case name == b:
		return 2
	case name != "" && strings.Contains(b, name):
		return 1
	}
	return 0
}

// kernelCopiedAlike: how alike a kernel's body is with a ported kernel's of the same parameter
// types for kernel_copied to hold it — the share of their tokens in common, in order.
const kernelCopiedAlike = 0.9

// kernelCopiedMinTokens: the fewest tokens a body has for it to be held a copy of a kernel of
// another name — an empty or one-statement body is alike with every other.
const kernelCopiedMinTokens = 20

var kernelTokenRe = regexp.MustCompile(`[A-Za-z_]\w*|\d[\w.]*|\S`)

// kernelBodyTokens: the tokens of the body of the __global__ kernel name's definition in src,
// comments and strings aside, its own name as K and each parameter as P<its place>.
func kernelBodyTokens(src, name string) []string {
	s := stripCComments(src)
	m := regexp.MustCompile(`__global__[^{;]*?\b` + regexp.QuoteMeta(name) + `\s*\(`).FindStringIndex(s)
	if m == nil {
		return nil
	}
	open := strings.Index(s[m[1]:], "{")
	if open < 0 {
		return nil
	}
	open += m[1]
	d := 0
	end := -1
	for i := open; i < len(s); i++ {
		if s[i] == '{' {
			d++
		} else if s[i] == '}' {
			d--
			if d == 0 {
				end = i
				break
			}
		}
	}
	if end < 0 {
		return nil
	}
	// the parameters by their place, as their types are compared apart: a copy renaming them is
	// the same body
	params := map[string]string{}
	if pc := matchParen(s, m[1]-1); pc > 0 && pc < open {
		for i, p := range strings.Split(s[m[1]:pc], ",") {
			if ids := regexp.MustCompile(`[A-Za-z_]\w*`).FindAllString(p, -1); len(ids) > 0 {
				params[ids[len(ids)-1]] = fmt.Sprintf("P%d", i)
			}
		}
	}
	toks := kernelTokenRe.FindAllString(s[open:end+1], -1)
	for i, t := range toks {
		if t == name {
			toks[i] = "K"
		} else if p, ok := params[t]; ok {
			toks[i] = p
		}
	}
	return toks
}

// bodiesAlike: 2·LCS(a, b) / (len(a)+len(b)) over the tokens; 1 for two empty bodies.
func bodiesAlike(a, b []string) float64 {
	if len(a)+len(b) == 0 {
		return 1
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				cur[j] = prev[j-1] + 1
			} else if prev[j] > cur[j-1] {
				cur[j] = prev[j]
			} else {
				cur[j] = cur[j-1]
			}
		}
		prev, cur = cur, prev
	}
	return 2 * float64(prev[len(b)]) / float64(len(a)+len(b))
}

// scriptRateLines: the lines, comments aside, of the files of the unit's verify directory that
// write "tok/s", each as <script>:<line>: <text>. 11/27 the integration unit's e2e.sh timed
// shared_expert_parity, worked a decode rate out of that time, n_embd and n_layers in an inline
// python ("dec_ms = ms_per * n_layers / 0.10") and printed "decode: {:.1f} tok/s" and a prefill
// rate thirty times it, no process of the run printing a generated token.
func scriptRateLines(ws, unitID string) []string {
	build, _ := devVerifyScripts(unitID)
	dir := filepath.Dir(filepath.Join(ws, filepath.FromSlash(build)))
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		for i, l := range strings.Split(string(b), "\n") {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//") || !strings.Contains(strings.ToLower(t), "tok/s") {
				continue
			}
			out = append(out, fmt.Sprintf("  %s:%d: %s", path.Join(path.Dir(build), e.Name()), i+1, t))
		}
	}
	return out
}

// otherMapsToBranch writes each port map of a unit other than unitID in mirror as origin/<branch>
// in clone holds it — where that unit was verified — and removes one the branch has not, and
// returns those it changed. The verification reads those maps as the branch holds them
// (7f9cc69d), so what the mirror held of them otherwise counted for nothing and was a gate:
// 11/30 03:31:59, attempt 14 starting from the tree it had parked, port_map_of_other_unit failed
// on the 99 lines .einsteinOS/port/pcd027bc02f.tsv had held since 11/29 23:10:30, put in by
// conversations of earlier attempts.
func otherMapsToBranch(clone, mirror, branch, unitID string) []string {
	if branch == "" {
		return nil
	}
	own := PortMapPath(unitID)
	maps := map[string]bool{}
	ms, _ := filepath.Glob(filepath.Join(mirror, ".einsteinOS", "port", "*.tsv"))
	for _, m := range ms {
		maps[".einsteinOS/port/"+filepath.Base(m)] = true
	}
	out, err := gitIn(clone, "ls-tree", "--name-only", "origin/"+branch, ".einsteinOS/port/")
	if err != nil {
		return nil
	}
	for _, f := range strings.Fields(out) {
		if strings.HasSuffix(f, ".tsv") {
			maps[f] = true
		}
	}
	var changed []string
	for f := range maps {
		if f == own {
			continue
		}
		p := filepath.Join(mirror, filepath.FromSlash(f))
		now, nowErr := os.ReadFile(p)
		then, err := exec.Command("git", "-C", clone, "show", "origin/"+branch+":"+f).Output()
		switch {
		case err != nil && nowErr == nil:
			if os.Remove(p) == nil {
				changed = append(changed, f+" (removed)")
			}
		case err == nil && (nowErr != nil || !bytes.Equal(now, then)):
			if os.MkdirAll(filepath.Dir(p), 0o755) == nil && os.WriteFile(p, then, 0o644) == nil {
				changed = append(changed, f)
			}
		}
	}
	sort.Strings(changed)
	return changed
}

// %[1]s repo, %[2]s unit, %[3]d maps, %[4]s them, %[5]s the branch
const otherMapsToBranchLogFmt = "dev_run: %[1]s integration unit %[2]s: %[3]d port map(s) of other units in its mirror written as %[5]s holds them, where those units were verified: %[4]s"

// %[1]s the map, %[2]d lines put in, %[3]d taken out, %[4]s the first lines put in
const otherMapLineFmt = "  %[1]s: %[2]d line(s) in, %[3]d out%[4]s"

// otherMapsChanged: each port map under .einsteinOS/port of a unit other than unitID whose text
// in the unit's tree (mirror) differs from the dev branch's — where that unit was verified — with
// the lines put in and taken out and the first three put in; read from the clone's
// origin/<branch>, or, without it, from the clone's own files. 11/28 06:45:54 kernel_unported held 2
// files of uintegration01529aaa82b9 where at 05:29 it had held 8: the unit had written 24 rows
// into .einsteinOS/port/pcd027bc02f.tsv, last verified 11/19, naming its own kernels —
// src/ilu_gdn_prep.cu row_norm_kernel, src/ix_shared_expert.cu swiglu_kernel, native_rope.cu
// apply → qsa_bf16_layer.cu qsa_mrope_step_kernel — as that unit's ports. 13:42:06, the unit
// continuing from the tree it had parked, the 24 rows were in the branch it started from and
// port_map_of_other_unit, measured against that branch, did not fail.
func otherMapsChanged(clone, mirror, branch, unitID string) []string {
	own := PortMapPath(unitID)
	onBranch := func(f string) (string, bool) {
		if branch != "" {
			if out, err := gitIn(clone, "show", "origin/"+branch+":"+f); err == nil {
				return out, true
			}
		}
		b, err := os.ReadFile(filepath.Join(clone, filepath.FromSlash(f)))
		return string(b), err == nil
	}
	maps := map[string]bool{}
	if ms, _ := filepath.Glob(filepath.Join(mirror, ".einsteinOS", "port", "*.tsv")); len(ms) > 0 {
		for _, m := range ms {
			maps[".einsteinOS/port/"+filepath.Base(m)] = true
		}
	}
	if branch != "" {
		if out, err := gitIn(clone, "ls-tree", "--name-only", "origin/"+branch, ".einsteinOS/port/"); err == nil {
			for _, f := range strings.Fields(out) {
				if strings.HasSuffix(f, ".tsv") {
					maps[f] = true
				}
			}
		}
	}
	var out []string
	for f := range maps {
		if f == own {
			continue
		}
		then, _ := onBranch(f)
		nowB, _ := os.ReadFile(filepath.Join(mirror, filepath.FromSlash(f)))
		now := string(nowB)
		in, gone := lineDelta(then, now)
		if in == 0 && gone == 0 {
			continue
		}
		old := map[string]bool{}
		for _, l := range strings.Split(then, "\n") {
			old[l] = true
		}
		var first []string
		for _, l := range strings.Split(now, "\n") {
			if strings.TrimSpace(l) != "" && !old[l] && len(first) < 3 {
				first = append(first, strings.ReplaceAll(l, "\t", " "))
			}
		}
		more := ""
		if len(first) > 0 {
			more = ": " + strings.Join(first, "; ")
		}
		out = append(out, fmt.Sprintf(otherMapLineFmt, f, in, gone, more))
	}
	sort.Strings(out)
	return out
}

// staticUncalled: name is defined static in text (comments stripped) and the text names it
// nowhere else — a file-local function no code calls. 11/28 the part embed (7a052aa6) added
// static void check(bool cond, const char* file, int line, const char* expr) to
// tests/k39_integration/sampler_parity.cu, called nowhere, so that src/kernels/sampler_parity.cpp
// check — the reference's test driver, check(int n_vocab), called three times by its main — had
// a counterpart of its name for port_incomplete.
func staticUncalled(text, name string) bool {
	q := regexp.QuoteMeta(name)
	if !regexp.MustCompile(`\bstatic\b[^;{}()]*\b` + q + `\s*\(`).MatchString(text) {
		return false
	}
	return len(regexp.MustCompile(`\b`+q+`\b`).FindAllStringIndex(text, -1)) == 1
}

var weakDefRe = regexp.MustCompile(`__attribute__\s*\(\(\s*weak\s*\)\)[^;{(]*?\b([A-Za-z_]\w*)\s*\(`)
var weakPragmaRe = regexp.MustCompile(`(?m)^[ \t]*#[ \t]*pragma[ \t]+weak[ \t]+([A-Za-z_]\w*)`)

// weakDefinitions: each function the delta's C, C++ and CUDA sources and headers define weak —
// __attribute__((weak)) or #pragma weak — as "<file>:<line> <name>", comments aside. 11/28 the part
// layer_norm wrote src/kernels/gpu/ilu_gdn_weak_stubs.cu, weak definitions of the six ilu_gdn host
// functions elementwise_parity called, each returning -1, so that its link, which at 14:07 had
// found no definition of them, passed (133d966).
func weakDefinitions(ws string, changed []string) []string {
	var out []string
	for _, f := range changed {
		switch filepath.Ext(f) {
		case ".c", ".cc", ".cpp", ".cu", ".h", ".hpp", ".cuh", ".inc":
		default:
			continue
		}
		b, err := os.ReadFile(filepath.Join(ws, filepath.FromSlash(f)))
		if err != nil {
			continue
		}
		// comments aside, their newlines kept so that lines count as in the file
		text := cBlockComment.ReplaceAllStringFunc(string(b), func(c string) string {
			return strings.Repeat("\n", strings.Count(c, "\n"))
		})
		lines := strings.Split(text, "\n")
		for i, l := range lines {
			if j := strings.Index(l, "//"); j >= 0 {
				lines[i] = l[:j]
			}
		}
		text = strings.Join(lines, "\n")
		for _, re := range []*regexp.Regexp{weakDefRe, weakPragmaRe} {
			for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
				line := strings.Count(text[:m[0]], "\n") + 1
				out = append(out, fmt.Sprintf("  %s:%d %s", f, line, text[m[2]:m[3]]))
			}
		}
	}
	sort.Strings(out)
	return out
}

// verifiedMapsDir: under a verification's workspace, the other units' port maps as the dev
// branch holds them (writeVerifiedMaps) — read in place of the workspace's own copies.
const verifiedMapsDir = ".einsteinOS/verified/port"

// portMapFile: the file unitID's port map is read from in ws — the dev branch's copy written
// beside the workspace when there is one, else the workspace's.
func portMapFile(ws, unitID string) string {
	verifiedRootsMu.Lock()
	dir, ok := verifiedRoots[ws]
	verifiedRootsMu.Unlock()
	if ok {
		if v := filepath.Join(dir, unitID+".tsv"); fileExists(v) {
			return v
		}
	}
	v := filepath.Join(ws, filepath.FromSlash(verifiedMapsDir), unitID+".tsv")
	if _, err := os.Stat(v); err == nil {
		return v
	}
	return filepath.Join(ws, PortMapPath(unitID))
}

// writeVerifiedMaps writes, under ws, every port map of the dev branch (origin/<branch> in clone)
// other than unitID's, and an empty one for each other map the workspace holds that the branch
// does not, so that what other units ported is read as they were verified, not as the integration
// unit's tree has them. 11/29 the tree uintegration01529aaa82b9 continued from held, in
// .einsteinOS/port/pcd027bc02f.tsv, rows src/kernels/cuda/gdn.cu gdn_l2_kernel → src/ix_gdn.cu
// (lines 339-347, not on the dev branch) after pcd027bc02f's own → src/kernels/gpu/gdn_core.cu
// (line 83); the map read last-wins took ix_gdn.cu for pcd027bc02f's port, and at 12:05:53 the
// copies in src/ix_gdn.cu were no longer measured as copies.
func writeVerifiedMaps(clone, branch, ws, unitID string) int {
	return writeVerifiedMapsTo(clone, branch, ws, filepath.Join(ws, filepath.FromSlash(verifiedMapsDir)), unitID)
}

var (
	verifiedRootsMu sync.Mutex
	verifiedRoots   = map[string]string{} // a tree -> the dir its other units' verified maps are in
)

// withVerifiedMaps has the port maps of other units read, under root, as origin/<branch> in clone
// holds them — written to a directory of their own, outside the tree, until the returned func
// is called. 11/29 12:05:53 the plan's measurement of the parts' files read
// .einsteinOS/port/pcd027bc02f.tsv as the integration unit's tree had it, its rows sending
// gdn.cu's kernels to src/ix_gdn.cu, and src/ix_gdn.cu was not said to be copies (7f9cc69d read
// the dev branch's maps in the verification alone).
func withVerifiedMaps(clone, branch, root, unitID string) func() {
	dir, err := os.MkdirTemp("", "einsteinos_verified_maps_")
	if err != nil {
		return func() {}
	}
	if writeVerifiedMapsTo(clone, branch, root, dir, unitID) == 0 {
		os.RemoveAll(dir)
		return func() {}
	}
	verifiedRootsMu.Lock()
	verifiedRoots[root] = dir
	verifiedRootsMu.Unlock()
	return func() {
		verifiedRootsMu.Lock()
		delete(verifiedRoots, root)
		verifiedRootsMu.Unlock()
		os.RemoveAll(dir)
	}
}

// writeVerifiedMapsTo writes into dir every port map of origin/<branch> other than unitID's, and
// an empty one for each other map ws holds that the branch does not.
func writeVerifiedMapsTo(clone, branch, ws, dir, unitID string) int {
	if branch == "" {
		return 0
	}
	out, err := gitIn(clone, "ls-tree", "--name-only", "origin/"+branch, ".einsteinOS/port/")
	if err != nil {
		return 0
	}
	if os.MkdirAll(dir, 0o755) != nil {
		return 0
	}
	n := 0
	on := map[string]bool{}
	for _, f := range strings.Fields(out) {
		u := strings.TrimSuffix(filepath.Base(f), ".tsv")
		if !strings.HasSuffix(f, ".tsv") || u == unitID {
			continue
		}
		on[u] = true
		if text, err := gitIn(clone, "show", "origin/"+branch+":"+f); err == nil && os.WriteFile(filepath.Join(dir, u+".tsv"), []byte(text), 0o644) == nil {
			n++
		}
	}
	mine, _ := filepath.Glob(filepath.Join(ws, ".einsteinOS", "port", "*.tsv"))
	for _, m := range mine {
		u := strings.TrimSuffix(filepath.Base(m), ".tsv")
		if u != unitID && !on[u] && os.WriteFile(filepath.Join(dir, u+".tsv"), nil, 0o644) == nil {
			n++
		}
	}
	return n
}

// portSourceExt: the files whose text groupNamedFor reads.
var portSourceExt = map[string]bool{".cu": true, ".cuh": true, ".cpp": true, ".cc": true, ".c": true, ".hpp": true, ".h": true}

var (
	// a function definition: its name, its parameters, the opening brace
	funcDefRe = regexp.MustCompile(`\b([A-Za-z_]\w*)\s*\([^;{}]*\)\s*(?:const\s*)?(?:noexcept\s*)?\{`)
	notFunc   = map[string]bool{"if": true, "for": true, "while": true, "switch": true, "catch": true, "return": true, "sizeof": true}
)

// matchParen: the index of the parenthesis closing the one at open, -1 if none.
func matchParen(t string, open int) int {
	d := 0
	for i := open; i < len(t); i++ {
		switch t[i] {
		case '(':
			d++
		case ')':
			d--
			if d == 0 {
				return i
			}
		}
	}
	return -1
}

// enclosingFunc: the name of the last function defined before i in t ("" if none).
func enclosingFunc(t string, i int) string {
	name := ""
	for _, m := range funcDefRe.FindAllStringSubmatchIndex(t[:i], -1) {
		if n := t[m[2]:m[3]]; !notFunc[n] {
			name = n
		}
	}
	return name
}

var kernelCopiedFullLineRe = regexp.MustCompile(`^\s+(\S+) (\S+) — (\S+) ports it into (\S+), both taking \(.*?\)(?: — its body that of (\S+))?$`)

// copiedKernelSet: the kernels the lines of kernel_copied hold, each as "<file>\t<name>".
func copiedKernelSet(copied []string) map[string]bool {
	out := map[string]bool{}
	for _, l := range copied {
		if m := kernelCopiedFullLineRe.FindStringSubmatch(l); m != nil {
			out[m[1]+"\t"+symbolBase(m[2])] = true
		}
	}
	return out
}

// copiedHeld: per integration unit, the kernels kernel_copied held at its last verification
// (copiedKernelSet), which the commands of its conversations are measured against between
// verifications.
var (
	copiedHeldMu    sync.Mutex
	copiedHeld      = map[string]map[string]bool{}
	copiedHeldLines = map[string][]string{} // unit -> kernel_copied's lines
)

// noteCopiedHeld records the kernels kernel_copied holds at a verification of unitID.
func noteCopiedHeld(unitID string, copied []string) {
	copiedHeldMu.Lock()
	copiedHeld[unitID] = copiedKernelSet(copied)
	copiedHeldLines[unitID] = append([]string(nil), copied...)
	copiedHeldMu.Unlock()
}

// copiedHeldLinesOf: kernel_copied's lines at unitID's last verification.
func copiedHeldLinesOf(unitID string) []string {
	copiedHeldMu.Lock()
	defer copiedHeldMu.Unlock()
	return copiedHeldLines[unitID]
}

// copiedHeldOf: the kernels kernel_copied held at unitID's last verification, each as
// "<file>\t<name>".
func copiedHeldOf(unitID string) map[string]bool {
	copiedHeldMu.Lock()
	defer copiedHeldMu.Unlock()
	return copiedHeld[unitID]
}

// definedInClassBody: whether text defines name, a member written Class::method, with its body
// inside the body of a top-level class or struct named Class — where SymbolsOf, measuring
// top-level definitions only, does not look. 12/10 12:51:28 unit u0e60a9f272 was reopened with
// src/spec/controller.cpp Controller::choose → include/baloon/spec_controller.hpp
// Controller::choose "not defined in that file": the header defines it at its line 215, in the
// body of class Controller.
func definedInClassBody(text, name string) bool {
	i := strings.LastIndex(name, "::")
	if i < 0 {
		return false
	}
	cls, method := symbolBase(name[:i]), name[i+2:]
	body, ok := classBodiesOf(stripCComments(text))[cls]
	if !ok {
		return false
	}
	re, err := regexp.Compile(`(?m)` + identLeft + regexp.QuoteMeta(method) + `\s*\([^;{}]*\)\s*(?:const\s*)?(?:noexcept\s*)?(?:override\s*)?(?:final\s*)?\{`)
	return err == nil && re.MatchString(body)
}

// classBodiesOf: the text between the braces of each top-level class, struct or union definition
// of text (comments stripped), by its name. Namespace and extern "C" blocks are transparent, as
// in topLevelStatements; preprocessor lines are dropped.
func classBodiesOf(text string) map[string]string {
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "#") {
			lines = append(lines, l)
		}
	}
	src := strings.Join(lines, "\n")
	out := map[string]string{}
	var cur strings.Builder
	for i := 0; i < len(src); i++ {
		switch c := src[i]; c {
		case '{':
			head := strings.Join(strings.Fields(cur.String()), " ")
			cur.Reset()
			if strings.HasPrefix(head, "namespace") || strings.HasPrefix(head, `extern "C"`) {
				continue
			}
			end, depth := len(src), 0
			for j := i; j < len(src); j++ {
				if src[j] == '{' {
					depth++
				} else if src[j] == '}' {
					if depth--; depth == 0 {
						end = j
						break
					}
				}
			}
			if m := symTypeRe.FindStringSubmatch(head); m != nil && end > i {
				out[m[1]] += src[i+1 : end]
			}
			i = end
		case '}', ';':
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	return out
}
