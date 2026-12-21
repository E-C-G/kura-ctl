package rapport

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/E-C-G/kura-agent/pkg/pra"
	"github.com/E-C-G/kura-ctl/internal/fiche"
	"github.com/E-C-G/kura-ctl/internal/jobs"
	"github.com/E-C-G/kura-ctl/internal/kit"
	"github.com/E-C-G/kura-ctl/internal/poste"
	"github.com/E-C-G/kura-ctl/internal/store"
	"github.com/E-C-G/kura-ctl/internal/wasabi"
)

const gb = 1 << 30

// Après la fin de novembre 2026 à Paris.
var december = time.Date(2026, 12, 2, 9, 0, 0, 0, Paris)

var november = Month{2026, time.November}

func f(v float64) *float64 { return &v }

// fixture : deux clients. acme a deux buckets sur deux postes (srv01 tout le mois,
// nas01 importé le 16 novembre, sans relevé le 20 et le 21) ; globex, un bucket qui
// partage le nom de poste srv01 (autre client).
func fixture(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	clock := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	st.SetClock(func() time.Time { return clock })
	for _, c := range []store.Client{{Code: "acme", Name: "Acme SARL"}, {Code: "globex", Name: "Globex"}} {
		if err := st.EnsureClient(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	imp := func(name, client, poste string, at time.Time) {
		clock = at
		if err := st.ImportBucket(ctx, store.Bucket{Name: name, Region: "eu-central-2", ClientCode: client, Poste: poste}); err != nil {
			t.Fatal(err)
		}
	}
	imp("acme-srv01", "acme", "srv01", time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC))
	imp("globex-srv01", "globex", "srv01", time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC))
	imp("acme-nas01", "acme", "nas01", time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC))
	var rows []store.Usage
	for _, d := range november.Days() {
		day, _ := time.Parse("2006-01-02", d)
		n := int64(day.Day())
		rows = append(rows, store.Usage{Bucket: "acme-srv01", Day: d, PaddedBytes: (100 + n) * gb, MetadataBytes: gb, DeletedBytes: 2 * gb,
			Objects: 1000 + n, UploadBytes: gb, DownloadBytes: 0})
		rows = append(rows, store.Usage{Bucket: "globex-srv01", Day: d, PaddedBytes: 50 * gb, Objects: 10})
		if day.Day() >= 16 && day.Day() != 20 && day.Day() != 21 {
			rows = append(rows, store.Usage{Bucket: "acme-nas01", Day: d, PaddedBytes: 10 * gb, Objects: 5, DownloadBytes: 3 * gb})
		}
	}
	// Hors du mois : ne compte pas.
	rows = append(rows, store.Usage{Bucket: "acme-srv01", Day: "2026-12-01", PaddedBytes: 900 * gb, UploadBytes: 500 * gb})
	if err := st.UpsertUsage(ctx, rows); err != nil {
		t.Fatal(err)
	}
	s, _ := json.Marshal(wasabi.Settings{Versioning: "Enabled", ObjectLock: wasabi.ObjectLock{Enabled: true, Mode: "GOVERNANCE", Days: 30}})
	dev, _ := json.Marshal([]wasabi.Deviation{{Code: "cycle-de-vie", Severity: wasabi.High, Message: "règle de cycle de vie absente"}})
	clock = time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	if err := st.SaveBucketAudit(ctx, "acme-srv01", string(s), "[]", ""); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveBucketAudit(ctx, "acme-nas01", string(s), string(dev), ""); err != nil {
		t.Fatal(err)
	}
	clock = time.Date(2026, 10, 2, 8, 0, 0, 0, time.UTC)
	for _, k := range []store.AccessKey{{ID: "AKOLDKEY00000001", UserName: "kura-acme-srv01", Bucket: "acme-srv01", CredentialName: "w1"}} {
		if err := st.AddKey(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	clock = time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	if err := st.AddKey(ctx, store.AccessKey{ID: "AKNEWKEY00000002", UserName: "kura-acme-srv01", Bucket: "acme-srv01", CredentialName: "w2"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetKeyStatus(ctx, "AKNEWKEY00000002", store.KeyInstalled); err != nil {
		t.Fatal(err)
	}
	if err := st.NoteKeyLastUsed(ctx, "AKNEWKEY00000002", time.Date(2026, 11, 29, 3, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if err := st.SavePosteNotes(ctx, "acme-srv01", store.PosteNotes{ContactName: "Jeanne NOTEPOSTE", KeyHolders: "Paul"}); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkFicheIssued(ctx, "acme-srv01", store.FicheIssued{Kind: "fiche", Fingerprint: "x", Lang: "fr", How: "PDF"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, jobs.SettingPrice, "7"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, jobs.SettingCurrency, "€"); err != nil {
		t.Fatal(err)
	}
	clock = december
	return st
}

// text : le PDF lu en Windows-1252 (les accents de latin-1 tombent juste), pour
// chercher un texte posé par Text.
func text(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestBuildVolumes(t *testing.T) {
	st := fixture(t)
	r, err := Build(context.Background(), st, "acme", november, december)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Finished || len(r.Buckets) != 2 {
		t.Fatalf("rapport : %+v", r)
	}
	nas, srv := r.Buckets[0], r.Buckets[1]
	if srv.Name != "acme-srv01" || nas.Name != "acme-nas01" {
		t.Fatalf("buckets : %s, %s", nas.Name, srv.Name)
	}
	// Début et fin au jour près ; moyenne de 101..130 Go + 1 Go de métadonnées.
	if srv.StartBytes != 102*gb || srv.EndBytes != 131*gb || !near(srv.AvgBytes, 116.5*gb) || srv.Objects != 1030 {
		t.Fatalf("srv01 : %+v", srv)
	}
	if srv.UploadBytes != 30*gb || len(srv.Missing) != 0 || srv.Expected != 30 {
		t.Fatalf("srv01 activité : %+v", srv)
	}
	// nas01 importé le 16 : 15 jours attendus, 2 sans relevé, moyenne sur les 13 relevés.
	if nas.Expected != 15 || len(nas.Missing) != 2 || nas.Missing[0] != "2026-11-20" || !near(nas.AvgBytes, 10*gb) || nas.DownloadBytes != 39*gb {
		t.Fatalf("nas01 : expected %d, missing %v, avg %v", nas.Expected, nas.Missing, nas.AvgBytes)
	}
	if !math.IsNaN(nas.Series[0]) || math.IsNaN(nas.Series[16]) {
		t.Fatal("courbe : jours sans relevé mal marqués")
	}
	// Volume moyen du mois : srv01 entier + nas01 au prorata de ses 15 jours.
	want := (116.5 + 10*15.0/30) * gb / jobs.TB
	if !near(r.BilledTB, want) {
		t.Fatalf("volume facturé %v, attendu %v", r.BilledTB, want)
	}
	if strings.Join(r.Postes, ",") != "nas01,srv01" {
		t.Fatalf("postes facturés : %v", r.Postes)
	}
	if r.Amount != nil {
		t.Fatal("montant sans prix réglé")
	}
	// Le bucket de globex (même nom de poste) n'est pas dans le rapport d'acme.
	for _, b := range r.Buckets {
		if strings.HasPrefix(b.Name, "globex") {
			t.Fatal("bucket d'un autre client dans le rapport")
		}
	}
}

func TestAmount(t *testing.T) {
	st := fixture(t)
	ctx := context.Background()
	if err := st.SetSalePrice(ctx, "acme", store.SalePrice{PerPoste: f(15), PerTB: f(20)}); err != nil {
		t.Fatal(err)
	}
	r, _ := Build(ctx, st, "acme", november, december)
	want := round2(2*15 + round2(r.BilledTB*20))
	if r.Amount == nil || r.Amount.Postes != 2 || !near(r.Amount.Total, want) || r.Amount.MinimumUsed {
		t.Fatalf("montant : %+v, attendu %v", r.Amount, want)
	}
	if err := st.SetSalePrice(ctx, "acme", store.SalePrice{PerTB: f(20), Minimum: f(100)}); err != nil {
		t.Fatal(err)
	}
	r, _ = Build(ctx, st, "acme", november, december)
	if r.Amount == nil || !r.Amount.MinimumUsed || r.Amount.Total != 100 {
		t.Fatalf("minimum : %+v", r.Amount)
	}
	d := r.Doc(ForClient, fiche.FR, Issue{Date: IssueDay(december)})
	if !hasSection(d, "montant") {
		t.Fatal("section montant absente avec un prix")
	}
	r, _ = Build(ctx, st, "globex", november, december)
	if hasSection(r.Doc(ForClient, fiche.FR, Issue{}), "montant") {
		t.Fatal("section montant présente sans prix")
	}
	if !strings.Contains(docText(r.Doc(Internal, fiche.FR, Issue{})), "Prix de vente non réglé") {
		t.Fatal("version interne : prix non réglé non signalé")
	}
}

func hasSection(d fiche.Doc, id string) bool {
	for _, s := range d.Sections {
		if s.ID == id {
			return true
		}
	}
	return false
}

func docText(d fiche.Doc) string {
	b, _ := json.Marshal(struct {
		M []fiche.Meta
		S []fiche.Section
		P string
	}{d.Meta, stripCharts(d.Sections), d.PageNote})
	return string(b)
}

func stripCharts(secs []fiche.Section) []fiche.Section {
	out := make([]fiche.Section, len(secs))
	for i, s := range secs {
		out[i] = fiche.Section{ID: s.ID, Title: s.Title}
		for _, b := range s.Blocks {
			b.Chart = nil
			out[i].Blocks = append(out[i].Blocks, b)
		}
	}
	return out
}

// Le coût Wasabi des clients d'un mois, minimum d'1 To compris, est celui de la vue
// d'ensemble sur les mêmes jours.
func TestCostMatchesOverview(t *testing.T) {
	st := fixture(t)
	ctx := context.Background()
	var total, minShare float64
	for _, c := range []string{"acme", "globex"} {
		r, err := Build(ctx, st, c, november, december)
		if err != nil {
			t.Fatal(err)
		}
		total += r.Cost.Total
		minShare += r.Cost.MinimumShare
		if r.Cost.Days != 30 || r.Cost.Currency != "€" {
			t.Fatalf("%s : %+v", c, r.Cost)
		}
	}
	// Vue d'ensemble arrêtée au 30 novembre : ses 30 jours sont ceux de novembre.
	ov, err := jobs.BuildOverview(ctx, st, jobs.LoadPricing(ctx, st), time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if ov.Days != 30 || !ov.MinimumHits || !near(total, ov.BilledCost) {
		t.Fatalf("coût des clients %v, vue d'ensemble %v (%d jours)", total, ov.BilledCost, ov.Days)
	}
	if minShare <= 0 {
		t.Fatal("part du minimum d'1 To non comptée")
	}
}

func TestClientVersionHidesInternals(t *testing.T) {
	st := fixture(t)
	ctx := context.Background()
	if err := st.SetSalePrice(ctx, "acme", store.SalePrice{PerPoste: f(15), PerTB: f(20)}); err != nil {
		t.Fatal(err)
	}
	for _, l := range []fiche.Lang{fiche.FR, fiche.EN} {
		pc, err := Produce(ctx, st, "acme", november, ForClient, l, december, "test")
		if err != nil {
			t.Fatal(err)
		}
		pi, err := Produce(ctx, st, "acme", november, Internal, l, december, "test")
		if err != nil {
			t.Fatal(err)
		}
		client, internal := text(pc.PDF), text(pi.PDF)
		if !strings.HasPrefix(client, "%PDF-1.4") || !strings.Contains(client, "ACME-2026-11") {
			t.Fatal("PDF client illisible")
		}
		for _, banned := range []string{"Wasabi", "NOTEPOSTE", "AKOL", "AKNE", "WKEY", pick(l, "Marge", "Margin"), pick(l, "marge", "margin"), "Globex", "globex",
			pick(l, "Document interne", "Internal document")} {
			if strings.Contains(client, banned) {
				t.Errorf("%s : PDF client contient %q", l, banned)
			}
		}
		for _, want := range []string{"Wasabi", "NOTEPOSTE", "AKNE…0002", pick(l, "Marge", "Margin"), pick(l, "Document interne, ne pas transmettre au client", "Internal document, do not send to the client")} {
			if !strings.Contains(internal, strings.ReplaceAll(want, "…", "\u0085")) {
				t.Errorf("%s : PDF interne sans %q", l, want)
			}
		}
		if strings.Contains(internal, "AKNEWKEY00000002") {
			t.Error("identifiant de clé complet dans le PDF interne")
		}
		for _, want := range []string{NotTracked(l)} {
			if !strings.Contains(client, want) {
				t.Errorf("%s : %q absent", l, want)
			}
		}
	}
	// L'ancienne clé, plus vieille que la clé installée, est à révoquer.
	r, _ := Build(ctx, st, "acme", november, december)
	if !strings.Contains(docText(r.Doc(Internal, fiche.FR, Issue{Date: december})), "à révoquer : remplacée par AKNE") {
		t.Fatal("clé à révoquer non signalée")
	}
}

func TestNotFinishedAndMissingDays(t *testing.T) {
	st := fixture(t)
	ctx := context.Background()
	mid := time.Date(2026, 11, 25, 12, 0, 0, 0, Paris)
	if _, err := Produce(ctx, st, "acme", november, ForClient, fiche.FR, mid, "test"); !errors.Is(err, ErrNotFinished) {
		t.Fatalf("mois en cours produit : %v", err)
	}
	// Le 30 novembre à 23 h 30 à Paris, c'est encore novembre.
	if (Month{2026, time.November}).Finished(time.Date(2026, 11, 30, 22, 30, 0, 0, time.UTC)) {
		t.Fatal("fin du mois prise en UTC")
	}
	r, _ := Build(ctx, st, "acme", november, mid)
	d := r.Doc(ForClient, fiche.FR, Issue{Date: mid})
	if len(d.Banners) == 0 || !strings.Contains(d.Banners[0], "Mois non terminé") {
		t.Fatal("aperçu sans « mois non terminé »")
	}
	// Au 25, le 20 et le 21 manquent ; aujourd'hui et après ne manquent pas encore.
	if len(r.Buckets[0].Missing) != 2 || len(r.Buckets[1].Missing) != 0 {
		t.Fatalf("mois en cours : %+v", r.Buckets[0].Missing)
	}
	r, _ = Build(ctx, st, "acme", november, december)
	if !strings.Contains(docText(r.Doc(ForClient, fiche.FR, Issue{})), "2 jours sans relevé") {
		t.Fatal("jours sans relevé non signalés")
	}
}

func TestProduceIssuedAndVersions(t *testing.T) {
	st := fixture(t)
	ctx := context.Background()
	p1, err := Produce(ctx, st, "acme", november, ForClient, fiche.FR, december, "console")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := Produce(ctx, st, "acme", november, ForClient, fiche.FR, december, "commande")
	if err != nil {
		t.Fatal(err)
	}
	if p1.Version != 1 || p2.Version != 2 || p1.SHA256 == p2.SHA256 || !strings.Contains(text(p2.PDF), "version 2") {
		t.Fatalf("versions : %d, %d", p1.Version, p2.Version)
	}
	issued, _ := st.ReportsIssued(ctx, "acme")
	if len(issued) != 2 || issued[0].SHA256 != p2.SHA256 || issued[0].How != "commande" || issued[1].Variant != "client" || issued[1].Month != "2026-11" {
		t.Fatalf("report_issued : %+v", issued)
	}
	log, _ := st.AuditLog(ctx, 10)
	n := 0
	for _, e := range log {
		if e.Action == "rapport mensuel" && e.Target == "acme" && strings.Contains(e.Detail, p1.SHA256) {
			n++
		}
	}
	if n != 1 {
		t.Fatal("ligne d'audit du rapport absente")
	}
	// Même données, même jour, même version : même fichier.
	r, _ := Build(ctx, st, "acme", november, december.Add(3*time.Hour))
	co, _ := LoadCompany(ctx, st)
	again := PDF(r.Doc(ForClient, fiche.FR, Issue{Date: IssueDay(december.Add(3 * time.Hour)), Version: 1, Letterhead: co.Letterhead(fiche.FR)}), IssueDay(december))
	if !bytes.Equal(again, p1.PDF) {
		t.Fatal("même rapport, autre PDF")
	}
}

func pngLogo(t *testing.T) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 40, 20))
	for x := 0; x < 40; x++ {
		for y := 0; y < 20; y++ {
			img.Set(x, y, color.NRGBA{R: 200, G: uint8(x * 6), B: 30, A: uint8(y * 12)})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestLetterheadAndZip(t *testing.T) {
	st := fixture(t)
	ctx := context.Background()
	if err := SaveCompany(ctx, st, Company{Name: "Éditeur SAS", Address: "1 rue de la Paix\n75002 Paris", Phone: "01 02 03 04 05", SIRET: "12345678900011"}); err != nil {
		t.Fatal(err)
	}
	if err := SaveLogo(ctx, st, []byte("pas une image")); err == nil {
		t.Fatal("logo illisible accepté")
	}
	if err := SaveLogo(ctx, st, make([]byte, MaxLogo+1)); err == nil || !strings.Contains(err.Error(), "500 Ko") {
		t.Fatalf("logo trop gros : %v", err)
	}
	if err := SaveLogo(ctx, st, pngLogo(t)); err != nil {
		t.Fatal(err)
	}
	zipped, done, err := ProduceMonth(ctx, st, november, fiche.FR, december, "zip du mois")
	if err != nil {
		t.Fatal(err)
	}
	if len(done) != 2 {
		t.Fatalf("%d rapports dans le zip", len(done))
	}
	zr, err := zip.NewReader(bytes.NewReader(zipped), int64(len(zipped)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, zf := range zr.File {
		names = append(names, zf.Name)
		rc, _ := zf.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		s := text(b)
		if strings.Contains(s, "Document interne") || strings.Contains(s, "Wasabi") {
			t.Errorf("%s : version interne dans le zip", zf.Name)
		}
		if !strings.Contains(s, "/Subtype /Image") || !strings.Contains(s, "/Im1 Do") || !strings.Contains(s, "\u00c9diteur SAS") || !strings.Contains(s, "SIRET 12345678900011") {
			t.Errorf("%s : en-tête incomplet", zf.Name)
		}
		if strings.Count(s, "/Subtype /Image") != 1 {
			t.Errorf("%s : logo écrit plusieurs fois", zf.Name)
		}
	}
	if strings.Join(names, ",") != "acme-2026-11.pdf,globex-2026-11.pdf" {
		t.Fatalf("zip : %v", names)
	}
	issued, _ := st.ReportsIssued(ctx, "")
	if len(issued) != 2 || issued[0].How != "zip du mois" {
		t.Fatalf("report_issued après le zip : %+v", issued)
	}
	// Client sans prix (globex) : dans le zip, sans section montant (vérifié par Doc).
	if _, _, err := ProduceMonth(ctx, st, Month{2026, time.December}, fiche.FR, december, "zip"); !errors.Is(err, ErrNotFinished) {
		t.Fatalf("zip d'un mois en cours : %v", err)
	}
}

func TestMonth(t *testing.T) {
	if Previous(time.Date(2026, 1, 1, 0, 30, 0, 0, Paris)).String() != "2025-12" {
		t.Fatal("mois précédent")
	}
	if _, err := ParseMonth("2026-13"); err == nil {
		t.Fatal("mois invalide accepté")
	}
	if len((Month{2028, time.February}).Days()) != 29 {
		t.Fatal("février bissextile")
	}
}

func TestBackups(t *testing.T) {
	st := fixture(t)
	ctx := context.Background()
	r, _ := Build(ctx, st, "acme", november, december)
	if !strings.Contains(docText(r.Doc(ForClient, fiche.FR, Issue{})), "Aucun poste de ce client n'est lié") {
		t.Fatal("sans check : « non suivi par la console » attendu")
	}
	if err := st.LinkHC(ctx, "acme-srv01", "uk-srv01", store.HCLinkManual); err != nil {
		t.Fatal(err)
	}
	// srv01 : réussite chaque jour sauf du 10 au 12 et le 25 ; le 20 et le 26 non relevés.
	for _, d := range november.Days() {
		day, _ := time.Parse("2006-01-02", d)
		n := day.Day()
		if n == 20 || n == 26 {
			continue
		}
		ok := !(n >= 10 && n <= 12) && n != 25 && n != 30
		if err := st.NoteHCDay(ctx, "acme-srv01", d, ok, "up"); err != nil {
			t.Fatal(err)
		}
	}
	// Hors du mois : ne compte pas.
	_ = st.NoteHCDay(ctx, "acme-srv01", "2026-12-01", true, "up")
	r, _ = Build(ctx, st, "acme", november, december)
	nas, srv := r.Buckets[0], r.Buckets[1]
	if nas.Backups != nil {
		t.Fatal("nas01 sans check ni relevé : nil attendu")
	}
	b := srv.Backups
	if b == nil || b.Read != 28 || b.SuccessDays != 23 || b.Last != "2026-11-29" || b.LongestGap != 3 || b.Unread != 2 {
		t.Fatalf("sauvegardes de srv01 : %+v", b)
	}
	for _, l := range []fiche.Lang{fiche.FR, fiche.EN} {
		txt := docText(r.Doc(ForClient, l, Issue{}))
		for _, want := range []string{pick(l, "23 sur 28 jours relevés", "23 of 28 days read"), pick(l, "29 nov. 2026", "29 Nov 2026"), pick(l, "3 jours", "3 days"),
			pick(l, "non suivi par la console", "not tracked by the console"), pick(l, "srv01 : 5 jours sans sauvegarde réussie", "srv01 : 5 days without a successful backup")} {
			if !strings.Contains(txt, want) {
				t.Errorf("%s : %q absent", l, want)
			}
		}
	}
	// Lié mais jamais relevé ce mois-ci.
	if err := st.LinkHC(ctx, "acme-nas01", "uk-nas01", store.HCLinkManual); err != nil {
		t.Fatal(err)
	}
	r, _ = Build(ctx, st, "acme", november, december)
	if b := r.Buckets[0].Backups; b == nil || b.Read != 0 || b.Unread != 15 {
		t.Fatalf("nas01 lié sans relevé : %+v", b)
	}
}

// signingKey : clé de signature du bucket, mise en service à la date at.
func signingKey(t *testing.T, st *store.Store, bucket string, at time.Time) (ed25519.PrivateKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	fp := pra.Fingerprint(pub)
	st.SetClock(func() time.Time { return at })
	defer st.SetClock(func() time.Time { return december })
	if err := st.AddSigningKey(ctx, store.SigningKey{Fingerprint: fp, Bucket: bucket, PublicKey: pra.PublicKeyText(pub), Origin: store.SigningFromSigning}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ActivateSigningKey(ctx, bucket, fp); err != nil {
		t.Fatal(err)
	}
	return priv, fp
}

// certify : certificat signé d'un test du poste à la date at, gardé en base.
func certify(t *testing.T, st *store.Store, bucket, host string, k ed25519.PrivateKey, at time.Time, result string, mods ...func(*pra.Payload)) store.Certificate {
	t.Helper()
	p := pra.Payload{Number: host + "-" + at.Format("20060102-1504"), IssuedAt: at.Add(10 * time.Minute), RunID: "verify-" + at.Format("2006-01-02_1504"),
		Result: result, Host: host, Bucket: bucket, Test: pra.Test{StartedAt: at, EndedAt: at.Add(9 * time.Minute), Scheduled: true},
		RTO: pra.RTO{DurationS: 545, Bytes: 2 * gb, EstimatedFullS: 7500}, Versions: pra.Versions{Agent: "0.28.0"}}
	for _, m := range mods {
		m(&p)
	}
	data, err := pra.Sign(p, k)
	if err != nil {
		t.Fatal(err)
	}
	env, _, err := pra.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	c := store.Certificate{Digest: pra.Digest(env), Bucket: bucket, RunID: p.RunID, Number: p.Number, Fingerprint: env.Key,
		Result: result, TestedAt: at, IssuedAt: p.IssuedAt, Signed: data}
	if err := st.AddCertificate(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRestore(t *testing.T) {
	st := fixture(t)
	ctx := context.Background()
	r, _ := Build(ctx, st, "acme", november, december)
	for _, l := range []fiche.Lang{fiche.FR, fiche.EN} {
		if txt := docText(r.Doc(ForClient, l, Issue{})); !strings.Contains(txt, pick(l, "Aucun poste de ce client n'a de clé de signature", "None of this client's machines has a signing key")) {
			t.Fatalf("%s : sans clé de signature, « non suivi par la console » attendu", l)
		}
	}
	// srv01 : clé en service le 1er octobre ; tests certifiés le 20 octobre, les 5 et
	// 18 novembre (partiel), et le 3 décembre (après le mois : ne compte pas).
	k, _ := signingKey(t, st, "acme-srv01", time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC))
	certify(t, st, "acme-srv01", "SRV01", k, time.Date(2026, 10, 20, 2, 0, 0, 0, time.UTC), pra.ResultOK)
	certify(t, st, "acme-srv01", "SRV01", k, time.Date(2026, 11, 5, 2, 0, 0, 0, time.UTC), pra.ResultOK)
	last := certify(t, st, "acme-srv01", "SRV01", k, time.Date(2026, 11, 18, 2, 0, 0, 0, time.UTC), pra.ResultPartial)
	after := time.Date(2026, 12, 3, 2, 0, 0, 0, time.UTC)
	certify(t, st, "acme-srv01", "SRV01", k, after, pra.ResultOK)
	// nas01 : clé en service le 20 novembre, aucun certificat (seuil de 90 jours pas atteint).
	signingKey(t, st, "acme-nas01", time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC))
	r, _ = Build(ctx, st, "acme", november, after.Add(time.Hour))
	nas, srv := r.Buckets[0].Restore, r.Buckets[1].Restore
	if srv == nil || srv.Last == nil || srv.Last.Digest != last.Digest || srv.InMonth != 2 || srv.Stale || srv.NoCert || srv.RTO == nil || srv.StaleDays != 90 {
		t.Fatalf("srv01 : %+v", srv)
	}
	if nas == nil || nas.Last != nil || nas.NoCert || nas.KeySince.IsZero() {
		t.Fatalf("nas01 : %+v", nas)
	}
	for _, l := range []fiche.Lang{fiche.FR, fiche.EN} {
		client := docText(r.Doc(ForClient, l, Issue{}))
		for _, want := range []string{pick(l, "18 nov. 2026", "18 Nov 2026"), pick(l, "partiel", "partial"), last.Number, "9 min 05 s",
			pick(l, "durée mesurée sur un échantillon de 2,00 Go ; restauration complète estimée à 2 h 05 min au même débit (estimation)",
				"duration measured on a sample of 2.00 GB; full restore estimated at 2 h 05 min at the same rate (estimate)"),
			pick(l, "srv01 : dernier test de restauration partiel", "srv01 : last restore test partial"),
			pick(l, "aucun test certifié (poste équipé depuis le 20 nov. 2026)", "no certified test (machine equipped since 20 Nov 2026)")} {
			if !strings.Contains(client, want) {
				t.Errorf("%s : %q absent de la version client", l, want)
			}
		}
		if strings.Contains(client, last.Digest[:16]) {
			t.Errorf("%s : empreinte du certificat dans la version client", l)
		}
		if internal := docText(r.Doc(Internal, l, Issue{})); !strings.Contains(internal, last.Digest[:16]) {
			t.Errorf("%s : empreinte du certificat absente de la version interne", l)
		}
	}
	// Test planifié tous les 7 jours (modèle de départ) : seuil de 14 jours ; vu fin
	// novembre, le test du 18 n'est pas trop ancien ; fin octobre, celui du 20 non plus.
	b, _ := st.Bucket(ctx, "acme-srv01")
	if err := st.SavePosteConfig(ctx, "acme-srv01", store.PlatformWindows, poste.Template(b)); err != nil {
		t.Fatal(err)
	}
	r, _ = Build(ctx, st, "acme", november, december)
	if srv := r.Buckets[1].Restore; srv.StaleDays != 14 || srv.Stale {
		t.Fatalf("seuil de 14 jours : %+v", srv)
	}
	r, _ = Build(ctx, st, "acme", Month{2026, time.October}, december)
	if srv := r.Buckets[0].Restore; srv == nil || srv.Last == nil || srv.InMonth != 1 || srv.Stale || !srv.Last.TestedAt.Equal(time.Date(2026, 10, 20, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("octobre : %+v", srv)
	}
	r, _ = Build(ctx, st, "acme", Month{2026, time.September}, december)
	for _, br := range r.Buckets {
		if br.Restore != nil {
			t.Fatalf("septembre, avant la clé : %+v", br.Restore)
		}
	}
	// Seuil dépassé : point à voir dans la synthèse.
	st2 := fixture(t)
	k2, _ := signingKey(t, st2, "acme-srv01", time.Date(2026, 8, 1, 9, 0, 0, 0, time.UTC))
	b2, _ := st2.Bucket(ctx, "acme-srv01")
	if err := st2.SavePosteConfig(ctx, "acme-srv01", store.PlatformWindows, poste.Template(b2)); err != nil {
		t.Fatal(err)
	}
	r, _ = Build(ctx, st2, "acme", november, december)
	if srv := r.Buckets[1].Restore; srv == nil || !srv.NoCert {
		t.Fatalf("clé depuis août sans certificat : %+v", srv)
	}
	if txt := docText(r.Doc(ForClient, fiche.FR, Issue{})); !strings.Contains(txt, "srv01 : aucun test de restauration certifié") {
		t.Fatal("« aucun test de restauration certifié » absent de la synthèse")
	}
	old := certify(t, st2, "acme-srv01", "SRV01", k2, time.Date(2026, 11, 2, 2, 0, 0, 0, time.UTC), pra.ResultOK)
	r, _ = Build(ctx, st2, "acme", november, december)
	if srv := r.Buckets[1].Restore; !srv.Stale {
		t.Fatalf("test du 2 novembre, seuil 14 jours : trop ancien attendu, %+v", srv)
	}
	if txt := docText(r.Doc(ForClient, fiche.FR, Issue{})); !strings.Contains(txt, "srv01 : dernier test de restauration certifié le 2 nov. 2026, plus ancien que le seuil de 14 jours") {
		t.Fatal("« trop ancien » absent de la synthèse")
	}
	// Clé révoquée : ses certificats n'ont plus de valeur.
	if err := st2.RevokeSigningKey(ctx, "acme-srv01", old.Fingerprint); err != nil {
		t.Fatal(err)
	}
	r, _ = Build(ctx, st2, "acme", november, december)
	if srv := r.Buckets[1].Restore; srv == nil || srv.Last != nil || srv.Revoked != 1 {
		t.Fatalf("clé révoquée : %+v", srv)
	}
	if txt := docText(r.Doc(Internal, fiche.FR, Issue{})); !strings.Contains(txt, "1 certificat(s) écarté(s), signé(s) par une clé de signature révoquée") {
		t.Fatal("certificat écarté non signalé en version interne")
	}
}

// Réserve « contenu non contrôlé » (kura-agent 0.28) dans les deux versions ;
// certificat d'un kura-agent plus récent que la console : signalé en version interne seule.
func TestRestoreUncheckedAndNewerAgent(t *testing.T) {
	st := fixture(t)
	ctx := context.Background()
	k, _ := signingKey(t, st, "acme-srv01", time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC))
	certify(t, st, "acme-srv01", "SRV01", k, time.Date(2026, 11, 18, 2, 0, 0, 0, time.UTC), pra.ResultOK, func(p *pra.Payload) {
		p.Versions.Agent = "99.0.0"
		p.Jobs = []pra.JobCheck{{ID: "data", Result: pra.ResultOK}, {ID: "chiffre", Result: pra.ResultOK, ContentUnchecked: true}}
	})
	r, _ := Build(ctx, st, "acme", november, december)
	if srv := r.Buckets[1].Restore; srv == nil || srv.Agent != "99.0.0" || len(srv.Unchecked) != 1 || srv.Unchecked[0] != "chiffre" {
		t.Fatalf("%+v", srv)
	}
	for _, l := range []fiche.Lang{fiche.FR, fiche.EN} {
		unchecked := pick(l, "srv01 : contenu d'aucun fichier contrôlé pour chiffre (structure ou taille seule)", "srv01 : no file checked in its content for chiffre (structure or size only)")
		ahead := pick(l, "certificat produit par kura-agent 99.0.0, console en série "+kit.AgentSeries, "certificate produced by kura-agent 99.0.0, console on the "+kit.AgentSeries+" series")
		client, internal := docText(r.Doc(ForClient, l, Issue{})), docText(r.Doc(Internal, l, Issue{}))
		if !strings.Contains(client, unchecked) || !strings.Contains(internal, unchecked) {
			t.Errorf("%s : réserve absente", l)
		}
		if strings.Contains(client, ahead) || !strings.Contains(internal, ahead) {
			t.Errorf("%s : avertissement de version attendu en version interne seule", l)
		}
	}
}
