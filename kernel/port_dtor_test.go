package kernel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 12/16 moonds' uf85c58a5ba: a destructor defined with its body is a definition
func TestADestructorDefinedWithItsBodyIsDefined(t *testing.T) {
	ws, id := t.TempDir(), "uf85c58a5ba"
	put := func(f, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(ws, f)), 0o755)
		os.WriteFile(filepath.Join(ws, f), []byte(s), 0o644)
	}
	put("include/moonds/CDRMessageCreator.h", "class CDRMessageCreator {\n public:\n  ~CDRMessageCreator();\n};\n"+
		"class Inline {\n public:\n  ~Inline() { reset(); }\n};\n")
	put("src/cpp/CDRMessageCreator.cpp", "#include \"moonds/CDRMessageCreator.h\"\nnamespace m {\nCDRMessageCreator::~CDRMessageCreator() {\n  release();\n}\n}\n")
	ref := []RefSymbol{{File: "src/cpp/CDRMessageCreator.cpp", Kind: "func", Name: "CDRMessageCreator::~CDRMessageCreator"}}
	row := func(file, name string) {
		put(PortMapPath(id), "src/cpp/CDRMessageCreator.cpp\tCDRMessageCreator::~CDRMessageCreator\t"+file+"\t"+name+"\n")
	}
	row("src/cpp/CDRMessageCreator.cpp", "CDRMessageCreator::~CDRMessageCreator")
	if miss := portMissing(ws, id, ref); len(miss) != 0 {
		t.Errorf("the destructor defined with its body in the .cpp: %v", miss)
	}
	row("include/moonds/CDRMessageCreator.h", "CDRMessageCreator::~CDRMessageCreator")
	if miss := portMissing(ws, id, ref); len(miss) != 1 || !(strings.Contains(miss[0], "only declared there") || strings.Contains(miss[0], "not defined in that file")) {
		t.Errorf("the header only declares it, and does not pass: %v", miss)
	}
	ref2 := []RefSymbol{{File: "src/cpp/CDRMessageCreator.cpp", Kind: "func", Name: "Inline::~Inline"}}
	put(PortMapPath(id), "src/cpp/CDRMessageCreator.cpp\tInline::~Inline\tinclude/moonds/CDRMessageCreator.h\tInline::~Inline\n")
	if miss := portMissing(ws, id, ref2); len(miss) != 0 {
		t.Errorf("a destructor defined in its class body: %v", miss)
	}
	// a name's left edge is what it was for a name beginning with a letter
	if definesWithBody("void xfoo() {}\n", "foo") || !definesWithBody("void foo() {}\n", "foo") || !definesWithBody("foo() {}\n", "foo") {
		t.Error("a plain name's boundary changed")
	}
}
