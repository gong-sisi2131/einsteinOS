package kernel

import "testing"

// 12/15 moonds: einsteinOS's go.sum was theorized; a dependency's pins and their list are not code
func TestADependencysPinsAreNotTheorized(t *testing.T) {
	for _, f := range []string{"go.sum", "go.mod", "sub/go.sum", "package-lock.json", "yarn.lock", "Cargo.lock", "poetry.lock"} {
		if !isDocOnlyFile(f) {
			t.Errorf("%s is surveyed and theorized as code", f)
		}
	}
	for _, f := range []string{"agent/agent.go", "runner.go", "src/participant.cpp", "go.go", "mod.rs"} {
		if isDocOnlyFile(f) {
			t.Errorf("%s is code, and left out", f)
		}
	}
}
