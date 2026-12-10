package kernel

import (
	"strings"
	"testing"
)

// 11/23 20:43:10 and 11/24 00:56:46 build.sh was 0 bytes: it read itself and wrote nothing, and
// compile=pass went with the executables an earlier verification had left — such a build is
// not a compile; one that read a source or wrote a file is
func TestABuildThatBuiltNothingIsNotACompile(t *testing.T) {
	build := ".einsteinOS/verify/uint/build.sh"
	if why := builtNothing(buildMemo{Inputs: map[string]string{build: "e3b0"}}, build); !strings.Contains(why, "built nothing") {
		t.Fatalf("%q", why)
	}
	if builtNothing(buildMemo{Inputs: map[string]string{build: "x", "src/a.cu": "y"}}, build) != "" {
		t.Fatal("a build that read a source built nothing")
	}
	if builtNothing(buildMemo{Inputs: map[string]string{build: "x"}, Outputs: []string{"ws:build/a"}}, build) != "" {
		t.Fatal("a build that wrote a file built nothing")
	}
}

// the executables of the workspace a test ran are what an empty build's verification is judged on
func TestTheWorkspacesExecutablesATestRanAreMeasured(t *testing.T) {
	ws := "/tmp/einsteinos_verify_uint"
	got := workspaceExes(ws, []ProcSeen{{Exe: "/usr/bin/bash"}, {Exe: ws + "/build/pool_test"}, {Exe: ws + "/build/gr_parity"}, {Exe: ws + "/build/pool_test"}})
	if strings.Join(got, " ") != "build/gr_parity build/pool_test" {
		t.Fatalf("%v", got)
	}
}
