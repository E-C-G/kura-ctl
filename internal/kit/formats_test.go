package kit

import (
	"flag"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/E-C-G/kura-agent/pkg/config"
	"github.com/E-C-G/kura-agent/pkg/pack"
	"github.com/E-C-G/kura-agent/pkg/pra"
)

var updateFormats = flag.Bool("update-formats", false, "réécrit testdata/agent-formats.txt")

const formatsFile = "testdata/agent-formats.txt"

// agentFormats : champs des formats de kura-agent que la console lit ou écrit
// (configuration du poste, paquet, certificat de PRA), un par ligne : type, champ, type
// du champ et balises yaml/json. Les types d'autres modules (time.Time…) ne sont pas
// détaillés.
func agentFormats() []string {
	seen := map[reflect.Type]bool{}
	var lines []string
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map {
			if t.Kind() == reflect.Map {
				walk(t.Key())
			}
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct || seen[t] || !strings.HasPrefix(t.PkgPath(), "github.com/E-C-G/kura-agent/") {
			return
		}
		seen[t] = true
		name := t.String()
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			var tags []string
			for _, k := range []string{"yaml", "json"} {
				if v, ok := f.Tag.Lookup(k); ok {
					tags = append(tags, fmt.Sprintf("%s:%q", k, v))
				}
			}
			lines = append(lines, strings.TrimSpace(fmt.Sprintf("%s.%s %s %s", name, f.Name, f.Type, strings.Join(tags, " "))))
			walk(f.Type)
		}
	}
	for _, v := range []any{config.Config{}, pack.Contents{}, pack.Credential{}, pra.Envelope{}, pra.Payload{}} {
		walk(reflect.TypeOf(v))
	}
	sort.Strings(lines)
	return lines
}

// Formats de kura-agent connus de la console. Une montée de kura-agent qui ajoute,
// retire ou change un champ fait échouer ce test avec la liste des écarts : décider,
// pour chacun, de le reprendre (modèle de départ et règles dans internal/poste, page du
// certificat, PDF, rapport mensuel) ou de l'ignorer, puis
// go test ./internal/kit -run TestAgentFormats -update-formats.
func TestAgentFormats(t *testing.T) {
	got := agentFormats()
	if *updateFormats {
		if err := os.WriteFile(formatsFile, []byte(strings.Join(got, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	data, err := os.ReadFile(formatsFile)
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(strings.ReplaceAll(string(data), "\r\n", "\n")), "\n") {
		known[l] = true
	}
	now := map[string]bool{}
	var diff []string
	for _, l := range got {
		now[l] = true
		if !known[l] {
			diff = append(diff, "+ "+l)
		}
	}
	for l := range known {
		if !now[l] {
			diff = append(diff, "- "+l)
		}
	}
	if len(diff) > 0 {
		sort.Strings(diff)
		t.Fatalf("formats de kura-agent %s changés depuis %s :\n%s\n\nPour chaque champ : le reprendre dans la console (internal/poste, certificat, rapport) "+
			"ou l'ignorer, puis : go test ./internal/kit -run TestAgentFormats -update-formats", AgentSeries, formatsFile, strings.Join(diff, "\n"))
	}
}
