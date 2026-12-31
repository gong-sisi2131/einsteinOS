package kernel

// fdds_script: what the live conversation's tool calls write in its sandbox and which of what it
// wrote a later call runs — read from the calls themselves (their inputs), nothing run.  12/31
// 03:41-03:44 in the lobby 66684a67 wrote /tmp/decide.sh (its 27th call) and 632203f7
// /home/claude/decide.py, "Mahjong decision engine" (its 23rd and 25th), and ran it on the sample's
// state lines; the priming message said "no script of yours chooses or pushes"
// (FddsSazDecisionYours).  The person, 12/21: 本地只是作为.format(arg).

import (
	"encoding/json"
	"log"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// fddsWriteRe: a file written by a heredoc — `cat > P <<`, `cat >> P <<`, `tee P <<`, `tee -a P <<`.
var fddsWriteRe = regexp.MustCompile(`(?:\bcat\s*>>?|\btee(?:\s+-a)?)\s*([^\s;&|<>'"]+)\s*<<`)

// fddsScriptsWritten: the files a tool call writes — create_file's and str_replace's path, a
// bash_tool command's heredoc targets.
func fddsScriptsWritten(tool, inputJSON string) []string {
	var in struct {
		Path    string `json:"path"`
		Command string `json:"command"`
	}
	if json.Unmarshal([]byte(inputJSON), &in) != nil {
		return nil
	}
	var out []string
	switch tool {
	case "create_file", "str_replace":
		if in.Path != "" {
			out = append(out, in.Path)
		}
	}
	for _, m := range fddsWriteRe.FindAllStringSubmatch(in.Command, -1) {
		out = append(out, m[1])
	}
	return out
}

// fddsScriptRan: which of the files written (scripts) a bash_tool command runs — its path, ./ and its
// name, or its name after an interpreter (python3, python, bash, sh) — not the command writing it;
// "" for none.
func fddsScriptRan(inputJSON string, scripts []string) string {
	var in struct {
		Command string `json:"command"`
	}
	if json.Unmarshal([]byte(inputJSON), &in) != nil || in.Command == "" {
		return ""
	}
	cmd := fddsWriteRe.ReplaceAllString(fddsWithoutHeredocs(in.Command), "<<") // a heredoc's target is written, not run
	for _, s := range scripts {
		base := path.Base(s)
		pats := []string{regexp.QuoteMeta(s), `\./` + regexp.QuoteMeta(base), `(?:python3?|bash|sh)\s+` + regexp.QuoteMeta(base)}
		for _, p := range pats {
			if regexp.MustCompile(`(?:^|[\s;&|(` + "`" + `])` + p + `(?:$|[\s;&|)])`).MatchString(cmd) {
				return s
			}
		}
	}
	return ""
}

// fddsHeredocRe: a heredoc's start, its delimiter quoted or not.
var fddsHeredocRe = regexp.MustCompile(`<<-?\s*['"]?([A-Za-z_][A-Za-z0-9_]*)['"]?`)

// fddsWithoutHeredocs: a command with each heredoc's body taken out — the body is a file's text, not
// commands — its << kept, so what writes it is still seen writing.
func fddsWithoutHeredocs(cmd string) string {
	var b strings.Builder
	lines := strings.Split(cmd, "\n")
	for i := 0; i < len(lines); i++ {
		b.WriteString(lines[i])
		b.WriteString("\n")
		m := fddsHeredocRe.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		for i+1 < len(lines) && strings.TrimSpace(lines[i+1]) != m[1] {
			i++
		}
		i++ // the delimiter's line
	}
	return b.String()
}

// fddsOutputChose: whether a tool's output names choice as one of its words on a line that is not a
// state line (the decoder's, hand=[…]): the output of a script that chose it.  The text may be the
// sandbox's JSON, its line breaks written \n.
func fddsOutputChose(out, choice string) bool {
	if choice == "" {
		return false
	}
	out = strings.ReplaceAll(out, `\n`, "\n")
	word := regexp.MustCompile(`(?:^|[^A-Za-z0-9])` + regexp.QuoteMeta(choice) + `(?:$|[^A-Za-z0-9])`)
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "hand=[") {
			continue
		}
		if word.MatchString(l) {
			return true
		}
	}
	return false
}

// fddsLiveConv is what the kernel keeps of a live conversation's tool calls: the files it wrote and
// its last call — the script of its own that call ran ("" none) and what came out of it.
type fddsLiveConv struct {
	scripts []string
	lastRan string
	lastOut string
	// lastNamesSample: its last call named the sample it was given (FddsSazSamplePath's name);
	// sampleMissing: a call's result said the sample is not there, logged once
	lastNamesSample, sampleMissing bool
}

