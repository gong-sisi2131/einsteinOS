package kernel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// the StreamingMode part of include/moonds/agent/agent.h on
// einsteinOS/dev-613c5d1ead-wip-u05cb99e983 (12/16 08:29), as u05cb99e983's fix wrote it
const wipStreamingModeH = `#pragma once
#include <string>
#include <string_view>
namespace moonds {
namespace agent {
class StreamingMode {
 public:
  StreamingMode() = default;
  StreamingMode(const char* s) : s_(s ? s : "") {}  // NOLINT(runtime/explicit)
  explicit StreamingMode(std::string s) : s_(std::move(s)) {}
  explicit StreamingMode(std::string_view sv) : s_(sv) {}
  const std::string& str() const noexcept { return s_; }
 private:
  std::string s_;
};

// StreamingModeNone StreamingMode = "none"  [§streaming_mode / none_val]
inline const StreamingMode StreamingModeNone{"none"};
// StreamingModeSSE StreamingMode = "sse"   [§streaming_mode / sse_val]
inline const StreamingMode StreamingModeSSE{"sse"};
// StreamingModeBidi StreamingMode = "bidi" [§streaming_mode / bidi_val]
inline const StreamingMode StreamingModeBidi{"bidi"};
}  // namespace agent
}  // namespace moonds
`

// 12/16 moonds' u05cb99e983: constants written as C++17 inline variables with a brace
// initializer are defined there
func TestBraceInitializedConstantsAreDefined(t *testing.T) {
	ws, id := t.TempDir(), "u05cb99e983"
	os.MkdirAll(filepath.Join(ws, "include/moonds/agent"), 0o755)
	os.WriteFile(filepath.Join(ws, "include/moonds/agent/agent.h"), []byte(wipStreamingModeH), 0o644)
	os.MkdirAll(filepath.Dir(filepath.Join(ws, PortMapPath(id))), 0o755)
	os.WriteFile(filepath.Join(ws, PortMapPath(id)), []byte(
		"agent/agent.go\tStreamingModeNone\tinclude/moonds/agent/agent.h\tStreamingModeNone\n"+
			"agent/agent.go\tStreamingModeSSE\tinclude/moonds/agent/agent.h\tStreamingModeSSE\n"+
			"agent/agent.go\tStreamingModeBidi\tinclude/moonds/agent/agent.h\tStreamingModeBidi\n"+
			"agent/agent.go\tStreamingMode\tinclude/moonds/agent/agent.h\tStreamingMode\n"+
			"agent/agent.go\tStreamingModeOther\tinclude/moonds/agent/agent.h\tStreamingModeOther\n"), 0o644)
	syms := []RefSymbol{
		{File: "agent/agent.go", Kind: "const", Name: "StreamingModeNone"}, {File: "agent/agent.go", Kind: "const", Name: "StreamingModeSSE"},
		{File: "agent/agent.go", Kind: "const", Name: "StreamingModeBidi"}, {File: "agent/agent.go", Kind: "type", Name: "StreamingMode"},
		{File: "agent/agent.go", Kind: "const", Name: "StreamingModeOther"},
	}
	miss := portMissing(ws, id, syms)
	if len(miss) != 1 || !strings.Contains(miss[0], "StreamingModeOther") {
		t.Errorf("only the constant the header lacks fails; got:\n%s", strings.Join(miss, "\n"))
	}
}

func TestCBraceInitVarsOf(t *testing.T) {
	src := `namespace n {
inline const StreamingMode StreamingModeNone{"none"};
const int kMax{4};
static constexpr std::array<int, 3> kSizes{1, 2, 3};
const char* const kName{"x"};
std::vector<std::string>& kRef{other};
int kTable[2]{1, 2};
struct Point { int x; };
class Engine final { int y; };
enum class Kind { A, B };
void f() { int local{1}; }
auto g = [] { return 1; };
extern "C" { int c_var{3}; }
template <typename T> struct Box { T v; };
}
`
	got := strings.Join(cBraceInitVarsOf("a.h", src), ",")
	if want := "StreamingModeNone,kMax,kSizes,kName,kRef,kTable,c_var"; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	if cBraceInitVarsOf("a.go", src) != nil || cBraceInitVarsOf("a.py", src) != nil {
		t.Errorf("only C/C++ files")
	}
}

// what a C++ reference must have ported is measured as before
func TestAReferencesBraceInitializedVariablesAreMeasuredAsBefore(t *testing.T) {
	for _, s := range SymbolsOf("rtps/common/Time_t.h", "namespace r {\nconst Time_t c_TimeZero{0, 0};\n}\n") {
		if s.Name == "c_TimeZero" {
			t.Errorf("a reference's brace-initialized variable is now measured as a definition to port")
		}
	}
}
