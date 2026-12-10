package kernel

import (
	"os"
	"testing"
)

// measured on files of the reference commit itself (gong-sisi2131/einsteinOS ad5cf5ab, testdata/einsteinos)
func TestTheDefinitionsOfAGoReferenceFileAreMeasured(t *testing.T) {
	read := func(f string) string {
		b, err := os.ReadFile("testdata/einsteinos/" + f)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for file, want := range map[string]map[string]string{
		"kernel/agent_pipe.go": {"AgentMessage": "type", "AgentPipe": "type", "CreateAgentPipe": "func",
			"AgentPipeWrite": "func", "AgentPipeRead": "func", "AgentPipeClose": "func", "agentPipes": "var", "nextPipeID": "var"},
		"kernel/agent_acct.go": {"AccountRecord": "type", "AccountingLog": "type",
			"AccountingLog::Enable": "func", "AccountingLog::Record": "func", "AccountingLog::ByPid": "func"},
		"kernel/agent_signal.go": {"AgentSendSignal": "func", "AgentCheckSignals": "func", "SetupBudgetAlarm": "func"},
		"include/sched.go":       {"NR_TASKS": "const", "TaskStruct": "type"},
	} {
		got := symNames(SymbolsOf(file, read(file[len(file)-len(baseOf(file)):])))
		for name, kind := range want {
			if got[name] != kind {
				t.Errorf("%s: %s want %s, got %q", file, name, kind, got[name])
			}
		}
	}
}

func baseOf(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[i+1:]
		}
	}
	return p
}

// A pointer or generic receiver is the type's member, named as the port's C++ member is.
func TestAGoMethodIsNamedAsTheCppMemberThatPortsIt(t *testing.T) {
	got := symNames(SymbolsOf("x.go", `package x
type Ring[T any] struct{}
func (r *Ring[T]) Push(v T) {}
func (p Pipe) Close() {}
type Pipe struct{}
type ID = int64
const A, B = 1, 2
var _ = 3
func init() {}`))
	for name, kind := range map[string]string{"Ring::Push": "func", "Pipe::Close": "func", "Ring": "type",
		"ID": "alias", "A": "const", "B": "const"} {
		if got[name] != kind {
			t.Errorf("%s want %s, got %q", name, kind, got[name])
		}
	}
	for _, n := range []string{"_", "init", "Push", "Close"} {
		if _, ok := got[n]; ok {
			t.Errorf("%s should not be measured as a top-level definition", n)
		}
	}
	if symbolBase("Ring::Push") != "Push" {
		t.Error("symbolBase does not strip the Go receiver")
	}
}

// A test file is the reference's tests, not its code: nothing in it is required as a definition.
func TestAGoTestFileDefinesNothingToPort(t *testing.T) {
	if s := SymbolsOf("kernel/agent_pipe_test.go", "package kernel\nfunc TestX(t *testing.T){}\nfunc helper(){}"); len(s) != 0 {
		t.Errorf("a _test.go file measured %d definitions", len(s))
	}
}