var fddsLiveTools struct {
	mu    sync.Mutex
	conv  map[string]*fddsLiveConv
	wrote int // the scripts the live conversations wrote since start
	// noSample: the live conversations whose sandbox had not the sample uploaded to it
	noSample int
}

// FddsLiveCommand: a live conversation's tool call, as it came (claudeweb shadowExecuteRaw) — the
// files it writes kept as its scripts, the one of them it runs kept as its last call's, its output
// not come yet.  Each script written is logged once.
func FddsLiveCommand(conv, tool, inputJSON string) {
	fddsLiveTools.mu.Lock()
	defer fddsLiveTools.mu.Unlock()
	if fddsLiveTools.conv == nil {
		fddsLiveTools.conv = map[string]*fddsLiveConv{}
	}
	c := fddsLiveTools.conv[conv]
	if c == nil {
		c = &fddsLiveConv{}
		fddsLiveTools.conv[conv] = c
	}
	c.lastRan, c.lastOut = "", ""
	c.lastNamesSample = FddsSazSamplePath != "" && strings.Contains(inputJSON, filepath.Base(FddsSazSamplePath))
	if tool == "bash_tool" {
		c.lastRan = fddsScriptRan(inputJSON, c.scripts)
	}
	for _, p := range fddsScriptsWritten(tool, inputJSON) {
		known := false
		for _, s := range c.scripts {
			known = known || s == p
		}
		if !known {
			c.scripts = append(c.scripts, p)
			fddsLiveTools.wrote++
			log.Printf("[fdds_live] %s wrote %s in its sandbox", shortID(conv), p)
		}
	}
	if c.lastRan != "" {
		log.Printf("[fdds_live] %s runs %s, its own", shortID(conv), c.lastRan)
	}
}

// FddsLiveToolOut: what a live conversation's last tool call gave back in its sandbox (the stream's
// tool_result, claudeweb).
func FddsLiveToolOut(conv, out string) {
	fddsLiveTools.mu.Lock()
	defer fddsLiveTools.mu.Unlock()
	if c := fddsLiveTools.conv[conv]; c != nil {
		c.lastOut = out
		if c.lastNamesSample && !c.sampleMissing && fddsNotThereRe.MatchString(out) {
			c.sampleMissing = true
			fddsLiveTools.noSample++
			log.Printf("[live fdds_saz] %s: the sample %s is not in its sandbox — its call that named it said so: %s", shortID(conv), filepath.Base(FddsSazSamplePath), fddsTail(strings.TrimSpace(out), 160))
		}
	}
}

// fddsNotThereRe: a tool's words for a file that is not there (bash's, ls's, cat's, the view tool's).
var fddsNotThereRe = regexp.MustCompile(`(?i)no such file|not found|does not exist|cannot access`)

// FddsLiveNoSample: how many live conversations' sandboxes had not the sample, since start.
func FddsLiveNoSample() int {
	fddsLiveTools.mu.Lock()
	defer fddsLiveTools.mu.Unlock()
	return fddsLiveTools.noSample
}

// fddsScriptAnswers: the decisions (<deal>.<seq> <kind>) whose answer from the conversation came out
// of a script of its own, by the script; and how many since start.
var fddsScriptAnswers struct {
	mu  sync.Mutex
	by  map[string]string
	all int
}

// fddsLiveScriptOf: the script of its own conv's last tool call ran, when what came out of it names
// choice — the answer copied from a script's output, not chosen from the state line; "" otherwise.
func fddsLiveScriptOf(conv, choice string) string {
	fddsLiveTools.mu.Lock()
	defer fddsLiveTools.mu.Unlock()
	c := fddsLiveTools.conv[conv]
	if c == nil || c.lastRan == "" || !fddsOutputChose(c.lastOut, choice) {
		return ""
	}
	return c.lastRan
}

// fddsNoteScriptAnswer: the conversation's answer to a decision came out of its own script — kept by
// the decision and logged.  12/31 the priming message said "no script of yours chooses or pushes" and
// two conversations wrote one in the lobby; whether the hand's answers were theirs or their scripts'
// is read here, not guessed from the answers' content and timing after the hand.
func fddsNoteScriptAnswer(conv, sha, key, choice string) string {
	s := fddsLiveScriptOf(conv, choice)
	if s == "" {
		return ""
	}
	fddsScriptAnswers.mu.Lock()
	if fddsScriptAnswers.by == nil {
		fddsScriptAnswers.by = map[string]string{}
	}
	if key != "" {
		fddsScriptAnswers.by[key] = s
	}
	fddsScriptAnswers.all++
	fddsScriptAnswers.mu.Unlock()
	log.Printf("[fdds_live] %s %s (%s): %s's answer came out of its own %s, the last thing it ran", short7(sha), choice, key, shortID(conv), s)
	return s
}
