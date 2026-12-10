package kernel

import (
	"reflect"
	"strings"
	"testing"
)

// excerpts of eProsima/Fast-DDS 2.14.x (ebca8835), the files its CI builds and tests it from
const (
	fddsWorkflow = `
      - name: Fetch Fast DDS CI dependencies
        uses: eProsima/eProsima-CI/ubuntu/vcs_import@v0
        with:
          vcs_repos_file: ${{ github.workspace }}/src/fastrtps/.github/workflows/config/fastdds_test.repos
      - name: Colcon build
        uses: eProsima/eProsima-CI/ubuntu/colcon_build@v0
        with:
          colcon_meta_file: ${{ github.workspace }}/src/fastrtps/.github/workflows/config/fastdds_build.meta ${{ github.workspace }}/src/fastrtps/.github/workflows/config/fastdds_test.meta
      - name: Colcon test
        uses: eProsima/eProsima-CI/ubuntu/colcon_test@v0
        with:
          colcon_meta_file: ${{ github.workspace }}/src/fastrtps/.github/workflows/config/fastdds_test.meta
      - name: Python build
        uses: eProsima/eProsima-CI/ubuntu/colcon_build@v0
        with:
          colcon_meta_file: ${{ github.workspace }}/src/fastrtps/.github/workflows/config/python_test.meta
`
	fddsTestMeta = `names:
    fastrtps:
        cmake-args:
            - "-DEPROSIMA_BUILD_TESTS=ON"
            - "-DSYSTEM_TESTS=ON"
        ctest-args: [
                "--repeat", "until-pass:3",
                "--timeout", "300",
                "--label-exclude", "xfail"
        ]
    googletest-distribution:
        cmake-args:
            - "-Dgtest_force_shared_crt=ON"
            - "-DBUILD_GMOCK=ON"
`
	fddsRepos = `repositories:
    foonathan_memory_vendor:
        type: git
        url: https://github.com/eProsima/foonathan_memory_vendor.git
        version: v1.3.1
    fastrtps:
        type: git
        url: https://github.com/eProsima/Fast-DDS.git
        version: 2.14.x
`
)

func TestRecipeStepFiles(t *testing.T) {
	metas, repos := recipeStepFiles(fddsWorkflow)
	// the build step before the test step and the test step; not the later python build
	if want := []string{"fastdds_build.meta", "fastdds_test.meta"}; !reflect.DeepEqual(baseNames(metas), want) {
		t.Errorf("metas = %v, want %v", metas, want)
	}
	if want := []string{"fastdds_test.repos"}; !reflect.DeepEqual(baseNames(repos), want) {
		t.Errorf("repos = %v, want %v", repos, want)
	}
	if m, r := recipeStepFiles("jobs:\n  build:\n    runs-on: ubuntu-22.04\n"); m != nil || r != nil {
		t.Errorf("a workflow with no test step names %v %v", m, r)
	}
}

func TestParseMeta(t *testing.T) {
	m := parseMeta(fddsTestMeta)
	if got := m["fastrtps"].cmake; !reflect.DeepEqual(got, []string{"-DEPROSIMA_BUILD_TESTS=ON", "-DSYSTEM_TESTS=ON"}) {
		t.Errorf("fastrtps cmake-args = %v", got)
	}
	if got := strings.Join(m["fastrtps"].ctest, " "); got != "--repeat until-pass:3 --timeout 300 --label-exclude xfail" {
		t.Errorf("fastrtps ctest-args = %q", got)
	}
	if got := m["googletest-distribution"].cmake; len(got) != 2 {
		t.Errorf("googletest cmake-args = %v", got)
	}
}

