package kernel

import (
	"strings"
	"testing"
)

const factsTheory = "## FILE: /o/GenerateDriver.lean\n/-!\n# MODULE: generate_driver\nSOURCES: src/program/generate.cpp\nThe driver.\n-/\ndef x : Nat := 1\n" +
	"## FILE: /o/WeightLoader.lean\n/-!\n# MODULE: weight_loader\nSOURCES: src/core/weights.cpp\n-/\n" +
	"## FILE: /o/Pack.lean\n/-!\n# MODULE: canonical_quant_pack\nSOURCES: tools/ref_pack.py, tools/mtp_pack.py\n-/\n"

// 11/29 the dev stage read the reference's source for which program prints tok/s and where it
// reads the model from: a theory conversation's answer is read for modules the theory has, written
// into those modules' sections, and read back by the dev stage from the theory alone
func TestProgramFactsAreReadFromATheoryConversationAndWrittenIntoTheTheory(t *testing.T) {
	mods := theoryModules(factsTheory)
	if len(mods) != 3 || strings.Join(mods[2].Sources, " ") != "tools/ref_pack.py tools/mtp_pack.py" {
		t.Fatalf("%+v", mods)
	}
	answer := "rate: generate_driver\nrate: nosuch_module\nreads: weight_loader canonical_quant_pack\nreads: weight_loader weight_loader\n  reads: generate_driver weight_loader extra\nEINSTEINOS_DONE"
	rate, reads := parseTheoryFacts(answer, mods)
	if strings.Join(rate, " ") != "generate_driver" || len(reads) != 1 || reads[0] != [2]string{"weight_loader", "canonical_quant_pack"} {
		t.Fatalf("%v %v", rate, reads)
	}
	out, n := insertTheoryFacts(factsTheory, "c0nv", rate, reads)
	if n != 2 || !strings.Contains(out, "SOURCES: src/program/generate.cpp\nPROGRAM FACT (the kernel read it from theory conversation c0nv): this module's program prints the rate it generates tokens at\nThe driver.") ||
		!strings.Contains(out, "SOURCES: src/core/weights.cpp\nPROGRAM FACT (the kernel read it from theory conversation c0nv): this module's program reads the model from files the programs of module canonical_quant_pack write\n-/") {
		t.Fatalf("%s", out)
	}
	r2, rd2 := theoryProgramFactsIn(out)
	if strings.Join(r2, " ") != "generate_driver" || len(rd2) != 1 || rd2[0] != [2]string{"weight_loader", "canonical_quant_pack"} {
		t.Fatalf("%v %v", r2, rd2)
	}
	if len(theoryModules(out)) != 3 {
		t.Fatal("a module was lost")
	}
}

// the conversation is asked once: a theory that holds the facts already is returned as it is
func TestATheoryWithItsProgramFactsIsNotAskedAgain(t *testing.T) {
	old := theoryFactsRunner
	defer func() { theoryFactsRunner = old }()
	asked := 0
	theoryFactsRunner = func(int64, string, string) (string, string) { asked++; return "rate: generate_driver", "c1" }
	with, _ := insertTheoryFacts(factsTheory, "c0", []string{"generate_driver"}, nil)
	if got := withTheoryProgramFacts(0, "o/r", "0123456789abcdef", with, "o/nodev"); got != with || asked != 0 {
		t.Fatalf("asked %d", asked)
	}
}

// 11/29 14:51:30 the facts written into generate_driver's section changed its hash and two units
// passed on it ran again: a module's hash and size are those of its text without the facts
func TestProgramFactsLeaveAModulesHashAsItWas(t *testing.T) {
	with, _ := insertTheoryFacts(factsTheory, "c0", []string{"generate_driver"}, [][2]string{{"weight_loader", "canonical_quant_pack"}})
	a := devModulesFromSections(dev_extract_file_sections(factsTheory))
	b := devModulesFromSections(dev_extract_file_sections(with))
	if len(a) == 0 || len(a) != len(b) {
		t.Fatalf("%d %d", len(a), len(b))
	}
	for i := range a {
		if a[i].Hash != b[i].Hash || a[i].Bytes != b[i].Bytes {
			t.Fatalf("%s changed: %+v %+v", a[i].Name, a[i], b[i])
		}
	}
}
