package kernel

import (
	"testing"
)

func TestTheIntegrationUnitIsTheLastUnitAndPassesOnItsOwn(t *testing.T) {
	p := newDevPlan("ref/proj", "sha", mods("A"), [][]string{{"A"}}, "plan")
	if !p.SetIntegrationUnit("uintegrationx") || p.SetIntegrationUnit("uintegrationx") {
		t.Fatal("set once")
	}
	l := p.Leaves()
	last := l[len(l)-1]
	if !last.Integration || p.UnitPass(last) {
		t.Fatal("last, not passed")
	}
	p.MarkUnitPass(last)
	if !p.UnitPass(last) {
		t.Fatal("pass")
	}
}
