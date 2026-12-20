package healthchecks

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestValidateBase(t *testing.T) {
	for in, want := range map[string]string{
		"":                            DefaultBase,
		"https://healthchecks.io/":    "https://healthchecks.io",
		" https://hc.exemple.fr:8443": "https://hc.exemple.fr:8443",
	} {
		if got, err := ValidateBase(in); err != nil || got != want {
			t.Errorf("%q : %q %v", in, got, err)
		}
	}
	for _, in := range []string{"http://healthchecks.io", "https://u:p@hc.fr", "https://hc.fr/api", "https://hc.fr?x=1", "hc.fr", "ftp://hc.fr"} {
		if _, err := ValidateBase(in); err == nil {
			t.Errorf("%q accepté", in)
		}
	}
}

func TestValidKey(t *testing.T) {
	if !ValidKey("a_ZN4jLk9pQr8sT2uVw6xYz0AbCdEfGh") || ValidKey("court") || ValidKey("clé avec espace pas valable du tout") {
		t.Fatal("ValidKey")
	}
}

const roBody = `{"checks":[{"name":"acme-srv01","slug":"acme-srv01","tags":"kura acme","grace":3600,"n_pings":12,
"status":"up","started":false,"last_ping":"2026-10-26T02:00:05+00:00","next_ping":"2026-10-27T02:00:05+00:00",
"manual_resume":false,"methods":"","timeout":86400,"unique_key":"a6c7b0a8a66bed0df66abfdab3c77736861703ee"},
{"name":"Cron","slug":"cron","tags":"","grace":60,"status":"new","started":false,"last_ping":null,"next_ping":null,
"schedule":"0 2 * * *","tz":"Europe/Paris","unique_key":"b6c7b0a8a66bed0df66abfdab3c77736861703ee"}]}`

func server(t *testing.T, code int, body string) *Client {
	t.Helper()
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/checks/" || r.Header.Get("X-Api-Key") != "cle-lecture-seule-0123456789" || r.Method != http.MethodGet {
			http.Error(w, "non", http.StatusUnauthorized)
			return
		}
		w.WriteHeader(code)
		w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	return &Client{Base: ts.URL, Key: "cle-lecture-seule-0123456789", HTTP: ts.Client()}
}

func TestChecksReadOnly(t *testing.T) {
	cs, err := server(t, 200, roBody).Checks(context.Background())
	if err != nil || len(cs) != 2 {
		t.Fatalf("%v %+v", err, cs)
	}
	c := cs[0]
	if c.Status != StatusUp || c.UniqueKey == "" || !c.Matches("acme-srv01") || c.Timeout != 86400 || c.Grace != 3600 ||
		!c.LastPing.Equal(time.Date(2026, 10, 26, 2, 0, 5, 0, time.UTC)) {
		t.Fatalf("%+v", c)
	}
	if !cs[1].LastPing.IsZero() || cs[1].Schedule != "0 2 * * *" || cs[1].Matches("acme-srv01") {
		t.Fatalf("%+v", cs[1])
	}
}

func TestChecksRefusesReadWriteKey(t *testing.T) {
	for _, field := range []string{`"ping_url":"https://hc-ping.com/5f3e"`, `"uuid":"5f3e"`} {
		body := `{"checks":[{"name":"x","slug":"x","status":"up",` + field + `}]}`
		if _, err := server(t, 200, body).Checks(context.Background()); !errors.Is(err, ErrReadWrite) {
			t.Fatalf("%s : %v", field, err)
		}
	}
}

func TestChecksErrors(t *testing.T) {
	c := server(t, 200, roBody)
	c.Key = "autre-cle-0123456789abcdef"
	if _, err := c.Checks(context.Background()); !errors.Is(err, ErrUnauthorized) {
		t.Fatal(err)
	}
	if _, err := server(t, 429, "").Checks(context.Background()); !errors.Is(err, ErrRateLimited) {
		t.Fatal(err)
	}
	if _, err := server(t, 500, "").Checks(context.Background()); err == nil {
		t.Fatal("500 accepté")
	}
	if _, err := server(t, 200, "pas du json").Checks(context.Background()); err == nil {
		t.Fatal("réponse illisible acceptée")
	}
	// HTTP en clair refusé, même si l'adresse a échappé à ValidateBase.
	plain := &Client{Base: "http://127.0.0.1:1", Key: "k"}
	if _, err := plain.Checks(context.Background()); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatal(err)
	}
	// L'erreur réseau ne cite pas la clé.
	down := &Client{Base: "https://127.0.0.1:1", Key: "cle-secrete-0123456789abcdef"}
	if _, err := down.Checks(context.Background()); err == nil || strings.Contains(err.Error(), down.Key) {
		t.Fatal(err)
	}
}

func TestFlips(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/checks/a6c7b0a8a66bed0df66abfdab3c77736861703ee/flips/":
			w.Write([]byte(`{"flips":[{"timestamp":"2026-10-28T02:00:05+00:00","up":0},{"timestamp":"2026-10-20T08:00:00+00:00","up":1}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	c := &Client{Base: ts.URL, Key: "k", HTTP: ts.Client()}
	fl, err := c.Flips(context.Background(), "a6c7b0a8a66bed0df66abfdab3c77736861703ee")
	if err != nil || len(fl) != 2 || fl[0].Up || !fl[1].Up || !fl[0].At.Equal(time.Date(2026, 10, 28, 2, 0, 5, 0, time.UTC)) {
		t.Fatalf("%+v %v", fl, err)
	}
	if _, err := c.Flips(context.Background(), "b6c7b0a8a66bed0df66abfdab3c77736861703ee"); !errors.Is(err, ErrCheckNotFound) {
		t.Fatal(err)
	}
	if _, err := c.Flips(context.Background(), "../checks"); err == nil {
		t.Fatal("unique_key invalide accepté")
	}
}

// La clé d'API ne suit pas une redirection, et le client réel ne joint pas une
// adresse interne.
func TestNoRedirectNoInternalAddress(t *testing.T) {
	var keys []string
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("X-Api-Key"))
		if r.URL.Path != "/ailleurs" {
			http.Redirect(w, r, "/ailleurs", http.StatusFound)
		}
	}))
	defer ts.Close()
	_, err := (&Client{Base: ts.URL, Key: "cle-lecture", HTTP: ts.Client()}).Checks(context.Background())
	if err == nil || !strings.Contains(err.Error(), "redirection non suivie") || len(keys) != 1 {
		t.Fatalf("redirection : %v, %d appel(s)", err, len(keys))
	}
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("https_proxy", "")
	_, err = (&Client{Base: ts.URL, Key: "cle-lecture"}).Checks(context.Background())
	if !errors.Is(err, ErrInternalAddress) || len(keys) != 1 {
		t.Fatalf("adresse interne : %v, %d appel(s)", err, len(keys))
	}
	for _, a := range []string{"127.0.0.1", "10.0.0.1", "192.168.1.10", "169.254.169.254", "fd00::1", "::1"} {
		if !InternalAddr(netip.MustParseAddr(a)) {
			t.Errorf("%s pris pour public", a)
		}
	}
	if InternalAddr(netip.MustParseAddr("1.1.1.1")) {
		t.Error("1.1.1.1 pris pour interne")
	}
}
