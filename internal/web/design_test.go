package web

import (
	"context"
	"io/fs"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/E-C-G/kura-ctl/internal/jobs"
	"github.com/E-C-G/kura-ctl/internal/store"
)

// Refonte graphique (EVO-35) : couleurs dans les variables, gabarits sans style ni script en
// ligne, mise en page commune (barre latérale, logotype, icône d'onglet, fil d'Ariane).

// TestCSSColorsOnlyInRoot : aucune couleur hexadécimale hors des blocs :root de app.css,
// pour que le thème sombre et l'impression n'aient qu'un endroit à régler.
func TestCSSColorsOnlyInRoot(t *testing.T) {
	b, err := fs.ReadFile(staticFS, "static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(b), "")
	roots := regexp.MustCompile(`:root\s*\{[^{}]*\}`)
	if n := len(roots.FindAllString(css, -1)); n < 3 {
		t.Fatalf("blocs :root attendus pour le clair, le sombre et l'impression : %d", n)
	}
	rest := roots.ReplaceAllString(css, "")
	for _, m := range regexp.MustCompile(`:[^;{}]*#[0-9a-fA-F]{3,8}\b[^;{}]*`).FindAllString(rest, -1) {
		t.Errorf("couleur en dur hors de :root : %s", strings.TrimSpace(m))
	}
	for _, fn := range []string{"rgb(", "rgba(", "hsl("} {
		if strings.Contains(rest, fn) {
			t.Errorf("couleur %s… hors de :root", fn)
		}
	}
	// Chaque variable lue par app.js existe dans le thème clair et dans le sombre.
	blocks := roots.FindAllString(css, -1)
	for _, v := range []string{"--c1:", "--c7:", "--muted:", "--line:", "--brand:", "--write:"} {
		for i, blk := range blocks[:2] {
			if !strings.Contains(blk, v) {
				t.Errorf("variable %s absente du bloc :root n° %d", v, i+1)
			}
		}
	}
}

// TestTemplatesCSP : aucun gabarit ne porte de style ou de script en ligne (CSP
// script-src 'self'; style-src 'self'). Étend aux 17 gabarits le contrôle de fiche_test.go.
func TestTemplatesCSP(t *testing.T) {
	names, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil || len(names) < 17 {
		t.Fatalf("gabarits : %v %v", names, err)
	}
	onAttr := regexp.MustCompile(`(?i)\son[a-z]+\s*=`)
	inlineScript := regexp.MustCompile(`(?i)<script(\s[^>]*)?>`)
	for _, n := range names {
		b, _ := fs.ReadFile(templateFS, n)
		s := string(b)
		for _, bad := range []string{"style=", "<style"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s : %q interdit par la CSP", n, bad)
			}
		}
		if m := onAttr.FindString(s); m != "" {
			t.Errorf("%s : attribut %q interdit par la CSP", n, strings.TrimSpace(m))
		}
		for _, m := range inlineScript.FindAllString(s, -1) {
			if !strings.Contains(m, ` src="/static/`) {
				t.Errorf("%s : script en ligne %q", n, m)
			}
		}
	}
	for _, f := range []string{"static/kura.svg", "static/favicon.svg"} {
		b, err := fs.ReadFile(staticFS, f)
		if err != nil || !strings.HasPrefix(string(b), "<svg") || strings.Contains(string(b), "<script") || strings.Contains(string(b), "style=") {
			t.Errorf("%s : SVG absent ou non sûr (%v)", f, err)
		}
	}
}

func TestCrumbsOf(t *testing.T) {
	for _, c := range []struct {
		nav, title string
		want       []crumb
	}{
		{"overview", "Vue d'ensemble", nil},
		{"buckets", "Buckets", nil},
		{"audit", "Journal d'audit", nil},
		{"settings", "Réglages", nil},
		{"buckets", "acme-srv01", []crumb{{"Buckets", "/buckets"}, {Label: "acme-srv01"}}},
		{"buckets", "Retirer du suivi · acme-srv01", []crumb{{"Buckets", "/buckets"}, {"acme-srv01", "/buckets/acme-srv01"}, {Label: "Retirer du suivi"}}},
		{"buckets", "Paquet de acme-srv01", []crumb{{"Buckets", "/buckets"}, {"acme-srv01", "/buckets/acme-srv01"}, {Label: "Paquet"}}},
		{"clients", "acme", []crumb{{"Clients", "/clients"}, {Label: "acme"}}},
		{"clients", "Clients", nil},
		{"", "Déverrouiller", nil},
	} {
		if got := crumbsOf(c.nav, c.title); !reflect.DeepEqual(got, c.want) {
			t.Errorf("crumbsOf(%q, %q) = %v, attendu %v", c.nav, c.title, got, c.want)
		}
	}
}

