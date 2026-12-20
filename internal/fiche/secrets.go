package fiche

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Champs libres de la fiche (contacts, détenteurs des clés, remarques) : ils sont
// imprimés et rangés hors du poste, et la base de la console n'est pas chiffrée. Un
// texte qui ressemble à un secret est refusé, comme dans la configuration du poste.

// MaxNote : longueur d'un champ libre.
const MaxNote = 2000

var (
	// Clé d'accès Wasabi ou AWS : 20 majuscules et chiffres ; clé secrète : 40 caractères
	// base64. L'identifiant d'accès seul n'est pas secret, mais rien ne justifie de
	// l'écrire dans un champ libre : la fiche liste déjà les clés du poste.
	reAccessKey = regexp.MustCompile(`\b[A-Z0-9]{20}\b`)
	reSecretKey = regexp.MustCompile(`[A-Za-z0-9+/]{40,}`)
	// Mot de passe ou phrase de passe écrit dans le texte : « mot de passe : … »,
	// « password=… », « mdp … », « passphrase … », suivi d'une valeur.
	rePassword = regexp.MustCompile(`(?i)\b(mot\s+de\s+passe|mdp|password|passwd|pwd|passphrase|phrase\s+de\s+passe|pass)\b\s*(du\s+\S+\s*|de\s+\S+\s*)?[:=]\s*\S+`)
	// Mot de passe de paquet .kura (K7QM-2XRT-9HWB-P4NC-VJ3F).
	rePackPassword = regexp.MustCompile(`(?i)\b[A-Z0-9]{4}(-[A-Z0-9]{4}){4}\b`)
	// URL de ping healthchecks : elle suffit à envoyer un faux bilan.
	rePing = regexp.MustCompile(`(?i)hc-ping\.com/|/ping/[0-9a-f-]{16,}`)
)

// CheckNote vérifie un champ libre : refus s'il ressemble à un secret.
func CheckNote(field, text string) error {
	if !utf8.ValidString(text) {
		return fmt.Errorf("%s : texte illisible (UTF-8 attendu)", field)
	}
	if len(text) > MaxNote {
		return fmt.Errorf("%s : %d caractères au plus", field, MaxNote)
	}
	up := strings.ToUpper(text)
	switch {
	case strings.Contains(up, "AGE-SECRET-KEY-"):
		return fmt.Errorf("%s : contient une clé privée age (AGE-SECRET-KEY-…) ; noter seulement qui la détient et où", field)
	case strings.Contains(up, "PRIVATE KEY"):
		return fmt.Errorf("%s : contient une clé privée (bloc PRIVATE KEY) ; noter seulement qui la détient et où", field)
	case secretKeyLike(text):
		return fmt.Errorf("%s : contient ce qui ressemble à une clé secrète Wasabi (40 caractères) ; aucun secret dans la fiche", field)
	case reAccessKey.MatchString(text):
		return fmt.Errorf("%s : contient ce qui ressemble à une clé d'accès Wasabi ; la fiche liste déjà les clés du poste", field)
	case rePackPassword.MatchString(text):
		return fmt.Errorf("%s : contient ce qui ressemble au mot de passe d'un paquet .kura ; il ne s'écrit nulle part", field)
	case rePassword.MatchString(text):
		return fmt.Errorf("%s : contient ce qui ressemble à un mot de passe ; noter où il se trouve, jamais sa valeur", field)
	case rePing.MatchString(text):
		return fmt.Errorf("%s : contient une URL de ping (elle permet de fausser le suivi)", field)
	}
	return nil
}

// secretKeyLike : une clé secrète de 40 caractères base64, seule ou collée à d'autres
// caractères base64. Une suite de exactement 40 caractères est refusée si elle mêle
// majuscules, minuscules et chiffres (un chemin ou un mot long n'en a pas les trois).
// Dans une suite plus longue, chaque fenêtre de 40 caractères est examinée : refusée si
// elle mêle aussi les trois sortes, sans longue suite de minuscules (un mot écrit) ni
// plus de deux « / » (un chemin) : un secret ne passe pas en y accolant une lettre.
func secretKeyLike(text string) bool {
	for _, m := range reSecretKey.FindAllString(text, -1) {
		if len(m) == 40 {
			if mixed(m) {
				return true
			}
			continue
		}
		for i := 0; i+40 <= len(m); i++ {
			if w := m[i : i+40]; mixed(w) && lowerRun(w) <= 8 && strings.Count(w, "/") <= 2 {
				return true
			}
		}
	}
	return false
}

// mixed : majuscules, minuscules et chiffres à la fois.
func mixed(m string) bool {
	var up, low, dig bool
	for _, c := range m {
		switch {
		case c >= 'A' && c <= 'Z':
			up = true
		case c >= 'a' && c <= 'z':
			low = true
		case c >= '0' && c <= '9':
			dig = true
		}
	}
	return up && low && dig
}

// lowerRun : plus longue suite de minuscules.
func lowerRun(m string) int {
	best, n := 0, 0
	for _, c := range m {
		if c >= 'a' && c <= 'z' {
			n++
			best = max(best, n)
		} else {
			n = 0
		}
	}
	return best
}
