package kernel

// eval_conditions.go — what a measurement was taken under: this machine and the reference
// commit. A number is compared only with numbers taken under the same conditions, so the
// conditions are kept with every record (eval_store.go).
//
// 12/09 two pods of one machine (product_uuid 1b9c65d6-…, 4 of its 8 BI-V100 each, the two
// fours on NUMA nodes 1 and 2) measured Fast-DDS's throughput with the same arguments: 6.50
// Gbit/s with both processes on node 1's CPUs, 5.43 with one on each node. Where a process ran
// is a condition of its number as much as the machine is; the pod's hostname is not the machine.

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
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
	// Machine: the machine's product_uuid — a container's hostname is its own, not the machine's
	Machine string `json:"machine,omitempty"`
	// CPUsAllowed: the CPUs this process may run on (and its children: the benchmarks), and the
	// NUMA nodes they are on
	CPUsAllowed string   `json:"cpus_allowed,omitempty"`
	NUMANodes   []int    `json:"numa_nodes,omitempty"`
	Devices     []Device `json:"devices,omitempty"`
}

// Device: an accelerator of the machine's PCI bus (display or processing class), where it is.
type Device struct {
	Addr   string `json:"addr"`
	Vendor string `json:"vendor"`
	Model  string `json:"device"`
	NUMA   int    `json:"numa"`
	Link   string `json:"link,omitempty"` // "16.0 GT/s PCIe x16" as it runs now
}

// evalSysRoot: where /sys and /proc are read from (a variable for tests)
var evalSysRoot = "/"

// sameConditions: two records' numbers were taken on the same machine, on the same CPUs, with
// the same devices — what a number of one may be set against a number of the other under.
func sameConditions(a, b EvalConditions) (bool, string) {
	switch {
	case a.Machine != b.Machine:
		return false, "machine " + orNone(b.Machine) + " → " + orNone(a.Machine)
	case a.CPUsAllowed != b.CPUsAllowed:
		return false, "CPUs " + orNone(b.CPUsAllowed) + " → " + orNone(a.CPUsAllowed)
	case devicesText(a.Devices) != devicesText(b.Devices):
		return false, "devices " + orNone(devicesText(b.Devices)) + " → " + orNone(devicesText(a.Devices))
	}
	return true, ""
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func devicesText(ds []Device) string {
	var parts []string
	for _, d := range ds {
		parts = append(parts, d.Addr+" "+d.Vendor+":"+d.Model+" numa "+strconv.Itoa(d.NUMA)+" "+d.Link)
	}
	return strings.Join(parts, "; ")
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// measureEvalConditions measures this machine.
func measureEvalConditions(repo, sha string) EvalConditions {
	c := EvalConditions{OS: runtime.GOOS, CPUs: runtime.NumCPU(), HostMemKiB: hostMemKiB(), RefRepo: repo, RefSHA: sha}
	c.Host, _ = os.Hostname()
	c.Machine = readSys("sys/class/dmi/id/product_uuid")
	c.CPUsAllowed, c.NUMANodes = cpusAllowed()
	c.Devices = accelerators()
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

func readSys(rel string) string {
	b, err := os.ReadFile(filepath.Join(evalSysRoot, rel))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// cpusAllowed: this process's Cpus_allowed_list and the NUMA nodes holding any of them.
func cpusAllowed() (string, []int) {
	allowed := ""
	for _, l := range strings.Split(readSys("proc/self/status"), "\n") {
		if v, ok := strings.CutPrefix(l, "Cpus_allowed_list:"); ok {
			allowed = strings.TrimSpace(v)
		}
	}
	mine := cpuSet(allowed)
	var nodes []int
	dirs, _ := filepath.Glob(filepath.Join(evalSysRoot, "sys/devices/system/node/node[0-9]*"))
	for _, d := range dirs {
		n, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(d), "node"))
		if err != nil {
			continue
		}
		for c := range cpuSet(readSys(filepath.Join("sys/devices/system/node", filepath.Base(d), "cpulist"))) {
			if mine[c] {
				nodes = append(nodes, n)
				break
			}
		}
	}
	sort.Ints(nodes)
	return allowed, nodes
}

// cpuSet reads a CPU list: "16-31,80-95".
func cpuSet(list string) map[int]bool {
	out := map[int]bool{}
	for _, part := range strings.Split(list, ",") {
		lo, hi, rng := strings.Cut(strings.TrimSpace(part), "-")
		a, err := strconv.Atoi(lo)
		if err != nil {
			continue
		}
		b := a
		if rng {
			if b, err = strconv.Atoi(hi); err != nil {
				continue
			}
		}
		for c := a; c <= b; c++ {
			out[c] = true
		}
	}
	return out
}

// accelerators: the PCI devices of the display (0x03) and processing-accelerator (0x12) classes.
func accelerators() []Device {
	dirs, _ := filepath.Glob(filepath.Join(evalSysRoot, "sys/bus/pci/devices/*"))
	var out []Device
	for _, d := range dirs {
		rel := func(f string) string { return readSys(filepath.Join("sys/bus/pci/devices", filepath.Base(d), f)) }
		class := rel("class")
		if !strings.HasPrefix(class, "0x03") && !strings.HasPrefix(class, "0x12") {
			continue
		}
		numa, _ := strconv.Atoi(rel("numa_node"))
		link := ""
		if sp := rel("current_link_speed"); sp != "" {
			link = sp + " x" + rel("current_link_width")
		}
		out = append(out, Device{Addr: filepath.Base(d), Vendor: rel("vendor"), Model: rel("device"), NUMA: numa, Link: link})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Addr < out[j].Addr })
	return out
}