// TestLayout : barre latérale et pied réduit une fois déverrouillé ; page centrée avec le
// logotype et le pied complet avant ; icône d'onglet servie.
func TestLayout(t *testing.T) {
	hn := newHarness(t)
	body := hn.do("GET", "/setup", nil, nil).Body.String()
	for _, want := range []string{`class="shell solo"`, `class="solo-brand"`, `rel="icon" href="/static/favicon.svg"`, "écoute sur 127.0.0.1 uniquement"} {
		if !strings.Contains(body, want) {
			t.Errorf("première ouverture : %q absent", want)
		}
	}
	if strings.Contains(body, `class="side"`) {
		t.Error("barre latérale avant la première configuration")
	}
	if rec := hn.do("GET", "/static/favicon.svg", nil, nil); rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "svg") {
		t.Errorf("favicon : %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	expectRedirect(t, hn.do("POST", "/setup", setupForm("un mot de passe solide", "SECRET"), nil), "/buckets")
	body = hn.do("GET", "/buckets", nil, nil).Body.String()
	for _, want := range []string{`class="shell app"`, `<aside class="side">`, `href="/buckets" class="on" aria-current="page"`, `action="/lock"`, "· 127.0.0.1</p>", `aria-label="Navigation principale"`} {
		if !strings.Contains(body, want) {
			t.Errorf("console : %q absent", want)
		}
	}
	if strings.Contains(body, "écoute sur 127.0.0.1 uniquement") {
		t.Error("pied de page technique encore sur chaque page")
	}
	if strings.Contains(body, `class="crumbs"`) {
		t.Error("fil d'Ariane sur une page de menu")
	}
}

// TestNightTodoCards : bandeau de la nuit, « à traiter » et cartes clients (lot 2), page
// Clients et page du client, onglets de la page du bucket sans script (lot 3).
func TestNightTodoCards(t *testing.T) {
	hn := newHarness(t)
	hc := newFakeHC(t)
	hn.srv.HCClient, hn.srv.HCEvery = hc.ts.Client(), time.Hour
	hn.do("POST", "/setup", setupForm("un mot de passe solide", "SECRET"), nil)
	tok := hn.csrf("/buckets")
	imp := url.Values{"csrf": {tok}, "bucket": {"acme-srv01"}, "client_code": {"acme"}, "client_name": {"Acme SARL"}, "poste": {"SRV01"}}
	expectRedirect(t, hn.do("POST", "/buckets/import", imp, nil), "/buckets/acme-srv01")
	ctx := context.Background()
	if err := hn.st.ImportBucket(ctx, store.Bucket{Name: "acme-srv02", Region: "eu-central-1", ClientCode: "acme"}); err != nil {
		t.Fatal(err)
	}
	now := hn.now()
	hc.set("acme-srv01", "up", now.Add(-8*time.Hour))
	hc.set("acme-srv02", "down", now.Add(-30*time.Hour))
	tok = hn.csrf("/settings")
	ro := hcForm(tok, hcROKey)
	ro.Set("base", hc.ts.URL)
	expectRedirect(t, hn.do("POST", "/settings/healthchecks", ro, nil), "/settings")
	if err := hn.hcPoll(); err != nil {
		t.Fatal(err)
	}

	body := hn.do("GET", "/", nil, nil).Body.String()
	_, todo, _ := strings.Cut(body, `id="a-traiter"`)
	todo, _, _ = strings.Cut(todo, "</section>")
	for _, want := range []string{`class="night tone-crit"`, ">1/2</text>", "1 poste(s) en défaut", `stroke-dasharray="81.68 163.36"`} {
		if !strings.Contains(body, want) {
			t.Errorf("bandeau de la nuit : %q absent", want)
		}
	}
	if !strings.Contains(body, `<span class="badge sev-critique">1 poste(s) en défaut</span>`) {
		t.Error("bandeau de la nuit : un poste en échec doit être en rouge (critique)")
	}
	// Chaque ligne de « à traiter » propose une action.
	if li, act := strings.Count(todo, "<li>"), strings.Count(todo, `class="todo-act"`); li < 2 || li != act {
		t.Errorf("à traiter : %d ligne(s), %d lien(s) d'action\n%s", li, act, todo)
	}
	if !strings.Contains(todo, `href="/buckets/acme-srv02#usage"`) {
		t.Errorf("à traiter : lien vers l'usage absent\n%s", todo)
	}
	if !strings.Contains(todo, "Échec ou absente") || !strings.Contains(todo, `href="/buckets/acme-srv02"`) || strings.Contains(todo, `href="/buckets/acme-srv01"#`) {
		t.Errorf("à traiter : poste en échec absent\n%s", todo)
	}
	if !strings.Contains(body, `<a class="card-title" href="/clients/acme">acme</a> <span class="muted">Acme SARL</span><span class="badge sev-critique">1 en échec</span>`) {
		t.Error("carte du client absente ou mal marquée")
	}
	if !strings.Contains(body, `class="band band-sm"`) {
		t.Error("bande des 30 jours absente de la carte")
	}
	// Tableau réduit à 6 colonnes ; région et objets passent dans la page du bucket.
	_, table, _ := strings.Cut(body, "<h2>Buckets</h2>")
	head, _, _ := strings.Cut(table, "</thead>")
	if n := len(regexp.MustCompile(`<th[ >]`).FindAllString(head, -1)); n != 6 {
		t.Errorf("colonnes du tableau : %d", n)
	}

	body = hn.do("GET", "/clients", nil, nil).Body.String()
	if !strings.Contains(body, `href="/clients" class="on" aria-current="page"`) || !strings.Contains(body, `href="/clients/acme"`) {
		t.Error("page Clients : menu ou carte absents")
	}
	body = hn.do("GET", "/clients/acme", nil, nil).Body.String()
	for _, want := range []string{`<a href="/clients">Clients</a>`, `href="/buckets/acme-srv02"`, `id="prix"`, `id="rapports"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page du client : %q absent", want)
		}
	}

	// Page du bucket : six onglets, toutes les sections dans la page (sans script, elles
	// s'affichent l'une sous l'autre), ancres gardées.
	body = hn.do("GET", "/buckets/acme-srv02", nil, nil).Body.String()
	if n := strings.Count(body, `<a href="#onglet-`); n != 6 {
		t.Errorf("onglets : %d", n)
	}
	for _, id := range []string{"onglet-etat", "onglet-reglages", "onglet-poste", "onglet-fiche", "onglet-usage", "onglet-historique", "sauvegarde", "cles", "fiche", "retirer", "ecarts", "usage"} {
		if !strings.Contains(body, `id="`+id+`"`) {
			t.Errorf("ancre %s absente", id)
		}
	}
	if strings.Contains(body, " hidden") {
		t.Error("section cachée sans script")
	}
	if !strings.Contains(body, `<ul class="bstate"`) || !strings.Contains(body, "Échec ou absente") {
		t.Error("en-tête d'état du bucket")
	}
}

func TestMergeBands(t *testing.T) {
	a := []jobs.HCBandDay{{Day: "d1", Kind: jobs.DayOK}, {Day: "d2", Kind: jobs.DayOK}, {Day: "d3", Kind: jobs.DayBefore}}
	b := []jobs.HCBandDay{{Day: "d1", Kind: jobs.DayFail}, {Day: "d2", Kind: jobs.DayOK}, {Day: "d3", Kind: jobs.DayUnread}}
	got, ok := mergeBands([][]jobs.HCBandDay{a, b})
	if got[0].Kind != jobs.DayFail || got[1].Kind != jobs.DayOK || got[2].Kind != jobs.DayUnread || ok != 1 {
		t.Fatalf("%+v %d", got, ok)
	}
	if got[1].Title != "d2 : 2 poste(s) sur 2 avec une sauvegarde réussie" {
		t.Fatalf("titre : %q", got[1].Title)
	}
	if b, n := mergeBands(nil); b != nil || n != 0 {
		t.Fatal("bande sans poste suivi")
	}
}
