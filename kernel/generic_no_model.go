package kernel

// generic_no_model.go — what the code merged from claudeweb asks of the model and GPU layer that
// generic-kernel took out, answered: none.
//
// 12/15 claudeweb, 155 commits past ad5cf5ab, was merged into moonds-ref-go. Its general code — an
// attempt's verification with the run's lock let go, the tree a won attempt pushes, the account
// whose quota ended a conversation — calls into files generic-kernel removed with the model and GPU
// layer: integration_model_plan.go (an integration unit's parts), e2e_measured.go with eval_correct.go
// (what an end-to-end run on the model measured), gpu_stage.go (the GPU lock) and the launch probe's
// kernel launches. Here that layer is absent: no part runs, no end-to-end run was measured, no GPU
// is held, no kernel launch was counted. claudeweb's code stays as it was written; only what it
// asks of the layer is answered here.

import "time"

// accountSpentWords: what a conversation says when its account's quota ended it — as claudeweb's
// integration_model_plan.go defines it, though no part of the model layer
const accountSpentWords = "quota spent for"

// an integration unit has no parts here: its plan is not cut into the model's modules
func partsRunning(unitID string) int                                  { return 0 }
func afterIntegrationParts(unitID string, f func())                   { f() }
func noteUnitWon(unitID string, at time.Time)                         {}
func forgetUnitWon(unitID string)                                     {}
func runCallsRemovedSince(tip, mirror, unitID, baseRef string) string { return "" }
func e2eModelRunsDropped(clone, mirror, unitID, baseRef string) string {
	return ""
}

// e2eMeasure: what an end-to-end run on the model measured — none is run here
type e2eMeasure struct {
	At          time.Time
	TokensAgree bool
	Generated   int
	Rate        float64
	RateLife    float64
}

func e2eMeasureOf(unitID string) (e2eMeasure, bool) { return e2eMeasure{}, false }

// no GPU is held: what runs on the GPUs runs as it is
func onGPUs(f func()) { f() }

// the launch probe here records the executables a process is loaded into and the files it reads
// and writes, not kernel launches (0686c2d3)
func (t ProcTrace) LaunchCount() string { return "not measured" }
