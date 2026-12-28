package kernel

// theory_lean_fix.go — a theory .lean file the kernel's check rejects is repaired before any
// unit runs, as dev_proof_preflight (51945f22) repairs a marked proof: a proof_fix conversation
// is given the failing declarations with Axle's errors and the file, and the kernel takes what
// it answers only after checking the file whole through Axle itself and finding every line
// outside the failing declarations' proofs as it was — their statements included, and every
// definition the statements stand on. The budget spent, the pipeline stops naming them.
// 12/21 SchemaValidation.lean's objA_plain failed in Axle, and the fix was made by unit
// u47cf55cfbe's reviews in the dev branch's .einsteinOS/theory.md (01:40-03:45), which turned
// the unit's PASS into a FAIL and started a fix attempt for it.

import (
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	// %[1]s the file, %[2]s its failing declarations, %[3]s the environment, %[4]s Axle's
	// errors, %[5]s the file
	theoryFixFileFmt = "### %[1]s\nfailing: %[2]s\naxle errors (%[3]s):\n%[4]s\nthe file:\n```lean\n%[5]s\n```\n\n"
	// how the kernel reads the answer
	theoryFixAnswerFact = "[ANSWER] the kernel reads the file of each name above that is left at /mnt/user-data/outputs/<name> (create_file), checks it whole through Axle, and takes it into the theory only when every line outside the theorems' proofs is the file's above, unchanged: each theorem's statement, every definition; a name written «name» is that name.\n"
	// %[1]d the round, %[2]d declarations, %[3]d files
	theoryFixWhatFmt = "第 %[1]d 轮，Axle 拒绝了 %[3]d 个文件里的 %[2]d 个声明"
	theoryFixWhere   = "理论里 Axle 拒绝的 .lean 文件"
	// %[1]s repo, %[2]s file, %[3]d round, %[4]s why
	theoryFixRejectedLogFmt = "dev_repair_proofs: %[1]s %[2]s from round %[3]d not taken: %[4]s"
	theoryFixPatchedLogFmt  = "dev_repair_proofs: %[1]s %[2]s from round %[3]d taken into the theory (the kernel checked it whole through Axle; nothing outside the theorems' proofs changed; failing were %[4]s)"
	theoryFixNoFileWhy      = "no file of that name was left at /mnt/user-data/outputs"
	// %[1]s the line where the two differ first: was, now
	theoryFixOutsideWhyFmt = "a line outside the proofs of the theorems (%[1]s) changed: %[2]q became %[3]q"
	theoryFixStillWhyFmt   = "it does not check whole through Axle: %[1]s"
	// %[1]s the failing declarations, %[2]s the line put in
	theoryFixPutInWhyFmt = "a line put in outside the proofs of the theorems (%[1]s) changes how the file reads or leaves a proof open: %[2]q"
	// %[1]d the round before, %[2]s the file, %[3]s why its answer was not taken
	theoryFixBeforeFmt = "round %[1]d's answer of %[2]s was not taken: %[3]s\n\n"
	theoryFixBeforeMax = 3000
	// %[1]s repo, %[2]d rounds, %[3]s the failing declarations by file
	theoryLeanBlockedFmt = "dev_from_theorems: proof gate BLOCKED for %[1]s after %[2]d repair rounds — the theory's .lean files do not check in Lean: %[3]s"
)

