package kernel

// eval_e2e_tensor.go — a failed end-to-end run whose output names a tensor of the model is given
// where the model's implementation, the class the judge runs, uses that tensor: the module it is
// a parameter of and that module's class, its source as the installed implementation has it.
//
// 12/07 09:09:08 build/gen_run12 stopped in 2 s on its own check: "load_model:
// model.language_model.norm.weight: stored values have mean 1.627906, centred near 1, not 0;
// the (1+w) fold would double the scale". Whether the final norm multiplies by w or by 1+w is
// what the model's implementation says, and no text gave it: the runner's guess stood in its
// place, and the run generated no token.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// modelTensorNames: the names of the tensors the model at dir is made of — its index's
// weight_map, or the headers of its .safetensors files.
func modelTensorNames(dir string) []string {
	set := map[string]bool{}
	if b, err := os.ReadFile(filepath.Join(dir, "model.safetensors.index.json")); err == nil {
		var idx struct {
			WeightMap map[string]string `json:"weight_map"`
		}
		if json.Unmarshal(b, &idx) == nil {
			for n := range idx.WeightMap {
				set[n] = true
			}
		}
	}
	if len(set) == 0 {
		files, _ := filepath.Glob(filepath.Join(dir, "*.safetensors"))
		for _, f := range files {
			for _, n := range safetensorsNames(f) {
				set[n] = true
			}
		}
	}
	var out []string
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// safetensorsNames: the tensor names of a .safetensors file's header.
func safetensorsNames(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var n uint64
	if binary.Read(f, binary.LittleEndian, &n) != nil || n == 0 || n > 100<<20 {
		return nil
	}
	head := make([]byte, n)
	if _, err := io.ReadFull(f, head); err != nil {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(head, &m) != nil {
		return nil
	}
	var out []string
	for k := range m {
		if k != "__metadata__" {
			out = append(out, k)
		}
	}
	return out
}

// e2eTensorsMax: how many of the tensors an output names are looked up.
const e2eTensorsMax = 3

var tensorNameChar = regexp.MustCompile(`[A-Za-z0-9_.]`)

// e2eNamedTensors: the model's tensors the output names, as whole names, in the order the
// output first names them, at most e2eTensorsMax.
func e2eNamedTensors(out string, names []string) []string {
	type at struct {
		name string
		pos  int
	}
	var found []at
	for _, n := range names {
		for from := 0; ; {
			i := strings.Index(out[from:], n)
			if i < 0 {
				break
			}
			i += from
			end := i + len(n)
			before := i == 0 || !tensorNameChar.MatchString(out[i-1:i])
			after := end == len(out) || !tensorNameChar.MatchString(out[end:end+1]) || (out[end] == '.' && (end+1 == len(out) || !tensorNameChar.MatchString(out[end+1:end+2])))
			if before && after {
				found = append(found, at{n, i})
				break
			}
			from = i + 1
		}
	}
	sort.Slice(found, func(a, b int) bool { return found[a].pos < found[b].pos })
	var res []string
	for _, f := range found {
		if len(res) == e2eTensorsMax {
			break
		}
		res = append(res, f.name)
	}
	return res
}

// e2eTensorScript: the class config.json names, built on the meta device (no weight read), and
// for each tensor the module it is a parameter of — its path, or that path with one of its
// segments left out (a checkpoint's language_model. prefix), or the one module whose path ends
// as its does — with that module's class and the class's source.
const e2eTensorScript = `import json, sys, inspect
spec = json.load(open(sys.argv[1]))
try:
    import torch, transformers
    cfg = transformers.AutoConfig.from_pretrained(spec["model"])
    cls = getattr(transformers, spec["arch"], None)
    with torch.device("meta"):
        model = cls(cfg) if cls is not None else transformers.AutoModelForCausalLM.from_config(cfg)
except Exception as e:
    print("unavailable: %s: %s" % (type(e).__name__, e))
    sys.exit(3)
mods = dict(model.named_modules())
out = []
for t in spec["tensors"]:
    path = t.rpartition(".")[0]
    segs = path.split(".")
    cands = [path] + [".".join(segs[:i] + segs[i + 1:]) for i in range(len(segs))]
    found = next((c for c in cands if c and c in mods), None)
    if found is None and len(segs) >= 2:
        tail = [n for n in mods if n.endswith("." + ".".join(segs[-2:]))]
        if len(tail) == 1:
            found = tail[0]
    if found is None:
        out.append({"tensor": t})
        continue
    c = type(mods[found])
    rec = {"tensor": t, "module": found, "class": c.__name__}
    try:
        rec["file"] = inspect.getsourcefile(c) or ""
        rec["line"] = inspect.getsourcelines(c)[1]
        rec["source"] = inspect.getsource(c)
    except Exception as e:
        rec["source_err"] = "%s: %s" % (type(e).__name__, e)
    out.append(rec)
print(json.dumps({"class": type(model).__name__, "tensors": out}))
`

const (
	e2eTensorScriptName = "einsteinos_tensor_source.py"
	// e2eTensorSourceMax: how much of a class's source is given
	e2eTensorSourceMax = 3000
	// %[1]s the class the judge runs, %[2]s the python it ran in
	e2eTensorHeadFmt = "\n[WHERE THE MODEL'S IMPLEMENTATION USES THE TENSOR(S) THE RUN'S OUTPUT NAMES — measured from %[1]s, built without its weights in %[2]s]"
	// %[1]s the tensor, %[2]s its module, %[3]s the module's class, %[4]s file:line
	e2eTensorModuleFmt = "\n%[1]s is a parameter of the module %[2]s, class %[3]s (%[4]s):\n%[5]s"
	// %[1]s the tensor
	e2eTensorNoModuleFmt = "\n%[1]s: no module of the implementation has its path, nor that path with one segment left out"
	// %[1]s where the judge's environments are built
	e2eTensorNoEnvFmt = "no judge environment that loads the model's class is built on this machine yet (under %[1]s); the evaluation builds one when it judges the run's tokens"
	// %[1]s why
	e2eTensorUnavailableFmt = "\nthe model's implementation could not be built to say where it uses %[1]s: %[2]s"
)

var (
	// e2eTensorRun runs the script in the judge's python (a variable for tests)
	e2eTensorRun = func(python, script, spec string) (string, error) {
		return judgeRunFn(judgeEnviron(os.Environ()), python, script, spec)
	}
	e2eTensorMu    sync.Mutex
	e2eTensorCache = map[string]string{}
)

// e2eTensorSourceText: for a run that failed, where the model's implementation uses the tensors
// its output names; "" when it names none.
func e2eTensorSourceText(out, modelDir string) string {
	if modelDir == "" {
		return ""
	}
	tensors := e2eNamedTensors(out, modelTensorNames(modelDir))
	if len(tensors) == 0 {
		return ""
	}
	arch := modelArchitecture(modelDir)
	if arch == "" {
		arch = "AutoModelForCausalLM"
	}
	key := modelDir + "|" + arch + "|" + strings.Join(tensors, ",")
	e2eTensorMu.Lock()
	if t, ok := e2eTensorCache[key]; ok {
		e2eTensorMu.Unlock()
		return t
	}
	e2eTensorMu.Unlock()
	text, measured := e2eTensorSourceMeasure(modelDir, arch, tensors)
	if measured { // what could not be measured is tried again: an environment may be built since
		e2eTensorMu.Lock()
		e2eTensorCache[key] = text
		e2eTensorMu.Unlock()
	}
	return text
}

func e2eTensorSourceMeasure(modelDir, arch string, tensors []string) (string, bool) {
	named := strings.Join(tensors, ", ")
	python, versions := judgeBuiltEnvFn(arch)
	if python == "" {
		return fmt.Sprintf(e2eTensorUnavailableFmt, named, fmt.Sprintf(e2eTensorNoEnvFmt, judgeHome())), false
	}
	dir, err := os.MkdirTemp("", "einsteinos_tensor_")
	if err != nil {
		return fmt.Sprintf(e2eTensorUnavailableFmt, named, err.Error()), false
	}
	defer os.RemoveAll(dir)
	spec, _ := json.Marshal(map[string]any{"model": modelDir, "arch": arch, "tensors": tensors})
	specPath, script := filepath.Join(dir, "spec.json"), filepath.Join(dir, e2eTensorScriptName)
	os.WriteFile(specPath, spec, 0o644)
	os.WriteFile(script, []byte(e2eTensorScript), 0o644)
	out, err := e2eTensorRun(python, script, specPath)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var res struct {
		Class   string `json:"class"`
		Tensors []struct {
			Tensor    string `json:"tensor"`
			Module    string `json:"module"`
			Class     string `json:"class"`
			File      string `json:"file"`
			Line      int    `json:"line"`
			Source    string `json:"source"`
			SourceErr string `json:"source_err"`
		} `json:"tensors"`
	}
	if err != nil || json.Unmarshal([]byte(lines[len(lines)-1]), &res) != nil {
		why := tailText(strings.TrimSpace(out), 1500)
		if err != nil {
			why += " (" + err.Error() + ")"
		}
		return fmt.Sprintf(e2eTensorUnavailableFmt, named, why), false
	}
	var b strings.Builder
	fmt.Fprintf(&b, e2eTensorHeadFmt, res.Class, python+" ("+versions+")")
	for _, t := range res.Tensors {
		if t.Module == "" {
			fmt.Fprintf(&b, e2eTensorNoModuleFmt, t.Tensor)
			continue
		}
		src := t.Source
		if src == "" {
			src = t.SourceErr
		}
		fmt.Fprintf(&b, e2eTensorModuleFmt, t.Tensor, t.Module, t.Class, fmt.Sprintf("%s:%d", t.File, t.Line), truncStr(strings.TrimRight(src, "\n"), e2eTensorSourceMax))
	}
	return b.String(), true
}
