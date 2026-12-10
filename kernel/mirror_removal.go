package kernel

// mirror_removal.go — a command that removes a unit's mirror is not run on this machine.
//
// The mirror holds the work of the unit's conversations: a clone after the removal is a no-op
// here, the mirror then primed again from the commit it was first primed from
// (ReprimeClonedMirror). 12/04 02:11:22 a conversation of the integration unit ran "cd
// /home/claude && rm -rf baloon-uintegration01529aaa82b9 && git clone --branch …", and 699 files
// of the mirror went back to that commit, theory.md and every unit's build.sh and test.sh among
// them. That unit's mirror was shared by several conversations; any unit's mirror holds its work.

import (
	"path"
	"strings"
	"sync"
)

var (
	unitMirrorMu   sync.Mutex
	unitMirrorPath = map[string]string{} // unit → its mirror, while the unit runs
)

// noteUnitMirror records unitID's mirror while the unit runs ("" when it ends).
func noteUnitMirror(unitID, mirror string) {
	unitMirrorMu.Lock()
	defer unitMirrorMu.Unlock()
	if mirror == "" {
		delete(unitMirrorPath, unitID)
		return
	}
	unitMirrorPath[unitID] = mirror
}

// MirrorRemovedBy: the mirror of a running unit that command, run from workDir, removes — rm of
// the mirror, of a directory holding it, or of a pattern matching it — "" when it removes none.
func MirrorRemovedBy(command, workDir string) string {
	unitMirrorMu.Lock()
	var mirrors []string
	for _, m := range unitMirrorPath {
		if m != "" {
			mirrors = append(mirrors, path.Clean(m))
		}
	}
	unitMirrorMu.Unlock()
	if len(mirrors) == 0 {
		return ""
	}
	cwd := workDir
	for _, seg := range splitSegments(command) {
		seg = strings.TrimSpace(strings.Trim(strings.TrimSpace(seg), "(){}"))
		toks := stripRedirections(splitArgs(seg))
		for len(toks) > 0 && (envAssignRe.MatchString(toks[0]) || toks[0] == "sudo" || toks[0] == "command") {
			toks = toks[1:]
		}
		if len(toks) == 0 {
			continue
		}
		if toks[0] == "cd" {
			if len(toks) >= 2 {
				cwd = resolveDir(cwd, toks[1])
			}
			continue
		}
		if toks[0] != "rm" && toks[0] != "rmdir" {
			continue
		}
		for _, a := range toks[1:] {
			if strings.HasPrefix(a, "-") {
				continue
			}
			p := resolveDir(cwd, strings.TrimRight(a, "/"))
			if p == "" {
				continue
			}
			for _, m := range mirrors {
				if m == p || strings.HasPrefix(m, p+"/") {
					return m
				}
				if ok, _ := path.Match(p, m); ok {
					return m
				}
			}
		}
	}
	return ""
}
