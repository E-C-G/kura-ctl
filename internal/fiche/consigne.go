package fiche

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"

	"filippo.io/age"
	"github.com/E-C-G/kura-agent/pkg/config"
)

// Consigne de garde des clés privées : remise au client pour chaque poste qui chiffre
// avec age ou gpg, préremplie avec les clés publiques de la configuration, à compléter
// et à signer par le client. Avec elle, un fichier témoin par clé age, chiffré par la
// console pour cette seule clé publique : s'il s'ouvre, la copie de la clé privée est
// bonne.

// WitnessText : seul contenu d'un fichier témoin (aucune donnée du client).
const WitnessText = "Kura : fichier témoin de la consigne de garde des clés. Si vous lisez cette phrase, la clé privée est bonne.\n" +
	"Kura: key custody witness file. If you can read this sentence, the private key works.\n"

// ErrNoEncryption : la configuration ne chiffre rien, pas de consigne.
var ErrNoEncryption = errors.New("ce poste ne chiffre rien (ni age ni gpg) : pas de consigne de garde des clés")

// Key : une clé publique de la configuration, telle que la consigne la présente.
type Key struct {
	Type   string // age ou gpg
	Value  string // clé age, ou empreinte gpg groupée par 4
	Preps  []string
	Number int // rang parmi les clés age (fichier témoin), 0 pour gpg
}

// Keys : clés publiques distinctes de la configuration, age puis gpg.
func Keys(cfg *config.Config) []Key {
	var out []Key
	idx := map[string]int{}
	for _, typ := range []string{config.PrepareAge, config.PrepareGPG} {
		for _, e := range encryptions(cfg) {
			if e.Type != typ {
				continue
			}
			for _, r := range e.Recipients {
				k := typ + " " + r
				if i, ok := idx[k]; ok {
					out[i].Preps = append(out[i].Preps, e.ID)
					continue
				}
				idx[k] = len(out)
				out = append(out, Key{Type: typ, Value: r, Preps: []string{e.ID}})
			}
		}
	}
	n := 0
	for i := range out {
		if out[i].Type == config.PrepareAge {
			n++
			out[i].Number = n
		}
	}
	return out
}

// WitnessName : nom du fichier témoin de la clé age numéro n.
func WitnessName(n, total int) string {
	if total <= 1 {
		return "kura-temoin.age"
	}
	return fmt.Sprintf("kura-temoin-%d.age", n)
}

func ageCount(keys []Key) int {
	n := 0
	for _, k := range keys {
		if k.Type == config.PrepareAge {
			n++
		}
	}
	return n
}

// Witness : le fichier témoin de la clé age numéro n, chiffré pour elle seule avec la
// bibliothèque age de kura-agent.
func Witness(cfg *config.Config, n int) (name string, data []byte, err error) {
	keys := Keys(cfg)
	for _, k := range keys {
		if k.Type != config.PrepareAge || k.Number != n {
			continue
		}
		r, _, err := config.ParseAgeRecipient(k.Value)
		if err != nil {
			return "", nil, err
		}
		var buf bytes.Buffer
		w, err := age.Encrypt(&buf, r)
		if err != nil {
			return "", nil, err
		}
		if _, err := io.WriteString(w, WitnessText); err != nil {
			return "", nil, err
		}
		if err := w.Close(); err != nil {
			return "", nil, err
		}
		return WitnessName(n, ageCount(keys)), buf.Bytes(), nil
	}
	return "", nil, fmt.Errorf("clé age n° %d absente de la configuration", n)
}

// ConsigneFingerprint : empreinte de ce que la consigne décrit (poste, destinataires age
// et gpg de la configuration, détenteurs et lieux des copies). Un changement de
// destinataire la fait passer « à remettre » ; un job ajouté ou un réglage du bucket,
// non.
func ConsigneFingerprint(in Input) string {
	h := sha256.New()
	w := func(parts ...any) { fmt.Fprintln(h, parts...) }
	b := in.Bucket
	w("consigne", b.Name, b.Poste, b.ClientCode, in.ClientName)
	if in.Checked.Config != nil {
		for _, k := range Keys(in.Checked.Config) {
			w("key", k.Type, k.Value, strings.Join(k.Preps, ","))
		}
	}
	w("holders", in.Notes.KeyHolders, in.Notes.KeyLocations)
	return hex.EncodeToString(h.Sum(nil))
}