// theoryFileFixRunner runs one proof_fix conversation to its end and gives the files it left in
// /mnt/user-data/outputs, by name. A var so tests can stand in for the conversation. The
// conversation's id is read after it ended, as ref_theorize_leaf reads it: 12/21 10:31-13:13
// the four repair conversations (74305e2c, 676b7154, e4955e02, 23b363d3) were registered with no
// role and no file of theirs was looked for (no chunk_files line), their id read right after
// the fork, before the conversation had one, and every file was "not taken: no file of that
// name was left at /mnt/user-data/outputs" — both pipelines blocked at 12:24:00 and 13:13:33.
var theoryFileFixRunner = func(pid int64, repo, role string, attempt int, prompt string) map[string]string {
	child, err := theoryFixForkFn(prompt, role)
	if err != nil {
		log.Printf("dev_repair_proofs: proof_fix child failed: %v", err)
		return nil
	}
	theoryFixWaitFn(child)
	convID := theoryFixConvIDFn(child)
	if convID == "" {
		log.Printf("dev_repair_proofs: %s %s: the conversation has no id after it ended — its files cannot be read", repo, role)
		return nil
	}
	RegisterConv(pid, convID, repo, role, attempt)
	ConvDone(convID, "done")
	out := map[string]string{}
	for _, f := range theoryFixFilesFn(convID) {
		out[f.Name] = string(f.Content)
	}
	return out
}

// the conversation's fork, wait, id and files, as theoryFileFixRunner uses them; vars for tests
var (
	theoryFixForkFn   = func(prompt, role string) (int64, error) { return ForkWithRole(prompt, ".", role) }
	theoryFixWaitFn   = Wait
	theoryFixConvIDFn = func(pid int64) string {
		if m := getMeta(pid); m != nil {
			return m.ConvID
		}
		return ""
	}
	theoryFixFilesFn = chunkFilesFor
)

// leanEscapedIdentRe: an identifier written between « and », which Lean reads as the identifier
var leanEscapedIdentRe = regexp.MustCompile(`«([^«»\n]+)»`)

// leanUnescapeIdents: the text with every «name» written name — the same identifier to Lean, so
// a repair that only escapes a name a definition uses changes no definition. 12/21
// AgentInvocationContext.lean's "| transfer (to : String)" does not parse where Axle runs it
// ("to" is a keyword there), StepEnd is not defined and seven theorems after it fail; both
// repairs wrote "| transfer («to» : String)" and checked every proof under it unchanged —
// 74305e2c left it as the file, 676b7154 as AgentInvocationContext.proposed.lean "so that the
// kernel does not reject it for a changed definition".
func leanUnescapeIdents(text string) string {
	return leanEscapedIdentRe.ReplaceAllString(text, "$1")
}

// leanSkeleton: the file's lines with each named declaration's proof taken out — the
// declaration's lines up to its first ":=" kept, whitespace made one — so two files with the
// same skeleton differ only in those proofs.
func leanSkeleton(text string, names []string) []string {
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	lines := strings.Split(strings.TrimRight(leanUnescapeIdents(text), "\n \t"), "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		l := strings.TrimRight(lines[i], " \t")
		m := leanDeclStartRe.FindStringSubmatch(l)
		if m == nil || !(want[m[1]] || leanDecidableInstance(l)) {
			out = append(out, l)
			continue
		}
		j := i + 1
		for j < len(lines) && (strings.TrimSpace(lines[j]) == "" || lines[j][0] == ' ' || lines[j][0] == '\t') {
			j++
		}
		decl := strings.Join(lines[i:j], "\n")
		if k := strings.Index(decl, ":="); k >= 0 {
			decl = decl[:k]
		}
		out = append(out, "<"+m[1]+": "+strings.Join(strings.Fields(decl), " ")+">")
		// the blank lines a declaration ends with are not its proof
		for j > i+1 && strings.TrimSpace(lines[j-1]) == "" {
			j--
		}
		i = j - 1
	}
	return out
}

// leanDecidableInstanceRe: an instance of Decidable, whose body is held like a theorem's proof —
// any two instances of Decidable p are equal, so how one decides changes nothing a theorem
// states. 12/24 04:32 and 06:11 both repairs of StyleCopyright.lean were "not taken: a line
// outside the proofs … changed: \"| nil => exact isTrue True.intro\" became …": the failing
// lines were the body of "instance : Decidable (hasPrefix pre s) := by", whose induction
// generalizing s no longer gives ih as a function in lean 4.35, and no repair could change them.
var leanDecidableInstanceRe = regexp.MustCompile(`^(?:@\[[^\]]*\]\s*)?(?:(?:private|protected|noncomputable|scoped|local)\s+)*instance\b`)

