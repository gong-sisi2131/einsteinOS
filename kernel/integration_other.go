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
func otherAgreedBlock(others []otherAgreed) string {
	if len(others) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(otherAgreedHead)
	for _, o := range others {
		b.WriteString(otherAgreedLine(o))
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
