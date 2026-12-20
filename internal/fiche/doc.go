// Package fiche produit la fiche de restauration d'un poste (EVO-07) et la consigne de
// garde des clés privées : des documents à imprimer et à ranger hors du poste, qui
// disent où sont les sauvegardes, comment elles sont rangées, quelles commandes lancer
// et ce qu'il faut avoir sous la main.
//
// Tout vient de ce que la console sait déjà : configuration du poste en base (décodée
// par pkg/config de kura-agent), réglages du bucket au dernier relevé, clés du poste,
// champs complémentaires. Rien n'est lu ni écrit chez Wasabi ni sur le poste, et la
// console ne lit jamais le contenu du bucket : la fiche décrit ce qui est prévu par la
// configuration. Elle ne contient aucun secret (clé secrète, mot de passe de paquet,
// clé privée, valeur du coffre, URL de ping).
//
// Un document est une suite de rubriques faites de blocs simples (paragraphe, liste,
// tableau, commandes), rendue en HTML par les gabarits de la console et en Markdown ici :
// les deux formats ont exactement le même contenu.
package fiche

import (
	"fmt"
	"html/template"
	"math"
	"strings"
	"time"

	"github.com/E-C-G/kura-ctl/internal/pdf"
)

// Lang : langue d'un document. Les commandes sont les mêmes dans les deux langues.
type Lang string

const (
	FR Lang = "fr"
	EN Lang = "en"
)

// ParseLang : langue demandée (fr par défaut).
func ParseLang(s string) Lang {
	if strings.EqualFold(strings.TrimSpace(s), string(EN)) {
		return EN
	}
	return FR
}

// pick : texte français ou anglais.
func (l Lang) pick(fr, en string) string {
	if l == EN {
		return en
	}
	return fr
}

// Label : nom de la langue, dans la langue de l'interface (français).
func (l Lang) Label() string { return l.pick("français", "anglais") }

// Kind : nature d'un bloc.
type Kind string

const (
	Para  Kind = "p"     // paragraphe
	Warn  Kind = "warn"  // avertissement mis en valeur
	List  Kind = "list"  // liste à puces
	Steps Kind = "steps" // liste numérotée
	Table Kind = "table" // tableau (Head, Rows)
	Code  Kind = "code"  // commandes à copier, une par ligne
	Graph Kind = "chart" // courbe d'une valeur jour par jour (Chart)
)

// Block : un bloc d'une rubrique.
type Block struct {
	Kind  Kind
	Text  string     // Para, Warn ; titre facultatif d'un bloc Code
	Items []string   // List, Steps
	Head  []string   // Table
	Rows  [][]string // Table
	Lines []string   // Code
	Chart *Chart     // Graph
}

// Chart : petite courbe jour par jour, dessinée en traits (PDF) ou en SVG (page), sans
// image. Un jour sans valeur coupe la courbe.
type Chart struct {
	Title  string    // légende au-dessus de la courbe
	Values []float64 // une valeur par jour ; NaN : jour sans relevé
	From   string    // libellé du premier jour
	To     string    // libellé du dernier jour
	Max    string    // libellé de la valeur la plus haute
}

// top : valeur la plus haute (1 si aucune, pour ne pas diviser par zéro).
func (c Chart) top() float64 {
	m := 0.0
	for _, v := range c.Values {
		if !math.IsNaN(v) && v > m {
			m = v
		}
	}
	if m == 0 {
		return 1
	}
	return m
}

