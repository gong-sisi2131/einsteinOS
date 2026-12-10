package kernel

// ref_recipe.go — how the reference says it is built and tested, read from its own files.
//
// 12/08 eProsima/Fast-DDS 2.14.x (ebca8835) was measured the way Strata had been, by reading
// add_test(NAME … COMMAND …) out of its CMakeLists: 0 tests. Its CMakeLists with tests all sit
// under test/, 108 of its test executables are registered by gtest_discover_tests, whose test
// names exist only once the executable is built, and its tests are off unless the build is
// given -DEPROSIMA_BUILD_TESTS=ON. What the reference's tests are, the reference says by
// building them, and how it builds them it says in its CI: .github/workflows/config/*.meta
// (cmake-args, ctest-args) and *.repos (what it is built against). Built that way, ctest listed
// 181 tests before the build and 2492 in BlackboxTests_DDS_PIM alone after it.
//
// Nothing here names a project, a language or a test framework: a recipe is the reference's
// files' own words, put into the commands below as their arguments.

import (
	"os"
	"path"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

// RefDep is one repository the reference's recipe builds it against.
type RefDep struct {
	Name, URL, Version string
	Configure          []string // the recipe's build arguments for it
}

// RefRecipe is the reference's build and test recipe, as its files state it.
type RefRecipe struct {
	From      []string // the reference's files it was read from
	Package   string   // the reference's own entry in them
	Deps      []RefDep
	Configure []string // build arguments for the reference
	TestArgs  []string // test-runner arguments
	// Runner: how its tests are run — "" ctest, RefRunnerGo go test (ref_recipe_go.go)
	Runner string `json:",omitempty"`
	// Setup: the commands its CI runs before its tests in the same job (go work, go build)
	Setup []string `json:",omitempty"`
	// Unresolved: the workflow's expressions the recipe's arguments held that were not read
	// (only inputs' defaults, the workflow's env and a && 'a' || 'b' are)
	Unresolved []string
}

// Empty: the reference states no recipe.
func (r RefRecipe) Empty() bool { return len(r.From) == 0 }

const (
	// %[1]s source dir, %[2]s build dir, %[3]s install prefix, %[4]s the recipe's arguments
	recipeConfigureFmt = "cmake -S %[1]q -B %[2]q -DCMAKE_INSTALL_PREFIX=%[3]q -DCMAKE_PREFIX_PATH=%[3]q %[4]s"
	// %[1]s build dir, %[2]d jobs
	recipeInstallFmt = "cmake --build %[1]q --target install -j %[2]d"
	recipeBuildFmt   = "cmake --build %[1]q -j %[2]d"
	// %[1]s dir, %[2]s version, %[3]s url
	recipeCloneFmt = "git -c http.version=HTTP/1.1 clone -q --depth 1 -b %[2]q %[3]q %[1]q"
	// %[1]s build dir, %[2]s the recipe's test arguments, %[3]d jobs, %[4]s junit file
	recipeTestFmt = "ctest --test-dir %[1]q %[2]s -j %[3]d --output-junit %[4]q"
	// %[1]s build dir, %[2]s one test's name as a regexp, %[3]s the recipe's test arguments, %[4]s junit file
	recipeRecheckFmt = "ctest --test-dir %[1]q -R %[2]q %[3]s --output-junit %[4]q"
)

var (
	recipeMetaRefRe  = regexp.MustCompile(`colcon_meta_file:\s*(.+)`)
	recipeReposRefRe = regexp.MustCompile(`vcs_repos_file:\s*(.+)`)
	recipeStepRe     = regexp.MustCompile(`^\s*-\s*name:|^\s*-?\s*uses:`)
	recipeUsesRe     = regexp.MustCompile(`uses:\s*\S*/(colcon_build|colcon_test)@`)
	recipeFileRe     = regexp.MustCompile(`[\w./-]+\.(meta|repos)\b`)
	recipeCmakeArgRe = regexp.MustCompile(`^\s*cmake_args:\s*(.+)$`)
	recipeExprRe     = regexp.MustCompile(`\$\{\{\s*(.*?)\s*\}\}`)
	recipeTernaryRe  = regexp.MustCompile(`^(.+?)\s*&&\s*'([^']*)'\s*\|\|\s*'([^']*)'$`)
)

// measureRefRecipe reads the recipe of the reference at sha from its tree: the CI workflow
// step that runs its tests, the build step before it, the files those steps name, and the
// repositories files at the root of its tree.
func measureRefRecipe(repo, sha string) RefRecipe {
	return measureRefRecipeIn(refBareDir(repo), repo, sha)
}

// measureRefRecipeIn: measureRefRecipe from the bare clone bare.
func measureRefRecipeIn(bare, repo, sha string) RefRecipe {
	ls, err := refGitFn(bare, "ls-tree", "-r", "--name-only", sha)
	if err != nil {
		return RefRecipe{}
	}
	tree := map[string]bool{}
	var workflows, rootRepos []string
	for _, f := range strings.Split(ls, "\n") {
		f = strings.TrimSpace(f)
		tree[f] = true
		if strings.HasPrefix(f, ".github/workflows/") && (strings.HasSuffix(f, ".yml") || strings.HasSuffix(f, ".yaml")) {
			workflows = append(workflows, f)
		}
		if !strings.Contains(f, "/") && strings.HasSuffix(f, ".repos") {
			rootRepos = append(rootRepos, f)
		}
	}
	sort.Strings(workflows)
	sort.SliceStable(workflows, func(i, j int) bool { return recipeOSRank(workflows[i]) < recipeOSRank(workflows[j]) })
	show := func(f string) string { t, _ := refGitFn(bare, "show", sha+":"+f); return t }
	inTree := func(name string) string { // a file a workflow names, found in the tree
		name = name[strings.LastIndex(name, "/")+1:]
		for f := range tree {
			if path.Base(f) == name {
				return f
			}
		}
		return ""
	}
	var r RefRecipe
	var metas, reposFiles []string
	stepArgs := ""
	for _, wf := range workflows {
		text := show(wf)
		m, rp, ca := recipeStep(text)
		if len(m) == 0 {
			continue
		}
		r.From = append(r.From, wf)
		var unresolved []string
		stepArgs, unresolved = resolveWorkflowExprs(ca, workflowInputDefaults(text), workflowEnv(text))
		r.Unresolved = unresolved
		for _, x := range m {
			if f := inTree(x); f != "" {
				metas = append(metas, f)
			}
		}
		for _, x := range rp {
			if f := inTree(x); f != "" {
				reposFiles = append(reposFiles, f)
			}
		}
		break // the first workflow whose test step names its recipe files
	}
	if len(r.From) == 0 { // no colcon step: a job running go test
		for _, wf := range workflows {
			text := show(wf)
			setup, args, ok := goRecipeStep(text)
			if !ok {
				continue
			}
			resolved, unresolved := resolveWorkflowExprs(args, workflowInputDefaults(text), workflowEnv(text))
			r.From, r.Runner, r.Setup, r.TestArgs, r.Unresolved = []string{wf}, RefRunnerGo, setup, splitArgs(resolved), unresolved
			return r
		}
	}
	reposFiles = append(rootRepos, reposFiles...)
	self := "/" + strings.TrimSuffix(path.Base(repo), ".git")
	for _, f := range dedupStrings(reposFiles) {
		r.From = append(r.From, f)
		for _, d := range parseRepos(show(f)) {
			if strings.HasSuffix(strings.TrimSuffix(d.URL, ".git"), self) {
				r.Package = d.Name // the reference's own entry
				continue
			}
			r.Deps = append(r.Deps, d)
		}
	}
	args := map[string][]string{}
	tests := map[string][]string{}
	for _, f := range dedupStrings(metas) {
		r.From = append(r.From, f)
		for name, e := range parseMeta(show(f)) {
			args[name] = append(args[name], e.cmake...)
			tests[name] = append(tests[name], e.ctest...)
		}
	}
	r.Configure, r.TestArgs = args[r.Package], tests[r.Package]
	r.Configure = append(r.Configure, splitArgs(stepArgs)...)
	for i := range r.Deps {
		r.Deps[i].Configure = args[r.Deps[i].Name]
	}
	return r
}

// recipeStepFiles: the recipe files named by a workflow's test step and the build step
// before it (colcon_meta_file), and the repositories files the workflow imports.
func recipeStepFiles(wf string) (metas, repos []string) {
	metas, repos, _ = recipeStep(wf)
	return metas, repos
}

// recipeStep: recipeStepFiles, and the cmake_args the build step before the test step gives
// beside its meta files. 12/09 Fast-DDS's gives '${{ env.security-cmake-flag }} …', which is
// -DSECURITY=ON: read from the meta files alone, BlackboxTests_DDS_PIM was 1541 cases on the
// pods, not the 2492 its CI builds — its 934 security cases left out.
// (cmake_args_default, the warnings the CI's compiler is held to, is not the reference's tests
// and is not taken: this machine's compiler is another.)
func recipeStep(wf string) (metas, repos []string, cmakeArgs string) {
	lines := strings.Split(wf, "\n")
	build := -1
	for i, l := range lines {
		if m := recipeUsesRe.FindStringSubmatch(l); m != nil {
			if m[1] == "colcon_build" {
				build = i
				continue
			}
			for _, j := range []int{build, i} { // the build step, then the test step
				if j < 0 {
					continue
				}
				for k := j + 1; k < len(lines) && !recipeStepRe.MatchString(lines[k]); k++ {
					if mm := recipeMetaRefRe.FindStringSubmatch(lines[k]); mm != nil {
						metas = append(metas, recipeFileRe.FindAllString(mm[1], -1)...)
					}
					if mm := recipeCmakeArgRe.FindStringSubmatch(lines[k]); mm != nil && j == build {
						cmakeArgs = strings.Trim(strings.TrimSpace(mm[1]), `'"`)
					}
				}
			}
			for _, l2 := range lines[:i] {
				if mm := recipeReposRefRe.FindStringSubmatch(l2); mm != nil {
					repos = append(repos, recipeFileRe.FindAllString(mm[1], -1)...)
				}
			}
			return dedupStrings(metas), dedupStrings(repos), cmakeArgs
		}
	}
	return nil, nil, ""
}

// parseRepos reads a repositories file: "repositories:" then, per entry, its name and its
// type, url and version.
func parseRepos(text string) []RefDep {
	var out []RefDep
	cur := -1
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") || t == "repositories:" {
			continue
		}
		ind := len(l) - len(strings.TrimLeft(l, " "))
		k, v, _ := strings.Cut(t, ":")
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch {
		case ind > 0 && v == "" && k != "":
			out = append(out, RefDep{Name: k})
			cur = len(out) - 1
		case cur >= 0 && k == "url":
			out[cur].URL = v
		case cur >= 0 && k == "version":
			out[cur].Version = v
		}
	}
	return out
}

