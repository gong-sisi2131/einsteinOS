package kernel

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// read from the reference's own CI file (gong-sisi2131/einsteinOS ad5cf5ab, .github/workflows/go.yml)
func TestAGoReferenceIsTestedByItsCIsGoTestArguments(t *testing.T) {
	b, err := os.ReadFile("testdata/einsteinos/workflows/go.yml")
	if err != nil {
		t.Fatal(err)
	}
	setup, args, ok := goRecipeStep(string(b))
	if !ok {
		t.Fatal("no go test step read from einsteinOS's CI")
	}
	if args != "-race -mod=readonly -v -count=1 -shuffle=on ./..." {
		t.Errorf("go test arguments: %q", args)
	}
	if strings.Join(setup, " | ") != "go work init && go work use -r . | go build -mod=readonly -v ./..." {
		t.Errorf("the job's steps before its tests: %q", setup)
	}
	if got := strings.Join(goTestAloneArgs(splitArgs(args)), " "); got != "-race -mod=readonly -v -count=1" {
		t.Errorf("one test run by itself: %q — its order is not shuffled and its package is its own", got)
	}
}

// read from a real go test -json -shuffle=on run (testdata/einsteinos/gotest.json)
func TestAGoTestIsNamedAsGtestRegistersItsPort(t *testing.T) {
	cases, dirs, err := readGoTestJSON("testdata/einsteinos/gotest.json", "example.com/rec")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]JUnitCase{}
	for _, c := range cases {
		got[c.Name] = c
	}
	for name, want := range map[string]string{"rec.TestAPipeDeliversInOrder": "passed",
		"rec.TestASignalIsSkippedHere": "skipped", "sub_deep.TestAGateFails": "failed", "broken.*": "failed"} {
		if got[name].Outcome != want {
			t.Errorf("%s: want %s, got %q", name, want, got[name].Outcome)
		}
	}
	if len(got) != 4 {
		t.Errorf("a subtest is run by its test, not required by its own name: %d cases %v", len(got), cases)
	}
	if !strings.Contains(got["sub_deep.TestAGateFails"].Why, "gate said no") {
		t.Errorf("a failure keeps what the test said: %q", got["sub_deep.TestAGateFails"].Why)
	}
	if !strings.Contains(got["broken.*"].Why, "undefinedThing") {
		t.Errorf("a package that did not build keeps why: %q", got["broken.*"].Why)
	}
	if dirs["sub_deep.TestAGateFails"] != "./sub/deep" {
		t.Errorf("a test is run again in its package: %q", dirs["sub_deep.TestAGateFails"])
	}
}

// run for real: a Go reference's tests measured by its recipe, each failure run again alone
func TestTheTestsAGoReferencePassesHereAreMeasured(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go here")
	}
	_ = gobin
	src := t.TempDir()
	write := func(f, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(src, f)), 0o755)
		os.WriteFile(filepath.Join(src, f), []byte(s), 0o644)
	}
	write("go.mod", "module example.com/m\ngo 1.21\n")
	write("a_test.go", "package m\nimport \"testing\"\nfunc TestPasses(t *testing.T){}\nfunc TestSkips(t *testing.T){ t.Skip() }\n")
	write("k/k_test.go", "package k\nimport (\"os\";\"testing\")\nfunc TestFails(t *testing.T){ t.Fatal(\"no\") }\n"+
		"func TestPassesAlone(t *testing.T){ if os.Getenv(\"TOGETHER\")!=\"\" { t.Fatal(\"side by side\") } }\n")
	prev := refTestsRunFn
	defer func() { refTestsRunFn = prev }()
	refTestsRunFn = func(cmd, dir string, timeout time.Duration) (int, string) {
		if !strings.Contains(cmd, " -run ") { // the run side by side: TestPassesAlone fails in it
			cmd = "TOGETHER=1 " + cmd
		}
		out, err := exec.Command("bash", "-c", cmd).CombinedOutput()
		if err != nil {
			return 1, string(out)
		}
		return 0, string(out)
	}
	s := RefTestSet{Failed: map[string]string{}, Recipe: RefRecipe{Runner: RefRunnerGo, TestArgs: []string{"-count=1", "-shuffle=on", "./..."}}}
	measureGoRefTests(&s, src, t.TempDir())
	if s.Err != "" {
		t.Fatal(s.Err)
	}
	if strings.Join(s.Passed, " ") != "k.TestPassesAlone m.TestPasses" {
		t.Errorf("required of the port: %v", s.Passed)
	}
	if strings.Join(s.Together, " ") != "k.TestPassesAlone" || strings.Join(s.Skipped, " ") != "m.TestSkips" {
		t.Errorf("together %v, skipped %v", s.Together, s.Skipped)
	}
	if _, ok := s.Failed["k.TestFails"]; !ok || len(s.Failed) != 1 {
		t.Errorf("failed here alone too: %v", s.Failed)
	}
}
