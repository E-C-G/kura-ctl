// Package pdf écrit des documents PDF simples (texte, traits) avec les polices
// standard Helvetica, Helvetica gras et Courier, que tout lecteur PDF connaît : aucune
// police n'est embarquée et aucune dépendance n'est ajoutée à la console. Le texte est
// codé en WinAnsi (Windows-1252), qui couvre le français et l'anglais ; un caractère
// hors de ce jeu est remplacé (→ devient ->, sinon ?).
//
// Le paquet ne fait que poser du texte à des coordonnées et mesurer sa largeur : la
// mise en page (rubriques, tableaux, sauts de page) est faite par l'appelant.
package pdf

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Font : police standard.
type Font int

const (
	Regular Font = iota // Helvetica
	Bold                // Helvetica-Bold
	Mono                // Courier
)

// Dimensions d'une page A4, en points.
const (
	PageWidth  = 595.28
	PageHeight = 841.89
)

// Writer : document en cours d'écriture, une page après l'autre.
type Writer struct {
	pages   []*bytes.Buffer
	page    int
	images  []*Image
	files   []attachment
	Title   string
	Created time.Time
}

// attachment : fichier joint au document (EmbeddedFiles).
type attachment struct {
	name, desc, mime string
	data             []byte
	mod              time.Time
}

// Attach joint un fichier au document : les lecteurs PDF le montrent dans leur
// panneau des pièces jointes, d'où il s'enregistre tel quel (certificat signé…). name
// est en ASCII ; mime, par exemple application/json.
func (w *Writer) Attach(name, desc, mime string, data []byte, mod time.Time) {
	w.files = append(w.files, attachment{name: name, desc: desc, mime: mime, data: data, mod: mod})
}

// AddPage ajoute une page vierge, qui devient la page courante.
func (w *Writer) AddPage() {
	w.pages = append(w.pages, &bytes.Buffer{})
	w.page = len(w.pages) - 1
}

// Pages : nombre de pages.
func (w *Writer) Pages() int { return len(w.pages) }

// SetPage choisit la page où écrire (0 pour la première), pour poser les pieds de
// page une fois le nombre de pages connu.
func (w *Writer) SetPage(i int) { w.page = i }

func (w *Writer) cur() *bytes.Buffer {
	if len(w.pages) == 0 {
		w.AddPage()
	}
	return w.pages[w.page]
}

// Text écrit une ligne de texte ; (x, y) est le début de la ligne de base, y compté
// depuis le haut de la page.
func (w *Writer) Text(f Font, size, x, y float64, s string) {
	fmt.Fprintf(w.cur(), "BT /F%d %.2f Tf %.2f %.2f Td (%s) Tj ET\n", int(f)+1, size, x, PageHeight-y, escape(encode(s)))
}

// Line trace un trait fin, du gris donné (0 noir, 1 blanc).
func (w *Writer) Line(x1, y1, x2, y2, gray float64) {
	fmt.Fprintf(w.cur(), "%.2f G 0.5 w %.2f %.2f m %.2f %.2f l S 0 G\n", gray, x1, PageHeight-y1, x2, PageHeight-y2)
}

// Rect : rectangle plein, du gris donné (fond d'un encadré).
func (w *Writer) Rect(x, y, width, height, gray float64) {
	fmt.Fprintf(w.cur(), "%.2f g %.2f %.2f %.2f %.2f re f 0 g\n", gray, x, PageHeight-y-height, width, height)
}

// Polyline trace une ligne brisée, du gris et de l'épaisseur donnés (graphique).
func (w *Writer) Polyline(pts [][2]float64, gray, width float64) {
	if len(pts) < 2 {
		return
	}
	b := w.cur()
	fmt.Fprintf(b, "%.2f G %.2f w 1 j", gray, width)
	for i, p := range pts {
		op := "l"
		if i == 0 {
			op = "m"
		}
		fmt.Fprintf(b, " %.2f %.2f %s", p[0], PageHeight-p[1], op)
	}
	b.WriteString(" S 0 G 0.5 w 0 j\n")
}

