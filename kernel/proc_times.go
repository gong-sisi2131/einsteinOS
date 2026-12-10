package kernel

// proc_times.go — where the time of a watched run went: per executable, and the processes that
// ran long.

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	longProcMin  = time.Second
	procTimesMax = 12
	longProcFmt  = "pid %[1]d %[2]s (%[3]s) %[4]s"
)

// procTimesByExe: per executable, how many of the processes ran it and their summed time,
// most time first.
func procTimesByExe(procs []ProcSeen) string {
	type agg struct {
		n int
		d time.Duration
	}
	by := map[string]*agg{}
	for _, p := range procs {
		a := by[p.Exe]
		if a == nil {
			a = &agg{}
			by[p.Exe] = a
		}
		a.n++
		a.d += p.Last.Sub(p.First)
	}
	var exes []string
	for e := range by {
		exes = append(exes, e)
	}
	sort.Slice(exes, func(i, j int) bool { return by[exes[i]].d > by[exes[j]].d })
	var out []string
	for i, e := range exes {
		if i == procTimesMax {
			break
		}
		out = append(out, fmt.Sprintf("%s ×%d %s", e, by[e].n, by[e].d.Round(100*time.Millisecond)))
	}
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, "; ")
}

// longProcs: the processes of a run the watcher saw running at least min, longest first —
// 11/22 14:40 and 15:02 e2e.sh ran about 4 minutes where it had run 28 s, and which process
// took them was not in the log.
func longProcs(procs []ProcSeen, min time.Duration) string {
	var ps []ProcSeen
	for _, p := range procs {
		if p.Last.Sub(p.First) >= min {
			ps = append(ps, p)
		}
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].Last.Sub(ps[i].First) > ps[j].Last.Sub(ps[j].First) })
	var out []string
	more := 0
	if len(ps) > procTimesMax {
		more = len(ps) - procTimesMax
		ps = ps[:procTimesMax]
	}
	for _, p := range ps {
		cmd := p.Cmdline
		if len(cmd) > 160 {
			cmd = cmd[:160] + "…"
		}
		out = append(out, fmt.Sprintf(longProcFmt, p.PID, p.Exe, cmd, p.Last.Sub(p.First).Round(100*time.Millisecond)))
	}
	if len(out) == 0 {
		return "none"
	}
	if more > 0 {
		out = append(out, fmt.Sprintf("and %d more", more))
	}
	return strings.Join(out, "; ")
}
