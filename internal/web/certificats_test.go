package web

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"html"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/E-C-G/kura-agent/pkg/pra"
	"github.com/E-C-G/kura-ctl/internal/kit"
	"github.com/E-C-G/kura-ctl/internal/poste"
	"github.com/E-C-G/kura-ctl/internal/store"
)

// posteSigningKey : clé de signature en service depuis since, enregistrée comme si un
// paquet l'avait portée.
func posteSigningKey(t *testing.T, hn *harness, since time.Time) ed25519.PrivateKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// Horloge commune reculée le temps de l'enregistrement (sans requête entre-temps),
	// sous son verrou : les tâches de fond de la console la lisent aussi.
	back := hn.now().Sub(since)
	hn.advance(-back)
	defer hn.advance(back)
	fp := pra.Fingerprint(pub)
	if err := hn.st.AddSigningKey(ctx, store.SigningKey{Fingerprint: fp, Bucket: "acme-srv01", PublicKey: pra.PublicKeyText(pub), Origin: store.SigningFromSigning}); err != nil {
		t.Fatal(err)
	}
	if _, err := hn.st.ActivateSigningKey(ctx, "acme-srv01", fp); err != nil {
		t.Fatal(err)
	}
	return priv
}

func certFor(t *testing.T, key ed25519.PrivateKey, at time.Time, mod func(*pra.Payload)) []byte {
	t.Helper()
	last := at.Add(-5 * time.Hour)
	rate := 1.0
	p := pra.Payload{Number: "srv01-" + at.Format("20060102-1504"), IssuedAt: at.Add(8 * time.Minute), RunID: "verify-" + at.Format("2006-01-02_1504"),
		Result: pra.ResultOK, Host: "SRV01", Bucket: "acme-srv01",
		Test:     pra.Test{StartedAt: at, EndedAt: at.Add(7 * time.Minute), Scheduled: true},
		RPO:      pra.RPO{LastSuccess: &last, LastSuccessAgeS: 5 * 3600, SuccessRate: &rate, Executed: 30, Succeeded: 30},
		RTO:      pra.RTO{DurationS: 420, Bytes: 3 << 30, Files: 21, ThroughputBps: 8 << 20, EstimatedFullS: 4 * 3600},
		Versions: pra.Versions{Agent: "0.28.0"}}
	if mod != nil {
		mod(&p)
	}
	b, err := pra.Sign(p, key)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var seenDigestRe = regexp.MustCompile(`name="seen" value="([0-9a-f]{64})"`)

func TestCertificateImport(t *testing.T) {
	hn, tok := adminHarness(t, nil)
	ctx := context.Background()
	now := hn.now()
	key := posteSigningKey(t, hn, now.Add(-30*24*time.Hour))
	at := now.Add(-2 * 24 * time.Hour)
	cert := certFor(t, key, at, nil)
	post := func(f url.Values) string {
		t.Helper()
		f.Set("csrf", tok)
		return html.UnescapeString(hn.do("POST", "/buckets/acme-srv01/certificats/importer", f, nil).Body.String())
	}

	// Page d'import, puis aperçu du texte collé.
	if body := hn.do("GET", "/buckets/acme-srv01/certificats/importer", nil, nil).Body.String(); !strings.Contains(body, "kura-agent certificate --last") {
		t.Fatalf("page :\n%s", body)
	}
	body := post(url.Values{"certificat": {string(cert)}})
	m := seenDigestRe.FindStringSubmatch(body)
	if m == nil || !strings.Contains(body, "réussi") || !strings.Contains(body, "restauration complète estimée à 4 h 00 min") || !strings.Contains(body, "100 %") {
		t.Fatalf("aperçu :\n%s", body)
	}
	if cs, _ := hn.st.Certificates(ctx, "acme-srv01"); len(cs) != 0 {
		t.Fatal("certificat gardé dès l'aperçu")
	}
	// Sans le nom du bucket : rien.
	if body := post(url.Values{"certificat": {string(cert)}, "etape": {"confirmer"}, "seen": {m[1]}}); !strings.Contains(body, "retaper exactement") {
		t.Fatalf("sans confirmation :\n%s", body)
	}
	// Empreinte de l'aperçu différente du certificat envoyé : refus.
	if body := post(url.Values{"certificat": {string(cert)}, "etape": {"confirmer"}, "seen": {strings.Repeat("0", 64)}, "confirm": {"acme-srv01"}}); !strings.Contains(body, "a changé depuis l'aperçu") {
		t.Fatalf("aperçu périmé :\n%s", body)
	}
	rec := hn.do("POST", "/buckets/acme-srv01/certificats/importer", url.Values{"csrf": {tok}, "certificat": {string(cert)}, "etape": {"confirmer"}, "seen": {m[1]}, "confirm": {"acme-srv01"}}, nil)
	expectRedirect(t, rec, "/buckets/acme-srv01#certificats")
	cs, _ := hn.st.Certificates(ctx, "acme-srv01")
	if len(cs) != 1 || cs[0].Digest != m[1] || !cs[0].TestedAt.Equal(at) || cs[0].Result != "ok" {
		t.Fatalf("%+v", cs)
	}
	if full, _ := hn.st.Certificate(ctx, "acme-srv01", m[1]); !bytes.Equal(full.Signed, bytes.TrimSpace(cert)) {
		t.Fatal("fichier signé non gardé tel quel")
	}
	audit := html.UnescapeString(hn.do("GET", "/audit", nil, nil).Body.String())
	if !strings.Contains(audit, "certificat de PRA importé") || !strings.Contains(audit, m[1]) {
		t.Fatalf("journal :\n%s", audit)
	}
	page := html.UnescapeString(hn.do("GET", "/buckets/acme-srv01", nil, nil).Body.String())
	if !strings.Contains(page, "importé") || !strings.Contains(page, "certifié le") || !strings.Contains(page, cs[0].Number) {
		t.Fatalf("page du bucket :\n%s", page)
	}

	// Même test une seconde fois, même par un autre fichier : refusé.
	if body := post(url.Values{"certificat": {string(cert)}}); !strings.Contains(body, "déjà importé") {
		t.Fatalf("double import :\n%s", body)
	}
	// Certificat modifié : signature invalide, rien de gardé, raison claire.
	var env pra.Envelope
	if err := json.Unmarshal(certFor(t, key, at.Add(2*time.Hour), nil), &env); err != nil {
		t.Fatal(err)
	}
	env.Payload = bytes.Replace(env.Payload, []byte(`"rto":{"duration_s":420`), []byte(`"rto":{"duration_s":42`), 1)
	tampered, _ := json.Marshal(env)
	if body := post(url.Values{"certificat": {string(tampered)}}); !strings.Contains(body, "signature invalide") {
		t.Fatalf("modifié :\n%s", body)
	}
	other := certFor(t, key, at.Add(time.Hour), func(p *pra.Payload) { p.Host = "SRV02" })
	if body := post(url.Values{"certificat": {string(other)}}); !strings.Contains(body, "Certificat refusé, rien n'a été gardé : certificat du poste SRV02") {
		t.Fatalf("autre poste :\n%s", body)
	}
	if body := post(url.Values{"certificat": {"pas du json"}}); !strings.Contains(body, "pas un certificat de PRA") {
		t.Fatalf("illisible :\n%s", body)
	}
	// Refus à la confirmation : ligne d'audit en erreur.
	post(url.Values{"certificat": {string(other)}, "etape": {"confirmer"}, "confirm": {"acme-srv01"}})
	if audit := html.UnescapeString(hn.do("GET", "/audit", nil, nil).Body.String()); !strings.Contains(audit, "refusé : certificat du poste SRV02") {
		t.Fatalf("refus non journalisé :\n%s", audit)
	}

	// Fichier déposé (multipart).
	second := certFor(t, key, at.Add(24*time.Hour), func(p *pra.Payload) { p.Result = pra.ResultPartial; p.Warnings = []string{"1 fichier modifié depuis"} })
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("csrf", tok)
	fw, _ := mw.CreateFormFile("fichier", "srv01.kura-pra.json")
	_, _ = fw.Write(second)
	_ = mw.Close()
	req := httptest.NewRequest("POST", "/buckets/acme-srv01/certificats/importer", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Host = hn.host
	req.AddCookie(hn.cookie)
	rr := httptest.NewRecorder()
	hn.h.ServeHTTP(rr, req)
	body = html.UnescapeString(rr.Body.String())
	if !strings.Contains(body, "partiel") || !strings.Contains(body, "1 fichier modifié depuis") || seenDigestRe.FindStringSubmatch(body) == nil {
		t.Fatalf("fichier déposé :\n%s", body)
	}
}

func TestCertificateAlerts(t *testing.T) {
	hn, tok := adminHarness(t, nil)
	now := hn.now()
	overview := func() string { return html.UnescapeString(hn.do("GET", "/", nil, nil).Body.String()) }
	// Sans clé de signature : pas d'alerte « aucun certificat ».
	if strings.Contains(overview(), "aucun certificat de PRA") {
		t.Fatal("alerte pour un poste sans clé")
	}
	// Clé en service depuis 100 jours, sans test planifié connu (seuil 90 jours).
	key := posteSigningKey(t, hn, now.Add(-100*24*time.Hour))
	if !strings.Contains(overview(), "aucun certificat de PRA importé") {
		t.Fatal("alerte « aucun certificat » absente")
	}
	cert := certFor(t, key, now.Add(-80*24*time.Hour), nil)
	body := html.UnescapeString(hn.do("POST", "/buckets/acme-srv01/certificats/importer", url.Values{"csrf": {tok}, "certificat": {string(cert)}}, nil).Body.String())
	m := seenDigestRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("aperçu :\n%s", body)
	}
	hn.do("POST", "/buckets/acme-srv01/certificats/importer", url.Values{"csrf": {tok}, "certificat": {string(cert)}, "etape": {"confirmer"}, "seen": {m[1]}, "confirm": {"acme-srv01"}}, nil)
	if o := overview(); strings.Contains(o, "aucun certificat de PRA") || strings.Contains(o, "trop ancien") {
		t.Fatal("alerte avec un certificat de 80 jours, seuil 90")
	}
	b, _ := hn.st.Bucket(context.Background(), "acme-srv01")
	// Test planifié tous les 7 jours : seuil 14 jours, le certificat est trop ancien.
	if err := hn.st.SavePosteConfig(context.Background(), "acme-srv01", store.PlatformWindows, poste.Template(b)); err != nil {
		t.Fatal(err)
	}
	if o := overview(); !strings.Contains(o, "certificat de PRA trop ancien") || !strings.Contains(o, "seuil 14 jours") {
		t.Fatalf("alerte « trop ancien » absente :\n%s", o)
	}
	if page := html.UnescapeString(hn.do("GET", "/buckets/acme-srv01", nil, nil).Body.String()); !strings.Contains(page, "certificat trop ancien") {
		t.Fatal("en-tête du bucket sans l'alerte")
	}
}

func TestCertificatePDF(t *testing.T) {
	hn, tok := adminHarness(t, nil)
	ctx := context.Background()
	key := posteSigningKey(t, hn, hn.now().Add(-30*24*time.Hour))
	cert := certFor(t, key, hn.now().Add(-24*time.Hour), nil)
	body := html.UnescapeString(hn.do("POST", "/buckets/acme-srv01/certificats/importer", url.Values{"csrf": {tok}, "certificat": {string(cert)}}, nil).Body.String())
	m := seenDigestRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("aperçu :\n%s", body)
	}
	hn.do("POST", "/buckets/acme-srv01/certificats/importer", url.Values{"csrf": {tok}, "certificat": {string(cert)}, "etape": {"confirmer"}, "seen": {m[1]}, "confirm": {"acme-srv01"}}, nil)
	if !strings.Contains(hn.do("GET", "/buckets/acme-srv01", nil, nil).Body.String(), "/certificats/"+m[1]+"/pdf") {
		t.Fatal("lien du PDF absent de l'historique")
	}
	rec := hn.do("GET", "/buckets/acme-srv01/certificats/"+m[1]+"/pdf", nil, nil)
	pdf := rec.Body.Bytes()
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/pdf" || !strings.Contains(rec.Header().Get("Content-Disposition"), "certificat-pra-srv01-") ||
		!bytes.Contains(pdf, bytes.TrimSpace(cert)) || !bytes.Contains(pdf, []byte("signature valide")) || !bytes.Contains(pdf, []byte("/EmbeddedFiles")) {
		t.Fatalf("PDF : %d %v", rec.Code, rec.Header())
	}
	if rec := hn.do("GET", "/buckets/acme-srv01/certificats/"+strings.Repeat("0", 64)+"/pdf", nil, nil); rec.Code != 404 {
		t.Fatalf("certificat inconnu : %d", rec.Code)
	}
	// Clé révoquée depuis : le PDF le dit.
	ks, _ := hn.st.SigningKeys(ctx, "acme-srv01")
	_ = hn.st.RevokeSigningKey(ctx, "acme-srv01", ks[0].Fingerprint)
	if pdf := hn.do("GET", "/buckets/acme-srv01/certificats/"+m[1]+"/pdf", nil, nil).Body.Bytes(); !bytes.Contains(pdf, []byte("a \xe9t\xe9 r\xe9voqu\xe9e")) {
		t.Fatal("révocation absente du PDF")
	}
	if audit := html.UnescapeString(hn.do("GET", "/audit", nil, nil).Body.String()); !strings.Contains(audit, "PDF du certificat de PRA") {
		t.Fatal("PDF non journalisé")
	}
}