// RGB : couleur en composantes de 0 à 1 (opérateurs rg et RG du PDF).
type RGB struct{ R, G, B float64 }

// Hex : couleur écrite #rrggbb ; une écriture invalide donne le noir.
func Hex(s string) RGB {
	var r, g, b int
	if _, err := fmt.Sscanf(strings.TrimPrefix(s, "#"), "%02x%02x%02x", &r, &g, &b); err != nil {
		return RGB{}
	}
	return RGB{float64(r) / 255, float64(g) / 255, float64(b) / 255}
}

func (c RGB) op(fill bool) string {
	o := "RG"
	if fill {
		o = "rg"
	}
	return fmt.Sprintf("%.3f %.3f %.3f %s", c.R, c.G, c.B, o)
}

// TextRGB écrit une ligne de texte en couleur (texte blanc sur un en-tête plein).
func (w *Writer) TextRGB(f Font, size, x, y float64, c RGB, s string) {
	fmt.Fprintf(w.cur(), "BT %s /F%d %.2f Tf %.2f %.2f Td (%s) Tj ET 0 g\n", c.op(true), int(f)+1, size, x, PageHeight-y, escape(encode(s)))
}

// LineRGB trace un trait en couleur, de l'épaisseur donnée (filet).
func (w *Writer) LineRGB(x1, y1, x2, y2 float64, c RGB, width float64) {
	fmt.Fprintf(w.cur(), "%s %.2f w %.2f %.2f m %.2f %.2f l S 0 G 0.5 w\n", c.op(false), width, x1, PageHeight-y1, x2, PageHeight-y2)
}

// RectRGB : rectangle plein en couleur (bandeau, fond d'en-tête, bord d'un encadré).
func (w *Writer) RectRGB(x, y, width, height float64, c RGB) {
	fmt.Fprintf(w.cur(), "%s %.2f %.2f %.2f %.2f re f 0 g\n", c.op(true), x, PageHeight-y-height, width, height)
}

// PolylineRGB trace une ligne brisée en couleur (courbe), joints et bouts arrondis.
func (w *Writer) PolylineRGB(pts [][2]float64, c RGB, width float64) {
	if len(pts) < 2 {
		return
	}
	b := w.cur()
	fmt.Fprintf(b, "%s %.2f w 1 j 1 J", c.op(false), width)
	path(b, pts)
	b.WriteString(" S 0 G 0.5 w 0 j 0 J\n")
}

// PolygonRGB remplit le polygone fermé donné (aire sous une courbe).
func (w *Writer) PolygonRGB(pts [][2]float64, c RGB) {
	if len(pts) < 3 {
		return
	}
	b := w.cur()
	b.WriteString(c.op(true))
	path(b, pts)
	b.WriteString(" h f 0 g\n")
}

func path(b *bytes.Buffer, pts [][2]float64) {
	for i, p := range pts {
		op := "l"
		if i == 0 {
			op = "m"
		}
		fmt.Fprintf(b, " %.2f %.2f %s", p[0], PageHeight-p[1], op)
	}
}

// Image pose une image (Decode) dans le rectangle donné : (x, y) est son coin en haut
// à gauche, y compté depuis le haut de la page. Une même image posée sur plusieurs
// pages n'est écrite qu'une fois dans le fichier.
func (w *Writer) Image(img *Image, x, y, width, height float64) {
	n := -1
	for i, im := range w.images {
		if im == img {
			n = i
		}
	}
	if n < 0 {
		w.images = append(w.images, img)
		n = len(w.images) - 1
	}
	fmt.Fprintf(w.cur(), "q %.2f 0 0 %.2f %.2f %.2f cm /Im%d Do Q\n", width, height, x, PageHeight-y-height, n+1)
}

