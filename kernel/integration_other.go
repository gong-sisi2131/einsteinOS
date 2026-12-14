package kernel

// integration_other.go — what the integration units of the dev repository's other reference
// commits measured, given to this reference commit's integration unit.
//
// The tree whose tokens agreed is kept for its unit (e2e_agreed_tree.go, devBestBranch), and a
// direction book for its unit (eval_direction.go). 12/11 08:33:58 and 08:55:17 the integration
// unit of reference commit 01529aaa82b9 ran build/generate_cli on the whole model, 7 generated
// tokens agreeing, at 5.49 and 5.57 tok/s, and the unit merged; 12/13 the integration unit of
// 6801c77ff6f7 started with nothing of that run, its planner and conversation took
// src/driver/generate_cli.cpp for a synthetic backend, and its e2e ran a new build/generate_model
// at 0.33 and 0.23 tok/s, no token agreeing.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// otherAgreed: another integration unit's direction whose generated tokens agreed with the model's
// own implementation — the most tokens, the fastest at them.
type otherAgreed struct {
	Unit, Ref, Key      string
	TookPermille, Units int
	Tokens              int
	Rate                float64
	LastAt              time.Time
}

// otherAgreedDirections reads the direction books kept on the state branch (stateDir) of every
// integration unit but unitID, and gives each one's direction whose tokens agreed, by unit.
func otherAgreedDirections(stateDir, unitID string) []otherAgreed {
	if stateDir == "" {
		return nil
	}
	prefix := fmt.Sprintf(integrationIDFm, "")
	books, _ := filepath.Glob(filepath.Join(stateDir, filepath.Dir(directionBookPath("x")), prefix+"*.json"))
	sort.Strings(books)
	var out []otherAgreed
	for _, p := range books {
		id := strings.TrimSuffix(filepath.Base(p), ".json")
		if id == unitID {
			continue
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var b DirectionBook
		if json.Unmarshal(raw, &b) != nil {
			continue
		}
		var best *DirectionStat
		for _, d := range b.Dirs {
			if d == nil || d.BestTokens <= 0 {
				continue
			}
			if best == nil || d.BestTokens > best.BestTokens || (d.BestTokens == best.BestTokens && d.BestRate > best.BestRate) {
				best = d
			}
		}
		if best == nil {
			continue
		}
		out = append(out, otherAgreed{
			Unit: id, Ref: strings.TrimPrefix(id, prefix), Key: best.Key,
			TookPermille: best.BestTookPermille, Units: best.BestUnits,
			Tokens: best.BestTokens, Rate: best.BestRate, LastAt: best.LastAt,
		})
	}
	return out
}

const (
	otherAgreedHead = "\n[THE INTEGRATION UNITS OF OTHER REFERENCE COMMITS WHOSE END-TO-END RUNS GENERATED THE IMPLEMENTATION'S TOKENS — measured, the directions kept on the state branch]\n"
	// %[1]s the unit, %[2]s its reference commit, %[3]s the direction, %[4]d the model's share (%),
	// %[5]d units whose kernels its runner launched, %[6]d tokens agreeing, %[7].2f tok/s, %[8]s when
	otherAgreedLineFmt = "  %[1]s (reference commit %[2]s): %[3]s — its runner took in %[4]d%% of the model and launched kernels of %[5]d unit(s); %[6]d generated token(s) agreed, at %.2[7]f tok/s [last run %[8]s]\n"
	// %[1]s this unit, %[2]d the units, %[3]s their lines
	otherAgreedLogFmt = "dev_from_theorems: integration unit %[1]s: %[2]d other reference commit(s)' integration unit(s) whose tokens agreed, given: %[3]s"
)

// otherAgreedBlock: the lines of otherAgreedDirections ("" when none).
func otherAgreedBlock(others []otherAgreed, tree string) string {
	if len(others) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(otherAgreedHead)
	for _, o := range others {
		b.WriteString(otherAgreedLine(o))
		b.WriteString(otherProgramsIn(tree, o.Key))
	}
	return b.String()
}

func otherAgreedLine(o otherAgreed) string {
	at := "not measured"
	if !o.LastAt.IsZero() {
		at = o.LastAt.UTC().Format("01/02 15:04:05")
	}
	return fmt.Sprintf(otherAgreedLineFmt, o.Unit, o.Ref, o.Key, o.TookPermille/10, o.Units, o.Tokens, o.Rate, at)
}

// otherAgreedLog: the units given, for the run's log.
func otherAgreedLog(others []otherAgreed) string {
	var s []string
	for _, o := range others {
		s = append(s, strings.TrimSpace(otherAgreedLine(o)))
	}
	return strings.Join(s, "; ")
}

const (
	// %[1]s the program, %[2]s the build.sh files naming it or otherProgramNotBuilt, %[3]s the e2e.sh files or otherProgramNotRun
	otherProgramFmt      = "    %[1]s in this unit's tree: built by %[2]s; run by %[3]s\n"
	otherProgramNotBuilt = "no build.sh under .einsteinOS/verify"
	otherProgramNotRun   = "no e2e.sh under .einsteinOS/verify"
)

// otherProgramsIn: for each program the direction's key names, which build.sh and e2e.sh under
// tree's .einsteinOS/verify name its executable outside a comment. 12/13 19:41:54
// uintegration6801c77ff6f7's e2e.sh said "no real-model backend in this tree" and ran
// build/generate_model, generate_cli having agreed in the integration unit of 01529aaa82b9.
func otherProgramsIn(tree, key string) string {
	if tree == "" {
		return ""
	}
	var b strings.Builder
	for _, prog := range directionProgramPaths(key) {
		exe := filepath.Base(prog)
		built := verifyScriptsNaming(tree, "build.sh", exe)
		ran := verifyScriptsNaming(tree, "e2e.sh", exe)
		bs, rs := otherProgramNotBuilt, otherProgramNotRun
		if len(built) > 0 {
			bs = strings.Join(built, ", ")
		}
		if len(ran) > 0 {
			rs = strings.Join(ran, ", ")
		}
		fmt.Fprintf(&b, otherProgramFmt, prog, bs, rs)
	}
	return b.String()
}

// verifyScriptsNaming: the tree's .einsteinOS/verify/*/<name> whose lines, a line starting with #
// aside, name exe as a word.
func verifyScriptsNaming(tree, name, exe string) []string {
	files, _ := filepath.Glob(filepath.Join(tree, ".einsteinOS", "verify", "*", name))
	sort.Strings(files)
	var out []string
	for _, f := range files {
		body, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(body), "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "#") {
				continue
			}
			if namesWord(l, exe) {
				rel, _ := filepath.Rel(tree, f)
				out = append(out, filepath.ToSlash(rel))
				break
			}
		}
	}
	return out
}

// namesWord: whether w stands in l with no letter, digit, _ or - beside it.
func namesWord(l, w string) bool {
	word := func(c byte) bool {
		return c == '_' || c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	for i := 0; ; {
		j := strings.Index(l[i:], w)
		if j < 0 {
			return false
		}
		s, e := i+j, i+j+len(w)
		if (s == 0 || !word(l[s-1])) && (e == len(l) || !word(l[e])) {
			return true
		}
		i = s + 1
	}
}
