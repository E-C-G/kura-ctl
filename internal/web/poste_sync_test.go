package web

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/E-C-G/kura-ctl/internal/poste"
	"github.com/E-C-G/kura-ctl/internal/store"
)

// templateText : modèle de départ de la console pour acme-srv01 (configuration valide).
func templateText(t *testing.T, hn *harness) string {
	t.Helper()
	m := yamlRe.FindStringSubmatch(hn.do("GET", "/buckets/acme-srv01/poste", nil, nil).Body.String())
	if m == nil {
		t.Fatal("modèle absent")
	}
	return html.UnescapeString(m[1])
}

func hiddenValue(t *testing.T, body, name string) string {
	t.Helper()
	i := strings.Index(body, `name="`+name+`" value="`)
	if i < 0 {
		t.Fatalf("champ %s absent", name)
	}
	rest := body[i+len(`name="`+name+`" value="`):]
	return html.UnescapeString(rest[:strings.Index(rest, `"`)])
}

func importForm(tok, text, step, base, confirm string) url.Values {
	f := url.Values{"csrf": {tok}, "yaml": {text}, "platform": {"windows"}}
	if step != "" {
		f.Set("etape", step)
		f.Set("base", base)
		f.Set("confirm", confirm)
	}
	return f
}

func TestPosteImport(t *testing.T) {
	hn, tok := adminHarness(t, nil)
	ctx := context.Background()
	tmpl := templateText(t, hn)
	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/poste", url.Values{"csrf": {tok}, "yaml": {tmpl}}, nil), "/buckets/acme-srv01")
	if pc, _ := hn.st.PosteConfig(ctx, "acme-srv01"); pc.PosteSHA != "" {
		t.Fatal("poste connu sans import")
	}
	if body := hn.do("GET", "/buckets/acme-srv01/poste", nil, nil).Body.String(); !strings.Contains(body, "inconnue de la console") {
		t.Fatal("page du poste : version du poste inconnue non signalée")
	}

	// Texte du poste : modifié par config apply, copié depuis le Bloc-notes (CRLF).
	onPoste := strings.Replace(tmpl, "version: 1\n", "version: 1\n# exclusion ajoutée sur le poste\n", 1)
	pasted := strings.ReplaceAll(onPoste, "\n", "\r\n")

	// Secret en clair : refusé, rien ne change.
	bad := strings.Replace(pasted, "url: credential:hc-url", "url: https://hc-ping.com/0000", 1)
	rec := hn.do("POST", "/buckets/acme-srv01/poste/importer", importForm(tok, bad, "", "", ""), nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "non importée") {
		t.Fatalf("secret en clair : %d", rec.Code)
	}

	// Aperçu : différences, rien d'enregistré.
	body := hn.do("POST", "/buckets/acme-srv01/poste/importer", importForm(tok, pasted, "", "", ""), nil).Body.String()
	if !strings.Contains(body, "+1 −0 lignes") || !strings.Contains(body, "exclusion ajoutée sur le poste") {
		t.Fatalf("aperçu sans différences :\n%s", body)
	}
	base := hiddenValue(t, body, "base")
	if base != poste.TextSHA256(tmpl) {
		t.Fatalf("base %s", base)
	}
	if pc, _ := hn.st.PosteConfig(ctx, "acme-srv01"); pc.YAML != tmpl {
		t.Fatal("aperçu enregistré")
	}

	// Nom du bucket mal retapé : refusé.
	body = hn.do("POST", "/buckets/acme-srv01/poste/importer", importForm(tok, pasted, "confirmer", base, "acme"), nil).Body.String()
	if !strings.Contains(body, "retaper exactement le nom du bucket") {
		t.Fatal("confirmation sans le nom du bucket acceptée")
	}
	// Configuration de la console modifiée entre l'aperçu et la confirmation : refusé.
	edited := tmpl + "# modifiée dans la console\n"
	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/poste", url.Values{"csrf": {tok}, "yaml": {edited}}, nil), "/buckets/acme-srv01")
	body = hn.do("POST", "/buckets/acme-srv01/poste/importer", importForm(tok, pasted, "confirmer", base, "acme-srv01"), nil).Body.String()
	if !strings.Contains(html.UnescapeString(body), "a changé depuis l'aperçu") {
		t.Fatal("import sur une configuration de la console changée depuis l'aperçu")
	}
	if pc, _ := hn.st.PosteConfig(ctx, "acme-srv01"); pc.YAML != edited {
		t.Fatal("configuration de la console écrasée malgré le refus")
	}

	// Aperçu à jour puis confirmation : importée, poste connu, version remplacée au journal.
	base = hiddenValue(t, hn.do("POST", "/buckets/acme-srv01/poste/importer", importForm(tok, pasted, "", "", ""), nil).Body.String(), "base")
	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/poste/importer", importForm(tok, pasted, "confirmer", base, "acme-srv01"), nil), "/buckets/acme-srv01/poste")
	pc, err := hn.st.PosteConfig(ctx, "acme-srv01")
	if err != nil || pc.YAML != onPoste || pc.PosteSHA != poste.TextSHA256(pasted) {
		t.Fatalf("importée : %+v %v", pc, err)
	}
	audit := hn.do("GET", "/audit", nil, nil).Body.String()
	if !strings.Contains(audit, "configuration du poste importée") || !strings.Contains(audit, "modifiée dans la console") {
		t.Fatal("journal : import ou version remplacée absents")
	}
	if body := hn.do("GET", "/buckets/acme-srv01/poste", nil, nil).Body.String(); !strings.Contains(body, "à jour") {
		t.Fatal("page du poste : pas à jour après l'import")
	}

	// Modifiée ensuite dans la console : à appliquer, avec la commande et l'empreinte du poste.
	next := onPoste + "# nouvelle modification\n"
	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/poste", url.Values{"csrf": {tok}, "yaml": {next}}, nil), "/buckets/acme-srv01")
	body = hn.do("GET", "/buckets/acme-srv01/poste", nil, nil).Body.String()
	want := "kura-agent config apply config.yaml --expect-sha256 " + poste.TextSHA256(onPoste)
	if !strings.Contains(body, "à appliquer") || !strings.Contains(body, want) {
		t.Fatalf("page du poste sans la commande %q", want)
	}
	if !strings.Contains(hn.do("GET", "/buckets/acme-srv01", nil, nil).Body.String(), "à appliquer sur le poste") {
		t.Fatal("page du bucket : écart non signalé")
	}
	dl := hn.do("GET", "/buckets/acme-srv01/poste/config.yaml", nil, nil)
	if dl.Code != http.StatusOK || dl.Body.String() != next || !strings.Contains(dl.Header().Get("Content-Disposition"), "config.yaml") {
		t.Fatalf("téléchargement : %d %q", dl.Code, dl.Header().Get("Content-Disposition"))
	}

	// Déclarée appliquée : empreinte affichée périmée refusée, puis acceptée.
	sha := hiddenValue(t, body, "sha")
	hn.do("POST", "/buckets/acme-srv01/poste/appliquee", url.Values{"csrf": {tok}, "sha": {"00"}, "confirm": {"acme-srv01"}}, nil)
	if pc, _ := hn.st.PosteConfig(ctx, "acme-srv01"); pc.PosteSHA != poste.TextSHA256(onPoste) {
		t.Fatal("empreinte périmée acceptée")
	}
	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/poste/appliquee", url.Values{"csrf": {tok}, "sha": {sha}, "confirm": {"acme-srv01"}}, nil), "/buckets/acme-srv01/poste")
	if pc, _ := hn.st.PosteConfig(ctx, "acme-srv01"); pc.PosteSHA != poste.TextSHA256(next) {
		t.Fatal("non notée comme appliquée")
	}
	if !strings.Contains(hn.do("GET", "/audit", nil, nil).Body.String(), "appliquée sur le poste") {
		t.Fatal("journal : application absente")
	}
}

