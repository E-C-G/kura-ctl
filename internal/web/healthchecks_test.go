package web

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/E-C-G/kura-ctl/internal/poste"
	"github.com/E-C-G/kura-ctl/internal/store"
)

const (
	hcROKey = "ro_cle_lecture_seule_0123456789ab"
	hcRWKey = "rw_cle_lecture_ecriture_0123456789"
)

// fakeHC : projet healthchecks en mémoire (API v3, GET /api/v3/checks/ seulement).
type fakeHC struct {
	mu     sync.Mutex
	checks []map[string]any
	fail   int // code de réponse forcé (0 : 200)
	calls  int
	flips  map[string][]map[string]any // slug → changements d'état, le plus récent d'abord
	ts     *httptest.Server
}

// uk : unique_key d'un check du faux projet (SHA-1 du slug, comme une vraie clé).
func uk(slug string) string { return fmt.Sprintf("%x", sha1.Sum([]byte(slug))) }

func newFakeHC(t *testing.T) *fakeHC {
	f := &fakeHC{}
	f.ts = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls++
		key := r.Header.Get("X-Api-Key")
		if rest, ok := strings.CutPrefix(r.URL.Path, "/api/v3/checks/"); ok && strings.HasSuffix(rest, "/flips/") && key == hcROKey && f.fail == 0 {
			for _, c := range f.checks {
				if c["unique_key"] == strings.TrimSuffix(rest, "/flips/") {
					json.NewEncoder(w).Encode(map[string]any{"flips": append([]map[string]any{}, f.flips[c["slug"].(string)]...)})
					return
				}
			}
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/api/v3/checks/" || (key != hcROKey && key != hcRWKey) {
			http.Error(w, `{"error": "wrong api key"}`, http.StatusUnauthorized)
			return
		}
		if f.fail != 0 {
			w.WriteHeader(f.fail)
			return
		}
		out := []map[string]any{}
		for _, c := range f.checks {
			m := map[string]any{}
			for k, v := range c {
				m[k] = v
			}
			if key == hcRWKey { // clé en lecture et écriture : UUID et URL de ping
				delete(m, "unique_key")
				m["uuid"] = "5f3e0000-0000-4000-8000-" + c["slug"].(string)
				m["ping_url"] = "https://hc-ping.com/" + m["uuid"].(string)
			}
			out = append(out, m)
		}
		json.NewEncoder(w).Encode(map[string]any{"checks": out})
	}))
	t.Cleanup(f.ts.Close)
	return f
}

func (f *fakeHC) set(slug, status string, lastPing time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var lp any
	if !lastPing.IsZero() {
		lp = lastPing.UTC().Format(time.RFC3339)
	}
	for _, c := range f.checks {
		if c["slug"] == slug {
			c["status"], c["last_ping"] = status, lp
			return
		}
	}
	f.checks = append(f.checks, map[string]any{"name": slug, "slug": slug, "tags": "kura acme", "status": status,
		"started": false, "last_ping": lp, "next_ping": nil, "timeout": 86400, "grace": 3600,
		"unique_key": uk(slug)})
}

func (f *fakeHC) setFail(code int) { f.mu.Lock(); f.fail = code; f.mu.Unlock() }

func hcForm(tok, key string) url.Values {
	return url.Values{"csrf": {tok}, "current": {"un mot de passe solide"}, "base": {""}, "key": {key}}
}

func (hn *harness) hcPoll() error { hn.t.Helper(); return hn.srv.hcPoll(hn.srv.current()) }

func (hn *harness) overviewRow(bucket string) string {
	hn.t.Helper()
	body := hn.do("GET", "/", nil, nil).Body.String()
	_, table, _ := strings.Cut(body, "<h2>Buckets</h2>")
	for _, row := range strings.Split(table, "<tr>")[1:] {
		if strings.Contains(row, `href="/buckets/`+bucket+`"`) {
			return row
		}
	}
	hn.t.Fatalf("ligne %s absente :\n%s", bucket, body)
	return ""
}

