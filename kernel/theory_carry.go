package kernel

// theory_carry.go — a commit's theory is the previous commit's, module by module, where the
// reference files a module names are what they were.
//
// ref_theorize theorizes the whole tree of every commit it binds (RefTreeAt), and theory_reuse
// (ffa5bd27, 11/04) reads back a stored theory of the same commit only. 12/21 06:25 einsteinOS'
// commit 9 (187cf61ab51f) added LICENSE to commit 8 and changed no source file; its theory was
// made again from nothing — the planner dc824873 (76 tool calls, 06:25-07:00), then five chunks
// over the 45 heavy files, chunk 1 (99372d24, 89 tool calls, 07:01-07:27) writing again the nine
// .lean files commit 8's theory held, SchemaValidation.lean among them. Each .lean module names
// the reference files it covers on its SOURCES line (theorizeFacts); a module whose every
// SOURCES file has the same blob in this commit as in the commit its theory was stored for is
// that file's theory here too.

import (
	"fmt"
	"log"
	"os/exec"
	"regexp"
	"sort"
	"strings"
)

const (
	// how far back the nearest earlier commit with a complete stored theory is looked for
	theoryCarryBack = 20
	// %[1]s repo, %[2]s commit, %[3]s the earlier commit, %[4]d modules, %[5]d sources
	theoryCarryAllLogFmt = "theory_carry: %[1]s commit %[2]s: no source file a module of %[3]s's theory names has changed, nor any heavy file — its %[4]d module(s) (%[5]d reference file(s)) are this commit's theory; nothing theorized"
)

// theorySourcesRe: a module's SOURCES line
var theorySourcesRe = regexp.MustCompile(`(?m)^\s*SOURCES:\s*(.+?)\s*$`)

// leanSectionSources: the reference files a module names on its SOURCES lines
func leanSectionSources(text string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range theorySourcesRe.FindAllStringSubmatch(text, -1) {
		for _, f := range strings.Split(m[1], ",") {
			f = strings.Trim(strings.TrimSpace(f), "`\"'")
			if f != "" && !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	return out
}

// refBlobsFn: each path of the reference at a commit, with its blob id; a variable for tests
var refBlobsFn = refBlobs

func refBlobs(owner, name, sha string) (map[string]string, error) {
	key := owner + "/" + name
	refMu.Lock()
	r := refRepos[key]
	refMu.Unlock()
	if r == nil {
		return nil, fmt.Errorf("ref repo %s not cloned", key)
	}
	out, err := exec.Command("git", "--git-dir", r.CloneDir, "ls-tree", "-r", sha).Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-tree %s: %v", sha, err)
	}
	blobs := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		meta, p, ok := strings.Cut(l, "\t")
		if !ok {
			continue
		}
		if f := strings.Fields(meta); len(f) == 3 && f[1] == "blob" {
			blobs[p] = f[2]
		}
	}
	return blobs, nil
}

// previousTheoryFn: the nearest earlier commit with a complete stored theory; a variable for tests
var previousTheoryFn = previousStoredTheory

func previousStoredTheory(owner, name, sha string) (prevSHA, text string, ok bool) {
	commits, err := RefListCommits(owner, name)
	if err != nil {
		return "", "", false
	}
	idx := -1
	for i, c := range commits {
		if c.SHA == sha {
			idx = i
			break
		}
	}
	for i := idx - 1; i >= 0 && i >= idx-theoryCarryBack; i-- {
		if t, _, ok := storedTheoryFn(owner+"/"+name, commits[i].SHA); ok {
			return commits[i].SHA, t, true
		}
	}
	return "", "", false
}

// theoryCarry: what of an earlier commit's theory is this commit's
type theoryCarry struct {
	PrevSHA string
	Kept    []devFileSection // modules whose SOURCES files are all the same blob, their text
	Dropped []string         // modules that name a changed or removed file, or none
	Sources map[string]bool  // the reference files the kept modules name
	ToDo    []string         // heavy files no kept module covers that changed, or that a dropped module named
}

// carryTheory compares the earlier theory's modules with the blobs of the two commits.
func carryTheory(prevSHA, prevText string, prevBlobs, blobs map[string]string, heavy []string) theoryCarry {
	c := theoryCarry{PrevSHA: prevSHA, Sources: map[string]bool{}}
	droppedSrc := map[string]bool{}
	for _, s := range theoryLeanSections(prevText) {
		srcs := leanSectionSources(s.content)
		same := len(srcs) > 0
		for _, f := range srcs {
			if blobs[f] == "" || blobs[f] != prevBlobs[f] {
				same = false
			}
		}
		if !same {
			c.Dropped = append(c.Dropped, s.path)
			for _, f := range srcs {
				droppedSrc[f] = true
			}
			continue
		}
		c.Kept = append(c.Kept, s)
		for _, f := range srcs {
			c.Sources[f] = true
		}
	}
	for _, f := range heavy {
		if c.Sources[f] {
			continue
		}
		if blobs[f] != prevBlobs[f] || droppedSrc[f] {
			c.ToDo = append(c.ToDo, f)
		}
	}
	sort.Strings(c.ToDo)
	return c
}

// renderCarried: the kept modules as the store renders a theory
func renderCarried(kept []devFileSection) string {
	var cf []chunkFile
	for _, s := range kept {
		cf = append(cf, chunkFile{RemotePath: TheoryOutputsDir + "/" + s.path, Name: s.path, Content: []byte(s.content)})
	}
	return renderChunkFiles(cf)
}

// theoryCarryFor: the carry of this commit from the nearest earlier stored theory (false when
// there is none or the blobs cannot be read).
func theoryCarryFor(owner, name, sha string, heavy []string) (theoryCarry, bool) {
	prevSHA, prevText, ok := previousTheoryFn(owner, name, sha)
	if !ok {
		return theoryCarry{}, false
	}
	prevBlobs, err1 := refBlobsFn(owner, name, prevSHA)
	blobs, err2 := refBlobsFn(owner, name, sha)
	if err1 != nil || err2 != nil {
		log.Printf("theory_carry: %s/%s commit %s: the blobs of %s and of it could not be read (%v; %v) — theorized whole", owner, name, shortSHA12(sha), shortSHA12(prevSHA), err1, err2)
		return theoryCarry{}, false
	}
	return carryTheory(prevSHA, prevText, prevBlobs, blobs, heavy), true
}

// theoryCarriedWhole: the earlier theory, when every module of it is kept and no heavy file is
// left to theorize.
func theoryCarriedWhole(owner, name, sha string, heavy []string) (string, bool) {
	c, ok := theoryCarryFor(owner, name, sha, heavy)
	if !ok || len(c.Kept) == 0 || len(c.ToDo) > 0 || len(c.Dropped) > 0 {
		return "", false
	}
	log.Printf(theoryCarryAllLogFmt, owner+"/"+name, shortSHA12(sha), shortSHA12(c.PrevSHA), len(c.Kept), len(c.Sources))
	return renderCarried(c.Kept), true
}
