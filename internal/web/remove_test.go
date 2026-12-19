package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/E-C-G/kura-ctl/internal/store"
)

// Retirer du suivi : seulement un bucket absent chez Wasabi, sans clé du poste encore
// active, nom retapé ; l'historique reste en base et le journal le note.
func TestRemoveDeletedBucket(t *testing.T) {
	hn, tok := adminHarness(t, nil)
	ctx := context.Background()
	acc := hn.last()
	remove := func(confirm string) string {
		f := url.Values{"csrf": {tok}}
		if confirm != "" {
			f.Set("confirm", confirm)
		}
		return hn.do("POST", "/buckets/acme-srv01/retirer", f, nil).Body.String()
	}
	tracked := func() bool { _, err := hn.st.Bucket(ctx, "acme-srv01"); return err == nil }

	// Le bucket existe chez Wasabi : refusé, même avec le nom.
	if body := hn.do("GET", "/buckets/acme-srv01/retirer", nil, nil).Body.String(); !strings.Contains(body, "existe encore chez Wasabi") || strings.Contains(body, `name="confirm"`) {
		t.Fatalf("aperçu d'un bucket existant :\n%s", body)
	}
	if body := remove("acme-srv01"); !strings.Contains(body, "existe encore chez Wasabi") || !tracked() {
		t.Fatalf("bucket existant retiré :\n%s", body)
	}

	// Liste du compte illisible : refusé (rien n'est vérifiable).
	acc.mu.Lock()
	acc.failOn = map[string]error{"list": errors.New("accès refusé")}
	acc.mu.Unlock()
	if body := remove("acme-srv01"); !strings.Contains(body, "Liste des buckets illisible") || !tracked() {
		t.Fatalf("retrait sans liste du compte :\n%s", body)
	}
	acc.mu.Lock()
	acc.failOn = nil
	acc.mu.Unlock()

	// Supprimé chez Wasabi, mais une clé du poste est encore active : refusé.
	hn.createKey(tok)
	acc.mu.Lock()
	acc.gone = map[string]bool{"acme-srv01": true}
	acc.mu.Unlock()
	hn.st.SaveBucketAudit(ctx, "acme-srv01", "", "", "bucket introuvable")
	if body := hn.do("GET", "/buckets/acme-srv01", nil, nil).Body.String(); !strings.Contains(body, "pas trouvé ce bucket chez Wasabi") {
		t.Fatalf("page du bucket sans invitation au retrait :\n%s", body)
	}
	if body := hn.do("GET", "/buckets/acme-srv01/retirer", nil, nil).Body.String(); !strings.Contains(body, "encore active") || !strings.Contains(body, "AKIDPOSTE0001") {
		t.Fatalf("aperçu sans la clé active :\n%s", body)
	}
	if body := remove("acme-srv01"); !strings.Contains(body, "encore active") || !tracked() {
		t.Fatalf("retiré avec une clé active :\n%s", body)
	}

	// Clé désactivée : le retrait est proposé ; sans le nom exact, rien.
	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/cles/AKIDPOSTE0001/desactiver", url.Values{"csrf": {tok}, "confirm": {"acme-srv01"}}, nil), "/buckets/acme-srv01")
	if body := hn.do("GET", "/buckets/acme-srv01/retirer", nil, nil).Body.String(); !strings.Contains(body, `name="confirm"`) {
		t.Fatalf("retrait non proposé :\n%s", body)
	}
	for _, c := range []string{"", "acme-srv0"} {
		if body := remove(c); !strings.Contains(body, "retaper exactement") || !tracked() {
			t.Fatalf("retiré sans le nom exact (%q) :\n%s", c, body)
		}
	}

	expectRedirect(t, hn.do("POST", "/buckets/acme-srv01/retirer", url.Values{"csrf": {tok}, "confirm": {"acme-srv01"}}, nil), "/buckets")
	if tracked() {
		t.Fatal("bucket encore suivi")
	}
	if r, err := hn.st.RemovedBucket(ctx, "acme-srv01"); err != nil || r.RemovedAt.IsZero() {
		t.Fatalf("bucket retiré : %+v %v", r, err)
	}
	if u, _ := hn.st.UsageRange(ctx, "acme-srv01", "2000-01-01", "2100-01-01"); len(u) == 0 {
		t.Fatal("usage perdu")
	}
	if k, err := hn.st.Key(ctx, "AKIDPOSTE0001"); err != nil || k.Status != store.KeyDeactivated {
		t.Fatalf("clé : %+v %v", k, err)
	}
	if body := hn.do("GET", "/buckets", nil, nil).Body.String(); !strings.Contains(body, "Retirés du suivi") || !strings.Contains(body, "acme-srv01") {
		t.Fatalf("liste des buckets :\n%s", body)
	}
	if rec := hn.do("GET", "/buckets/acme-srv01", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("page d'un bucket retiré : %d", rec.Code)
	}
	if rec := hn.do("GET", "/buckets/acme-srv01/retirer", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("second retrait : %d", rec.Code)
	}
	audit := hn.do("GET", "/audit", nil, nil).Body.String()
	if !strings.Contains(audit, "bucket retiré du suivi") || !strings.Contains(audit, "vérifié à l") {
		t.Fatalf("journal :\n%s", audit)
	}

	// Recréé chez Wasabi sous le même nom : pas d'import par-dessus l'historique.
	acc.mu.Lock()
	acc.gone = nil
	acc.mu.Unlock()
	imp := url.Values{"csrf": {tok}, "bucket": {"acme-srv01"}, "client_code": {"acme"}, "client_name": {"Acme"}, "poste": {"SRV01"}}
	expectRedirect(t, hn.do("POST", "/buckets/import", imp, nil), "/buckets")
	if tracked() {
		t.Fatal("bucket recréé importé par-dessus l'historique")
	}
	if body := hn.do("GET", "/buckets", nil, nil).Body.String(); !strings.Contains(body, "pas pris en charge") {
		t.Fatalf("refus non expliqué :\n%s", body)
	}
}
