package kernel

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// 12/09 two pods of one machine: product_uuid the same, each 4 of its 8 BI-V100, one four on NUMA
// node 1 and one on node 2 — the conditions are read from /sys and /proc, not from the hostname
func TestTheConditionsAreTheMachineTheCPUsAndTheDevices(t *testing.T) {
	root := t.TempDir()
	put := func(rel, s string) {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o644)
	}
	put("sys/class/dmi/id/product_uuid", "1b9c65d6-d7f1-11f0-01cc-f9c711f31a8c\n")
	put("proc/self/status", "Name:\tx\nCpus_allowed_list:\t16-31,80-95\n")
	put("sys/devices/system/node/node0/cpulist", "0-15,64-79\n")
	put("sys/devices/system/node/node1/cpulist", "16-31,80-95\n")
	put("sys/devices/system/node/node2/cpulist", "32-47,96-111\n")
	for _, d := range []struct{ addr, class, numa string }{{"0000:4b:00.0", "0x030200", "1"}, {"0000:9b:00.0", "0x030200", "2"}, {"0000:00:1f.0", "0x060100", "0"}} {
		dir := "sys/bus/pci/devices/" + d.addr + "/"
		put(dir+"class", d.class+"\n")
		put(dir+"vendor", "0x1e3e\n")
		put(dir+"device", "0x0002\n")
		put(dir+"numa_node", d.numa+"\n")
		put(dir+"current_link_speed", "16.0 GT/s PCIe\n")
		put(dir+"current_link_width", "16\n")
	}
	old := evalSysRoot
	defer func() { evalSysRoot = old }()
	evalSysRoot = root
	c := measureEvalConditions("o/r", "abc")
	if c.Machine != "1b9c65d6-d7f1-11f0-01cc-f9c711f31a8c" || c.CPUsAllowed != "16-31,80-95" || !reflect.DeepEqual(c.NUMANodes, []int{1}) {
		t.Fatalf("%+v", c)
	}
	if len(c.Devices) != 2 || c.Devices[0].Addr != "0000:4b:00.0" || c.Devices[1].NUMA != 2 || c.Devices[0].Link != "16.0 GT/s PCIe x16" {
		t.Fatalf("devices %+v", c.Devices)
	}
	// the same benchmark on other CPUs is not set against these numbers
	other := c
	other.CPUsAllowed = "16-47"
	if same, why := sameConditions(c, other); same || !strings.Contains(why, "CPUs 16-47 → 16-31,80-95") {
		t.Fatalf("%v %q", same, why)
	}
	if same, _ := sameConditions(c, c); !same {
		t.Fatal("the same conditions")
	}
}

// the integration before, measured under other conditions, is not set against this one
func TestThePreviousIntegrationUnderOtherConditionsIsNotCompared(t *testing.T) {
	id := func(s string) string { return s }
	rec := EvalRecord{RefSHA: "e5509707730d31f9", Dev: evalRunOf(Metric{"throughput", 5430, "Mbit/s", "higher"}),
		Conditions: EvalConditions{Machine: "m", CPUsAllowed: "16-31,32-47"}}
	prev := &EvalRecord{RefSHA: "6801c77ff6f7a1e0", Dev: evalRunOf(Metric{"throughput", 6500, "Mbit/s", "higher"}),
		Conditions: EvalConditions{Machine: "m", CPUsAllowed: "16-31,80-95"}}
	if k, _, done := evalGateCompared(rec, prev, id); k != "" || len(done) != 0 {
		t.Fatalf("set against numbers of other CPUs: %q %+v", k, done)
	}
	prev.Conditions = rec.Conditions
	if k, _, _ := evalGateCompared(rec, prev, id); k != "integration_regressed" {
		t.Fatalf("under the same conditions: %q", k)
	}
}
