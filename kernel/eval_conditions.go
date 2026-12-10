package kernel

// eval_conditions.go — what a measurement was taken under: this machine and the reference
// commit. A number is compared only with numbers taken under the same conditions, so the
// conditions are kept with every record (eval_store.go).

import (
	"os"
	"runtime"
	"strconv"
	"strings"
)

// EvalConditions: the machine and the reference commit a record's numbers were taken on.
type EvalConditions struct {
	Host       string `json:"host"`
	OS         string `json:"os"` // os-release PRETTY_NAME, or Go's GOOS
	CPUs       int    `json:"cpus"`
	HostMemKiB int64  `json:"host_mem_kib"`
	RefRepo    string `json:"ref_repo"`
	RefSHA     string `json:"ref_sha"`
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// measureEvalConditions measures this machine.
func measureEvalConditions(repo, sha string) EvalConditions {
	c := EvalConditions{OS: runtime.GOOS, CPUs: runtime.NumCPU(), HostMemKiB: hostMemKiB(), RefRepo: repo, RefSHA: sha}
	c.Host, _ = os.Hostname()
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
				c.OS = strings.Trim(v, `"`)
			}
		}
	}
	return c
}

func hostMemKiB() int64 {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "MemTotal:") {
			if f := strings.Fields(l); len(f) >= 2 {
				n, _ := strconv.ParseInt(f[1], 10, 64)
				return n
			}
		}
	}
	return 0
}
