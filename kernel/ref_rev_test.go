package kernel

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 12/15 moonds' reference is Fast-DDS's 2.14.x at ebca8835, not its default branch master (3.x)
func TestATaskNamesTheRevisionAReferenceIsUnfoldedUpTo(t *testing.T) {
	task := "直接参考 github.com/gong-sisi2131/einsteinOS 和 github.com/eProsima/Fast-DDS@ebca8835，通信层的参考\n" +
		"or https://github.com/eProsima/Fast-CDR/tree/2.2.x and github.com/chriskohlhoff/asio/commit/08a7029cb10c."
	got := map[string]string{}
	for _, r := range extractRepoMentions(task) {
		got[r.Owner+"/"+r.Name] = r.Rev
	}
	for key, rev := range map[string]string{"gong-sisi2131/einsteinOS": "", "eProsima/Fast-DDS": "ebca8835",
		"eProsima/Fast-CDR": "2.2.x", "chriskohlhoff/asio": "08a7029cb10c"} {
		if r, ok := got[key]; !ok || r != rev {
			t.Errorf("%s: rev %q (found %v), want %q", key, r, ok, rev)
		}
	}
}

// run for real on a bare clone with two lines of history: the commits walked are those up to the
// revision recorded, and it outlives the process (a restart replays steps, not the discovery)
func TestAReferenceIsUnfoldedUpToItsRevisionAcrossARestart(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	isolateCursor(t)
	work := t.TempDir()
	g := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", work, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	g("init", "-q", "-b", "master")
	g("commit", "-q", "--allow-empty", "-m", "A")
	g("checkout", "-q", "-b", "2.14.x")
	g("commit", "-q", "--allow-empty", "-m", "X 2.14")
	x := g("rev-parse", "HEAD")
	g("commit", "-q", "--allow-empty", "-m", "Y 2.14")
	g("checkout", "-q", "master")
	g("commit", "-q", "--allow-empty", "-m", "B 3.x")
	bare := filepath.Join(t.TempDir(), "ref.git")
	if out, err := exec.Command("git", "clone", "-q", "--bare", work, bare).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	const key = "eProsima/Fast-DDS"
	subjects := func() string {
		refMu.Lock()
		refRepos[key] = &RefRepoState{Owner: "eProsima", Name: "Fast-DDS", CloneDir: bare}
		refMu.Unlock()
		cs, err := RefListCommits("eProsima", "Fast-DDS")
		if err != nil {
			t.Fatal(err)
		}
		var s []string
		for _, c := range cs {
			s = append(s, c.Message)
		}
		return strings.Join(s, ",")
	}
	defer func() { refMu.Lock(); delete(refRepos, key); delete(refRevs, key); refMu.Unlock() }()
	if got := subjects(); got != "A,B 3.x" {
		t.Errorf("no revision named: the default branch, A,B 3.x; got %s", got)
	}
	setRefRev(key, x[:8])
	if got := subjects(); got != "A,X 2.14" {
		t.Errorf("up to %s: A,X 2.14; got %s", x[:8], got)
	}
	refMu.Lock()
	delete(refRevs, key) // a new process: only the cursor file remembers
	refMu.Unlock()
	setRefRev(key, "") // nothing to record
	if got := subjects(); got != "A,X 2.14" {
		t.Errorf("after a restart the revision is the cursor file's: A,X 2.14; got %s", got)
	}
}

// the kernel's own reading of moonds' task: the dev repo and its two references, each once, with
// their revisions — not "Fast-DDS（2.14.x" or "Fast-DDS@ebca8835" as repositories of their own
func TestMoondsTaskNamesItsDevRepoAndTwoReferencesOnce(t *testing.T) {
	task := "项目在 chen-daqi312/moonds，分支是 main：github.com/chen-daqi312/moonds 所以直接参考两个仓库：" +
		"操作系统部分参考 github.com/gong-sisi2131/einsteinOS@ad5cf5ab gong-sisi2131/einsteinOS（Go 写的），" +
		"通信层参考 github.com/eProsima/Fast-DDS@ebca8835 eProsima/Fast-DDS（2.14.x 分支，不是 master 的 3.x）。\n" +
		"前面贴着中文也行：参考Niko1221/Strata"
	var got []string
	for _, r := range extractRepoMentions(task) {
		got = append(got, r.Owner+"/"+r.Name+"@"+r.Rev)
	}
	want := "chen-daqi312/moonds@ gong-sisi2131/einsteinOS@ad5cf5ab eProsima/Fast-DDS@ebca8835 Niko1221/Strata@"
	if strings.Join(got, " ") != want {
		t.Errorf("mentions:\n got  %s\n want %s", strings.Join(got, " "), want)
	}
}
