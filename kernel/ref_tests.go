package kernel

// ref_tests.go — the tests the reference passes on this machine, measured by building it by
// its own recipe (ref_recipe.go) and running them.
//
// The integration unit is done when the port passes what the reference passes here — not
// what the reference declares. 12/08 Fast-DDS 2.14.x built by its CI's recipe in a gVisor
// sandbox: of BlackboxTests_DDS_PIM's 2492 cases, 63 failed on the reference itself every
// time (59 on IPv6, the sandbox's localhost being 127.0.0.1 only; 3 TCP discoveries that
// never completed; 1 multicast on loopback) and 290 were skipped by the reference's own
// GTEST_SKIP. Required of the port, the 63 could never pass however right the port was.
//
// A failure is a failure only when it fails again alone: run side by side (-j6), 14 more
// failed that each passed run by itself. Left out as "the reference fails here", they would
// have been 14 tests the port was never held to.

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// RefTestSet is what the reference's tests did on this machine.
type RefTestSet struct {
	Repo      string            `json:"repo"`
	SHA       string            `json:"sha"`
	Recipe    RefRecipe         `json:"recipe"`
	BuildExit int               `json:"build_exit"`
	Err       string            `json:"err,omitempty"`
	Passed    []string          `json:"passed"`             // required of the port
	Skipped   []string          `json:"skipped,omitempty"`  // the reference skips them itself
	Failed    map[string]string `json:"failed,omitempty"`   // fail here alone too: why
	Together  []string          `json:"together,omitempty"` // failed side by side, passed alone
	Took      time.Duration     `json:"took"`
	When      time.Time         `json:"when"`
}

var (
	refTestsMu    sync.Mutex
	refTestsCache = map[string]*RefTestSet{}
	// refTestsDirFmt: where a measurement is kept, per reference commit (%[1]s owner, %[2]s
	// name, %[3]s commit); the build that made it is not
	refTestsDirFmt = filepath.Join(os.TempDir(), "einsteinos_reftests_%[1]s_%[2]s_%[3]s.json")
	// refTestsJobs: tests run side by side when the reference's tests are all run
	refTestsJobs = runtime.NumCPU() + 2
	// refTestsRunFn runs one shell command in dir (a variable for tests)
	refTestsRunFn = func(cmd, dir string, timeout time.Duration) (int, string) {
		code, out, _, err := runWatched(cmd, dir, timeout)
		if err != nil {
			return -1, out + "\n" + err.Error()
		}
		return code, out
	}
	// refCheckoutFn writes the tree of sha in the bare clone into dir (a variable for tests)
	refCheckoutFn = func(bare, sha, dir string) (string, error) {
		out, err := exec.Command("sh", "-c", fmt.Sprintf("git --git-dir=%q archive %s | tar -x -C %q", bare, sha, dir)).CombinedOutput()
		return string(out), err
	}
	refTestsBuildTimeout = 6 * time.Hour
	refTestsRunTimeout   = 6 * time.Hour
)

const (
	// %[1]s repo, %[2]s commit, %[3]d passed, %[4]d skipped, %[5]d failed here, %[6]d failed only side by side, %[7]s took
	refTestsMeasuredFmt = "ref_tests: %[1]s %[2]s: built by its own recipe and run here: %[3]d passed, %[4]d skipped by the reference itself, %[5]d failed here run alone too, %[6]d failed only side by side (passed alone) — in %[7]s"
	// %[1]s repo, %[2]s commit, %[3]s the recipe's files, %[4]s the expressions
	refTestsUnresolvedFmt = "ref_tests: %[1]s %[2]s: the recipe (%[3]s) holds expressions not read, built without them: %[4]s"
	// %[1]s repo, %[2]s commit, %[3]s a dependency
	refTestsDepNotCMakeFmt = "ref_tests: %[1]s %[2]s: %[3]s has no CMakeLists.txt: not built (the recipe's other build tools are not run here)"
	// %[1]s repo, %[2]s commit, %[3]s the step, %[4]s its output's tail
	refTestsStepFailedFmt = "ref_tests: %[1]s %[2]s: %[3]s failed: %[4]s"
)

// refTestsOf returns the measurement of the reference at sha, measuring it once.
func refTestsOf(repo, sha string) *RefTestSet {
	refTestsMu.Lock()
	defer refTestsMu.Unlock()
	if s := refTestsCache[repo+"@"+sha]; s != nil {
		return s
	}
	owner, name, _ := strings.Cut(repo, "/")
	file := fmt.Sprintf(refTestsDirFmt, owner, name, shortSHA(sha))
	if b, err := os.ReadFile(file); err == nil {
		var s RefTestSet
		if json.Unmarshal(b, &s) == nil {
			refTestsCache[repo+"@"+sha] = &s
			return &s
		}
	}
	s := measureRefTests(repo, sha)
	if b, err := json.MarshalIndent(s, "", " "); err == nil && s.Err == "" {
		os.WriteFile(file, b, 0o644)
	}
	refTestsCache[repo+"@"+sha] = &s
	return &s
}

