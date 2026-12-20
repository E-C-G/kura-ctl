package web

// Clés de signature des certificats de PRA (EVO-22, lot 2). La console tire la clé
// Ed25519 d'un poste, la remet dans le paquet .kura chiffré et ne garde que la clé
// publique : elle vérifiera les certificats importés (lot 3). La clé d'un paquet entre
// en service au téléchargement du paquet ; la précédente devient « remplacée » et
// reste en base pour les certificats qu'elle a signés.

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/E-C-G/kura-agent/pkg/pack"
	"github.com/E-C-G/kura-agent/pkg/pra"
	"github.com/E-C-G/kura-ctl/internal/store"
	"github.com/E-C-G/kura-ctl/internal/wasabi"
)

// signingCred : clé tirée pour un paquet ; seule la clé publique est enregistrée.
type signingCred struct {
	cred        pack.Credential
	public      ed25519.PublicKey
	fingerprint string
}

func newSigningCred() (signingCred, error) {
	c, pub, err := pack.NewSigningCredential()
	if err != nil {
		return signingCred{}, err
	}
	return signingCred{cred: c, public: pub, fingerprint: pra.Fingerprint(pub)}, nil
}

func (c signingCred) record(bucket, origin, keyID string) store.SigningKey {
	return store.SigningKey{Fingerprint: c.fingerprint, Bucket: bucket, PublicKey: pra.PublicKeyText(c.public),
		Origin: origin, AccessKeyID: keyID}
}

// activateSigning met en service la clé de signature d'un paquet téléchargé.
func (s *Server) activateSigning(ctx context.Context, p *pendingPack) {
	if p.signingFP == "" {
		return
	}
	old, err := s.Store.ActivateSigningKey(ctx, p.bucket, p.signingFP)
	switch {
	case errors.Is(err, store.ErrSigningState):
		// Révoquée entre la génération et le téléchargement : elle le reste.
		_ = s.Store.Audit(ctx, "clé de signature en service", p.bucket, store.ResultError, p.signingFP+" : révoquée avant le téléchargement, laissée révoquée")
	case err != nil:
		_ = s.Store.Audit(ctx, "clé de signature en service", p.bucket, store.ResultError, p.signingFP+", état non enregistré : "+err.Error())
	case old != "":
		_ = s.Store.Audit(ctx, "clé de signature en service", p.bucket, store.ResultOK, p.signingFP+", remplace "+old)
	default:
		_ = s.Store.Audit(ctx, "clé de signature en service", p.bucket, store.ResultOK, p.signingFP)
	}
}

// signingView : clés de signature d'un bucket, sur sa page.
type signingView struct {
	Keys  []signingKeyView
	Error string
	Once  string // jeton à usage unique du formulaire « clé de signature seule »
}

type signingKeyView struct {
	store.SigningKey
	Abandoned bool // en attente, paquet plus téléchargeable : n'entrera jamais en service
}

// signingFor : once est le jeton des formulaires de clé de la page, partagé.
func (s *Server) signingFor(ctx context.Context, b store.Bucket, once string) signingView {
	v := signingView{Once: once}
	keys, err := s.Store.SigningKeys(ctx, b.Name)
	if err != nil {
		v.Error = err.Error()
		return v
	}
	for _, k := range keys {
		v.Keys = append(v.Keys, signingKeyView{SigningKey: k,
			Abandoned: k.Status == store.SigningPending && s.now().After(k.CreatedAt.Add(packDownloadFor))})
	}
	return v
}