// leanDecidableTypeRe: a type that is an instance of Decidable
var leanDecidableTypeRe = regexp.MustCompile(`^\s*Decidable(?:Pred|Rel|Eq)?(?:[^A-Za-z0-9_'.!?]|$)`)

// leanDecidableInstance: the line starts an instance whose type — after the first ":" outside its
// binders' brackets — is Decidable. 12/25 02:13 StyleCopyright.lean's repair was "not taken: …
// \"instance (headerChars content : List Char) : Decidable (HasHeader headerChars content) :=\"
// became … := by\"": the first ":" of the line is its binder's, and the instance was not taken
// for one of Decidable.
func leanDecidableInstance(l string) bool {
	loc := leanDecidableInstanceRe.FindStringIndex(l)
	if loc == nil {
		return false
	}
	rest, depth := l[loc[1]:], 0
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ':':
			if depth == 0 && !strings.HasPrefix(rest[i:], ":=") {
				return leanDecidableTypeRe.MatchString(rest[i+1:])
			}
		}
	}
	return false
}

// leanIdentRune: a character that, beside another such, Lean reads into the same token — so the
// whitespace between two of them is meaningful and all other whitespace is not.
func leanIdentRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' || r == '\'' || r == '.' || r == '!' || r == '?'
}

// leanLineKey: a skeleton line as Lean reads it. 12/23 05:51 fc5d2897 repaired
// RtpsMessageTypesStandalone.lean, whose "|.PAD=>0x01|.ACKNACK=>0x06…" does not parse, by
// writing "| .PAD => 0x01| .ACKNACK => 0x06…", and it was "not taken: a line outside the
// proofs … changed". A run of whitespace is kept (as one space) only between two characters
// that would otherwise join into one token: "f x" stays apart from "fx", "x .f" from "x.f".
func leanLineKey(l string) string {
	var b strings.Builder
	rs := []rune(strings.TrimSpace(l))
	for i := 0; i < len(rs); i++ {
		if !unicode.IsSpace(rs[i]) {
			b.WriteRune(rs[i])
			continue
		}
		j := i
		for j < len(rs) && unicode.IsSpace(rs[j]) {
			j++
		}
		if i > 0 && j < len(rs) && leanIdentRune(rs[i-1]) && leanIdentRune(rs[j]) {
			b.WriteByte(' ')
		}
		i = j - 1
	}
	return b.String()
}

// leanCommandChangesReadingRe: a command that, put in a file, changes what the lines already
// there mean or what proves them — an axiom, a hole, syntax, an instance, a scope, an option.
var leanCommandChangesReadingRe = regexp.MustCompile(`^\s*(?:@\[[^\]]*\]\s*)*(?:(?:private|protected|noncomputable|partial|unsafe|local|scoped)\s+)*(axiom|axioms|notation|macro|macro_rules|syntax|elab|elab_rules|infix|infixl|infixr|prefix|postfix|instance|attribute|deriving|set_option|opaque|namespace|section|end|open|export|universe|variable|import|initialize|builtin_initialize)\b`)

// leanHoleRe: a proof left open, or an implementation put under another name
var leanHoleRe = regexp.MustCompile(`\b(sorry|admit|implemented_by|extern)\b`)

// leanCodePart: the line without its comments, given how deep in block comments ("/- … -/",
// nested) the line starts; and how deep it ends.
func leanCodePart(l string, depth int) (string, int) {
	var b strings.Builder
	for i := 0; i < len(l); i++ {
		switch {
		case depth > 0 && strings.HasPrefix(l[i:], "-/"):
			depth--
			i++
		case strings.HasPrefix(l[i:], "/-"):
			depth++
			i++
		case depth > 0:
		case strings.HasPrefix(l[i:], "--"):
			return b.String(), depth
		default:
			b.WriteByte(l[i])
		}
	}
	return b.String(), depth
}

