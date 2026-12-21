package poste

import (
	"fmt"
	"strings"
	"time"

	"github.com/E-C-G/kura-agent/pkg/config"
	"github.com/E-C-G/kura-ctl/internal/store"
)

// VerifyPlan : test de restauration du poste (section verify de kura-agent, EVO-04),
// tel que la console le lit dans la configuration.
type VerifyPlan struct {
	// Configured : section verify présente. Sans elle, aucun test n'est planifié.
	Configured bool
	// Every : intervalle des tests planifiés ; 0 : jamais planifié (section absente ou
	// every: off).
	Every       time.Duration
	SampleFiles int
	MaxBytes    int64
	Jobs        []string
	// Dedicated : bilan sur un check healthchecks ou un webhook propre au test
	// (verify.report) ; sinon par notify.report.
	Dedicated bool
	// Certificate : chaque test planifié produit un certificat de PRA signé (EVO-22).
	Certificate bool
}

// Scheduled indique si le poste lance le test de lui-même.
func (v VerifyPlan) Scheduled() bool { return v.Every > 0 }

// EveryLabel : « tous les 7 jours », « tous les jours », « non planifié ».
func (v VerifyPlan) EveryLabel() string {
	days := int(v.Every / (24 * time.Hour))
	switch {
	case v.Every <= 0:
		return "non planifié"
	case days == 1:
		return "tous les jours"
	}
	return fmt.Sprintf("tous les %d jours", days)
}

// Summary : ce que relit un test, pour la page du poste.
func (v VerifyPlan) Summary() string {
	jobs := "tous les jobs"
	if len(v.Jobs) > 0 {
		jobs = "jobs " + strings.Join(v.Jobs, ", ")
	}
	return fmt.Sprintf("%d fichier(s) par job au hasard plus le plus récent, %s au plus, %s", v.SampleFiles, sizeLabel(v.MaxBytes), jobs)
}

func verifyPlan(cfg *config.Config) VerifyPlan {
	s := cfg.VerifySettings()
	return VerifyPlan{Configured: s.Configured, Every: s.Every, SampleFiles: s.SampleFiles,
		MaxBytes: s.MaxBytes, Jobs: s.Jobs, Dedicated: s.Report != nil, Certificate: s.Certificate}
}

// VerifyOf lit le test de restauration d'une configuration enregistrée (every de
// chaque poste) ; ok faux si la configuration est illisible.
func VerifyOf(text string, p store.Platform) (plan VerifyPlan, ok bool) {
	if p == "" {
		p = store.PlatformWindows
	}
	cfg, err := config.Parse([]byte(text), config.LoadOptions{Env: fakeEnv{linux: p.Linux()}})
	if err != nil {
		return VerifyPlan{}, false
	}
	return verifyPlan(cfg), true
}

// sizeLabel : volume en unités de kura-agent (puissances de 1024).
func sizeLabel(n int64) string {
	for _, u := range []struct {
		unit string
		size int64
	}{{"TB", config.TB}, {"GB", config.GB}, {"MB", config.MB}} {
		if n >= u.size && n%u.size == 0 {
			return fmt.Sprintf("%d %s", n/u.size, u.unit)
		}
	}
	if n >= config.GB {
		return fmt.Sprintf("%.1f GB", float64(n)/float64(config.GB))
	}
	return fmt.Sprintf("%d octets", n)
}

// verifyWarnings : verify.sample_files: 0 avec des jobs de fichiers testés. Depuis
// kura-agent 0.28, un tel job ne relit aucun fichier et finit partiel, jamais « ok ».
func verifyWarnings(cfg *config.Config) []string {
	s := cfg.VerifySettings()
	if !s.Configured || s.SampleFiles != 0 {
		return nil
	}
	tested := map[string]bool{}
	for _, id := range s.Jobs {
		tested[id] = true
	}
	var ids []string
	for _, j := range cfg.Jobs {
		if j.Prepare == "" && (len(s.Jobs) == 0 || tested[j.ID]) {
			ids = append(ids, j.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("verify.sample_files: 0 : aucun fichier relu pour les jobs %s, dont chaque test "+
		"finit partiel, jamais « ok » ; laisser 20 pour un test complet", strings.Join(ids, ", "))}
}
