package kernel

// theory_lean_check.go — the theory's Lean files are checked by the kernel through Axle.
//
// dev_proof_preflight (51945f22) has the kernel verify a theory's proofs before any unit runs,
// but only the ```lean blocks that carry the two axle_verify markers (ParseSpecProofs). The
// theory conversations write bare .lean files with create_file (78f8ba70), which the theory
// holds as "## FILE: <path>.lean" sections (2d49b8ce): no markers, so every preflight logged
// "no axle_verify pairs in theory, nothing to check" (12/16 05:31:38, 13:23:56, 17:25:13 in
// moonds' run), and the comments of buildCompletionPR say those proofs were never re-verified by
// the kernel. 12/21 the theory of einsteinOS' commit 8 held SchemaValidation.lean, whose
// objA_plain fails in Axle ("simp failed: maximum number of steps exceeded") with validate_plain,
// validate_empty and validate_false; unit u47cf55cfbe passed every gate on it at 01:39 and its
// two reviews (01:40-03:45) found it. Each section is checked as lean_gate checks a unit's
// files (leanCheckText): the whole file is elaborated, and an error is put to the declaration
// whose lines hold it, in the content Axle says it elaborated.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// theoryLeanCheck: the kernel's check of one of the theory's .lean files
type theoryLeanCheck struct {
	File     string   // the section's file
	SHA      string   // of its text
	Usable   bool     // Axle gave a verification result
	OK       bool     // every declaration elaborates, and no sorry
	Failed   []string // the declarations an error falls in, in the file's order
	Errors   []string // every error Axle answered, or the sorry the file holds
	Stored   bool     // an earlier check of the same text, kept on this machine
	Theorems int      // the theorems the file declares
}

const (
	// %[1]s the reference repo, %[2]s the file, %[3]s the environment, %[4]d its theorems
	theoryLeanOKLogFmt = "dev_proof_preflight: %[1]s %[2]s checks in Lean (Axle, %[3]s): %[4]d theorem(s), every declaration elaborates%[5]s"
	// %[5]s the failed declarations, %[6]s Axle's errors
	theoryLeanFailedLogFmt = "dev_proof_preflight: %[1]s %[2]s does not check in Lean (Axle, %[3]s): %[4]d theorem(s); failed: %[5]s — %[6]s"
	// %[2]s the file, %[3]s why
	theoryLeanUncheckedLogFmt = "dev_proof_preflight: %[1]s %[2]s could not be checked in Lean: %[3]s"
	theoryLeanSorry           = "the file holds sorry"
	theoryLeanStoredNote      = " (checked before, same text)"
	theoryLeanParallel        = 4
)