// leanCodeLines: the lines as Lean reads them for what they declare — each without its comments,
// and those that hold nothing else left out. 12/25 02:13 GenaiModel.lean was not taken, as at
// 12/24 04:06 and 05:28, with "unexpected token '/--'; expected 'lemma'" at line 101: the doc
// comment "/-- `Scrub` compacts the JSON body …-/" of lines 97–99 documents nothing, and the
// one repair of it, making it a plain comment, is a change of a line outside the proofs.
func leanCodeLines(lines []string) []string {
	var out []string
	depth := 0
	for _, l := range lines {
		var code string
		code, depth = leanCodePart(l, depth)
		if strings.TrimSpace(code) != "" {
			out = append(out, code)
		}
	}
	return out
}

// theoryFixOutside: why the answer changes more than the proofs of the failing declarations
// ("" when it does not). Every line of the file outside those proofs is in the answer, in its
// order, as Lean reads it (leanLineKey); between them the answer may put in declarations of its
// own — 12/23 05:28 ab96ab04 made CLIUtils.lean's statement "h : ext = p.takeRight ext.length"
// elaborate in lean-4.35.0, which has no String.takeRight, by putting a definition of it before
// "namespace CLIUtils", and it was "not taken: … \"namespace CLIUtils\" became \"/-- Compatibility
// shim…\"" (the line-by-line comparison saw every line after it moved); 05:36 31913687 rewrote
// the statement instead, rightly not taken. What is put in may not be a command that changes
// how the lines already there read (leanCommandChangesReadingRe) or leave a proof open (leanHoleRe).
func theoryFixOutside(was, now string, failing []string) string {
	a, b := leanCodeLines(leanSkeleton(was, failing)), leanCodeLines(leanSkeleton(now, failing))
	names := proofTrunc(strings.Join(failing, ", "), 200)
	// first every line of the file found in the answer, in order: a line not found is a change,
	// and the lines after it are not taken for lines put in
	putIn := make([]bool, len(b))
	i, lastMatch := 0, -1
	for j, l := range b {
		if i < len(a) && leanLineKey(a[i]) == leanLineKey(l) {
			i++
			lastMatch = j
			continue
		}
		putIn[j] = true
	}
	if i < len(a) {
		y := ""
		if lastMatch+1 < len(b) {
			y = b[lastMatch+1]
		}
		return fmt.Sprintf(theoryFixOutsideWhyFmt, names, proofTrunc(a[i], 160), proofTrunc(y, 160))
	}
	// then what was put in, read without its comments
	depth := 0
	for j, l := range b {
		var code string
		code, depth = leanCodePart(l, depth)
		if putIn[j] && (leanCommandChangesReadingRe.MatchString(code) || leanHoleRe.MatchString(code)) {
			return fmt.Sprintf(theoryFixPutInWhyFmt, names, proofTrunc(l, 160))
		}
	}
	return ""
}

