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

// 12/16 03:56-04:05 moonds: the task's references failed to clone and the discovery's answer
// named chen-daqi312/moonds, the dev repo; it was cloned and theorized as a reference
func TestTheDiscoverysAnswerDoesNotMakeTheDevRepoAReference(t *testing.T) {
	RegisterDevRepo("chen-daqi312", "moonds", "")
	defer func() {
		dev_repos_mu.Lock()
		delete(dev_repos, "chen-daqi312/moonds")
		dev_repos_mu.Unlock()
	}()
	got := withoutDevRepos(parseRefRepos("chen-daqi312/moonds\neProsima/Fast-DDS\ngong-sisi2131/einsteinOS\n"))
	var names []string
	for _, r := range got {
		names = append(names, r.Owner+"/"+r.Name)
		if r.Owner == "chen-daqi312" && r.Name == "moonds" {
			t.Errorf("the dev repo chen-daqi312/moonds is kept as a reference")
		}
	}
	if len(got) != 2 {
		t.Errorf("kept %v, want the two references eProsima/Fast-DDS and gong-sisi2131/einsteinOS", names)
	}
	if n := len(withoutDevRepos(parseRefRepos("eProsima/Fast-DDS\n"))); n != 1 {
		t.Errorf("a name that is no dev repo is dropped (%d kept)", n)
	}
}
