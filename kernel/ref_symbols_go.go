package kernel

// ref_symbols_go.go — what a Go source file defines, measured by the Go parser.
//
// 12/10 the reference of chen-daqi312/moonds is einsteinOS itself, written in Go: refSourceExts
// held no *.go and SymbolsOf read C/C++ and Python only, so every unit measured 0 definitions to
// port, and a unit with none and no ISA requirement passes without building anything. A Go
// file's top-level definitions are measured here as a C++ file's are: a method is named
// Type::Method, its receiver's pointer dropped, so the port's out-of-line member AgentPipe::Write
// and the reference's (*AgentPipe).Write are the same name to port_gate. A _test.go file defines
// no code to port — its tests are the reference's tests, required of the port by name (ref_tests).

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

func goSymbolsOf(file, text string) []RefSymbol {
	if strings.HasSuffix(file, "_test.go") {
		return nil
	}
	f, err := parser.ParseFile(token.NewFileSet(), file, text, parser.SkipObjectResolution)
	if f == nil || err != nil && len(f.Decls) == 0 {
		return nil
	}
	var out []RefSymbol
	seen := map[string]bool{}
	add := func(kind, name string) {
		if name == "" || name == "_" || seen[kind+" "+name] {
			return
		}
		seen[kind+" "+name] = true
		out = append(out, RefSymbol{File: file, Kind: kind, Name: name})
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Name.Name == "init" {
				continue // not callable, not nameable: what it does is measured by the tests
			}
			if d.Recv != nil && len(d.Recv.List) == 1 {
				if r := goRecvType(d.Recv.List[0].Type); r != "" {
					add("func", r+"::"+d.Name.Name)
				}
				continue
			}
			add("func", d.Name.Name)
		case *ast.GenDecl:
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					if s.Assign.IsValid() {
						add("alias", s.Name.Name)
					} else {
						add("type", s.Name.Name)
					}
				case *ast.ValueSpec:
					kind := map[token.Token]string{token.CONST: "const", token.VAR: "var"}[d.Tok]
					for _, n := range s.Names {
						add(kind, n.Name)
					}
				}
			}
		}
	}
	return out
}

// goRecvType: T for receivers T, *T, T[K], *T[K, V].
func goRecvType(e ast.Expr) string {
	for {
		switch x := e.(type) {
		case *ast.StarExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		case *ast.ParenExpr:
			e = x.X
		case *ast.Ident:
			return x.Name
		default:
			return ""
		}
	}
}