// Width : largeur du texte s, en points.
func Width(f Font, size float64, s string) float64 {
	var total float64
	for _, b := range encode(s) {
		switch f {
		case Mono:
			total += 600
		case Bold:
			total += float64(helveticaBoldWidths[b])
		default:
			total += float64(helveticaWidths[b])
		}
	}
	return total * size / 1000
}

// Wrap coupe s en lignes d'au plus max points, aux espaces ; un mot trop long (chemin,
// clé) est coupé où il le faut. Les retours à la ligne de s sont gardés.
func Wrap(f Font, size, max float64, s string) []string {
	var out []string
	for _, para := range strings.Split(s, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		line := ""
		for _, word := range words {
			try := word
			if line != "" {
				try = line + " " + word
			}
			if Width(f, size, try) <= max {
				line = try
				continue
			}
			if line != "" {
				out = append(out, line)
				line = ""
			}
			for Width(f, size, word) > max {
				n := fit(f, size, max, word)
				out = append(out, word[:n])
				word = word[n:]
			}
			line = word
		}
		out = append(out, line)
	}
	return out
}

// WrapMono coupe une commande à la colonne, de préférence à un espace : rien n'est
// perdu, la suite est en retrait de deux colonnes.
func WrapMono(size, max float64, s string) []string {
	cols := int(max / (0.6 * size))
	if cols < 20 {
		cols = 20
	}
	r := []rune(s)
	var out []string
	prefix := ""
	for {
		n := cols - len(prefix)
		if len(r) <= n {
			out = append(out, prefix+string(r))
			return out
		}
		cut := n
		for i := n; i > n/2; i-- {
			if r[i] == ' ' {
				cut = i
				break
			}
		}
		out = append(out, prefix+strings.TrimRight(string(r[:cut]), " "))
		r = r[cut:]
		for len(r) > 0 && r[0] == ' ' {
			r = r[1:]
		}
		prefix = "  "
	}
}

// fit : nombre d'octets de word (au moins un caractère) qui tiennent dans max.
func fit(f Font, size, max float64, word string) int {
	n := 0
	for i, r := range word {
		next := i + len(string(r))
		if n > 0 && Width(f, size, word[:next]) > max {
			break
		}
		n = next
	}
	return n
}

