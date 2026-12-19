package web

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/E-C-G/kura-ctl/internal/store"
)

// reportHarness : console déverrouillée, bucket acme-srv01 avec l'usage de septembre
// 2026 (le mois précédant l'horloge du harnais, le 26 octobre).
func reportHarness(t *testing.T) (*harness, string) {
	t.Helper()
	hn, tok := adminHarness(t, nil)
	var rows []store.Usage
	for d := 1; d <= 30; d++ {
		rows = append(rows, store.Usage{Bucket: "acme-srv01", Day: time.Date(2026, 9, d, 0, 0, 0, 0, time.UTC).Format("2006-01-02"),
			PaddedBytes: int64(100+d) << 30, Objects: 10, UploadBytes: 1 << 30})
	}
	if err := hn.st.UpsertUsage(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
	return hn, tok
}

func TestReportsPageAndPDF(t *testing.T) {
	hn, tok := reportHarness(t)
	body := hn.do("GET", "/rapports?client=acme", nil, nil).Body.String()
	for _, want := range []string{"Rapport mensuel des sauvegardes", `value="2026-09"`, "Produire le PDF (version client)", "Non suivi par la console", "acme-srv01 : volume jour par jour", "<polyline points="} {
		if !strings.Contains(body, want) {
			t.Errorf("aperçu sans %q", want)
		}
	}
	for _, bad := range []string{"style=", "<style", "<script>", " onclick="} {
		if strings.Contains(body, bad) {
			t.Errorf("aperçu contient %q (politique de sécurité du contenu)", bad)
		}
	}
	if !strings.Contains(hn.do("GET", "/rapports?client=acme&version=interne", nil, nil).Body.String(), "Document interne, ne pas transmettre au client") {
		t.Fatal("aperçu interne sans la mention")
	}
	if !strings.Contains(hn.do("GET", "/rapports?client=acme&mois=2026-10", nil, nil).Body.String(), "Mois non terminé") {
		t.Fatal("aperçu du mois en cours sans « mois non terminé »")
	}
	rec := hn.do("POST", "/rapports/pdf", url.Values{"csrf": {tok}, "client": {"acme"}, "mois": {"2026-09"}, "version": {"interne"}, "langue": {"en"}}, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/pdf" ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), "acme-2026-09-interne.pdf") || !bytes.HasPrefix(rec.Body.Bytes(), []byte("%PDF-")) {
		t.Fatalf("PDF : %d %v", rec.Code, rec.Header())
	}
	// Mois en cours : refusé, rien de noté.
	rec = hn.do("POST", "/rapports/pdf", url.Values{"csrf": {tok}, "client": {"acme"}, "mois": {"2026-10"}}, nil)
	expectRedirect(t, rec, "/rapports?client=acme&mois=2026-10&langue=fr&version=client")
	if !strings.Contains(hn.do("GET", "/rapports", nil, nil).Body.String(), "mois non terminé") {
		t.Fatal("refus du mois en cours non expliqué")
	}
	issued, _ := hn.st.ReportsIssued(context.Background(), "acme")
	if len(issued) != 1 || issued[0].Variant != "interne" || issued[0].Lang != "en" || issued[0].How != "console" {
		t.Fatalf("report_issued : %+v", issued)
	}
	// La page du client liste le rapport produit.
	if !strings.Contains(hn.do("GET", "/clients/acme", nil, nil).Body.String(), issued[0].SHA256) {
		t.Fatal("page du client sans le rapport produit")
	}
	// Sans jeton : refusé.
	if rec := hn.do("POST", "/rapports/pdf", url.Values{"client": {"acme"}, "mois": {"2026-09"}}, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("sans jeton : %d", rec.Code)
	}
	// Zip du mois : version client seulement.
	rec = hn.do("POST", "/rapports/mois", url.Values{"csrf": {tok}, "mois": {"2026-09"}}, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("zip : %d", rec.Code)
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil || len(zr.File) != 1 || zr.File[0].Name != "acme-2026-09.pdf" {
		t.Fatalf("contenu du zip : %v", err)
	}
}

func TestClientPrice(t *testing.T) {
	hn, tok := reportHarness(t)
	ctx := context.Background()
	if rec := hn.do("GET", "/clients/inconnu", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("client inconnu : %d", rec.Code)
	}
	if body := hn.do("POST", "/clients/acme/prix", url.Values{"csrf": {tok}, "per_poste": {"abc"}}, nil).Body.String(); !strings.Contains(body, "forfait par poste invalide") {
		t.Fatal("prix invalide accepté")
	}
	if body := hn.do("POST", "/clients/acme/prix", url.Values{"csrf": {tok}, "minimum": {"50"}}, nil).Body.String(); !strings.Contains(body, "un minimum sans forfait") {
		t.Fatal("minimum seul accepté")
	}
	body := hn.do("POST", "/clients/acme/prix", url.Values{"csrf": {tok}, "per_poste": {"12,5"}, "per_tb": {""}}, nil).Body.String()
	if !strings.Contains(body, "forfait par poste non réglé, prix par To non réglé") || !strings.Contains(body, "forfait par poste 12,50 €") {
		t.Fatal("aperçu du prix incomplet")
	}
	if p, _ := hn.st.SalePrice(ctx, "acme"); p.Set() {
		t.Fatal("prix écrit dès l'aperçu")
	}
	confirm := url.Values{"csrf": {tok}, "per_poste": {"12,50"}, "per_tb": {""}, "minimum": {""}, "old_per_poste": {""}, "old_per_tb": {""}, "old_minimum": {""}, "confirm": {"acm"}}
	if body := hn.do("POST", "/clients/acme/prix/confirmer", confirm, nil).Body.String(); !strings.Contains(body, "confirmation incorrecte") {
		t.Fatal("confirmation incorrecte acceptée")
	}
	confirm.Set("confirm", "acme")
	expectRedirect(t, hn.do("POST", "/clients/acme/prix/confirmer", confirm, nil), "/clients/acme")
	p, _ := hn.st.SalePrice(ctx, "acme")
	if p.PerPoste == nil || *p.PerPoste != 12.5 || p.PerTB != nil {
		t.Fatalf("prix enregistré : %+v", p)
	}
	// Le prix a changé depuis l'aperçu (l'ancien n'est plus « non réglé ») : refus.
	confirm.Set("per_poste", "20")
	if rec := hn.do("POST", "/clients/acme/prix/confirmer", confirm, nil); !strings.Contains(rec.Body.String(), "le prix a changé depuis l&#39;aperçu") {
		t.Fatalf("prix changé entre aperçu et confirmation accepté : %d %s", rec.Code, rec.Body.String()[:200])
	}
	if p, _ := hn.st.SalePrice(ctx, "acme"); *p.PerPoste != 12.5 {
		t.Fatal("prix écrasé")
	}
	log, _ := hn.st.AuditLog(ctx, 20)
	var ok, refused bool
	for _, e := range log {
		if e.Action == "prix de vente" && e.Result == store.ResultOK && strings.Contains(e.Detail, "avant : forfait par poste non réglé") && strings.Contains(e.Detail, "après : forfait par poste 12,50 €") {
			ok = true
		}
		if e.Action == "prix de vente" && e.Result == store.ResultError {
			refused = true
		}
	}
	if !ok || !refused {
		t.Fatal("journal d'audit du prix incomplet")
	}
	// Le rapport porte maintenant le montant.
	if !strings.Contains(hn.do("GET", "/rapports?client=acme&mois=2026-09", nil, nil).Body.String(), "Montant du mois") {
		t.Fatal("montant absent avec un prix réglé")
	}
}

func TestCompanyHeader(t *testing.T) {
	hn, tok := reportHarness(t)
	img := image.NewGray(image.Rect(0, 0, 8, 8))
	img.Set(1, 1, color.White)
	var logo bytes.Buffer
	_ = png.Encode(&logo, img)
	send := func(fields map[string]string, file []byte) *httptest.ResponseRecorder {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		for k, v := range fields {
			_ = mw.WriteField(k, v)
		}
		if file != nil {
			fw, _ := mw.CreateFormFile("logo", "logo.png")
			_, _ = fw.Write(file)
		}
		mw.Close()
		req := httptest.NewRequest("POST", "/settings/entete", &b)
		req.Host = hn.host
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.AddCookie(hn.cookie)
		rec := httptest.NewRecorder()
		hn.h.ServeHTTP(rec, req)
		return rec
	}
	if body := send(map[string]string{"csrf": tok, "name": "Éditeur"}, []byte("GIF89a pas un logo")).Body.String(); !strings.Contains(body, "Rien n&#39;a été enregistré") {
		t.Fatal("logo illisible accepté", body)
	}
	expectRedirect(t, send(map[string]string{"csrf": tok, "name": "Éditeur SAS", "siret": "123", "address": "1 rue X\r\n75000 Paris"}, logo.Bytes()), "/settings")
	if !strings.Contains(hn.do("GET", "/settings", nil, nil).Body.String(), `src="data:image/png;base64,`) {
		t.Fatal("logo non affiché dans les réglages")
	}
	body := hn.do("GET", "/rapports?client=acme", nil, nil).Body.String()
	if !strings.Contains(body, "<strong>Éditeur SAS</strong><br>1 rue X<br>75000 Paris<br>SIRET 123") || !strings.Contains(body, `class="sheet-logo"`) {
		t.Fatal("en-tête absent de l'aperçu")
	}
	expectRedirect(t, send(map[string]string{"csrf": tok, "name": "Éditeur SAS", "remove_logo": "1"}, nil), "/settings")
	if strings.Contains(hn.do("GET", "/rapports?client=acme", nil, nil).Body.String(), `class="sheet-logo"`) {
		t.Fatal("logo non retiré")
	}
}