func TestHealthchecksState(t *testing.T) {
	var logs bytes.Buffer
	hn := newHarness(t)
	hn.srv.Log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	hc := newFakeHC(t)
	hn.srv.HCClient, hn.srv.HCEvery = hc.ts.Client(), time.Hour
	hn.do("POST", "/setup", setupForm("un mot de passe solide", "SECRET"), nil)
	tok := hn.csrf("/buckets")
	imp := url.Values{"csrf": {tok}, "bucket": {"acme-srv01"}, "client_code": {"acme"}, "client_name": {"Acme"}, "poste": {"SRV01"}}
	expectRedirect(t, hn.do("POST", "/buckets/import", imp, nil), "/buckets/acme-srv01")
	ctx := context.Background()
	for _, n := range []string{"acme-srv02", "acme-srv03"} {
		if err := hn.st.ImportBucket(ctx, store.Bucket{Name: n, Region: "eu-central-1", ClientCode: "acme"}); err != nil {
			t.Fatal(err)
		}
	}
	// acme-srv03 envoie son bilan par webhook : jamais suivi.
	b3, _ := hn.st.Bucket(ctx, "acme-srv03")
	web := strings.Replace(poste.Template(b3), "type: healthchecks", "type: webhook", 1)
	if typ, ok := poste.ReportType(web, b3.Platform); !ok || typ != "webhook" {
		t.Fatalf("configuration webhook illisible : %q %v", typ, ok)
	}
	if err := hn.st.SavePosteConfig(ctx, "acme-srv03", b3.Platform, web); err != nil {
		t.Fatal(err)
	}
	now := hn.now()
	hc.set("acme-srv01", "up", now.Add(-8*time.Hour))
	hc.set("acme-srv03", "up", now.Add(-8*time.Hour))
	hc.set("srv02-compta", "grace", now.Add(-26*time.Hour))
	hc.set("divers", "paused", time.Time{})

	// Sans clé : non suivi, et invitation à régler la clé.
	if row := hn.overviewRow("acme-srv01"); !strings.Contains(row, "Non suivi") {
		t.Fatalf("sans clé :\n%s", row)
	}

	// Clé en lecture et écriture : refusée, rien dans le coffre.
	tok = hn.csrf("/settings")
	if body := hn.do("POST", "/settings/healthchecks", hcForm(tok, hcRWKey), nil).Body.String(); !strings.Contains(body, "lecture et écriture") {
		t.Fatalf("clé en lecture et écriture acceptée :\n%s", body)
	}
	if k, _ := hn.srv.Vault.Unlock("un mot de passe solide"); k.Healthchecks != "" {
		t.Fatal("clé refusée rangée dans le coffre")
	}
	// Mauvais mot de passe, adresse en http : refusés.
	bad := hcForm(tok, hcROKey)
	bad.Set("current", "faux mot de passe")
	if body := hn.do("POST", "/settings/healthchecks", bad, nil).Body.String(); !strings.Contains(body, "Mot de passe maître incorrect") {
		t.Fatal("mauvais mot de passe accepté")
	}
	plain := hcForm(tok, hcROKey)
	plain.Set("base", "http://healthchecks.io")
	if body := hn.do("POST", "/settings/healthchecks", plain, nil).Body.String(); !strings.Contains(body, "HTTPS obligatoire") {
		t.Fatal("adresse en http acceptée")
	}
	// Clé en lecture seule : acceptée, rangée dans le coffre avec la clé Wasabi.
	ro := hcForm(tok, hcROKey)
	ro.Set("base", hc.ts.URL)
	expectRedirect(t, hn.do("POST", "/settings/healthchecks", ro, nil), "/settings")
	if k, _ := hn.srv.Vault.Unlock("un mot de passe solide"); k.Healthchecks != hcROKey || k.AccessKeyID != "AKIDADMIN" {
		t.Fatalf("coffre : %+v", k.AccessKeyID)
	}
	if err := hn.hcPoll(); err != nil {
		t.Fatal(err)
	}

	// acme-srv01 : check au nom du bucket, lié sans intervention ; acme-srv03 en webhook
	// ne l'est pas, même si un check porte son nom ; acme-srv02 n'a pas de check à son nom.
	links, _ := hn.st.HCLinks(ctx)
	if l := links["acme-srv01"]; l.UniqueKey != uk("acme-srv01") || l.How != store.HCLinkAuto {
		t.Fatalf("lien automatique : %+v", links)
	}
	if _, ok := links["acme-srv03"]; ok {
		t.Fatal("poste en webhook lié")
	}
	if row := hn.overviewRow("acme-srv01"); !strings.Contains(row, ">OK<") {
		t.Fatalf("acme-srv01 :\n%s", row)
	}
	if row := hn.overviewRow("acme-srv03"); !strings.Contains(row, "Non suivi") || !strings.Contains(row, "webhook") {
		t.Fatalf("acme-srv03 :\n%s", row)
	}
	if row := hn.overviewRow("acme-srv02"); !strings.Contains(row, "Non suivi") || !strings.Contains(row, "aucun check lié") {
		t.Fatalf("acme-srv02 :\n%s", row)
	}

	// Lien manuel en deux clics : la page du poste propose les checks libres.
	page := hn.do("GET", "/buckets/acme-srv02", nil, nil).Body.String()
	if !strings.Contains(page, `value="`+uk("srv02-compta")+`"`) || strings.Contains(page, `value="`+uk("acme-srv01")+`"`) {
		t.Fatalf("choix des checks :\n%s", page)
	}
	link := func(bucket, uk string) {
		t.Helper()
		expectRedirect(t, hn.do("POST", "/buckets/"+bucket+"/healthchecks", url.Values{"csrf": {tok}, "action": {"lier"}, "unique_key": {uk}}, nil), "/buckets/"+bucket)
	}
	link("acme-srv02", uk("srv02-compta"))
	if row := hn.overviewRow("acme-srv02"); !strings.Contains(row, "En retard") {
		t.Fatalf("acme-srv02 en retard :\n%s", row)
	}
	// Un check déjà lié à un autre poste est refusé.
	link("acme-srv02", uk("acme-srv01"))
	if links, _ := hn.st.HCLinks(ctx); links["acme-srv02"].UniqueKey != uk("srv02-compta") {
		t.Fatalf("check lié à deux postes : %+v", links)
	}

	// Chaque état, et les postes en défaut en tête.
	for status, label := range map[string]string{"up": ">OK<", "grace": "En retard", "down": "Échec ou absente", "paused": "En pause", "new": "Nouveau"} {
		hc.set("acme-srv01", status, now.Add(-time.Hour))
		if err := hn.hcPoll(); err != nil {
			t.Fatal(err)
		}
		if row := hn.overviewRow("acme-srv01"); !strings.Contains(row, label) {
			t.Fatalf("%s : %s attendu :\n%s", status, label, row)
		}
	}
	// Échec envoyé par kura-agent (/fail) : visible au relevé suivant.
	hc.set("acme-srv01", "down", now)
	_ = hn.hcPoll()
	body := hn.do("GET", "/", nil, nil).Body.String()
	if !strings.Contains(body, "2 poste(s) en défaut") {
		t.Fatalf("compteur des défauts :\n%s", body)
	}
	_, table, _ := strings.Cut(body, "<h2>Buckets</h2>")
	if i, j := strings.Index(table, `href="/buckets/acme-srv01"`), strings.Index(table, `href="/buckets/acme-srv03"`); i < 0 || j < 0 || i > j {
		t.Fatal("poste en défaut pas en tête")
	}
	if page := hn.do("GET", "/buckets/acme-srv01", nil, nil).Body.String(); !strings.Contains(page, "Échec ou absente") || !strings.Contains(page, "période 1 jour, délai de grâce 1 heure") {
		t.Fatalf("page du poste :\n%s", page)
	}

	// Check supprimé chez healthchecks : « check introuvable ».
	hc.mu.Lock()
	hc.checks = hc.checks[1:]
	hc.mu.Unlock()
	_ = hn.hcPoll()
	if row := hn.overviewRow("acme-srv01"); !strings.Contains(row, "Check introuvable") {
		t.Fatalf("introuvable :\n%s", row)
	}
	hc.set("acme-srv01", "up", now)
	_ = hn.hcPoll()

	// Sans réseau : dernier état gardé ; bandeau après une heure sans relevé réussi.
	hc.setFail(http.StatusServiceUnavailable)
	// (moins de 30 minutes entre deux pages : la session reste ouverte)
	hn.advance(25 * time.Minute)
	if err := hn.hcPoll(); err == nil {
		t.Fatal("relevé en erreur accepté")
	}
	if body := hn.do("GET", "/", nil, nil).Body.String(); strings.Contains(body, "aucun relevé réussi") || !strings.Contains(hn.overviewRow("acme-srv01"), ">OK<") {
		t.Fatal("bandeau trop tôt, ou état perdu")
	}
	hn.advance(25 * time.Minute)
	hn.do("GET", "/", nil, nil)
	hn.advance(25 * time.Minute)
	_ = hn.hcPoll()
	if body := hn.do("GET", "/", nil, nil).Body.String(); !strings.Contains(body, "aucun relevé réussi depuis plus d'une heure") || !strings.Contains(hn.overviewRow("acme-srv01"), ">OK<") {
		t.Fatalf("hors ligne :\n%s", body)
	}
	hc.setFail(0)
	_ = hn.hcPoll()

	// Délié : non suivi, et pas relié automatiquement au relevé suivant.
	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/healthchecks", url.Values{"csrf": {tok}, "action": {"delier"}}, nil), "/buckets/acme-srv01")
	_ = hn.hcPoll()
	if row := hn.overviewRow("acme-srv01"); !strings.Contains(row, "délié à la main") {
		t.Fatalf("délié :\n%s", row)
	}

	// Changer la clé d'administration garde la clé healthchecks.
	form := url.Values{"csrf": {tok}, "current": {"un mot de passe solide"}, "access_key_id": {"AKIDNEWADMIN"}, "secret_access_key": {"NEWSECRET"}}
	expectRedirect(t, hn.do("POST", "/settings/admin-key", form, nil), "/settings")
	if k, _ := hn.srv.Vault.Unlock("un mot de passe solide"); k.Healthchecks != hcROKey {
		t.Fatal("clé healthchecks perdue au changement de clé d'administration")
	}
	tok = hn.csrf("/settings")
	if !strings.Contains(hn.do("GET", "/settings", nil, nil).Body.String(), "clé en lecture seule réglée") {
		t.Fatal("clé healthchecks absente de la nouvelle session")
	}

	// Une clé devenue en lecture et écriture arrête les relevés.
	hn.srv.current().hc.setKey(hcRWKey, nil)
	_ = hn.hcPoll()
	if body := hn.do("GET", "/", nil, nil).Body.String(); !strings.Contains(body, "Relevés arrêtés") {
		t.Fatalf("clé en lecture et écriture au relevé :\n%s", body)
	}
	calls := hc.calls
	_ = hn.hcPoll()
	if hc.calls != calls {
		t.Fatal("relevé après une clé en lecture et écriture")
	}

	// La clé n'apparaît ni dans la base, ni dans le journal d'audit, ni dans les journaux.
	audit, _ := hn.st.AuditLog(ctx, 1000)
	for _, e := range audit {
		if strings.Contains(e.Detail+e.Action+e.Target, hcROKey) || strings.Contains(e.Detail, hcRWKey) {
			t.Fatalf("clé dans l'audit : %+v", e)
		}
	}
	if strings.Contains(logs.String(), hcROKey) || strings.Contains(logs.String(), hcRWKey) {
		t.Fatal("clé dans les journaux")
	}
	// Retirer la clé : les postes passent « non suivis ».
	expectRedirect(t, hn.do("POST", "/settings/healthchecks/retirer", url.Values{"csrf": {tok}, "current": {"un mot de passe solide"}}, nil), "/settings")
	if k, _ := hn.srv.Vault.Unlock("un mot de passe solide"); k.Healthchecks != "" || k.AccessKeyID != "AKIDNEWADMIN" {
		t.Fatal("clé healthchecks pas retirée")
	}
	if row := hn.overviewRow("acme-srv02"); !strings.Contains(row, "Non suivi") {
		t.Fatalf("après retrait :\n%s", row)
	}
	hn.srv.lock("fin du test")
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(hn.dbPath), "*"))
	if len(files) == 0 {
		t.Fatal("base introuvable")
	}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		if bytes.Contains(b, []byte(hcROKey)) || bytes.Contains(b, []byte(hcRWKey)) {
			t.Fatalf("clé dans %s", f)
		}
	}
}

