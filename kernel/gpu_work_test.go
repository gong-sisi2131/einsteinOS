package kernel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// moondsCMakeLists is chen-daqi312/moonds' CMakeLists.txt on einsteinOS/dev-b16ed0fdb4 (12/16)
const moondsCMakeLists = `cmake_minimum_required(VERSION 3.10)
project(moonds CXX)

set(CMAKE_CXX_STANDARD 17)
add_library(moonds_agent src/agent/agent.cc)
include(CTest)
if(BUILD_TESTING)
  add_executable(agent_runner_test tests/agent_runner_test.cc)
  add_test(NAME agent_runner_test COMMAND agent_runner_test)
endif()
`

// moondsAgentH is the part of the include/moonds/agent/agent.h u05cb99e983 wrote on 12/16 that
// the review failed: a __global__ kernel in a header, for "the port checker"
const moondsAgentH = `#ifdef __CUDACC__
// COREX port-checker: device-side NewInvocationID.
inline __global__ void NewInvocationID(uint8_t* d_out, unsigned long long seed) {}
#endif
inline std::string NewInvocationID() { return ""; }
`

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	d := t.TempDir()
	for p, s := range files {
		f := filepath.Join(d, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func TestUnitWorksOnGPU(t *testing.T) {
	moonds := map[string]string{
		"CMakeLists.txt":                 moondsCMakeLists,
		"include/moonds/agent/agent.h":   moondsAgentH,
		"src/agent/agent.cc":             "int x;\n",
		".git/objects/k.cu":              "not the repo's own\n",
		"build-asan/CMakeFiles/x/k.cu":   "written by a configure\n",
		"build-asan/CMakeFiles/a.cmake":  "find_package(CUDA)\n",
		"build-asan/cmake_install.cmake": "# install\n",
		".einsteinOS/theory.md":          "CUDA __global__ in prose\n",
	}
	cases := []struct {
		name    string
		sources []string
		files   map[string]string
		noDir   bool
		want    bool
		why     string
	}{
		{"moonds: einsteinOS commit 3", []string{"agent/agent.go"}, moonds, false, false, "no CUDA file"},
		{"moonds: Fast-DDS", []string{"src/cpp/rtps/messages/CDRMessageCreator.cpp", "include/fastdds/rtps/messages/CDRMessageCreator.hpp"}, moonds, false, false, "no CUDA file"},
		{"a reference .cu", []string{"src/layer.h", "src/kernels/attn.cu"}, moonds, false, true, "src/kernels/attn.cu is CUDA"},
		{"a reference .cuh, upper case", []string{"inc/Mma.CUH"}, nil, true, true, "inc/Mma.CUH is CUDA"},
		{"no reference GPU, dev repo unknown", []string{"a.cpp"}, nil, true, false, "not known here"},
		{"dev repo holds a .cu", []string{"a.cpp"}, map[string]string{"CMakeLists.txt": moondsCMakeLists, "src/k.cu": ""}, false, true, "holds src/k.cu"},
		{"project LANGUAGES CUDA", []string{"a.cpp"}, map[string]string{"CMakeLists.txt": "project(baloon\n  LANGUAGES CXX CUDA)\n"}, false, true, "CMakeLists.txt declares CUDA"},
		{"enable_language", []string{"a.cpp"}, map[string]string{"cmake/gpu.cmake": "enable_language( CUDA )\n"}, false, true, "cmake/gpu.cmake declares CUDA"},
		{"find_package CUDAToolkit", []string{"a.cpp"}, map[string]string{"sub/CMakeLists.txt": "find_package(CUDAToolkit REQUIRED)\n"}, false, true, "sub/CMakeLists.txt declares CUDA"},
		{"a word CUDA is not a declaration", []string{"a.cpp"}, map[string]string{"CMakeLists.txt": "project(x CXX)\n# no CUDA here\nset(USE_CUDA OFF)\n"}, false, false, "no CUDA file"},
	}
	for _, c := range cases {
		dir := ""
		if !c.noDir {
			dir = writeTree(t, c.files)
		}
		got, why := unitWorksOnGPU(c.sources, dir)
		if got != c.want || !strings.Contains(why, c.why) {
			t.Errorf("%s: got %v (%s), want %v (…%s…)", c.name, got, why, c.want, c.why)
		}
	}
}

func TestUnitGPUOwnSources(t *testing.T) {
	req := UnitRequirements{Sources: []string{"a.h", "k.cu"}, Symbols: []RefSymbol{{File: "a.h", Name: "A"}, {File: "a.h", Name: "B"}}}
	if got := unitGPUOwnSources(req); len(got) != 1 || got[0] != "a.h" {
		t.Errorf("a unit owning only a.h's definitions ports a.h, not k.cu: %v", got)
	}
	req.Symbols = nil
	if got := unitGPUOwnSources(req); len(got) != 2 {
		t.Errorf("no symbols: its sources, got %v", got)
	}
}

// 12/16 moonds' u05cb99e983 was told iluvatar0-3, CUDA_VISIBLE_DEVICES and "the compilers are in
// /usr/local/corex/bin" and wrote a __global__ kernel into a C++ project with no GPU code
func TestUnitPromptTellsGPUFactsOnlyToGPUWork(t *testing.T) {
	old := toolchainDirs
	t.Cleanup(func() { toolchainDirs = old })
	toolchainDirs = []string{"/opt/tc/bin"}
	hw := HWFacts{GPUMeasured: true, GPUs: "0,1,2,3", GPUVendor: "iluvatar", Toolchain: []string{"/opt/tc/bin/nvcc"}}.Render()
	newRun := func(checkout string) (*devRun, DevPlanNode) {
		r := &devRun{pid: 1, repo: "o/r", devRepo: "o/d", branch: "b", task: "t", gpuAll: "0,1,2,3", hwInfo: hw}
		plan := newDevPlan("o/r", "s", []DevModule{{Name: "A.lean", Hash: "h", Bytes: 10}}, [][]string{{"A.lean"}}, "p")
		r.plan = plan
		u := plan.Leaves()[0]
		r.checkouts = map[string]string{u.ID: checkout}
		return r, u
	}
	gpuWords := []string{"[HARDWARE]", "iluvatar", "/opt/tc/bin", "CUDA_VISIBLE_DEVICES", "EINSTEINOS_GPUS", "GPUs:", "the compilers are in"}

	r, u := newRun(writeTree(t, map[string]string{"CMakeLists.txt": moondsCMakeLists, "include/moonds/agent/agent.h": moondsAgentH}))
	p := r.unitPrompt(u, 0, 1, 1, DevFailure{}, "b")
	for _, w := range gpuWords {
		if strings.Contains(p, w) {
			t.Errorf("work with no GPU code is told %q", w)
		}
	}
	for _, w := range []string{"build: ", "test: ", "the kernel runs both on the real machine; their exit codes are compile= and smoke=.\nLAYER 2"} {
		if !strings.Contains(p, w) {
			t.Errorf("the unit instruction lost %q", w)
		}
	}
	if strings.Contains(p, "%!") {
		t.Errorf("format damage in the prompt")
	}
	// a fix attempt is built by the same function
	if p := r.unitPrompt(u, 0, 1, 2, DevFailure{Kind: "review_fail", Text: "x", BaseRef: "b"}, "b"); strings.Contains(p, "[HARDWARE]") || strings.Contains(p, "CUDA_VISIBLE_DEVICES") {
		t.Errorf("a fix attempt of work with no GPU code is told the GPUs")
	}

	r, u = newRun(writeTree(t, map[string]string{"CMakeLists.txt": "project(b LANGUAGES CXX CUDA)\n", "src/k.cu": ""}))
	p = r.unitPrompt(u, 0, 1, 1, DevFailure{}, "b")
	for _, w := range []string{"[HARDWARE]\n" + hwFactsHeader, "GPUs: 0,1,2,3; usable: ", "set to the usable GPUs; their exit codes", "the compilers are in /opt/tc/bin on this machine.\nLAYER 2"} {
		if !strings.Contains(p, w) {
			t.Errorf("GPU work is not told %q", w)
		}
	}
	if strings.Contains(p, "%!") {
		t.Errorf("format damage in the prompt")
	}
}
