package web

import (
	"context"
	"crypto/ed25519"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/E-C-G/kura-agent/pkg/pack"
	"github.com/E-C-G/kura-agent/pkg/pra"
	"github.com/E-C-G/kura-ctl/internal/store"
)

// signingFingerprint : empreinte de la clé de signature d'un paquet.
func signingFingerprint(t *testing.T, value string) string {
	t.Helper()
	k, err := pack.SigningKey(value)
	if err != nil {
		t.Fatal(err)
	}
	return pra.Fingerprint(k.Public().(ed25519.PublicKey))
}

func TestSigningKeyPacks(t *testing.T) {
	hn, tok := adminHarness(t, nil)
	ctx := context.Background()
	signing := func() []store.SigningKey {
		t.Helper()
		ks, err := hn.st.SigningKeys(ctx, "acme-srv01")
		if err != nil {
			t.Fatal(err)
		}
		return ks
	}

	// Paquet « clé seule » avec une clé de signature (case cochée).
	rec := hn.do("POST", "/buckets/acme-srv01/cles", url.Values{"csrf": {tok}, "confirm": {"acme-srv01"}, "paquet": {"cle"},
		"credential": {"wasabi"}, "signature": {"1"}, "once": {hn.once()}}, nil)
	pm, um := passwordRe.FindStringSubmatch(rec.Body.String()), packURLRe.FindStringSubmatch(rec.Body.String())
	if pm == nil || um == nil || !strings.Contains(rec.Body.String(), "kura-agent 0.27") {
		t.Fatalf("page du paquet :\n%s", rec.Body.String())
	}
	if ks := signing(); len(ks) != 1 || ks[0].Status != store.SigningPending || ks[0].Origin != store.SigningFromKey || ks[0].AccessKeyID != "AKIDPOSTE0001" {
		t.Fatalf("avant téléchargement : %+v", ks)
	}
	dl := hn.do("GET", um[1], nil, nil)
	c, err := pack.Open(dl.Body.Bytes(), pm[1])
	if err != nil || c.Kind != pack.KindCredentials || len(c.Credentials) != 2 || c.Credentials[1].Kind != pack.CredentialEd25519 {
		t.Fatalf("paquet : %+v %v", c, err)
	}
	fp1 := signingFingerprint(t, c.Credentials[1].Value)
	if ks := signing(); ks[0].Fingerprint != fp1 || ks[0].Status != store.SigningActive || !strings.Contains(html.UnescapeString(rec.Body.String()), fp1) {
		t.Fatalf("après téléchargement : %+v", ks)
	}
	// Le nom réservé à la clé de signature est refusé pour la clé Wasabi.
	n := hn.keyCount()
	hn.do("POST", "/buckets/acme-srv01/cles", url.Values{"csrf": {tok}, "confirm": {"acme-srv01"}, "paquet": {"cle"},
		"credential": {pack.SigningCredential}, "signature": {"1"}, "once": {hn.once()}}, nil)
	if hn.keyCount() != n || len(signing()) != 1 {
		t.Fatal("clé créée sous le nom pra-signing")
	}

	// Paquet « clé de signature seule » : sans confirmation, rien.
	hn.do("POST", "/buckets/acme-srv01/signature", url.Values{"csrf": {tok}, "once": {hn.once()}}, nil)
	if len(signing()) != 1 {
		t.Fatal("paquet créé sans confirmation")
	}
	once := hn.once()
	writes := len(hn.last().writes)
	rec = hn.do("POST", "/buckets/acme-srv01/signature", url.Values{"csrf": {tok}, "confirm": {"acme-srv01"}, "once": {once}}, nil)
	pm, um = passwordRe.FindStringSubmatch(rec.Body.String()), packURLRe.FindStringSubmatch(rec.Body.String())
	if pm == nil || um == nil || !strings.Contains(rec.Body.String(), "clé de signature seule") || !strings.Contains(rec.Body.String(), "kura-agent import") {
		t.Fatalf("page du paquet de signature :\n%s", rec.Body.String())
	}
	if hn.keyCount() != n || len(hn.last().writes) != writes {
		t.Fatal("écriture chez Wasabi pour un paquet de signature seule")
	}
	// Formulaire à usage unique.
	hn.do("POST", "/buckets/acme-srv01/signature", url.Values{"csrf": {tok}, "confirm": {"acme-srv01"}, "once": {once}}, nil)
	if ks := signing(); len(ks) != 2 || ks[0].Status != store.SigningPending || ks[1].Status != store.SigningActive {
		t.Fatalf("double envoi ou clé active remplacée avant le téléchargement : %+v", ks)
	}
	dl = hn.do("GET", um[1], nil, nil)
	if dl.Code != 200 || !strings.Contains(dl.Header().Get("Content-Disposition"), "acme-srv01-signature-") {
		t.Fatalf("téléchargement : %d %v", dl.Code, dl.Header())
	}
	c, err = pack.Open(dl.Body.Bytes(), pm[1])
	if err != nil || c.Kind != pack.KindSigningKey || len(c.Credentials) != 1 || c.Bucket != "acme-srv01" {
		t.Fatalf("paquet de signature : %+v %v", c, err)
	}
	fp2 := signingFingerprint(t, c.Credentials[0].Value)
	ks := signing()
	if ks[0].Fingerprint != fp2 || ks[0].Status != store.SigningActive || ks[0].Origin != store.SigningFromSigning || ks[0].AccessKeyID != "" ||
		ks[1].Fingerprint != fp1 || ks[1].Status != store.SigningReplaced {
		t.Fatalf("remplacement : %+v", ks)
	}
	if rec := hn.do("GET", um[1], nil, nil); rec.Code != http.StatusGone {
		t.Fatalf("second téléchargement : %d", rec.Code)
	}
	audit := html.UnescapeString(hn.do("GET", "/audit", nil, nil).Body.String())
	if !strings.Contains(audit, fp2) || !strings.Contains(audit, "remplace "+fp1) || strings.Contains(audit, c.Credentials[0].Value) {
		t.Fatalf("journal :\n%s", audit)
	}

	// Révocation : confirmation exigée, puis plus de retour.
	hn.do("POST", "/buckets/acme-srv01/signature/revoquer", url.Values{"csrf": {tok}, "fp": {fp1}}, nil)
	if signing()[1].Status != store.SigningReplaced {
		t.Fatal("révoquée sans confirmation")
	}
	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/signature/revoquer", url.Values{"csrf": {tok}, "fp": {fp1}, "confirm": {"acme-srv01"}}, nil), "/buckets/acme-srv01#signature")
	if ks := signing(); ks[1].Status != store.SigningRevoked || ks[0].Status != store.SigningActive {
		t.Fatalf("révocation : %+v", ks)
	}
	hn.do("POST", "/buckets/acme-srv01/signature/revoquer", url.Values{"csrf": {tok}, "fp": {fp1}, "confirm": {"acme-srv01"}}, nil)
	page := html.UnescapeString(hn.do("GET", "/buckets/acme-srv01", nil, nil).Body.String())
	if !strings.Contains(page, "déjà révoquée") || !strings.Contains(page, fp2) || !strings.Contains(page, "en service") || !strings.Contains(page, "révoquée</span>") {
		t.Fatalf("page du bucket :\n%s", page)
	}
	if rec := hn.do("POST", "/buckets/acme-srv01/signature/revoquer", url.Values{"csrf": {tok}, "fp": {"SHA256:inconnue"}, "confirm": {"acme-srv01"}}, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("empreinte inconnue : %d", rec.Code)
	}

	// Clé révoquée avant le téléchargement de son paquet : elle le reste, la clé en
	// service ne change pas.
	rec = hn.do("POST", "/buckets/acme-srv01/signature", url.Values{"csrf": {tok}, "confirm": {"acme-srv01"}, "once": {hn.once()}}, nil)
	um = packURLRe.FindStringSubmatch(rec.Body.String())
	fp3 := signing()[0].Fingerprint
	hn.do("POST", "/buckets/acme-srv01/signature/revoquer", url.Values{"csrf": {tok}, "fp": {fp3}, "confirm": {"acme-srv01"}}, nil)
	hn.do("GET", um[1], nil, nil)
	if ks := signing(); ks[0].Status != store.SigningRevoked || ks[1].Fingerprint != fp2 || ks[1].Status != store.SigningActive {
		t.Fatalf("révoquée avant téléchargement : %+v", ks)
	}
}

// Sans la case, un paquet « clé seule » reste lisible par un kura-agent antérieur à
// 0.27 : aucune clé de signature.
func TestKeyPackWithoutSigning(t *testing.T) {
	hn, tok := adminHarness(t, nil)
	pw, link := hn.createKey(tok)
	c, err := pack.Open(hn.do("GET", link, nil, nil).Body.Bytes(), pw)
	if err != nil || len(c.Credentials) != 1 || c.Credentials[0].Kind != "aws" {
		t.Fatalf("paquet : %+v %v", c, err)
	}
	if ks, _ := hn.st.SigningKeys(context.Background(), "acme-srv01"); len(ks) != 0 {
		t.Fatalf("%+v", ks)
	}
}