func (f *fakeHC) flip(slug string, at time.Time, up bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.flips == nil {
		f.flips = map[string][]map[string]any{}
	}
	u := 0
	if up {
		u = 1
	}
	f.flips[slug] = append([]map[string]any{{"timestamp": at.UTC().Format("2006-01-02T15:04:05+00:00"), "up": u}}, f.flips[slug]...)
}

func (f *fakeHC) started(slug string, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.checks {
		if c["slug"] == slug {
			c["started"] = on
		}
	}
}

// Historique (lot 2) : jours de succès, jours non relevés, changements d'état gardés
// au-delà des trois mois de healthchecks, bande des 90 jours et compteur par client.
func TestHealthchecksHistory(t *testing.T) {
	hn := newHarness(t)
	hn.srv.Idle = 1000 * time.Hour // plusieurs jours simulés sans verrouillage
	hc := newFakeHC(t)
	hn.srv.HCClient, hn.srv.HCEvery = hc.ts.Client(), time.Hour
	hn.do("POST", "/setup", setupForm("un mot de passe solide", "SECRET"), nil)
	tok := hn.csrf("/buckets")
	imp := url.Values{"csrf": {tok}, "bucket": {"acme-srv01"}, "client_code": {"acme"}, "client_name": {"Acme"}, "poste": {"SRV01"}}
	expectRedirect(t, hn.do("POST", "/buckets/import", imp, nil), "/buckets/acme-srv01")
	ctx := context.Background()

	day := func(d int) time.Time { return time.Date(2026, 10, 26+d, 2, 0, 0, 0, time.UTC) } // 3 h à Paris
	hc.set("acme-srv01", "up", day(0))
	// Un changement d'état ancien, que healthchecks effacera ensuite.
	old := time.Date(2026, 6, 1, 3, 0, 0, 0, time.UTC)
	hc.flip("acme-srv01", old, false)
	hc.flip("acme-srv01", old.Add(5*time.Hour), true)
	tok = hn.csrf("/settings")
	ro := hcForm(tok, hcROKey)
	ro.Set("base", hc.ts.URL)
	expectRedirect(t, hn.do("POST", "/settings/healthchecks", ro, nil), "/settings")
	poll := func() {
		t.Helper()
		if err := hn.hcPoll(); err != nil {
			t.Fatal(err)
		}
	}
	poll() // 26 oct. : succès de la nuit (lien automatique, puis changements d'état)
	poll()
	if fl, _ := hn.st.HCFlips(ctx, "acme-srv01", time.Time{}, 0); len(fl) != 2 {
		t.Fatalf("changements d'état : %+v", fl)
	}

	// 27 oct. : un /start seul n'avance pas le dernier signal : rien reçu.
	hn.advance(24 * time.Hour)
	hc.started("acme-srv01", true)
	poll()
	// 28 oct. : /fail, le dernier signal avance mais le check est down : échec.
	hn.advance(24 * time.Hour)
	hc.started("acme-srv01", false)
	hc.set("acme-srv01", "down", day(2))
	hc.flip("acme-srv01", day(2), false)
	hn.advance(time.Hour) // relevé horaire des changements d'état
	poll()
	// 29 oct. : succès.
	hn.advance(23 * time.Hour)
	hc.set("acme-srv01", "up", day(3))
	hc.flip("acme-srv01", day(3), true)
	poll()
	// 30 et 31 oct. : console fermée. 1er nov. : succès.
	hn.advance(72 * time.Hour)
	hc.set("acme-srv01", "up", day(6))
	// healthchecks a effacé les changements de juin : la console les garde.
	hc.mu.Lock()
	hc.flips["acme-srv01"] = hc.flips["acme-srv01"][:2]
	hc.mu.Unlock()
	poll()

	ok, read, err := hn.st.HCSuccessDays(ctx, "acme-srv01", "2026-10-01", "2026-10-31")
	if err != nil || ok != 2 || read != 4 {
		t.Fatalf("octobre : %d succès sur %d jours relevés (%v), 2 sur 4 attendus", ok, read, err)
	}
	if ok, read, _ := hn.st.HCSuccessDays(ctx, "acme-srv01", "2026-11-01", "2026-11-30"); ok != 1 || read != 1 {
		t.Fatalf("novembre : %d sur %d", ok, read)
	}
	fl, _ := hn.st.HCFlips(ctx, "acme-srv01", time.Time{}, 0)
	if len(fl) != 4 || !fl[len(fl)-1].At.Equal(old) {
		t.Fatalf("changements d'état gardés : %+v", fl)
	}

	page := hn.do("GET", "/buckets/acme-srv01", nil, nil).Body.String()
	want := map[string]string{"26 oct. 2026": "succès", "27 oct. 2026": "rien reçu", "28 oct. 2026": "échec",
		"29 oct. 2026": "succès", "30 oct. 2026": "non relevé (console fermée)", "1 nov. 2026": "succès", "20 oct. 2026": "avant le suivi"}
	for d, k := range want {
		if !strings.Contains(page, `title="`+d+` : `+k+`"`) {
			i := strings.Index(page, `title="`+d)
			t.Errorf("bande : %s %s absent : %.80s", d, k, page[max(i, 0):])
		}
	}
	if n := strings.Count(page, `<span class="day day-`) - 5; n != BandDays {
		t.Errorf("bande de %d jours", n)
	}
	if !strings.Contains(page, "3 jour(s) avec une sauvegarde réussie") || !strings.Contains(page, "retour à OK") {
		t.Fatalf("page du poste :\n%s", page)
	}
	if body := hn.do("GET", "/clients/acme", nil, nil).Body.String(); !strings.Contains(body, "1 OK") {
		t.Fatalf("page du client :\n%s", body)
	}
}
