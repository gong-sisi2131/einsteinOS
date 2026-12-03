package kernel

import (
	"strings"
	"testing"
	"time"
)

// from 11/29 to 12/03 the integration unit passed compile and smoke and was held by kernel_unported
// and kernel_copied alone, and no end-to-end run was measured: while only those fail, the run is
// measured, at most once in 30 minutes, and its rate said; any other failing gate, or a failed
// compile, measures nothing
func TestTheEndToEndRunIsMeasuredWhileOnlyThePortsBookkeepingFails(t *testing.T) {
	RegisterIntegrationEval("uint", func(string, []EvalBench) (string, string) { return "", "" })
	defer UnregisterIntegrationEval("uint")
	runs := 0
	old := e2ePreviewRun
	e2ePreviewRun = func(ws, unitID string) EvalBenchRun {
		runs++
		return EvalBenchRun{Metrics: []Metric{{Label: e2eMeasuredLabel, Value: 3.5, Unit: "tok/s"}}, PromptIDs: []int{1, 2}, GeneratedIDs: []int{3, 4, 5}}
	}
	defer func() { e2ePreviewRun = old }()
	e2ePreviewMu.Lock()
	delete(e2ePreviewLast, "uint")
	e2ePreviewMu.Unlock()
	res := VerifyResult{Compile: "pass", Smoke: "pass", Gates: []string{"kernel_unported", "kernel_copied"}}
	got := e2ePreview(t.TempDir(), "uint", res)
	if !strings.Contains(got, "[THE END-TO-END RUN, MEASURED WHILE kernel_unported, kernel_copied FAIL") ||
		!strings.Contains(got, "3.5 tok/s, measured by the kernel; prompt 2 token(s), generated 3") || runs != 1 {
		t.Fatalf("%q runs=%d", got, runs)
	}
	if again := e2ePreview(t.TempDir(), "uint", res); again != "" || runs != 1 {
		t.Fatalf("measured again within 30 minutes: %q", again)
	}
	e2ePreviewMu.Lock()
	e2ePreviewLast["uint"] = time.Now().Add(-time.Hour)
	e2ePreviewMu.Unlock()
	for _, r := range []VerifyResult{
		{Compile: "pass", Smoke: "pass", Gates: []string{"kernel_unported", "port_extra"}},
		{Compile: "fail", Smoke: "skipped"},
		{Compile: "pass", Smoke: "pass"},
	} {
		if p := e2ePreview(t.TempDir(), "uint", r); p != "" {
			t.Fatalf("%+v: %q", r, p)
		}
	}
	if p := e2ePreview(t.TempDir(), "uother", res); p != "" {
		t.Fatalf("a unit with no evaluation measured: %q", p)
	}
}