// theoryLeanSections: the theory's .lean files, one section each (the last one per file, as
// the planner takes them), by name — each one's content the file's text, without the section's
// "## FILE:" (or "## MODULE:") line, which dev_extract_file_sections keeps and Lean cannot read,
// and without the light files' listing the theory ends with.
func theoryLeanSections(theory string) []devFileSection {
	last := map[string]devFileSection{}
	for _, s := range dev_extract_file_sections(theory) {
		if strings.HasSuffix(s.path, ".lean") {
			if first, rest, ok := strings.Cut(s.content, "\n"); ok && (strings.Contains(first, "## FILE") || strings.Contains(first, "## MODULE")) {
				s.content = strings.TrimSpace(rest)
			}
			// the theory's last section runs on into the listing of light files ref_theorize
			// appends (step 4), which is no Lean: 12/21 10:31:20 ValidationVocabularyMetaSchema.lean
			// (einsteinOS, the carried theory's last module) and 12:43:32 GapSubmessageEncoding.lean
			// (Fast-DDS, the last file theorized) failed "-:913:0 / -:318:0: unexpected token '[';
			// expected command" on that line, and their repairs were asked for a file that is right
			if i := strings.Index(s.content, theoryLightFilesHeader); i >= 0 {
				s.content = strings.TrimSpace(s.content[:i])
			}
			last[s.path] = s
		}
	}
	var out []devFileSection
	for _, s := range last {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

var (
	// a top-level declaration's first line, and its name
	leanDeclStartRe = regexp.MustCompile(`^(?:@\[[^\]]*\]\s*)?(?:(?:private|protected|noncomputable|partial|unsafe|nonrec)\s+)*(?:theorem|lemma|def|abbrev|instance|structure|inductive|class|example|opaque|axiom)\b\s*([^\s:({\[]*)`)
	// an error's position: "-:<line>:<col>"
	leanErrPosRe = regexp.MustCompile(`^-:(\d+):\d+`)
)

// leanDeclAt: the declaration line n (1-based) of lines falls in — the nearest line above it,
// or it, that starts at column 0 and is not empty; "" when that line opens no declaration.
func leanDeclAt(lines []string, n int) string {
	for i := n - 1; i >= 0; i-- {
		if i >= len(lines) {
			continue
		}
		l := lines[i]
		if strings.TrimSpace(l) == "" || l[0] == ' ' || l[0] == '\t' {
			continue
		}
		if m := leanDeclStartRe.FindStringSubmatch(l); m != nil {
			if m[1] == "" {
				return "example@" + strconv.Itoa(i+1)
			}
			return m[1]
		}
		return ""
	}
	return ""
}

// axleContent: the content Axle says it elaborated (its header put in front), or "".
func axleContent(response string) string {
	resp := strings.TrimSpace(response)
	if strings.HasPrefix(resp, "[pid") {
		if i := strings.Index(resp, "] "); i >= 0 {
			resp = strings.TrimSpace(resp[i+2:])
		}
	}
	var m struct {
		Content string `json:"content"`
	}
	if json.Unmarshal([]byte(resp), &m) != nil {
		return ""
	}
	return m.Content
}

// leanFailedDecls: the declarations Axle's errors fall in — positions read against the content
// Axle answered with, or, when it gave none, against what was sent.
func leanFailedDecls(sent, response string, errs []string) []string {
	content := axleContent(response)
	if content == "" {
		content = sent
	}
	lines := strings.Split(content, "\n")
	seen := map[string]bool{}
	var out []string
	for _, e := range errs {
		m := leanErrPosRe.FindStringSubmatch(strings.TrimSpace(e))
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		if d := leanDeclAt(lines, n); d != "" && d != leanCheckName && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

func leanTextSHA(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

// theoryLeanChecksDir: where a check that passed is kept by the text's sha — the crash
// directory when one is set, else ~/.einsteinos/lean_checked — so a restart does not send the
// same text to Axle again (a file takes up to the 120 s Axle is given).
var theoryLeanChecksDir = func() string {
	if d := crashDir(); d != "" {
		return filepath.Join(d, "lean_checked")
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(h, ".einsteinos", "lean_checked")
}

func theoryLeanStored(sha string) bool {
	d := theoryLeanChecksDir()
	if d == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(d, sha+".ok"))
	return err == nil
}

func theoryLeanStore(sha, file string) {
	d := theoryLeanChecksDir()
	if d == "" || os.MkdirAll(d, 0o755) != nil {
		return
	}
	os.WriteFile(filepath.Join(d, sha+".ok"), []byte(file+"\n"), 0o644)
}

// theoryLeanStoreFailed keeps a check Axle answered with errors, by the text's sha, so a
// restart that gets no answer from Axle on the same text does not take it for unchecked. 12/24
// 01:56 the run restarted after the five files of commit 11 had failed at 23:30:01; at 02:18 Axle
// answered none of them, and with no failure of theirs in the restarted process they would have
// gone to the units as at 00:37.
func theoryLeanStoreFailed(c theoryLeanCheck) {
	d := theoryLeanChecksDir()
	if d == "" || os.MkdirAll(d, 0o755) != nil {
		return
	}
	if b, err := json.Marshal(c); err == nil {
		os.WriteFile(filepath.Join(d, c.SHA+".fail"), b, 0o644)
	}
}

// theoryLeanStoredFailed: the failing check kept for the text's sha
func theoryLeanStoredFailed(sha string) (theoryLeanCheck, bool) {
	d := theoryLeanChecksDir()
	if d == "" {
		return theoryLeanCheck{}, false
	}
	b, err := os.ReadFile(filepath.Join(d, sha+".fail"))
	if err != nil {
		return theoryLeanCheck{}, false
	}
	var c theoryLeanCheck
	if json.Unmarshal(b, &c) != nil || c.SHA != sha || !c.Usable || c.OK {
		return theoryLeanCheck{}, false
	}
	return c, true
}

// checkTheoryLeanFile checks one section's text.
func checkTheoryLeanFile(file, text string) theoryLeanCheck {
	c := theoryLeanCheck{File: file, SHA: leanTextSHA(text)}
	if ContainsSorry(text) {
		c.Usable = true
		c.Errors = []string{theoryLeanSorry}
		for _, n := range TheoremNames(text) {
			if ContainsSorry(leanDeclText(text, n)) {
				c.Failed = append(c.Failed, n)
			}
		}
		return c
	}
	if theoryLeanStored(c.SHA) {
		c.Usable, c.OK, c.Stored = true, true, true
		return c
	}
	resp := leanCheckText(text)
	ok, msg, usable := AxleVerdict(resp)
	c.Usable = usable
	if !usable {
		why := "no answer from Axle"
		if strings.TrimSpace(resp) != "" {
			why = "Axle's answer was not a verification result: " + tailText(resp, 300)
		}
		c.Errors = []string{why}
		return c
	}
	if ok {
		c.OK = true
		theoryLeanStore(c.SHA, file)
		return c
	}
	c.Errors = AxleErrors(resp)
	if len(c.Errors) == 0 {
		c.Errors = []string{msg}
	}
	c.Failed = leanFailedDecls(text+"\n\ntheorem "+leanCheckName+" : True := trivial\n", resp, c.Errors)
	theoryLeanStoreFailed(c)
	return c
}

// leanDeclText: the lines of the declaration named name, from its first line to the next line at
// column 0 that is not empty ("" when the file has none of that name).
func leanDeclText(text, name string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		m := leanDeclStartRe.FindStringSubmatch(l)
		if m == nil || m[1] != name {
			continue
		}
		j := i + 1
		for j < len(lines) && (strings.TrimSpace(lines[j]) == "" || lines[j][0] == ' ' || lines[j][0] == '\t') {
			j++
		}
		return strings.Join(lines[i:j], "\n")
	}
	return ""
}

// theoryLeanChecks: the kernel's latest check of each theory file, by file
var theoryLeanChecks = struct {
	sync.Mutex
	m map[string]theoryLeanCheck
}{m: map[string]theoryLeanCheck{}}

// checkTheoryLean checks every .lean section of the theory, theoryLeanParallel at a time,
// records each in the proof ledger and logs it; it gives the checks by file name.
func checkTheoryLean(repo, theory string) []theoryLeanCheck {
	secs := theoryLeanSections(theory)
	out := make([]theoryLeanCheck, len(secs))
	var wg sync.WaitGroup
	sem := make(chan struct{}, theoryLeanParallel)
	for i, s := range secs {
		wg.Add(1)
		go func(i int, s devFileSection) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = checkTheoryLeanFile(s.path, s.content)
		}(i, s)
	}
	wg.Wait()
	for i, c := range out {
		out[i] = theoryLeanRecordCheck(repo, secs[i].content, c)
	}
	return out
}

// theoryLeanRecordCheck: the check of a theory file's text is the kernel's latest check of that
// file, recorded in the proof ledger and logged; it gives the check with its theorems counted
func theoryLeanRecordCheck(repo, text string, c theoryLeanCheck) theoryLeanCheck {
	theorems := TheoremNames(text)
	c.Theorems = len(theorems)
	theoryLeanChecks.Lock()
	theoryLeanChecks.m[c.File] = c
	theoryLeanChecks.Unlock()
	Proofs.RecordFileCheck(theorems, c)
	switch {
	case !c.Usable:
		log.Printf(theoryLeanUncheckedLogFmt, repo, c.File, strings.Join(c.Errors, "; "))
	case c.OK:
		note := ""
		if c.Stored {
			note = theoryLeanStoredNote
		}
		log.Printf(theoryLeanOKLogFmt, repo, c.File, leanCheckEnvironment, len(theorems), note)
	default:
		log.Printf(theoryLeanFailedLogFmt, repo, c.File, leanCheckEnvironment, len(theorems),
			strings.Join(c.Failed, ", "), proofTrunc(strings.Join(c.Errors, " | "), 1200))
	}
	return c
}

// theoryLeanFailedNames: the declarations the checks found failing, as file: names
func theoryLeanFailedNames(checks []theoryLeanCheck) []string {
	var out []string
	for _, c := range checks {
		if c.Usable && !c.OK {
			out = append(out, fmt.Sprintf("%s: %s", c.File, strings.Join(c.Failed, ", ")))
		}
	}
	return out
}

const (
	// %[1]s the environment
	theoryLeanStatusHead = "[PROOF STATUS] the unit's theory files, each checked whole by the kernel through Axle (%[1]s) before any unit ran:\n"
	// %[1]s the file, %[2]d its theorems
	theoryLeanStatusOKFmt = "  %[1]s CHECKED: every declaration elaborates (%[2]d theorem(s))\n"
	// %[3]s the declarations, %[4]s Axle's errors
	theoryLeanStatusFailedFmt = "  %[1]s FAILED: %[3]s — %[4]s\n"
	// %[2]s why
	theoryLeanStatusUncheckedFmt = "  %[1]s UNCHECKED: %[2]s\n"
	// %[1]s the failing declarations by file; "proof_failed:" is what classify_dev_failure reads
	theoryLeanReviewFailFmt = "FAIL: proof_failed: the kernel's Axle check of the unit's theory files: %[1]s"
)

// unitLeanFiles: the .lean files of a unit's modules ("SchemaValidation.lean#items: …" is the
// file SchemaValidation.lean), each once.
func unitLeanFiles(modules []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range modules {
		f := strings.TrimSpace(m)
		if i := strings.Index(f, "#"); i >= 0 {
			f = strings.TrimSpace(f[:i])
		}
		if strings.HasSuffix(f, ".lean") && !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

// unitLeanChecks: the kernel's checks of the unit's files ("" files it has none of are left out)
func unitLeanChecks(modules []string) []theoryLeanCheck {
	theoryLeanChecks.Lock()
	defer theoryLeanChecks.Unlock()
	var out []theoryLeanCheck
	for _, f := range unitLeanFiles(modules) {
		if c, ok := theoryLeanChecks.m[f]; ok {
			out = append(out, c)
		}
	}
	return out
}

// theoryLeanStatus: what the kernel measured of the unit's theory files, as a prompt block
// ("" when it checked none of them). A unit's conversation and its review are given it with the
// proof ledger's table (51945f22), which holds only the marked proofs and so was empty for a
// theory of bare .lean files: 12/21 unit u47cf55cfbe's two reviews (5d5add1d, 3d153ced) were
// told nothing of SchemaValidation.lean's proofs and spent 244 tool calls and two hours checking
// them through Axle themselves.
func theoryLeanStatus(modules []string) string {
	cs := unitLeanChecks(modules)
	if len(cs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf(theoryLeanStatusHead, leanCheckEnvironment))
	for _, c := range cs {
		switch {
		case !c.Usable:
			b.WriteString(fmt.Sprintf(theoryLeanStatusUncheckedFmt, c.File, proofTrunc(strings.Join(c.Errors, "; "), 200)))
		case c.OK:
			b.WriteString(fmt.Sprintf(theoryLeanStatusOKFmt, c.File, c.Theorems))
		default:
			b.WriteString(fmt.Sprintf(theoryLeanStatusFailedFmt, c.File, c.Theorems, strings.Join(c.Failed, ", "),
				proofTrunc(strings.Join(c.Errors, " | "), 400)))
		}
	}
	return b.String()
}

// theoryLeanReviewVerdict: a review's PASS made a FAIL when the kernel's own check found one of
// the unit's theory files failing — what the review wrote about Lean is not an input (51945f22)
// ("" when none fails).
func theoryLeanReviewVerdict(modules []string) string {
	var failed []theoryLeanCheck
	for _, c := range unitLeanChecks(modules) {
		if c.Usable && !c.OK {
			failed = append(failed, c)
		}
	}
	if len(failed) == 0 {
		return ""
	}
	return fmt.Sprintf(theoryLeanReviewFailFmt, strings.Join(theoryLeanFailedNames(failed), "; "))
}