// importCert importe un certificat par l'aperçu puis la confirmation.
func importCert(t *testing.T, hn *harness, tok string, cert []byte) {
	t.Helper()
	body := html.UnescapeString(hn.do("POST", "/buckets/acme-srv01/certificats/importer", url.Values{"csrf": {tok}, "certificat": {string(cert)}}, nil).Body.String())
	m := seenDigestRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("aperçu :\n%s", body)
	}
	hn.do("POST", "/buckets/acme-srv01/certificats/importer", url.Values{"csrf": {tok}, "certificat": {string(cert)}, "etape": {"confirmer"}, "seen": {m[1]}, "confirm": {"acme-srv01"}}, nil)
}

// Un certificat signé par une clé révoquée ne compte plus, sur la page du bucket comme
// dans la vue d'ensemble : le précédent d'une clé valable est retenu, sinon alerte.
func TestCertificateOfRevokedKeyIsSetAside(t *testing.T) {
	hn, tok := adminHarness(t, nil)
	ctx := context.Background()
	now := hn.now()
	overview := func() string { return html.UnescapeString(hn.do("GET", "/", nil, nil).Body.String()) }
	page := func() string { return html.UnescapeString(hn.do("GET", "/buckets/acme-srv01", nil, nil).Body.String()) }

	key1 := posteSigningKey(t, hn, now.Add(-60*24*time.Hour))
	importCert(t, hn, tok, certFor(t, key1, now.Add(-20*24*time.Hour), nil))
	key2 := posteSigningKey(t, hn, now.Add(-10*24*time.Hour))
	importCert(t, hn, tok, certFor(t, key2, now.Add(-2*24*time.Hour), nil))
	if certs, _ := hn.st.Certificates(ctx, "acme-srv01"); len(certs) != 2 {
		t.Fatalf("certificats importés : %d", len(certs))
	}
	fp2 := pra.Fingerprint(key2.Public().(ed25519.PublicKey))
	if err := hn.st.RevokeSigningKey(ctx, "acme-srv01", fp2); err != nil {
		t.Fatal(err)
	}
	b, _ := hn.st.Bucket(ctx, "acme-srv01")
	certs, _ := hn.st.Certificates(ctx, "acme-srv01")
	keys, _ := hn.st.SigningKeys(ctx, "acme-srv01")
	st := hn.srv.certStatusOf(ctx, b, certs, keys)
	if !st.Has || !st.Last.TestedAt.Equal(now.Add(-20*24*time.Hour)) || st.Message != "" || !strings.Contains(st.Note, "1 certificat(s) plus récent(s) écarté(s)") {
		t.Fatalf("dernier test retenu : %+v", st)
	}
	if p := page(); !strings.Contains(p, "clé révoquée") || !strings.Contains(p, "ne compte plus") {
		t.Fatal("ligne du certificat écarté sans mention")
	}
	if o := overview(); strings.Contains(o, "certificats de PRA écartés") {
		t.Fatal("alerte alors qu'un test valable reste")
	}
	// Plus aucun certificat valable : alerte, sur la page et dans la vue d'ensemble.
	fp1 := pra.Fingerprint(key1.Public().(ed25519.PublicKey))
	if err := hn.st.RevokeSigningKey(ctx, "acme-srv01", fp1); err != nil {
		t.Fatal(err)
	}
	if o := overview(); !strings.Contains(o, "certificats de PRA écartés : clé de signature révoquée le") {
		t.Fatalf("alerte absente :\n%s", o)
	}
	if !strings.Contains(page(), "aucun test valable depuis") {
		t.Fatal("page du bucket sans l'alerte")
	}
}

