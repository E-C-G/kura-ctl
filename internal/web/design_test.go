package web

import (
	"io/fs"
	"reflect"
	"regexp"
	"strings"
	"testing"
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
		{"reports", "acme", []crumb{{"Rapports", "/rapports"}, {Label: "acme"}}},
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