// measureRefTests builds the reference at sha against its recipe's repositories, by its
// recipe's arguments, runs every test it registers by its recipe's test arguments, and runs
// each failure again by itself.
func measureRefTests(repo, sha string) RefTestSet {
	start := time.Now()
	s := RefTestSet{Repo: repo, SHA: sha, BuildExit: -1, Failed: map[string]string{}, When: start.UTC()}
	s.Recipe = measureRefRecipe(repo, sha)
	if len(s.Recipe.Unresolved) > 0 {
		log.Printf(refTestsUnresolvedFmt, repo, shortSHA(sha), strings.Join(s.Recipe.From, ", "), strings.Join(s.Recipe.Unresolved, "; "))
	}
	dir, err := os.MkdirTemp("", "einsteinos_reftests_")
	if err != nil {
		s.Err = err.Error()
		return s
	}
	defer os.RemoveAll(dir)
	b := buildRefByRecipe(repo, refBareDir(repo), sha, s.Recipe, dir)
	s.BuildExit, s.Err = b.Exit, b.Err
	if s.Err != "" {
		return s
	}
	build := b.Build
	if s.Recipe.Runner == RefRunnerGo {
		measureGoRefTests(&s, build, dir)
		s.Took = time.Since(start).Round(time.Second)
		log.Printf(refTestsMeasuredFmt, repo, shortSHA(sha), len(s.Passed), len(s.Skipped), len(s.Failed), len(s.Together), s.Took)
		return s
	}
	junit := filepath.Join(dir, "all.xml")
	refTestsRunFn(fmt.Sprintf(recipeTestFmt, build, shellArgs(s.Recipe.TestArgs), refTestsJobs, junit), dir, refTestsRunTimeout)
	all, err := readJUnit(junit)
	if err != nil {
		s.Err = "tests: " + err.Error()
		return s
	}
	alone := refTestsAloneArgs(s.Recipe.TestArgs)
	for _, c := range all {
		switch c.Outcome {
		case "passed":
			s.Passed = append(s.Passed, c.Name)
		case "skipped":
			s.Skipped = append(s.Skipped, c.Name)
		default:
			one := filepath.Join(dir, "one.xml")
			refTestsRunFn(fmt.Sprintf(recipeRecheckFmt, build, "^"+regexp.QuoteMeta(c.Name)+"$", shellArgs(alone), one), dir, time.Hour)
			if again, err := readJUnit(one); err == nil && len(again) == 1 && again[0].Outcome == "passed" {
				s.Together = append(s.Together, c.Name)
				s.Passed = append(s.Passed, c.Name)
			} else {
				s.Failed[c.Name] = c.Why
			}
		}
	}
	sort.Strings(s.Passed)
	sort.Strings(s.Skipped)
	sort.Strings(s.Together)
	s.Took = time.Since(start).Round(time.Second)
	log.Printf(refTestsMeasuredFmt, repo, shortSHA(sha), len(s.Passed), len(s.Skipped), len(s.Failed), len(s.Together), s.Took)
	return s
}

// RefBuild is the reference built by its recipe in a directory of its own.
type RefBuild struct {
	Src, Prefix, Build string // its tree, what its dependencies installed, its build
	Exit               int
	Err                string
}

