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
	"strings"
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
)

// Block : un bloc d'une rubrique.
type Block struct {
	Kind  Kind
	Text  string     // Para, Warn ; titre facultatif d'un bloc Code
	Items []string   // List, Steps
	Head  []string   // Table
	Rows  [][]string // Table
	Lines []string   // Code
}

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
