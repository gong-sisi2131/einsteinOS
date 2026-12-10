package kernel

// integration.go — a reference commit is done when the reference's own tests pass on the
// real machine against the ported code, not when its units do.
//
// 11/04 the dev branch had no program outside its tests and nothing ever ran the reference's
// checks; every unit had passed. The reference says what "works" means: the tests it passes.
// The kernel measures them — built by the reference's own recipe and run on this machine
// (ref_tests.go) — and the last unit of every commit is the integration unit: the
// conversation writes the build (.einsteinOS/verify/<id>/build.sh, into build/), and test.sh
// is written BY THE KERNEL from the measured list — every test the reference passed here,
// by its name, must pass. One or zero.

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// RefTest is one test the reference registers.
type RefTest struct {
	Name, Command string
	// Sources: the files the reference builds the test's executable from (its
	// add_executable), repo-relative — what the integration unit has to port, so a test
	// of the same name is the reference's test and not a wrapper around other checks
	Sources []string
}

var (
	cmakeAddExeRe        = regexp.MustCompile(`(?s)add_executable\s*\(\s*([A-Za-z_][\w.+-]*)\s+([^)]*)\)`)
	cmakeAddTestRe       = regexp.MustCompile(`(?s)add_test\s*\(\s*NAME\s+(\S+)\s+COMMAND\s+([^)]*)\)`)
	cmakeForeachRe       = regexp.MustCompile(`(?s)foreach\s*\(\s*(\w+)\s+IN\s+ITEMS\s+([^)]*)\)((?:[^f]|f(?:[^o]|o(?:[^r]|r(?:[^e]|e(?:[^a]|a(?:[^c]|c[^h]))))))*?)endforeach\s*\(\s*\)`)
	cmakeRegistersTestRe = regexp.MustCompile(`(?m)^\s*(add_test|gtest_discover_tests|gtest_add_tests|catch_discover_tests|doctest_discover_tests)\s*\(`)
	integrationIDFm      = "uintegration%[1]s"
	// %[1]s why the reference's own run failed it
	integrationFailsHereFm = "the reference itself fails it on this machine, run alone too (%[1]s)"
	integrationSkippedFm   = "the reference skips it itself"
)

// IntegrationUnitID is the id of a reference commit's integration unit.
func IntegrationUnitID(sha string) string { return fmt.Sprintf(integrationIDFm, shortSHA(sha)) }

// expandCMakeForeach expands `foreach(v IN ITEMS a b) … endforeach()` blocks, innermost
// first, substituting ${v}.
func expandCMakeForeach(s string) string {
	for i := 0; i < 20; i++ {
		n := cmakeForeachRe.ReplaceAllStringFunc(s, func(blk string) string {
			m := cmakeForeachRe.FindStringSubmatch(blk)
			var out strings.Builder
			for _, item := range strings.Fields(m[2]) {
				out.WriteString(strings.ReplaceAll(m[3], "${"+m[1]+"}", item))
			}
			return out.String()
		})
		if n == s {
			return s
		}
		s = n
	}
	return s
}

// refIntegrationTests: the tests required of the port — those the reference passed here
// (ref_tests.go), each with the files its executable is built from — and, with why, those
// it did not.
func refIntegrationTests(repo, sha string) (tests []RefTest, excluded map[string]string) {
	s := refTestsOf(repo, sha)
	excluded = map[string]string{}
	for n, why := range s.Failed {
		excluded[n] = fmt.Sprintf(integrationFailsHereFm, why)
	}
	for _, n := range s.Skipped {
		excluded[n] = integrationSkippedFm
	}
	exe := refExecutableSources(repo, sha)
	for _, n := range s.Passed {
		t := RefTest{Name: n}
		// a test is named after the executable that registers it (ctest: the executable's
		// name, or it and the case's, "BlackboxTests_DDS_PIM.Discovery.…")
		if first, _, _ := strings.Cut(n, "."); exe[first] != nil {
			t.Command, t.Sources = first, exe[first]
		}
		tests = append(tests, t)
	}
	return tests, excluded
}

