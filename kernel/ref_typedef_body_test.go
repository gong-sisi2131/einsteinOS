package kernel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// include/eprosimartps/rtps_messages.h at eProsima/Fast-DDS cd99adeb2963 (commit 2 of 6074), its
// license heading left out
const fastddsRtpsMessagesH = `#ifndef RTPS_MESSAGES_H_
#define RTPS_MESSAGES_H_

#include <vector>

#include "eprosimartps/rtps_common.h"

namespace eprosima{
namespace rtps{

//!@brief RTPS Header Structure
typedef struct Header_t{
			ProtocolVersion_t version;
			VendorId_t vendorId;
			GuidPrefix_t guidPrefix;
			Header_t(){
				PROTOCOLVERSION(version);
				vendorId = VENDORID_UNKNOWN;
				guidPrefix = GUIDPREFIX_UNKNOWN;
			}
}Header_t;

//!@brief Enumeration of the different Submessages types
typedef enum {
	PAD=0x01,
	ACKNACK=0x06,
	DATA=0x15,
	DATA_FRAG=0x16
}SubmessageKind;

//!@brief RTPS SubmessageHeader Structure
typedef struct{
	SubmessageKind submessageId;
	unsigned short submessageLength;
	SubmessageFlag flags[8];
}SubmessageHeader_t;

// SUBMESSAGE types definition

//!@brief RTPS Data Submessage
typedef struct{
	SubmessageHeader_t SubmessageHeader;
	EntityId_t readerId;
	EntityId_t writerId;
	std::vector<Parameter_t> inlineQos;
	SerializedPayload_t serializedPayload;
}DataSubM_t;

}
}

#endif /* RTPS_MESSAGES_H_ */
`

func symbolNames(syms []RefSymbol) string {
	var names []string
	for _, s := range syms {
		names = append(names, s.Kind+" "+s.Name)
	}
	return strings.Join(names, ",")
}

// 12/16 moonds' uf2f42f4db3: the four types of Fast-DDS's rtps_messages.h are its definitions
func TestCTypedefsWithBodyAreDefinitions(t *testing.T) {
	got := symbolNames(SymbolsOf("include/eprosimartps/rtps_messages.h", fastddsRtpsMessagesH))
	if want := "type DataSubM_t,type Header_t,type SubmessageHeader_t,type SubmessageKind"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestTypedefBodyNames(t *testing.T) {
	for decl, want := range map[string]string{
		"Header_t":                             "Header_t",
		"Foo, *PFoo":                           "Foo,PFoo",
		"__attribute__((packed)) Packed_t":     "Packed_t",
		"Arr_t[4]":                             "Arr_t",
		"(*Callback_t)(int)":                   "",
		"Point, *PointPtr, &PointRef, Grid[3]": "Point,PointPtr,PointRef,Grid",
	} {
		if got := strings.Join(typedefBodyNames(decl), ","); got != want {
			t.Errorf("%q: got %q, want %q", decl, got, want)
		}
	}
}

// a tag that differs from the typedef's name is not one of its definitions; a struct with a
// variable after its body, and typedefs without a body, are measured as before
func TestTypedefBodyLeavesTheRestAsBefore(t *testing.T) {
	src := `typedef struct _Node { int v; } Node;
struct Point { int x; } origin;
typedef unsigned int u32;
typedef int (*Handler)(int);
struct Plain { int y; };
enum class Kind { A, B };
int run(int a) { return a; }
`
	got := symbolNames(SymbolsOf("a.h", src))
	// as the kernel measured it before, with Node added (Handler, a function pointer's typedef,
	// was not measured before either)
	if want := "type Kind,type Node,type Plain,type Point,func run,alias u32"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// the dev side: a port writing the reference's typedef struct is found to define it, and one
// leaving a type out still fails on it
func TestPortOfTypedefStructsIsDefined(t *testing.T) {
	ws, id := t.TempDir(), "uf2f42f4db3"
	port := `#pragma once
#include <vector>
namespace moonds { namespace rtps {
typedef struct Header_t { int version; } Header_t;
typedef enum { PAD = 1, DATA = 0x15 } SubmessageKind;
struct SubmessageHeader_t { SubmessageKind submessageId; };
} }
`
	os.MkdirAll(filepath.Join(ws, "include/moonds/rtps"), 0o755)
	os.WriteFile(filepath.Join(ws, "include/moonds/rtps/rtps_messages.h"), []byte(port), 0o644)
	os.MkdirAll(filepath.Dir(filepath.Join(ws, PortMapPath(id))), 0o755)
	var lines strings.Builder
	for _, n := range []string{"Header_t", "SubmessageKind", "SubmessageHeader_t", "DataSubM_t"} {
		lines.WriteString("include/eprosimartps/rtps_messages.h\t" + n + "\tinclude/moonds/rtps/rtps_messages.h\t" + n + "\n")
	}
	os.WriteFile(filepath.Join(ws, PortMapPath(id)), []byte(lines.String()), 0o644)
	miss := portMissing(ws, id, SymbolsOf("include/eprosimartps/rtps_messages.h", fastddsRtpsMessagesH))
	if len(miss) != 1 || !strings.Contains(miss[0], "DataSubM_t") {
		t.Errorf("only DataSubM_t, which the port does not write, fails; got:\n%s", strings.Join(miss, "\n"))
	}
}
