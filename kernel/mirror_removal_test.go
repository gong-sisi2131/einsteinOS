package kernel

import "testing"

// 12/04 02:11:22 a conversation of the integration unit ran "cd /home/claude && rm -rf
// baloon-uintegration01529aaa82b9 && git clone …": a command removing a running unit's mirror,
// by its name, a directory holding it or a pattern, is known; one removing a file in it, or
// another directory, is not — and once the unit ends its mirror is not held
func TestACommandRemovingARunningUnitsMirrorIsKnown(t *testing.T) {
	noteUnitMirror("uint", "/home/claude/baloon-uint")
	t.Cleanup(func() { noteUnitMirror("uint", "") })
	for _, c := range []string{
		"cd /home/claude && rm -rf baloon-uint && git clone --branch b https://github.com/x/baloon.git baloon-uint 2>&1 | tail -3",
		"rm -rf /home/claude/baloon-uint/",
		"rm -rf /home/claude",
		"cd /home/claude; rm -fr baloon-*",
		"sudo rm -r /home/claude/baloon-uint",
	} {
		if got := MirrorRemovedBy(c, "/home/claude"); got != "/home/claude/baloon-uint" {
			t.Fatalf("%q: %q", c, got)
		}
	}
	for _, c := range []string{
		"cd /home/claude/baloon-uint && rm -rf build/.obj",
		"rm -rf /tmp/chk && mkdir -p /tmp/chk",
		"cd /home/claude/baloon-uint && git status",
		"rm -f /home/claude/baloon-uint/src/x.cpp",
	} {
		if got := MirrorRemovedBy(c, "/home/claude"); got != "" {
			t.Fatalf("%q: %q", c, got)
		}
	}
	noteUnitMirror("uint", "")
	if got := MirrorRemovedBy("rm -rf /home/claude/baloon-uint", "/home/claude"); got != "" {
		t.Fatalf("the mirror of a unit that ended: %q", got)
	}
}