// Bytes : le document PDF complet.
func (w *Writer) Bytes() []byte {
	if len(w.pages) == 0 {
		w.AddPage()
	}
	var b bytes.Buffer
	var offsets []int
	obj := func(body string) {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	b.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	// 1 catalogue, 2 pages, 3-5 polices, 6 informations, puis page et contenu par page.
	n := len(w.pages)
	kids := make([]string, n)
	for i := range w.pages {
		kids[i] = fmt.Sprintf("%d 0 R", 7+2*i)
	}
	// Pièces jointes après les images : fichier 7+2n+len(images)+2j, sa description +1.
	// L'arbre des noms est trié par nom, comme l'exige la norme.
	files := append([]attachment(nil), w.files...)
	sort.SliceStable(files, func(i, j int) bool { return files[i].name < files[j].name })
	catalog := "<< /Type /Catalog /Pages 2 0 R >>"
	if len(files) > 0 {
		var names []string
		for j, f := range files {
			names = append(names, fmt.Sprintf("(%s) %d 0 R", escape(encode(f.name)), 7+2*n+len(w.images)+2*j+1))
		}
		catalog = "<< /Type /Catalog /Pages 2 0 R /Names << /EmbeddedFiles << /Names [" + strings.Join(names, " ") + "] >> >> /PageMode /UseAttachments >>"
	}
	obj(catalog)
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n))
	for _, name := range []string{"Helvetica", "Helvetica-Bold", "Courier"} {
		obj("<< /Type /Font /Subtype /Type1 /BaseFont /" + name + " /Encoding /WinAnsiEncoding >>")
	}
	created := w.Created
	if created.IsZero() {
		created = time.Now()
	}
	obj(fmt.Sprintf("<< /Title (%s) /Producer (kura-ctl) /CreationDate (D:%s) >>", escape(encode(w.Title)), created.UTC().Format("20060102150405Z")))
	// Images après les pages : objet 7+2n+i, référencées par toutes les pages.
	xobj := ""
	if len(w.images) > 0 {
		var refs []string
		for i := range w.images {
			refs = append(refs, fmt.Sprintf("/Im%d %d 0 R", i+1, 7+2*n+i))
		}
		xobj = " /XObject << " + strings.Join(refs, " ") + " >>"
	}
	for i, p := range w.pages {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /Font << /F1 3 0 R /F2 4 0 R /F3 5 0 R >>%s >> /Contents %d 0 R >>",
			PageWidth, PageHeight, xobj, 8+2*i))
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", p.Len(), p.String()))
	}
	for _, im := range w.images {
		obj(fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /%s /BitsPerComponent 8 /Filter /FlateDecode /Length %d >>\nstream\n%s\nendstream",
			im.Width, im.Height, im.colorSpace, len(im.data), im.data))
	}
	for _, f := range files {
		mod := f.mod
		if mod.IsZero() {
			mod = created
		}
		obj(fmt.Sprintf("<< /Type /EmbeddedFile /Subtype /%s /Params << /Size %d /ModDate (D:%s) >> /Length %d >>\nstream\n%s\nendstream",
			nameEscape(f.mime), len(f.data), mod.UTC().Format("20060102150405Z"), len(f.data), f.data))
		name := escape(encode(f.name))
		obj(fmt.Sprintf("<< /Type /Filespec /F (%s) /UF (%s) /Desc (%s) /EF << /F %d 0 R >> >>", name, name, escape(encode(f.desc)), len(offsets)))
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R /Info 6 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return b.Bytes()
}

// nameEscape : nom PDF (application/json devient application#2Fjson).
func nameEscape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c <= ' ' || c >= 0x7f || strings.IndexByte("#()<>[]{}/%", c) >= 0 {
			fmt.Fprintf(&b, "#%02X", c)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// escape : chaîne littérale PDF.
func escape(s []byte) string {
	var b strings.Builder
	for _, c := range s {
		switch c {
		case '\\', '(', ')':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\r', '\n', '\t':
			b.WriteByte(' ')
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// cp1252 : caractères de 0x80 à 0x9F de Windows-1252.
var cp1252 = map[rune]byte{
	'€': 0x80, '‚': 0x82, 'ƒ': 0x83, '„': 0x84, '…': 0x85, '†': 0x86, '‡': 0x87, 'ˆ': 0x88, '‰': 0x89,
	'Š': 0x8A, '‹': 0x8B, 'Œ': 0x8C, 'Ž': 0x8E, '‘': 0x91, '’': 0x92, '“': 0x93, '”': 0x94, '•': 0x95,
	'–': 0x96, '—': 0x97, '˜': 0x98, '™': 0x99, 'š': 0x9A, '›': 0x9B, 'œ': 0x9C, 'ž': 0x9E, 'Ÿ': 0x9F,
}

// substitutes : caractères hors de Windows-1252 qui ont un équivalent lisible.
var substitutes = map[rune]string{
	'→': "->", '←': "<-", '≤': "<=", '≥': ">=", '≠': "!=", '✓': "v", '\u202f': " ", '\u2009': " ", '\u2011': "-", '\u2010': "-",
}

// encode : texte en Windows-1252.
func encode(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		switch {
		case r >= 0x20 && r < 0x7F, r >= 0xA0 && r <= 0xFF:
			out = append(out, byte(r))
		case r == '\t':
			out = append(out, ' ')
		default:
			if c, ok := cp1252[r]; ok {
				out = append(out, c)
			} else if sub, ok := substitutes[r]; ok {
				out = append(out, sub...)
			} else {
				out = append(out, '?')
			}
		}
	}
	return out
}