// createSigningPack : paquet « clé de signature seule » pour un poste déjà installé
// (kura-agent 0.27 ou plus). Aucune écriture chez Wasabi.
func (s *Server) createSigningPack(w http.ResponseWriter, r *http.Request) {
	o := s.current()
	if o == nil {
		redirect(w, r, "/unlock")
		return
	}
	ctx := r.Context()
	b, err := s.Store.Bucket(ctx, r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	fail := func(msg string) {
		s.flash(r, msg)
		redirect(w, r, "/buckets/"+b.Name+"#signature")
	}
	if !confirmed(r, b) {
		fail("Paquet non créé : pour confirmer, retaper exactement le nom du bucket.")
		return
	}
	lock := s.bucketLock(b.Name)
	if !lock.TryLock() {
		fail("Création de paquet déjà en cours pour ce bucket.")
		return
	}
	defer lock.Unlock()
	if !o.useOnce(r.PostFormValue("once")) {
		fail("Formulaire déjà envoyé : aucun nouveau paquet créé. Recharger la page pour en créer un autre.")
		return
	}
	audit := func(result, detail string) {
		_ = s.Store.Audit(ctx, "paquet « clé de signature seule »", b.Name, result, detail)
	}
	sc, err := newSigningCred()
	var pw string
	if err == nil {
		pw, err = pack.NewPassword()
	}
	if err == nil {
		err = s.Store.AddSigningKey(ctx, sc.record(b.Name, store.SigningFromSigning, ""))
	}
	now := s.now()
	var data []byte
	if err == nil {
		data, err = pack.Seal(pack.Contents{Kind: pack.KindSigningKey, CreatedAt: now, ExpiresAt: now.Add(packValidFor),
			Client: b.ClientCode, Host: b.Poste, Bucket: b.Name, Endpoint: wasabi.S3Endpoint(b.Region), Region: b.Region,
			Credentials: []pack.Credential{sc.cred}}, pw, 0)
	}
	if err != nil {
		audit(store.ResultError, err.Error())
		fail("Paquet non créé : " + err.Error())
		return
	}
	audit(store.ResultOK, "clé de signature des certificats de PRA "+sc.fingerprint+" (en service au téléchargement)")
	token := randomToken()
	file := fmt.Sprintf("%s-signature-%s.kura", b.Name, now.Format("20060102"))
	o.mu.Lock()
	o.packs[token] = &pendingPack{bucket: b.Name, file: file, data: data, expires: now.Add(packDownloadFor),
		validUntil: now.Add(packValidFor), platform: b.Platform, signingFP: sc.fingerprint}
	o.mu.Unlock()
	pv := packView{Bucket: b, Password: pw, URL: "/buckets/" + b.Name + "/paquet/" + token, File: file,
		Expires: now.Add(packValidFor), Platform: platformOr(b), Linux: platformOr(b).Linux(),
		SigningFP: sc.fingerprint, SigningOnly: true}
	s.render(w, r, "pack", view{Title: "Paquet de " + b.Name, Nav: "buckets", Data: pv})
}

// revokeSigning révoque une clé de signature : plus aucun certificat signé par elle
// ne sera accepté, même antérieur (clé perdue ou poste compromis).
func (s *Server) revokeSigning(w http.ResponseWriter, r *http.Request) {
	o := s.current()
	if o == nil {
		redirect(w, r, "/unlock")
		return
	}
	ctx := r.Context()
	b, err := s.Store.Bucket(ctx, r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	done := func(msg string) {
		s.flash(r, msg)
		redirect(w, r, "/buckets/"+b.Name+"#signature")
	}
	fp := strings.TrimSpace(r.PostFormValue("fp"))
	if !confirmed(r, b) {
		done("Clé de signature non révoquée : pour confirmer, retaper exactement le nom du bucket.")
		return
	}
	err = s.Store.RevokeSigningKey(ctx, b.Name, fp)
	switch {
	case errors.Is(err, store.ErrNotFound):
		http.NotFound(w, r)
	case errors.Is(err, store.ErrSigningState):
		done("Clé de signature déjà révoquée.")
	case err != nil:
		_ = s.Store.Audit(ctx, "clé de signature révoquée", b.Name, store.ResultError, fp+" : "+err.Error())
		done("Clé de signature non révoquée : " + err.Error())
	default:
		_ = s.Store.Audit(ctx, "clé de signature révoquée", b.Name, store.ResultOK, fp)
		done("Clé de signature " + fp + " révoquée le " + s.now().Local().Format("02/01/2006 à 15:04") +
			" : aucun certificat signé par elle ne sera plus accepté. Pour que le poste signe de nouveau, lui remettre un paquet « clé de signature seule ».")
	}
}
