package kernel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 12/15 moonds' u8109caaa85: a Go const group ported to a C++ enum is defined there
func TestAGoConstGroupPortedToACppEnumIsDefined(t *testing.T) {
	ws, id := t.TempDir(), "u8109caaa85"
	os.MkdirAll(filepath.Join(ws, "include/moonds/agent"), 0o755)
	os.MkdirAll(filepath.Join(ws, "src/agent"), 0o755)
	os.WriteFile(filepath.Join(ws, "include/moonds/agent/agent.h"), []byte(`#pragma once
namespace moonds { namespace agent {
enum class StreamingMode : int { None = 0, SSE = 1, Bidi /* bidirectional */ = 2 };
enum Legacy { LegacyA, LegacyB = (1 << 2) };
std::string NewInvocationID();
} }
`), 0o644)
	os.WriteFile(filepath.Join(ws, "src/agent/agent.cc"), []byte("#include \"moonds/agent/agent.h\"\nnamespace moonds { namespace agent {\nstd::string NewInvocationID() { return \"x\"; }\n} }\n"), 0o644)
	os.MkdirAll(filepath.Dir(filepath.Join(ws, PortMapPath(id))), 0o755)
	os.WriteFile(filepath.Join(ws, PortMapPath(id)), []byte(
		"agent/agent.go\tStreamingModeNone\tinclude/moonds/agent/agent.h\tStreamingMode::None\n"+
			"agent/agent.go\tStreamingModeSSE\tinclude/moonds/agent/agent.h\tStreamingMode::SSE\n"+
			"agent/agent.go\tStreamingModeBidi\tinclude/moonds/agent/agent.h\tStreamingMode::Bidi\n"+
			"agent/agent.go\tLegacyB\tinclude/moonds/agent/agent.h\tLegacyB\n"+
			"agent/agent.go\tNewInvocationID\tsrc/agent/agent.cc\tNewInvocationID\n"+
			"agent/agent.go\tStreamingModeOther\tinclude/moonds/agent/agent.h\tStreamingMode::Other\n"), 0o644)
	syms := []RefSymbol{
		{File: "agent/agent.go", Kind: "const", Name: "StreamingModeNone"}, {File: "agent/agent.go", Kind: "const", Name: "StreamingModeSSE"},
		{File: "agent/agent.go", Kind: "const", Name: "StreamingModeBidi"}, {File: "agent/agent.go", Kind: "const", Name: "LegacyB"},
		{File: "agent/agent.go", Kind: "func", Name: "NewInvocationID"}, {File: "agent/agent.go", Kind: "const", Name: "StreamingModeOther"},
	}
	miss := portMissing(ws, id, syms)
	if len(miss) != 1 || !strings.Contains(miss[0], "StreamingModeOther") {
		t.Errorf("only the enumerator the enum lacks fails; got:\n%s", strings.Join(miss, "\n"))
	}
	// a function's row to the header that only declares it: said as a function's, with no GPU word
	os.WriteFile(filepath.Join(ws, PortMapPath(id)), []byte("agent/agent.go\tNewInvocationID\tinclude/moonds/agent/agent.h\tNewInvocationID\n"), 0o644)
	miss = portMissing(ws, id, []RefSymbol{{File: "agent/agent.go", Kind: "func", Name: "NewInvocationID"}})
	if len(miss) != 1 || strings.Contains(miss[0], "__global__") || strings.Contains(miss[0], "kernel") || !strings.Contains(miss[0], "with its body") {
		t.Errorf("a declared-only function: %v", miss)
	}
}

// what a C++ reference must have ported is measured as before: no enumerators
func TestAReferencesEnumeratorsAreNotRowsToPort(t *testing.T) {
	for _, s := range SymbolsOf("rtps/common/Types.h", "enum class Kind { A, B, C };\nenum Old { X, Y };\n") {
		if strings.Contains(s.Name, "::") || s.Name == "A" || s.Name == "X" {
			t.Errorf("a reference's enumerator %q is measured as a definition to port", s.Name)
		}
	}
	if got := cEnumeratorsOf("t.h", "enum class Kind { A, B = f(1, 2), C };\nenum { Anon };\n"); strings.Join(got, ",") != "Kind::A,Kind::B,Kind::C,Anon" {
		t.Errorf("enumerators: %v", got)
	}
}
