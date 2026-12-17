package poste

// Configuration du poste modifiée sur le poste lui-même (kura-agent config apply,
// éditeur de l'icône) : empreinte de ce qui y est installé et différences avec la
// version de la console.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// TextSHA256 : empreinte d'un texte de configuration aux fins de ligne près (marque UTF-8
// en tête, CRLF ou LF, retours à la ligne finaux ignorés). Même calcul que
// config.TextSHA256 de kura-agent 0.21, que config apply --expect-sha256 accepte : les
// deux tests fixent la même valeur de référence. À remplacer par config.TextSHA256 quand
// la console importera la série 0.21.
func TextSHA256(text string) string {
	data := bytes.TrimPrefix([]byte(text), []byte("\xef\xbb\xbf"))
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	data = bytes.TrimRight(data, "\n")
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// Normalize : texte tel que la console l'enregistre (fins de ligne LF, marque UTF-8
// retirée). Le texte collé depuis le Bloc-notes arrive en CRLF.
func Normalize(text string) string {
	text = strings.TrimPrefix(text, "\ufeff")
	return strings.ReplaceAll(text, "\r\n", "\n")
}

// DiffKind : nature d'une ligne de différence.
type DiffKind int

const (
	Same DiffKind = iota
	Added
	Removed
)

// DiffLine : une ligne de la différence entre deux textes.
type DiffLine struct {
	Kind DiffKind
	Text string
}

// Prefix : « + », « − » ou une espace, pour l'affichage.
func (l DiffLine) Prefix() string {
	switch l.Kind {
	case Added:
		return "+"
	case Removed:
		return "−"
	}
	return " "
}

// Class : classe CSS de la ligne.
func (l DiffLine) Class() string {
	switch l.Kind {
	case Added:
		return "diff-add"
	case Removed:
		return "diff-del"
	}
	return ""
}

// maxDiffLines : au-delà (configuration hors norme, 256 Ko au plus côté agent), la
// différence se résume à « tout retiré, tout ajouté » plutôt que de coûter n×m.
const maxDiffLines = 4000

// Diff : différence ligne à ligne de old vers new (plus longue sous-suite commune).
func Diff(old, new string) []DiffLine {
	a, b := lines(old), lines(new)
	// Préfixe et suffixe communs mis à part : la table ne porte que sur le milieu.
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	s := 0
	for s < len(a)-p && s < len(b)-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	var out []DiffLine
	for _, l := range a[:p] {
		out = append(out, DiffLine{Same, l})
	}
	ma, mb := a[p:len(a)-s], b[p:len(b)-s]
	if len(ma) > maxDiffLines || len(mb) > maxDiffLines {
		for _, l := range ma {
			out = append(out, DiffLine{Removed, l})
		}
		for _, l := range mb {
			out = append(out, DiffLine{Added, l})
		}
	} else {
		out = append(out, lcs(ma, mb)...)
	}
	for _, l := range a[len(a)-s:] {
		out = append(out, DiffLine{Same, l})
	}
	return out
}

func lcs(a, b []string) []DiffLine {
	n, m := len(a), len(b)
	t := make([][]int, n+1)
	for i := range t {
		t[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				t[i][j] = t[i+1][j+1] + 1
			} else {
				t[i][j] = max(t[i+1][j], t[i][j+1])
			}
		}
	}
	var out []DiffLine
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			out = append(out, DiffLine{Same, a[i]})
			i++
			j++
		case t[i+1][j] >= t[i][j+1]:
			out = append(out, DiffLine{Removed, a[i]})
			i++
		default:
			out = append(out, DiffLine{Added, b[j]})
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, DiffLine{Removed, a[i]})
	}
	for ; j < m; j++ {
		out = append(out, DiffLine{Added, b[j]})
	}
	return out
}

// DiffStats : lignes ajoutées et retirées.
func DiffStats(d []DiffLine) (added, removed int) {
	for _, l := range d {
		switch l.Kind {
		case Added:
			added++
		case Removed:
			removed++
		}
	}
	return added, removed
}

func lines(s string) []string {
	s = strings.TrimRight(Normalize(s), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}
