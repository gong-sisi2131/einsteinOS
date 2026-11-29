package kernel

// eval_bench.go — what in a repository is benchmark code the kernel can run, measured from
// its text: a target its CMake build declares (add_test, or add_executable) whose name or
// sources say bench/perf/perplexity, or a script under a benchmark directory that can run on
// its own (a shebang, or Python with a __main__ block). A repository with none of these has
// numbers the kernel cannot reproduce, and is not taken for evaluation.

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// EvalBench is one runnable benchmark of a repository.
type EvalBench struct {
	File    string   // where it is declared (CMakeLists.txt, or the script itself)
	Kind    string   // cmake_test, cmake_target, script
	Name    string   // target / test / script name
	Command string   // for cmake_test: the COMMAND of its add_test
	Sources []string // for CMake targets: the files the repository builds it from
}

var (
	evalBenchNameRe = regexp.MustCompile(`(?i)bench|perf|perplexity`)
	evalBenchDirRe  = regexp.MustCompile(`(?i)(^|/)(bench\w*|benchmarks?|perf)/`)
	evalPyMainRe    = regexp.MustCompile(`(?m)^if\s+__name__\s*==\s*['"]__main__['"]`)
)

// evalBenchmarks measures the benchmarks of the repository at sha (bare: its git dir).
func evalBenchmarks(bare, sha string) ([]EvalBench, error) {
	ls, err := refGitFn(bare, "ls-tree", "-r", "--name-only", sha)
	if err != nil {
		return nil, err
	}
	tree := map[string]bool{}
	for _, f := range strings.Split(ls, "\n") {
		tree[strings.TrimSpace(f)] = true
	}
	var out []EvalBench
	for _, f := range strings.Split(ls, "\n") {
		f = strings.TrimSpace(f)
		switch {
		case path.Base(f) == "CMakeLists.txt":
			text, err := refGitFn(bare, "show", sha+":"+f)
			if err == nil {
				out = append(out, cmakeBenchmarks(f, expandCMakeForeach(text), tree)...)
			}
		case evalBenchDirRe.MatchString(f) && (strings.HasSuffix(f, ".sh") || strings.HasSuffix(f, ".py")):
			text, err := refGitFn(bare, "show", sha+":"+f)
			if err == nil && (strings.HasPrefix(text, "#!") || strings.HasSuffix(f, ".py") && evalPyMainRe.MatchString(text)) {
				out = append(out, EvalBench{File: f, Kind: "script", Name: path.Base(f)})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File+out[i].Name < out[j].File+out[j].Name })
	return out, nil
}

// cmakeBenchmarks: the add_test and add_executable entries of one CMakeLists.txt that are
// benchmarks by their target name or test command — not by where their sources sit — and
// whose sources are all in the tree. 11/08 Strata's CMakeLists declares 20 targets under
// bench/micro/ (19 of them parity checks) inside an if() on bench/micro existing, which the
// published source does not contain; matching on the source path counted all 20 as
// "benchmarks of the reference to run here".
func cmakeBenchmarks(file, text string, tree map[string]bool) []EvalBench {
	var out []EvalBench
	exeSrc := map[string][]string{}
	for _, m := range cmakeAddExeRe.FindAllStringSubmatch(text, -1) {
		exeSrc[m[1]] = cmakeSources(file, m[2])
	}
	built := func(exe string) bool {
		srcs, ok := exeSrc[exe]
		if !ok || len(srcs) == 0 {
			return false
		}
		for _, f := range srcs {
			if !tree[f] {
				return false
			}
		}
		return true
	}
	tested := map[string]bool{}
	for _, m := range cmakeAddTestRe.FindAllStringSubmatch(text, -1) {
		cmd := strings.Join(strings.Fields(m[2]), " ")
		f := strings.Fields(cmd)
		if len(f) == 0 || !built(path.Base(f[0])) {
			continue
		}
		if evalBenchNameRe.MatchString(m[1]) || evalBenchNameRe.MatchString(cmd) {
			out = append(out, EvalBench{File: file, Kind: "cmake_test", Name: m[1], Command: cmd, Sources: exeSrc[path.Base(f[0])]})
			tested[path.Base(f[0])] = true
		}
	}
	for exe, srcs := range exeSrc {
		if tested[exe] || !built(exe) || !evalBenchNameRe.MatchString(exe) {
			continue
		}
		out = append(out, EvalBench{File: file, Kind: "cmake_target", Name: exe, Sources: srcs})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// evalAcceptRepo: the clone check eval_discover applies — the repository's default branch
// holds at least one benchmark the kernel can run.
func evalAcceptRepo(repo string) (bool, string) {
	b, err := evalBenchmarks(evalBareDir(repo), "HEAD")
	if err != nil {
		return false, "its tree could not be read: " + err.Error()
	}
	if len(b) == 0 {
		return false, "no benchmark the kernel can run (no bench/perf/perplexity CMake target or test, no runnable script under a benchmark directory)"
	}
	var names []string
	for _, x := range b {
		names = append(names, x.Kind+":"+x.Name)
	}
	// what a searched repository adds to the evaluation is its published numbers compared with
	// the port's end-to-end rates (eval_compare.go): one that publishes none in the port's
	// unit adds nothing. 11/10 triton-lang/triton was taken for bench_dense_matmul.py and
	// three other scripts, and the planner found none of the numbers comparable.
	if n := evalCluesInUnit(evalClues(repo, evalBareDir(repo), "HEAD"), evalPortUnit); n == 0 {
		return false, fmt.Sprintf("%d runnable benchmark(s) (%s) but no published number in %s, the unit of the port's end-to-end run", len(b), shortList(names, 4), evalPortUnit)
	}
	return true, fmt.Sprintf("%d runnable benchmark(s): %s", len(b), shortList(names, 8))
}

// evalPortUnit: the unit the port's end-to-end run is measured in (e2eGate: prefill and decode).
const evalPortUnit = "tok/s"

// evalCluesInUnit: how many of clues are in unit.
func evalCluesInUnit(clues []EvalClue, unit string) int {
	n := 0
	for _, c := range clues {
		if c.Metric.Unit == unit {
			n++
		}
	}
	return n
}

// cmakeSources: the source files an add_executable lists, relative to the repository.
func cmakeSources(cmakeFile, list string) []string {
	var out []string
	for _, w := range strings.Fields(list) {
		if strings.Contains(w, "${") || strings.ToUpper(w) == w {
			continue
		}
		out = append(out, path.Clean(path.Join(path.Dir(cmakeFile), w)))
	}
	return out
}

// evalNoBenchReasonFmt: why a repository has no benchmark the kernel can run, measured from
// its tree: %[1]s the commit, %[2]d/%[3]s declared targets whose sources are not in the
// tree, %[4]d/%[5]s result files under its benchmark directories
const evalNoBenchReasonFmt = "no benchmark the repository ships at %[1]s can run here: %[2]d target(s) its CMakeLists declare whose sources are not in the tree (%[3]s); %[4]d result file(s) in its benchmark directories without code that produced them (%[5]s)"

// evalNoBenchReason says, from the repository's own tree at sha, why it has no benchmark to
// run: the targets its CMakeLists declare as benchmarks whose sources it does not ship, and
// the result files it publishes instead. 11/09 and 11/10 the reference's record said only
// "benches": null — Strata at 6801c77f and e5509707 declares its parity and timing programs
// under bench/micro/ (native_mmvq_multi with --bench among them),
// ships no bench/micro, and publishes bench/results/2026-09-24-final/matrix.md.
func evalNoBenchReason(bare, sha string) string {
	ls, err := refGitFn(bare, "ls-tree", "-r", "--name-only", sha)
	if err != nil {
		return err.Error()
	}
	tree := map[string]bool{}
	files := strings.Split(ls, "\n")
	for _, f := range files {
		tree[strings.TrimSpace(f)] = true
	}
	var absent, results []string
	for _, f := range files {
		f = strings.TrimSpace(f)
		switch {
		case path.Base(f) == "CMakeLists.txt":
			text, err := refGitFn(bare, "show", sha+":"+f)
			if err != nil {
				continue
			}
			for _, m := range cmakeAddExeRe.FindAllStringSubmatch(expandCMakeForeach(text), -1) {
				for _, src := range cmakeSources(f, m[2]) {
					if !tree[src] {
						absent = append(absent, m[1]+" ("+src+")")
						break
					}
				}
			}
		case evalBenchDirRe.MatchString(f) && (strings.HasSuffix(f, ".md") || strings.HasSuffix(f, ".json") || strings.HasSuffix(f, ".csv") || strings.HasSuffix(f, ".txt")):
			results = append(results, f)
		}
	}
	sort.Strings(absent)
	sort.Strings(results)
	return fmt.Sprintf(evalNoBenchReasonFmt, shortSHA(sha), len(absent), truncList(absent, 5), len(results), truncList(results, 5))
}

// truncList: the first n of xs, and how many more.
func truncList(xs []string, n int) string {
	if len(xs) <= n {
		return strings.Join(xs, ", ")
	}
	return strings.Join(xs[:n], ", ") + fmt.Sprintf(", … %d more", len(xs)-n)
}

// RateProgram: a program the reference's CMake builds whose sources print a rate in tok/s.
type RateProgram struct {
	Target  string   // its add_executable name
	File    string   // the source that prints it
	Lines   []int    // the lines of that source with a string literal holding tok/s
	Sources []string // the files the reference builds it from
}

// tokSLiteralRe: a string literal holding tok/s
var tokSLiteralRe = regexp.MustCompile(`"[^"\n]*tok/s[^"\n]*"`)

// refRatePrograms: the add_executable targets of the reference at sha that no registered test
// runs, whose sources are all in the tree and hold a string literal with tok/s (comments aside),
// each with that source and its lines. 11/28 12:57:44 the integration unit had "0 benchmark(s) of the reference to run here":
// src/program/generate.cpp prints its decode and prefill rates (… N tokens in T ms -> R tok/s,
// lines 2694 and 2697, which eval_metrics reads since 35680c2a), and its target is named for
// neither bench nor perf.
func refRatePrograms(bare, sha string) []RateProgram {
	ls, err := refGitFn(bare, "ls-tree", "-r", "--name-only", sha)
	if err != nil {
		return nil
	}
	tree := map[string]bool{}
	for _, f := range strings.Split(ls, "\n") {
		tree[strings.TrimSpace(f)] = true
	}
	var out []RateProgram
	seen := map[string]bool{}
	lists := map[string]string{}
	tested := map[string]bool{} // targets a registered test runs: tests, not programs
	for f := range tree {
		if path.Base(f) != "CMakeLists.txt" {
			continue
		}
		text, err := refGitFn(bare, "show", sha+":"+f)
		if err != nil {
			continue
		}
		lists[f] = expandCMakeForeach(text)
		for _, m := range cmakeAddTestRe.FindAllStringSubmatch(lists[f], -1) {
			if c := strings.Fields(m[2]); len(c) > 0 {
				tested[path.Base(c[0])] = true
			}
		}
	}
	for f, text := range lists {
		for _, m := range cmakeAddExeRe.FindAllStringSubmatch(text, -1) {
			if tested[m[1]] {
				continue
			}
			srcs := cmakeSources(f, m[2])
			all := len(srcs) > 0
			for _, s := range srcs {
				all = all && tree[s]
			}
			if !all || seen[m[1]] {
				continue
			}
			for _, s := range srcs {
				body, err := refGitFn(bare, "show", sha+":"+s)
				if err != nil {
					continue
				}
				var lines []int
				for i, l := range strings.Split(body, "\n") {
					if j := strings.Index(l, "//"); j >= 0 && !strings.Contains(l[:j], "\"") {
						l = l[:j]
					}
					if tokSLiteralRe.MatchString(l) {
						lines = append(lines, i+1)
					}
				}
				if len(lines) > 0 {
					seen[m[1]] = true
					out = append(out, RateProgram{Target: m[1], File: s, Lines: lines, Sources: srcs})
					break
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Target < out[j].Target })
	return out
}

// lineList: "2694, 2697" (at most eight).
func lineList(ls []int) string {
	var s []string
	for i, l := range ls {
		if i == 8 {
			s = append(s, fmt.Sprintf("+%d more", len(ls)-8))
			break
		}
		s = append(s, fmt.Sprint(l))
	}
	return strings.Join(s, ", ")
}

// ModelFile: a file the reference's C++ reads its model from, and the reference's Python tools
// that write it.
type ModelFile struct {
	Name    string
	Readers []string // C++ sources naming it
	Writers []string // Python tools naming it and opening a file to write
}

var (
	modelFileLitRe = regexp.MustCompile(`"([A-Za-z0-9_]+\.(?:txt|bin))\b`)
	pyOpenWriteRe  = regexp.MustCompile(`open\([^)]*["'][wa]b?["']`)
)

// refModelFiles: the .txt and .bin names string literals of the reference's C++ sources (src/,
// include/) begin with that a Python tool of it (tools/) names too and opens a file to write —
// where the reference's programs read their model from and what writes it. 11/29 the theory's
// weight_loader reads index.txt and streams the pack in 8 MiB chunks: src/core/weights.cpp names
// index.txt and experts.bin, tools/iq_pack.py and tools/mtp_rt.py write them, and the model on
// this machine is safetensors, neither the integration unit nor its planner told so.
func refModelFiles(bare, sha string) []ModelFile {
	ls, err := refGitFn(bare, "ls-tree", "-r", "--name-only", sha)
	if err != nil {
		return nil
	}
	readers := map[string]map[string]bool{}
	var pys []string
	for _, f := range strings.Split(ls, "\n") {
		f = strings.TrimSpace(f)
		switch {
		case (strings.HasPrefix(f, "src/") || strings.HasPrefix(f, "include/")) && evalCppExtRe.MatchString(f):
			text, err := refGitFn(bare, "show", sha+":"+f)
			if err != nil {
				continue
			}
			for _, l := range strings.Split(text, "\n") {
				if t := strings.TrimSpace(l); strings.HasPrefix(t, "//") || strings.HasPrefix(t, "*") {
					continue // a comment's name is read by nothing
				}
				for _, m := range modelFileLitRe.FindAllStringSubmatch(l, -1) {
					if readers[m[1]] == nil {
						readers[m[1]] = map[string]bool{}
					}
					readers[m[1]][f] = true
				}
			}
		case strings.HasPrefix(f, "tools/") && strings.HasSuffix(f, ".py"):
			pys = append(pys, f)
		}
	}
	writers := map[string]map[string]bool{}
	for _, f := range pys {
		text, err := refGitFn(bare, "show", sha+":"+f)
		if err != nil || !pyOpenWriteRe.MatchString(text) {
			continue
		}
		for name := range readers {
			if strings.Contains(text, "\""+name+"\"") || strings.Contains(text, "'"+name+"'") {
				if writers[name] == nil {
					writers[name] = map[string]bool{}
				}
				writers[name][f] = true
			}
		}
	}
	keys := func(m map[string]bool) []string {
		var out []string
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	var out []ModelFile
	for name, w := range writers {
		out = append(out, ModelFile{Name: name, Readers: keys(readers[name]), Writers: keys(w)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

var evalCppExtRe = regexp.MustCompile(`\.(cpp|cc|cu|hpp|h|cuh)$`)