// buildRefByRecipe checks the reference at sha out of its bare clone into dir and builds it against its
// recipe's repositories, by its recipe's arguments.
func buildRefByRecipe(repo, bare, sha string, r RefRecipe, dir string) RefBuild {
	b := RefBuild{Src: filepath.Join(dir, "src"), Prefix: filepath.Join(dir, "prefix"), Build: filepath.Join(dir, "build"), Exit: -1}
	os.MkdirAll(b.Src, 0o755)
	evalPrefetchFn(bare, sha)
	// the checkout is git's, run here directly as it always was (eval_run.go); the builds are
	// watched processes of the kernel
	if out, err := refCheckoutFn(bare, sha, b.Src); err != nil {
		b.Err = "checkout: " + tailText(out+err.Error(), 300)
		return b
	}
	step := func(what, cmd string, timeout time.Duration) bool {
		code, out := refTestsRunFn(cmd, dir, timeout)
		if code != 0 {
			log.Printf(refTestsStepFailedFmt, repo, shortSHA(sha), what, tailText(out, 400))
			b.Err = what + ": " + tailText(out, 600)
		}
		return code == 0
	}
	if r.Runner == RefRunnerGo { // built where its CI builds it: in its tree, by its job's steps
		b.Build = b.Src
		for _, c := range r.Setup {
			if !step("setup "+c, fmt.Sprintf("cd %q && %s", b.Src, c), refTestsBuildTimeout) {
				return b
			}
		}
		b.Exit = 0
		return b
	}
	jobs := runtime.NumCPU()
	for _, d := range r.Deps {
		ddir := filepath.Join(dir, "deps", d.Name)
		if !step("clone "+d.Name, fmt.Sprintf(recipeCloneFmt, ddir, d.Version, d.URL), time.Hour) {
			return b
		}
		if _, err := os.Stat(filepath.Join(ddir, "CMakeLists.txt")); err != nil {
			log.Printf(refTestsDepNotCMakeFmt, repo, shortSHA(sha), d.Name)
			continue
		}
		bd := filepath.Join(dir, "deps-build", d.Name)
		if !step("build "+d.Name, fmt.Sprintf(recipeConfigureFmt, ddir, bd, b.Prefix, shellArgs(d.Configure))+" && "+fmt.Sprintf(recipeInstallFmt, bd, jobs), refTestsBuildTimeout) {
			return b
		}
	}
	if _, err := os.Stat(filepath.Join(b.Src, "CMakeLists.txt")); err != nil {
		b.Exit, b.Err = 0, ""
		return b // nothing to build
	}
	code, out := refTestsRunFn(fmt.Sprintf(recipeConfigureFmt, b.Src, b.Build, b.Prefix, shellArgs(r.Configure))+" && "+fmt.Sprintf(recipeBuildFmt, b.Build, jobs), dir, refTestsBuildTimeout)
	b.Exit = code
	if code != 0 {
		b.Err = "build: " + tailText(out, 600)
	}
	return b
}

// refTestBenchmarks: the tests the reference passed here that are its benchmarks by their names
// (evalBenchNameRe), run as it runs them — by ctest, in its build (evalBenchCommand). 12/08
// Fast-DDS registers performance.throughput.* and performance.latency.*, each starting its
// publisher and its subscriber as two processes and printing the table csvTableMetrics reads;
// read from its CMakeLists they were none (their names are ${throughput_test_name}, under test/).
func refTestBenchmarks(s *RefTestSet) []EvalBench {
	var out []EvalBench
	for _, n := range s.Passed {
		if evalBenchNameRe.MatchString(n) {
			out = append(out, EvalBench{File: refTestsBenchFile, Kind: "cmake_test", Name: n})
		}
	}
	return out
}

// refTestsBenchFile: where a benchmark ref_tests measured is said to be registered — by the
// reference's build, which ctest lists.
const refTestsBenchFile = "(ctest)"

// withRefTestBenchmarks: benches, and the benchmarks of s not among them by name.
func withRefTestBenchmarks(benches []EvalBench, s *RefTestSet) []EvalBench {
	have := map[string]bool{}
	for _, b := range benches {
		have[b.Name] = true
	}
	for _, b := range refTestBenchmarks(s) {
		if !have[b.Name] {
			benches = append(benches, b)
		}
	}
	return benches
}

// refTestsAloneArgs: the recipe's test arguments for one test run by itself — without its
// own parallelism, which is what is being ruled out.
func refTestsAloneArgs(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		if a := args[i]; a == "-j" || a == "--parallel" {
			i++
			continue
		} else if strings.HasPrefix(a, "-j") || strings.HasPrefix(a, "--parallel=") {
			continue
		}
		out = append(out, args[i])
	}
	return out
}

// JUnitCase is one test case of a JUnit report, and what became of it.
type JUnitCase struct {
	Name    string
	Outcome string // passed, skipped, failed
	Why     string
}

// readJUnit reads a JUnit XML report (ctest --output-junit).
func readJUnit(file string) ([]JUnitCase, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Cases []struct {
			Name    string `xml:"name,attr"`
			Status  string `xml:"status,attr"`
			Failure *struct {
				Message string `xml:"message,attr"`
			} `xml:"failure"`
			Skipped *struct {
				Message string `xml:"message,attr"`
			} `xml:"skipped"`
		} `xml:"testcase"`
	}
	if err := xml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	var out []JUnitCase
	for _, c := range doc.Cases {
		k := JUnitCase{Name: c.Name, Outcome: "passed"}
		switch {
		case c.Failure != nil:
			k.Outcome, k.Why = "failed", c.Failure.Message
		case c.Skipped != nil || c.Status == "notrun" || c.Status == "disabled":
			k.Outcome, k.Why = "skipped", c.Status
		case c.Status != "" && c.Status != "run":
			k.Outcome, k.Why = "failed", c.Status
		}
		out = append(out, k)
	}
	return out, nil
}
