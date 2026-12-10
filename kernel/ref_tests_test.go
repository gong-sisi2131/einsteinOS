package kernel

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

// what ctest --output-junit wrote 12/08 for three Fast-DDS cases: one passed, one the
// reference skips itself (GTEST_SKIP), one that fails in a sandbox without IPv6
const fddsJUnit = `<?xml version="1.0" encoding="UTF-8"?>
<testsuite name="Linux-c++" tests="3" failures="1" disabled="0" skipped="1" hostname="" time="0" timestamp="2026-12-08T16:10:02">
	<testcase name="BlackboxTests_DDS_PIM.Security/Security.SecurityPlugins_PermissionsDisableDiscoveryDisableAccessNone_validation_ok_enable_discovery_enable_access_sign/Transport_BestEffort" classname="BlackboxTests_DDS_PIM.Security/Security.SecurityPlugins_PermissionsDisableDiscoveryDisableAccessNone_validation_ok_enable_discovery_enable_access_sign/Transport_BestEffort" time="0.01" status="run">
		<skipped message="SKIP_REGULAR_EXPRESSION_MATCHED"/>
	</testcase>
	<testcase name="GuidTests.equality" classname="GuidTests.equality" time="0.0026448" status="run">
	</testcase>
	<testcase name="ParticipantTests.ParticipantCreationWithBuiltinTransport" classname="ParticipantTests.ParticipantCreationWithBuiltinTransport" time="0.1794" status="fail">
		<failure message="Failed"/>
	</testcase>
</testsuite>
`

func TestReadJUnit(t *testing.T) {
	f := filepath.Join(t.TempDir(), "j.xml")
	os.WriteFile(f, []byte(fddsJUnit), 0o644)
	cs, err := readJUnit(f)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range cs {
		got = append(got, c.Outcome)
	}
	if want := []string{"skipped", "passed", "failed"}; !reflect.DeepEqual(got, want) {
		t.Errorf("outcomes = %v, want %v", got, want)
	}
}

func TestRefTestsAloneArgs(t *testing.T) {
	got := refTestsAloneArgs([]string{"--repeat", "until-pass:3", "-j", "8", "--timeout", "300", "-j4", "--label-exclude", "xfail"})
	if want := []string{"--repeat", "until-pass:3", "--timeout", "300", "--label-exclude", "xfail"}; !reflect.DeepEqual(got, want) {
		t.Errorf("alone args = %v", got)
	}
}

// a failure side by side is a failure only when it fails again by itself
func TestMeasureRefTestsRechecksAlone(t *testing.T) {
	oldRun, oldGit, oldPre, oldCo := refTestsRunFn, refGitFn, evalPrefetchFn, refCheckoutFn
	defer func() { refTestsRunFn, refGitFn, evalPrefetchFn, refCheckoutFn = oldRun, oldGit, oldPre, oldCo }()
	evalPrefetchFn = func(string, string) {}
	refCheckoutFn = func(_, _, dir string) (string, error) {
		return "", os.WriteFile(filepath.Join(dir, "CMakeLists.txt"), nil, 0o644)
	}
	refGitFn = func(dir string, args ...string) (string, error) { return "CMakeLists.txt", nil }
	junitRe := regexp.MustCompile(`--output-junit "([^"]+)"`)
	var alone []string
	refTestsRunFn = func(cmd, dir string, _ time.Duration) (int, string) {
		m := junitRe.FindStringSubmatch(cmd)
		if m == nil {
			return 0, "" // configure, build
		}
		cases := ""
		if strings.Contains(cmd, " -R ") {
			name := regexp.MustCompile(`-R "\^(.+)\$"`).FindStringSubmatch(cmd)[1]
			name = strings.ReplaceAll(name, `\`, "")
			alone = append(alone, name)
			if name == "A.flaky_together" {
				cases = `<testcase name="A.flaky_together" status="run"/>`
			} else {
				cases = `<testcase name="` + name + `" status="fail"><failure message="Failed"/></testcase>`
			}
		} else {
			cases = `<testcase name="A.flaky_together" status="fail"><failure message="Failed"/></testcase>` +
				`<testcase name="B.no_ipv6_here" status="fail"><failure message="Failed"/></testcase>` +
				`<testcase name="C.ok" status="run"/>` +
				`<testcase name="D.skipped" status="run"><skipped message="SKIP_REGULAR_EXPRESSION_MATCHED"/></testcase>`
		}
		os.WriteFile(m[1], []byte("<testsuite>"+cases+"</testsuite>"), 0o644)
		return 0, ""
	}
	s := measureRefTests("owner/name", "0123456789ab")
	if s.Err != "" {
		t.Fatalf("Err = %q", s.Err)
	}
	if !reflect.DeepEqual(s.Passed, []string{"A.flaky_together", "C.ok"}) {
		t.Errorf("Passed = %v: a test that passes alone is required of the port", s.Passed)
	}
	if !reflect.DeepEqual(s.Together, []string{"A.flaky_together"}) || len(s.Failed) != 1 || s.Failed["B.no_ipv6_here"] == "" {
		t.Errorf("Together = %v, Failed = %v", s.Together, s.Failed)
	}
	if !reflect.DeepEqual(s.Skipped, []string{"D.skipped"}) {
		t.Errorf("Skipped = %v", s.Skipped)
	}
	if !reflect.DeepEqual(alone, []string{"A.flaky_together", "B.no_ipv6_here"}) {
		t.Errorf("run alone: %v, want only the two that failed", alone)
	}
}

// 12/08 Fast-DDS's performance.throughput.* tests start their publisher and subscriber as two
// processes; passed here, they are the reference's benchmarks, beside those read from its tree
func TestTheReferencesPassedBenchmarkTestsAreItsBenchmarks(t *testing.T) {
	s := &RefTestSet{Passed: []string{"BlackboxTests_DDS_PIM.PubSubBasic.x", "performance.throughput.interprocess_best_effort_udpv4", "bench_decode"},
		Failed: map[string]string{"performance.latency.interprocess_best_effort_tcpv6": "Failed"}}
	got := withRefTestBenchmarks([]EvalBench{{File: "CMakeLists.txt", Kind: "cmake_test", Name: "bench_decode"}}, s)
	var names []string
	for _, b := range got {
		names = append(names, b.Kind+":"+b.Name)
	}
	if want := []string{"cmake_test:bench_decode", "cmake_test:performance.throughput.interprocess_best_effort_udpv4"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("%v", names)
	}
}
