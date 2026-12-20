package certificat

import (
	"time"

	"github.com/E-C-G/kura-ctl/internal/store"
)

// Revocations : empreinte → date de révocation des clés de signature révoquées d'un
// poste. Un certificat signé par l'une d'elles ne vaut plus preuve : la page du
// bucket, la vue d'ensemble et le rapport mensuel l'écartent tous.
func Revocations(keys []store.SigningKey) map[string]time.Time {
	out := map[string]time.Time{}
	for _, k := range keys {
		if k.Status == store.SigningRevoked {
			out[k.Fingerprint] = k.RevokedAt
		}
	}
	return out
}

// LastValid : premier certificat de certs (le plus récent d'abord) dont la clé n'est
// pas révoquée, ou nil ; skipped compte les certificats plus récents écartés, et
// revokedAt est la plus récente révocation qui les écarte.
func LastValid(certs []store.Certificate, revoked map[string]time.Time) (last *store.Certificate, skipped int, revokedAt time.Time) {
	for i := range certs {
		at, ok := revoked[certs[i].Fingerprint]
		if !ok {
			return &certs[i], skipped, revokedAt
		}
		skipped++
		if at.After(revokedAt) {
			revokedAt = at
		}
	}
	return nil, skipped, revokedAt
}
