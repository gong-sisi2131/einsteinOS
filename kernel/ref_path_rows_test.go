package kernel

import (
	"strings"
	"testing"
)

// 12/14 08:57:17 kernel_unported held src/kernels/cuda/moe_expert.cu (expert_gate_up_kernel), a file
// the attention part wrote at 08:42:30 at the path of a reference file other units port from.
func TestAHeldFileAtAReferencePathIsSaidWithTheRowsPortingFromIt(t *testing.T) {
	ws := t.TempDir()
	putTree(t, ws, map[string]string{
		".einsteinOS/port/pcd027bc02f.tsv": "src/kernels/cuda/moe_expert.cu\tmoe_gate_up_kernel\tsrc/kernels/gpu/moe_expert.cu\tmoe_gate_up_kernel\n" +
			"src/kernels/cuda/moe_expert.cu\tmoe_down_kernel\tsrc/kernels/gpu/moe_expert.cu\tmoe_down_kernel\n" +
			"missing:model.norm.weight\t-\tsrc/x.cu\tx\n",
		".einsteinOS/port/uintegration6801c77ff6f7.tsv": "src/kernels/cuda/moe_expert.cu\texpert_gate_up_kernel\tsrc/kernels/gpu/moe_expert.cu\texpert_gate_up_kernel\n",
	})
	rows := otherRefFileRows(ws, "uintegration6801c77ff6f7")
	if len(rows["src/kernels/cuda/moe_expert.cu"]) != 2 || len(rows) != 1 {
		t.Fatalf("%v", rows)
	}
	held := map[string][]string{"src/kernels/cuda/moe_expert.cu": {"expert_gate_up_kernel"}, "src/kernels/gpu/moe_expert.cu": {"expert_gate_up_kernel"}}
	got := refPathRowsText(rows, held, []string{"src/kernels/cuda/moe_expert.cu", "src/kernels/gpu/moe_expert.cu"})
	want := "\nsrc/kernels/cuda/moe_expert.cu is at the path of a reference file: 2 row(s) of other units' port maps port from it (pcd027bc02f moe_down_kernel → src/kernels/gpu/moe_expert.cu moe_down_kernel; pcd027bc02f moe_gate_up_kernel → src/kernels/gpu/moe_expert.cu moe_gate_up_kernel); of the kernels held in the port's file there, none is a reference kernel those rows name"
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	held["src/kernels/cuda/moe_expert.cu"] = []string{"moe_down_kernel"}
	if got := refPathRowsText(rows, held, []string{"src/kernels/cuda/moe_expert.cu"}); !strings.HasSuffix(got, "moe_down_kernel are reference kernels those rows name") {
		t.Fatalf("%q", got)
	}
}
