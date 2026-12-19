package pdf

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestEncode(t *testing.T) {
	got := encode("Fiche → « été » … €\u202f!💾")
	want := []byte("Fiche -> \xab \xe9t\xe9 \xbb \x85 \x80 !?")
	if !bytes.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	if e := escape([]byte(`a(b)\c`)); e != `a\(b\)\\c` {
		t.Fatalf("échappement : %q", e)
	}
}

func TestWidthAndWrap(t *testing.T) {
	if w := Width(Mono, 10, "abcd"); w != 24 {
		t.Fatalf("Courier : %v", w)
	}
	if Width(Bold, 10, "Restauration") <= Width(Regular, 10, "Restauration") {
		t.Fatal("le gras doit être plus large")
	}
	lines := Wrap(Regular, 10, 100, "un texte assez long pour tenir sur plusieurs lignes\nsuite")
	if len(lines) < 3 || lines[len(lines)-1] != "suite" {
		t.Fatalf("%q", lines)
	}
	for _, l := range lines {
		if Width(Regular, 10, l) > 100 {
			t.Fatalf("ligne trop longue : %q", l)
		}
	}
	// Un mot plus long que la ligne est coupé sans rien perdre.
	long := strings.Repeat("x", 80)
	if got := strings.Join(Wrap(Regular, 10, 100, long), ""); got != long {
		t.Fatalf("mot coupé avec perte : %q", got)
	}
	cmd := `"C:\Program Files\Kura\kura-agent.exe" restore "D:\Donnees\dossier" --at AAAA-MM-JJ --to "E:\Restauration"`
	ml := WrapMono(10, 300, cmd)
	if len(ml) < 2 || !strings.HasPrefix(ml[1], "  ") {
		t.Fatalf("%q", ml)
	}
	joined := ml[0]
	for _, l := range ml[1:] {
		joined += " " + strings.TrimPrefix(l, "  ")
	}
	if joined != cmd {
		t.Fatalf("commande altérée : %q", joined)
	}
}

func TestDocument(t *testing.T) {
	w := &Writer{Title: "Essai (1)", Created: time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)}
	w.AddPage()
	w.Text(Bold, 12, 50, 50, "Première page")
	w.AddPage()
	w.Rect(50, 50, 100, 20, 0.9)
	w.Line(50, 80, 150, 80, 0.5)
	w.SetPage(0)
	w.Text(Regular, 8, 50, 800, "pied")
	b := w.Bytes()
	if !bytes.HasPrefix(b, []byte("%PDF-1.4")) || !bytes.HasSuffix(b, []byte("%%EOF\n")) {
		t.Fatal("en-tête ou fin")
	}
	if bytes.Count(b, []byte("/Type /Page ")) != 2 || !bytes.Contains(b, []byte("/Count 2")) {
		t.Fatal("nombre de pages")
	}
	if !bytes.Contains(b, []byte("(Essai \\(1\\))")) || !bytes.Contains(b, []byte("D:20261219100000Z")) {
		t.Fatal("informations du document")
	}
	// Table des renvois : chaque objet est à la position annoncée.
	i := bytes.Index(b, []byte("xref\n"))
	lines := strings.Split(string(b[i:]), "\n")
	for n, l := range lines[3:] {
		if !strings.HasSuffix(l, " n ") {
			break
		}
		off, err := strconv.Atoi(l[:10])
		if err != nil {
			t.Fatal(err)
		}
		if want := []byte(strconv.Itoa(n+1) + " 0 obj"); !bytes.HasPrefix(b[off:], want) {
			t.Fatalf("objet %d mal placé", n+1)
		}
	}
	// Le pied est sur la première page, pas sur la seconde.
	first := bytes.Index(b, []byte("(pied)"))
	second := bytes.Index(b, []byte("re f"))
	if first < 0 || first > second {
		t.Fatal("pied de page sur la mauvaise page")
	}
}
