package web

import (
	"bytes"
	"context"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/E-C-G/kura-ctl/internal/fiche"
	"github.com/E-C-G/kura-ctl/internal/poste"
	"github.com/E-C-G/kura-ctl/internal/store"
)

func notesForm(tok, confirm string, kv ...string) url.Values {
	f := url.Values{"csrf": {tok}, "confirm": {confirm}}
	for i := 0; i+1 < len(kv); i += 2 {
		f.Set(kv[i], kv[i+1])
	}
	return f
}

// Poste sans configuration en base : fiche refusée, renvoi vers l'import.
func TestFicheBlockedWithoutConfig(t *testing.T) {
	hn, _ := adminHarness(t, nil)
	body := hn.do("GET", "/buckets/acme-srv01", nil, nil).Body.String()
	if !strings.Contains(body, "Importer d'abord la configuration du poste") || strings.Contains(body, `href="/buckets/acme-srv01/fiche"`) {
		t.Fatal("page du bucket : fiche proposée sans configuration")
	}
	for _, p := range []string{"/buckets/acme-srv01/fiche", "/buckets/acme-srv01/fiche.md", "/buckets/acme-srv01/consigne"} {
		rec := hn.do("GET", p, nil, nil)
		if rec.Code != http.StatusConflict {
			t.Errorf("%s : %d", p, rec.Code)
		}
		if p == "/buckets/acme-srv01/fiche" && !strings.Contains(rec.Body.String(), `href="/buckets/acme-srv01/poste/importer"`) {
			t.Error("fiche refusée sans lien vers l'import")
		}
	}
	if strings.Contains(hn.do("GET", "/audit", nil, nil).Body.String(), "fiche de restauration") {
		t.Fatal("fiche refusée notée comme imprimée")
	}
}

var packPwRe = regexp.MustCompile(`<strong class="password">([A-Z0-9-]+)</strong>`)