// Un poste dont la seule clé est révoquée, sans certificat, est signalé.
func TestOnlyRevokedKeyIsAlerted(t *testing.T) {
	hn, _ := adminHarness(t, nil)
	ctx := context.Background()
	key := posteSigningKey(t, hn, hn.now().Add(-5*24*time.Hour))
	if err := hn.st.RevokeSigningKey(ctx, "acme-srv01", pra.Fingerprint(key.Public().(ed25519.PublicKey))); err != nil {
		t.Fatal(err)
	}
	if o := html.UnescapeString(hn.do("GET", "/", nil, nil).Body.String()); !strings.Contains(o, "aucune clé de signature en service") {
		t.Fatalf("alerte absente :\n%s", o)
	}
}

// Un certificat refusé pour le nom du poste s'importe une fois ce nom corrigé dans la
// console : validation, confirmation par le nom du bucket, ligne d'audit.
func TestPosteNameFixUnblocksCertificate(t *testing.T) {
	hn, tok := adminHarness(t, nil)
	ctx := context.Background()
	key := posteSigningKey(t, hn, hn.now().Add(-30*24*time.Hour))
	cert := certFor(t, key, hn.now().Add(-time.Hour), func(p *pra.Payload) { p.Host = "Dell-Eric-2" })
	importBody := func() string {
		return html.UnescapeString(hn.do("POST", "/buckets/acme-srv01/certificats/importer", url.Values{"csrf": {tok}, "certificat": {string(cert)}}, nil).Body.String())
	}
	if body := importBody(); !strings.Contains(body, "certificat du poste Dell-Eric-2, pas de SRV01 : si c'est bien le poste de ce bucket, corriger son nom") {
		t.Fatalf("refus attendu :\n%s", body)
	}
	page := html.UnescapeString(hn.do("GET", "/buckets/acme-srv01", nil, nil).Body.String())
	if !strings.Contains(page, `action="/buckets/acme-srv01/poste/nom"`) {
		t.Fatal("page du bucket sans formulaire du nom du poste")
	}
	nameForm := func(poste, confirm string) url.Values {
		return url.Values{"csrf": {tok}, "poste": {poste}, "confirm": {confirm}}
	}
	for _, f := range []url.Values{nameForm("Dell Eric 2", "acme-srv01"), nameForm("", "acme-srv01"), nameForm("Dell-Eric-2", "acme")} {
		expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/poste/nom", f, nil), "/buckets/acme-srv01")
		if b, _ := hn.st.Bucket(ctx, "acme-srv01"); b.Poste != "SRV01" {
			t.Fatalf("nom changé malgré le refus : %q", b.Poste)
		}
	}
	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/poste/nom", nameForm("Dell-Eric-2", "acme-srv01"), nil), "/buckets/acme-srv01")
	if b, _ := hn.st.Bucket(ctx, "acme-srv01"); b.Poste != "Dell-Eric-2" {
		t.Fatalf("nom du poste : %q", b.Poste)
	}
	if audit := html.UnescapeString(hn.do("GET", "/audit", nil, nil).Body.String()); !strings.Contains(audit, "nom du poste modifié") || !strings.Contains(audit, "SRV01 → Dell-Eric-2") {
		t.Fatalf("journal :\n%s", audit)
	}
	if body := importBody(); !seenDigestRe.MatchString(body) {
		t.Fatalf("aperçu attendu après correction du nom :\n%s", body)
	}
}

