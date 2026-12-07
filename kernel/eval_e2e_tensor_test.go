package kernel

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 12/07 09:09:08 build/gen_run12 stopped on its own check of model.language_model.norm.weight
// ("the (1+w) fold would double the scale") and no text said how the model's implementation uses
// that tensor: the run's failure is given the module it is a parameter of and its class's source.
func TestAFailedRunNamingATensorIsGivenWhereTheImplementationUsesIt(t *testing.T) {
	dir := t.TempDir()
	idx, _ := json.Marshal(map[string]any{"weight_map": map[string]string{
		"model.language_model.norm.weight":              "a.safetensors",
		"model.language_model.layers.0.mlp.gate.weight": "a.safetensors",
		"lm_head.weight": "b.safetensors",
	}})
	os.WriteFile(filepath.Join(dir, "model.safetensors.index.json"), idx, 0o644)
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"architectures":["Qwen3_5MoeForCausalLM"]}`), 0o644)
	out := "pcie_num: 128/256\nerror: load_model: model.language_model.norm.weight: stored values have mean 1.627906, centred near 1, not 0; the (1+w) fold would double the scale\ne2e: gen_run12 model decode FAILED (exit=1)"
	oldEnv, oldBuilt, oldRun := judgeEnvForFn, judgeBuiltEnvFn, e2eTensorRun
	defer func() { judgeEnvForFn, judgeBuiltEnvFn, e2eTensorRun = oldEnv, oldBuilt, oldRun }()
	judgeEnvForFn = func(string, string) (string, string, error) {
		t.Fatal("the judge environment was built to look up a tensor")
		return "", "", nil
	}
	// 12/07 10:57:57 the lookup built the environment and waited 18 minutes on its wheels: with
	// none built, it says so at once, and is tried again later
	judgeBuiltEnvFn = func(string) (string, string) { return "", "" }
	if got := e2eTensorSourceText(out, dir); !strings.Contains(got, "no judge environment that loads the model's class is built on this machine yet") {
		t.Fatalf("no environment built: %q", got)
	}
	judgeBuiltEnvFn = func(string) (string, string) { return "/judge/bin/python", "transformers 5.20.2 torch 2.14.1+cpu" }
	var spec map[string]any
	e2eTensorRun = func(python, script, specPath string) (string, error) {
		b, _ := os.ReadFile(specPath)
		json.Unmarshal(b, &spec)
		return `{"class": "Qwen3_5MoeForCausalLM", "tensors": [{"tensor": "model.language_model.norm.weight", "module": "model.norm", "class": "Qwen3_5MoeRMSNorm", "file": "/judge/modeling_qwen3_5_moe.py", "line": 40, "source": "class Qwen3_5MoeRMSNorm(nn.Module):\n    def forward(self, x):\n        return self._norm(x.float()) * (1.0 + self.weight.float())\n"}]}`, nil
	}
	got := e2eTensorSourceText(out, dir)
	for _, w := range []string{
		"[WHERE THE MODEL'S IMPLEMENTATION USES THE TENSOR(S) THE RUN'S OUTPUT NAMES — measured from Qwen3_5MoeForCausalLM, built without its weights in /judge/bin/python (transformers 5.20.2 torch 2.14.1+cpu)]",
		"model.language_model.norm.weight is a parameter of the module model.norm, class Qwen3_5MoeRMSNorm (/judge/modeling_qwen3_5_moe.py:40):",
		"(1.0 + self.weight.float())",
	} {
		if !strings.Contains(got, w) {
			t.Fatalf("missing %q in %q", w, got)
		}
	}
	if ts, _ := spec["tensors"].([]any); len(ts) != 1 || ts[0] != "model.language_model.norm.weight" || spec["arch"] != "Qwen3_5MoeForCausalLM" {
		t.Fatalf("spec %v", spec)
	}
	// an output naming no tensor of the model is given nothing
	if got := e2eTensorSourceText("error: load_model: model.norm: no such file", dir); got != "" {
		t.Fatalf("%q", got)
	}
}

func TestTheTensorsAnOutputNamesAreWholeNamesInTheirOrder(t *testing.T) {
	names := []string{"lm_head.weight", "model.norm.weight", "model.layers.1.norm.weight"}
	got := e2eNamedTensors("x model.layers.1.norm.weight: bad; then lm_head.weight. and model.norm.weights", names)
	if strings.Join(got, " ") != "model.layers.1.norm.weight lm_head.weight" {
		t.Fatalf("%v", got)
	}
}

func TestTheTensorNamesOfASafetensorsFileAreReadFromItsHeader(t *testing.T) {
	dir := t.TempDir()
	head := []byte(`{"__metadata__":{"format":"pt"},"model.norm.weight":{"dtype":"BF16","shape":[2],"data_offsets":[0,4]}}`)
	var b []byte
	b = binary.LittleEndian.AppendUint64(b, uint64(len(head)))
	b = append(append(b, head...), 0, 0, 0, 0)
	os.WriteFile(filepath.Join(dir, "model.safetensors"), b, 0o644)
	if got := modelTensorNames(dir); strings.Join(got, " ") != "model.norm.weight" {
		t.Fatalf("%v", got)
	}
}
