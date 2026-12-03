package kernel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 12/03 04:45 to 05:10 four compiles failed on seven static constexpr names src/core/weights.cpp of
// the parked tree defined twice, word for word, and no conversation took one out: each second
// identical line is taken out at the attempt's start; a second definition that differs, or one in
// another namespace, or a function's local, is left for the compiler to name
func TestRepeatedFileScopeDefinitionsAreTakenOut(t *testing.T) {
	dir := t.TempDir()
	src := "namespace baloon {\n" +
		"/* a\n   comment */\n" +
		"[[maybe_unused]] static constexpr const char* _pkc_wl_gdn_a_log = \"linear_attn.A_log\";\n" +
		"static constexpr int kN = 1;\n" +
		"int f() {\n  int n = 0;\n  return n;\n}\n" +
		"// ADD-ONLY: weight_loader\n" +
		"[[maybe_unused]] static constexpr const char* _pkc_wl_gdn_a_log = \"linear_attn.A_log\";\n" +
		"static constexpr int kN = 2;\n" +
		"int g() {\n  int n = 0;\n  return n;\n}\n" +
		"}  // namespace baloon\n" +
		"namespace other {\nstatic constexpr const char* _pkc_wl_gdn_a_log = \"linear_attn.A_log\";\n}\n"
	putTree(t, dir, map[string]string{"src/core/weights.cpp": src, "README.md": src})
	got := dropRepeatedDefinitions(dir)
	if len(got) != 1 || got[0] != "src/core/weights.cpp (baloon::_pkc_wl_gdn_a_log)" {
		t.Fatalf("%q", got)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "src/core/weights.cpp"))
	want := strings.Replace(src, "// ADD-ONLY: weight_loader\n[[maybe_unused]] static constexpr const char* _pkc_wl_gdn_a_log = \"linear_attn.A_log\";\n", "// ADD-ONLY: weight_loader\n", 1)
	if string(b) != want {
		t.Fatalf("%s", b)
	}
	if r, _ := os.ReadFile(filepath.Join(dir, "README.md")); string(r) != src {
		t.Fatalf("a file not C++ changed")
	}
	if again := dropRepeatedDefinitions(dir); len(again) != 0 {
		t.Fatalf("again: %q", again)
	}
}
