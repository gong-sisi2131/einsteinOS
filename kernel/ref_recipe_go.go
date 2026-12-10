package kernel

// ref_recipe_go.go — a reference whose CI tests it with go test.
//
// 12/10 moonds' reference is einsteinOS, written in Go. Its CI (.github/workflows/go.yml) has
// no colcon step: one job runs `go work init && go work use -r .`, then `go build -mod=readonly
// -v ./...`, then `go test -race -mod=readonly -v -count=1 -shuffle=on ./...`. recipeStep read
// nothing from it, the recipe was empty, and refHasTests (CMakeLists only) said it had no tests:
// no integration unit was made. Read here are the job's go test arguments and the go work and go
// build steps before it in the same job — its words, as ref_recipe reads a .meta file's.

import (
	"regexp"
	"strings"
)

const (
	// RefRunnerGo: the reference's tests are run by go test (RefRecipe.Runner)
	RefRunnerGo = "go"
	// %[1]s source dir, %[2]s the recipe's test arguments, %[3]s json file
	recipeGoTestFmt = "go -C %[1]q test -json %[2]s > %[3]q"
	// %[1]s source dir, %[2]s one test's name as a regexp, %[3]s the recipe's test arguments
	// without its packages, %[4]s the test's package dir, %[5]s json file
	recipeGoRecheckFmt = "go -C %[1]q test -json -run %[2]q %[3]s %[4]q > %[5]q"
)

var (
	recipeJobRe     = regexp.MustCompile(`^  [A-Za-z0-9_-]+:\s*$`)
	recipeRunRe     = regexp.MustCompile(`^(\s*)-?\s*run:\s*(.*)$`)
	recipeGoTestRe  = regexp.MustCompile(`^go\s+test\b(.*)$`)
	recipeGoSetupRe = regexp.MustCompile(`^go\s+(?:work|build|generate)\b`)
)

// goRecipeStep: the first go test command of a workflow, its arguments, and the go work, go
// build and go generate commands its job runs before it.
func goRecipeStep(wf string) (setup []string, testArgs string, ok bool) {
	lines := strings.Split(wf, "\n")
	for i := 0; i < len(lines); i++ {
		if recipeJobRe.MatchString(lines[i]) {
			setup = nil // a job of its own
			continue
		}
		m := recipeRunRe.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		var cmds []string
		if body := strings.TrimSpace(m[2]); body != "|" && body != ">" && body != "|-" && body != ">-" {
			cmds = []string{body}
		} else { // a block: the lines indented past run:
			ind := len(m[1])
			for i+1 < len(lines) && (strings.TrimSpace(lines[i+1]) == "" || len(lines[i+1])-len(strings.TrimLeft(lines[i+1], " ")) > ind+2) {
				i++
				if t := strings.TrimSpace(lines[i]); t != "" {
					cmds = append(cmds, t)
				}
			}
		}
		for _, c := range cmds {
			for _, part := range regexp.MustCompile(`\s*(?:&&|;)\s*`).Split(c, -1) {
				part = strings.TrimSpace(part)
				if t := recipeGoTestRe.FindStringSubmatch(part); t != nil {
					return setup, strings.TrimSpace(t[1]), true
				}
			}
			if recipeGoSetupRe.MatchString(c) {
				setup = append(setup, c)
			}
		}
	}
	return nil, "", false
}

// goTestPackages splits go test arguments into flags and package patterns.
func goTestPackages(args []string) (flags, pkgs []string) {
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
		} else {
			pkgs = append(pkgs, a)
		}
	}
	return flags, pkgs
}

// goTestAloneArgs: the recipe's flags for one test run by itself — its order no longer shuffled,
// its packages the one the test is in.
func goTestAloneArgs(args []string) []string {
	flags, _ := goTestPackages(args)
	var out []string
	for _, f := range flags {
		if f == "-shuffle" || strings.HasPrefix(f, "-shuffle=") || strings.HasPrefix(f, "-run=") {
			continue
		}
		out = append(out, f)
	}
	return out
}