// dev_repair_theory_files: one round of repair of the failing files; it gives the theory with
// every answer the kernel took.
// It gives too why each file's answer was not taken, for the next round: 12/24 GenaiModel.lean's
// round 1 (04:06) was refused for "decide failed to reduce … containsSubstr", and round 2 (05:28),
// a new conversation shown only the file and its first errors, was refused for the same.
func dev_repair_theory_files(pid int64, repo, theory string, failed []theoryLeanCheck, attempt int, before map[string]string) (string, map[string]string) {
	secs := map[string]string{}
	for _, s := range theoryLeanSections(theory) {
		secs[s.path] = s.content
	}
	var p strings.Builder
	decls := 0
	for _, c := range failed {
		decls += len(c.Failed)
		p.WriteString(fmt.Sprintf(theoryFixFileFmt, c.File, strings.Join(c.Failed, ", "), leanCheckEnvironment,
			strings.Join(c.Errors, "\n"), secs[c.File]))
		if why := before[c.File]; why != "" {
			p.WriteString(fmt.Sprintf(theoryFixBeforeFmt, attempt-1, c.File, why))
		}
	}
	whyNot := map[string]string{}
	// the done line every theory conversation is given (theorizeFacts): 12/21 74305e2c had its
	// files in place at round 1 and ran to max_rounds=15 (10:31-12:06), 676b7154 and the two
	// Fast-DDS repairs to three idle rounds, none of them told how to end
	p.WriteString(theoryFixAnswerFact + axleFacts() + DoneInstruction())
	// the work goes where the kernel reads it, the sandbox's outputs, not einsteinOS/theory:
	// 12/21 74305e2c, told its proofs go to "chen-daqi312/moonds 的 einsteinOS/theory",
	// committed them at /tmp/moonds_push (46688a2) and spent rounds 9-15 on git push and
	// GITHUB_TOKEN (21 of its commands not run for touching credentials), its files left at
	// /mnt/user-data/outputs since round 1
	prompt := BaguFor(WorkProof, theoryFixWhere, fmt.Sprintf(theoryFixWhatFmt, attempt, decls, len(failed)), p.String(), fmt.Sprint(decls), TheoryOutputsDir)
	role := fmt.Sprintf("proof_fix_%d", attempt)
	log.Printf("dev_repair_proofs: %s round %d, %d file(s): %v (%d bytes prompt)", repo, attempt, len(failed), theoryLeanFailedNames(failed), len(prompt))
	answers := theoryFileFixRunner(pid, repo, role, attempt, prompt)
	for _, c := range failed {
		now, ok := answers[c.File]
		if !ok {
			log.Printf(theoryFixRejectedLogFmt, repo, c.File, attempt, theoryFixNoFileWhy)
			whyNot[c.File] = theoryFixNoFileWhy
			continue
		}
		was := secs[c.File]
		if why := theoryFixOutside(was, now, TheoremNames(was)); why != "" {
			log.Printf(theoryFixRejectedLogFmt, repo, c.File, attempt, why)
			whyNot[c.File] = why
			continue
		}
		if chk := checkTheoryLeanFile(c.File, strings.TrimSpace(now)); !chk.OK {
			log.Printf(theoryFixRejectedLogFmt, repo, c.File, attempt,
				fmt.Sprintf(theoryFixStillWhyFmt, proofTrunc(strings.Join(chk.Errors, " | "), 600)))
			whyNot[c.File] = fmt.Sprintf(theoryFixStillWhyFmt, proofTrunc(strings.Join(chk.Errors, "\n"), theoryFixBeforeMax))
			continue
		}
		if i := strings.LastIndex(theory, was); i >= 0 && was != "" {
			theory = theory[:i] + strings.TrimSpace(now) + theory[i+len(was):]
			log.Printf(theoryFixPatchedLogFmt, repo, c.File, attempt, strings.Join(c.Failed, ", "))
		}
	}
	return theory, whyNot
}

