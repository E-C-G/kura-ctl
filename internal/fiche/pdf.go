package fiche

import (
	"fmt"
	"strings"
	"time"

	"github.com/E-C-G/kura-ctl/internal/pdf"
)

// Mise en page A4, en points.
const (
	marginX    = 50.0
	marginTop  = 50.0
	marginBot  = 60.0
	bodySize   = 9.5
	bodyLead   = 12.5
	codeSize   = 8.5
	codeLead   = 10.5
	tableSize  = 8.5
	tableLead  = 10.5
	cellPad    = 3.0
	contentW   = pdf.PageWidth - 2*marginX
	pageBottom = pdf.PageHeight - marginBot
)

// Couleurs des PDF (EVO-35) : marque pétrole sur les filets, les titres de section et
// les en-têtes de tableau, ambre sur le bord des avertissements. Le texte courant reste
// noir ; les fonds sont très clairs, pour rester lisibles imprimés en noir et blanc.
var (
	colBrand      = pdf.Hex("#2f6f73")
	colBrandLight = pdf.Hex("#e3efef")
	colWarn       = pdf.Hex("#b54708")
	colWarnLight  = pdf.Hex("#fdf1e0")
	colWhite      = pdf.RGB{R: 1, G: 1, B: 1}
	colRule       = pdf.Hex("#bfc5cf")
)

// PDF : le document en PDF A4, même contenu que la page HTML et le Markdown. Les
// polices sont les polices standard des lecteurs PDF : rien n'est embarqué.
func (d Doc) PDF(created time.Time) []byte {
	return PDFBook(d.Title, created, d)
}

// PDFBook : plusieurs documents dans un seul PDF (recueil des fiches d'un client),
// chacun commençant sur une nouvelle page et numéroté pour lui-même.
func PDFBook(title string, created time.Time, docs ...Doc) []byte {
	w := &pdf.Writer{Title: title, Created: created}
	for _, d := range docs {
		first := w.Pages()
		r := &render{w: w, lang: d.Lang, d: &d}
		r.newPage()
		r.doc(d)
		for _, a := range d.Attachments {
			w.Attach(a.Name, a.Desc, a.Mime, a.Data, a.Mod)
		}
		n := w.Pages() - first
		for i := 0; i < n; i++ {
			w.SetPage(first + i)
			w.LineRGB(marginX, pdf.PageHeight-46, marginX+contentW, pdf.PageHeight-46, colRule, 0.5)
			left := d.Title
			if d.Fingerprint != "" {
				left += " · " + d.Lang.pick("empreinte ", "fingerprint ") + FingerprintShort(d.Fingerprint)
			}
			w.Text(pdf.Regular, 7.5, marginX, pdf.PageHeight-35, truncate(pdf.Regular, 7.5, contentW-60, left))
			pg := fmt.Sprintf(d.Lang.pick("page %d / %d", "page %d of %d"), i+1, n)
			w.Text(pdf.Regular, 7.5, pdf.PageWidth-marginX-pdf.Width(pdf.Regular, 7.5, pg), pdf.PageHeight-35, pg)
		}
		w.SetPage(w.Pages() - 1)
	}
	return w.Bytes()
}

// render : position d'écriture dans le document en cours.
type render struct {
	w    *pdf.Writer
	lang Lang
	y    float64
	d    *Doc // en-tête et mention de chaque page
}

func (r *render) newPage() {
	r.w.AddPage()
	r.w.RectRGB(0, 0, pdf.PageWidth, 6, colBrand)
	r.y = marginTop
	if r.d == nil {
		return
	}
	if !r.d.NoBrand {
		kuraMark(r.w, marginX+contentW, 30)
	}
	if r.d.PageNote != "" {
		r.y += 8
		r.w.Text(pdf.Bold, 8.5, marginX, r.y, truncate(pdf.Bold, 8.5, contentW, r.d.PageNote))
		r.y += 6
	}
	if lh := r.d.Letterhead; !lh.Empty() {
		top := r.y
		textX := marginX
		bottom := top
		if lh.Logo != nil {
			// Logo de 40 points de haut au plus, 140 de large au plus, proportions gardées.
			h := 40.0
			w := h * float64(lh.Logo.Width) / float64(lh.Logo.Height)
			if w > 140 {
				w, h = 140, 140*float64(lh.Logo.Height)/float64(lh.Logo.Width)
			}
			r.w.Image(lh.Logo, marginX, top, w, h)
			textX = marginX + w + 12
			bottom = top + h
		}
		ty := top
		for i, l := range lh.Lines {
			f, size := pdf.Regular, 7.5
			if i == 0 {
				f, size = pdf.Bold, 9
			}
			ty += size + 2
			r.w.Text(f, size, textX, ty, truncate(f, size, marginX+contentW-textX, l))
		}
		bottom = max(bottom, ty+2)
		r.y = bottom + 6
		r.w.Line(marginX, r.y, marginX+contentW, r.y, 0.75)
		r.y += 6
	}
}

