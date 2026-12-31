package claudeweb

import (
	"encoding/json"
	"testing"
)

// a live conversation's tool result goes to the kernel whatever it was — a command that failed too,
// whose stdout sandboxStdout does not keep (kernel/fdds_script.go)
func TestToolResultTextKeepsFailures(t *testing.T) {
	failed := json.RawMessage(`[{"type":"text","text":"{\"returncode\":2,\"stdout\":\"\",\"stderr\":\"ls: cannot access '/mnt/user-data/uploads/1215_decisions.txt': No such file or directory\"}"}]`)
	if _, ok := sandboxStdout(failed); ok {
		t.Fatal("sandboxStdout kept a failed command's output")
	}
	if got := toolResultText(failed); got == "" || !json.Valid([]byte(got)) {
		t.Fatalf("toolResultText %q", got)
	}
	if got := toolResultText(json.RawMessage(`"Path not found: /mnt/user-data/uploads/1215_decisions.txt"`)); got != "Path not found: /mnt/user-data/uploads/1215_decisions.txt" {
		t.Fatalf("a string result: %q", got)
	}
}
