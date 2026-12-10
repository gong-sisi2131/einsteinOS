package kernel

import (
	"strings"
	"testing"
)

// 11/26 the integration conversation rewrote rms_norm_weighted_kernel, pcd027bc02f's port, to sum
// in double, and eight verifications failed with nothing saying that a definition another unit
// ported differed from what that unit verified — a kernel then, any function of any source now
func TestADefinitionAnotherUnitPortedThatChangedIsSaid(t *testing.T) {
	mirror := t.TempDir()
	branchCU := "__global__ void rms_norm_weighted_kernel(float* x) {\n    float acc = 0.f;\n    if (x) { acc += 1; }\n}\n__global__ void silu_kernel(float* x) { }\n"
	nowCU := "__global__ void rms_norm_weighted_kernel(float* x) {\n    double acc = 0.0;\n    if (x) { acc += 1; }\n}\n__global__ void silu_kernel(float* x) { }\n"
	// 12/08 a DDS port: a C++ function another unit ported, changed
	branchCPP := "namespace dds {\nint DiscoveryServer::match(const Guid& g) const {\n    return table_.count(g);\n}\nvoid DiscoveryServer::drop(const Guid& g) { table_.erase(g); }\n}\n"
	nowCPP := "namespace dds {\nint DiscoveryServer::match(const Guid& g) const {\n    return 1;\n}\nvoid DiscoveryServer::drop(const Guid& g) { table_.erase(g); }\n}\n"
	putTree(t, mirror, map[string]string{
		".einsteinOS/port/pcd027bc02f.tsv": "src/kernels/cuda/elementwise.cu\trms_norm_kernel\tsrc/kernels/gpu/ew_ops.cu\trms_norm_weighted_kernel\n" +
			"src/kernels/cuda/elementwise.cu\tsilu_kernel\tsrc/kernels/gpu/ew_ops.cu\tsilu_kernel\n",
		".einsteinOS/port/u0ds.tsv": "src/cpp/rtps/DiscoveryServer.cpp\tDiscoveryServer::match\tsrc/ds/server.cpp\tDiscoveryServer::match\n" +
			"src/cpp/rtps/DiscoveryServer.cpp\tDiscoveryServer::drop\tsrc/ds/server.cpp\tDiscoveryServer::drop\n",
		".einsteinOS/port/uint.tsv": "src/cpp/x.cpp\tx\tsrc/ds/server.cpp\tDiscoveryServer::drop\n",
		"src/kernels/gpu/ew_ops.cu": nowCU,
		"src/ds/server.cpp":         nowCPP,
	})
	got := portedDefinitionsChanged(mirror, "uint", func(f string) ([]byte, bool) {
		switch f {
		case "src/kernels/gpu/ew_ops.cu":
			return []byte(branchCU), true
		case "src/ds/server.cpp":
			return []byte(branchCPP), true
		}
		return nil, false
	})
	if strings.Join(got, "|") != "src/ds/server.cpp match|src/kernels/gpu/ew_ops.cu rms_norm_weighted_kernel" {
		t.Fatalf("got %q", got)
	}
	if s := portedChangedText(got); !strings.Contains(s, "2 definition(s) another unit's port map writes are defined otherwise than on that branch") {
		t.Fatal(s)
	}
	if portedChangedText(nil) != "" {
		t.Fatal("none and something said")
	}
	if definitionText(branchCPP, "match") != "match(const Guid& g) const {\n    return table_.count(g);\n}" {
		t.Fatalf("%q", definitionText(branchCPP, "match"))
	}
}