// refHasTests: the reference registers tests in its build at all — what makes a commit's
// last unit its integration unit, before they are measured (which builds the reference).
func refHasTests(repo, sha string) bool {
	bare := refBareDir(repo)
	ls, err := refGitFn(bare, "ls-tree", "-r", "--name-only", sha)
	if err != nil {
		return false
	}
	for _, f := range strings.Split(ls, "\n") {
		if f = strings.TrimSpace(f); strings.HasSuffix(f, "_test.go") {
			return true // go test registers it by its file (ref_recipe_go.go)
		}
		if path.Base(f) != "CMakeLists.txt" {
			continue
		}
		if text, err := refGitFn(bare, "show", sha+":"+f); err == nil && cmakeRegistersTestRe.MatchString(text) {
			return true
		}
	}
	return false
}

// refExecutableSources: every executable the reference's CMakeLists add, and the files of
// its tree they list.
func refExecutableSources(repo, sha string) map[string][]string {
	bare := refBareDir(repo)
	out := map[string][]string{}
	ls, err := refGitFn(bare, "ls-tree", "-r", "--name-only", sha)
	if err != nil {
		return out
	}
	tree := map[string]bool{}
	for _, f := range strings.Split(ls, "\n") {
		tree[strings.TrimSpace(f)] = true
	}
	for f := range tree {
		if path.Base(f) != "CMakeLists.txt" {
			continue
		}
		text, err := refGitFn(bare, "show", sha+":"+f)
		if err != nil {
			continue
		}
		dir := path.Dir(f)
		for _, m := range cmakeAddExeRe.FindAllStringSubmatch(expandCMakeForeach(text), -1) {
			for _, w := range strings.Fields(m[2]) {
				if p := path.Clean(path.Join(dir, w)); tree[p] {
					out[m[1]] = append(out[m[1]], p)
				}
			}
		}
	}
	return out
}

var (
	cmakeCondRe     = regexp.MustCompile(`(?mi)^[ \t]*(if|elseif|else|endif)[ \t]*\(([^)]*)\)`)
	cmakeExtPathRe  = regexp.MustCompile(`(?i)set\s*\(\s*(\w+)\s+""\s+CACHE\s+(PATH|FILEPATH|STRING)`)
	cmakeExistsRe   = regexp.MustCompile(`EXISTS\s+"?\$\{CMAKE_CURRENT_SOURCE_DIR\}/([^\s")]+)"?`)
	cmakeIdentRe    = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
	cmakeNeedPathFm = "registered only when %[1]s (a path the build is given, empty by default) is set"
	cmakeNeedFileFm = "registered only when %[1]s exists, and the reference does not contain it"
)