// need : saute à la page suivante s'il reste moins de h points.
func (r *render) need(h float64) {
	if r.y+h > pageBottom {
		r.newPage()
	}
}

// lines écrit un texte coupé à la largeur, avec un retrait et un préfixe (puce, numéro)
// sur la première ligne.
func (r *render) lines(f pdf.Font, size, lead, indent float64, prefix, text string) {
	width := contentW - indent
	for i, l := range pdf.Wrap(f, size, width, text) {
		r.need(lead)
		r.y += lead
		if i == 0 && prefix != "" {
			r.w.Text(pdf.Regular, size, marginX+indent-pdf.Width(pdf.Regular, size, prefix)-3, r.y, prefix)
		}
		r.w.Text(f, size, marginX+indent, r.y, l)
	}
}

func (r *render) gap(h float64) { r.y += h }

func (r *render) doc(d Doc) {
	r.lines(pdf.Bold, 16, 20, 0, "", d.Title)
	r.gap(2)
	if d.Subtitle != "" {
		r.lines(pdf.Regular, bodySize, bodyLead, 0, "", d.Subtitle)
	}
	for _, b := range d.Banners {
		r.gap(4)
		r.warn(d.Lang.pick("Attention : ", "Warning: ") + b)
	}
	if len(d.Meta) > 0 {
		r.gap(6)
		rows := make([][]string, len(d.Meta))
		for i, m := range d.Meta {
			rows[i] = []string{m.Label, m.Value}
		}
		r.table(nil, rows, true)
	}
	for _, s := range d.Sections {
		r.gap(10)
		r.need(16 + 3*bodyLead) // pas de titre seul en bas de page
		r.y += 14
		r.w.TextRGB(pdf.Bold, 12, marginX, r.y, colBrand, s.Title)
		r.y += 4
		r.w.LineRGB(marginX, r.y, marginX+contentW, r.y, colBrand, 1)
		r.gap(2)
		for _, bl := range s.Blocks {
			r.block(bl)
		}
	}
	if d.Footer != "" {
		r.gap(12)
		r.lines(pdf.Regular, 7.5, 9.5, 0, "", d.Footer)
	}
}

func (r *render) block(bl Block) {
	switch bl.Kind {
	case Para:
		r.gap(3)
		r.lines(pdf.Regular, bodySize, bodyLead, 0, "", bl.Text)
	case Warn:
		r.gap(4)
		r.warn(r.lang.pick("Attention : ", "Warning: ") + bl.Text)
	case List:
		r.gap(3)
		for _, it := range bl.Items {
			r.lines(pdf.Regular, bodySize, bodyLead, 12, "•", it)
		}
	case Steps:
		r.gap(3)
		for i, it := range bl.Items {
			r.lines(pdf.Regular, bodySize, bodyLead, 16, fmt.Sprintf("%d.", i+1), it)
		}
	case Table:
		r.gap(4)
		var head []string
		if bl.HasHead() {
			head = bl.Head
		}
		r.table(head, bl.Rows, false)
	case Code:
		r.gap(4)
		if bl.Text != "" {
			r.need(2*bodyLead + 2*codeLead + 2*cellPad) // titre et début des commandes ensemble
			r.lines(pdf.Bold, bodySize, bodyLead, 0, "", bl.Text)
			r.gap(2)
		}
		r.code(bl.Lines)
	case Graph:
		if bl.Chart != nil {
			r.gap(4)
			r.chart(*bl.Chart)
		}
	}
}

