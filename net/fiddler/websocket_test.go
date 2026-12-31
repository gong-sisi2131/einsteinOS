package fiddler

import "testing"

// An assembler is idle with no message half-assembled, not while one is open.
func TestAnAssemblerIsIdleWithNoMessageHalfAssembled(t *testing.T) {
	var a Assembler
	if !a.Idle() {
		t.Fatal("a new assembler")
	}
	if _, _, ok, err := a.Feed(false, WSFrame{Fin: false, Opcode: 1, Payload: []byte("a")}); ok || err != nil {
		t.Fatalf("a first fragment: %v %v", ok, err)
	}
	if a.Idle() {
		t.Fatal("a message half-assembled")
	}
	if _, msg, ok, err := a.Feed(false, WSFrame{Fin: true, Opcode: 0, Payload: []byte("b")}); !ok || err != nil || string(msg) != "ab" {
		t.Fatalf("the last fragment: %q %v %v", msg, ok, err)
	}
	if !a.Idle() {
		t.Fatal("the message done")
	}
}