// Consigne : la consigne de garde des clés privées du poste.
func Consigne(in Input) (Doc, error) {
	if in.Config.YAML == "" || in.Checked.Config == nil {
		return Doc{}, ErrNoConfig
	}
	keys := Keys(in.Checked.Config)
	if len(keys) == 0 {
		return Doc{}, ErrNoEncryption
	}
	l := in.Lang
	if l == "" {
		l = FR
	}
	b := in.Bucket
	name := b.Poste
	if name == "" {
		name = b.Name
	}
	client := b.ClientCode
	if in.ClientName != "" && in.ClientName != b.ClientCode {
		client = in.ClientName + " (" + b.ClientCode + ")"
	}
	d := Doc{Lang: l, Fingerprint: ConsigneFingerprint(in)}
	d.Title = l.pick("Consigne de garde des clés privées · ", "Private key custody instructions · ") + name
	d.Subtitle = l.pick(
		"Les sauvegardes chiffrées de ce poste ne s'ouvrent qu'avec la clé privée du client. Ni le poste, ni la console, ni l'éditeur n'en détiennent : perdre toutes les copies rend ces sauvegardes illisibles, sans recours.",
		"This computer's encrypted backups only open with the client's private key. Neither the computer, the console nor the publisher holds it: losing every copy makes these backups unreadable, with no way back.")
	d.Meta = []Meta{
		{l.pick("Client", "Client"), client},
		{l.pick("Poste", "Computer"), name},
		{"Bucket", b.Name},
		{l.pick("Consigne du", "Dated"), dateTime(l, in.Now)},
		{l.pick("Empreinte", "Fingerprint"), FingerprintShort(d.Fingerprint)},
	}
	var rows [][]string
	total := ageCount(keys)
	for _, k := range keys {
		witness := l.pick("contrôle par signature (voir 4)", "check by signing (see 4)")
		if k.Type == config.PrepareAge {
			witness = WitnessName(k.Number, total)
		}
		rows = append(rows, []string{k.Type, k.Value, strings.Join(k.Preps, ", "), witness})
	}
	d.add("cles", l.pick("Clés concernées", "Keys concerned")).
		para(l.pick("Clés publiques de la configuration du poste. Chaque clé privée correspondante se garde selon les règles ci-dessous.",
			"Public keys from the computer's configuration. Each matching private key is kept according to the rules below.")).
		table([]string{l.pick("Format", "Format"), l.pick("Clé publique ou empreinte", "Public key or fingerprint"), l.pick("Préparations", "Preparations"), l.pick("Fichier témoin", "Witness file")}, rows)

	steps := []string{
		l.pick("Deux copies, deux supports, deux lieux. Par exemple une clé USB chiffrée dans le coffre du bureau, et une impression papier de la clé (AGE-SECRET-KEY-…, une ligne) chez le dirigeant ou dans un coffre bancaire.",
			"Two copies, two media, two places. For example an encrypted USB stick in the office safe, and a paper print of the key (AGE-SECRET-KEY-…, one line) at the manager's home or in a bank safe."),
		l.pick("Jamais sur le poste sauvegardé, ni dans le bucket, ni par e-mail ou messagerie, ni chez l'éditeur : un rançongiciel ou un vol du poste ne doit pas emporter la clé avec les données.",
			"Never on the backed-up computer, nor in the bucket, nor by e-mail or chat, nor at the publisher's: ransomware or a stolen computer must not take the key along with the data."),
		l.pick("Deux détenteurs nommés, chacun capable d'agir seul. Un gestionnaire de mots de passe d'entreprise convient comme seconde copie s'il est hors du poste et a son propre secours.",
			"Two named holders, each able to act alone. A company password manager is fine as the second copy if it is off the computer and has its own recovery."),
		l.pick("Contrôle une fois par an : déchiffrer le fichier témoin remis avec cette consigne (chiffré par la console pour la même clé publique). S'il s'ouvre, la copie est bonne.",
			"Check once a year: decrypt the witness file given with these instructions (encrypted by the console for the same public key). If it opens, the copy is good."),
		l.pick("Perte d'une clé : les sauvegardes chiffrées pour elle seule deviennent illisibles. Créer une nouvelle clé, la donner à l'éditeur pour l'ajouter aux destinataires, et garder l'ancienne si une copie existe encore.",
			"Losing a key: backups encrypted for it alone become unreadable. Create a new key, give it to the publisher to add it to the recipients, and keep the old one if a copy still exists."),
		l.pick("Départ d'un détenteur : changer de clé et mettre la consigne à jour.",
			"A holder leaves: change the key and update these instructions."),
	}
	d.add("regles", l.pick("Recommandations", "Recommendations")).steps(steps...)

	s := d.add("controle", l.pick("Contrôle annuel", "Yearly check"))
	if total > 0 {
		s.code(l.pick("Clé age : la phrase du fichier témoin doit s'afficher.", "age key: the witness file's sentence must appear."),
			"age -d -i "+l.pick("<identite.txt>", "<identity.txt>")+" "+WitnessName(1, total))
	}
	for _, k := range keys {
		if k.Type == config.PrepareGPG {
			s.code(l.pick("Clé gpg : la signature demande la clé privée et sa phrase de passe.", "gpg key: signing needs the private key and its passphrase."),
				"echo test | gpg --clearsign --local-user "+strings.ReplaceAll(k.Value, " ", ""))
			break
		}
	}
	s.para(l.pick("Le fichier témoin ne contient qu'une phrase fixe : il ne donne accès à aucune donnée.",
		"The witness file only holds a fixed sentence: it gives access to no data."))

	ack := [][]string{{l.pick("Date", "Date"), ""}}
	for _, k := range keys {
		ack = append(ack, []string{l.pick("Empreinte ou clé ", "Fingerprint or key ") + k.Type, k.Value})
	}
	ack = append(ack,
		[]string{l.pick("Détenteurs", "Holders"), strings.TrimSpace(in.Notes.KeyHolders)},
		[]string{l.pick("Lieux des copies", "Where the copies are"), strings.TrimSpace(in.Notes.KeyLocations)},
		[]string{l.pick("Nom et signature du client", "Client's name and signature"), ""},
	)
	d.add("accuse", l.pick("Accusé de réception", "Acknowledgement of receipt")).
		para(l.pick("À compléter et signer par le client, puis à rendre à l'éditeur. Ne jamais y écrire la clé privée elle-même.",
			"To be completed and signed by the client, then returned to the publisher. Never write the private key itself here.")).
		table([]string{"", ""}, ack)
	d.Footer = l.pick("Consigne produite par kura-ctl. Empreinte complète : ", "Produced by kura-ctl. Full fingerprint: ") + d.Fingerprint
	return d, nil
}