// chart : courbe dans un cadre de 60 points de haut, légende au-dessus, premier et
// dernier jour dessous ; le tout reste sur une page.
func (r *render) chart(c Chart) {
	const h, labels = 60.0, 9.0
	r.need(bodyLead + h + labels + 8)
	if c.Title != "" {
		r.y += bodyLead
		r.w.Text(pdf.Bold, tableSize, marginX, r.y, c.Title)
	}
	r.y += 4
	maxW := pdf.Width(pdf.Regular, 7, c.Max) + 6
	x0, w := marginX+maxW, contentW-maxW
	r.w.Text(pdf.Regular, 7, marginX, r.y+7, c.Max)
	r.w.Text(pdf.Regular, 7, marginX+maxW-10, r.y+h, "0")
	r.w.Line(x0, r.y, x0, r.y+h, 0.75)
	r.w.Line(x0, r.y+h, x0+w, r.y+h, 0.75)
	top := r.y
	for _, seg := range c.Segments(w, h) {
		pts := make([][2]float64, len(seg))
		for i, p := range seg {
			pts[i] = [2]float64{x0 + p[0], top + p[1]}
		}
		if len(pts) == 1 {
			pts = append(pts, [2]float64{pts[0][0] + 1.5, pts[0][1]})
		}
		// Aire claire sous la courbe, puis le trait à la couleur de la marque.
		area := append([][2]float64{{pts[0][0], top + h}}, pts...)
		area = append(area, [2]float64{pts[len(pts)-1][0], top + h})
		r.w.PolygonRGB(area, colBrandLight)
		r.w.PolylineRGB(pts, colBrand, 1.4)
	}
	r.y += h + labels
	r.w.Text(pdf.Regular, 7, x0, r.y, c.From)
	r.w.Text(pdf.Regular, 7, x0+w-pdf.Width(pdf.Regular, 7, c.To), r.y, c.To)
	r.y += 2
}

// warn : avertissement en gras sur fond ambre très clair, bord gauche ambre, coupé à la largeur.
func (r *render) warn(text string) {
	ls := pdf.Wrap(pdf.Bold, bodySize, contentW-2*cellPad-4, text)
	for i, l := range ls {
		h := bodyLead
		if i == 0 || i == len(ls)-1 {
			h += cellPad
		}
		if r.y+h > pageBottom {
			r.newPage()
		}
		r.w.RectRGB(marginX, r.y, contentW, h, colWarnLight)
		r.w.RectRGB(marginX, r.y, 3, h, colWarn)
		top := r.y
		if i == 0 {
			top += cellPad
		}
		r.w.Text(pdf.Bold, bodySize, marginX+cellPad+4, top+bodyLead-3, l)
		r.y += h
	}
}

// code : commandes en Courier sur fond gris clair ; une commande trop longue continue
// à la ligne suivante, en retrait, sans rien perdre.
func (r *render) code(src []string) {
	var ls []string
	for _, l := range src {
		ls = append(ls, pdf.WrapMono(codeSize, contentW-2*cellPad-2, l)...)
	}
	if total := float64(len(ls))*codeLead + 2*cellPad; total < (pageBottom-marginTop)/3 {
		r.need(total) // un bloc court reste sur une seule page
	}
	for i, l := range ls {
		h := codeLead
		if i == 0 || i == len(ls)-1 {
			h += cellPad
		}
		if r.y+h > pageBottom {
			r.newPage()
		}
		r.w.Rect(marginX, r.y, contentW, h, 0.94)
		top := r.y
		if i == 0 {
			top += cellPad
		}
		r.w.Text(pdf.Mono, codeSize, marginX+cellPad+1, top+codeLead-2.5, l)
		r.y += h
	}
}

