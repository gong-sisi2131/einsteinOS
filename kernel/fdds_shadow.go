package kernel

// fdds_shadow: decisions made in real time and held back until the hand is over — shadow mode, as
// a driving stack is run on real roads before it is let steer: it sees each situation as it comes
// and decides within the time it has, and what it decided is set beside what the driver did, but
// nothing it decides reaches the wheel.  Here: at each decision point of this player (its draw: a
// tile to discard; a discard offering it a claim) the kernel starts a conversation on the frame of
// that tick, which answers as often as it likes within FddsShadowDeadline (`einsteinos fdds answer
// <seq> <choice>`, each answer replacing the last, `einsteinos fdds state` for the latest frame);
// at the deadline the conversation is killed and its last answer is the decision.  Nothing of it
// goes out while the hand is played: when the hand is settled, each decision — what, when, in time
// or not — is set beside what the player did, in the hand's digest.
//
// The conversation's prompt is FddsShadowTemplate with the decision's facts put in its {fields}.

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/adk/v2/net/nnmj"
)

// FddsShadow turns the shadow decisions on.
var FddsShadow bool

// FddsShadowDeadline bounds one decision from the fork.
var FddsShadowDeadline = 10 * time.Second

// FddsShadowTemplate is the decision conversation's prompt; each {field} is put in by .format.
var FddsShadowTemplate = "{kind} seq={seq} tick={tick} deadline={deadline} effort={effort} last_in_time={last_in_time}\n" +
	"hand={hand}\ndrawn={drawn}\noffer={offer}\nseen={seen}\n" +
	"answer: einsteinos fdds answer {seq} <{choices}>   state: einsteinos fdds state\n"

type fddsDecision struct {
	Seq      int
	Kind     string // "discard" or "claim"
	Started  time.Time
	Answer   string
	AnswerAt time.Duration // after the start
	InTime   bool
	Player   string // what the player did
	pid      int64
	closed   chan struct{} // its conversation is over (answered, killed or never started)
}

type fddsShadowState struct {
	mu        sync.Mutex
	mySeat    int
	hand      map[string]int
	seen      []string // discards on the table, in order
	decisions map[int]*fddsDecision
	lastIn    string // the previous decision answered in time: "yes", "no", "none"
}

var fddsSh = fddsShadowState{mySeat: -1, hand: map[string]int{}, decisions: map[int]*fddsDecision{}, lastIn: "none"}

func (s *fddsShadowState) handText() string {
	var t []string
	for k, n := range s.hand {
		for i := 0; i < n; i++ {
			t = append(t, k)
		}
	}
	sort.Strings(t)
	return strings.Join(t, " ")
}

// format puts each {field} in.
func fddsFormat(tmpl string, args map[string]string) string {
	var kv []string
	for k, v := range args {
		kv = append(kv, "{"+k+"}", v)
	}
	return strings.NewReplacer(kv...).Replace(tmpl)
}

// fddsShadowTake follows the hand through a frame's events and starts a decision at each of this
// player's decision points; it returns the decisions of a hand settled in the frame.
func fddsShadowTake(evs []nnmj.Event, tick uint64) (settled []*fddsDecision) {
	s := &fddsSh
	var start []func()
	s.mu.Lock()
	for _, e := range evs {
		switch e["ev"] {
		case "deal":
			s.hand, s.seen, s.decisions, s.mySeat = map[string]int{}, nil, map[int]*fddsDecision{}, -1
			for _, t := range strs(e["hand"]) {
				s.hand[t]++
			}
		case "draw":
			if t, _ := e["tile"].(string); t != "?" {
				s.mySeat = num(e["seat"])
				s.hand[t]++
				if FddsShadow {
					start = append(start, s.decide(num(e["seq"]), "discard", t, "", tick))
				}
			}
		case "discard":
			t, _ := e["tile"].(string)
			s.seen = append(s.seen, fmt.Sprintf("%d:%s", num(e["seat"]), t))
			if num(e["seat"]) == s.mySeat {
				s.hand[t]--
			}
			if o, _ := e["offers"].([]any); len(o) > 0 && FddsShadow {
				start = append(start, s.decide(num(e["seq"]), "claim", "", t, tick))
			}
		case "meld":
			if num(e["seat"]) == s.mySeat {
				s.hand[e["tile"].(string)] -= 2
				if FddsShadow { // a claim made: a tile to discard, no draw before it
					start = append(start, s.decide(num(e["seq"]), "discard", "", "", tick))
				}
			}
		case "my_discard":
			if d := s.decisions[num(e["seq"])]; d != nil {
				d.Player = e["tile"].(string)
			}
		case "my_claim":
			if d := s.decisions[num(e["seq"])]; d != nil {
				d.Player = fmt.Sprint(e["kind"])
			}
		case "settle":
			for _, d := range s.decisions {
				if d.Kind == "claim" && d.Player == "" {
					d.Player = "pass"
				}
				settled = append(settled, d)
			}
			sort.Slice(settled, func(i, j int) bool { return settled[i].Seq < settled[j].Seq })
			s.decisions = map[int]*fddsDecision{}
		}
	}
	s.mu.Unlock()
	for _, f := range start {
		go f()
	}
	return settled
}

