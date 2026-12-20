package pdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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

func TestImage(t *testing.T) {
	// PNG transparent : aplati sur fond blanc ; gris seulement : DeviceGray.
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	img.Set(0, 0, color.NRGBA{A: 0})
	img.Set(1, 0, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	im, err := Decode(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if im.Width != 3 || im.Height != 2 || im.colorSpace != "DeviceGray" {
		t.Fatalf("image : %+v", im)
	}
	zr, _ := zlib.NewReader(bytes.NewReader(im.data))
	px, _ := io.ReadAll(zr)
	if len(px) != 6 || px[0] != 255 || px[1] != 0 {
		t.Fatalf("pixels : %v", px)
	}
	img.Set(2, 1, color.NRGBA{R: 255, A: 255})
	b.Reset()
	_ = png.Encode(&b, img)
	if im, _ := Decode(b.Bytes()); im.colorSpace != "DeviceRGB" {
		t.Fatal("couleur prise pour du gris")
	}
	var j bytes.Buffer
	if err := jpeg.Encode(&j, img, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := Decode(j.Bytes()); err != nil {
		t.Fatalf("JPEG refusé : %v", err)
	}
	if _, err := Decode([]byte("GIF89a")); err == nil {
		t.Fatal("GIF accepté")
	}
	big := image.NewGray(image.Rect(0, 0, MaxImageSide+1, 1))
	b.Reset()
	_ = png.Encode(&b, big)
	if _, err := Decode(b.Bytes()); err == nil {
		t.Fatal("image trop grande acceptée")
	}
	// Une image sur deux pages : un seul objet image, référencé par chaque page.
	w := &Writer{Created: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	w.AddPage()
	w.Image(im, 10, 10, 30, 20)
	w.Polyline([][2]float64{{0, 0}, {10, 10}, {20, 5}}, 0.2, 1)
	w.AddPage()
	w.Image(im, 10, 10, 30, 20)
	out := string(w.Bytes())
	if strings.Count(out, "/Subtype /Image") != 1 || strings.Count(out, "/XObject << /Im1 11 0 R >>") != 2 || strings.Count(out, "/Im1 Do") != 2 {
		t.Fatalf("PDF : %s", out)
	}
	if !strings.Contains(out, "0.00 841.89 m 10.00 831.89 l 20.00 836.89 l S") {
		t.Fatal("ligne brisée absente")
	}
	if !bytes.Equal(w.Bytes(), w.Bytes()) {
		t.Fatal("PDF non reproductible")
	}
}

// TestColors : couleurs RVB (EVO-35) en plus des gris, opérateurs rg et RG.
func TestColors(t *testing.T) {
	if c := Hex("#2f6f73"); c.R < 0.18 || c.R > 0.19 || c.G < 0.43 || c.G > 0.44 {
		t.Fatalf("Hex : %+v", c)
	}
	if c := Hex("vert"); c != (RGB{}) {
		t.Fatalf("couleur invalide : %+v", c)
	}
	w := &Writer{}
	brand := Hex("#2f6f73")
	w.RectRGB(10, 10, 100, 6, brand)
	w.LineRGB(10, 20, 110, 20, brand, 1)
	w.TextRGB(Bold, 9, 10, 30, RGB{1, 1, 1}, "En-tête")
	w.PolylineRGB([][2]float64{{0, 0}, {10, 10}}, brand, 1.2)
	w.PolygonRGB([][2]float64{{0, 0}, {10, 10}, {20, 0}}, brand)
	page := w.pages[0].String()
	for _, want := range []string{"0.184 0.435 0.451 rg", "0.184 0.435 0.451 RG", "1.000 1.000 1.000 rg /F2", " h f 0 g", "re f 0 g"} {
		if !strings.Contains(page, want) {
			t.Errorf("%q absent :\n%s", want, page)
		}
	}
}

func TestAttach(t *testing.T) {
	w := &Writer{Title: "Certificat", Created: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)}
	w.Text(Regular, 10, 50, 50, "texte")
	data := []byte("{\"format\": \"kura-pra\", \"v\": 1}\n")
	w.Attach("srv01-20261220-1000.kura-pra.json", "Certificat signé (é)", "application/json", data, time.Time{})
	w.Attach("a.txt", "autre", "text/plain", []byte("a"), time.Time{})
	b := w.Bytes()
	for _, want := range []string{"/EmbeddedFiles << /Names [(a.txt) ", "/Subtype /application#2Fjson", "/PageMode /UseAttachments", fmt.Sprintf("/Size %d ", len(data))} {
		if !bytes.Contains(b, []byte(want)) {
			t.Fatalf("%q absent :\n%s", want, b)
		}
	}
	if !bytes.Contains(b, data) {
		t.Fatal("contenu du fichier joint absent")
	}
	// Table des renvois et références de l'arbre des noms cohérentes.
	i := bytes.Index(b, []byte("xref\n"))
	lines := strings.Split(string(b[i:]), "\n")
	objs := map[int]int{}
	for n, l := range lines[3:] {
		if !strings.HasSuffix(l, " n ") {
			break
		}
		off, _ := strconv.Atoi(l[:10])
		if want := []byte(strconv.Itoa(n+1) + " 0 obj"); !bytes.HasPrefix(b[off:], want) {
			t.Fatalf("objet %d mal placé", n+1)
		}
		objs[n+1] = off
	}
	for _, name := range []string{"(a.txt) ", "(srv01-20261220-1000.kura-pra.json) "} {
		j := bytes.Index(b, []byte(name))
		var ref int
		if _, err := fmt.Sscanf(string(b[j+len(name):]), "%d 0 R", &ref); err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(b[objs[ref]+len(strconv.Itoa(ref))+7:], []byte("<< /Type /Filespec")) {
			t.Fatalf("%s : objet %d n'est pas sa description", name, ref)
		}
	}
	// Relu par un vrai lecteur quand il est là (poppler).
	if path, err := exec.LookPath("pdfdetach"); err == nil {
		dir := t.TempDir()
		f := filepath.Join(dir, "c.pdf")
		_ = os.WriteFile(f, b, 0o600)
		out, err := exec.Command(path, "-list", f).CombinedOutput()
		if err != nil || !strings.Contains(string(out), "2 embedded files") || !strings.Contains(string(out), "srv01-20261220-1000.kura-pra.json") {
			t.Fatalf("pdfdetach : %v\n%s", err, out)
		}
	}
}
