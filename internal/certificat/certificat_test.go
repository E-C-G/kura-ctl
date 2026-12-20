package certificat

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/E-C-G/kura-agent/pkg/pra"
	"github.com/E-C-G/kura-ctl/internal/store"
)

var now = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func payload(at time.Time) pra.Payload {
	return pra.Payload{Number: "srv01-20261220-1000", IssuedAt: at.Add(10 * time.Minute), RunID: "verify-" + at.Format("2006-01-02_1504"),
		Result: pra.ResultOK, Host: "SRV01", Bucket: "acme-srv01",
		Test: pra.Test{StartedAt: at, EndedAt: at.Add(9 * time.Minute), Scheduled: true},
		RTO:  pra.RTO{DurationS: 540, EstimatedFullS: 7200}, Versions: pra.Versions{Agent: "0.27.0"}}
}

func newKey(t *testing.T, status string, activated, replaced time.Time) (ed25519.PrivateKey, store.SigningKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return priv, store.SigningKey{Fingerprint: pra.Fingerprint(pub), Bucket: "acme-srv01", PublicKey: pra.PublicKeyText(pub),
		Status: status, ActivatedAt: activated, ReplacedAt: replaced, RevokedAt: replaced}
}

func sign(t *testing.T, p pra.Payload, k ed25519.PrivateKey) []byte {
	t.Helper()
	b, err := pra.Sign(p, k)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCheck(t *testing.T) {
	b := store.Bucket{Name: "acme-srv01", Poste: "srv01"}
	activated := now.Add(-60 * 24 * time.Hour)
	active, kActive := newKey(t, store.SigningActive, now.Add(-10*24*time.Hour), time.Time{})
	old, kOld := newKey(t, store.SigningReplaced, activated, now.Add(-10*24*time.Hour))
	revoked, kRevoked := newKey(t, store.SigningRevoked, activated, now.Add(-time.Hour))
	pending, kPending := newKey(t, store.SigningPending, time.Time{}, time.Time{})
	other, _ := newKey(t, store.SigningActive, activated, time.Time{})
	keys := []store.SigningKey{kActive, kOld, kRevoked, kPending}
	seen := map[string]bool{}
	in := Inputs{Bucket: b, Keys: keys, Now: now, Seen: func(id string) (bool, error) { return seen[id], nil }}

	recent := now.Add(-2 * 24 * time.Hour)
	good := sign(t, payload(recent), active)
	c, err := Check(good, in)
	if err != nil || c.Key.Fingerprint != kActive.Fingerprint || c.Payload.RunID != payload(recent).RunID || c.Digest == "" {
		t.Fatalf("%+v %v", c, err)
	}
	if r := c.Record(); r.Bucket != "acme-srv01" || !r.TestedAt.Equal(recent) || !bytes.Equal(r.Signed, good) {
		t.Fatalf("%+v", r)
	}
	// Clé remplacée : valable pour un test pendant sa période de service.
	if _, err := Check(sign(t, payload(now.Add(-20*24*time.Hour)), old), in); err != nil {
		t.Fatal(err)
	}

	tampered := func() []byte {
		var env pra.Envelope
		_ = json.Unmarshal(good, &env)
		env.Payload = bytes.Replace(env.Payload, []byte(`"ok"`), []byte(`"partial"`), 1)
		out, _ := json.Marshal(env)
		return out
	}()
	wrongHost := payload(recent)
	wrongHost.Host = "SRV02"
	wrongBucket := payload(recent)
	wrongBucket.Bucket = "acme-srv02"
	future := payload(now.Add(time.Hour))
	cases := map[string]struct {
		data []byte
		in   Inputs
		want string
	}{
		"pas un certificat":     {[]byte(`{"hello":1}`), in, "pas un certificat"},
		"version inconnue":      {bytes.Replace(good, []byte(`"v": 1`), []byte(`"v": 2`), 1), in, "version 2"},
		"clé inconnue":          {sign(t, payload(recent), other), in, "clé inconnue"},
		"modifié":               {tampered, in, "signature invalide"},
		"clé révoquée":          {sign(t, payload(now.Add(-20*24*time.Hour)), revoked), in, "révoquée"},
		"clé en attente":        {sign(t, payload(recent), pending), in, "jamais mise en service"},
		"avant mise en service": {sign(t, payload(now.Add(-20*24*time.Hour)), active), in, "avant la mise en service"},
		"après remplacement":    {sign(t, payload(recent), old), in, "après le remplacement"},
		"autre bucket":          {sign(t, wrongBucket, active), in, "bucket acme-srv02"},
		"autre poste":           {sign(t, wrongHost, active), in, "poste SRV02"},
		"poste non renseigné":   {good, Inputs{Bucket: store.Bucket{Name: "acme-srv01"}, Keys: keys, Now: now}, "non renseigné"},
		"futur":                 {sign(t, future, active), Inputs{Bucket: b, Keys: []store.SigningKey{{Fingerprint: kActive.Fingerprint, PublicKey: kActive.PublicKey, Status: store.SigningActive}}, Now: now}, "futur"},
		"plus de 90 jours":      {sign(t, payload(now.Add(-91*24*time.Hour)), active), Inputs{Bucket: b, Keys: []store.SigningKey{{Fingerprint: kActive.Fingerprint, PublicKey: kActive.PublicKey, Status: store.SigningActive}}, Now: now}, "plus de 90 jours"},
		"trop gros":             {make([]byte, pra.MaxSize+1), in, "1 Mio"},
	}
	for name, c := range cases {
		_, err := Check(c.data, c.in)
		var r *Refused
		if !errors.As(err, &r) || !strings.Contains(r.Reason, c.want) {
			t.Errorf("%s : %v", name, err)
		}
	}
	// Test déjà importé.
	seen[payload(recent).RunID] = true
	if _, err := Check(good, in); err == nil || !strings.Contains(err.Error(), "déjà importé") {
		t.Fatalf("déjà importé : %v", err)
	}
	// Horloge du poste en avance de moins de 5 minutes : accepté.
	skew := payload(now.Add(-6 * time.Minute))
	if _, err := Check(sign(t, skew, active), Inputs{Bucket: b, Keys: keys, Now: now}); err != nil {
		t.Fatalf("avance tolérée : %v", err)
	}
}

func TestStaleAfter(t *testing.T) {
	if StaleAfter(0) != 90*24*time.Hour || StaleAfter(7*24*time.Hour) != 14*24*time.Hour {
		t.Fatal(StaleAfter(0), StaleAfter(7*24*time.Hour))
	}
}

func TestDuration(t *testing.T) {
	for s, want := range map[float64]string{45: "45 s", 125: "2 min 05 s", 7500: "2 h 05 min", 3 * 86400: "3 j 0 h"} {
		if got := Duration(s); got != want {
			t.Errorf("%v : %q", s, got)
		}
	}
}
