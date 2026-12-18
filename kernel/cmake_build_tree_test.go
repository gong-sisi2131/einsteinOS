package kernel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 12/18 03:46:53 unit u1044db70e8's delta was 780 files, 409 of them its own CMake build tree
// build-asan/ (CMakeCache.txt at its root), pushed to einsteinOS/dev-f3a51a1b97; at 03:51:54 its
// review, having run ctest, was turned into a FAIL for changing build-asan/Testing/Temporary/
// CTestCostData.txt and LastTest.log and build/Testing/Temporary's two: test logs, nothing of the
// unit's. A directory holding CMakeCache.txt is a build tree CMake made: none of it is the delta.
func TestACMakeBuildTreeIsNotTheUnitsFiles(t *testing.T) {
	mirror := t.TempDir()
	put := func(p, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(mirror, p)), 0o755)
		os.WriteFile(filepath.Join(mirror, p), []byte(s), 0o644)
	}
	put("src/jsonschema/resolve.cc", "int resolve();\n")
	put("build-asan/CMakeCache.txt", "CMAKE_BUILD_TYPE:STRING=Debug\n")
	put("build-asan/CMakeFiles/Makefile.cmake", "x\n")
	put("build-asan/Testing/Temporary/LastTest.log", "Start testing: Dec 18 03:46 UTC\n")
	put("cmake/FindThing.cmake", "# a source file of the project, not a build tree\n")
	before, err := snapshotTree(mirror)
	if err != nil {
		t.Fatal(err)
	}
	for f := range before {
		if strings.HasPrefix(f, "build-asan/") {
			t.Errorf("%s of a CMake build tree is in the snapshot", f)
		}
	}
	for _, f := range []string{"src/jsonschema/resolve.cc", "cmake/FindThing.cmake"} {
		if _, ok := before[f]; !ok {
			t.Errorf("%s is the project's and is not in the snapshot", f)
		}
	}
	// the review runs ctest: only the build tree's test logs change
	put("build-asan/Testing/Temporary/LastTest.log", "Start testing: Dec 18 03:48 UTC\n")
	put("build-asan/Testing/Temporary/CTestCostData.txt", "agent_runner_test 4 0.006\n")
	if v := reviewEditVerdict("PASS", mirror, before, func(string) string { return "" }); v != "PASS" {
		t.Errorf("a review that only ran the tests: %s", v)
	}
	// a review editing the unit's source is still caught
	put("src/jsonschema/resolve.cc", "int resolve() { return 1; }\n")
	if v := reviewEditVerdict("PASS", mirror, before, func(string) string { return "int resolve();\n" }); !strings.Contains(v, "src/jsonschema/resolve.cc") {
		t.Errorf("a review editing the source must still fail: %s", v)
	}
}
