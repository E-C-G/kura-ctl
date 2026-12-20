package certificat

import (
	"testing"
	"time"

	"github.com/E-C-G/kura-ctl/internal/store"
)

func TestLastValidSkipsRevokedKeys(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	rev := t0.Add(48 * time.Hour)
	keys := []store.SigningKey{{Fingerprint: "A", Status: store.SigningReplaced}, {Fingerprint: "B", Status: store.SigningRevoked, RevokedAt: rev}}
	certs := []store.Certificate{{Number: "3", Fingerprint: "B"}, {Number: "2", Fingerprint: "B"}, {Number: "1", Fingerprint: "A"}}
	last, skipped, at := LastValid(certs, Revocations(keys))
	if last == nil || last.Number != "1" || skipped != 2 || !at.Equal(rev) {
		t.Fatalf("%+v %d %v", last, skipped, at)
	}
	if last, skipped, _ := LastValid(certs[:2], Revocations(keys)); last != nil || skipped != 2 {
		t.Fatal("certificats tous écartés")
	}
}

func TestSafeNumber(t *testing.T) {
	for in, want := range map[string]string{
		"srv01-20261214-0412": "srv01-20261214-0412",
		"a\"b\r\nc":           "a_b__c",
		"../../x":             "_._.._x",
		"":                    "certificat",
		"\"\"":                "certificat",
	} {
		if got := SafeNumber(in); got != want {
			t.Errorf("SafeNumber(%q) = %q, attendu %q", in, got, want)
		}
	}
}
