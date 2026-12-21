package certificat

import (
	"strings"
	"testing"

	"github.com/E-C-G/kura-agent/pkg/pra"
	"github.com/E-C-G/kura-ctl/internal/kit"
)

// Un certificat d'une série de kura-agent plus récente que celle de la console est signalé.
func TestAgentAhead(t *testing.T) {
	for v, want := range map[string]bool{
		"0.28.0": false, "0.28.3": false, "v0.28.1": false, "0.27.0": false, "0.9.1": false,
		"0.29.0": true, "0.30.0-rc1": true, "1.0.0": true, "": false, "dev": false, "0.x.1": false,
	} {
		if got := seriesAfter(v, "0.28"); got != want {
			t.Errorf("%q : %v, attendu %v", v, got, want)
		}
	}
	if AgentAhead(kit.AgentSeries+".0") || !AgentAhead("99.0.0") {
		t.Error("AgentAhead ne suit pas kit.AgentSeries")
	}
	if m := AheadMessage("99.0.0"); !strings.Contains(m, "kura-agent 99.0.0") || !strings.Contains(m, "série "+kit.AgentSeries) || !strings.Contains(m, "mettre à jour kura-ctl") {
		t.Error(m)
	}
}

func TestUncheckedJobs(t *testing.T) {
	p := pra.Payload{Jobs: []pra.JobCheck{{ID: "data"}, {ID: "compta", ContentUnchecked: true}}}
	if got := UncheckedJobs(p); len(got) != 1 || got[0] != "compta" {
		t.Fatal(got)
	}
}
