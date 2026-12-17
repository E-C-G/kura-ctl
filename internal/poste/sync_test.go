package poste

import (
	"strings"
	"testing"
)

// Même valeur de référence que TestTextSHA256 de kura-agent (pkg/config) : l'empreinte que
// donne la console ne doit pas changer avec une version de l'agent.
func TestTextSHA256(t *testing.T) {
	const want = "4524d9dc19071903f589ff3a8230641e556c2429159fec7a7257e99fa64d547f"
	for _, s := range []string{
		"version: 1\nprofile: {}",
		"version: 1\nprofile: {}\n",
		"version: 1\r\nprofile: {}\r\n",
		"\xef\xbb\xbfversion: 1\r\nprofile: {}\r\n\r\n",
	} {
		if got := TextSHA256(s); got != want {
			t.Errorf("%q : %s, attendu %s", s, got, want)
		}
	}
	if TextSHA256("version: 1\n\nprofile: {}") == want {
		t.Error("une ligne vide ajoutée doit changer l'empreinte")
	}
}

func TestDiff(t *testing.T) {
	old := "a\nb\nc\nd\n"
	new := "a\nB\nc\nd\ne\n"
	var got []string
	for _, l := range Diff(old, new) {
		got = append(got, l.Prefix()+l.Text)
	}
	if s := strings.Join(got, "|"); s != " a|−b|+B| c| d|+e" {
		t.Fatalf("différence %s", s)
	}
	if a, r := DiffStats(Diff(old, new)); a != 2 || r != 1 {
		t.Fatalf("+%d −%d", a, r)
	}
	if a, r := DiffStats(Diff("x\r\ny\r\n", "x\ny")); a != 0 || r != 0 {
		t.Fatalf("fins de ligne comptées comme des changements : +%d −%d", a, r)
	}
	if a, r := DiffStats(Diff("", "x\ny\n")); a != 2 || r != 0 {
		t.Fatalf("depuis rien : +%d −%d", a, r)
	}
}