type metaEntry struct{ cmake, ctest []string }

var metaQuotedRe = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`)

// parseMeta reads a meta file: "names:" then, per package, its cmake-args and ctest-args,
// each a list of quoted strings ("- …" lines or a […] list over one or more lines).
func parseMeta(text string) map[string]metaEntry {
	out := map[string]metaEntry{}
	var pkg, key string
	pkgInd := -1
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") || t == "names:" {
			continue
		}
		ind := len(l) - len(strings.TrimLeft(l, " "))
		if k, v, ok := strings.Cut(t, ":"); ok && !strings.HasPrefix(t, "-") && !strings.HasPrefix(t, `"`) {
			if v = strings.TrimSpace(v); v == "" && (pkgInd < 0 || ind <= pkgInd) {
				pkg, pkgInd, key = k, ind, ""
				continue
			}
			if k == "cmake-args" || k == "ctest-args" {
				key = k
				t = v
			} else if ind > pkgInd {
				key = ""
				continue
			}
		}
		if pkg == "" || key == "" {
			continue
		}
		e := out[pkg]
		for _, m := range metaQuotedRe.FindAllStringSubmatch(t, -1) {
			if key == "cmake-args" {
				e.cmake = append(e.cmake, m[1])
			} else {
				e.ctest = append(e.ctest, m[1])
			}
		}
		out[pkg] = e
	}
	return out
}

