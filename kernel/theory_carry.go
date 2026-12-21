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
	"os"
	"os/exec"
	"path/filepath"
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
	ToDo    []string         // changed heavy files no kept module covers, and a dropped module's files still there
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
	todo := map[string]bool{}
	for _, f := range heavy {
		if !c.Sources[f] && blobs[f] != prevBlobs[f] {
			todo[f] = true
		}
	}
	// a dropped module's files that are still in the tree are theorized again, heavy by the
	// static survey or not: the earlier theory had a module of them
	for f := range droppedSrc {
		if !c.Sources[f] && blobs[f] != "" {
			todo[f] = true
		}
	}
	for f := range todo {
		c.ToDo = append(c.ToDo, f)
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

const (
	// %[1]s repo, %[2]s commit, %[3]s the earlier commit, %[4]d kept, %[5]d dropped, %[6]d to theorize, %[7]s them
	theoryCarryPartLogFmt = "theory_carry: %[1]s commit %[2]s: %[4]d module(s) of %[3]s's theory kept (their reference files unchanged), %[5]d dropped; %[6]d heavy file(s) theorized: %[7]s"
	// %[1]s repo, %[2]s commit, %[3]d modules, %[4]s where
	theoryCarryStoredLogFmt = "theory_carry: %[1]s commit %[2]s: its theory (%[3]d module(s), kept and new) stored at %[4]s"
	// %[1]s repo, %[2]s commit, %[3]d modules put back
	theoryCarryRestoredLogFmt = "theory_carry: %[1]s commit %[2]s: its stored theory holds only the theorized files; the %[3]d kept module(s) are put in front of it"
)

// composeTheory: the kept modules the new theory does not write again, then the new theory
func composeTheory(kept []devFileSection, newText string) string {
	have := map[string]bool{}
	for _, s := range theoryLeanSections(newText) {
		have[s.path] = true
	}
	var keep []devFileSection
	for _, s := range kept {
		if !have[s.path] {
			keep = append(keep, s)
		}
	}
	return renderCarried(keep) + "\n\n" + newText
}

// storeComposedTheoryFn stores a commit's whole theory as one complete plan on
// einsteinOS/theory, so a restart and the next commit read the whole of it; a variable for tests.
// Only the files theorized are stored by their chunks (ref_store_chunk): read back alone, the
// next commit's carry would keep only them.
var storeComposedTheoryFn = storeComposedTheory

func storeComposedTheory(owner, name, sha, prevSHA, theory string) {
	devRepos := GetDevRepos()
	if len(devRepos) == 0 {
		return
	}
	secs := theoryLeanSections(theory)
	var files []chunkFile
	var sources []string
	for _, s := range secs {
		files = append(files, chunkFile{RemotePath: TheoryOutputsDir + "/" + s.path, Name: s.path, Content: []byte(s.content)})
		sources = append(sources, leanSectionSources(s.content)...)
	}
	sort.Strings(sources)
	plan := newTheoryPlanRef(sha, [][]string{sources})
	rel := plan.ChunkDir(1, "carry"+shortSHA12(prevSHA)[:7])
	parts := strings.Split(devRepos[0], "/")
	repoDir := fmt.Sprintf("/tmp/ref_store_%s", parts[len(parts)-1])
	if err := GitCloneOrReuse(devRepos[0], repoDir); err != nil {
		log.Printf("theory_carry: store: %v", err)
		return
	}
	if err := gitUseBranchFromRemote(repoDir, theoryBranch, "main"); err != nil {
		log.Printf("theory_carry: store: checkout %s: %v", theoryBranch, err)
		return
	}
	for p, b := range chunkStoreFiles(plan, rel, files) {
		dst := repoDir + "/" + p
		os.MkdirAll(filepath.Dir(dst), 0o755)
		if err := os.WriteFile(dst, b, 0o644); err != nil {
			log.Printf("theory_carry: store: write %s: %v", p, err)
			return
		}
	}
	GitCommit(repoDir, fmt.Sprintf("theory: %s/%s %s — kept from %s and theorized, %d module(s) → %s", owner, name, shortSHA12(sha), shortSHA12(prevSHA), len(files), rel))
	if err := GitPushRetry(repoDir, devRepos[0], theoryBranch, 20); err != nil {
		log.Printf("theory_carry: store: push %s: %v", theoryBranch, err)
		return
	}
	log.Printf(theoryCarryStoredLogFmt, owner+"/"+name, shortSHA12(sha), len(files), rel)
}

// theorizeFilesFn theorizes some heavy files of a commit (a leaf, or a split when they are
// many); a variable for tests.
var theorizeFilesFn = func(parent int64, owner, name, sha string, files []string, task string) string {
	if len(files) > SPLIT_CHUNK {
		return ref_split_with(parent, owner, name, sha, files, task, 0, nil)
	}
	return ref_theorize_leaf(parent, owner, name, sha, files, task)
}

// theoryCarriedPart: the earlier theory's kept modules with the files left to theorize
// theorized, stored whole — when some module is kept and something is left (false otherwise).
// Of einsteinOS' commits 8 to 59, 23 change one to three source files; each was theorized over
// its 45 or so heavy files.
func theoryCarriedPart(parent int64, owner, name, sha string, heavy []string, task string) (string, bool) {
	c, ok := theoryCarryFor(owner, name, sha, heavy)
	if !ok || len(c.Kept) == 0 || (len(c.ToDo) == 0 && len(c.Dropped) == 0) {
		return "", false
	}
	log.Printf(theoryCarryPartLogFmt, owner+"/"+name, shortSHA12(sha), shortSHA12(c.PrevSHA), len(c.Kept), len(c.Dropped), len(c.ToDo), shortList(c.ToDo, 10))
	var fresh string
	if len(c.ToDo) > 0 {
		fresh = theorizeFilesFn(parent, owner, name, sha, c.ToDo, task)
	}
	theory := composeTheory(c.Kept, fresh)
	storeComposedTheoryFn(owner, name, sha, c.PrevSHA, theory)
	return theory, true
}

// theoryWithKept: a stored theory of this commit that holds only its theorized files (its kept
// modules' reference files are not covered by it) with the kept modules put in front — the
// commit's theory as theoryCarriedPart made it, when storing that failed.
func theoryWithKept(owner, name, sha string, heavy []string, stored string) string {
	c, ok := theoryCarryFor(owner, name, sha, heavy)
	if !ok || len(c.Kept) == 0 {
		return stored
	}
	var srcs []string
	for f := range c.Sources {
		srcs = append(srcs, f)
	}
	if len(ChunkCoverage(srcs, stored).Missing) == 0 {
		return stored
	}
	theory := composeTheory(c.Kept, stored)
	log.Printf(theoryCarryRestoredLogFmt, owner+"/"+name, shortSHA12(sha), len(theoryLeanSections(theory))-len(theoryLeanSections(stored)))
	storeComposedTheoryFn(owner, name, sha, c.PrevSHA, theory)
	return theory
}

// theorizeLeafStored: the theory of a commit with few heavy files, made by one conversation
// (ref_theorize_leaf, through theorizeFilesFn), stored on einsteinOS/theory as the commit's
// theory — ref_split stores its chunks (2efe2041); a leaf's theory was kept in the theorem
// table only, so a restart theorized the commit again and the next commit had no stored theory
// to carry from. 12/21 Fast-DDS' commit 6 (aabf2bc686da): 2159957a wrote its 8 files in 11
// minutes (12:31-12:43), and einsteinOS/theory holds nothing of it; of Fast-DDS' commits 0 to 7
// only commit 5 (0983523d4ebe) is stored.
func theorizeLeafStored(parent int64, owner, name, sha string, heavy []string, task string) string {
	theory := theorizeFilesFn(parent, owner, name, sha, heavy, task)
	if len(theoryLeanSections(theory)) > 0 {
		storeComposedTheoryFn(owner, name, sha, sha, theory)
	}
	return theory
}
