package certificat

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/E-C-G/kura-agent/pkg/pra"
	"github.com/E-C-G/kura-ctl/internal/kit"
)

// AgentAhead indique si le certificat vient d'un kura-agent d'une série plus récente
// que celle dont la console lit le format (kit.AgentSeries, celle de son go.mod) : les
// champs ajoutés depuis sont ignorés à la lecture, sans erreur. Le poste y arrive par
// self-update quand la console n'a pas encore été mise à jour.
func AgentAhead(agent string) bool { return seriesAfter(agent, kit.AgentSeries) }

// AheadMessage : avertissement d'un certificat produit par un kura-agent plus récent.
func AheadMessage(agent string) string {
	return fmt.Sprintf("certificat produit par kura-agent %s, console en série %s : des informations du certificat "+
		"peuvent manquer ; mettre à jour kura-ctl", agent, kit.AgentSeries)
}

// AgentOf : version de kura-agent qui a produit un certificat (fichier signé tel
// qu'importé) ; "" s'il est illisible.
func AgentOf(signed []byte) string {
	_, p, err := pra.Parse(signed)
	if err != nil {
		return ""
	}
	return p.Versions.Agent
}

// UncheckedJobs : jobs « ok » dont aucun fichier n'a été contrôlé dans son contenu
// (structure ou taille seule ; kura-agent 0.28, absent des certificats antérieurs).
func UncheckedJobs(p pra.Payload) []string {
	var ids []string
	for _, j := range p.Jobs {
		if j.ContentUnchecked {
			ids = append(ids, j.ID)
		}
	}
	return ids
}

// seriesAfter : la série majeure.mineure de ver est plus récente que series ; faux si
// l'une ou l'autre est illisible (rien à signaler plutôt qu'une fausse alerte).
func seriesAfter(ver, series string) bool {
	a, okA := majorMinor(strings.TrimPrefix(strings.TrimSpace(ver), "v"))
	b, okB := majorMinor(series)
	if !okA || !okB {
		return false
	}
	return a[0] > b[0] || a[0] == b[0] && a[1] > b[1]
}

func majorMinor(v string) ([2]int, bool) {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return [2]int{}, false
	}
	var out [2]int
	for i := range out {
		n, err := strconv.Atoi(parts[i])
		if err != nil || n < 0 {
			return [2]int{}, false
		}
		out[i] = n
	}
	return out, true
}
