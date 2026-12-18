package kernel

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 11/30 a part's git show of the branch's port map into /tmp/int_start.tsv had nothing to read
// in the mirror here, which holds no .git: __eos_git_dir names the clone a mirror was primed from
func TestAMirrorsGitDirIsTheCloneItWasPrimedFrom(t *testing.T) {
	mirror, clone := t.TempDir(), t.TempDir()
	RegisterMirrorTip(mirror, clone, "abc")
	defer UnregisterMirrorTip(mirror)
	os.MkdirAll(filepath.Join(mirror, "src", "x"), 0o755)
	for dir, want := range map[string]string{mirror: clone, filepath.Join(mirror, "src", "x"): clone, t.TempDir(): ""} {
		out, err := exec.Command("bash", "-c", MirrorCloneShellFunc()+`__eos_git_dir "$1"`, "_", dir).Output()
		if err != nil || strings.TrimSpace(string(out)) != want {
			t.Fatalf("%s: %q %v, want %q", dir, out, err, want)
		}
	}
}

// 12/17 15:1x–17:0x dev_fix_1 and dev_fix_2 of u7798a30cbc removed the four theory files with git
// rm in /home/claude/moonds-u7798a30cbc, a mirror holding no .git: git had no repository there.
// __eos_mirror_root names the mirror a directory is in — the work tree a git command changing
// files runs on here (model/claudeweb gitShim)
func TestAMirrorRootIsTheMirrorADirectoryIsIn(t *testing.T) {
	mirror, clone := t.TempDir(), t.TempDir()
	RegisterMirrorTip(mirror, clone, "abc")
	defer UnregisterMirrorTip(mirror)
	os.MkdirAll(filepath.Join(mirror, ".einsteinOS", "theory"), 0o755)
	for dir, want := range map[string]string{mirror: mirror, filepath.Join(mirror, ".einsteinOS", "theory"): mirror, t.TempDir(): ""} {
		out, err := exec.Command("bash", "-c", MirrorCloneShellFunc()+`__eos_mirror_root "$1"`, "_", dir).Output()
		if err != nil || strings.TrimSpace(string(out)) != want {
			t.Fatalf("%s: %q %v, want %q", dir, out, err, want)
		}
	}
}