// shellArgs quotes each argument for a shell command line.
func shellArgs(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(q, " ")
}

// recipeOSNames: the names this machine's operating system goes by (os-release ID and
// ID_LIKE, and Go's), which a CI workflow is named for when it builds for it. 12/08 the first
// of Fast-DDS's workflows by name was reusable-mac-ci.yml; the machine was Ubuntu.
var recipeOSNames = func() []string {
	names := []string{runtime.GOOS}
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if k, v, ok := strings.Cut(l, "="); ok && (k == "ID" || k == "ID_LIKE") {
				names = append(names, strings.Fields(strings.Trim(v, `"`))...)
			}
		}
	}
	return names
}

// recipeOSRank: 0 for a workflow named for this machine's system, 1 for one named for none.
func recipeOSRank(wf string) int {
	b := strings.ToLower(path.Base(wf))
	for _, n := range recipeOSNames() {
		if n != "" && strings.Contains(b, strings.ToLower(n)) {
			return 0
		}
	}
	return 1
}

// workflowInputDefaults: the default of each input a reusable workflow declares (on:
// workflow_call: inputs:) — "" for one declared with none, which is what it is when not given.
func workflowInputDefaults(wf string) map[string]string {
	out := map[string]string{}
	in, inInd, name := false, -1, ""
	for _, l := range strings.Split(wf, "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		ind := len(l) - len(strings.TrimLeft(l, " "))
		if t == "inputs:" {
			in, inInd = true, ind
			continue
		}
		if !in {
			continue
		}
		if ind <= inInd {
			in = false
			continue
		}
		k, v, _ := strings.Cut(t, ":")
		if strings.TrimSpace(v) == "" && ind == inInd+2 {
			name = k
			out[name] = ""
		} else if k == "default" && name != "" {
			out[name] = strings.Trim(strings.TrimSpace(v), `'"`)
		}
	}
	return out
}

