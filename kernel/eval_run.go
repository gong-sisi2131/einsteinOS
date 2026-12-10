package kernel

// eval_run.go — a repository's own benchmarks run on this machine, by the kernel.
//
// The reference at the commit being integrated is checked out from its bare clone, built by
// its own recipe (ref_recipe.go), and its benchmarks are run as it declares them. The kernel
// only executes and reads (eval_metrics.go): what was built, what ran, and the numbers printed.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// EvalBenchRun is one benchmark's run.
type EvalBenchRun struct {
	Bench   EvalBench `json:"bench"`
	Exit    int       `json:"exit"`
	Metrics []Metric  `json:"metrics"`
	Tail    string    `json:"tail"`
	// MachineChanged: files and directories of this machine's Python package directories the
	// run changed (machine_changes.go)
	MachineChanged []string `json:"machine_changed,omitempty"`
	// Started: when the run started — a weight file written since is the run's own
	// conversion of the model (e2eModelGate)
	Started time.Time `json:"started,omitempty"`
}

// EvalRun is a repository at one commit, built and benchmarked here.
type EvalRun struct {
	Repo      string         `json:"repo"`
	SHA       string         `json:"sha"`
	BuildExit int            `json:"build_exit"`
	BuildTail string         `json:"build_tail"`
	Benches   []EvalBenchRun `json:"benches"`
	Err       string         `json:"err,omitempty"` // why nothing was run
}

// Metrics: every metric of every benchmark that exited 0.
func (r EvalRun) Metrics() []Metric {
	var out []Metric
	for _, b := range r.Benches {
		if b.Exit == 0 {
			out = append(out, b.Metrics...)
		}
	}
	return out
}

var evalBuildTimeout, evalBenchTimeout = 60 * time.Minute, 20 * time.Minute

// evalPrefetchFn fetches the blobs of a commit a blobless clone lacks (a variable for tests)
var evalPrefetchFn = prefetchCommitBlobs

// evalRunRepo checks out bare at sha into a fresh directory, builds it and runs benches.
func evalRunRepo(repo, bare, sha string, benches []EvalBench) EvalRun {
	run := EvalRun{Repo: repo, SHA: sha, BuildExit: -1}
	dir, err := os.MkdirTemp("", "einsteinos_eval_")
	if err != nil {
		run.Err = err.Error()
		return run
	}
	defer os.RemoveAll(dir)
	// built as the reference's tests are, by its own recipe (ref_tests.go): 12/08 Fast-DDS
	// built with no more than -DCMAKE_BUILD_TYPE=Release had none of foonathan_memory and
	// Fast-CDR, which its recipe builds it against
	b := buildRefByRecipe(repo, bare, sha, measureRefRecipeIn(bare, repo, sha), dir)
	run.BuildExit, run.BuildTail, run.Err = b.Exit, tailText(b.Err, 1500), b.Err
	if b.Err != "" {
		return run
	}
	src, build := b.Src, b.Build
	for _, b := range benches {
		br := EvalBenchRun{Bench: b, Exit: -1}
		cmd := evalBenchCommand(src, build, b)
		if cmd == "" {
			br.Tail = "not built: no executable " + b.Name + " in the build"
		} else {
			code, out, _, err := runWatched(cmd, src, evalBenchTimeout)
			br.Exit, br.Metrics, br.Tail = code, metricsIn(out), tailText(out, 1500)
			if err != nil {
				br.Tail = err.Error()
			}
		}
		run.Benches = append(run.Benches, br)
	}
	return run
}

// evalBenchCommand: how the repository declares b runs.
func evalBenchCommand(src, build string, b EvalBench) string {
	switch b.Kind {
	case "cmake_test":
		return fmt.Sprintf("ctest --test-dir %q -R %q -V --timeout %d 2>&1", build, "^"+regexp.QuoteMeta(b.Name)+"$", int(evalBenchTimeout.Seconds()))
	case "cmake_target":
		exe := ""
		filepath.WalkDir(build, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && d.Name() == b.Name {
				if st, e := d.Info(); e == nil && st.Mode()&0o111 != 0 {
					exe = p
				}
			}
			return nil
		})
		if exe == "" {
			return ""
		}
		return fmt.Sprintf("%q 2>&1", exe)
	case "script":
		p := filepath.Join(src, b.File)
		if strings.HasSuffix(b.File, ".py") {
			return fmt.Sprintf("python3 %q 2>&1", p)
		}
		return fmt.Sprintf("bash %q 2>&1", p)
	}
	return ""
}
