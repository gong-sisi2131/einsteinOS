package kernel

// source_helpers.go — reading C and C++ source text: file-scope definitions, string
// literals, identifiers, where a name is defined in a workspace; and two small list helpers.

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	lineCommentRe  = regexp.MustCompile(`//[^\n]*`)
	blockCommentRe = regexp.MustCompile(`(?s)/\*.*?\*/`)
	// fileScopeVarRe: a variable defined with an initializer on one line — "static constexpr const
	// int kN = 4;", "const float* p = nullptr;"
	fileScopeVarRe = regexp.MustCompile(`^\s*(?:\[\[[^\]]*\]\]\s*)*(?:(?:static|inline|constexpr|const|extern|thread_local|volatile)\s+)*[A-Za-z_][\w:<>,]*(?:\s*[*&]+\s*|\s+)(?:const\s*\*?\s*)?([A-Za-z_]\w*)\s*(?:\[[^\]]*\])?\s*=[^=]`)
	// dialectQualifierRe: what a C++ dialect puts before a definition and C++ has no word for —
	// CUDA's execution-space and launch qualifiers — read as "static" or "inline" is: "__global__
	// void __launch_bounds__(256) k(…) {…}" defines the function k
	dialectQualifierRe = regexp.MustCompile(`\b(?:__global__|__device__|__host__|__forceinline__|__noinline__|__launch_bounds__\s*\([^)]*\))`)
	hostQualifierRe    = regexp.MustCompile(`[A-Za-z_][\w]*::\s*$`)
)

// portSourceExts: the sources a program of the port is built from — C and C++, and the C++
// dialects compiled as C++ (CUDA's .cu/.cuh), whose definitions read the same.
var portSourceExts = map[string]bool{".c": true, ".cc": true, ".cpp": true, ".cxx": true, ".cu": true, ".h": true, ".hh": true, ".hpp": true, ".hxx": true, ".cuh": true, ".inl": true, ".ipp": true}

// fileScopeVar: the line (from 0) a file-scope variable is defined on, and its namespace and name.
type fileScopeVar struct {
	line int
	key  string
}

// fileScopeVarLines: the file-scope variables of src, as fileScopeVarKeys reads them, each with
// its line.
func fileScopeVarLines(src string) []fileScopeVar {
	// comments out, the lines kept where they are
	src = blockCommentRe.ReplaceAllStringFunc(src, func(c string) string { return strings.Repeat("\n", strings.Count(c, "\n")) })
	src = lineCommentRe.ReplaceAllString(src, " ")
	var out []fileScopeVar
	var stack []string // "ns:<name>" for a namespace's brace, "" for any other
	for i, line := range strings.Split(src, "\n") {
		inBlock := false
		for _, k := range stack {
			if k == "" {
				inBlock = true
			}
		}
		if !inBlock {
			if m := fileScopeVarRe.FindStringSubmatch(line); m != nil && strings.HasSuffix(strings.TrimSpace(line), ";") {
				var ns []string
				for _, k := range stack {
					ns = append(ns, strings.TrimPrefix(k, "ns:"))
				}
				out = append(out, fileScopeVar{line: i, key: strings.Join(ns, "::") + "::" + m[1]})
			}
		}
		t := strings.TrimSpace(line)
		isNS := strings.HasPrefix(t, "namespace") || strings.HasPrefix(t, `extern "C"`)
		for _, c := range stripStrings(line) {
			switch c {
			case '{':
				if isNS {
					f := strings.Fields(strings.TrimSuffix(t, "{"))
					name := ""
					if len(f) > 1 {
						name = f[1]
					}
					stack = append(stack, "ns:"+name)
					isNS = false
				} else {
					stack = append(stack, "")
				}
			case '}':
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
			}
		}
	}
	return out
}

// fileScopeVarKeys: each variable the source defines with an initializer outside every function,
// class and block — at file or namespace scope — as its namespace path and name, with how many
// times; comments and strings aside.
func fileScopeVarKeys(src string) map[string]int {
	out := map[string]int{}
	for _, d := range fileScopeVarLines(src) {
		out[d.key]++
	}
	return out
}