func TestParseRepos(t *testing.T) {
	got := parseRepos(fddsRepos)
	want := []RefDep{
		{Name: "foonathan_memory_vendor", URL: "https://github.com/eProsima/foonathan_memory_vendor.git", Version: "v1.3.1"},
		{Name: "fastrtps", URL: "https://github.com/eProsima/Fast-DDS.git", Version: "2.14.x"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseRepos = %+v", got)
	}
}

func TestMeasureRefRecipe(t *testing.T) {
	files := map[string]string{
		".github/workflows/reusable-ubuntu-ci.yml":    fddsWorkflow,
		".github/workflows/config/fastdds_build.meta": "names:\n    fastrtps:\n        cmake-args:\n            - \"-DCOMPILE_EXAMPLES=ON\"\n",
		".github/workflows/config/fastdds_test.meta":  fddsTestMeta,
		".github/workflows/config/fastdds_test.repos": "repositories:\n    googletest-distribution:\n        type: git\n        url: https://github.com/google/googletest.git\n        version: release-1.11.0\n",
		".github/workflows/config/python_test.meta":   "names:\n    fastrtps:\n        cmake-args:\n            - \"-DNOT_FOR_THE_TESTS=ON\"\n",
		"fastrtps.repos": fddsRepos,
		"CMakeLists.txt": "project(fastrtps)\n",
	}
	old := refGitFn
	defer func() { refGitFn = old }()
	refGitFn = func(dir string, args ...string) (string, error) {
		if args[0] == "ls-tree" {
			var names []string
			for f := range files {
				names = append(names, f)
			}
			return strings.Join(names, "\n"), nil
		}
		return files[strings.SplitN(args[1], ":", 2)[1]], nil
	}
	r := measureRefRecipe("eProsima/Fast-DDS", "ebca8835")
	if r.Package != "fastrtps" {
		t.Errorf("Package = %q, want the entry whose url is the reference", r.Package)
	}
	if got := strings.Join(r.Configure, " "); got != "-DCOMPILE_EXAMPLES=ON -DEPROSIMA_BUILD_TESTS=ON -DSYSTEM_TESTS=ON" {
		t.Errorf("Configure = %q", got)
	}
	var deps []string
	for _, d := range r.Deps {
		deps = append(deps, d.Name+"@"+d.Version)
	}
	if got := strings.Join(deps, " "); got != "foonathan_memory_vendor@v1.3.1 googletest-distribution@release-1.11.0" {
		t.Errorf("Deps = %q", got)
	}
	if r.Deps[1].Configure == nil {
		t.Errorf("googletest's own cmake-args were not given to it")
	}
	if strings.Contains(strings.Join(r.Configure, " "), "NOT_FOR_THE_TESTS") {
		t.Errorf("a meta file no test step names was read")
	}
}

func baseNames(fs []string) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f[strings.LastIndex(f, "/")+1:])
	}
	return out
}

// 12/09 on the pods BlackboxTests_DDS_PIM was 1541 cases, not the 2492 Fast-DDS's CI builds: its
// build step gives '${{ env.security-cmake-flag }} ${{ inputs.cmake-args }}' beside the meta
// files, and the flag is -DSECURITY=ON by the input's default. Excerpt of reusable-ubuntu-ci.yml.
func TestTheBuildStepsArgumentsAreResolved(t *testing.T) {
	wf := `on:
  workflow_call:
    inputs:
      cmake-args:
        description: 'CMake arguments'
        required: false
        type: string
      security:
        description: 'Enable security features'
        required: false
        type: boolean
        default: true

env:
  security-cmake-flag: ${{ inputs.security == true && '-DSECURITY=ON' || '-DSECURITY=OFF' }}
  colcon-build-default-cmake-args: '-DCMAKE_CXX_FLAGS_INIT="-Werror -Wall"'

jobs:
  test:
    steps:
      - name: Colcon build
        uses: eProsima/eProsima-CI/ubuntu/colcon_build@v0
        with:
          colcon_meta_file: ${{ github.workspace }}/src/fastrtps/.github/workflows/config/fastdds_build.meta ${{ github.workspace }}/src/fastrtps/.github/workflows/config/fastdds_test.meta
          cmake_args: '${{ env.security-cmake-flag }} ${{ inputs.cmake-args }}'
          cmake_args_default: '${{ env.colcon-build-default-cmake-args }}'
          cmake_build_type: ${{ matrix.cmake-build-type }}

      - name: Colcon test
        uses: eProsima/eProsima-CI/ubuntu/colcon_test@v0
        with:
          colcon_meta_file: ${{ github.workspace }}/src/fastrtps/.github/workflows/config/fastdds_test.meta
`
	_, _, ca := recipeStep(wf)
	got, un := resolveWorkflowExprs(ca, workflowInputDefaults(wf), workflowEnv(wf))
	if got != "-DSECURITY=ON" || len(un) != 0 {
		t.Fatalf("resolved %q, unresolved %v", got, un)
	}
	if strings.Contains(got, "Werror") {
		t.Fatalf("the CI's warning policy was taken: %q", got)
	}
	// an input declared with no default is empty; an expression of the run (matrix, github) is
	// named, not guessed
	got, un = resolveWorkflowExprs("${{ matrix.flag }} -DX=1 ${{ inputs.cmake-args }}", workflowInputDefaults(wf), workflowEnv(wf))
	if got != "-DX=1" || len(un) != 1 || un[0] != "matrix.flag" {
		t.Fatalf("resolved %q, unresolved %v", got, un)
	}
	in := map[string]string{"security": "false"}
	if got, _ := resolveWorkflowExprs("${{ env.security-cmake-flag }}", in, workflowEnv(wf)); got != "-DSECURITY=OFF" {
		t.Fatalf("security false: %q", got)
	}
}
