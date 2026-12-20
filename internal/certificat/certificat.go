// Package certificat vérifie un certificat de PRA (EVO-22, lot 3) avant son import :
// format kura-pra, signature par une clé du poste non révoquée et en service à la date
// du test, bucket et poste, test jamais importé, date ni future ni trop ancienne.
// Partagé par la console et, plus tard, le rapport mensuel et le PDF du certificat.
package certificat

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/E-C-G/kura-agent/pkg/pra"
	"github.com/E-C-G/kura-ctl/internal/store"
)

const (
	// MaxAge : un certificat plus ancien ne s'importe plus.
	MaxAge = 90 * 24 * time.Hour
	// ClockSkew : avance tolérée de l'horloge du poste sur celle de la console.
	ClockSkew = 5 * time.Minute
	// Grace : délai ajouté à la fréquence du test du poste avant l'alerte « trop ancien ».
	Grace = 7 * 24 * time.Hour
)

// Checked : certificat vérifié, prêt à importer.
type Checked struct {
	Payload pra.Payload
	Digest  string
	Key     store.SigningKey
	Data    []byte
}

// Record : ligne de la base pour ce certificat.
func (c Checked) Record() store.Certificate {
	return store.Certificate{Digest: c.Digest, Bucket: c.Payload.Bucket, RunID: c.Payload.RunID, Number: c.Payload.Number,
		Fingerprint: c.Key.Fingerprint, Result: c.Payload.Result, TestedAt: c.Payload.Test.StartedAt,
		IssuedAt: c.Payload.IssuedAt, Signed: c.Data}
}

// Refused : certificat refusé, avec la raison à afficher.
type Refused struct{ Reason string }

func (r *Refused) Error() string { return r.Reason }

func refuse(format string, a ...any) error { return &Refused{Reason: fmt.Sprintf(format, a...)} }

// Inputs : ce que la console sait du poste.
type Inputs struct {
	Bucket store.Bucket
	Keys   []store.SigningKey // clés de signature du bucket
	Seen   func(runID string) (bool, error)
	Now    time.Time
}

// Check vérifie un certificat. Une erreur *Refused porte la raison à montrer ; les
// autres sont des erreurs de la console (base illisible).
func Check(data []byte, in Inputs) (Checked, error) {
	if len(data) > pra.MaxSize {
		return Checked{}, refuse("fichier de plus de 1 Mio : pas un certificat de PRA")
	}
	env, p, err := pra.Parse(data)
	if errors.Is(err, pra.ErrFormat) {
		return Checked{}, refuse("fichier illisible : pas un certificat de PRA de kura-agent (format kura-pra)")
	}
	if err != nil {
		return Checked{}, refuse("%s", err.Error())
	}
	var key *store.SigningKey
	for i := range in.Keys {
		if in.Keys[i].Fingerprint == env.Key {
			key = &in.Keys[i]
		}
	}
	if key == nil {
		return Checked{}, refuse("signé par une clé inconnue pour ce poste (%s) : certificat d'un autre poste, ou clé remise hors de la console", env.Key)
	}
	pub, err := pra.ParsePublicKey(key.PublicKey)
	if err != nil {
		return Checked{}, refuse("clé publique du poste illisible dans la console : %v", err)
	}
	if p, err = pra.Verify(data, pub); err != nil {
		if errors.Is(err, pra.ErrSignature) || errors.Is(err, pra.ErrKey) {
			return Checked{}, refuse("signature invalide : le certificat a été modifié après sa signature")
		}
		return Checked{}, refuse("certificat incohérent : %v", err)
	}
	at := p.Test.StartedAt
	switch key.Status {
	case store.SigningRevoked:
		return Checked{}, refuse("signé par une clé révoquée le %s : plus aucun certificat de cette clé n'est accepté", day(key.RevokedAt))
	case store.SigningPending:
		return Checked{}, refuse("signé par une clé jamais mise en service (paquet non téléchargé)")
	}
	if at.Before(key.ActivatedAt) {
		return Checked{}, refuse("test du %s, avant la mise en service de la clé le %s", day(at), day(key.ActivatedAt))
	}
	if key.Status == store.SigningReplaced && !at.Before(key.ReplacedAt) {
		return Checked{}, refuse("test du %s, après le remplacement de la clé le %s : le poste n'a pas encore importé sa nouvelle clé", day(at), day(key.ReplacedAt))
	}
	if p.Bucket != in.Bucket.Name {
		return Checked{}, refuse("certificat du bucket %s, pas de %s", p.Bucket, in.Bucket.Name)
	}
	if in.Bucket.Poste == "" {
		return Checked{}, refuse("nom du poste non renseigné pour ce bucket dans la console : le renseigner (page du bucket, onglet Poste et clés), puis importer de nouveau")
	}
	if !strings.EqualFold(p.Host, in.Bucket.Poste) {
		return Checked{}, refuse("certificat du poste %s, pas de %s : si c'est bien le poste de ce bucket, corriger son nom dans la console (page du bucket, onglet Poste et clés), puis importer de nouveau", p.Host, in.Bucket.Poste)
	}
	if p.Test.EndedAt.After(in.Now.Add(ClockSkew)) || p.IssuedAt.After(in.Now.Add(ClockSkew)) {
		return Checked{}, refuse("test daté du %s, dans le futur : vérifier l'horloge du poste", day(p.Test.EndedAt))
	}
	if in.Now.Sub(p.Test.EndedAt) > MaxAge {
		return Checked{}, refuse("test du %s, de plus de 90 jours", day(p.Test.EndedAt))
	}
	if in.Seen != nil {
		seen, err := in.Seen(p.RunID)
		if err != nil {
			return Checked{}, err
		}
		if seen {
			return Checked{}, refuse("test %s déjà importé", p.RunID)
		}
	}
	return Checked{Payload: p, Digest: pra.Digest(env), Key: *key, Data: data}, nil
}

// StaleAfter : âge du dernier certificat au-delà duquel il est « trop ancien » :
// fréquence du test planifié plus 7 jours, ou 90 jours sans test planifié.
func StaleAfter(every time.Duration) time.Duration {
	if every <= 0 {
		return MaxAge
	}
	return every + Grace
}

func day(t time.Time) string { return t.Local().Format("02/01/2006 à 15:04") }

// ResultLabel : résultat du test en français.
func ResultLabel(r string) string {
	switch r {
	case pra.ResultOK:
		return "réussi"
	case pra.ResultPartial:
		return "partiel"
	}
	return r
}

// Duration : durée lisible (« 2 h 05 min », « 45 s »).
func Duration(seconds float64) string {
	d := time.Duration(seconds * float64(time.Second)).Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min %02d s", int(d.Minutes()), int(d.Seconds())%60)
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h %02d min", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d j %d h", int(d.Hours())/24, int(d.Hours())%24)
}