// Sans configuration dans la console : celle du poste devient la configuration ; un bucket
// inconnu n'a pas de page.
func TestPosteImportWithoutConsoleConfig(t *testing.T) {
	hn, tok := adminHarness(t, nil)
	ctx := context.Background()
	tmpl := templateText(t, hn)
	body := hn.do("POST", "/buckets/acme-srv01/poste/importer", importForm(tok, tmpl, "", "", ""), nil).Body.String()
	base := hiddenValue(t, body, "base")
	if base != "aucune" || !strings.Contains(body, "Aucune configuration dans la console") {
		t.Fatalf("base %q", base)
	}
	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/poste/importer", importForm(tok, tmpl, "confirmer", base, "acme-srv01"), nil), "/buckets/acme-srv01/poste")
	if pc, err := hn.st.PosteConfig(ctx, "acme-srv01"); err != nil || pc.PosteSHA == "" {
		t.Fatalf("%+v %v", pc, err)
	}
	if rec := hn.do("GET", "/buckets/inconnu/poste/importer", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("bucket inconnu : %d", rec.Code)
	}
	if rec := hn.do("GET", "/buckets/inconnu/poste/config.yaml", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("téléchargement, bucket inconnu : %d", rec.Code)
	}
	if _, err := hn.st.PosteConfig(ctx, "inconnu"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
}
