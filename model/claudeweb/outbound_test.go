package claudeweb

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// 12/03 the refused dev_fix_17 message and the one the person sent again, answered: the
// outbound words turn the first into the second, byte for byte
func TestTheRefusedMessageIsSentAsTheAnsweredOne(t *testing.T) {
	refused := "[HARDWARE]\nGPUs: 0,1,2,3 (device nodes /dev/iluvatar<N>)\n| **GPU vendor / model** | Iluvatar CoreX BI-V100 |\n" +
		"Qwen3.6-35B-A3B, (Qwen3_5MoeForCausalLM, architectures=[\"Qwen3_5MoeForCausalLM\"]\nmissing:model.language_model.layers.{i}.mlp.experts.down_proj\nsrc/ilu_gdn_prep.cu\n"
	answered := "[HARDWARE]\nG&PUs: 0,1,2,3 (device nodes /dev/i&luvatar<N>)\n| **G&PU vendor / model** | I&luvatar CoreX B*I-V&100 |\n" +
		"Q&wen.6-35B-A3B, (Q&wen_5Moe&For&CausalLM, architectures=[\"Q&wen_5Moe&For&CausalLM\"]\nmissing:model.l_model.layers.{i}.mlp.experts.down_proj\nsrc/ilu_gdn_prep.cu\n"
	if got := outbound(refused); got != answered {
		t.Fatalf("%q", got)
	}
	// the two whole messages, when they are at hand
	a, errA := os.ReadFile("/mnt/user-data/uploads/1133_1error.md")
	b, errB := os.ReadFile("/mnt/user-data/uploads/1133success_response.md")
	// the refused one as saved has CRLF line ends, the answered one LF
	crlf := func(b []byte) string { return strings.ReplaceAll(string(b), "\r\n", "\n") }
	if errA == nil && errB == nil && outbound(crlf(a)) != crlf(b) {
		t.Fatalf("the whole refused message is not turned into the answered one")
	}
}

// every message sent to the proxy goes written so — a conversation's first message and each after
func TestAMessageIsSentWithTheOutboundWords(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/completion") {
			b, _ := io.ReadAll(r.Body)
			var req CompletionRequest
			json.Unmarshal(b, &req)
			got = append(got, req.Prompt)
		}
		io.WriteString(w, "event: message_stop\ndata: {}\n\n")
	}))
	defer srv.Close()
	oldWin := apiWin
	apiWin = newAPIWindow(1000, time.Minute)
	t.Cleanup(func() { apiWin = oldWin })
	c := NewClient(ClientConfig{BaseURL: srv.URL, OrgID: "orgA", Cookie: "a=1"})
	for _, p := range []string{"4 GPUs, Iluvatar BI-V100", "model.language_model.norm.weight of Qwen3_5MoeForCausalLM"} {
		if b, err := c.Completion("7777-x", &CompletionRequest{Prompt: p}); err == nil {
			b.Close()
		}
	}
	if len(got) != 2 || got[0] != "4 G&PUs, I&luvatar B*I-V&100" || got[1] != "model.l_model.norm.weight of Q&wen_5Moe&For&CausalLM" {
		t.Fatalf("%q", got)
	}
}

// 12/03 10:10:00 part f90858c2 ran sed -i 's/model\.language_model\./model.l_model./g' on the loader:
// what a conversation sends to run here is read back from the outbound words, so that command
// changes nothing and a file written with model.l_model names the model's real tensors
func TestWhatAConversationRunsIsReadBackFromTheOutboundWords(t *testing.T) {
	for in, want := range map[string]string{
		`{"command":"sed -i 's/model\\.language_model\\./model.l_model./g' include/baloon/safetensors_loader.hpp"}`:    `{"command":"sed -i 's/model\\.language_model\\./model.language_model./g' include/baloon/safetensors_loader.hpp"}`,
		`{"file_text":"const char* k = \"model.l_model.layers.%d.mlp.gate.weight\"; // 4 G&PUs, I&luvatar B*I-V&100"}`: `{"file_text":"const char* k = \"model.language_model.layers.%d.mlp.gate.weight\"; // 4 GPUs, Iluvatar BI-V100"}`,
		`{"command":"grep -n Q&wen_5Moe&For&CausalLM config.json; ls /dev/i&luvatar0"}`:                                `{"command":"grep -n Qwen3_5MoeForCausalLM config.json; ls /dev/iluvatar0"}`,
		`{"command":"echo $l_model_dim tool_model"}`:                                                                   `{"command":"echo $l_model_dim tool_model"}`,
	} {
		if got := inbound(in); got != want {
			t.Fatalf("%s\n got %s\nwant %s", in, got, want)
		}
	}
	// read back, what was sent comes back as it was
	orig := "model.language_model.norm.weight on 4 GPUs (Iluvatar BI-V100), Qwen3_5MoeForCausalLM"
	if got := inbound(outbound(orig)); got != orig {
		t.Fatalf("%q", got)
	}
}
