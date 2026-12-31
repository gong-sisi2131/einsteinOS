package kernel

// fdds_script: what the live conversation's tool calls write in its sandbox and which of what it
// wrote a later call runs — read from the calls themselves (their inputs), nothing run.  12/31
// 03:41-03:44 in the lobby 66684a67 wrote /tmp/decide.sh (its 27th call) and 632203f7
// /home/claude/decide.py, "Mahjong decision engine" (its 23rd and 25th), and ran it on the sample's
// state lines; the priming message said "no script of yours chooses or pushes"
// (FddsSazDecisionYours).  The person, 12/21: 本地只是作为.format(arg).

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"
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