// workflowEnv: the workflow's top-level env.
func workflowEnv(wf string) map[string]string {
	out := map[string]string{}
	in := false
	for _, l := range strings.Split(wf, "\n") {
		if strings.TrimSpace(l) == "" || strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		if l == "env:" {
			in = true
			continue
		}
		if in && !strings.HasPrefix(l, " ") {
			in = false
		}
		if in {
			k, v, _ := strings.Cut(strings.TrimSpace(l), ":")
			out[k] = strings.Trim(strings.TrimSpace(v), `'"`)
		}
	}
	return out
}

// resolveWorkflowExprs replaces each ${{ … }} of s by its value: inputs.X its default, env.X the
// workflow's env (itself resolved), "c && 'a' || 'b'" by c; any other expression by nothing,
// named in unresolved.
func resolveWorkflowExprs(s string, inputs, env map[string]string) (string, []string) {
	var unresolved []string
	var eval func(e string, depth int) (string, bool)
	truthy := func(e string, depth int) (bool, bool) {
		if l, r, ok := strings.Cut(e, "=="); ok {
			v, ok := eval(strings.TrimSpace(l), depth+1)
			return ok && v == strings.Trim(strings.TrimSpace(r), `'"`), ok
		}
		v, ok := eval(e, depth+1)
		return ok && v != "" && v != "false", ok
	}
	eval = func(e string, depth int) (string, bool) {
		if depth > 8 {
			return "", false
		}
		e = strings.TrimSpace(e)
		if m := recipeTernaryRe.FindStringSubmatch(e); m != nil {
			if c, ok := truthy(m[1], depth); ok {
				return map[bool]string{true: m[2], false: m[3]}[c], true
			}
			return "", false
		}
		if n, ok := strings.CutPrefix(e, "inputs."); ok {
			v, has := inputs[n]
			return v, has
		}
		if n, ok := strings.CutPrefix(e, "env."); ok {
			v, has := env[n]
			if !has {
				return "", false
			}
			out, un := resolveWorkflowExprs(v, inputs, env)
			return out, len(un) == 0
		}
		if e == "true" || e == "false" {
			return e, true
		}
		return "", false
	}
	out := recipeExprRe.ReplaceAllStringFunc(s, func(m string) string {
		e := recipeExprRe.FindStringSubmatch(m)[1]
		if v, ok := eval(e, 0); ok {
			return v
		}
		unresolved = append(unresolved, e)
		return ""
	})
	return strings.TrimSpace(out), unresolved
}
