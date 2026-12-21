package certificat

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/E-C-G/kura-agent/pkg/pra"
	"github.com/E-C-G/kura-ctl/internal/fiche"
	"github.com/E-C-G/kura-ctl/internal/store"
	"github.com/E-C-G/kura-ctl/internal/wasabi"
)

func TestDoc(t *testing.T) {
	priv, key := newKey(t, store.SigningActive, now.Add(-30*24*time.Hour), time.Time{})
	at := now.Add(-24 * time.Hour)
	p := payload(at)
	last := at.Add(-3 * time.Hour)
	rate, gap := 0.97, 26*3600.0
	p.RPO = pra.RPO{LastSuccess: &last, LastSuccessAgeS: 3 * 3600, SuccessRate: &rate, MaxGapS: &gap, Executed: 30, Succeeded: 29}
	p.Scope = pra.Scope{Jobs: []pra.ScopeJob{{ID: "data", Name: "Données", Source: "D:/Donnees", Destination: "DATA"}},
		Excluded: []pra.Excluded{{ID: "outlook", Reason: "job pas encore sauvegardé"}}}
	p.Jobs = []pra.JobCheck{{ID: "data", Result: "ok", Sampled: 21, TotalFiles: 1200, ETagOK: 21, SourceOK: 20, SourceChanged: 1},
		{ID: "chiffre", Result: "ok", Sampled: 5, TotalFiles: 40, ContentUnchecked: true}}
	p.Prepares = []pra.PrepareCheck{{ID: "gestion", Type: "db_export", Engine: "postgres", Result: "ok", Check: "pg_restore_list", Files: 1}}
	p.Versions.Tools = map[string]string{"pg_dump": "17.2"}
	data := sign(t, p, priv)
	c, err := Check(data, Inputs{Bucket: store.Bucket{Name: "acme-srv01", Poste: "SRV01"}, Keys: []store.SigningKey{key}, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	rec := c.Record()
	rec.ImportedAt = now
	settings := &wasabi.Settings{ReadAt: now.Add(-2 * time.Hour), Versioning: "Enabled",
		ObjectLock: wasabi.ObjectLock{Enabled: true, Mode: "COMPLIANCE", Days: 30},
		Lifecycle:  wasabi.Lifecycle{Present: true, NoncurrentDays: 90}, Policy: wasabi.Policy{Present: true, DenyVersionDeletion: true}}
	in := DocInputs{Cert: rec, Payload: c.Payload, Bucket: store.Bucket{Name: "acme-srv01", ClientCode: "acme", Poste: "SRV01"}, ClientName: "Acme",
		Settings: settings, Verify: Verification{At: now, Key: key, OK: true},
		Letterhead: &fiche.Letterhead{Lines: []string{"Éditeur SARL", "1 rue du Port"}}}
	d := Doc(in)
	md := strings.ReplaceAll(d.Markdown(), `\_`, "_")
	for _, want := range []string{
		Attestation("SRV01"), "Acme (acme)", "30 exécutées, 29 réussies", "97 %", "26 h 00 min", "Données (data)", "D:/Donnees", "outlook : job pas encore sauvegardé",
		"1 modifié(s) depuis à la source", "pg_restore_list", "conformité, 30 jours", "supprimées après 90 jours", "refusée par la stratégie",
		"pg_dump", key.Fingerprint, c.Digest, "contenu d'aucun fichier contrôlé (structure ou taille seule)", "signature valide", JSONName(rec), "kura-agent certificate --verify",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("%q absent :\n%s", want, md)
		}
	}
	pdf := d.PDF(now)
	if !bytes.Contains(pdf, data) || !bytes.Contains(pdf, []byte("/EmbeddedFiles")) || !bytes.Contains(pdf, []byte("diteur SARL")) {
		t.Fatal("certificat signé non joint, ou en-tête absent")
	}
	// pdftotext (poppler) relit le texte quand il est installé ; celui de Git pour
	// Windows n'écrit rien sur la sortie standard : sauté là.
	if path, err := exec.LookPath("pdftotext"); err == nil && runtime.GOOS != "windows" {
		f := filepath.Join(t.TempDir(), "c.pdf")
		_ = os.WriteFile(f, pdf, 0o600)
		out, err := exec.Command(path, f, "-").Output()
		text := strings.Join(strings.Fields(string(out)), " ")
		if err != nil || !strings.Contains(text, "Il ne remplace pas un audit sur place.") || !strings.Contains(text, "Vérification") {
			t.Fatalf("texte du PDF : %v\n%s", err, text)
		}
	}
	if dir := os.Getenv("KURA_PDF_OUT"); dir != "" {
		_ = os.WriteFile(dir+"/certificat.pdf", pdf, 0o644)
	}

	// Vérification échouée, ou clé révoquée depuis : bandeau en tête.
	in.Verify = Verification{At: now, Key: key, Err: "signature invalide"}
	if md := Doc(in).Markdown(); !strings.Contains(md, "Vérification échouée") || !strings.Contains(md, "ÉCHEC") {
		t.Fatalf("échec non signalé :\n%s", md)
	}
	key.Status, key.RevokedAt = store.SigningRevoked, now
	in.Verify = Verification{At: now, Key: key, OK: true}
	in.Settings = nil
	if md := Doc(in).Markdown(); !strings.Contains(md, "révoquée") || !strings.Contains(md, "jamais relevés") {
		t.Fatalf("révocation non signalée :\n%s", md)
	}
}
