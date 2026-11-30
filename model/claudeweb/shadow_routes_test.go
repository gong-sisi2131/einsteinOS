package claudeweb

import (
	"strings"
	"testing"
)

// 11/30 08:10:44 and 08:10:50 a part's nslookup, dig and socket.getaddrinfo of Axle's host were
// sent through the Axle request path: each command is one kind, and the kind says which
// machine's result counts
func TestEachCommandIsOneKindWithTheMachineWhoseResultCounts(t *testing.T) {
	cases := map[string]string{
		`nslookup axle.axiommath.ai 8.8.8.8 2>&1 | head -10 || true dig axle.axiommath.ai`: routeProbeAxle,
		`python3 -c "import socket; print(socket.getaddrinfo('axle.axiommath.ai',443))"`:   routeProbeAxle,
		`nslookup github.com`: routeProbe,
		`curl -s --max-time 130 -H "content-type: application/json" --data-binary @/tmp/p.json https://axle.axiommath.ai/api/v1/verify_proof`: routeAxle,
		`git -C /home/claude/x log -3`:                            routeGit,
		`curl -s https://example.com`:                             routeCurlWget,
		`ssh -T git@github.com`:                                   routeSSH,
		`cd /home/claude/b && bash .einsteinOS/verify/u/build.sh`: routeLocal,
		`hostname && cat src/host.cpp`:                            routeLocal,
	}
	for cmd, want := range cases {
		if got := shadowClass(cmd); got != want {
			t.Errorf("%q: %s, want %s", cmd, got, want)
		}
		if _, ok := shadowRoutes[want]; !ok {
			t.Errorf("no route for %s", want)
		}
	}
}

// 11/30 08:16:35 results whose sandbox exits were 6 (Axle requests) were written back saying this
// machine counted for its GPUs: the note says why by the kind of command
func TestTheNoteOnADifferingExitSaysWhyByTheKindOfCommand(t *testing.T) {
	n := divergence("[pid 9 exit=0] {\"okay\":true}", 6, true, routeWhyOf(`{"command":"curl -s https://axle.axiommath.ai/api/v1/verify_proof"}`))
	if !strings.Contains(n, "the sandbox has no route to axle.axiommath.ai") {
		t.Fatalf("%q", n)
	}
	if n := divergence("[pid 9 exit=1] x", 0, true, routeWhyOf(`{"command":"make"}`)); !strings.Contains(n, "its GPUs") {
		t.Fatalf("%q", n)
	}
}

// 11/30 08:34:36 the port map was rebuilt here from a /tmp file a git command had written in the
// sandbox only: a git command whose output goes to a file writes files
func TestAGitCommandWhoseOutputGoesToAFileWritesFiles(t *testing.T) {
	for cmd, want := range map[string]bool{
		`cd /home/claude/b && git show origin/einsteinOS/dev-c880662efd:.einsteinOS/port/u.tsv > /tmp/int_start.tsv`: true,
		`git show HEAD:a.tsv >> /tmp/a.tsv`:    true,
		`git show HEAD:a.tsv | tee /tmp/a.tsv`: true,
		`git log --oneline -3 2>&1`:            false,
		`git show HEAD:a.tsv 2>/dev/null`:      false,
		`git diff HEAD~1 > /dev/null`:          false,
		`git status &> /dev/null`:              false,
	} {
		if got := gitCommandWritesFiles(cmd); got != want {
			t.Errorf("%q: %v, want %v", cmd, got, want)
		}
	}
}