// Certificat d'un kura-agent d'une série plus récente que la console (poste passé par
// self-update) : signalé à l'aperçu, sur la page du bucket et dans « à traiter », sans
// bloquer l'import. La réserve « contenu non contrôlé » (kura-agent 0.28) est montrée.
func TestCertificateFromNewerAgent(t *testing.T) {
	hn, tok := adminHarness(t, nil)
	now := hn.now()
	key := posteSigningKey(t, hn, now.Add(-30*24*time.Hour))
	cert := certFor(t, key, now.Add(-24*time.Hour), func(p *pra.Payload) {
		p.Versions.Agent = "99.1.0"
		p.Jobs = []pra.JobCheck{{ID: "data", Result: pra.ResultOK}, {ID: "chiffre", Result: pra.ResultOK, ContentUnchecked: true}}
	})
	body := html.UnescapeString(hn.do("POST", "/buckets/acme-srv01/certificats/importer", url.Values{"csrf": {tok}, "certificat": {string(cert)}}, nil).Body.String())
	m := seenDigestRe.FindStringSubmatch(body)
	ahead := "certificat produit par kura-agent 99.1.0, console en série " + kit.AgentSeries
	if m == nil || !strings.Contains(body, ahead) || !strings.Contains(body, "contenu d'aucun fichier contrôlé (structure ou taille seule) : chiffre") {
		t.Fatalf("aperçu :\n%s", body)
	}
	hn.do("POST", "/buckets/acme-srv01/certificats/importer", url.Values{"csrf": {tok}, "certificat": {string(cert)}, "etape": {"confirmer"}, "seen": {m[1]}, "confirm": {"acme-srv01"}}, nil)
	if cs, _ := hn.st.Certificates(context.Background(), "acme-srv01"); len(cs) != 1 {
		t.Fatal("import bloqué par l'avertissement")
	}
	if page := html.UnescapeString(hn.do("GET", "/buckets/acme-srv01", nil, nil).Body.String()); !strings.Contains(page, ahead) {
		t.Fatalf("page du bucket sans l'avertissement :\n%s", page)
	}
	o := html.UnescapeString(hn.do("GET", "/", nil, nil).Body.String())
	if !strings.Contains(o, ahead) || !strings.Contains(o, `href="`+KuraCtlReleases+`"`) {
		t.Fatalf("« à traiter » sans l'avertissement :\n%s", o)
	}
	// Certificat de la série de la console : rien à signaler.
	same := certFor(t, key, now.Add(-2*time.Hour), func(p *pra.Payload) { p.Versions.Agent = kit.AgentSeries + ".0" })
	if body := html.UnescapeString(hn.do("POST", "/buckets/acme-srv01/certificats/importer", url.Values{"csrf": {tok}, "certificat": {string(same)}}, nil).Body.String()); strings.Contains(body, "console en série") {
		t.Fatalf("avertissement pour la série de la console :\n%s", body)
	}
}