// Segments : morceaux de la courbe dans un cadre w × h (y vers le bas), coupés aux
// jours sans relevé ; un jour isolé donne un morceau d'un seul point.
func (c Chart) Segments(w, h float64) [][][2]float64 {
	n := len(c.Values)
	if n == 0 {
		return nil
	}
	top := c.top()
	step := w
	if n > 1 {
		step = w / float64(n-1)
	}
	var out [][][2]float64
	var cur [][2]float64
	for i, v := range c.Values {
		if math.IsNaN(v) {
			if len(cur) > 0 {
				out = append(out, cur)
			}
			cur = nil
			continue
		}
		x := float64(i) * step
		if n == 1 {
			x = w / 2
		}
		cur = append(cur, [2]float64{x, h - v/top*h})
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// SVG : attributs points des polylignes de la page (cadre 600 × 80).
func (c Chart) SVG() []string {
	var out []string
	for _, seg := range c.Segments(600, 80) {
		if len(seg) == 1 { // point isolé : petit trait visible
			seg = append(seg, [2]float64{seg[0][0] + 2, seg[0][1]})
		}
		var b strings.Builder
		for i, p := range seg {
			if i > 0 {
				b.WriteByte(' ')
			}
			fmt.Fprintf(&b, "%.1f,%.1f", p[0], p[1])
		}
		out = append(out, b.String())
	}
	return out
}

// Letterhead : en-tête de l'entreprise, en haut de chaque page : logo facultatif et
// lignes de coordonnées.
type Letterhead struct {
	Logo *pdf.Image // nil : en-tête en texte seul
	// LogoURI : le même logo en data: URL, pour la page ; fait par la console à partir
	// d'une image PNG ou JPEG vérifiée, donc sûr dans l'attribut src.
	LogoURI template.URL
	Lines   []string
}

// Empty : rien à afficher.
func (l *Letterhead) Empty() bool { return l == nil || (l.Logo == nil && len(l.Lines) == 0) }

// Section : une rubrique, titrée.
type Section struct {
	ID     string
	Title  string
	Blocks []Block
}

// Meta : une ligne de l'en-tête.
type Meta struct{ Label, Value string }

// Doc : un document prêt à rendre.
type Doc struct {
	Lang        Lang
	Title       string
	Subtitle    string
	Banners     []string // avertissements en tête (fiche à ne pas imprimer telle quelle…)
	Meta        []Meta
	Sections    []Section
	Fingerprint string // empreinte de ce qui est décrit (configuration, réglages, clés, champs)
	Footer      string
	Letterhead  *Letterhead  // en-tête de l'entreprise sur chaque page (facultatif)
	PageNote    string       // mention en gras en haut de chaque page (document interne…)
	NoBrand     bool         // PDF sans la marque « Sauvegarde Kura » (remise en marque blanche, EVO-35)
	Attachments []Attachment // fichiers joints au PDF (certificat signé, EVO-22)
}

// Attachment : fichier joint au PDF, tel quel.
type Attachment struct {
	Name, Desc, Mime string
	Data             []byte
	Mod              time.Time
}

// FingerprintShort : empreinte lisible, imprimée dans l'en-tête (16 caractères par
// groupes de 4).
func FingerprintShort(fp string) string {
	if len(fp) > 16 {
		fp = fp[:16]
	}
	var parts []string
	for i := 0; i < len(fp); i += 4 {
		parts = append(parts, fp[i:min(i+4, len(fp))])
	}
	return strings.Join(parts, " ")
}

// section : rubrique en cours de construction.
type section struct{ s *Section }

func (d *Doc) add(id, title string) section {
	d.Sections = append(d.Sections, Section{ID: id, Title: title})
	return section{&d.Sections[len(d.Sections)-1]}
}

func (s section) para(text string) section {
	s.s.Blocks = append(s.s.Blocks, Block{Kind: Para, Text: text})
	return s
}

func (s section) warn(text string) section {
	s.s.Blocks = append(s.s.Blocks, Block{Kind: Warn, Text: text})
	return s
}

func (s section) list(items ...string) section {
	if len(items) > 0 {
		s.s.Blocks = append(s.s.Blocks, Block{Kind: List, Items: items})
	}
	return s
}

func (s section) steps(items ...string) section {
	if len(items) > 0 {
		s.s.Blocks = append(s.s.Blocks, Block{Kind: Steps, Items: items})
	}
	return s
}

func (s section) table(head []string, rows [][]string) section {
	if len(rows) > 0 {
		s.s.Blocks = append(s.s.Blocks, Block{Kind: Table, Head: head, Rows: rows})
	}
	return s
}

func (s section) code(title string, lines ...string) section {
	if len(lines) > 0 {
		s.s.Blocks = append(s.s.Blocks, Block{Kind: Code, Text: title, Lines: lines})
	}
	return s
}

// HasHead : le tableau a un en-tête à afficher (au moins un libellé non vide).
func (b Block) HasHead() bool {
	for _, h := range b.Head {
		if h != "" {
			return true
		}
	}
	return false
}