// decide (under s.mu) records a decision point and returns what starts its conversation
func (s *fddsShadowState) decide(seq int, kind, drawn, offer string, tick uint64) func() {
	d := &fddsDecision{Seq: seq, Kind: kind, Started: time.Now(), closed: make(chan struct{})}
	s.decisions[seq] = d
	choices := "a tile of the hand"
	if kind == "claim" {
		choices = "pong|pass"
	}
	prompt := fddsFormat(FddsShadowTemplate, map[string]string{
		"kind": kind, "seq": strconv.Itoa(seq), "tick": strconv.FormatUint(tick, 10),
		"deadline": FddsShadowDeadline.String(), "effort": os.Getenv("EINSTEINOS_FDDS_EFFORT"),
		"last_in_time": s.lastIn, "hand": s.handText(), "drawn": drawn, "offer": offer,
		"seen": strings.Join(s.seen, " "), "choices": choices,
	})
	return func() {
		defer close(d.closed)
		pid, err := fddsForkFn(prompt)
		if err != nil {
			return
		}
		s.mu.Lock()
		d.pid = pid
		s.mu.Unlock()
		done := make(chan struct{})
		go func() { fddsWaitFn(pid); close(done) }()
		select {
		case <-done:
		case <-time.After(FddsShadowDeadline - time.Since(d.Started)):
			fddsKillFn(pid)
		}
		s.mu.Lock()
		d.InTime = d.Answer != "" && d.AnswerAt <= FddsShadowDeadline
		if d.InTime {
			s.lastIn = "yes"
		} else {
			s.lastIn = "no"
		}
		s.mu.Unlock()
	}
}

// FddsAnswer takes a decision conversation's answer (`einsteinos fdds answer <seq> <choice>`); an
// answer after the deadline is refused.
func FddsAnswer(seq int, choice string) error {
	if seq >= fddsSazSeqBase { // a decision started on a pushed commit (fdds_saz.go)
		return fddsSazAnswer(seq, choice)
	}
	s := &fddsSh
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.decisions[seq]
	if d == nil {
		return fmt.Errorf("no decision %d open", seq)
	}
	at := time.Since(d.Started)
	if at > FddsShadowDeadline {
		return fmt.Errorf("decision %d: past its deadline (%s)", seq, FddsShadowDeadline)
	}
	d.Answer, d.AnswerAt = choice, at
	return nil
}

// FddsShadowState is what a decision conversation asks for with `einsteinos fdds state`.
func FddsShadowState() string {
	s := &fddsSh
	s.mu.Lock()
	defer s.mu.Unlock()
	fdds.mu.Lock()
	tick := fdds.tick
	fdds.mu.Unlock()
	return fmt.Sprintf("tick=%d hand=%s seen=%s", tick, s.handText(), strings.Join(s.seen, " "))
}

// fddsShadowBody: the decisions of a settled hand beside what the player did
// (it waits for each decision's conversation to be over: the last can end after the settlement)
func fddsShadowBody(ds []*fddsDecision) string {
	if len(ds) == 0 {
		return ""
	}
	for _, d := range ds {
		<-d.closed
	}
	fddsSh.mu.Lock()
	defer fddsSh.mu.Unlock()
	var b strings.Builder
	b.WriteString("\n影子决策 (局中未发出):\n")
	agree := 0
	for _, d := range ds {
		ans := d.Answer
		if ans == "" {
			ans = "-"
		}
		in := "超时"
		if d.InTime {
			in = fmt.Sprintf("%.1fs", d.AnswerAt.Seconds())
		}
		same := ""
		if d.Answer != "" && d.Answer == d.Player {
			same = " ="
			agree++
		}
		fmt.Fprintf(&b, "  #%d %s: 决策 %s (%s) 玩家 %s%s\n", d.Seq, d.Kind, ans, in, d.Player, same)
	}
	fmt.Fprintf(&b, "  一致 %d/%d\n", agree, len(ds))
	return b.String()
}

func strs(v any) []string {
	var out []string
	l, _ := v.([]any)
	for _, x := range l {
		out = append(out, fmt.Sprint(x))
	}
	return out
}

func num(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	}
	return 0
}