// theoryLeanPreflight: the theory's .lean files checked, the failing ones repaired up to
// maxRepair rounds; an error names what still fails. A file Axle never answered on does not
// block: an outage is not evidence that a proof is wrong. But a file Axle found failing — in this
// run or, kept on disk, an earlier one — stays failing while Axle gives no answer on the same
// text, and the kernel waits for Axle before it
// spends a repair round on it. 12/24 00:19–00:37 Axle answered nothing: the four repairs of
// GenaiModel, HttprrCore, HttprrRoundtrip and HttprrTrace could not be checked and were not
// taken, the files that had failed at 23:30:01 came back "could not be checked", and the
// pipeline planned its units from them as if they checked.
func theoryLeanPreflight(pid int64, repo, branch, theory string, maxRepair int) (string, error) {
	known := map[string]theoryLeanCheck{} // the failing checks Axle answered, by the text's SHA
	waits := 0
	var whyNot map[string]string  // why the last round's answer of each file was not taken
	escTried := map[string]bool{} // the texts the kernel has escaped keywords in (theoryLeanEscapeKeywords)
	for attempt := 0; ; {
		var failed []theoryLeanCheck
		unanswered := 0
		for _, c := range checkTheoryLean(repo, theory) {
			switch {
			case c.Usable && !c.OK:
				known[c.SHA] = c
				failed = append(failed, c)
			case !c.Usable:
				k, ok := known[c.SHA]
				if !ok {
					// a failure of the same text kept by an earlier run (theoryLeanStoreFailed)
					if k, ok = theoryLeanStoredFailed(c.SHA); ok {
						k.File = c.File
						known[c.SHA] = k
					}
				}
				if ok {
					log.Printf(theoryLeanStillFailingLogFmt, repo, c.File, strings.Join(k.Failed, ", "))
					failed = append(failed, k)
					unanswered++
				}
			}
		}
		if len(failed) == 0 {
			return theory, nil
		}
		if unanswered > 0 && waits < theoryLeanAxleWaits {
			waits++
			log.Printf(theoryLeanAxleWaitLogFmt, repo, unanswered, theoryLeanAxleWait, waits, theoryLeanAxleWaits)
			theoryLeanSleep(theoryLeanAxleWait)
			continue
		}
		waits = 0
		if t, f := theoryLeanEscapeKeywords(repo, theory, failed, escTried); t != theory {
			theory, failed = t, f
			theoryLeanStoreChanged(repo, branch, theory)
			if len(failed) == 0 {
				return theory, nil
			}
		}
		if attempt >= maxRepair {
			return theory, fmt.Errorf(theoryLeanBlockedFmt, repo, maxRepair, strings.Join(theoryLeanFailedNames(failed), "; "))
		}
		patched, why := dev_repair_theory_files(pid, repo, theory, failed, attempt+1, whyNot)
		whyNot = why
		if patched != theory {
			theory = patched
			theoryLeanStoreChanged(repo, branch, theory)
		}
		attempt++
	}
}

// theoryLeanStoreChanged: a theory the preflight changed is the commit's theory — in the
// kernel's record, on einsteinOS/theory and on the dev branch
func theoryLeanStoreChanged(repo, branch, theory string) {
	theorem_replace_last(repo, theory)
	// the changed files are the commit's theory on einsteinOS/theory too: a later commit carries
	// its modules from there (theory_carry.go), and would carry the failing proof again and
	// repair it again
	if sha := theorem_last_sha(repo); sha != "" {
		if owner, name, ok := strings.Cut(repo, "/"); ok {
			storeComposedTheoryFn(owner, name, sha, sha, theory)
		}
	}
	if serr := dev_store_theory(theory, repo, branch); serr != nil {
		log.Printf("dev_proof_preflight: %v", serr)
	}
}

const (
	// %[1]s repo, %[2]s the file, %[3]s its failing declarations
	theoryLeanStillFailingLogFmt = "dev_proof_preflight: %[1]s %[2]s: no answer from Axle on the text it found failing (%[3]s) — still failing"
	// %[1]s repo, %[2]d the files, %[3]v the wait, %[4]d of %[5]d
	theoryLeanAxleWaitLogFmt = "dev_proof_preflight: %[1]s: Axle gave no answer on %[2]d file(s) it had found failing — waiting %[3]v for it (%[4]d of %[5]d) before a repair round is spent"
	theoryLeanAxleWaits      = 6
)

// theoryLeanAxleWait: how long the preflight waits for Axle between checks; theoryLeanSleep
// waits it (tests do not)
var (
	theoryLeanAxleWait = 5 * time.Minute
	theoryLeanSleep    = time.Sleep
)