// cmakeExcluded returns, for an offset in text, why a statement there is not part of the
// reference's own build ("" when it is): it sits in an if() branch that needs an external
// path (a CACHE PATH/STRING variable empty by default) or a file the reference does not
// contain. Every other condition (options) is taken as on — the port builds everything the
// reference can build.
func cmakeExcluded(text string, inTree func(rel string) bool) func(off int) string {
	ext := map[string]bool{}
	for _, m := range cmakeExtPathRe.FindAllStringSubmatch(text, -1) {
		ext[m[1]] = true
	}
	why := func(cond string) string {
		if m := cmakeExistsRe.FindStringSubmatch(cond); m != nil && !inTree(m[1]) && !strings.Contains(cond, "NOT") {
			return fmt.Sprintf(cmakeNeedFileFm, m[1])
		}
		for _, id := range cmakeIdentRe.FindAllString(cond, -1) {
			if ext[id] && !strings.Contains(cond, "NOT "+id) {
				return fmt.Sprintf(cmakeNeedPathFm, id)
			}
		}
		return ""
	}
	type frame struct{ excl, ownExcl string }
	type mark struct {
		off   int
		stack []frame
	}
	var marks []mark
	var stack []frame
	for _, m := range cmakeCondRe.FindAllStringSubmatchIndex(text, -1) {
		kw, cond := strings.ToLower(text[m[2]:m[3]]), text[m[4]:m[5]]
		switch kw {
		case "if":
			stack = append(stack, frame{ownExcl: why(cond)})
		case "elseif":
			if len(stack) > 0 {
				stack[len(stack)-1].ownExcl = why(cond)
			}
		case "else":
			if len(stack) > 0 {
				top := &stack[len(stack)-1]
				if top.ownExcl != "" {
					top.ownExcl = "" // the branch taken when the external input is absent
				} else {
					top.ownExcl = "the else-branch of a condition the port builds as on"
				}
			}
		case "endif":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
		marks = append(marks, mark{m[1], append([]frame(nil), stack...)})
	}
	return func(off int) string {
		var st []frame
		for _, mk := range marks {
			if mk.off > off {
				break
			}
			st = mk.stack
		}
		for _, f := range st {
			if f.ownExcl != "" {
				return f.ownExcl
			}
		}
		return ""
	}
}

const (
	// %[1]s repo, %[2]s commit, %[3]d tests
	integrationScriptHead = "#!/bin/bash\n# written by the kernel from the tests the reference passed here (%[1]s at %[2]s, %[3]d); not editable\nB=\"${EINSTEINOS_BUILD_DIR:-$PWD/build}\"\nfail=0\n"
	// %[1]s a regexp naming a chunk of the tests, %[2]d how many it names
	integrationScriptChunk     = "n=$(ctest --test-dir \"$B\" -N -R '%[1]s' | sed -n 's/^Total Tests: //p')\n[ \"$n\" = %[2]d ] || { echo \"MISSING: $((%[2]d - ${n:-0})) of these %[2]d tests are not registered by the build: %[1]s\"; fail=1; }\nctest --test-dir \"$B\" -R '%[1]s' --output-on-failure || fail=1\n"
	integrationScriptTail      = "exit $fail\n"
	integrationScriptChunkSize = 200
	// %[1]s repo, %[2]s commit, %[3]s the recipe's files, %[4]s build.sh, %[5]s test.sh, %[6]d required, %[7]d not required
	integrationListHead = "[INTEGRATION — measured from %[1]s at %[2]s, built by its own recipe (%[3]s) and run on this machine] this unit is done when the port passes every test the reference passed here.\nwrite %[4]s: it builds the whole project into build/ and registers its tests as the reference does, by the same names. %[5]s is written by the kernel and runs them from build/: %[6]d test(s) required; %[7]d the reference did not pass here, not required.\n"
	integrationListLine = "  %[1]s\n"
	// %[1]d shown, %[2]d all
	integrationListMore  = "  … %[1]d of %[2]d shown; test.sh names them all\n"
	integrationListShown = 60
)

// integrationScript is the test.sh the kernel writes for the integration unit: every
// required test, by name, must be registered by the port's build and pass.
func integrationScript(repo, sha string, tests []RefTest) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf(integrationScriptHead, repo, shortSHA(sha), len(tests)))
	for i := 0; i < len(tests); i += integrationScriptChunkSize {
		j := min(i+integrationScriptChunkSize, len(tests))
		var names []string
		for _, t := range tests[i:j] {
			names = append(names, regexp.QuoteMeta(t.Name))
		}
		b.WriteString(fmt.Sprintf(integrationScriptChunk, "^("+strings.Join(names, "|")+")$", j-i))
	}
	b.WriteString(integrationScriptTail)
	return b.String()
}

// IntegrationBlock is the integration unit's requirement, formatted from the measurement.
func (u UnitRequirements) IntegrationBlock(repo, sha, unitID string) string {
	if len(u.Tests) == 0 {
		return ""
	}
	build, test := devVerifyScripts(unitID)
	from := strings.Join(u.Recipe.From, ", ")
	if from == "" {
		from = "no CI recipe in its tree: its CMake defaults"
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf(integrationListHead, repo, shortSHA(sha), from, build, test, len(u.Tests), len(u.NotRequired)))
	for i, t := range u.Tests {
		if i == integrationListShown {
			b.WriteString(fmt.Sprintf(integrationListMore, i, len(u.Tests)))
			break
		}
		b.WriteString(fmt.Sprintf(integrationListLine, t.Name))
	}
	return b.String()
}

// integrationTestSymbols: the code files the required tests are built from (vendored ones
// left out) and every definition in them, measured at sha like a unit's sources.
func integrationTestSymbols(bare, sha string, tests []RefTest) (sources []string, syms []RefSymbol) {
	seen := map[string]bool{}
	for _, t := range tests {
		for _, f := range t.Sources {
			if seen[f] || refVendoredRe.MatchString(f) {
				continue
			}
			seen[f] = true
			sources = append(sources, f)
		}
	}
	sort.Strings(sources)
	for _, f := range sources {
		if text, err := refGitFn(bare, "show", sha+":"+f); err == nil {
			syms = append(syms, SymbolsOf(f, text)...)
		}
	}
	return sources, syms
}
