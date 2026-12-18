package kernel

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 12/15 moonds' reference is named einsteinOS: its name masked, the kernel's own names kept
func TestTheKernelsOwnNamesAreNotTheReferencesWhenTheyShareAWord(t *testing.T) {
	m := newRefMask(refMaskIdent, "gong-sisi2131/einsteinOS")
	in := "theory at .einsteinOS/theory.md, scripts .einsteinOS/verify/u1/build.sh, on branch einsteinOS/dev-0b193cd71a; " +
		"ported from gong-sisi2131/einsteinOS: einsteinOS v0.11-go booting"
	out := m.Replace(in)
	for _, kept := range []string{".einsteinOS/theory.md", ".einsteinOS/verify/u1/build.sh", "einsteinOS/dev-0b193cd71a"} {
		if !strings.Contains(out, kept) {
			t.Errorf("the kernel's %q was masked: %s", kept, out)
		}
	}
	if strings.Contains(out, "gong-sisi2131") || strings.Contains(out, "einsteinOS v0.11") {
		t.Errorf("the reference's own names are still there: %s", out)
	}
	if n := leftAfterMask(out, "einsteinOS"); n != 0 {
		t.Errorf("%d occurrence(s) counted as left, the kernel's names among them: %s", n, out)
	}
	// any other reference: the kernel's names hold none of its names, nothing changes
	s := newRefMask(refMaskIdent, "Niko1221/Strata").Replace("include/strata/x.h on einsteinOS/dev-1 with .einsteinOS/theory.md")
	if strings.Contains(strings.ToLower(s), "strata") || !strings.Contains(s, "einsteinOS/dev-1 with .einsteinOS/theory.md") {
		t.Errorf("a Strata reference masked as before: %s", s)
	}
}

// run for real: the sweep renames a path holding the reference's name, never the kernel's own
func TestTheSweepRenamesNoneOfTheKernelsOwnPaths(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	g := func(args ...string) {
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	write := func(f, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755)
		os.WriteFile(filepath.Join(dir, f), []byte(s), 0o644)
	}
	g("init", "-q")
	write(".einsteinOS/theory.md", "the theory of einsteinOS, kept at .einsteinOS/theory.md")
	write(".einsteinOS/verify/u1/build.sh", "cmake -B build # for einsteinOS/dev-1\n")
	write("src/einsteinOS_core.cpp", "// einsteinOS core\n")
	g("add", "-A")
	g("commit", "-q", "-m", "x")
	changed, renamed, err := devMaskTree(dir, newRefMask(refMaskIdent, "gong-sisi2131/einsteinOS"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{".einsteinOS/theory.md", ".einsteinOS/verify/u1/build.sh"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("the kernel's %s was renamed away", f)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "src/einsteinOS_core.cpp")); err == nil || renamed != 1 {
		t.Errorf("the reference-named source should be the one path renamed (renamed %d)", renamed)
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".einsteinOS/theory.md"))
	if !strings.Contains(string(b), ".einsteinOS/theory.md") || strings.Contains(string(b), "of einsteinOS,") {
		t.Errorf("theory.md: the kernel's path kept, the reference's name masked: %q", b)
	}
	if changed == 0 {
		t.Error("nothing masked")
	}
}

// 12/17 11:58–15:06 dev_unit_2 of u7798a30cbc (7dd9ed70) was told to end with "REF_DONE": the
// mask had taken the kernel's done marker for the reference's name. It wrote REF_DONE at the end
// of 19 of its 20 rounds, HasDoneMarker never matched, no done line was verified, and the
// conversation ran to its round limit guessing why the kernel never took it.
func TestTheDoneMarkerIsNotMaskedAsTheReferencesName(t *testing.T) {
	m := newRefMask(refMaskIdent, "gong-sisi2131/einsteinOS")
	out := m.Replace(DoneInstruction())
	if !strings.Contains(out, DoneMarker) {
		t.Fatalf("the done marker the conversation is told was masked: %s", out)
	}
	if !HasDoneMarker("build and test pass\n" + DoneMarker) {
		t.Fatal("the line a conversation is told to write is the one HasDoneMarker reads")
	}
	if MaskReferenceText(DoneMarker) != DoneMarker {
		t.Error("what this machine prints keeps the done marker too")
	}
}

// 12/17 14:3x dev_unit_2 of u7798a30cbc (7dd9ed70) ran "ref conv 7683d918-9c0 files", the command
// its masked prompt named: no such command here, and nothing the kernel answers.
func TestTheConversationCommandsAreNotMaskedAsTheReferencesName(t *testing.T) {
	out := newRefMask(refMaskIdent, "gong-sisi2131/einsteinOS").Replace(einsteinHelp)
	for _, l := range strings.Split(einsteinHelp, "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[0] == einsteinCmd && !strings.Contains(out, f[0]+" "+f[1]) {
			t.Errorf("%q masked: %s", f[0]+" "+f[1], out)
		}
	}
	if !strings.Contains(out, einsteinCmd+" conv <addr> files") {
		t.Fatalf("the command a conversation is told is not the one the kernel answers: %s", out)
	}
	if strings.Contains(out, "ref conv") || strings.Contains(out, "ref spawn") {
		t.Errorf("a command the kernel does not answer is shown: %s", out)
	}
}

// 12/17 14:5x dev_unit_2 of u7798a30cbc (7dd9ed70) read this machine's output of its git show
// of the state branch's plan with the file named .einsteinOS/plans/Ref__dev-f3a51a1b97.json, and
// took the kernel for renaming its own files: the plan file's name is the branch's, slashes made __
func TestAPlanFileNameIsNotMaskedAsTheReferencesName(t *testing.T) {
	p := devStatePlanPath("einsteinOS/dev-f3a51a1b97")
	// MaskReferenceText's mask, for the reference bound on the pod
	out := newRefMask(refMaskIdent, "gong-sisi2131/einsteinOS").Replace("fatal: path '" + p + "' does not exist in 'origin/" + devStateBranch + "'")
	if !strings.Contains(out, p) {
		t.Fatalf("the plan file's name masked: %s", out)
	}
	if !strings.Contains(out, devStateBranch) {
		t.Errorf("the state branch masked: %s", out)
	}
}
