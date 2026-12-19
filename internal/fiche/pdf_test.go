package fiche

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/E-C-G/kura-ctl/internal/store"
)

// TestPDF : le PDF de la fiche est un document valide (en-tête, table des renvois,
// fin), sur plusieurs pages, et ne contient aucun secret de la configuration.
func TestPDF(t *testing.T) {
	id := newAgeKey(t)
	b := store.Bucket{Name: "acme-srv01", Region: "eu-central-1", ClientCode: "acme", Poste: "SRV01", Platform: store.PlatformWindows}
	in := input(t, store.PlatformWindows, windowsConfig(b, id.Recipient().String()))
	d, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Consigne(in)
	if err != nil {
		t.Fatal(err)
	}
	one := d.PDF(now)
	book := PDFBook("ACME", now, d, c)
	for name, p := range map[string][]byte{"fiche": one, "recueil": book} {
		if !bytes.HasPrefix(p, []byte("%PDF-1.4")) || !bytes.HasSuffix(p, []byte("%%EOF\n")) || !bytes.Contains(p, []byte("startxref")) {
			t.Fatalf("%s : PDF mal formé", name)
		}
		for _, secret := range []string{id.String(), "AGE-SECRET-KEY-1", "PRIVATE KEY", "PUBLIC KEY BLOCK", "hc-ping.com"} {
			if bytes.Contains(p, []byte(secret)) {
				t.Errorf("%s : %q dans le PDF", name, secret)
			}
		}
	}
	pages := func(p []byte) int { return bytes.Count(p, []byte("/Type /Page ")) }
	if pages(one) < 2 || pages(book) <= pages(one) {
		t.Errorf("pages : fiche %d, recueil %d", pages(one), pages(book))
	}
	// Accents en WinAnsi, commandes en Courier.
	if !bytes.Contains(one, []byte("Proc\xe9dure")) && !bytes.Contains(one, []byte("proc\xe9dure")) {
		t.Error("accents non codés en WinAnsi")
	}
	if !bytes.Contains(one, []byte("/F3 8.50 Tf")) || !strings.Contains(string(one), `kura-agent.exe`) {
		t.Error("commandes absentes ou pas en Courier")
	}
	if dir := os.Getenv("KURA_PDF_OUT"); dir != "" {
		_ = os.WriteFile(dir+"/fiche.pdf", one, 0o644)
		_ = os.WriteFile(dir+"/recueil.pdf", book, 0o644)
	}
}