// table : tableau sur toute la largeur ; une ligne n'est jamais coupée entre deux
// pages et l'en-tête est répété sur la page suivante. firstBold met la première colonne
// en gras (en-tête du document).
func (r *render) table(head []string, rows [][]string, firstBold bool) {
	cols := len(head)
	for _, row := range rows {
		cols = max(cols, len(row))
	}
	if cols == 0 {
		return
	}
	widths := colWidths(head, rows, cols, firstBold)
	font := func(c int, header bool) pdf.Font {
		if header || (firstBold && c == 0) {
			return pdf.Bold
		}
		return pdf.Regular
	}
	wrapRow := func(row []string, header bool) ([][]string, float64) {
		cells := make([][]string, cols)
		n := 1
		for c := 0; c < cols; c++ {
			v := ""
			if c < len(row) {
				v = row[c]
			}
			cells[c] = pdf.Wrap(font(c, header), tableSize, widths[c]-2*cellPad, v)
			n = max(n, len(cells[c]))
		}
		return cells, float64(n)*tableLead + 2*cellPad
	}
	drawRow := func(cells [][]string, h float64, header bool) {
		if header {
			r.w.RectRGB(marginX, r.y, contentW, h, colBrand)
		}
		x := marginX
		for c := 0; c < cols; c++ {
			for i, l := range cells[c] {
				if header {
					r.w.TextRGB(font(c, header), tableSize, x+cellPad, r.y+cellPad+float64(i+1)*tableLead-2.5, colWhite, l)
				} else {
					r.w.Text(font(c, header), tableSize, x+cellPad, r.y+cellPad+float64(i+1)*tableLead-2.5, l)
				}
			}
			x += widths[c]
		}
		r.y += h
		r.w.Line(marginX, r.y, marginX+contentW, r.y, 0.75)
	}
	var headCells [][]string
	var headH float64
	if head != nil {
		headCells, headH = wrapRow(head, true)
		r.need(headH + tableLead + 2*cellPad)
		r.w.Line(marginX, r.y, marginX+contentW, r.y, 0.75)
		drawRow(headCells, headH, true)
	} else {
		r.need(tableLead + 2*cellPad)
		r.w.Line(marginX, r.y, marginX+contentW, r.y, 0.75)
	}
	for _, row := range rows {
		cells, h := wrapRow(row, false)
		if r.y+h > pageBottom {
			r.newPage()
			r.w.Line(marginX, r.y, marginX+contentW, r.y, 0.75)
			if head != nil {
				drawRow(headCells, headH, true)
			}
		}
		drawRow(cells, h, false)
	}
}

// colWidths : chaque colonne reçoit d'abord la largeur de son mot le plus long (pour ne
// pas couper un chemin ou un préfixe au milieu), puis le reste est partagé au prorata
// du texte qui dépasse. Si les mots les plus longs ne tiennent pas, tout est réduit.
func colWidths(head []string, rows [][]string, cols int, firstBold bool) []float64 {
	natural := make([]float64, cols)
	least := make([]float64, cols)
	measure := func(row []string, header bool) {
		for c, v := range row {
			if c >= cols {
				continue
			}
			f := pdf.Regular
			if header || (firstBold && c == 0) {
				f = pdf.Bold
			}
			natural[c] = max(natural[c], pdf.Width(f, tableSize, v)+2*cellPad+0.5)
			for _, word := range strings.Fields(v) {
				least[c] = max(least[c], min(pdf.Width(f, tableSize, word)+2*cellPad, contentW/2))
			}
		}
	}
	measure(head, true)
	for _, row := range rows {
		measure(row, false)
	}
	var sumNat, sumLeast float64
	for c := range natural {
		sumNat += natural[c]
		sumLeast += least[c]
	}
	widths := make([]float64, cols)
	switch {
	case sumNat <= contentW:
		copy(widths, natural)
		widths[cols-1] += contentW - sumNat
	case sumLeast >= contentW:
		for c := range widths {
			widths[c] = least[c] * contentW / sumLeast
		}
	default:
		rest := contentW - sumLeast
		for c := range widths {
			widths[c] = least[c] + rest*(natural[c]-least[c])/(sumNat-sumLeast)
		}
	}
	return widths
}

// truncate : texte raccourci à la largeur, terminé par « … ».
func truncate(f pdf.Font, size, width float64, s string) string {
	if pdf.Width(f, size, s) <= width {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && pdf.Width(f, size, string(r)+"…") > width {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

// kuraMark : petite marque « Sauvegarde Kura » alignée à droite, en haut de page : le
// logotype (un kura, entrepôt, en trois traits, comme static/kura.svg) et le nom.
// Dessin isolé ici pour être remplacé d'un coup avec le logotype définitif.
func kuraMark(w *pdf.Writer, right, baseline float64) {
	const size, text = 8.0, "Sauvegarde Kura"
	tw := pdf.Width(pdf.Bold, size, text)
	w.TextRGB(pdf.Bold, size, right-tw, baseline, colBrand, text)
	// Logotype de 32 unités ramené à 12 points, à gauche du nom.
	const k = 12.0 / 32
	x0, y0 := right-tw-4-32*k, baseline+2-32*k
	pt := func(x, y float64) [2]float64 { return [2]float64{x0 + x*k, y0 + y*k} }
	for _, stroke := range [][][2]float64{
		{pt(3, 13.5), pt(16, 5), pt(29, 13.5)},               // toit
		{pt(7, 11), pt(7, 27), pt(25, 27), pt(25, 11)},       // murs
		{pt(13, 27), pt(13, 19.5), pt(19, 19.5), pt(19, 27)}, // porte
	} {
		w.PolylineRGB(stroke, colBrand, 0.9)
	}
}
