package kernel

// ref_tests_go.go — the tests a Go reference passes here, by name as the port registers them.
//
// A Go test is named <package>.<Test> — its package's path in the module, "/" as "_" — the name
// gtest gives TEST(<package>, <Test>) and ctest lists: kernel.TestAMachineGateEndsTheConversation
// AndStopsTheRun. 12/10 einsteinOS's tests are named as the rules they hold (514 in kernel), so a
// test's name says what the C++ port must do whatever language does it; the port registers the
// names the reference passed here, and integrationScript checks them as it checks Fast-DDS's.
// Only a top-level test is a name required: a subtest is run by its test.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
)

var goModuleRe = regexp.MustCompile(`(?m)^module\s+(\S+)`)

// goTestSuite: the gtest suite a Go package's tests are registered under.
func goTestSuite(module, pkg string) string {
	rel := strings.TrimPrefix(strings.TrimPrefix(pkg, module), "/")
	if rel == "" {
		rel = path.Base(module)
	}
	return strings.ReplaceAll(rel, "/", "_")
}

// readGoTestJSON reads go test -json output: each top-level test's last outcome, named
// <suite>.<Test>, and the package dir each was run in; a package that ran no test of its own
// and failed (did not build) is a case named <suite>.* with what the compiler said — go test
// -json gives it as build-output events keyed by ImportPath, not by Package.
func readGoTestJSON(file, module string) (cases []JUnitCase, dirs map[string]string, err error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	type ev struct{ Action, Package, ImportPath, Test, Output string }
	outcome := map[string]string{}
	why := map[string]*strings.Builder{}
	pkgFailed := map[string]bool{}
	pkgTests := map[string]bool{}
	dirs = map[string]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	for sc.Scan() {
		var e ev
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		if e.Package == "" && e.Action == "build-output" { // the compiler's words, keyed by what it built
			pkg, _, _ := strings.Cut(e.ImportPath, " ")
			k := goTestSuite(module, pkg) + ".*"
			if why[k] == nil {
				why[k] = &strings.Builder{}
			}
			why[k].WriteString(e.Output)
			continue
		}
		if e.Package == "" {
			continue
		}
		suite := goTestSuite(module, e.Package)
		if e.Test == "" {
			if e.Action == "fail" {
				pkgFailed[e.Package] = true
			}
			if e.Action == "output" {
				k := suite + ".*"
				if why[k] == nil {
					why[k] = &strings.Builder{}
				}
				why[k].WriteString(e.Output)
			}
			continue
		}
		pkgTests[e.Package] = true
		if strings.Contains(e.Test, "/") {
			continue
		}
		name := suite + "." + e.Test
		dirs[name] = "./" + strings.TrimPrefix(strings.TrimPrefix(e.Package, module), "/")
		switch e.Action {
		case "pass", "fail", "skip":
			outcome[name] = map[string]string{"pass": "passed", "fail": "failed", "skip": "skipped"}[e.Action]
		case "output":
			if why[name] == nil {
				why[name] = &strings.Builder{}
			}
			why[name].WriteString(e.Output)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, nil, err
	}
	for name, o := range outcome {
		c := JUnitCase{Name: name, Outcome: o}
		if o != "passed" && why[name] != nil {
			c.Why = tailText(why[name].String(), 400)
		}
		cases = append(cases, c)
	}
	for pkg := range pkgFailed {
		if !pkgTests[pkg] {
			k := goTestSuite(module, pkg) + ".*"
			c := JUnitCase{Name: k, Outcome: "failed"}
			if why[k] != nil {
				c.Why = tailText(why[k].String(), 400)
			}
			cases = append(cases, c)
		}
	}
	sort.Slice(cases, func(i, j int) bool { return cases[i].Name < cases[j].Name })
	return cases, dirs, nil
}

// goModule: the module path of the Go tree at dir ("" if it has no go.mod).
func goModule(dir string) string {
	b, _ := os.ReadFile(dir + "/go.mod")
	if m := goModuleRe.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

// measureGoRefTests runs the reference's tests by its recipe's go test arguments and runs each
// failure again by itself in its own package, as measureRefTests does a ctest failure.
func measureGoRefTests(s *RefTestSet, src, dir string) {
	module := goModule(src)
	all := dir + "/all.json"
	refTestsRunFn(fmt.Sprintf(recipeGoTestFmt, src, shellArgs(s.Recipe.TestArgs), all), dir, refTestsRunTimeout)
	cases, dirs, err := readGoTestJSON(all, module)
	if err != nil || len(cases) == 0 {
		s.Err = fmt.Sprintf("tests: go test -json gave no test (%v)", err)
		return
	}
	alone := goTestAloneArgs(s.Recipe.TestArgs)
	for _, c := range cases {
		switch c.Outcome {
		case "passed":
			s.Passed = append(s.Passed, c.Name)
		case "skipped":
			s.Skipped = append(s.Skipped, c.Name)
		default:
			pkgDir, ok := dirs[c.Name]
			if !ok { // a package that did not build: no test of it to run again
				s.Failed[c.Name] = c.Why
				continue
			}
			one := dir + "/one.json"
			test := c.Name[strings.LastIndex(c.Name, ".")+1:]
			refTestsRunFn(fmt.Sprintf(recipeGoRecheckFmt, src, "^"+regexp.QuoteMeta(test)+"$", shellArgs(alone), pkgDir, one), dir, time.Hour)
			if again, _, err := readGoTestJSON(one, module); err == nil && len(again) == 1 && again[0].Outcome == "passed" {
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
}