func TestFicheFlow(t *testing.T) {
	hn, tok := adminHarness(t, nil)
	ctx := context.Background()
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := hn.st.Bucket(ctx, "acme-srv01")
	text := strings.Replace(poste.TemplateFor(b, store.PlatformWindows), "\njobs:\n", `
tools:
  pg_dump: "C:/Program Files/PostgreSQL/17/bin/pg_dump.exe"
prepare:
  - id: compta-db
    type: db_export
    engine: postgresql
    user: kura_backup
    password: credential:compta-db
    databases: [compta]
  - id: compta-chiffre
    type: age
    input: compta-db
    recipients:
      - `+id.Recipient().String()+`

jobs:
  - id: compta
    source: "${STAGING:compta-chiffre}"
    destination: BASES/COMPTA
`, 1)
	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/poste", url.Values{"csrf": {tok}, "yaml": {text}}, nil), "/buckets/acme-srv01")

	// Une clé du poste et son paquet : leurs secrets ne doivent apparaître nulle part.
	rec := hn.do("POST", "/buckets/acme-srv01/cles", url.Values{"csrf": {tok}, "confirm": {"acme-srv01"}, "paquet": {"cle"}, "credential": {"wasabi"}, "once": {hn.once()}}, nil)
	pm := packPwRe.FindStringSubmatch(rec.Body.String())
	if pm == nil {
		t.Fatalf("paquet non créé :\n%s", rec.Body.String())
	}
	// La clé secrète d'administration (« SECRET ») est cherchée dans la fiche seule : la
	// consigne cite le préfixe AGE-SECRET-KEY- pour dire ce qu'est une clé privée.
	secrets := []string{pm[1], "secret-poste-0001", id.String()}

	body := hn.do("GET", "/buckets/acme-srv01", nil, nil).Body.String()
	for _, want := range []string{`href="/buckets/acme-srv01/fiche"`, `href="/buckets/acme-srv01/consigne"`, `href="/buckets/acme-srv01/consigne/temoin/1"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page du bucket sans %s", want)
		}
	}

	// Champs complémentaires : secret refusé, confirmation exigée, audit.
	for _, f := range []url.Values{
		notesForm(tok, "acme-srv01", "key_locations", "AGE-SECRET-KEY-1QQQQ"),
		notesForm(tok, "acme-srv01", "restore_notes", "mot de passe : Soleil2026"),
		notesForm(tok, "acme", "contact_name", "Alice Martin"),
	} {
		expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/fiche/champs", f, nil), "/buckets/acme-srv01")
		if n, _ := hn.st.PosteNotes(ctx, "acme-srv01"); !n.Empty() {
			t.Fatalf("champs enregistrés malgré le refus : %+v", n)
		}
	}
	if !strings.Contains(html.UnescapeString(hn.do("GET", "/buckets/acme-srv01", nil, nil).Body.String()), "Rien n'a été enregistré") {
		t.Fatal("refus non expliqué")
	}
	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/fiche/champs", notesForm(tok, "acme-srv01",
		"contact_name", "Alice <Martin>", "contact_phone", "01 23 45 67 89", "key_holders", "Alice, Bob",
		"key_locations", "coffre du bureau", "restore_notes", "Réinstaller Sage avant la base."), nil), "/buckets/acme-srv01")
	if n, _ := hn.st.PosteNotes(ctx, "acme-srv01"); n.KeyHolders != "Alice, Bob" {
		t.Fatalf("champs : %+v", n)
	}
	// Contact de l'éditeur (réglages).
	expectRedirect(t, hn.do("POST", "/settings/fiche", url.Values{"csrf": {tok}, "editor": {"E-C-G, 04 00 00 00 00"}}, nil), "/settings")
	if rec := hn.do("POST", "/settings/fiche", url.Values{"csrf": {tok}, "editor": {"password=x"}}, nil); !strings.Contains(rec.Body.String(), "Rien n&#39;a été enregistré") {
		t.Fatal("contact de l'éditeur avec un secret accepté")
	}

	// Page imprimable, français puis anglais.
	rec = hn.do("GET", "/buckets/acme-srv01/fiche", nil, nil)
	page := html.UnescapeString(rec.Body.String())
	if rec.Code != http.StatusOK {
		t.Fatalf("fiche : %d\n%s", rec.Code, page)
	}
	for _, want := range []string{"Fiche de restauration · SRV01", "Acme (acme)", "BASES/COMPTA/", "compta.dump.age", "AKIDPOSTE0001",
		id.Recipient().String(), "Alice, Bob", "coffre du bureau", "E-C-G, 04 00 00 00 00", "Réinstaller Sage", "100000000042",
		`"C:\Program Files\Kura\kura-agent.exe" restore`, "inconnue de la console"} {
		if !strings.Contains(page, want) {
			t.Errorf("fiche sans %q", want)
		}
	}
	if strings.Contains(rec.Body.String(), "Alice <Martin>") || !strings.Contains(rec.Body.String(), "Alice &lt;Martin&gt;") {
		t.Error("champ libre non échappé dans la page")
	}
	// CSP : aucun style ni script en ligne.
	for _, bad := range []string{"style=", "<style", "<script>", " onclick="} {
		if strings.Contains(rec.Body.String(), bad) {
			t.Errorf("fiche avec %q", bad)
		}
	}
	en := html.UnescapeString(hn.do("GET", "/buckets/acme-srv01/fiche?langue=en", nil, nil).Body.String())
	if !strings.Contains(en, "Restore sheet · SRV01") || !strings.Contains(en, "Where the backups are") {
		t.Error("fiche anglaise")
	}

	// Markdown, consigne, témoin.
	md := hn.do("GET", "/buckets/acme-srv01/fiche.md", nil, nil)
	if !strings.HasPrefix(md.Header().Get("Content-Type"), "text/markdown") || !strings.Contains(md.Header().Get("Content-Disposition"), "fiche-restauration-acme-srv01-") ||
		!strings.Contains(md.Body.String(), "# Fiche de restauration · SRV01") {
		t.Fatalf("Markdown : %v\n%s", md.Header(), md.Body.String())
	}
	cons := hn.do("GET", "/buckets/acme-srv01/consigne", nil, nil).Body.String()
	if !strings.Contains(html.UnescapeString(cons), "Consigne de garde des clés privées · SRV01") {
		t.Fatal("consigne")
	}
	consMD := hn.do("GET", "/buckets/acme-srv01/consigne.md?langue=en", nil, nil)
	if !strings.Contains(consMD.Header().Get("Content-Disposition"), "key-custody-acme-srv01-") {
		t.Fatal("consigne en Markdown")
	}
	w := hn.do("GET", "/buckets/acme-srv01/consigne/temoin/1", nil, nil)
	if !strings.Contains(w.Header().Get("Content-Disposition"), "kura-temoin.age") {
		t.Fatalf("témoin : %v", w.Header())
	}
	r, err := age.Decrypt(bytes.NewReader(w.Body.Bytes()), id)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(r); string(got) != fiche.WitnessText {
		t.Fatalf("témoin : %q", got)
	}
	if rec := hn.do("GET", "/buckets/acme-srv01/consigne/temoin/2", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("témoin d'une clé absente : %d", rec.Code)
	}

	// Aucun secret dans les documents générés.
	for _, doc := range []string{rec.Body.String(), page, en, md.Body.String(), cons, consMD.Body.String()} {
		for _, s := range secrets {
			if strings.Contains(doc, s) {
				t.Errorf("secret %q dans un document", s)
			}
		}
	}
	for _, p := range []string{"/buckets/acme-srv01/fiche", "/buckets/acme-srv01/fiche?langue=en", "/buckets/acme-srv01/fiche.md", "/buckets/acme-srv01/consigne"} {
		all := secrets
		if !strings.Contains(p, "consigne") {
			all = append(all, "SECRET")
		}
		for _, s := range all {
			if strings.Contains(hn.do("GET", p, nil, nil).Body.String(), s) {
				t.Errorf("%s contient le secret %q", p, s)
			}
		}
	}

	// Journal : affichage, téléchargements et champs, avec l'empreinte.
	journal := html.UnescapeString(hn.do("GET", "/audit", nil, nil).Body.String())
	in, err := hn.srv.ficheInput(ctx, b, fiche.FR)
	if err != nil {
		t.Fatal(err)
	}
	fp := fiche.Fingerprint(in)
	for _, want := range []string{"fiche de restauration affichée pour impression", "fiche de restauration téléchargée (Markdown)",
		"consigne de garde des clés téléchargée (Markdown)", "fichier témoin de la consigne téléchargé",
		"champs de la fiche de restauration modifiés", "contact chez le client, téléphone du contact", "empreinte " + fp} {
		if !strings.Contains(journal, want) {
			t.Errorf("journal sans %q", want)
		}
	}
}

// Configuration de la console différente de celle connue sur le poste : bandeau.
func TestFicheStaleBanner(t *testing.T) {
	hn, tok := adminHarness(t, nil)
	ctx := context.Background()
	tmpl := templateText(t, hn)
	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/poste", url.Values{"csrf": {tok}, "yaml": {tmpl}}, nil), "/buckets/acme-srv01")
	if err := hn.st.SetPosteSHA(ctx, "acme-srv01", poste.TextSHA256(tmpl+"# modifiée sur le poste\n")); err != nil {
		t.Fatal(err)
	}
	page := html.UnescapeString(hn.do("GET", "/buckets/acme-srv01/fiche", nil, nil).Body.String())
	if !strings.Contains(page, "configuration du poste modifiée depuis, importer la configuration avant d'imprimer.") {
		t.Fatal("bandeau de configuration périmée absent")
	}
	if strings.Contains(page, "Consigne de garde") {
		t.Fatal("consigne proposée sans chiffrement")
	}
	if rec := hn.do("GET", "/buckets/acme-srv01/consigne", nil, nil); rec.Code != http.StatusConflict {
		t.Fatalf("consigne sans chiffrement : %d", rec.Code)
	}
}

var empreinteRe = regexp.MustCompile(`name="empreinte" value="([0-9a-f]+)"`)

// ageConfigText : modèle du poste, plus un export chiffré pour la clé age donnée.
func ageConfigText(b store.Bucket, recipient string) string {
	return strings.Replace(poste.TemplateFor(b, store.PlatformWindows), "\njobs:\n", `
tools:
  zip: "C:/Program Files/7-Zip/7z.exe"
prepare:
  - id: courrier
    type: zip
    source: "D:/Courrier"
  - id: courrier-chiffre
    type: age
    input: courrier
    recipients:
      - `+recipient+`

jobs:
  - id: courrier
    source: "${STAGING:courrier-chiffre}"
    destination: COURRIER
`, 1)
}

// Fiche remise (impression, PDF, recueil), puis à réimprimer quand ce qu'elle décrit
// change ; consigne à remettre quand un destinataire change.
func TestFicheReprint(t *testing.T) {
	hn, tok := adminHarness(t, nil)
	ctx := context.Background()
	b, _ := hn.st.Bucket(ctx, "acme-srv01")
	keyA, _ := age.GenerateX25519Identity()
	keyB, _ := age.GenerateX25519Identity()
	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/poste", url.Values{"csrf": {tok}, "yaml": {ageConfigText(b, keyA.Recipient().String())}}, nil), "/buckets/acme-srv01")

	bucketPage := func() string { return html.UnescapeString(hn.do("GET", "/buckets/acme-srv01", nil, nil).Body.String()) }
	overview := func() string { return html.UnescapeString(hn.do("GET", "/", nil, nil).Body.String()) }
	if p := bucketPage(); !strings.Contains(p, "Fiche jamais imprimée") || !strings.Contains(p, "Consigne de garde des clés jamais remise") ||
		!strings.Contains(p, `href="/buckets/acme-srv01/fiche.pdf"`) {
		t.Fatal("page du bucket : état « jamais imprimée » ou lien PDF absent")
	}
	if strings.Contains(overview(), "à réimprimer :") {
		t.Fatal("fiche jamais imprimée signalée à réimprimer")
	}

	// Impression depuis la page : l'empreinte de la page doit être celle d'à présent.
	m := empreinteRe.FindStringSubmatch(hn.do("GET", "/buckets/acme-srv01/fiche", nil, nil).Body.String())
	if m == nil {
		t.Fatal("page de la fiche sans empreinte pour l'impression")
	}
	if rec := hn.do("POST", "/buckets/acme-srv01/fiche/imprimee", url.Values{"csrf": {tok}, "empreinte": {"0000"}}, nil); rec.Code != http.StatusConflict {
		t.Fatalf("impression d'une page périmée : %d", rec.Code)
	}
	if got, _ := hn.st.FichesIssued(ctx, "acme-srv01"); len(got) != 0 {
		t.Fatalf("impression refusée notée : %v", got)
	}
	if rec := hn.do("POST", "/buckets/acme-srv01/fiche/imprimee", url.Values{"csrf": {"faux"}, "empreinte": {m[1]}}, nil); rec.Code == http.StatusNoContent {
		t.Fatal("impression notée sans jeton anti-CSRF")
	}
	if rec := hn.do("POST", "/buckets/acme-srv01/fiche/imprimee", url.Values{"csrf": {tok}, "empreinte": {m[1]}}, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("impression : %d %s", rec.Code, rec.Body.String())
	}
	if p := bucketPage(); !strings.Contains(p, "Fiche à jour : remise le") || !strings.Contains(p, "(impression, en français)") {
		t.Fatal("fiche imprimée non signalée à jour")
	}

	// Consigne en PDF.
	pdf := hn.do("GET", "/buckets/acme-srv01/consigne.pdf?langue=en", nil, nil)
	if pdf.Header().Get("Content-Type") != "application/pdf" || !strings.Contains(pdf.Header().Get("Content-Disposition"), "key-custody-acme-srv01-") ||
		!bytes.HasPrefix(pdf.Body.Bytes(), []byte("%PDF-")) || bytes.Contains(pdf.Body.Bytes(), []byte(keyA.String())) {
		t.Fatalf("consigne en PDF : %v", pdf.Header())
	}
	if !strings.Contains(bucketPage(), "Consigne à jour : remise le") {
		t.Fatal("consigne remise non signalée à jour")
	}

	// Un champ change : fiche à réimprimer, consigne toujours à jour (les détenteurs
	// et les lieux n'ont pas changé).
	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/fiche/champs", notesForm(tok, "acme-srv01", "contact_name", "Alice"), nil), "/buckets/acme-srv01")
	if p := bucketPage(); !strings.Contains(p, "Fiche de restauration à réimprimer") || strings.Contains(p, "Consigne de garde des clés à remettre") {
		t.Fatal("champ changé : état des fiches")
	}
	ov := overview()
	if !strings.Contains(ov, "fiche de restauration à réimprimer : ce qu'elle décrit a changé") || !strings.Contains(ov, `href="/buckets/acme-srv01#fiche"`) ||
		strings.Contains(ov, "consigne de garde des clés à remettre") || !strings.Contains(ov, "1 à réimprimer") {
		t.Fatal("vue d'ensemble : fiche à réimprimer non signalée")
	}

	// PDF de la fiche : de nouveau à jour.
	pdf = hn.do("GET", "/buckets/acme-srv01/fiche.pdf", nil, nil)
	if !bytes.HasPrefix(pdf.Body.Bytes(), []byte("%PDF-")) || !strings.Contains(pdf.Header().Get("Content-Disposition"), "fiche-restauration-acme-srv01-") {
		t.Fatalf("fiche en PDF : %v", pdf.Header())
	}
	if strings.Contains(overview(), "à réimprimer :") {
		t.Fatal("fiche retéléchargée toujours à réimprimer")
	}

	// Nouveau destinataire age : fiche et consigne à refaire.
	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/poste", url.Values{"csrf": {tok}, "yaml": {ageConfigText(b, keyB.Recipient().String())}}, nil), "/buckets/acme-srv01")
	ov = overview()
	if !strings.Contains(ov, "fiche de restauration à réimprimer") || !strings.Contains(ov, "consigne de garde des clés à remettre au client") {
		t.Fatal("nouveau destinataire : fiche ou consigne non signalée")
	}

	// Recueil du client : la fiche de acme-srv01, et acme-srv02 (sans configuration)
	// nommé en page de garde.
	if err := hn.st.ImportBucket(ctx, store.Bucket{Name: "acme-srv02", Region: "eu-central-1", ClientCode: "acme", Poste: "SRV02"}); err != nil {
		t.Fatal(err)
	}
	if err := hn.st.EnsureClient(ctx, store.Client{Code: "beta", Name: "Beta"}); err != nil {
		t.Fatal(err)
	}
	if err := hn.st.ImportBucket(ctx, store.Bucket{Name: "beta-srv01", Region: "eu-central-1", ClientCode: "beta"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(overview(), `href="/clients/acme/fiches.pdf"`) {
		t.Fatal("vue d'ensemble sans le recueil du client")
	}
	book := hn.do("GET", "/clients/acme/fiches.pdf", nil, nil)
	body := book.Body.Bytes()
	if book.Code != http.StatusOK || !bytes.HasPrefix(body, []byte("%PDF-")) || !strings.Contains(book.Header().Get("Content-Disposition"), "fiches-restauration-acme-") ||
		!bytes.Contains(body, []byte("acme-srv02")) || !bytes.Contains(body, []byte("importer d'abord")) || bytes.Contains(body, []byte(keyB.String())) {
		t.Fatalf("recueil : %d %v", book.Code, book.Header())
	}
	if bytes.Count(body, []byte("/Type /Page ")) < 3 {
		t.Fatal("recueil sans page de garde ni fiche")
	}
	if got, _ := hn.st.FichesIssued(ctx, "acme-srv01"); got["fiche"].How != "recueil PDF du client" {
		t.Fatalf("fiche du recueil non notée : %+v", got)
	}
	if got, _ := hn.st.FichesIssued(ctx, "acme-srv02"); len(got) != 0 {
		t.Fatal("fiche refusée notée comme remise")
	}
	if rec := hn.do("GET", "/clients/beta/fiches.pdf", nil, nil); rec.Code != http.StatusConflict {
		t.Fatalf("recueil sans fiche possible : %d", rec.Code)
	}
	if rec := hn.do("GET", "/clients/inconnu/fiches.pdf", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("client inconnu : %d", rec.Code)
	}

	journal := html.UnescapeString(hn.do("GET", "/audit", nil, nil).Body.String())
	for _, want := range []string{"fiche de restauration imprimée", "consigne de garde des clés téléchargée (PDF)", "fiche de restauration téléchargée (PDF)",
		"recueil des fiches de restauration téléchargé", "1 fiche(s) : acme-srv01 ; 1 refusée(s)"} {
		if !strings.Contains(journal, want) {
			t.Errorf("journal sans %q", want)
		}
	}
}