// stripStrings: line with its string and character literals blanked, so their braces do not count.
func stripStrings(line string) string {
	b := []byte(line)
	var q byte
	for i := 0; i < len(b); i++ {
		switch {
		case q == 0 && (b[i] == '"' || b[i] == '\''):
			q = b[i]
		case q != 0 && b[i] == '\\':
			b[i] = ' '
			if i+1 < len(b) {
				i++
				b[i] = ' '
			}
		case q != 0 && b[i] == q:
			q = 0
		case q != 0:
			b[i] = ' '
		}
	}
	return string(b)
}

func isIdentWord(t string) bool {
	return t != "" && (t[0] == '_' || (t[0] >= 'A' && t[0] <= 'Z') || (t[0] >= 'a' && t[0] <= 'z'))
}

// definingFiles: the workspace's source files with a definition of the function name — a
// __global__ one when global, else one with a return type before the name and its body after.
func definingFiles(ws, name string, global bool) []string {
	re, err := regexp.Compile(`\b` + regexp.QuoteMeta(name) + `\s*\(`)
	if err != nil {
		return nil
	}
	var out []string
	_ = filepath.WalkDir(ws, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if e.IsDir() {
			if e.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !portSourceExts[strings.ToLower(filepath.Ext(p))] {
			return nil
		}
		if st, err := e.Info(); err != nil || st.Size() > 4<<20 {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		s := string(b)
		for _, m := range re.FindAllStringIndex(s, -1) {
			before := s[:m[0]]
			if i := strings.LastIndexAny(before, ";}"); i >= 0 {
				before = before[i+1:]
			}
			after := s[m[1]:]
			brace, semi := strings.Index(after, "{"), strings.Index(after, ";")
			defines := strings.Contains(before, "__global__")
			if !global {
				defines = hostDefinitionHead(before)
			}
			if defines && brace >= 0 && (semi < 0 || brace < semi) {
				rel, _ := filepath.Rel(ws, p)
				out = append(out, filepath.ToSlash(rel))
				break
			}
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// hostDefinitionHead: whether what comes before a function's name since the last ';', '}' or
// '{' is a return type — "cudaError_t ", "static inline void ", "std::vector<int>& ns::" — and
// not a call's context: an assignment, a return, an argument list, a condition, a comment.
func hostDefinitionHead(before string) bool {
	if i := strings.LastIndex(before, "{"); i >= 0 {
		before = before[i+1:]
	}
	for {
		t := strings.TrimRight(before, " \t\r\n")
		loc := hostQualifierRe.FindStringIndex(t)
		if loc == nil {
			before = t
			break
		}
		before = t[:loc[0]]
	}
	head := strings.TrimSpace(before)
	if i := strings.LastIndex(head, "\n"); i >= 0 && strings.HasPrefix(strings.TrimSpace(head[i+1:]), "#") {
		return false
	}
	if head == "" || strings.ContainsAny(head, "=(),!?\"'") || strings.Contains(head, "//") || strings.Contains(head, "/*") {
		return false
	}
	for _, w := range strings.Fields(head) {
		if w == "return" || w == "case" || w == "else" || w == "new" || w == "delete" || w == "throw" || w == "co_return" {
			return false
		}
	}
	last := head[len(head)-1]
	return last == '_' || last == '*' || last == '&' || last == '>' || last >= 'a' && last <= 'z' || last >= 'A' && last <= 'Z' || last >= '0' && last <= '9'
}

func hasString(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func lines(l []string) string {
	if len(l) == 0 {
		return "  (none)\n"
	}
	return "  " + strings.Join(l, "\n  ") + "\n"
}

// sortedKeys returns a set's members, sorted.
func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// outputArgRe: a compiler's output, -o <path> or -o<path>.
var outputArgRe = regexp.MustCompile(`(?:^|\s)-o\s*(\S+)`)

// buildCmdlines: the build's command lines whole, as /proc read them — a process's Cmdline is cut
// at 200 bytes for the text. 12/04 00:30:38 the counterpart was said compiled into
// /tmp/einsteinos_verify_uintegration01529aaa82b9/bu... and not there, the -o of a command longer
// than the cut read from the cut one. A trace with no command lines gives its processes'.
func buildCmdlines(build ProcTrace) []string {
	if len(build.Cmdlines) > 0 {
		return build.Cmdlines
	}
	var out []string
	for _, p := range build.Processes {
		out = append(out, p.Cmdline)
	}
	return out
}
